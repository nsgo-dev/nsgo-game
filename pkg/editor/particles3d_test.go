package editor_test

import (
	"bytes"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func fullFeaturedEmitter3DConfig() particles.Emitter3DConfig {
	// The top-level emitter simulates on the CPU because a top-level gpu definition refuses CPU-only fields (colliders, trails, sub-emitters...); the nested sub-emitter carries the gpu simulation fields instead, which a nested definition may set because it always runs on the CPU.
	return particles.Emitter3DConfig{
		Position:           math3d.Vec3{X: 1, Y: 2, Z: -0.5},
		Direction:          math3d.Vec3{X: 0, Y: 1, Z: 0},
		DirectionMode:      particles.DirectionModeShapeNormal,
		Spherize:           0.35,
		RandomizeDirection: 0.15,
		Up:                 math3d.Vec3{X: 0, Y: 0, Z: 1},
		Rotation:           math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5).Norm(),
		Space:              particles.SpaceLocal,
		Shape: particles.Cone(0.8, 0.45).
			Length(1.6).
			EmitSurface().
			Arc(3.14).
			WithOffset(math3d.Vec3{X: 0.1, Y: 0.2, Z: 0.3}).
			WithScale(math3d.Vec3{X: 1.2, Y: 1.0, Z: 1.2}),
		Billboard:          particles.BillboardStretched,
		Blend:              particles.BlendAdditive,
		StretchFactor:      0.12,
		Axis:               math3d.Vec3{X: 0, Y: 1, Z: 0},
		Rate:               48,
		RateCurve:          particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.5}},
		RateCurveDuration:  2 * time.Second,
		MaxParticles:       4096,
		Overflow:           particles.OverflowKillOldest,
		MaxTotalParticles:  8192,
		LifetimeMin:        400 * time.Millisecond,
		LifetimeMax:        900 * time.Millisecond,
		SpeedMin:           1.5,
		SpeedMax:           4.5,
		Spread:             0.3,
		Drag:               0.25,
		Gravity:            math3d.Vec3{X: 0, Y: -3.2, Z: 0},
		OrbitVelocity:      particles.FloatCurve{{T: 0, Value: 0.5}, {T: 1, Value: 1.5}},
		RadialAccel:        particles.FloatCurve{{T: 0, Value: 0.2}, {T: 1, Value: -0.2}},
		TangentialAccel:    particles.FloatCurve{{T: 0, Value: 0.4}, {T: 1, Value: 0.8}},
		Damping:            particles.FloatCurve{{T: 0, Value: 0.1}, {T: 1, Value: 0.6}},
		SizeMin:            0.15,
		SizeMax:            0.4,
		SizeScaleMin:       math3d.Vec3{X: 0.8, Y: 1.0, Z: 0.8},
		SizeScaleMax:       math3d.Vec3{X: 1.2, Y: 1.5, Z: 1.2},
		InitialRotationMin: -0.5,
		InitialRotationMax: 0.5,
		RotationSpeedMin:   -1.0,
		RotationSpeedMax:   1.0,
		AngularVelocityMin: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5},
		AngularVelocityMax: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5},
		AlignToVelocity:    true,
		SizeCurve:          particles.FloatCurve{{T: 0, Value: 0.4}, {T: 0.5, Value: 1.2}, {T: 1, Value: 0.1}},
		SizeCurveMax:       particles.FloatCurve{{T: 0, Value: 0.8}, {T: 1, Value: 0.3}},
		AlphaCurve:         particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
		AlphaCurveMax:      particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0.2}},
		RotationCurve:      particles.FloatCurve{{T: 0, Value: 0}, {T: 1, Value: 1.57}},
		RotationCurveMax:   particles.FloatCurve{{T: 0, Value: 0.2}, {T: 1, Value: 3.14}},
		ColorCurve: particles.ColorCurve{
			{T: 0, Color: core.Color(0xffcc55ff)},
			{T: 1, Color: core.Color(0xee332200)},
		},
		StartColor: particles.ColorCurve{
			{T: 0, Color: core.Color(0xffffffff)},
			{T: 1, Color: core.Color(0xffaa88ff)},
		},
		Color: core.Color(0xffeeccff),
		Flipbook: particles.Flipbook3D{
			Columns:     4,
			Rows:        4,
			FPS:         24,
			Offset:      1,
			Loop:        true,
			RandomStart: true,
		},
		CollisionRadius: 0.12,
		Colliders: []particles.Collider3D{
			particles.PlaneCollider3D(math3d.Vec3{Y: -1}, math3d.Vec3{Y: 1}, 0.6, 0.2),
			particles.SphereCollider3D(math3d.Vec3{X: 2, Y: 0, Z: 0}, 0.75, 0.4, 0.1),
			particles.SDFGridCollider3D(&particles.SDFGrid3D{
				Min:       math3d.Vec3{X: -1, Y: -1, Z: -1},
				Max:       math3d.Vec3{X: 1, Y: 1, Z: 1},
				SizeX:     2,
				SizeY:     2,
				SizeZ:     2,
				Distances: []float32{1, 1, 1, 1, 1, 1, 1, 1},
			}, 0.5, 0.1),
			particles.HeightFieldCollider3D(&particles.HeightGrid3D{
				Origin:      math3d.Vec3{X: -2, Y: -2, Z: -2},
				CellSize:    1,
				HeightScale: 1,
				Cols:        2,
				Rows:        2,
				Heights:     []float32{0, 0.2, 0.1, 0.3},
			}, 0.3, 0.2),
		},
		Attractors: []particles.Attractor3D{
			particles.SphereAttractor3D(math3d.Vec3{Y: 2.5}, 3.0, 5.0, 1.5),
			particles.VectorFieldAttractor3D(
				math3d.Vec3{},
				math3d.Vec3{X: 4, Y: 4, Z: 4},
				&particles.VectorField3D{
					Min:   math3d.Vec3{X: -2, Y: -2, Z: -2},
					Max:   math3d.Vec3{X: 2, Y: 2, Z: 2},
					SizeX: 2, SizeY: 2, SizeZ: 2,
					Vectors: []math3d.Vec3{
						{X: 1}, {X: 1}, {X: 1}, {X: 1},
						{X: 1}, {X: 1}, {X: 1}, {X: 1},
					},
				},
				2.0,
			),
		},
		Turbulence: particles.Turbulence3D{
			Strength: 1.8,
			Scale:    0.75,
			Speed:    0.5,
			Seed:     99,
		},
		Trail: &particles.Trail3DConfig{
			Mode:           particles.Trail3DTube,
			MaxPoints:      24,
			Lifetime:       350 * time.Millisecond,
			MinDistance:    0.05,
			Width:          0.14,
			RadialSegments: 8,
			WidthCurve:     particles.FloatCurve{{T: 0, Value: 1}, {T: 1, Value: 0}},
			ColorCurve: particles.ColorCurve{
				{T: 0, Color: core.Color(0xffffffff)},
				{T: 1, Color: core.Color(0x4488ff00)},
			},
			Color: core.Color(0x88ccffff),
		},
		SubEmitters: []particles.SubEmitterRule3D{
			{
				Mode:            particles.SubEmitterAtEnd,
				Amount:          4,
				InheritVelocity: 0.4,
				Config: particles.Emitter3DConfig{
					Simulation:           particles.SimulationGPU,
					FallbackMaxParticles: 32,
					Shape:                particles.Sphere(0.2),
					MaxParticles:         64,
					LifetimeMin:          200 * time.Millisecond,
					LifetimeMax:          400 * time.Millisecond,
					SpeedMin:             0.8,
					SpeedMax:             1.8,
					SizeMin:              0.06,
					SizeMax:              0.12,
					Seed:                 17,
				},
			},
		},
		DrawPasses: []particles.DrawPass3D{
			{Kind: particles.DrawPass3DQuad, Material: "materials/spark.material.yaml"},
			{Kind: particles.DrawPass3DMesh, MeshPath: "models/shard.glb", Material: "materials/shard.material.yaml"},
			{Kind: particles.DrawPass3DTrail, Material: "materials/trail.material.yaml"},
		},
		Seed: 12345,
	}
}

