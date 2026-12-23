//go:build !release

package scenemodel_test

import (
	"bytes"
	"image/png"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestRendererCaptureFramePassesDrawsResourcesAndScrub(t *testing.T) {
	// RenderStats and captures report every live render3d resource in the process, so the test measures what its renderer and target add to what earlier tests left alive.
	baseTex, baseBuf := render3d.ResourceTotals()
	_, built := buildLevel(t)

	sr := gpu.NewSoftwareRenderer(renderWidth, renderHeight, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "capture_level",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	stats, err := r.Prepare(levelCamera(), levelLights)
	if err != nil {
		t.Fatalf("Prepare: %v", err)
	}

	rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "capture_target",
		Width:       renderWidth,
		Height:      renderHeight,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	// Re-prepare after allocating rt so RenderStats reflects the live rt too.
	stats, err = r.Prepare(levelCamera(), levelLights)
	if err != nil {
		t.Fatalf("Prepare 2: %v", err)
	}

	passDesc := rt.PassDesc("scene", core.RGB(clearHex), 1)
	full, err := r.CaptureFrame(passDesc, renderWidth, renderHeight, render3d.FrameCaptureOptions{
		MaxThumbnailWidth:  96,
		MaxThumbnailHeight: 72,
	})
	if err != nil {
		t.Fatalf("CaptureFrame full: %v", err)
	}
	if full.TotalPasses < 2 {
		t.Fatalf("TotalPasses = %d, want >= 2 (opaque + transparent)", full.TotalPasses)
	}
	var passLabels []string
	for _, p := range full.Passes {
		passLabels = append(passLabels, p.Label)
		if len(p.Target.PNG) == 0 {
			t.Errorf("pass %q missing target thumbnail PNG", p.Label)
			continue
		}
		img, err := png.Decode(bytes.NewReader(p.Target.PNG))
		if err != nil {
			t.Errorf("pass %q decode PNG: %v", p.Label, err)
			continue
		}
		if img.Bounds().Dx() > 96 || img.Bounds().Dy() > 72 {
			t.Errorf("pass %q thumbnail %dx%d exceeds 96x72", p.Label, img.Bounds().Dx(), img.Bounds().Dy())
		}
	}
	// Expect opaque before transparent.
	opaqueIdx, transpIdx := -1, -1
	for i, lbl := range passLabels {
		switch lbl {
		case "opaque":
			opaqueIdx = i
		case "transparent":
			transpIdx = i
		}
	}
	if opaqueIdx < 0 || transpIdx < 0 || opaqueIdx >= transpIdx {
		t.Fatalf("pass order = %v, want opaque before transparent", passLabels)
	}
	if full.Passes[opaqueIdx].TotalDraws != 5 || full.Passes[transpIdx].TotalDraws != 1 {
		t.Fatalf("opaque/transparent draws = %d/%d, want 5/1", full.Passes[opaqueIdx].TotalDraws, full.Passes[transpIdx].TotalDraws)
	}
	if full.TotalDraws != 6 || full.ExecutedDraws != 6 {
		t.Fatalf("total/executed draws = %d/%d, want 6/6", full.TotalDraws, full.ExecutedDraws)
	}

	// Verify captured resource totals match RenderStats exactly.
	texSum, bufSum := render3d.ResourceTotalsFromList(full.Resources)
	if texSum != stats.TextureBytes || bufSum != stats.BufferBytes {
		t.Fatalf("Resources sum tex:%d buf:%d != RenderStats tex:%d buf:%d", texSum, bufSum, stats.TextureBytes, stats.BufferBytes)
	}
	if texSum <= baseTex || bufSum <= baseBuf {
		t.Fatalf("Resources tex:%d buf:%d add nothing to the baseline tex:%d buf:%d", texSum, bufSum, baseTex, baseBuf)
	}
	if full.TextureBytes != stats.TextureBytes || full.BufferBytes != stats.BufferBytes {
		t.Fatalf("CapturedFrame totals tex:%d buf:%d != RenderStats tex:%d buf:%d", full.TextureBytes, full.BufferBytes, stats.TextureBytes, stats.BufferBytes)
	}

	// Scrubbing with MaxDraws=2 stops cleanly after 2 draws!
	scrub2, err := r.CaptureFrame(passDesc, renderWidth, renderHeight, render3d.FrameCaptureOptions{
		MaxThumbnailWidth:  96,
		MaxThumbnailHeight: 72,
		MaxDraws:           2,
	})
	if err != nil {
		t.Fatalf("CaptureFrame scrub: %v", err)
	}
	if scrub2.TotalDraws != 6 || scrub2.ExecutedDraws != 2 {
		t.Fatalf("scrub MaxDraws=2 total/executed = %d/%d, want 6/2", scrub2.TotalDraws, scrub2.ExecutedDraws)
	}
	if bytes.Equal(full.Passes[opaqueIdx].Target.PNG, scrub2.Passes[opaqueIdx].Target.PNG) {
		t.Error("expected MaxDraws=2 opaque pass image to differ from full opaque pass image")
	}

	// Closing the renderer and the target must release everything they added.
	if err := r.Close(); err != nil {
		t.Fatalf("Renderer.Close: %v", err)
	}
	if err := rt.Close(); err != nil {
		t.Fatalf("RenderTexture.Close: %v", err)
	}
	if tex, buf := render3d.ResourceTotals(); tex != baseTex || buf != baseBuf {
		t.Fatalf("live resources after Close tex:%d buf:%d, want the baseline tex:%d buf:%d", tex, buf, baseTex, baseBuf)
	}
}
