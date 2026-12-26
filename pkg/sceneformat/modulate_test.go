package sceneformat_test

import (
	"bytes"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
)

type modulateTestResolver struct {
	atlases   map[string]*sprite.Atlas
	particles map[string]particles.Config
	skeletons map[string]*skeletal.SkeletonData
	visLayers *sceneformat.VisibilityLayerTable
}

func (r *modulateTestResolver) Atlas(name string) (*sprite.Atlas, error) {
	if a, ok := r.atlases[name]; ok {
		return a, nil
	}
	return nil, errors.New("atlas not found: " + name)
}

func (r *modulateTestResolver) Particles(p string) (particles.Config, error) {
	if cfg, ok := r.particles[p]; ok {
		return cfg, nil
	}
	return particles.Config{}, errors.New("particles not found: " + p)
}

func (r *modulateTestResolver) Skeleton(p string) (*skeletal.SkeletonData, error) {
	if sd, ok := r.skeletons[p]; ok {
		return sd, nil
	}
	return nil, errors.New("skeleton not found: " + p)
}

func (r *modulateTestResolver) VisibilityLayers() *sceneformat.VisibilityLayerTable {
	return r.visLayers
}

func makeModulateResolver() *modulateTestResolver {
	f := sprite.Frame{Name: "box", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16}
	atlas := &sprite.Atlas{
		Image:  core.ImageSource{URI: "actors.png"},
		Frames: map[string]sprite.Frame{"box": f},
	}
	skel, err := skeletal.Load([]byte(`version: 1
name: hero
bones:
  - {name: root}
slots:
  - {name: body, bone: root}
skins:
  default:
    body: {frame: box}
`))
	if err != nil {
		panic(err)
	}
	return &modulateTestResolver{
		atlases: map[string]*sprite.Atlas{"actors": atlas},
		particles: map[string]particles.Config{
			"fx/sparks.particles.yaml": {
				FrameNames:  []string{"box"},
				Rate:        0,
				LifetimeMin: time.Second,
				LifetimeMax: time.Second,
				Seed:        1,
			},
		},
		skeletons: map[string]*skeletal.SkeletonData{
			"rigs/hero.skel.yaml": skel,
		},
		visLayers: sceneformat.MustVisibilityLayerTable([]sceneformat.VisibilityLayerDef{
			{Name: "p1", Bit: 0},
			{Name: "p2", Bit: 1},
			{Name: "minimap", Bit: 2},
		}),
	}
}

func TestModulateCompositionThreeLevelsAndSelfModulate(t *testing.T) {
	res := makeModulateResolver()
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:           "root",
				X:            10,
				Y:            10,
				Modulate:     "#ff8080", // (255, 128, 128, 255)
				SelfModulate: "#80ffff", // self only -> root gets (128, 128, 128, 255)
				Sprite:       &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
				Children: []sceneformat.ObjectDoc{{
					ID:       "mid",
					X:        20,
					Modulate: "#80ff80", // inherited (255,128,128)*(128,255,128) = (128, 128, 64, 255)
					Sprite:   &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
					Children: []sceneformat.ObjectDoc{{
						ID:           "leaf",
						X:            20,
						Modulate:     "#8080ff80", // (128,128,64)*(128,128,255,128) = (64, 64, 64, 128)
						SelfModulate: "#ff0000",   // leaf own = (64, 0, 0, 128)
						Sprite:       &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
						Children: []sceneformat.ObjectDoc{{
							ID:     "tip",
							X:      20,
							Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"}, // inherits (64, 64, 64, 128), NOT leaf's selfModulate
						}},
					}},
				}},
			}},
		}},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	check := func(id string, wantMod core.Color, wantTint core.Color, wantAlpha float32) {
		t.Helper()
		bo := built.Object(id)
		if bo == nil {
			t.Fatalf("missing object %q", id)
		}
		if bo.WorldModulate != wantMod {
			t.Errorf("%s WorldModulate = %#08x, want %#08x", id, uint32(bo.WorldModulate), uint32(wantMod))
		}
		if bo.Sprite.Tint != wantTint {
			t.Errorf("%s Sprite.Tint = %#08x, want %#08x", id, uint32(bo.Sprite.Tint), uint32(wantTint))
		}
		if !(math.Abs(float64(bo.Sprite.Alpha-wantAlpha)) <= 1e-3) {
			t.Errorf("%s Sprite.Alpha = %v, want %v", id, bo.Sprite.Alpha, wantAlpha)
		}
	}

	check("root", core.Color(0x808080ff), core.RGB(0x808080), 1)
	check("mid", core.Color(0x808040ff), core.RGB(0x808040), 1)
	check("leaf", core.Color(0x40000080), core.RGB(0x400000), 128.0/255.0)
	check("tip", core.Color(0x40404080), core.RGB(0x404040), 128.0/255.0)

	// Verify Sync propagates live edits to Modulate/SelfModulate cleanly.
	built.Object("root").Doc.Modulate = "#00ff00"
	built.Object("root").Sync()
	if got := built.Object("mid").WorldModulate; got != core.Color(0x00ff00ff) {
		t.Fatalf("after Sync, mid WorldModulate = %#08x, want 0x00ff00ff", uint32(got))
	}
}

