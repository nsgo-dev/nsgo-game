package editormcp_test

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// heroColor is the colour of every pixel of the fixture's sprite image.
var heroColor = color.RGBA{R: 0x40, G: 0x80, B: 0xc0, A: 0xff}

const fixtureProject = `# The fixture's project file.
version: 2
name: Fixture
id: dev.example.fixture
appVersion: 1.0.0
window:
  width: 320
  height: 180
autoload:
  mainScene: room
  scenes:
    - name: room
      path: scenes/room.scene.yaml
    - name: other
      path: scenes/other.scene.yaml
`

const fixtureNSGo = `name: Fixture
id: dev.example.fixture
version: 1.0.0
`

const fixtureAtlas = `{
  "frames": {
    "hero": {"frame": {"x": 0, "y": 0, "w": 16, "h": 16}},
    "slime": {"frame": {"x": 16, "y": 0, "w": 16, "h": 16}}
  },
  "meta": {
    "image": "actors.png",
    "size": {"w": 32, "h": 16}
  }
}
`

const fixtureRoom = `version: 2
name: Room
virtualWidth: 320
virtualHeight: 180
layers:
  - name: actors
    objects:
      - id: hero
        name: Hero
        x: 64
        y: 40
        sprite:
          atlas: actors
          frame: hero
        components:
          body:
            speed: 48
  - name: props
`

const fixtureOther = `version: 2
name: Other
layers:
  - name: actors
    objects:
      - id: ghost
        sprite:
          atlas: actors
          frame: ghost
`

// fixture is an editor open on a project on disk.
type fixture struct {
	dir string
	ed  *editor.Editor
}

// allowAsk approves Ask permission prompts once for unit tests exercising non-Balanced tool mechanics.
func allowAsk(_ context.Context, _ editor.PermissionEvaluation) (editormcp.PermissionPromptAnswer, error) {
	return editormcp.PermissionAnswerAllowOnce, nil
}

// scenePath is the path of the project's main scene file.
func (f fixture) scenePath() string { return filepath.Join(f.dir, "scenes", "room.scene.yaml") }

// atlasPNG encodes the fixture's 32×16 sprite sheet.
func atlasImage() *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 32 {
			img.SetRGBA(x, y, heroColor)
		}
	}
	return img
}

func encodePNG(t testing.TB, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// components registers the fixture's body component.
func components() *sceneformat.ComponentRegistry {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "body",
		Fields: []sceneformat.Field{
			{Name: "solid", Kind: sceneformat.FieldBool, Default: true},
			{Name: "speed", Kind: sceneformat.FieldFloat, Default: 32.0, Min: sceneformat.Float64(0), Max: sceneformat.Float64(500)},
		},
	})
	return reg
}

