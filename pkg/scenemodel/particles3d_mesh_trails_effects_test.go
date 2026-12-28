package scenemodel

import (
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"image"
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
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// unitCubeGLTF encodes an in-memory .gltf unit cube centered at origin with outward normals on all 6 faces (12 triangles, 24 vertices).
func unitCubeGLTF(t *testing.T) []byte {
	t.Helper()
	type face struct {
		n     [3]float32
		verts [4][3]float32
	}
	faces := []face{
		// +Y top
		{n: [3]float32{0, 1, 0}, verts: [4][3]float32{{-0.5, 0.5, 0.5}, {0.5, 0.5, 0.5}, {0.5, 0.5, -0.5}, {-0.5, 0.5, -0.5}}},
		// -Y bottom
		{n: [3]float32{0, -1, 0}, verts: [4][3]float32{{-0.5, -0.5, -0.5}, {0.5, -0.5, -0.5}, {0.5, -0.5, 0.5}, {-0.5, -0.5, 0.5}}},
		// +Z front
		{n: [3]float32{0, 0, 1}, verts: [4][3]float32{{-0.5, -0.5, 0.5}, {0.5, -0.5, 0.5}, {0.5, 0.5, 0.5}, {-0.5, 0.5, 0.5}}},
		// -Z back
		{n: [3]float32{0, 0, -1}, verts: [4][3]float32{{0.5, -0.5, -0.5}, {-0.5, -0.5, -0.5}, {-0.5, 0.5, -0.5}, {0.5, 0.5, -0.5}}},
		// +X right
		{n: [3]float32{1, 0, 0}, verts: [4][3]float32{{0.5, -0.5, 0.5}, {0.5, -0.5, -0.5}, {0.5, 0.5, -0.5}, {0.5, 0.5, 0.5}}},
		// -X left
		{n: [3]float32{-1, 0, 0}, verts: [4][3]float32{{-0.5, -0.5, -0.5}, {-0.5, -0.5, 0.5}, {-0.5, 0.5, 0.5}, {-0.5, 0.5, -0.5}}},
	}
	var posBuf, nrmBuf, idxBuf []byte
	for fi, f := range faces {
		base := uint16(fi * 4)
		for _, v := range f.verts {
			for _, c := range v {
				posBuf = binary.LittleEndian.AppendUint32(posBuf, math.Float32bits(c))
			}
			for _, c := range f.n {
				nrmBuf = binary.LittleEndian.AppendUint32(nrmBuf, math.Float32bits(c))
			}
		}
		for _, idx := range []uint16{base, base + 1, base + 2, base, base + 2, base + 3} {
			idxBuf = binary.LittleEndian.AppendUint16(idxBuf, idx)
		}
	}
	all := make([]byte, 0, len(posBuf)+len(nrmBuf)+len(idxBuf))
	all = append(all, posBuf...)
	all = append(all, nrmBuf...)
	all = append(all, idxBuf...)

	doc := map[string]any{
		"asset":  map[string]any{"version": "2.0"},
		"scene":  0,
		"scenes": []any{map[string]any{"nodes": []int{0}}},
		"nodes":  []any{map[string]any{"mesh": 0}},
		"meshes": []any{map[string]any{"primitives": []any{map[string]any{
			"attributes": map[string]int{"POSITION": 0, "NORMAL": 1},
			"indices":    2,
		}}}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": 24, "type": "VEC3", "min": []float32{-0.5, -0.5, -0.5}, "max": []float32{0.5, 0.5, 0.5}},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": 24, "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5123, "count": 36, "type": "SCALAR"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": 0, "byteLength": len(posBuf)},
			map[string]any{"buffer": 0, "byteOffset": len(posBuf), "byteLength": len(nrmBuf)},
			map[string]any{"buffer": 0, "byteOffset": len(posBuf) + len(nrmBuf), "byteLength": len(idxBuf)},
		},
		"buffers": []any{map[string]any{"byteLength": len(all), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(all)}},
	}
	data, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func renderFrameWithLights(t *testing.T, built *Built, cam *scene3d.Camera, lights render3d.LightRig, w, h int) (*image.RGBA, render3d.RenderStats) {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := NewRenderer(nil, dev, built, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(float32(w), float32(h))
	stats, err := r.Prepare(cam, lights)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "particles3d_test",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out, stats
}

func countLitPixels(img *image.RGBA, w, h int) int {
	lit := 0
	for y := range h {
		for x := range w {
			c := img.RGBAAt(x, y)
			if c.R > 8 || c.G > 8 || c.B > 8 {
				lit++
			}
		}
	}
	return lit
}

// TestRendererParticles3DMeshPassAndMissingPath checks that a kind: mesh draw pass renders instanced meshes,
// reports mesh instances & triangles in RenderStats, and fails Build naming a missing meshPath.
func TestRendererParticles3DMeshPassAndMissingPath(t *testing.T) {
	cube := unitCubeGLTF(t)
	fsys := fstest.MapFS{
		"models/cube.gltf": {Data: cube},
		"fx/rocks.particles3d.yaml": {Data: []byte(`version: 1
seed: 7
rate: 0
bursts:
  - time: 0s
    count: 3
maxParticles: 16
lifetimeMin: 5s
lifetimeMax: 5s
speedMin: 0
speedMax: 0
sizeMin: 1
sizeMax: 1
color: "#ffffff"
drawPasses:
  - kind: mesh
    meshPath: models/cube.gltf
`)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "rocks",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/rocks.particles3d.yaml", Autostart: true},
		}}}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.StepParticles(50 * time.Millisecond)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 0.8},
	}
	sr, stats := renderFrameWithLights(t, built, cam, lights, 64, 64)
	if stats.Particles != 3 {
		t.Fatalf("stats.Particles = %d, want 3", stats.Particles)
	}
	// Unit cube has 12 triangles * 3 instances = 36 triangles (no quad billboard pass!).
	if stats.Triangles != 36 {
		t.Fatalf("stats.Triangles = %d, want 36 (12 tris * 3 mesh instances)", stats.Triangles)
	}
	if lit := countLitPixels(sr, 64, 64); lit < 20 {
		t.Fatalf("mesh particle rendered only %d lit pixels, want >= 20", lit)
	}

	// Missing meshPath must fail Build naming the missing path.
	missingFS := fstest.MapFS{
		"fx/rocks.particles3d.yaml": fsys["fx/rocks.particles3d.yaml"],
	}
	_, err = Build(doc, scene3d.NewScene().Root(), NewAssets(missingFS))
	if err == nil || !strings.Contains(err.Error(), "models/cube.gltf") {
		t.Fatalf("Build with missing meshPath error = %v, want error naming models/cube.gltf", err)
	}
}

