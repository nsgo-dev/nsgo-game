package gamecli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	_ "image/png"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"slices"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editorcmd"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"go.yaml.in/yaml/v3"
)

const releaseCheckVersion = 1

type releaseCheckReport struct {
	Version  int            `yaml:"version"`
	Tag      string         `yaml:"tag"`
	OS       string         `yaml:"os"`
	Template string         `yaml:"template"`
	Passed   bool           `yaml:"passed"`
	Checks   []releaseCheck `yaml:"checks"`
}

type releaseCheck struct {
	Name       string `yaml:"name"`
	Status     string `yaml:"status"`
	DurationMS int64  `yaml:"duration_ms"`
	Error      string `yaml:"error,omitempty"`
}

var documentedMCPTools = []string{
	editormcp.ToolGameCheck,
	editormcp.ToolGamePlaytest,
	editormcp.ToolPlaytestDefine,
	editormcp.ToolSceneEdit,
	editormcp.ToolSceneRead,
	editormcp.ToolSelectionGet,
	editormcp.ToolStatesTest,
	editormcp.ToolStatesWrite,
	editormcp.ToolTilesetEdit,
	editormcp.ToolTilesetRead,
	editormcp.ToolViewportImage,
}

func runMCPReleaseSelftest(a *app, dir, out string) error {
	if out == "" {
		out = "release-check.yaml"
	}
	template := filepath.Base(filepath.Clean(dir))
	if abs, absErr := filepath.Abs(dir); absErr == nil {
		template = filepath.Base(abs)
	}
	rep := releaseCheckReport{Version: releaseCheckVersion, Tag: buildTag(), OS: runtime.GOOS, Template: template, Passed: true}
	writeEarlyFailure := func(name string, began time.Time, runErr error) error {
		rep.Passed = false
		rep.Checks = append(rep.Checks, releaseCheck{Name: name, Status: "fail", DurationMS: time.Since(began).Milliseconds(), Error: runErr.Error()})
		data, reportErr := yaml.Marshal(rep)
		if reportErr == nil {
			reportErr = os.WriteFile(out, data, 0o644)
		}
		if reportErr != nil {
			return errors.Join(runErr, fmt.Errorf("write release-check report: %w", reportErr))
		}
		return runErr
	}
	began := time.Now()
	root, err := editormcp.ProjectRoot(dir)
	if err != nil {
		return writeEarlyFailure("project", began, err)
	}
	evidenceDir := filepath.Dir(out)
	// Keep the endpoint private to this invocation. A short temporary path also
	// works on platforms with a small Unix-domain socket path limit.
	began = time.Now()
	endpointDir, err := os.MkdirTemp("", "gmcp")
	if err != nil {
		return writeEarlyFailure("endpoint", began, err)
	}
	previousEndpointDir, hadEndpointDir := os.LookupEnv(editormcp.EndpointDirEnv)
	if err := os.Setenv(editormcp.EndpointDirEnv, endpointDir); err != nil {
		_ = os.RemoveAll(endpointDir)
		return writeEarlyFailure("endpoint", began, err)
	}
	defer func() {
		if hadEndpointDir {
			_ = os.Setenv(editormcp.EndpointDirEnv, previousEndpointDir)
		} else {
			_ = os.Unsetenv(editormcp.EndpointDirEnv)
		}
		_ = os.RemoveAll(endpointDir)
	}()
	check := func(name string, fn func() error) {
		began := time.Now()
		item := releaseCheck{Name: name, Status: "pass"}
		if err := fn(); err != nil {
			item.Status, item.Error, rep.Passed = "fail", err.Error(), false
		}
		item.DurationMS = time.Since(began).Milliseconds()
		rep.Checks = append(rep.Checks, item)
	}

	var ed *editor.Editor
	var srv *editormcp.Server
	var client *mcp.ClientSession
	var cancel context.CancelFunc
	var transcript *os.File
	var sceneAvailable bool
	var viewportPNG []byte
	defer func() {
		if cancel != nil {
			cancel()
		}
		if client != nil {
			_ = client.Close()
		}
		if transcript != nil {
			_ = transcript.Close()
			_ = os.Remove(transcript.Name())
		}
		if srv != nil {
			ed.RunHeadless(func() { _ = srv.Close() })
		}
		if ed != nil {
			_ = ed.Close()
		}
	}()

	check("project", func() error {
		_, err := os.Stat(filepath.Join(root, "game.yaml"))
		return err
	})
	check("editor-host", func() error {
		var err error
		ed, err = editorcmd.New(editorcmd.Options{})
		if err != nil {
			return err
		}
		ed.RunHeadless(func() {
			if err = ed.OpenProject(root); err != nil {
				return
			}
			sceneAvailable = ed.ScenePath != "" && ed.Doc != nil
			srv = editormcp.New(ed, editormcp.Options{OnPermissionAsk: func(context.Context, editor.PermissionEvaluation) (editormcp.PermissionPromptAnswer, error) {
				return editormcp.PermissionAnswerAllowOnce, nil
			}})
			err = srv.Open()
		})
		return err
	})
	check("mcp-client", func() error {
		if srv == nil {
			return fmt.Errorf("editor host did not start")
		}
		var err error
		transcript, err = os.CreateTemp(evidenceDir, ".release-check-mcp-*.txt")
		if err != nil {
			return err
		}
		st, ct := mcp.NewInMemoryTransports()
		ctx, c := context.WithCancel(context.Background())
		cancel = c
		go func() { _ = editormcp.NewProxy(root).Run(ctx, st) }()
		transport := &mcp.LoggingTransport{Transport: ct, Writer: transcript}
		client, err = mcp.NewClient(&mcp.Implementation{Name: "release-selftest"}, nil).Connect(context.Background(), transport, nil)
		if err != nil {
			c()
			return err
		}
		return nil
	})

	if client != nil {
		check("documented-tools", func() error {
			got := make([]string, 0, len(documentedMCPTools))
			for tool, err := range client.Tools(context.Background(), nil) {
				if err != nil {
					return err
				}
				got = append(got, tool.Name)
			}
			slices.Sort(got)
			for _, want := range documentedMCPTools {
				if !slices.Contains(got, want) {
					return fmt.Errorf("documented MCP tool %q is missing", want)
				}
			}
			return nil
		})
		check("game-check", func() error { return callSelftestTool(client, editormcp.ToolGameCheck, nil) })
		if sceneAvailable {
			var before string
			var readErr error
			check("scene-read", func() error {
				before, readErr = selftestToolText(client, editormcp.ToolSceneRead, nil)
				return readErr
			})
			if readErr == nil {
				check("scene-edit-round-trip", func() error {
					return checkSelftestSceneEdit(client, before, func() { ed.RunHeadless(func() { ed.Undo() }) })
				})
			} else {
				rep.Checks = append(rep.Checks, releaseCheck{Name: "scene-edit-round-trip", Status: "skip"})
			}
			check("viewport-image", func() error {
				res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: editormcp.ToolViewportImage})
				if err != nil {
					return err
				}
				for _, content := range res.Content {
					if imageContent, ok := content.(*mcp.ImageContent); ok && imageContent.MIMEType == "image/png" {
						cfg, _, err := image.DecodeConfig(bytes.NewReader(imageContent.Data))
						if err != nil || cfg.Width == 0 || cfg.Height == 0 {
							return fmt.Errorf("viewport_image returned invalid PNG: %v", err)
						}
						viewportPNG = append(viewportPNG[:0], imageContent.Data...)
						return nil
					}
				}
				return fmt.Errorf("viewport_image returned no PNG")
			})
		} else {
			rep.Checks = append(rep.Checks,
				releaseCheck{Name: "scene-read", Status: "skip"},
				releaseCheck{Name: "scene-edit-round-trip", Status: "skip"},
				releaseCheck{Name: "viewport-image", Status: "skip"},
			)
		}
		if _, err := os.Stat(filepath.Join(root, "playtest.yaml")); err == nil {
			check("game-playtest", func() error {
				return callSelftestTool(client, editormcp.ToolGamePlaytest, map[string]any{"count": 1, "out": "release-check-playtest.yaml"})
			})
		}
	}

	data, err := yaml.Marshal(rep)
	if err != nil {
		return err
	}
	if err := os.WriteFile(out, data, 0o644); err != nil {
		return err
	}
	var viewportErr error
	if len(viewportPNG) > 0 {
		viewportErr = os.WriteFile(filepath.Join(evidenceDir, "release-check-viewport.png"), viewportPNG, 0o644)
	}
	fmt.Fprintf(a.stdout, "release MCP selftest: %s (%s)\n", map[bool]string{true: "passed", false: "failed"}[rep.Passed], out)
	if !rep.Passed {
		if client != nil {
			_ = client.Close()
			client = nil
		}
		return errors.Join(fmt.Errorf("release MCP selftest failed"), viewportErr, writeReleaseCheckDiagnostics(a, root, evidenceDir, transcript))
	}
	return viewportErr
}

