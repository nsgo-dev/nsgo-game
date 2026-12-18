package editormcp

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	gamemcp "github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// ToolVisualLogQuery queries the editor's Visual Log entries and shapes by entity, search, category, level, and fixed-step range.
	ToolVisualLogQuery = "visual_log_query"
	// ToolVisualLogScrub scrubs the editor's Visual Log panel to a fixed step so recorded shapes redraw over the viewport.
	ToolVisualLogScrub = "visual_log_scrub"
)

const visualLogQuerySchema = `{
  "type": "object",
  "additionalProperties": false,
  "properties": {
    "file": {"type": "string", "description": "Optional slash-separated project-relative .jsonl visual log path to load before querying (e.g. replays/level_01-120.vlog.jsonl)"},
    "entity": {"type": "string", "description": "Optional exact entity ID filter. Empty matches every entity."},
    "search": {"type": "string", "description": "Optional case-insensitive substring filter on entity IDs."},
    "category": {"type": "string", "description": "Optional category filter."},
    "level": {"type": "string", "enum": ["info", "warn", "error"], "description": "Optional entry severity level filter."},
    "from_step": {"type": "integer", "minimum": 0, "description": "Inclusive first fixed step. Defaults to 0."},
    "to_step": {"type": "integer", "minimum": 0, "description": "Inclusive last fixed step. Zero means no upper bound."}
  }
}`

const visualLogScrubSchema = `{
  "type": "object",
  "additionalProperties": false,
  "required": ["step"],
  "properties": {
    "step": {"type": "integer", "minimum": 0, "description": "Fixed step to scrub the Visual Log timeline and viewport shape overlay to."},
    "entity": {"type": "string", "description": "Optional entity filter to apply in the Visual Log panel."},
    "category": {"type": "string", "description": "Optional category filter to apply in the Visual Log panel."},
    "level": {"type": "string", "enum": ["", "info", "warn", "error"], "description": "Optional severity level filter to apply in the Visual Log panel."},
    "open": {"type": "boolean", "description": "Open the docked Visual Log panel (default true)."},
    "includeImage": {"type": "boolean", "description": "When true, also return a PNG of the viewport showing the redrawn shapes at step."}
  }
}`

func visualLogTools() []Tool {
	return []Tool{
		{
			Name:        ToolVisualLogQuery,
			Title:       "Query Visual Log",
			Description: "Query the editor's Visual Log (optionally loading a project-relative .jsonl file first) by entity, search substring, category, level, and fixed-step range.",
			InputSchema: []byte(visualLogQuerySchema),
			Action:      ActionRead,
			Handler:     visualLogQuery,
		},
		{
			Name:        ToolVisualLogScrub,
			Title:       "Scrub Visual Log timeline",
			Description: "Scrub the editor's Visual Log panel to a fixed step so recorded shapes redraw over the paused viewport, returning the matching step's entries, shapes, and optional viewport PNG.",
			InputSchema: []byte(visualLogScrubSchema),
			Action:      ActionRead,
			Handler:     visualLogScrub,
		},
	}
}

// VisualLogQueryResult is the structured payload returned by visual_log_query.
type VisualLogQueryResult struct {
	Loaded     bool                            `json:"loaded"`
	File       string                          `json:"file,omitempty"`
	MinStep    uint64                          `json:"minStep"`
	MaxStep    uint64                          `json:"maxStep"`
	ScrubStep  uint64                          `json:"scrubStep"`
	Entities   []editor.VisualLogEntitySummary `json:"entities,omitempty"`
	Categories []string                        `json:"categories,omitempty"`
	Entries    []gamedebug.VLogEntry           `json:"entries,omitempty"`
	Shapes     []gamedebug.VLogShape           `json:"shapes,omitempty"`
}

// VisualLogScrubResult is the structured payload returned by visual_log_scrub.
type VisualLogScrubResult struct {
	Step     uint64                `json:"step"`
	MinStep  uint64                `json:"minStep"`
	MaxStep  uint64                `json:"maxStep"`
	Entity   string                `json:"entity,omitempty"`
	Category string                `json:"category,omitempty"`
	Level    gamedebug.VLogLevel   `json:"level,omitempty"`
	Entries  []gamedebug.VLogEntry `json:"entries,omitempty"`
	Shapes   []gamedebug.VLogShape `json:"shapes,omitempty"`
}

