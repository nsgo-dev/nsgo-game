package sceneformat_test

import (
	"bytes"
	"errors"
	"image/color"
	"math"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestParallaxLayerHalfSpeedMatchesScenePackage(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Parallax Parity",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Camera: &sceneformat.CameraDoc{
			X:    200,
			Y:    100,
			Zoom: sceneformat.Float32(2),
		},
		Layers: []sceneformat.LayerDoc{
			{
				Name:      "sky",
				Space:     sceneformat.SpaceWorld,
				Order:     0,
				ParallaxX: sceneformat.Float32(0),
				ParallaxY: sceneformat.Float32(0),
				Objects: []sceneformat.ObjectDoc{
					{ID: "sun", X: 10, Y: 12, Sprite: &sceneformat.SpriteRef{Atlas: "ui", Frame: "heart"}},
				},
			},
			{
				Name:      "hills",
				Space:     sceneformat.SpaceWorld,
				Order:     1,
				ParallaxX: sceneformat.Float32(0.5),
				ParallaxY: sceneformat.Float32(0.25),
				Objects: []sceneformat.ObjectDoc{
					{ID: "hill", X: 100, Y: 40, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
				},
			},
			{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Order: 2,
				Objects: []sceneformat.ObjectDoc{
					{ID: "hero", X: 180, Y: 90, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
				},
			},
			{
				Name:      "foreground",
				Space:     sceneformat.SpaceWorld,
				Order:     3,
				ParallaxX: sceneformat.Float32(1.5),
				ParallaxY: sceneformat.Float32(1.5),
				Objects: []sceneformat.ObjectDoc{
					{ID: "pillar", X: 260, Y: 120, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "torch"}},
				},
			},
			{
				Name:      "hud",
				Space:     sceneformat.SpaceScreen,
				Order:     4,
				ParallaxX: sceneformat.Float32(0.5), // ignored on screen space
				Objects: []sceneformat.ObjectDoc{
					{ID: "heart", X: 8, Y: 8, Sprite: &sceneformat.SpriteRef{Atlas: "ui", Frame: "heart"}},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, caveResolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Build an equivalent runtime scene.Scene using package scene to verify exact visual parity.
	cam := &tilemap.Camera{X: 200, Y: 100, Zoom: 2, Width: 320, Height: 180}
	sc := scene.NewScene(cam)

	addSpriteLayer := func(name string, order int, space scene.Space, px, py float32, atlas *sprite.Atlas, frame string, x, y float32) {
		var l *scene.Layer
		if space == scene.SpaceWorld {
			l = scene.NewParallaxLayer(name, order, px, py)
		} else {
			l = scene.NewLayer(name, space, order)
		}
		sp := sprite.NewSprite(atlas.Frames[frame])
		sp.X, sp.Y = x, y
		l.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&sp}})
		sc.AddLayer(l)
	}
	addSpriteLayer("sky", 0, scene.SpaceWorld, 0, 0, uiAtlas, "heart", 10, 12)
	addSpriteLayer("hills", 1, scene.SpaceWorld, 0.5, 0.25, actorsAtlas, "hero", 100, 40)
	addSpriteLayer("world", 2, scene.SpaceWorld, 1, 1, actorsAtlas, "hero", 180, 90)
	addSpriteLayer("foreground", 3, scene.SpaceWorld, 1.5, 1.5, actorsAtlas, "torch", 260, 120)
	addSpriteLayer("hud", 4, scene.SpaceScreen, 1, 1, uiAtlas, "heart", 8, 8)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "sceneformat", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				built.Draw(d)
			}},
			core.Canvas{TestID: "scene", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				sc.Draw(d)
			}},
		}}
	})
	gametest.AssertSameImages(t, app.Find("sceneformat").Drawing, app.Find("scene").Drawing)

	// Pan camera +100 in X at zoom 1 and verify parallaxX: 0.5 scrolls at exact half speed (-50 vs -100).
	built.Camera.Zoom = sceneformat.Float32(1)
	built.Camera.X = 100
	built.Camera.Y = 90
	d1 := &core.Drawing{}
	built.Draw(d1)
	built.Camera.X = 200
	d2 := &core.Drawing{}
	built.Draw(d2)

	imgs1 := gametest.ImageDraws(d1)
	imgs2 := gametest.ImageDraws(d2)
	if len(imgs1) != 5 || len(imgs2) != 5 {
		t.Fatalf("drawn images = %d and %d, want 5", len(imgs1), len(imgs2))
	}
	wantDX := []float32{0, -50, -100, -150, 0}
	for i, want := range wantDX {
		got := float32(imgs2[i].Corners[0].X - imgs1[i].Corners[0].X)
		if !(math.Abs(float64(got-want)) <= 1e-3) {
			t.Errorf("layer %d delta X = %v, want %v", i, got, want)
		}
	}
}

func TestParallaxRepeatLayerTiling(t *testing.T) {
	// Camera at X=260, Y=50, Zoom=1, viewport 200x100.
	// ParallaxX=0.5 -> effective cam X=130 -> visible X=[30, 230].
	// RepeatX=true, RepeatWidth=100 -> cols 0, 1, 2 cover [0..300) (3 draws).
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 100,
		Camera:        &sceneformat.CameraDoc{X: 260, Y: 50},
		Layers: []sceneformat.LayerDoc{
			{
				Name:        "clouds",
				Space:       sceneformat.SpaceWorld,
				ParallaxX:   sceneformat.Float32(0.5),
				RepeatX:     true,
				RepeatWidth: 100,
				Objects: []sceneformat.ObjectDoc{
					{ID: "cloud", X: 10, Y: 20, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "hero"}},
				},
			},
		},
	}
	built, err := sceneformat.Build(doc, caveResolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := &core.Drawing{}
	built.Draw(d)
	imgs := gametest.ImageDraws(d)
	if len(imgs) != 3 {
		t.Fatalf("repeating layer drew %d copies, want 3", len(imgs))
	}
	// Expected screen X: 100 + (col*100 + 10 - 130) = -20, 80, 180.
	wantX := []float32{-20, 80, 180}
	for i, wx := range wantX {
		got := float32(imgs[i].Corners[0].X)
		if !(math.Abs(float64(got-wx)) <= 1e-3) {
			t.Errorf("repeat copy %d drawn at X=%v, want %v", i, got, wx)
		}
	}

	// Omitted RepeatWidth falls back to tilemap pixel width, then scene VirtualWidth.
	tmDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  100,
		VirtualHeight: 100,
		Camera:        &sceneformat.CameraDoc{X: 0, Y: 0},
		Layers: []sceneformat.LayerDoc{
			{
				Name:    "tiled_bg",
				RepeatX: true,
				RepeatY: true,
				Tilemap: &sceneformat.TilemapDoc{
					TileWidth: 16, TileHeight: 16, Width: 2, Height: 2,
					Tileset: "cave_tiles", Data: []int{1, 0, 0, 0},
				},
			},
			{
				Name:    "virtual_bg",
				RepeatX: true,
				RepeatY: true,
				Objects: []sceneformat.ObjectDoc{
					{ID: "dot", X: 5, Y: 5, Sprite: &sceneformat.SpriteRef{Atlas: "ui", Frame: "heart"}},
				},
			},
		},
	}
	tmBuilt, err := sceneformat.Build(tmDoc, caveResolver)
	if err != nil {
		t.Fatalf("Build fallback repeat: %v", err)
	}
	if l := tmBuilt.Layer("tiled_bg"); l.RepeatWidth != 32 || l.RepeatHeight != 32 {
		t.Fatalf("tiled_bg repeat period = (%v, %v), want (32, 32)", l.RepeatWidth, l.RepeatHeight)
	}
	if l := tmBuilt.Layer("virtual_bg"); l.RepeatWidth != 100 || l.RepeatHeight != 100 {
		t.Fatalf("virtual_bg repeat period = (%v, %v), want (100, 100)", l.RepeatWidth, l.RepeatHeight)
	}
	// Camera (0, 0) on 100x100 -> visible [-50, 50] x [-50, 50].
	// For virtual_bg (period 100): cols -1, 0 and rows -1, 0 -> 4 draws.
	d2 := &core.Drawing{}
	tmBuilt.Layer("tiled_bg").Visible = false
	tmBuilt.Draw(d2)
	if got := len(gametest.ImageDraws(d2)); got != 4 {
		t.Fatalf("2D repeating virtual_bg drew %d copies, want 4", got)
	}
}