func TestModulateAppliesToSkeletonsAndParticleEmitters(t *testing.T) {
	res := makeModulateResolver()
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "parent",
				Modulate: "#ff8040",
				Children: []sceneformat.ObjectDoc{
					{
						ID:        "fx",
						X:         40,
						Y:         40,
						Particles: &sceneformat.ParticlesRef{File: "fx/sparks.particles.yaml", Atlas: "actors"},
					},
					{
						ID: "rig",
						X:  80,
						Y:  40,
						Components: map[string]any{
							sceneformat.SkeletalComponentName: map[string]any{
								"version": 1,
								"rig":     "rigs/hero.skel.yaml",
								"atlas":   "actors",
							},
						},
					},
				},
			}},
		}},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Object("fx").Emitter.Burst(1)

	d := &core.Drawing{}
	built.Draw(d)

	wantTint := core.RGB(0xff8040)
	drawCount := 0
	for i := range d.Ops {
		op := &d.Ops[i]
		switch op.Kind {
		case core.DrawImage:
			drawCount++
			if !op.Tinted() || op.Color != wantTint {
				t.Fatalf("draw op %d tint = (tinted=%v, color=%#08x), want (true, %#08x)", drawCount, op.Tinted(), uint32(op.Color), uint32(wantTint))
			}
		case core.DrawVertices:
			drawCount++
			verts := d.MeshVertices(op)
			if len(verts) == 0 {
				t.Fatalf("draw op %d emitted empty DrawVertices", drawCount)
			}
			for _, v := range verts {
				if v.Color != wantTint {
					t.Fatalf("draw op %d vertex color = %#08x, want %#08x", drawCount, uint32(v.Color), uint32(wantTint))
				}
			}
		}
	}
	if drawCount != 2 {
		t.Fatalf("drawn items (emitter + skeleton) = %d, want 2", drawCount)
	}
}

