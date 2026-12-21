package sceneformat_test

import (
	"errors"
	"fmt"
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

func TestMesh2DHolesDashTextureOffsetAntialiasedRoundTripAndHitTest(t *testing.T) {
	raw := []byte(`version: 1
name: MeshFeatures
virtualWidth: 220
virtualHeight: 160
layers:
  - name: world
    objects:
      - id: arena
        x: 0
        y: 0
        z: 1
        components:
          polygon2d:
            color: "#33aa66"
            holes:
              - [[25, 25], [65, 25], [65, 65], [25, 65]]
              - [[95, 25], [135, 25], [135, 65], [95, 65]]
            points: [[10, 10], [160, 10], [160, 80], [10, 80]]
            version: 1
      - id: dashed_wire
        x: 0
        y: 110
        z: 2
        components:
          line2d:
            antialiased: true
            beginCap: none
            color: "#ffffff"
            dash: [20, 20]
            dashOffset: 0
            endCap: none
            points: [[10, 0], [110, 0]]
            textureOffset: 6
            version: 1
            width: 10
`)

	reg := sceneformat.Mesh2DComponentRegistry()
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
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

	built, err := sceneformat.Build(doc2, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	arena := built.Object("arena")
	if arena == nil || arena.Polygon == nil || len(arena.Polygon.Holes) != 2 {
		t.Fatalf("arena Polygon holes = %v, want 2", arena)
	}
	wire := built.Object("dashed_wire")
	if wire == nil || wire.Line == nil || len(wire.Line.Dash) != 2 || !wire.Line.Antialiased || wire.Line.TextureOffset != 6 {
		t.Fatalf("dashed_wire Line = %+v", wire.Line)
	}

	// Render and verify hole interiors and dash gaps are transparent.
	d := core.NewDrawing(nil)
	built.Draw(d)
	img := gametest.RenderOps(220, 160, d)
	if got := img.RGBAAt(45, 45); got.A != 0 {
		t.Fatalf("hole 1 center pixel = %v, want transparent", got)
	}
	if got := img.RGBAAt(115, 45); got.A != 0 {
		t.Fatalf("hole 2 center pixel = %v, want transparent", got)
	}
	if got := img.RGBAAt(80, 45); got.A != 255 {
		t.Fatalf("solid pillar between holes = %v, want opaque", got)
	}
	if got := img.RGBAAt(20, 110); got.A != 255 {
		t.Fatalf("dash segment pixel = %v, want opaque", got)
	}
	if got := img.RGBAAt(40, 110); got.A != 0 {
		t.Fatalf("dash gap pixel = %v, want transparent", got)
	}

	// HitTest must exclude polygon2d holes, line2d dash gaps, and AA outer fringe.
	if hit := built.HitTest(80, 45); hit == nil || hit.ID != "arena" {
		t.Fatalf("HitTest on solid polygon2d = %v, want arena", hit)
	}
	if hit := built.HitTest(45, 45); hit != nil {
		t.Fatalf("HitTest inside hole 1 = %v, want nil", hit.ID)
	}
	if hit := built.HitTest(115, 45); hit != nil {
		t.Fatalf("HitTest inside hole 2 = %v, want nil", hit.ID)
	}
	if hit := built.HitTest(20, 110); hit == nil || hit.ID != "dashed_wire" {
		t.Fatalf("HitTest on dash = %v, want dashed_wire", hit)
	}
	if hit := built.HitTest(40, 110); hit != nil {
		t.Fatalf("HitTest in dash gap = %v, want nil", hit.ID)
	}
	// Core line spans y in [105, 115]; y=115.6 lies inside the 1px AA fringe and must not hit.
	if hit := built.HitTest(20, 115.6); hit != nil {
		t.Fatalf("HitTest in AA outer fringe = %v, want nil", hit.ID)
	}
}

func TestMesh2DRefusesInvalidDashAndHoles(t *testing.T) {
	reg := sceneformat.Mesh2DComponentRegistry()
	badYAMLs := []struct {
		name string
		raw  string
	}{
		{
			name: "negative_dash",
			raw: `version: 1
name: BadDashNeg
layers:
  - name: world
    objects:
      - id: l
        components:
          line2d:
            version: 1
            points: [[0, 0], [50, 0]]
            dash: [-4, 4]
`,
		},
		{
			name: "all_zero_dash",
			raw: `version: 1
name: BadDashZero
layers:
  - name: world
    objects:
      - id: l
        components:
          line2d:
            version: 1
            points: [[0, 0], [50, 0]]
            dash: [0, 0]
`,
		},
		{
			name: "short_hole_ring",
			raw: `version: 1
name: BadHoleShort
layers:
  - name: world
    objects:
      - id: p
        components:
          polygon2d:
            version: 1
            points: [[0, 0], [50, 0], [50, 50], [0, 50]]
            holes:
              - [[10, 10], [20, 10]]
`,
		},
	}
	for _, tc := range badYAMLs {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.ParseWith([]byte(tc.raw), sceneformat.ParseOptions{Components: reg}); err == nil {
				t.Fatalf("%s: expected ParseWith error, got nil", tc.name)
			}
		})
	}
}

