package gamecli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func testEditorEndpointDir(t *testing.T) {
	t.Helper()
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "gcli")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv(editormcp.EndpointDirEnv, dir)
}

func startLiveTestEditorServer(t *testing.T) (dir string, ed *editor.Editor) {
	t.Helper()
	testEditorEndpointDir(t)

	dir = t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	gameYAML := "version: 2\nname: CLIRemote\nid: dev.example.cliremote\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: main\n  scenes:\n    - name: main\n      path: scenes/main.scene.yaml\n"
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Sanctuary",
		VirtualWidth:  640,
		VirtualHeight: 360,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{{
				ID:   "hero",
				Name: "Hero",
				X:    10,
				Y:    20,
			}},
		}},
	}
	sceneBytes, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "main.scene.yaml"), sceneBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	ed, err = editor.New(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ed.WaitForProblems)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatalf("OpenProject: %v", err)
	}

	srv := editormcp.New(ed, editormcp.Options{})
	if err := srv.Open(); err != nil {
		t.Fatalf("editormcp.Open: %v", err)
	}
	t.Cleanup(func() {
		_ = srv.Close()
	})
	return dir, ed
}

func TestEditorCLIRemoteStatusToolsResourcesReadAndCall(t *testing.T) {
	dir, ed := startLiveTestEditorServer(t)

	// 1. status (text + json)
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"editor", "status", "-project", dir}, a); code != 0 {
		t.Fatalf("editor status exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "connected: true") || !strings.Contains(stdout.String(), "NSGo Game Editor") {
		t.Fatalf("editor status stdout = %q", stdout.String())
	}

	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"editor", "status", "-project", dir, "-json"}, a); code != 0 {
		t.Fatalf("editor status -json exit %d (stderr: %s)", code, stderr)
	}
	var statusDoc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &statusDoc); err != nil {
		t.Fatalf("status json invalid: %v\n%s", err, stdout.String())
	}
	if statusDoc["connected"] != true {
		t.Fatalf("status json connected = %v, want true", statusDoc["connected"])
	}

	// 2. tools (filtered text + json)
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"editor", "tools", "scene_read", "-project", dir}, a); code != 0 {
		t.Fatalf("editor tools exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "scene_read") {
		t.Fatalf("editor tools output missing scene_read: %q", stdout.String())
	}

	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"editor", "tools", "selection_get", "-project", dir, "-json"}, a); code != 0 {
		t.Fatalf("editor tools -json exit %d (stderr: %s)", code, stderr)
	}
	var toolsList []*mcp.Tool
	if err := json.Unmarshal(stdout.Bytes(), &toolsList); err != nil || len(toolsList) == 0 {
		t.Fatalf("tools json invalid: err=%v len=%d out=%s", err, len(toolsList), stdout.String())
	}

	// 3. resources & read
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"editor", "resources", "-project", dir}, a); code != 0 {
		t.Fatalf("editor resources exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "editor://scene") {
		t.Fatalf("editor resources missing editor://scene: %q", stdout.String())
	}

	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"editor", "read", "editor://scene", "-project", dir}, a); code != 0 {
		t.Fatalf("editor read exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "Sanctuary") || !strings.Contains(stdout.String(), "hero") {
		t.Fatalf("editor read editor://scene = %q, want Sanctuary and hero", stdout.String())
	}

	// 4. call read tool (scene_read)
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"editor", "call", "scene_read", "{}", "-project", dir}, a); code != 0 {
		t.Fatalf("editor call scene_read exit %d (stderr: %s)", code, stderr)
	}
	if !strings.Contains(stdout.String(), "Sanctuary") {
		t.Fatalf("scene_read output = %q", stdout.String())
	}

	// 5. call write tool via -file (stdin) to mutate live editor state
	a, stdout, stderr = newTestApp(t)
	a.stdin = strings.NewReader(`{"id":"hero","field":"x","value":42}`)
	if code := run([]string{"editor", "call", "object_set_field", "-file", "-", "-project", dir, "-json"}, a); code != 0 {
		t.Fatalf("editor call object_set_field exit %d (stdout: %s stderr: %s)", code, stdout, stderr)
	}
	obj, _, _ := ed.FindObject("hero")
	if obj == nil || obj.X != 42 {
		t.Fatalf("hero.X after CLI object_set_field = %+v, want X=42", obj)
	}

	// 6. call tool returning IsError exits 1
	a, _, stderr = newTestApp(t)
	if code := run([]string{"editor", "call", "object_set_field", `{"id":"does_not_exist","field":"x","value":1}`, "-project", dir}, a); code != 1 {
		t.Fatalf("failed tool call exit %d, want 1 (stderr: %s)", code, stderr)
	}
}

func TestEditorCLIRemoteDisconnectedAndUsageErrors(t *testing.T) {
	testEditorEndpointDir(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte("version: 2\nname: Offline\nid: dev.example.offline\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Disconnected status -json prints structured payload and exits 1 without stderr noise.
	a, stdout, stderr := newTestApp(t)
	if code := run([]string{"editor", "status", "-project", dir, "-json"}, a); code != 1 {
		t.Fatalf("offline status -json exit %d, want 1", code)
	}
	if stderr.Len() != 0 {
		t.Fatalf("offline status -json wrote unexpected stderr: %q", stderr.String())
	}
	var doc map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &doc); err != nil || doc["connected"] != false {
		t.Fatalf("offline status -json stdout = %q (err=%v)", stdout.String(), err)
	}

	// Invalid JSON arguments -> exit 2
	a, _, _ = newTestApp(t)
	if code := run([]string{"editor", "call", "scene_read", "{bad", "-project", dir}, a); code != 2 {
		t.Fatalf("invalid json exit %d, want 2", code)
	}

	// -library rejected on remote subcommand -> exit 2
	a, _, _ = newTestApp(t)
	if code := run([]string{"editor", "status", "-library", "index.yaml", "-project", dir}, a); code != 2 {
		t.Fatalf("-library with status exit %d, want 2", code)
	}

	// -json rejected on GUI launch -> exit 2
	a, _, _ = newTestApp(t)
	if code := run([]string{"editor", "-json", dir}, a); code != 2 {
		t.Fatalf("-json on GUI open exit %d, want 2", code)
	}
}