type visualLogQueryArgs struct {
	File     string `json:"file"`
	Entity   string `json:"entity"`
	Search   string `json:"search"`
	Category string `json:"category"`
	Level    string `json:"level"`
	FromStep uint64 `json:"from_step"`
	ToStep   uint64 `json:"to_step"`
}

func validateVLogLevel(raw string) (gamedebug.VLogLevel, error) {
	switch gamedebug.VLogLevel(raw) {
	case "", gamedebug.VLogInfo, gamedebug.VLogWarn, gamedebug.VLogError:
		return gamedebug.VLogLevel(raw), nil
	default:
		return "", fmt.Errorf("unknown level %q (want info, warn, or error)", raw)
	}
}

func visualLogQuery(ctx context.Context, c *Call) (*Result, error) {
	var args visualLogQueryArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("visual_log_query: %w", err)
	}
	if args.ToStep != 0 && args.ToStep < args.FromStep {
		return nil, fmt.Errorf("visual_log_query: to_step %d is before from_step %d", args.ToStep, args.FromStep)
	}
	lvl, err := validateVLogLevel(args.Level)
	if err != nil {
		return nil, fmt.Errorf("visual_log_query: %w", err)
	}

	var out VisualLogQueryResult
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		var loadedRel string
		if args.File != "" {
			clean, err := cleanProjectPath(args.File)
			if err != nil {
				return err
			}
			if !strings.HasSuffix(strings.ToLower(clean), ".jsonl") {
				return fmt.Errorf("%s: visual log file must end in .jsonl", clean)
			}
			root := projectRoot(ed)
			if root == "" {
				root = ed.ReplayDir
			}
			if root == "" {
				return errors.New("no project is open to resolve visual log file")
			}
			resolved, exists, err := resolveProjectTargetPath(root, clean)
			if err != nil {
				return err
			}
			if !exists {
				return fmt.Errorf("%s: visual log file does not exist", clean)
			}
			if err := ed.LoadVisualLogFile(resolved); err != nil {
				return err
			}
			loadedRel = clean
		} else {
			ed.RefreshVisualLog()
		}

		minS, maxS, ok := ed.VisualLogStepRange()
		entries, shapes := ed.VisualLogQuery(args.Entity, args.Search, args.Category, lvl, args.FromStep, args.ToStep)
		allEntries, allShapes := ed.VisualLogQuery("", args.Search, "", "", 0, 0)
		fileLabel := loadedRel
		if fileLabel == "" {
			fileLabel = relativeVisualLogFile(ed, ed.VisualLogFile())
		}
		out = VisualLogQueryResult{
			Loaded:     ok,
			File:       fileLabel,
			MinStep:    minS,
			MaxStep:    maxS,
			ScrubStep:  ed.VisualLogStep(),
			Entities:   summarizeVisualLogEntities(allEntries, allShapes),
			Categories: ed.VisualLogCategories(),
			Entries:    entries,
			Shapes:     shapes,
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("visual_log_query: %w", err)
	}

	return &Result{
		Text:       fmt.Sprintf("Visual Log query: %d entries, %d shapes (steps %d–%d).", len(out.Entries), len(out.Shapes), out.MinStep, out.MaxStep),
		Structured: out,
	}, nil
}

func relativeVisualLogFile(ed *editor.Editor, abs string) string {
	if abs == "" {
		return ""
	}
	root := projectRoot(ed)
	if root == "" {
		root = ed.ReplayDir
	}
	if root == "" {
		return abs
	}
	if realRoot, err := filepath.EvalSymlinks(root); err == nil {
		root = realRoot
	}
	if realAbs, err := filepath.EvalSymlinks(abs); err == nil {
		abs = realAbs
	}
	if rel, err := filepath.Rel(root, abs); err == nil && rel != "" && rel != "." && !strings.HasPrefix(rel, "..") {
		return filepath.ToSlash(rel)
	}
	return abs
}

