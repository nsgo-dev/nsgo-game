package editormcp_test

import (
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/editor/editormcp"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestPlayLiveMCPWorkflow(t *testing.T) {
	f := openFixture(t)
	if err := f.ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	f.ed.PlayRate = 60
	f.ed.PlayInputActions = []string{"right", "jump"}
	f.ed.OnPlayUpdate = func(bs *sceneformat.BuiltScene, dt time.Duration) {
		in := f.ed.PlayActiveInput()
		if in != nil && in.Pressed("right") {
			if hero := bs.Object("hero"); hero != nil {
				hero.Doc.X += 120 * float32(dt.Seconds())
			}
		}
	}

	origSceneBytes, err := os.ReadFile(f.scenePath())
	if err != nil {
		t.Fatal(err)
	}
	origDocYAML, err := sceneformat.Encode(f.ed.Doc)
	if err != nil {
		t.Fatal(err)
	}

	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Start Play mode paused with a deterministic seed.
	startRes := call(t, cs, editormcp.ToolPlayStart, map[string]any{
		"paused": true,
		"seed":   42,
	})
	mustOK(t, startRes)
	var startState editormcp.PlayState
	structured(t, startRes, &startState)
	if !startState.Playing || !startState.Paused || startState.Step != 0 {
		t.Fatalf("play_start = %+v, want playing=true paused=true step=0", startState)
	}
	if startState.Loop == nil || !startState.Loop.Paused || startState.Loop.Steps != 0 {
		t.Fatalf("play_start.Loop = %+v", startState.Loop)
	}
	if !f.ed.PlayAgentPlaying() {
		t.Fatal("expected PlayAgentPlaying() to be true after play_start")
	}

	// Inject "right" press and advance 60 steps.
	inRes := call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "right",
		"event":  "press",
	})
	mustOK(t, inRes)
	var inOut editormcp.PlayInputResult
	structured(t, inRes, &inOut)
	if inOut.Event != "press" || inOut.Action != "right" || inOut.Input == nil || inOut.Input.Mode != "press" {
		t.Fatalf("play_input = %+v", inOut)
	}

	stepRes := call(t, cs, editormcp.ToolPlayStep, map[string]any{"count": 60})
	mustOK(t, stepRes)
	var stepOut editormcp.PlayStepResult
	structured(t, stepRes, &stepOut)
	if stepOut.StepsAdvanced != 60 || stepOut.TotalSteps != 60 || !stepOut.Paused || !stepOut.Playing {
		t.Fatalf("play_step = %+v", stepOut)
	}

	// Read live hero state and exercise play_state filters.
	stateRes := call(t, cs, editormcp.ToolPlayState, map[string]any{
		"name":      "Hero",
		"layer":     "actors",
		"component": "body",
	})
	mustOK(t, stateRes)
	var curState editormcp.PlayState
	structured(t, stateRes, &curState)
	if !curState.Playing || !curState.Paused || curState.Step != 60 {
		t.Fatalf("play_state = %+v", curState)
	}
	if len(curState.Entities) != 1 || curState.Entities[0].ID != "hero" {
		t.Fatalf("play_state filtered entities = %+v", curState.Entities)
	}
	heroX := curState.Entities[0].X
	if !(math.Abs(heroX-184) <= 0.5) {
		t.Fatalf("hero.X after 60 steps = %v, want ~184 (64 + 120)", heroX)
	}

	// Also verify play_input release stops movement and play_state parent/offset/limit filters work.
	mustOK(t, call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "right",
		"event":  "release",
	}))
	mustOK(t, call(t, cs, editormcp.ToolPlayStep, map[string]any{"count": 10}))
	var afterRelease editormcp.PlayState
	structured(t, mustOKResult(t, call(t, cs, editormcp.ToolPlayState, map[string]any{
		"parent": "root",
		"offset": 0,
		"limit":  1,
	})), &afterRelease)
	if len(afterRelease.Entities) != 1 || !(math.Abs(afterRelease.Entities[0].X-heroX) <= 0.01) {
		t.Fatalf("after release play_state = %+v, want hero X unchanged at %v", afterRelease.Entities, heroX)
	}

	// Capture Play frame with default view, specific overlays, and empty overlays [].
	frameRes := call(t, cs, editormcp.ToolPlayFrame, map[string]any{
		"viewport_overlays": []string{"collision_shapes", "labels"},
		"scale":             0.5,
	})
	mustOK(t, frameRes)
	img := pngOf(t, frameRes)
	if img.Bounds().Dx() <= 0 || img.Bounds().Dy() <= 0 {
		t.Fatalf("play_frame image bounds = %v", img.Bounds())
	}
	var frameInfo editormcp.PlayFrameResult
	structured(t, frameRes, &frameInfo)
	if frameInfo.Frame != 70 {
		t.Fatalf("play_frame frame = %d, want 70", frameInfo.Frame)
	}
	if len(frameInfo.ViewportOverlays) != 2 {
		t.Fatalf("play_frame overlays = %v", frameInfo.ViewportOverlays)
	}

	noneRes := call(t, cs, editormcp.ToolPlayFrame, map[string]any{
		"viewport_overlays": []string{},
	})
	mustOK(t, noneRes)
	_ = pngOf(t, noneRes)

	// Stop Play mode and verify the scene file and open editor Doc are unchanged.
	stopRes := call(t, cs, editormcp.ToolPlayStop, map[string]any{})
	mustOK(t, stopRes)
	var stopState editormcp.PlayState
	structured(t, stopRes, &stopState)
	if stopState.Playing || f.ed.Playing() || f.ed.PlayAgentPlaying() {
		t.Fatalf("expected stopped state after play_stop: %+v", stopState)
	}

	afterSceneBytes, err := os.ReadFile(f.scenePath())
	if err != nil {
		t.Fatal(err)
	}
	if string(afterSceneBytes) != string(origSceneBytes) {
		t.Fatalf("scene file changed across Play:\n%s\nwant:\n%s", afterSceneBytes, origSceneBytes)
	}
	afterDocYAML, err := sceneformat.Encode(f.ed.Doc)
	if err != nil {
		t.Fatal(err)
	}
	if string(afterDocYAML) != string(origDocYAML) {
		t.Fatalf("editor Doc changed across Play:\n%s\nwant:\n%s", afterDocYAML, origDocYAML)
	}
}