func checkSelftestSceneEdit(client *mcp.ClientSession, before string, undo func()) error {
	const id = "__release_selftest__"
	if err := callSelftestTool(client, editormcp.ToolSceneEdit, map[string]any{"edits": []any{map[string]any{"op": "add", "object": map[string]any{"id": id, "name": "Release selftest"}}}}); err != nil {
		return err
	}
	after, err := selftestToolText(client, editormcp.ToolSceneRead, nil)
	undo()
	if err != nil {
		return err
	}
	if !strings.Contains(after, id) {
		return fmt.Errorf("scene_read did not contain added object")
	}
	restored, err := selftestToolText(client, editormcp.ToolSceneRead, nil)
	if err != nil {
		return err
	}
	if restored != before {
		return fmt.Errorf("scene_edit undo did not restore scene_read output")
	}
	return nil
}

func writeReleaseCheckDiagnostics(a *app, root, dir string, transcript *os.File) error {
	var transcriptErr error
	if transcript != nil {
		transcriptErr = transcript.Close()
		if transcriptErr == nil {
			transcriptErr = os.Rename(transcript.Name(), filepath.Join(dir, "release-check-mcp.txt"))
		}
	}
	checkLog, err := os.OpenFile(filepath.Join(dir, "release-check-game-check.txt"), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return errors.Join(transcriptErr, err)
	}
	checkApp := *a
	checkApp.stdout, checkApp.stderr = checkLog, checkLog
	flags := newFlagSet(checkCommand, checkLog)
	check := defineCheck(&checkApp, flags)
	if err := flags.Parse([]string{root}); err != nil {
		return errors.Join(transcriptErr, err, checkLog.Close())
	}
	exit := 0
	if checkErr := check(); checkErr != nil {
		exit = 1
		_, err = fmt.Fprintf(checkLog, "game check: %v\n", checkErr)
	}
	_, statusErr := fmt.Fprintf(checkLog, "game check exit status: %d\n", exit)
	return errors.Join(transcriptErr, err, statusErr, checkLog.Close())
}

func callSelftestTool(client *mcp.ClientSession, name string, args any) error {
	_, err := selftestToolText(client, name, args)
	return err
}

func selftestToolText(client *mcp.ClientSession, name string, args any) (string, error) {
	res, err := client.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, content := range res.Content {
		if text, ok := content.(*mcp.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	if res.IsError {
		return "", fmt.Errorf("%s returned an error: %s", name, b.String())
	}
	return b.String(), nil
}

func buildTag() string {
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return info.Main.Version
	}
	return "devel"
}

func decodeReleaseCheckReport(data []byte) (releaseCheckReport, error) {
	var report releaseCheckReport
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	err := decoder.Decode(&report)
	return report, err
}
