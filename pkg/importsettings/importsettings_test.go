package importsettings_test

import (
	"bytes"
	"image"
	"math"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

func ptr[T any](v T) *T { return &v }

func TestParseEncodeRoundTrip(t *testing.T) {
	for _, f := range []*importsettings.File{
		{Version: 1, Image: &importsettings.Image{}},
		{Version: 1, Image: &importsettings.Image{Filter: "nearest", Format: "bc1", Mipmaps: ptr(false), SRGB: ptr(true), Slice: &importsettings.Slice{Width: 16, Height: 8, Margin: 1, Spacing: 2, Count: 5}}},
		{Version: 1, Image: &importsettings.Image{Pivot: &importsettings.Pivot{Default: ptr(importsettings.PivotPoint{0.5, 1})}}},
		{Version: 1, Image: &importsettings.Image{Slice: &importsettings.Slice{Width: 16, Height: 16, Count: 4}, Pivot: &importsettings.Pivot{Default: ptr(importsettings.PivotPoint{0.5, 0.5}), Cells: []importsettings.CellPivot{{Cell: 0, Pivot: importsettings.PivotPoint{0, 0}}, {Cell: 2, Pivot: importsettings.PivotPoint{0.25, 0.75}}}}}},
		{Version: 1, Image: &importsettings.Image{Slice: &importsettings.Slice{Width: 8, Height: 8}, Pivot: &importsettings.Pivot{Cells: []importsettings.CellPivot{{Cell: 1, Pivot: importsettings.PivotPoint{1, 0.5}}}}}},
		{Version: 1, Image: &importsettings.Image{NineSlice: &importsettings.NineSlice{Left: 12, Top: 7, Right: 12, Bottom: 7}}},
		{Version: 1, Image: &importsettings.Image{Format: "bc7", Mipmaps: ptr(true), Array: &importsettings.TextureArray{Columns: 4, Rows: 2}}},
		{Version: 1, Image: &importsettings.Image{Slice: &importsettings.Slice{Width: 32, Height: 24}, NineSlice: &importsettings.NineSlice{Left: 8, Top: 6, Right: 8, Bottom: 6}}},
		{Version: 1, Audio: &importsettings.Audio{}},
		{Version: 1, Audio: &importsettings.Audio{Format: "wav", Rate: 22050, Channels: 1, RMSDB: ptr(-14.5), Bitrate: 96, Loop: &importsettings.Loop{Start: 0, End: 4410}}},
		{Version: 1, Audio: &importsettings.Audio{Format: "mp3", PeakDB: ptr(-1.0)}},
		{Version: 1, Credit: &importsettings.Credit{Author: "Kenney", License: "CC0-1.0"}},
		{Version: 1, Font: &importsettings.Font{}},
		{Version: 1, Font: &importsettings.Font{Size: 24, Chars: " 0123456789:\"'#-「」漢字", Padding: ptr(0)}},
		{Version: 1, Model: &importsettings.Model{}},
		{Version: 1, Model: &importsettings.Model{Scale: 0.01, Animations: ptr(false)}, Credit: &importsettings.Credit{Author: "Kenney", License: "CC0-1.0"}},
		{Version: 1, Model: &importsettings.Model{LODHysteresis: 0.05, LODs: []importsettings.ModelLOD{
			{Node: "Tree_LOD0", MinScreenRatio: 0.35},
			{Ratio: ptr(float32(0.25)), MaxError: 0.01, MinScreenRatio: 0.08},
			{Model: "models/tree_lod1.glb", Node: "Tree_LOD1", MinScreenRatio: 0.06},
			{Mesh: "TreeBillboard", MinScreenRatio: 0},
		}}},
		{Version: 1, Image: &importsettings.Image{Filter: "nearest"}, Credit: &importsettings.Credit{Author: "Ana Souza", License: "CC-BY-4.0", Source: "https://example.com/hero", Notice: "Hero by Ana Souza.\n\tLicensed under CC BY 4.0: https://creativecommons.org/licenses/by/4.0/"}},
		{Version: 1, Audio: &importsettings.Audio{Rate: 22050}, Credit: &importsettings.Credit{Author: "Studio: \"Night\" #1", License: "(MIT OR Apache-2.0) AND GPL-2.0-or-later WITH Classpath-exception-2.0", Notice: "Copyright: 2026 #1\n- not a list"}},
	} {
		data, err := importsettings.Encode(f)
		if err != nil {
			t.Fatalf("Encode(%+v): %v", f, err)
		}
		if !bytes.HasPrefix(data, []byte(importsettings.SchemaComment+"\n")) {
			t.Fatalf("Encode wrote no schema comment first:\n%s", data)
		}
		back, err := importsettings.Parse(data)
		if err != nil {
			t.Fatalf("Parse(Encode(%+v)): %v\n%s", f, err, data)
		}
		if !reflect.DeepEqual(back, f) {
			t.Fatalf("round trip = %+v, want %+v\n%s", back, f, data)
		}
		again, err := importsettings.Encode(back)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(again, data) {
			t.Fatalf("second Encode differs:\n%s\nwant\n%s", again, data)
		}
	}
}

func TestEncodeKeyOrder(t *testing.T) {
	data, err := importsettings.Encode(&importsettings.File{Version: 1, Image: &importsettings.Image{
		Filter:  "nearest",
		Format:  "etc2",
		Mipmaps: ptr(true),
		SRGB:    ptr(false),
		Slice:   &importsettings.Slice{Width: 4, Height: 4},
		Pivot: &importsettings.Pivot{
			Default: ptr(importsettings.PivotPoint{0.5, 1}),
			Cells:   []importsettings.CellPivot{{Cell: 1, Pivot: importsettings.PivotPoint{0.25, 0.75}}},
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	want := importsettings.SchemaComment + `
version: 1
image:
  filter: nearest
  format: etc2
  mipmaps: true
  srgb: false
  slice:
    width: 4
    height: 4
  pivot:
    default: [0.5, 1]
    cells:
      - cell: 1
        pivot: [0.25, 0.75]
`
	if string(data) != want {
		t.Fatalf("Encode =\n%s\nwant\n%s", data, want)
	}
}

func TestParseRefuses(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"empty", "  \n", "empty sidecar"},
		{"version", "version: 3\nimage: {}\n", "version 3"},
		{"no version", "image: {}\n", "version 0"},
		{"unknown field", "version: 1\nimage: {filtre: nearest}\n", "filtre"},
		{"unknown section", "version: 1\nshader: {}\n", "shader"},
		{"no section", "version: 1\n", "an image, an audio, a font, a model, a plugin or a credit section"},
		{"both sections", "version: 1\nimage: {}\naudio: {}\n", "not image and audio"},
		{"font and model", "version: 1\nfont: {}\nmodel: {}\n", "not font and model"},
		{"font size", "version: 1\nfont: {size: -1}\n", "size -1"},
		{"font size too large", "version: 1\nfont: {size: 2049}\n", "size 2049 must be from 0 to 2048"},
		{"font padding", "version: 1\nfont: {padding: -2}\n", "padding -2"},
		{"font chars", "version: 1\nfont: {chars: \"ab\\ncd\"}\n", "control character"},
		{"font field", "version: 1\nfont: {sizes: 3}\n", "sizes"},
		{"model scale", "version: 1\nmodel: {scale: -0.5}\n", "scale -0.5"},
		{"model scale nan", "version: 1\nmodel: {scale: .nan}\n", "finite"},
		{"model field", "version: 1\nmodel: {animation: false}\n", "animation"},
		{"model lod hysteresis high", "version: 1\nmodel: {lodHysteresis: 0.6}\n", "lodHysteresis"},
		{"model lod hysteresis neg", "version: 1\nmodel: {lodHysteresis: -0.1}\n", "lodHysteresis"},
		{"model lod bad path", "version: 1\nmodel: {lods: [{model: ../a.glb}]}\n", "slash-separated"},
		{"model lod bad ext", "version: 1\nmodel: {lods: [{model: models/a.obj}]}\n", ".gltf or .glb"},
		{"model lod node and mesh", "version: 1\nmodel: {lods: [{node: A, mesh: B}]}\n", "may not both be set"},
		{"model lod ratio out of range", "version: 1\nmodel: {lods: [{minScreenRatio: 1.5}]}\n", "minScreenRatio"},
		{"model lod generated ratio one", "version: 1\nmodel: {lods: [{minScreenRatio: 0.3}, {ratio: 1}]}\n", "ratio 1 must be finite and in (0, 1)"},
		{"model lod generated ratio negative", "version: 1\nmodel: {lods: [{minScreenRatio: 0.3}, {ratio: -0.5}]}\n", "ratio -0.5 must be finite and in (0, 1)"},
		{"model lod generated ratio nan", "version: 1\nmodel: {lods: [{minScreenRatio: 0.3}, {ratio: .nan}]}\n", "must be finite and in (0, 1)"},
		{"model lod generated ratio on lod 0", "version: 1\nmodel: {lods: [{ratio: 0.5}]}\n", "lods[0]: ratio may not be set on the finest level"},
		{"model lod ratio target", "version: 1\nmodel: {lods: [{minScreenRatio: 0.3}, {ratio: 0.5, mesh: A}]}\n", "may not be combined"},
		{"model lod max error without ratio", "version: 1\nmodel: {lods: [{maxError: 1}]}\n", "requires ratio"},
		{"model lod max error negative", "version: 1\nmodel: {lods: [{minScreenRatio: 0.3}, {ratio: 0.5, maxError: -1}]}\n", "maxError -1 must be finite and non-negative"},
		{"model lod ratio order", "version: 1\nmodel: {lods: [{minScreenRatio: 0.3}, {ratio: 0.25, minScreenRatio: 0.2}, {ratio: 0.5}]}\n", "ratio 0.5 must be less than lods[1] (0.25)"},
		{"model lod ratio order across authored level", "version: 1\nmodel: {lods: [{minScreenRatio: 0.3}, {ratio: 0.25, minScreenRatio: 0.2}, {mesh: Billboard, minScreenRatio: 0.1}, {ratio: 0.5}]}\n", "ratio 0.5 must be less than lods[1] (0.25)"},
		{"model lod non-decreasing ratio", "version: 1\nmodel: {lods: [{minScreenRatio: 0.2}, {minScreenRatio: 0.3}]}\n", "must be less than"},
		{"model lod unbounded before end", "version: 1\nmodel: {lods: [{minScreenRatio: 0}, {minScreenRatio: 0.1}]}\n", "only the coarsest"},
		{"model lod non-increasing dist", "version: 1\nmodel: {lods: [{maxDistance: 20}, {maxDistance: 10}]}\n", "must be greater than"},
		{"trailing document", "version: 1\nimage: {}\n---\nversion: 1\n", "trailing"},
		{"filter", "version: 1\nimage: {filter: cubic}\n", `filter "cubic"`},
		{"texture format", "version: 1\nimage: {format: astc}\n", `format "astc"`},
		{"slice size", "version: 1\nimage: {slice: {width: 0, height: 4}}\n", "width 0"},
		{"array columns", "version: 1\nimage: {array: {columns: 0, rows: 2}}\n", "columns 0"},
		{"array rows missing", "version: 1\nimage: {array: {columns: 4}}\n", "rows 0"},
		{"array too many layers", "version: 1\nimage: {array: {columns: 64, rows: 33}}\n", "more than 2048 layers"},
		{"array field", "version: 1\nimage: {array: {cols: 4, rows: 1}}\n", "cols"},
		{"slice margin", "version: 1\nimage: {slice: {width: 4, height: 4, margin: -1}}\n", "margin -1"},
		{"slice count", "version: 1\nimage: {slice: {width: 4, height: 4, count: -2}}\n", "count -2"},
		{"pivot empty", "version: 1\nimage: {pivot: {}}\n", "must set default or at least one cell"},
		{"pivot default wrong len", "version: 1\nimage: {pivot: {default: [0.5]}}\n", "sequence of 2 numbers"},
		{"pivot default 3 items", "version: 1\nimage: {pivot: {default: [0.5, 0.5, 0]}}\n", "sequence of 2 numbers"},
		{"pivot default string", "version: 1\nimage: {pivot: {default: [\"a\", 0.5]}}\n", "must be a number"},
		{"pivot default null", "version: 1\nimage: {pivot: {default: [null, 0.5]}}\n", "must be a number"},
		{"pivot default nan", "version: 1\nimage: {pivot: {default: [.nan, 0.5]}}\n", "finite"},
		{"pivot cells without slice", "version: 1\nimage: {pivot: {cells: [{cell: 0, pivot: [0.5, 0.5]}]}}\n", "cells require image.slice"},
		{"pivot cell negative", "version: 1\nimage: {slice: {width: 8, height: 8}, pivot: {cells: [{cell: -1, pivot: [0.5, 0.5]}]}}\n", "cell -1"},
		{"pivot cell duplicate", "version: 1\nimage: {slice: {width: 8, height: 8}, pivot: {cells: [{cell: 1, pivot: [0.5, 0.5]}, {cell: 1, pivot: [0, 0]}]}}\n", "duplicate cell 1"},
		{"pivot cell unsorted", "version: 1\nimage: {slice: {width: 8, height: 8}, pivot: {cells: [{cell: 2, pivot: [0.5, 0.5]}, {cell: 0, pivot: [0, 0]}]}}\n", "ascending cell order"},
		{"pivot cell out of slice count", "version: 1\nimage: {slice: {width: 8, height: 8, count: 2}, pivot: {cells: [{cell: 2, pivot: [0.5, 0.5]}]}}\n", "out of range for slice count 2"},
		{"pivot unknown field", "version: 1\nimage: {pivot: {center: [0.5, 0.5]}}\n", "center"},
		{"audio format", "version: 1\naudio: {format: ogg}\n", `format "ogg"`},
		{"rate", "version: 1\naudio: {rate: -1}\n", "rate -1"},
		{"channels", "version: 1\naudio: {channels: 3}\n", "channels 3"},
		{"bitrate", "version: 1\naudio: {bitrate: -8}\n", "bitrate -8"},
		{"peak and rms", "version: 1\naudio: {peakDB: -1, rmsDB: -14}\n", "both"},
		{"nan", "version: 1\naudio: {peakDB: .nan}\n", "finite"},
		{"loop order", "version: 1\naudio: {loop: {start: 10, end: 10}}\n", "after start"},
		{"loop negative", "version: 1\naudio: {loop: {start: -1}}\n", "negative"},
		{"loop lossy", "version: 1\naudio: {format: aac, loop: {start: 0}}\n", "aac carries no loop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := importsettings.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestSections(t *testing.T) {
	for _, tc := range []struct {
		f    importsettings.File
		want []string
	}{
		{importsettings.File{Version: 1, Credit: &importsettings.Credit{Author: "A", License: "MIT"}}, nil},
		{importsettings.File{Version: 1, Image: &importsettings.Image{}}, []string{"image"}},
		{importsettings.File{Version: 1, Font: &importsettings.Font{}, Model: &importsettings.Model{}}, []string{"font", "model"}},
		{importsettings.File{Version: 1, Image: &importsettings.Image{}, Audio: &importsettings.Audio{}, Font: &importsettings.Font{}, Model: &importsettings.Model{}}, []string{"image", "audio", "font", "model"}},
	} {
		if got := tc.f.Sections(); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Sections() = %v, want %v", got, tc.want)
		}
	}
}

func TestEncodeFontAndModel(t *testing.T) {
	data, err := importsettings.Encode(&importsettings.File{Version: 1, Font: &importsettings.Font{Size: 16, Chars: " AB", Padding: ptr(2)}})
	if err != nil {
		t.Fatal(err)
	}
	want := importsettings.SchemaComment + "\nversion: 1\nfont:\n  size: 16\n  chars: ' AB'\n  padding: 2\n"
	if string(data) != want {
		t.Fatalf("Encode =\n%s\nwant\n%s", data, want)
	}
	data, err = importsettings.Encode(&importsettings.File{Version: 1, Model: &importsettings.Model{Scale: 0.01, Animations: ptr(false)}})
	if err != nil {
		t.Fatal(err)
	}
	want = importsettings.SchemaComment + "\nversion: 1\nmodel:\n  scale: 0.01\n  animations: false\n"
	if string(data) != want {
		t.Fatalf("Encode =\n%s\nwant\n%s", data, want)
	}
}

func TestEncodeRefusesInvalid(t *testing.T) {
	for _, f := range []*importsettings.File{nil, {Version: 1}, {Version: 1, Audio: &importsettings.Audio{PeakDB: ptr(math.Inf(1))}}} {
		if _, err := importsettings.Encode(f); err == nil {
			t.Errorf("Encode(%+v) succeeded", f)
		}
	}
}

func TestNegativeZeroLevel(t *testing.T) {
	f := &importsettings.File{Version: 1, Audio: &importsettings.Audio{RMSDB: ptr(math.Copysign(0, -1))}}
	data, err := importsettings.Encode(f)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Contains(data, []byte("rmsDB: 0\n")) {
		t.Fatalf("Encode wrote negative zero:\n%s", data)
	}
	if !math.Signbit(*f.Audio.RMSDB) {
		t.Fatal("Encode changed its argument")
	}
	back, err := importsettings.Parse([]byte("version: 1\naudio: {peakDB: -0.0}\n"))
	if err != nil {
		t.Fatal(err)
	}
	if math.Signbit(*back.Audio.PeakDB) {
		t.Fatal("Parse kept negative zero")
	}
}

func TestPath(t *testing.T) {
	if got := importsettings.Path("art/hero.png"); got != "art/hero.png.import.yaml" {
		t.Fatalf("Path = %q", got)
	}
	if !importsettings.IsSidecar("art/hero.png.import.yaml") || importsettings.IsSidecar("art/hero.png") || importsettings.IsSidecar("level.yaml") {
		t.Fatal("IsSidecar misclassifies")
	}
}

func TestEncodeCreditLast(t *testing.T) {
	data, err := importsettings.Encode(&importsettings.File{Version: 1, Image: &importsettings.Image{Filter: "nearest"}, Credit: &importsettings.Credit{Notice: "Line one\nLine two", Source: "https://example.com", License: "CC-BY-4.0", Author: "Ana"}})
	if err != nil {
		t.Fatal(err)
	}
	want := importsettings.SchemaComment + `
version: 1
image:
  filter: nearest
credit:
  author: Ana
  license: CC-BY-4.0
  source: https://example.com
  notice: |-
    Line one
    Line two
`
	if string(data) != want {
		t.Fatalf("Encode =\n%s\nwant\n%s", data, want)
	}
}

func TestParseRefusesCredit(t *testing.T) {
	for _, tc := range []struct{ name, yaml, want string }{
		{"no author", "version: 1\ncredit: {license: MIT}\n", "author is required"},
		{"no license", "version: 1\ncredit: {author: Ana}\n", "license is required"},
		{"unknown field", "version: 1\ncredit: {author: Ana, license: MIT, licence: MIT}\n", "licence"},
		{"padded author", "version: 1\ncredit: {author: ' Ana', license: MIT}\n", "spaces"},
		{"two-line author", "version: 1\ncredit: {author: \"Ana\\nBo\", license: MIT}\n", "one line"},
		{"two-line source", "version: 1\ncredit: {author: Ana, license: MIT, source: \"a\\nb\"}\n", "one line"},
		{"notice control", "version: 1\ncredit: {author: Ana, license: MIT, notice: \"a\\u0007b\"}\n", "control character"},
		{"notice blank end", "version: 1\ncredit: {author: Ana, license: MIT, notice: \"a\\n\"}\n", "blank lines"},
		{"bad license with image", "version: 1\nimage: {}\ncredit: {author: Ana, license: CC BY 4.0}\n", "credit:"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := importsettings.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestValidateLicense(t *testing.T) {
	for _, ok := range []string{
		"CC0-1.0",
		"CC-BY-4.0",
		"OFL-1.1",
		"GPL-2.0+",
		"MIT OR Apache-2.0",
		"(MIT OR Apache-2.0) AND BSD-3-Clause",
		"GPL-2.0-or-later WITH Classpath-exception-2.0",
		"((MIT))",
		"LicenseRef-Studio-EULA",
		"DocumentRef-pack:LicenseRef-Asset-Store.1",
		"MIT AND (CC-BY-SA-4.0 OR LicenseRef-x)",
	} {
		if err := importsettings.ValidateLicense(ok); err != nil {
			t.Errorf("ValidateLicense(%q) = %v", ok, err)
		}
	}
	for _, tc := range []struct{ expr, want string }{
		{"", "required"},
		{"   ", "required"},
		{"CC BY 4.0", "unexpected"},
		{"MIT or Apache-2.0", "must be written OR"},
		{"MIT OR", "ends where"},
		{"OR MIT", "between two licenses"},
		{"MIT AND AND BSD-2-Clause", "between two licenses"},
		{"(MIT", "without its"},
		{"MIT)", "unexpected"},
		{")", "without its"},
		{"()", "without its"},
		{"MIT WITH", "exception identifier"},
		{"MIT WITH (x)", "exception identifier"},
		{"MIT WITH a+", "exception"},
		{"NONE", "records no license"},
		{"NOASSERTION", "records no license"},
		{"LicenseRef-", "LicenseRef-"},
		{"LicenseRef-a_b", "holds"},
		{"DocumentRef-x:MIT", "DocumentRef-"},
		{"Licence:MIT", "DocumentRef-"},
		{"MIT++", "not a license identifier"},
		{"+", "not a license identifier"},
		{"MIT/X11", "holds"},
		{"CC-BY-4.0é", "holds"},
	} {
		err := importsettings.ValidateLicense(tc.expr)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("ValidateLicense(%q) = %v, want it to mention %q", tc.expr, err, tc.want)
		}
	}
}

func TestPivotNegativeZeroAndLookup(t *testing.T) {
	negZero := math.Copysign(0, -1)
	f := &importsettings.File{
		Version: 1,
		Image: &importsettings.Image{
			Slice: &importsettings.Slice{Width: 16, Height: 16, Count: 4},
			Pivot: &importsettings.Pivot{
				Default: ptr(importsettings.PivotPoint{negZero, 0.5}),
				Cells:   []importsettings.CellPivot{{Cell: 2, Pivot: importsettings.PivotPoint{0.25, negZero}}},
			},
		},
	}
	data, err := importsettings.Encode(f)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("-0")) {
		t.Fatalf("Encode wrote negative zero:\n%s", data)
	}
	if !math.Signbit(f.Image.Pivot.Default[0]) {
		t.Fatal("Encode mutated caller's Default pivot")
	}
	back, err := importsettings.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if pt, ok := back.Image.Pivot.ForCell(0); !ok || pt != (importsettings.PivotPoint{0, 0.5}) {
		t.Fatalf("ForCell(0) = (%v, %v), want ([0, 0.5], true)", pt, ok)
	}
	if pt, ok := back.Image.Pivot.ForCell(2); !ok || pt != (importsettings.PivotPoint{0.25, 0}) {
		t.Fatalf("ForCell(2) = (%v, %v), want ([0.25, 0], true)", pt, ok)
	}
	if pt, ok := back.Image.Pivot.ForImage(); !ok || pt != (importsettings.PivotPoint{0, 0.5}) {
		t.Fatalf("ForImage() = (%v, %v), want ([0, 0.5], true)", pt, ok)
	}
}

func TestSliceCells(t *testing.T) {
	s := importsettings.Slice{Width: 16, Height: 8, Margin: 1, Spacing: 2, Count: 3}
	rects, cols, rows, err := s.Cells(image.Rect(0, 0, 36, 20))
	if err != nil {
		t.Fatal(err)
	}
	if cols != 2 || rows != 2 || len(rects) != 3 {
		t.Fatalf("Cells = (%d rects, %dx%d), want (3 rects, 2x2)", len(rects), cols, rows)
	}
	want := []image.Rectangle{
		image.Rect(1, 1, 17, 9),
		image.Rect(19, 1, 35, 9),
		image.Rect(1, 11, 17, 19),
	}
	if !reflect.DeepEqual(rects, want) {
		t.Fatalf("rects = %v, want %v", rects, want)
	}
}

func TestSliceCellsOverflowAndCapGuards(t *testing.T) {
	// Spacing near math.MaxInt must not overflow cell+spacing into a negative divisor.
	hugeSpacing := importsettings.Slice{Width: 16, Height: 16, Spacing: math.MaxInt}
	rects, cols, rows, err := hugeSpacing.Cells(image.Rect(0, 0, 64, 64))
	if err != nil {
		t.Fatalf("Cells(MaxInt spacing): %v", err)
	}
	if cols != 1 || rows != 1 || len(rects) != 1 || rects[0] != image.Rect(0, 0, 16, 16) {
		t.Fatalf("Cells(MaxInt spacing) = (%v, %dx%d), want 1 cell (0,0)-(16,16)", rects, cols, rows)
	}

	// 1024x1024 with 1x1 cells: GridCounts reports 1,048,576 with zero allocations, while Cells refuses above MaxSliceCells.
	fine := importsettings.Slice{Width: 1, Height: 1}
	n, cols, rows, err := fine.GridCounts(image.Rect(0, 0, 1024, 1024))
	if err != nil || n != 1024*1024 || cols != 1024 || rows != 1024 {
		t.Fatalf("GridCounts(1024x1024, 1x1) = (%d, %dx%d, %v), want (1048576, 1024x1024, nil)", n, cols, rows, err)
	}
	if _, _, _, err := fine.Cells(image.Rect(0, 0, 1024, 1024)); err == nil || !strings.Contains(err.Error(), "exceeding maximum") {
		t.Fatalf("Cells(1024x1024, 1x1) err = %v, want exceeding maximum error", err)
	}
	if r, ok := fine.CellRect(image.Rect(0, 0, 1024, 1024), cols, 1024*5+7); !ok || r != image.Rect(7, 5, 8, 6) {
		t.Fatalf("CellRect(5*1024+7) = (%v, %v), want (7,5)-(8,6)", r, ok)
	}

	// Synthetic overflowing cols*rows must fail cleanly without panicking.
	if _, _, _, err := fine.GridCounts(image.Rect(0, 0, 3_037_000_500, 3_037_000_500)); err == nil {
		t.Fatal("GridCounts accepted overflowing cols*rows")
	}
}

func TestNineSliceValidationAndBounds(t *testing.T) {
	// Flow-style sidecar parses and round-trips byte-identically.
	flow := []byte("version: 1\nimage:\n  nineSlice: {left: 12, top: 7, right: 12, bottom: 7}\n")
	f, err := importsettings.Parse(flow)
	if err != nil {
		t.Fatalf("Parse(flow): %v", err)
	}
	wantNS := &importsettings.NineSlice{Left: 12, Top: 7, Right: 12, Bottom: 7}
	if !reflect.DeepEqual(f.Image.NineSlice, wantNS) {
		t.Fatalf("NineSlice = %+v, want %+v", f.Image.NineSlice, wantNS)
	}
	enc1, err := importsettings.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	back, err := importsettings.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	enc2, err := importsettings.Encode(back)
	if err != nil {
		t.Fatalf("second Encode: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip differs:\n%s\nvs\n%s", enc1, enc2)
	}

	// Refused sidecars carry line and actionable fix.
	for _, tc := range []struct {
		name     string
		yaml     string
		wantLine int
		wantMsg  string
	}{
		{
			name:     "unknown field",
			yaml:     "version: 1\nimage:\n  nineSlice:\n    left: 4\n    bogus: 1\n",
			wantLine: 5,
			wantMsg:  "bogus",
		},
		{
			name:     "negative left",
			yaml:     "version: 1\nimage:\n  nineSlice:\n    left: -1\n    right: 4\n",
			wantLine: 4,
			wantMsg:  "left -1 must not be negative",
		},
		{
			name:     "negative bottom",
			yaml:     "version: 1\nimage:\n  nineSlice:\n    top: 4\n    bottom: -2\n",
			wantLine: 5,
			wantMsg:  "bottom -2 must not be negative",
		},
		{
			name:     "all zero",
			yaml:     "version: 1\nimage:\n  nineSlice: {}\n",
			wantLine: 3,
			wantMsg:  "at least one inset must be positive",
		},
		{
			name:     "overlapping horizontal with slice",
			yaml:     "version: 1\nimage:\n  slice: {width: 16, height: 16}\n  nineSlice: {left: 8, right: 8}\n",
			wantLine: 4,
			wantMsg:  "overlaps across 16px width",
		},
		{
			name:     "overlapping vertical with slice",
			yaml:     "version: 1\nimage:\n  slice: {width: 16, height: 12}\n  nineSlice: {top: 7, bottom: 6}\n",
			wantLine: 4,
			wantMsg:  "overlaps across 12px height",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := importsettings.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("Parse error = %v, want %q", err, tc.wantMsg)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not a *loaderr.Error", err)
			}
			if le.Line != tc.wantLine {
				t.Errorf("Line = %d, want %d (err: %v)", le.Line, tc.wantLine, err)
			}
			if le.Fix == "" {
				t.Errorf("expected non-empty Fix on %v", err)
			}
		})
	}

	// ValidateBounds refuses overlapping insets against an unsliced image's bounds and locates the sidecar line.
	if err := f.Image.NineSlice.ValidateBounds(image.Rect(0, 0, 25, 15)); err != nil {
		t.Fatalf("ValidateBounds(25x15) unexpected error: %v", err)
	}
	for _, tc := range []struct {
		name    string
		bounds  image.Rectangle
		wantMsg string
	}{
		{"width overlap", image.Rect(0, 0, 24, 20), "overlaps across 24px width"},
		{"height overlap", image.Rect(0, 0, 32, 14), "overlaps across 14px height"},
		{"empty bounds", image.Rectangle{}, "must be positive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := f.Image.NineSlice.ValidateBounds(tc.bounds)
			if err == nil || !strings.Contains(err.Error(), tc.wantMsg) {
				t.Fatalf("ValidateBounds(%v) = %v, want %q", tc.bounds, err, tc.wantMsg)
			}
			located := loaderr.Locate(err, "panel.png.import.yaml", flow, "")
			le, ok := loaderr.As(located)
			if !ok || le.Line != 3 || le.Fix == "" {
				t.Fatalf("located = %+v (ok=%v), want Line=3 and non-empty Fix", le, ok)
			}
		})
	}
	if err := (importsettings.NineSlice{Left: math.MaxInt, Right: 1}).ValidateBounds(image.Rect(0, 0, 32, 32)); err == nil || !strings.Contains(err.Error(), "overlaps across 32px width") {
		t.Fatalf("ValidateBounds(MaxInt+1) = %v, want width overlap error", err)
	}
}

func TestModelLODRatioAndMaxErrorValidationAndRoundTrip(t *testing.T) {
	src := `version: 2
model:
  lods:
    - minScreenRatio: 0.3
    - ratio: 0.25
      maxError: 0.01
      minScreenRatio: 0.08
    - ratio: 0.05
`
	f, err := importsettings.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse valid generated LODs: %v", err)
	}
	if len(f.Model.LODs) != 3 {
		t.Fatalf("len(LODs) = %d, want 3", len(f.Model.LODs))
	}
	if f.Model.LODs[0].Ratio != nil {
		t.Errorf("LOD 0 Ratio = %v, want nil", f.Model.LODs[0].Ratio)
	}
	if f.Model.LODs[1].Ratio == nil || *f.Model.LODs[1].Ratio != 0.25 || f.Model.LODs[1].MaxError != 0.01 {
		t.Errorf("LOD 1 = %+v, want ratio=0.25 maxError=0.01", f.Model.LODs[1])
	}
	if f.Model.LODs[2].Ratio == nil || *f.Model.LODs[2].Ratio != 0.05 || f.Model.LODs[2].MaxError != 0 {
		t.Errorf("LOD 2 = %+v, want ratio=0.05 maxError=0", f.Model.LODs[2])
	}
	encoded, err := importsettings.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := importsettings.Parse(encoded)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	reencoded, err := importsettings.Encode(again)
	if err != nil {
		t.Fatalf("Encode round-trip: %v", err)
	}
	if string(encoded) != string(reencoded) {
		t.Fatalf("non-deterministic round-trip:\n%s\nvs\n%s", encoded, reencoded)
	}

	// Negative zero maxError normalizes cleanly.
	negZero := float32(math.Copysign(0, -1))
	r := float32(0.25)
	nzFile := &importsettings.File{
		Version: 1,
		Model: &importsettings.Model{
			LODs: []importsettings.ModelLOD{
				{MinScreenRatio: 0.3},
				{Ratio: &r, MaxError: negZero},
			},
		},
	}
	nzBytes, err := importsettings.Encode(nzFile)
	if err != nil {
		t.Fatalf("Encode negative-zero maxError: %v", err)
	}
	if strings.Contains(string(nzBytes), "-0") {
		t.Errorf("encoded negative zero:\n%s", nzBytes)
	}

	for _, tc := range []struct {
		name     string
		yaml     string
		wantPath string
	}{
		{
			name:     "ratio on lod 0",
			yaml:     "version: 2\nmodel:\n  lods:\n    - ratio: 0.5\n",
			wantPath: "model.lods[0].ratio",
		},
		{
			name:     "ratio zero",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio negative",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: -0.2\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio one",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 1\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio above one",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 1.5\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio nan",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: .nan\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio inf",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: .inf\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio with model",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - model: models/low.glb\n      ratio: 0.25\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio with node",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - node: Statue_LOD1\n      ratio: 0.25\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "ratio with mesh",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - mesh: Statue_LOD1\n      ratio: 0.25\n",
			wantPath: "model.lods[1].ratio",
		},
		{
			name:     "equal ratios",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0.25\n      minScreenRatio: 0.1\n    - ratio: 0.25\n",
			wantPath: "model.lods[2].ratio",
		},
		{
			name:     "increasing ratios",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0.2\n      minScreenRatio: 0.1\n    - ratio: 0.4\n",
			wantPath: "model.lods[2].ratio",
		},
		{
			name:     "maxError negative",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0.25\n      maxError: -0.01\n",
			wantPath: "model.lods[1].maxError",
		},
		{
			name:     "maxError nan",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0.25\n      maxError: .nan\n",
			wantPath: "model.lods[1].maxError",
		},
		{
			name:     "maxError without ratio",
			yaml:     "version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - maxError: 0.01\n",
			wantPath: "model.lods[1].maxError",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := importsettings.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("Parse accepted invalid sidecar:\n%s", tc.yaml)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("error %T is not a *loaderr.Error: %v", err, err)
			}
			if le.Field != tc.wantPath {
				t.Errorf("loaderr Field = %q, want %q (err: %v)", le.Field, tc.wantPath, err)
			}
			if le.Fix == "" {
				t.Errorf("expected non-empty Fix on %v", err)
			}
		})
	}
}

