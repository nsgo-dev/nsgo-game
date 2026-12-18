//go:build release

package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"image"
	"log/slog"

	"github.com/nsgo-dev/nsgo-game/pkg/assets"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/replay"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
)

var errReleaseDisabled = errors.New("mcp: disabled in release builds")

// Bridge is a lightweight no-op stub in release builds: it registers no automation tools, attaches no web bridge, installs no default logger, and performs no tool dispatch.
// Camera, Camera3D, WithDrawCamera, Replay, and LogBuffer continue to pass through the caller's configured objects so game code works unchanged.
type Bridge struct {
	camera       *tilemap.Camera
	cameraFunc   func() *tilemap.Camera
	camera3D     *scene3d.Camera
	camera3DFunc func() *scene3d.Camera
	scenes       *scene.Manager
	scene        *scene.Scene
	sceneFunc    func() *scene.Scene
	replay       *ReplayController
	logBuf       *LogBuffer
}

// New returns a lightweight no-op Bridge in release builds without allocating tool registries or capture stores.
func New(cfg Config) *Bridge {
	var logBuf *LogBuffer
	if cfg.Log != nil {
		logBuf = cfg.Log.Buffer
	}
	return &Bridge{
		camera:       cfg.Camera,
		cameraFunc:   cfg.CameraFunc,
		camera3D:     cfg.Camera3D,
		camera3DFunc: cfg.Camera3DFunc,
		scenes:       cfg.Scenes,
		scene:        cfg.Scene,
		sceneFunc:    cfg.SceneFunc,
		replay:       cfg.Replay,
		logBuf:       logBuf,
	}
}

// Attach returns a lightweight no-op Bridge in release builds without registering any tools or web bridge on cx.
func Attach(_ *core.Scope, cfg Config) (*Bridge, error) {
	return New(cfg), nil
}

// Attach is a no-op in release builds and returns nil for a non-nil Bridge.
func (b *Bridge) Attach(*core.Scope) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// Detach is a no-op in release builds.
func (b *Bridge) Detach() {}

// Attached always reports false in release builds.
func (b *Bridge) Attached() bool { return false }

// Tools always returns nil in release builds.
func (b *Bridge) Tools() []automation.Tool { return nil }

// CallTool always returns an error in release builds because MCP tools are compiled out.
func (b *Bridge) CallTool(context.Context, string, json.RawMessage) (json.RawMessage, error) {
	if b == nil {
		return nil, ErrNilBridge
	}
	return nil, errReleaseDisabled
}

// SetWorld is a no-op in release builds.
func (b *Bridge) SetWorld(*entities.World) {}

// SetScene replaces the fallback Scene used by Bridge.Camera in release builds.
func (b *Bridge) SetScene(s *scene.Scene) {
	if b == nil {
		return
	}
	b.scene = s
}

// SetActions is a no-op in release builds.
func (b *Bridge) SetActions(*input.Actions) {}

// SetViewport is a no-op in release builds.
func (b *Bridge) SetViewport(*screen.Viewport) {}

// SetConsole is a no-op in release builds.
func (b *Bridge) SetConsole(*gamedebug.Console) {}

// SetVars is a no-op in release builds.
func (b *Bridge) SetVars(*flow.Vars) {}

// SetLoop is a no-op in release builds.
func (b *Bridge) SetLoop(*gameloop.Loop) {}

// SetAssets is a no-op in release builds.
func (b *Bridge) SetAssets(*assets.Manager) {}

// SetPhysics is a no-op in release builds.
func (b *Bridge) SetPhysics(*physics.World) {}

// SetRigidPhysics is a no-op in release builds.
func (b *Bridge) SetRigidPhysics(*physics.RigidWorld) {}

// CameraOverrideActive always reports false in release builds.
func (b *Bridge) CameraOverrideActive() bool { return false }

// Camera returns the game's 2D camera unchanged in release builds.
func (b *Bridge) Camera() *tilemap.Camera {
	if b == nil {
		return nil
	}
	if b.cameraFunc != nil {
		if c := b.cameraFunc(); c != nil {
			return c
		}
	}
	if b.camera != nil {
		return b.camera
	}
	if b.scenes != nil {
		if cur := b.scenes.Current(); cur != nil && cur.Scene != nil {
			return cur.Scene.Camera
		}
	}
	if b.sceneFunc != nil {
		if sc := b.sceneFunc(); sc != nil {
			return sc.Camera
		}
	}
	if b.scene != nil {
		return b.scene.Camera
	}
	return nil
}

