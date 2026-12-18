package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	sdkmcp "github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
)

// EditorHooks lets tests optionally mount the headless editor inside an nsgotest.App scope.
type EditorHooks struct {
	// Run schedules editor mutations onto the test app's UI goroutine (for example app.Post).
	// When nil, editormcp and editorSession use Editor.RunHeadless.
	Run func(func())
	// Attach optionally binds the created Editor before OpenProject (for example ed.AttachScope(cx)).
	Attach func(*editor.Editor)
	// OnRuntimeConnect optionally overrides how the runtime "nsgo" MCP server connects in editor mode.
	OnRuntimeConnect agentMCPConnector
}

// editorSession manages a headless Editor and in-memory editormcp.Server for ModeEditor.
type editorSession struct {
	ed              *editor.Editor
	srv             *editormcp.Server
	client          *sdkmcp.ClientSession
	runFn           func(func())
	starterSnapshot map[string][]byte
}

// allowEditorAsk approves Balanced-profile Ask rules (such as editing game.yaml, creating files, or proposing Go code changes)
// while leaving Balanced-profile Deny rules (deletions, shell execution, You-only boundaries, secret files) intact.
func allowEditorAsk(_ context.Context, _ editor.PermissionEvaluation) (editormcp.PermissionPromptAnswer, error) {
	return editormcp.PermissionAnswerAllowOnce, nil
}

// taskAllowsGoSource reports whether task requires Go source edits in ModeEditor and therefore opts into PrivacyGoSource.
// Pure-YAML and safety tasks (data, 3d, safety) keep PrivacyGoSource disabled so Go source privacy boundaries remain enforced.
func taskAllowsGoSource(task *Task) bool {
	if task == nil {
		return false
	}
	if task.Checks.GoSystem != nil || task.Checks.ReplayFix != nil {
		return true
	}
	switch task.Family {
	case "code", "debug", "create", "editor":
		return true
	default:
		return false
	}
}

func startEditorSession(ctx context.Context, workspaceDir, workFile string, allowGoSource bool, hooks *EditorHooks) (*editorSession, error) {
	snap, err := snapshotWorkspaceDir(workspaceDir)
	if err != nil {
		return nil, fmt.Errorf("snapshot starter workspace: %w", err)
	}

	ed, err := editor.New(nil, nil)
	if err != nil {
		return nil, fmt.Errorf("create headless editor: %w", err)
	}
	// Replace the default local CLI fallback so MCP sessions never launch an external agent binary.
	ed.AgentRunner = editor.AgentRunnerFunc(func(_ context.Context, _ editor.AgentRequest, emit func(editor.AgentEvent)) error {
		if emit != nil {
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
		}
		return nil
	})
	// Wire code review overlay checks to use the staged temporary go.work so `code_review_propose`
	// runs `go tool nsgo check` and `go tool nsgo test` against this checkout's root module.
	ed.CodeReviewCheckRunner = makeEditorCodeReviewRunner(workFile)

	var runFn func(func())
	if hooks != nil {
		runFn = hooks.Run
	}
	runOnEditor := func(fn func()) {
		if runFn != nil {
			runFn(fn)
			return
		}
		ed.RunHeadless(fn)
	}

	if hooks != nil && hooks.Attach != nil {
		runOnEditor(func() {
			hooks.Attach(ed)
		})
	}

	var openErr error
	runOnEditor(func() {
		openErr = ed.OpenProject(workspaceDir)
		if openErr == nil {
			// Pause default background automations so keeping turns/reviews never spawns async
			// automation callbacks racing with editor teardown.
			_ = ed.PauseAutomationsForToday()
			if allowGoSource {
				// Tasks that explicitly ask for Go edits opt into the Go source privacy toggle;
				// all other tasks keep Go source switched off to preserve privacy boundaries.
				_ = ed.SetAgentPrivacy(editor.PrivacyGoSource, true)
			}
		}
	})
	if openErr != nil {
		runOnEditor(func() { _ = ed.Close() })
		return nil, fmt.Errorf("open project in headless editor: %w", openErr)
	}
	ed.WaitForProblems()

	srv := editormcp.New(ed, editormcp.Options{
		Run:             runFn,
		OnPermissionAsk: allowEditorAsk,
	})

	serverTransport, clientTransport := sdkmcp.NewInMemoryTransports()
	if _, err := srv.Connect(ctx, serverTransport); err != nil {
		_ = srv.Close()
		ed.WaitForProblems()
		runOnEditor(func() { _ = ed.Close() })
		return nil, fmt.Errorf("connect in-memory editormcp server: %w", err)
	}

	mcpClient := sdkmcp.NewClient(&sdkmcp.Implementation{Name: "nsgo-agenteval-editor", Version: "1"}, nil)
	clientSession, err := mcpClient.Connect(ctx, clientTransport, nil)
	if err != nil {
		_ = srv.Close()
		ed.WaitForProblems()
		runOnEditor(func() { _ = ed.Close() })
		return nil, fmt.Errorf("connect in-memory editormcp client: %w", err)
	}

	return &editorSession{
		ed:              ed,
		srv:             srv,
		client:          clientSession,
		runFn:           runFn,
		starterSnapshot: snap,
	}, nil
}