func TestParticles3DOpenEditUndoRedoDirtyAndLosslessRoundTrip(t *testing.T) {
	dir := t.TempDir()
	vfxPath := filepath.Join(dir, "sparks.particles3d.yaml")
	orig := fullFeaturedEmitter3DConfig()
	raw, err := particles.MarshalConfig3DYAML(orig)
	if err != nil {
		t.Fatalf("MarshalConfig3DYAML: %v", err)
	}
	if err := os.WriteFile(vfxPath, raw, 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenParticles3DFile(vfxPath); err != nil {
		t.Fatalf("OpenParticles3DFile: %v", err)
	}
	if !ed.Particles3DOpen() || ed.Particles3DPath() != vfxPath {
		t.Fatalf("open=%v path=%q", ed.Particles3DOpen(), ed.Particles3DPath())
	}
	if ed.Particles3DDirty() || ed.HasUnsavedChanges() {
		t.Fatal("freshly opened 3D VFX should not be dirty")
	}

	// Verify exact byte-for-byte round-trip before edits.
	saved0, err := ed.SaveParticles3DYAML()
	if err != nil {
		t.Fatalf("SaveParticles3DYAML: %v", err)
	}
	if !bytes.Equal(raw, saved0) {
		t.Fatalf("initial YAML mismatch:\ngot:\n%s\nwant:\n%s", saved0, raw)
	}

	// Perform undoable edits across fields while preserving all untouched advanced fields.
	if err := ed.SetParticles3DRate(72); err != nil {
		t.Fatalf("SetParticles3DRate: %v", err)
	}
	if !ed.Particles3DDirty() || !ed.HasUnsavedChanges() {
		t.Fatal("expected dirty state after rate edit")
	}
	if err := ed.SetParticles3DGravity(math3d.Vec3{X: 0.5, Y: -6.0, Z: -0.2}); err != nil {
		t.Fatalf("SetParticles3DGravity: %v", err)
	}
	if err := ed.SetParticles3DTurbulence(particles.Turbulence3D{Strength: 2.4, Scale: 0.9, Speed: 0.8, Seed: 77}); err != nil {
		t.Fatalf("SetParticles3DTurbulence: %v", err)
	}

	// Navigate into sub-emitter, edit child speed, navigate back.
	if err := ed.SetParticles3DTargetPath([]int{0}); err != nil {
		t.Fatalf("SetParticles3DTargetPath: %v", err)
	}
	if err := ed.SetParticles3DSpeed(1.2, 3.0); err != nil {
		t.Fatalf("child SetParticles3DSpeed: %v", err)
	}
	if err := ed.SetParticles3DTargetPath(nil); err != nil {
		t.Fatalf("SetParticles3DTargetPath(nil): %v", err)
	}

	// Undo all 4 edits -> returns to clean state.
	for range 4 {
		if !ed.Undo() {
			t.Fatal("expected Undo to succeed")
		}
	}
	if ed.Particles3DDirty() {
		t.Fatal("expected clean state after undoing all edits")
	}

	// Redo all 4 edits -> dirty again.
	for range 4 {
		if !ed.Redo() {
			t.Fatal("expected Redo to succeed")
		}
	}
	if !ed.Particles3DDirty() {
		t.Fatal("expected dirty state after redoing edits")
	}

	// Save to disk and re-parse with strict particles.UnmarshalConfig3DYAML.
	if err := ed.SaveParticles3D(); err != nil {
		t.Fatalf("SaveParticles3D: %v", err)
	}
	if ed.Particles3DDirty() || ed.HasUnsavedChanges() {
		t.Fatal("expected clean state after SaveParticles3D")
	}

	diskBytes, err := os.ReadFile(vfxPath)
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := particles.UnmarshalConfig3DYAML(diskBytes)
	if err != nil {
		t.Fatalf("UnmarshalConfig3DYAML after save: %v", err)
	}
	if reloaded.MaxParticles != 4096 || reloaded.MaxTotalParticles != 8192 {
		t.Fatalf("particle caps lost: max=%d maxTotal=%d", reloaded.MaxParticles, reloaded.MaxTotalParticles)
	}
	if len(reloaded.SubEmitters) == 1 {
		if sub := reloaded.SubEmitters[0].Config; sub.Simulation != particles.SimulationGPU || sub.FallbackMaxParticles != 32 || sub.MaxParticles != 64 {
			t.Fatalf("GPU simulation fields lost: sim=%q fallback=%d max=%d", sub.Simulation, sub.FallbackMaxParticles, sub.MaxParticles)
		}
	}
	if reloaded.Rate != 72 || reloaded.Gravity != (math3d.Vec3{X: 0.5, Y: -6.0, Z: -0.2}) || reloaded.Turbulence.Strength != 2.4 {
		t.Fatalf("edited fields mismatch: rate=%v grav=%v turb=%+v", reloaded.Rate, reloaded.Gravity, reloaded.Turbulence)
	}
	if len(reloaded.Colliders) != 4 || reloaded.Colliders[2].SDF == nil || reloaded.Colliders[3].HeightGrid == nil {
		t.Fatalf("colliders/SDF/HeightGrid not preserved: %+v", reloaded.Colliders)
	}
	if len(reloaded.Attractors) != 2 || reloaded.Attractors[1].VectorField == nil {
		t.Fatalf("attractors/VectorField not preserved: %+v", reloaded.Attractors)
	}
	if reloaded.Trail == nil || reloaded.Trail.Mode != particles.Trail3DTube || len(reloaded.Trail.WidthCurve) != 2 {
		t.Fatalf("trail not preserved: %+v", reloaded.Trail)
	}
	if len(reloaded.SubEmitters) != 1 || reloaded.SubEmitters[0].Config.SpeedMin != 1.2 || reloaded.SubEmitters[0].Config.SpeedMax != 3.0 {
		t.Fatalf("sub-emitter edit not preserved: %+v", reloaded.SubEmitters)
	}
	if len(reloaded.DrawPasses) != 3 || reloaded.DrawPasses[1].MeshPath != "models/shard.glb" {
		t.Fatalf("drawPasses not preserved: %+v", reloaded.DrawPasses)
	}
	if reloaded.Flipbook.Columns != 4 || reloaded.Flipbook.Rows != 4 || !reloaded.Flipbook.RandomStart {
		t.Fatalf("flipbook not preserved: %+v", reloaded.Flipbook)
	}
}

func TestParticles3DPlaybackAndDeterministicScrubber(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.NewParticles3D(); err != nil {
		t.Fatalf("NewParticles3D: %v", err)
	}
	if err := ed.SetParticles3DSeed(4242); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddParticles3DBurst(particles.Burst{Time: 250 * time.Millisecond, Count: 18, Cycles: 2, Interval: 400 * time.Millisecond}); err != nil {
		t.Fatalf("AddParticles3DBurst: %v", err)
	}

	ed.PauseParticles3D()
	if ed.Particles3DPlaying() {
		t.Fatal("expected paused")
	}

	// Deterministic seek to 750ms.
	ed.SeekParticles3D(750 * time.Millisecond)
	if ed.Particles3DElapsed() != 750*time.Millisecond {
		t.Fatalf("elapsed = %v, want 750ms", ed.Particles3DElapsed())
	}
	snapA := ed.Particles3DPreview().Particles()
	if len(snapA) == 0 {
		t.Fatal("expected live particles after deterministic seek to 750ms")
	}

	// Perturb state with steps, manual burst, and restart, then seek again to 750ms.
	ed.StepParticles3D(200 * time.Millisecond)
	ed.BurstParticles3DPreview(25)
	ed.RestartParticles3D()
	if ed.Particles3DElapsed() != 0 || ed.Particles3DPreview().Count() != 0 {
		t.Fatalf("expected clean reset on restart: elapsed=%v count=%d", ed.Particles3DElapsed(), ed.Particles3DPreview().Count())
	}

	ed.SeekParticles3D(750 * time.Millisecond)
	snapB := ed.Particles3DPreview().Particles()
	if !reflect.DeepEqual(snapA, snapB) {
		t.Fatalf("deterministic seek mismatch: lenA=%d lenB=%d", len(snapA), len(snapB))
	}

	// Play/Pause/Loop/Duration checks.
	if err := ed.PlayParticles3D(); err != nil {
		t.Fatal(err)
	}
	if !ed.Particles3DPlaying() {
		t.Fatal("expected playing")
	}
	ed.SetParticles3DLoop(false)
	if ed.Particles3DLoop() {
		t.Fatal("expected loop false")
	}
	if err := ed.SetParticles3DDuration(5 * time.Second); err != nil {
		t.Fatal(err)
	}
	if ed.Particles3DDuration() != 5*time.Second {
		t.Fatalf("duration = %v, want 5s", ed.Particles3DDuration())
	}
	if err := ed.SetParticles3DDuration(10 * time.Millisecond); err == nil {
		t.Fatal("expected error for below-min duration")
	}
}

func TestParticles3DCurvesGradientsBurstsShapeHandlesAndDragCancel(t *testing.T) {
	ed, err := editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.NewParticles3D(); err != nil {
		t.Fatal(err)
	}

	// 1. Float curve add + coalesced drag + undo + Escape/cancel.
	idx, err := ed.AddParticles3DFloatStop(editor.Particles3DCurveSize, 0.5, 1.5)
	if err != nil || idx < 0 {
		t.Fatalf("AddParticles3DFloatStop: idx=%d err=%v", idx, err)
	}
	if err := ed.BeginParticles3DCurveDrag(editor.Particles3DCurveSize, idx); err != nil {
		t.Fatal(err)
	}
	_ = ed.UpdateParticles3DCurveDrag(0.6, 1.8)
	_ = ed.UpdateParticles3DCurveDrag(0.65, 2.0)
	if err := ed.EndParticles3DCurveDrag(); err != nil {
		t.Fatal(err)
	}
	cfg := ed.Particles3D()
	if cfg.SizeCurve[idx].T != 0.65 || cfg.SizeCurve[idx].Value != 2.0 {
		t.Fatalf("curve drag not committed: %+v", cfg.SizeCurve)
	}
	// Cancel mid-drag restores pre-drag state with zero new history step.
	if err := ed.BeginParticles3DCurveDrag(editor.Particles3DCurveSize, idx); err != nil {
		t.Fatal(err)
	}
	_ = ed.UpdateParticles3DCurveDrag(0.2, 0.1)
	if !ed.CancelParticles3DCurveDrag() {
		t.Fatal("expected CancelParticles3DCurveDrag true")
	}
	if got := ed.Particles3D().SizeCurve[idx].Value; got != 2.0 {
		t.Fatalf("cancelled curve drag left value=%v, want 2.0", got)
	}
	// Single Undo reverts the whole coalesced drag back to 1.5.
	if !ed.Undo() {
		t.Fatal("expected Undo to revert coalesced curve drag")
	}
	if got := ed.Particles3D().SizeCurve[idx].Value; got != 1.5 {
		t.Fatalf("after single Undo value=%v, want 1.5", got)
	}

	// 2. Color gradient stop add, edit, drag, remove.
	ed.SetParticles3DActiveCurve(editor.Particles3DCurveColor)
	cIdx, err := ed.AddParticles3DColorStop(editor.Particles3DCurveColor, 0.5, core.Color(0x33aaffff))
	if err != nil || cIdx < 0 {
		t.Fatalf("AddParticles3DColorStop: %v", err)
	}
	if _, err := ed.SetParticles3DColorStop(editor.Particles3DCurveColor, cIdx, 0.4, core.Color(0x44bbffff)); err != nil {
		t.Fatal(err)
	}
	if err := ed.RemoveParticles3DColorStop(editor.Particles3DCurveColor, cIdx); err != nil {
		t.Fatal(err)
	}

	// 3. Burst timeline drag commit & cancel.
	if err := ed.AddParticles3DBurst(particles.Burst{Time: 500 * time.Millisecond, Count: 12, Cycles: 1, Interval: time.Second}); err != nil {
		t.Fatal(err)
	}
	if err := ed.BeginParticles3DBurstDrag(0); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateParticles3DBurstDrag(1.25); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndParticles3DBurstDrag(); err != nil {
		t.Fatal(err)
	}
	if got := ed.Particles3DBursts()[0].Time; got != 1250*time.Millisecond {
		t.Fatalf("burst drag time=%v, want 1.25s", got)
	}
	if err := ed.BeginParticles3DBurstDrag(0); err != nil {
		t.Fatal(err)
	}
	_ = ed.UpdateParticles3DBurstDrag(2.5)
	if !ed.CancelParticles3DBurstDrag() {
		t.Fatal("expected CancelParticles3DBurstDrag true")
	}
	if got := ed.Particles3DBursts()[0].Time; got != 1250*time.Millisecond {
		t.Fatalf("cancelled burst drag left time=%v, want 1.25s", got)
	}

	// 4. 3D shape gizmo handle drag commit (single undo) & cancel.
	if err := ed.SetParticles3DShape(particles.Sphere(1.0)); err != nil {
		t.Fatal(err)
	}
	if err := ed.BeginParticles3DShapeHandleDrag(editor.Particles3DHandleRadius, 100, 100, 50); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateParticles3DShapeHandleDrag(150, 100); err != nil {
		t.Fatal(err)
	}
	if err := ed.EndParticles3DShapeHandleDrag(); err != nil {
		t.Fatal(err)
	}
	if got := ed.Particles3D().Shape.Radius(); !(math.Abs(float64(got-2.0)) <= 0.02) {
		t.Fatalf("sphere radius after handle drag=%v, want 2.0", got)
	}
	if err := ed.BeginParticles3DShapeHandleDrag(editor.Particles3DHandleRadius, 100, 100, 50); err != nil {
		t.Fatal(err)
	}
	_ = ed.UpdateParticles3DShapeHandleDrag(250, 100)
	if !ed.CancelParticles3DShapeHandleDrag() {
		t.Fatal("expected CancelParticles3DShapeHandleDrag true")
	}
	if got := ed.Particles3D().Shape.Radius(); !(math.Abs(float64(got-2.0)) <= 0.02) {
		t.Fatalf("cancelled shape drag left radius=%v, want 2.0", got)
	}
	if !ed.Undo() {
		t.Fatal("expected single Undo to revert shape handle drag")
	}
	if got := ed.Particles3D().Shape.Radius(); !(math.Abs(float64(got-1.0)) <= 0.02) {
		t.Fatalf("after Undo sphere radius=%v, want 1.0", got)
	}

	// 5. Orbit camera drag, zoom bounds, NaN/Inf guards.
	cam0 := ed.Particles3DCameraState()
	ed.BeginParticles3DOrbitDrag(100, 100)
	ed.UpdateParticles3DOrbitDrag(140, 120)
	ed.EndParticles3DOrbitDrag()
	cam1 := ed.Particles3DCameraState()
	if cam1.Yaw == cam0.Yaw || cam1.Pitch == cam0.Pitch {
		t.Fatalf("expected orbit drag to update yaw/pitch: before=%+v after=%+v", cam0, cam1)
	}
	ed.OrbitParticles3DCamera(float32(math.NaN()), float32(math.Inf(1)))
	if math.IsNaN(float64(ed.Particles3DCameraState().Yaw)) || math.IsInf(float64(ed.Particles3DCameraState().Pitch), 0) {
		t.Fatal("camera accepted NaN/Inf")
	}
	ed.ZoomParticles3DCamera(0.0001)
	if !(ed.Particles3DCameraState().Distance >= 0.5) {
		t.Fatalf("camera distance below min clamp: %v", ed.Particles3DCameraState().Distance)
	}
	ed.ResetParticles3DCamera()
	if ed.Particles3DCameraState() != editor.DefaultParticles3DCamera() {
		t.Fatal("ResetParticles3DCamera did not restore default")
	}
	if err := ed.SetParticles3DRate(float32(math.NaN())); err == nil {
		t.Fatal("expected NaN rate to fail")
	}
	if err := ed.SetParticles3DGravity(math3d.Vec3{Y: float32(math.Inf(-1))}); err == nil {
		t.Fatal("expected Inf gravity to fail")
	}
}

func TestParticles3DProjectFileCommandPaletteAndUnsavedSaveAll(t *testing.T) {
	dir := writeEditorProject(t)
	vfxYAML := "version: 1\nrate: 25\nmaxParticles: 128\nlifetimeMin: 400ms\nlifetimeMax: 800ms\nseed: 7\n"
	vfxFull := filepath.Join(dir, "vfx", "fire.particles3d.yaml")
	if err := os.MkdirAll(filepath.Dir(vfxFull), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(vfxFull, []byte(vfxYAML), 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}

	// Traversal outside project root must be refused.
	if err := ed.OpenParticles3DProjectFile("../outside.particles3d.yaml"); err == nil {
		t.Fatal("expected path escape to be rejected")
	}

	// Open via Command Palette's OpenProjectFile.
	if err := ed.OpenProjectFile("vfx/fire.particles3d.yaml"); err != nil {
		t.Fatalf("OpenProjectFile: %v", err)
	}
	if !ed.Particles3DOpen() {
		t.Fatal("expected 3D VFX panel to open via OpenProjectFile")
	}
	if ed.HasUnsavedChanges() {
		t.Fatal("expected clean unsaved state immediately after open")
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1280, 800), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))
	if app.Exists("id:toolbar-unsaved") {
		t.Fatal("expected toolbar-unsaved hidden before edits")
	}

	if err := ed.SetParticles3DRate(90); err != nil {
		t.Fatal(err)
	}
	if !ed.Particles3DDirty() || !ed.HasUnsavedChanges() {
		t.Fatal("expected HasUnsavedChanges true when 3D VFX is dirty")
	}
	app.Settle()
	if !app.Exists("id:toolbar-unsaved") {
		t.Fatal("expected toolbar-unsaved shown via unsavedMemo when 3D VFX is dirty")
	}

	// SaveAll must persist the dirty 3D VFX file and clear dirty state.
	if err := ed.SaveAll(); err != nil {
		t.Fatalf("SaveAll: %v", err)
	}
	if ed.Particles3DDirty() || ed.HasUnsavedChanges() {
		t.Fatal("expected clean state after SaveAll")
	}
	app.Settle()
	if app.Exists("id:toolbar-unsaved") {
		t.Fatal("expected toolbar-unsaved cleared after SaveAll")
	}
	savedBytes, err := os.ReadFile(vfxFull)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := particles.UnmarshalConfig3DYAML(savedBytes)
	if err != nil || parsed.Rate != 90 {
		t.Fatalf("reloaded saved 3D VFX rate=%v err=%v", parsed.Rate, err)
	}
}

