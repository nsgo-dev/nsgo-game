package scenemodel_test

import (
	"archive/zip"
	"bytes"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// objectColorScene builds boxes that share one material, in the objects extra writes.
func objectColorScene(t *testing.T, objects string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte("version: 4\nname: colors\nlayers:\n  - name: main\n    objects:\n" + objects))
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{"stone.material.yaml": {Data: []byte("type: material\nversion: 1\nbaseColor: \"#c0a080\"\n")}}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	return built
}

const objectColorObjects = `
      - {id: plain, mesh: box, material: stone.material.yaml}
      - {id: green, mesh: box, material: stone.material.yaml, tint: "#3a6b35"}
      - {id: moss, mesh: box, material: stone.material.yaml, tint: "#3a6b35"}
      - {id: black, mesh: box, material: stone.material.yaml, tint: "#000000"}
      - {id: parent, mesh: box, material: stone.material.yaml, modulate: "#8080ff", selfModulate: "#ff8080", children: [{id: child, mesh: box, material: stone.material.yaml}]}
`

// TestExportGLBObjectColor exports objects that share a material in colors of their own, reads the file back and finds each in the color Renderer draws it.
func TestExportGLBObjectColor(t *testing.T) {
	built := objectColorScene(t, objectColorObjects)
	var report scenemodel.ExportReport
	id := built.Drawables[0].Parts[0].MaterialID
	base := [4]float32{1, 0.5, 0.25, 1}
	data := exportBytes(t, built, scenemodel.ExportOptions{Report: &report, Animations: []scenemodel.GLBAnimation{{Name: "fade", Times: []float32{0, 1}, Pointers: []scenemodel.GLBPointerChannel{
		{Target: &scenemodel.GLBPointerTarget{MaterialID: &id, Path: "pbrMetallicRoughness/baseColorFactor"}, Values: slices.Concat(base[:], base[:])},
		{Target: &scenemodel.GLBPointerTarget{MaterialID: &id, Path: "emissiveFactor"}, Values: []float32{0, 0, 0, 1, 1, 1}},
	}}}})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	lin := func(hex ...uint8) (c [3]float64) {
		for i := range c {
			c[i] = float64(render3d.SRGBToLinearChannel(float32(hex[i]) / 255))
		}
		return c
	}
	stone := lin(0xc0, 0xa0, 0x80)
	// modulate and selfModulate multiply in sRGB.
	both := func(v float32) float64 { return float64(render3d.SRGBToLinearChannel(v)) }
	half := float32(0x80) / 255
	colors := map[string][3]float64{
		"plain": {1, 1, 1}, "green": lin(0x3a, 0x6b, 0x35), "moss": lin(0x3a, 0x6b, 0x35), "black": {},
		"parent": {both(half), both(half * half), both(half)}, "child": {both(half), both(half), 1},
	}
	material := map[string]int{}
	for _, n := range doc.Nodes {
		if _, ok := colors[n.Name]; ok && n.Mesh >= 0 {
			material[n.Name] = doc.Meshes[n.Mesh].Primitives[0].Material
		}
	}
	if len(material) != len(colors) {
		t.Fatalf("meshes of %v, want all of %v", material, colors)
	}
	for name, c := range colors {
		f := doc.Materials[material[name]].BaseColorFactor
		got := [3]float32{f.X, f.Y, f.Z}
		for i := range c {
			if !(math.Abs(float64(got[i])-stone[i]*c[i]) < 1e-5) {
				t.Errorf("%s has the base color %v, want %v in the color %v", name, got, stone, c)
				break
			}
		}
	}
	if material["green"] != material["moss"] {
		t.Error("two objects of one color and material have a material each")
	}
	if report.Materials != 5 || report.MaterialIndex[id] != material["plain"] {
		t.Errorf("%d materials, of which the report names %d, want 5 and %d, the one without a color", report.Materials, report.MaterialIndex[id], material["plain"])
	}
	if name := doc.Materials[material["green"]].Name; name != doc.Materials[material["plain"]].Name+"_3a6b35" {
		t.Errorf("the green material is called %q", name)
	}
	if n := len(doc.Animations[0].Pointers); n != 10 {
		t.Errorf("%d tracks, want both tracks on each of the 5 materials", n)
	}

	// A file without colors has nothing of this.
	plain := objectColorScene(t, "      - {id: plain, mesh: box, material: stone.material.yaml}\n")
	white := objectColorScene(t, "      - {id: plain, mesh: box, material: stone.material.yaml, tint: \"#ffffff\"}\n")
	if !bytes.Equal(exportBytes(t, plain, scenemodel.ExportOptions{}), exportBytes(t, white, scenemodel.ExportOptions{})) {
		t.Error("a white tint changes the file")
	}
}

// TestExportUSDZObjectColor checks that the USDZ export gives each object color a material of its own as well.
func TestExportUSDZObjectColor(t *testing.T) {
	var buf bytes.Buffer
	if err := scenemodel.ExportUSDZ(objectColorScene(t, objectColorObjects), &buf, scenemodel.USDZExportOptions{}); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.File[0].Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	usda, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(string(usda), "def Material "); n != 5 {
		t.Errorf("%d materials, want 5", n)
	}
	if !strings.Contains(string(usda), "_3a6b35\"") {
		t.Error("no material is named for its green")
	}
}