// Camera3D returns the game's 3D camera unchanged in release builds.
func (b *Bridge) Camera3D() *scene3d.Camera {
	if b == nil {
		return nil
	}
	if b.camera3DFunc != nil {
		if c := b.camera3DFunc(); c != nil {
			return c
		}
	}
	return b.camera3D
}

// WithDrawCamera calls fn directly in release builds.
func (b *Bridge) WithDrawCamera(fn func()) {
	if fn != nil {
		fn()
	}
}

// HasPrefab always reports false in release builds.
func (b *Bridge) HasPrefab(string) bool { return false }

// RegisterPrefab is a no-op in release builds.
func (b *Bridge) RegisterPrefab(string, PrefabSpawner) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterEntityPrefab is a no-op in release builds.
func (b *Bridge) RegisterEntityPrefab(*entities.Prefab) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterScenePrefab is a no-op in release builds.
func (b *Bridge) RegisterScenePrefab(string, *sceneformat.SceneDoc) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterAsset is a no-op in release builds.
func (b *Bridge) RegisterAsset(CustomAsset) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterAtlas is a no-op in release builds.
func (b *Bridge) RegisterAtlas(string, string, string, *sprite.Atlas, func(context.Context, string) ([]byte, error)) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// LogBuffer returns any pre-created LogBuffer passed in Config.Log, or nil in release builds.
func (b *Bridge) LogBuffer() *LogBuffer {
	if b == nil {
		return nil
	}
	return b.logBuf
}

// Replay returns the ReplayController configured on b, or nil if none is set.
func (b *Bridge) Replay() *ReplayController {
	if b == nil {
		return nil
	}
	return b.replay
}

// SetReplay replaces the ReplayController configured on b.
func (b *Bridge) SetReplay(ctrl *ReplayController) {
	if b == nil {
		return
	}
	b.replay = ctrl
}

// RegisterComponent is a no-op in release builds.
func RegisterComponent[T any](b *Bridge, _ string) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterComponentFunc is a no-op in release builds.
func RegisterComponentFunc(b *Bridge, _ string, _ func(w *entities.World, e entities.Entity) (any, bool, error)) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterMutableComponent is a no-op in release builds.
func RegisterMutableComponent[T any](b *Bridge, _ string) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterComponentEditor is a no-op in release builds.
func RegisterComponentEditor[T any](b *Bridge, _ string, _ func(w *entities.World, e entities.Entity, v T) error) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// FormatEntityRef returns "" in release builds.
func FormatEntityRef(entities.Entity) string { return "" }

// ParseEntityRef returns an error in release builds.
func ParseEntityRef(string) (entities.Entity, error) {
	return entities.Zero, errReleaseDisabled
}

// RenderPNG returns an error in release builds where software screenshot rasterization is compiled out.
func RenderPNG(*core.Drawing, int, int, core.Color) (RenderedPNG, error) {
	return RenderedPNG{}, errReleaseDisabled
}

// RenderRGBA returns an error in release builds where software screenshot rasterization is compiled out.
func RenderRGBA(*core.Drawing, int, int, core.Color) (*image.RGBA, error) {
	return nil, errReleaseDisabled
}

// DefaultOverlayStyle returns the default high-contrast colors for screenshot overlays.
func DefaultOverlayStyle() OverlayStyle {
	return OverlayStyle{
		BoundsColor:     core.RGB(0x00e5ff),
		BoxColor:        core.RGB(0x22c55e),
		CircleColor:     core.RGB(0x38bdf8),
		TriggerColor:    core.RGB(0xf472b6),
		SolidTileColor:  core.RGB(0xf59e0b),
		OneWayTileColor: core.RGB(0xc084fc),
		GridColor:       core.RGBA(0xffffff, 0x40),
		CameraColor:     core.RGB(0xfacc15),
		LabelTextColor:  core.RGB(0xffffff),
		LabelBgColor:    core.RGBA(0x000000, 0xc0),
	}
}

// LogBuffer is a pass-through slog.Handler stub in release builds that buffers nothing while still forwarding to any downstream Next handler.
type LogBuffer struct {
	_    [0]func() // match !release non-comparability
	next slog.Handler
}

// NewLogBuffer returns a pass-through LogBuffer stub in release builds.
func NewLogBuffer(opts LogBufferOptions) *LogBuffer {
	return &LogBuffer{next: opts.Next}
}

// Tee returns a LogBuffer stub that forwards log records to next in release builds.
func (b *LogBuffer) Tee(next slog.Handler) *LogBuffer {
	if b == nil {
		return nil
	}
	return &LogBuffer{next: next}
}

// Enabled forwards to the downstream handler when present, or reports false in release builds.
func (b *LogBuffer) Enabled(ctx context.Context, level slog.Level) bool {
	if b != nil && b.next != nil {
		return b.next.Enabled(ctx, level)
	}
	return false
}

