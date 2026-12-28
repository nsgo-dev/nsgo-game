package render3d_test

import (
	"context"
	"image"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestResourceSummaryZeroAllocAndMatchesResources(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	if render3d.GPUResourceTexture.String() != "texture" ||
		render3d.GPUResourceBuffer.String() != "buffer" ||
		render3d.GPUResourcePipeline.String() != "pipeline" {
		t.Fatalf("unexpected GPUResourceKind strings: %q %q %q",
			render3d.GPUResourceTexture.String(),
			render3d.GPUResourceBuffer.String(),
			render3d.GPUResourcePipeline.String())
	}

	base := render3d.ResourceSummary()

	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	tex, err := render3d.UploadTexture(nil, dev, img, render3d.TextureUpload{Label: "summary.tex"})
	if err != nil {
		t.Fatalf("UploadTexture: %v", err)
	}
	meshData := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2},
	}
	mesh, err := render3d.UploadMesh(nil, dev, meshData, render3d.MeshUpload{Label: "summary.mesh"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	skyPipe, err := render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
		Label:       "summary.sky",
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewSkyboxPipeline: %v", err)
	}

	// Zero-alloc check with struct-owned tracked resources (fast atomic path).
	if allocs := testing.AllocsPerRun(100, func() {
		_ = render3d.ResourceSummary()
	}); allocs != 0 {
		t.Fatalf("ResourceSummary() allocs/op = %v, want 0", allocs)
	}

	// Also include a scope-owned raw pipeline returned by NewMaterialPipeline and confirm 0 allocs/op holds.
	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	rawScope := root.Child()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	matLayout, err := render3d.MaterialBindGroupLayout(nil, dev)
	if err != nil {
		t.Fatalf("MaterialBindGroupLayout: %v", err)
	}
	matPipe, err := render3d.NewMaterialPipeline(rawScope, dev, camBuf.Layout(), matLayout, render3d.MaterialPipelineOptions{
		Label:       "summary.mat.pipe",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}

	if allocs := testing.AllocsPerRun(100, func() {
		_ = render3d.ResourceSummary()
	}); allocs != 0 {
		t.Fatalf("ResourceSummary() with raw pipeline allocs/op = %v, want 0", allocs)
	}

	got := render3d.ResourceSummary()
	fromList := render3d.ResourceSummaryFromList(render3d.Resources())
	if got != fromList {
		t.Fatalf("ResourceSummary() = %+v, want ResourceSummaryFromList(Resources()) = %+v", got, fromList)
	}
	gotTexB, gotBufB := render3d.ResourceTotals()
	if got.TextureBytes != gotTexB || got.BufferBytes != gotBufB {
		t.Fatalf("ResourceSummary bytes (%d,%d) != ResourceTotals (%d,%d)", got.TextureBytes, got.BufferBytes, gotTexB, gotBufB)
	}

	if got.TextureCount-base.TextureCount != 1 {
		t.Errorf("TextureCount delta = %d, want 1", got.TextureCount-base.TextureCount)
	}
	// mesh VB + IB (2) + camBuf (1) = 3 buffers.
	if got.BufferCount-base.BufferCount != 3 {
		t.Errorf("BufferCount delta = %d, want 3", got.BufferCount-base.BufferCount)
	}
	// skyPipe (1) + matPipe (1) = 2 pipelines.
	if got.PipelineCount-base.PipelineCount != 2 {
		t.Errorf("PipelineCount delta = %d, want 2", got.PipelineCount-base.PipelineCount)
	}

	// RenderStats populated by Queue.Build carries live TextureCount, BufferCount, PipelineCount.
	var q render3d.Queue
	plan := q.Build(math3d.Mat4Identity(), math3d.Vec3Zero(), nil)
	if plan.Stats.TextureCount != got.TextureCount ||
		plan.Stats.BufferCount != got.BufferCount ||
		plan.Stats.PipelineCount != got.PipelineCount ||
		plan.Stats.TextureBytes != got.TextureBytes ||
		plan.Stats.BufferBytes != got.BufferBytes {
		t.Fatalf("RenderStats = %+v, want live summary %+v", plan.Stats, got)
	}
	if s := plan.Stats.Summary(); !strings.Contains(s, "res=tex:") {
		t.Errorf("RenderStats.Summary() = %q, want res=tex:... fragment", s)
	}
	if s := (render3d.RenderStats{}).Summary(); strings.Contains(s, "res=tex:") {
		t.Errorf("zero RenderStats.Summary() = %q, should omit res= fragment", s)
	}

	// RenderStats.Add preserves max (resident) counts rather than summing across passes.
	sumStats := (render3d.RenderStats{TextureCount: 3, BufferCount: 5, PipelineCount: 2}).
		Add(render3d.RenderStats{TextureCount: 4, BufferCount: 2, PipelineCount: 2})
	if sumStats.TextureCount != 4 || sumStats.BufferCount != 5 || sumStats.PipelineCount != 2 {
		t.Fatalf("RenderStats.Add counts = (%d,%d,%d), want (4,5,2)",
			sumStats.TextureCount, sumStats.BufferCount, sumStats.PipelineCount)
	}

	// Close everything (twice) and dispose rawScope; verify exact baseline restoration.
	_ = matPipe.Close()
	_ = matPipe.Close()
	rawScope.Dispose()
	_ = matLayout.Close()
	_ = camBuf.Close()
	_ = camBuf.Close()
	_ = skyPipe.Close()
	_ = skyPipe.Close()
	_ = mesh.Close()
	_ = mesh.Close()
	_ = tex.Close()
	_ = tex.Close()

	after := render3d.ResourceSummary()
	if after != base {
		t.Fatalf("after Close ResourceSummary() = %+v, want baseline %+v", after, base)
	}
}

func BenchmarkResourceSummary(b *testing.B) {
	b.Run("StructOwned", func(b *testing.B) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		img := image.NewRGBA(image.Rect(0, 0, 8, 8))
		tex, err := render3d.UploadTexture(nil, dev, img, render3d.TextureUpload{Label: "bench.tex"})
		if err != nil {
			b.Fatalf("UploadTexture: %v", err)
		}
		defer tex.Close()
		mesh, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
			Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}},
			Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}},
			UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}},
			Indices:   []uint32{0, 1, 2},
		}, render3d.MeshUpload{Label: "bench.mesh"})
		if err != nil {
			b.Fatalf("UploadMesh: %v", err)
		}
		defer mesh.Close()
		sky, err := render3d.NewSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
			Label:       "bench.sky",
			ColorFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			b.Fatalf("NewSkyboxPipeline: %v", err)
		}
		defer sky.Close()

		b.ReportAllocs()
		b.ResetTimer()
		var sink render3d.GPUResourceSummary
		for range b.N {
			sink = render3d.ResourceSummary()
		}
		if sink.TextureCount == 0 || sink.BufferCount == 0 || sink.PipelineCount == 0 {
			b.Fatalf("unexpected summary: %+v", sink)
		}
	})

	b.Run("WithLiveRawHandles", func(b *testing.B) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()
		defer cx.Dispose()

		camBuf, err := render3d.NewCameraBuffer(cx, dev)
		if err != nil {
			b.Fatalf("NewCameraBuffer: %v", err)
		}
		matLayout, err := render3d.MaterialBindGroupLayout(cx, dev)
		if err != nil {
			b.Fatalf("MaterialBindGroupLayout: %v", err)
		}
		if _, err := render3d.NewMaterialPipeline(cx, dev, camBuf.Layout(), matLayout, render3d.MaterialPipelineOptions{
			Label:       "bench.raw.pipe",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		}); err != nil {
			b.Fatalf("NewMaterialPipeline: %v", err)
		}
		grid := &render3d.FogVolumeDensityGrid{
			NX:      4,
			NY:      4,
			NZ:      4,
			Density: make([]float32, 4*4*4),
		}
		if _, err := render3d.UploadFogVolumeDensityTexture(cx, dev, "bench.raw.density", grid, false); err != nil {
			b.Fatalf("UploadFogVolumeDensityTexture: %v", err)
		}

		b.ReportAllocs()
		b.ResetTimer()
		var sink render3d.GPUResourceSummary
		for range b.N {
			sink = render3d.ResourceSummary()
		}
		if sink.TextureCount == 0 || sink.BufferCount == 0 || sink.PipelineCount == 0 {
			b.Fatalf("unexpected summary with raw handles: %+v", sink)
		}
	})
}

