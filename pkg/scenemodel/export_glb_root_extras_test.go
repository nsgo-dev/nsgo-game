package scenemodel_test

import (
	"bytes"
	"encoding/json"
	"image"
	"image/color"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const rootExtrasSceneYAML = `version: 4
layers:
  - name: main
    objects:
      - id: crate
        mesh: box
`

// TestExportGLBRootAndAssetExtras verifies that ExportOptions.Extras, AssetExtras and Copyright are written as the root's extras and the asset's extras and copyright, which gltf.Load reads back, and that JSON null and empty values write the same bytes as the export without them.
func TestExportGLBRootAndAssetExtras(t *testing.T) {
	built := buildKeepScene(t, rootExtrasSceneYAML)
	data := exportBytes(t, built, scenemodel.ExportOptions{
		Extras:      json.RawMessage(`{"a": 1}`),
		AssetExtras: json.RawMessage(`{"unit":"m"}`),
		Copyright:   "CC0 Example Studio",
	})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if got := compactJSON(t, doc.Extras); got != `{"a":1}` {
		t.Fatalf("Document.Extras = %s, want {\"a\":1}", got)
	}
	if got := compactJSON(t, doc.Asset.Extras); got != `{"unit":"m"}` {
		t.Fatalf("Asset.Extras = %s, want {\"unit\":\"m\"}", got)
	}
	if doc.Asset.Copyright != "CC0 Example Studio" {
		t.Fatalf("Asset.Copyright = %q, want %q", doc.Asset.Copyright, "CC0 Example Studio")
	}
	if doc.Asset.Generator != "nsgo-dev/game scenemodel" || doc.Asset.Version != "2.0" {
		t.Fatalf("asset generator %q version %q changed", doc.Asset.Generator, doc.Asset.Version)
	}

	plain := exportBytes(t, built, scenemodel.ExportOptions{})
	for _, opts := range []scenemodel.ExportOptions{
		{Extras: json.RawMessage(`null`), AssetExtras: json.RawMessage(" null ")},
		{Extras: json.RawMessage{}, AssetExtras: json.RawMessage{}},
	} {
		got := exportBytes(t, built, opts)
		if bytes.Contains(got, []byte(`"extras":null`)) {
			t.Fatalf("%q/%q: export writes \"extras\":null", opts.Extras, opts.AssetExtras)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("%q/%q: null or empty extras change the exported bytes", opts.Extras, opts.AssetExtras)
		}
	}
	raw := parseExportedGLBJSON(t, plain)
	if _, ok := raw["extras"]; ok {
		t.Fatal("export without Extras writes root extras")
	}
	asset := raw["asset"].(map[string]any)
	if len(asset) != 2 {
		t.Fatalf("asset without AssetExtras or Copyright = %v, want version and generator only", asset)
	}
}

// TestExportGLBRootExtrasRoundTrip verifies that a GLB's root and asset extras and copyright survive two rounds of Load, Build and ExportGLB when the caller passes the loaded document's values through ExportOptions, with the root extras and the asset written as the seed wrote them.
func TestExportGLBRootExtrasRoundTrip(t *testing.T) {
	seed := exportBytes(t, buildKeepScene(t, rootExtrasSceneYAML), scenemodel.ExportOptions{
		Extras:      json.RawMessage(`{"manifest":{"parts":["head","torso"]},"version":3}`),
		AssetExtras: json.RawMessage(`{"unit":"m","tool":"kiln"}`),
		Copyright:   "Example",
	})
	seedRaw := parseExportedGLBJSON(t, seed)
	sceneDoc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: m\n        model: models/model.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	data := seed
	for round := 1; round <= 2; round++ {
		doc, err := gltf.Load(data, nil)
		if err != nil {
			t.Fatalf("round %d: gltf.Load: %v", round, err)
		}
		built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/model.glb": doc})
		if err != nil {
			t.Fatalf("round %d: Build: %v", round, err)
		}
		data = exportBytes(t, built, scenemodel.ExportOptions{Extras: doc.Extras, AssetExtras: doc.Asset.Extras, Copyright: doc.Asset.Copyright})
		raw := parseExportedGLBJSON(t, data)
		for _, key := range []string{"extras", "asset"} {
			if !reflect.DeepEqual(raw[key], seedRaw[key]) {
				t.Fatalf("round %d: %s = %v, want %v", round, key, raw[key], seedRaw[key])
			}
		}
	}
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if got, want := compactJSON(t, doc.Extras), `{"manifest":{"parts":["head","torso"]},"version":3}`; got != want {
		t.Fatalf("Document.Extras = %s, want %s", got, want)
	}
	if got, want := compactJSON(t, doc.Asset.Extras), `{"unit":"m","tool":"kiln"}`; got != want {
		t.Fatalf("Asset.Extras = %s, want %s", got, want)
	}
	if doc.Asset.Copyright != "Example" {
		t.Fatalf("Asset.Copyright = %q, want Example", doc.Asset.Copyright)
	}
}

// TestExportGLBRootExtrasErrors verifies that root and asset extras that are not valid JSON are errors.
func TestExportGLBRootExtrasErrors(t *testing.T) {
	built := buildKeepScene(t, rootExtrasSceneYAML)
	for _, tc := range []struct {
		name string
		opts scenemodel.ExportOptions
		want string
	}{
		{"root", scenemodel.ExportOptions{Extras: json.RawMessage(`{`)}, "root extras are not valid JSON"},
		{"asset", scenemodel.ExportOptions{AssetExtras: json.RawMessage(`{"unit":}`)}, "asset extras are not valid JSON"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			err := scenemodel.ExportGLB(built, &buf, tc.opts)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ExportGLB error = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

// TestTextureSourceName verifies that Texture.SourceName returns a glTF texture's source image name, empty for an unnamed image and for a texture that does not come from glTF, while Name keeps Build's debug label.
func TestTextureSourceName(t *testing.T) {
	solid := func(c color.NRGBA) image.Image {
		img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
		for i := 0; i < len(img.Pix); i += 4 {
			img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = c.R, c.G, c.B, c.A
		}
		return img
	}
	tri := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	drawable := func(node string, id uint32, tex *scenemodel.Texture) *scenemodel.Drawable {
		return &scenemodel.Drawable{
			Node:   scene3d.NewNode(node),
			Object: node,
			Parts: []scenemodel.Part{{
				Mesh:       tri,
				MeshID:     1,
				MaterialID: id,
				Material:   scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, Roughness: 1, BaseColorTexture: tex},
			}},
		}
	}
	plainTex := &scenemodel.Texture{Name: "wood", Image: solid(color.NRGBA{R: 200, G: 120, B: 40, A: 255})}
	seed := &scenemodel.Built{Drawables: []*scenemodel.Drawable{
		drawable("named", 1, plainTex),
		drawable("unnamed", 2, &scenemodel.Texture{Image: solid(color.NRGBA{R: 40, G: 200, B: 40, A: 255})}),
	}}
	if got := plainTex.SourceName(); got != "" {
		t.Fatalf("SourceName of a texture not from glTF = %q, want empty", got)
	}
	data := exportBytes(t, seed, scenemodel.ExportOptions{})
	doc, err := gltf.Load(data, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(doc.Images) != 2 || doc.Images[0].Name != "wood" || doc.Images[1].Name != "" {
		t.Fatalf("seed images = %+v, want wood and unnamed", doc.Images)
	}
	sceneDoc, err := sceneformat.Parse([]byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: m\n        model: models/model.glb\n"))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewScene().Root(), docMapResolver{"models/model.glb": doc})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	want := map[string][2]string{"named": {"image 0 (wood)", "wood"}, "unnamed": {"image 1", ""}}
	seen := 0
	for _, d := range built.Drawables {
		w, ok := want[d.Node.Name]
		if !ok {
			continue
		}
		tex := d.Parts[0].Material.BaseColorTexture
		if tex == nil {
			t.Fatalf("%s: no base color texture", d.Node.Name)
		}
		if tex.Name != w[0] || tex.SourceName() != w[1] {
			t.Fatalf("%s: Name %q SourceName %q, want %q and %q", d.Node.Name, tex.Name, tex.SourceName(), w[0], w[1])
		}
		seen++
	}
	if seen != len(want) {
		t.Fatalf("found %d of %d textured drawables", seen, len(want))
	}
}