func summarizeVisualLogEntities(entries []gamedebug.VLogEntry, shapes []gamedebug.VLogShape) []editor.VisualLogEntitySummary {
	rank := func(lvl gamedebug.VLogLevel) int {
		switch lvl {
		case gamedebug.VLogError:
			return 3
		case gamedebug.VLogWarn:
			return 2
		case gamedebug.VLogInfo:
			return 1
		default:
			return 0
		}
	}
	byName := make(map[string]*editor.VisualLogEntitySummary)
	for _, entry := range entries {
		if entry.Entity == "" {
			continue
		}
		sum := byName[entry.Entity]
		if sum == nil {
			sum = &editor.VisualLogEntitySummary{Entity: entry.Entity}
			byName[entry.Entity] = sum
		}
		sum.Entries++
		if rank(entry.Level) > rank(sum.MaxLevel) {
			sum.MaxLevel = entry.Level
		}
	}
	for _, shape := range shapes {
		if shape.Entity == "" {
			continue
		}
		sum := byName[shape.Entity]
		if sum == nil {
			sum = &editor.VisualLogEntitySummary{Entity: shape.Entity}
			byName[shape.Entity] = sum
		}
		sum.Shapes++
	}
	if len(byName) == 0 {
		return nil
	}
	out := make([]editor.VisualLogEntitySummary, 0, len(byName))
	for _, sum := range byName {
		out = append(out, *sum)
	}
	slices.SortFunc(out, func(a, b editor.VisualLogEntitySummary) int {
		return strings.Compare(a.Entity, b.Entity)
	})
	return out
}

type visualLogScrubArgs struct {
	Step         uint64  `json:"step"`
	Entity       *string `json:"entity"`
	Category     *string `json:"category"`
	Level        *string `json:"level"`
	Open         *bool   `json:"open"`
	IncludeImage bool    `json:"includeImage"`
}

func visualLogScrub(ctx context.Context, c *Call) (*Result, error) {
	var args visualLogScrubArgs
	if err := c.Decode(&args); err != nil {
		return nil, fmt.Errorf("visual_log_scrub: %w", err)
	}
	var lvlPtr *gamedebug.VLogLevel
	if args.Level != nil {
		lvl, err := validateVLogLevel(*args.Level)
		if err != nil {
			return nil, fmt.Errorf("visual_log_scrub: %w", err)
		}
		lvlPtr = &lvl
	}
	openPanel := true
	if args.Open != nil {
		openPanel = *args.Open
	}

	var (
		out     VisualLogScrubResult
		drawing *core.Drawing
		w, h    float32
		bg      core.Color
	)
	if err := c.Editor(ctx, func(ed *editor.Editor) error {
		ed.SetVisualLogOpen(openPanel)
		if _, _, ok := ed.VisualLogStepRange(); !ok {
			ed.RefreshVisualLog()
		}
		if args.Entity != nil {
			ed.SetVisualLogEntity(*args.Entity)
		}
		if args.Category != nil {
			ed.SetVisualLogCategory(*args.Category)
		}
		if lvlPtr != nil {
			ed.SetVisualLogLevel(*lvlPtr)
		}
		ed.SetVisualLogStep(args.Step)

		minS, maxS, _ := ed.VisualLogStepRange()
		step := ed.VisualLogStep()
		out = VisualLogScrubResult{
			Step:     step,
			MinStep:  minS,
			MaxStep:  maxS,
			Entity:   ed.VisualLogEntity(),
			Category: ed.VisualLogCategory(),
			Level:    ed.VisualLogLevel(),
			Entries:  ed.VisualLogVisibleEntries(),
			Shapes:   ed.VisualLogShapesAtStep(step),
		}
		if args.IncludeImage {
			w, h = ed.CanvasSize()
			if w <= 0 || h <= 0 {
				w, h = ed.ViewportSize()
			}
			bg = ed.Palette(nil).Viewport
			var d core.Drawing
			ed.DrawViewport(&d, core.Size{Width: core.Points(w), Height: core.Points(h)})
			drawing = &d
		}
		return nil
	}); err != nil {
		return nil, fmt.Errorf("visual_log_scrub: %w", err)
	}

	var png []byte
	if drawing != nil && w > 0 && h > 0 {
		rendered, err := gamemcp.RenderPNG(drawing, int(w), int(h), bg)
		if err != nil {
			return nil, fmt.Errorf("visual_log_scrub: render viewport: %w", err)
		}
		png = rendered.PNG
	}
	return &Result{
		Text:       fmt.Sprintf("Scrubbed Visual Log to step %d (%d entries, %d shapes).", out.Step, len(out.Entries), len(out.Shapes)),
		Structured: out,
		PNG:        png,
	}, nil
}