func TestMesh2DDocCloneDeepCopiesHolesAndDash(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 1,
		Name:    "CloneMesh2D",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "arena",
					Components: map[string]any{
						sceneformat.Polygon2DComponentName: map[string]any{
							"version": 1,
							"points":  [][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}},
							"holes":   [][][2]float64{{{20, 20}, {40, 20}, {40, 40}, {20, 40}}},
						},
					},
				},
				{
					ID: "wire",
					Components: map[string]any{
						sceneformat.Line2DComponentName: map[string]any{
							"version": 1,
							"points":  [][2]float64{{0, 0}, {100, 0}},
							"dash":    []float64{12, 6},
						},
					},
				},
			},
		}},
	}

	cloned := doc.Clone()
	cHoles := cloned.Layers[0].Objects[0].Components[sceneformat.Polygon2DComponentName].(map[string]any)["holes"].([][][2]float64)
	cHoles[0][0] = [2]float64{99, 99}
	cDash := cloned.Layers[0].Objects[1].Components[sceneformat.Line2DComponentName].(map[string]any)["dash"].([]float64)
	cDash[0] = 999

	origHoles := doc.Layers[0].Objects[0].Components[sceneformat.Polygon2DComponentName].(map[string]any)["holes"].([][][2]float64)
	if origHoles[0][0] != ([2]float64{20, 20}) {
		t.Fatalf("Clone aliased polygon2d.holes: orig=%v", origHoles)
	}
	origDash := doc.Layers[0].Objects[1].Components[sceneformat.Line2DComponentName].(map[string]any)["dash"].([]float64)
	if origDash[0] != 12 {
		t.Fatalf("Clone aliased line2d.dash: orig=%v", origDash)
	}
}

func buildMeshScene(t *testing.T, src string) *sceneformat.BuiltScene {
	t.Helper()
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{Components: sceneformat.Mesh2DComponentRegistry()})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, meshImageResolver{})
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return built
}

func renderMeshScene(built *sceneformat.BuiltScene, w, h int) *image.RGBA {
	d := core.NewDrawing(nil)
	built.Draw(d)
	return gametest.RenderOps(w, h, d)
}

func nearByte(got, want, tol uint8) bool {
	if got > want {
		return got-want <= tol
	}
	return want-got <= tol
}