func TestUploaderResourceTrackingMeshAndTexture(t *testing.T) {
	meshData := render3d.Mesh{
		Positions: []math3d.Vec3{{}, {X: 1}, {Y: 1}, {X: 1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {Y: 1}, {X: 1, Y: 1}},
		Indices:   []uint32{0, 1, 2, 2, 1, 3},
	}
	texImg := image.NewRGBA(image.Rect(0, 0, 16, 16))

	t.Run("CompleteAndCallerClose", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		up := render3d.NewUploader(nil, dev, render3d.UploaderOptions{
			BytesPerFrame: 64 * 1024,
			Workers:       1,
		})

		var gotMesh *render3d.GPUMesh
		var gotTex *render3d.GPUTexture
		hMesh := up.QueueMesh(context.Background(), render3d.PriorityNormal, func(context.Context) (render3d.Mesh, error) {
			return meshData, nil
		}, func(m *render3d.GPUMesh, err error) {
			if err != nil {
				t.Errorf("QueueMesh ready err: %v", err)
			}
			gotMesh = m
		}, render3d.MeshUpload{Label: "streamed.mesh"})

		hTex := up.QueueTexture(context.Background(), render3d.PriorityNormal, func(context.Context) (image.Image, error) {
			return texImg, nil
		}, func(gt *render3d.GPUTexture, err error) {
			if err != nil {
				t.Errorf("QueueTexture ready err: %v", err)
			}
			gotTex = gt
		}, render3d.TextureUpload{Label: "streamed.tex", Mipmaps: true})

		for hMesh.State() != render3d.UploadReady || hTex.State() != render3d.UploadReady {
			up.Step()
		}
		if gotMesh == nil || gotTex == nil {
			t.Fatalf("expected delivered mesh (%v) and texture (%v)", gotMesh, gotTex)
		}

		mid := render3d.ResourceSummary()
		if mid.BufferCount-base.BufferCount != 2 || mid.BufferBytes-base.BufferBytes != gotMesh.ByteSize() {
			t.Fatalf("mesh tracking delta = (%d bufs, %d B), want (2, %d)",
				mid.BufferCount-base.BufferCount, mid.BufferBytes-base.BufferBytes, gotMesh.ByteSize())
		}
		if mid.TextureCount-base.TextureCount != 1 || mid.TextureBytes-base.TextureBytes != gotTex.ByteSize() {
			t.Fatalf("texture tracking delta = (%d tex, %d B), want (1, %d)",
				mid.TextureCount-base.TextureCount, mid.TextureBytes-base.TextureBytes, gotTex.ByteSize())
		}

		// Closing the uploader must NOT untrack caller-owned delivered resources.
		_ = up.Close()
		afterUpClose := render3d.ResourceSummary()
		if afterUpClose != mid {
			t.Fatalf("Uploader.Close altered delivered resource tracking: got %+v, want %+v", afterUpClose, mid)
		}

		// Caller closing delivered resources returns to exact baseline.
		_ = gotMesh.Close()
		_ = gotMesh.Close()
		_ = gotTex.Close()
		_ = gotTex.Close()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after caller Close = %+v, want baseline %+v", after, base)
		}
	})

	t.Run("CancelPartialAndCloseUploader", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		// Small per-frame budget ensures both jobs allocate GPU resources and pause mid-upload.
		up := render3d.NewUploader(nil, dev, render3d.UploaderOptions{
			BytesPerFrame: 16,
			ChunkBytes:    16,
			Workers:       1,
		})

		hMesh := up.QueueMesh(context.Background(), render3d.PriorityHigh, func(context.Context) (render3d.Mesh, error) {
			return meshData, nil
		}, nil, render3d.MeshUpload{Label: "partial.mesh"})

		// Wait for mesh decode to reach upload state, then allocate its buffers.
		for hMesh.State() != render3d.UploadUploading {
			up.Step()
		}
		duringMesh := render3d.ResourceSummary()
		if duringMesh.BufferCount-base.BufferCount != 2 {
			t.Fatalf("partially uploaded mesh BufferCount delta = %d, want 2", duringMesh.BufferCount-base.BufferCount)
		}

		// Cancel partially uploaded mesh and step once to release partial GPU buffers.
		hMesh.Cancel()
		up.Step()
		<-hMesh.Done()
		if afterCancel := render3d.ResourceSummary(); afterCancel != base {
			t.Fatalf("after canceling partial mesh = %+v, want baseline %+v", afterCancel, base)
		}

		// Now start a partial texture upload and abort it via Uploader.Close().
		hTex := up.QueueTexture(context.Background(), render3d.PriorityNormal, func(context.Context) (image.Image, error) {
			return texImg, nil
		}, nil, render3d.TextureUpload{Label: "partial.tex", Mipmaps: true})
		for hTex.State() != render3d.UploadUploading {
			up.Step()
		}
		duringTex := render3d.ResourceSummary()
		if duringTex.TextureCount-base.TextureCount != 1 {
			t.Fatalf("partially uploaded texture TextureCount delta = %d, want 1", duringTex.TextureCount-base.TextureCount)
		}

		_ = up.Close()
		<-hTex.Done()
		if afterClose := render3d.ResourceSummary(); afterClose != base {
			t.Fatalf("after Uploader.Close aborting partial texture = %+v, want baseline %+v", afterClose, base)
		}
	})

	t.Run("ScopeDisposal", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()

		up := render3d.NewUploader(cx, dev, render3d.UploaderOptions{BytesPerFrame: 64 * 1024, Workers: 1})
		hMesh := up.QueueMesh(context.Background(), render3d.PriorityNormal, func(context.Context) (render3d.Mesh, error) {
			return meshData, nil
		}, nil, render3d.MeshUpload{Label: "scoped.mesh"})
		hTex := up.QueueTexture(context.Background(), render3d.PriorityNormal, func(context.Context) (image.Image, error) {
			return texImg, nil
		}, nil, render3d.TextureUpload{Label: "scoped.tex"})
		for hMesh.State() != render3d.UploadReady || hTex.State() != render3d.UploadReady {
			up.Step()
		}
		if mid := render3d.ResourceSummary(); mid.BufferCount <= base.BufferCount || mid.TextureCount <= base.TextureCount {
			t.Fatalf("expected tracked mesh + texture before dispose, got %+v (base %+v)", mid, base)
		}

		cx.Dispose()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after scope Dispose = %+v, want baseline %+v", after, base)
		}
	})
}

