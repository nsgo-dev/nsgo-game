package refs

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"html"
	"io"
	"io/fs"
	"path"
	"strings"
)

// isSDFFontName reports whether name has the extension of a signed-distance-field font a label3d may name: .fnt (BMFont) or .json (msdf-atlas-gen, or BMFont in JSON).
func isSDFFontName(name string) bool {
	switch strings.ToLower(path.Ext(name)) {
	case ".fnt", ".json":
		return true
	}
	return false
}

// impliedFontPage returns the page image a font at name reads when it names no page file, as scenemodel loads a label3d font: the font's base name with .png, next to it.
func impliedFontPage(name string) string {
	return path.Join(path.Dir(name), strings.TrimSuffix(path.Base(name), path.Ext(name))+".png")
}

// readSDFFonts reads, as a signed-distance-field font, each .fnt or .json file a label3d names that Scan has not read as something else, and records the page images it names (FieldFontPage).
func (p *Project) readSDFFonts() {
	read := make(map[string]bool, len(p.Files))
	for _, f := range p.Files {
		read[f.Path] = true
	}
	var names []string
	for _, r := range p.Refs {
		if r.Field == FieldLabel3DFont && r.Target != "" && isSDFFontName(r.Target) && p.exists[r.Target] && !read[r.Target] {
			read[r.Target] = true
			names = append(names, r.Target)
		}
	}
	for _, name := range names {
		p.readSDFFont(name)
	}
}

// readSDFFont records the page images of the signed-distance-field font at name, in any of the forms text.LoadSDFFont reads: each BMFont page's file, in text, XML or JSON, relative to the font, and the page an msdf-atlas-gen font or a page with an empty file implies (impliedFontPage), which no file names and so cannot be rewritten.
func (p *Project) readSDFFont(name string) {
	data, err := fs.ReadFile(p.fsys, name)
	if err != nil {
		return
	}
	f := &File{Path: name, Kind: KindSDFFont, data: data, starts: lineStarts(data), Root: p.Root(name)}
	var refs []Ref
	page := func(s span, value string) {
		if value == "" {
			refs = append(refs, p.impliedPageRef(f))
			return
		}
		line, col := position(data, f.starts, s.start)
		r := Ref{File: name, Line: line, Column: col, Field: FieldFontPage, Value: value, FromFile: true, span: s}
		r.Target, _ = resolveFrom(path.Dir(name), value)
		refs = append(refs, r)
	}
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF}), " \t\r\n")
	switch {
	case len(trimmed) == 0:
		return
	case trimmed[0] == '{':
		var top map[string]json.RawMessage
		if json.Unmarshal(data, &top) != nil {
			return
		}
		if _, ok := top["pages"]; !ok {
			if _, ok := top["atlas"]; ok {
				// msdf-atlas-gen names no page: its single atlas is the font's name with .png.
				refs = append(refs, p.impliedPageRef(f))
			}
			break
		}
		if jsonStrings(data, func(jp []string, s span, value string) {
			if len(jp) == 2 && jp[0] == "pages" {
				page(s, value)
			}
		}) != nil {
			return
		}
	case trimmed[0] == '<':
		if !xmlFontPages(data, page) {
			return
		}
	default:
		textFontPages(data, page)
	}
	p.add(f)
	p.Refs = append(p.Refs, refs...)
}

// impliedPageRef returns the reference of the font file f to the page it implies (impliedFontPage), held at the whole file.
func (p *Project) impliedPageRef(f *File) Ref {
	target := impliedFontPage(f.Path)
	return Ref{File: f.Path, Field: FieldFontPage, Value: path.Base(target), FromFile: true, Target: target, span: span{start: -1}, implied: true}
}

// textFontPages calls page with the span and value of the file of each page line of the BMFont text font data, as text.LoadBMFont reads them: a value in double quotes, without escapes, or up to the next space.
func textFontPages(data []byte, page func(span, string)) {
	for start := 0; start < len(data); {
		end := bytes.IndexByte(data[start:], '\n')
		if end < 0 {
			end = len(data)
		} else {
			end += start
		}
		line := data[start:end]
		i := 0
		skip := func() {
			for i < len(line) && (line[i] == ' ' || line[i] == '\t' || line[i] == '\r') {
				i++
			}
		}
		skip()
		tagStart := i
		for i < len(line) && line[i] != ' ' && line[i] != '\t' {
			i++
		}
		if string(line[tagStart:i]) == "page" {
			for i < len(line) {
				skip()
				keyStart := i
				for i < len(line) && line[i] != '=' && line[i] != ' ' && line[i] != '\t' {
					i++
				}
				if i >= len(line) || line[i] != '=' {
					break
				}
				key := string(line[keyStart:i])
				i++
				valStart := i
				var val string
				if i < len(line) && line[i] == '"' {
					close := bytes.IndexByte(line[i+1:], '"')
					if close < 0 {
						break
					}
					val = string(line[i+1 : i+1+close])
					i += close + 2
				} else {
					for i < len(line) && line[i] != ' ' && line[i] != '\t' && line[i] != '\r' {
						i++
					}
					val = string(line[valStart:i])
				}
				if key == "file" {
					page(span{start + valStart, start + i, syntaxBMFont}, val)
				}
			}
		}
		start = end + 1
	}
}

// xmlFontPages calls page with the span and unescaped value of the file attribute of each page element of the BMFont XML font data, and reports whether data parsed.
func xmlFontPages(data []byte, page func(span, string)) bool {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		before := int(dec.InputOffset())
		tok, err := dec.RawToken()
		if err == io.EOF {
			return true
		}
		if err != nil {
			return false
		}
		se, ok := tok.(xml.StartElement)
		if !ok || se.Name.Local != "page" {
			continue
		}
		tag := data[before:dec.InputOffset()]
		for _, a := range se.Attr {
			if a.Name.Local != "file" {
				continue
			}
			if s, ok := xmlAttrSpan(tag, "file"); ok {
				s.start += before
				s.end += before
				page(s, a.Value)
			}
		}
	}
}

// xmlAttrSpan returns the span, quotes included, of the value of the attribute name in the XML start tag tag.
func xmlAttrSpan(tag []byte, name string) (span, bool) {
	for i := 0; i < len(tag); {
		j := bytes.Index(tag[i:], []byte(name))
		if j < 0 {
			return span{}, false
		}
		k := i + j
		i = k + len(name)
		if k == 0 || !isXMLSpace(tag[k-1]) {
			continue
		}
		m := i
		for m < len(tag) && isXMLSpace(tag[m]) {
			m++
		}
		if m >= len(tag) || tag[m] != '=' {
			continue
		}
		m++
		for m < len(tag) && isXMLSpace(tag[m]) {
			m++
		}
		if m >= len(tag) || (tag[m] != '"' && tag[m] != '\'') {
			continue
		}
		end := bytes.IndexByte(tag[m+1:], tag[m])
		if end < 0 {
			return span{}, false
		}
		return span{m, m + 1 + end + 1, syntaxXML}, true
	}
	return span{}, false
}

func isXMLSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\r' || c == '\n' }

// formatFontValue writes v as a value of syntax s, a BMFont text or XML page file.
func formatFontValue(s syntax, v string) string {
	if s == syntaxXML {
		return `"` + html.EscapeString(v) + `"`
	}
	return `"` + v + `"`
}