func TestMesh2DHonorsLayerOpacityTintAndObjectModulate(t *testing.T) {
	built := buildMeshScene(t, `version: 4
name: Modulated
virtualWidth: 100
virtualHeight: 100
layers:
  - name: faded
    opacity: 0.5
    objects:
      - id: fadedPoly
        components:
          polygon2d:
            version: 1
            points: [[0, 0], [20, 0], [20, 20], [0, 20]]
      - id: fadedLine
        components:
          line2d:
            version: 1
            points: [[30, 10], [60, 10]]
            width: 12
  - name: tinted
    tint: "#ff0000"
    objects:
      - id: tintedPoly
        components:
          polygon2d:
            version: 1
            points: [[0, 30], [20, 30], [20, 50], [0, 50]]
      - id: tintedLine
        components:
          line2d:
            version: 1
            points: [[30, 40], [60, 40]]
            width: 12
  - name: plain
    objects:
      - id: modPoly
        modulate: "#00ff0080"
        components:
          polygon2d:
            version: 1
            points: [[0, 70], [20, 70], [20, 90], [0, 90]]
      - id: modLine
        selfModulate: "#0000ff"
        components:
          line2d:
            version: 1
            points: [[30, 80], [60, 80]]
            width: 12
`)
	img := renderMeshScene(built, 100, 100)
	for _, tc := range []struct {
		name       string
		x, y       int
		r, g, b, a uint8
	}{
		{"faded polygon2d", 10, 10, 255, 255, 255, 128},
		{"faded line2d", 45, 10, 255, 255, 255, 128},
		{"tinted polygon2d", 10, 40, 255, 0, 0, 255},
		{"tinted line2d", 45, 40, 255, 0, 0, 255},
		{"modulated polygon2d", 10, 80, 0, 255, 0, 128},
		{"self-modulated line2d", 45, 80, 0, 0, 255, 255},
	} {
		got := img.RGBAAt(tc.x, tc.y)
		// RGBAAt is premultiplied, so a half-transparent white reads about 128 on every channel.
		r, g, b := tc.r, tc.g, tc.b
		if tc.a < 255 {
			r, g, b = uint8(uint16(r)*uint16(tc.a)/255), uint8(uint16(g)*uint16(tc.a)/255), uint8(uint16(b)*uint16(tc.a)/255)
		}
		if !nearByte(got.R, r, 3) || !nearByte(got.G, g, 3) || !nearByte(got.B, b, 3) || !nearByte(got.A, tc.a, 3) {
			t.Errorf("%s at (%d, %d) = %v, want about {%d %d %d %d}", tc.name, tc.x, tc.y, got, r, g, b, tc.a)
		}
	}

	// The layer and object modulate apply only while drawing; the meshes keep their own Tint.
	for _, id := range []string{"fadedLine", "tintedLine", "modLine"} {
		if tint := built.Object(id).Line.Tint; tint != 0 {
			t.Errorf("%s Line.Tint = %#x after Draw, want 0", id, uint32(tint))
		}
	}
	for _, id := range []string{"fadedPoly", "tintedPoly", "modPoly"} {
		if tint := built.Object(id).Polygon.Tint; tint != 0 {
			t.Errorf("%s Polygon.Tint = %#x after Draw, want 0", id, uint32(tint))
		}
	}
}

func TestMesh2DTransparentBlackStaysTransparent(t *testing.T) {
	built := buildMeshScene(t, `version: 4
name: Transparent
virtualWidth: 100
virtualHeight: 60
layers:
  - name: world
    objects:
      - id: clearLine
        components:
          line2d:
            version: 1
            points: [[0, 10], [100, 10]]
            width: 12
            color: "#00000000"
      - id: fadeLine
        components:
          line2d:
            version: 1
            points: [[0, 30], [100, 30]]
            width: 12
            gradient: ["0:#ffffff", "1:#00000000"]
      - id: clearPoly
        components:
          polygon2d:
            version: 1
            points: [[0, 40], [20, 40], [20, 60], [0, 60]]
            color: "#00000000"
      - id: clearVertexPoly
        components:
          polygon2d:
            version: 1
            points: [[40, 40], [60, 40], [60, 60], [40, 60]]
            vertexColors: ["#00000000"]
`)
	img := renderMeshScene(built, 100, 60)
	for _, p := range []struct {
		name string
		x, y int
	}{
		{"line2d color #00000000", 50, 10},
		{"line2d gradient end #00000000", 99, 30},
		{"polygon2d color #00000000", 10, 50},
		{"polygon2d vertexColors #00000000", 50, 50},
	} {
		if got := img.RGBAAt(p.x, p.y); got.A > 8 {
			t.Errorf("%s at (%d, %d) = %v, want transparent", p.name, p.x, p.y, got)
		}
	}
	if got := img.RGBAAt(1, 30); got.A < 240 {
		t.Errorf("gradient start at (1, 30) = %v, want opaque white", got)
	}
	if got := img.RGBAAt(50, 30); !nearByte(got.A, 128, 6) {
		t.Errorf("gradient middle at (50, 30) = %v, want about half alpha", got)
	}
}