func TestMSAATargetResourceTracking(t *testing.T) {
	t.Run("CreateResizeClose", func(t *testing.T) {
		sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, Features: &gpu.Features{MSAA4x: true}})
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		target, err := render3d.NewMSAATarget(nil, dev, render3d.MSAATargetDesc{
			Label:       "test.msaa4x",
			Width:       32,
			Height:      16,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
			SampleCount: 4,
		})
		if err != nil {
			t.Fatalf("NewMSAATarget: %v", err)
		}

		// 4x MSAA color (4x + 1x resolve = 5x) + 4x depth (4x) at 4 bytes/pixel each.
		wantInitial := uint64(32*16*4*5) + uint64(32*16*4*4)
		got := render3d.ResourceSummary()
		if got.TextureCount-base.TextureCount != 2 {
			t.Fatalf("MSAA TextureCount delta = %d, want 2", got.TextureCount-base.TextureCount)
		}
		if got.TextureBytes-base.TextureBytes != wantInitial {
			t.Fatalf("MSAA TextureBytes delta = %d, want %d", got.TextureBytes-base.TextureBytes, wantInitial)
		}

		// Resize larger, verify old attachments untracked and new size tracked.
		if err := target.Resize(64, 32); err != nil {
			t.Fatalf("Resize(64,32): %v", err)
		}
		wantGrown := uint64(64*32*4*5) + uint64(64*32*4*4)
		got = render3d.ResourceSummary()
		if got.TextureCount-base.TextureCount != 2 || got.TextureBytes-base.TextureBytes != wantGrown {
			t.Fatalf("after Resize(64,32): delta=(%d tex, %d B), want (2, %d)",
				got.TextureCount-base.TextureCount, got.TextureBytes-base.TextureBytes, wantGrown)
		}

		// No-op resize must not leak or duplicate.
		if err := target.Resize(64, 32); err != nil {
			t.Fatalf("Resize same: %v", err)
		}
		if got2 := render3d.ResourceSummary(); got2 != got {
			t.Fatalf("no-op Resize changed summary: %+v != %+v", got2, got)
		}

		// Resize smaller.
		if err := target.Resize(16, 16); err != nil {
			t.Fatalf("Resize(16,16): %v", err)
		}
		wantShrunk := uint64(16*16*4*5) + uint64(16*16*4*4)
		got = render3d.ResourceSummary()
		if got.TextureCount-base.TextureCount != 2 || got.TextureBytes-base.TextureBytes != wantShrunk {
			t.Fatalf("after Resize(16,16): delta=(%d tex, %d B), want (2, %d)",
				got.TextureCount-base.TextureCount, got.TextureBytes-base.TextureBytes, wantShrunk)
		}

		_ = target.Close()
		_ = target.Close()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after Close = %+v, want baseline %+v", after, base)
		}
	})

	t.Run("ScopeDisposal", func(t *testing.T) {
		sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{DepthFormat: gpu.FormatDepth24Plus, Features: &gpu.Features{MSAA4x: true}})
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()

		target, err := render3d.NewMSAATarget(cx, dev, render3d.MSAATargetDesc{
			Label:       "scoped.msaa",
			Width:       16,
			Height:      16,
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
			SampleCount: 4,
		})
		if err != nil {
			t.Fatalf("NewMSAATarget: %v", err)
		}
		if err := target.Resize(32, 32); err != nil {
			t.Fatalf("Resize: %v", err)
		}
		cx.Dispose()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after scope Dispose = %+v, want baseline %+v", after, base)
		}
	})
}

