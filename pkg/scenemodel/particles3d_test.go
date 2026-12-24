package scenemodel

import (
	"bytes"
	"errors"
	"io/fs"
	"math"
	"slices"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

const testParticles3D = `version: 1
rate: 10
maxParticles: 32
lifetimeMin: 2s
lifetimeMax: 2s
speedMin: 1
speedMax: 1
direction: {x: 1}
seed: 7
`

func particles3DScene(autostart bool) *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "sparks",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml", Autostart: autostart},
		}}}},
	}
}

func particleAssets() *Assets {
	return NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(testParticles3D)}})
}

func TestBuildParticles3DConstructsAndControlsEmitter(t *testing.T) {
	built, err := Build(particles3DScene(false), scene3d.NewNode("root"), particleAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Emitters3D) != 1 || built.Emitters3D[0].Object != "sparks" {
		t.Fatalf("Emitters3D = %#v", built.Emitters3D)
	}
	built.StepParticles(time.Second)
	if got := len(built.Emitters3D[0].Emitter.AppendParticles(nil)); got != 0 {
		t.Fatalf("stopped emitter spawned %d particles", got)
	}
	if err := built.StartEmitter("sparks"); err != nil {
		t.Fatalf("StartEmitter: %v", err)
	}
	built.StepParticles(time.Second)
	if got := len(built.Emitters3D[0].Emitter.AppendParticles(nil)); got == 0 {
		t.Fatal("started emitter stayed empty")
	}
	if err := built.StopEmitter("sparks"); err != nil {
		t.Fatalf("StopEmitter: %v", err)
	}
	if err := built.StartEmitter("missing"); !errors.Is(err, errEmitterNotFound) {
		t.Fatalf("StartEmitter missing error = %v", err)
	}
}

func TestStartEmitterRestartsScheduledBursts(t *testing.T) {
	const volley = `version: 1
maxParticles: 64
lifetimeMin: 30s
lifetimeMax: 30s
seed: 7
bursts:
  - time: 0s
    count: 4
    cycles: 3
    interval: 200ms
  - time: 1s
    count: 1
`
	assets := NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(volley)}})
	built, err := Build(particles3DScene(false), scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	em := built.Emitters3D[0].Emitter
	step := func(dt time.Duration, want int) {
		t.Helper()
		built.StepParticles(dt)
		if got := em.Count(); got != want {
			t.Fatalf("Count = %d, want %d", got, want)
		}
	}

	// Started 10s after Build, the schedule counts from the start: one volley per 200ms, and the 1s burst a second later.
	step(10*time.Second, 0)
	if err := built.StartEmitter("sparks"); err != nil {
		t.Fatalf("StartEmitter: %v", err)
	}
	step(100*time.Millisecond, 4)
	step(200*time.Millisecond, 8)
	step(200*time.Millisecond, 12)
	step(400*time.Millisecond, 12)
	step(200*time.Millisecond, 13)

	// Starting a running emitter leaves its schedule alone.
	if err := built.StartEmitter("sparks"); err != nil {
		t.Fatalf("StartEmitter: %v", err)
	}
	step(time.Second, 13)

	// A Stop/Start pair plays the finished bursts again instead of releasing a catch-up burst.
	if err := built.StopEmitter("sparks"); err != nil {
		t.Fatalf("StopEmitter: %v", err)
	}
	step(5*time.Second, 13)
	if err := built.StartEmitter("sparks"); err != nil {
		t.Fatalf("StartEmitter: %v", err)
	}
	step(100*time.Millisecond, 17)
}

func TestBuildParticles3DErrorPointsAtFile(t *testing.T) {
	doc := particles3DScene(true)
	doc.Layers[0].Objects[0].Particles3D.File = "fx/missing.particles3d.yaml"
	_, err := Build(doc, scene3d.NewNode("root"), particleAssets())
	var fieldErr *sceneformat.FieldError
	if !errors.As(err, &fieldErr) {
		t.Fatalf("Build error = %v, want FieldError", err)
	}
	want := []string{"layers", "0", "objects", "0", "particles3d", "file"}
	if !slices.Equal(fieldErr.Path, want) {
		t.Fatalf("FieldError.Path = %q, want %q", fieldErr.Path, want)
	}
}