// TestRendererParticles3DMeshLitByLightRigFromBelow checks that mesh particles are lit by the scene's LightRig
// (dark on top, lit underneath when a single directional light shines from below), proving the fixed ldir is gone.
func TestRendererParticles3DMeshLitByLightRigFromBelow(t *testing.T) {
	cube := unitCubeGLTF(t)
	fsys := fstest.MapFS{
		"models/cube.gltf": {Data: cube},
		"fx/block.particles3d.yaml": {Data: []byte(`version: 1
seed: 1
rate: 0
bursts:
  - time: 0s
    count: 1
maxParticles: 4
lifetimeMin: 5s
lifetimeMax: 5s
speedMin: 0
speedMax: 0
sizeMin: 2
sizeMax: 2
sizeScaleMin: {x: 3, y: 0.5, z: 1}
sizeScaleMax: {x: 3, y: 0.5, z: 1}
color: "#ffffff"
drawPasses:
  - kind: mesh
    meshPath: models/cube.gltf
`)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID:          "block",
			Particles3D: &sceneformat.Particles3DRef{File: "fx/block.particles3d.yaml", Autostart: true},
		}}}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.StepParticles(50 * time.Millisecond)

	// Directional light traveling straight up (+Y) means light comes from below (to_light = -Y).
	lightsFromBelow := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{}, Intensity: 0},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 1, Z: 0},
			Color:     math3d.Vec3One(),
			Intensity: 1,
		}},
	}

	// View from directly above (+Y looking at origin): only the +Y top face is visible; must be dark.
	camTop := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4, Z: 0.001}, math3d.DegToRad(60), 1, 0.1, 100)
	camTop.LookAt(math3d.Vec3{}, math3d.Vec3{X: 0, Y: 0, Z: -1})
	srTop, _ := renderFrameWithLights(t, built, camTop, lightsFromBelow, 48, 48)
	topCenter := srTop.RGBAAt(24, 24)
	if topCenter.R > 5 || topCenter.G > 5 || topCenter.B > 5 {
		t.Fatalf("top face with light from below = %+v, want dark (fixed ldir still active?)", topCenter)
	}

	// View from directly below (-Y looking at origin): only the -Y bottom face is visible; must be bright.
	camBot := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: -4, Z: 0.001}, math3d.DegToRad(60), 1, 0.1, 100)
	camBot.LookAt(math3d.Vec3{}, math3d.Vec3{X: 0, Y: 0, Z: 1})
	srBot, _ := renderFrameWithLights(t, built, camBot, lightsFromBelow, 48, 48)
	botCenter := srBot.RGBAAt(24, 24)
	if botCenter.R < 200 || botCenter.G < 200 || botCenter.B < 200 {
		t.Fatalf("bottom face with light from below = %+v, want bright (>= 200)", botCenter)
	}
}

