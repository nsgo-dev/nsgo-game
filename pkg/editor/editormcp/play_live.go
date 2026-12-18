package editormcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultOutputReadLimit = 200
	maxOutputReadLimit     = 2000
)

const playStartSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "paused": {"type": "boolean", "description": "Start Play mode paused so play_step advances it frame by frame"},
    "seed": {"type": "integer", "minimum": 0, "description": "Optional deterministic random seed for the Play session"},
    "replay_file": {"type": "string", "description": "Optional slash-separated project-relative .replay.yaml path to play"}
  }
}`

const playStopSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {}
}`

const playStepSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "count": {"type": "integer", "minimum": 1, "maximum": 3600, "description": "Number of fixed simulation steps to advance (default 1, max 3600)"}
  }
}`

const playInputSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["action", "event"],
  "properties": {
    "action": {"type": "string", "minLength": 1, "description": "Input action or axis name (or press/release/move/click/aim for pointer events)"},
    "event": {"type": "string", "enum": ["press", "release", "tap", "axis", "pointer"], "description": "Input event kind"},
    "value": {"type": "number", "minimum": -1, "maximum": 1, "description": "Analog axis value in [-1, 1] when event is axis"},
    "x": {"type": "number", "description": "Horizontal pointer coordinate when event is pointer"},
    "y": {"type": "number", "description": "Vertical pointer coordinate when event is pointer"},
    "space": {"type": "string", "enum": ["game", "world"], "description": "Pointer coordinate space: game (default) or world"},
    "button": {"type": "string", "enum": ["left", "right", "middle"], "description": "Mouse button for pointer events (default left)"}
  }
}`

const playStateSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "component": {"type": "string", "description": "Filter entities to those carrying this component"},
    "layer": {"type": "string", "description": "Filter entities to this scene layer"},
    "name": {"type": "string", "description": "Filter entities whose name (or ID) contains this substring"},
    "tag": {"type": "string", "description": "Filter entities belonging to this group/tag"},
    "parent": {"type": "string", "description": "Filter to \"root\" entities, a parent entity ref, or a parent object ID"},
    "offset": {"type": "integer", "minimum": 0, "description": "Pagination offset"},
    "limit": {"type": "integer", "minimum": 0, "description": "Maximum entities to return (0 for all)"}
  }
}`

const playFrameSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "scale": {"type": "number", "minimum": 0.25, "maximum": 4, "description": "Pixels per point; 1 when absent"},
    "viewport_overlays": {"type": "array", "items": {"type": "string"}, "description": "Viewport overlay names to draw (for example collision_shapes, triggers, connections, patrol_paths, navigation, camera_bounds, labels, or active plugin overlays). Uses Play mode's default view when omitted; pass [] for none."}
  }
}`

const outputReadSchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "since": {"type": "integer", "minimum": 0, "description": "Optional cursor from a previous output_read call; returns entries after this cursor"},
    "level": {"type": "string", "enum": ["all", "info", "error"], "description": "Filter entries by level: all (default), info, or error"},
    "limit": {"type": "integer", "minimum": 1, "maximum": 2000, "description": "Maximum entries to return (default 200, max 2000)"}
  }
}`

func playLiveTools() []Tool {
	return []Tool{
		{
			Name:        ToolPlayStart,
			Title:       "Start Play mode",
			Description: "Start Play-in-editor on the open scene (optionally paused, with a deterministic seed or a .replay.yaml file). Refuses while a turn has unsaved staged edits the active scene would not include.",
			InputSchema: []byte(playStartSchema),
			Action:      ActionRun,
			Target:      playtestsTarget,
			Handler:     playStart,
		},
		{
			Name:        ToolPlayStop,
			Title:       "Stop Play mode",
			Description: "Stop Play-in-editor and restore the exact pre-play scene snapshot. Refuses while a turn has unsaved staged edits the active scene would not include.",
			InputSchema: []byte(playStopSchema),
			Action:      ActionRun,
			Target:      playtestsTarget,
			Handler:     playStop,
		},
		{
			Name:        ToolPlayStep,
			Title:       "Step Play mode",
			Description: "Advance the active Play-in-editor loop synchronously by count fixed steps (1 to 3600) through the in-process mcp.Bridge.",
			InputSchema: []byte(playStepSchema),
			Action:      ActionRun,
			Target:      playtestsTarget,
			Handler:     playStep,
		},
		{
			Name:        ToolPlayInput,
			Title:       "Drive Play mode input",
			Description: "Inject an action press, release, tap, analog axis value (-1..1), or pointer event (in game or world coordinates) into Play mode through the in-process mcp.Bridge; the person's own Play input always wins.",
			InputSchema: []byte(playInputSchema),
			Action:      ActionRun,
			Target:      playtestsTarget,
			Handler:     playInput,
		},
		{
			Name:        ToolPlayState,
			Title:       "Read live Play state",
			Description: "Read the active Play session's loop status and live entities (with optional component, layer, name, tag, parent, offset, and limit filters mirroring game_entities_list) through the in-process mcp.Bridge.",
			InputSchema: []byte(playStateSchema),
			Action:      ActionRead,
			Handler:     playState,
		},
		{
			Name:        ToolPlayFrame,
			Title:       "Capture Play viewport frame",
			Description: "Capture a PNG of the active Play viewport, optionally drawing any of viewport_image's viewport_overlays. Respects the Viewport images privacy switch.",
			InputSchema: []byte(playFrameSchema),
			Action:      ActionRead,
			Handler:     playFrame,
		},
		{
			Name:        ToolOutputRead,
			Title:       "Read Output panel logs and panic",
			Description: "Read Output panel entries since a cursor with optional level filtering (all, info, error) and the latest recovered panic report.",
			InputSchema: []byte(outputReadSchema),
			Action:      ActionRead,
			Handler:     outputRead,
		},
	}
}

func playtestsTarget(_ json.RawMessage, _ *editor.Editor) (editor.PermissionAction, string) {
	return editor.PermissionActionRun, editor.PermissionRunPlaytests
}

// PlayStepResult is the structured result of play_step.
type PlayStepResult struct {
	StepsAdvanced   int                 `json:"steps_advanced"`
	TotalSteps      uint64              `json:"total_steps"`
	GameTimeSeconds float64             `json:"game_time_seconds"`
	DeltaSeconds    float64             `json:"delta_seconds"`
	Paused          bool                `json:"paused"`
	Playing         bool                `json:"playing"`
	Panic           *editor.PanicReport `json:"panic,omitempty"`
}

// PlayInputResult is the structured result of play_input.
type PlayInputResult struct {
	Event   string                      `json:"event"`
	Action  string                      `json:"action"`
	Input   *gamemcp.InputActionResult  `json:"input,omitempty"`
	Pointer *gamemcp.InputPointerResult `json:"pointer,omitempty"`
}

// PlayFrameResult is the structured result of play_frame.
type PlayFrameResult struct {
	Frame            int            `json:"frame"`
	Width            int            `json:"width"`
	Height           int            `json:"height"`
	ViewMode         string         `json:"viewMode"`
	ViewportOverlays []string       `json:"viewportOverlays,omitempty"`
	SkippedImages    int            `json:"skippedImages,omitempty"`
	SkippedOps       map[string]int `json:"skippedOps,omitempty"`
}

// OutputReadResult is the structured result of output_read.
type OutputReadResult struct {
	Entries    []OutputEntry       `json:"entries"`
	Returned   int                 `json:"returned"`
	NextCursor uint64              `json:"next_cursor"`
	Dropped    uint64              `json:"dropped,omitempty"`
	Missed     uint64              `json:"missed,omitempty"`
	HasMore    bool                `json:"has_more,omitempty"`
	Truncated  bool                `json:"truncated,omitempty"`
	Panic      *editor.PanicReport `json:"panic,omitempty"`
}

func playStart(ctx context.Context, c *Call) (*Result, error) {
	var args PlayStartArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("play_start: %w", err)
	}
	var seedPtr *uint64
	if args.Seed != nil {
		if *args.Seed < 0 {
			return nil, fmt.Errorf("play_start: seed must be non-negative, got %d", *args.Seed)
		}
		v := uint64(*args.Seed)
		seedPtr = &v
	}

	var out PlayState
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		var (
			rec         *replay.Recording
			cleanReplay string
		)
		if args.ReplayFile != "" {
			clean, err := cleanProjectPath(args.ReplayFile)
			if err != nil {
				return err
			}
			lower := strings.ToLower(clean)
			if !strings.HasSuffix(lower, ".replay.yaml") && !strings.HasSuffix(lower, ".replay.yml") {
				return fmt.Errorf("%s: replay_file must end in .replay.yaml or .replay.yml", clean)
			}
			root := projectRoot(ed)
			if root == "" {
				root = ed.ReplayDir
			}
			if root == "" {
				return errors.New("no project is open to resolve replay_file")
			}
			resolved, exists, err := resolveProjectTargetPath(root, clean)
			if err != nil {
				return err
			}
			if !exists {
				return fmt.Errorf("%s: replay file does not exist", clean)
			}
			resolvedLower := strings.ToLower(resolved)
			if !strings.HasSuffix(resolvedLower, ".replay.yaml") && !strings.HasSuffix(resolvedLower, ".replay.yml") {
				return fmt.Errorf("%s: resolved replay_file must end in .replay.yaml or .replay.yml", clean)
			}
			loaded, err := replay.LoadFile(resolved)
			if err != nil {
				return err
			}
			rec = loaded
			cleanReplay = clean
		}

		if err := ed.StartPlayAgent(editor.PlayStartOptions{
			Paused:     args.Paused,
			Seed:       seedPtr,
			Replay:     rec,
			ReplayPath: cleanReplay,
			Agent:      true,
		}); err != nil {
			return err
		}

		var err error
		out, err = buildPlayState(ctx, ed, playStateArgs{})
		if err != nil {
			_ = ed.Stop()
		}
		return err
	}); err != nil {
		return nil, fmt.Errorf("play_start: %w", err)
	}

	mode := "running"
	if out.Paused {
		mode = "paused"
	}
	return &Result{
		Text:       fmt.Sprintf("Started Play mode (%s) on %s at step %d with %d entities.", mode, out.Scene, out.Step, len(out.Entities)),
		Structured: out,
	}, nil
}

func playStop(ctx context.Context, c *Call) (*Result, error) {
	var args struct{}
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("play_stop: %w", err)
	}

	var out PlayState
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		steps := ed.PlaySteps()
		scene := sceneName(ed, projectRoot(ed))
		if err := ed.StopPlayAgent(); err != nil {
			return err
		}
		out = PlayState{
			Playing:  false,
			Paused:   false,
			Step:     steps,
			Scene:    scene,
			Entities: []PlayEntity{},
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("play_stop: %w", err)
	}

	return &Result{
		Text:       fmt.Sprintf("Stopped Play mode at step %d and restored %s.", out.Step, out.Scene),
		Structured: out,
	}, nil
}

func playStep(ctx context.Context, c *Call) (*Result, error) {
	var raw struct {
		Count *int `json:"count"`
	}
	if err := c.Decode(&raw); err != nil {
		return nil, fmt.Errorf("play_step: %w", err)
	}
	count := 1
	if raw.Count != nil {
		count = *raw.Count
	}
	if err := ValidatePlayStep(PlayStepArgs{Count: count}); err != nil {
		return nil, err
	}

	var out PlayStepResult
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		if !ed.Playing() {
			return errors.New("play mode is not active; call play_start first")
		}
		bridge := ed.PlayBridge()
		if bridge == nil {
			return errors.New("play mode bridge is unavailable")
		}
		prevPanic := ed.OutputPanic()
		payload, err := json.Marshal(struct {
			Count int `json:"count"`
		}{Count: count})
		if err != nil {
			return err
		}
		rawRes, err := bridge.CallTool(ctx, gamemcp.ToolLoopStep, payload)
		if err != nil {
			return err
		}
		var stepRes gamemcp.LoopStepResult
		if err := json.Unmarshal(rawRes, &stepRes); err != nil {
			return err
		}
		ed.SyncPlayBridgeWorld()
		out = PlayStepResult{
			StepsAdvanced:   stepRes.StepsAdvanced,
			TotalSteps:      stepRes.TotalSteps,
			GameTimeSeconds: stepRes.GameTimeSeconds,
			DeltaSeconds:    stepRes.DeltaSeconds,
			Paused:          stepRes.Paused,
			Playing:         ed.Playing(),
		}
		if curPanic := ed.OutputPanic(); curPanic != nil && !ed.Playing() && !samePanicReport(prevPanic, curPanic) {
			out.Panic = curPanic
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("play_step: %w", err)
	}

	text := fmt.Sprintf("Stepped %d frame(s) to step %d (t=%.3fs, paused=%v).", out.StepsAdvanced, out.TotalSteps, out.GameTimeSeconds, out.Paused)
	if out.Panic != nil {
		text += fmt.Sprintf(" Play stopped on panic at frame %d: %s", out.Panic.Frame, out.Panic.Message)
	}
	return &Result{
		Text:       text,
		Structured: out,
	}, nil
}

func samePanicReport(a, b *editor.PanicReport) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.RunNumber == b.RunNumber && a.Frame == b.Frame && a.Message == b.Message && a.Time.Equal(b.Time)
}

func playInput(ctx context.Context, c *Call) (*Result, error) {
	var args PlayInputArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("play_input: %w", err)
	}
	if err := ValidatePlayInput(args); err != nil {
		return nil, err
	}

	var out PlayInputResult
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		if !ed.Playing() {
			return errors.New("play mode is not active; call play_start first")
		}
		if ed.PlayReplay() != nil {
			return errors.New("cannot inject input while playing a saved replay_file")
		}
		bridge := ed.PlayBridge()
		if bridge == nil {
			return errors.New("play mode bridge is unavailable")
		}
		out = PlayInputResult{
			Event:  args.Event,
			Action: args.Action,
		}
		switch args.Event {
		case PlayInputPress, PlayInputRelease, PlayInputTap:
			payload, err := json.Marshal(struct {
				Name string `json:"name"`
				Mode string `json:"mode"`
			}{Name: args.Action, Mode: args.Event})
			if err != nil {
				return err
			}
			rawRes, err := bridge.CallTool(ctx, gamemcp.ToolInputAction, payload)
			if err != nil {
				return err
			}
			var inRes gamemcp.InputActionResult
			if err := json.Unmarshal(rawRes, &inRes); err != nil {
				return err
			}
			out.Input = &inRes
		case PlayInputAxis:
			payload, err := json.Marshal(struct {
				Name  string  `json:"name"`
				Mode  string  `json:"mode"`
				Value float64 `json:"value"`
			}{Name: args.Action, Mode: "axis", Value: args.Value})
			if err != nil {
				return err
			}
			rawRes, err := bridge.CallTool(ctx, gamemcp.ToolInputAction, payload)
			if err != nil {
				return err
			}
			var inRes gamemcp.InputActionResult
			if err := json.Unmarshal(rawRes, &inRes); err != nil {
				return err
			}
			out.Input = &inRes
		case PlayInputPointer:
			ptrAction := "click"
			switch strings.ToLower(strings.TrimSpace(args.Action)) {
			case "press", "release", "move", "click":
				ptrAction = strings.ToLower(strings.TrimSpace(args.Action))
			case "aim", "hover":
				ptrAction = "move"
			}
			space := args.Space
			if space == "" {
				space = "game"
			}
			payload, err := json.Marshal(struct {
				Action string  `json:"action"`
				X      float64 `json:"x"`
				Y      float64 `json:"y"`
				Space  string  `json:"space"`
				Button string  `json:"button,omitempty"`
			}{
				Action: ptrAction,
				X:      args.X,
				Y:      args.Y,
				Space:  space,
				Button: args.Button,
			})
			if err != nil {
				return err
			}
			rawRes, err := bridge.CallTool(ctx, gamemcp.ToolInputPointer, payload)
			if err != nil {
				return err
			}
			var ptrRes gamemcp.InputPointerResult
			if err := json.Unmarshal(rawRes, &ptrRes); err != nil {
				return err
			}
			out.Pointer = &ptrRes
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("play_input: %w", err)
	}

	var text string
	switch args.Event {
	case PlayInputAxis:
		text = fmt.Sprintf("Set axis %q to %g for Play mode.", args.Action, args.Value)
	case PlayInputPointer:
		space := args.Space
		if space == "" {
			space = "game"
		}
		text = fmt.Sprintf("Injected pointer %s at (%g, %g) in %s coordinates.", args.Action, args.X, args.Y, space)
	default:
		text = fmt.Sprintf("Injected %s for action %q in Play mode.", args.Event, args.Action)
	}
	return &Result{
		Text:       text,
		Structured: out,
	}, nil
}

type playStateArgs struct {
	Component string `json:"component"`
	Layer     string `json:"layer"`
	Name      string `json:"name"`
	Tag       string `json:"tag"`
	Parent    string `json:"parent"`
	Offset    int    `json:"offset"`
	Limit     int    `json:"limit"`
}

func playState(ctx context.Context, c *Call) (*Result, error) {
	var args playStateArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("play_state: %w", err)
	}
	if args.Offset < 0 {
		return nil, fmt.Errorf("play_state: offset must be >= 0, got %d", args.Offset)
	}
	if args.Limit < 0 {
		return nil, fmt.Errorf("play_state: limit must be >= 0, got %d", args.Limit)
	}

	var out PlayState
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		var err error
		out, err = buildPlayState(ctx, ed, args)
		return err
	}); err != nil {
		return nil, fmt.Errorf("play_state: %w", err)
	}

	text := fmt.Sprintf("Play mode (playing=%v, paused=%v) at step %d in %s: %d entity(ies).",
		out.Playing, out.Paused, out.Step, out.Scene, len(out.Entities))
	return &Result{
		Text:       text,
		Structured: out,
	}, nil
}

func buildPlayState(ctx context.Context, ed *editor.Editor, args playStateArgs) (PlayState, error) {
	scName := sceneName(ed, projectRoot(ed))
	if !ed.Playing() {
		return PlayState{
			Playing:  false,
			Paused:   false,
			Step:     ed.PlaySteps(),
			Scene:    scName,
			Entities: []PlayEntity{},
		}, nil
	}
	bridge := ed.PlayBridge()
	if bridge == nil {
		return PlayState{}, errors.New("play mode bridge is unavailable")
	}

	rawLoop, err := bridge.CallTool(ctx, gamemcp.ToolLoopStatus, nil)
	if err != nil {
		return PlayState{}, err
	}
	var loopRes gamemcp.LoopStatusResult
	if err := json.Unmarshal(rawLoop, &loopRes); err != nil {
		return PlayState{}, err
	}

	parentFilter := args.Parent
	if parentFilter != "" && parentFilter != "root" {
		if _, parseErr := gamemcp.ParseEntityRef(parentFilter); parseErr != nil {
			ref, ok := ed.PlayEntityRefForID(parentFilter)
			if !ok {
				return PlayState{
					Playing:  true,
					Paused:   loopRes.Paused,
					Step:     int(loopRes.Steps),
					Scene:    scName,
					Loop:     &loopRes,
					Entities: []PlayEntity{},
				}, nil
			}
			parentFilter = ref
		}
	}

	listPayload, err := json.Marshal(struct {
		Component string `json:"component,omitempty"`
		Layer     string `json:"layer,omitempty"`
		Name      string `json:"name,omitempty"`
		Tag       string `json:"tag,omitempty"`
		Parent    string `json:"parent,omitempty"`
		Offset    int    `json:"offset,omitempty"`
		Limit     int    `json:"limit,omitempty"`
	}{
		Component: args.Component,
		Layer:     args.Layer,
		Name:      args.Name,
		Tag:       args.Tag,
		Parent:    parentFilter,
		Offset:    args.Offset,
		Limit:     args.Limit,
	})
	if err != nil {
		return PlayState{}, err
	}
	rawEnts, err := bridge.CallTool(ctx, gamemcp.ToolEntitiesList, listPayload)
	if err != nil {
		return PlayState{}, err
	}
	var entsRes gamemcp.EntitiesListResult
	if err := json.Unmarshal(rawEnts, &entsRes); err != nil {
		return PlayState{}, err
	}

	outEntities := make([]PlayEntity, 0, len(entsRes.Entities))
	for _, summary := range entsRes.Entities {
		pe := PlayEntity{
			ID:   summary.Name,
			Name: summary.Name,
			Tags: summary.Tags,
		}
		if bo, ok := ed.PlayEntityByRef(summary.Ref); ok && bo.Doc != nil {
			pe.ID = bo.ID
			pe.Name = bo.Doc.Name
			pe.X = float64(bo.Doc.X)
			pe.Y = float64(bo.Doc.Y)
			pe.Z = float64(bo.Doc.PosZ)
		}
		outEntities = append(outEntities, pe)
	}

	return PlayState{
		Playing:  true,
		Paused:   loopRes.Paused,
		Step:     int(loopRes.Steps),
		Scene:    scName,
		Loop:     &loopRes,
		Entities: outEntities,
	}, nil
}

func playFrame(ctx context.Context, c *Call) (*Result, error) {
	var args struct {
		Scale            float64   `json:"scale"`
		ViewportOverlays *[]string `json:"viewport_overlays"`
	}
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("play_frame: %w", err)
	}
	scale := args.Scale
	if scale == 0 {
		scale = 1
	}
	if math.IsNaN(scale) || math.IsInf(scale, 0) || scale < 0.25 || scale > 4 {
		return nil, fmt.Errorf("play_frame: scale %v must be between 0.25 and 4", args.Scale)
	}

	var (
		drawing *core.Drawing
		w, h    float32
		info    PlayFrameResult
	)
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		if !ed.Playing() {
			return errors.New("play_frame: Play mode is not active; call play_start first")
		}
		origW, origH := ed.CanvasSize()
		w, h = origW, origH
		if w <= 0 || h <= 0 {
			w, h = ed.ViewportSize()
		}
		if w <= 0 {
			w = 640
		}
		if h <= 0 {
			h = 360
		}

		var d core.Drawing
		d.Scale(float32(scale), float32(scale))
		size := core.Size{Width: core.Points(w), Height: core.Points(h)}
		if ed.ViewMode == editor.ViewMode3D {
			if args.ViewportOverlays != nil {
				return errors.New("play_frame: viewport_overlays only applies in 2D view mode")
			}
			ed.DrawViewport(&d, size)
		} else if args.ViewportOverlays == nil {
			ed.DrawViewport(&d, size)
		} else {
			req := *args.ViewportOverlays
			if req == nil {
				req = []string{}
			}
			if err := ed.DrawViewportWithOverlays(&d, size, req); err != nil {
				return fmt.Errorf("play_frame: %w", err)
			}
			seen := make(map[string]struct{}, len(req))
			for _, id := range req {
				if _, dup := seen[id]; !dup {
					seen[id] = struct{}{}
					info.ViewportOverlays = append(info.ViewportOverlays, id)
				}
			}
			slices.Sort(info.ViewportOverlays)
		}
		drawing = &d
		info.Frame = ed.PlaySteps()
		info.ViewMode = ed.ViewMode.String()
		return nil
	}); err != nil {
		return nil, err
	}

	pw, ph := int(math.Round(float64(w)*scale)), int(math.Round(float64(h)*scale))
	r, err := gamemcp.RenderPNG(drawing, pw, ph, 0)
	if err != nil {
		return nil, fmt.Errorf("play_frame: %w", err)
	}
	pngBytes := r.PNG
	skippedOps := r.SkippedOps
	if skippedOps["DrawFillText"] > 0 {
		if rendered, ok := renderOverlayTextPNG(pngBytes, drawing.Ops); ok {
			pngBytes = rendered
			delete(skippedOps, "DrawFillText")
			if len(skippedOps) == 0 {
				skippedOps = nil
			}
		}
	}
	info.Width, info.Height, info.SkippedImages, info.SkippedOps = r.Width, r.Height, r.SkippedImages, skippedOps

	text := fmt.Sprintf("Captured %s Play frame %d (%d×%d pixels).", info.ViewMode, info.Frame, info.Width, info.Height)
	if len(info.ViewportOverlays) > 0 {
		text += fmt.Sprintf(" Overlays: %s.", strings.Join(info.ViewportOverlays, ", "))
	}
	if info.SkippedImages > 0 {
		text += fmt.Sprintf(" %d images are not loaded in memory and are left out.", info.SkippedImages)
	}
	return &Result{
		Text:       text,
		Structured: info,
		PNG:        pngBytes,
	}, nil
}

func outputRead(ctx context.Context, c *Call) (*Result, error) {
	var args struct {
		Since uint64 `json:"since"`
		Level string `json:"level"`
		Limit int    `json:"limit"`
	}
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("output_read: %w", err)
	}
	level := strings.ToLower(strings.TrimSpace(args.Level))
	switch level {
	case "", "all", "info", "error":
	default:
		return nil, fmt.Errorf("output_read: invalid level %q (want all, info, or error)", args.Level)
	}
	if args.Limit < 0 || args.Limit > maxOutputReadLimit {
		return nil, fmt.Errorf("output_read: limit must be between 1 and %d, got %d", maxOutputReadLimit, args.Limit)
	}
	limit := args.Limit
	if limit == 0 {
		limit = defaultOutputReadLimit
	}

	var snap editor.OutputReadSnapshot
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		snap = ed.OutputRead(args.Since, level, limit)
		return nil
	}); err != nil {
		return nil, err
	}

	entries := make([]OutputEntry, 0, len(snap.Entries))
	for _, e := range snap.Entries {
		entries = append(entries, OutputEntry{
			Cursor:  e.Cursor,
			Level:   e.Level.String(),
			Message: e.Text,
			File:    e.File,
			Line:    e.Line,
		})
	}
	out := OutputReadResult{
		Entries:    entries,
		Returned:   len(entries),
		NextCursor: snap.NextCursor,
		Dropped:    snap.Dropped,
		Missed:     snap.Missed,
		HasMore:    snap.HasMore,
		Truncated:  snap.Truncated,
		Panic:      snap.Panic,
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Output panel: %d entry(ies) (next_cursor=%d).", out.Returned, out.NextCursor)
	for _, e := range out.Entries {
		fmt.Fprintf(&b, "\n[%d %s] %s", e.Cursor, e.Level, e.Message)
	}
	if out.Panic != nil {
		fmt.Fprintf(&b, "\nLast panic (run %d, frame %d): %s", out.Panic.RunNumber, out.Panic.Frame, out.Panic.Message)
		for _, f := range out.Panic.GameFrames() {
			fmt.Fprintf(&b, "\n  at %s (%s:%d)", f.Function, f.File, f.Line)
		}
	}
	return &Result{
		Text:       b.String(),
		Structured: out,
	}, nil
}
