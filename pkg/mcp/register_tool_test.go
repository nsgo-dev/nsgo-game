//go:build !release

package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestBridgeRegisterToolsBeforeAndAfterAttach(t *testing.T) {
	b := mcp.New(mcp.Config{})
	emptySchema := json.RawMessage(`{"type":"object","additionalProperties":false}`)
	preTool := automation.Tool{
		Name:        "custom_pre_tool",
		Description: "Registered before Attach.",
		InputSchema: emptySchema,
		Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
			return map[string]string{"phase": "pre"}, nil
		},
	}
	if err := b.RegisterTool(preTool); err != nil {
		t.Fatalf("RegisterTool(pre): %v", err)
	}

	// Duplicate, empty name, nil handler, and nil bridge are refused.
	if err := (*mcp.Bridge)(nil).RegisterTool(preTool); !errors.Is(err, mcp.ErrNilBridge) {
		t.Fatalf("nil bridge err = %v, want ErrNilBridge", err)
	}
	if err := b.RegisterTool(automation.Tool{Handler: preTool.Handler}); !errors.Is(err, mcp.ErrEmptyToolName) {
		t.Fatalf("empty name err = %v, want ErrEmptyToolName", err)
	}
	if err := b.RegisterTool(automation.Tool{Name: "   ", Handler: preTool.Handler}); !errors.Is(err, mcp.ErrEmptyToolName) {
		t.Fatalf("whitespace name err = %v, want ErrEmptyToolName", err)
	}
	// Nil bridge accessors are safe no-ops.
	if (*mcp.Bridge)(nil).ScreenshotDir() != "" {
		t.Fatal("nil bridge ScreenshotDir non-empty")
	}
	if _, ok := (*mcp.Bridge)(nil).Viewport(); ok {
		t.Fatal("nil bridge Viewport reported ok")
	}
	if sz := (*mcp.Bridge)(nil).ViewSize(); sz.Width != 0 || sz.Height != 0 {
		t.Fatalf("nil bridge ViewSize = %+v", sz)
	}
	if err := b.RegisterTool(automation.Tool{Name: "custom_no_handler"}); err == nil {
		t.Fatal("missing handler unexpectedly succeeded")
	}
	if err := b.RegisterTool(preTool); !errors.Is(err, mcp.ErrDuplicateTool) {
		t.Fatalf("duplicate extra tool err = %v, want ErrDuplicateTool", err)
	}
	if err := b.RegisterTool(automation.Tool{Name: mcp.ToolScenesList, Handler: preTool.Handler}); !errors.Is(err, mcp.ErrDuplicateTool) {
		t.Fatalf("duplicate builtin tool err = %v, want ErrDuplicateTool", err)
	}
	// Batch duplicate validation is atomic: nothing is added when a second entry fails.
	if err := b.RegisterTools(
		automation.Tool{Name: "custom_atomic_a", Handler: preTool.Handler},
		automation.Tool{Name: "custom_atomic_a", Handler: preTool.Handler},
	); !errors.Is(err, mcp.ErrDuplicateTool) {
		t.Fatalf("duplicate in batch err = %v, want ErrDuplicateTool", err)
	}
	if _, err := b.CallTool(context.Background(), "custom_atomic_a", nil); err == nil {
		t.Fatal("atomic batch left partial tool registered")
	}

	var rootScope *core.Scope
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rootScope = cx
		if err := b.Attach(cx); err != nil {
			t.Errorf("Attach: %v", err)
		}
		return core.View{}
	})

	// Register a second tool after Attach and call both over automation.Call.
	var (
		regErr  error
		preRaw  json.RawMessage
		postRaw json.RawMessage
		preErr  error
		postErr error
	)
	app.Post(func() {
		regErr = b.RegisterTool(automation.Tool{
			Name:        "custom_post_tool",
			Description: "Registered after Attach.",
			InputSchema: emptySchema,
			Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
				return map[string]string{"phase": "post"}, nil
			},
		})
		preRaw, preErr = automation.Call(rootScope, t.Context(), "custom_pre_tool", nil)
		postRaw, postErr = automation.Call(rootScope, t.Context(), "custom_post_tool", nil)
	})
	app.Settle()

	if regErr != nil {
		t.Fatalf("RegisterTool(post): %v", regErr)
	}
	if preErr != nil || string(preRaw) != `{"phase":"pre"}` {
		t.Fatalf("pre call = %s, err = %v", preRaw, preErr)
	}
	if postErr != nil || string(postRaw) != `{"phase":"post"}` {
		t.Fatalf("post call = %s, err = %v", postRaw, postErr)
	}

	// If a live batch fails midway on an attached scope, earlier tools in that batch are rolled back cleanly.
	var (
		extErr      error
		rollbackErr error
		orphanErr   error
	)
	app.Post(func() {
		extErr = automation.Register(rootScope, automation.Tool{
			Name:        "external_conflict_tool",
			Description: "Pre-registered directly on root scope.",
			InputSchema: emptySchema,
			Handler: func(_ context.Context, _ json.RawMessage) (any, error) {
				return map[string]string{"owner": "external"}, nil
			},
		})
		rollbackErr = b.RegisterTools(
			automation.Tool{
				Name:        "batch_should_rollback",
				Description: "Must be rolled back when sibling fails.",
				InputSchema: emptySchema,
				Handler:     preTool.Handler,
			},
			automation.Tool{
				Name:        "external_conflict_tool",
				Description: "Conflicts with rootScope tool.",
				InputSchema: emptySchema,
				Handler:     preTool.Handler,
			},
		)
		_, orphanErr = automation.Call(rootScope, t.Context(), "batch_should_rollback", nil)
	})
	app.Settle()

	if extErr != nil {
		t.Fatalf("external automation.Register: %v", extErr)
	}
	if rollbackErr == nil {
		t.Fatal("expected RegisterTools to fail on external duplicate")
	}
	if orphanErr == nil {
		t.Fatal("batch_should_rollback was left registered after batch failure")
	}
	if _, err := b.CallTool(context.Background(), "batch_should_rollback", nil); err == nil {
		t.Fatal("batch_should_rollback was left in Bridge.Tools after batch failure")
	}
}

func TestBridgeRegisterToolsConcurrentRace(t *testing.T) {
	b := mcp.New(mcp.Config{})
	handler := func(_ context.Context, _ json.RawMessage) (any, error) {
		return map[string]bool{"ok": true}, nil
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func(id int) {
			defer wg.Done()
			for j := range 10 {
				_ = b.RegisterTool(automation.Tool{
					Name:    fmt.Sprintf("concurrent_tool_%d_%d", id, j),
					Handler: handler,
				})
			}
		}(i)
		go func() {
			defer wg.Done()
			for range 10 {
				_ = b.Tools()
			}
		}()
	}
	wg.Wait()
	if got := len(b.Tools()); got < 80 {
		t.Fatalf("len(b.Tools()) = %d, expected at least 80 concurrent tools", got)
	}
}
