package scenemodel

import (
	"encoding/json"
	"errors"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func newTestSoftwareRenderer(t *testing.T, built *Built) (*Renderer, *gpu.SoftwareRenderer) {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(64, 64, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		Label:       "test_particles3d",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: 1,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Renderer.Close: %v", err)
		}
	})
	r.SetViewport(64, 64)
	return r, sr
}

func TestParticles3DFrustumCullingAndOffscreenPause(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/plume.particles3d.yaml": {Data: []byte(`version: 1
rate: 200
maxParticles: 500
lifetimeMin: 2s
lifetimeMax: 2s
speedMin: 0.5
speedMax: 1.0
spread: 0.2
sizeMin: 0.5
sizeMax: 0.5
seed: 4579
`)},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:   "plume_sim",
					PosZ: 50,
					Particles3D: &sceneformat.Particles3DRef{
						File:      "fx/plume.particles3d.yaml",
						Autostart: true,
					},
				},
				{
					ID:   "plume_pause",
					PosZ: 50,
					Particles3D: &sceneformat.Particles3DRef{
						File:      "fx/plume.particles3d.yaml",
						Autostart: true,
						Offscreen: "pause",
					},
				},
			},
		}},
	}

	root := scene3d.NewNode("root")
	built, err := Build(doc, root, NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, _ := newTestSoftwareRenderer(t, built)

	// Step once so both plumes have live particles at Z=50.
	r.StepParticles(200 * time.Millisecond)
	simEm := built.Emitter3D("plume_sim")
	pauseEm := built.Emitter3D("plume_pause")
	if simEm.Emitter.TotalCount() == 0 || pauseEm.Emitter.TotalCount() == 0 {
		t.Fatalf("expected live particles after step, got sim=%d pause=%d", simEm.Emitter.TotalCount(), pauseEm.Emitter.TotalCount())
	}

	// Camera at origin looking down -Z: both plumes at +Z=50 are behind the camera.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 200)
	cam.LookAt(math3d.Vec3{Z: -10}, math3d.Vec3Up())

	stats, err := r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene behind: %v", err)
	}
	if stats.Particles != 0 || stats.TransparentDraws != 0 || len(r.particleDraws) != 0 {
		t.Fatalf("behind-camera plumes should be culled: stats=%+v draws=%d", stats, len(r.particleDraws))
	}

	// External SetParticles3D behind camera must also be culled.
	ext := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Z: 50},
		Rate:         0,
		MaxParticles: 16,
		LifetimeMin:  time.Second,
		SizeMin:      0.5,
		SizeMax:      0.5,
		Seed:         7,
	})
	ext.Emit(8, particles.EmitParams3D{})
	r.SetParticles3D(ext)
	stats, err = r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene behind with ext: %v", err)
	}
	if stats.Particles != 0 || len(r.particleDraws) != 0 {
		t.Fatalf("behind-camera external emitter should be culled: stats=%+v draws=%d", stats, len(r.particleDraws))
	}

	// While off-screen, stepping must keep plume_pause's particle count and RNG state unchanged,
	// while plume_sim continues simulating.
	pauseCountBefore := pauseEm.Emitter.TotalCount()
	pausePackedBefore := append([]byte(nil), pauseEm.Emitter.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})...)
	simCountBefore := simEm.Emitter.TotalCount()

	for range 5 {
		r.StepParticles(50 * time.Millisecond)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene offscreen step: %v", err)
		}
	}
	if pauseEm.Emitter.TotalCount() != pauseCountBefore {
		t.Fatalf("offscreen: pause count changed from %d to %d", pauseCountBefore, pauseEm.Emitter.TotalCount())
	}
	pausePackedAfter := pauseEm.Emitter.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	if string(pausePackedBefore) != string(pausePackedAfter) {
		t.Fatal("offscreen: pause emitter state mutated while offscreen")
	}
	if simEm.Emitter.TotalCount() <= simCountBefore {
		t.Fatalf("default offscreen: simulate emitter should keep emitting (before=%d after=%d)", simCountBefore, simEm.Emitter.TotalCount())
	}

	// Verify RNG state was untouched by comparing resumed simulation against a fresh clone stepped identically.
	refEm := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Z: 50},
		Rate:         200,
		MaxParticles: 500,
		LifetimeMin:  2 * time.Second,
		LifetimeMax:  2 * time.Second,
		SpeedMin:     0.5,
		SpeedMax:     1.0,
		Spread:       0.2,
		SizeMin:      0.5,
		SizeMax:      0.5,
		Seed:         4579,
	})
	refEm.Step(200 * time.Millisecond)

	// Turn camera toward +Z=50: plumes and external emitter draw in the same frame!
	cam.LookAt(math3d.Vec3{Z: 50}, math3d.Vec3Up())
	stats, err = r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene facing: %v", err)
	}
	if stats.Particles == 0 || len(r.particleDraws) != 3 {
		t.Fatalf("facing camera should draw all 3 emitters: stats=%+v draws=%d", stats, len(r.particleDraws))
	}

	// Step one more frame after coming back on screen: pauseEm must match refEm bit-for-bit!
	r.StepParticles(50 * time.Millisecond)
	refEm.Step(50 * time.Millisecond)
	gotResumed := pauseEm.Emitter.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	wantResumed := refEm.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	if string(gotResumed) != string(wantResumed) {
		t.Fatal("resumed offscreen: pause emitter diverged from reference RNG/particle state")
	}

	// Partial overlap with frustum must never be culled.
	cam.LookAt(math3d.Vec3{Z: -10}, math3d.Vec3Up())
	partial := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position: math3d.Vec3{X: 5, Y: 0, Z: -5},
		Bounds: &particles.Bounds3D{
			Center: math3d.Vec3Zero(),
			Size:   math3d.Vec3{X: 12, Y: 2, Z: 2},
		},
		MaxParticles: 8,
		LifetimeMin:  time.Second,
		SizeMin:      0.5,
		SizeMax:      0.5,
	})
	partial.Emit(2, particles.EmitParams3D{})
	r.SetParticles3D(partial)
	stats, err = r.PrepareScene(cam)
	if err != nil {
		t.Fatalf("PrepareScene partial: %v", err)
	}
	if stats.Particles != 2 || len(r.particleDraws) != 1 {
		t.Fatalf("partially overlapping emitter must not be culled: stats=%+v draws=%d", stats, len(r.particleDraws))
	}
}

func TestSpawnParticles3D3000CallsBoundedPool(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/spark.particles3d.yaml": {Data: []byte(`version: 1
rate: 0
maxParticles: 16
lifetimeMin: 100ms
lifetimeMax: 100ms
speedMin: 1
speedMax: 2
sizeMin: 0.2
sizeMax: 0.2
bursts:
  - time: 0s
    count: 4
seed: 11
`)},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}
	root := scene3d.NewNode("root")
	built, err := Build(doc, root, NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, _ := newTestSoftwareRenderer(t, built)
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	// 50 spawns/sec for 60 seconds = 3000 spawns; each lives 100ms (so peak concurrent <= ~7).
	const dt = 20 * time.Millisecond
	var handles []ParticleHandle
	peakLive := 0
	for i := range 3000 {
		h, err := r.SpawnParticles3D("fx/spark.particles3d.yaml", math3d.Transform{
			Pos:   math3d.Vec3{X: float32(i%5) - 2, Y: 0, Z: 0},
			Rot:   math3d.QuatIdentity(),
			Scale: math3d.Vec3One(),
		})
		if err != nil {
			t.Fatalf("spawn %d: %v", i, err)
		}
		if !h.Alive() {
			t.Fatalf("spawn %d handle not alive immediately after spawn", i)
		}
		handles = append(handles, h)
		r.StepParticles(dt)
		if len(r.spawnedLive) > peakLive {
			peakLive = len(r.spawnedLive)
		}
		if i%60 == 0 {
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene at %d: %v", i, err)
			}
		}
	}

	// Step past the last particle's lifetime so every spawn recycles.
	for range 10 {
		r.StepParticles(dt)
	}
	if len(r.spawnedLive) != 0 {
		t.Fatalf("expected 0 live spawned emitters after drain, got %d", len(r.spawnedLive))
	}
	for i, h := range handles {
		if h.Alive() {
			t.Fatalf("handle %d still alive after drain", i)
		}
	}
	def := r.spawnedDefs["fx/spark.particles3d.yaml"]
	if def == nil {
		t.Fatal("spawned def missing")
	}
	totalAllocated := len(def.pool) + len(r.spawnedLive)
	if totalAllocated > peakLive+2 {
		t.Fatalf("allocated emitters %d exceeded peak concurrent %d + 2", totalAllocated, peakLive)
	}
	if totalAllocated > 32 {
		t.Fatalf("allocated emitters %d not bounded (peak=%d)", totalAllocated, peakLive)
	}
	gpuCount := 0
	for _, sp := range def.pool {
		if sp.gpu != nil {
			gpuCount++
		}
	}
	if gpuCount > peakLive+2 {
		t.Fatalf("allocated GPU buffers %d exceeded peak concurrent %d + 2", gpuCount, peakLive)
	}

	// Test SpawnParticles3DAttached, Stop, and StopAndClear.
	node := scene3d.NewNode("weapon")
	node.SetPosition(math3d.Vec3{X: 3, Y: 4, Z: 5})
	root.AddChild(node)
	hAtt, err := r.SpawnParticles3DAttached("fx/spark.particles3d.yaml", node, math3d.Transform{
		Pos:   math3d.Vec3{X: 0, Y: 1, Z: 0},
		Rot:   math3d.QuatIdentity(),
		Scale: math3d.Vec3One(),
	}, DefaultFollowRule())
	if err != nil {
		t.Fatalf("SpawnParticles3DAttached: %v", err)
	}
	if !hAtt.Alive() {
		t.Fatal("attached handle should be alive")
	}
	sp := hAtt.resolve()
	if !(sp.emitter.Position.Sub(math3d.Vec3{X: 3, Y: 5, Z: 5}).Len() <= 1e-4) {
		t.Fatalf("attached spawn pos = %v, want (3,5,5)", sp.emitter.Position)
	}
	node.SetPosition(math3d.Vec3{X: 10, Y: 4, Z: 5})
	r.StepParticles(dt)
	if !(sp.emitter.Position.Sub(math3d.Vec3{X: 10, Y: 5, Z: 5}).Len() <= 1e-4) {
		t.Fatalf("attached spawn pos after move = %v, want (10,5,5)", sp.emitter.Position)
	}
	hAtt.StopAndClear()
	if hAtt.Alive() {
		t.Fatal("handle should not be alive after StopAndClear")
	}
}

func TestSpawnParticles3DGPUDefinitionRunsFallbackCap(t *testing.T) {
	const ref = "fx/gpu_spark.particles3d.yaml"
	fsys := fstest.MapFS{
		ref: {Data: []byte(`version: 1
simulation: gpu
fallbackMaxParticles: 8
rate: 0
maxParticles: 64
lifetimeMin: 100ms
lifetimeMax: 100ms
speedMin: 1
speedMax: 2
sizeMin: 0.2
sizeMax: 0.2
bursts:
  - time: 0s
    count: 32
seed: 5
`)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}
	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, _ := newTestSoftwareRenderer(t, built)
	const dt = 20 * time.Millisecond

	spawn := func(label string) *spawnedParticle {
		t.Helper()
		h, err := r.SpawnParticles3D(ref, math3d.TransformIdentity())
		if err != nil {
			t.Fatalf("%s SpawnParticles3D: %v", label, err)
		}
		sp := h.resolve()
		if sp == nil {
			t.Fatalf("%s handle does not resolve", label)
		}
		if sp.emitter.MaxParticles != 8 {
			t.Fatalf("%s emitter MaxParticles = %d, want fallbackMaxParticles 8", label, sp.emitter.MaxParticles)
		}
		r.StepParticles(dt)
		if n := sp.emitter.Count(); n == 0 || n > 8 {
			t.Fatalf("%s alive particles = %d, want 1..8", label, n)
		}
		return sp
	}

	first := spawn("fresh")
	for range 10 {
		r.StepParticles(dt)
	}
	if len(r.spawnedLive) != 0 {
		t.Fatalf("live spawns after drain = %d, want 0", len(r.spawnedLive))
	}
	if n := len(r.spawnedDefs[ref].pool); n != 1 {
		t.Fatalf("pooled spawns after drain = %d, want 1", n)
	}
	if again := spawn("pooled"); again != first {
		t.Fatal("second spawn did not reuse the pooled emitter")
	}
}

func testHeroHandGLTF(t *testing.T) []byte {
	t.Helper()
	doc := map[string]any{
		"asset": map[string]any{"version": "2.0"},
		"scene": 0,
		"scenes": []map[string]any{
			{"nodes": []int{0}},
		},
		"nodes": []map[string]any{
			{
				"name":     "Root",
				"children": []int{1, 2},
			},
			{
				"name":        "RightHand",
				"translation": []float64{1, 2, 0},
			},
			{
				"name":        "Socket_HandR",
				"translation": []float64{0.5, 2.5, 0},
			},
		},
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatalf("marshal gltf: %v", err)
	}
	return raw
}

func TestParticles3DBoneSocketAttachmentAndFollowRules(t *testing.T) {
	fsys := fstest.MapFS{
		"chars/hero.gltf": {Data: testHeroHandGLTF(t)},
		"fx/hand.particles3d.yaml": {Data: []byte(`version: 1
direction: {x: 0, y: 1, z: 0}
shape:
  kind: sphere
  radius: 1
  emitFrom: shell
rate: 0
maxParticles: 64
lifetimeMin: 1s
lifetimeMax: 1s
speedMin: 5
speedMax: 5
spread: 0
sizeMin: 0.5
sizeMax: 0.5
seed: 77
`)},
	}

	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:    "hero",
					Model: "chars/hero.gltf",
				},
				{
					ID: "fx_hand",
					Particles3D: &sceneformat.Particles3DRef{
						File:   "fx/hand.particles3d.yaml",
						Attach: "hero/RightHand",
					},
				},
				{
					ID: "fx_norot",
					Particles3D: &sceneformat.Particles3DRef{
						File:   "fx/hand.particles3d.yaml",
						Attach: "hero/RightHand",
						Follow: &sceneformat.ParticlesFollowDoc{
							Rotation: sceneformat.Bool(false),
						},
					},
				},
				{
					ID: "fx_scaled",
					Particles3D: &sceneformat.Particles3DRef{
						File:   "fx/hand.particles3d.yaml",
						Attach: "hero/RightHand",
						Follow: &sceneformat.ParticlesFollowDoc{
							Scale: sceneformat.Bool(true),
						},
					},
				},
				{
					ID: "fx_socket",
					Particles3D: &sceneformat.Particles3DRef{
						File:   "fx/hand.particles3d.yaml",
						Attach: "hero/HandR",
					},
				},
			},
		}},
	}

	root := scene3d.NewNode("root")
	built, err := Build(doc, root, NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Animate RightHand bone: move to (4, 5, 6), rotate 90deg around Z, scale by 2.
	handNode := built.Node("hero/RightHand")
	if handNode == nil {
		t.Fatal("hero/RightHand node missing")
	}
	rot90Z := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, float32(math.Pi/2))
	handNode.SetPosition(math3d.Vec3{X: 4, Y: 5, Z: 6})
	handNode.SetRotation(rot90Z)
	handNode.SetScale(math3d.Vec3{X: 2, Y: 2, Z: 2})

	fxHand := built.Emitter3D("fx_hand")
	fxNoRot := built.Emitter3D("fx_norot")
	fxScaled := built.Emitter3D("fx_scaled")
	fxSocket := built.Emitter3D("fx_socket")

	built.StepParticles(10 * time.Millisecond)

	// 1) Default attach follows hand bone world position and rotation, ignores scale.
	if !(fxHand.Emitter.Position.Sub(math3d.Vec3{X: 4, Y: 5, Z: 6}).Len() <= 1e-4) {
		t.Fatalf("fx_hand pos = %v, want (4,5,6)", fxHand.Emitter.Position)
	}
	// +Y rotated 90deg around +Z is (-1, 0, 0).
	dirHand := fxHand.Emitter.Rotation.RotateVec3(math3d.Vec3{Y: 1})
	if !(dirHand.Sub(math3d.Vec3{X: -1, Y: 0, Z: 0}).Len() <= 1e-4) {
		t.Fatalf("fx_hand emission dir = %v, want (-1,0,0)", dirHand)
	}

	// 2) follow: {rotation: false} keeps emission world-aligned (+Y) while bone rotates.
	if !(fxNoRot.Emitter.Position.Sub(math3d.Vec3{X: 4, Y: 5, Z: 6}).Len() <= 1e-4) {
		t.Fatalf("fx_norot pos = %v, want (4,5,6)", fxNoRot.Emitter.Position)
	}
	dirNoRot := fxNoRot.Emitter.Rotation.RotateVec3(math3d.Vec3{Y: 1})
	if !(dirNoRot.Sub(math3d.Vec3{X: 0, Y: 1, Z: 0}).Len() <= 1e-4) {
		t.Fatalf("fx_norot emission dir = %v, want (0,1,0)", dirNoRot)
	}

	// 3) follow: {scale: true} on a node scaled by 2 doubles shape radius and particle size.
	fxHand.Emitter.Emit(16, particles.EmitParams3D{})
	fxScaled.Emitter.Emit(16, particles.EmitParams3D{})
	rawBase := fxHand.Emitter.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	rawScaled := fxScaled.Emitter.AppendInstances(nil, math3d.Vec3{X: 1}, math3d.Vec3{Y: 1})
	// Check first particle center distance from emitter position and quad width (right.Len).
	readVec3 := func(b []byte, off int) math3d.Vec3 {
		u := func(i int) float32 {
			return math.Float32frombits(uint32(b[i]) | uint32(b[i+1])<<8 | uint32(b[i+2])<<16 | uint32(b[i+3])<<24)
		}
		return math3d.Vec3{X: u(off), Y: u(off + 4), Z: u(off + 8)}
	}
	pBase := readVec3(rawBase, 0).Sub(fxHand.Emitter.Position).Len()
	pScaled := readVec3(rawScaled, 0).Sub(fxScaled.Emitter.Position).Len()
	if !(math.Abs(float64(pScaled-2*pBase)) <= 1e-3) {
		t.Fatalf("follow.scale radius = %v, want 2x %v (%v)", pScaled, pBase, 2*pBase)
	}
	sBase := readVec3(rawBase, 12).Len()
	sScaled := readVec3(rawScaled, 12).Len()
	if !(math.Abs(float64(sScaled-2*sBase)) <= 1e-3) {
		t.Fatalf("follow.scale particle size = %v, want 2x %v (%v)", sScaled, sBase, 2*sBase)
	}

	// 4) glTF socket attachment follows Socket_HandR (normalized name "HandR").
	if !(fxSocket.Emitter.Position.Sub(math3d.Vec3{X: 0.5, Y: 2.5, Z: 0}).Len() <= 1e-4) {
		t.Fatalf("fx_socket pos = %v, want (0.5,2.5,0)", fxSocket.Emitter.Position)
	}

	// 5) Unknown glTF node / socket fails Build with *sceneformat.FieldError pointing at particles3d.attach.
	badDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Model: "chars/hero.gltf"},
				{
					ID: "bad_fx",
					Particles3D: &sceneformat.Particles3DRef{
						File:   "fx/hand.particles3d.yaml",
						Attach: "hero/NoSuchBone",
					},
				},
			},
		}},
	}
	_, err = Build(badDoc, scene3d.NewNode("root2"), NewAssets(fsys))
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !strings.HasSuffix(strings.Join(fe.Path, "."), "particles3d.attach") {
		t.Fatalf("unknown bone err = %v (fe=%v), want FieldError ending in particles3d.attach", err, fe)
	}
}

func TestParticles3DMultiEyeOffscreenPause(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/plume.particles3d.yaml": {Data: []byte(`version: 1
rate: 100
maxParticles: 128
lifetimeMin: 2s
lifetimeMax: 2s
sizeMin: 0.5
sizeMax: 0.5
seed: 99
`)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:   "plume",
				PosZ: 50,
				Particles3D: &sceneformat.Particles3DRef{
					File:      "fx/plume.particles3d.yaml",
					Autostart: true,
					Offscreen: "pause",
				},
			}},
		}},
	}
	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, _ := newTestSoftwareRenderer(t, built)
	r.StepParticles(100 * time.Millisecond)

	eyeVisible := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 200)
	eyeVisible.LookAt(math3d.Vec3{Z: 50}, math3d.Vec3Up())
	eyeAway := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 200)
	eyeAway.LookAt(math3d.Vec3{Z: -50}, math3d.Vec3Up())

	if err := r.PrepareSceneFrame(eyeVisible, eyeAway); err != nil {
		t.Fatalf("PrepareSceneFrame: %v", err)
	}
	if _, err := r.PrepareEye(eyeVisible); err != nil {
		t.Fatalf("PrepareEye(visible): %v", err)
	}
	if _, err := r.PrepareEye(eyeAway); err != nil {
		t.Fatalf("PrepareEye(away): %v", err)
	}
	em := built.Emitter3D("plume")
	if em.OffscreenCulled() {
		t.Fatal("emitter visible in eye 1 must not be marked offscreen after eye 2")
	}
	before := em.Emitter.TotalCount()
	r.StepParticles(100 * time.Millisecond)
	if em.Emitter.TotalCount() <= before {
		t.Fatalf("emitter visible in eye 1 should keep simulating (before=%d after=%d)", before, em.Emitter.TotalCount())
	}
}

func TestParticles3DExternalNoWriteGPUFrustumCull(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world"}},
	}
	built, err := Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, _ := newTestSoftwareRenderer(t, built)

	ext := particles.NewEmitter3D(particles.Emitter3DConfig{
		Position:     math3d.Vec3{Z: 50},
		MaxParticles: 16,
		LifetimeMin:  time.Second,
		SizeMin:      0.5,
		SizeMax:      0.5,
		Seed:         13,
	})
	ext.Emit(5, particles.EmitParams3D{})
	r.SetParticles3D(ext)

	// Prepare without writeGPU before any writeGPU Prepare (r.hasParticleFrustum == false): must still cull.
	camAway := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 200)
	camAway.LookAt(math3d.Vec3{Z: -50}, math3d.Vec3Up())
	r.plan.Stats = render3d.RenderStats{}
	if err := r.prepareParticles(camAway, scene3d.LayerAll, false); err != nil {
		t.Fatalf("prepareParticles(writeGPU=false): %v", err)
	}
	if r.plan.Stats.Particles != 0 {
		t.Fatalf("writeGPU=false should frustum-cull behind-camera external emitter, got stats.Particles=%d", r.plan.Stats.Particles)
	}

	// Now prime r.particleFrustum facing +Z, then call writeGPU=false with camAway: must use camAway, not stale frustum.
	camFacing := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 200)
	camFacing.LookAt(math3d.Vec3{Z: 50}, math3d.Vec3Up())
	if _, err := r.PrepareScene(camFacing); err != nil {
		t.Fatalf("PrepareScene(facing): %v", err)
	}
	r.plan.Stats = render3d.RenderStats{}
	if err := r.prepareParticles(camAway, scene3d.LayerAll, false); err != nil {
		t.Fatalf("prepareParticles(writeGPU=false after facing): %v", err)
	}
	if r.plan.Stats.Particles != 0 {
		t.Fatalf("writeGPU=false used stale frustum: got stats.Particles=%d, want 0", r.plan.Stats.Particles)
	}
}

func TestParticles3DCullMarginClampingAndNonBaseHandleFinish(t *testing.T) {
	fsys := fstest.MapFS{
		"fx/short.particles3d.yaml": {Data: []byte(`version: 1
rate: 0
maxParticles: 8
lifetimeMin: 50ms
lifetimeMax: 50ms
sizeMin: 0.5
sizeMax: 0.5
bursts:
  - time: 0s
    count: 2
seed: 3
`)},
	}

	// 1) Negative / NaN / Inf CullMargin must clamp to 0 without producing NaN/empty AABB on empty-bounds fallback.
	em := &Emitter3D{
		Emitter: particles.NewEmitter3D(particles.Emitter3DConfig{Position: math3d.Vec3{Z: -5}}),
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3Zero(), math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{Z: -10}, math3d.Vec3Up())
	frustum := cam.Frustum()
	for _, bad := range []float32{-10, float32(math.NaN()), float32(math.Inf(1))} {
		em.CullMargin = bad
		if !em.testVisibility(frustum) {
			t.Fatalf("CullMargin=%v caused visible point at Z=-5 to fail testVisibility", bad)
		}
	}

	// 2) Non-base handle added via Renderer.Add must run finish handling (Finished, OnFinishedFunc, OnFinished: hide).
	baseDoc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world"}}}
	baseBuilt, err := Build(baseDoc, scene3d.NewNode("base"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	r, _ := newTestSoftwareRenderer(t, baseBuilt)

	extraDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID: "extra_fx",
				Particles3D: &sceneformat.Particles3DRef{
					File:       "fx/short.particles3d.yaml",
					Autostart:  true,
					OnFinished: "hide",
				},
			}},
		}},
	}
	extraBuilt, err := Build(extraDoc, scene3d.NewNode("extra"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build extra: %v", err)
	}
	if _, err := r.Add(extraBuilt); err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	extraEm := extraBuilt.Emitter3D("extra_fx")
	called := false
	extraEm.OnFinishedFunc = func() { called = true }

	r.StepParticles(10 * time.Millisecond)
	_ = extraBuilt.StopEmitter("extra_fx")
	for range 5 {
		r.StepParticles(30 * time.Millisecond)
	}
	if !extraEm.Finished || !called || extraEm.Node.Visible {
		t.Fatalf("non-base handle finish not run: finished=%v called=%v visible=%v", extraEm.Finished, called, extraEm.Node.Visible)
	}
}