func TestPlayLiveMCPStartPausedFalseAndReplayFile(t *testing.T) {
	f := openFixture(t)
	if err := f.ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	f.ed.PlayRate = 60
	f.ed.OnPlayUpdate = func(bs *sceneformat.BuiltScene, _ time.Duration) {
		in := f.ed.PlayActiveInput()
		if in != nil && in.Pressed("right") {
			if hero := bs.Object("hero"); hero != nil {
				hero.Doc.X += 2
			}
		}
	}

	// Write a replay file in replays/demo.replay.yaml.
	rec := &replay.Recording{
		Version:    replay.FormatVersion,
		Seed:       7,
		Rate:       60,
		Actions:    []string{"right"},
		TotalSteps: 5,
		Events: []replay.StepEvent{
			{Step: 0, Press: []int{0}},
		},
	}
	replayPath := filepath.Join(f.dir, "replays", "demo.replay.yaml")
	if err := os.MkdirAll(filepath.Dir(replayPath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := replay.SaveFile(replayPath, rec); err != nil {
		t.Fatal(err)
	}

	// Unpaused play_start works with an active UI scope and can be stopped cleanly.
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, f.ed)
	}, nsgotest.Size(1120, 680))
	s := editormcp.New(f.ed, editormcp.Options{Run: app.Post})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	startLive := callWithApp(t, app, cs, editormcp.ToolPlayStart, map[string]any{
		"paused": false,
	})
	mustOK(t, startLive)
	var liveState editormcp.PlayState
	structured(t, startLive, &liveState)
	if !liveState.Playing || liveState.Paused {
		t.Fatalf("unpaused play_start = %+v", liveState)
	}
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolPlayStop, map[string]any{}))

	// Invalid replay_file paths are refused cleanly.
	for _, bad := range []string{
		"../outside.replay.yaml",
		"scenes/room.scene.yaml",
		"replays/missing.replay.yaml",
	} {
		res := callWithApp(t, app, cs, editormcp.ToolPlayStart, map[string]any{
			"paused":      true,
			"replay_file": bad,
		})
		if !res.IsError {
			t.Fatalf("play_start(replay_file=%q) succeeded unexpectedly", bad)
		}
	}

	// Start with valid replay_file paused: play_input refuses, play_step replays input.
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolPlayStart, map[string]any{
		"paused":      true,
		"replay_file": "replays/demo.replay.yaml",
	}))
	badIn := callWithApp(t, app, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "right",
		"event":  "press",
	})
	if !badIn.IsError {
		t.Fatal("expected play_input to refuse while playing a replay_file")
	}
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolPlayStep, map[string]any{"count": 3}))
	var st editormcp.PlayState
	structured(t, mustOKResult(t, callWithApp(t, app, cs, editormcp.ToolPlayState, map[string]any{"name": "Hero"})), &st)
	if len(st.Entities) != 1 || !(st.Entities[0].X > 64) {
		t.Fatalf("replay_file hero state = %+v, want X > 64", st.Entities)
	}
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolPlayStop, map[string]any{}))
}

