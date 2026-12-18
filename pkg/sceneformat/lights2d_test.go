package sceneformat_test

import (
	"bytes"
	"math"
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
	if math.Abs(float64(spot.ConeAngle-0.75)) > 1e-4 || math.Abs(float64(spot.ConeSpread-1.0)) > 1e-4 {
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
	if litR <= shadR+0.2 {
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
	sameOps(t, app.Find("built").Ops, app.Find("direct").Ops)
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
	if frontR <= backR+0.2 {
		t.Fatalf("expected tilemap occluder to cast shadow: front=%v back=%v", frontR, backR)
	}
}

func TestLights2DValidationAndInheritance(t *testing.T) {
	// Invalid ambientColor is refused with exact field path.
	if _, err := sceneformat.Parse([]byte("version: 2\nambientColor: not-a-color\n")); err == nil || !strings.Contains(err.Error(), "ambientColor") {
		t.Fatalf("expected ambientColor validation error, got %v", err)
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
	if math.Abs(float64(moon.Angle-0.6)) > 1e-4 || moon.Energy != 0.6 || moon.MaxDistance != 240 || moon.ItemMask != 3 || moon.ShadowMask != 1 {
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
