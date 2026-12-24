package scenemodel_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
	"golang.org/x/image/font/gofont/goregular"
)

func flatNormalPNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			img.SetNRGBA(x, y, color.NRGBA{R: 128, G: 128, B: 255, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func prewarmTestAssetsFS(t *testing.T) fstest.MapFS {
	t.Helper()
	return fstest.MapFS{
		"fonts/regular.ttf":                {Data: goregular.TTF},
		"sprites/sheet.png":                {Data: billboardSheetPNG(t)},
		"textures/normal.png":              {Data: flatNormalPNG(t)},
		"materials/opaque.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Opaque\nbaseColor: '#8899aa'\nroughness: 0.7\n")},
		"materials/unlit.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Unlit\nbaseColor: '#ffffff'\nunlit: true\ndoubleSided: true\n")},
		"materials/normal.material.yaml":   {Data: []byte("type: material\nversion: 1\nname: Normal\nbaseColor: '#aa8866'\nnormalMap:\n  texture: textures/normal.png\n  scale: 1\n")},
		"materials/toon.material.yaml":     {Data: []byte("type: material\nversion: 1\nname: Toon\nbaseColor: '#ffaa44'\nshading: toon\ntoon:\n  bands: 3\noutline:\n  width: 2\n  color: '#111111'\n")},
		"materials/glass.material.yaml":    {Data: []byte("type: material\nversion: 1\nname: Glass\nbaseColor: '#d8f0ff'\nroughness: 0.05\ntransmission: 0.9\nior: 1.45\n")},
		"materials/additive.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Additive\nbaseColor: '#ff8822'\nopacity: 0.6\nblend: lighter\n")},
	}
}

func prewarmBaseSceneDoc(t *testing.T) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(`version: 4
name: BaseLevel
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.7
        rotY: 0.4
        light: {kind: directional}
      - id: cam
        y: 1.5
        posZ: 7
        camera: {current: true, fov: 45}
      - id: floor
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        mesh: box
        material: materials/opaque.material.yaml
`))
	if err != nil {
		t.Fatalf("parse base scene: %v", err)
	}
	return doc
}

func prewarmDynamicPrefabDoc(t *testing.T) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(`version: 4
name: DynamicWave
layers:
  - name: wave
    objects:
      - id: enemy-toon
        x: -2
        y: 1
        mesh: sphere
        material: materials/toon.material.yaml
      - id: banner-unlit
        x: -1
        y: 1
        mesh: plane
        material: materials/unlit.material.yaml
      - id: pillar-normal
        x: 0
        y: 1
        mesh: box
        material: materials/normal.material.yaml
      - id: mirror-box
        x: 1
        y: 1
        scaleX: -1
        mesh: box
        material: materials/opaque.material.yaml
      - id: orb-glass
        x: 2
        y: 1
        posZ: 1
        mesh: sphere
        material: materials/glass.material.yaml
      - id: glow-fx
        x: 0
        y: 2
        posZ: 0.5
        mesh: sphere
        material: materials/additive.material.yaml
      - id: tag-label
        x: -1.5
        y: 2.2
        label3d: {text: "Boss", font: fonts/regular.ttf, size: 0.4, billboard: true}
      - id: icon-sprite
        x: 1.5
        y: 2.2
        sprite3d: {texture: sprites/sheet.png, frames: [2, 2], fps: 2, pixelSize: 0.05}
`))
	if err != nil {
		t.Fatalf("parse dynamic prefab: %v", err)
	}
	return doc
}

func makePrewarmTestEmitters() []*particles.Emitter3D {
	mk := func(blend particles.ParticleBlendMode, x float32) *particles.Emitter3D {
		e := particles.NewEmitter3D(particles.Emitter3DConfig{
			Position:     math3d.Vec3{X: x, Y: 1.2, Z: 0.5},
			MaxParticles: 32,
			LifetimeMin:  time.Second,
			LifetimeMax:  time.Second,
			SizeMin:      0.2,
			SizeMax:      0.2,
			Color:        core.RGBA(0xffaa33, 1),
			Blend:        blend,
			Seed:         7,
		})
		e.Burst(4)
		return e
	}
	return []*particles.Emitter3D{
		mk(particles.BlendAlpha, -0.5),
		mk(particles.BlendAdditive, 0),
		mk(particles.BlendPremultiplied, 0.5),
	}
}

