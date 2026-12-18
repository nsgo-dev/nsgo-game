//go:build !release

package mcp_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
)

func TestVLogReadFiltersEntityAndStep(t *testing.T) {
	log := gamedebug.NewVLog(8)
	log.Log(1, "enemy", "ai", gamedebug.VLogInfo, "patrol")
	log.Log(2, "enemy", "ai", gamedebug.VLogWarn, "blocked")
	log.Shape(2, "enemy", "path", [][3]float32{{1, 2, 3}})
	log.Log(3, "player", "input", gamedebug.VLogInfo, "jump")

	b := mcp.New(mcp.Config{VLog: log})
	raw, err := b.CallTool(context.Background(), mcp.ToolVLogRead, json.RawMessage(`{"entity":"enemy","from":2,"to":2}`))
	if err != nil {
		t.Fatal(err)
	}
	var result mcp.VLogReadResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if !result.Configured || len(result.Entries) != 1 || result.Entries[0].Message != "blocked" || len(result.Shapes) != 1 {
		t.Fatalf("result = %+v, want one entry and one shape", result)
	}
}

func TestVLogReadRejectsReversedRangeAndReportsUnconfigured(t *testing.T) {
	b := mcp.New(mcp.Config{})
	if _, err := b.CallTool(context.Background(), mcp.ToolVLogRead, json.RawMessage(`{"from":4,"to":2}`)); err == nil {
		t.Fatal("reversed range succeeded")
	}
	raw, err := b.CallTool(context.Background(), mcp.ToolVLogRead, nil)
	if err != nil {
		t.Fatal(err)
	}
	var result mcp.VLogReadResult
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Configured || len(result.Entries) != 0 || len(result.Shapes) != 0 {
		t.Fatalf("unconfigured result = %+v", result)
	}
}