func TestBuildParticles3DWorldParticlesSurviveNodeMove(t *testing.T) {
	world := scene3d.NewScene()
	built, err := Build(particles3DScene(true), world.Root(), particleAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.StepParticles(time.Second)
	before := built.Emitters3D[0].Emitter.AppendParticles(nil)
	if len(before) == 0 {
		t.Fatal("autostart emitter stayed empty")
	}
	node := built.Objects["sparks"]
	node.SetPosition(node.Local.Pos.Add(math3d.Vec3{X: 10}))
	const dt = 100 * time.Millisecond
	built.StepParticles(dt)
	after := built.Emitters3D[0].Emitter.AppendParticles(nil)
	if len(after) <= len(before) {
		t.Fatalf("no particles spawned after the move: %d -> %d", len(before), len(after))
	}
	for i, p := range before {
		want := p.Position.Add(p.Velocity.Scale(float32(dt.Seconds())))
		if !vecNear(after[i].Position, want, 1e-4) {
			t.Fatalf("existing world particle %d followed the node: got %v, want %v", i, after[i].Position, want)
		}
	}
	for i, p := range after[len(before):] {
		if !(p.Position.X >= 10) {
			t.Fatalf("new particle %d spawned at %v, want at the moved origin x>=10", i, p.Position)
		}
	}
}

func TestBuildParticles3DFollowsNodeRotation(t *testing.T) {
	quarterZ := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2)
	tests := []struct {
		name  string
		extra string
		want  math3d.Vec3
	}{
		{name: "world", want: math3d.Vec3{Y: 1}},
		{name: "world with file rotation", extra: "rotation: {z: 0.70710677, w: 0.70710677}\n", want: math3d.Vec3{X: -1}},
		{name: "local", extra: "space: local\n", want: math3d.Vec3{Y: 1}},
		{name: "local with file rotation", extra: "space: local\nrotation: {z: 0.70710677, w: 0.70710677}\n", want: math3d.Vec3{X: -1}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assets := NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(testParticles3D + tt.extra)}})
			built, err := Build(particles3DScene(true), scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			built.Objects["sparks"].SetRotation(quarterZ)
			// Particles spawn at the origin at the end of a step, so the second step gives the first batch a travel direction.
			built.StepParticles(time.Second)
			built.StepParticles(500 * time.Millisecond)
			em := built.Emitters3D[0].Emitter
			moved := 0
			for i := range em.Count() {
				offset := em.ParticleWorldPos(i).Sub(em.Position)
				if offset.Len() < 1e-3 {
					continue
				}
				moved++
				dir := offset.Norm()
				if !vecNear(dir, tt.want, 1e-4) {
					t.Fatalf("particle %d travels along %v, want %v", i, dir, tt.want)
				}
			}
			if moved == 0 {
				t.Fatal("no particle moved away from the emitter")
			}
		})
	}
}

