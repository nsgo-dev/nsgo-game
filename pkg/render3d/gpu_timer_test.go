package render3d_test

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestGPUTimerUnsupportedAndNilSafety(t *testing.T) {
	// Nil device fails cleanly.
	if _, err := render3d.NewGPUTimer(nil, nil); err == nil {
		t.Fatal("NewGPUTimer(nil, nil) expected error, got nil")
	}

	// Device without timestamp query capability returns gpu.ErrUnsupported.
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{TimestampQueries: false}})
	dev := sr.Device()
	if dev.Capabilities().TimestampQueries {
		t.Fatal("expected software renderer without TimestampQueries")
	}
	timer, err := render3d.NewGPUTimer(nil, dev)
	if !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("NewGPUTimer err = %v, want gpu.ErrUnsupported", err)
	}
	if timer != nil {
		t.Fatalf("expected nil timer on unsupported device, got %+v", timer)
	}

	// Nil timer is safe on every method.
	if timer.Supported() {
		t.Error("nil timer Supported() = true, want false")
	}
	if q := timer.Pass("shadows"); q != nil {
		t.Errorf("nil timer Pass() = %v, want nil", q)
	}
	timer.BeginFrame()
	if last := timer.Last(); len(last) != 0 {
		t.Errorf("nil timer Last() = %+v, want empty", last)
	}
	if dur := timer.TotalDuration(); dur != 0 {
		t.Errorf("nil timer TotalDuration() = %v, want 0", dur)
	}
	if ms := timer.TotalMs(); ms != 0 {
		t.Errorf("nil timer TotalMs() = %v, want 0", ms)
	}
	timer.Reset()
	if err := timer.Close(); err != nil {
		t.Errorf("nil timer Close() = %v, want nil", err)
	}
}

func TestGPUTimerLabelBookkeepingAndAggregation(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	dev := sr.Device()

	timer, err := render3d.NewGPUTimer(nil, dev)
	if err != nil {
		t.Fatalf("NewGPUTimer: %v", err)
	}
	defer func() { _ = timer.Close() }()

	if !timer.Supported() {
		t.Fatal("expected timer.Supported() == true on default SoftwareRenderer")
	}

	runFrame := func(includeTransparent bool) []render3d.PassTime {
		timer.BeginFrame()
		frame := dev.BeginFrame(time.Now())

		// Two passes sharing the "shadows" label must aggregate into one entry.
		pS1 := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("shadows")})
		pS1.ClearColor(core.RGB(0x111111))
		pS1.End()

		pS2 := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("shadows")})
		pS2.ClearColor(core.RGB(0x222222))
		pS2.End()

		pSky := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("sky")})
		pSky.ClearColor(core.RGB(0x334455))
		pSky.End()

		pOp := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("opaque")})
		pOp.ClearColor(core.RGB(0x667788))
		pOp.End()

		if includeTransparent {
			pTr := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("transparent")})
			pTr.ClearColor(core.RGB(0x99AABB))
			pTr.End()
		}

		frame.Submit()
		return append([]render3d.PassTime(nil), timer.Last()...)
	}

	f1 := runFrame(true)
	want1 := []string{"shadows", "sky", "opaque", "transparent"}
	if len(f1) != len(want1) {
		t.Fatalf("frame 1 passes len = %d (%+v), want %d", len(f1), f1, len(want1))
	}
	var sum1 time.Duration
	for i, w := range want1 {
		if f1[i].Label != w {
			t.Errorf("frame 1 pass[%d].Label = %q, want %q", i, f1[i].Label, w)
		}
		if f1[i].Frame != 1 {
			t.Errorf("frame 1 pass[%d].Frame = %d, want 1", i, f1[i].Frame)
		}
		if f1[i].Duration < 0 {
			t.Errorf("frame 1 pass[%d].Duration = %v, want >= 0", i, f1[i].Duration)
		}
		sum1 += f1[i].Duration
	}
	if timer.TotalDuration() != sum1 {
		t.Errorf("TotalDuration() = %v, want sum %v", timer.TotalDuration(), sum1)
	}

	// Calling Last() again before submitting another frame is idempotent.
	again := timer.Last()
	if len(again) != len(f1) || again[0].Frame != 1 {
		t.Fatalf("second Last() returned %+v, want frame 1 results", again)
	}

	// Frame 2 omits "transparent"; only the active passes appear and frame increments.
	f2 := runFrame(false)
	want2 := []string{"shadows", "sky", "opaque"}
	if len(f2) != len(want2) {
		t.Fatalf("frame 2 passes len = %d (%+v), want %d", len(f2), f2, len(want2))
	}
	for i, w := range want2 {
		if f2[i].Label != w || f2[i].Frame != 2 {
			t.Errorf("frame 2 pass[%d] = %+v, want label=%q frame=2", i, f2[i], w)
		}
	}

	// Reset clears results; Close makes Pass return nil cleanly.
	timer.Reset()
	if got := timer.Last(); len(got) != 0 {
		t.Errorf("after Reset Last() = %+v, want empty", got)
	}
	if err := timer.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if timer.Supported() || timer.Pass("opaque") != nil {
		t.Error("closed timer should report Supported()==false and Pass()==nil")
	}
}