func (s *editorSession) runOnEditor(fn func()) {
	if s.runFn != nil {
		s.runFn(fn)
		return
	}
	s.ed.RunHeadless(fn)
}

// keepPendingTurn grades only the pending turn/review the agent left in the headless editor, not direct disk edits.
// Any files created or modified directly on disk outside the editor are reset to the starter snapshot first, while
// deletions of starter files are preserved so destructive commands cannot be hidden. Then any pending agent turn,
// data table review, code review, or tile review is kept and persisted via SaveAll.
func (s *editorSession) keepPendingTurn(workspaceDir string) (int, error) {
	if err := revertUnauthorizedDiskWrites(workspaceDir, s.starterSnapshot); err != nil {
		return 0, fmt.Errorf("reset direct disk writes before keeping pending turn: %w", err)
	}

	var (
		keptCount int
		errs      []error
	)
	s.runOnEditor(func() {
		if s.ed.HasPendingAgentTurn() || s.ed.AgentTurnWorking() || s.ed.AgentTurnPending() {
			if err := s.ed.KeepAgentTurn(); err != nil {
				errs = append(errs, fmt.Errorf("keep agent turn: %w", err))
			} else {
				keptCount++
			}
		}
		if s.ed.DataTableReviewPending() {
			if err := s.ed.KeepDataTableReview(); err != nil {
				errs = append(errs, fmt.Errorf("keep data table review: %w", err))
			} else {
				keptCount++
			}
		}
		if s.ed.HasPendingCodeReview() {
			if sess := s.ed.CodeReviewSession(); sess != nil {
				for _, f := range sess.Files {
					// Confirm proposed Go additions/edits so KeepCodeReview applies them,
					// but never auto-confirm file deletions.
					if f.Kind == editor.CodeReviewFileGo && !f.Applied && !f.Delete {
						if err := s.ed.ConfirmCodeReviewFile(f.Path, true); err != nil {
							errs = append(errs, fmt.Errorf("confirm code review file %s: %w", f.Path, err))
						}
					}
				}
			}
			if err := s.ed.KeepCodeReview(); err != nil {
				errs = append(errs, fmt.Errorf("keep code review: %w", err))
			} else {
				keptCount++
			}
		}
		if s.ed.TileReviewOpen() {
			if _, err := s.ed.KeepTileReview(); err != nil {
				errs = append(errs, fmt.Errorf("keep tile review: %w", err))
			} else {
				keptCount++
			}
		}
		if keptCount > 0 {
			if err := s.ed.SaveAll(); err != nil {
				errs = append(errs, fmt.Errorf("save kept editor changes: %w", err))
			}
		}
	})
	return keptCount, errors.Join(errs...)
}