func renderOneFrame(t *testing.T, dev *gpu.Device, r *scenemodel.Renderer, cam *scene3d.Camera, width, height uint32) {
	t.Helper()
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	rt, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "prewarm.test.rt",
		Width:       width,
		Height:      height,
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	defer func() { _ = rt.Close() }()

	passDesc := gpu.RenderPassDesc{
		Label: "prewarm.test.pass",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    rt.Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x101418),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      rt.Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	}

	// Exercise both RecordScene (including transmission snapshot copy) and direct Draw.
	enc := dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	pass := enc.BeginRenderPass(passDesc)
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
}

func TestPipelinePrewarmerZeroCompilationsAfterWarmup(t *testing.T) {
	beforeRes := len(render3d.Resources())

	fsys := prewarmTestAssetsFS(t)
	assets := scenemodel.NewAssets(fsys)
	baseDoc := prewarmBaseSceneDoc(t)
	prefabDoc := prewarmDynamicPrefabDoc(t)
	emitters := makePrewarmTestEmitters()

	// Derive the pipeline manifest purely statically from scene + prefab + materials + emitters.
	manifest := scenemodel.DerivePipelineManifest(
		[]*sceneformat.SceneDoc{baseDoc},
		[]*sceneformat.SceneDoc{prefabDoc},
		nil,
		scenemodel.PipelineDeriveOptions{
			AppKey:   "test-v1",
			Assets:   assets,
			Emitters: emitters,
		},
	)
	if len(manifest.Variants) == 0 {
		t.Fatal("DerivePipelineManifest returned 0 variants")
	}

	const width, height = 64, 48
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	cache := gpu.NewMemoryPipelineCache()
	dev.SetPipelineCache(cache)

	baseBuilt, err := scenemodel.Build(baseDoc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build base scene: %v", err)
	}
	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	r.SetViewport(width, height)

	// Time-slice prewarming across frames until done.
	pw := r.NewPrewarmer(manifest)
	steps := 0
	prevCompiled := -1
	for !pw.Done() {
		compiled, total, done := pw.Step(8 * time.Millisecond)
		steps++
		if compiled <= prevCompiled {
			t.Fatalf("Step %d did not advance monotonically: compiled=%d prev=%d", steps, compiled, prevCompiled)
		}
		prevCompiled = compiled
		if done != pw.Done() {
			t.Fatalf("Step done=%v != pw.Done()=%v", done, pw.Done())
		}
		if total != pw.Total() {
			t.Fatalf("Step total=%d != pw.Total()=%d", total, pw.Total())
		}
	}
	if err := pw.Err(); err != nil {
		t.Fatalf("Prewarmer.Err() = %v", err)
	}
	if pw.Progress() != 1 {
		t.Fatalf("Progress() = %v, want 1", pw.Progress())
	}
	if pw.Compiled() != pw.Total() {
		t.Fatalf("Compiled() = %d, want %d", pw.Compiled(), pw.Total())
	}

	// Snapshot compilations after warmup finishes.
	statsAfterWarmup := pw.CacheStats()
	if statsAfterWarmup.Compilations == 0 {
		t.Fatalf("expected non-zero compilations during warmup, got %+v", statsAfterWarmup)
	}

	// Now dynamically spawn the prefab (toon + outline + unlit + normal-mapped + mirrored +
	// transmissive glass + additive blend + label3d + sprite3d) and live 3D particles!
	prefabBuilt, err := scenemodel.Build(prefabDoc, scene3d.NewNode("wave"), assets)
	if err != nil {
		t.Fatalf("Build prefab: %v", err)
	}
	if _, err := r.Add(prefabBuilt); err != nil {
		t.Fatalf("Renderer.Add(prefab): %v", err)
	}
	r.SetParticles3D(emitters...)

	cam, ok := baseBuilt.ActiveCamera(float32(width) / float32(height))
	if !ok {
		t.Fatal("missing active camera")
	}

	// Render multiple frames via PrepareScene + RecordScene + Draw.
	renderOneFrame(t, dev, r, cam, width, height)
	renderOneFrame(t, dev, r, cam, width, height)

	statsAfterDraw := cache.CacheStats()
	if statsAfterDraw.Compilations != statsAfterWarmup.Compilations {
		t.Fatalf("gameplay frames triggered %d new compilations (after warmup=%+v, after draw=%+v), want 0",
			statsAfterDraw.Compilations-statsAfterWarmup.Compilations, statsAfterWarmup, statsAfterDraw)
	}

	// Verify zero render3d.Resources() leaks on Close().
	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	if afterRes := len(render3d.Resources()); afterRes != beforeRes {
		t.Fatalf("render3d.Resources() count = %d after Close, want %d (leaked %d)", afterRes, beforeRes, afterRes-beforeRes)
	}
}