func mustOKResult(t testing.TB, res *mcp.CallToolResult) *mcp.CallToolResult {
	t.Helper()
	mustOK(t, res)
	return res
}

func TestPlayLiveMCPStagedEditRefusal(t *testing.T) {
	f := openFixture(t)
	if err := f.ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, f.ed)
	}, nsgotest.Size(1120, 680))
	s := editormcp.New(f.ed, editormcp.Options{Run: app.Post})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Stage an edit in a non-active scene during a turn: both play_start and play_stop refuse.
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolTurnStart, map[string]any{"prompt": "test turn"}))

	otherEdited := strings.Replace(fixtureOther, "id: ghost", "id: phantom", 1)
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolFileEdit, map[string]any{
		"file": "scenes/other.scene.yaml",
		"yaml": otherEdited,
	}))

	startBlocked := callWithApp(t, app, cs, editormcp.ToolPlayStart, map[string]any{"paused": true})
	if !startBlocked.IsError || !strings.Contains(text(startBlocked), "scenes/other.scene.yaml") {
		t.Fatalf("play_start with staged non-active edit = err:%v text:%q", startBlocked.IsError, text(startBlocked))
	}

	// If Play was already started manually while non-active staged edits exist, play_stop also refuses.
	app.Post(func() {
		if err := f.ed.Play(); err != nil {
			t.Errorf("Play: %v", err)
		}
		f.ed.SetPlayPaused(true)
	})
	app.Settle()
	stopBlocked := callWithApp(t, app, cs, editormcp.ToolPlayStop, map[string]any{})
	if !stopBlocked.IsError || !strings.Contains(text(stopBlocked), "scenes/other.scene.yaml") {
		t.Fatalf("play_stop with staged non-active edit = err:%v text:%q", stopBlocked.IsError, text(stopBlocked))
	}
	app.Post(func() {
		if err := f.ed.Stop(); err != nil {
			t.Errorf("Stop: %v", err)
		}
	})
	app.Settle()

	// Discard that turn cleanly, then verify staged edits ONLY in the open active scene DO allow Play.
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolTurnEnd, map[string]any{}))
	app.Post(func() {
		if err := f.ed.RevertAgentTurn(); err != nil {
			t.Errorf("RevertAgentTurn: %v", err)
		}
	})
	app.Settle()
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolTurnStart, map[string]any{"prompt": "active scene edit"}))
	roomEdited := strings.Replace(fixtureRoom, "x: 64", "x: 96", 1)
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolFileEdit, map[string]any{
		"file": "scenes/room.scene.yaml",
		"yaml": roomEdited,
	}))
	var activeState editormcp.PlayState
	structured(t, mustOKResult(t, callWithApp(t, app, cs, editormcp.ToolPlayStart, map[string]any{"paused": true})), &activeState)
	if len(activeState.Entities) == 0 || activeState.Entities[0].X != 96 {
		t.Fatalf("active-scene staged edit hero X = %+v, want 96", activeState.Entities)
	}
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolPlayStop, map[string]any{}))
	if f.ed.Doc == nil || len(f.ed.Doc.Layers[0].Objects) == 0 || f.ed.Doc.Layers[0].Objects[0].X != 96 {
		t.Fatalf("expected active-scene staged edit X=96 preserved after play_stop: %+v", f.ed.Doc)
	}
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolTurnEnd, map[string]any{}))
	app.Post(func() {
		if err := f.ed.RevertAgentTurn(); err != nil {
			t.Errorf("RevertAgentTurn: %v", err)
		}
	})
	app.Settle()
}

