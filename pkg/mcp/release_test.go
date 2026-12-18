//go:build release

package mcp_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

func TestReleaseBridgeIsNoOp(t *testing.T) {
	prevLogger := slog.Default()
	b, err := mcp.Attach(nil, mcp.Config{
		Log: &mcp.LogConfig{},
	})
	if err != nil {
		t.Fatalf("mcp.Attach: %v", err)
	}
	if b == nil {
		t.Fatal("mcp.Attach returned nil bridge")
	}
	if slog.Default() != prevLogger {
		t.Fatal("release Attach replaced slog.Default()")
	}
	if b.Attached() {
		t.Fatal("Attached() = true in release build")
	}
	if tools := b.Tools(); len(tools) != 0 {
		t.Fatalf("Tools() returned %d tools in release build, want 0", len(tools))
	}
	if _, err := b.CallTool(context.Background(), mcp.ToolScenesList, json.RawMessage(`{}`)); err == nil {
		t.Fatal("CallTool succeeded in release build, want error")
	}
	if err := b.Attach(nil); err != nil {
		t.Fatalf("b.Attach: %v", err)
	}
	b.Detach()

	// All setters and registration methods must be no-ops.
	b.SetWorld(&entities.World{})
	b.SetScene(&scene.Scene{})
	b.SetActions(&input.Actions{})
	b.SetViewport(&screen.Viewport{})
	b.SetConsole(gamedebug.NewConsole())
	b.SetVars(&flow.Vars{})
	b.SetLoop(&gameloop.Loop{})
	b.SetAssets(&assets.Manager{})
	b.SetPhysics(&physics.World{})
	b.SetRigidPhysics(&physics.RigidWorld{})

	if b.HasPrefab("enemy") {
		t.Fatal("HasPrefab() = true in release build")
	}
	if err := b.RegisterPrefab("enemy", nil); err != nil {
		t.Fatalf("RegisterPrefab: %v", err)
	}
	if err := b.RegisterEntityPrefab(nil); err != nil {
		t.Fatalf("RegisterEntityPrefab: %v", err)
	}
	if err := b.RegisterScenePrefab("enemy", (*sceneformat.SceneDoc)(nil)); err != nil {
		t.Fatalf("RegisterScenePrefab: %v", err)
	}
	if err := b.RegisterAsset(mcp.CustomAsset{Key: "x"}); err != nil {
		t.Fatalf("RegisterAsset: %v", err)
	}
	if err := b.RegisterAtlas("a", "g", "a.json", (*sprite.Atlas)(nil), nil); err != nil {
		t.Fatalf("RegisterAtlas: %v", err)
	}
	type comp struct{ V int }
	if err := mcp.RegisterComponent[comp](b, "comp"); err != nil {
		t.Fatalf("RegisterComponent: %v", err)
	}
	if err := mcp.RegisterComponentFunc(b, "comp2", nil); err != nil {
		t.Fatalf("RegisterComponentFunc: %v", err)
	}
	if err := mcp.RegisterMutableComponent[comp](b, "comp3"); err != nil {
		t.Fatalf("RegisterMutableComponent: %v", err)
	}
	if err := mcp.RegisterComponentEditor[comp](b, "comp4", nil); err != nil {
		t.Fatalf("RegisterComponentEditor: %v", err)
	}

	// Nil bridge returns ErrNilBridge consistently.
	var nilBridge *mcp.Bridge
	if !errors.Is(nilBridge.Attach(nil), mcp.ErrNilBridge) {
		t.Fatalf("nil.Attach = %v, want ErrNilBridge", nilBridge.Attach(nil))
	}
	if _, err := nilBridge.CallTool(context.Background(), mcp.ToolScenesList, nil); !errors.Is(err, mcp.ErrNilBridge) {
		t.Fatalf("nil.CallTool = %v, want ErrNilBridge", err)
	}
	if !errors.Is(mcp.RegisterComponent[comp](nil, "comp"), mcp.ErrNilBridge) {
		t.Fatal("RegisterComponent(nil) did not return ErrNilBridge")
	}
}

