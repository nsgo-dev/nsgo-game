package render3d

import (
	"fmt"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestTrackedResourceSetOverflowAndRelease(t *testing.T) {
	base := ResourceSummary()

	var set trackedResourceSet
	const count = 20 // exceeds inline 12-slot capacity
	const bytesEach = 1024
	for i := range count {
		set.add(nil, GPUResource{
			Label: fmt.Sprintf("overflow_buf_%d", i),
			Kind:  GPUResourceBuffer,
			Bytes: bytesEach,
			Owner: "test",
		})
	}
	set.addPipeline(nil, "overflow_pipe", "test")

	got := ResourceSummary()
	if got.TextureBytes != base.TextureBytes ||
		got.BufferBytes-base.BufferBytes != count*bytesEach ||
		got.BufferCount-base.BufferCount != count ||
		got.PipelineCount-base.PipelineCount != 1 {
		t.Fatalf("after adding %d buffers + 1 pipeline: got %+v, base %+v", count, got, base)
	}

	set.release()
	set.release() // idempotent double-release

	after := ResourceSummary()
	if after != base {
		t.Fatalf("after release: got %+v, want baseline %+v (leaked overflow IDs)", after, base)
	}
}

func TestResourceSummaryConcurrentStress(t *testing.T) {
	base := ResourceSummary()

	const workers = 8
	const iters = 100
	var wg sync.WaitGroup
	for w := range workers {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for i := range iters {
				texID := trackGPUResource(nil, GPUResource{
					Label:  fmt.Sprintf("conc_tex_%d_%d", worker, i),
					Kind:   GPUResourceTexture,
					Bytes:  256,
					Format: "rgba8unorm",
					Owner:  "conc",
				})
				bufID := trackGPUResource(nil, GPUResource{
					Label: fmt.Sprintf("conc_buf_%d_%d", worker, i),
					Kind:  GPUResourceBuffer,
					Bytes: 128,
					Owner: "conc",
				})
				pipeID := trackGPUPipeline(nil, fmt.Sprintf("conc_pipe_%d_%d", worker, i), "conc")

				updateGPUResource(bufID, GPUResource{
					Label: fmt.Sprintf("conc_buf_%d_%d", worker, i),
					Kind:  GPUResourceBuffer,
					Bytes: 512,
					Owner: "conc",
				})

				_ = ResourceSummary()
				_, _ = ResourceTotals()
				if i%10 == 0 {
					_ = Resources()
				}

				untrackGPUResource(texID)
				untrackGPUResource(bufID)
				untrackGPUResource(pipeID)
				// Double-untrack must be idempotent under concurrency.
				untrackGPUResource(pipeID)
			}
		}(w)
	}
	wg.Wait()

	after := ResourceSummary()
	if after != base {
		t.Fatalf("after concurrent stress: got %+v, want baseline %+v", after, base)
	}
	if fromList := ResourceSummaryFromList(Resources()); fromList != base {
		t.Fatalf("after concurrent stress Resources() summary = %+v, want baseline %+v", fromList, base)
	}
}

func TestUpdateGPUResourceSameKindNeverDipsCount(t *testing.T) {
	base := ResourceSummary()
	id := trackGPUResource(nil, GPUResource{
		Label: "resize_buf",
		Kind:  GPUResourceBuffer,
		Bytes: 128,
		Owner: "test",
	})
	defer untrackGPUResource(id)

	wantMinCount := base.BufferCount + 1
	stop := make(chan struct{})
	dipped := make(chan int, 1)
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				if got := ResourceSummary().BufferCount; got < wantMinCount {
					select {
					case dipped <- got:
					default:
					}
					return
				}
			}
		}
	}()

	for i := range 2000 {
		sz := uint64(128)
		if i%2 == 1 {
			sz = 1024
		}
		updateGPUResource(id, GPUResource{
			Label: "resize_buf",
			Kind:  GPUResourceBuffer,
			Bytes: sz,
			Owner: "test",
		})
	}
	close(stop)
	wg.Wait()

	select {
	case got := <-dipped:
		t.Fatalf("concurrent ResourceSummary().BufferCount dipped to %d, want >= %d during same-kind update", got, wantMinCount)
	default:
	}

	got := ResourceSummary()
	if got.BufferCount != wantMinCount || got.BufferBytes != base.BufferBytes+1024 {
		t.Fatalf("after same-kind updates: got %+v, want count=%d bytes=%d", got, wantMinCount, base.BufferBytes+1024)
	}
}