func TestPipelinePrewarmerTimeSliceBudgetAndMonotonicProgress(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	cache := gpu.NewMemoryPipelineCache()
	dev.SetPipelineCache(cache)

	baseDoc := prewarmBaseSceneDoc(t)
	assets := scenemodel.NewAssets(prewarmTestAssetsFS(t))
	baseBuilt, err := scenemodel.Build(baseDoc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	manifest := render3d.NewPipelineManifest()
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindMesh, Shading: "unlit"})
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindToon, Shading: "lit"})
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindOutline, Shading: "lit"})
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindTransmission, Shading: "lit", MaterialFeatures: []string{"transmission"}})
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindParticle, Blend: "additive"})
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindBillboard, MaterialFeatures: []string{"text"}})
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindBillboard, MaterialFeatures: []string{"sprite"}})

	pw := r.NewPrewarmer(manifest)
	wantTotal := len(manifest.Variants)
	if pw.Total() != wantTotal {
		t.Fatalf("Total() = %d, want %d", pw.Total(), wantTotal)
	}
	if pw.Progress() != 0 {
		t.Fatalf("initial Progress() = %v, want 0", pw.Progress())
	}

	// With a 0 budget (or 1ns budget), each Step processes 1 variant and yields cleanly.
	var prevProg float32
	for step := 1; step <= wantTotal; step++ {
		compiled, total, done := pw.Step(time.Nanosecond)
		if total != wantTotal {
			t.Fatalf("step %d total = %d, want %d", step, total, wantTotal)
		}
		if compiled < step {
			t.Fatalf("step %d compiled = %d, want >= %d", step, compiled, step)
		}
		prog := pw.Progress()
		if !(prog > prevProg) {
			t.Fatalf("step %d progress %v did not strictly increase over %v", step, prog, prevProg)
		}
		prevProg = prog
		if compiled == wantTotal {
			if !done {
				t.Fatalf("step %d reached total but done=false", step)
			}
			break
		}
		if done {
			t.Fatalf("step %d done=true before reaching total (%d/%d)", step, compiled, wantTotal)
		}
	}
	if !pw.Done() || pw.Err() != nil || pw.Progress() != 1 {
		t.Fatalf("final state Done=%v Err=%v Progress=%v", pw.Done(), pw.Err(), pw.Progress())
	}

	// Calling Step again after completion is a zero-compilation no-op.
	before := cache.CacheStats()
	compiled, total, done := pw.Step(10 * time.Millisecond)
	if !done || compiled != wantTotal || total != wantTotal {
		t.Fatalf("post-done Step = (%d, %d, %v), want (%d, %d, true)", compiled, total, done, wantTotal, wantTotal)
	}
	if after := cache.CacheStats(); after.Compilations != before.Compilations {
		t.Fatalf("post-done Step triggered compilations: %+v -> %+v", before, after)
	}
}

