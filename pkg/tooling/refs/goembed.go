package refs

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"slices"
	"strconv"
	"strings"
)

// readGoEmbeds scans Go source files for package-level //go:embed directives
// and records read-only references for each matched file or directory so
// asset usage tracking (Project.UsedBy, Project.UnreferencedAssets) accounts
// for assets embedded directly from Go code.
func (p *Project) readGoEmbeds(goFiles []string) {
	if len(goFiles) == 0 {
		return
	}
	var sortedDirs []string
	for _, name := range goFiles {
		data, err := fs.ReadFile(p.fsys, name)
		if err != nil || !bytes.Contains(data, []byte("go:embed")) {
			continue
		}
		fset := token.NewFileSet()
		file, err := parser.ParseFile(fset, name, data, parser.ParseComments)
		if err != nil {
			continue
		}
		goDir := path.Dir(name)
		type dedupKey struct {
			line   int
			target string
			dir    bool
		}
		seen := make(map[dedupKey]bool)
		addRef := func(line, col int, rawPat, target string, isDir bool) {
			k := dedupKey{line: line, target: target, dir: isDir}
			if seen[k] {
				return
			}
			seen[k] = true
			p.Refs = append(p.Refs, Ref{
				File:     name,
				Line:     line,
				Column:   col,
				Field:    FieldGoEmbed,
				Value:    rawPat,
				Target:   target,
				FromFile: true,
				Dir:      isDir,
				span:     span{start: -1},
			})
		}

		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			var groups []*ast.CommentGroup
			if gen.Doc != nil {
				groups = append(groups, gen.Doc)
			}
			for _, spec := range gen.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok || vs.Doc == nil || vs.Doc == gen.Doc {
					continue
				}
				groups = append(groups, vs.Doc)
			}
			for _, cg := range groups {
				for _, c := range cg.List {
					rest, ok := cutGoEmbedDirective(c.Text)
					if !ok {
						continue
					}
					pos := fset.Position(c.Pos())
					for _, rawPat := range parseGoEmbedPatterns(rest) {
						allPrefix := false
						pat := rawPat
						if trimmed, hasAll := strings.CutPrefix(pat, "all:"); hasAll {
							allPrefix = true
							pat = trimmed
						}
						pat = strings.TrimPrefix(pat, "./")
						if pat == "" || strings.HasPrefix(pat, "/") || strings.Contains(pat, "\\") {
							continue
						}
						if hasDotDotSegment(pat) {
							continue
						}
						fullPat := pat
						if goDir != "." {
							fullPat = goDir + "/" + pat
						}
						fullPat = path.Clean(fullPat)
						if fullPat == ".." || strings.HasPrefix(fullPat, "../") {
							continue
						}
						if !hasGlobMeta(fullPat) {
							if p.dirs[fullPat] {
								addRef(pos.Line, pos.Column, rawPat, fullPat, true)
							} else if p.exists[fullPat] {
								addRef(pos.Line, pos.Column, rawPat, fullPat, false)
							}
							continue
						}
						if _, err := path.Match(fullPat, ""); err != nil {
							continue
						}
						if sortedDirs == nil && len(p.dirs) > 0 {
							sortedDirs = make([]string, 0, len(p.dirs))
							for d := range p.dirs {
								if d != "." {
									sortedDirs = append(sortedDirs, d)
								}
							}
							slices.Sort(sortedDirs)
						}
						for _, d := range sortedDirs {
							if !allPrefix && hasHiddenBase(d) {
								continue
							}
							if matched, _ := path.Match(fullPat, d); matched {
								addRef(pos.Line, pos.Column, rawPat, d, true)
							}
						}
						for _, candidate := range p.paths {
							if !allPrefix && hasHiddenBase(candidate) {
								continue
							}
							if matched, _ := path.Match(fullPat, candidate); matched {
								addRef(pos.Line, pos.Column, rawPat, candidate, false)
							}
						}
					}
				}
			}
		}
	}
}

func cutGoEmbedDirective(comment string) (string, bool) {
	rest, ok := strings.CutPrefix(comment, "//go:embed")
	if !ok || len(rest) == 0 || (rest[0] != ' ' && rest[0] != '\t') {
		return "", false
	}
	return rest[1:], true
}

func parseGoEmbedPatterns(s string) []string {
	var out []string
	for len(s) > 0 {
		s = strings.TrimLeft(s, " \t")
		if len(s) == 0 {
			break
		}
		switch s[0] {
		case '"':
			// Scan a Go double-quoted string literal.
			end := 1
			for end < len(s) {
				if s[end] == '\\' && end+1 < len(s) {
					end += 2
					continue
				}
				if s[end] == '"' {
					end++
					break
				}
				end++
			}
			if unquoted, err := strconv.Unquote(s[:end]); err == nil && unquoted != "" {
				out = append(out, unquoted)
			}
			s = s[end:]
		case '`':
			end := strings.IndexByte(s[1:], '`')
			if end < 0 {
				return out
			}
			if val := s[1 : 1+end]; val != "" {
				out = append(out, val)
			}
			s = s[2+end:]
		default:
			end := strings.IndexAny(s, " \t")
			if end < 0 {
				out = append(out, s)
				return out
			}
			out = append(out, s[:end])
			s = s[end:]
		}
	}
	return out
}

func hasGlobMeta(pattern string) bool {
	return strings.ContainsAny(pattern, "*?[")
}

func hasDotDotSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return true
		}
	}
	return false
}

func hasHiddenBase(p string) bool {
	b := path.Base(p)
	return strings.HasPrefix(b, ".") || strings.HasPrefix(b, "_")
}
