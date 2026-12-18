package editormcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

func TestVisualLogMCPQueryAndScrub(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Write a .vlog.jsonl file inside the project's replays/ directory.
	vlog := gamedebug.NewVLog(16)
	vlog.Logf(10, "guard", "ai", gamedebug.VLogInfo, "patrol")
	vlog.Logf(11, "guard", "nav", gamedebug.VLogWarn, "obstacle detected")
	vlog.Logf(12, "guard", "nav", gamedebug.VLogError, "path failed")
	vlog.Logf(12, "player", "stats", gamedebug.VLogInfo, "hp=90")
	vlog.Path(10, "guard", [][3]float32{{10, 10, 0}, {50, 10, 0}})
	vlog.Box(12, "guard", [3]float32{40, 40, 0}, [3]float32{80, 80, 0})

	var buf bytes.Buffer
	if err := vlog.WriteJSONL(&buf); err != nil {
		t.Fatal(err)
	}
	replaysDir := filepath.Join(f.dir, "replays")
	if err := os.MkdirAll(replaysDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(replaysDir, "level-12.vlog.jsonl"), buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Query with file load, entity, category, level, and step range filters.
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: editormcp.ToolVisualLogQuery,
		Arguments: map[string]any{
			"file":      "replays/level-12.vlog.jsonl",
			"entity":    "guard",
			"category":  "nav",
			"level":     "error",
			"from_step": 10,
			"to_step":   12,
		},
	})
	if err != nil {
		t.Fatalf("visual_log_query call failed: %v", err)
	}
	if res.IsError {
		t.Fatalf("visual_log_query returned error: %+v", res.Content)
	}
	var qOut editormcp.VisualLogQueryResult
	raw, _ := json.Marshal(res.StructuredContent)
	if err := json.Unmarshal(raw, &qOut); err != nil {
		t.Fatalf("unmarshal query result: %v", err)
	}
	if !qOut.Loaded || qOut.MinStep != 10 || qOut.MaxStep != 12 {
		t.Fatalf("unexpected range: %+v", qOut)
	}
	if len(qOut.Entries) != 1 || qOut.Entries[0].Message != "path failed" {
		t.Fatalf("filtered entries = %+v, want 1 error entry", qOut.Entries)
	}
	if len(qOut.Shapes) != 2 {
		t.Fatalf("shapes for guard in 10..12 = %d, want 2", len(qOut.Shapes))
	}

	// 2. Reject reversed step range.
	badRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: editormcp.ToolVisualLogQuery,
		Arguments: map[string]any{
			"from_step": 20,
			"to_step":   10,
		},
	})
	if err == nil && !badRes.IsError {
		t.Fatal("expected error for reversed step range")
	}

	// 3. Scrub to step 12 with viewport PNG included.
	scrubRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name: editormcp.ToolVisualLogScrub,
		Arguments: map[string]any{
			"step":         12,
			"entity":       "guard",
			"includeImage": true,
		},
	})
	if err != nil {
		t.Fatalf("visual_log_scrub failed: %v", err)
	}
	if scrubRes.IsError {
		t.Fatalf("visual_log_scrub returned error: %+v", scrubRes.Content)
	}
	var sOut editormcp.VisualLogScrubResult
	sRaw, _ := json.Marshal(scrubRes.StructuredContent)
	if err := json.Unmarshal(sRaw, &sOut); err != nil {
		t.Fatalf("unmarshal scrub result: %v", err)
	}
	if sOut.Step != 12 || sOut.Entity != "guard" || len(sOut.Shapes) != 1 || sOut.Shapes[0].Kind != gamedebug.VLogShapeBox {
		t.Fatalf("unexpected scrub result: %+v", sOut)
	}
	hasImage := false
	for _, content := range scrubRes.Content {
		if ic, ok := content.(*mcp.ImageContent); ok && len(ic.Data) > 0 && strings.EqualFold(ic.MIMEType, "image/png") {
			hasImage = true
		}
	}
	if !hasImage {
		t.Fatal("expected PNG ImageContent from visual_log_scrub with includeImage=true")
	}

	// 4. Verify File is project-relative and Entities respects query search independently of panel search.
	if qOut.File != "replays/level-12.vlog.jsonl" {
		t.Fatalf("visual_log_query File = %q, want project-relative replays/level-12.vlog.jsonl", qOut.File)
	}
	f.ed.SetVisualLogSearch("only-matches-nothing")
	qAll, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      editormcp.ToolVisualLogQuery,
		Arguments: map[string]any{},
	})
	if err != nil || qAll.IsError {
		t.Fatalf("visual_log_query with stale UI search failed: err=%v res=%+v", err, qAll)
	}
	var qAllOut editormcp.VisualLogQueryResult
	rawAll, _ := json.Marshal(qAll.StructuredContent)
	if err := json.Unmarshal(rawAll, &qAllOut); err != nil {
		t.Fatal(err)
	}
	if len(qAllOut.Entities) != 2 {
		t.Fatalf("visual_log_query Entities = %+v, want 2 entities independent of panel search", qAllOut.Entities)
	}

	// 5. Reject path traversal, non-jsonl files, invalid level, and negative steps.
	for _, tc := range []struct {
		name string
		tool string
		args map[string]any
	}{
		{"path traversal", editormcp.ToolVisualLogQuery, map[string]any{"file": "../outside.vlog.jsonl"}},
		{"non-jsonl", editormcp.ToolVisualLogQuery, map[string]any{"file": "game.yaml"}},
		{"invalid query level", editormcp.ToolVisualLogQuery, map[string]any{"level": "fatal"}},
		{"negative from_step", editormcp.ToolVisualLogQuery, map[string]any{"from_step": -1}},
		{"invalid scrub level", editormcp.ToolVisualLogScrub, map[string]any{"step": 10, "level": "debug"}},
		{"negative scrub step", editormcp.ToolVisualLogScrub, map[string]any{"step": -5}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: tc.tool, Arguments: tc.args})
			if err == nil && !r.IsError {
				t.Fatalf("%s(%+v) succeeded, want error", tc.tool, tc.args)
			}
		})
	}

	// 6. visual_log_scrub with open=false closes the Visual Log panel.
	closeRes, err := cs.CallTool(context.Background(), &mcp.CallToolParams{
		Name:      editormcp.ToolVisualLogScrub,
		Arguments: map[string]any{"step": 10, "open": false},
	})
	if err != nil || closeRes.IsError {
		t.Fatalf("visual_log_scrub(open=false) failed: err=%v res=%+v", err, closeRes)
	}
	if f.ed.VisualLogOpen() {
		t.Fatal("VisualLogOpen() = true after visual_log_scrub(open=false), want false")
	}
}
