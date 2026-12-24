package sceneformat_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/skeletal"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
)

func testSkeletalRigData() *skeletal.SkeletonData {
	return &skeletal.SkeletonData{
		Version: 1,
		Bones: []skeletal.BoneData{
			{Name: "root", X: 10, Y: 20, ScaleX: 1, ScaleY: 1},
			{Name: "hand", Parent: "root", X: 30, Y: 0, Rotation: 0, ScaleX: 1, ScaleY: 1},
		},
		Animations: map[string]*skeletal.Animation{
			"wave": {
				Duration: time.Second,
				Loop:     true,
				Bones: map[string]skeletal.BoneTimeline{
					"hand": {
						Translate: []skeletal.Vec2Keyframe{
							{Time: 0, X: 0, Y: 0},
							{Time: time.Second, X: 40, Y: 20},
						},
						Rotate: []skeletal.FloatKeyframe{
							{Time: 0, Value: 0},
							{Time: time.Second, Value: float32(math.Pi / 2)},
						},
						Scale: []skeletal.Vec2Keyframe{
							{Time: 0, X: 1, Y: 1},
							{Time: time.Second, X: 2, Y: 2},
						},
					},
				},
			},
		},
	}
}

type attach2DResolver struct {
	rig      *skeletal.SkeletonData
	particle particles.Config
	effect   *particles.Effect
}

func (r *attach2DResolver) Atlas(string) (*sprite.Atlas, error) { return nil, errors.New("no atlas") }
func (r *attach2DResolver) Skeleton(string) (*skeletal.SkeletonData, error) {
	return r.rig, nil
}
func (r *attach2DResolver) Particles(string) (particles.Config, error) {
	return r.particle, nil
}
func (r *attach2DResolver) ReadFile(name string) ([]byte, error) {
	if r.effect != nil && name == "fx/burst.effect.yaml" {
		return particles.MarshalEffectYAML(*r.effect)
	}
	return nil, errors.New("file not found: " + name)
}

func TestParticles2DBoneAttachmentAndFollowRules(t *testing.T) {
	pCfg := particles.Config{
		Rate:         20,
		MaxParticles: 32,
		LifetimeMin:  time.Second,
		LifetimeMax:  time.Second,
		SpeedMin:     10,
		SpeedMax:     10,
		Seed:         7,
	}
	res := &attach2DResolver{rig: testSkeletalRigData(), particle: pCfg}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "hero",
						X:  100,
						Y:  50,
						Components: map[string]any{
							"skeletal": map[string]any{
								"version":   1,
								"rig":       "rigs/hero.skel.yaml",
								"animation": "wave",
								"loop":      true,
							},
						},
					},
					{
						ID: "sparks_default",
						Particles: &sceneformat.ParticlesRef{
							File:   "fx/sparks.particles.yaml",
							Attach: &sceneformat.ParticlesAttach2D{Object: "hero", Bone: "hand"},
						},
					},
					{
						ID: "sparks_norot_scale",
						Particles: &sceneformat.ParticlesRef{
							File:   "fx/sparks.particles.yaml",
							Attach: &sceneformat.ParticlesAttach2D{Object: "hero", Bone: "hand"},
							Follow: &sceneformat.ParticlesFollowDoc{
								Rotation: sceneformat.Bool(false),
								Scale:    sceneformat.Bool(true),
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

	hero := built.Object("hero")
	defObj := built.Object("sparks_default")
	noRotObj := built.Object("sparks_norot_scale")

	// Advance animation halfway (0.5s): hand translates (+20, +10), rotates pi/4, scales 1.5.
	built.Update(500 * time.Millisecond)

	bt, ok := hero.Skeleton.WorldBone("hand")
	if !ok {
		t.Fatal("hand bone missing")
	}

	if !(math.Abs(float64(defObj.Emitter.X-bt.X)) <= 1e-3) || !(math.Abs(float64(defObj.Emitter.Y-bt.Y)) <= 1e-3) {
		t.Fatalf("default attached pos = (%v,%v), want bone (%v,%v)", defObj.Emitter.X, defObj.Emitter.Y, bt.X, bt.Y)
	}
	if !(math.Abs(float64(defObj.Emitter.Rotation-bt.Rotation)) <= 1e-3) {
		t.Fatalf("default attached rotation = %v, want bone %v", defObj.Emitter.Rotation, bt.Rotation)
	}
	if !(math.Abs(float64(defObj.Emitter.Scale-1)) <= 1e-3) {
		t.Fatalf("default attached scale = %v, want 1", defObj.Emitter.Scale)
	}

	// follow: {rotation: false, scale: true}
	if !(math.Abs(float64(noRotObj.Emitter.X-bt.X)) <= 1e-3) || !(math.Abs(float64(noRotObj.Emitter.Y-bt.Y)) <= 1e-3) {
		t.Fatalf("noRot attached pos = (%v,%v), want bone (%v,%v)", noRotObj.Emitter.X, noRotObj.Emitter.Y, bt.X, bt.Y)
	}
	if !(math.Abs(float64(noRotObj.Emitter.Rotation)) <= 1e-3) {
		t.Fatalf("noRot attached rotation = %v, want 0 (world-aligned)", noRotObj.Emitter.Rotation)
	}
	if !(math.Abs(float64(noRotObj.Emitter.Scale-1.5)) <= 1e-3) {
		t.Fatalf("scaled attached scale = %v, want 1.5", noRotObj.Emitter.Scale)
	}
}

func TestParticlesAttachValidationAndRoundTrip(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{ID: "hero"},
					{
						ID: "fx2d",
						Particles: &sceneformat.ParticlesRef{
							File:   "fx/fire.particles.yaml",
							Attach: &sceneformat.ParticlesAttach2D{Object: "hero", Bone: "hand"},
							Follow: &sceneformat.ParticlesFollowDoc{
								Position: sceneformat.Bool(true),
								Rotation: sceneformat.Bool(false),
								Scale:    sceneformat.Bool(true),
							},
						},
					},
					{
						ID: "fx3d",
						Particles3D: &sceneformat.Particles3DRef{
							File:       "fx/smoke.particles3d.yaml",
							Autostart:  true,
							CullMargin: 1.5,
							Offscreen:  "pause",
							Attach:     "hero/RightHand",
							Follow: &sceneformat.ParticlesFollowDoc{
								Rotation: sceneformat.Bool(false),
								Scale:    sceneformat.Bool(true),
							},
						},
					},
				},
			},
		},
	}

	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	raw2, err := sceneformat.Encode(parsed)
	if err != nil {
		t.Fatalf("Encode round-trip: %v", err)
	}
	if string(raw) != string(raw2) {
		t.Fatalf("lossless YAML round-trip mismatch:\n--- got ---\n%s\n--- want ---\n%s", raw2, raw)
	}

	// Unknown 2D attach object fails Validate with FieldError path.
	bad2DObj := parsed.Clone()
	bad2DObj.Layers[0].Objects[1].Particles.Attach.Object = "ghost"
	err = sceneformat.Validate(bad2DObj)
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "particles.attach.object") {
		t.Fatalf("unknown 2D attach object err = %v (fe=%v), want FieldError ending in particles.attach.object", err, fe)
	}

	// Unknown 2D attach bone fails Build with FieldError path.
	bad2DBone := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "hero",
						Components: map[string]any{
							"skeletal": map[string]any{"version": 1, "rig": "rigs/hero.skel.yaml"},
						},
					},
					{
						ID: "fx2d",
						Particles: &sceneformat.ParticlesRef{
							File:   "fx/fire.particles.yaml",
							Attach: &sceneformat.ParticlesAttach2D{Object: "hero", Bone: "no_such_bone"},
						},
					},
				},
			},
		},
	}
	res := &attach2DResolver{rig: testSkeletalRigData(), particle: particles.Config{Rate: 10, MaxParticles: 8}}
	_, err = sceneformat.Build(bad2DBone, res)
	fe = nil
	if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "particles.attach.bone") {
		t.Fatalf("unknown 2D attach bone err = %v (fe=%v), want FieldError ending in particles.attach.bone", err, fe)
	}

	// Unknown 3D attach object fails Validate with FieldError path.
	bad3DObj := parsed.Clone()
	bad3DObj.Layers[0].Objects[2].Particles3D.Attach = "missing/RightHand"
	err = sceneformat.Validate(bad3DObj)
	fe = nil
	if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "particles3d.attach") {
		t.Fatalf("unknown 3D attach object err = %v (fe=%v), want FieldError ending in particles3d.attach", err, fe)
	}
}