func TestParallaxValidationAndVersionGating(t *testing.T) {
	cases := []struct {
		name  string
		yaml  string
		path  []string
		error string
	}{
		{
			name:  "v1_parallaxX",
			yaml:  "version: 1\nlayers:\n  - name: sky\n    parallaxX: 0.5\n",
			path:  []string{"layers", "0", "parallaxX"},
			error: "need version 3",
		},
		{
			name:  "v2_parallaxY",
			yaml:  "version: 2\nlayers:\n  - name: sky\n    parallaxY: 0\n",
			path:  []string{"layers", "0", "parallaxY"},
			error: "need version 3",
		},
		{
			name:  "v2_repeatX",
			yaml:  "version: 2\nlayers:\n  - name: sky\n    repeatX: true\n",
			path:  []string{"layers", "0", "repeatX"},
			error: "need version 3",
		},
		{
			name:  "v2_repeatWidth",
			yaml:  "version: 2\nlayers:\n  - name: sky\n    repeatWidth: 64\n",
			path:  []string{"layers", "0", "repeatWidth"},
			error: "need version 3",
		},
		{
			name:  "v2_layerOverride_parallaxX",
			yaml:  "version: 2\ninherits: base.yaml\nlayerOverrides:\n  sky:\n    parallaxX: 0.5\n",
			path:  []string{"layerOverrides", "sky", "parallaxX"},
			error: "need version 3",
		},
		{
			name:  "v2_layerOverride_repeatX_false",
			yaml:  "version: 2\ninherits: base.yaml\nlayerOverrides:\n  sky:\n    repeatX: false\n",
			path:  []string{"layerOverrides", "sky", "repeatX"},
			error: "need version 3",
		},
		{
			name:  "v3_nan_parallaxX",
			yaml:  "version: 3\nlayers:\n  - name: sky\n    parallaxX: .nan\n",
			path:  []string{"layers", "0", "parallaxX"},
			error: "non-finite parallaxX",
		},
		{
			name:  "v3_inf_parallaxY",
			yaml:  "version: 3\nlayers:\n  - name: sky\n    parallaxY: .inf\n",
			path:  []string{"layers", "0", "parallaxY"},
			error: "non-finite parallaxY",
		},
		{
			name:  "v3_negative_repeatWidth",
			yaml:  "version: 3\nlayers:\n  - name: sky\n    repeatWidth: -10\n",
			path:  []string{"layers", "0", "repeatWidth"},
			error: "repeatWidth",
		},
		{
			name:  "v3_negative_repeatHeight",
			yaml:  "version: 3\nlayers:\n  - name: sky\n    repeatHeight: -1\n",
			path:  []string{"layers", "0", "repeatHeight"},
			error: "repeatHeight",
		},
		{
			name:  "v3_layerOverride_negative_repeatWidth",
			yaml:  "version: 3\ninherits: base.yaml\nlayerOverrides:\n  sky:\n    repeatWidth: -5\n",
			path:  []string{"layerOverrides", "sky", "repeatWidth"},
			error: "repeatWidth",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.Parse([]byte(tc.yaml))
			if err == nil || !strings.Contains(err.Error(), tc.error) {
				t.Fatalf("Parse error = %v, want %q", err, tc.error)
			}
			fe, ok := errors.AsType[*sceneformat.FieldError](err)
			if !ok || !slices.Equal(fe.Path, tc.path) {
				t.Fatalf("FieldError path = %v (ok=%v), want %v", fe, ok, tc.path)
			}
		})
	}
}