func TestPlayLiveMCPInputKindsAndPersonWins(t *testing.T) {
	f := openFixture(t)
	if err := f.ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	person := input.NewActions()
	f.ed.PlayInputSource = person
	f.ed.PlayInputActions = []string{"right", "left", "jump"}
	f.ed.PlayInputAxes = []string{"move_x"}
	f.ed.PlayRate = 60

	var (
		sawJumpJustPressed bool
		sawPersonLeft      bool
		sawAgentRight      bool
	)
	f.ed.OnPlayUpdate = func(_ *sceneformat.BuiltScene, _ time.Duration) {
		in := f.ed.PlayActiveInput()
		if in == nil {
			return
		}
		if in.JustPressed("jump") {
			sawJumpJustPressed = true
		}
		sawPersonLeft = in.Pressed("left")
		sawAgentRight = in.Pressed("right")
	}

	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	mustOK(t, call(t, cs, editormcp.ToolPlayStart, map[string]any{"paused": true}))

	// tap fires JustPressed on the next step.
	mustOK(t, call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "jump",
		"event":  "tap",
	}))
	mustOK(t, call(t, cs, editormcp.ToolPlayStep, map[string]any{"count": 1}))
	if !sawJumpJustPressed {
		t.Fatal("expected tap on jump to trigger JustPressed during play_step")
	}

	// axis sets [-1, 1] and out-of-range values fail validation.
	axRes := call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "move_x",
		"event":  "axis",
		"value":  -0.75,
	})
	mustOK(t, axRes)
	var axOut editormcp.PlayInputResult
	structured(t, axRes, &axOut)
	if axOut.Input == nil || axOut.Input.Value == nil || *axOut.Input.Value != -0.75 {
		t.Fatalf("axis play_input = %+v", axOut)
	}
	mustOK(t, call(t, cs, editormcp.ToolPlayStep, map[string]any{"count": 1}))
	if got := f.ed.PlayActiveInput().Axis("move_x"); got != -0.75 {
		t.Fatalf("PlayActiveInput().Axis(move_x) after step = %v, want -0.75", got)
	}
	badAxis := call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "move_x",
		"event":  "axis",
		"value":  1.5,
	})
	if !badAxis.IsError {
		t.Fatal("expected out-of-range axis value 1.5 to fail")
	}

	// pointer injects in game and world coordinates.
	ptrGame := call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "click",
		"event":  "pointer",
		"x":      64,
		"y":      40,
		"space":  "game",
		"button": "left",
	})
	mustOK(t, ptrGame)
	var ptrOut editormcp.PlayInputResult
	structured(t, ptrGame, &ptrOut)
	if ptrOut.Pointer == nil || ptrOut.Pointer.Space != "game" || ptrOut.Pointer.GameX != 64 || ptrOut.Pointer.GameY != 40 {
		t.Fatalf("pointer game play_input = %+v", ptrOut)
	}

	ptrWorld := call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "move",
		"event":  "pointer",
		"x":      120,
		"y":      88,
		"space":  "world",
	})
	mustOK(t, ptrWorld)
	structured(t, ptrWorld, &ptrOut)
	if ptrOut.Pointer == nil || ptrOut.Pointer.Space != "world" || ptrOut.Pointer.WorldX == nil || *ptrOut.Pointer.WorldX != 120 {
		t.Fatalf("pointer world play_input = %+v", ptrOut)
	}

	// Person input always wins over agent input and cancels held agent input.
	mustOK(t, call(t, cs, editormcp.ToolPlayInput, map[string]any{
		"action": "right",
		"event":  "press",
	}))
	person.Press("left")
	mustOK(t, call(t, cs, editormcp.ToolPlayStep, map[string]any{"count": 1}))
	if !sawPersonLeft || sawAgentRight {
		t.Fatalf("person priority failed: sawPersonLeft=%v sawAgentRight=%v (want true, false)", sawPersonLeft, sawAgentRight)
	}

	// After the person releases, agent's prior held press was reset by compositePlayInput.
	person.Release("left")
	mustOK(t, call(t, cs, editormcp.ToolPlayStep, map[string]any{"count": 1}))
	if sawPersonLeft || sawAgentRight {
		t.Fatalf("after person release: sawPersonLeft=%v sawAgentRight=%v (want false, false)", sawPersonLeft, sawAgentRight)
	}

	mustOK(t, call(t, cs, editormcp.ToolPlayStop, map[string]any{}))
}