// TestRendererParticles3DTrailsRibbonAndTube checks that particles3d files with trail: {mode: ribbon} and
// trail: {mode: tube} render trails in scenemodel.Renderer and include trail vertices in RenderStats.
func TestRendererParticles3DTrailsRibbonAndTube(t *testing.T) {
	for _, mode := range []string{"ribbon", "tube"} {
		t.Run(mode, func(t *testing.T) {
			fsys := fstest.MapFS{
				"fx/trail.particles3d.yaml": {Data: []byte(`version: 1
seed: 3
rate: 0
bursts:
  - time: 0s
    count: 1
maxParticles: 4
lifetimeMin: 3s
lifetimeMax: 3s
direction: {x: 1, y: 0, z: 0}
speedMin: 4
speedMax: 4
spread: 0
color: "#00ff88"
drawPasses:
  - kind: trail
trail:
  mode: ` + mode + `
  lifetime: 1s
  minDistance: 0.05
  width: 0.35
  maxPoints: 32
  color: "#00ff88"
`)},
			}
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
					ID:          "tracer",
					X:           -1,
					Particles3D: &sceneformat.Particles3DRef{File: "fx/trail.particles3d.yaml", Autostart: true},
				}}}},
			}
			built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			for range 12 {
				built.StepParticles(50 * time.Millisecond)
			}
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.1, 100)
			cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
			sr, stats := renderFrameWithLights(t, built, cam, render3d.LightRig{}, 64, 64)
			if stats.Vertices == 0 || stats.Triangles == 0 {
				t.Fatalf("%s trail RenderStats = %+v, want non-zero vertices and triangles", mode, stats)
			}
			if lit := countLitPixels(sr, 64, 64); lit < 10 {
				t.Fatalf("%s trail rendered only %d lit pixels, want >= 10", mode, lit)
			}
		})
	}
}