// Handle forwards the record to the downstream handler when present and enabled, or returns nil in release builds.
func (b *LogBuffer) Handle(ctx context.Context, r slog.Record) error {
	if b != nil && b.next != nil && b.next.Enabled(ctx, r.Level) {
		return b.next.Handle(ctx, r)
	}
	return nil
}

// WithAttrs forwards attributes to the downstream handler when present.
func (b *LogBuffer) WithAttrs(attrs []slog.Attr) slog.Handler {
	if b == nil || len(attrs) == 0 {
		return b
	}
	if b.next != nil {
		return &LogBuffer{next: b.next.WithAttrs(attrs)}
	}
	return b
}

// WithGroup forwards the group name to the downstream handler when present.
func (b *LogBuffer) WithGroup(name string) slog.Handler {
	if b == nil || name == "" {
		return b
	}
	if b.next != nil {
		return &LogBuffer{next: b.next.WithGroup(name)}
	}
	return b
}

// Len always returns 0 in release builds.
func (b *LogBuffer) Len() int { return 0 }

// Cap always returns 0 in release builds.
func (b *LogBuffer) Cap() int { return 0 }

// Dropped always returns 0 in release builds.
func (b *LogBuffer) Dropped() uint64 { return 0 }

// LatestSeq always returns 0 in release builds.
func (b *LogBuffer) LatestSeq() uint64 { return 0 }

// Clear is a no-op in release builds.
func (b *LogBuffer) Clear() {}

// Read always returns an empty LogReadResult in release builds.
func (b *LogBuffer) Read(LogReadOptions) LogReadResult { return LogReadResult{} }

var _ replay.ActionSource = (*ReplayController)(nil)

// ReplayController is a pass-through replay.ActionSource stub in release builds that forwards directly to ReplayConfig.Source without linking recording or playback code.
type ReplayController struct {
	_      [0]func() // match !release non-comparability
	source replay.ActionSource
}

// NewReplayController returns a pass-through ReplayController stub in release builds.
func NewReplayController(cfg ReplayConfig) *ReplayController {
	return &ReplayController{source: cfg.Source}
}

// Step forwards to the live Source in release builds.
func (c *ReplayController) Step() {
	if c != nil && c.source != nil {
		c.source.Step()
	}
}

// Pressed forwards to the live Source in release builds.
func (c *ReplayController) Pressed(name string) bool {
	if c != nil && c.source != nil {
		return c.source.Pressed(name)
	}
	return false
}

// JustPressed forwards to the live Source in release builds.
func (c *ReplayController) JustPressed(name string) bool {
	if c != nil && c.source != nil {
		return c.source.JustPressed(name)
	}
	return false
}

// JustReleased forwards to the live Source in release builds.
func (c *ReplayController) JustReleased(name string) bool {
	if c != nil && c.source != nil {
		return c.source.JustReleased(name)
	}
	return false
}

// Axis forwards to the live Source in release builds.
func (c *ReplayController) Axis(name string) float64 {
	if c != nil && c.source != nil {
		return c.source.Axis(name)
	}
	return 0
}

// Recording always reports false in release builds.
func (c *ReplayController) Recording() bool { return false }

// Replaying always reports false in release builds.
func (c *ReplayController) Replaying() bool { return false }

// SaveRecording is a no-op in release builds, returning ErrReplayNotConfigured for a nil receiver.
func (c *ReplayController) SaveRecording(string, *replay.Recording) error {
	if c == nil {
		return ErrReplayNotConfigured
	}
	return nil
}

// GetRecording always reports not found in release builds.
func (c *ReplayController) GetRecording(string) (*replay.Recording, bool) { return nil, false }

// DeleteRecording always reports false in release builds.
func (c *ReplayController) DeleteRecording(string) bool { return false }

// RecordingNames always returns nil in release builds.
func (c *ReplayController) RecordingNames() []string { return nil }

// ScreenshotDir returns "" in release builds.
func (b *Bridge) ScreenshotDir() string { return "" }

// Viewport returns the zero Viewport and false in release builds.
func (b *Bridge) Viewport() (screen.Viewport, bool) { return screen.Viewport{}, false }

// ViewSize returns the zero Size in release builds.
func (b *Bridge) ViewSize() core.Size { return core.Size{} }

// RegisterTool is a no-op in release builds.
func (b *Bridge) RegisterTool(automation.Tool) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}

// RegisterTools is a no-op in release builds.
func (b *Bridge) RegisterTools(...automation.Tool) error {
	if b == nil {
		return ErrNilBridge
	}
	return nil
}