func TestPost3DPipelineRebuildsKeepCountConstant(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	cx := root.Child()

	base := ResourceSummary()

	bloom, err := NewBloomPass(cx, dev, BloomPassOptions{
		Label:        "test.bloom",
		Width:        32,
		Height:       32,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       DefaultBloomConfig(),
		Retained:     true,
	})
	if err != nil {
		t.Fatalf("NewBloomPass: %v", err)
	}
	bloomShaders, err := getPostBloomShaders()
	if err != nil {
		t.Fatalf("getPostBloomShaders: %v", err)
	}
	afterBloom := ResourceSummary()
	// extract + blur + comp + comp.out = 4 pipelines
	if afterBloom.PipelineCount-base.PipelineCount != 4 {
		t.Fatalf("BloomPass initial PipelineCount delta = %d, want 4", afterBloom.PipelineCount-base.PipelineCount)
	}
	for range 4 {
		if err := bloom.buildPipelines(dev, bloomShaders); err != nil {
			t.Fatalf("BloomPass.buildPipelines rebuild: %v", err)
		}
		if cur := ResourceSummary(); cur.PipelineCount != afterBloom.PipelineCount {
			t.Fatalf("BloomPass rebuild PipelineCount = %d, want %d", cur.PipelineCount, afterBloom.PipelineCount)
		}
	}

	ssao, err := NewSSAOPass(cx, dev, SSAOPassOptions{
		Label:        "test.ssao",
		Width:        32,
		Height:       32,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       DefaultSSAOConfig(),
		Retained:     true,
	})
	if err != nil {
		t.Fatalf("NewSSAOPass: %v", err)
	}
	ssaoShaders, err := getPostSSAOShaders()
	if err != nil {
		t.Fatalf("getPostSSAOShaders: %v", err)
	}
	afterSSAO := ResourceSummary()
	if afterSSAO.PipelineCount-afterBloom.PipelineCount != 4 {
		t.Fatalf("SSAOPass initial PipelineCount delta = %d, want 4", afterSSAO.PipelineCount-afterBloom.PipelineCount)
	}
	for range 3 {
		if err := ssao.buildPipelines(dev, ssaoShaders); err != nil {
			t.Fatalf("SSAOPass.buildPipelines rebuild: %v", err)
		}
		if cur := ResourceSummary(); cur.PipelineCount != afterSSAO.PipelineCount {
			t.Fatalf("SSAOPass rebuild PipelineCount = %d, want %d", cur.PipelineCount, afterSSAO.PipelineCount)
		}
	}

	dof, err := NewDepthOfFieldPass(cx, dev, DepthOfFieldPassOptions{
		Label:        "test.dof",
		Width:        32,
		Height:       32,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Config:       DefaultDepthOfFieldConfig(),
		Retained:     true,
	})
	if err != nil {
		t.Fatalf("NewDepthOfFieldPass: %v", err)
	}
	dofShaders, err := getPostDoFShaders()
	if err != nil {
		t.Fatalf("getPostDoFShaders: %v", err)
	}
	afterDoF := ResourceSummary()
	if afterDoF.PipelineCount-afterSSAO.PipelineCount != 3 {
		t.Fatalf("DepthOfFieldPass initial PipelineCount delta = %d, want 3", afterDoF.PipelineCount-afterSSAO.PipelineCount)
	}
	for range 3 {
		if err := dof.buildPipelines(dev, dofShaders); err != nil {
			t.Fatalf("DepthOfFieldPass.buildPipelines rebuild: %v", err)
		}
		if cur := ResourceSummary(); cur.PipelineCount != afterDoF.PipelineCount {
			t.Fatalf("DepthOfFieldPass rebuild PipelineCount = %d, want %d", cur.PipelineCount, afterDoF.PipelineCount)
		}
	}

	stack, err := NewPostStack3D(cx, dev, PostStack3DOptions{
		Label:        "test.stack",
		Width:        32,
		Height:       32,
		ColorFormat:  gpu.FormatRGBA16Float,
		OutputFormat: gpu.FormatRGBA8Unorm,
		Retained:     true,
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	blitShaders, err := getPostBlitShaders()
	if err != nil {
		t.Fatalf("getPostBlitShaders: %v", err)
	}
	afterStack := ResourceSummary()
	// PostStack3D owns internal Bloom (4) + SSAO (4) + DoF (3) + blit/blit.out (2) = 13 pipelines.
	if afterStack.PipelineCount-afterDoF.PipelineCount != 13 {
		t.Fatalf("PostStack3D initial PipelineCount delta = %d, want 13", afterStack.PipelineCount-afterDoF.PipelineCount)
	}
	for range 3 {
		if err := stack.buildPipelines(dev, blitShaders); err != nil {
			t.Fatalf("PostStack3D.buildPipelines rebuild: %v", err)
		}
		if cur := ResourceSummary(); cur.PipelineCount != afterStack.PipelineCount {
			t.Fatalf("PostStack3D rebuild PipelineCount = %d, want %d", cur.PipelineCount, afterStack.PipelineCount)
		}
	}

	_ = stack.Close()
	_ = dof.Close()
	_ = ssao.Close()
	_ = bloom.Close()
	if afterClose := ResourceSummary(); afterClose != base {
		t.Fatalf("after Close = %+v, want baseline %+v", afterClose, base)
	}

	// Verify scope disposal also restores baseline cleanly without explicit Close().
	if _, err := NewBloomPass(cx, dev, BloomPassOptions{
		Label:       "scoped.bloom",
		Width:       16,
		Height:      16,
		ColorFormat: gpu.FormatRGBA8Unorm,
		Config:      DefaultBloomConfig(),
	}); err != nil {
		t.Fatalf("scoped NewBloomPass: %v", err)
	}
	cx.Dispose()
	if afterDispose := ResourceSummary(); afterDispose != base {
		t.Fatalf("after scope Dispose = %+v, want baseline %+v", afterDispose, base)
	}
}
