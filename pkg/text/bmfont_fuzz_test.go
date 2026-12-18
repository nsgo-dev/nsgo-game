package text_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/text"
)

func FuzzLoadBMFont(f *testing.F) {
	for _, name := range []string{"pixel.fnt", "pixel-xml.fnt", "multipage.fnt", "multipage-xml.fnt"} {
		data, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			f.Fatal(err)
		}
		f.Add(data)
	}
	f.Add([]byte{})
	f.Add([]byte("info face=\"f\" size=16\ncommon lineHeight=16 base=12 pages=0\n"))
	f.Add([]byte("<font><info face=\"f\" size=\"16\"/><common lineHeight=\"16\" base=\"12\" pages=\"0\"/></font>"))

	f.Fuzz(func(t *testing.T, data []byte) {
		font, err := text.LoadBMFont(data, nil)
		if err != nil || font == nil {
			return
		}
		for first := range font.Glyphs {
			for second := range font.Glyphs {
				_ = font.Kerning(first, second)
			}
		}
	})
}
