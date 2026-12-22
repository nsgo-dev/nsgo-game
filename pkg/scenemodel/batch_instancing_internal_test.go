package scenemodel

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestInstancedPipelineForEvictsInvalidPipeline(t *testing.T) {
	baseSummary := render3d.ResourceSummary()
	const w, h = 64, 48

	fsys := fstest.MapFS{
		"materials/cube.material.yaml": {
			Data: []byte("type: material\nversion: 1\nbaseColor: \"#d86c3a\"\nroughness: 0.5\n"),
		},
	}
	s := float32(0.75)
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "EvictPipe",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "c0", X: -1, ScaleX: &s, ScaleY: &s, ScaleZ: &s, Mesh: sceneformat.MeshBox, Material: "materials/cube.material.yaml"},
				{ID: "c1", X: 1, ScaleX: &s, ScaleY: &s, ScaleZ: &s, Mesh: sceneformat.MeshBox, Material: "materials/cube.material.yaml"},
			},
		}},
	}
	sc := scene3d.NewScene()
	built, err := Build(doc, sc.Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	r, err := NewRenderer(nil, dev, built, RendererOptions{
		Label:       "evict_pipe",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
		if got := render3d.ResourceSummary(); got != baseSummary {
			t.Errorf("resource leak: got=%+v base=%+v", got, baseSummary)
		}
	}()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(50), float32(w)/float32(h), 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3{X: 0, Y: 1, Z: 0})
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, Intensity: 1},
	}

	renderOnce := func() {
		t.Helper()
		r.BeginFrame()
		if _, err := r.Prepare(cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
	}

	// Frame 1 populates r.batchInst.pipes.
	renderOnce()
	if len(r.batchInst.pipes) == 0 {
		t.Fatal("expected cached instanced pipeline after frame 1")
	}
	if st := r.OpaqueBatchStats(); st.InstancedDraws != 1 {
		t.Fatalf("frame 1 stats = %+v, want InstancedDraws=1", st)
	}

	// Simulate an invalidated/closed cached pipeline.
	var staleKey batchInstPipeKey
	var stalePipe *gpu.Pipeline
	for k, p := range r.batchInst.pipes {
		staleKey, stalePipe = k, p
		_ = p.Close()
		break
	}
	if stalePipe.Valid() {
		t.Fatal("expected closed pipeline to report Valid()==false")
	}

	// Frame 2 must evict the closed pipeline, recreate a valid replacement, and draw both cubes.
	renderOnce()
	replaced := r.batchInst.pipes[staleKey]
	if replaced == nil || replaced == stalePipe || !replaced.Valid() {
		t.Fatalf("expected closed pipeline to be evicted and replaced with a live pipeline, got %v", replaced)
	}
	if st := r.OpaqueBatchStats(); st.InstancedDraws != 1 || st.InstancedInstances != 2 {
		t.Fatalf("frame 2 stats = %+v, want InstancedDraws=1 InstancedInstances=2", st)
	}
	// Verify non-black pixels were actually drawn after recovery.
	nonBlack := 0
	img := sr.Image()
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 0 || c.G > 0 || c.B > 0 {
				nonBlack++
			}
		}
	}
	if nonBlack == 0 {
		t.Fatal("frame 2 rendered all black after pipeline eviction/recreation")
	}
}
