package editormcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// ToolGameFrameCapture captures one 3D frame pass by pass and draw by draw, returning JSON metadata plus pass target thumbnail PNGs.
const ToolGameFrameCapture = "game_frame_capture"

const gameFrameCaptureSchema = `{"type":"object","additionalProperties":false,"properties":{"max_draws":{"type":"integer","minimum":0,"description":"Optional draw call cutoff for draw-up-to-here scrubbing (0 or omitted draws the full frame)"},"pass":{"type":"integer","minimum":0,"description":"Optional 0-based pass index whose target PNG image to attach; when omitted, attaches every pass target PNG"},"include_images":{"type":"boolean","description":"Attach pass target PNG thumbnails as MCP image content alongside the JSON capture (default true)"}}}`

func frameCaptureTools() []Tool {
	return []Tool{
		{
			Name:        ToolGameFrameCapture,
			Title:       "Capture a 3D frame pass by pass",
			Description: "Capture one 3D frame pass by pass and draw by draw with per-draw shader, material, pipeline, blend/depth state, triangle counts, downsampled pass target PNG thumbnails, and the live GPU resource list matching RenderStats. Pass max_draws to scrub draw-up-to-here.",
			InputSchema: []byte(gameFrameCaptureSchema),
			Action:      ActionRead,
			Handler:     gameFrameCapture,
		},
	}
}

type gameFrameCaptureArgs struct {
	MaxDraws      int   `json:"max_draws"`
	Pass          *int  `json:"pass"`
	IncludeImages *bool `json:"include_images"`
}

func gameFrameCapture(ctx context.Context, c *Call) (*Result, error) {
	var args gameFrameCaptureArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("game_frame_capture: %w", err)
	}
	if args.MaxDraws < 0 {
		return nil, fmt.Errorf("game_frame_capture: max_draws %d must be >= 0", args.MaxDraws)
	}
	if args.Pass != nil && *args.Pass < 0 {
		return nil, fmt.Errorf("game_frame_capture: pass %d must be >= 0", *args.Pass)
	}
	includeImages := true
	if args.IncludeImages != nil {
		includeImages = *args.IncludeImages
	}

	var frame *render3d.CapturedFrame
	err := c.Editor(ctx, func(ed *editor.Editor) error {
		var capErr error
		frame, capErr = ed.CaptureProfilerFrame(ctx, args.MaxDraws)
		if capErr != nil {
			return capErr
		}
		if args.Pass != nil {
			ed.SelectProfilerFramePass(*args.Pass)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("game_frame_capture: %w", err)
	}
	if frame == nil {
		frame = &render3d.CapturedFrame{Version: render3d.FrameCaptureVersion}
	}
	if args.Pass != nil && *args.Pass >= len(frame.Passes) {
		return nil, fmt.Errorf("game_frame_capture: pass %d out of range (captured %d passes)", *args.Pass, len(frame.Passes))
	}

	rawJSON, err := json.Marshal(frame)
	if err != nil {
		return nil, fmt.Errorf("game_frame_capture: marshal capture: %w", err)
	}

	res := &Result{
		Text:       string(rawJSON),
		Structured: frame,
	}
	if includeImages {
		if args.Pass != nil {
			if pngBytes := frame.Passes[*args.Pass].Target.PNG; len(pngBytes) > 0 {
				res.PNG = pngBytes
			}
		} else {
			for _, p := range frame.Passes {
				if len(p.Target.PNG) == 0 {
					continue
				}
				if res.PNG == nil {
					res.PNG = p.Target.PNG
				} else {
					res.Images = append(res.Images, p.Target.PNG)
				}
			}
		}
	}
	return res, nil
}
