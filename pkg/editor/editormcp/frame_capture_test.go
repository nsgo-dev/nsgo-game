package editormcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

func tinyPNG(t *testing.T, r, g, b uint8) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	c := color.RGBA{R: r, G: g, B: b, A: 255}
	for y := range 8 {
		for x := range 8 {
			img.SetRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestGameFrameCaptureToolReturnsJSONAndPassImages(t *testing.T) {
	f := openFixture(t)
	pass0PNG := tinyPNG(t, 200, 180, 60)
	pass1PNG := tinyPNG(t, 50, 120, 220)

	f.ed.OnCaptureProfilerFrame = func(_ context.Context, maxDraws int) (*render3d.CapturedFrame, error) {
		exec := 3
		skip2, skip3 := false, false
		if maxDraws > 0 && maxDraws < 3 {
			exec = maxDraws
			if maxDraws < 2 {
				skip2 = true
			}
			if maxDraws < 3 {
				skip3 = true
			}
		}
		return &render3d.CapturedFrame{
			Version:        render3d.FrameCaptureVersion,
			Frame:          1,
			Width:          320,
			Height:         180,
			MaxDraws:       maxDraws,
			TotalPasses:    2,
			TotalDraws:     3,
			ExecutedDraws:  exec,
			TotalTriangles: uint64(exec * 12),
			TextureBytes:   131072,
			BufferBytes:    8192,
			Passes: []render3d.CapturedPass{
				{
					Index:      0,
					Label:      "shadows.directional",
					Kind:       "shadow",
					DurationMs: 1.2,
					Target: render3d.CapturedTarget{
						Label:           "shadows.directional",
						Width:           256,
						Height:          256,
						DepthFormat:     "depth32float",
						ThumbnailWidth:  8,
						ThumbnailHeight: 8,
						PNG:             pass0PNG,
					},
					Draws: []render3d.CapturedDraw{
						{Index: 1, ObjectName: "crate", Mesh: "box", Material: "shadow_caster", Shader: "shadow_depth", PipelineKey: "shadow.directional", BlendState: "opaque", DepthState: "less/write", InstanceCount: 1, Triangles: 12},
					},
					TotalDraws:     1,
					TotalTriangles: 12,
				},
				{
					Index:      1,
					Label:      "opaque",
					Kind:       "opaque",
					DurationMs: 2.8,
					Target: render3d.CapturedTarget{
						Label:           "opaque",
						Width:           320,
						Height:          180,
						ColorFormat:     "rgba8unorm",
						DepthFormat:     "depth24plus",
						ThumbnailWidth:  8,
						ThumbnailHeight: 8,
						PNG:             pass1PNG,
					},
					Draws: []render3d.CapturedDraw{
						{Index: 2, ObjectName: "floor", Mesh: "plane", Material: "stone", Shader: "pbr", PipelineKey: "pbr:pipe#0:opaque", BlendState: "opaque", DepthState: "less/write", InstanceCount: 1, Triangles: 12, Skipped: skip2},
						{Index: 3, ObjectName: "crate", Mesh: "box", Material: "wood", Shader: "pbr", PipelineKey: "pbr:pipe#0:opaque", BlendState: "opaque", DepthState: "less/write", InstanceCount: 1, Triangles: 12, Skipped: skip3},
					},
					TotalDraws:     max(exec-1, 0),
					TotalTriangles: uint64(max(exec-1, 0) * 12),
				},
			},
			Resources: []render3d.GPUResource{
				{Label: "shadows.depth", Kind: render3d.GPUResourceTexture, Bytes: 131072, Format: "depth32float", Owner: "shadow_map"},
				{Label: "crate vertices", Kind: render3d.GPUResourceBuffer, Bytes: 8192, Owner: "mesh"},
			},
		}, nil
	}

	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// 1. Full capture attaches JSON + both pass PNGs.
	res := call(t, cs, editormcp.ToolGameFrameCapture, map[string]any{})
	if res.IsError {
		t.Fatalf("game_frame_capture error: %s", text(res))
	}
	var decoded render3d.CapturedFrame
	if err := json.Unmarshal([]byte(text(res)), &decoded); err != nil {
		t.Fatalf("unmarshal capture text: %v", err)
	}
	if decoded.TotalPasses != 2 || decoded.TotalDraws != 3 || decoded.ExecutedDraws != 3 || len(decoded.Resources) != 2 {
		t.Fatalf("unexpected decoded capture: %+v", decoded)
	}
	var images []*mcp.ImageContent
	for _, c := range res.Content {
		if ic, ok := c.(*mcp.ImageContent); ok {
			images = append(images, ic)
		}
	}
	if len(images) != 2 {
		t.Fatalf("attached ImageContent count = %d, want 2", len(images))
	}
	if !bytes.Equal(images[0].Data, pass0PNG) || !bytes.Equal(images[1].Data, pass1PNG) {
		t.Fatal("attached pass PNG bytes do not match captured pass thumbnails")
	}

	// 2. Scrubbing with max_draws=2 & pass=1 returns only pass 1 image and stops after draw 2.
	scrubRes := call(t, cs, editormcp.ToolGameFrameCapture, map[string]any{
		"max_draws": 2,
		"pass":      1,
	})
	if scrubRes.IsError {
		t.Fatalf("scrub game_frame_capture error: %s", text(scrubRes))
	}
	var scrubbed render3d.CapturedFrame
	if err := json.Unmarshal([]byte(text(scrubRes)), &scrubbed); err != nil {
		t.Fatalf("unmarshal scrubbed capture: %v", err)
	}
	if scrubbed.MaxDraws != 2 || scrubbed.ExecutedDraws != 2 || !scrubbed.Passes[1].Draws[1].Skipped {
		t.Fatalf("unexpected scrubbed capture: %+v", scrubbed)
	}
	images = nil
	for _, c := range scrubRes.Content {
		if ic, ok := c.(*mcp.ImageContent); ok {
			images = append(images, ic)
		}
	}
	if len(images) != 1 || !bytes.Equal(images[0].Data, pass1PNG) {
		t.Fatalf("pass=1 images = %d, want 1 matching pass1PNG", len(images))
	}

	// 3. include_images=false omits MCP ImageContent.
	noImgRes := call(t, cs, editormcp.ToolGameFrameCapture, map[string]any{
		"include_images": false,
	})
	if noImgRes.IsError {
		t.Fatalf("include_images=false error: %s", text(noImgRes))
	}
	for _, c := range noImgRes.Content {
		if _, ok := c.(*mcp.ImageContent); ok {
			t.Fatal("expected no ImageContent when include_images=false")
		}
	}

	// 4. Out-of-range pass index returns a clear error.
	badPass := call(t, cs, editormcp.ToolGameFrameCapture, map[string]any{"pass": 5})
	if !badPass.IsError {
		t.Fatal("expected error for out-of-range pass index")
	}
}