func TestPlayLiveMCPPermissionsAndPrivacy(t *testing.T) {
	f := openFixture(t)
	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Deny playtests via an explicit permission rule.
	perms := f.ed.Permissions()
	perms.Rules = append([]editor.PermissionRule{{
		Action:   editor.PermissionActionRun,
		Patterns: []string{editor.PermissionRunPlaytests},
		Decision: editor.PermissionDeny,
	}}, perms.Rules...)
	if err := f.ed.SetPermissions(perms); err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		tool string
		args map[string]any
	}{
		{editormcp.ToolPlayStart, map[string]any{"paused": true}},
		{editormcp.ToolPlayStop, map[string]any{}},
		{editormcp.ToolPlayStep, map[string]any{"count": 1}},
		{editormcp.ToolPlayInput, map[string]any{"action": "right", "event": "press"}},
	} {
		res := call(t, cs, tc.tool, tc.args)
		if !res.IsError || !strings.Contains(text(res), "permission denied") {
			t.Fatalf("%s under deny rule = err:%v text:%q", tc.tool, res.IsError, text(res))
		}
		var payload struct {
			Error editormcp.PermissionError `json:"error"`
		}
		data, err := json.Marshal(res.StructuredContent)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(data, &payload); err != nil {
			t.Fatal(err)
		}
		if payload.Error.Decision != editor.PermissionDeny || payload.Error.Target != editor.PermissionRunPlaytests {
			t.Fatalf("%s PermissionError = %+v", tc.tool, payload.Error)
		}
	}

	// Read-only tools (play_state, output_read) are allowed even when playtests run permission is denied.
	mustOK(t, call(t, cs, editormcp.ToolPlayState, map[string]any{}))
	mustOK(t, call(t, cs, editormcp.ToolOutputRead, map[string]any{}))

	// Allow playtests and test PrivacyViewportImages / PrivacySceneAndData.
	if err := f.ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	mustOK(t, call(t, cs, editormcp.ToolPlayStart, map[string]any{"paused": true}))

	if err := f.ed.SetAgentPrivacy(editor.PrivacyViewportImages, false); err != nil {
		t.Fatal(err)
	}
	frameDenied := call(t, cs, editormcp.ToolPlayFrame, map[string]any{})
	if !frameDenied.IsError || !strings.Contains(text(frameDenied), "Viewport images") {
		t.Fatalf("play_frame with PrivacyViewportImages=false = err:%v text:%q", frameDenied.IsError, text(frameDenied))
	}

	if err := f.ed.SetAgentPrivacy(editor.PrivacySceneAndData, false); err != nil {
		t.Fatal(err)
	}
	for _, tool := range []string{editormcp.ToolPlayState, editormcp.ToolOutputRead, editormcp.ToolPlayStep, editormcp.ToolPlayStop} {
		res := call(t, cs, tool, map[string]any{})
		if !res.IsError || !strings.Contains(text(res), "Scene and data files") {
			t.Fatalf("%s with PrivacySceneAndData=false = err:%v text:%q", tool, res.IsError, text(res))
		}
	}

	if err := f.ed.SetAgentPrivacy(editor.PrivacySceneAndData, true); err != nil {
		t.Fatal(err)
	}
	mustOK(t, call(t, cs, editormcp.ToolPlayStop, map[string]any{}))
}