func TestParticles2DAttachedEffectDefersPlayUntilBound(t *testing.T) {
	eff := &particles.Effect{
		Emitters: []particles.EffectEmitter{
			{
				Config: &particles.Config{
					Rate:         0,
					MaxParticles: 16,
					LifetimeMin:  time.Second,
					LifetimeMax:  time.Second,
					SpeedMin:     0,
					SpeedMax:     0,
					Bursts:       []particles.Burst{{Time: 0, Count: 4}},
					Seed:         9,
				},
			},
		},
	}
	res := &attach2DResolver{
		rig:    testSkeletalRigData(),
		effect: eff,
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					// Placed BEFORE hero so forward attachment + autostart Play is exercised.
					{
						ID: "fx_effect",
						Particles: &sceneformat.ParticlesRef{
							Effect: "fx/burst.effect.yaml",
							Attach: &sceneformat.ParticlesAttach2D{Object: "hero", Bone: "hand"},
						},
					},
					{
						ID: "hero",
						X:  200,
						Y:  150,
						Components: map[string]any{
							"skeletal": map[string]any{
								"version": 1,
								"rig":     "rigs/hero.skel.yaml",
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
	hero := built.Object("hero")
	bt, ok := hero.Skeleton.WorldBone("hand")
	if !ok {
		t.Fatal("hand bone missing")
	}
	// Step 1ms so Time:0 burst fires at the bound bone position (240, 170), not unattached (0, 0).
	built.Update(time.Millisecond)
	fxObj := built.Object("fx_effect")
	em := fxObj.Effect.Emitters()[0]
	ps := em.Particles()
	if len(ps) == 0 {
		t.Fatal("expected burst particles from attached effect")
	}
	for i, p := range ps {
		if !(math.Abs(float64(p.X-bt.X)) <= 1e-2) || !(math.Abs(float64(p.Y-bt.Y)) <= 1e-2) {
			t.Fatalf("particle %d spawned at (%v,%v), want bone (%v,%v)", i, p.X, p.Y, bt.X, bt.Y)
		}
	}
}