func TestDynamicResolutionTargetResourceTracking(t *testing.T) {
	t.Run("EnsureCapacityResizeClose", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		dyn, err := render3d.NewDynamicResolutionTarget(nil, dev, render3d.DynamicResolutionTargetOptions{
			Label:        "test.dynres",
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}

		// Before EnsureCapacity: quadVB + paramBuf (2 buffers), blit + sharpen (2 pipelines), 0 textures.
		afterNew := render3d.ResourceSummary()
		if afterNew.BufferCount-base.BufferCount != 2 || afterNew.PipelineCount-base.PipelineCount != 2 || afterNew.TextureCount != base.TextureCount {
			t.Fatalf("after NewDynamicResolutionTarget: got %+v (base %+v)", afterNew, base)
		}

		if err := dyn.EnsureCapacity(64, 32); err != nil {
			t.Fatalf("EnsureCapacity(64,32): %v", err)
		}
		afterAlloc := render3d.ResourceSummary()
		if afterAlloc.TextureCount-base.TextureCount != 2 || afterAlloc.TextureBytes-base.TextureBytes != dyn.ByteSize() {
			t.Fatalf("after EnsureCapacity(64,32): delta=(%d tex, %d B), want (2, %d)",
				afterAlloc.TextureCount-base.TextureCount, afterAlloc.TextureBytes-base.TextureBytes, dyn.ByteSize())
		}

		// Grow then shrink below half to trigger two reallocations.
		if err := dyn.EnsureCapacity(128, 64); err != nil {
			t.Fatalf("EnsureCapacity(128,64): %v", err)
		}
		afterGrow := render3d.ResourceSummary()
		if afterGrow.TextureCount-base.TextureCount != 2 || afterGrow.TextureBytes-base.TextureBytes != dyn.ByteSize() {
			t.Fatalf("after grow: delta=(%d tex, %d B), want (2, %d)",
				afterGrow.TextureCount-base.TextureCount, afterGrow.TextureBytes-base.TextureBytes, dyn.ByteSize())
		}

		if err := dyn.EnsureCapacity(32, 16); err != nil {
			t.Fatalf("EnsureCapacity(32,16): %v", err)
		}
		afterShrink := render3d.ResourceSummary()
		if afterShrink.TextureCount-base.TextureCount != 2 || afterShrink.TextureBytes-base.TextureBytes != dyn.ByteSize() {
			t.Fatalf("after shrink: delta=(%d tex, %d B), want (2, %d)",
				afterShrink.TextureCount-base.TextureCount, afterShrink.TextureBytes-base.TextureBytes, dyn.ByteSize())
		}

		_ = dyn.Close()
		_ = dyn.Close()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after Close = %+v, want baseline %+v", after, base)
		}
	})

	t.Run("ScopeDisposal", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()

		dyn, err := render3d.NewDynamicResolutionTarget(cx, dev, render3d.DynamicResolutionTargetOptions{
			Label:        "scoped.dynres",
			ColorFormat:  gpu.FormatRGBA8Unorm,
			DepthFormat:  gpu.FormatDepth24Plus,
			OutputFormat: gpu.FormatRGBA8Unorm,
		})
		if err != nil {
			t.Fatalf("NewDynamicResolutionTarget: %v", err)
		}
		if err := dyn.EnsureCapacity(48, 48); err != nil {
			t.Fatalf("EnsureCapacity: %v", err)
		}
		if err := dyn.EnsureCapacity(96, 96); err != nil {
			t.Fatalf("EnsureCapacity grow: %v", err)
		}

		cx.Dispose()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after scope Dispose = %+v, want baseline %+v", after, base)
		}
	})
}