func TestRecordPipelineManifestRoundTripToFreshRendererZeroCompilations(t *testing.T) {
	fsys := prewarmTestAssetsFS(t)
	assets := scenemodel.NewAssets(fsys)
	baseDoc := prewarmBaseSceneDoc(t)
	prefabDoc := prewarmDynamicPrefabDoc(t)
	emitters := makePrewarmTestEmitters()

	const width, height = 64, 48

	// Phase 1: Playtest renderer records every pipeline variant compiled/bound during gameplay.
	sr1 := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr1.Close()
	dev1 := sr1.Device()
	dev1.SetPipelineCache(gpu.NewMemoryPipelineCache())

	baseBuilt1, err := scenemodel.Build(baseDoc, scene3d.NewNode("root1"), assets)
	if err != nil {
		t.Fatalf("Build base 1: %v", err)
	}
	r1, err := scenemodel.NewRenderer(nil, dev1, baseBuilt1, scenemodel.RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer 1: %v", err)
	}
	defer func() { _ = r1.Close() }()
	r1.SetViewport(width, height)
	_ = r1.RecordPipelineManifest()

	prefabBuilt1, err := scenemodel.Build(prefabDoc, scene3d.NewNode("wave1"), assets)
	if err != nil {
		t.Fatalf("Build prefab 1: %v", err)
	}
	if _, err := r1.Add(prefabBuilt1); err != nil {
		t.Fatalf("Add prefab 1: %v", err)
	}
	r1.SetParticles3D(emitters...)

	cam1, _ := baseBuilt1.ActiveCamera(float32(width) / float32(height))
	renderOneFrame(t, dev1, r1, cam1, width, height)

	recorded := r1.PipelineManifest()
	if len(recorded.Variants) == 0 {
		t.Fatal("recorded manifest is empty")
	}

	// Phase 2: Save and reload *.pipelines.yaml cleanly.
	manifestPath := filepath.Join(t.TempDir(), "level"+render3d.PipelineManifestExt)
	if err := render3d.SavePipelineManifest(manifestPath, recorded); err != nil {
		t.Fatalf("SavePipelineManifest: %v", err)
	}
	loaded, err := render3d.LoadPipelineManifest(manifestPath)
	if err != nil {
		t.Fatalf("LoadPipelineManifest: %v", err)
	}

	// Phase 3: Fresh Renderer with a cold cache prewarms from loaded YAML -> 0 compilations on Draw/RecordScene!
	sr2 := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr2.Close()
	dev2 := sr2.Device()
	cache2 := gpu.NewMemoryPipelineCache()
	dev2.SetPipelineCache(cache2)

	baseBuilt2, err := scenemodel.Build(baseDoc, scene3d.NewNode("root2"), assets)
	if err != nil {
		t.Fatalf("Build base 2: %v", err)
	}
	r2, err := scenemodel.NewRenderer(nil, dev2, baseBuilt2, scenemodel.RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer 2: %v", err)
	}
	defer func() { _ = r2.Close() }()
	r2.SetViewport(width, height)

	pw := r2.NewPrewarmer(loaded)
	for !pw.Done() {
		pw.Step(10 * time.Millisecond)
	}
	if err := pw.Err(); err != nil {
		t.Fatalf("Prewarmer on fresh renderer failed: %v", err)
	}
	before := cache2.CacheStats()

	prefabBuilt2, err := scenemodel.Build(prefabDoc, scene3d.NewNode("wave2"), assets)
	if err != nil {
		t.Fatalf("Build prefab 2: %v", err)
	}
	if _, err := r2.Add(prefabBuilt2); err != nil {
		t.Fatalf("Add prefab 2: %v", err)
	}
	r2.SetParticles3D(emitters...)

	cam2, _ := baseBuilt2.ActiveCamera(float32(width) / float32(height))
	renderOneFrame(t, dev2, r2, cam2, width, height)

	after := cache2.CacheStats()
	if after.Compilations != before.Compilations {
		t.Fatalf("fresh renderer compiled %d new pipelines after YAML prewarm (before=%+v, after=%+v)",
			after.Compilations-before.Compilations, before, after)
	}
}

