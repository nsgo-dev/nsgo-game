package sceneformat_test

import (
	"image"
	"image/color"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

type meshImageResolver map[string]core.ImageSource

func (r meshImageResolver) Atlas(name string) (*sprite.Atlas, error) {
	return nil, nil
}

func (r meshImageResolver) Image(path string) (core.ImageSource, error) {
	if src, ok := r[path]; ok {
		return src, nil
	}
	return core.ImageSource{URI: path}, nil
}

func TestMesh2DParseRoundTripBuildDrawAndDeps(t *testing.T) {
	raw := []byte(`version: 1
name: MeshScene
virtualWidth: 200
virtualHeight: 160
layers:
  - name: world
    objects:
      - id: terrain
        x: 10
        y: 12
        z: 1
        components:
          polygon2d:
            color: "#ffffff"
            invert: false
            invertBorder: 100
            points: [[0, 0], [80, 0], [80, 20], [30, 20], [30, 60], [0, 60]]
            texture: textures/stone.png
            textureOffsetX: 4
            textureOffsetY: 2
            textureRotation: 0.25
            textureScale: 1
            version: 1
            vertexColors:
              - "#aaffaa"
              - "#aaffaa"
              - "#8899aa"
              - "#8899aa"
              - "#667788"
              - "#667788"
      - id: rope
        x: 20
        y: 90
        z: 5
        components:
          line2d:
            beginCap: round
            closed: false
            color: "#ffffff"
            endCap: box
            gradient:
              - "0:#ffdd88"
              - "1:#aa6633"
            joint: round
            miterLimit: 2
            points: [[0, 0], [60, 15], [140, -10]]
            roundPrecision: 6
            texture: textures/rope.png
            textureMode: tile
            version: 1
            width: 12
            widthCurve: [[0, 0.8], [0.5, 1.2], [1, 0.8]]
`)

	reg := sceneformat.Mesh2DComponentRegistry()
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	// Deterministic lossless round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v", err)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(enc1) != string(enc2) {
		t.Fatalf("round-trip YAML mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}

	// Dependencies must report both texture images.
	deps, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	wantDeps := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyImage, Path: "textures/rope.png"},
		{Kind: sceneformat.DependencyImage, Path: "textures/stone.png"},
	}
	if len(deps) != len(wantDeps) || deps[0] != wantDeps[0] || deps[1] != wantDeps[1] {
		t.Fatalf("Dependencies = %+v, want %+v", deps, wantDeps)
	}

	// Build with pixel-backed ImageResolver and render through BuiltScene.Draw.
	makeTex := func(c color.RGBA) core.ImageSource {
		img := image.NewRGBA(image.Rect(0, 0, 16, 16))
		for y := range 16 {
			for x := range 16 {
				img.SetRGBA(x, y, c)
			}
		}
		return core.ImageSource{Pixels: img, Size: core.Size{Width: 16, Height: 16}}
	}
	res := meshImageResolver{
		"textures/stone.png": makeTex(color.RGBA{R: 160, G: 160, B: 160, A: 255}),
		"textures/rope.png":  makeTex(color.RGBA{R: 220, G: 180, B: 120, A: 255}),
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	terrainObj := built.Object("terrain")
	if terrainObj == nil || terrainObj.Polygon == nil {
		t.Fatalf("terrain BuiltObject.Polygon is nil")
	}
	ropeObj := built.Object("rope")
	if ropeObj == nil || ropeObj.Line == nil {
		t.Fatalf("rope BuiltObject.Line is nil")
	}
	if ropeObj.Line.Joint != sprite.LineJointRound || ropeObj.Line.BeginCap != sprite.LineCapRound || ropeObj.Line.EndCap != sprite.LineCapBox || ropeObj.Line.TextureMode != sprite.LineTextureTile {
		t.Fatalf("unexpected rope fields: %+v", ropeObj.Line)
	}
	if len(built.Layers[0].Lines) != 1 || len(built.Layers[0].Polygons) != 1 {
		t.Fatalf("layer Lines=%d Polygons=%d, want 1 and 1", len(built.Layers[0].Lines), len(built.Layers[0].Polygons))
	}

	d := core.NewDrawing(nil)
	built.Draw(d)
	img := gametest.RenderOps(200, 160, d)
	// Terrain is placed at (10, 12), spanning [10..90, 12..32] on top bar.
	if got := img.RGBAAt(20, 20); got.A == 0 {
		t.Fatalf("expected non-transparent terrain pixel at (20, 20), got %v", got)
	}
	// Rope is placed at (20, 90), passing through (20, 90) -> (80, 105).
	if got := img.RGBAAt(50, 97); got.A == 0 {
		t.Fatalf("expected non-transparent rope pixel at (50, 97), got %v", got)
	}
}

func TestMesh2DDrawablesSurviveRuntimeInsertAndFree(t *testing.T) {
	reg := sceneformat.Mesh2DComponentRegistry()
	base := []byte(`version: 1
name: Base
virtualWidth: 120
virtualHeight: 80
layers:
  - name: main
    objects:
      - id: floor
        z: 10
        components:
          polygon2d:
            version: 1
            points: [[0, 40], [120, 40], [120, 80], [0, 80]]
`)
	doc, err := sceneformat.ParseWith(base, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith base: %v", err)
	}
	res := meshImageResolver{}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	layer := built.Layer("main")
	if len(layer.Polygons) != 1 || len(layer.Lines) != 0 {
		t.Fatalf("base layer Lines=%d Polygons=%d, want 0 and 1", len(layer.Lines), len(layer.Polygons))
	}

	// A runtime line below the polygon's Z forces the layer to rebuild its
	// drawables, which must keep the polygon and place the new line first.
	lineDoc, err := sceneformat.ParseWith([]byte(`version: 1
name: Line
layers:
  - name: main
    objects:
      - id: wire
        z: 0
        components:
          line2d:
            version: 1
            points: [[0, 20], [120, 20]]
            width: 6
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith line: %v", err)
	}
	inst, err := built.Instantiate(lineDoc, res, sceneformat.InstanceOptions{Layer: "main", Prefix: "rt"})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if len(layer.Lines) != 1 || len(layer.Polygons) != 1 {
		t.Fatalf("after insert Lines=%d Polygons=%d, want 1 and 1", len(layer.Lines), len(layer.Polygons))
	}
	built.Draw(core.NewDrawing(nil))

	if !built.Free(inst.Root.ID) {
		t.Fatal("Free returned false for a live instance")
	}
	if len(layer.Lines) != 0 || len(layer.Polygons) != 1 {
		t.Fatalf("after free Lines=%d Polygons=%d, want 0 and 1", len(layer.Lines), len(layer.Polygons))
	}
	built.Draw(core.NewDrawing(nil))
}

func TestMesh2DValidationRefusesInvalidFields(t *testing.T) {
	reg := sceneformat.Mesh2DComponentRegistry()

	// Unknown field refused by ComponentRegistry.
	unknownYAML := []byte(`version: 1
name: Bad
layers:
  - name: world
    objects:
      - id: bad
        components:
          line2d:
            version: 1
            points: [[0, 0], [10, 0]]
            bogusField: 123
`)
	if _, err := sceneformat.ParseWith(unknownYAML, sceneformat.ParseOptions{Components: reg}); err == nil {
		t.Fatal("expected unknown field in line2d to fail ParseWith")
	}

	// Bad gradient stop refused on ExtractLine2D / Build.
	cases := []struct {
		name string
		obj  sceneformat.ObjectDoc
	}{
		{
			name: "bad_line_gradient",
			obj: sceneformat.ObjectDoc{
				ID: "l1",
				Components: map[string]any{
					sceneformat.Line2DComponentName: map[string]any{
						"version":  1,
						"points":   [][2]float64{{0, 0}, {10, 0}},
						"gradient": []string{"not-a-stop"},
					},
				},
			},
		},
		{
			name: "bad_line_widthCurve_t_range",
			obj: sceneformat.ObjectDoc{
				ID: "l2",
				Components: map[string]any{
					sceneformat.Line2DComponentName: map[string]any{
						"version":    1,
						"points":     [][2]float64{{0, 0}, {10, 0}},
						"widthCurve": [][2]float64{{1.5, 1.0}},
					},
				},
			},
		},
		{
			name: "bad_line_texture_path",
			obj: sceneformat.ObjectDoc{
				ID: "l3",
				Components: map[string]any{
					sceneformat.Line2DComponentName: map[string]any{
						"version": 1,
						"points":  [][2]float64{{0, 0}, {10, 0}},
						"texture": "../escape.png",
					},
				},
			},
		},
		{
			name: "bad_poly_uv_length",
			obj: sceneformat.ObjectDoc{
				ID: "p1",
				Components: map[string]any{
					sceneformat.Polygon2DComponentName: map[string]any{
						"version": 1,
						"points":  [][2]float64{{0, 0}, {10, 0}, {10, 10}},
						"uv":      [][2]float64{{0, 0}, {10, 0}},
					},
				},
			},
		},
		{
			name: "bad_poly_vertex_color",
			obj: sceneformat.ObjectDoc{
				ID: "p2",
				Components: map[string]any{
					sceneformat.Polygon2DComponentName: map[string]any{
						"version":      1,
						"points":       [][2]float64{{0, 0}, {10, 0}, {10, 10}},
						"vertexColors": []string{"not-a-color"},
					},
				},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 1,
				Name:    "Bad",
				Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{tc.obj}}},
			}
			if _, err := sceneformat.Build(doc, nil); err == nil {
				t.Fatalf("expected Build error for %s", tc.name)
			}
		})
	}

	// Dependencies must also refuse path-traversal texture paths.
	escapeDoc := &sceneformat.SceneDoc{
		Version: 1,
		Name:    "BadDeps",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "p",
				Components: map[string]any{
					sceneformat.Polygon2DComponentName: map[string]any{
						"version": 1,
						"points":  [][2]float64{{0, 0}, {10, 0}, {10, 10}},
						"texture": "../escape.png",
					},
				},
			}},
		}},
	}
	if _, err := sceneformat.Dependencies(escapeDoc, nil); err == nil {
		t.Fatal("expected Dependencies to refuse path-traversal texture")
	}
}

func TestSceneSchemaIncludesMesh2DComponents(t *testing.T) {
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	comps := s.Definitions["Components"]
	if comps == nil {
		t.Fatal("missing Components definition")
	}
	if comps.Property(sceneformat.Line2DComponentName) == nil {
		t.Fatal("SceneSchema(nil) missing line2d property")
	}
	if comps.Property(sceneformat.Polygon2DComponentName) == nil {
		t.Fatal("SceneSchema(nil) missing polygon2d property")
	}
}