func TestParticles3DUISmokeMountAndTabs(t *testing.T) {
	ed := newTestEditor(t)
	if err := ed.NewParticles3D(); err != nil {
		t.Fatalf("NewParticles3D: %v", err)
	}
	if err := ed.AddParticles3DBurst(particles.Burst{Time: 200 * time.Millisecond, Count: 12, Cycles: 1, Interval: 500 * time.Millisecond}); err != nil {
		t.Fatal(err)
	}
	if err := ed.SetParticles3DTrailEnabled(true); err != nil {
		t.Fatal(err)
	}
	ed.StepParticles3D(100 * time.Millisecond)

	// Place a 3D object with Particles3D component so inspector's Edit 3D VFX button is also mounted.
	id, err := ed.PlaceObject(ed.ActiveLayer, sceneformat.ObjectDoc{
		Name:        "fx_emitter",
		Particles3D: &sceneformat.Particles3DRef{File: "vfx/fire.particles3d.yaml", Autostart: true},
	})
	if err != nil {
		t.Fatalf("PlaceObject: %v", err)
	}
	ed.SelectObject(id)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))

	if app.Find("id:particles3d-panel") == nil {
		t.Fatal("particles3d-panel not mounted")
	}
	if app.Find("id:particles3d-viewport-canvas") == nil {
		t.Fatal("particles3d-viewport-canvas not mounted")
	}
	if app.Find("id:particles3d-scrubber-canvas") == nil {
		t.Fatal("particles3d-scrubber-canvas not mounted")
	}
	if app.Find("id:inspector-particles3d-edit-vfx") == nil {
		t.Fatal("inspector-particles3d-edit-vfx button not mounted")
	}

	// Switch through every section tab cleanly.
	for _, tab := range []struct {
		btnID  string
		bodyID string
	}{
		{"id:particles3d-tab-shape", "id:particles3d-shape-section"},
		{"id:particles3d-tab-motion", "id:particles3d-motion-section"},
		{"id:particles3d-tab-forces", "id:particles3d-forces-section"},
		{"id:particles3d-tab-curves", "id:particles3d-curve-canvas"},
		{"id:particles3d-tab-bursts", "id:particles3d-burst-canvas"},
		{"id:particles3d-tab-render", "id:particles3d-render-section"},
		{"id:particles3d-tab-subs", "id:particles3d-subs-section"},
	} {
		app.Press(tab.btnID)
		if app.Find(tab.bodyID) == nil {
			t.Errorf("after pressing %s, expected %s to be mounted", tab.btnID, tab.bodyID)
		}
	}

	// Verify active drag cancellation on Play and Close.
	if err := ed.BeginParticles3DShapeHandleDrag(editor.Particles3DHandleRadius, 100, 100, 50); err != nil {
		t.Fatal(err)
	}
	if err := ed.UpdateParticles3DShapeHandleDrag(140, 100); err != nil {
		t.Fatal(err)
	}
	if !ed.CancelParticles3DInteractions() {
		t.Fatal("expected CancelParticles3DInteractions to cancel active shape drag")
	}

	// Cleanly close via button.
	app.Press("id:particles3d-close")
	if ed.Particles3DOpen() {
		t.Fatal("expected particles3d panel closed after pressing close")
	}
}