func TestCustomMaterialResourceTracking(t *testing.T) {
	const kageSrc = `
var Tint vec4
var Gain float

func Surface(uv vec2) vec4 {
	return image0At(uv) * Tint * Gain
}
`
	desc := render3d.CustomShaderDesc{
		Label:    "test.custom.track",
		Language: render3d.ShaderKage,
		Source:   kageSrc,
		Params: []render3d.ShaderParamDesc{
			{Name: "Tint", Kind: render3d.ParamColor},
			{Name: "Gain", Kind: render3d.ParamFloat, Default: float32(1)},
			{Name: "Albedo", Kind: render3d.ParamTexture},
		},
		ColorFormat: gpu.FormatRGBA8Unorm,
	}

	t.Run("Close", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		mat, err := render3d.NewCustomMaterial(nil, dev, desc)
		if err != nil {
			t.Fatalf("NewCustomMaterial: %v", err)
		}

		got := render3d.ResourceSummary()
		if got.BufferCount-base.BufferCount != 1 || got.BufferBytes-base.BufferBytes != uint64(mat.UniformSize()) {
			t.Fatalf("CustomMaterial buffer delta = (%d, %d B), want (1, %d)",
				got.BufferCount-base.BufferCount, got.BufferBytes-base.BufferBytes, mat.UniformSize())
		}
		if got.TextureCount-base.TextureCount != 1 {
			t.Fatalf("CustomMaterial fallback texture delta = %d, want 1", got.TextureCount-base.TextureCount)
		}
		if got.PipelineCount-base.PipelineCount != 1 {
			t.Fatalf("CustomMaterial pipeline delta = %d, want 1", got.PipelineCount-base.PipelineCount)
		}
		if (got.TextureBytes-base.TextureBytes)+(got.BufferBytes-base.BufferBytes) != mat.ByteSize() {
			t.Fatalf("CustomMaterial total bytes delta = %d, want mat.ByteSize() = %d",
				(got.TextureBytes-base.TextureBytes)+(got.BufferBytes-base.BufferBytes), mat.ByteSize())
		}

		_ = mat.Close()
		_ = mat.Close()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after Close = %+v, want baseline %+v", after, base)
		}
	})

	t.Run("ScopeDisposal", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()

		if _, err := render3d.NewCustomMaterial(cx, dev, desc); err != nil {
			t.Fatalf("NewCustomMaterial: %v", err)
		}
		cx.Dispose()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after scope Dispose = %+v, want baseline %+v", after, base)
		}
	})
}