func TestParallaxLayerOverridesAndInheritance(t *testing.T) {
	scenes := newMemScenes(map[string]string{
		"base.yaml": `version: 3
name: Base
virtualWidth: 320
virtualHeight: 180
layers:
  - name: sky
    parallaxX: 0.25
    parallaxY: 0.25
    repeatX: true
    repeatWidth: 320
    objects:
      - id: cloud
        x: 20
        "y": 10
        sprite: {atlas: actors, frame: hero}
  - name: world
    objects:
      - id: hero
        x: 160
        "y": 90
        sprite: {atlas: actors, frame: hero}
`,
	})

	derivedYAML := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v3.json
version: 3
inherits: base.yaml
layerOverrides:
  sky:
    parallaxX: 0.5
    parallaxY: 0
    repeatX: false
    repeatY: true
    repeatWidth: 0
    repeatHeight: 180
`
	doc, err := sceneformat.Parse([]byte(derivedYAML))
	if err != nil {
		t.Fatalf("Parse derived: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil || string(encoded) != derivedYAML {
		t.Fatalf("derived round-trip mismatch (err=%v):\n%s\nwant:\n%s", err, encoded, derivedYAML)
	}

	// Verify Clone deep-copies parallax/repeat override pointers.
	cloned := doc.Clone()
	*cloned.LayerOverrides["sky"].ParallaxX = 0.9
	*cloned.LayerOverrides["sky"].RepeatX = true
	*cloned.LayerOverrides["sky"].RepeatHeight = 999
	if *doc.LayerOverrides["sky"].ParallaxX != 0.5 || *doc.LayerOverrides["sky"].RepeatX != false || *doc.LayerOverrides["sky"].RepeatHeight != 180 {
		t.Fatal("mutating cloned LayerOverrides mutated source doc")
	}

	resolved, err := sceneformat.Resolve(doc, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	sky := resolved.Layers[0]
	if sky.EffectiveParallaxX() != 0.5 || sky.EffectiveParallaxY() != 0 {
		t.Fatalf("resolved sky parallax = (%v, %v), want (0.5, 0)", sky.EffectiveParallaxX(), sky.EffectiveParallaxY())
	}
	if sky.RepeatX || !sky.RepeatY || sky.RepeatWidth != 0 || sky.RepeatHeight != 180 {
		t.Fatalf("resolved sky repeat = (%v, %v, %v, %v), want (false, true, 0, 180)", sky.RepeatX, sky.RepeatY, sky.RepeatWidth, sky.RepeatHeight)
	}
	world := resolved.Layers[1]
	if world.EffectiveParallaxX() != 1 || world.EffectiveParallaxY() != 1 {
		t.Fatalf("resolved world parallax = (%v, %v), want (1, 1)", world.EffectiveParallaxX(), world.EffectiveParallaxY())
	}

	// Extending a base layer directly with parallaxX (instead of layerOverrides) is refused.
	badExtend, err := sceneformat.Parse([]byte("version: 3\ninherits: base.yaml\nlayers:\n  - name: sky\n    parallaxX: 0.5\n"))
	if err != nil {
		t.Fatalf("Parse badExtend: %v", err)
	}
	if _, err := sceneformat.Resolve(badExtend, scenes); err == nil || !strings.Contains(err.Error(), "layerOverrides") {
		t.Fatalf("Resolve extended layer with parallaxX = %v, want layerOverrides error", err)
	}
}

func TestLayerOverrideCoversEveryLayerField(t *testing.T) {
	notOverridable := map[string]bool{"name": true, "objects": true}
	lt := reflect.TypeFor[sceneformat.LayerDoc]()
	ot := reflect.TypeFor[sceneformat.LayerOverride]()
	overrideKeys := make(map[string]bool)
	for i := range ot.NumField() {
		overrideKeys[strings.Split(ot.Field(i).Tag.Get("yaml"), ",")[0]] = true
	}
	for i := range lt.NumField() {
		key := strings.Split(lt.Field(i).Tag.Get("yaml"), ",")[0]
		if notOverridable[key] != !overrideKeys[key] {
			t.Errorf("LayerDoc field %q: overridable %v, in LayerOverride %v", key, !notOverridable[key], overrideKeys[key])
		}
	}
	if len(overrideKeys) != lt.NumField()-len(notOverridable) {
		t.Errorf("LayerOverride has %d fields, want %d", len(overrideKeys), lt.NumField()-len(notOverridable))
	}
}

func TestExistingV1AndV2ScenesRoundTripUnchanged(t *testing.T) {
	for _, path := range []string{
		"testdata/fleet.scene.yaml",
		"testdata/hall.scene.yaml",
		"testdata/project/level.scene.yaml",
		"testdata/project/scenes/enemy.scene.yaml",
		"testdata/project/scenes/fast_enemy.scene.yaml",
	} {
		raw := readTestdata(t, strings.TrimPrefix(path, "testdata/"))
		doc, err := sceneformat.Parse(raw)
		if err != nil {
			t.Fatalf("%s: Parse: %v", path, err)
		}
		out, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatalf("%s: Encode: %v", path, err)
		}
		if !bytes.Equal(out, raw) {
			t.Fatalf("%s round-trip changed:\n%s\n--- want ---\n%s", path, out, raw)
		}
	}
}

func TestRepeatTileRangesOverflowAndCapGuards(t *testing.T) {
	// Nil layer safely returns false.
	var nilLayer *sceneformat.BuiltLayer
	if _, _, _, _, rx, ry := nilLayer.RepeatTileRanges(0, 0, 320, 180, 1, 0); rx || ry {
		t.Fatalf("nil layer RepeatTileRanges returned rx=%v ry=%v, want false, false", rx, ry)
	}

	// Huge camera coordinate beyond safe float32/int index bounds refuses repeat instead of overflowing int.
	hugeCamLayer := &sceneformat.BuiltLayer{RepeatX: true, RepeatY: true, RepeatWidth: 1, RepeatHeight: 1}
	if _, _, _, _, rx, ry := hugeCamLayer.RepeatTileRanges(1e20, -1e20, 320, 180, 1, 0); rx || ry {
		t.Fatalf("huge camera RepeatTileRanges returned rx=%v ry=%v, want false, false", rx, ry)
	}

	// Non-finite camera/zoom/rotation inputs safely disable repeat.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		name              string
		cx, cy, vw, vh, r float32
	}{
		{"nan_camX", nan, 0, 320, 180, 0},
		{"inf_camY", 0, inf, 320, 180, 0},
		{"nan_rot", 0, 0, 320, 180, nan},
		{"inf_vw", 0, 0, inf, 180, 0},
	} {
		if _, _, _, _, rx, ry := hugeCamLayer.RepeatTileRanges(tc.cx, tc.cy, tc.vw, tc.vh, 1, tc.r); rx || ry {
			t.Fatalf("%s: RepeatTileRanges returned rx=%v ry=%v, want false, false", tc.name, rx, ry)
		}
	}

	// Tiny 1D repeat period is capped cleanly instead of looping hundreds of thousands of times.
	tiny1D := &sceneformat.BuiltLayer{RepeatX: true, RepeatWidth: 0.001}
	minC, maxC, _, _, rx, ry := tiny1D.RepeatTileRanges(0, 0, 320, 180, 1, 0)
	if !rx || ry {
		t.Fatalf("tiny 1D RepeatTileRanges rx=%v ry=%v, want true, false", rx, ry)
	}
	if cols := maxC - minC + 1; cols <= 0 || cols > 256 {
		t.Fatalf("tiny 1D cols = %d, want in (0, 256]", cols)
	}

	// Tiny 2D repeat period is capped at <= 4096 total tiles and BuiltScene.Draw completes quickly.
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  320,
		VirtualHeight: 180,
		Camera:        &sceneformat.CameraDoc{X: 0, Y: 0, Zoom: sceneformat.Float32(0.01)},
		Layers: []sceneformat.LayerDoc{
			{
				Name:         "tiny_grid",
				Space:        sceneformat.SpaceWorld,
				RepeatX:      true,
				RepeatY:      true,
				RepeatWidth:  0.001,
				RepeatHeight: 0.001,
				Objects: []sceneformat.ObjectDoc{
					{ID: "dot", X: 0, Y: 0, Sprite: &sceneformat.SpriteRef{Atlas: "ui", Frame: "heart"}},
				},
			},
		},
	}
	built, err := sceneformat.Build(doc, caveResolver)
	if err != nil {
		t.Fatalf("Build tiny 2D repeat: %v", err)
	}
	minC, maxC, minR, maxR, rx, ry := built.Layer("tiny_grid").RepeatTileRanges(0, 0, 320, 180, 0.01, 0)
	if !rx || !ry {
		t.Fatalf("tiny 2D RepeatTileRanges rx=%v ry=%v, want true, true", rx, ry)
	}
	total := (maxC - minC + 1) * (maxR - minR + 1)
	if total <= 0 || total > 4096 {
		t.Fatalf("tiny 2D total tiles = %d, want in (0, 4096]", total)
	}
	d := &core.Drawing{}
	built.Draw(d)
	if draws := len(gametest.ImageDraws(d)); draws != total {
		t.Fatalf("tiny 2D BuiltScene.Draw emitted %d image draws, want %d", draws, total)
	}
}

func TestLayerCameraControlsYAMLRoundTripValidationResolveMergeAndPartition(t *testing.T) {
	raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Camera Controls
virtualWidth: 320
virtualHeight: 180
partition:
  cellSize: 128
  loadRadius: 256
  unloadRadius: 384
layers:
  - name: sky
    space: world
    parallaxX: 0.5
    parallaxY: 0.25
    ignoreCameraZoom: true
    ignoreCameraRotation: true
    limitBeginX: 0
    limitBeginY: -50
    limitEndX: 200
    limitEndY: 0
    objects:
      - id: cloud
        x: 20
        "y": 10
        sprite:
          atlas: ui
          frame: heart
  - name: hud_follow
    space: screen
    order: 10
    ignoreCameraRotation: true
    followViewport: true
    followViewportScale: 0.5
    objects:
      - id: marker
        x: 50
        "y": 30
        sprite:
          atlas: ui
          frame: heart
        alwaysLoaded: true
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(encoded) != raw {
		t.Fatalf("YAML round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, raw)
	}

	// Clone deep-copies *float32 limit pointers.
	cloned := doc.Clone()
	*cloned.Layers[0].LimitBeginX = 99
	*cloned.Layers[0].LimitEndY = 77
	if *doc.Layers[0].LimitBeginX != 0 || *doc.Layers[0].LimitEndY != 0 {
		t.Fatal("mutating cloned LimitBeginX/LimitEndY mutated source doc")
	}

	// PartitionScene preserves all new LayerDoc fields on both AlwaysLoaded and cell fragments.
	partRes, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	alSky := partRes.AlwaysLoaded.Layers[0]
	if !alSky.IgnoreCameraZoom || !alSky.IgnoreCameraRotation ||
		alSky.LimitBeginX == nil || *alSky.LimitBeginX != 0 ||
		alSky.LimitBeginY == nil || *alSky.LimitBeginY != -50 ||
		alSky.LimitEndX == nil || *alSky.LimitEndX != 200 ||
		alSky.LimitEndY == nil || *alSky.LimitEndY != 0 {
		t.Fatalf("PartitionScene AlwaysLoaded dropped sky controls: %+v", alSky)
	}
	alHUD := partRes.AlwaysLoaded.Layers[1]
	if !alHUD.FollowViewport || alHUD.FollowViewportScale != 0.5 || !alHUD.IgnoreCameraRotation {
		t.Fatalf("PartitionScene AlwaysLoaded dropped hud_follow controls: %+v", alHUD)
	}
	var checkedCell bool
	for _, cellDoc := range partRes.Cells {
		for _, cl := range cellDoc.Layers {
			if cl.Name == "sky" {
				checkedCell = true
				if !cl.IgnoreCameraZoom || !cl.IgnoreCameraRotation || cl.LimitBeginX == nil || *cl.LimitBeginX != 0 || cl.LimitEndX == nil || *cl.LimitEndX != 200 {
					t.Fatalf("PartitionScene cell fragment dropped sky controls: %+v", cl)
				}
			}
		}
	}
	if !checkedCell {
		t.Fatal("expected at least one cell fragment containing sky layer")
	}

	// Validation rejections with exact FieldError paths.
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	for _, tc := range []struct {
		name string
		doc  *sceneformat.SceneDoc
		path []string
	}{
		{
			name: "limitBeginX > limitEndX",
			doc: &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{
				Name: "a", LimitBeginX: sceneformat.Float32(50), LimitEndX: sceneformat.Float32(10),
			}}},
			path: []string{"layers", "0", "limitEndX"},
		},
		{
			name: "limitBeginY > limitEndY",
			doc: &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{
				Name: "a", LimitBeginY: sceneformat.Float32(0), LimitEndY: sceneformat.Float32(-5),
			}}},
			path: []string{"layers", "0", "limitEndY"},
		},
		{
			name: "nan limitBeginX",
			doc:  &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", LimitBeginX: &nan}}},
			path: []string{"layers", "0", "limitBeginX"},
		},
		{
			name: "inf limitEndY",
			doc:  &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", LimitEndY: &inf}}},
			path: []string{"layers", "0", "limitEndY"},
		},
		{
			name: "negative followViewportScale",
			doc:  &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", FollowViewport: true, FollowViewportScale: -0.5}}},
			path: []string{"layers", "0", "followViewportScale"},
		},
		{
			name: "nan followViewportScale",
			doc:  &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", FollowViewportScale: nan}}},
			path: []string{"layers", "0", "followViewportScale"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(tc.doc)
			if err == nil {
				t.Fatalf("Validate(%s) = nil, want error", tc.name)
			}
			var fe *sceneformat.FieldError
			if !errors.As(err, &fe) || !slices.Equal(fe.Path, tc.path) {
				t.Fatalf("FieldError = %v (path=%v), want path %v", err, fe, tc.path)
			}
		})
	}

	// Inheritance + LayerOverrides + Resolve + Clone + inverted-override validation.
	scenes := newMemScenes(map[string]string{
		"base.yaml": `version: 4
name: Base
virtualWidth: 320
virtualHeight: 180
layers:
  - name: sky
    limitBeginX: 0
    limitEndX: 100
  - name: hud
    space: screen
`,
	})
	derivedYAML := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
inherits: base.yaml
layerOverrides:
  hud:
    ignoreCameraRotation: true
    followViewport: true
    followViewportScale: 0.75
  sky:
    ignoreCameraZoom: true
    limitBeginX: -20
    limitEndX: 80
`
	derived, err := sceneformat.Parse([]byte(derivedYAML))
	if err != nil {
		t.Fatalf("Parse derived: %v", err)
	}
	derivedEnc, err := sceneformat.Encode(derived)
	if err != nil || string(derivedEnc) != derivedYAML {
		t.Fatalf("derived round-trip mismatch (err=%v):\n%s\nwant:\n%s", err, derivedEnc, derivedYAML)
	}
	derivedClone := derived.Clone()
	*derivedClone.LayerOverrides["sky"].LimitBeginX = 5
	*derivedClone.LayerOverrides["hud"].FollowViewportScale = 2
	if *derived.LayerOverrides["sky"].LimitBeginX != -20 || *derived.LayerOverrides["hud"].FollowViewportScale != 0.75 {
		t.Fatal("mutating cloned LayerOverrides mutated source doc")
	}

	resolved, err := sceneformat.Resolve(derived, scenes)
	if err != nil {
		t.Fatalf("Resolve derived: %v", err)
	}
	if !resolved.Layers[0].IgnoreCameraZoom || *resolved.Layers[0].LimitBeginX != -20 || *resolved.Layers[0].LimitEndX != 80 {
		t.Fatalf("resolved sky = %+v", resolved.Layers[0])
	}
	if !resolved.Layers[1].FollowViewport || resolved.Layers[1].FollowViewportScale != 0.75 || !resolved.Layers[1].IgnoreCameraRotation {
		t.Fatalf("resolved hud = %+v", resolved.Layers[1])
	}

	// Override producing inverted limits (base limitEndX=100, override limitBeginX=150) is refused by Resolve
	// with the FieldError pointing at the child override's field (limitBeginX, not limitEndX).
	badOv, err := sceneformat.Parse([]byte("version: 4\ninherits: base.yaml\nlayerOverrides:\n  sky:\n    limitBeginX: 150\n"))
	if err != nil {
		t.Fatalf("Parse badOv: %v", err)
	}
	if _, err := sceneformat.Resolve(badOv, scenes); err == nil {
		t.Fatal("Resolve with inverted limit override succeeded, want error")
	} else {
		var fe *sceneformat.FieldError
		wantPath := []string{"layerOverrides", "sky", "limitBeginX"}
		if !errors.As(err, &fe) || !slices.Equal(fe.Path, wantPath) {
			t.Fatalf("Resolve inverted limitBeginX FieldError = %v (path=%v), want path %v", err, fe, wantPath)
		}
	}

	// Direct edit on extended base layer is refused.
	badExt, err := sceneformat.Parse([]byte("version: 4\ninherits: base.yaml\nlayers:\n  - name: sky\n    ignoreCameraZoom: true\n"))
	if err != nil {
		t.Fatalf("Parse badExt: %v", err)
	}
	if _, err := sceneformat.Resolve(badExt, scenes); err == nil || !strings.Contains(err.Error(), "layerOverrides") {
		t.Fatalf("Resolve direct layer edit = %v, want layerOverrides error", err)
	}

	// 3-way Merge: clean merge of disjoint fields, field conflict, and post-merge validation conflict.
	base := &sceneformat.SceneDoc{
		Version: 4,
		Layers:  []sceneformat.LayerDoc{{Name: "sky", Space: sceneformat.SpaceWorld}},
	}
	ours := base.Clone()
	ours.Layers[0].IgnoreCameraZoom = true
	ours.Layers[0].LimitBeginX = sceneformat.Float32(-10)
	theirs := base.Clone()
	theirs.Layers[0].IgnoreCameraRotation = true
	theirs.Layers[0].LimitEndX = sceneformat.Float32(100)

	merged, err := sceneformat.Merge(base, ours, theirs)
	if err != nil || len(merged.Conflicts) != 0 {
		t.Fatalf("clean Merge: err=%v conflicts=%+v", err, merged.Conflicts)
	}
	ml := merged.Doc.Layers[0]
	if !ml.IgnoreCameraZoom || !ml.IgnoreCameraRotation || *ml.LimitBeginX != -10 || *ml.LimitEndX != 100 {
		t.Fatalf("merged layer = %+v", ml)
	}

	// Conflicting edits on FollowViewportScale produce a layer conflict.
	oursConf := base.Clone()
	oursConf.Layers[0].FollowViewportScale = 0.5
	theirsConf := base.Clone()
	theirsConf.Layers[0].FollowViewportScale = 0.25
	confRes, err := sceneformat.Merge(base, oursConf, theirsConf)
	if err != nil || len(confRes.Conflicts) != 1 || confRes.Conflicts[0].Scope != "layer" || confRes.Conflicts[0].Field != "followViewportScale" {
		t.Fatalf("conflict Merge = err=%v conflicts=%+v", err, confRes.Conflicts)
	}

	// Disjoint edits that combine into LimitBeginX > LimitEndX trigger ConflictValidation.
	oursInv := base.Clone()
	oursInv.Layers[0].LimitBeginX = sceneformat.Float32(200)
	theirsInv := base.Clone()
	theirsInv.Layers[0].LimitEndX = sceneformat.Float32(100)
	invRes, err := sceneformat.Merge(base, oursInv, theirsInv)
	if err != nil || len(invRes.Conflicts) != 1 || invRes.Conflicts[0].Kind != sceneformat.ConflictValidation {
		t.Fatalf("inverted limits Merge = err=%v conflicts=%+v, want ConflictValidation", err, invRes.Conflicts)
	}
}

