// Package sourcedocs is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package sourcedocs extracts Go doc comments from source directories into the description map jsonschema.Options.Docs takes. Keeping source-reading doc extraction in this tooling subpackage lets runtime game builds import pkg/jsonschema without linking go/parser, go/ast, go/scanner, or go/token.
package sourcedocs

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// PackageDocs reads the doc comments of the Go package in dir (its non-test .go files) into the map jsonschema.Options.Docs takes: each type's comment under its name, and each struct field's under "Type.Field".
//
// A field with no comment of its own takes the comment of the nearest commented field before it in the same struct when a clause of that comment, or an item of a comma-separated list, opens with its name, as in "X and Y are the world coordinates", "X, Y, Z hold the axes" or "Spacing is the gap between tiles, and Margin the gap around them", so fields documented together get the same description. A name the comment mentions elsewhere, as MaxParticles in "FallbackMaxParticles, when positive, replaces MaxParticles", does not count. A comment's lines are joined into paragraphs separated by a blank line.
func PackageDocs(dir string) (map[string]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("sourcedocs: read package %s: %w", dir, err)
	}
	fset := token.NewFileSet()
	docs := map[string]string{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments|parser.SkipObjectResolution)
		if err != nil {
			return nil, fmt.Errorf("sourcedocs: parse %s: %w", name, err)
		}
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts := spec.(*ast.TypeSpec)
				doc := ts.Doc
				if doc == nil && len(gen.Specs) == 1 {
					doc = gen.Doc
				}
				if text := commentText(doc); text != "" {
					docs[ts.Name.Name] = text
				}
				if st, ok := ts.Type.(*ast.StructType); ok {
					addFieldDocs(docs, ts.Name.Name, st)
				}
			}
		}
	}
	return docs, nil
}

func addFieldDocs(docs map[string]string, typeName string, st *ast.StructType) {
	last := ""
	for _, field := range st.Fields.List {
		text := commentText(field.Doc)
		if text == "" {
			text = commentText(field.Comment)
		}
		if text != "" {
			last = text
		}
		for _, name := range field.Names {
			switch {
			case text != "":
				docs[typeName+"."+name.Name] = text
			case last != "" && namesField(last, name.Name):
				docs[typeName+"."+name.Name] = last
			}
		}
	}
}

// subjectList matches the names a clause opens with: one name, or two joined by "and" or "or", after an optional "and" or "or" that ends a list; a name may be several joined by slashes, as in "thumbs/thumbCache".
var subjectList = regexp.MustCompile(`^(?:(?:and|or) )?[A-Za-z_][A-Za-z0-9_/]*(?: (?:and|or) [A-Za-z_][A-Za-z0-9_/]*)?\b`)

// clauseBreak matches where a clause, or the next item of a list of names, starts in a doc comment: after a period, semicolon, colon or comma.
var clauseBreak = regexp.MustCompile(`[.;:,] `)

// subjectName matches one name in a subject list.
var subjectName = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)

// namesField reports whether a clause of doc opens with a name list that includes the field, as "X, Y, and Z are the position" names X, Y and Z and "Spacing is the gap, and Margin the border" names Margin, but "Fallback, when positive, replaces Cap" does not name Cap.
func namesField(doc, name string) bool {
	starts := []int{0}
	for _, m := range clauseBreak.FindAllStringIndex(doc, -1) {
		starts = append(starts, m[1])
	}
	for _, start := range starts {
		for _, n := range subjectName.FindAllString(subjectList.FindString(doc[start:]), -1) {
			if n == name {
				return true
			}
		}
	}
	return false
}

// commentText returns a comment's text with the lines of each paragraph joined by spaces and paragraphs separated by a blank line.
func commentText(c *ast.CommentGroup) string {
	if c == nil {
		return ""
	}
	var paras []string
	var cur []string
	for line := range strings.SplitSeq(c.Text(), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			if len(cur) > 0 {
				paras = append(paras, strings.Join(cur, " "))
				cur = nil
			}
			continue
		}
		cur = append(cur, line)
	}
	if len(cur) > 0 {
		paras = append(paras, strings.Join(cur, " "))
	}
	return strings.Join(paras, "\n\n")
}