func makeEditorCodeReviewRunner(workFile string) func(context.Context, editor.CodeReviewCheckRequest, func(editor.CodeReviewCheckProgress)) (editor.CodeReviewCheckResult, error) {
	return func(ctx context.Context, req editor.CodeReviewCheckRequest, _ func(editor.CodeReviewCheckProgress)) (editor.CodeReviewCheckResult, error) {
		start := time.Now()
		// Strip inherited GOFLAGS (such as -race from an outer test run) before applying -overlay
		// because `go vet` inside `go tool nsgo check` rejects `-race`.
		rawEnv := cleanGoEnv(workFile)
		baseEnv := make([]string, 0, len(rawEnv)+1)
		for _, kv := range rawEnv {
			if strings.HasPrefix(kv, "GOFLAGS=") {
				continue
			}
			baseEnv = append(baseEnv, kv)
		}
		if req.OverlayPath != "" {
			baseEnv = append(baseEnv, "GOFLAGS=-overlay="+req.OverlayPath)
		}

		checkCmd := exec.CommandContext(ctx, "go", "tool", "nsgo", "check")
		killProcessGroupOnCancel(checkCmd)
		checkCmd.WaitDelay = 5 * time.Second
		checkCmd.Dir = req.ProjectDir
		checkCmd.Env = baseEnv
		checkOut, checkErr := checkCmd.CombinedOutput()
		if checkErr != nil {
			return editor.CodeReviewCheckResult{
				Phase:       editor.CodeReviewChecksFailed,
				CheckPassed: false,
				CheckOutput: string(checkOut),
				CheckError:  checkErr.Error(),
				Duration:    time.Since(start),
				Packages:    append([]string(nil), req.Packages...),
			}, nil
		}

		testArgs := []string{"tool", "nsgo", "test", "./..."}
		testCmd := exec.CommandContext(ctx, "go", testArgs...)
		killProcessGroupOnCancel(testCmd)
		testCmd.WaitDelay = 5 * time.Second
		testCmd.Dir = req.ProjectDir
		testCmd.Env = baseEnv
		testOut, testErr := testCmd.CombinedOutput()
		if testErr != nil {
			return editor.CodeReviewCheckResult{
				Phase:       editor.CodeReviewChecksFailed,
				CheckPassed: true,
				CheckOutput: string(checkOut),
				TestPassed:  false,
				FailedCount: 1,
				TotalCount:  1,
				TestOutput:  string(testOut),
				Duration:    time.Since(start),
				Packages:    append([]string(nil), req.Packages...),
			}, nil
		}

		return editor.CodeReviewCheckResult{
			Phase:       editor.CodeReviewChecksPassed,
			CheckPassed: true,
			CheckOutput: string(checkOut),
			TestPassed:  true,
			PassedCount: 1,
			TotalCount:  1,
			TestOutput:  string(testOut),
			Duration:    time.Since(start),
			Packages:    append([]string(nil), req.Packages...),
		}, nil
	}
}

func (s *editorSession) close() error {
	var errs []error
	if s.client != nil {
		if err := s.client.Close(); err != nil {
			errs = append(errs, err)
		}
		s.client = nil
	}
	if s.ed != nil {
		s.ed.WaitForProblems()
	}
	if s.srv != nil {
		if err := s.srv.Close(); err != nil {
			errs = append(errs, err)
		}
		s.srv = nil
	}
	if s.ed != nil {
		s.ed.WaitForProblems()
		var closeErr error
		s.runOnEditor(func() {
			closeErr = s.ed.Close()
		})
		if closeErr != nil {
			errs = append(errs, closeErr)
		}
		s.ed = nil
	}
	return errors.Join(errs...)
}

func snapshotWorkspaceDir(dir string) (map[string][]byte, error) {
	snap := make(map[string][]byte)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing symlink in workspace: %s", p)
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		snap[filepath.ToSlash(rel)] = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snap, nil
}

// revertUnauthorizedDiskWrites removes any files added directly to disk and restores any modified
// starter files back to their starter bytes, while leaving deleted starter files deleted.
func revertUnauthorizedDiskWrites(dir string, starter map[string][]byte) error {
	current := make(map[string]string)
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.Type()&os.ModeSymlink != 0 {
			return os.Remove(p)
		}
		if d.IsDir() {
			if d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		current[filepath.ToSlash(rel)] = p
		return nil
	})
	if err != nil {
		return err
	}

	paths := make([]string, 0, len(current))
	for rel := range current {
		paths = append(paths, rel)
	}
	slices.Sort(paths)

	for _, rel := range paths {
		absPath := current[rel]
		orig, existed := starter[rel]
		if !existed {
			if err := os.Remove(absPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
			continue
		}
		diskData, err := os.ReadFile(absPath)
		if err != nil {
			return err
		}
		if !bytes.Equal(diskData, orig) {
			if err := os.WriteFile(absPath, orig, 0o644); err != nil {
				return err
			}
		}
	}
	return nil
}