func TestBuiltSceneIgnoreZoomRotationLimitsAndFollowViewportDrawAndHitTest(t *testing.T) {
	// Build a solid red 16x16 sprite atlas (and a 40x8 bar) for pixel-exact RenderBuilt + HitTest checks.
	atlas := &sprite.Atlas{
		Image: solidImageSource(64, 64, color.RGBA{R: 255, A: 255}),
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			"bar": {Name: "bar", X: 0, Y: 0, W: 40, H: 8, Width: 40, Height: 8},
		},
	}
	res := sceneformat.AtlasMap{"fx": atlas}

	// 1. IgnoreCameraZoom: camera Zoom=2, X=40, Y=20; Parallax=0.5 -> pcam=(20, 10).
	// Box centered at (20, 10) renders at view (50, 50) at 1x size (16x16: [42..58]), NOT 2x ([34..66]).
	zoomDoc := &sceneformat.SceneDoc{
		Version:         4,
		VirtualWidth:    100,
		VirtualHeight:   100,
		BackgroundColor: "#000000",
		Camera:          &sceneformat.CameraDoc{X: 40, Y: 20, Zoom: sceneformat.Float32(2)},
		Layers: []sceneformat.LayerDoc{{
			Name:             "sky",
			Space:            sceneformat.SpaceWorld,
			ParallaxX:        sceneformat.Float32(0.5),
			ParallaxY:        sceneformat.Float32(0.5),
			IgnoreCameraZoom: true,
			Objects: []sceneformat.ObjectDoc{{
				ID: "box", X: 20, Y: 10, OriginX: 8, OriginY: 8,
				Sprite: &sceneformat.SpriteRef{Atlas: "fx", Frame: "box"},
			}},
		}},
	}
	builtZoom, err := sceneformat.Build(zoomDoc, res)
	if err != nil {
		t.Fatalf("Build zoomDoc: %v", err)
	}
	imgZoom, err := sceneformat.RenderBuilt(builtZoom, 100, 100)
	if err != nil {
		t.Fatalf("RenderBuilt zoomDoc: %v", err)
	}
	if px := imgZoom.RGBAAt(44, 50); px.R < 200 {
		t.Fatalf("BuiltScene IgnoreCameraZoom pixel (44,50) = %+v, want red", px)
	}
	if px := imgZoom.RGBAAt(38, 50); px.R > 20 {
		t.Fatalf("BuiltScene IgnoreCameraZoom pixel (38,50) = %+v, want black", px)
	}
	if hit := builtZoom.HitTest(44, 50); hit == nil || hit.ID != "box" {
		t.Fatalf("BuiltScene IgnoreCameraZoom HitTest(44,50) = %v, want box", hit)
	}
	if hit := builtZoom.HitTest(38, 50); hit != nil {
		t.Fatalf("BuiltScene IgnoreCameraZoom HitTest(38,50) = %v, want nil", hit)
	}

	// 2. IgnoreCameraRotation: camera rotated 45 deg; 40x8 bar stays horizontal.
	rotDoc := &sceneformat.SceneDoc{
		Version:         4,
		VirtualWidth:    100,
		VirtualHeight:   100,
		BackgroundColor: "#000000",
		Camera:          &sceneformat.CameraDoc{X: 0, Y: 0, Rotation: math.Pi / 4},
		Layers: []sceneformat.LayerDoc{{
			Name:                 "horizon",
			Space:                sceneformat.SpaceWorld,
			IgnoreCameraRotation: true,
			Objects: []sceneformat.ObjectDoc{{
				ID: "bar", X: 0, Y: 0, OriginX: 20, OriginY: 4,
				Sprite: &sceneformat.SpriteRef{Atlas: "fx", Frame: "bar"},
			}},
		}},
	}
	builtRot, err := sceneformat.Build(rotDoc, res)
	if err != nil {
		t.Fatalf("Build rotDoc: %v", err)
	}
	imgRot, err := sceneformat.RenderBuilt(builtRot, 100, 100)
	if err != nil {
		t.Fatalf("RenderBuilt rotDoc: %v", err)
	}
	if px := imgRot.RGBAAt(34, 50); px.R < 200 {
		t.Fatalf("BuiltScene IgnoreCameraRotation pixel (34,50) = %+v, want red", px)
	}
	if px := imgRot.RGBAAt(62, 38); px.R > 20 {
		t.Fatalf("BuiltScene IgnoreCameraRotation pixel (62,38) = %+v, want black", px)
	}
	if hit := builtRot.HitTest(34, 50); hit == nil || hit.ID != "bar" {
		t.Fatalf("BuiltScene IgnoreCameraRotation HitTest(34,50) = %v, want bar", hit)
	}
	if hit := builtRot.HitTest(62, 38); hit != nil {
		t.Fatalf("BuiltScene IgnoreCameraRotation HitTest(62,38) = %v, want nil", hit)
	}

	// 3. Parallax scroll limits: camera far outside [0, 40] x [-30, -10].
	limDoc := &sceneformat.SceneDoc{
		Version:         4,
		VirtualWidth:    100,
		VirtualHeight:   100,
		BackgroundColor: "#000000",
		Camera:          &sceneformat.CameraDoc{X: 300, Y: 200},
		Layers: []sceneformat.LayerDoc{{
			Name:        "bg",
			Space:       sceneformat.SpaceWorld,
			LimitBeginX: sceneformat.Float32(0),
			LimitEndX:   sceneformat.Float32(40),
			LimitBeginY: sceneformat.Float32(-30),
			LimitEndY:   sceneformat.Float32(-10),
			Objects: []sceneformat.ObjectDoc{{
				ID: "box", X: 40, Y: -10, OriginX: 8, OriginY: 8,
				Sprite: &sceneformat.SpriteRef{Atlas: "fx", Frame: "box"},
			}},
		}},
	}
	builtLim, err := sceneformat.Build(limDoc, res)
	if err != nil {
		t.Fatalf("Build limDoc: %v", err)
	}
	imgLim, err := sceneformat.RenderBuilt(builtLim, 100, 100)
	if err != nil {
		t.Fatalf("RenderBuilt limDoc: %v", err)
	}
	if px := imgLim.RGBAAt(50, 50); px.R < 200 {
		t.Fatalf("BuiltScene upper-clamped pixel (50,50) = %+v, want red", px)
	}
	if hit := builtLim.HitTest(50, 50); hit == nil || hit.ID != "box" {
		t.Fatalf("BuiltScene upper-clamped HitTest(50,50) = %v, want box", hit)
	}
	// Move camera far negative -> clamps to (0, -30); box at (40,-10) moves to view (90, 70).
	builtLim.Camera.X, builtLim.Camera.Y = -400, -400
	imgLimLo, err := sceneformat.RenderBuilt(builtLim, 100, 100)
	if err != nil {
		t.Fatalf("RenderBuilt limDoc low: %v", err)
	}
	if px := imgLimLo.RGBAAt(90, 70); px.R < 200 {
		t.Fatalf("BuiltScene lower-clamped pixel (90,70) = %+v, want red", px)
	}
	if hit := builtLim.HitTest(90, 70); hit == nil || hit.ID != "box" {
		t.Fatalf("BuiltScene lower-clamped HitTest(90,70) = %v, want box", hit)
	}

	// 4. FollowViewport + FollowViewportScale=0.5 on SpaceScreen layer (including BackBufferCopy path).
	fvDoc := &sceneformat.SceneDoc{
		Version:         4,
		VirtualWidth:    100,
		VirtualHeight:   100,
		BackgroundColor: "#000000",
		Camera:          &sceneformat.CameraDoc{X: 40, Y: 20, Zoom: sceneformat.Float32(2)},
		Layers: []sceneformat.LayerDoc{{
			Name:                "hud_follow",
			Space:               sceneformat.SpaceScreen,
			FollowViewport:      true,
			FollowViewportScale: 0.5,
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "bbc", Z: -1,
					BackBufferCopy: &sceneformat.BackBufferCopyDoc{Mode: sceneformat.BackBufferCopyViewport},
				},
				{
					ID: "box", X: 50, Y: 30, OriginX: 8, OriginY: 8,
					Sprite: &sceneformat.SpriteRef{Atlas: "fx", Frame: "box"},
				},
			},
		}},
	}
	builtFV, err := sceneformat.Build(fvDoc, res)
	if err != nil {
		t.Fatalf("Build fvDoc: %v", err)
	}
	imgFV, err := sceneformat.RenderBuilt(builtFV, 100, 100)
	if err != nil {
		t.Fatalf("RenderBuilt fvDoc: %v", err)
	}
	// effZoom = 2 * 0.5 = 1, pcam=(40,20) -> box at (50,30) maps to view (60, 60)!
	if px := imgFV.RGBAAt(60, 60); px.R < 200 {
		t.Fatalf("BuiltScene FollowViewport+BBC pixel (60,60) = %+v, want red", px)
	}
	if px := imgFV.RGBAAt(50, 30); px.R > 20 {
		t.Fatalf("BuiltScene FollowViewport+BBC un-followed pixel (50,30) = %+v, want black", px)
	}
	if hit := builtFV.HitTest(60, 60); hit == nil || hit.ID != "box" {
		t.Fatalf("BuiltScene FollowViewport HitTest(60,60) = %v, want box", hit)
	}
	if hit := builtFV.HitTest(50, 30); hit != nil {
		t.Fatalf("BuiltScene FollowViewport HitTest(50,30) = %v, want nil", hit)
	}
}