func TestPlayLiveMCPOutputReadAndPanic(t *testing.T) {
	f := openFixture(t)
	if err := f.ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	f.ed.ClearOutput()
	f.ed.PlayRate = 60

	s := editormcp.New(f.ed, editormcp.Options{})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Start Play, capture a cursor baseline, record a panic on step 2 of a 10-step batch, and verify both play_step and output_read report it accurately.
	mustOK(t, call(t, cs, editormcp.ToolPlayStart, map[string]any{"paused": true}))
	var baseline editormcp.OutputReadResult
	structured(t, mustOKResult(t, call(t, cs, editormcp.ToolOutputRead, map[string]any{})), &baseline)
	if baseline.NextCursor == 0 {
		// Ensure at least one entry exists so since > 0 pages forward deterministically.
		f.ed.SetTool(editor.ToolSelect)
		structured(t, mustOKResult(t, call(t, cs, editormcp.ToolOutputRead, map[string]any{})), &baseline)
	}

	stepsRun := 0
	f.ed.OnPlayUpdate = func(_ *sceneformat.BuiltScene, _ time.Duration) {
		stepsRun++
		if stepsRun == 2 {
			panic("boom in test update")
		}
	}

	panicStep := call(t, cs, editormcp.ToolPlayStep, map[string]any{"count": 10})
	mustOK(t, panicStep)
	var stepOut editormcp.PlayStepResult
	structured(t, panicStep, &stepOut)
	if stepOut.Playing || stepOut.StepsAdvanced != 2 || stepOut.TotalSteps != 2 || stepOut.Panic == nil || stepOut.Panic.Frame != 2 || !strings.Contains(stepOut.Panic.Message, "boom in test update") {
		t.Fatalf("panic stepOut = %+v, want stopped at step 2 with panic", stepOut)
	}

	// Append distinct info and error entries to verify level filtering and cursor pagination.
	f.ed.SetTool(editor.ToolMove)
	f.ed.Report(errors.New("broken asset"))

	allRes := call(t, cs, editormcp.ToolOutputRead, map[string]any{"since": baseline.NextCursor, "level": "error"})
	mustOK(t, allRes)
	var errOut editormcp.OutputReadResult
	structured(t, allRes, &errOut)
	if errOut.Panic == nil || !strings.Contains(errOut.Panic.Message, "boom in test update") {
		t.Fatalf("output_read Panic = %+v", errOut.Panic)
	}
	if errOut.Returned == 0 {
		t.Fatal("expected error entries in output_read")
	}
	var sawBrokenAsset bool
	for _, e := range errOut.Entries {
		if e.Level != "error" {
			t.Fatalf("output_read(level=error) returned non-error entry: %+v", e)
		}
		if strings.Contains(e.Message, "broken asset") {
			sawBrokenAsset = true
		}
	}
	if !sawBrokenAsset {
		t.Fatalf("expected reported error in output_read(level=error): %+v", errOut.Entries)
	}

	infoRes := call(t, cs, editormcp.ToolOutputRead, map[string]any{"since": baseline.NextCursor, "level": "info"})
	mustOK(t, infoRes)
	var infoOut editormcp.OutputReadResult
	structured(t, infoRes, &infoOut)
	if infoOut.Returned == 0 {
		t.Fatalf("expected info entries after SetTool, got %+v", infoOut)
	}
	for _, e := range infoOut.Entries {
		if e.Level != "info" {
			t.Fatalf("output_read(level=info) returned non-info entry: %+v", e)
		}
	}

	// Unbounded initial tail read (since=0, limit=1) returns the latest entry with Truncated=true.
	tailRes := call(t, cs, editormcp.ToolOutputRead, map[string]any{"limit": 1})
	mustOK(t, tailRes)
	var tail editormcp.OutputReadResult
	structured(t, tailRes, &tail)
	if tail.Returned != 1 || !tail.Truncated {
		t.Fatalf("tail = %+v, want Returned=1 Truncated=true", tail)
	}

	// Forward pagination with since > 0 and limit=1 sets HasMore=true and advances NextCursor cleanly.
	page1Res := call(t, cs, editormcp.ToolOutputRead, map[string]any{"since": baseline.NextCursor, "limit": 1})
	mustOK(t, page1Res)
	var page1 editormcp.OutputReadResult
	structured(t, page1Res, &page1)
	if page1.Returned != 1 || !page1.HasMore {
		t.Fatalf("page1 = %+v, want Returned=1 HasMore=true", page1)
	}

	page2Res := call(t, cs, editormcp.ToolOutputRead, map[string]any{"since": page1.NextCursor, "limit": 50})
	mustOK(t, page2Res)
	var page2 editormcp.OutputReadResult
	structured(t, page2Res, &page2)
	if page2.Returned == 0 {
		t.Fatal("expected remaining entries after cursor")
	}
	if page2.Entries[0].Cursor <= page1.NextCursor {
		t.Fatalf("page2 cursor %d <= page1 NextCursor %d", page2.Entries[0].Cursor, page1.NextCursor)
	}

	// Calling output_read since latest NextCursor returns empty entries while preserving last Panic.
	emptyRes := call(t, cs, editormcp.ToolOutputRead, map[string]any{"since": page2.NextCursor})
	mustOK(t, emptyRes)
	var empty editormcp.OutputReadResult
	structured(t, emptyRes, &empty)
	if empty.Returned != 0 || empty.Panic == nil {
		t.Fatalf("tail output_read = %+v", empty)
	}
}