func TestVisibleFalseHidesSubtreeFromDrawHitTestEntitiesAndNodes3D(t *testing.T) {
	res := makeModulateResolver()
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:     "bg_box",
					X:      20,
					Y:      20,
					Z:      0,
					Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
				},
				{
					ID:      "hidden_parent",
					X:       20,
					Y:       20,
					Z:       10,
					Visible: sceneformat.Bool(false),
					Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
					Children: []sceneformat.ObjectDoc{
						{
							ID:      "hidden_child",
							X:       0,
							Y:       0,
							Z:       20,
							Visible: sceneformat.Bool(true), // still hidden because parent is hidden
							Sprite:  &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
						},
						{
							ID:        "hidden_fx",
							Particles: &sceneformat.ParticlesRef{File: "fx/sparks.particles.yaml", Atlas: "actors"},
						},
						{
							ID: "hidden_rig",
							Components: map[string]any{
								sceneformat.SkeletalComponentName: map[string]any{
									"version": 1,
									"rig":     "rigs/hero.skel.yaml",
									"atlas":   "actors",
								},
							},
						},
					},
				},
			},
		}},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Object("hidden_parent").WorldVisible || built.Object("hidden_child").WorldVisible {
		t.Fatal("expected hidden_parent and hidden_child to have WorldVisible=false")
	}
	if !built.Object("bg_box").WorldVisible {
		t.Fatal("expected bg_box to have WorldVisible=true")
	}
	built.Object("hidden_fx").Emitter.Burst(3)

	// Draw emits only bg_box (1 image op).
	d := &core.Drawing{}
	built.Draw(d)
	if imgs := gametest.ImageDraws(d); len(imgs) != 1 {
		t.Fatalf("ImageDraws = %d, want 1 (only bg_box)", len(imgs))
	}

	// HitTest at (25, 25) skips hidden_parent and hidden_child and hits bg_box.
	hit := built.HitTest(25, 25)
	if hit == nil || hit.ID != "bg_box" {
		t.Fatalf("HitTest(25, 25) = %v, want bg_box", hit)
	}
	if hits := built.HitTestAll(25, 25); len(hits) != 1 || hits[0].ID != "bg_box" {
		t.Fatalf("HitTestAll(25, 25) = %v, want [bg_box]", hits)
	}

	// Toggle parent visible via Doc + Sync -> hidden_child (Z=20) becomes topmost hit and all draw!
	built.Object("hidden_parent").Doc.Visible = sceneformat.Bool(true)
	built.Object("hidden_parent").Sync()
	if !built.Object("hidden_child").WorldVisible {
		t.Fatal("expected hidden_child to become visible after parent Sync")
	}
	if hit := built.HitTest(25, 25); hit == nil || hit.ID != "hidden_child" {
		t.Fatalf("after unhiding, HitTest(25, 25) = %v, want hidden_child", hit)
	}

	// Restore hidden_parent visible: false on doc and verify SpawnEntities & BuildNodes3D also respect ObjectDoc.Visible = false.
	built.Object("hidden_parent").Doc.Visible = sceneformat.Bool(false)
	w := entities.NewWorld()
	defer w.Dispose()
	spawned, err := sceneformat.SpawnEntities(doc, w)
	if err != nil {
		t.Fatalf("SpawnEntities: %v", err)
	}
	h := w.Hierarchy2D()
	h.Sync()
	if wt, ok := h.WorldTransform(spawned["hidden_parent"]); !ok || wt.WorldVisible {
		t.Fatal("SpawnEntities left hidden_parent world-visible")
	}
	if wt, ok := h.WorldTransform(spawned["hidden_child"]); !ok || wt.WorldVisible {
		t.Fatal("SpawnEntities left hidden_child world-visible")
	}
	if wt, ok := h.WorldTransform(spawned["bg_box"]); !ok || !wt.WorldVisible {
		t.Fatal("SpawnEntities hid bg_box")
	}

	root3D := scene3d.NewNode("root")
	nodes, err := sceneformat.BuildNodes3D(doc, root3D)
	if err != nil {
		t.Fatalf("BuildNodes3D: %v", err)
	}
	if nodes.Objects["hidden_parent"].Visible {
		t.Fatal("BuildNodes3D left hidden_parent.Visible=true")
	}
	if !nodes.Objects["bg_box"].Visible {
		t.Fatal("BuildNodes3D hid bg_box")
	}
}