func TestUploadFogVolumeDensityTextureResourceTracking(t *testing.T) {
	grid := &render3d.FogVolumeDensityGrid{
		NX:      8,
		NY:      6,
		NZ:      4,
		Density: make([]float32, 8*6*4),
	}
	wantBytes := uint64(8 * 6 * 4 * 8) // FormatRGBA16Float = 8 bytes/voxel

	t.Run("ScopeDisposal", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()

		tex, err := render3d.UploadFogVolumeDensityTexture(cx, dev, "scoped.density", grid, false)
		if err != nil {
			t.Fatalf("UploadFogVolumeDensityTexture: %v", err)
		}
		got := render3d.ResourceSummary()
		if got.TextureCount-base.TextureCount != 1 || got.TextureBytes-base.TextureBytes != wantBytes {
			t.Fatalf("density 3D texture delta = (%d tex, %d B), want (1, %d)",
				got.TextureCount-base.TextureCount, got.TextureBytes-base.TextureBytes, wantBytes)
		}
		if fromList := render3d.ResourceSummaryFromList(render3d.Resources()); fromList != got {
			t.Fatalf("Resources() summary %+v != ResourceSummary() %+v", fromList, got)
		}
		_ = tex.Close()
		cx.Dispose()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after scope Dispose = %+v, want baseline %+v", after, base)
		}
		if afterList := render3d.ResourceSummaryFromList(render3d.Resources()); afterList != base {
			t.Fatalf("after scope Dispose Resources() summary = %+v, want baseline %+v", afterList, base)
		}
	})

	t.Run("CloseWithoutScope", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		tex, err := render3d.UploadFogVolumeDensityTexture(nil, dev, "unscoped.density", grid, false)
		if err != nil {
			t.Fatalf("UploadFogVolumeDensityTexture: %v", err)
		}
		if got := render3d.ResourceSummary(); got.TextureCount-base.TextureCount != 1 || got.TextureBytes-base.TextureBytes != wantBytes {
			t.Fatalf("density 3D texture delta = (%d tex, %d B), want (1, %d)", got.TextureCount-base.TextureCount, got.TextureBytes-base.TextureBytes, wantBytes)
		}
		if err := render3d.CloseFogVolumeDensityTexture(tex); err != nil {
			t.Fatalf("CloseFogVolumeDensityTexture: %v", err)
		}
		if err := render3d.CloseFogVolumeDensityTexture(tex); err != nil {
			t.Fatalf("second CloseFogVolumeDensityTexture: %v", err)
		}
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after CloseFogVolumeDensityTexture = %+v, want baseline %+v", after, base)
		}
		if tex.Valid() {
			t.Fatal("texture still valid after CloseFogVolumeDensityTexture")
		}
	})

	t.Run("ConcurrentCloseAndSummaryRace", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth32Float)
		defer sr.Close()
		dev := sr.Device()

		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()
		defer cx.Dispose()

		stop := make(chan struct{})
		var wg sync.WaitGroup
		for range 4 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for {
					select {
					case <-stop:
						return
					default:
						_ = render3d.ResourceSummary()
						_, _ = render3d.ResourceTotals()
						_ = render3d.Resources()
					}
				}
			}()
		}

		for range 32 {
			tex, err := render3d.UploadFogVolumeDensityTexture(cx, dev, "race.density", grid, false)
			if err != nil {
				close(stop)
				wg.Wait()
				t.Fatalf("UploadFogVolumeDensityTexture: %v", err)
			}
			_ = tex.Close()
		}

		close(stop)
		wg.Wait()
	})
}