func TestDerivePipelineManifestCoversStandaloneMaterialsAndEmptyPrewarmer(t *testing.T) {
	rough := float32(0.2)
	rm := &resource.Material{
		Header:       resource.NewHeader(resource.KindMaterial),
		Name:         "Crystal",
		BaseColor:    "#eef8ff",
		Roughness:    &rough,
		Transmission: 0.85,
		DoubleSided:  true,
		Outline:      &resource.OutlineSettings{Width: 2, Color: "#000000"},
	}
	m := scenemodel.DerivePipelineManifest(nil, nil, []*resource.Material{rm}, scenemodel.PipelineDeriveOptions{
		IncludeMirrored: true,
		IncludeSSAO:     true,
	})
	var hasTrans, hasOutline, hasSSAO bool
	for _, v := range m.Variants {
		switch v.Kind {
		case render3d.PipelineKindTransmission:
			hasTrans = true
		case render3d.PipelineKindOutline:
			hasOutline = true
		case render3d.PipelineKindSSAO:
			hasSSAO = true
		}
	}
	if !hasTrans || !hasOutline || !hasSSAO {
		t.Fatalf("derived manifest missing expected kinds: trans=%v outline=%v ssao=%v", hasTrans, hasOutline, hasSSAO)
	}

	// Empty manifest and closed renderer edge cases.
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()
	_, built := buildLevel(t)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	emptyPW := r.NewPrewarmer(nil)
	if !emptyPW.Done() || emptyPW.Progress() != 1 || emptyPW.Err() != nil {
		t.Fatalf("empty prewarmer = Done:%v Progress:%v Err:%v", emptyPW.Done(), emptyPW.Progress(), emptyPW.Err())
	}
	_ = r.Close()
	closedPW := r.NewPrewarmer(m)
	if !closedPW.Done() || closedPW.Err() == nil {
		t.Fatalf("closed renderer prewarmer should fail immediately: Done=%v Err=%v", closedPW.Done(), closedPW.Err())
	}
	if closedPW.Progress() != 0 {
		t.Fatalf("errored prewarmer Progress() = %v, want 0", closedPW.Progress())
	}
}

func TestPipelinePrewarmerScopeIsolationInsideReactiveEffect(t *testing.T) {
	beforeRes := len(render3d.Resources())

	fsys := prewarmTestAssetsFS(t)
	assets := scenemodel.NewAssets(fsys)
	baseDoc := prewarmBaseSceneDoc(t)
	prefabDoc := prewarmDynamicPrefabDoc(t)
	emitters := makePrewarmTestEmitters()

	manifest := scenemodel.DerivePipelineManifest(
		[]*sceneformat.SceneDoc{baseDoc},
		[]*sceneformat.SceneDoc{prefabDoc},
		nil,
		scenemodel.PipelineDeriveOptions{
			AppKey:      "effect-v1",
			Assets:      assets,
			Emitters:    emitters,
			IncludeSSAO: true,
		},
	)

	const width, height = 64, 48
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	cache := gpu.NewMemoryPipelineCache()
	dev.SetPipelineCache(cache)

	baseBuilt, err := scenemodel.Build(baseDoc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}

	var (
		outerScope *core.Scope
		tick       *core.Signal[int]
		r          *scenemodel.Renderer
		pw         *scenemodel.PipelinePrewarmer
		effectErr  error
	)

	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		outerScope = cx.Child()
		var err error
		r, err = scenemodel.NewRenderer(outerScope, dev, baseBuilt, scenemodel.RendererOptions{
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			effectErr = err
			return core.View{}
		}
		r.SetViewport(width, height)
		pw = r.NewPrewarmer(manifest)
		tick = core.NewSignal(cx, 0)
		cx.Effect(func() {
			_ = tick.Get()
			if effectErr != nil || pw.Done() {
				return
			}
			// Step one variant per reactive Effect run so each subsequent tick
			// disposes the previous Effect computation scope.
			pw.Step(time.Nanosecond)
			if err := pw.Err(); err != nil {
				effectErr = err
			}
		})
		return core.View{}
	})

	if effectErr != nil {
		t.Fatalf("initial effect setup failed: %v", effectErr)
	}
	step := 1
	for !pw.Done() {
		tick.Set(step)
		step++
		if effectErr != nil {
			t.Fatalf("effect step %d failed: %v", step, effectErr)
		}
	}
	// Trigger two more Effect re-runs after warmup completes to dispose the
	// last warming Effect computation scope.
	tick.Set(step)
	tick.Set(step + 1)

	statsAfterWarmup := cache.CacheStats()
	prefabBuilt, err := scenemodel.Build(prefabDoc, scene3d.NewNode("wave"), assets)
	if err != nil {
		t.Fatalf("Build prefab: %v", err)
	}
	if _, err := r.Add(prefabBuilt); err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	r.SetParticles3D(emitters...)
	cam, _ := baseBuilt.ActiveCamera(float32(width) / float32(height))
	renderOneFrame(t, dev, r, cam, width, height)

	if afterDraw := cache.CacheStats(); afterDraw.Compilations != statsAfterWarmup.Compilations {
		t.Fatalf("pipelines prewarmed inside Effect were invalidated across re-runs: compiled %d new pipelines (after warmup=%+v, after draw=%+v)",
			afterDraw.Compilations-statsAfterWarmup.Compilations, statsAfterWarmup, afterDraw)
	}

	// Disposing outerScope must close Renderer cleanly and reject subsequent prewarming.
	outerScope.Dispose()
	disposedPW := r.NewPrewarmer(manifest)
	if !disposedPW.Done() || disposedPW.Err() == nil || disposedPW.Progress() != 0 {
		t.Fatalf("disposed scope NewPrewarmer = Done:%v Err:%v Progress:%v, want Done:true Err!=nil Progress:0",
			disposedPW.Done(), disposedPW.Err(), disposedPW.Progress())
	}
	if after := render3d.Resources(); len(after) != beforeRes {
		var labels []string
		for _, res := range after {
			labels = append(labels, string(res.Kind)+":"+res.Label)
		}
		t.Fatalf("render3d.Resources() count = %d after outerScope.Dispose(), want %d (remaining=%v)", len(after), beforeRes, labels)
	}
}