func TestLayerTintOpacityAutoscrollTransformAndCullMask(t *testing.T) {
	res := makeModulateResolver()
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 100,
		Modulate:      "#ffffff",
		Camera:        &sceneformat.CameraDoc{X: 100, Y: 50},
		Layers: []sceneformat.LayerDoc{
			{
				Name:        "clouds",
				Space:       sceneformat.SpaceWorld,
				Order:       0,
				Tint:        "#c0d0ff",
				Opacity:     sceneformat.Float32(0.8),
				AutoscrollX: -12,
				RepeatX:     true,
				RepeatWidth: 100,
				Scale:       sceneformat.Float32(1),
				Rotation:    0,
				Objects:     []sceneformat.ObjectDoc{{ID: "c1", X: 10, Y: 10, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"}}},
			},
			{
				Name:             "p1_hud",
				Space:            sceneformat.SpaceScreen,
				Order:            1,
				VisibilityLayers: []string{"p1"},
				Objects:          []sceneformat.ObjectDoc{{ID: "m1", X: 10, Y: 10, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"}}},
			},
			{
				Name:             "p2_hud",
				Space:            sceneformat.SpaceScreen,
				Order:            2,
				VisibilityLayers: []string{"p2"},
				Objects:          []sceneformat.ObjectDoc{{ID: "m2", X: 10, Y: 10, Sprite: &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"}}},
			},
		},
	}

	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	clouds := built.Layer("clouds")
	if clouds.Tint != core.RGB(0xc0d0ff) || clouds.Opacity != 0.8 || clouds.AutoscrollX != -12 {
		t.Fatalf("clouds layer built = %+v", clouds)
	}

	// Step autoscroll through BuiltScene.Update: -12 * 1s wrapped into [0, 100) -> 88.
	built.Update(time.Second)
	if !(math.Abs(float64(clouds.OffsetX-88)) <= 1e-4) {
		t.Fatalf("clouds.OffsetX after 1s = %v, want 88", clouds.OffsetX)
	}

	// Verify CullMask shows only p1_hud (plus clouds) for mask p1.
	p1Mask, _ := res.visLayers.Mask("p1")
	p2Mask, _ := res.visLayers.Mask("p2")

	built.CullMask = p1Mask
	if hit := built.HitTest(15, 15); hit == nil || hit.ID != "m1" {
		t.Fatalf("CullMask=p1 HitTest(15, 15) = %v, want m1", hit)
	}

	built.CullMask = p2Mask
	if hit := built.HitTest(15, 15); hit == nil || hit.ID != "m2" {
		t.Fatalf("CullMask=p2 HitTest(15, 15) = %v, want m2", hit)
	}

	// Verify layer tint is emitted on clouds draw ops.
	d := &core.Drawing{}
	built.Layer("clouds").Draw(d, nil)
	foundTinted := false
	for _, op := range d.Ops {
		if op.Kind == core.DrawImage && op.Tinted() && op.Color == core.RGB(0xc0d0ff) {
			foundTinted = true
		}
	}
	if !foundTinted {
		t.Fatal("clouds layer Draw did not emit tinted image op with #c0d0ff")
	}
}

func TestSceneFormatModulateVisibilityEncodeParseRoundTripAndValidation(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:  sceneformat.CurrentVersion,
		Name:     "Modulate Round Trip",
		Modulate: "#e0e8ff",
		Layers: []sceneformat.LayerDoc{{
			Name:             "clouds",
			Space:            sceneformat.SpaceWorld,
			Tint:             "#c0d0ff",
			Opacity:          sceneformat.Float32(0.8),
			AutoscrollX:      -12,
			AutoscrollY:      4,
			Scale:            sceneformat.Float32(1.5),
			Rotation:         0.25,
			VisibilityLayers: []string{"p1", "minimap"},
			RepeatX:          true,
			RepeatWidth:      256,
			Objects: []sceneformat.ObjectDoc{{
				ID:               "enemy",
				Modulate:         "#ff8080",
				SelfModulate:     "#ffffff80",
				Visible:          sceneformat.Bool(false),
				VisibilityLayers: []string{"p1"},
			}},
		}},
	}

	encoded1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.ParseWith(encoded1, sceneformat.ParseOptions{
		File:             "scenes/mod.scene.yaml",
		VisibilityLayers: makeModulateResolver().visLayers,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	encoded2, err := sceneformat.Encode(parsed)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(encoded1, encoded2) {
		t.Fatalf("round-trip mismatch:\n--- 1 ---\n%s\n--- 2 ---\n%s", encoded1, encoded2)
	}

	// Unknown visibility layer reports *loaderr.Error with file and line.
	badVisYAML := []byte("version: 4\nlayers:\n  - name: world\n    objects:\n      - id: o\n        visibilityLayers: [nope]\n")
	_, err = sceneformat.ParseWith(badVisYAML, sceneformat.ParseOptions{
		File:             "scenes/bad.scene.yaml",
		VisibilityLayers: makeModulateResolver().visLayers,
	})
	var le *loaderr.Error
	if !errors.As(err, &le) || le.File != "scenes/bad.scene.yaml" || le.Line != 6 || !strings.Contains(le.Problem, `unknown visibility layer "nope"`) {
		t.Fatalf("ParseWith unknown visibility layer = %v, want *loaderr.Error at line 6", err)
	}

	// Validation rejections.
	badCases := []struct {
		name string
		doc  *sceneformat.SceneDoc
		want string
	}{
		{"bad scene modulate", &sceneformat.SceneDoc{Version: 4, Modulate: "red"}, "modulate"},
		{"short hex modulate", &sceneformat.SceneDoc{Version: 4, Modulate: "#fff"}, "modulate"},
		{"bad layer tint", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Tint: "#zzzzzz"}}}, "tint"},
		{"bad layer opacity", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Opacity: sceneformat.Float32(1.5)}}}, "opacity"},
		{"nan autoscrollX", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", AutoscrollX: float32(math.NaN())}}}, "autoscrollX"},
		{"inf layer scale", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Scale: sceneformat.Float32(float32(math.Inf(1)))}}}, "scale"},
		{"nan layer rotation", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Rotation: float32(math.NaN())}}}, "rotation"},
		{"dup layer vis", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", VisibilityLayers: []string{"p1", "p1"}}}}, "duplicate visibility layer"},
		{"bad object modulate", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Objects: []sceneformat.ObjectDoc{{ID: "o", Modulate: "ff0000"}}}}}, "modulate"},
		{"bad object selfModulate", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Objects: []sceneformat.ObjectDoc{{ID: "o", SelfModulate: "#12345"}}}}}, "selfModulate"},
		{"empty object vis", &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Name: "a", Objects: []sceneformat.ObjectDoc{{ID: "o", VisibilityLayers: []string{""}}}}}}, "visibilityLayers"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(tc.doc)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate = %v, want error containing %q", err, tc.want)
			}
		})
	}
}