func TestGPUTimerZeroAllocsSteadyState(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	dev := sr.Device()

	timer, err := render3d.NewGPUTimer(nil, dev)
	if err != nil {
		t.Fatalf("NewGPUTimer: %v", err)
	}
	defer func() { _ = timer.Close() }()

	// Warm up all labels and occurrence slots.
	for range 3 {
		timer.BeginFrame()
		frame := dev.BeginFrame(time.Now())
		p1 := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("shadows")})
		p1.ClearColor(core.RGB(0x101010))
		p1.End()
		p2 := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("shadows")})
		p2.ClearColor(core.RGB(0x202020))
		p2.End()
		p3 := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("opaque")})
		p3.ClearColor(core.RGB(0x303030))
		p3.End()
		frame.Submit()
		_ = timer.Last()
	}

	// Measure strictly the timer's steady-state per-frame operations.
	// Note: frame.Submit() itself allocates inside NSGo's software renderer, so
	// we measure BeginFrame + Pass + Last + TotalDuration in steady state and
	// verify zero allocations from GPUTimer itself.
	var lastLen int
	allocs := testing.AllocsPerRun(50, func() {
		timer.BeginFrame()
		_ = timer.Pass("shadows")
		_ = timer.Pass("shadows")
		_ = timer.Pass("opaque")
		lastLen = len(timer.Last())
		_ = timer.TotalDuration()
	})
	if allocs != 0 {
		t.Fatalf("GPUTimer steady-state allocs/frame = %.1f, want 0 (lastLen=%d)", allocs, lastLen)
	}
}

func TestGPUTimerPostStack3DPasses(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	dev := sr.Device()

	timer, err := render3d.NewGPUTimer(nil, dev)
	if err != nil {
		t.Fatalf("NewGPUTimer: %v", err)
	}
	defer func() { _ = timer.Close() }()

	stack, err := render3d.NewPostStack3D(nil, dev, render3d.PostStack3DOptions{
		Width:       32,
		Height:      32,
		EnableBloom: true,
	})
	if err != nil {
		t.Fatalf("NewPostStack3D: %v", err)
	}
	defer func() { _ = stack.Close() }()

	stack.SetGPUTimer(timer)
	if stack.GPUTimer() != timer {
		t.Fatal("PostStack3D.GPUTimer() did not return attached timer")
	}

	timer.BeginFrame()
	frame := dev.BeginFrame(time.Now())
	scenePass := frame.BeginRenderPass(gpu.RenderPassDesc{
		Label:          "scene",
		TimestampQuery: timer.Pass("opaque"),
		ColorAttachments: []gpu.ColorAttachment{{
			Texture:    stack.SceneTarget().Color,
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x203040),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			Texture:      stack.SceneTarget().Depth,
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1,
		},
	})
	scenePass.End()
	if err := stack.ApplyScene(dev, frame, nil); err != nil {
		t.Fatalf("ApplyScene: %v", err)
	}
	frame.Submit()

	passes := timer.Last()
	if len(passes) != 2 {
		t.Fatalf("PostStack3D passes = %+v, want [opaque post.bloom]", passes)
	}
	if passes[0].Label != "opaque" || passes[1].Label != "post.bloom" {
		t.Fatalf("unexpected pass labels: %+v", passes)
	}
}