func meshLineDoc(field string, value any) *sceneformat.SceneDoc {
	line := map[string]any{
		"version": 1,
		"points":  [][2]float64{{0, 10}, {100, 10}},
		"width":   10.0,
	}
	line[field] = value
	return &sceneformat.SceneDoc{
		Version:       1,
		Name:          "Stops",
		VirtualWidth:  100,
		VirtualHeight: 20,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "line", Components: map[string]any{sceneformat.Line2DComponentName: line}}},
		}},
	}
}

func gradientStops(n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%g:#ff0000", float64(i)/float64(n-1))
	}
	return out
}

func TestMesh2DLongStopListsDrawOrFailWithFieldError(t *testing.T) {
	built, err := sceneformat.Build(meshLineDoc("gradient", gradientStops(2000)), nil)
	if err != nil {
		t.Fatalf("Build with 2000 gradient stops: %v", err)
	}
	if got := renderMeshScene(built, 100, 20).RGBAAt(50, 10); got.R < 240 || got.A < 240 {
		t.Fatalf("2000-stop gradient line at (50, 10) = %v, want opaque red", got)
	}

	curve := make([][2]float64, sprite.MaxLineStops+1)
	for i := range curve {
		curve[i] = [2]float64{float64(i) / float64(len(curve)-1), 1}
	}
	points := make([][2]float64, sprite.MaxMeshPoints+1)
	for i := range points {
		points[i] = [2]float64{float64(i), 0}
	}
	polyColors := make([]string, sprite.MaxMeshPoints+1)
	for i := range polyColors {
		polyColors[i] = "#ffffff"
	}
	polyDoc := func(field string, value any) *sceneformat.SceneDoc {
		poly := map[string]any{"version": 1, "points": [][2]float64{{0, 0}, {10, 0}, {10, 10}}}
		poly[field] = value
		return &sceneformat.SceneDoc{
			Version: 1,
			Name:    "Poly",
			Layers: []sceneformat.LayerDoc{{
				Name:    "world",
				Objects: []sceneformat.ObjectDoc{{ID: "poly", Components: map[string]any{sceneformat.Polygon2DComponentName: poly}}},
			}},
		}
	}
	for _, tc := range []struct {
		name      string
		doc       *sceneformat.SceneDoc
		component string
		field     string
	}{
		{"line gradient", meshLineDoc("gradient", gradientStops(sprite.MaxLineStops+1)), sceneformat.Line2DComponentName, "gradient"},
		{"line widthCurve", meshLineDoc("widthCurve", curve), sceneformat.Line2DComponentName, "widthCurve"},
		{"line points", meshLineDoc("points", points), sceneformat.Line2DComponentName, "points"},
		{"polygon points", polyDoc("points", points), sceneformat.Polygon2DComponentName, "points"},
		{"polygon uv", polyDoc("uv", points), sceneformat.Polygon2DComponentName, "uv"},
		{"polygon vertexColors", polyDoc("vertexColors", polyColors), sceneformat.Polygon2DComponentName, "vertexColors"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, check := range []struct {
				name string
				run  func() error
			}{
				{"Build", func() error { _, err := sceneformat.Build(tc.doc, nil); return err }},
				{"ValidateComponents", func() error { return sceneformat.ValidateComponents(tc.doc, sceneformat.Mesh2DComponentRegistry()) }},
			} {
				err := check.run()
				var ce *sceneformat.ComponentError
				if !errors.As(err, &ce) {
					t.Fatalf("%s error = %v, want a *ComponentError", check.name, err)
				}
				if ce.Component != tc.component || ce.Field != tc.field {
					t.Fatalf("%s ComponentError component %q field %q, want %q and %q (%v)", check.name, ce.Component, ce.Field, tc.component, tc.field, err)
				}
			}
		})
	}
}