func TestOverridesInheritanceAndMergeWithNewFields(t *testing.T) {
	baseYAML := `version: 4
modulate: "#ffffff"
layers:
  - name: world
    tint: "#c0d0ff"
    opacity: 0.9
    autoscrollX: -10
    scale: 1
    rotation: 0
    visibilityLayers: [p1]
    objects:
      - id: hero
        modulate: "#ff8080"
        selfModulate: "#80ffff"
        visible: true
        visibilityLayers: [p1]
`
	childYAML := `version: 4
inherits: base.scene.yaml
modulate: "#d0e0ff"
layerOverrides:
  world:
    tint: "#ffe0c0"
    opacity: 0.5
    autoscrollX: 24
    scale: 2
    rotation: 0.5
    visibilityLayers: []
overrides:
  hero:
    modulate: ""
    selfModulate: "#00ff00"
    visible: false
    visibilityLayers: [p2]
`
	child, err := sceneformat.Parse([]byte(childYAML))
	if err != nil {
		t.Fatalf("Parse child: %v", err)
	}
	// Lossless round-trip of overrides including empty visibilityLayers: [].
	enc1, err := sceneformat.Encode(child)
	if err != nil {
		t.Fatalf("Encode child: %v", err)
	}
	child2, err := sceneformat.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse child2: %v", err)
	}
	enc2, err := sceneformat.Encode(child2)
	if err != nil {
		t.Fatalf("Encode child2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("child override round-trip mismatch:\n%s\n---\n%s", enc1, enc2)
	}

	resolved, err := sceneformat.Resolve(child, newMemScenes(map[string]string{"base.scene.yaml": baseYAML}))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	if resolved.Modulate != "#d0e0ff" {
		t.Fatalf("resolved.Modulate = %q, want #d0e0ff", resolved.Modulate)
	}
	l := resolved.Layers[0]
	if l.Tint != "#ffe0c0" || l.EffectiveOpacity() != 0.5 || l.AutoscrollX != 24 || l.EffectiveScale() != 2 || l.Rotation != 0.5 || len(l.VisibilityLayers) != 0 {
		t.Fatalf("resolved layer = %+v", l)
	}
	o := l.Objects[0]
	if o.Modulate != "" || o.SelfModulate != "#00ff00" || o.IsVisible() || !slices.Equal(o.VisibilityLayers, []string{"p2"}) {
		t.Fatalf("resolved object = %+v", o)
	}

	// Verify 3-way merge merges non-overlapping edits on new fields cleanly.
	baseDoc, _ := sceneformat.Parse([]byte(baseYAML))
	ours := baseDoc.Clone()
	ours.Layers[0].Tint = "#112233"
	ours.Layers[0].Objects[0].Visible = sceneformat.Bool(false)
	theirs := baseDoc.Clone()
	theirs.Modulate = "#aabbcc"
	theirs.Layers[0].Objects[0].Modulate = "#445566"

	res, err := sceneformat.Merge(baseDoc, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("unexpected merge conflicts: %+v", res.Conflicts)
	}
	if res.Doc.Modulate != "#aabbcc" || res.Doc.Layers[0].Tint != "#112233" || res.Doc.Layers[0].Objects[0].IsVisible() || res.Doc.Layers[0].Objects[0].Modulate != "#445566" {
		t.Fatalf("merged doc = %+v", res.Doc)
	}
}