func TestReleaseCameraFallback(t *testing.T) {
	camScene := &tilemap.Camera{X: 1, Y: 2, Zoom: 1, Width: 320, Height: 180}
	sc := &scene.Scene{Camera: camScene}
	b := mcp.New(mcp.Config{Scene: sc})
	if b.Camera() != camScene {
		t.Fatalf("Camera() = %p, want scene camera %p", b.Camera(), camScene)
	}
	cam2 := &tilemap.Camera{X: 3, Y: 4, Zoom: 2, Width: 320, Height: 180}
	b.SetScene(&scene.Scene{Camera: cam2})
	if b.Camera() != cam2 {
		t.Fatalf("Camera() after SetScene = %p, want %p", b.Camera(), cam2)
	}

	cam3D := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	b3 := mcp.New(mcp.Config{Camera3D: cam3D})
	if b3.Camera3D() != cam3D {
		t.Fatalf("Camera3D() = %p, want %p", b3.Camera3D(), cam3D)
	}
}

type stubHandler struct {
	minLevel        slog.Level
	count           int
	attrs           int
	withAttrsCalled int
	withGroupCalled int
	group           string
}

func (h *stubHandler) Enabled(_ context.Context, level slog.Level) bool {
	return level >= h.minLevel
}
func (h *stubHandler) Handle(context.Context, slog.Record) error {
	h.count++
	return nil
}
func (h *stubHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	h.withAttrsCalled++
	h.attrs += len(attrs)
	return h
}
func (h *stubHandler) WithGroup(name string) slog.Handler {
	h.withGroupCalled++
	h.group = name
	return h
}

func TestReleaseLogBufferPassThrough(t *testing.T) {
	next := &stubHandler{minLevel: slog.LevelInfo}
	buf := mcp.NewLogBuffer(mcp.LogBufferOptions{Capacity: 128, Next: next})
	if buf.Len() != 0 || buf.Cap() != 0 || buf.Dropped() != 0 || buf.LatestSeq() != 0 {
		t.Fatalf("unexpected non-zero buffer stats: len=%d cap=%d dropped=%d seq=%d", buf.Len(), buf.Cap(), buf.Dropped(), buf.LatestSeq())
	}
	// Empty WithAttrs / WithGroup must return receiver unchanged per slog.Handler contract.
	if buf.WithAttrs(nil) != buf || next.withAttrsCalled != 0 {
		t.Fatalf("WithAttrs(nil) delegated to next (calls=%d)", next.withAttrsCalled)
	}
	if buf.WithGroup("") != buf || next.withGroupCalled != 0 {
		t.Fatalf("WithGroup(\"\") delegated to next (calls=%d)", next.withGroupCalled)
	}
	// Direct Handle below next's minLevel must not invoke next.Handle.
	if err := buf.Handle(context.Background(), slog.Record{Level: slog.LevelDebug, Message: "skip"}); err != nil {
		t.Fatalf("Handle(debug): %v", err)
	}
	if next.count != 0 {
		t.Fatalf("Handle forwarded disabled level: count=%d", next.count)
	}
	logger := slog.New(buf).With("k", "v").WithGroup("g")
	logger.Info("hello")
	if next.count != 1 || next.attrs != 1 || next.group != "g" {
		t.Fatalf("downstream handler got count=%d attrs=%d group=%q, want 1, 1, %q", next.count, next.attrs, next.group, "g")
	}
	buf.Clear()
	if res := buf.Read(mcp.LogReadOptions{}); res.Configured || len(res.Entries) != 0 {
		t.Fatalf("Read() = %+v, want empty", res)
	}

	b := mcp.New(mcp.Config{Log: &mcp.LogConfig{Buffer: buf}})
	if b.LogBuffer() != buf {
		t.Fatalf("LogBuffer() = %p, want %p", b.LogBuffer(), buf)
	}

	// Nil LogBuffer must never panic and matches !release nil semantics.
	var nilBuf *mcp.LogBuffer
	if nilBuf.Tee(next) != nil {
		t.Fatal("(*LogBuffer)(nil).Tee(next) != nil")
	}
	if nilBuf.Enabled(context.Background(), slog.LevelError) {
		t.Fatal("(*LogBuffer)(nil).Enabled() = true")
	}
	if err := nilBuf.Handle(context.Background(), slog.Record{}); err != nil {
		t.Fatalf("(*LogBuffer)(nil).Handle() = %v", err)
	}
	if nilBuf.WithAttrs([]slog.Attr{slog.String("a", "b")}) != nilBuf {
		t.Fatal("(*LogBuffer)(nil).WithAttrs() != nilBuf")
	}
	if nilBuf.WithGroup("g") != nilBuf {
		t.Fatal("(*LogBuffer)(nil).WithGroup() != nilBuf")
	}
	nilBuf.Clear()
	_ = nilBuf.Read(mcp.LogReadOptions{})
}

