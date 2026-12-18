package godebug_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/tooling/godebug"
)

func TestParseListenAddress(t *testing.T) {
	for _, tc := range []struct {
		line string
		host string
		port int
		ok   bool
	}{
		{`API server listening at: 127.0.0.1:40000`, "127.0.0.1", 40000, true},
		{`API server listening at: 127.0.0.1:51234`, "127.0.0.1", 51234, true},
		{"time=\"2026-11-28T10:00:00+09:00\" level=warning msg=\"API server listening at: 127.0.0.1:40001\"", "127.0.0.1", 40001, true},
		{`  API server listening at: 127.0.0.1:40000.`, "127.0.0.1", 40000, true},
		{`game dev: reloading assets from /tmp/game/resources`, "", 0, false},
		{`API server listening at:`, "", 0, false},
		{`API server listening at: 127.0.0.1`, "", 0, false},
		{`API server listening at: 127.0.0.1:0`, "", 0, false},
		{`API server listening at: not-an-address:x`, "", 0, false},
		{`14:07:28 some log line`, "", 0, false},
	} {
		host, port, ok := godebug.ParseListenAddress(tc.line)
		if host != tc.host || port != tc.port || ok != tc.ok {
			t.Errorf("ParseListenAddress(%q) = %q, %d, %v, want %q, %d, %v", tc.line, host, port, ok, tc.host, tc.port, tc.ok)
		}
	}
}

func TestAttachConfigJSON(t *testing.T) {
	got := godebug.AttachConfigJSON("127.0.0.1", 40000)
	want := `{
  "name": "Attach to game",
  "type": "go",
  "request": "attach",
  "mode": "remote",
  "debugAdapter": "dlv-dap",
  "host": "127.0.0.1",
  "port": 40000
}`
	if got != want {
		t.Fatalf("AttachConfigJSON =\n%s\nwant:\n%s", got, want)
	}
}

func readLaunch(t *testing.T, projectDir string) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(projectDir, ".vscode", "launch.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file map[string]any
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("launch.json does not parse: %v\n%s", err, data)
	}
	return file
}

func TestUpsertVSCodeLaunchConfigCreatesTheFile(t *testing.T) {
	dir := t.TempDir()
	if err := godebug.UpsertVSCodeLaunchConfig(dir, "127.0.0.1", 41234); err != nil {
		t.Fatal(err)
	}
	file := readLaunch(t, dir)
	if file["version"] != "0.2.0" {
		t.Fatalf("version = %v, want 0.2.0", file["version"])
	}
	configs, ok := file["configurations"].([]any)
	if !ok || len(configs) != 1 {
		t.Fatalf("configurations = %v, want one entry", file["configurations"])
	}
	cfg := configs[0].(map[string]any)
	if cfg["name"] != godebug.AttachConfigName || cfg["request"] != "attach" || cfg["mode"] != "remote" {
		t.Fatalf("configuration = %v", cfg)
	}
	if cfg["port"] != float64(41234) || cfg["host"] != "127.0.0.1" {
		t.Fatalf("configuration address = %v:%v, want 127.0.0.1:41234", cfg["host"], cfg["port"])
	}
}

func TestUpsertVSCodeLaunchConfigReplacesTheEntryAndKeepsTheRest(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `{
  "version": "0.2.0",
  "configurations": [
    {
      "name": "Attach to game",
      "type": "go",
      "request": "attach",
      "mode": "remote",
      "debugAdapter": "dlv-dap",
      "host": "127.0.0.1",
      "port": 40000
    },
    {
      "name": "Other",
      "type": "node"
    }
  ],
  "compounds": []
}
`
	path := filepath.Join(dir, ".vscode", "launch.json")
	if err := os.WriteFile(path, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := godebug.UpsertVSCodeLaunchConfig(dir, "127.0.0.1", 42000); err != nil {
		t.Fatal(err)
	}
	file := readLaunch(t, dir)
	configs := file["configurations"].([]any)
	if len(configs) != 2 {
		t.Fatalf("configurations = %d entries, want 2", len(configs))
	}
	first := configs[0].(map[string]any)
	if first["name"] != godebug.AttachConfigName || first["port"] != float64(42000) {
		t.Fatalf("attach configuration = %v, want port 42000", first)
	}
	if second := configs[1].(map[string]any); second["name"] != "Other" {
		t.Fatalf("second configuration = %v, want Other kept", second)
	}
	if _, ok := file["compounds"]; !ok {
		t.Fatal("the compounds member was not preserved")
	}

	// A second upsert keeps a single entry rather than appending another.
	if err := godebug.UpsertVSCodeLaunchConfig(dir, "127.0.0.1", 43000); err != nil {
		t.Fatal(err)
	}
	file = readLaunch(t, dir)
	if configs := file["configurations"].([]any); len(configs) != 2 || configs[0].(map[string]any)["port"] != float64(43000) {
		t.Fatalf("after second upsert configurations = %v", configs)
	}
}

func TestUpsertVSCodeLaunchConfigRefusesAnUnparsableFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".vscode"), 0o755); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, ".vscode", "launch.json")
	if err := os.WriteFile(path, []byte("{ // a comment VS Code allows\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := godebug.UpsertVSCodeLaunchConfig(dir, "127.0.0.1", 40000)
	if err == nil || !strings.Contains(err.Error(), "parse") {
		t.Fatalf("err = %v, want a parse error", err)
	}
	if err := godebug.UpsertVSCodeLaunchConfig(dir, "127.0.0.1", 0); err == nil {
		t.Fatal("port 0 must be refused")
	}
}
