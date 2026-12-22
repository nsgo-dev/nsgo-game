package scenemodel

import (
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestTransCopyPipePreservedAcrossFirstRecordScene(t *testing.T) {
	assets := NewAssets(fstest.MapFS{
		"materials/opaque.material.yaml": {Data: []byte("type: material\nversion: 1\nname: Opaque\nbaseColor: '#8899aa'\n")},
		"materials/glass.material.yaml":  {Data: []byte("type: material\nversion: 1\nname: Glass\nbaseColor: '#d8f0ff'\nroughness: 0.05\ntransmission: 0.9\nior: 1.45\n")},
	})
	baseDoc, err := sceneformat.Parse([]byte(`version: 4
name: TransBase
layers:
  - name: world
    objects:
      - id: cam
        y: 1
        posZ: 5
        camera: {current: true, fov: 45}
      - id: floor
        mesh: box
        material: materials/opaque.material.yaml
`))
	if err != nil {
		t.Fatalf("parse base scene: %v", err)
	}
	glassDoc, err := sceneformat.Parse([]byte(`version: 4
name: GlassWave
layers:
  - name: world
    objects:
      - id: orb
        y: 1
        mesh: sphere
        material: materials/glass.material.yaml
`))
	if err != nil {
		t.Fatalf("parse glass scene: %v", err)
	}

	const width, height = 32, 32
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	cache := gpu.NewMemoryPipelineCache()
	dev.SetPipelineCache(cache)

	baseBuilt, err := Build(baseDoc, scene3d.NewNode("root"), assets)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	r, err := NewRenderer(nil, dev, baseBuilt, RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(width, height)

	manifest := render3d.NewPipelineManifest()
	manifest.Add(render3d.PipelineVariant{
		Kind:             render3d.PipelineKindTransmission,
		Shading:          "lit",
		MaterialFeatures: []string{"transmission"},
	})
	pw := r.NewPrewarmer(manifest)
	for !pw.Done() {
		pw.Step(10 * time.Millisecond)
	}
	if err := pw.Err(); err != nil {
		t.Fatalf("Prewarmer.Err() = %v", err)
	}
	if r.transCopyPipe == nil || !r.transCopyPipe.Valid() {
		t.Fatal("expected prewarmed transCopyPipe to be non-nil and valid")
	}
	if r.transCopyFmt != dev.SurfaceFormat() {
		t.Fatalf("transCopyFmt = %v, want %v", r.transCopyFmt, dev.SurfaceFormat())
	}
	beforePipe := r.transCopyPipe
	beforeStats := cache.CacheStats()

	glassBuilt, err := Build(glassDoc, scene3d.NewNode("glass"), assets)
	if err != nil {
		t.Fatalf("Build glass: %v", err)
	}
	if _, err := r.Add(glassBuilt); err != nil {
		t.Fatalf("Renderer.Add(glass): %v", err)
	}
	cam, ok := baseBuilt.ActiveCamera(1)
	if !ok {
		t.Fatal("missing active camera")
	}
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	colorTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "trans.test.color",
		Dimension: gpu.Dim2D,
		Width:     width,
		Height:    height,
		Format:    dev.SurfaceFormat(),
		Usage:     gpu.TextureRenderAttachment | gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture color: %v", err)
	}
	defer func() { _ = colorTex.Close() }()
	depthTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "trans.test.depth",
		Dimension: gpu.Dim2D,
		Width:     width,
		Height:    height,
		Format:    gpu.FormatDepth24Plus,
		Usage:     gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture depth: %v", err)
	}
	defer func() { _ = depthTex.Close() }()

	passDesc := gpu.RenderPassDesc{
		Label: "trans.test.pass",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    colorTex,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x101418),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      depthTex,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	}

	enc := dev.BeginEncoder()
	r.RecordScene(enc, passDesc)
	dev.Submit(enc.Finish())

	if r.transCopyPipe != beforePipe {
		t.Fatalf("transCopyPipe was destroyed and recreated during first RecordScene (%p -> %p)", beforePipe, r.transCopyPipe)
	}
	if afterStats := cache.CacheStats(); afterStats.Compilations != beforeStats.Compilations {
		t.Fatalf("first RecordScene triggered %d compilations after transmission prewarm", afterStats.Compilations-beforeStats.Compilations)
	}
}

func TestPrewarmerWarmsSSAOAndInstancedFoliageDepth(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
name: PlainScene
layers:
  - name: world
    objects:
      - id: box
        mesh: box
`))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	built, err := Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Environment.HasSSAO {
		t.Fatal("expected PlainScene to have HasSSAO=false")
	}
	r, err := NewRenderer(nil, dev, built, RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	manifest := render3d.NewPipelineManifest()
	manifest.Add(render3d.PipelineVariant{Kind: render3d.PipelineKindSSAO, Cull: "back"})
	manifest.Add(render3d.PipelineVariant{
		Kind:             render3d.PipelineKindSSAO,
		MaterialFeatures: []string{"alpha_mask"},
		Cull:             "back",
	})
	manifest.Add(render3d.PipelineVariant{
		Kind:             render3d.PipelineKindSSAO,
		VertexAttributes: []string{"instanced"},
		Cull:             "back",
	})
	manifest.Add(render3d.PipelineVariant{
		Kind:             render3d.PipelineKindSSAO,
		VertexAttributes: []string{"instanced"},
		MaterialFeatures: []string{"alpha_mask"},
		Cull:             "back",
	})
	pw := r.NewPrewarmer(manifest)
	for !pw.Done() {
		pw.Step(10 * time.Millisecond)
	}
	if err := pw.Err(); err != nil {
		t.Fatalf("Prewarmer.Err() = %v", err)
	}
	// Depth prepass arrays index cull modes as [0:CullBack, 1:CullNone, 2:CullFront].
	if r.ssaoPass == nil || r.depthPipes[0] == nil || r.depthMaskPipes[0] == nil {
		t.Fatalf("expected SSAO pass and depth pipelines to be warmed even without scene HasSSAO (pass=%v depth=%v mask=%v)",
			r.ssaoPass != nil, r.depthPipes[0] != nil, r.depthMaskPipes[0] != nil)
	}
	if r.foliageDepthPipes[0] == nil || r.foliageDepthMaskPipes[0] == nil {
		t.Fatalf("expected instanced foliage depth pipelines to be warmed (depth=%v mask=%v)",
			r.foliageDepthPipes[0] != nil, r.foliageDepthMaskPipes[0] != nil)
	}
}
