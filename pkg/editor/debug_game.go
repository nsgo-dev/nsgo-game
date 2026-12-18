package editor

import (
	"errors"
	"fmt"
	"net"
	"path/filepath"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/godebug"
)

// ErrNoDebugSession is returned by CopyDebugAttachConfig and WriteVSCodeDebugConfig when no game running under Delve has announced its listen address.
var ErrNoDebugSession = errors.New("editor: no game running under Delve has announced its listen address")

// DebugGame launches the open project with `go tool game dev -debug`, which runs the game under the Delve debugger on the native target. It uses the editor's RunStartAtOpenScene and RunWithAutomation settings, as RunGame does.
func (e *Editor) DebugGame() error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	return e.RunGameWith(RunGameOptions{
		StartAtOpenScene: e.RunStartAtOpenScene(),
		Automation:       e.RunWithAutomation(),
		Debug:            true,
	})
}

// GameDebugAddress reports the listen address Delve announced for the game running under RunGameWith with Debug, such as "127.0.0.1:40000", or "" when no debug run is active or Delve has not announced its address yet. The address stays the same across nsgo dev's rebuilds, so an attached IDE can reconnect to it.
func (e *Editor) GameDebugAddress() string {
	if e == nil {
		return ""
	}
	e.gameRun.mu.Lock()
	defer e.gameRun.mu.Unlock()
	if e.gameRun.active == nil {
		return ""
	}
	return e.gameRun.active.debugAddress
}

// DebugAttachConfig returns the VS Code launch configuration JSON that attaches to the running debug session's Delve address, or "" when there is none.
func (e *Editor) DebugAttachConfig() string {
	host, port, ok := e.debugHostPort()
	if !ok {
		return ""
	}
	return godebug.AttachConfigJSON(host, port)
}

// CopyDebugAttachConfig copies the VS Code attach configuration for the running debug session to the clipboard.
func (e *Editor) CopyDebugAttachConfig() error {
	if e == nil {
		return errors.New("editor: nil editor")
	}
	cfg := e.DebugAttachConfig()
	if cfg == "" {
		return ErrNoDebugSession
	}
	if e.WriteClipboard != nil {
		e.WriteClipboard(cfg)
	} else if e.scope != nil {
		e.scope.SetClipboard(cfg)
	}
	e.Status = "Copied Delve attach configuration"
	e.notify()
	return nil
}

// WriteVSCodeDebugConfig writes or updates the "Attach to game" entry in the open project's .vscode/launch.json with the running debug session's address, so VS Code's Run and Debug view can attach in one click. GoLand users add a Go Remote configuration with the same host and port instead.
func (e *Editor) WriteVSCodeDebugConfig() error {
	if e == nil || e.Project == nil || e.ProjectPath == "" {
		return ErrNoProject
	}
	host, port, ok := e.debugHostPort()
	if !ok {
		return ErrNoDebugSession
	}
	projectDir := filepath.Dir(e.ProjectPath)
	if err := godebug.UpsertVSCodeLaunchConfig(projectDir, host, port); err != nil {
		return err
	}
	e.Status = "Wrote the " + godebug.AttachConfigName + " configuration to .vscode/launch.json"
	e.notify()
	return nil
}

// debugHostPort splits the running debug session's Delve address.
func (e *Editor) debugHostPort() (string, int, bool) {
	address := e.GameDebugAddress()
	if address == "" {
		return "", 0, false
	}
	host, portText, err := net.SplitHostPort(address)
	if err != nil {
		return "", 0, false
	}
	port, err := strconv.Atoi(portText)
	if err != nil || port <= 0 {
		return "", 0, false
	}
	return host, port, true
}

// noteDebugListenLine records Delve's listen address when line, streamed from the child game process of run, is Delve's announcement, and re-announces it in the Output panel (each rebuild under nsgo dev -debug listens again, and the IDE reconnects at the same address).
func (e *Editor) noteDebugListenLine(run *gameRun, line, projectDir string) {
	if e == nil || run == nil || !run.debug {
		return
	}
	host, port, ok := godebug.ParseListenAddress(line)
	if !ok {
		return
	}
	address := net.JoinHostPort(host, strconv.Itoa(port))
	e.gameRun.mu.Lock()
	run.debugAddress = address
	e.gameRun.mu.Unlock()
	// Delve announces its address again after every rebuild, and each announcement is worth surfacing: the IDE must reconnect to the new debuggee at the same address.
	e.appendOutputEntry(OutputEditor, OutputInfo, fmt.Sprintf("Delve is listening at %s; attach your IDE with the copied or written %q configuration", address, godebug.AttachConfigName), projectDir)
}