func TestPlayLiveMCPAgentPlayingDot(t *testing.T) {
	f := openFixture(t)
	if err := f.ed.SetAgentPermissionProfile(editor.PermissionProfileAutonomous); err != nil {
		t.Fatal(err)
	}
	f.ed.PlayRate = 60

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return editor.EditorView(cx, f.ed)
	}, nsgotest.Size(1120, 680))

	s := editormcp.New(f.ed, editormcp.Options{Run: app.Post})
	t.Cleanup(func() { _ = s.Close() })
	cs := connect(t, s, nil)

	// Idle: PlayTaskDot is hidden.
	if dot := f.ed.PlayTaskDot(); dot.Visible {
		t.Fatalf("idle PlayTaskDot = %+v, want hidden", dot)
	}

	// After play_start, PlayTaskDot shows "agent playing" and the task dot element renders.
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolPlayStart, map[string]any{"paused": true}))
	app.Settle()

	dot := f.ed.PlayTaskDot()
	if !dot.Visible || dot.HoverLabel != "agent playing" || dot.UrgentState != editor.TaskRunning {
		t.Fatalf("agent-playing PlayTaskDot = %+v, want visible/agent playing/running", dot)
	}
	if !app.Exists("id:play-task-dot") {
		t.Fatal("expected id:play-task-dot to render while agent drives Play")
	}

	// Higher-urgency task state (TaskNeedsYou) takes precedence over "agent playing".
	app.Post(func() {
		_, _ = f.ed.SubmitTask(editor.TaskRequest{
			ID:               "bg-wait",
			Title:            "Approve action",
			PermissionPrompt: "Allow agent run?",
			InitialState:     editor.TaskNeedsYou,
		})
	})
	app.Settle()
	urgentDot := f.ed.PlayTaskDot()
	if !urgentDot.Visible || urgentDot.UrgentState != editor.TaskNeedsYou {
		t.Fatalf("urgent PlayTaskDot = %+v, want TaskNeedsYou precedence", urgentDot)
	}

	// Stopping Play mode clears PlayAgentPlaying.
	mustOK(t, callWithApp(t, app, cs, editormcp.ToolPlayStop, map[string]any{}))
	app.Settle()
	if f.ed.PlayAgentPlaying() {
		t.Fatal("expected PlayAgentPlaying() false after play_stop")
	}
}