func TestTerrainMaterialResourceTracking(t *testing.T) {
	terrainMat := render3d.TerrainMaterial{
		LayerTextureSize: 8,
		Layers: []render3d.TerrainLayer{
			render3d.DefaultTerrainLayer("grass"),
			render3d.DefaultTerrainLayer("rock"),
			render3d.DefaultTerrainLayer("snow"),
		},
	}

	t.Run("CloseWithMipmapsAndPipeline", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		pipeScope := root.Child()

		camBuf, err := render3d.NewCameraBuffer(nil, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		baseAfterEnv := render3d.ResourceSummary()

		tm, err := render3d.NewGPUTerrainMaterial(nil, dev, terrainMat, render3d.TerrainMaterialUpload{
			Label:   "test.terrain.track",
			Mipmaps: true,
		})
		if err != nil {
			t.Fatalf("NewGPUTerrainMaterial: %v", err)
		}
		pipe, err := render3d.NewTerrainMaterialPipeline(pipeScope, dev, camBuf.Layout(), lightBuf.Layout(), tm.Layout(), render3d.TerrainPipelineOptions{
			Label:       "test.terrain.pipe",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewTerrainMaterialPipeline: %v", err)
		}

		got := render3d.ResourceSummary()
		// 2 splat + 2 macro + 3 2D array textures = 7 textures; 1 uniform buffer; 1 pipeline.
		if got.TextureCount-baseAfterEnv.TextureCount != 7 {
			t.Fatalf("terrain TextureCount delta = %d, want 7", got.TextureCount-baseAfterEnv.TextureCount)
		}
		if got.BufferCount-baseAfterEnv.BufferCount != 1 {
			t.Fatalf("terrain BufferCount delta = %d, want 1", got.BufferCount-baseAfterEnv.BufferCount)
		}
		if got.PipelineCount-baseAfterEnv.PipelineCount != 1 {
			t.Fatalf("terrain PipelineCount delta = %d, want 1", got.PipelineCount-baseAfterEnv.PipelineCount)
		}
		totalDelta := (got.TextureBytes - baseAfterEnv.TextureBytes) + (got.BufferBytes - baseAfterEnv.BufferBytes)
		if totalDelta != tm.ByteSize() {
			t.Fatalf("terrain bytes delta = %d, want tm.ByteSize() = %d", totalDelta, tm.ByteSize())
		}

		_ = pipe.Close()
		_ = pipe.Close()
		pipeScope.Dispose()
		_ = tm.Close()
		_ = tm.Close()
		_ = lightBuf.Close()
		_ = camBuf.Close()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after Close = %+v, want baseline %+v", after, base)
		}
	})

	t.Run("ScopeDisposal", func(t *testing.T) {
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		base := render3d.ResourceSummary()
		root := core.NewRoot(core.RootOptions{})
		defer root.Dispose()
		cx := root.Child()

		camBuf, err := render3d.NewCameraBuffer(cx, dev)
		if err != nil {
			t.Fatalf("NewCameraBuffer: %v", err)
		}
		lightBuf, err := render3d.NewLightBuffer(cx, dev, render3d.LightRig{}, render3d.LightBufferOptions{})
		if err != nil {
			t.Fatalf("NewLightBuffer: %v", err)
		}
		tm, err := render3d.NewGPUTerrainMaterial(cx, dev, terrainMat, render3d.TerrainMaterialUpload{
			Label:   "scoped.terrain",
			Mipmaps: true,
		})
		if err != nil {
			t.Fatalf("NewGPUTerrainMaterial: %v", err)
		}
		if _, err := render3d.NewTerrainMaterialPipeline(cx, dev, camBuf.Layout(), lightBuf.Layout(), tm.Layout(), render3d.TerrainPipelineOptions{
			Label:       "scoped.terrain.pipe",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		}); err != nil {
			t.Fatalf("NewTerrainMaterialPipeline: %v", err)
		}

		cx.Dispose()
		if after := render3d.ResourceSummary(); after != base {
			t.Fatalf("after scope Dispose = %+v, want baseline %+v", after, base)
		}
	})
}
