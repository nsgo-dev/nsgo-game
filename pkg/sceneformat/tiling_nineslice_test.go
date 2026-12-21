package sceneformat_test

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

type spriteCompResolver struct {
	atlases map[string]*sprite.Atlas
	images  map[string]core.ImageSource
}

func (r spriteCompResolver) Atlas(name string) (*sprite.Atlas, error) {
	if a, ok := r.atlases[name]; ok {
		return a, nil
	}
	return nil, fmt.Errorf("atlas %q not found", name)
}

func (r spriteCompResolver) Image(path string) (core.ImageSource, error) {
	if img, ok := r.images[path]; ok {
		return img, nil
	}
	return core.ImageSource{URI: path}, nil
}

func solidImageSource(w, h int, c color.RGBA) core.ImageSource {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetRGBA(x, y, c)
		}
	}
	return core.ImageSource{Pixels: img, Size: core.Size{Width: core.Points(w), Height: core.Points(h)}}
}

func makeSceneTestAtlas() *sprite.Atlas {
	// 32x32 atlas with magenta sentinel everywhere except:
	// - "water" at (4, 4, 8, 8) solid cyan
	// - "panel" at (16, 4, 12, 12) red 3px border + green 6x6 center
	// - "solid_red" at (4, 16, 8, 8) solid red
	// - "solid_blue" at (16, 16, 8, 8) solid blue
	img := image.NewRGBA(image.Rect(0, 0, 32, 32))
	sentinel := color.RGBA{R: 255, G: 0, B: 255, A: 255}
	for y := range 32 {
		for x := range 32 {
			img.SetRGBA(x, y, sentinel)
		}
	}
	cyan := color.RGBA{R: 30, G: 190, B: 230, A: 255}
	for y := range 8 {
		for x := range 8 {
			img.SetRGBA(4+x, 4+y, cyan)
		}
	}
	border := color.RGBA{R: 220, G: 40, B: 40, A: 255}
	center := color.RGBA{R: 40, G: 210, B: 60, A: 255}
	for y := range 12 {
		for x := range 12 {
			if x >= 3 && x < 9 && y >= 3 && y < 9 {
				img.SetRGBA(16+x, 4+y, center)
			} else {
				img.SetRGBA(16+x, 4+y, border)
			}
		}
	}
	red := color.RGBA{R: 220, G: 30, B: 30, A: 255}
	blue := color.RGBA{R: 30, G: 60, B: 230, A: 255}
	for y := range 8 {
		for x := range 8 {
			img.SetRGBA(4+x, 16+y, red)
			img.SetRGBA(16+x, 16+y, blue)
		}
	}
	return &sprite.Atlas{
		Image: core.ImageSource{Pixels: img, Size: core.Size{Width: 32, Height: 32}},
		Frames: map[string]sprite.Frame{
			"water":      {Name: "water", X: 4, Y: 4, W: 8, H: 8, Width: 8, Height: 8},
			"panel":      {Name: "panel", X: 16, Y: 4, W: 12, H: 12, Width: 12, Height: 12},
			"solid_red":  {Name: "solid_red", X: 4, Y: 16, W: 8, H: 8, Width: 8, Height: 8},
			"solid_blue": {Name: "solid_blue", X: 16, Y: 16, W: 8, H: 8, Width: 8, Height: 8},
		},
		Slices: map[string]sprite.Insets{
			"ui_panel": {Left: 3, Top: 3, Right: 3, Bottom: 3},
		},
	}
}