// TestComposite3DEffectInScene checks Particles3DRef with effect & params: YAML validation, lossless round-trip,
// unknown param refusal, per-emitter delay, object transform following, StartEmitter/StopEmitter/SeekParticles, and rendering.
func TestComposite3DEffectInScene(t *testing.T) {
	// 1. Scene YAML validation & lossless round-trip.
	validYAML := `version: 4
layers:
  - name: world
    objects:
      - id: blast
        x: 2
        y: 1
        posZ: -1
        particles3d:
          effect: fx/explosion.effect.yaml
          params:
            tint: "#00ff00"
          autostart: true
`
	doc, err := sceneformat.Parse([]byte(validYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("sceneformat.Encode: %v", err)
	}
	doc2, err := sceneformat.Parse(encoded)
	if err != nil {
		t.Fatalf("sceneformat.Parse round-trip: %v", err)
	}
	p3 := doc2.Layers[0].Objects[0].Particles3D
	if p3 == nil || p3.Effect != "fx/explosion.effect.yaml" || p3.Params["tint"] != "#00ff00" || !p3.Autostart {
		t.Fatalf("round-trip Particles3DRef = %+v", p3)
	}

	// Validation refusals: both file & effect, neither, params with file.
	for _, bad := range []string{
		"version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        particles3d:\n          file: a.particles3d.yaml\n          effect: b.effect.yaml\n",
		"version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        particles3d:\n          autostart: true\n",
		"version: 4\nlayers:\n  - name: w\n    objects:\n      - id: a\n        particles3d:\n          file: a.particles3d.yaml\n          params:\n            x: 1\n",
	} {
		if _, err := sceneformat.Parse([]byte(bad)); err == nil {
			t.Fatalf("expected Parse error for invalid particles3d:\n%s", bad)
		}
	}

	// 2. Runtime Build, unknown param refusal, delay, transform following, and rendering.
	effYAML := `version: 1
emitters3d:
  - delay: 0s
    config:
      seed: 1
      rate: 0
      bursts:
        - time: 0s
          count: 2
      maxParticles: 8
      lifetimeMin: 2s
      lifetimeMax: 2s
      speedMin: 0
      speedMax: 0
      sizeMin: 0.6
      sizeMax: 0.6
      color: {param: tint}
  - delay: 200ms
    offsetX: 1
    config:
      seed: 2
      rate: 0
      bursts:
        - time: 0s
          count: 3
      maxParticles: 8
      lifetimeMin: 2s
      lifetimeMax: 2s
      speedMin: 0
      speedMax: 0
      sizeMin: 0.6
      sizeMax: 0.6
      color: "#ffffff"
params:
  tint:
    type: color
    color: "#ff0000"
`
	fsys := fstest.MapFS{"fx/explosion.effect.yaml": {Data: []byte(effYAML)}}

	// Unknown param must fail Build.
	badDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{
			ID: "blast",
			Particles3D: &sceneformat.Particles3DRef{
				Effect: "fx/explosion.effect.yaml",
				Params: map[string]any{"nonexistent": 1},
			},
		}}}},
	}
	if _, err := Build(badDoc, scene3d.NewScene().Root(), NewAssets(fsys)); err == nil {
		t.Fatal("expected Build to fail for unknown effect param")
	}

	built, err := Build(doc2, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ef := built.Effect3D("blast")
	if ef == nil || len(ef.Slots) != 2 {
		t.Fatalf("Effect3D(blast) = %+v, want 2 slots", ef)
	}

	// At t = 100ms: only slot 0 (delay 0s) has emitted; slot 1 (delay 200ms) has not.
	built.StepParticles(100 * time.Millisecond)
	if c0, c1 := ef.Slots[0].Emitter.Count(), ef.Slots[1].Emitter.Count(); c0 != 2 || c1 != 0 {
		t.Fatalf("at 100ms counts = (%d, %d), want (2, 0)", c0, c1)
	}
	// Verify object transform (2, 1, -1) was applied to slot 0.
	if pos := ef.Slots[0].Emitter.Position; pos != (math3d.Vec3{X: 2, Y: 1, Z: -1}) {
		t.Fatalf("slot 0 position = %+v, want {2, 1, -1}", pos)
	}
	// At t = 250ms: slot 1 has emitted at object pos + offsetX(1) = (3, 1, -1).
	built.StepParticles(150 * time.Millisecond)
	if c1 := ef.Slots[1].Emitter.Count(); c1 != 3 {
		t.Fatalf("at 250ms slot 1 count = %d, want 3", c1)
	}
	if pos := ef.Slots[1].Emitter.Position; pos != (math3d.Vec3{X: 3, Y: 1, Z: -1}) {
		t.Fatalf("slot 1 position = %+v, want {3, 1, -1}", pos)
	}

	// Render in scenemodel.Renderer and verify pixels & stats.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 2.5, Y: 1, Z: 4}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 2.5, Y: 1, Z: -1}, math3d.Vec3Up())
	sr, stats := renderFrameWithLights(t, built, cam, render3d.LightRig{}, 64, 64)
	if stats.Particles != 5 {
		t.Fatalf("effect stats.Particles = %d, want 5", stats.Particles)
	}
	if lit := countLitPixels(sr, 64, 64); lit < 10 {
		t.Fatalf("composite 3D effect rendered only %d lit pixels, want >= 10", lit)
	}

	// StartEmitter / StopEmitter / SeekParticles support.
	if err := built.StopEmitter("blast"); err != nil {
		t.Fatalf("StopEmitter: %v", err)
	}
	built.SeekParticles(250*time.Millisecond, 50*time.Millisecond)
	if tot := ef.Player.TotalCount(); tot != 5 {
		t.Fatalf("after SeekParticles(250ms) TotalCount = %d, want 5", tot)
	}
}

// TestPrepareExternalParticlesDryRunUsesCameraForTrailStats verifies that prepareParticles(..., writeGPU=false)
// uses the passed camera vectors rather than zero/stale r.particleCam* when computing external trail stats.
func TestPrepareExternalParticlesDryRunUsesCameraForTrailStats(t *testing.T) {
	cfg, err := NewAssets(fstest.MapFS{
		"fx/t.particles3d.yaml": {Data: []byte(`version: 1
seed: 5
rate: 0
bursts:
  - time: 0s
    count: 1
maxParticles: 4
lifetimeMin: 2s
lifetimeMax: 2s
direction: {x: 1, y: 0, z: 0}
speedMin: 4
speedMax: 4
spread: 0
drawPasses:
  - kind: trail
trail:
  mode: ribbon
  lifetime: 1s
  minDistance: 0.05
  width: 0.3
  maxPoints: 16
`)},
	}).Particles3D("fx/t.particles3d.yaml")
	if err != nil {
		t.Fatalf("Particles3D: %v", err)
	}
	em := particles.NewEmitter3D(cfg)
	for range 8 {
		em.Step(50 * time.Millisecond)
	}

	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), &Built{}, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetParticles3D(em)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	r.plan.Stats = render3d.RenderStats{}
	if err := r.prepareParticles(cam, scene3d.LayerAll, false); err != nil {
		t.Fatalf("prepareParticles(writeGPU=false): %v", err)
	}
	if r.plan.Stats.Vertices == 0 || r.plan.Stats.Triangles == 0 {
		t.Fatalf("dry-run external trail stats = %+v, want non-zero vertices and triangles", r.plan.Stats)
	}
}
