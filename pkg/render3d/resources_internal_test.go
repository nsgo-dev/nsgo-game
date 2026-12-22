package render3d

import (
	"fmt"
	"sync"
	"testing"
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