func TestTextureArrayLayers(t *testing.T) {
	img := image.NewNRGBA(image.Rect(10, 20, 22, 28))
	for y := img.Rect.Min.Y; y < img.Rect.Max.Y; y++ {
		for x := img.Rect.Min.X; x < img.Rect.Max.X; x++ {
			img.Pix[img.PixOffset(x, y)] = uint8(x*16 + y)
		}
	}
	layers, err := importsettings.TextureArray{Columns: 3, Rows: 2}.Layers(img)
	if err != nil {
		t.Fatal(err)
	}
	if len(layers) != 6 {
		t.Fatalf("%d layers, want 6", len(layers))
	}
	// Layers run row by row from the top-left cell, each 4x4.
	for i, l := range layers {
		want := image.Rect(10+i%3*4, 20+i/3*4, 14+i%3*4, 24+i/3*4)
		if l.Bounds() != want {
			t.Fatalf("layer %d bounds %v, want %v", i, l.Bounds(), want)
		}
		if c := l.(*image.NRGBA).NRGBAAt(want.Min.X, want.Min.Y); c.R != uint8(want.Min.X*16+want.Min.Y) {
			t.Fatalf("layer %d does not show its cell of the image", i)
		}
	}

	data := []byte("version: 1\nimage:\n  array:\n    columns: 5\n    rows: 2\n")
	f, err := importsettings.Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Image.Array.Layers(img)
	if err == nil || !strings.Contains(err.Error(), "does not divide into 5 columns and 2 rows") {
		t.Fatalf("12x8 image cut into 5x2: error %v", err)
	}
	if le, ok := loaderr.As(loaderr.Locate(err, "a.png.import.yaml", data, "")); !ok || le.Field != "image.array" || le.Line != 3 {
		t.Fatalf("located error %+v, want field image.array at line 3", le)
	}
	if _, err := (importsettings.TextureArray{Columns: 16, Rows: 1}).Layers(img); err == nil {
		t.Fatal("cutting a 12-pixel-wide image into 16 columns succeeded")
	}
}