// writeProject writes the fixture project into dir.
func writeProject(t testing.TB, dir string) {
	t.Helper()
	files := map[string][]byte{
		"game.yaml":               []byte(fixtureProject),
		"nsgo.yaml":               []byte(fixtureNSGo),
		"art/actors.json":         []byte(fixtureAtlas),
		"art/actors.png":          encodePNG(t, atlasImage()),
		"scenes/room.scene.yaml":  canonical(t, fixtureRoom),
		"scenes/other.scene.yaml": []byte(fixtureOther),
		"data/items.yaml":         []byte("version: 1\nrows:\n  - id: sword\n    damage: 3\n"),
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeNoAutomations(t, dir)
}

// writeNoAutomations gives the project in dir an automations.yaml with no rules. Without one the editor falls back to DefaultAutomations, whose enabled review_kept and file_changed starters would launch a background automation (the local claude or codex CLI, since an MCP client counts as a connected agent) every time a test keeps a review or saves, racing the test's direct editor calls and running a real agent on the developer's machine. Every test project opens with it; a test of automations writes its own rules.
func writeNoAutomations(t testing.TB, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "automations.yaml"), []byte("version: 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// canonical is scene as the editor saves it, so that a scene opened and not edited reads as saved.
func canonical(t testing.TB, scene string) []byte {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(scene))
	if err != nil {
		t.Fatal(err)
	}
	data, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// newEditor returns an editor with the fixture's resolver and components, on no project.
func newEditor(t testing.TB) *editor.Editor {
	t.Helper()
	ed, err := editor.New(nil, sceneformat.AtlasMap{
		"actors": &sprite.Atlas{
			Image: core.ImageSource{Pixels: atlasImage()},
			Frames: map[string]sprite.Frame{
				"hero":  {Name: "hero", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
				"slime": {Name: "slime", X: 16, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ed.SetComponentRegistry(components()); err != nil {
		t.Fatal(err)
	}
	// MCP connections put the editor in local-agent mode. Keep fixture tests
	// isolated from the machine by replacing the external CLI fallback with a
	// deterministic no-op runner. Tests that exercise an actual runner install
	// their own AgentRunner explicitly.
	ed.AgentRunner = editor.AgentRunnerFunc(func(_ context.Context, _ editor.AgentRequest, emit func(editor.AgentEvent)) error {
		if emit != nil {
			emit(editor.AgentEvent{Kind: editor.AgentEventDone})
		}
		return nil
	})
	t.Cleanup(ed.WaitForProblems)
	// Close before the checks are waited on and before the project's t.TempDir is removed (cleanups run last-registered first), so no watcher, check or task still has the project's files open: Windows refuses to delete them then.
	t.Cleanup(func() { _ = ed.Close() })
	return ed
}

// openFixture writes the fixture project and opens it in a new editor.
func openFixture(t testing.TB) fixture {
	t.Helper()
	dir := t.TempDir()
	writeProject(t, dir)
	ed := newEditor(t)
	if err := ed.OpenProject(dir); err != nil {
		t.Fatal(err)
	}
	ed.WaitForProblems()
	return fixture{dir: dir, ed: ed}
}

// endpointDir points the endpoints at a fresh directory short enough for a socket path on every platform, for the rest of the test.
func endpointDir(t *testing.T) string {
	t.Helper()
	// t.TempDir is too long for a socket path on macOS, whose TMPDIR is deep under /var/folders, and on Windows, where it carries the test's name under %TEMP%; a short directory straight in /tmp or %TEMP% fits both.
	base := "/tmp"
	if runtime.GOOS == "windows" {
		base = os.TempDir()
	}
	dir, err := os.MkdirTemp(base, "edmcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	t.Setenv(editormcp.EndpointDirEnv, dir)
	return dir
}

// legacyProtocol is the MCP version before 2026-07-28, under which a subscription is a request that returns rather than a stream that stays open, as clients that subscribe to the change stream use it.
const legacyProtocol = "2025-11-25"

// connect connects an MCP client to s in memory and returns its session, speaking the SDK's latest protocol, or the version before it when opts subscribes to resources.
func connect(t testing.TB, s *editormcp.Server, opts *mcp.ClientOptions) *mcp.ClientSession {
	t.Helper()
	st, ct := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st); err != nil {
		t.Fatal(err)
	}
	var session *mcp.ClientSessionOptions
	if opts != nil && opts.ResourceUpdatedHandler != nil {
		session = &mcp.ClientSessionOptions{ProtocolVersion: legacyProtocol}
	}
	client := mcp.NewClient(&mcp.Implementation{Name: "test"}, opts)
	// Under the 2026-07-28 protocol, Connect sends subscriptions/listen without awaiting it, and the server drops a tools/list_changed that fires before it has registered the listen stream. A test that changes the tool list right after connecting would then wait forever, so wait for the server's acknowledgement, which it sends only after registering the subscription.
	var acked chan struct{}
	if session == nil && opts != nil && opts.ToolListChangedHandler != nil {
		acked = make(chan struct{})
		var once sync.Once
		client.AddReceivingMiddleware(func(next mcp.MethodHandler) mcp.MethodHandler {
			return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
				if method == "notifications/subscriptions/acknowledged" {
					once.Do(func() { close(acked) })
				}
				return next(ctx, method, req)
			}
		})
	}
	cs, err := client.Connect(context.Background(), ct, session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeClient(s, cs) })
	if acked != nil {
		select {
		case <-acked:
		case <-time.After(10 * time.Second):
			t.Fatal("the server did not acknowledge the client's subscriptions/listen within 10s")
		}
	}
	return cs
}

// closeClient closes cs at the end of a test. Closing waits for the calls in progress, and after a failure one can be parked in the queue of an app that no longer settles (see awaitSettling), which held the package until go test's timeout, so closing the server then ends it.
func closeClient(s *editormcp.Server, cs *mcp.ClientSession) {
	closed := make(chan struct{})
	go func() {
		defer close(closed)
		_ = cs.Close()
	}()
	select {
	case <-closed:
	case <-time.After(5 * time.Second):
		_ = s.Close()
		<-closed
	}
}

// awaitSettling receives from ch while it settles app, failing the test with what after timeout. A server built with Options{Run: app.Post} (or a scope's Post) hands each editor call to the app's queue, which nsgotest runs only inside a step, so a test that waits in a plain select leaves the tool call it waits on parked in that queue: the hold-blocked hook, a tool's result and the default task runner's next request all come after at least one more editor call.
func awaitSettling[T any](t testing.TB, app *nsgotest.App, ch <-chan T, timeout time.Duration, what string) T {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for {
		app.Settle()
		select {
		case v := <-ch:
			return v
		case <-time.After(5 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out after %v waiting for %s", timeout, what)
		}
	}
}

// call calls the tool name with args and returns its result, failing the test on a protocol error.
func call(t testing.TB, cs *mcp.ClientSession, name string, args any) *mcp.CallToolResult {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return res
}

// text joins a result's text contents.
func text(res *mcp.CallToolResult) string {
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String()
}

// mustOK fails the test when res is a tool error, and returns its text.
func mustOK(t testing.TB, res *mcp.CallToolResult) string {
	t.Helper()
	if res.IsError {
		t.Fatalf("tool error: %s", text(res))
	}
	return text(res)
}

// structured decodes a result's structured content into v.
func structured(t testing.TB, res *mcp.CallToolResult, v any) {
	t.Helper()
	data, err := json.Marshal(res.StructuredContent)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		t.Fatalf("structured content %s: %v", data, err)
	}
}

// pngOf returns a result's image, decoded.
func pngOf(t testing.TB, res *mcp.CallToolResult) image.Image {
	t.Helper()
	for _, c := range res.Content {
		if ic, ok := c.(*mcp.ImageContent); ok {
			if ic.MIMEType != "image/png" {
				t.Fatalf("image type %q, want image/png", ic.MIMEType)
			}
			img, err := png.Decode(bytes.NewReader(ic.Data))
			if err != nil {
				t.Fatal(err)
			}
			return img
		}
	}
	t.Fatalf("no image in %s", text(res))
	return nil
}