func TestTilingSpriteAndNineSliceParseRoundTripBuildDrawAndDeps(t *testing.T) {
	raw := []byte(`version: 1
name: SpriteCompsScene
virtualWidth: 160
virtualHeight: 120
layers:
  - name: world
    objects:
      - id: water_band
        x: 8
        y: 8
        z: 1
        components:
          tiling_sprite:
            alpha: 1
            atlas: sheet
            blend: sourceOver
            frame: water
            height: 24
            tileOffsetX: 3
            tileOffsetY: 2
            tileRotation: 0.25
            tileScaleX: 1.5
            tileScaleY: 1
            version: 1
            width: 48
      - id: brick_wall
        x: 64
        y: 8
        z: 2
        components:
          tiling_sprite:
            image: textures/brick.png
            height: 24
            tileOffsetX: 4
            tileScaleX: 1
            tileScaleY: 1
            tint: "#ffcc88"
            version: 1
            width: 32
      - id: inline_panel
        x: 8
        y: 48
        z: 3
        components:
          nineslice:
            alpha: 0.9
            blend: sourceOver
            bottom: 3
            height: 36
            hideCenter: false
            horizontalStretch: tile_fit
            image: ui/frame.png
            left: 3
            right: 3
            tileCenter: false
            top: 3
            version: 1
            verticalStretch: tile
            width: 48
      - id: atlas_panel
        x: 72
        y: 48
        z: 4
        components:
          nineslice:
            atlas: sheet
            frame: panel
            height: 30
            hideCenter: true
            horizontalStretch: tile_fit
            slice: ui_panel
            version: 1
            verticalStretch: tile_fit
            width: 36
`)

	reg := sceneformat.SpriteComponentRegistry()
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	// Deterministic lossless YAML round-trip.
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

	// Dependencies must include both atlases and images.
	deps, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	wantDeps := []sceneformat.Dependency{
		{Kind: sceneformat.DependencyAtlas, Path: "sheet"},
		{Kind: sceneformat.DependencyImage, Path: "textures/brick.png"},
		{Kind: sceneformat.DependencyImage, Path: "ui/frame.png"},
	}
	if len(deps) != len(wantDeps) {
		t.Fatalf("Dependencies = %+v, want %+v", deps, wantDeps)
	}
	for i := range wantDeps {
		if deps[i] != wantDeps[i] {
			t.Fatalf("Dependencies[%d] = %+v, want %+v", i, deps[i], wantDeps[i])
		}
	}

	res := spriteCompResolver{
		atlases: map[string]*sprite.Atlas{"sheet": makeSceneTestAtlas()},
		images: map[string]core.ImageSource{
			"textures/brick.png": solidImageSource(8, 8, color.RGBA{R: 180, G: 90, B: 60, A: 255}),
			"ui/frame.png":       solidImageSource(12, 12, color.RGBA{R: 200, G: 200, B: 220, A: 255}),
		},
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	waterObj := built.Object("water_band")
	if waterObj == nil || waterObj.TilingSprite == nil {
		t.Fatalf("water_band BuiltObject.TilingSprite is nil")
	}
	if waterObj.TilingSprite.Width != 48 || waterObj.TilingSprite.Height != 24 || waterObj.TilingSprite.TileScaleX != 1.5 {
		t.Fatalf("water_band TilingSprite = %+v", waterObj.TilingSprite)
	}

	atlasPanelObj := built.Object("atlas_panel")
	if atlasPanelObj == nil || atlasPanelObj.NineSlice == nil {
		t.Fatalf("atlas_panel BuiltObject.NineSlice is nil")
	}
	wantInsets := sprite.Insets{Left: 3, Top: 3, Right: 3, Bottom: 3}
	if atlasPanelObj.NineSlice.Insets != wantInsets || !atlasPanelObj.NineSlice.HideCenter ||
		atlasPanelObj.NineSlice.HorizontalStretch != sprite.StretchModeTileFit ||
		atlasPanelObj.NineSlice.VerticalStretch != sprite.StretchModeTileFit {
		t.Fatalf("atlas_panel NineSlice = %+v, want insets %+v", atlasPanelObj.NineSlice, wantInsets)
	}

	out, err := sceneformat.RenderBuilt(built, 160, 120)
	if err != nil {
		t.Fatalf("RenderBuilt: %v", err)
	}

	// Verify zero magenta sentinel bleed anywhere in the rendered scene.
	for y := range 120 {
		for x := range 160 {
			c := out.RGBAAt(x, y)
			if c.R > 200 && c.G < 20 && c.B > 200 {
				t.Fatalf("atlas neighbor bleed at (%d, %d): %v", x, y, c)
			}
		}
	}
	// Verify water_band rendered cyan inside [8..56) x [8..32).
	if got := out.RGBAAt(20, 16); got.B < 200 || got.G < 160 {
		t.Fatalf("water_band pixel (20,16) = %v, want cyan", got)
	}
	// Verify atlas_panel HideCenter left interior background untouched while drawing red border.
	bg := out.RGBAAt(150, 110)
	if got := out.RGBAAt(90, 62); got != bg {
		t.Fatalf("atlas_panel hidden center (90,62) = %v, want bg %v", got, bg)
	}
	if got := out.RGBAAt(73, 49); got.R < 200 {
		t.Fatalf("atlas_panel border corner (73,49) = %v, want red border", got)
	}
}

func TestTilingSpriteAndNineSliceZOrderInterleaving(t *testing.T) {
	// Place overlapping Sprite (Z=1, red), tiling_sprite (Z=2, cyan), nineslice (Z=3, green center),
	// and Sprite (Z=4, blue) over (10, 10) .. (30, 30) and verify exact draw order.
	raw := []byte(`version: 1
name: ZOrder
virtualWidth: 40
virtualHeight: 40
layers:
  - name: main
    objects:
      - id: top_blue
        x: 10
        y: 10
        scaleX: 2.5
        scaleY: 2.5
        z: 4
        sprite: {atlas: sheet, frame: solid_blue}
      - id: mid_nineslice
        x: 10
        y: 10
        z: 3
        components:
          nineslice:
            atlas: sheet
            frame: panel
            slice: ui_panel
            width: 20
            height: 20
            version: 1
      - id: low_tiling
        x: 10
        y: 10
        z: 2
        components:
          tiling_sprite:
            atlas: sheet
            frame: water
            width: 20
            height: 20
            version: 1
      - id: bottom_red
        x: 10
        y: 10
        scaleX: 2.5
        scaleY: 2.5
        z: 1
        sprite: {atlas: sheet, frame: solid_red}
`)
	reg := sceneformat.SpriteComponentRegistry()
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	res := spriteCompResolver{atlases: map[string]*sprite.Atlas{"sheet": makeSceneTestAtlas()}}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Z=4 (blue) is topmost.
	img1, err := sceneformat.RenderBuilt(built, 40, 40)
	if err != nil {
		t.Fatalf("RenderBuilt 1: %v", err)
	}
	if c := img1.RGBAAt(20, 20); c.B < 200 || c.R > 60 {
		t.Fatalf("Z=4 top pixel = %v, want blue", c)
	}

	// Hide Z=4 -> Z=3 (nineslice green center) wins.
	built.Object("top_blue").Hidden = true
	built.Object("top_blue").Sync()
	img2, err := sceneformat.RenderBuilt(built, 40, 40)
	if err != nil {
		t.Fatalf("RenderBuilt 2: %v", err)
	}
	if c := img2.RGBAAt(20, 20); c.G < 180 || c.B > 80 {
		t.Fatalf("Z=3 top pixel = %v, want green nineslice center", c)
	}

	// Hide Z=3 -> Z=2 (tiling_sprite cyan) wins.
	built.Object("mid_nineslice").Hidden = true
	built.Object("mid_nineslice").Sync()
	img3, err := sceneformat.RenderBuilt(built, 40, 40)
	if err != nil {
		t.Fatalf("RenderBuilt 3: %v", err)
	}
	if c := img3.RGBAAt(20, 20); c.B < 200 || c.G < 160 {
		t.Fatalf("Z=2 top pixel = %v, want cyan tiling_sprite", c)
	}

	// Hide Z=2 -> Z=1 (bottom_red sprite) wins.
	built.Object("low_tiling").Hidden = true
	built.Object("low_tiling").Sync()
	img4, err := sceneformat.RenderBuilt(built, 40, 40)
	if err != nil {
		t.Fatalf("RenderBuilt 4: %v", err)
	}
	if c := img4.RGBAAt(20, 20); c.R < 200 || c.G > 60 {
		t.Fatalf("Z=1 top pixel = %v, want red sprite", c)
	}
}

func TestTilingSpriteAndNineSliceStrictValidationAndLineColErrors(t *testing.T) {
	reg := sceneformat.SpriteComponentRegistry()

	parseErrCases := []struct {
		name     string
		yaml     string
		wantLine int
		wantSub  string
	}{
		{
			name:     "tiling_unknown_field",
			yaml:     "version: 1\nlayers:\n  - name: l\n    objects:\n      - id: o\n        components:\n          tiling_sprite:\n            bogusField: 1\n",
			wantLine: 8,
			wantSub:  "unknown field",
		},
		{
			name:     "tiling_zero_tileScaleX",
			yaml:     "version: 1\nlayers:\n  - name: l\n    objects:\n      - id: o\n        components:\n          tiling_sprite:\n            tileScaleX: 0\n",
			wantLine: 8,
			wantSub:  "greater than 0",
		},
		{
			name:     "tiling_invalid_tint",
			yaml:     "version: 1\nlayers:\n  - name: l\n    objects:\n      - id: o\n        components:\n          tiling_sprite:\n            tint: not-a-color\n",
			wantLine: 8,
			wantSub:  "invalid color",
		},
		{
			name:     "tiling_bad_image_path",
			yaml:     "version: 1\nlayers:\n  - name: l\n    objects:\n      - id: o\n        components:\n          tiling_sprite:\n            image: ../escape.png\n",
			wantLine: 8,
			wantSub:  "relative to the project root",
		},
		{
			name:     "nineslice_unknown_field",
			yaml:     "version: 1\nlayers:\n  - name: l\n    objects:\n      - id: o\n        components:\n          nineslice:\n            nope: true\n",
			wantLine: 8,
			wantSub:  "unknown field",
		},
		{
			name:     "nineslice_invalid_stretch_enum",
			yaml:     "version: 1\nlayers:\n  - name: l\n    objects:\n      - id: o\n        components:\n          nineslice:\n            horizontalStretch: mirror\n",
			wantLine: 8,
			wantSub:  "must be one of",
		},
		{
			name:     "nineslice_negative_left",
			yaml:     "version: 1\nlayers:\n  - name: l\n    objects:\n      - id: o\n        components:\n          nineslice:\n            left: -2\n",
			wantLine: 8,
			wantSub:  "below the minimum",
		},
	}

	for _, tc := range parseErrCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{File: "test.scene.yaml", Components: reg})
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) {
				t.Fatalf("expected *ComponentError, got %T: %v", err, err)
			}
			if ce.Line != tc.wantLine || ce.Column <= 0 {
				t.Fatalf("got position %d:%d, want line %d col > 0 (%v)", ce.Line, ce.Column, tc.wantLine, err)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.wantSub)
			}
		})
	}

	// Semantic Build validation errors.
	res := spriteCompResolver{atlases: map[string]*sprite.Atlas{"sheet": makeSceneTestAtlas()}}
	buildErrCases := []struct {
		name  string
		comps map[string]any
		want  string
	}{
		{
			name:  "tiling_image_and_atlas",
			comps: map[string]any{"tiling_sprite": map[string]any{"image": "a.png", "atlas": "sheet", "frame": "water"}},
			want:  "cannot combine",
		},
		{
			name:  "tiling_atlas_without_frame",
			comps: map[string]any{"tiling_sprite": map[string]any{"atlas": "sheet"}},
			want:  `without "frame"`,
		},
		{
			name:  "tiling_frame_without_atlas",
			comps: map[string]any{"tiling_sprite": map[string]any{"frame": "water"}},
			want:  `without "atlas"`,
		},
		{
			name:  "nineslice_slice_without_atlas",
			comps: map[string]any{"nineslice": map[string]any{"image": "a.png", "slice": "ui_panel"}},
			want:  `without "atlas"`,
		},
		{
			name:  "nineslice_slice_with_inline_left",
			comps: map[string]any{"nineslice": map[string]any{"atlas": "sheet", "frame": "panel", "slice": "ui_panel", "left": 4}},
			want:  `cannot combine "slice"`,
		},
		{
			name:  "nineslice_missing_slice",
			comps: map[string]any{"nineslice": map[string]any{"atlas": "sheet", "frame": "panel", "slice": "missing"}},
			want:  `has no slice "missing"`,
		},
	}

	for _, tc := range buildErrCases {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 1,
				Layers: []sceneformat.LayerDoc{{
					Name:    "l",
					Objects: []sceneformat.ObjectDoc{{ID: "o", Components: tc.comps}},
				}},
			}
			_, err := sceneformat.Build(doc, res)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want containing %q", err, tc.want)
			}
		})
	}
}