func TestBuildParticles3DKeepsZeroSeed(t *testing.T) {
	const noSeed = `version: 1
rate: 10
maxParticles: 32
lifetimeMin: 2s
lifetimeMax: 2s
speedMin: 1
speedMax: 3
spread: 1
`
	assets := NewAssets(fstest.MapFS{"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(noSeed)}})
	built, err := Build(particles3DScene(true), scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if got := built.Emitters3D[0].Emitter.Seed; got != 0 {
		t.Fatalf("Seed = %d, want the file's 0", got)
	}
	cfg, err := particles.UnmarshalConfig3DYAML([]byte(noSeed))
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML: %v", err)
	}
	direct := particles.NewEmitter3D(cfg)
	built.StepParticles(time.Second)
	direct.Step(time.Second)
	got, want := built.Emitters3D[0].Emitter.AppendParticles(nil), direct.AppendParticles(nil)
	if !slices.Equal(got, want) {
		t.Fatalf("scene emitter diverged from the file's emitter:\n got %v\nwant %v", got, want)
	}
}

func TestSeekParticlesRestoresAutostart(t *testing.T) {
	built, err := Build(particles3DScene(false), scene3d.NewNode("root"), particleAssets())
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if err := built.StartEmitter("sparks"); err != nil {
		t.Fatalf("StartEmitter: %v", err)
	}
	built.SeekParticles(time.Second, 100*time.Millisecond)
	if got := built.Emitters3D[0].Emitter.Count(); got != 0 {
		t.Fatalf("seek of a non-autostart emitter produced %d particles", got)
	}
	if built.Emitters3D[0].Running {
		t.Fatal("seek left the emitter running despite autostart: false")
	}
}

func vecNear(a, b math3d.Vec3, eps float32) bool {
	d := a.Sub(b)
	return d.X*d.X+d.Y*d.Y+d.Z*d.Z <= eps*eps
}

func TestSeekParticlesIsDeterministic(t *testing.T) {
	a, err := Build(particles3DScene(true), scene3d.NewNode("a"), particleAssets())
	if err != nil {
		t.Fatalf("Build a: %v", err)
	}
	b, err := Build(particles3DScene(true), scene3d.NewNode("b"), particleAssets())
	if err != nil {
		t.Fatalf("Build b: %v", err)
	}
	step := 100 * time.Millisecond
	a.SeekParticles(time.Second, step)
	b.SeekParticles(time.Second, step)
	pa := a.Emitters3D[0].Emitter.AppendParticles(nil)
	pb := b.Emitters3D[0].Emitter.AppendParticles(nil)
	if len(pa) != len(pb) {
		t.Fatalf("particle counts differ: %d != %d", len(pa), len(pb))
	}
	for i := range pa {
		if pa[i] != pb[i] {
			t.Fatalf("particle %d differs: %#v != %#v", i, pa[i], pb[i])
		}
	}
}

func TestBuildParticles3DInvalidYAMLPointsAtFile(t *testing.T) {
	assets := NewAssets(fstest.MapFS{
		"fx/bad.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nunknownField: true\n")},
	})
	doc := particles3DScene(true)
	doc.Layers[0].Objects[0].Particles3D.File = "fx/bad.particles3d.yaml"
	_, err := Build(doc, scene3d.NewNode("root"), assets)
	var fieldErr *sceneformat.FieldError
	if !errors.As(err, &fieldErr) {
		t.Fatalf("Build error = %v, want FieldError", err)
	}
	want := []string{"layers", "0", "objects", "0", "particles3d", "file"}
	if !slices.Equal(fieldErr.Path, want) {
		t.Fatalf("FieldError.Path = %q, want %q", fieldErr.Path, want)
	}
}