func TestGPUTimerDesktopNonZeroPassTimes(t *testing.T) {
	var (
		timer      *render3d.GPUTimer
		gotPasses  []render3d.PassTime
		gotTotal   time.Duration
		supported  bool
		frameCount int
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "gpu-timer-view",
			Style:  core.Style{Width: core.Pt(512), Height: core.Pt(512)},
			OnReady: func(dev *gpu.Device) {
				supported = dev.Capabilities().TimestampQueries
				if !supported {
					return
				}
				var err error
				timer, err = render3d.NewGPUTimer(cx, dev)
				if err != nil {
					t.Errorf("NewGPUTimer: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if timer == nil {
					p := frame.BeginRenderPass(gpu.RenderPassDesc{})
					p.ClearColor(core.RGB(0x102030))
					p.End()
					frame.Submit()
					return
				}
				frameCount++
				if last := timer.Last(); len(last) > 0 && gotTotal == 0 {
					gotPasses = append(gotPasses[:0], last...)
					gotTotal = timer.TotalDuration()
				}
				timer.BeginFrame()
				p1 := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("sky")})
				p1.ClearColor(core.RGB(0x102030))
				p1.End()
				// Issue enough clear work across repeated "opaque" passes that even coarse
				// Windows software timers measure a non-zero duration.
				for range 8 {
					p2 := frame.BeginRenderPass(gpu.RenderPassDesc{TimestampQuery: timer.Pass("opaque")})
					p2.ClearColor(core.RGB(0x405060))
					p2.End()
				}
				frame.Submit()
			},
		})
	}, nsgotest.Size(512, 512), nsgotest.ManualFrames())

	for range 8 {
		app.Advance(16 * time.Millisecond)
		if gotTotal > 0 {
			break
		}
	}

	if !supported {
		t.Skip("device does not support GPU timestamp queries")
	}
	if gotTotal == 0 && timer != nil {
		if last := timer.Last(); len(last) > 0 {
			gotPasses = append(gotPasses[:0], last...)
			gotTotal = timer.TotalDuration()
		}
	}
	if len(gotPasses) != 2 {
		t.Fatalf("got %d timed passes (%+v) after %d frames, want 2 [sky opaque]", len(gotPasses), gotPasses, frameCount)
	}
	if gotPasses[0].Label != "sky" || gotPasses[1].Label != "opaque" {
		t.Fatalf("unexpected pass labels: %+v", gotPasses)
	}
	var total time.Duration
	for _, pt := range gotPasses {
		total += pt.Duration
	}
	if total <= 0 {
		t.Fatalf("expected non-zero total GPU pass duration, got %+v", gotPasses)
	}
}

func TestRenderStatsGPUFieldsAddAndSummary(t *testing.T) {
	a := render3d.RenderStats{
		TotalDrawCalls: 5,
		GPUMs:          1.5,
		Passes: []render3d.PassTime{
			{Label: "shadows", Duration: 1500 * time.Microsecond, Frame: 1},
		},
	}
	b := render3d.RenderStats{
		TotalDrawCalls: 7,
		GPUMs:          2.25,
		Passes: []render3d.PassTime{
			{Label: "opaque", Duration: 2250 * time.Microsecond, Frame: 1},
		},
	}
	sum := a.Add(b)
	if sum.GPUMs != 3.75 {
		t.Fatalf("sum.GPUMs = %v, want 3.75", sum.GPUMs)
	}
	if len(sum.Passes) != 2 || sum.Passes[0].Label != "shadows" || sum.Passes[1].Label != "opaque" {
		t.Fatalf("sum.Passes = %+v, want [shadows opaque]", sum.Passes)
	}
	// Mutating sum.Passes must not alias a.Passes or b.Passes.
	sum.Passes[0].Label = "mutated"
	sum.Passes[1].Label = "mutated"
	if a.Passes[0].Label != "shadows" || b.Passes[0].Label != "opaque" {
		t.Fatalf("Add aliased input Passes slices: a=%+v b=%+v", a.Passes, b.Passes)
	}
	if !strings.Contains(sum.Summary(), "gpu=3.75ms") {
		t.Fatalf("Summary() = %q, want gpu=3.75ms", sum.Summary())
	}
}

func TestGPUTimerPoolCapsAndIdempotentClose(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	dev := sr.Device()

	timer, err := render3d.NewGPUTimer(nil, dev)
	if err != nil {
		t.Fatalf("NewGPUTimer: %v", err)
	}

	// Dynamic labels beyond the cap must safely return nil instead of growing unboundedly.
	timer.BeginFrame()
	nonNilLabels := 0
	for i := range 200 {
		if q := timer.Pass(fmt.Sprintf("dyn-%d", i)); q != nil {
			nonNilLabels++
		}
	}
	if nonNilLabels != 128 {
		t.Fatalf("distinct pooled labels = %d, want cap 128", nonNilLabels)
	}

	// Repeated occurrences of one label in a single frame must also cap cleanly.
	timer.BeginFrame()
	nonNilOcc := 0
	for range 100 {
		if q := timer.Pass("dyn-0"); q != nil {
			nonNilOcc++
		}
	}
	if nonNilOcc != 64 {
		t.Fatalf("pooled occurrences for dyn-0 = %d, want cap 64", nonNilOcc)
	}

	// Close disposes every pooled query cleanly and is idempotent.
	if err := timer.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := timer.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	timer.Reset()
	if q := timer.Pass("dyn-0"); q != nil {
		t.Fatalf("Pass after Close = %v, want nil", q)
	}
}