func TestNewPrewarmerValidatesEmptyInvalidManifests(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatDepth24Plus)
	defer sr.Close()
	_, built := buildLevel(t)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	cases := []struct {
		name     string
		manifest *render3d.PipelineManifest
	}{
		{
			name:     "version zero empty",
			manifest: &render3d.PipelineManifest{Version: 0},
		},
		{
			name:     "unsupported version empty",
			manifest: &render3d.PipelineManifest{Version: 99},
		},
		{
			name:     "invalid appKey empty",
			manifest: &render3d.PipelineManifest{Version: render3d.PipelineManifestVersion, AppKey: "../escape"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			pw := r.NewPrewarmer(tc.manifest)
			if !pw.Done() || pw.Err() == nil || pw.Progress() != 0 {
				t.Fatalf("NewPrewarmer(%s) = Done:%v Err:%v Progress:%v, want Done:true Err!=nil Progress:0",
					tc.name, pw.Done(), pw.Err(), pw.Progress())
			}
		})
	}
}

func TestPipelinePrewarmerRejectsWireframeAndRecordsParticleBillboardShading(t *testing.T) {
	fsys := prewarmTestAssetsFS(t)
	assets := scenemodel.NewAssets(fsys)
	baseDoc := prewarmBaseSceneDoc(t)
	prefabDoc := prewarmDynamicPrefabDoc(t)
	emitters := makePrewarmTestEmitters()

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	baseBuilt, err := scenemodel.Build(baseDoc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	r, err := scenemodel.NewRenderer(nil, dev, baseBuilt, scenemodel.RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(32, 32)

	// Wireframe shading is not supported by scenemodel.Renderer and must fail explicitly.
	wf := render3d.NewPipelineManifest()
	wf.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindMesh, Shading: "wireframe"})
	pw := r.NewPrewarmer(wf)
	pw.Step(10 * time.Millisecond)
	if pw.Err() == nil || !strings.Contains(pw.Err().Error(), "wireframe") {
		t.Fatalf("wireframe Prewarmer.Err() = %v, want explicit wireframe error", pw.Err())
	}

	// Recorded particle and billboard variants must include Shading ("lit").
	_ = r.RecordPipelineManifest()
	prefabBuilt, err := scenemodel.Build(prefabDoc, scene3d.NewNode("wave"), assets)
	if err != nil {
		t.Fatalf("Build prefab: %v", err)
	}
	if _, err := r.Add(prefabBuilt); err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	r.SetParticles3D(emitters...)
	cam, _ := baseBuilt.ActiveCamera(1)
	renderOneFrame(t, dev, r, cam, 32, 32)

	recorded := r.PipelineManifest()
	var sawParticle, sawBillboard bool
	for _, v := range recorded.Variants {
		if v.Kind == render3d.PipelineKindParticle {
			sawParticle = true
			if v.Shading == "" {
				t.Fatalf("recorded particle variant missing Shading: %+v", v)
			}
		}
		if v.Kind == render3d.PipelineKindBillboard {
			sawBillboard = true
			if v.Shading == "" {
				t.Fatalf("recorded billboard variant missing Shading: %+v", v)
			}
		}
	}
	if !sawParticle || !sawBillboard {
		t.Fatalf("expected recorded particle and billboard variants: particle=%v billboard=%v", sawParticle, sawBillboard)
	}
}

