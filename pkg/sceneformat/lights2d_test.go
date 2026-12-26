package sceneformat_test

import (
	"bytes"
	"math"
	"reflect"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const litSceneYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Lit Crypt
virtualWidth: 320
virtualHeight: 180
backgroundColor: '#141824'
ambientColor: rgba(12, 16, 30, 0.85)
layers:
  - name: world
    space: world
    objects:
      - id: torch
        x: 80
        "y": 90
        components:
          light2d:
            castShadows: true
            color: '#ffaa44'
            enabled: true
            falloff: 2
            intensity: 1.2
            kind: point
            radius: 160
            version: 1
      - id: spot
        x: 240
        "y": 90
        rotation: 0.5
        components:
          light2d:
            angle: 1.0
            castShadows: true
            color: '#66ccff'
            direction: 0.25
            enabled: true
            intensity: 0.9
            kind: spot
            radius: 140
            version: 1
      - id: pillar
        x: 140
        "y": 90
        components:
          occluder2d:
            enabled: true
            height: 40
            shape: rect
            version: 1
            width: 20
      - id: wedge
        x: 200
        "y": 140
        components:
          occluder2d:
            enabled: true
            points: [[-16, -12], [16, -12], [0, 14]]
            shape: polygon
            version: 1
`

func TestLights2DSceneParseRoundTripAndBuild(t *testing.T) {
	reg := sceneformat.Lights2DComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(litSceneYAML), sceneformat.ParseOptions{
		File:       "scenes/lit_crypt.scene.yaml",
		Components: reg,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	if doc.AmbientColor != "rgba(12, 16, 30, 0.85)" {
		t.Fatalf("AmbientColor = %q", doc.AmbientColor)
	}

	// Deterministic round-trip: Encode -> Parse -> Encode must match byte for byte.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v\n%s", err, enc1)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode round-trip: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("scene round-trip differed:\nenc1:\n%s\nenc2:\n%s", enc1, enc2)
	}
	if !strings.Contains(string(enc1), "points: [[-16, -12], [16, -12], [0, 14]]") {
		t.Fatalf("expected canonical flow point list in encoded YAML:\n%s", enc1)
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if !built.HasAmbient || built.Lights2D == nil {
		t.Fatalf("expected BuiltScene.Lights2D to be populated (HasAmbient=%v)", built.HasAmbient)
	}
	wantAmbient, _ := core.ParseColor("rgba(12, 16, 30, 0.85)")
	if built.Lights2D.Ambient != wantAmbient {
		t.Fatalf("Ambient = %#x, want %#x", built.Lights2D.Ambient, wantAmbient)
	}
	if len(built.Lights2D.Lights) != 2 {
		t.Fatalf("len(Lights) = %d, want 2", len(built.Lights2D.Lights))
	}
	if len(built.Lights2D.Occluders) != 2 {
		t.Fatalf("len(Occluders) = %d, want 2", len(built.Lights2D.Occluders))
	}

	torch := built.Lights2D.Lights[0]
	if torch.X != 80 || torch.Y != 90 || torch.Radius != 160 || !torch.CastShadows {
		t.Fatalf("torch = %+v", torch)
	}
	// Spotlight combines object rotation (0.5) + local direction (0.25) = 0.75 rad.
	spot := built.Lights2D.Lights[1]
	if !(math.Abs(float64(spot.ConeAngle-0.75)) <= 1e-4) || !(math.Abs(float64(spot.ConeSpread-1.0)) <= 1e-4) {
		t.Fatalf("spot ConeAngle=%v ConeSpread=%v, want 0.75 and 1.0", spot.ConeAngle, spot.ConeSpread)
	}

	// Verify shadow occlusion behind pillar.
	onlyTorch := &lights2d.Scene{
		Ambient:   built.Lights2D.Ambient,
		Lights:    []*lights2d.Light{torch},
		Occluders: built.Lights2D.Occluders,
	}
	litR, _, _ := onlyTorch.EvaluateAt(110, 90)
	shadR, _, _ := onlyTorch.EvaluateAt(180, 90)
	if !(litR > shadR+0.2) {
		t.Fatalf("expected front of pillar (r=%v) to be significantly brighter than shadowed side (r=%v)", litR, shadR)
	}
}

func TestLights2DDrawEmitsSameOpsAsDirectLightsScene(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(litSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	bgColor, _ := core.ParseColor("#141824")
	bounds := core.Bounds{Size: core.Size{Width: 320, Height: 180}}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "built", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				built.Draw(d)
			}},
			core.Canvas{TestID: "direct", Style: core.Style{Width: core.Pt(320), Height: core.Pt(180)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.Save().SetFillColor(bgColor).FillRect(0, 0, 320, 180).Restore()
				built.Lights2D.Draw(d, bounds)
			}},
		}}
	})
	sameOps(t, app.Find("built").Drawing, app.Find("direct").Drawing)
}

func TestLights2DTilemapCollisionOccluders(t *testing.T) {
	tilesetYAML := `version: 1
name: walls
tileWidth: 16
tileHeight: 16
columns: 1
tileCount: 1
image: tiles.png
tiles:
  - id: 0
    solid: true
`
	sceneYAML := `version: 2
name: Tile Shadow
virtualWidth: 160
virtualHeight: 160
ambientColor: rgba(0, 0, 0, 0.8)
layers:
  - name: world
    space: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 5
      height: 5
      tilesetFile: walls.tileset.yaml
      tileLayers:
        - name: solid
          rows:
            - ". . . . ."
            - ". . 0 . ."
            - ". . 0 . ."
            - ". . 0 . ."
            - ". . . . ."
    objects:
      - id: wall_occ
        components:
          occluder2d:
            shape: tilemap
            version: 1
      - id: lamp
        x: 16
        "y": 40
        components:
          light2d:
            castShadows: true
            color: '#ffffff'
            intensity: 1
            kind: point
            radius: 120
            version: 1
`
	resolver := sceneformat.FSAssets{
		FS: fstest.MapFS{
			"walls.tileset.yaml": &fstest.MapFile{Data: []byte(tilesetYAML)},
		},
	}
	doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{
		Components: sceneformat.Lights2DComponentRegistry(),
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Lights2D == nil || len(built.Lights2D.Occluders) == 0 {
		t.Fatalf("expected tilemap collision occluders, got %+v", built.Lights2D)
	}
	// Light at (16, 40) is blocked by solid column x=[32..48], y=[16..64]:
	// point (24, 40) is lit, point (64, 40) is in shadow.
	frontR, _, _ := built.Lights2D.EvaluateAt(24, 40)
	backR, _, _ := built.Lights2D.EvaluateAt(64, 40)
	if !(frontR > backR+0.2) {
		t.Fatalf("expected tilemap occluder to cast shadow: front=%v back=%v", frontR, backR)
	}
}

func TestLights2DTilemapOccluderPhysicsLayer(t *testing.T) {
	// The same wedge polygon, once as the tile's default collision shape and once on its "collision" physics layer.
	defaultTileset := `version: 1
name: walls
tileWidth: 16
tileHeight: 16
columns: 1
tileCount: 1
image: tiles.png
tiles:
  - id: 0
    solid: true
    shapes:
      - kind: polygon
        points: [[0, 0], [16, 0], [8, 16]]
`
	layerTileset := `version: 2
name: walls
tileWidth: 16
tileHeight: 16
columns: 1
tileCount: 1
image: tiles.png
physicsLayers:
  - name: collision
tiles:
  - id: 0
    physics:
      collision:
        shapes:
          - kind: polygon
            points: [[0, 0], [16, 0], [8, 16]]
`
	build := func(t *testing.T, tileset, occluder string) *sceneformat.BuiltScene {
		t.Helper()
		sceneYAML := `version: 2
name: Tile Shadow
virtualWidth: 160
virtualHeight: 160
ambientColor: rgba(0, 0, 0, 0.8)
layers:
  - name: world
    space: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 5
      height: 5
      tilesetFile: walls.tileset.yaml
      tileLayers:
        - name: solid
          rows:
            - ". . . . ."
            - ". . 0 . ."
            - ". . 0 . ."
            - ". . 0 . ."
            - ". . . . ."
    objects:
      - id: wall_occ
        components:
          occluder2d:
` + occluder + `
      - id: lamp
        x: 16
        "y": 40
        components:
          light2d:
            castShadows: true
            color: '#ffffff'
            intensity: 1
            kind: point
            radius: 120
            version: 1
`
		doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{Components: sceneformat.Lights2DComponentRegistry()})
		if err != nil {
			t.Fatalf("ParseWith: %v", err)
		}
		built, err := sceneformat.Build(doc, sceneformat.FSAssets{FS: fstest.MapFS{"walls.tileset.yaml": &fstest.MapFile{Data: []byte(tileset)}}})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return built
	}
	want := build(t, defaultTileset, "            shape: tilemap\n            version: 2")
	got := build(t, layerTileset, "            shape: tilemap\n            physicsLayer: collision\n            version: 2")
	if want.Lights2D == nil || len(want.Lights2D.Occluders) == 0 {
		t.Fatal("default collision shapes cast no occluders")
	}
	if got.Lights2D == nil || !reflect.DeepEqual(got.Lights2D.Occluders, want.Lights2D.Occluders) {
		t.Fatalf("physicsLayer occluders = %+v, want the default-shape occluders %+v", got.Lights2D, want.Lights2D.Occluders)
	}
	for y := float32(8); y < 80; y += 8 {
		for x := float32(8); x < 80; x += 8 {
			gr, gg, gb := got.Lights2D.EvaluateAt(x, y)
			wr, wg, wb := want.Lights2D.EvaluateAt(x, y)
			if gr != wr || gg != wg || gb != wb {
				t.Fatalf("light at (%v, %v) = (%v, %v, %v), want (%v, %v, %v)", x, y, gr, gg, gb, wr, wg, wb)
			}
		}
	}

	// Without physicsLayer the tiles of the physics-layer tileset have no default collision, so nothing casts a shadow.
	none := build(t, layerTileset, "            shape: tilemap\n            version: 2")
	if none.Lights2D != nil && len(none.Lights2D.Occluders) != 0 {
		t.Fatalf("default collision of a physics-layer-only tileset cast %d occluders", len(none.Lights2D.Occluders))
	}

	// physicsLayer is a version 2 field.
	doc, err := sceneformat.ParseWith([]byte("version: 2\nlayers:\n  - name: world\n    space: world\n    objects:\n      - id: occ\n        components:\n          occluder2d:\n            shape: tilemap\n            physicsLayer: collision\n            version: 1\n"), sceneformat.ParseOptions{Components: sceneformat.Lights2DComponentRegistry()})
	if err == nil {
		_, _, err = sceneformat.ExtractOccluder2D(&doc.Layers[0].Objects[0], nil)
	}
	if err == nil || !strings.Contains(err.Error(), `"physicsLayer" requires version 2`) {
		t.Fatalf("version 1 physicsLayer: error %v", err)
	}
}

func TestLights2DValidationAndInheritance(t *testing.T) {
	// Invalid ambientColor is refused with exact field path.
	if _, err := sceneformat.Parse([]byte("version: 2\nambientColor: not-a-color\n")); err == nil || !strings.Contains(err.Error(), "ambientColor") {
		t.Fatalf("expected ambientColor validation error, got %v", err)
	}
	// currentColor parses as a deferred NSGo color with no RGBA channels, so scene data refuses it.
	if _, err := sceneformat.Parse([]byte("version: 2\nambientColor: currentColor\n")); err == nil || !strings.Contains(err.Error(), "ambientColor") {
		t.Fatalf("expected ambientColor currentColor validation error, got %v", err)
	}
	// Invalid light2d color fails Build.
	badLight := `version: 2
layers:
  - name: main
    objects:
      - id: lamp
        components:
          light2d:
            color: nope
            version: 1
`
	doc, err := sceneformat.Parse([]byte(badLight))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := sceneformat.Build(doc, nil); err == nil || !strings.Contains(err.Error(), "color") {
		t.Fatalf("expected Build to reject invalid light2d color, got %v", err)
	}

	// Inheritance carries AmbientColor from base and lets derived override it.
	fsScenes := sceneformat.FSScenes{
		FS: fstest.MapFS{
			"base.scene.yaml": &fstest.MapFile{Data: []byte("version: 2\nambientColor: '#0a0c18d0'\nlayers:\n  - name: main\n")},
		},
	}
	derivedKeep, err := sceneformat.Parse([]byte("version: 2\ninherits: base.scene.yaml\n"))
	if err != nil {
		t.Fatal(err)
	}
	resKeep, err := sceneformat.Resolve(derivedKeep, fsScenes)
	if err != nil {
		t.Fatal(err)
	}
	if resKeep.AmbientColor != "#0a0c18d0" {
		t.Fatalf("inherited AmbientColor = %q, want #0a0c18d0", resKeep.AmbientColor)
	}
	derivedOverride, err := sceneformat.Parse([]byte("version: 2\ninherits: base.scene.yaml\nambientColor: '#112233cc'\n"))
	if err != nil {
		t.Fatal(err)
	}
	resOver, err := sceneformat.Resolve(derivedOverride, fsScenes)
	if err != nil {
		t.Fatal(err)
	}
	if resOver.AmbientColor != "#112233cc" {
		t.Fatalf("overridden AmbientColor = %q, want #112233cc", resOver.AmbientColor)
	}
}

func TestSyncLights2DPreservesLightComposite(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(litSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := built.Lights2D.EffectiveLightComposite(); got != core.CompositeLighter {
		t.Fatalf("initial EffectiveLightComposite() = %v, want CompositeLighter", got)
	}

	// Default unset stays default across SyncLights2D.
	if err := built.SyncLights2D(); err != nil {
		t.Fatalf("SyncLights2D (default): %v", err)
	}
	if built.Lights2D.LightComposite != 0 || built.Lights2D.EffectiveLightComposite() != core.CompositeLighter {
		t.Fatalf("after default SyncLights2D: field=%v effective=%v, want 0 / CompositeLighter",
			built.Lights2D.LightComposite, built.Lights2D.EffectiveLightComposite())
	}

	// Explicit SetLightComposite(CompositeSourceOver) survives SyncLights2D.
	built.Lights2D.SetLightComposite(core.CompositeSourceOver)
	if err := built.SyncLights2D(); err != nil {
		t.Fatalf("SyncLights2D (SourceOver): %v", err)
	}
	if got := built.Lights2D.EffectiveLightComposite(); got != core.CompositeSourceOver {
		t.Fatalf("after SourceOver SyncLights2D: EffectiveLightComposite() = %v, want CompositeSourceOver", got)
	}

	// Direct non-zero assignment survives SyncLights2D.
	built.Lights2D.LightComposite = core.CompositeScreen
	if err := built.SyncLights2D(); err != nil {
		t.Fatalf("SyncLights2D (Screen): %v", err)
	}
	if got := built.Lights2D.EffectiveLightComposite(); got != core.CompositeScreen {
		t.Fatalf("after Screen SyncLights2D: EffectiveLightComposite() = %v, want CompositeScreen", got)
	}

	// Mode and BufferScale survive SyncLights2D.
	built.Lights2D.Mode = lights2d.Overlay
	built.Lights2D.BufferScale = 0.5
	if err := built.SyncLights2D(); err != nil {
		t.Fatalf("SyncLights2D (Mode/BufferScale): %v", err)
	}
	if built.Lights2D.Mode != lights2d.Overlay || built.Lights2D.BufferScale != 0.5 {
		t.Fatalf("after SyncLights2D: Mode=%v BufferScale=%v, want Overlay / 0.5", built.Lights2D.Mode, built.Lights2D.BufferScale)
	}
}

type mapImageResolver map[string]core.ImageSource

func (m mapImageResolver) Atlas(string) (*sprite.Atlas, error) { return nil, nil }

func (m mapImageResolver) Image(p string) (core.ImageSource, error) {
	if src, ok := m[p]; ok {
		return src, nil
	}
	return core.ImageSource{URI: p}, nil
}

const litSceneV2YAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Lit Crypt V2
virtualWidth: 320
virtualHeight: 180
backgroundColor: '#141824'
ambientColor: '#141a2a'
layers:
  - name: dungeon
    space: world
    lightMask: 1
    objects:
      - id: torch
        x: 80
        "y": 90
        components:
          light2d:
            blend: add
            castShadows: true
            color: '#ffaa44'
            enabled: true
            falloff: 2
            height: 40
            intensity: 1.2
            itemMask: 1
            kind: point
            radius: 160
            shadowColor: '#281048aa'
            shadowMask: 1
            shadowSoftness: 6
            texture: lights/window_cookie.png
            textureScale: 1.5
            version: 2
      - id: moon
        rotation: 0.4
        components:
          light2d:
            blend: add
            castShadows: true
            color: '#99bbff'
            direction: 0.2
            enabled: true
            energy: 0.6
            height: 0.7
            itemMask: 3
            kind: directional
            maxDistance: 240
            shadowColor: '#0e142880'
            shadowMask: 1
            shadowSoftness: 0.08
            version: 2
      - id: drain
        x: 220
        "y": 90
        components:
          light2d:
            blend: subtract
            castShadows: false
            color: '#ffffff'
            enabled: true
            intensity: 0.7
            kind: point
            radius: 70
            version: 2
      - id: pillar
        x: 140
        "y": 90
        components:
          occluder2d:
            enabled: true
            height: 40
            lightMask: 1
            shape: rect
            version: 2
            width: 20
      - id: ghost_wall
        x: 180
        "y": 90
        components:
          occluder2d:
            enabled: true
            height: 40
            lightMask: 2
            shape: rect
            version: 2
            width: 12
      - id: rune
        x: 100
        "y": 40
        lightMask: 0
  - name: canopy
    space: world
    lightMask: 2
  - name: emissive_fx
    space: world
    lightMask: 0
`

func TestLights2DComponentV2RoundTripBuildAndDeps(t *testing.T) {
	reg := sceneformat.Lights2DComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(litSceneV2YAML), sceneformat.ParseOptions{
		File:       "scenes/lit_crypt_v2.scene.yaml",
		Components: reg,
	})
	if err != nil {
		t.Fatalf("ParseWith v2: %v", err)
	}

	// Lossless deterministic YAML round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode v2: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith v2 round-trip: %v\n%s", err, enc1)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode v2 round-trip: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("v2 round-trip differed:\nenc1:\n%s\nenc2:\n%s", enc1, enc2)
	}

	// Dependencies must include light2d.texture as an image dependency.
	deps, err := sceneformat.Dependencies(doc, nil)
	if err != nil {
		t.Fatalf("Dependencies: %v", err)
	}
	foundTexDep := false
	for _, dep := range deps {
		if dep.Kind == sceneformat.DependencyImage && dep.Path == "lights/window_cookie.png" {
			foundTexDep = true
		}
	}
	if !foundTexDep {
		t.Fatalf("Dependencies = %+v, want image lights/window_cookie.png", deps)
	}

	cookieSrc := core.ImageSource{URI: "resolved://cookie", Size: core.Size{Width: 64, Height: 64}}
	built, err := sceneformat.Build(doc, mapImageResolver{"lights/window_cookie.png": cookieSrc})
	if err != nil {
		t.Fatalf("Build v2: %v", err)
	}
	if built.Lights2D == nil {
		t.Fatal("expected BuiltScene.Lights2D")
	}
	if len(built.Lights2D.Lights) != 2 {
		t.Fatalf("len(Lights) = %d, want 2 (torch + drain)", len(built.Lights2D.Lights))
	}
	if len(built.Lights2D.DirectionalLights) != 1 {
		t.Fatalf("len(DirectionalLights) = %d, want 1 (moon)", len(built.Lights2D.DirectionalLights))
	}
	if len(built.Lights2D.Occluders) != 2 {
		t.Fatalf("len(Occluders) = %d, want 2 (pillar + ghost_wall)", len(built.Lights2D.Occluders))
	}

	torch := built.Lights2D.Lights[0]
	if torch.Texture.URI != "resolved://cookie" || torch.TextureScale != 1.5 {
		t.Errorf("torch texture = (%+v, scale=%v), want resolved://cookie scale=1.5", torch.Texture, torch.TextureScale)
	}
	if torch.Blend != lights2d.BlendAdd || torch.ShadowSoftness != 6 || torch.Height != 40 || torch.ItemMask != 1 || torch.ShadowMask != 1 {
		t.Errorf("torch v2 fields mismatch: %+v", torch)
	}
	wantShadowCol, _ := core.ParseColor("#281048aa")
	if torch.ShadowColor != wantShadowCol {
		t.Errorf("torch ShadowColor = %#x, want %#x", torch.ShadowColor, wantShadowCol)
	}

	drain := built.Lights2D.Lights[1]
	if drain.Blend != lights2d.BlendSubtract || drain.CastShadows {
		t.Errorf("drain light = %+v, want BlendSubtract and CastShadows=false", drain)
	}

	moon := built.Lights2D.DirectionalLights[0]
	if !(math.Abs(float64(moon.Angle-0.6)) <= 1e-4) || moon.Energy != 0.6 || moon.MaxDistance != 240 || moon.ItemMask != 3 || moon.ShadowMask != 1 {
		t.Errorf("moon directional light = %+v", moon)
	}
	if built.Lights2D.Occluders[0].LightMask != 1 || built.Lights2D.Occluders[1].LightMask != 2 {
		t.Errorf("occluder lightMasks = (%d, %d), want (1, 2)", built.Lights2D.Occluders[0].LightMask, built.Lights2D.Occluders[1].LightMask)
	}

	// Verify layer and object light masks.
	if built.Layer("dungeon").LightMask != 1 || built.Layer("canopy").LightMask != 2 || built.Layer("emissive_fx").LightMask != 0 {
		t.Errorf("layer lightMasks = (%d, %d, %d), want (1, 2, 0)",
			built.Layer("dungeon").LightMask, built.Layer("canopy").LightMask, built.Layer("emissive_fx").LightMask)
	}
	if built.Object("rune").LightMask != 0 || built.Object("torch").LightMask != 1 {
		t.Errorf("object lightMasks = (rune:%d, torch:%d), want (0, 1)",
			built.Object("rune").LightMask, built.Object("torch").LightMask)
	}
}