func TestTilingSpriteAndNineSliceSyncModulateAndRuntimeInstantiateFree(t *testing.T) {
	half := float32(0.5)
	baseDoc := &sceneformat.SceneDoc{
		Version:       1,
		VirtualWidth:  100,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Opacity: &half,
			Tint:    "#80ffffff",
			Objects: []sceneformat.ObjectDoc{{
				ID: "parent",
				X:  10,
				Y:  12,
				Children: []sceneformat.ObjectDoc{{
					ID: "child_tile",
					X:  5,
					Y:  8,
					Components: map[string]any{
						"tiling_sprite": map[string]any{
							"atlas":  "sheet",
							"frame":  "water",
							"width":  16,
							"height": 16,
						},
					},
				}},
			}},
		}},
	}
	res := spriteCompResolver{atlases: map[string]*sprite.Atlas{"sheet": makeSceneTestAtlas()}}
	built, err := sceneformat.Build(baseDoc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	child := built.Object("child_tile")
	if child.TilingSprite.X != 15 || child.TilingSprite.Y != 20 {
		t.Fatalf("initial child world pos = (%v,%v), want (15,20)", child.TilingSprite.X, child.TilingSprite.Y)
	}

	// Runtime offset edit survives Sync() when parent moves.
	child.TilingSprite.TileOffsetX = 6
	built.Object("parent").Doc.X = 30
	built.Object("parent").Sync()
	if child.TilingSprite.X != 35 || child.TilingSprite.TileOffsetX != 6 {
		t.Fatalf("after Sync: X=%v TileOffsetX=%v, want 35 and 6", child.TilingSprite.X, child.TilingSprite.TileOffsetX)
	}

	// Drawing with layer opacity/tint modulates and restores state cleanly.
	var d core.Drawing
	built.Draw(&d)
	draws := gametest.ImageDraws(&d)
	if len(draws) == 0 {
		t.Fatal("expected tiling sprite draws")
	}
	for _, dr := range draws {
		if math.Abs(float64(dr.Alpha-0.5)) > 1e-2 {
			t.Fatalf("modulated draw alpha = %v, want ~0.5", dr.Alpha)
		}
	}
	if child.TilingSprite.Alpha != 1 {
		t.Fatalf("child TilingSprite.Alpha not restored after modulated draw: %v", child.TilingSprite.Alpha)
	}

	// Runtime Instantiate & Free of a prefab containing a nineslice.
	prefab := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "box",
				Z:  2,
				Components: map[string]any{
					"nineslice": map[string]any{
						"atlas":  "sheet",
						"frame":  "panel",
						"slice":  "ui_panel",
						"width":  24,
						"height": 24,
					},
				},
			}},
		}},
	}
	inst, err := built.Instantiate(prefab, res, sceneformat.InstanceOptions{Prefix: "p1", Layer: "world"})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if len(built.Layer("world").NineSlices) != 1 {
		t.Fatalf("NineSlices len = %d, want 1", len(built.Layer("world").NineSlices))
	}
	if !built.Free(inst.Root.ID) {
		t.Fatalf("Free returned false for live instance")
	}
	if len(built.Layer("world").NineSlices) != 0 {
		t.Fatalf("NineSlices len after Free = %d, want 0", len(built.Layer("world").NineSlices))
	}
}

func TestSceneSchemaIncludesTilingSpriteAndNineSliceComponents(t *testing.T) {
	s, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	comps := s.Definitions["Components"]
	if comps == nil {
		t.Fatal("SceneSchema(nil) missing Definitions[Components]")
	}
	if comps.Property(sceneformat.TilingSpriteComponentName) == nil {
		t.Fatalf("SceneSchema(nil) missing %q component", sceneformat.TilingSpriteComponentName)
	}
	if comps.Property(sceneformat.NineSliceComponentName) == nil {
		t.Fatalf("SceneSchema(nil) missing %q component", sceneformat.NineSliceComponentName)
	}
}