type stubActionSource struct {
	stepped int
	pressed bool
	justP   bool
	justR   bool
	axis    float64
}

func (s *stubActionSource) Step()                    { s.stepped++ }
func (s *stubActionSource) Pressed(string) bool      { return s.pressed }
func (s *stubActionSource) JustPressed(string) bool  { return s.justP }
func (s *stubActionSource) JustReleased(string) bool { return s.justR }
func (s *stubActionSource) Axis(string) float64      { return s.axis }

func TestReleaseReplayControllerPassThrough(t *testing.T) {
	src := &stubActionSource{pressed: true, justP: true, justR: false, axis: 0.75}
	ctrl := mcp.NewReplayController(mcp.ReplayConfig{Source: src})
	ctrl.Step()
	if src.stepped != 1 {
		t.Fatalf("Step did not forward to source: stepped=%d", src.stepped)
	}
	if !ctrl.Pressed("jump") || !ctrl.JustPressed("jump") || ctrl.JustReleased("jump") || ctrl.Axis("move") != 0.75 {
		t.Fatal("ReplayController did not forward live inputs in release build")
	}
	if ctrl.Recording() || ctrl.Replaying() {
		t.Fatal("Recording()/Replaying() reported true in release build")
	}
	if err := ctrl.SaveRecording("r", &replay.Recording{}); err != nil {
		t.Fatalf("SaveRecording: %v", err)
	}
	if _, ok := ctrl.GetRecording("r"); ok {
		t.Fatal("GetRecording reported found in release build")
	}
	if ctrl.DeleteRecording("r") {
		t.Fatal("DeleteRecording reported true in release build")
	}
	if names := ctrl.RecordingNames(); len(names) != 0 {
		t.Fatalf("RecordingNames() = %v, want empty", names)
	}

	b := mcp.New(mcp.Config{Replay: ctrl})
	if b.Replay() != ctrl {
		t.Fatalf("Replay() = %p, want %p", b.Replay(), ctrl)
	}
	b.SetReplay(nil)
	if b.Replay() != nil {
		t.Fatal("SetReplay(nil) did not clear Replay()")
	}

	// Nil ReplayController must never panic and matches !release nil SaveRecording error.
	var nilCtrl *mcp.ReplayController
	nilCtrl.Step()
	if nilCtrl.Pressed("a") || nilCtrl.JustPressed("a") || nilCtrl.JustReleased("a") || nilCtrl.Axis("x") != 0 {
		t.Fatal("nil ReplayController returned non-zero input")
	}
	if !errors.Is(nilCtrl.SaveRecording("r", &replay.Recording{}), mcp.ErrReplayNotConfigured) {
		t.Fatalf("nil.SaveRecording = %v, want ErrReplayNotConfigured", nilCtrl.SaveRecording("r", &replay.Recording{}))
	}
}

func TestReleaseDisabledHelpers(t *testing.T) {
	if got := mcp.FormatEntityRef(entities.MakeEntity(1, 2)); got != "" {
		t.Fatalf("FormatEntityRef = %q, want empty", got)
	}
	if _, err := mcp.ParseEntityRef("entity:1:2"); err == nil {
		t.Fatal("ParseEntityRef succeeded in release build, want error")
	}
	if _, err := mcp.RenderPNG(&core.Drawing{}, 16, 16, 0); err == nil {
		t.Fatal("RenderPNG succeeded in release build, want error")
	}
	if _, err := mcp.RenderRGBA(&core.Drawing{}, 16, 16, 0); err == nil {
		t.Fatal("RenderRGBA succeeded in release build, want error")
	}
	style := mcp.DefaultOverlayStyle()
	if style.BoundsColor == 0 || style.BoxColor == 0 {
		t.Fatalf("DefaultOverlayStyle returned zero colors: %+v", style)
	}
	hits := []mcp.PickHit{{Name: "far", Distance: 10}, {Name: "near", Distance: 2}}
	mcp.SortPickHits(hits)
	if hits[0].Name != "near" {
		t.Fatalf("SortPickHits = %+v, want near first", hits)
	}
}