func TestBuildParticles3DOverrideAndDocumentOrder(t *testing.T) {
	const fastParticles3D = `version: 1
rate: 25
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 1s
speedMin: 2
speedMax: 2
seed: 11
`
	fsys := fstest.MapFS{
		"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(testParticles3D)},
		"fx/fast.particles3d.yaml":   &fstest.MapFile{Data: []byte(fastParticles3D)},
		"scenes/base.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
layers:
  - name: world
    objects:
      - id: first
        particles3d: {file: fx/sparks.particles3d.yaml, autostart: true}
      - id: second
`)},
		"scenes/child.scene.yaml": &fstest.MapFile{Data: []byte(`version: 4
inherits: scenes/base.scene.yaml
overrides:
  first:
    particles3d: {file: fx/fast.particles3d.yaml, autostart: false}
  second:
    particles3d: {file: fx/sparks.particles3d.yaml, autostart: true}
layers:
  - name: world
    objects:
      - id: third
        particles3d: {file: fx/fast.particles3d.yaml, autostart: true}
`)},
	}
	assets := NewAssets(fsys)
	raw, err := assets.Scene("scenes/child.scene.yaml")
	if err != nil {
		t.Fatalf("Scene: %v", err)
	}
	resolved, err := sceneformat.Resolve(raw, assets)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	built, err := Build(resolved, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Emitters3D) != 3 {
		t.Fatalf("len(Emitters3D) = %d, want 3", len(built.Emitters3D))
	}
	gotIDs := []string{built.Emitters3D[0].Object, built.Emitters3D[1].Object, built.Emitters3D[2].Object}
	wantIDs := []string{"first", "second", "third"}
	if !slices.Equal(gotIDs, wantIDs) {
		t.Fatalf("emitter order = %q, want %q", gotIDs, wantIDs)
	}
	if built.Emitters3D[0].Autostart || built.Emitters3D[0].Emitter.Rate != 25 {
		t.Fatalf("first emitter override not applied: autostart=%v rate=%v", built.Emitters3D[0].Autostart, built.Emitters3D[0].Emitter.Rate)
	}
	if !built.Emitters3D[1].Autostart || built.Emitters3D[1].Emitter.Rate != 10 {
		t.Fatalf("second emitter override not applied: autostart=%v rate=%v", built.Emitters3D[1].Autostart, built.Emitters3D[1].Emitter.Rate)
	}
	if got := built.Emitter3D("second"); got != built.Emitters3D[1] {
		t.Fatalf("Emitter3D(second) = %v, want %v", got, built.Emitters3D[1])
	}
	if got := built.Emitter3D("missing"); got != nil {
		t.Fatalf("Emitter3D(missing) = %v, want nil", got)
	}
}

func TestBuildParticles3DMovingParentWorldAndLocal(t *testing.T) {
	parentScene := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
				ID: "carrier",
				Children: []sceneformat.ObjectDoc{{
					ID:          "sparks",
					Particles3D: &sceneformat.Particles3DRef{File: "fx/sparks.particles3d.yaml", Autostart: true},
				}},
			}}}},
		}
	}

	t.Run("world_keeps_earlier_particles_in_place", func(t *testing.T) {
		world := scene3d.NewScene()
		built, err := Build(parentScene(), world.Root(), particleAssets())
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		built.StepParticles(time.Second)
		em := built.Emitter3D("sparks").Emitter
		before := em.AppendParticles(nil)
		if len(before) == 0 {
			t.Fatal("expected initial particles")
		}
		built.Objects["carrier"].SetPosition(math3d.Vec3{X: 12})
		const dt = 100 * time.Millisecond
		built.StepParticles(dt)
		after := em.AppendParticles(nil)
		if len(after) <= len(before) {
			t.Fatalf("expected new particles after parent move: %d -> %d", len(before), len(after))
		}
		for i, p := range before {
			want := p.Position.Add(p.Velocity.Scale(float32(dt.Seconds())))
			if !vecNear(after[i].Position, want, 1e-4) {
				t.Fatalf("world particle %d moved with parent: got %v, want %v", i, after[i].Position, want)
			}
		}
		for i, p := range after[len(before):] {
			if !(p.Position.X >= 12) {
				t.Fatalf("new world particle %d spawned at %v, want x>=12", i, p.Position)
			}
		}
	})

	t.Run("local_moves_particles_with_parent", func(t *testing.T) {
		localAssets := NewAssets(fstest.MapFS{
			"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(testParticles3D + "space: local\n")},
		})
		world := scene3d.NewScene()
		built, err := Build(parentScene(), world.Root(), localAssets)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		built.StepParticles(time.Second)
		em := built.Emitter3D("sparks").Emitter
		beforeCount := em.Count()
		if beforeCount == 0 {
			t.Fatal("expected initial local particles")
		}
		beforeWorld := make([]math3d.Vec3, beforeCount)
		for i := range beforeCount {
			beforeWorld[i] = em.ParticleWorldPos(i)
		}
		built.Objects["carrier"].SetPosition(math3d.Vec3{X: 12, Y: 3})
		const dt = 100 * time.Millisecond
		built.StepParticles(dt)
		for i := range beforeCount {
			got := em.ParticleWorldPos(i)
			// Local particle moved +0.1 along +X from velocity AND +12, +3 from the parent shift.
			want := beforeWorld[i].Add(math3d.Vec3{X: 12 + float32(dt.Seconds()), Y: 3})
			if !vecNear(got, want, 1e-3) {
				t.Fatalf("local particle %d world pos = %v, want %v", i, got, want)
			}
		}
	})
}

func TestBuildParticles3DConfigPositionOffsetRelativeToNode(t *testing.T) {
	const offsetParticles3D = `version: 1
position: {x: 2, y: 1, z: 0}
rate: 20
maxParticles: 16
lifetimeMin: 2s
lifetimeMax: 2s
speedMin: 0
speedMax: 0
seed: 3
`
	assets := NewAssets(fstest.MapFS{
		"fx/offset.particles3d.yaml": &fstest.MapFile{Data: []byte(offsetParticles3D)},
	})
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "sparks",
			X:           5,
			RotY:        float32(math.Pi / 2),
			Particles3D: &sceneformat.Particles3DRef{File: "fx/offset.particles3d.yaml", Autostart: true},
		}}}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// +90 deg around Y maps local (2, 1, 0) to (0, 1, -2); added to node pos (5, 0, 0) gives (5, 1, -2).
	wantPos := math3d.Vec3{X: 5, Y: 1, Z: -2}
	em := built.Emitter3D("sparks").Emitter
	if !vecNear(em.Position, wantPos, 1e-4) {
		t.Fatalf("initial emitter Position = %v, want %v", em.Position, wantPos)
	}
	built.StepParticles(200 * time.Millisecond)
	if em.Count() == 0 {
		t.Fatal("expected spawned particles")
	}
	for i := range em.Count() {
		if got := em.ParticleWorldPos(i); !vecNear(got, wantPos, 1e-4) {
			t.Fatalf("particle %d world pos = %v, want %v", i, got, wantPos)
		}
	}
}

func TestBuildParticles3DStopExpiresWithoutNewEmission(t *testing.T) {
	const shortLife = `version: 1
rate: 30
maxParticles: 64
lifetimeMin: 400ms
lifetimeMax: 400ms
speedMin: 1
speedMax: 1
seed: 5
`
	assets := NewAssets(fstest.MapFS{
		"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(shortLife)},
	})
	built, err := Build(particles3DScene(true), scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.StepParticles(300 * time.Millisecond)
	em := built.Emitter3D("sparks").Emitter
	beforeStop := em.Count()
	if beforeStop == 0 {
		t.Fatal("expected live particles before StopEmitter")
	}
	if err := built.StopEmitter("sparks"); err != nil {
		t.Fatalf("StopEmitter: %v", err)
	}
	built.StepParticles(100 * time.Millisecond)
	afterShort := em.Count()
	if afterShort > beforeStop {
		t.Fatalf("stopped emitter spawned new particles: %d -> %d", beforeStop, afterShort)
	}
	built.StepParticles(500 * time.Millisecond)
	if got := em.Count(); got != 0 {
		t.Fatalf("stopped emitter still has %d live particles after lifetime expired", got)
	}
}

func TestSeekParticlesPackedInstanceDeterminism(t *testing.T) {
	const flipbookCfg = `version: 1
direction: {y: 1}
shape: {kind: cone, radius: 0.3, angle: 0.4}
rate: 60
maxParticles: 128
lifetimeMin: 400ms
lifetimeMax: 900ms
speedMin: 1
speedMax: 3
gravity: {y: -2}
sizeMin: 0.05
sizeMax: 0.12
flipbook: {columns: 2, rows: 2, fps: 8, loop: true}
`
	camRight := math3d.Vec3Right()
	camUp := math3d.Vec3Up()
	const step = time.Second / 30
	const frames = 30
	target := time.Duration(frames) * step

	for _, tc := range []struct {
		name string
		seed string
	}{
		{name: "explicit_seed", seed: "seed: 7\n"},
		{name: "zero_seed", seed: "seed: 0\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			assets := NewAssets(fstest.MapFS{
				"fx/sparks.particles3d.yaml": &fstest.MapFile{Data: []byte(flipbookCfg + tc.seed)},
			})
			a, err := Build(particles3DScene(true), scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build a: %v", err)
			}
			b, err := Build(particles3DScene(true), scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build b: %v", err)
			}
			c, err := Build(particles3DScene(true), scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build c: %v", err)
			}

			a.SeekParticles(target, step)
			b.SeekParticles(target, step)
			for range frames {
				c.StepParticles(step)
			}

			instA := a.Emitter3D("sparks").Emitter.AppendInstances(nil, camRight, camUp)
			instB := b.Emitter3D("sparks").Emitter.AppendInstances(nil, camRight, camUp)
			instC := c.Emitter3D("sparks").Emitter.AppendInstances(nil, camRight, camUp)
			if len(instA) == 0 {
				t.Fatal("expected non-empty packed instances")
			}
			if !bytes.Equal(instA, instB) {
				t.Fatal("two separate builds diverged in packed instances after SeekParticles")
			}
			if !bytes.Equal(instA, instC) {
				t.Fatal("SeekParticles(N*step, step) diverged from stepping 0..N in packed instances")
			}

			fbA := a.Emitter3D("sparks").Emitter.AppendFlipbookInstances(nil, camRight, camUp)
			fbB := b.Emitter3D("sparks").Emitter.AppendFlipbookInstances(nil, camRight, camUp)
			fbC := c.Emitter3D("sparks").Emitter.AppendFlipbookInstances(nil, camRight, camUp)
			if !bytes.Equal(fbA, fbB) || !bytes.Equal(fbA, fbC) {
				t.Fatal("flipbook packed instances diverged across builds or seek vs step")
			}
		})
	}
}

func TestAssetsParticles3DLoadsPointCache(t *testing.T) {
	const pcache = "pcache\nformat ascii 1.0\nelements 1\nproperty float position.x\nproperty float position.y\nproperty float position.z\nproperty float color.r\nproperty float color.g\nproperty float color.b\nend_header\n0 1 0 0 1 0\n"
	fsys := fstest.MapFS{
		"fx/embers.particles3d.yaml": &fstest.MapFile{Data: []byte("version: 1\nshape: {kind: points, pointCache: fx/embers.pcache}\n")},
		"fx/embers.pcache":           &fstest.MapFile{Data: []byte(pcache)},
	}
	cfg, err := NewAssets(fsys).Particles3D("fx/embers.particles3d.yaml")
	if err != nil {
		t.Fatal(err)
	}
	if pts, cols := cfg.Shape.Points(), cfg.Shape.PointColors(); len(pts) != 1 || pts[0] != (math3d.Vec3{Y: 1}) || len(cols) != 1 || cols[0] != 0x00ff00ff {
		t.Fatalf("points %v colors %v, want the cache's", pts, cols)
	}
	delete(fsys, "fx/embers.pcache")
	if _, err := NewAssets(fsys).Particles3D("fx/embers.particles3d.yaml"); err == nil || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing cache: err = %v, want fs.ErrNotExist", err)
	}
}

func TestParticles3DLifecyclePrewarmStopAndClearOnFinished(t *testing.T) {
	const emitterYAML = `version: 1
rate: 60
prewarm: 200ms
lifetimeMin: 100ms
lifetimeMax: 100ms
speedMin: 1
speedMax: 1
seed: 5
`
	fsys := fstest.MapFS{
		"fx/smoke.particles3d.yaml": &fstest.MapFile{Data: []byte(emitterYAML)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "3D Particles Lifecycle",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "auto_destroy",
						Particles3D: &sceneformat.Particles3DRef{
							File:       "fx/smoke.particles3d.yaml",
							Autostart:  true,
							OnFinished: "destroy",
						},
					},
					{
						ID: "manual_clear",
						Particles3D: &sceneformat.Particles3DRef{
							File:      "fx/smoke.particles3d.yaml",
							Autostart: false,
						},
					},
				},
			},
		},
	}

	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Autostart emitter is prewarmed immediately; non-autostart emitter starts empty.
	autoEm := built.Emitter3D("auto_destroy")
	if autoEm == nil || autoEm.Emitter.Count() == 0 {
		t.Fatalf("autostart emitter should be prewarmed, got %+v", autoEm)
	}
	manEm := built.Emitter3D("manual_clear")
	if manEm == nil || manEm.Emitter.Count() != 0 {
		t.Fatalf("non-autostart emitter should start empty, got count=%d", manEm.Emitter.Count())
	}

	// StopEmitter + StepParticles drains and triggers OnFinishedFunc + destroy.
	finCalled := 0
	autoEm.OnFinishedFunc = func() { finCalled++ }
	if err := built.StopEmitter("auto_destroy"); err != nil {
		t.Fatalf("StopEmitter: %v", err)
	}
	for range 20 {
		built.StepParticles(20 * time.Millisecond)
	}
	if finCalled != 1 {
		t.Fatalf("OnFinishedFunc called %d times, want 1", finCalled)
	}
	if built.Emitter3D("auto_destroy") != nil {
		t.Fatal("onFinished:destroy should remove emitter from Built.Emitters3D")
	}

	// StartEmitter prewarms manual emitter; StopAndClearEmitter clears in the same frame.
	if err := built.StartEmitter("manual_clear"); err != nil {
		t.Fatalf("StartEmitter: %v", err)
	}
	if manEm.Emitter.Count() == 0 {
		t.Fatal("StartEmitter should prewarm emitter with Prewarm > 0")
	}
	if err := built.StopAndClearEmitter("manual_clear"); err != nil {
		t.Fatalf("StopAndClearEmitter: %v", err)
	}
	if manEm.Emitter.Count() != 0 || manEm.Running || !manEm.Finished {
		t.Fatalf("after StopAndClearEmitter: count=%d running=%v finished=%v, want 0 false true", manEm.Emitter.Count(), manEm.Running, manEm.Finished)
	}
}

func TestParticles3DReentrantRestartInOnFinishedFunc(t *testing.T) {
	const emitterYAML = `version: 1
rate: 60
prewarm: 100ms
lifetimeMin: 40ms
lifetimeMax: 40ms
`
	fsys := fstest.MapFS{
		"fx/smoke.particles3d.yaml": &fstest.MapFile{Data: []byte(emitterYAML)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "3D Reentrant Restart",
		Layers: []sceneformat.LayerDoc{
			{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "smoke",
						Particles3D: &sceneformat.Particles3DRef{
							File:       "fx/smoke.particles3d.yaml",
							Autostart:  true,
							OnFinished: "destroy",
						},
					},
				},
			},
		},
	}

	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	em := built.Emitter3D("smoke")
	restarted := false
	em.OnFinishedFunc = func() {
		if !restarted {
			restarted = true
			_ = built.StartEmitter("smoke")
		}
	}

	if err := built.StopEmitter("smoke"); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		built.StepParticles(20 * time.Millisecond)
	}
	if !restarted {
		t.Fatal("expected OnFinishedFunc to fire and restart emitter")
	}
	if got := built.Emitter3D("smoke"); got == nil || !got.Running || got.Finished || !got.Node.Visible {
		t.Fatalf("restarted emitter should stay alive, running, and visible, got %+v", got)
	}
}