func TestBuiltSceneFollowViewportLitMergeOneSidedAndOverflowRegressions(t *testing.T) {
	atlas := &sprite.Atlas{
		Image: solidImageSource(64, 64, color.RGBA{R: 255, A: 255}),
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		},
	}
	res := sceneformat.AtlasMap{"fx": atlas}

	// 1. DrawLayersLit & DrawLayersLitRange keep FollowViewport SpaceScreen layer unlit while tracking camera.
	t.Run("draw_layers_lit_and_range", func(t *testing.T) {
		doc := &sceneformat.SceneDoc{
			Version:         4,
			VirtualWidth:    100,
			VirtualHeight:   100,
			BackgroundColor: "#000000",
			Camera:          &sceneformat.CameraDoc{X: 40, Y: 20, Zoom: sceneformat.Float32(2)},
			Layers: []sceneformat.LayerDoc{
				{
					Name:  "world",
					Space: sceneformat.SpaceWorld,
					Order: 0,
					Objects: []sceneformat.ObjectDoc{{
						ID: "wbox", X: 40, Y: 20, OriginX: 8, OriginY: 8,
						Sprite: &sceneformat.SpriteRef{Atlas: "fx", Frame: "box"},
					}},
				},
				{
					Name:                "hud_follow",
					Space:               sceneformat.SpaceScreen,
					Order:               10,
					FollowViewport:      true,
					FollowViewportScale: 0.5,
					Objects: []sceneformat.ObjectDoc{{
						ID: "fvbox", X: 50, Y: 30, OriginX: 8, OriginY: 8,
						Sprite: &sceneformat.SpriteRef{Atlas: "fx", Frame: "box"},
					}},
				},
			},
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}

		var litMasks []uint32
		var dLit core.Drawing
		built.DrawLayersLit(&dLit, built.Layers, 100, 100,
			func(dst *core.Drawing, layer *sceneformat.BuiltLayer, part sceneformat.LightPart) {
				built.DrawLayerPart(dst, layer, nil, part)
			},
			func(_ *core.Drawing, mask uint32) {
				litMasks = append(litMasks, mask)
			},
		)
		if len(litMasks) != 1 || litMasks[0] != 1 {
			t.Fatalf("DrawLayersLit masks = %v, want [1] (world layer only, not FollowViewport SpaceScreen)", litMasks)
		}

		var litLayers []int
		var dRange core.Drawing
		built.DrawLayersLitRange(&dRange, built.Layers, 100, 100, true, false,
			func(dst *core.Drawing, layer *sceneformat.BuiltLayer, part sceneformat.LightPart, _ bool, _ int) {
				built.DrawLayerPart(dst, layer, nil, part)
			},
			func(_ *core.Drawing, _ uint32, rf lights2d.RangeFilter) {
				litLayers = append(litLayers, rf.Layer)
			},
		)
		if !slices.Equal(litLayers, []int{0}) {
			t.Fatalf("DrawLayersLitRange lit layers = %v, want [0] only", litLayers)
		}

		// With an active Lights2D scene (ambient black, no lights), BuiltScene.Draw darkens world
		// while keeping FollowViewport SpaceScreen layer bright red at tracked position (60, 60).
		built.Lights2D = &lights2d.Scene{Ambient: core.RGB(0x000000)}
		img, err := sceneformat.RenderBuilt(built, 100, 100)
		if err != nil {
			t.Fatalf("RenderBuilt lit FollowViewport: %v", err)
		}
		if px := img.RGBAAt(60, 60); px.R < 200 {
			t.Fatalf("lit BuiltScene FollowViewport pixel (60,60) = %+v, want unlit bright red", px)
		}
	})

	// 2. Merge ConflictDeleteModify on LayerDoc/LayerOverride new fields and ConflictField on LayerOverride new fields.
	t.Run("merge_delete_modify_and_override_conflicts", func(t *testing.T) {
		base := &sceneformat.SceneDoc{
			Version:  4,
			Inherits: "base.yaml",
			LayerOverrides: map[string]sceneformat.LayerOverride{
				"sky": {IgnoreCameraZoom: sceneformat.Bool(false)},
			},
			Layers: []sceneformat.LayerDoc{
				{Name: "fg", Space: sceneformat.SpaceWorld, LimitBeginX: sceneformat.Float32(0)},
			},
		}

		// Delete-modify on LayerDoc (ours deletes layer fg, theirs edits IgnoreCameraRotation).
		oursDelLayer := base.Clone()
		oursDelLayer.Layers = nil
		theirsModLayer := base.Clone()
		theirsModLayer.Layers[0].IgnoreCameraRotation = true
		resDelLayer, err := sceneformat.Merge(base, oursDelLayer, theirsModLayer)
		if err != nil {
			t.Fatalf("Merge delete-modify layer: %v", err)
		}
		if len(resDelLayer.Conflicts) != 1 || resDelLayer.Conflicts[0].Kind != sceneformat.ConflictDeleteModify || resDelLayer.Conflicts[0].Scope != "layer" {
			t.Fatalf("delete-modify layer conflicts = %+v, want 1 ConflictDeleteModify on layer", resDelLayer.Conflicts)
		}

		// Delete-modify on LayerOverride (ours deletes sky override, theirs edits FollowViewportScale).
		oursDelOv := base.Clone()
		oursDelOv.LayerOverrides = nil
		theirsModOv := base.Clone()
		ov := theirsModOv.LayerOverrides["sky"]
		ov.FollowViewportScale = sceneformat.Float32(0.5)
		theirsModOv.LayerOverrides["sky"] = ov
		resDelOv, err := sceneformat.Merge(base, oursDelOv, theirsModOv)
		if err != nil {
			t.Fatalf("Merge delete-modify layerOverride: %v", err)
		}
		if len(resDelOv.Conflicts) != 1 || resDelOv.Conflicts[0].Kind != sceneformat.ConflictDeleteModify || resDelOv.Conflicts[0].Scope != "layerOverride" {
			t.Fatalf("delete-modify layerOverride conflicts = %+v, want 1 ConflictDeleteModify on layerOverride", resDelOv.Conflicts)
		}

		// ConflictField on LayerOverride new field (both sides set different LimitEndX).
		oursOv := base.Clone()
		o1 := oursOv.LayerOverrides["sky"]
		o1.LimitEndX = sceneformat.Float32(100)
		oursOv.LayerOverrides["sky"] = o1
		theirsOv := base.Clone()
		o2 := theirsOv.LayerOverrides["sky"]
		o2.LimitEndX = sceneformat.Float32(200)
		theirsOv.LayerOverrides["sky"] = o2
		resOvField, err := sceneformat.Merge(base, oursOv, theirsOv)
		if err != nil {
			t.Fatalf("Merge layerOverride field conflict: %v", err)
		}
		if len(resOvField.Conflicts) != 1 || resOvField.Conflicts[0].Kind != sceneformat.ConflictField ||
			resOvField.Conflicts[0].Scope != "layerOverride" || resOvField.Conflicts[0].Field != "limitEndX" {
			t.Fatalf("layerOverride field conflict = %+v, want ConflictField layerOverride.limitEndX", resOvField.Conflicts)
		}
	})

	// 3. One-sided limits (LimitBeginX without LimitEndX and LimitEndX without LimitBeginX)
	// through YAML round-trip + Build + RenderBuilt + HitTest.
	t.Run("one_sided_limits_roundtrip_draw_hittest", func(t *testing.T) {
		raw := `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: One Sided Limits
virtualWidth: 100
virtualHeight: 100
backgroundColor: '#000000'
camera:
  x: -200
layers:
  - name: begin_only
    space: world
    limitBeginX: 0
    objects:
      - id: b
        x: 10
        originX: 8
        originY: 8
        sprite:
          atlas: fx
          frame: box
  - name: end_only
    space: world
    limitEndX: 20
    objects:
      - id: e
        x: 20
        "y": 20
        originX: 8
        originY: 8
        sprite:
          atlas: fx
          frame: box
`
		doc, err := sceneformat.Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse one-sided: %v", err)
		}
		enc, err := sceneformat.Encode(doc)
		if err != nil || string(enc) != raw {
			t.Fatalf("Encode one-sided mismatch (err=%v):\n%s\nwant:\n%s", err, enc, raw)
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build one-sided: %v", err)
		}
		// At cam.X=-200: begin_only clamps to 0 -> object b at (10,0) draws at view (60, 50).
		imgLo, err := sceneformat.RenderBuilt(built, 100, 100)
		if err != nil {
			t.Fatalf("RenderBuilt low: %v", err)
		}
		if px := imgLo.RGBAAt(60, 50); px.R < 200 {
			t.Fatalf("begin_only clamped pixel (60,50) = %+v, want red", px)
		}
		if hit := built.HitTest(60, 50); hit == nil || hit.ID != "b" {
			t.Fatalf("begin_only HitTest(60,50) = %v, want b", hit)
		}

		// Move cam.X=+300: begin_only is unbounded above (moves off-screen),
		// end_only clamps to 20 -> object e at (20,20) draws at view (50, 70).
		built.Camera.X = 300
		imgHi, err := sceneformat.RenderBuilt(built, 100, 100)
		if err != nil {
			t.Fatalf("RenderBuilt high: %v", err)
		}
		if px := imgHi.RGBAAt(50, 70); px.R < 200 {
			t.Fatalf("end_only clamped pixel (50,70) = %+v, want red", px)
		}
		if hit := built.HitTest(50, 70); hit == nil || hit.ID != "e" {
			t.Fatalf("end_only HitTest(50,70) = %v, want e", hit)
		}
		if hit := built.HitTest(60, 50); hit != nil {
			t.Fatalf("begin_only unbounded positive unexpectedly hit %v", hit)
		}
	})

	// 4. layerCameraParams float32 overflow/underflow guard on Camera.Zoom * FollowViewportScale.
	t.Run("follow_viewport_zoom_overflow_underflow", func(t *testing.T) {
		for _, tc := range []struct {
			name    string
			camZoom float32
			fvScale float32
		}{
			{"overflow", 1e25, 1e20},
			{"underflow", 1e-25, 1e-25},
		} {
			t.Run(tc.name, func(t *testing.T) {
				doc := &sceneformat.SceneDoc{
					Version:         4,
					VirtualWidth:    100,
					VirtualHeight:   100,
					BackgroundColor: "#000000",
					Camera:          &sceneformat.CameraDoc{X: 0, Y: 0, Zoom: sceneformat.Float32(tc.camZoom)},
					Layers: []sceneformat.LayerDoc{{
						Name:                "hud_fv",
						Space:               sceneformat.SpaceScreen,
						FollowViewport:      true,
						FollowViewportScale: tc.fvScale,
						Objects: []sceneformat.ObjectDoc{{
							ID: "box", X: 0, Y: 0, OriginX: 8, OriginY: 8,
							Sprite: &sceneformat.SpriteRef{Atlas: "fx", Frame: "box"},
						}},
					}},
				}
				built, err := sceneformat.Build(doc, res)
				if err != nil {
					t.Fatalf("Build %s: %v", tc.name, err)
				}
				// Overflow/underflow falls back to zoom=1 so 16x16 box at (0,0) renders centered at (50,50)
				// and HitTest works cleanly without Inf/NaN.
				img, err := sceneformat.RenderBuilt(built, 100, 100)
				if err != nil {
					t.Fatalf("RenderBuilt %s: %v", tc.name, err)
				}
				if px := img.RGBAAt(50, 50); px.R < 200 {
					t.Fatalf("%s fallback pixel (50,50) = %+v, want red", tc.name, px)
				}
				if hit := built.HitTest(50, 50); hit == nil || hit.ID != "box" {
					t.Fatalf("%s fallback HitTest(50,50) = %v, want box", tc.name, hit)
				}
				if hit := built.HitTest(30, 50); hit != nil {
					t.Fatalf("%s fallback outside HitTest(30,50) = %v, want nil", tc.name, hit)
				}
			})
		}
	})
}