func TestParticles3DCorruptYAMLPreservesPriorState(t *testing.T) {
	ed := newTestEditor(t)
	tmp := t.TempDir()
	validPath := filepath.Join(tmp, "valid.particles3d.yaml")
	validCfg := particles.Emitter3DConfig{
		Shape:        particles.Sphere(0.75),
		Rate:         42,
		MaxParticles: 128,
		LifetimeMin:  300 * time.Millisecond,
		LifetimeMax:  600 * time.Millisecond,
		SizeMin:      0.1,
		SizeMax:      0.2,
		Seed:         7,
	}
	validData, err := particles.MarshalConfig3DYAML(validCfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(validPath, validData, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenParticles3DFile(validPath); err != nil {
		t.Fatalf("OpenParticles3DFile valid: %v", err)
	}
	if err := ed.SetParticles3DRate(77); err != nil {
		t.Fatal(err)
	}

	// Corrupt YAML bytes must fail without clobbering open asset, edits, or path.
	if err := ed.OpenParticles3DYAML([]byte("version: 1\nrate: [not-a-number")); err == nil {
		t.Fatal("expected error loading corrupt YAML")
	}
	corruptPath := filepath.Join(tmp, "broken.particles3d.yaml")
	if err := os.WriteFile(corruptPath, []byte("unknownField: true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenParticles3DFile(corruptPath); err == nil {
		t.Fatal("expected error loading corrupt YAML file")
	}

	if !ed.Particles3DOpen() {
		t.Fatal("expected prior open emitter to remain open after corrupt load")
	}
	if ed.Particles3DPath() != validPath {
		t.Fatalf("path changed after corrupt load: got %q, want %q", ed.Particles3DPath(), validPath)
	}
	if !ed.Particles3DDirty() {
		t.Fatal("expected prior dirty state preserved after corrupt load")
	}
	if got := ed.Particles3D().Rate; got != 77 {
		t.Fatalf("prior edited rate lost after corrupt load: got %v, want 77", got)
	}
}

func TestParticles3DSeekBoundsAndRepeatingBurstSafety(t *testing.T) {
	ed := newTestEditor(t)
	if err := ed.NewParticles3D(); err != nil {
		t.Fatal(err)
	}
	ed.PauseParticles3D()
	if err := ed.SetParticles3DRate(0); err != nil {
		t.Fatal(err)
	}
	// Repeating burst with tiny 1ns interval and infinite cycles (-1).
	if err := ed.AddParticles3DBurst(particles.Burst{
		Time:     0,
		Count:    4,
		Cycles:   -1,
		Interval: time.Nanosecond,
	}); err != nil {
		t.Fatal(err)
	}
	// Burst positioned near int64 overflow boundary.
	if err := ed.AddParticles3DBurst(particles.Burst{
		Time:     time.Duration(math.MaxInt64 - 50),
		Count:    4,
		Cycles:   -1,
		Interval: 100 * time.Millisecond,
	}); err != nil {
		t.Fatal(err)
	}

	// Negative seek clamps to 0.
	ed.SeekParticles3D(-5 * time.Second)
	if ed.Particles3DElapsed() != 0 {
		t.Fatalf("negative seek elapsed = %v, want 0", ed.Particles3DElapsed())
	}
	if ed.Particles3DPreview().Count() == 0 {
		t.Fatal("expected t=0 burst to fire on SeekParticles3D(0)")
	}

	// Seek beyond duration clamps to duration and completes quickly without overflow/hang.
	ed.SeekParticles3D(10 * time.Hour)
	if ed.Particles3DElapsed() != ed.Particles3DDuration() {
		t.Fatalf("over-duration seek elapsed = %v, want %v", ed.Particles3DElapsed(), ed.Particles3DDuration())
	}

	// Huge dt spike must clamp cleanly without int64 overflow.
	ed.SetParticles3DLoop(false)
	ed.SeekParticles3D(0)
	ed.StepParticles3D(1000 * time.Hour)
	if ed.Particles3DElapsed() > 300*time.Millisecond {
		t.Fatalf("huge dt step was not clamped: elapsed = %v", ed.Particles3DElapsed())
	}
}

func TestParticles3DBoxConeHandleDragsAndOrbitedCamera(t *testing.T) {
	ed := newTestEditor(t)
	if err := ed.NewParticles3D(); err != nil {
		t.Fatal(err)
	}
	ed.PauseParticles3D()

	// Track editor notifications to verify cancel & zero-delta end notify.
	notifies := 0
	unsub := ed.Subscribe(func() { notifies++ })
	defer unsub()

	// Cone with ConeLength == 0 must drag from visual fallback 1.5, not collapse to 0.
	if err := ed.SetParticles3DShape(particles.Cone(0.5, 0.4)); err != nil {
		t.Fatal(err)
	}
	if ed.Particles3D().Shape.ConeLength() != 0 {
		t.Fatalf("expected initial ConeLength == 0, got %v", ed.Particles3D().Shape.ConeLength())
	}
	if err := ed.BeginParticles3DShapeHandleDrag(editor.Particles3DHandleConeLength, 100, 100, 50); err != nil {
		t.Fatal(err)
	}
	// Drag down by 0.2 world units (screen +Y is downward -> delta = -0.2 from 1.5 => 1.3).
	if err := ed.UpdateParticles3DShapeHandleDrag(100, 110); err != nil {
		t.Fatal(err)
	}
	if got := ed.Particles3D().Shape.ConeLength(); !(math.Abs(float64(got-1.3)) <= 0.05) {
		t.Fatalf("ConeLength after downward drag from default 0 = %v, want ~1.3", got)
	}
	beforeNotifies := notifies
	if !ed.CancelParticles3DShapeHandleDrag() {
		t.Fatal("expected CancelParticles3DShapeHandleDrag to return true")
	}
	if notifies <= beforeNotifies {
		t.Fatal("expected CancelParticles3DShapeHandleDrag to call notify()")
	}
	if ed.Particles3D().Shape.ConeLength() != 0 {
		t.Fatalf("expected ConeLength restored to 0 on cancel, got %v", ed.Particles3D().Shape.ConeLength())
	}

	// Zero-delta drag end (changed then returned to start) must also notify without pushing undo.
	histBefore := ed.History.Len()
	if err := ed.BeginParticles3DShapeHandleDrag(editor.Particles3DHandleRadius, 100, 100, 50); err != nil {
		t.Fatal(err)
	}
	_ = ed.UpdateParticles3DShapeHandleDrag(125, 100)
	_ = ed.UpdateParticles3DShapeHandleDrag(100, 100)
	beforeNotifies = notifies
	if err := ed.EndParticles3DShapeHandleDrag(); err != nil {
		t.Fatal(err)
	}
	if notifies <= beforeNotifies {
		t.Fatal("expected zero-delta EndParticles3DShapeHandleDrag to call notify()")
	}
	if ed.History.Len() != histBefore {
		t.Fatalf("zero-delta drag should not push undo entry: got %d, want %d", ed.History.Len(), histBefore)
	}

	// Box X/Y/Z handle drags commit as single undo steps.
	if err := ed.SetParticles3DShape(particles.Box(1.0, 2.0, 3.0)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		handle   editor.Particles3DHandleKind
		dx, dy   float32
		checkDim func(particles.Shape3D) float32
		orig     float32
		want     float32
	}{
		{editor.Particles3DHandleBoxX, 25, 0, func(s particles.Shape3D) float32 { return s.Width() }, 1.0, 2.0},
		{editor.Particles3DHandleBoxY, 0, -25, func(s particles.Shape3D) float32 { return s.Height() }, 2.0, 3.0},
		{editor.Particles3DHandleBoxZ, 25, 0, func(s particles.Shape3D) float32 { return s.Depth() }, 3.0, 4.0},
	} {
		if err := ed.BeginParticles3DShapeHandleDrag(tc.handle, 100, 100, 50); err != nil {
			t.Fatalf("%s begin: %v", tc.handle, err)
		}
		// Two incremental updates must coalesce into a single undo entry.
		if err := ed.UpdateParticles3DShapeHandleDrag(100+tc.dx*0.5, 100+tc.dy*0.5); err != nil {
			t.Fatalf("%s update 1: %v", tc.handle, err)
		}
		if err := ed.UpdateParticles3DShapeHandleDrag(100+tc.dx, 100+tc.dy); err != nil {
			t.Fatalf("%s update 2: %v", tc.handle, err)
		}
		if err := ed.EndParticles3DShapeHandleDrag(); err != nil {
			t.Fatalf("%s end: %v", tc.handle, err)
		}
		if got := tc.checkDim(ed.Particles3D().Shape); !(math.Abs(float64(got-tc.want)) <= 0.05) {
			t.Fatalf("%s dimension = %v, want %v", tc.handle, got, tc.want)
		}
		if !ed.Undo() {
			t.Fatalf("%s Undo returned false", tc.handle)
		}
		if got := tc.checkDim(ed.Particles3D().Shape); !(math.Abs(float64(got-tc.orig)) <= 0.05) {
			t.Fatalf("%s single Undo restored %v, want %v", tc.handle, got, tc.orig)
		}
	}

	// Orbited camera 180 degrees: dragging sphere radius handle outward (left on screen) must increase radius.
	if err := ed.SetParticles3DShape(particles.Sphere(1.0)); err != nil {
		t.Fatal(err)
	}
	ed.ResetParticles3DCamera()
	ed.OrbitParticles3DCamera(float32(math.Pi)-0.65, -0.38) // Yaw = Pi, Pitch = 0: looking from -Z toward +Z, +X points LEFT!

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))
	app.Settle()
	app.FrameAt(time.Now())

	vp := app.Find("id:particles3d-viewport-canvas")
	if vp == nil {
		t.Fatal("particles3d-viewport-canvas not mounted")
	}
	b := vp.Bounds()
	// At Yaw=Pi, Pitch=0, Target=(0,0.8,0), Distance=7.5, FOV=50deg:
	// Handle at world (+1, 0, 0) projects left of center: sx < W/2, sy > H/2.
	w, h := float64(b.Size.Width), float64(b.Size.Height)
	focal := h * 0.5 / math.Tan(50*math.Pi/360)
	hx := w*0.5 - (1.0/7.5)*focal + 1
	hy := h*0.5 + (0.8/7.5)*focal + 1
	app.MouseDownAt("id:particles3d-viewport", core.Point{X: core.Points(hx), Y: core.Points(hy)}, core.MouseButtonLeft)
	app.HoverAt("id:particles3d-viewport", core.Point{X: core.Points(hx - 30), Y: core.Points(hy)})
	app.MouseUpAt("id:particles3d-viewport", core.Point{X: core.Points(hx - 30), Y: core.Points(hy)}, core.MouseButtonLeft)
	app.Settle()
	if got := ed.Particles3D().Shape.Radius(); !(got > 1.1) {
		t.Fatalf("orbited camera outward handle drag radius = %v, want > 1.1", got)
	}
}

func TestParticles3DUndoRedoCallerSlicePointerIsolation(t *testing.T) {
	ed := newTestEditor(t)
	if err := ed.NewParticles3D(); err != nil {
		t.Fatal(err)
	}
	ed.PauseParticles3D()

	sdf := &particles.SDFGrid3D{
		Min:       math3d.Vec3{X: -1, Y: -1, Z: -1},
		Max:       math3d.Vec3{X: 1, Y: 1, Z: 1},
		SizeX:     2,
		SizeY:     2,
		SizeZ:     2,
		Distances: []float32{1, 2, 3, 4, 5, 6, 7, 8},
	}
	hg := &particles.HeightGrid3D{
		Origin:      math3d.Vec3{X: -1, Y: -1, Z: -1},
		CellSize:    1,
		HeightScale: 1,
		Cols:        2,
		Rows:        2,
		Heights:     []float32{0.5, 0.5, 0.5, 0.5},
	}
	vf := &particles.VectorField3D{
		Min:     math3d.Vec3{X: -1, Y: -1, Z: -1},
		Max:     math3d.Vec3{X: 1, Y: 1, Z: 1},
		SizeX:   2,
		SizeY:   2,
		SizeZ:   2,
		Vectors: []math3d.Vec3{{X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1}, {X: 1}},
	}

	if err := ed.AddParticles3DCollider(particles.SDFGridCollider3D(sdf, 0.4, 0.1)); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddParticles3DCollider(particles.HeightFieldCollider3D(hg, 0.3, 0.1)); err != nil {
		t.Fatal(err)
	}
	if err := ed.AddParticles3DAttractor(particles.VectorFieldAttractor3D(math3d.Vec3{}, math3d.Vec3{X: 2, Y: 2, Z: 2}, vf, 3)); err != nil {
		t.Fatal(err)
	}

	// Mutate caller-owned slices after committing to editor history.
	sdf.Distances[0] = 999
	hg.Heights[0] = 999
	vf.Vectors[0].X = 999

	// Undo & Redo all three edits and verify history snapshots were completely isolated.
	ed.Undo()
	ed.Undo()
	ed.Undo()
	ed.Redo()
	ed.Redo()
	ed.Redo()

	cfg := ed.Particles3D()
	if len(cfg.Colliders) != 2 || cfg.Colliders[0].SDF == nil || cfg.Colliders[0].SDF.Distances[0] != 1 {
		t.Fatalf("SDF undo/redo snapshot mutated by caller: %+v", cfg.Colliders)
	}
	if cfg.Colliders[1].HeightGrid == nil || cfg.Colliders[1].HeightGrid.Heights[0] != 0.5 {
		t.Fatalf("HeightGrid undo/redo snapshot mutated by caller: %+v", cfg.Colliders[1].HeightGrid)
	}
	if len(cfg.Attractors) != 1 || cfg.Attractors[0].VectorField == nil || cfg.Attractors[0].VectorField.Vectors[0].X != 1 {
		t.Fatalf("VectorField undo/redo snapshot mutated by caller: %+v", cfg.Attractors)
	}
}

func TestParticles3DSeedReseedNestedGPUSubEmitterAndSaveRelPath(t *testing.T) {
	// Deterministic theme-independent defaults: Dark vs Light starter YAML must match byte-for-byte.
	edDark := newTestEditor(t)
	_ = edDark.SetAppearance(editor.AppearanceDark)
	if err := edDark.NewParticles3D(); err != nil {
		t.Fatal(err)
	}
	if err := edDark.SetParticles3DTrailEnabled(true); err != nil {
		t.Fatal(err)
	}
	darkYAML, err := edDark.SaveParticles3DYAML()
	if err != nil {
		t.Fatal(err)
	}

	edLight := newTestEditor(t)
	_ = edLight.SetAppearance(editor.AppearanceLight)
	if err := edLight.NewParticles3D(); err != nil {
		t.Fatal(err)
	}
	if err := edLight.SetParticles3DTrailEnabled(true); err != nil {
		t.Fatal(err)
	}
	lightYAML, err := edLight.SaveParticles3DYAML()
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(darkYAML, lightYAML) {
		t.Fatalf("authored 3D particle defaults differed between Dark and Light themes:\nDARK:\n%s\nLIGHT:\n%s", darkYAML, lightYAML)
	}

	// Changing Seed must immediately re-seed live preview PRNG.
	edDark.PauseParticles3D()
	edDark.SeekParticles3D(600 * time.Millisecond)
	pBefore := edDark.Particles3DPreview().ParticleWorldPos(0)
	if err := edDark.SetParticles3DSeed(999); err != nil {
		t.Fatal(err)
	}
	pAfterEdit := edDark.Particles3DPreview().ParticleWorldPos(0)
	if pAfterEdit == pBefore {
		t.Fatalf("changing Seed did not re-seed live preview: pos stayed %v", pAfterEdit)
	}
	edDark.SeekParticles3D(600 * time.Millisecond)
	if pReseek := edDark.Particles3DPreview().ParticleWorldPos(0); pReseek != pAfterEdit {
		t.Fatalf("live preview after Seed change %v does not match deterministic re-seek %v", pAfterEdit, pReseek)
	}

	// Nested GPU sub-emitter must be CPU-capped in preview while preserving GPU MaxParticles in saved YAML.
	if err := edDark.AddParticles3DSubEmitter(particles.SubEmitterRule3D{
		Mode:   particles.SubEmitterAtEnd,
		Amount: 4,
		Config: particles.Emitter3DConfig{
			Simulation:           particles.SimulationGPU,
			MaxParticles:         50000,
			FallbackMaxParticles: 128,
			LifetimeMin:          200 * time.Millisecond,
			LifetimeMax:          400 * time.Millisecond,
			SizeMin:              0.1,
			SizeMax:              0.2,
			Seed:                 3,
		},
	}); err != nil {
		t.Fatal(err)
	}
	if prevSubs := edDark.Particles3DPreview().Config().SubEmitters; len(prevSubs) != 1 || prevSubs[0].Config.MaxParticles != 128 {
		t.Fatalf("nested GPU sub-emitter preview MaxParticles not capped to FallbackMaxParticles=128: %+v", prevSubs)
	}
	saved, err := edDark.SaveParticles3DYAML()
	if err != nil {
		t.Fatal(err)
	}
	reloaded, err := particles.UnmarshalConfig3DYAML(saved)
	if err != nil || len(reloaded.SubEmitters) != 1 || reloaded.SubEmitters[0].Config.MaxParticles != 50000 {
		t.Fatalf("nested GPU sub-emitter MaxParticles lost on YAML save: err=%v cfg=%+v", err, reloaded.SubEmitters)
	}

	// SaveParticles3DFile outside project root must clear stale relPath.
	dir := writeEditorProject(t)
	edProj, err := editor.New(nil, testResolver())
	if err != nil {
		t.Fatal(err)
	}
	if err := edProj.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	if err := edProj.NewParticles3D(); err != nil {
		t.Fatal(err)
	}
	inProj := filepath.Join(dir, "vfx", "in.particles3d.yaml")
	if err := edProj.SaveParticles3DFile(inProj); err != nil {
		t.Fatal(err)
	}
	outProj := filepath.Join(t.TempDir(), "out.particles3d.yaml")
	if err := edProj.SaveParticles3DFile(outProj); err != nil {
		t.Fatal(err)
	}
	if edProj.Particles3DPath() != outProj {
		t.Fatalf("Particles3DPath = %q, want %q", edProj.Particles3DPath(), outProj)
	}
	if edProj.Particles3DDirty() {
		t.Fatal("expected clean state after SaveParticles3DFile outside project")
	}
}

func TestParticles3DUIInputDraftResyncThemeAndSingleUndoCurveInsert(t *testing.T) {
	ed := newTestEditor(t)
	if err := ed.NewParticles3D(); err != nil {
		t.Fatal(err)
	}
	ed.PauseParticles3D()

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, ed)
	}, nsgotest.Size(1440, 900), nsgotest.Environment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   true,
		Locale: "en-US",
	}))
	app.Settle()

	// Edit rate through specInputField, then Undo while still focused: draft must resync!
	rateNode := app.Find("id:particles3d-rate")
	if rateNode == nil || rateNode.Text != "32" {
		t.Fatalf("initial particles3d-rate = %v, want 32", rateNode)
	}
	app.Clear("id:particles3d-rate")
	app.Type("id:particles3d-rate", "88")
	app.Submit("id:particles3d-rate")
	app.Settle()
	if got := ed.Particles3D().Rate; got != 88 {
		t.Fatalf("rate after submit = %v, want 88", got)
	}
	// Type an uncommitted draft and then Undo: local draft must resync to 32!
	app.Clear("id:particles3d-rate")
	app.Type("id:particles3d-rate", "777")
	if !ed.Undo() {
		t.Fatal("expected Undo to succeed")
	}
	app.Settle()
	if got := app.Find("id:particles3d-rate").Text; got != "32" {
		t.Fatalf("particles3d-rate after Undo = %q, want 32", got)
	}

	// Switching open file must resync both inspector fields and quick seed field!
	otherYAML, err := particles.MarshalConfig3DYAML(particles.Emitter3DConfig{
		Shape:        particles.Cone(0.4, 0.35),
		Rate:         15,
		MaxParticles: 128,
		LifetimeMin:  500 * time.Millisecond,
		LifetimeMax:  1 * time.Second,
		SizeMin:      0.1,
		SizeMax:      0.2,
		Seed:         42,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.OpenParticles3DYAML(otherYAML); err != nil {
		t.Fatal(err)
	}
	ed.PauseParticles3D()
	app.Settle()
	if got := app.Find("id:particles3d-rate").Text; got != "15" {
		t.Fatalf("particles3d-rate after file switch = %q, want 15", got)
	}
	if got := app.Find("id:particles3d-seed-quick").Text; got != "42" {
		t.Fatalf("particles3d-seed-quick after file switch = %q, want 42", got)
	}

	// Switch to Curves tab: verify RotationMax tab exists, click-and-drag insert is ONE undo step, and Undo clamps selectedStop.
	app.Press("id:particles3d-tab-curves")
	app.Settle()
	if !app.Exists("id:particles3d-curve-tab-rotationMax") {
		t.Fatal("expected particles3d-curve-tab-rotationMax tab to exist")
	}
	app.Press("id:particles3d-curve-tab-rotationMax")
	app.Settle()
	if ed.Particles3DActiveCurve() != editor.Particles3DCurveRotationMax {
		t.Fatalf("active curve = %q, want rotationMax", ed.Particles3DActiveCurve())
	}

	histBefore := ed.History.Len()
	app.MouseDownAt("id:particles3d-curve-view", core.Point{X: 120, Y: 60}, core.MouseButtonLeft)
	app.HoverAt("id:particles3d-curve-view", core.Point{X: 160, Y: 45})
	app.MouseUpAt("id:particles3d-curve-view", core.Point{X: 160, Y: 45}, core.MouseButtonLeft)
	app.Settle()
	if ed.History.Len() != histBefore+1 {
		t.Fatalf("click-and-drag curve stop insert created %d undo entries, want 1", ed.History.Len()-histBefore)
	}
	if len(ed.Particles3D().RotationCurveMax) != 1 {
		t.Fatalf("expected 1 stop in RotationCurveMax after insert-drag, got %d", len(ed.Particles3D().RotationCurveMax))
	}
	if !ed.Undo() {
		t.Fatal("expected Undo of curve insert-drag")
	}
	if len(ed.Particles3D().RotationCurveMax) != 0 {
		t.Fatalf("expected 0 stops in RotationCurveMax after single Undo, got %d", len(ed.Particles3D().RotationCurveMax))
	}
	if ed.Particles3DSelectedStop() != -1 {
		t.Fatalf("expected selectedStop clamped to -1 after Undo removed stop, got %d", ed.Particles3DSelectedStop())
	}

	// Escape during click-and-drag stop insertion cancels insertion cleanly with zero undo entries.
	app.MouseDownAt("id:particles3d-curve-view", core.Point{X: 120, Y: 60}, core.MouseButtonLeft)
	app.HoverAt("id:particles3d-curve-view", core.Point{X: 150, Y: 50})
	app.Key("escape")
	app.MouseUpAt("id:particles3d-curve-view", core.Point{X: 150, Y: 50}, core.MouseButtonLeft)
	app.Settle()
	if len(ed.Particles3D().RotationCurveMax) != 0 {
		t.Fatalf("expected Escape to cancel curve stop insertion, got %d stops", len(ed.Particles3D().RotationCurveMax))
	}

	// Live Dark -> Light theme switch smoke test.
	app.SetEnvironment(core.Environment{
		OS:     core.OSMacOS,
		Idiom:  core.IdiomDesktop,
		Dark:   false,
		Locale: "en-US",
	})
	_ = ed.SetAppearance(editor.AppearanceLight)
	app.Settle()
	if !app.Exists("id:particles3d-panel") {
		t.Fatal("particles3d-panel disappeared after live Dark->Light theme switch")
	}
}