func TestAlphaTimesModulateNoDoubleMultiplyAndVisibilityTableOverflow(t *testing.T) {
	res := makeModulateResolver()
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		VirtualWidth:  200,
		VirtualHeight: 100,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:       "hero",
				Alpha:    sceneformat.Float32(0.5),
				Modulate: "#ff804080", // alpha 128/255
				Sprite:   &sceneformat.SpriteRef{Atlas: "actors", Frame: "box"},
			}},
		}},
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	hero := built.Object("hero")
	wantAlpha := float32(0.5) * (128.0 / 255.0)
	if !(math.Abs(float64(hero.Sprite.Alpha-wantAlpha)) <= 1e-4) {
		t.Fatalf("Sprite.Alpha = %v, want %v (no double multiply)", hero.Sprite.Alpha, wantAlpha)
	}
	if hero.Sprite.Tint != core.RGB(0xff8040) {
		t.Fatalf("Sprite.Tint = %#08x, want %#08x (opaque RGB)", uint32(hero.Sprite.Tint), uint32(core.RGB(0xff8040)))
	}

	// Verify >32 visibility layers are refused in both VisibilityLayerTable and Validate.
	defs := make([]sceneformat.VisibilityLayerDef, 33)
	names := make([]string, 33)
	for i := range defs {
		name := "l" + string(rune('a'+i%26)) + string(rune('0'+i/26))
		defs[i] = sceneformat.VisibilityLayerDef{Name: name, Bit: i}
		names[i] = name
	}
	if _, err := sceneformat.NewVisibilityLayerTable(defs); err == nil {
		t.Fatal("expected NewVisibilityLayerTable to reject 33 layers")
	}
	overflowDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "w", VisibilityLayers: names}},
	}
	if err := sceneformat.Validate(overflowDoc); err == nil || !strings.Contains(err.Error(), "at most 32") {
		t.Fatalf("Validate 33 visibilityLayers = %v, want at most 32 error", err)
	}

	// Verify ObjectOverride and LayerOverride reject bad colors and duplicate visibility layers.
	badOverrides := []struct {
		name string
		doc  *sceneformat.SceneDoc
		want string
	}{
		{
			"bad object override modulate",
			&sceneformat.SceneDoc{
				Version:   sceneformat.CurrentVersion,
				Inherits:  "base.scene.yaml",
				Overrides: map[string]sceneformat.ObjectOverride{"hero": {Modulate: sceneformat.String("not-hex")}},
			},
			"modulate",
		},
		{
			"dup object override vis",
			&sceneformat.SceneDoc{
				Version:   sceneformat.CurrentVersion,
				Inherits:  "base.scene.yaml",
				Overrides: map[string]sceneformat.ObjectOverride{"hero": {VisibilityLayers: sceneformat.StringSlice("p1", "p1")}},
			},
			"duplicate visibility layer",
		},
		{
			"bad layer override tint",
			&sceneformat.SceneDoc{
				Version:        sceneformat.CurrentVersion,
				Inherits:       "base.scene.yaml",
				LayerOverrides: map[string]sceneformat.LayerOverride{"world": {Tint: sceneformat.String("#xyz")}},
			},
			"tint",
		},
	}
	for _, tc := range badOverrides {
		t.Run(tc.name, func(t *testing.T) {
			if err := sceneformat.Validate(tc.doc); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate = %v, want error containing %q", err, tc.want)
			}
		})
	}
}
