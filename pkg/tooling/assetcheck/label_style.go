package assetcheck

import (
	"io/fs"
	"path"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// fontFileExts are the extensions of font files, which a label style's font, a family name, cannot name.
var fontFileExts = []string{".ttf", ".otf", ".ttc", ".otc", ".woff", ".woff2", ".dfont", ".fnt"}

// checkLabelStyleFile checks a *.labelstyle.yaml / *.labelstyle.yml file: that it parses as a resource.LabelStyle, and, as a warning, that its font does not look like a font file path. A label style's font is a family name that platform text looks up among the system's fonts and those the app registers (nsgo.Fonts, Scope.RegisterFont); a path names no family, so the label silently draws the default font.
func (c *checker) checkLabelStyleFile(p string) {
	data, err := fs.ReadFile(c.fsys, p)
	if err != nil {
		c.problem(p, 0, "%v", unwrapPathError(err))
		return
	}
	style, err := resource.ParseAs[*resource.LabelStyle](data)
	if err != nil {
		if le, ok := loaderr.As(err); ok {
			c.problemAt(p, le.Line, le.Column, "%s", le.Problem)
			return
		}
		c.problem(p, 0, "%v", err)
		return
	}
	if looksLikeFontFile(style.Font) {
		line, _ := loaderr.FindField(data, "font")
		c.warning(p, line, "label style font %q looks like a font file path, but font is a family name: register the file with nsgo.Fonts or Scope.RegisterFont and name its family here", style.Font)
	}
}

// looksLikeFontFile reports whether v, a label style's font, names a file rather than a family: it holds a path separator or ends in a font file extension.
func looksLikeFontFile(v string) bool {
	if strings.ContainsAny(v, `/\`) {
		return true
	}
	ext := strings.ToLower(path.Ext(strings.TrimSpace(v)))
	for _, e := range fontFileExts {
		if ext == e {
			return true
		}
	}
	return false
}