func TestLights2DV1RefusesV2FieldsAndUnknownFields(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "v1 directional refused",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: sun\n        components:\n          light2d:\n            version: 1\n            kind: directional\n",
			want: "requires version 2",
		},
		{
			name: "v1 blend refused",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        components:\n          light2d:\n            version: 1\n            blend: subtract\n",
			want: "requires version 2",
		},
		{
			name: "v1 occluder lightMask refused",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        components:\n          occluder2d:\n            version: 1\n            lightMask: 2\n",
			want: "requires version 2",
		},
		{
			name: "v3 layer lightMask refused",
			yaml: "version: 3\nlayers:\n  - name: w\n    lightMask: 0\n",
			want: "lightMask needs version 4",
		},
		{
			name: "v3 object lightMask refused",
			yaml: "version: 3\nlayers:\n  - name: w\n    objects:\n      - id: a\n        lightMask: 0\n",
			want: "lightMask needs version 4",
		},
		{
			name: "v2 unknown field refused",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        components:\n          light2d:\n            version: 2\n            unknownKey: 123\n",
			want: "unknown",
		},
		{
			name: "invalid shadowColor refused",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        components:\n          light2d:\n            version: 2\n            shadowColor: not-a-color\n",
			want: "shadowColor",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(tc.yaml))
			if err != nil {
				if !strings.Contains(err.Error(), tc.want) {
					t.Fatalf("Parse error = %v, want %q", err, tc.want)
				}
				return
			}
			if _, err := sceneformat.Build(doc, nil); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Build error = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestBuiltSceneLightMaskUnlitLayerAndUnlitObjectDrawAfterLights(t *testing.T) {
	atlas := makeDemoAtlas(t)
	res := sceneformat.AtlasMap{"demo": atlas}

	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		VirtualWidth:    240,
		VirtualHeight:   120,
		BackgroundColor: "#000000",
		AmbientColor:    "#080808",
		Layers: []sceneformat.LayerDoc{
			{
				Name:      "lit",
				Space:     sceneformat.SpaceWorld,
				LightMask: sceneformat.Uint32(1),
				Objects: []sceneformat.ObjectDoc{
					{ID: "lit_hero", X: 20, Y: 20, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"}},
					{ID: "unlit_lantern", X: 90, Y: 20, LightMask: sceneformat.Uint32(0), Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "lantern"}},
				},
			},
			{
				Name:      "unlit_layer",
				Space:     sceneformat.SpaceWorld,
				LightMask: sceneformat.Uint32(0),
				Objects: []sceneformat.ObjectDoc{
					{ID: "unlit_hero", X: 160, Y: 20, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"}},
				},
			},
		},
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := core.NewDrawing(nil)
	built.Draw(d)

	img, err := nsgotest.Render(d, core.Size{Width: 240, Height: 120}, 1)
	if err != nil {
		if strings.Contains(err.Error(), "no windowless") {
			t.Skip("no windowless player")
		}
		t.Fatalf("nsgotest.Render: %v", err)
	}
	// lit_hero bright silver torso at (20+18, 20+38)=(38, 58) is darkened by #080808 ambient.
	pLit := img.RGBAAt(38, 58)
	// unlit_hero bright silver torso at (160+18, 20+38)=(178, 58) on LightMask: 0 layer stays bright.
	pUnlitLayer := img.RGBAAt(178, 58)
	// unlit_lantern glow at (90+12, 20+32)=(102, 52) on lit layer with LightMask: 0 stays bright.
	pUnlitObj := img.RGBAAt(102, 52)

	if pLit.R > 25 {
		t.Errorf("lit_hero under dark ambient = %+v, want darkened (R<=25)", pLit)
	}
	if pUnlitLayer.R < 150 {
		t.Errorf("unlit_hero on unlit layer = %+v, want bright (R>=150)", pUnlitLayer)
	}
	if pUnlitObj.R < 200 {
		t.Errorf("unlit_lantern object on lit layer = %+v, want bright (R>=200)", pUnlitObj)
	}
}

func TestBuiltSceneUnlitLayerBelowLitLayerKeepsOrderAndBrightness(t *testing.T) {
	atlas := makeDemoAtlas(t)
	res := sceneformat.AtlasMap{"demo": atlas}

	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		VirtualWidth:    240,
		VirtualHeight:   120,
		BackgroundColor: "#000000",
		AmbientColor:    "#080808",
		Layers: []sceneformat.LayerDoc{
			{
				Name:      "sky",
				Space:     sceneformat.SpaceWorld,
				LightMask: sceneformat.Uint32(0),
				Objects: []sceneformat.ObjectDoc{
					{ID: "sky_hero", X: 20, Y: 20, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"}},
					{ID: "sky_lantern", X: 90, Y: 20, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "lantern"}},
				},
			},
			{
				Name:  "ground",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{ID: "ground_hero", X: 20, Y: 20, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"}},
				},
			},
		},
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := core.NewDrawing(nil)
	built.Draw(d)

	img, err := nsgotest.Render(d, core.Size{Width: 240, Height: 120}, 1)
	if err != nil {
		if strings.Contains(err.Error(), "no windowless") {
			t.Skip("no windowless player")
		}
		t.Fatalf("nsgotest.Render: %v", err)
	}
	// The lit ground_hero draws above the unlit sky_hero at the same spot, so the darkened ground sprite shows.
	if p := img.RGBAAt(38, 58); p.R > 25 {
		t.Errorf("ground_hero over sky_hero = %+v, want the darkened lit sprite on top (R<=25)", p)
	}
	// The ground's light pass must not darken the unlit sky drawn beneath it.
	if p := img.RGBAAt(102, 52); p.R < 200 {
		t.Errorf("sky_lantern on the unlit layer below = %+v, want bright (R>=200)", p)
	}
}

func TestLights2DCullModePolylineTextureOffsetRangesAndLighting2DYAML(t *testing.T) {
	const fullYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Advanced 2D Lighting
virtualWidth: 320
virtualHeight: 180
ambientColor: rgba(16, 20, 32, 0.9)
lighting2d:
  mode: multiply
  bufferScale: 0.5
  lightComposite: screen
layers:
  - name: bg
    space: world
    order: -1
  - name: world
    space: world
    order: 0
    objects:
      - id: flashlight
        x: 60
        "y": 90
        components:
          light2d:
            blend: add
            castShadows: true
            color: '#ffffff'
            direction: 0
            enabled: true
            intensity: 1
            kind: point
            radius: 140
            rangeLayerMax: 1
            rangeLayerMin: 0
            rangeZMax: 10
            rangeZMin: -5
            textureOffsetX: 24
            textureOffsetY: -6
            version: 2
      - id: sun
        components:
          light2d:
            blend: add
            castShadows: true
            color: '#88bbff'
            direction: 0.5
            enabled: true
            energy: 0.6
            kind: directional
            rangeLayerMax: 0
            rangeLayerMin: -2
            rangeZMax: -1
            rangeZMin: -10
            version: 2
      - id: wall_onesided
        x: 120
        "y": 90
        components:
          occluder2d:
            cullMode: counterClockwise
            enabled: true
            height: 60
            shape: rect
            version: 2
            width: 40
      - id: curtain_open_poly
        x: 180
        "y": 90
        components:
          occluder2d:
            closed: false
            cullMode: clockwise
            enabled: true
            points: [[0, -20], [0, 20], [40, 20]]
            shape: polygon
            version: 2
      - id: fence_polyline
        x: 240
        "y": 90
        components:
          occluder2d:
            cullMode: disabled
            enabled: true
            points: [[0, -20], [20, 0], [0, 20]]
            shape: polyline
            version: 2
`
	reg := sceneformat.Lights2DComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(fullYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	if doc.Lighting2D == nil || doc.Lighting2D.Mode != sceneformat.Lighting2DMultiply ||
		doc.Lighting2D.BufferScale == nil || *doc.Lighting2D.BufferScale != 0.5 ||
		doc.Lighting2D.LightComposite != sceneformat.Lighting2DCompositeScreen {
		t.Fatalf("Lighting2D = %+v", doc.Lighting2D)
	}

	// Deterministic YAML round-trip.
	enc1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	doc2, err := sceneformat.ParseWith(enc1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith round-trip: %v\n%s", err, enc1)
	}
	enc2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode round-trip: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\nenc1:\n%s\nenc2:\n%s", enc1, enc2)
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ls := built.Lights2D
	if ls == nil {
		t.Fatal("expected BuiltScene.Lights2D to be non-nil")
	}
	if ls.Mode != lights2d.Multiply || ls.BufferScale != 0.5 || ls.EffectiveLightComposite() != core.CompositeScreen {
		t.Fatalf("Lights2D scene config = mode:%v scale:%v comp:%v, want multiply/0.5/screen",
			ls.Mode, ls.BufferScale, ls.EffectiveLightComposite())
	}

	if len(ls.Lights) != 1 || len(ls.DirectionalLights) != 1 || len(ls.Occluders) != 3 {
		t.Fatalf("counts lights=%d dir=%d occ=%d, want 1/1/3", len(ls.Lights), len(ls.DirectionalLights), len(ls.Occluders))
	}
	fl := ls.Lights[0]
	if fl.TextureOffset.X != 24 || fl.TextureOffset.Y != -6 {
		t.Fatalf("TextureOffset = %+v, want (24, -6)", fl.TextureOffset)
	}
	if fl.RangeLayerMin == nil || *fl.RangeLayerMin != 0 || fl.RangeLayerMax == nil || *fl.RangeLayerMax != 1 ||
		fl.RangeZMin == nil || *fl.RangeZMin != -5 || fl.RangeZMax == nil || *fl.RangeZMax != 10 {
		t.Fatalf("flashlight ranges = layer:[%v,%v] z:[%v,%v]", fl.RangeLayerMin, fl.RangeLayerMax, fl.RangeZMin, fl.RangeZMax)
	}
	sun := ls.DirectionalLights[0]
	if sun.RangeLayerMin == nil || *sun.RangeLayerMin != -2 || sun.RangeLayerMax == nil || *sun.RangeLayerMax != 0 ||
		sun.RangeZMin == nil || *sun.RangeZMin != -10 || sun.RangeZMax == nil || *sun.RangeZMax != -1 {
		t.Fatalf("sun ranges = layer:[%v,%v] z:[%v,%v]", sun.RangeLayerMin, sun.RangeLayerMax, sun.RangeZMin, sun.RangeZMax)
	}
	if ls.Occluders[0].CullMode != lights2d.CullCounterClockwise || ls.Occluders[0].Open {
		t.Fatalf("wall_onesided = cull:%v open:%v, want counterClockwise/false", ls.Occluders[0].CullMode, ls.Occluders[0].Open)
	}
	if ls.Occluders[1].CullMode != lights2d.CullClockwise || !ls.Occluders[1].Open {
		t.Fatalf("curtain_open_poly = cull:%v open:%v, want clockwise/true", ls.Occluders[1].CullMode, ls.Occluders[1].Open)
	}
	if ls.Occluders[2].CullMode != lights2d.CullDisabled || !ls.Occluders[2].Open {
		t.Fatalf("fence_polyline = cull:%v open:%v, want disabled/true", ls.Occluders[2].CullMode, ls.Occluders[2].Open)
	}

	// SyncLights2D preserves runtime Go overrides while Doc.Lighting2D is unchanged,
	// and picks up edits when Doc.Lighting2D changes.
	built.Lights2D.BufferScale = 0.75
	if err := built.SyncLights2D(); err != nil {
		t.Fatalf("SyncLights2D (unchanged doc): %v", err)
	}
	if built.Lights2D.Mode != lights2d.Multiply || built.Lights2D.BufferScale != 0.75 {
		t.Fatalf("SyncLights2D lost runtime override: mode=%v scale=%v", built.Lights2D.Mode, built.Lights2D.BufferScale)
	}
	built.Doc.Lighting2D = &sceneformat.Lighting2DDoc{
		Mode:           sceneformat.Lighting2DOverlay,
		BufferScale:    sceneformat.Float32(1.0),
		LightComposite: sceneformat.Lighting2DCompositeSourceOver,
	}
	if err := built.SyncLights2D(); err != nil {
		t.Fatalf("SyncLights2D (edited doc.Lighting2D): %v", err)
	}
	if built.Lights2D.Mode != lights2d.Overlay || built.Lights2D.BufferScale != 1.0 || built.Lights2D.EffectiveLightComposite() != core.CompositeSourceOver {
		t.Fatalf("SyncLights2D did not apply updated Doc.Lighting2D: mode=%v scale=%v comp=%v",
			built.Lights2D.Mode, built.Lights2D.BufferScale, built.Lights2D.EffectiveLightComposite())
	}

	// Clone, Resolve (inheritance), and Merge carry Lighting2D cleanly.
	cloned := doc.Clone()
	*cloned.Lighting2D.BufferScale = 0.25
	if *doc.Lighting2D.BufferScale != 1.0 {
		t.Fatalf("Clone shared Lighting2D.BufferScale pointer: got %v, want 1.0", *doc.Lighting2D.BufferScale)
	}
	fsScenes := sceneformat.FSScenes{
		FS: fstest.MapFS{
			"base.scene.yaml": &fstest.MapFile{Data: []byte("version: 4\nlighting2d:\n  mode: multiply\n  bufferScale: 0.5\nlayers:\n  - name: world\n")},
		},
	}
	derivedKeep, err := sceneformat.Parse([]byte("version: 4\ninherits: base.scene.yaml\n"))
	if err != nil {
		t.Fatal(err)
	}
	resKeep, err := sceneformat.Resolve(derivedKeep, fsScenes)
	if err != nil {
		t.Fatal(err)
	}
	if resKeep.Lighting2D == nil || resKeep.Lighting2D.Mode != sceneformat.Lighting2DMultiply || *resKeep.Lighting2D.BufferScale != 0.5 {
		t.Fatalf("inherited Lighting2D = %+v", resKeep.Lighting2D)
	}
	baseM, _ := sceneformat.Parse([]byte("version: 4\nlighting2d:\n  mode: overlay\n  bufferScale: 1\n"))
	oursM := baseM.Clone()
	oursM.Lighting2D.Mode = sceneformat.Lighting2DMultiply
	theirsM := baseM.Clone()
	theirsM.Lighting2D.BufferScale = sceneformat.Float32(0.5)
	merged, err := sceneformat.Merge(baseM, oursM, theirsM)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(merged.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", merged.Conflicts)
	}
	if merged.Doc.Lighting2D.Mode != sceneformat.Lighting2DMultiply || *merged.Doc.Lighting2D.BufferScale != 0.5 {
		t.Fatalf("merged Lighting2D = %+v, want multiply / 0.5", merged.Doc.Lighting2D)
	}
}

func TestLights2DStrictValidationErrors(t *testing.T) {
	reg := sceneformat.Lights2DComponentRegistry()
	badDocs := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "unknown_lighting2d_field",
			yaml: "version: 4\nlighting2d:\n  bogus: true\n",
			want: "bogus",
		},
		{
			name: "invalid_lighting2d_mode",
			yaml: "version: 4\nlighting2d:\n  mode: screen\n",
			want: "mode",
		},
		{
			name: "zero_bufferScale",
			yaml: "version: 4\nlighting2d:\n  bufferScale: 0\n",
			want: "bufferScale",
		},
		{
			name: "too_large_bufferScale",
			yaml: "version: 4\nlighting2d:\n  bufferScale: 2.5\n",
			want: "bufferScale",
		},
		{
			name: "invalid_lightComposite",
			yaml: "version: 4\nlighting2d:\n  lightComposite: multiply\n",
			want: "lightComposite",
		},
		{
			name: "invalid_cullMode",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: w\n        components:\n          occluder2d:\n            version: 2\n            cullMode: bogus\n",
			want: "cullMode",
		},
		{
			name: "polyline_with_closed_true",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: w\n        components:\n          occluder2d:\n            version: 2\n            shape: polyline\n            closed: true\n            points: [[0, 0], [10, 0], [10, 10]]\n",
			want: "closed",
		},
		{
			name: "rect_with_closed_false",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: w\n        components:\n          occluder2d:\n            version: 2\n            shape: rect\n            closed: false\n",
			want: "closed",
		},
		{
			name: "v1_occluder_with_cullMode",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: w\n        components:\n          occluder2d:\n            version: 1\n            cullMode: clockwise\n",
			want: "version 2",
		},
		{
			name: "rangeLayerMin_gt_max",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: l\n        components:\n          light2d:\n            version: 2\n            rangeLayerMin: 3\n            rangeLayerMax: 1\n",
			want: "rangeLayerMin",
		},
		{
			name: "rangeZMin_gt_max",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: l\n        components:\n          light2d:\n            version: 2\n            rangeZMin: 0\n            rangeZMax: -2\n",
			want: "rangeZMin",
		},
		{
			name: "v1_light_with_textureOffsetX",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: l\n        components:\n          light2d:\n            version: 1\n            textureOffsetX: 12\n",
			want: "version 2",
		},
		{
			name: "unknown_light2d_field",
			yaml: "version: 4\nlayers:\n  - name: world\n    objects:\n      - id: l\n        components:\n          light2d:\n            version: 2\n            unknownKey: 1\n",
			want: "unknownKey",
		},
	}

	for _, tc := range badDocs {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil {
				_, err = sceneformat.Build(doc, nil)
			}
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestBuiltSceneDrawEnforcesLayerZeroAndNegativeZRanges(t *testing.T) {
	atlas := makeDemoAtlas(t)
	res := sceneformat.AtlasMap{"demo": atlas}

	// Build a scene in Multiply mode with black ambient and:
	// - Layer order -1: sprite at x=20 ("hero", Z=0)
	// - Layer order 0: sprite at x=90 ("hero", Z=-5) and sprite at x=160 ("hero", Z=5)
	// - Light 1 (red): rangeLayerMin=0, rangeLayerMax=0, rangeZMin=-10, rangeZMax=-1 (lights ONLY layer 0, Z=-5!)
	// - Light 2 (green): rangeLayerMin=0, rangeLayerMax=0, rangeZMin=0, rangeZMax=10 (lights ONLY layer 0, Z=5!)
	doc := &sceneformat.SceneDoc{
		Version:         sceneformat.CurrentVersion,
		VirtualWidth:    240,
		VirtualHeight:   120,
		BackgroundColor: "#000000",
		AmbientColor:    "#000000",
		Lighting2D:      &sceneformat.Lighting2DDoc{Mode: sceneformat.Lighting2DMultiply},
		Layers: []sceneformat.LayerDoc{
			{
				Name:  "back",
				Space: sceneformat.SpaceWorld,
				Order: -1,
				Objects: []sceneformat.ObjectDoc{
					{ID: "back_hero", X: 20, Y: 20, Z: -5, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"}},
				},
			},
			{
				Name:  "main",
				Space: sceneformat.SpaceWorld,
				Order: 0,
				Objects: []sceneformat.ObjectDoc{
					{ID: "neg_z_hero", X: 90, Y: 20, Z: -5, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"}},
					{ID: "pos_z_hero", X: 160, Y: 20, Z: 5, Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"}},
					{
						ID: "red_neg_z_light",
						X:  120,
						Y:  50,
						Components: map[string]any{
							"light2d": map[string]any{
								"version":       2,
								"kind":          "directional",
								"color":         "#ff0000",
								"energy":        1.0,
								"castShadows":   false,
								"rangeLayerMin": 0,
								"rangeLayerMax": 0,
								"rangeZMin":     -10,
								"rangeZMax":     -1,
							},
						},
					},
					{
						ID: "green_pos_z_light",
						X:  120,
						Y:  50,
						Components: map[string]any{
							"light2d": map[string]any{
								"version":       2,
								"kind":          "directional",
								"color":         "#00ff00",
								"energy":        1.0,
								"castShadows":   false,
								"rangeLayerMin": 0,
								"rangeLayerMax": 0,
								"rangeZMin":     0,
								"rangeZMax":     10,
							},
						},
					},
				},
			},
		},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := core.NewDrawing(nil)
	built.Draw(d)
	img, err := nsgotest.Render(d, core.Size{Width: 240, Height: 120}, 1)
	if err != nil {
		if strings.Contains(err.Error(), "no windowless") {
			t.Skip("no windowless player")
		}
		t.Fatalf("nsgotest.Render: %v", err)
	}

	// back_hero is on layer order -1 (< rangeLayerMin 0): must stay dark (neither red nor green).
	pBack := img.RGBAAt(38, 58)
	if pBack.R > 15 || pBack.G > 15 {
		t.Errorf("back_hero (layer -1) = %+v, want dark (outside rangeLayerMin=0)", pBack)
	}
	// neg_z_hero is on layer 0, Z=-5: lit by red light only.
	pNegZ := img.RGBAAt(108, 58)
	if pNegZ.R < 150 || pNegZ.G > 15 {
		t.Errorf("neg_z_hero (layer 0, Z=-5) = %+v, want red-lit only", pNegZ)
	}
	// pos_z_hero is on layer 0, Z=5: lit by green light only.
	pPosZ := img.RGBAAt(178, 58)
	if pPosZ.G < 150 || pPosZ.R > 15 {
		t.Errorf("pos_z_hero (layer 0, Z=5) = %+v, want green-lit only", pPosZ)
	}

	// Also verify DrawLayersLit splits layer order and scopes s.Lights2D automatically.
	var litRuns int
	built.DrawLayersLit(core.NewDrawing(nil), built.Layers, 240, 120,
		func(dst *core.Drawing, layer *sceneformat.BuiltLayer, part sceneformat.LightPart) {},
		func(dst *core.Drawing, mask uint32) {
			litRuns++
			built.Lights2D.DrawMask(dst, core.Bounds{Size: core.Size{Width: 240, Height: 120}}, mask)
		},
	)
	if litRuns != 2 {
		t.Fatalf("DrawLayersLit with layer range bounds invoked drawLights %d times, want 2 (split by layer Order -1 vs 0)", litRuns)
	}
}

func TestLight2DOmittedAndOneSidedRanges(t *testing.T) {
	// Regression: omitted range fields must resolve to nil (unbounded), NOT &0,
	// so YAML lights illuminate non-zero layers and non-zero Z objects by default,
	// and one-sided bounds (e.g. rangeLayerMin: 1 alone or rangeZMax: -1 alone) validate cleanly.
	rawYAML := `version: 4
name: Ranges
virtualWidth: 200
virtualHeight: 120
ambientColor: "#000000"
lighting2d:
  mode: multiply
layers:
  - name: back
    space: world
    order: -1
  - name: mid
    space: world
    order: 0
    objects:
      - id: unbounded_pt
        x: 50
        "y": 50
        components:
          light2d:
            version: 2
            kind: point
            color: "#ff0000"
            radius: 100
      - id: min_layer_only
        x: 50
        "y": 50
        components:
          light2d:
            version: 2
            kind: point
            color: "#00ff00"
            radius: 100
            rangeLayerMin: 1
      - id: max_z_only
        x: 50
        "y": 50
        components:
          light2d:
            version: 2
            kind: directional
            color: "#0000ff"
            energy: 1
            rangeZMax: -1
      - id: max_layer_only
        x: 50
        "y": 50
        components:
          light2d:
            version: 2
            kind: point
            color: "#ffffff"
            radius: 100
            rangeLayerMax: 2
  - name: front
    space: world
    order: 1
`
	reg := sceneformat.Lights2DComponentRegistry()
	doc, err := sceneformat.ParseWith([]byte(rawYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Lights2D == nil || len(built.Lights2D.Lights) != 3 || len(built.Lights2D.DirectionalLights) != 1 {
		t.Fatalf("unexpected built lights: %+v", built.Lights2D)
	}

	unbounded := built.Lights2D.Lights[0]
	if unbounded.RangeLayerMin != nil || unbounded.RangeLayerMax != nil || unbounded.RangeZMin != nil || unbounded.RangeZMax != nil {
		t.Fatalf("omitted ranges leaked non-nil pointers: layer=[%v,%v] z=[%v,%v]",
			unbounded.RangeLayerMin, unbounded.RangeLayerMax, unbounded.RangeZMin, unbounded.RangeZMax)
	}
	// Must match negative layer, positive layer, and non-zero Z.
	for _, rf := range []lights2d.RangeFilter{
		{HasLayer: true, Layer: -1, HasZ: true, Z: 5},
		{HasLayer: true, Layer: 1, HasZ: true, Z: 5},
		{HasLayer: true, Layer: 0, HasZ: true, Z: -3},
	} {
		if !unbounded.MatchesRange(rf) {
			t.Fatalf("unbounded light rejected %+v", rf)
		}
	}

	// Single unbounded light scene reports HasLayerRangeBounds()==false and HasZRangeBounds()==false.
	onlyUnbounded := &lights2d.Scene{Lights: []*lights2d.Light{unbounded}}
	if onlyUnbounded.HasLayerRangeBounds() || onlyUnbounded.HasZRangeBounds() {
		t.Fatalf("scene with only omitted-range light reported HasLayerRangeBounds=%v HasZRangeBounds=%v",
			onlyUnbounded.HasLayerRangeBounds(), onlyUnbounded.HasZRangeBounds())
	}

	// min_layer_only (rangeLayerMin: 1, rangeLayerMax: nil) matches layer >= 1, rejects layer 0.
	minLayer := built.Lights2D.Lights[1]
	if minLayer.RangeLayerMin == nil || *minLayer.RangeLayerMin != 1 || minLayer.RangeLayerMax != nil || minLayer.RangeZMin != nil || minLayer.RangeZMax != nil {
		t.Fatalf("min_layer_only ranges unexpected: layer=[%v,%v] z=[%v,%v]",
			minLayer.RangeLayerMin, minLayer.RangeLayerMax, minLayer.RangeZMin, minLayer.RangeZMax)
	}
	if minLayer.MatchesLayer(0) || !minLayer.MatchesLayer(1) || !minLayer.MatchesLayer(99) {
		t.Fatalf("min_layer_only MatchesLayer mismatch")
	}

	// max_z_only (rangeZMax: -1, rangeZMin: nil) matches Z <= -1, rejects Z == 0.
	maxZ := built.Lights2D.DirectionalLights[0]
	if maxZ.RangeZMin != nil || maxZ.RangeZMax == nil || *maxZ.RangeZMax != -1 || maxZ.RangeLayerMin != nil || maxZ.RangeLayerMax != nil {
		t.Fatalf("max_z_only ranges unexpected")
	}
	if !maxZ.MatchesZ(-10) || !maxZ.MatchesZ(-1) || maxZ.MatchesZ(0) {
		t.Fatalf("max_z_only MatchesZ mismatch")
	}

	// max_layer_only (rangeLayerMax: 2, rangeLayerMin: nil) illuminates layer -1 and 2, rejects 3.
	maxLayer := built.Lights2D.Lights[2]
	if maxLayer.RangeLayerMin != nil || maxLayer.RangeLayerMax == nil || *maxLayer.RangeLayerMax != 2 {
		t.Fatalf("max_layer_only ranges unexpected")
	}
	if !maxLayer.MatchesLayer(-1) || !maxLayer.MatchesLayer(2) || maxLayer.MatchesLayer(3) {
		t.Fatalf("max_layer_only MatchesLayer mismatch")
	}

	// End-to-end render check: an omitted-range YAML light illuminates Order: 1 / Z: 5!
	atlas := makeDemoAtlas(t)
	renderYAML := `version: 4
name: OmittedRangeRender
virtualWidth: 120
virtualHeight: 100
backgroundColor: "#000000"
ambientColor: "#000000"
lighting2d:
  mode: multiply
layers:
  - name: fg
    space: world
    order: 1
    objects:
      - id: hero
        x: 20
        "y": 20
        z: 5
        sprite:
          atlas: demo
          frame: hero
      - id: lamp
        x: 38
        "y": 58
        components:
          light2d:
            version: 2
            kind: point
            color: "#ff0000"
            radius: 120
            castShadows: false
`
	rDoc, err := sceneformat.ParseWith([]byte(renderYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith renderYAML: %v", err)
	}
	rBuilt, err := sceneformat.Build(rDoc, sceneformat.AtlasMap{"demo": atlas})
	if err != nil {
		t.Fatalf("Build renderYAML: %v", err)
	}
	if rBuilt.Lights2D.HasLayerRangeBounds() || rBuilt.Lights2D.HasZRangeBounds() {
		t.Fatalf("expected HasLayerRangeBounds=false and HasZRangeBounds=false for omitted ranges")
	}
	d := core.NewDrawing(nil)
	rBuilt.Draw(d)
	img, err := nsgotest.Render(d, core.Size{Width: 120, Height: 100}, 1)
	if err != nil {
		if !strings.Contains(err.Error(), "no windowless") {
			t.Fatalf("nsgotest.Render: %v", err)
		}
	} else if px := img.RGBAAt(38, 58); px.R < 150 {
		t.Fatalf("omitted-range light failed to illuminate Order=1 Z=5 sprite: pixel=%+v", px)
	}
}

func TestLights2DV1GatingAndTilemapMirroredCullMode(t *testing.T) {
	reg := sceneformat.Lights2DComponentRegistry()

	// 1. Version 1 gating for rangeLayerMin, rangeZMin, shape: polyline, closed.
	v1Cases := []struct {
		name string
		yaml string
		want string
	}{
		{
			name: "v1_rangeLayerMin",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        components:\n          light2d:\n            version: 1\n            rangeLayerMin: 0\n",
			want: "requires version 2",
		},
		{
			name: "v1_rangeZMin",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: l\n        components:\n          light2d:\n            version: 1\n            rangeZMin: 0\n",
			want: "requires version 2",
		},
		{
			name: "v1_shape_polyline",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: o\n        components:\n          occluder2d:\n            version: 1\n            shape: polyline\n            points: [[0, 0], [10, 0]]\n",
			want: "requires version 2",
		},
		{
			name: "v1_closed",
			yaml: "version: 4\nlayers:\n  - name: w\n    objects:\n      - id: o\n        components:\n          occluder2d:\n            version: 1\n            shape: polygon\n            closed: false\n            points: [[0, 0], [10, 0], [10, 10]]\n",
			want: "requires version 2",
		},
	}
	for _, tc := range v1Cases {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.ParseWith([]byte(tc.yaml), sceneformat.ParseOptions{Components: reg})
			if err == nil {
				_, err = sceneformat.Build(doc, nil)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got err=%v, want substring %q", err, tc.want)
			}
		})
	}

	// 2. Tilemap occluder propagates cullMode even when carrier object is mirrored (scaleX: -1).
	tilesetYAML := `version: 1
name: walls
tileWidth: 16
tileHeight: 16
columns: 1
tileCount: 1
image: tiles.png
tiles:
  - id: 0
    solid: true
`
	tileSceneYAML := `version: 4
name: TileCull
virtualWidth: 160
virtualHeight: 160
layers:
  - name: world
    space: world
    tilemap:
      tileWidth: 16
      tileHeight: 16
      width: 3
      height: 3
      tilesetFile: walls.tileset.yaml
      tileLayers:
        - name: solid
          rows:
            - ". . ."
            - ". 0 ."
            - ". . ."
    objects:
      - id: tile_occ
        scaleX: -1
        components:
          occluder2d:
            version: 2
            shape: tilemap
            cullMode: counterClockwise
`
	resolver := sceneformat.FSAssets{
		FS: fstest.MapFS{
			"walls.tileset.yaml": &fstest.MapFile{Data: []byte(tilesetYAML)},
		},
	}
	tdoc, err := sceneformat.ParseWith([]byte(tileSceneYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith tileSceneYAML: %v", err)
	}
	tbuilt, err := sceneformat.Build(tdoc, resolver)
	if err != nil {
		t.Fatalf("Build tileSceneYAML: %v", err)
	}
	if tbuilt.Lights2D == nil || len(tbuilt.Lights2D.Occluders) == 0 {
		t.Fatalf("expected tilemap occluders, got %+v", tbuilt.Lights2D)
	}
	for i, occ := range tbuilt.Lights2D.Occluders {
		if occ.CullMode != lights2d.CullCounterClockwise {
			t.Fatalf("tilemap occluder[%d].CullMode = %s, want counterClockwise", i, occ.CullMode)
		}
	}

	// 3. Mirrored (scaleX: -1) rect and polyline occluders preserve the authored one-sided lit face.
	mirrorYAML := `version: 4
name: MirroredCull
virtualWidth: 240
virtualHeight: 200
layers:
  - name: world
    space: world
    objects:
      - id: mirrored_rect
        x: 120
        "y": 100
        scaleX: -1
        components:
          occluder2d:
            version: 2
            shape: rect
            width: 40
            height: 60
            cullMode: counterClockwise
      - id: mirrored_polyline
        x: 120
        "y": 100
        scaleX: -1
        components:
          occluder2d:
            version: 2
            shape: polyline
            points: [[0, -30], [0, 30]]
            cullMode: counterClockwise
`
	mdoc, err := sceneformat.ParseWith([]byte(mirrorYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith mirrorYAML: %v", err)
	}
	mbuilt, err := sceneformat.Build(mdoc, nil)
	if err != nil {
		t.Fatalf("Build mirrorYAML: %v", err)
	}
	if mbuilt.Lights2D == nil || len(mbuilt.Lights2D.Occluders) != 2 {
		t.Fatalf("expected 2 mirrored occluders, got %+v", mbuilt.Lights2D)
	}
	rectOcc := mbuilt.Lights2D.Occluders[0]
	// Light on the left (50,100) must illuminate mirrored rect interior (120,100) and shadow behind (180,100)!
	if !lights2d.Visible(core.Point{X: 50, Y: 100}, core.Point{X: 120, Y: 100}, []lights2d.Occluder{rectOcc}) {
		t.Fatal("mirrored rect occluder blocked light-facing interior (CullMode inverted under scaleX=-1)")
	}
	if lights2d.Visible(core.Point{X: 50, Y: 100}, core.Point{X: 180, Y: 100}, []lights2d.Occluder{rectOcc}) {
		t.Fatal("mirrored rect occluder failed to cast shadow behind wall")
	}

	// Open polyline local (0,-30)->(0,+30) with counterClockwise blocks from local -X and passes from local +X.
	// Mirrored with scaleX=-1 around x=120, it MUST block from world +X (180,100) and pass from world -X (50,100)!
	polyOcc := mbuilt.Lights2D.Occluders[1]
	if !lights2d.Visible(core.Point{X: 50, Y: 100}, core.Point{X: 180, Y: 100}, []lights2d.Occluder{polyOcc}) {
		t.Fatal("mirrored polyline should pass light from world -X (mirrored transparent side)")
	}
	if lights2d.Visible(core.Point{X: 180, Y: 100}, core.Point{X: 50, Y: 100}, []lights2d.Occluder{polyOcc}) {
		t.Fatal("mirrored polyline should block light from world +X (mirrored opaque side)")
	}
}

func TestLights2DSpareRecycleResetsCompositeAndShadows(t *testing.T) {
	baseDoc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 200,
		Layers: []sceneformat.LayerDoc{
			{Name: "world", Space: sceneformat.SpaceWorld},
		},
	}
	built, err := sceneformat.Build(baseDoc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Lights2D != nil {
		t.Fatalf("expected nil Lights2D initially, got %+v", built.Lights2D)
	}

	prefab := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID: "torch",
				Components: map[string]any{
					"light2d": map[string]any{
						"version": 2,
						"kind":    "point",
						"radius":  80.0,
					},
				},
			}},
		}},
	}

	inst1, err := built.Instantiate(prefab, nil, sceneformat.InstanceOptions{Layer: "world", Prefix: "a_"})
	if err != nil {
		t.Fatalf("Instantiate 1: %v", err)
	}
	if built.Lights2D == nil {
		t.Fatal("expected Lights2D to be created on Instantiate 1")
	}
	// Mutate lightCompositeSet via SetLightComposite(SourceOver) and DisableShadows = true.
	built.Lights2D.SetLightComposite(core.CompositeSourceOver)
	built.Lights2D.DisableShadows = true

	// Free the only light object so BuiltScene recycles Lights2D into lights2DSpare.
	built.QueueFree(inst1.Root.ID)
	built.FlushFree()
	if built.Lights2D != nil {
		t.Fatal("expected Lights2D to be recycled to spare after freeing only light")
	}

	// Re-instantiate a light object: recycled Lights2D must have fresh defaults!
	if _, err := built.Instantiate(prefab, nil, sceneformat.InstanceOptions{Layer: "world", Prefix: "b_"}); err != nil {
		t.Fatalf("Instantiate 2: %v", err)
	}
	if built.Lights2D == nil {
		t.Fatal("expected Lights2D after Instantiate 2")
	}
	if got := built.Lights2D.EffectiveLightComposite(); got != core.CompositeLighter {
		t.Fatalf("recycled Lights2D.EffectiveLightComposite() = %v, want CompositeLighter (leaked lightCompositeSet)", got)
	}
	if built.Lights2D.DisableShadows {
		t.Fatal("recycled Lights2D.DisableShadows = true, want false")
	}
}

func TestBuiltSceneIsolatedLitRunPreservesOffscreenPrefix(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  160,
		VirtualHeight: 100,
		AmbientColor:  "#000000",
		Layers: []sceneformat.LayerDoc{
			{Name: "l0", Space: sceneformat.SpaceWorld, Order: 0},
			{Name: "l1", Space: sceneformat.SpaceWorld, Order: 1},
			{Name: "l2", Space: sceneformat.SpaceWorld, Order: 2},
			{Name: "l3", Space: sceneformat.SpaceWorld, Order: 3},
		},
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	d := core.NewDrawing(nil)
	built.DrawLayersLitRange(d, built.Layers, 160, 100, true, false,
		func(dst *core.Drawing, layer *sceneformat.BuiltLayer, part sceneformat.LightPart, hasZ bool, z int) {},
		func(dst *core.Drawing, mask uint32, rf lights2d.RangeFilter) {},
	)
	const wantPrefix uint64 = (1 << 62) | (1 << 61)
	const top4Mask uint64 = 0xF << 60
	var count int
	var walkOffscreens func(dr *core.Drawing)
	walkOffscreens = func(dr *core.Drawing) {
		if dr == nil {
			return
		}
		for _, img := range dr.Images {
			if img.Offscreen == nil || img.Offscreen.ID == 0 {
				continue
			}
			id := img.Offscreen.ID
			if id&top4Mask != wantPrefix {
				t.Fatalf("BuiltScene isolated lit run offscreen ID 0x%x broke reserved prefix 0x%x", id, wantPrefix)
			}
			count++
			walkOffscreens(img.Offscreen.Drawing)
		}
	}
	walkOffscreens(d)
	if count < 6 {
		t.Fatalf("expected >= 6 isolated lit run offscreens (layerID + litID across 3 runs), got %d", count)
	}
}