func TestDerivePipelineManifestHierarchyMirroredOverridesAndParticles(t *testing.T) {
	assets := scenemodel.NewAssets(prewarmTestAssetsFS(t))
	doc, err := sceneformat.Parse([]byte(`version: 4
name: HierarchyScene
layers:
  - name: world
    objects:
      - id: hip
        y: 1
      - id: knee
        y: 0.5
      - id: mirrored-parent
        scaleX: -1
        children:
          - id: child-box
            mesh: box
            material: materials/opaque.material.yaml
      - id: skinned-banner
        mesh: capsule
        material: materials/unlit.material.yaml
        skin:
          joints: [hip, knee]
      - id: prop-instance
        scene: prefabs/prop.prefab.yaml
        overrides:
          glass_part:
            material: materials/glass.material.yaml
            scaleX: -1
`))
	if err != nil {
		t.Fatalf("parse hierarchy scene: %v", err)
	}

	m := scenemodel.DerivePipelineManifest([]*sceneformat.SceneDoc{doc}, nil, nil, scenemodel.PipelineDeriveOptions{
		Assets: assets,
		ParticleConfigs: []particles.Emitter3DConfig{{
			Blend: particles.BlendAdditive,
			DrawPasses: []particles.DrawPass3D{{
				Kind:     particles.DrawPass3DQuad,
				Material: "textures/spark.png",
			}},
		}},
	})

	var (
		hasChildMirroredMesh     bool
		hasDoubleSidedSkinShadow bool
		hasOverrideTransmission  bool
		hasTexturedQuadParticle  bool
	)
	for _, v := range m.Variants {
		if v.Kind == render3d.PipelineKindMesh && v.FrontFace == "cw" {
			hasChildMirroredMesh = true
		}
		if v.Kind == render3d.PipelineKindShadow && v.Cull == "none" && slices.Contains(v.VertexAttributes, "skinned") {
			hasDoubleSidedSkinShadow = true
		}
		if v.Kind == render3d.PipelineKindTransmission && v.FrontFace == "cw" {
			hasOverrideTransmission = true
		}
		if v.Kind == render3d.PipelineKindParticle && v.Blend == "additive" && slices.Contains(v.MaterialFeatures, "textured") {
			hasTexturedQuadParticle = true
		}
	}
	if !hasChildMirroredMesh || !hasDoubleSidedSkinShadow || !hasOverrideTransmission || !hasTexturedQuadParticle {
		t.Fatalf("missing expected derived variants: childMirrored=%v doubleSidedSkinShadow=%v overrideTrans=%v texturedQuadParticle=%v (variants=%+v)",
			hasChildMirroredMesh, hasDoubleSidedSkinShadow, hasOverrideTransmission, hasTexturedQuadParticle, m.Variants)
	}
}
