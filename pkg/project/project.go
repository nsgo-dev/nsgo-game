package project

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"net"
	"net/url"
	"path"
	goruntime "runtime"
	rdebug "runtime/debug"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/internal/semver"
	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// FileName is the project file's name at a game's root.
const FileName = "game.yaml"

// CurrentVersion is the project file schema version this package reads and writes.
const CurrentVersion = 2

// SchemaURL is where the JSON Schema of version 2 project files (game.yaml) is published.
const SchemaURL = "https://nsgo.games/schemas/game.v2.json"

// SchemaURLV1 is where the JSON Schema of version 1 project files is published; Parse still reads them (FileVersion1).
const SchemaURLV1 = "https://nsgo.games/schemas/game.v1.json"

// File is the root of a versioned game.yaml project file.
type File struct {
	// Version is the schema version; it must equal CurrentVersion (2).
	Version int `yaml:"version" schema:"required"`
	// Name is the game's display name, which nsgo.yaml's name follows.
	Name string `yaml:"name" schema:"required"`
	// ID is the game's reverse-DNS application identifier, such as dev.nsgo.game.examples.caverun, which nsgo.yaml's id follows.
	ID string `yaml:"id" schema:"required"`
	// AppVersion is the game's release version, such as 0.1.0, which nsgo.yaml's version follows.
	AppVersion string `yaml:"appVersion" schema:"required"`
	// Origin records the source used by game new, when the project was copied from a template, example, directory, or pack.
	Origin *Origin `yaml:"origin,omitempty"`
	// Window is the main window's size, limits, title and appearance.
	Window Window `yaml:"window" schema:"required"`
	// Runtime holds process-wide runtime settings applied at startup.
	Runtime *Runtime `yaml:"runtime,omitempty"`
	// Display is the virtual resolution the game draws at; nil draws at the window's own size.
	Display *Display `yaml:"display,omitempty"`
	// Input is the input map bound into an input.Actions; nil binds nothing.
	Input *Input `yaml:"input,omitempty"`
	// Audio holds the master volume and the audio buses a sound.Mixer is configured with; nil configures nothing.
	Audio *Audio `yaml:"audio,omitempty"`
	// Physics holds the default 2D and 3D gravity, solver iterations and named collision layers shared by scenes; nil uses each engine's defaults.
	Physics *Physics `yaml:"physics,omitempty"`
	// VisibilityLayers maps human-readable visibility layer names (such as "p1", "p2", or "minimap") to bit indices in [0, 31], shared by scene objects, layers, and split-screen viewport cull masks.
	VisibilityLayers []VisibilityLayer `yaml:"visibilityLayers,omitempty"`
	// Autoload lists the scenes and resources loaded at startup; nil loads nothing.
	Autoload *Autoload `yaml:"autoload,omitempty"`
	// Export holds the build output directory and the export presets per platform, which nsgo.yaml's build section follows; nil leaves nsgo.yaml without them.
	Export *Export `yaml:"export,omitempty"`
	// Plugins lists the plugins enabled for this project, in activation order. A Go plugin records its name, Go module path (its version is whatever go.mod requires) and its own settings; a script plugin under editor/plugins/ omits module.
	Plugins []Plugin `yaml:"plugins,omitempty"`
	// Assets declares the atlases, textures, audio, fonts, models and asset manifest game assets builds; nil declares none.
	Assets *Assets `yaml:"assets,omitempty"`
	// Navigation holds the settings and agent types game navmesh bakes a scene's navigation meshes with (see the navbake3d package); nil bakes one agent type called DefaultNavAgent with the default settings.
	Navigation *Navigation `yaml:"navigation,omitempty"`
	// Tags points to the project's gameplay tag registry file (see the tags package); nil looks for tags.yaml at the project root when present.
	Tags *Tags `yaml:"tags,omitempty"`
	// Portal configures web-portal SDK integration (Poki, CrazyGames, or automatic page-host detection); nil disables portal SDK loading.
	Portal *Portal `yaml:"portal,omitempty"`
	// L10n configures project localization files such as per-language asset manifests (see the l10n package); nil declares none.
	L10n *L10n `yaml:"l10n,omitempty"`
	// EOS holds Epic Online Services product identifiers and desktop client policy settings (see the online/eos package); nil leaves EOS unconfigured.
	EOS *EOS `yaml:"eos,omitempty"`
	// Libraries lists the library indexes, beside the shared one, that game library and game plugin add read: each an https URL of an index file (plain http only to a loopback host), or a slash-separated path, relative to the project's directory, of an index file or a directory holding index.yaml. The shared library is read first unless the list names it, in which case it is read where it is listed; a pack or plugin two libraries list must be picked with -index. nil reads only the shared library.
	Libraries []string `yaml:"libraries,omitempty"`
	// Packs records the library packs installed into the project, in the order they were first installed: the files each wrote and the autoload entries and editor plugins each added, so that a later install of the pack can update it and a removal can undo it (see the tooling/library package). nil records none.
	Packs []Pack `yaml:"packs,omitempty"`
	// RequireSigned refuses to install a library entry its publisher has not signed (see the tooling/library package). Without it an unsigned entry installs with a warning; a signed entry is verified, and refused when its signature does not verify or its publisher revoked it, either way.
	RequireSigned bool `yaml:"requireSigned,omitempty"`
	// Overrides maps feature tags (built-in platform/build features such as mobile, desktop, web, debug, release, or custom preset features) to partial game.yaml sections merged over the base settings by File.For in feature order.
	Overrides map[string]Override `yaml:"overrides,omitempty"`
}

// PortalProvider constants name the values Portal.Provider accepts in game.yaml.
const (
	// PortalProviderAuto detects the hosting portal from the browser page host on web builds and is a no-op elsewhere.
	PortalProviderAuto = "auto"
	// PortalProviderNone disables web portal SDK integration.
	PortalProviderNone = "none"
	// PortalProviderPoki selects the Poki HTML5 SDK on web builds.
	PortalProviderPoki = "poki"
	// PortalProviderCrazyGames selects the CrazyGames SDK v3 on web builds.
	PortalProviderCrazyGames = "crazygames"
)

// Portal configures web-portal SDK integration for browser builds.
type Portal struct {
	// Provider selects the web portal SDK: "auto" (detect from the page host), "none" (disabled), "poki", or "crazygames". Empty defaults to "auto" when portal is present.
	Provider string `yaml:"provider,omitempty" schema:"enum=auto|none|poki|crazygames"`
	// ScriptURL optionally overrides the portal SDK script URL loaded on web builds (such as a local SDK stub); empty uses the provider's official CDN script.
	ScriptURL string `yaml:"scriptURL,omitempty"`
}

// EffectiveProvider returns the portal provider string: "none" when p is nil, "auto" when p.Provider is empty, or p.Provider otherwise.
func (p *Portal) EffectiveProvider() string {
	if p == nil {
		return PortalProviderNone
	}
	if p.Provider == "" {
		return PortalProviderAuto
	}
	return p.Provider
}

// Tags configures the project's gameplay tag registry file.
type Tags struct {
	// File is the slash-separated path relative to the project root to a YAML tag registry (such as "tags.yaml" or "data/tags.yaml").
	File string `yaml:"file" schema:"required"`
}

// L10n configures project localization files checked by game check and rewritten by game mv.
type L10n struct {
	// AssetManifests lists slash-separated paths relative to the project root to versioned YAML localized asset manifests (see the l10n package), such as "assets.yaml" or "l10n/assets.yaml".
	AssetManifests []string `yaml:"assetManifests,omitempty"`
}

// EOS configures Epic Online Services product and client identifiers for desktop Epic Games Store builds (see pkg/online/eos).
type EOS struct {
	// ProductID is the Epic Developer Portal Product ID.
	ProductID string `yaml:"productId" schema:"required"`
	// SandboxID is the Epic Developer Portal Sandbox ID.
	SandboxID string `yaml:"sandboxId" schema:"required"`
	// DeploymentID is the Epic Developer Portal Deployment ID.
	DeploymentID string `yaml:"deploymentId" schema:"required"`
	// ClientID is the EOS Desktop Client Policy ClientId.
	ClientID string `yaml:"clientId,omitempty"`
	// ClientSecret is the optional EOS Desktop Client Policy ClientSecret; omit it here and set eos.Config.ClientSecret from CI or environment variables if you prefer to keep it out of version control.
	ClientSecret string `yaml:"clientSecret,omitempty"`
	// ProductName overrides File.Name when calling EOS_Initialize.
	ProductName string `yaml:"productName,omitempty"`
	// ProductVersion overrides File.AppVersion when calling EOS_Initialize.
	ProductVersion string `yaml:"productVersion,omitempty"`
	// EncryptionKey is an optional 64-hex-character key used by EOS storage and stats.
	EncryptionKey string `yaml:"encryptionKey,omitempty"`
	// DisableOverlay disables the Epic Social Overlay when true.
	DisableOverlay bool `yaml:"disableOverlay,omitempty"`
}

// Runtime holds process-wide runtime settings applied at startup.
type Runtime struct {
	// Memory configures the Go soft memory limit and GC target.
	Memory *RuntimeMemory `yaml:"memory,omitempty"`
}

// RuntimeMemory configures the Go garbage collector per target platform.
type RuntimeMemory struct {
	// LimitMB maps a platform name of Platforms, such as macos, ios or web, to the Go soft memory limit in megabytes that ApplyRuntime sets on it.
	LimitMB map[string]int64 `yaml:"limitMB,omitempty"`
	// GCPercent is the Go GC target percentage, from 0 to 1000, that ApplyRuntime sets on every platform; nil leaves the runtime's.
	GCPercent *int `yaml:"gcPercent,omitempty"`
}

// ApplyRuntime applies the runtime settings for the platform the game runs on: the LimitMB entry of that platform (macos on darwin, web on js, otherwise the GOOS name) as the Go soft memory limit, and GCPercent. A missing platform entry leaves the memory limit unchanged.
func (f *File) ApplyRuntime() { f.applyRuntime(runtimePlatform(goruntime.GOOS)) }

func (f *File) applyRuntime(platform string) {
	if f == nil || f.Runtime == nil || f.Runtime.Memory == nil {
		return
	}
	m := f.Runtime.Memory
	if limit, ok := m.LimitMB[platform]; ok && limit > 0 {
		rdebug.SetMemoryLimit(limit << 20)
	}
	if m.GCPercent != nil {
		rdebug.SetGCPercent(*m.GCPercent)
	}
}

// runtimePlatform maps a GOOS value to the name Platforms gives it.
func runtimePlatform(goos string) string {
	switch goos {
	case "darwin":
		return "macos"
	case "js":
		return "web"
	default:
		return goos
	}
}

// Origin describes where a project created by game new came from.
type Origin struct {
	// Kind is what the project was copied from: template for a template game new embeds, or example, directory or pack.
	Kind string `yaml:"kind"`
	// Source names the source: the Go module of a template, or the module path in the go.mod of the directory a copy was made from (the directory's name when it has none). The path the copy was made from is not recorded, as it belongs to one machine.
	Source string `yaml:"source"`
	// Digest is the SHA-256 digest of the copied source files, using the library listing algorithm.
	Digest string `yaml:"digest,omitempty"`
	// Path is the template's name, such as cards2d, when Kind is template.
	Path string `yaml:"path,omitempty"`
	// Keep lists the template residue warnings game check leaves out for a deliberate as-is copy: rules, data, name, readme or credits.
	Keep []string `yaml:"keep,omitempty,flow"`
}

// OriginKeep are the values Origin.Keep accepts, one per template residue warning game check reports.
var OriginKeep = []string{"rules", "data", "name", "readme", "credits"}

// Window is the main window's content size in points, its size limits, its title, title bar and appearance.
type Window struct {
	// Title is the window's title; empty uses File.Name.
	Title string `yaml:"title,omitempty"`
	// Width is the window's starting content width in points; it must be positive.
	Width float32 `yaml:"width" schema:"required,exclusiveMinimum=0"`
	// Height is the window's starting content height in points; it must be positive.
	Height float32 `yaml:"height" schema:"required,exclusiveMinimum=0"`
	// MinWidth is the smallest content width the user may resize the window to; 0 is no limit.
	MinWidth float32 `yaml:"minWidth,omitempty" schema:"minimum=0"`
	// MinHeight is the smallest content height the user may resize the window to; 0 is no limit.
	MinHeight float32 `yaml:"minHeight,omitempty" schema:"minimum=0"`
	// MaxWidth is the largest content width the user may resize the window to; 0 is no limit.
	MaxWidth float32 `yaml:"maxWidth,omitempty" schema:"minimum=0"`
	// MaxHeight is the largest content height the user may resize the window to; 0 is no limit.
	MaxHeight float32 `yaml:"maxHeight,omitempty" schema:"minimum=0"`
	// Resizable says whether the user may resize the window; nil defaults to true.
	Resizable *bool `yaml:"resizable,omitempty"`
	// Fullscreen says whether the app requests fullscreen at startup; nil leaves the platform default unchanged.
	Fullscreen *bool `yaml:"fullscreen,omitempty"`
	// Appearance starts the app "light" or "dark" whatever the system's; empty follows the system. nsgo.yaml's appearance follows it.
	Appearance string `yaml:"appearance,omitempty" schema:"enum=light|dark"`
	// TitleBar controls the desktop title bar: "hidden" (the default) lets the game fill the window, while "system" keeps the platform title bar.
	TitleBar string `yaml:"titleBar,omitempty" schema:"enum=hidden|system"`
}

// Display is the virtual resolution a screen.Viewport maps onto the window.
type Display struct {
	// Width is the virtual canvas width in game points; it must be positive.
	Width float32 `yaml:"width" schema:"required,exclusiveMinimum=0"`
	// Height is the virtual canvas height in game points; it must be positive.
	Height float32 `yaml:"height" schema:"required,exclusiveMinimum=0"`
	// Mode is how the canvas fits a window of another aspect ratio: "fit" (the default when empty), "fill", "stretch" or "expand", as screen.Mode names them.
	Mode string `yaml:"mode,omitempty" schema:"enum=fit|fill|stretch|expand"`
	// IntegerScale scales by whole multiples only, as screen.Viewport.IntegerScale does.
	IntegerScale bool `yaml:"integerScale,omitempty"`
	// PixelSnap aligns the canvas to whole points, as screen.Viewport.PixelSnap does.
	PixelSnap bool `yaml:"pixelSnap,omitempty"`
	// BarColor is the CSS color of letterbox and pillarbox bars, parsed with core.ParseColor; empty is opaque black.
	BarColor string `yaml:"barColor,omitempty"`
}

// Input is a game's input map: named actions with their physical bindings, prioritized mapping contexts, axes over pairs of actions, device motion axes, game controller stick axes and 2D vector actions.
type Input struct {
	// Actions are the named actions in the order they are declared.
	Actions []Action `yaml:"actions,omitempty"`
	// Contexts are named mapping contexts with priorities; an enabled context's bindings consume their physical inputs so lower-priority contexts and top-level actions do not see them.
	Contexts []InputContext `yaml:"contexts,omitempty"`
	// Axes are the named axes, each reading -1 for its negative action and +1 for its positive one.
	Axes []Axis `yaml:"axes,omitempty"`
	// MotionAxes are the named axes read from the device's tilt and gyroscope.
	MotionAxes []MotionAxis `yaml:"motionAxes,omitempty"`
	// GamepadAxes are the named axes read from a connected game controller's analog sticks.
	GamepadAxes []GamepadAxis `yaml:"gamepadAxes,omitempty"`
	// Vectors are named 2D actions read by input.Actions.Vector, normalized to length 1 by default.
	Vectors []Vector `yaml:"vectors,omitempty"`
}

// InputContext is a named set of action bindings with a priority for one mode of play, such as walking, driving or a menu.
type InputContext struct {
	// Name uniquely identifies the mapping context.
	Name string `yaml:"name" schema:"required"`
	// Priority orders contexts: a higher priority takes precedence, and among equal priorities the context pushed last does.
	Priority int `yaml:"priority,omitempty"`
	// Enabled controls whether BindInput leaves this context enabled after pushing it; omitted defaults to true.
	Enabled *bool `yaml:"enabled,omitempty"`
	// Actions are the context's named actions and their bindings in declaration order.
	Actions []Action `yaml:"actions,omitempty"`
}

// Action is one named action and the physical inputs that trigger it.
type Action struct {
	// Name uniquely identifies the action.
	Name string `yaml:"name" schema:"required"`
	// Bindings are the inputs that press the action; an action without any is declared for code to bind, such as one an axis reads.
	Bindings []Binding `yaml:"bindings,omitempty"`
	// Assist declares which player motor assists (hold-to-toggle, mash-to-hold) apply to this action; nil leaves the action ineligible so menu actions are never latched.
	Assist *ActionAssist `yaml:"assist,omitempty,flow"`
}

// ActionAssist declares which player motor assists an action opts into.
type ActionAssist struct {
	// Toggle reports whether a player may latch this action on press and release it on the next press.
	Toggle bool `yaml:"toggle,omitempty"`
	// Mash reports whether a player may satisfy rapid-press mashing of this action by holding it.
	Mash bool `yaml:"mash,omitempty"`
	// MashRate is the synthetic press rate in presses per second used when MashToHold is active; 0 uses input.DefaultMashRate (10). Refused when Mash is false.
	MashRate float64 `yaml:"mashRate,omitempty" schema:"minimum=0"`
}

// Binding kinds name the input.Input constructors.
const (
	// KindTouchRegion is a touch inside Region (input.TouchRegion).
	KindTouchRegion = "touchRegion"
	// KindMouseButton is Button held anywhere on the view (input.MouseButton).
	KindMouseButton = "mouseButton"
	// KindMouseRegion is Button held inside Region (input.MouseRegion).
	KindMouseRegion = "mouseRegion"
	// KindKey is Key held on a keyboard, following the active keyboard layout (input.Key).
	KindKey = "key"
	// KindKeyCode is Code held at a physical keyboard position, independent of layout (input.KeyCode).
	KindKeyCode = "keyCode"
	// KindGamepadButton is Button held on a connected game controller (input.GamepadButton).
	KindGamepadButton = "gamepadButton"
)

// BindingKinds lists every binding kind a game.yaml action may declare, in display order.
var BindingKinds = []string{KindTouchRegion, KindMouseButton, KindMouseRegion, KindKey, KindKeyCode, KindGamepadButton}

// MouseButtons lists the mouse button names accepted by KindMouseButton and KindMouseRegion.
var MouseButtons = []string{"left", "right", "middle", "back", "forward"}

// GamepadButtons lists the W3C Standard Gamepad button names accepted by KindGamepadButton.
var GamepadButtons = []string{
	"south", "east", "west", "north",
	"leftShoulder", "rightShoulder", "leftTrigger", "rightTrigger",
	"back", "start", "leftStick", "rightStick",
	"dpadUp", "dpadDown", "dpadLeft", "dpadRight",
	"home",
}

// MotionAxes lists the device motion sensor axis names accepted by MotionAxis.Axis.
var MotionAxes = []string{"tiltX", "tiltY", "tiltZ", "gyroX", "gyroY", "gyroZ"}

// GamepadAxes lists the W3C Standard Gamepad stick axis names accepted by GamepadAxis.Axis.
var GamepadAxes = []string{"leftX", "leftY", "rightX", "rightY"}

// TriggerKinds lists the fixed-step trigger kinds accepted by Trigger.Kind.
var TriggerKinds = []string{"hold", "tap", "doubleTap", "chord", "repeat"}

// ModifierKinds lists the value modifier kinds accepted by Modifier.Kind.
var ModifierKinds = []string{"negate", "swizzle", "scale"}

// VectorSticks lists the gamepad stick names accepted by Vector.Stick.
var VectorSticks = []string{"left", "right"}

// Binding is one physical input bound to an action, with an optional fixed-step trigger and value modifiers.
type Binding struct {
	// Kind is KindTouchRegion, KindMouseButton, KindMouseRegion, KindKey, KindKeyCode or KindGamepadButton.
	Kind string `yaml:"kind" schema:"required,enum=touchRegion|mouseButton|mouseRegion|key|keyCode|gamepadButton"`
	// Button is a mouse button ("left", "right", "middle", "back" or "forward") for KindMouseButton and KindMouseRegion, or a standard gamepad button (one of GamepadButtons) for KindGamepadButton; refused by other kinds.
	Button string `yaml:"button,omitempty"`
	// Key is the keyboard key name (such as "a", "space", "left", "enter" or "shift") for KindKey, matched case-insensitively as input.Key does; refused by other kinds.
	Key string `yaml:"key,omitempty"`
	// Code is the physical keyboard position (such as "KeyW", "ArrowLeft", "Space" or "ShiftLeft") for KindKeyCode, as input.KeyCode reads it; refused by other kinds.
	Code string `yaml:"code,omitempty"`
	// Region is the rectangle in virtual coordinates (or view coordinates without a Display) that KindTouchRegion and KindMouseRegion test; refused by other kinds.
	Region *Rect `yaml:"region,omitempty,flow"`
	// Trigger configures fixed-step hold, tap, doubleTap, chord or repeat evaluation for this binding.
	Trigger *Trigger `yaml:"trigger,omitempty,flow"`
	// Modifiers transform this binding's evaluated value in order (negate, swizzle, scale).
	Modifiers []Modifier `yaml:"modifiers,omitempty"`
}

// Trigger configures fixed-step hold, tap, doubleTap, chord or repeat evaluation on a Binding.
type Trigger struct {
	// Kind is "hold", "tap", "doubleTap", "chord" or "repeat".
	Kind string `yaml:"kind" schema:"required,enum=hold|tap|doubleTap|chord|repeat"`
	// Time is the hold duration, maximum tap duration, or optional repeat initial delay in milliseconds; refused by "chord".
	Time int `yaml:"time,omitempty" schema:"minimum=0"`
	// Interval is the double-tap window or repeat interval in milliseconds; required and positive for "repeat", refused by "hold", "tap" and "chord".
	Interval int `yaml:"interval,omitempty" schema:"minimum=0"`
	// With names the declared action required by a "chord" trigger; refused by other trigger kinds.
	With string `yaml:"with,omitempty"`
}

// Modifier transforms an evaluated binding or vector value.
type Modifier struct {
	// Kind is "negate", "swizzle" or "scale".
	Kind string `yaml:"kind" schema:"required,enum=negate|swizzle|scale"`
	// Scale uniformly multiplies the value when Kind is "scale" and X/Y are omitted; must be finite and positive. Refused by other kinds.
	Scale float64 `yaml:"scale,omitempty" schema:"minimum=0"`
	// X multiplies the X component when Kind is "scale"; must be finite and non-negative. Refused by other kinds.
	X float64 `yaml:"x,omitempty" schema:"minimum=0"`
	// Y multiplies the Y component when Kind is "scale"; must be finite and non-negative. Refused by other kinds.
	Y float64 `yaml:"y,omitempty" schema:"minimum=0"`
}

// Rect is an axis-aligned rectangle with a positive size.
type Rect struct {
	// X is the horizontal origin in virtual points.
	X float32 `yaml:"x,omitempty"`
	// Y is the vertical origin in virtual points.
	Y float32 `yaml:"y,omitempty"`
	// Width is the rectangle's width in virtual points; it must be positive.
	Width float32 `yaml:"width" schema:"required,exclusiveMinimum=0"`
	// Height is the rectangle's height in virtual points; it must be positive.
	Height float32 `yaml:"height" schema:"required,exclusiveMinimum=0"`
}

// Bounds returns r as core.Bounds.
func (r Rect) Bounds() core.Bounds {
	return core.Bounds{
		Origin: core.Point{X: core.Points(r.X), Y: core.Points(r.Y)},
		Size:   core.Size{Width: core.Points(r.Width), Height: core.Points(r.Height)},
	}
}

// Axis is a named axis over two actions, as input.Actions.BindAxis binds it.
type Axis struct {
	// Name uniquely identifies the axis.
	Name string `yaml:"name" schema:"required"`
	// Negative names a declared action that drives the axis toward -1; at least one of Negative and Positive is required.
	Negative string `yaml:"negative,omitempty"`
	// Positive names a declared action that drives the axis toward +1; at least one of Negative and Positive is required.
	Positive string `yaml:"positive,omitempty"`
}

// MotionAxis is a named axis read from a device motion sensor, as input.Actions.BindMotionAxis binds it.
type MotionAxis struct {
	// Name uniquely identifies the motion axis.
	Name string `yaml:"name" schema:"required"`
	// Axis is "tiltX", "tiltY", "tiltZ", "gyroX", "gyroY" or "gyroZ".
	Axis string `yaml:"axis" schema:"required,enum=tiltX|tiltY|tiltZ|gyroX|gyroY|gyroZ"`
	// DeadZone is the sensor dead zone in [0, 1); 0 takes input.MotionAxisOptions' default.
	DeadZone float64 `yaml:"deadZone,omitempty" schema:"minimum=0,exclusiveMaximum=1"`
	// Sensitivity scales the reading; 0 takes input.MotionAxisOptions' default.
	Sensitivity float64 `yaml:"sensitivity,omitempty" schema:"minimum=0"`
	// MaxRange is the full-deflection sensor range; 0 takes input.MotionAxisOptions' default.
	MaxRange float64 `yaml:"maxRange,omitempty" schema:"minimum=0"`
	// Smoothing is the low-pass smoothing factor in [0, 1); 0 disables smoothing.
	Smoothing float64 `yaml:"smoothing,omitempty" schema:"minimum=0,exclusiveMaximum=1"`
	// Invert negates the resulting axis value.
	Invert bool `yaml:"invert,omitempty"`
}

// GamepadAxis is a named axis read from a connected game controller's analog stick, as input.Actions.BindGamepadAxis binds it.
type GamepadAxis struct {
	// Name uniquely identifies the gamepad axis.
	Name string `yaml:"name" schema:"required"`
	// Axis is "leftX", "leftY", "rightX" or "rightY".
	Axis string `yaml:"axis" schema:"required,enum=leftX|leftY|rightX|rightY"`
	// DeadZone is the stick deflection below which the axis reads 0, strictly less than 1; 0 uses input.DefaultGamepadDeadZone and a negative value turns the dead zone off.
	DeadZone float64 `yaml:"deadZone,omitempty" schema:"exclusiveMaximum=1"`
	// Axial applies DeadZone to this axis alone instead of radially over both axes of the stick.
	Axial bool `yaml:"axial,omitempty"`
	// Sensitivity multiplies the dead-zoned reading before clamping to [-1, 1]; 0 uses 1.
	Sensitivity float64 `yaml:"sensitivity,omitempty" schema:"minimum=0"`
	// Invert negates the resulting axis value.
	Invert bool `yaml:"invert,omitempty"`
}

// Vector is a named 2D action read by input.Actions.Vector, driven by two axes (X and Y), four directional actions (Left, Right, Up, Down), and/or a gamepad stick ("left" or "right").
type Vector struct {
	// Name uniquely identifies the vector action.
	Name string `yaml:"name" schema:"required"`
	// X names a declared axis or action contributing to the horizontal component.
	X string `yaml:"x,omitempty"`
	// Y names a declared axis or action contributing to the vertical component.
	Y string `yaml:"y,omitempty"`
	// Left names a declared action driving X toward -1.
	Left string `yaml:"left,omitempty"`
	// Right names a declared action driving X toward +1.
	Right string `yaml:"right,omitempty"`
	// Up names a declared action driving Y toward -1.
	Up string `yaml:"up,omitempty"`
	// Down names a declared action driving Y toward +1.
	Down string `yaml:"down,omitempty"`
	// Stick names a gamepad stick ("left" or "right") driving X and Y.
	Stick string `yaml:"stick,omitempty" schema:"enum=left|right"`
	// DeadZone is the stick dead zone strictly less than 1 when Stick is set; 0 uses input.DefaultGamepadDeadZone and a negative value turns it off. Refused without Stick.
	DeadZone float64 `yaml:"deadZone,omitempty" schema:"exclusiveMaximum=1"`
	// Axial applies DeadZone per axis instead of radially when Stick is set. Refused without Stick.
	Axial bool `yaml:"axial,omitempty"`
	// Sensitivity multiplies stick readings when Stick is set; 0 uses 1. Refused without Stick.
	Sensitivity float64 `yaml:"sensitivity,omitempty" schema:"minimum=0"`
	// InvertX negates the stick's horizontal axis when Stick is set. Refused without Stick.
	InvertX bool `yaml:"invertX,omitempty"`
	// InvertY negates the stick's vertical axis when Stick is set. Refused without Stick.
	InvertY bool `yaml:"invertY,omitempty"`
	// Normalize scales vectors longer than 1 back to length 1; omitted defaults to true.
	Normalize *bool `yaml:"normalize,omitempty"`
	// Modifiers transform the vector value in order (negate, swizzle, scale).
	Modifiers []Modifier `yaml:"modifiers,omitempty"`
}

// Audio is the master volume, global voice budget, buses (sound.Mixer groups), concurrency groups, and bus ducking rules a game plays through.
type Audio struct {
	// Master is the default master volume in [0, 1]; nil leaves it at 1.
	Master *float32 `yaml:"master,omitempty" schema:"minimum=0,maximum=1"`
	// MaxVoices is the mixer's global concurrent voice budget; 0 uses sound.DefaultMaxVoices.
	MaxVoices int `yaml:"maxVoices,omitempty" schema:"minimum=0"`
	// Buses are the mixer groups in declaration order.
	Buses []Bus `yaml:"buses,omitempty"`
	// Concurrency lists shared concurrency groups limiting and resolving overlapping voices across sounds.
	Concurrency []ConcurrencyGroup `yaml:"concurrency,omitempty"`
	// Duck lists bus ducking rules that lower one bus while another bus or concurrency group plays.
	Duck []BusDuck `yaml:"duck,omitempty"`
}

// ConcurrencyGroup defines a shared voice concurrency group under audio.concurrency.
type ConcurrencyGroup struct {
	// Name is the unique concurrency group name referenced by sounds.
	Name string `yaml:"name" schema:"required"`
	// Max is the maximum simultaneous active voices in this group (or per owner when scope is owner); 0 imposes no group cap.
	Max int `yaml:"max,omitempty" schema:"minimum=0"`
	// Resolve chooses which voice is dropped when max is reached: refuse (default), oldest, farthest, quietest, or lowestPriority.
	Resolve string `yaml:"resolve,omitempty" schema:"enum=refuse|oldest|farthest|quietest|lowestPriority"`
	// Scope chooses whether max, retrigger, and duck apply across the whole group ("global", default) or per sound owner ("owner").
	Scope string `yaml:"scope,omitempty" schema:"enum=global|owner"`
	// Retrigger is the minimum duration between accepted voice starts in this group (or owner).
	Retrigger time.Duration `yaml:"retrigger,omitempty"`
	// StealFade is the fade-out duration applied to voices stolen by this group's resolution rule.
	StealFade time.Duration `yaml:"stealFade,omitempty"`
	// Duck lowers older active voices in the same concurrency scope while newer voices play.
	Duck *AudioDuck `yaml:"duck,omitempty,flow"`
}

// AudioDuck configures ducking reduction and attack/release envelope timing for a concurrency group.
type AudioDuck struct {
	// Amount is the volume reduction fraction in [0, 1] (0 disables ducking, 0.4 lowers by 40%, 1 silences).
	Amount float32 `yaml:"amount" schema:"required,minimum=0,maximum=1"`
	// Attack is how quickly ducking ramps in; 0 applies immediately.
	Attack time.Duration `yaml:"attack,omitempty"`
	// Release is how quickly volume recovers; 0 restores immediately.
	Release time.Duration `yaml:"release,omitempty"`
}

// BusDuck lowers one mixer bus while another bus or concurrency group has active sounds.
type BusDuck struct {
	// Bus is the mixer bus whose volume is lowered.
	Bus string `yaml:"bus" schema:"required"`
	// By is the triggering mixer bus or concurrency group name.
	By string `yaml:"by" schema:"required"`
	// Amount is the volume reduction fraction in [0, 1] (0 disables ducking, 0.4 lowers by 40%, 1 silences).
	Amount float32 `yaml:"amount" schema:"required,minimum=0,maximum=1"`
	// Attack is how quickly bus fades down when by starts playing; 0 applies immediately.
	Attack time.Duration `yaml:"attack,omitempty"`
	// Release is how quickly bus recovers once by finishes playing; 0 restores immediately.
	Release time.Duration `yaml:"release,omitempty"`
}

// Bus is one sound.Mixer group: its default volume and its DSP effect chain.
type Bus struct {
	// Name is the mixer group, such as "music" or "sfx".
	Name string `yaml:"name" schema:"required"`
	// Volume is the default volume in [0, 1] until the player sets one; nil leaves it at 1.
	Volume *float32 `yaml:"volume,omitempty" schema:"minimum=0,maximum=1"`
	// Effects is the bus's DSP chain, applied in order.
	Effects []Effect `yaml:"effects,omitempty"`
}

// Effect is one DSP effect on a bus; exactly one field must be set.
type Effect struct {
	// LowPass is a biquad low-pass filter.
	LowPass *Filter `yaml:"lowPass,omitempty,flow"`
	// HighPass is a biquad high-pass filter.
	HighPass *Filter `yaml:"highPass,omitempty,flow"`
	// Delay is a feedback delay line.
	Delay *Delay `yaml:"delay,omitempty,flow"`
	// Reverb is a Freeverb-style reverb.
	Reverb *Reverb `yaml:"reverb,omitempty,flow"`
	// Convolution reverberates with a recorded or baked impulse response file.
	Convolution *Convolution `yaml:"convolution,omitempty,flow"`
	// Gain scales every sample by a non-negative factor.
	Gain *Gain `yaml:"gain,omitempty,flow"`
	// Bitcrush quantizes bit depth and sample rate.
	Bitcrush *Bitcrush `yaml:"bitcrush,omitempty,flow"`
	// BandPass keeps the band around its frequency.
	BandPass *BandFilter `yaml:"bandPass,omitempty,flow"`
	// Notch cuts the band around its frequency.
	Notch *BandFilter `yaml:"notch,omitempty,flow"`
	// PeakingEQ boosts or cuts one band by gain.
	PeakingEQ *GainFilter `yaml:"peakingEq,omitempty,flow"`
	// LowShelf raises or lowers everything below its frequency.
	LowShelf *GainFilter `yaml:"lowShelf,omitempty,flow"`
	// HighShelf raises or lowers everything above its frequency.
	HighShelf *GainFilter `yaml:"highShelf,omitempty,flow"`
	// EQ shapes several peaking bands in order.
	EQ *EQ `yaml:"eq,omitempty,flow"`
	// Compressor compresses levels above its threshold.
	Compressor *Compressor `yaml:"compressor,omitempty,flow"`
	// Limiter clips every sample to its ceiling.
	Limiter *Limiter `yaml:"limiter,omitempty,flow"`
	// Distortion shapes a driven signal.
	Distortion *Distortion `yaml:"distortion,omitempty,flow"`
	// Chorus adds a modulated delay copy.
	Chorus *Chorus `yaml:"chorus,omitempty,flow"`
	// Phaser sweeps all-pass stages with feedback.
	Phaser *Phaser `yaml:"phaser,omitempty,flow"`
	// PitchShift retunes by semitones without changing duration.
	PitchShift *PitchShift `yaml:"pitchShift,omitempty,flow"`
	// Panner moves a stereo signal between channels.
	Panner *Panner `yaml:"panner,omitempty,flow"`
	// StereoWidth narrows or widens a stereo signal.
	StereoWidth *StereoWidth `yaml:"stereoWidth,omitempty,flow"`
	// Custom is a plugin-registered bus effect built through sound.RegisterEffect.
	Custom *CustomEffect `yaml:"custom,omitempty"`
}

// CustomEffect configures a plugin-registered sound.BusEffect by its namespaced type and parameters.
type CustomEffect struct {
	// Type is the namespaced effect name registered with sound.RegisterEffect, such as "dynakit.compressor".
	Type string `yaml:"type" schema:"required,minLength=1"`
	// Params holds effect-specific parameters passed to the registered sound.EffectFactory.
	Params map[string]any `yaml:"params,omitempty"`
}

// MarshalYAML writes type first and params (when non-empty) with keys sorted in strict byte order for deterministic YAML output.
func (c CustomEffect) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	var typeNode yaml.Node
	if err := typeNode.Encode(c.Type); err != nil {
		return nil, err
	}
	node.Content = append(node.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: "type"},
		unwrapYAMLDoc(&typeNode),
	)
	if len(c.Params) > 0 {
		paramsNode, err := encodeSortedYAMLValue(c.Params)
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Value: "params"},
			paramsNode,
		)
	}
	return node, nil
}

func unwrapYAMLDoc(n *yaml.Node) *yaml.Node {
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) == 1 {
		return n.Content[0]
	}
	return n
}

func encodeSortedYAMLValue(v any) (*yaml.Node, error) {
	switch val := v.(type) {
	case map[string]any:
		m := &yaml.Node{Kind: yaml.MappingNode}
		for _, k := range slices.Sorted(maps.Keys(val)) {
			var kn yaml.Node
			if err := kn.Encode(k); err != nil {
				return nil, err
			}
			vn, err := encodeSortedYAMLValue(val[k])
			if err != nil {
				return nil, err
			}
			m.Content = append(m.Content, unwrapYAMLDoc(&kn), vn)
		}
		return m, nil
	case []any:
		s := &yaml.Node{Kind: yaml.SequenceNode}
		for _, elem := range val {
			en, err := encodeSortedYAMLValue(elem)
			if err != nil {
				return nil, err
			}
			s.Content = append(s.Content, en)
		}
		return s, nil
	default:
		var n yaml.Node
		if err := n.Encode(v); err != nil {
			return nil, err
		}
		out := unwrapYAMLDoc(&n)
		sortYAMLMappings(out)
		return out, nil
	}
}

func sortYAMLMappings(n *yaml.Node) {
	if n == nil {
		return
	}
	switch n.Kind {
	case yaml.DocumentNode, yaml.SequenceNode:
		for _, c := range n.Content {
			sortYAMLMappings(c)
		}
	case yaml.MappingNode:
		pairs := make([][2]*yaml.Node, 0, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			sortYAMLMappings(n.Content[i+1])
			pairs = append(pairs, [2]*yaml.Node{n.Content[i], n.Content[i+1]})
		}
		slices.SortFunc(pairs, func(a, b [2]*yaml.Node) int {
			if c := strings.Compare(a[0].Value, b[0].Value); c != 0 {
				return c
			}
			return strings.Compare(a[0].Tag, b[0].Tag)
		})
		n.Content = n.Content[:0]
		for _, p := range pairs {
			n.Content = append(n.Content, p[0], p[1])
		}
	}
}

func cloneEQ(eq *EQ) *EQ {
	if eq == nil {
		return nil
	}
	return &EQ{Bands: slices.Clone(eq.Bands)}
}

func cloneCustomEffect(c *CustomEffect) *CustomEffect {
	if c == nil {
		return nil
	}
	return &CustomEffect{
		Type:   c.Type,
		Params: cloneAnyMap(c.Params),
	}
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch val := v.(type) {
	case map[string]any:
		return cloneAnyMap(val)
	case []any:
		out := make([]any, len(val))
		for i, elem := range val {
			out[i] = cloneAnyValue(elem)
		}
		return out
	default:
		return v
	}
}

// BandFilter is a band-pass or notch filter around Hz (sound.BandPass, sound.Notch).
type BandFilter struct {
	// Hz is the band center in hertz; it must be positive.
	Hz float64 `yaml:"hz" schema:"required,exclusiveMinimum=0"`
	// Q is the resonance; 0 is Butterworth.
	Q float64 `yaml:"q,omitempty" schema:"minimum=0"`
}

// GainFilter is a peaking or shelf filter around Hz with GainDB (sound.PeakingEQ, sound.LowShelf, sound.HighShelf).
type GainFilter struct {
	// Hz is the band center for a peaking filter, or the shelf corner; it must be positive.
	Hz float64 `yaml:"hz" schema:"required,exclusiveMinimum=0"`
	// GainDB is the boost or cut in dB.
	GainDB float64 `yaml:"gainDb" schema:"required"`
	// Q is the resonance; 0 is Butterworth.
	Q float64 `yaml:"q,omitempty" schema:"minimum=0"`
}

// EQ is the peaking bands sound.EQ applies in order.
type EQ struct {
	// Bands are the peaking bands, at least one.
	Bands []EQBand `yaml:"bands" schema:"required,minItems=1"`
}

// EQBand is one band of EQ.
type EQBand struct {
	// Hz is the band center or shelf corner in hertz; it must be positive.
	Hz float64 `yaml:"hz" schema:"required,exclusiveMinimum=0"`
	// GainDB is the boost or cut in dB.
	GainDB float64 `yaml:"gainDb" schema:"required"`
	// Q is the band's resonance; 0 is Butterworth.
	Q float64 `yaml:"q,omitempty" schema:"minimum=0"`
	// Kind selects the band shape: peaking (default when empty), lowShelf or highShelf.
	Kind string `yaml:"kind,omitempty" schema:"enum=peaking|lowShelf|highShelf"`
}

// Compressor is a feed-forward peak compressor (sound.Compressor or sound.SidechainCompressor).
type Compressor struct {
	// ThresholdDB is the level above which it acts.
	ThresholdDB float64 `yaml:"thresholdDb" schema:"required"`
	// Ratio is how much the level above the threshold is compressed; it must be above 1.
	Ratio float64 `yaml:"ratio" schema:"required,exclusiveMinimum=1"`
	// AttackMs and ReleaseMs are the envelope times in milliseconds; 0 reacts at once.
	AttackMs  float64 `yaml:"attackMs,omitempty" schema:"minimum=0"`
	ReleaseMs float64 `yaml:"releaseMs,omitempty" schema:"minimum=0"`
	// Sidechain optionally names another declared audio bus whose level keys this compressor.
	Sidechain string `yaml:"sidechain,omitempty"`
}

// Limiter limits every sample to its ceiling; when ReleaseMs is positive it runs as a lookahead true-peak limiter (sound.LookaheadLimiter).
type Limiter struct {
	// CeilingDB is the loudest level a sample may reach.
	CeilingDB float64 `yaml:"ceilingDb" schema:"required"`
	// ReleaseMs is the lookahead limiter's release time in milliseconds; 0 uses a sample clipper.
	ReleaseMs float64 `yaml:"releaseMs,omitempty" schema:"minimum=0"`
}

// Distortion drives a signal and shapes it with a transfer curve (sound.Distortion).
type Distortion struct {
	// Shape is clip, tanh or fold.
	Shape string `yaml:"shape" schema:"required,enum=clip|tanh|fold"`
	// DriveDB is how much the signal is driven before shaping, in dB.
	DriveDB float64 `yaml:"driveDb,omitempty"`
	// Mix is the dry/wet mix from 0 to 1.
	Mix float64 `yaml:"mix,omitempty" schema:"minimum=0,maximum=1"`
}

// Chorus is a modulated-delay chorus (sound.Chorus).
type Chorus struct {
	// RateHz is the sweep rate; it must be positive.
	RateHz float64 `yaml:"rateHz" schema:"required,exclusiveMinimum=0"`
	// DepthMs is the sweep depth around 20ms in milliseconds.
	DepthMs float64 `yaml:"depthMs,omitempty" schema:"minimum=0"`
	// Mix is the dry/wet mix from 0 to 1.
	Mix float64 `yaml:"mix,omitempty" schema:"minimum=0,maximum=1"`
}

// Phaser sweeps four all-pass stages (sound.Phaser).
type Phaser struct {
	// RateHz is the sweep rate; it must be positive.
	RateHz float64 `yaml:"rateHz" schema:"required,exclusiveMinimum=0"`
	// Mix is the dry/wet mix from 0 to 1.
	Mix float64 `yaml:"mix,omitempty" schema:"minimum=0,maximum=1"`
	// Feedback feeds the wet output back, from 0 to 0.9.
	Feedback float64 `yaml:"feedback,omitempty" schema:"minimum=0,maximum=0.9"`
}

// PitchShift retunes a signal by Semitones without changing its duration (sound.PitchShift).
type PitchShift struct {
	// Semitones is the shift from -48 to 48.
	Semitones float64 `yaml:"semitones" schema:"required,minimum=-48,maximum=48"`
}

// Panner moves a stereo signal between the channels (sound.Panner).
type Panner struct {
	// Pan is -1 for the left channel, 0 for equal power and 1 for the right.
	Pan float64 `yaml:"pan" schema:"required,minimum=-1,maximum=1"`
}

// StereoWidth narrows or widens a stereo signal (sound.StereoWidth).
type StereoWidth struct {
	// Width is 0 for mono, 1 unchanged and wider above 1.
	Width float64 `yaml:"width" schema:"required,minimum=0,maximum=4"`
}

// Filter is a biquad low-pass or high-pass filter (sound.LowPass, sound.HighPass).
type Filter struct {
	// CutoffHz is the cutoff frequency in hertz; it must be positive.
	CutoffHz float64 `yaml:"cutoffHz" schema:"required,exclusiveMinimum=0"`
	// Q is the filter's quality factor; 0 is Butterworth.
	Q float64 `yaml:"q,omitempty" schema:"minimum=0"`
}

// Delay is a feedback delay line (sound.Delay).
type Delay struct {
	// Time is the echo spacing, such as 250ms; it must be positive.
	Time time.Duration `yaml:"time" schema:"required"`
	// Feedback is the feedback gain in [0, 0.99].
	Feedback float64 `yaml:"feedback,omitempty" schema:"minimum=0,maximum=0.99"`
	// Wet is the wet mix level in [0, 1].
	Wet float64 `yaml:"wet,omitempty" schema:"minimum=0,maximum=1"`
}

// Reverb is a Freeverb-style reverb (sound.Reverb); each field is in [0, 1].
type Reverb struct {
	// RoomSize controls reverb decay size in [0, 1].
	RoomSize float64 `yaml:"roomSize,omitempty" schema:"minimum=0,maximum=1"`
	// Damping controls high-frequency attenuation in [0, 1].
	Damping float64 `yaml:"damping,omitempty" schema:"minimum=0,maximum=1"`
	// Wet is the wet mix level in [0, 1].
	Wet float64 `yaml:"wet,omitempty" schema:"minimum=0,maximum=1"`
}

// Convolution is a convolution reverb (sound.Convolution) whose room is an impulse response WAV file, loaded by File.LoadImpulseResponses.
type Convolution struct {
	// IR is the impulse response's slash-separated path from the project root, such as rooms/hall.ir.wav: a mono or stereo PCM or float WAV of at most 10 seconds.
	IR string `yaml:"ir" schema:"required,minLength=1"`
	// Wet is the wet mix level in [0, 1]; a send bus uses 1.
	Wet float64 `yaml:"wet" schema:"required,minimum=0,maximum=1"`

	ir *sound.ImpulseResponse
}

// ImpulseResponse returns the impulse response File.LoadImpulseResponses read from IR, or nil before it has.
func (c *Convolution) ImpulseResponse() *sound.ImpulseResponse {
	if c == nil {
		return nil
	}
	return c.ir
}

// Gain scales every sample by Factor (sound.Gain), which must be finite and non-negative.
type Gain struct {
	// Factor is the non-negative linear gain multiplier.
	Factor float64 `yaml:"factor" schema:"required,minimum=0"`
}

// Bitcrush is a lo-fi quantizer (sound.Bitcrush): Bits in [1, 15] and Downsample 0 or more, where 0 and 1 keep every frame.
type Bitcrush struct {
	// Bits is the quantized bit depth in [1, 15].
	Bits int `yaml:"bits" schema:"required,minimum=1,maximum=15"`
	// Downsample holds each sample for this many frames; 0 and 1 keep every frame.
	Downsample int `yaml:"downsample,omitempty" schema:"minimum=0"`
}

// Autoload lists the scenes and resources a game loads at startup.
type Autoload struct {
	// MainScene names the scene in Scenes the game starts in; empty leaves the choice to the game.
	MainScene string `yaml:"mainScene,omitempty"`
	// Scenes are sceneformat YAML documents, loaded and validated at startup.
	Scenes []Entry `yaml:"scenes,omitempty"`
	// Resources are other files loaded as bytes at startup, such as data tables.
	Resources []Entry `yaml:"resources,omitempty"`
}

// Entry is one autoloaded file.
type Entry struct {
	// Name uniquely identifies the entry within its list.
	Name string `yaml:"name" schema:"required"`
	// Path is the file's slash-separated path relative to the project root, as fs.ValidPath accepts it.
	Path string `yaml:"path" schema:"required"`
}

// ExportCreditsMode values control where game assets and game release write asset credits.
const (
	// ExportCreditsResources, the default when Export.Credits is empty, writes resources/credits.yaml in addition to CREDITS.md beside release packages.
	ExportCreditsResources = "resources"
	// ExportCreditsBeside writes only CREDITS.md beside release packages and leaves resources/credits.yaml unwritten.
	ExportCreditsBeside = "beside"
)

// Export holds the build output directory, optional release budgets, credits output mode, and one export preset per platform.
type Export struct {
	// Output is the directory builds are written to; empty is NSGo's default (dist).
	Output string `yaml:"output,omitempty"`
	// Budgets are optional release thresholds checked before and after each build (download size and frame time p95 at a quality profile).
	Budgets *Budgets `yaml:"budgets,omitempty"`
	// AllowResources lists project-relative dotfiles or dot-directories in resources/ that are intentionally shipped. They remain warnings in release readiness.
	AllowResources []string `yaml:"allowResources,omitempty"`
	// Credits controls whether game assets and game release also write resources/credits.yaml ("resources", the default when empty) or only write CREDITS.md beside release packages ("beside").
	Credits string `yaml:"credits,omitempty" schema:"enum=resources|beside"`
	// Presets are the platforms the game exports to, in build order.
	Presets []Preset `yaml:"presets,omitempty"`
}

// Budgets holds release size and performance thresholds checked against each built package.
type Budgets struct {
	// QualityProfile names the quality preset frameTimeP95Ms is measured at (for example "low", "medium", or "high"); empty defaults to "low".
	QualityProfile string `yaml:"qualityProfile,omitempty"`
	// DownloadSizeMB is the maximum acceptable release download size in megabytes; 0 leaves it unset.
	DownloadSizeMB float64 `yaml:"downloadSizeMB,omitempty" schema:"minimum=0"`
	// FrameTimeP95Ms is the maximum acceptable 95th-percentile frame time in milliseconds; 0 leaves it unset.
	FrameTimeP95Ms float64 `yaml:"frameTimeP95Ms,omitempty" schema:"minimum=0"`
}

// Preset is one named or single-platform export preset.
type Preset struct {
	// Name identifies the preset (such as steam-demo); required once two presets share a platform, unique among presets, and free of spaces, path separators, or control characters.
	Name string `yaml:"name,omitempty"`
	// Platform is one of Platforms, such as "web" or "macos".
	Platform string `yaml:"platform" schema:"required,enum=macos|windows|linux|ios|tvos|watchos|android|harmonyos|web|miniprogram|minigame"`
	// Targets are the NSGo build targets of the platform to build, such as macos_arm64; empty builds the platform name itself, which NSGo expands to its default targets.
	Targets []string `yaml:"targets,omitempty,flow"`
	// Features are the preset's custom feature tags, such as demo or mobile, each listed once and exposed at run time via project.Features and project.HasFeature and used to merge top-level overrides via File.For.
	Features []string `yaml:"features,omitempty,flow"`
	// Tags are the Go build tags the preset builds with, passed by game release through GOFLAGS, each listed once and made of ASCII letters, digits, underscores and dots.
	Tags []string `yaml:"tags,omitempty,flow"`
	// Include lists slash-separated glob patterns (supporting ** and path.Match wildcards), relative to the project root, of the assets the preset ships.
	Include []string `yaml:"include,omitempty,flow"`
	// Exclude lists slash-separated glob patterns (supporting ** and path.Match wildcards), relative to the project root, of the assets the preset leaves out of embedded assets, the manifest, and packaged resources.
	Exclude []string `yaml:"exclude,omitempty,flow"`
	// Delivery places named asset groups into the main package, named subpackages or the remote origin, and sets the package caps; nil keeps every asset in the single package the platform builds.
	Delivery *AssetDelivery `yaml:"delivery,omitempty"`
}

// AssetDelivery is where one export preset places its asset groups. Each group may appear in at most one of Main, Subpackages and Remote.
type AssetDelivery struct {
	// Main lists the asset groups shipped in the main package.
	Main []string `yaml:"main,omitempty,flow"`
	// Subpackages maps each subpackage name to the asset groups it ships; a name has no spaces or control characters.
	Subpackages map[string][]string `yaml:"subpackages,omitempty"`
	// Remote lists the asset groups served from the remote origin instead of a package.
	Remote []string `yaml:"remote,omitempty,flow"`
	// Caps are the package size limits of the preset in bytes.
	Caps *AssetCaps `yaml:"caps,omitempty"`
}

// AssetCaps are the package size limits of one export preset, in bytes; 0 leaves a limit unset. In YAML each field accepts either an integer byte count or a byte-size string such as 4MiB, 30MiB, 512KiB, 4MB or 1024B, as ParseByteSize parses it.
type AssetCaps struct {
	// Main is the largest size of the main package in bytes.
	Main int64 `yaml:"main,omitempty" schema:"minimum=0"`
	// Total is the largest size of all packages together in bytes.
	Total int64 `yaml:"total,omitempty" schema:"minimum=0"`
}

// UnmarshalYAML decodes an AssetCaps mapping whose main and total fields may be integer bytes or byte-size strings such as 4MiB or 30MiB, refusing unknown or duplicate keys.
func (c *AssetCaps) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	if value.Tag == "!!null" {
		*c = AssetCaps{}
		return nil
	}
	if value.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: asset delivery caps must be a mapping", value.Line)
	}
	*c = AssetCaps{}
	seen := make(map[string]bool, 2)
	for i := 0; i+1 < len(value.Content); i += 2 {
		k := value.Content[i]
		v := value.Content[i+1]
		if k.Kind == yaml.AliasNode && k.Alias != nil {
			k = k.Alias
		}
		if v.Kind == yaml.AliasNode && v.Alias != nil {
			v = v.Alias
		}
		if k.Kind != yaml.ScalarNode {
			return fmt.Errorf("line %d: asset delivery caps key must be a string", k.Line)
		}
		if seen[k.Value] {
			return fmt.Errorf("line %d: duplicate key %q in asset delivery caps", k.Line, k.Value)
		}
		seen[k.Value] = true
		switch k.Value {
		case "main":
			n, err := decodeCapBytes(v)
			if err != nil {
				return fmt.Errorf("line %d: caps.main: %w", v.Line, err)
			}
			c.Main = n
		case "total":
			n, err := decodeCapBytes(v)
			if err != nil {
				return fmt.Errorf("line %d: caps.total: %w", v.Line, err)
			}
			c.Total = n
		default:
			return fmt.Errorf("line %d: field %s not found in type project.AssetCaps", k.Line, k.Value)
		}
	}
	return nil
}

// ParseByteSize parses one delivery.caps value written as text and accepts exactly what game.yaml accepts for an export preset's delivery.caps.main and delivery.caps.total: a non-negative YAML integer byte count, or a non-negative decimal integer followed by B, KiB, MiB, GiB, KB, MB or GB, such as 4MiB, 512KiB or 4MB. Surrounding whitespace is ignored. An empty value or YAML null (~, null) yields 0, which leaves a cap unset, as it does in YAML. AssetCaps.UnmarshalYAML decodes each cap with the same code, so a tool that reads sizes with ParseByteSize agrees with game release.
func ParseByteSize(s string) (int64, error) {
	n, err := decodeCapBytes(&yaml.Node{Kind: yaml.ScalarNode, Value: strings.TrimSpace(s)})
	if err != nil {
		return 0, err
	}
	if n < 0 {
		return 0, fmt.Errorf("byte size %q must be non-negative", s)
	}
	return n, nil
}

// decodeCapBytes decodes one caps scalar by its YAML tag; a node without a tag, as ParseByteSize builds, resolves it the way the YAML parser resolves a plain scalar. The caller refuses negative results.
func decodeCapBytes(n *yaml.Node) (int64, error) {
	if n.Kind != yaml.ScalarNode {
		return 0, fmt.Errorf("must be an integer byte count or byte-size string such as 4MiB")
	}
	switch n.ShortTag() {
	case "!!null":
		return 0, nil
	case "!!int":
		var v int64
		if err := n.Decode(&v); err != nil {
			return 0, err
		}
		return v, nil
	case "!!str":
		return parseUnitByteSize(n.Value)
	}
	return 0, fmt.Errorf("invalid byte size %q; use integer bytes or a unit such as 4MiB", n.Value)
}

func parseUnitByteSize(raw string) (int64, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return 0, fmt.Errorf("empty byte size")
	}
	if s[0] == '-' {
		return 0, fmt.Errorf("byte size %q must be non-negative", raw)
	}
	i := 0
	for i < len(s) && s[i] >= '0' && s[i] <= '9' {
		i++
	}
	if i == 0 {
		return 0, fmt.Errorf("invalid byte size %q; expected a non-negative integer and unit such as 4MiB", raw)
	}
	num, err := strconv.ParseInt(s[:i], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid byte size %q: %w", raw, err)
	}
	unit := strings.TrimSpace(s[i:])
	var mult int64
	switch unit {
	case "", "B":
		mult = 1
	case "KiB":
		mult = 1 << 10
	case "MiB":
		mult = 1 << 20
	case "GiB":
		mult = 1 << 30
	case "KB":
		mult = 1_000
	case "MB":
		mult = 1_000_000
	case "GB":
		mult = 1_000_000_000
	default:
		return 0, fmt.Errorf("unknown byte-size unit %q in %q (use B, KiB, MiB, GiB, KB, MB or GB)", unit, raw)
	}
	if num > math.MaxInt64/mult {
		return 0, fmt.Errorf("byte size %q overflows int64", raw)
	}
	return num * mult, nil
}

// Plugin enables one plugin for the project. A listed plugin is on, and the order of File.Plugins is its activation order in the runtime and editor. A Go plugin records its module path (its version is whatever go.mod requires and is not recorded here); a script plugin under editor/plugins/ omits module.
type Plugin struct {
	// Name uniquely identifies the plugin: 1 to 64 lower-case ASCII letters, digits and '-', starting with a letter or digit.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Module is the Go module path providing the plugin, or the project's own module path for a Go plugin wired by hand; omit it for a script plugin under editor/plugins/.
	Module string `yaml:"module,omitempty" schema:"minLength=1"`
	// Settings holds the plugin's per-project settings, keyed by the field names the plugin declares (editor.PluginSettings): only the keys someone set, as the plugin supplies its own defaults. This package keeps it as an opaque mapping of YAML values and writes its keys sorted; the editor checks it against the plugin's fields when the plugin is built in and keeps it unchanged when it is not. Read it with File.PluginSettings.
	Settings map[string]any `yaml:"settings,omitempty"`
}

// MarshalYAML writes name, module (when non-empty) and, when non-empty, settings with its keys, and those of every mapping inside it, sorted in strict byte order, so the output is deterministic.
func (p Plugin) MarshalYAML() (any, error) {
	node := &yaml.Node{Kind: yaml.MappingNode}
	var nameVal yaml.Node
	if err := nameVal.Encode(p.Name); err != nil {
		return nil, err
	}
	node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "name"}, unwrapYAMLDoc(&nameVal))
	if p.Module != "" {
		var modVal yaml.Node
		if err := modVal.Encode(p.Module); err != nil {
			return nil, err
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "module"}, unwrapYAMLDoc(&modVal))
	}
	if len(p.Settings) > 0 {
		settings, err := encodeSortedYAMLValue(p.Settings)
		if err != nil {
			return nil, err
		}
		node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: "settings"}, settings)
	}
	return node, nil
}

// PluginSettings returns a copy of the settings game.yaml stores for the plugin called name: only the keys the project sets, with each value as YAML decodes it (bool, int, float64, string, nil, or a list or mapping of them). It returns nil when the plugin is not listed under plugins: or sets nothing. A game reads its plugins' settings through it without the editor and applies the plugin's own defaults to the keys it leaves out.
func (f *File) PluginSettings(name string) map[string]any {
	p := f.FindPlugin(name)
	if p == nil || len(p.Settings) == 0 {
		return nil
	}
	return cloneAnyMap(p.Settings)
}

// DefaultNavAgent names the agent type game navmesh bakes for when game.yaml declares none.
const DefaultNavAgent = "default"

// MaxNavVertsPerPoly is the largest Navigation.MaxVertsPerPoly.
const MaxNavVertsPerPoly = 12

// Navigation is the navigation mesh bake settings of a project, as navbake3d.Settings defines them: each field 0 or omitted takes navbake3d's default. The scene's own layers are all baked.
type Navigation struct {
	// CellSize is the width and depth of one cell of the voxel grid the level is baked on, in world units.
	CellSize float32 `yaml:"cellSize,omitempty"`
	// CellHeight is the height of one cell, the precision of heights, clearances and steps.
	CellHeight float32 `yaml:"cellHeight,omitempty"`
	// MinRegionArea is the smallest area of an island of walkable surface that is kept.
	MinRegionArea float32 `yaml:"minRegionArea,omitempty"`
	// MaxEdgeLength is the longest a polygon edge along a wall may be.
	MaxEdgeLength float32 `yaml:"maxEdgeLength,omitempty"`
	// MaxSimplificationError is the farthest a simplified outline may stray from the walkable area.
	MaxSimplificationError float32 `yaml:"maxSimplificationError,omitempty"`
	// MaxVertsPerPoly is the largest number of vertices in one polygon, from 3 to MaxNavVertsPerPoly.
	MaxVertsPerPoly int `yaml:"maxVertsPerPoly,omitempty"`
	// DetailSampleDistance is the spacing of the height samples polygons follow uneven ground with, at least CellSize.
	DetailSampleDistance float32 `yaml:"detailSampleDistance,omitempty"`
	// DetailSampleMaxError is how far the polygons' triangles may stray from the sampled height.
	DetailSampleMaxError float32 `yaml:"detailSampleMaxError,omitempty"`
	// Agents are the agent types a scene gets a navigation mesh each for, in the order the baked file lists them; empty bakes one called DefaultNavAgent.
	Agents []NavAgent `yaml:"agents,omitempty"`
}

// NavAgent is one agent type navigation meshes are baked for, as navbake3d.AgentType defines it; each size 0 or omitted takes navbake3d's default.
type NavAgent struct {
	// Name uniquely identifies the agent type, such as "humanoid".
	Name string `yaml:"name"`
	// Radius is how far the mesh keeps from walls and ledges.
	Radius float32 `yaml:"radius,omitempty"`
	// Height is the clearance the agent needs.
	Height float32 `yaml:"height,omitempty"`
	// MaxSlope is the steepest walkable slope in degrees, below 90.
	MaxSlope float32 `yaml:"maxSlope,omitempty"`
	// MaxClimb is the highest step the agent climbs.
	MaxClimb float32 `yaml:"maxClimb,omitempty"`
}

// Pack kinds name what a library pack holds.
const (
	// PackAsset is a pack of assets, such as images, atlases, sounds and data files.
	PackAsset = "asset"
	// PackPlugin is a pack that turns on editor plugins, with any files they read.
	PackPlugin = "plugin"
	// PackTemplate is a pack of scenes and prefabs a game starts from or builds on.
	PackTemplate = "template"
)

// PackKinds are the kinds a Pack may have, in the order the tools list them.
var PackKinds = []string{PackAsset, PackPlugin, PackTemplate}

// Pack is one library pack installed into the project. Its files are Dir joined with each of Files, Scenes and Resources name the autoload entries the install added (which must still be in the file; an entry the project held before the install is not the pack's and is not listed), and Plugins names the plugins from File.Plugins that the pack uses.
type Pack struct {
	// Name identifies the pack in its library: lower-case ASCII letters, digits and '-', starting with a letter or digit.
	Name string `yaml:"name" schema:"required"`
	// Kind is one of PackKinds.
	Kind string `yaml:"kind" schema:"required,enum=asset|plugin|template"`
	// PackVersion is the version of the pack that was installed, such as 1.2.0.
	PackVersion string `yaml:"packVersion" schema:"required"`
	// SHA256 is the pack's digest, 64 lower-case hexadecimal digits, which tells one release of the pack from another whatever its version says.
	SHA256 string `yaml:"sha256" schema:"required"`
	// Dir is the slash-separated directory inside the project the pack's files were written to.
	Dir string `yaml:"dir" schema:"required"`
	// Files are the slash-separated paths of the pack's files relative to Dir, sorted and unique.
	Files []string `yaml:"files,omitempty"`
	// Scenes names the autoload scenes the install added.
	Scenes []string `yaml:"scenes,omitempty,flow"`
	// Resources names the autoload resources the install added.
	Resources []string `yaml:"resources,omitempty,flow"`
	// Plugins names the plugins listed under File.Plugins that the pack uses.
	Plugins []string `yaml:"plugins,omitempty,flow"`
}

// Paths returns the slash-separated paths of p's files from the project root, in the order of Files.
func (p *Pack) Paths() []string {
	out := make([]string, len(p.Files))
	for i, f := range p.Files {
		out[i] = path.Join(p.Dir, f)
	}
	return out
}

// FindPlugin returns the enabled plugin entry called name, or nil.
func (f *File) FindPlugin(name string) *Plugin {
	for i := range f.Plugins {
		if f.Plugins[i].Name == name {
			return &f.Plugins[i]
		}
	}
	return nil
}

// FindPack returns the installed pack called name, or nil.
func (f *File) FindPack(name string) *Pack {
	for i := range f.Packs {
		if f.Packs[i].Name == name {
			return &f.Packs[i]
		}
	}
	return nil
}

// Bool returns a pointer to v for optional fields such as Window.Resizable.
func Bool(v bool) *bool { return &v }

// Float32 returns a pointer to v for optional fields such as Bus.Volume and Audio.Master.
func Float32(v float32) *float32 { return &v }

const fixProject = "check game.yaml against the project schema (version: 2 with name, id, appVersion, and window)"

// Parse decodes a YAML project file and validates it. Unknown fields and trailing YAML documents are refused. A version 1 file is read and upgraded in memory to version 2, so Encode always writes version 2: its editor section goes, and each plugin it named under editor.plugins becomes a plugins entry wired by hand in the project's own module, which Parse, having no go.mod, takes to be the project's ID. game migrate rewrites the file on disk with each plugin's real module.
func Parse(data []byte) (*File, error) {
	f, err := parse(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixProject)
	}
	return f, nil
}

// FileVersion1 is the version 1 project file that Parse reads and upgrades: version 2's fields except plugins, which version 1 refuses, plus the editor section that version 2 replaced with plugins.
type FileVersion1 struct {
	File `yaml:",inline"`
	// Editor is the scene editor's settings, which version 2 removed.
	Editor *EditorVersion1 `yaml:"editor,omitempty"`
}

// EditorVersion1 is version 1's editor section.
type EditorVersion1 struct {
	// Plugins names the editor plugins the project turns on, in the order their panels and tools appear; each becomes a version 2 plugins entry. Each name is unique and has no spaces or control characters.
	Plugins []string `yaml:"plugins,omitempty,flow"`
}

// IsVersion1 reports whether data is a YAML mapping whose version is the integer 1, a file Parse upgrades in memory and game migrate rewrites as version 2.
func IsVersion1(data []byte) bool {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return false
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return false
	}
	root := doc.Content[0]
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "version" {
			val := root.Content[i+1]
			return val.Kind == yaml.ScalarNode && val.ShortTag() == "!!int" && val.Value == "1"
		}
	}
	return false
}

// version1Upgrade turns a decoded version 1 file into version 2: version becomes 2, the editor section goes, and each name under editor.plugins becomes a plugins entry with module ownModule, the module of a plugin wired by hand in the project.
func version1Upgrade(v1 *FileVersion1, ownModule string) (*File, error) {
	if len(v1.File.Plugins) > 0 {
		return nil, loaderr.Errorf("plugins", "list version 1 plugins under editor.plugins, or run `game migrate` to upgrade game.yaml to version 2", "project: version 1 has no top-level plugins; it lists plugins under editor.plugins")
	}
	f := v1.File
	f.Version = CurrentVersion
	if v1.Editor != nil && len(v1.Editor.Plugins) > 0 {
		if err := manifest.ValidateModulePath(ownModule); err != nil {
			return nil, loaderr.Errorf("editor.plugins", "run `game migrate` to upgrade game.yaml to version 2 with each plugin's module", "project: cannot upgrade editor.plugins of version 1 in memory: the project's module %q: %v", ownModule, err)
		}
		f.Plugins = make([]Plugin, 0, len(v1.Editor.Plugins))
		for _, name := range v1.Editor.Plugins {
			f.Plugins = append(f.Plugins, Plugin{Name: name, Module: ownModule})
		}
	}
	return &f, nil
}

func parse(data []byte) (*File, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("", fixProject, "project: empty project file")
	}
	v1 := IsVersion1(data)
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var f File
	if v1 {
		var old FileVersion1
		if err := dec.Decode(&old); err != nil {
			return nil, fmt.Errorf("project: decode: %w", err)
		}
		upgraded, err := version1Upgrade(&old, old.ID)
		if err != nil {
			return nil, err
		}
		f = *upgraded
	} else if err := dec.Decode(&f); err != nil {
		return nil, fmt.Errorf("project: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Errorf("", "keep one YAML document in game.yaml", "project: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("project: decode: %w", err)
	}
	if !v1 && len(f.Plugins) > 0 {
		if err := checkExplicitEmptyPluginModules(data, f.Plugins); err != nil {
			return nil, err
		}
	}
	if err := Validate(&f); err != nil {
		return nil, err
	}
	if f.Assets != nil {
		f.Assets.normalize()
	}
	yamlzero.Normalize(&f)
	return &f, nil
}

// MustParse is Parse for a project file that is part of the program, such as an embedded game.yaml: it panics on an invalid file.
func MustParse(data []byte) *File {
	f, err := Parse(data)
	if err != nil {
		panic(err)
	}
	return f
}

// ReadFS reads and parses FileName at the root of fsys.
func ReadFS(fsys fs.FS) (*File, error) {
	data, err := fs.ReadFile(fsys, FileName)
	if err != nil {
		return nil, fmt.Errorf("project: %w", err)
	}
	f, err := Parse(data)
	if err != nil {
		return nil, loaderr.WithFile(err, FileName)
	}
	return f, nil
}

// Encode validates f and serializes it as deterministic 2-space YAML that Parse reads back unchanged.
func Encode(f *File) ([]byte, error) {
	if err := Validate(f); err != nil {
		return nil, err
	}
	out := f
	if f.Assets != nil {
		for _, at := range f.Assets.Atlases {
			if len(at.Scales) > 0 && !slices.Equal(at.Scales, at.NormalizedScales()) {
				out = f.Clone()
				out.Assets.normalize()
				break
			}
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(yamlzero.Clean(out)); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("project: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("project: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Clone returns a deep copy of f, which Validate accepts exactly when it accepts f.
func (f *File) Clone() *File {
	if f == nil {
		return nil
	}
	c := *f
	if f.Origin != nil {
		o := *f.Origin
		o.Keep = slices.Clone(f.Origin.Keep)
		c.Origin = &o
	}
	c.Window.Resizable = clonePtr(f.Window.Resizable)
	c.Window.Fullscreen = clonePtr(f.Window.Fullscreen)
	if f.Runtime != nil {
		c.Runtime = &Runtime{}
		if f.Runtime.Memory != nil {
			c.Runtime.Memory = &RuntimeMemory{LimitMB: maps.Clone(f.Runtime.Memory.LimitMB), GCPercent: clonePtr(f.Runtime.Memory.GCPercent)}
		}
	}
	if f.Display != nil {
		d := *f.Display
		c.Display = &d
	}
	if f.Input != nil {
		in := Input{
			Actions:     cloneInputActions(f.Input.Actions),
			Axes:        append([]Axis(nil), f.Input.Axes...),
			MotionAxes:  append([]MotionAxis(nil), f.Input.MotionAxes...),
			GamepadAxes: append([]GamepadAxis(nil), f.Input.GamepadAxes...),
		}
		if f.Input.Contexts != nil {
			in.Contexts = make([]InputContext, len(f.Input.Contexts))
			for i, ctx := range f.Input.Contexts {
				in.Contexts[i] = InputContext{
					Name:     ctx.Name,
					Priority: ctx.Priority,
					Enabled:  clonePtr(ctx.Enabled),
					Actions:  cloneInputActions(ctx.Actions),
				}
			}
		}
		if f.Input.Vectors != nil {
			in.Vectors = make([]Vector, len(f.Input.Vectors))
			for i, v := range f.Input.Vectors {
				nv := v
				nv.Normalize = clonePtr(v.Normalize)
				if v.Modifiers != nil {
					nv.Modifiers = append([]Modifier(nil), v.Modifiers...)
				}
				in.Vectors[i] = nv
			}
		}
		c.Input = &in
	}
	if f.Audio != nil {
		a := Audio{
			Master:    clonePtr(f.Audio.Master),
			MaxVoices: f.Audio.MaxVoices,
		}
		if f.Audio.Buses != nil {
			a.Buses = make([]Bus, len(f.Audio.Buses))
			for i, b := range f.Audio.Buses {
				nb := Bus{Name: b.Name, Volume: clonePtr(b.Volume)}
				if b.Effects != nil {
					nb.Effects = make([]Effect, len(b.Effects))
					for j, e := range b.Effects {
						nb.Effects[j] = Effect{
							LowPass:     clonePtr(e.LowPass),
							HighPass:    clonePtr(e.HighPass),
							Delay:       clonePtr(e.Delay),
							Reverb:      clonePtr(e.Reverb),
							Convolution: clonePtr(e.Convolution),
							Gain:        clonePtr(e.Gain),
							Bitcrush:    clonePtr(e.Bitcrush),
							BandPass:    clonePtr(e.BandPass),
							Notch:       clonePtr(e.Notch),
							PeakingEQ:   clonePtr(e.PeakingEQ),
							LowShelf:    clonePtr(e.LowShelf),
							HighShelf:   clonePtr(e.HighShelf),
							EQ:          cloneEQ(e.EQ),
							Compressor:  clonePtr(e.Compressor),
							Limiter:     clonePtr(e.Limiter),
							Distortion:  clonePtr(e.Distortion),
							Chorus:      clonePtr(e.Chorus),
							Phaser:      clonePtr(e.Phaser),
							PitchShift:  clonePtr(e.PitchShift),
							Panner:      clonePtr(e.Panner),
							StereoWidth: clonePtr(e.StereoWidth),
							Custom:      cloneCustomEffect(e.Custom),
						}
					}
				}
				a.Buses[i] = nb
			}
		}
		if f.Audio.Concurrency != nil {
			a.Concurrency = make([]ConcurrencyGroup, len(f.Audio.Concurrency))
			for i, cg := range f.Audio.Concurrency {
				cg.Duck = clonePtr(cg.Duck)
				a.Concurrency[i] = cg
			}
		}
		if f.Audio.Duck != nil {
			a.Duck = append([]BusDuck(nil), f.Audio.Duck...)
		}
		c.Audio = &a
	}
	c.Physics = clonePhysics(f.Physics)
	if f.VisibilityLayers != nil {
		c.VisibilityLayers = append([]VisibilityLayer(nil), f.VisibilityLayers...)
	}
	if f.Autoload != nil {
		c.Autoload = &Autoload{
			MainScene: f.Autoload.MainScene,
			Scenes:    append([]Entry(nil), f.Autoload.Scenes...),
			Resources: append([]Entry(nil), f.Autoload.Resources...),
		}
	}
	if f.Export != nil {
		e := Export{
			Output:         f.Export.Output,
			Budgets:        clonePtr(f.Export.Budgets),
			AllowResources: slices.Clone(f.Export.AllowResources),
			Credits:        f.Export.Credits,
		}
		if f.Export.Presets != nil {
			e.Presets = make([]Preset, len(f.Export.Presets))
			for i, p := range f.Export.Presets {
				e.Presets[i] = Preset{Name: p.Name, Platform: p.Platform, Targets: append([]string(nil), p.Targets...), Features: slices.Clone(p.Features), Tags: slices.Clone(p.Tags), Include: slices.Clone(p.Include), Exclude: slices.Clone(p.Exclude), Delivery: cloneAssetDelivery(p.Delivery)}
			}
		}
		c.Export = &e
	}
	if f.Plugins != nil {
		c.Plugins = slices.Clone(f.Plugins)
		for i := range c.Plugins {
			c.Plugins[i].Settings = cloneAnyMap(c.Plugins[i].Settings)
		}
	}
	c.Assets = f.Assets.clone()
	if f.Navigation != nil {
		n := *f.Navigation
		n.Agents = slices.Clone(f.Navigation.Agents)
		c.Navigation = &n
	}
	if f.Tags != nil {
		t := *f.Tags
		c.Tags = &t
	}
	if f.Portal != nil {
		p := *f.Portal
		c.Portal = &p
	}
	if f.L10n != nil {
		c.L10n = &L10n{AssetManifests: slices.Clone(f.L10n.AssetManifests)}
	}
	if f.EOS != nil {
		e := *f.EOS
		c.EOS = &e
	}
	c.Libraries = slices.Clone(f.Libraries)
	if f.Packs != nil {
		c.Packs = make([]Pack, len(f.Packs))
		for i, p := range f.Packs {
			p.Files = slices.Clone(p.Files)
			p.Scenes = slices.Clone(p.Scenes)
			p.Resources = slices.Clone(p.Resources)
			p.Plugins = slices.Clone(p.Plugins)
			c.Packs[i] = p
		}
	}
	if f.Origin != nil {
		o := *f.Origin
		o.Keep = slices.Clone(f.Origin.Keep)
		c.Origin = &o
	}
	c.Overrides = cloneOverrides(f.Overrides)
	return &c
}

func clonePtr[T any](p *T) *T {
	if p == nil {
		return nil
	}
	v := *p
	return &v
}

// Validate checks that f conforms to the version 2 schema.
func Validate(f *File) error {
	if f == nil {
		return loaderr.Errorf("", fixProject, "project: nil project file")
	}
	if f.Version == 1 {
		return loaderr.Errorf("version", "run `game migrate` to upgrade game.yaml from version 1 to version 2", "project: version 1 is no longer supported; run `game migrate` to upgrade to version %d", CurrentVersion)
	}
	if f.Version != CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", CurrentVersion), "project: unsupported version %d (want %d)", f.Version, CurrentVersion)
	}
	if err := validateText("name", "name", f.Name, true); err != nil {
		return err
	}
	if err := validateID(f.ID); err != nil {
		return err
	}
	if f.AppVersion == "" || strings.IndexFunc(f.AppVersion, unicode.IsSpace) >= 0 || strings.IndexFunc(f.AppVersion, unicode.IsControl) >= 0 {
		return loaderr.Errorf("appVersion", "set appVersion to a non-empty version string without spaces", "project: appVersion %q must be non-empty without spaces", f.AppVersion)
	}
	if f.Origin != nil {
		if f.Origin.Kind == "" || f.Origin.Source == "" || strings.IndexFunc(f.Origin.Kind, unicode.IsSpace) >= 0 || strings.IndexFunc(f.Origin.Source, unicode.IsControl) >= 0 {
			return loaderr.Errorf("origin", "set origin.kind and origin.source to non-empty values without spaces or control characters", "project: origin is invalid")
		}
		if f.Origin.Digest != "" && (len(f.Origin.Digest) != 64 || strings.Trim(f.Origin.Digest, "0123456789abcdef") != "") {
			return loaderr.Errorf("origin.digest", "set origin.digest to a lowercase SHA-256", "project: origin.digest must be 64 lowercase hexadecimal characters")
		}
		for i, keep := range f.Origin.Keep {
			if !slices.Contains(OriginKeep, keep) {
				return loaderr.Errorf(fmt.Sprintf("origin.keep[%d]", i), "use one of "+strings.Join(OriginKeep, ", "), "project: unknown origin.keep value %q", keep)
			}
		}
	}
	if err := validateWindow(&f.Window); err != nil {
		return err
	}
	if err := validateRuntime(f.Runtime); err != nil {
		return err
	}
	if f.Display != nil {
		if err := validateDisplay(f.Display); err != nil {
			return err
		}
	}
	if f.Input != nil {
		if err := validateInput(f.Input); err != nil {
			return err
		}
	}
	if f.Audio != nil {
		if err := validateAudio(f.Audio); err != nil {
			return err
		}
	}
	if f.Physics != nil {
		if err := validatePhysics(f.Physics); err != nil {
			return err
		}
	}
	if err := validateVisibilityLayers(f.VisibilityLayers); err != nil {
		return err
	}
	if f.Autoload != nil {
		if err := validateAutoload(f.Autoload); err != nil {
			return err
		}
	}
	if f.Export != nil {
		if err := validateExport(f.Export); err != nil {
			return err
		}
	}
	if len(f.Plugins) > 0 {
		if err := validatePlugins(f.Plugins); err != nil {
			return err
		}
	}
	if err := f.Assets.Validate(); err != nil {
		return err
	}
	if f.Navigation != nil {
		if err := validateNavigation(f.Navigation); err != nil {
			return err
		}
	}
	if f.Tags != nil {
		if err := validateTags(f.Tags); err != nil {
			return err
		}
	}
	if f.Portal != nil {
		if err := validatePortal(f.Portal); err != nil {
			return err
		}
	}
	if f.L10n != nil {
		if err := validateL10n(f.L10n); err != nil {
			return err
		}
	}
	if f.EOS != nil {
		if err := validateEOS(f.EOS); err != nil {
			return err
		}
	}
	if err := validateLibraries(f.Libraries); err != nil {
		return err
	}
	if err := validatePacks(f); err != nil {
		return err
	}
	return validateOverrides(f)
}

func validatePortal(p *Portal) error {
	switch p.Provider {
	case "", PortalProviderAuto, PortalProviderNone, PortalProviderPoki, PortalProviderCrazyGames:
	default:
		return loaderr.Errorf("portal.provider", `set portal.provider to "auto", "none", "poki" or "crazygames"`, "project: unknown portal.provider %q", p.Provider)
	}
	if p.ScriptURL != "" {
		if p.Provider == PortalProviderNone {
			return loaderr.Errorf("portal.scriptURL", `remove portal.scriptURL or set portal.provider to "poki", "crazygames" or "auto"`, "project: portal.scriptURL cannot be set when portal.provider is %q", PortalProviderNone)
		}
		if err := validatePortalScriptURL(p.ScriptURL); err != nil {
			return loaderr.Errorf("portal.scriptURL", "set portal.scriptURL to an https:// URL, a localhost http:// URL, or a relative script path without spaces", "project: portal.scriptURL %q: %w", p.ScriptURL, err)
		}
	}
	return nil
}

func validatePortalScriptURL(raw string) error {
	if strings.IndexFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return errors.New("must not contain whitespace or control characters")
	}
	if strings.Contains(raw, `\`) {
		return errors.New("must use forward slashes")
	}
	if strings.HasPrefix(raw, "//") {
		return errors.New("protocol-relative URLs are not allowed")
	}
	if strings.Contains(raw, ":") {
		lower := strings.ToLower(raw)
		var (
			rest   string
			isHTTP bool
		)
		switch {
		case strings.HasPrefix(lower, "https://"):
			rest = raw[len("https://"):]
		case strings.HasPrefix(lower, "http://"):
			rest = raw[len("http://"):]
			isHTTP = true
		default:
			return errors.New("scheme must be https (or http for localhost)")
		}
		authority := rest
		if idx := strings.IndexAny(authority, "/?#"); idx >= 0 {
			authority = authority[:idx]
		}
		if authority == "" {
			return errors.New("missing host")
		}
		if strings.Contains(authority, "@") {
			return errors.New("userinfo is not allowed")
		}
		host, port, err := splitHostPortStrict(authority)
		if err != nil {
			return err
		}
		if port != "" {
			for i := 0; i < len(port); i++ {
				if port[i] < '0' || port[i] > '9' {
					return errors.New("invalid port")
				}
			}
		}
		if isHTTP {
			h := strings.ToLower(host)
			if h != "localhost" && h != "127.0.0.1" && h != "::1" {
				return errors.New("plain http is only allowed for localhost; use https")
			}
		}
		return nil
	}
	return nil
}

func splitHostPortStrict(authority string) (host, port string, err error) {
	if strings.HasPrefix(authority, "[") {
		end := strings.IndexByte(authority, ']')
		if end <= 1 {
			return "", "", errors.New("invalid IPv6 host")
		}
		host = authority[1:end]
		tail := authority[end+1:]
		if tail == "" {
			return host, "", nil
		}
		if !strings.HasPrefix(tail, ":") || len(tail) == 1 {
			return "", "", errors.New("invalid port")
		}
		return host, tail[1:], nil
	}
	if h, p, ok := strings.Cut(authority, ":"); ok {
		if h == "" || p == "" {
			return "", "", errors.New("missing host or port")
		}
		return h, p, nil
	}
	return authority, "", nil
}

func validateEOS(e *EOS) error {
	for _, req := range []struct {
		field string
		val   string
	}{
		{"productId", e.ProductID},
		{"sandboxId", e.SandboxID},
		{"deploymentId", e.DeploymentID},
	} {
		if err := validateEOSIdentifier("eos."+req.field, req.val, true, false); err != nil {
			return err
		}
	}
	for _, opt := range []struct {
		field  string
		val    string
		secret bool
	}{
		{"clientId", e.ClientID, false},
		{"clientSecret", e.ClientSecret, true},
	} {
		if err := validateEOSIdentifier("eos."+opt.field, opt.val, false, opt.secret); err != nil {
			return err
		}
	}
	if e.ProductName != "" {
		if err := validateNameAt("eos.productName", "eos.productName", e.ProductName); err != nil {
			return err
		}
	}
	if e.ProductVersion != "" {
		if err := validateNameAt("eos.productVersion", "eos.productVersion", e.ProductVersion); err != nil {
			return err
		}
	}
	if e.EncryptionKey != "" {
		if len(e.EncryptionKey) != 64 || !isHexString(e.EncryptionKey) {
			return loaderr.Errorf("eos.encryptionKey", "set eos.encryptionKey to 64 hexadecimal characters (or omit it)", "project: eos.encryptionKey must be 64 hexadecimal characters")
		}
	}
	return nil
}

func validateEOSIdentifier(field, val string, required, secret bool) error {
	if val == "" {
		if required {
			return loaderr.Errorf(field, fmt.Sprintf("set %s to the identifier from the Epic Developer Portal", field), "project: %s is required", field)
		}
		return nil
	}
	for _, r := range val {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			if secret {
				return loaderr.Errorf(field, fmt.Sprintf("remove spaces and control characters from %s", field), "project: %s must not contain spaces or control characters", field)
			}
			return loaderr.Errorf(field, fmt.Sprintf("remove spaces and control characters from %s", field), "project: %s %q must not contain spaces or control characters", field, val)
		}
	}
	return nil
}

func isHexString(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}
func validateTags(t *Tags) error {
	if t.File == "." || !fs.ValidPath(t.File) || strings.Contains(t.File, `\`) {
		return loaderr.Errorf("tags.file", "use a slash-separated relative path inside the project", "project: tags file %q must be a slash-separated path inside the project", t.File)
	}
	if !strings.HasSuffix(t.File, ".yaml") && !strings.HasSuffix(t.File, ".yml") {
		return loaderr.Errorf("tags.file", "point tags.file to a .yaml or .yml file", "project: tags file %q must be a .yaml or .yml file", t.File)
	}
	return nil
}

func validateL10n(l *L10n) error {
	seen := make(map[string]struct{}, len(l.AssetManifests))
	for i, p := range l.AssetManifests {
		field := fmt.Sprintf("l10n.assetManifests[%d]", i)
		if p == "." || !fs.ValidPath(p) || strings.Contains(p, `\`) {
			return loaderr.Errorf(field, "use a slash-separated relative path inside the project", "project: l10n assetManifest %q must be a slash-separated path inside the project", p)
		}
		if !strings.HasSuffix(p, ".yaml") && !strings.HasSuffix(p, ".yml") {
			return loaderr.Errorf(field, "point each l10n.assetManifests entry to a .yaml or .yml file", "project: l10n assetManifest %q must be a .yaml or .yml file", p)
		}
		if _, dup := seen[p]; dup {
			return loaderr.Errorf(field, "remove the duplicate l10n.assetManifests entry", "project: l10n assetManifest %q is listed twice", p)
		}
		seen[p] = struct{}{}
	}
	return nil
}

// validateNavigation refuses negative or non-finite sizes, a detail sample spacing below the cell size, a vertex limit out of range, slopes of 90 degrees or more and agent types without a name or with one repeated.
func validateNavigation(n *Navigation) error {
	for _, v := range []struct {
		field string
		v     float32
	}{
		{"cellSize", n.CellSize}, {"cellHeight", n.CellHeight}, {"minRegionArea", n.MinRegionArea},
		{"maxEdgeLength", n.MaxEdgeLength}, {"maxSimplificationError", n.MaxSimplificationError},
		{"detailSampleDistance", n.DetailSampleDistance}, {"detailSampleMaxError", n.DetailSampleMaxError},
	} {
		if !isFinite32(v.v) || v.v < 0 {
			return loaderr.Errorf("navigation."+v.field, fmt.Sprintf("set navigation.%s to a finite number >= 0", v.field), "project: navigation %s %v must be a finite number, 0 or more", v.field, v.v)
		}
	}
	if n.DetailSampleDistance != 0 && n.DetailSampleDistance < n.CellSize {
		return loaderr.Errorf("navigation.detailSampleDistance", "set navigation.detailSampleDistance to 0 or at least navigation.cellSize", "project: navigation detailSampleDistance %v must be at least cellSize %v", n.DetailSampleDistance, n.CellSize)
	}
	if n.MaxVertsPerPoly != 0 && (n.MaxVertsPerPoly < 3 || n.MaxVertsPerPoly > MaxNavVertsPerPoly) {
		return loaderr.Errorf("navigation.maxVertsPerPoly", fmt.Sprintf("set navigation.maxVertsPerPoly to 0 or between 3 and %d", MaxNavVertsPerPoly), "project: navigation maxVertsPerPoly %d must be 0 or from 3 to %d", n.MaxVertsPerPoly, MaxNavVertsPerPoly)
	}
	seen := make(map[string]struct{}, len(n.Agents))
	for i, a := range n.Agents {
		prefix := fmt.Sprintf("navigation.agents[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("navigation agent %d", i), a.Name); err != nil {
			return err
		}
		if _, dup := seen[a.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each navigation agent a unique name", "project: navigation agent %q is listed twice", a.Name)
		}
		seen[a.Name] = struct{}{}
		for _, v := range []struct {
			field string
			v     float32
		}{{"radius", a.Radius}, {"height", a.Height}, {"maxSlope", a.MaxSlope}, {"maxClimb", a.MaxClimb}} {
			if !isFinite32(v.v) || v.v < 0 {
				return loaderr.Errorf(prefix+"."+v.field, fmt.Sprintf("set %s to a finite number >= 0", v.field), "project: navigation agent %q %s %v must be a finite number, 0 or more", a.Name, v.field, v.v)
			}
		}
		if a.MaxSlope >= 90 {
			return loaderr.Errorf(prefix+".maxSlope", "set maxSlope below 90 degrees", "project: navigation agent %q maxSlope %v must be below 90 degrees", a.Name, a.MaxSlope)
		}
	}
	return nil
}

// validateText refuses control characters and surrounding spaces, and an empty value when required.
func validateText(pathField, label, s string, required bool) error {
	if s == "" {
		if required {
			return loaderr.Errorf(pathField, fmt.Sprintf("set %s to a non-empty string", pathField), "project: %s is required", label)
		}
		return nil
	}
	if strings.TrimSpace(s) != s || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return loaderr.Errorf(pathField, fmt.Sprintf("remove surrounding spaces and control characters from %s", pathField), "project: %s %q must have no surrounding spaces or control characters", label, s)
	}
	return nil
}

// validateID accepts a reverse-DNS identifier: two or more dot-separated segments of ASCII letters, digits, '_' and '-', each starting with a letter.
func validateID(id string) error {
	const fixID = "set id to a reverse-DNS identifier such as dev.example.game"
	segments := strings.Split(id, ".")
	if len(segments) < 2 {
		return loaderr.Errorf("id", fixID, "project: id %q must be a reverse-DNS identifier such as dev.example.game", id)
	}
	for _, seg := range segments {
		if seg == "" || !isASCIILetter(seg[0]) {
			return loaderr.Errorf("id", fixID, "project: id %q must be a reverse-DNS identifier such as dev.example.game", id)
		}
		for i := range len(seg) {
			c := seg[i]
			if !isASCIILetter(c) && (c < '0' || c > '9') && c != '_' && c != '-' {
				return loaderr.Errorf("id", fixID, "project: id %q has invalid character %q", id, c)
			}
		}
	}
	return nil
}

func isASCIILetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

func validateRuntime(r *Runtime) error {
	if r == nil || r.Memory == nil {
		return nil
	}
	for _, platform := range slices.Sorted(maps.Keys(r.Memory.LimitMB)) {
		mb := r.Memory.LimitMB[platform]
		if !slices.Contains(Platforms, platform) {
			return loaderr.Errorf("runtime.memory.limitMB."+platform, "use a supported platform name", "project: runtime memory platform %q is unknown", platform)
		}
		if mb <= 0 || mb > math.MaxInt64>>20 {
			return loaderr.Errorf("runtime.memory.limitMB."+platform, "set limitMB to an integer > 0", "project: runtime memory limitMB for %q must be > 0 and fit in an int64 byte count", platform)
		}
	}
	if r.Memory.GCPercent != nil && (*r.Memory.GCPercent < 0 || *r.Memory.GCPercent > 1000) {
		return loaderr.Errorf("runtime.memory.gcPercent", "set gcPercent from 0 to 1000", "project: runtime memory gcPercent %d is out of range", *r.Memory.GCPercent)
	}
	return nil
}

func validateWindow(w *Window) error {
	if err := validateText("window.title", "window title", w.Title, false); err != nil {
		return err
	}
	if !positive(w.Width) || !positive(w.Height) {
		return loaderr.Errorf("window", "set window.width and window.height to positive numbers", "project: window size (%v, %v) must be finite and positive", w.Width, w.Height)
	}
	for _, lim := range []struct {
		field string
		v     float32
	}{
		{"window.minWidth", w.MinWidth},
		{"window.minHeight", w.MinHeight},
		{"window.maxWidth", w.MaxWidth},
		{"window.maxHeight", w.MaxHeight},
	} {
		if !isFinite32(lim.v) || lim.v < 0 {
			return loaderr.Errorf(lim.field, "set window size limits to finite numbers >= 0", "project: window limits must be finite and non-negative")
		}
	}
	if w.MaxWidth > 0 && w.MaxWidth < w.MinWidth || w.MaxHeight > 0 && w.MaxHeight < w.MinHeight {
		return loaderr.Errorf("window", "make window maxWidth/maxHeight at least minWidth/minHeight", "project: window maximum size must be at least its minimum")
	}
	if w.Width < w.MinWidth || w.Height < w.MinHeight || w.MaxWidth > 0 && w.Width > w.MaxWidth || w.MaxHeight > 0 && w.Height > w.MaxHeight {
		return loaderr.Errorf("window", "choose window width and height within min/max limits", "project: window size (%v, %v) must lie within its limits", w.Width, w.Height)
	}
	switch w.Appearance {
	case "", "light", "dark":
	default:
		return loaderr.Errorf("window.appearance", `set window.appearance to "light", "dark", or omit it`, "project: window appearance %q must be light, dark or empty", w.Appearance)
	}
	switch w.TitleBar {
	case "", "hidden", "system":
	default:
		return loaderr.Errorf("window.titleBar", `set window.titleBar to "hidden" or "system"`, "project: window titleBar %q must be hidden, system or empty", w.TitleBar)
	}
	return nil
}

// Display modes name screen.Mode values.
var displayModes = []string{"fit", "fill", "stretch", "expand"}

func validateDisplay(d *Display) error {
	if !positive(d.Width) || !positive(d.Height) {
		return loaderr.Errorf("display", "set display.width and display.height to positive numbers", "project: display size (%v, %v) must be finite and positive", d.Width, d.Height)
	}
	if d.Mode != "" && !slices.Contains(displayModes, d.Mode) {
		return loaderr.Errorf("display.mode", "set display.mode to one of "+strings.Join(displayModes, ", "), "project: display mode %q must be one of %s", d.Mode, strings.Join(displayModes, ", "))
	}
	if d.BarColor != "" {
		if _, err := csscolor.Parse(d.BarColor); err != nil {
			return loaderr.Errorf("display.barColor", "set display.barColor to a valid CSS color such as #000000", "project: display barColor %q: %w", d.BarColor, err)
		}
	}
	return nil
}

type chordEdge struct {
	from  string
	to    string
	field string
}

func cloneInputActions(src []Action) []Action {
	if src == nil {
		return nil
	}
	out := make([]Action, len(src))
	for i, a := range src {
		out[i] = Action{Name: a.Name, Assist: clonePtr(a.Assist)}
		if a.Bindings != nil {
			out[i].Bindings = make([]Binding, len(a.Bindings))
			for j, b := range a.Bindings {
				b.Region = clonePtr(b.Region)
				b.Trigger = clonePtr(b.Trigger)
				if b.Modifiers != nil {
					b.Modifiers = append([]Modifier(nil), b.Modifiers...)
				}
				out[i].Bindings[j] = b
			}
		}
	}
	return out
}

func validateInput(in *Input) error {
	actions := make(map[string]struct{}, len(in.Actions))
	var chords []chordEdge
	validateActionList := func(list []Action, pathBase string, seen map[string]struct{}, allActions map[string]struct{}) error {
		for i, a := range list {
			prefix := fmt.Sprintf("%s[%d]", pathBase, i)
			if err := validateNameAt(prefix+".name", fmt.Sprintf("input action %d", i), a.Name); err != nil {
				return err
			}
			if _, dup := seen[a.Name]; dup {
				return loaderr.Errorf(prefix+".name", "give each input action a unique name", "project: duplicate input action %q", a.Name)
			}
			seen[a.Name] = struct{}{}
			allActions[a.Name] = struct{}{}
			for j, b := range a.Bindings {
				bPath := fmt.Sprintf("%s.bindings[%d]", prefix, j)
				if err := validateBindingAt(bPath, a.Name, j, b); err != nil {
					return err
				}
				if b.Trigger != nil && b.Trigger.Kind == "chord" {
					chords = append(chords, chordEdge{from: a.Name, to: b.Trigger.With, field: bPath + ".trigger.with"})
				}
			}
			if a.Assist != nil {
				if !isFinite64(a.Assist.MashRate) || a.Assist.MashRate < 0 {
					return loaderr.Errorf(prefix+".assist.mashRate", "set assist.mashRate to a finite number >= 0", "project: input action %q assist mashRate %v must be finite and non-negative", a.Name, a.Assist.MashRate)
				}
				if a.Assist.MashRate > 0 && !a.Assist.Mash {
					return loaderr.Errorf(prefix+".assist.mashRate", "set assist.mash to true or omit mashRate", "project: input action %q assist mashRate requires mash: true", a.Name)
				}
			}
		}
		return nil
	}

	topSeen := make(map[string]struct{}, len(in.Actions))
	if err := validateActionList(in.Actions, "input.actions", topSeen, actions); err != nil {
		return err
	}
	contexts := make(map[string]struct{}, len(in.Contexts))
	for i, c := range in.Contexts {
		prefix := fmt.Sprintf("input.contexts[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("input context %d", i), c.Name); err != nil {
			return err
		}
		if _, dup := contexts[c.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each input context a unique name", "project: duplicate input context %q", c.Name)
		}
		contexts[c.Name] = struct{}{}
		ctxSeen := make(map[string]struct{}, len(c.Actions))
		if err := validateActionList(c.Actions, prefix+".actions", ctxSeen, actions); err != nil {
			return err
		}
	}

	// Validate chord targets exist, do not self-reference, and form no cycles.
	if len(chords) > 0 {
		adj := make(map[string][]chordEdge, len(chords))
		for _, e := range chords {
			if e.to == e.from {
				return loaderr.Errorf(e.field, "name a different declared action in trigger.with", "project: input action %q chord trigger cannot reference itself", e.from)
			}
			if _, ok := actions[e.to]; !ok {
				return loaderr.Errorf(e.field, "reference a declared action name from input.actions or input.contexts", "project: input action %q chord trigger references undeclared action %q", e.from, e.to)
			}
			adj[e.from] = append(adj[e.from], e)
		}
		for _, e := range chords {
			seen := make(map[string]bool)
			stack := []string{e.to}
			for len(stack) > 0 {
				cur := stack[len(stack)-1]
				stack = stack[:len(stack)-1]
				if cur == e.from {
					return loaderr.Errorf(e.field, "remove the cycle between chord triggers", "project: input action %q chord trigger forms a cycle with %q", e.from, e.to)
				}
				if seen[cur] {
					continue
				}
				seen[cur] = true
				for _, next := range adj[cur] {
					stack = append(stack, next.to)
				}
			}
		}
	}

	axes := make(map[string]struct{}, len(in.Axes))
	for i, ax := range in.Axes {
		prefix := fmt.Sprintf("input.axes[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("input axis %d", i), ax.Name); err != nil {
			return err
		}
		if _, dup := axes[ax.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each input axis a unique name", "project: duplicate input axis %q", ax.Name)
		}
		axes[ax.Name] = struct{}{}
		if ax.Negative == "" && ax.Positive == "" {
			return loaderr.Errorf(prefix, "set negative and/or positive to a declared input action", "project: input axis %q needs a negative or a positive action", ax.Name)
		}
		for _, ref := range []struct {
			field string
			name  string
		}{{"negative", ax.Negative}, {"positive", ax.Positive}} {
			if _, ok := actions[ref.name]; ref.name != "" && !ok {
				return loaderr.Errorf(prefix+"."+ref.field, "reference a declared action name from input.actions", "project: input axis %q reads undeclared action %q", ax.Name, ref.name)
			}
		}
	}
	// A motion axis may share its name with an axis: input.Actions.Axis sums both, as input.Actions.BindMotionAxis documents.
	motion := make(map[string]struct{}, len(in.MotionAxes))
	for i, m := range in.MotionAxes {
		prefix := fmt.Sprintf("input.motionAxes[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("input motion axis %d", i), m.Name); err != nil {
			return err
		}
		if _, dup := motion[m.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each motion axis a unique name", "project: duplicate input motion axis %q", m.Name)
		}
		motion[m.Name] = struct{}{}
		if !slices.Contains(MotionAxes, m.Axis) {
			return loaderr.Errorf(prefix+".axis", "set axis to one of "+strings.Join(MotionAxes, ", "), "project: input motion axis %q axis %q must be one of %s", m.Name, m.Axis, strings.Join(MotionAxes, ", "))
		}
		if !isFinite64(m.DeadZone) || m.DeadZone < 0 || m.DeadZone >= 1 {
			return loaderr.Errorf(prefix+".deadZone", "set deadZone to a number in [0, 1)", "project: input motion axis %q deadZone %v must be in [0, 1)", m.Name, m.DeadZone)
		}
		if !isFinite64(m.Smoothing) || m.Smoothing < 0 || m.Smoothing >= 1 {
			return loaderr.Errorf(prefix+".smoothing", "set smoothing to a number in [0, 1)", "project: input motion axis %q smoothing %v must be in [0, 1)", m.Name, m.Smoothing)
		}
		if !isFinite64(m.Sensitivity) || m.Sensitivity < 0 || !isFinite64(m.MaxRange) || m.MaxRange < 0 {
			return loaderr.Errorf(prefix, "set sensitivity and maxRange to finite numbers >= 0", "project: input motion axis %q sensitivity and maxRange must be finite and non-negative", m.Name)
		}
	}
	// A gamepad axis may share its name with an axis or motion axis: input.Actions.Axis sums all of them and clamps to [-1, 1].
	gpAxes := make(map[string]struct{}, len(in.GamepadAxes))
	for i, g := range in.GamepadAxes {
		prefix := fmt.Sprintf("input.gamepadAxes[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("input gamepad axis %d", i), g.Name); err != nil {
			return err
		}
		if _, dup := gpAxes[g.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each gamepad axis a unique name", "project: duplicate input gamepad axis %q", g.Name)
		}
		gpAxes[g.Name] = struct{}{}
		if !slices.Contains(GamepadAxes, g.Axis) {
			return loaderr.Errorf(prefix+".axis", "set axis to one of "+strings.Join(GamepadAxes, ", "), "project: input gamepad axis %q axis %q must be one of %s", g.Name, g.Axis, strings.Join(GamepadAxes, ", "))
		}
		if !isFinite64(g.DeadZone) || g.DeadZone >= 1 {
			return loaderr.Errorf(prefix+".deadZone", "set deadZone to a finite number less than 1", "project: input gamepad axis %q deadZone %v must be finite and less than 1", g.Name, g.DeadZone)
		}
		if !isFinite64(g.Sensitivity) || g.Sensitivity < 0 {
			return loaderr.Errorf(prefix+".sensitivity", "set sensitivity to a finite number >= 0", "project: input gamepad axis %q sensitivity %v must be finite and non-negative", g.Name, g.Sensitivity)
		}
	}
	vectors := make(map[string]struct{}, len(in.Vectors))
	hasAxisOrAction := func(name string) bool {
		if _, ok := axes[name]; ok {
			return true
		}
		if _, ok := motion[name]; ok {
			return true
		}
		if _, ok := gpAxes[name]; ok {
			return true
		}
		_, ok := actions[name]
		return ok
	}
	for i, v := range in.Vectors {
		prefix := fmt.Sprintf("input.vectors[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("input vector %d", i), v.Name); err != nil {
			return err
		}
		if _, dup := vectors[v.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each input vector a unique name", "project: duplicate input vector %q", v.Name)
		}
		vectors[v.Name] = struct{}{}
		if v.X == "" && v.Y == "" && v.Left == "" && v.Right == "" && v.Up == "" && v.Down == "" && v.Stick == "" {
			return loaderr.Errorf(prefix, "set x/y axes, left/right/up/down actions, or stick on the vector", "project: input vector %q needs at least one axis, directional action, or stick", v.Name)
		}
		for _, ref := range []struct {
			field string
			name  string
		}{{"x", v.X}, {"y", v.Y}} {
			if ref.name != "" && !hasAxisOrAction(ref.name) {
				return loaderr.Errorf(prefix+"."+ref.field, "reference a declared axis or action", "project: input vector %q reads undeclared axis %q", v.Name, ref.name)
			}
		}
		for _, ref := range []struct {
			field string
			name  string
		}{{"left", v.Left}, {"right", v.Right}, {"up", v.Up}, {"down", v.Down}} {
			if ref.name != "" {
				if _, ok := actions[ref.name]; !ok {
					return loaderr.Errorf(prefix+"."+ref.field, "reference a declared action name from input.actions or input.contexts", "project: input vector %q reads undeclared action %q", v.Name, ref.name)
				}
			}
		}
		if v.Stick == "" {
			if v.DeadZone != 0 || math.IsNaN(v.DeadZone) || v.Axial || v.Sensitivity != 0 || math.IsNaN(v.Sensitivity) || v.InvertX || v.InvertY {
				return loaderr.Errorf(prefix, "set stick to left or right, or remove stick options (deadZone, axial, sensitivity, invertX, invertY)", "project: input vector %q stick options require stick", v.Name)
			}
		} else {
			if !slices.Contains(VectorSticks, v.Stick) {
				return loaderr.Errorf(prefix+".stick", "set stick to one of "+strings.Join(VectorSticks, ", "), "project: input vector %q stick %q must be one of %s", v.Name, v.Stick, strings.Join(VectorSticks, ", "))
			}
			if !isFinite64(v.DeadZone) || v.DeadZone >= 1 {
				return loaderr.Errorf(prefix+".deadZone", "set deadZone to a finite number less than 1", "project: input vector %q deadZone %v must be finite and less than 1", v.Name, v.DeadZone)
			}
			if !isFinite64(v.Sensitivity) || v.Sensitivity < 0 {
				return loaderr.Errorf(prefix+".sensitivity", "set sensitivity to a finite number >= 0", "project: input vector %q sensitivity %v must be finite and non-negative", v.Name, v.Sensitivity)
			}
		}
		for j, m := range v.Modifiers {
			if err := validateModifierAt(fmt.Sprintf("%s.modifiers[%d]", prefix, j), fmt.Sprintf("input vector %q", v.Name), j, m); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateBindingAt(pathField, action string, index int, b Binding) error {
	wrap := func(subField, fix string, err error) error {
		if err == nil {
			return nil
		}
		f := pathField
		if subField != "" {
			f = pathField + "." + subField
		}
		return loaderr.Errorf(f, fix, "project: input action %q binding %d: %w", action, index, err)
	}
	switch b.Kind {
	case KindTouchRegion:
		if b.Button != "" || b.Key != "" || b.Code != "" {
			return wrap("", "remove button, key, and code from touchRegion bindings", errors.New("touchRegion takes only region"))
		}
		if err := wrap("region", "set region with positive width and height", validateRegion(b.Region)); err != nil {
			return err
		}
	case KindMouseButton:
		if b.Region != nil || b.Key != "" || b.Code != "" {
			return wrap("", "remove region, key, and code from mouseButton bindings", errors.New("mouseButton takes only button"))
		}
		if err := wrap("button", "set button to one of "+strings.Join(MouseButtons, ", "), validateButton(b.Button)); err != nil {
			return err
		}
	case KindMouseRegion:
		if b.Key != "" || b.Code != "" {
			return wrap("", "remove key and code from mouseRegion bindings", errors.New("mouseRegion takes only button and region"))
		}
		if err := validateButton(b.Button); err != nil {
			return wrap("button", "set button to one of "+strings.Join(MouseButtons, ", "), err)
		}
		if err := wrap("region", "set region with positive width and height", validateRegion(b.Region)); err != nil {
			return err
		}
	case KindKey:
		if b.Button != "" || b.Code != "" || b.Region != nil {
			return wrap("", "remove button, code, and region from key bindings", errors.New("key takes only key"))
		}
		if err := wrap("key", "set key to a non-empty key name without spaces", validateKeyToken("key", b.Key)); err != nil {
			return err
		}
	case KindKeyCode:
		if b.Button != "" || b.Key != "" || b.Region != nil {
			return wrap("", "remove button, key, and region from keyCode bindings", errors.New("keyCode takes only code"))
		}
		if err := wrap("code", "set code to a non-empty key code without spaces", validateKeyToken("code", b.Code)); err != nil {
			return err
		}
	case KindGamepadButton:
		if b.Key != "" || b.Code != "" || b.Region != nil {
			return wrap("", "remove key, code, and region from gamepadButton bindings", errors.New("gamepadButton takes only button"))
		}
		if err := wrap("button", "set button to one of "+strings.Join(GamepadButtons, ", "), validateGamepadButton(b.Button)); err != nil {
			return err
		}
	default:
		return wrap("kind", "set kind to one of "+strings.Join(BindingKinds, ", "), fmt.Errorf("kind %q must be one of %s", b.Kind, strings.Join(BindingKinds, ", ")))
	}
	if b.Trigger != nil {
		if err := validateTriggerAt(pathField+".trigger", action, index, *b.Trigger); err != nil {
			return err
		}
	}
	for j, m := range b.Modifiers {
		if err := validateModifierAt(fmt.Sprintf("%s.modifiers[%d]", pathField, j), fmt.Sprintf("input action %q binding %d", action, index), j, m); err != nil {
			return err
		}
	}
	return nil
}

func validateTriggerAt(pathField, action string, index int, t Trigger) error {
	if !slices.Contains(TriggerKinds, t.Kind) {
		return loaderr.Errorf(pathField+".kind", "set trigger.kind to one of "+strings.Join(TriggerKinds, ", "), "project: input action %q binding %d: trigger kind %q must be one of %s", action, index, t.Kind, strings.Join(TriggerKinds, ", "))
	}
	if t.Time < 0 {
		return loaderr.Errorf(pathField+".time", "set trigger.time to 0 or a positive number of milliseconds", "project: input action %q binding %d: trigger time %d must not be negative", action, index, t.Time)
	}
	if t.Interval < 0 {
		return loaderr.Errorf(pathField+".interval", "set trigger.interval to 0 or a positive number of milliseconds", "project: input action %q binding %d: trigger interval %d must not be negative", action, index, t.Interval)
	}
	switch t.Kind {
	case "hold", "tap":
		if t.Interval != 0 {
			return loaderr.Errorf(pathField+".interval", "remove interval from "+t.Kind+" triggers", "project: input action %q binding %d: %s trigger does not take interval", action, index, t.Kind)
		}
		if t.With != "" {
			return loaderr.Errorf(pathField+".with", "remove with from "+t.Kind+" triggers", "project: input action %q binding %d: %s trigger does not take with", action, index, t.Kind)
		}
	case "doubleTap":
		if t.With != "" {
			return loaderr.Errorf(pathField+".with", "remove with from doubleTap triggers", "project: input action %q binding %d: doubleTap trigger does not take with", action, index)
		}
	case "chord":
		if t.With == "" {
			return loaderr.Errorf(pathField+".with", "set trigger.with to a declared action name", "project: input action %q binding %d: chord trigger requires with", action, index)
		}
		if t.Time != 0 || t.Interval != 0 {
			return loaderr.Errorf(pathField, "remove time and interval from chord triggers", "project: input action %q binding %d: chord trigger takes only with", action, index)
		}
	case "repeat":
		if t.Interval <= 0 {
			return loaderr.Errorf(pathField+".interval", "set trigger.interval to a positive number of milliseconds", "project: input action %q binding %d: repeat trigger requires a positive interval", action, index)
		}
		if t.With != "" {
			return loaderr.Errorf(pathField+".with", "remove with from repeat triggers", "project: input action %q binding %d: repeat trigger does not take with", action, index)
		}
	}
	return nil
}

func validateModifierAt(pathField, owner string, index int, m Modifier) error {
	switch m.Kind {
	case "negate", "swizzle":
		if m.Scale != 0 || m.X != 0 || m.Y != 0 || math.IsNaN(m.Scale) || math.IsNaN(m.X) || math.IsNaN(m.Y) {
			return loaderr.Errorf(pathField, "remove scale, x, and y from "+m.Kind+" modifiers", "project: %s modifier %d: %s takes no parameters", owner, index, m.Kind)
		}
		return nil
	case "scale":
		if !isFinite64(m.Scale) || m.Scale < 0 {
			return loaderr.Errorf(pathField+".scale", "set scale to a finite non-negative number", "project: %s modifier %d: scale %v must be finite and non-negative", owner, index, m.Scale)
		}
		if !isFinite64(m.X) || m.X < 0 {
			return loaderr.Errorf(pathField+".x", "set x to a finite non-negative number", "project: %s modifier %d: x %v must be finite and non-negative", owner, index, m.X)
		}
		if !isFinite64(m.Y) || m.Y < 0 {
			return loaderr.Errorf(pathField+".y", "set y to a finite non-negative number", "project: %s modifier %d: y %v must be finite and non-negative", owner, index, m.Y)
		}
		if m.Scale > 0 && (m.X > 0 || m.Y > 0) {
			return loaderr.Errorf(pathField, "set either scale or x/y, not both", "project: %s modifier %d: scale cannot be combined with x or y", owner, index)
		}
		if m.Scale == 0 && m.X == 0 && m.Y == 0 {
			return loaderr.Errorf(pathField, "set scale, x, or y to a positive number", "project: %s modifier %d: scale modifier requires a positive scale, x, or y", owner, index)
		}
		return nil
	default:
		return loaderr.Errorf(pathField+".kind", "set modifier.kind to one of "+strings.Join(ModifierKinds, ", "), "project: %s modifier %d: kind %q must be one of %s", owner, index, m.Kind, strings.Join(ModifierKinds, ", "))
	}
}

func validateButton(button string) error {
	if !slices.Contains(MouseButtons, button) {
		return fmt.Errorf("button %q must be one of %s", button, strings.Join(MouseButtons, ", "))
	}
	return nil
}

func validateGamepadButton(button string) error {
	if !slices.Contains(GamepadButtons, button) {
		return fmt.Errorf("button %q must be one of %s", button, strings.Join(GamepadButtons, ", "))
	}
	return nil
}

func validateKeyToken(field, value string) error {
	if value == "" {
		return fmt.Errorf("%s is required", field)
	}
	if strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("%s %q must have no spaces or control characters", field, value)
	}
	return nil
}

func validateRegion(r *Rect) error {
	if r == nil {
		return errors.New("region is required")
	}
	if !isFinite32(r.X) || !isFinite32(r.Y) || !positive(r.Width) || !positive(r.Height) {
		return fmt.Errorf("region (%v, %v, %v, %v) must be finite with a positive size", r.X, r.Y, r.Width, r.Height)
	}
	return nil
}

var (
	concurrencyResolves = []string{"refuse", "oldest", "farthest", "quietest", "lowestPriority"}
	concurrencyScopes   = []string{"global", "owner"}
)

func validateAudio(a *Audio) error {
	if a.Master != nil && !unit32(*a.Master) {
		return loaderr.Errorf("audio.master", "set audio.master to a number in [0, 1]", "project: audio master %v must be in [0, 1]", *a.Master)
	}
	if a.MaxVoices < 0 {
		return loaderr.Errorf("audio.maxVoices", "set audio.maxVoices to 0 or a positive integer", "project: audio maxVoices %d must not be negative", a.MaxVoices)
	}
	buses := make(map[string]struct{}, len(a.Buses))
	for i, b := range a.Buses {
		prefix := fmt.Sprintf("audio.buses[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("audio bus %d", i), b.Name); err != nil {
			return err
		}
		if _, dup := buses[b.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each audio bus a unique name", "project: duplicate audio bus %q", b.Name)
		}
		buses[b.Name] = struct{}{}
		if b.Volume != nil && !unit32(*b.Volume) {
			return loaderr.Errorf(prefix+".volume", "set volume to a number in [0, 1]", "project: audio bus %q volume %v must be in [0, 1]", b.Name, *b.Volume)
		}
		for j, e := range b.Effects {
			if err := validateEffectAt(fmt.Sprintf("%s.effects[%d]", prefix, j), b.Name, j, e); err != nil {
				return err
			}
		}
	}
	if err := validateAudioSidechains(a.Buses, buses); err != nil {
		return err
	}
	groups := make(map[string]struct{}, len(a.Concurrency))
	for i, c := range a.Concurrency {
		prefix := fmt.Sprintf("audio.concurrency[%d]", i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("audio concurrency group %d", i), c.Name); err != nil {
			return err
		}
		if _, dup := groups[c.Name]; dup {
			return loaderr.Errorf(prefix+".name", "give each audio concurrency group a unique name", "project: duplicate audio concurrency group %q", c.Name)
		}
		groups[c.Name] = struct{}{}
		if c.Max < 0 {
			return loaderr.Errorf(prefix+".max", "set max to 0 or a positive integer", "project: audio concurrency group %q max %d must not be negative", c.Name, c.Max)
		}
		if c.Resolve != "" && !slices.Contains(concurrencyResolves, c.Resolve) {
			return loaderr.Errorf(prefix+".resolve", "set resolve to one of "+strings.Join(concurrencyResolves, ", "), "project: audio concurrency group %q resolve %q must be one of %s", c.Name, c.Resolve, strings.Join(concurrencyResolves, ", "))
		}
		if c.Scope != "" && !slices.Contains(concurrencyScopes, c.Scope) {
			return loaderr.Errorf(prefix+".scope", "set scope to one of "+strings.Join(concurrencyScopes, ", "), "project: audio concurrency group %q scope %q must be one of %s", c.Name, c.Scope, strings.Join(concurrencyScopes, ", "))
		}
		if c.Retrigger < 0 {
			return loaderr.Errorf(prefix+".retrigger", "set retrigger to a non-negative duration such as 50ms", "project: audio concurrency group %q retrigger %v must not be negative", c.Name, c.Retrigger)
		}
		if c.StealFade < 0 {
			return loaderr.Errorf(prefix+".stealFade", "set stealFade to a non-negative duration such as 30ms", "project: audio concurrency group %q stealFade %v must not be negative", c.Name, c.StealFade)
		}
		if c.Duck != nil {
			if !unit32(c.Duck.Amount) {
				return loaderr.Errorf(prefix+".duck.amount", "set duck.amount to a number in [0, 1]", "project: audio concurrency group %q duck amount %v must be in [0, 1]", c.Name, c.Duck.Amount)
			}
			if c.Duck.Attack < 0 {
				return loaderr.Errorf(prefix+".duck.attack", "set duck.attack to a non-negative duration", "project: audio concurrency group %q duck attack %v must not be negative", c.Name, c.Duck.Attack)
			}
			if c.Duck.Release < 0 {
				return loaderr.Errorf(prefix+".duck.release", "set duck.release to a non-negative duration", "project: audio concurrency group %q duck release %v must not be negative", c.Name, c.Duck.Release)
			}
		}
	}
	type duckPair struct{ bus, by string }
	ducks := make(map[duckPair]struct{}, len(a.Duck))
	for i, d := range a.Duck {
		prefix := fmt.Sprintf("audio.duck[%d]", i)
		if err := validateNameAt(prefix+".bus", fmt.Sprintf("audio duck %d bus", i), d.Bus); err != nil {
			return err
		}
		if err := validateNameAt(prefix+".by", fmt.Sprintf("audio duck %d by", i), d.By); err != nil {
			return err
		}
		if d.Bus == d.By {
			return loaderr.Errorf(prefix+".by", "set bus and by to different names", "project: audio duck %d bus %q cannot duck itself", i, d.Bus)
		}
		pair := duckPair{d.Bus, d.By}
		if _, dup := ducks[pair]; dup {
			return loaderr.Errorf(prefix, "remove the duplicate audio.duck rule for the same bus and by pair", "project: duplicate audio duck rule for bus %q by %q", d.Bus, d.By)
		}
		ducks[pair] = struct{}{}
		if !unit32(d.Amount) {
			return loaderr.Errorf(prefix+".amount", "set amount to a number in [0, 1]", "project: audio duck %d amount %v must be in [0, 1]", i, d.Amount)
		}
		if d.Attack < 0 {
			return loaderr.Errorf(prefix+".attack", "set attack to a non-negative duration", "project: audio duck %d attack %v must not be negative", i, d.Attack)
		}
		if d.Release < 0 {
			return loaderr.Errorf(prefix+".release", "set release to a non-negative duration", "project: audio duck %d release %v must not be negative", i, d.Release)
		}
	}
	return nil
}

type audioSidechainEdge struct {
	busName   string
	effectIdx int
	fieldPath string
	target    string
}

func validateAudioSidechains(busList []Bus, buses map[string]struct{}) error {
	edges := make(map[string][]audioSidechainEdge)
	for i, b := range busList {
		for j, e := range b.Effects {
			c := e.Compressor
			if c == nil || c.Sidechain == "" {
				continue
			}
			fieldPath := fmt.Sprintf("audio.buses[%d].effects[%d].compressor.sidechain", i, j)
			if c.Sidechain == b.Name {
				return loaderr.Errorf(fieldPath, "set compressor.sidechain to another bus name so it does not form a cycle", "project: audio bus %q effect %d: compressor sidechain cannot reference its own bus %q", b.Name, j, c.Sidechain)
			}
			if _, ok := buses[c.Sidechain]; !ok {
				return loaderr.Errorf(fieldPath, "set compressor.sidechain to the name of an existing bus in audio.buses, or omit it", "project: audio bus %q effect %d: compressor sidechain bus %q does not exist", b.Name, j, c.Sidechain)
			}
			edges[b.Name] = append(edges[b.Name], audioSidechainEdge{
				busName:   b.Name,
				effectIdx: j,
				fieldPath: fieldPath,
				target:    c.Sidechain,
			})
		}
	}
	if len(edges) == 0 {
		return nil
	}
	state := make(map[string]uint8, len(buses)) // 0=unvisited, 1=visiting, 2=done
	var dfs func(name string) error
	dfs = func(name string) error {
		state[name] = 1
		for _, edge := range edges[name] {
			switch state[edge.target] {
			case 1:
				return loaderr.Errorf(edge.fieldPath, "remove or redirect compressor.sidechain to break the sidechain cycle", "project: audio bus %q effect %d: compressor sidechain %q forms a cycle", edge.busName, edge.effectIdx, edge.target)
			case 0:
				if err := dfs(edge.target); err != nil {
					return err
				}
			}
		}
		state[name] = 2
		return nil
	}
	for _, b := range busList {
		if state[b.Name] == 0 {
			if err := dfs(b.Name); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateEffectAt(pathField, bus string, index int, e Effect) error {
	wrap := func(subField, fix string, err error) error {
		if err == nil {
			return nil
		}
		f := pathField
		if subField != "" {
			f = pathField + "." + subField
		}
		return loaderr.Errorf(f, fix, "project: audio bus %q effect %d: %w", bus, index, err)
	}
	set := 0
	for _, isSet := range []bool{e.LowPass != nil, e.HighPass != nil, e.Delay != nil, e.Reverb != nil, e.Convolution != nil, e.Gain != nil, e.Bitcrush != nil,
		e.BandPass != nil, e.Notch != nil, e.PeakingEQ != nil, e.LowShelf != nil, e.HighShelf != nil, e.EQ != nil,
		e.Compressor != nil, e.Limiter != nil, e.Distortion != nil, e.Chorus != nil, e.Phaser != nil, e.PitchShift != nil,
		e.Panner != nil, e.StereoWidth != nil, e.Custom != nil} {
		if isSet {
			set++
		}
	}
	if set != 1 {
		return wrap("", "set exactly one effect per entry: lowPass, highPass, delay, reverb, convolution, gain, bitcrush, bandPass, notch, peakingEq, lowShelf, highShelf, eq, compressor, limiter, distortion, chorus, phaser, pitchShift, panner, stereoWidth or custom", errors.New("must set exactly one of the bus effects"))
	}
	switch {
	case e.LowPass != nil:
		return wrap("lowPass", "set cutoffHz > 0 and q >= 0", validateFilter(e.LowPass))
	case e.HighPass != nil:
		return wrap("highPass", "set cutoffHz > 0 and q >= 0", validateFilter(e.HighPass))
	case e.Delay != nil:
		d := e.Delay
		if d.Time <= 0 {
			return wrap("delay.time", "set delay.time to a positive duration such as 250ms", fmt.Errorf("delay time %v must be positive", d.Time))
		}
		if !isFinite64(d.Feedback) || d.Feedback < 0 || d.Feedback > 0.99 {
			return wrap("delay.feedback", "set delay.feedback to a number in [0, 0.99]", fmt.Errorf("delay feedback %v must be in [0, 0.99]", d.Feedback))
		}
		if !unit64(d.Wet) {
			return wrap("delay.wet", "set delay.wet to a number in [0, 1]", fmt.Errorf("delay wet %v must be in [0, 1]", d.Wet))
		}
	case e.Reverb != nil:
		r := e.Reverb
		if !unit64(r.RoomSize) || !unit64(r.Damping) || !unit64(r.Wet) {
			return wrap("reverb", "set reverb roomSize, damping, and wet to numbers in [0, 1]", errors.New("reverb roomSize, damping and wet must be in [0, 1]"))
		}
	case e.Convolution != nil:
		c := e.Convolution
		if c.IR == "" || !fs.ValidPath(c.IR) || c.IR == "." {
			return wrap("convolution.ir", "set convolution.ir to the impulse response WAV's slash-separated path from the project root, such as rooms/hall.ir.wav", fmt.Errorf("convolution ir %q is not a valid project path", c.IR))
		}
		if !unit64(c.Wet) {
			return wrap("convolution.wet", "set convolution.wet to a number in [0, 1]", fmt.Errorf("convolution wet %v must be in [0, 1]", c.Wet))
		}
	case e.Gain != nil:
		if !isFinite64(e.Gain.Factor) || e.Gain.Factor < 0 {
			return wrap("gain.factor", "set gain.factor to a finite number >= 0", fmt.Errorf("gain factor %v must be finite and non-negative", e.Gain.Factor))
		}
	case e.Bitcrush != nil:
		b := e.Bitcrush
		if b.Bits < 1 || b.Bits > 15 {
			return wrap("bitcrush.bits", "set bitcrush.bits between 1 and 15", fmt.Errorf("bitcrush bits %d must be in [1, 15]", b.Bits))
		}
		if b.Downsample < 0 {
			return wrap("bitcrush.downsample", "set bitcrush.downsample to 0 or more", fmt.Errorf("bitcrush downsample %d must not be negative", b.Downsample))
		}
	case e.BandPass != nil:
		return wrap("bandPass", "set bandPass.hz > 0 and q >= 0", validateBandFilter(e.BandPass))
	case e.Notch != nil:
		return wrap("notch", "set notch.hz > 0 and q >= 0", validateBandFilter(e.Notch))
	case e.PeakingEQ != nil:
		return wrap("peakingEq", "set peakingEq.hz > 0, a finite gainDb and q >= 0", validateGainFilter(e.PeakingEQ))
	case e.LowShelf != nil:
		return wrap("lowShelf", "set lowShelf.hz > 0, a finite gainDb and q >= 0", validateGainFilter(e.LowShelf))
	case e.HighShelf != nil:
		return wrap("highShelf", "set highShelf.hz > 0, a finite gainDb and q >= 0", validateGainFilter(e.HighShelf))
	case e.EQ != nil:
		if len(e.EQ.Bands) == 0 {
			return wrap("eq.bands", "list at least one peaking band", errors.New("eq needs at least one band"))
		}
		for i := range e.EQ.Bands {
			b := e.EQ.Bands[i]
			if !isFinite64(b.Hz) || b.Hz <= 0 || !isFinite64(b.GainDB) || !isFinite64(b.Q) || b.Q < 0 {
				return wrap(fmt.Sprintf("eq.bands[%d]", i), "set each eq band's hz > 0, a finite gainDb and q >= 0", fmt.Errorf("eq band %d needs hz > 0, a finite gainDb and q >= 0", i))
			}
			if _, ok := eqBandKindByName[b.Kind]; !ok {
				return wrap(fmt.Sprintf("eq.bands[%d].kind", i), "set eq.bands[].kind to peaking, lowShelf or highShelf, or omit it", fmt.Errorf("unknown eq band kind %q", b.Kind))
			}
		}
	case e.Compressor != nil:
		c := e.Compressor
		if !isFinite64(c.ThresholdDB) {
			return wrap("compressor.thresholdDb", "set compressor.thresholdDb to a finite level in dBFS", errors.New("compressor thresholdDb must be finite"))
		}
		if !isFinite64(c.Ratio) || c.Ratio <= 1 {
			return wrap("compressor.ratio", "set compressor.ratio above 1", fmt.Errorf("compressor ratio %v must be above 1", c.Ratio))
		}
		if !isFinite64(c.AttackMs) || c.AttackMs < 0 || !isFinite64(c.ReleaseMs) || c.ReleaseMs < 0 {
			return wrap("compressor.attackMs", "set attackMs and releaseMs to finite non-negative milliseconds", errors.New("compressor attack and release must be finite and non-negative"))
		}
	case e.Limiter != nil:
		if !isFinite64(e.Limiter.CeilingDB) {
			return wrap("limiter.ceilingDb", "set limiter.ceilingDb to a finite level in dBFS", errors.New("limiter ceilingDb must be finite"))
		}
		if !isFinite64(e.Limiter.ReleaseMs) || e.Limiter.ReleaseMs < 0 {
			return wrap("limiter.releaseMs", "set limiter.releaseMs to a finite non-negative number of milliseconds", fmt.Errorf("limiter releaseMs %v must be finite and non-negative", e.Limiter.ReleaseMs))
		}
	case e.Distortion != nil:
		d := e.Distortion
		if _, ok := distortionShapeByName[d.Shape]; !ok {
			return wrap("distortion.shape", "set distortion.shape to clip, tanh or fold", fmt.Errorf("unknown distortion shape %q", d.Shape))
		}
		if !isFinite64(d.DriveDB) || !unit64(d.Mix) {
			return wrap("distortion", "set distortion.driveDb finite and mix in [0, 1]", errors.New("distortion driveDb must be finite and mix in [0, 1]"))
		}
	case e.Chorus != nil:
		c := e.Chorus
		if !isFinite64(c.RateHz) || c.RateHz <= 0 || !isFinite64(c.DepthMs) || c.DepthMs < 0 || !unit64(c.Mix) {
			return wrap("chorus", "set chorus.rateHz above 0, depthMs 0 or more and mix in [0, 1]", errors.New("chorus rateHz must be positive, depthMs non-negative and mix in [0, 1]"))
		}
	case e.Phaser != nil:
		p := e.Phaser
		if !isFinite64(p.RateHz) || p.RateHz <= 0 || !unit64(p.Mix) || !isFinite64(p.Feedback) || p.Feedback < 0 || p.Feedback > 0.9 {
			return wrap("phaser", "set phaser.rateHz above 0, mix in [0, 1] and feedback in [0, 0.9]", errors.New("phaser rateHz must be positive, mix in [0, 1] and feedback in [0, 0.9]"))
		}
	case e.PitchShift != nil:
		if !isFinite64(e.PitchShift.Semitones) || e.PitchShift.Semitones < -48 || e.PitchShift.Semitones > 48 {
			return wrap("pitchShift.semitones", "set pitchShift.semitones from -48 to 48", fmt.Errorf("pitchShift semitones %v must be in [-48, 48]", e.PitchShift.Semitones))
		}
	case e.Panner != nil:
		if !isFinite64(e.Panner.Pan) || e.Panner.Pan < -1 || e.Panner.Pan > 1 {
			return wrap("panner.pan", "set panner.pan from -1 to 1", fmt.Errorf("panner pan %v must be in [-1, 1]", e.Panner.Pan))
		}
	case e.StereoWidth != nil:
		if !isFinite64(e.StereoWidth.Width) || e.StereoWidth.Width < 0 || e.StereoWidth.Width > 4 {
			return wrap("stereoWidth.width", "set stereoWidth.width from 0 to 4", fmt.Errorf("stereoWidth width %v must be in [0, 4]", e.StereoWidth.Width))
		}
	case e.Custom != nil:
		c := e.Custom
		if c.Type == "" {
			return wrap("custom.type", "set custom.type to a namespaced effect registered with sound.RegisterEffect, such as dynakit.compressor", errors.New("custom effect type is required"))
		}
		if _, ok := sound.LookupEffect(c.Type); !ok {
			if prefix, local, hasDot := strings.Cut(c.Type, "."); hasDot && prefix != "" && local != "" && ValidatePackName(prefix) == nil {
				return wrap("custom.type", fmt.Sprintf("install and register plugin %q providing bus effect %q", prefix, c.Type), fmt.Errorf("custom effect %q is not registered (requires plugin %q)", c.Type, prefix))
			}
			if !strings.Contains(c.Type, ".") {
				return wrap("custom.type", "set custom.type to a namespaced <plugin>.<name> effect registered with sound.RegisterEffect", fmt.Errorf("custom effect %q must be namespaced as <plugin>.<name>", c.Type))
			}
			return wrap("custom.type", "register the custom bus effect with sound.RegisterEffect before loading game.yaml", fmt.Errorf("custom effect %q is not registered", c.Type))
		}
		if _, err := sound.BuildEffect(c.Type, c.Params); err != nil {
			subField := "custom.params"
			fix := fmt.Sprintf("check the parameters for custom effect %q", c.Type)
			if le, ok := loaderr.As(err); ok {
				if le.Field != "" {
					if strings.HasPrefix(le.Field, "[") {
						subField += le.Field
					} else {
						subField += "." + le.Field
					}
				}
				if le.Fix != "" {
					fix = le.Fix
				}
			}
			return wrap(subField, fix, fmt.Errorf("custom effect %q: %w", c.Type, err))
		}
	}
	return nil
}

func validateBandFilter(f *BandFilter) error {
	if !isFinite64(f.Hz) || f.Hz <= 0 {
		return fmt.Errorf("filter hz %v must be finite and positive", f.Hz)
	}
	if !isFinite64(f.Q) || f.Q < 0 {
		return fmt.Errorf("filter q %v must be finite and non-negative", f.Q)
	}
	return nil
}

func validateGainFilter(f *GainFilter) error {
	if !isFinite64(f.Hz) || f.Hz <= 0 {
		return fmt.Errorf("filter hz %v must be finite and positive", f.Hz)
	}
	if !isFinite64(f.GainDB) {
		return fmt.Errorf("filter gainDb %v must be finite", f.GainDB)
	}
	if !isFinite64(f.Q) || f.Q < 0 {
		return fmt.Errorf("filter q %v must be finite and non-negative", f.Q)
	}
	return nil
}

func validateFilter(f *Filter) error {
	if !isFinite64(f.CutoffHz) || f.CutoffHz <= 0 {
		return fmt.Errorf("filter cutoffHz %v must be finite and positive", f.CutoffHz)
	}
	if !isFinite64(f.Q) || f.Q < 0 {
		return fmt.Errorf("filter q %v must be finite and non-negative", f.Q)
	}
	return nil
}

func validateAutoload(a *Autoload) error {
	scenes, err := validateEntries("autoload.scenes", "scene", a.Scenes)
	if err != nil {
		return err
	}
	if _, err := validateEntries("autoload.resources", "resource", a.Resources); err != nil {
		return err
	}
	for i, s := range a.Scenes {
		if !strings.HasSuffix(s.Path, ".yaml") && !strings.HasSuffix(s.Path, ".yml") {
			return loaderr.Errorf(fmt.Sprintf("autoload.scenes[%d].path", i), "point each autoload scene to a .yaml or .yml file", "project: autoload scene %q path %q must be a .yaml or .yml file", s.Name, s.Path)
		}
	}
	if _, ok := scenes[a.MainScene]; a.MainScene != "" && !ok {
		return loaderr.Errorf("autoload.mainScene", "set autoload.mainScene to a scene name listed in autoload.scenes", "project: autoload mainScene %q is not an autoloaded scene", a.MainScene)
	}
	return nil
}

func validateEntries(listPath, kind string, entries []Entry) (map[string]struct{}, error) {
	names := make(map[string]struct{}, len(entries))
	for i, e := range entries {
		prefix := fmt.Sprintf("%s[%d]", listPath, i)
		if err := validateNameAt(prefix+".name", fmt.Sprintf("autoload %s %d", kind, i), e.Name); err != nil {
			return nil, err
		}
		if _, dup := names[e.Name]; dup {
			return nil, loaderr.Errorf(prefix+".name", fmt.Sprintf("give each autoload %s a unique name", kind), "project: duplicate autoload %s %q", kind, e.Name)
		}
		names[e.Name] = struct{}{}
		if e.Path == "." || !fs.ValidPath(e.Path) || strings.Contains(e.Path, `\`) {
			return nil, loaderr.Errorf(prefix+".path", "use a slash-separated relative path inside the project", "project: autoload %s %q path %q must be a slash-separated path inside the project", kind, e.Name, e.Path)
		}
	}
	return names, nil
}

// Validate checks e's output path, release budgets, allowResources paths, and export presets.
func (e *Export) Validate() error {
	if e == nil {
		return nil
	}
	return validateExport(e)
}

func validateExport(e *Export) error {
	if e.Output != "" && (e.Output == "." || !fs.ValidPath(e.Output) || strings.ContainsAny(e.Output, `\:`)) {
		return loaderr.Errorf("export.output", "set export.output to a slash-separated directory inside the project", "project: export output %q must be a slash-separated directory inside the project", e.Output)
	}
	if e.Budgets != nil {
		if e.Budgets.QualityProfile != "" {
			if err := validateNameAt("export.budgets.qualityProfile", "export budgets qualityProfile", e.Budgets.QualityProfile); err != nil {
				return err
			}
		}
		if math.IsNaN(e.Budgets.DownloadSizeMB) || math.IsInf(e.Budgets.DownloadSizeMB, 0) || e.Budgets.DownloadSizeMB < 0 {
			return loaderr.Errorf("export.budgets.downloadSizeMB", "set downloadSizeMB to a finite number >= 0", "project: export budgets downloadSizeMB %v must be finite and >= 0", e.Budgets.DownloadSizeMB)
		}
		if math.IsNaN(e.Budgets.FrameTimeP95Ms) || math.IsInf(e.Budgets.FrameTimeP95Ms, 0) || e.Budgets.FrameTimeP95Ms < 0 {
			return loaderr.Errorf("export.budgets.frameTimeP95Ms", "set frameTimeP95Ms to a finite number >= 0", "project: export budgets frameTimeP95Ms %v must be finite and >= 0", e.Budgets.FrameTimeP95Ms)
		}
	}
	for i, p := range e.AllowResources {
		field := fmt.Sprintf("export.allowResources[%d]", i)
		if p == "" || path.IsAbs(p) || path.Clean(p) != p || strings.HasPrefix(p, "../") || p == ".." || !strings.HasPrefix(p, "resources/") {
			return loaderr.Errorf(field, "set an allowResources path under resources/ using slash separators", "project: export allowResources path %q must be a clean resources-relative path", p)
		}
	}
	switch e.Credits {
	case "", ExportCreditsResources, ExportCreditsBeside:
	default:
		return loaderr.Errorf("export.credits", "set export.credits to \"resources\" or \"beside\"", "project: export credits %q must be %q or %q", e.Credits, ExportCreditsResources, ExportCreditsBeside)
	}
	platformCount := make(map[string]int, len(e.Presets))
	for _, p := range e.Presets {
		platformCount[p.Platform]++
	}
	names := make(map[string]int, len(e.Presets))
	effectiveNames := make(map[string]int, len(e.Presets))
	for i, p := range e.Presets {
		prefix := fmt.Sprintf("export.presets[%d]", i)
		if !slices.Contains(Platforms, p.Platform) {
			return loaderr.Errorf(prefix+".platform", "set platform to one of "+strings.Join(Platforms, ", "), "project: export platform %q must be one of %s", p.Platform, strings.Join(Platforms, ", "))
		}
		if platformCount[p.Platform] > 1 && p.Name == "" {
			return loaderr.Errorf(prefix+".name", "give each preset sharing platform "+p.Platform+" a unique name", "project: duplicate export preset for platform %q without a name", p.Platform)
		}
		seen := make(map[string]struct{}, len(p.Targets))
		for j, t := range p.Targets {
			tPath := fmt.Sprintf("%s.targets[%d]", prefix, j)
			if !slices.Contains(nsgoTargets, t) || platformOf(t) != p.Platform {
				return loaderr.Errorf(tPath, "choose targets from "+strings.Join(TargetsOf(p.Platform), ", "), "project: export platform %q target %q must be one of %s", p.Platform, t, strings.Join(TargetsOf(p.Platform), ", "))
			}
			if _, dup := seen[t]; dup {
				return loaderr.Errorf(tPath, "remove duplicate target entries", "project: export platform %q lists target %q twice", p.Platform, t)
			}
			seen[t] = struct{}{}
		}
		if p.Delivery != nil {
			if err := validateAssetDelivery(prefix+".delivery", p.Delivery); err != nil {
				return err
			}
		}
		if p.Name != "" {
			if p.Name == "." || p.Name == ".." || strings.IndexFunc(p.Name, isBadPresetNameRune) >= 0 {
				return loaderr.Errorf(prefix+".name", "use a preset name without spaces, path separators, or control characters, such as steam-demo", "project: export preset name %q has spaces, path separators, or control characters", p.Name)
			}
			if prior, dup := names[p.Name]; dup {
				return loaderr.Errorf(prefix+".name", "give each export preset a different name", "project: export preset name %q is also used by export.presets[%d]", p.Name, prior)
			}
			names[p.Name] = i
		}
		eff := p.EffectiveName()
		if prior, dup := effectiveNames[eff]; dup {
			return loaderr.Errorf(prefix+".name", "give each export preset a unique name that does not collide with another preset's platform", "project: export preset %q collides with export.presets[%d]", eff, prior)
		}
		effectiveNames[eff] = i
		if err := validatePresetWords(prefix+".features", "feature", p.Features, isBadFeatureRune); err != nil {
			return err
		}
		if err := validatePresetWords(prefix+".tags", "build tag", p.Tags, isBadBuildTagRune); err != nil {
			return err
		}
		for _, list := range []struct {
			name     string
			patterns []string
		}{{"include", p.Include}, {"exclude", p.Exclude}} {
			for j, pat := range list.patterns {
				field := fmt.Sprintf("%s.%s[%d]", prefix, list.name, j)
				if !ValidateAssetPattern(pat) {
					return loaderr.Errorf(field, "write a slash-separated glob pattern relative to the project root, such as levels/act2/**", "project: export preset %s pattern %q must be a valid slash-separated pattern inside the project", list.name, pat)
				}
			}
		}
	}
	return nil
}

// validatePresetWords refuses an empty or repeated entry in an export preset's features or tags, and one with a rune bad reports.
func validatePresetWords(field, what string, words []string, bad func(rune) bool) error {
	seen := make(map[string]struct{}, len(words))
	for i, w := range words {
		f := fmt.Sprintf("%s[%d]", field, i)
		if w == "" || strings.IndexFunc(w, bad) >= 0 {
			return loaderr.Errorf(f, "write each "+what+" as one word, such as demo", "project: export preset %s %q is empty or has characters it may not hold", what, w)
		}
		if _, dup := seen[w]; dup {
			return loaderr.Errorf(f, "list each "+what+" once", "project: export preset lists %s %q twice", what, w)
		}
		seen[w] = struct{}{}
	}
	return nil
}

// Validate checks d's asset group placement, subpackage names and package caps.
func (d *AssetDelivery) Validate() error {
	if d == nil {
		return nil
	}
	return validateAssetDelivery("delivery", d)
}

// Clone returns a deep copy of d, or nil when d is nil.
func (d *AssetDelivery) Clone() *AssetDelivery {
	return cloneAssetDelivery(d)
}

func validateAssetDelivery(field string, d *AssetDelivery) error {
	claimed := map[string]string{}
	claim := func(group, where string) error {
		if strings.TrimSpace(group) == "" {
			return loaderr.Errorf(field, "use non-empty asset group names", "project: empty asset group in %s", where)
		}
		if prior, ok := claimed[group]; ok {
			return loaderr.Errorf(field, "place each asset group in exactly one delivery location", "project: asset group %q appears in both %s and %s", group, prior, where)
		}
		claimed[group] = where
		return nil
	}
	for _, g := range d.Main {
		if err := claim(g, "main"); err != nil {
			return err
		}
	}
	// Sorted so that the error a file reports is the same on every load.
	for _, name := range slices.Sorted(maps.Keys(d.Subpackages)) {
		if err := validateNameAt(field+".subpackages", "subpackage", name); err != nil {
			return err
		}
		if name == "main" {
			return loaderr.Errorf(field+".subpackages", "use a subpackage name other than main", "project: subpackage name %q is reserved", name)
		}
		if name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
			return loaderr.Errorf(field+".subpackages", "use a single directory name for each subpackage", "project: subpackage name %q must be a single path segment", name)
		}
		for _, g := range d.Subpackages[name] {
			if err := claim(g, "subpackage "+name); err != nil {
				return err
			}
		}
	}
	for _, g := range d.Remote {
		if err := claim(g, "remote"); err != nil {
			return err
		}
	}
	if d.Caps != nil && (d.Caps.Main < 0 || d.Caps.Total < 0) {
		return loaderr.Errorf(field+".caps", "set caps to non-negative bytes", "project: asset delivery caps must be non-negative")
	}
	return nil
}

func cloneAssetDelivery(d *AssetDelivery) *AssetDelivery {
	if d == nil {
		return nil
	}
	out := &AssetDelivery{Main: slices.Clone(d.Main), Remote: slices.Clone(d.Remote)}
	if d.Caps != nil {
		c := *d.Caps
		out.Caps = &c
	}
	if d.Subpackages != nil {
		out.Subpackages = make(map[string][]string, len(d.Subpackages))
		for k, v := range d.Subpackages {
			out.Subpackages[k] = slices.Clone(v)
		}
	}
	return out
}

func validatePlugins(plugins []Plugin) error {
	seen := make(map[string]struct{}, len(plugins))
	for i, p := range plugins {
		prefix := fmt.Sprintf("plugins[%d]", i)
		if err := manifest.ValidateName(p.Name); err != nil {
			return loaderr.Errorf(prefix+".name", "use 1 to 64 lower-case ASCII letters, digits and '-', starting with a letter or digit", "project: plugin %d: %v", i, err)
		}
		if _, dup := seen[p.Name]; dup {
			return loaderr.Errorf(prefix+".name", "remove duplicate plugin entries", "project: plugin %q is listed twice", p.Name)
		}
		seen[p.Name] = struct{}{}
		if p.Module != "" {
			if err := manifest.ValidateModulePath(p.Module); err != nil {
				return loaderr.Errorf(prefix+".module", "set module to a valid Go module path, such as \"example.com/healthkit\", or omit module for a script plugin", "project: plugin %q: %v", p.Name, err)
			}
		}
		if err := validatePluginSettings(prefix+".settings", p.Name, p.Settings); err != nil {
			return err
		}
	}
	return nil
}

// checkExplicitEmptyPluginModules refuses a plugins[i] entry that explicitly writes an empty or null module key, matching the JSON Schema rule that module is optional but has minLength: 1 when present.
func checkExplicitEmptyPluginModules(data []byte, plugins []Plugin) error {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil
	}
	doc := &root
	if doc.Kind == yaml.DocumentNode && len(doc.Content) == 1 {
		doc = doc.Content[0]
	}
	if doc.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value != "plugins" {
			continue
		}
		seq := doc.Content[i+1]
		if seq.Kind != yaml.SequenceNode {
			return nil
		}
		for idx, item := range seq.Content {
			if item.Kind != yaml.MappingNode || idx >= len(plugins) {
				continue
			}
			for j := 0; j+1 < len(item.Content); j += 2 {
				if item.Content[j].Value != "module" {
					continue
				}
				val := item.Content[j+1]
				if val.Tag == "!!null" || (val.Kind == yaml.ScalarNode && val.Value == "") {
					prefix := fmt.Sprintf("plugins[%d]", idx)
					return loaderr.Errorf(prefix+".module", "set module to a valid Go module path, such as \"example.com/healthkit\", or omit module for a script plugin", "project: plugin %q: module must not be empty", plugins[idx].Name)
				}
			}
		}
	}
	return nil
}

// validatePluginSettings checks that settings, the value at field, holds only what YAML decodes and Encode writes back unchanged: non-empty keys and values that are nil, bool, int, float64, string, or lists and string-keyed mappings of them. What each key means is the plugin's to check.
func validatePluginSettings(field, plugin string, settings map[string]any) error {
	for _, k := range slices.Sorted(maps.Keys(settings)) {
		if k == "" {
			return loaderr.Errorf(field, "give every setting a name", "project: plugin %q: a setting has an empty key", plugin)
		}
		if err := validatePluginSettingValue(loaderr.Join(field, k), plugin, settings[k]); err != nil {
			return err
		}
	}
	return nil
}

func validatePluginSettingValue(field, plugin string, v any) error {
	switch val := v.(type) {
	case nil, bool, int, int64, uint64, float64, string:
		return nil
	case []any:
		for i, elem := range val {
			if err := validatePluginSettingValue(loaderr.Join(field, i), plugin, elem); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		return validatePluginSettings(field, plugin, val)
	default:
		return loaderr.Errorf(field, "use a boolean, number, string, list or mapping with string keys", "project: plugin %q: unsupported setting value of type %T", plugin, v)
	}
}

// validateLibraries checks the libraries list: each entry an https URL (http only to a loopback host) without credentials or fragment, or a clean, relative, slash-separated path, and none listed twice.
func validateLibraries(libraries []string) error {
	seen := make(map[string]struct{}, len(libraries))
	for i, lib := range libraries {
		field := fmt.Sprintf("libraries[%d]", i)
		if err := validateLibraryLocation(lib); err != nil {
			return loaderr.Errorf(field, "set each library to an https URL of an index file, or a relative slash-separated path of an index file or of a directory holding index.yaml", "project: library %q: %w", lib, err)
		}
		if _, dup := seen[lib]; dup {
			return loaderr.Errorf(field, "remove the duplicate library", "project: library %q is listed twice", lib)
		}
		seen[lib] = struct{}{}
	}
	return nil
}

// validateLibraryLocation accepts what library.Open reads that a project shared between machines can name: an https URL, or http to a loopback host, without credentials or fragment, or a clean relative slash-separated path.
func validateLibraryLocation(lib string) error {
	if lib == "" {
		return errors.New("must not be empty")
	}
	if strings.IndexFunc(lib, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return errors.New("must not contain spaces or control characters")
	}
	if strings.HasPrefix(lib, "https://") || strings.HasPrefix(lib, "http://") {
		u, err := url.Parse(lib)
		if err != nil {
			return err
		}
		host := u.Hostname()
		ip := net.ParseIP(host)
		loopback := host == "localhost" || (ip != nil && ip.IsLoopback())
		if host == "" || (u.Scheme == "http" && !loopback) {
			return errors.New("must be an https URL with a host, or http to a loopback host")
		}
		if u.User != nil || u.Fragment != "" {
			return errors.New("must not hold credentials or a fragment")
		}
		return nil
	}
	if strings.Contains(lib, `\`) {
		return errors.New("must use forward slashes")
	}
	// A path that is absolute or names a drive, or a URL of another scheme, would only work on the machine it was written on.
	if path.IsAbs(lib) || strings.Contains(lib, ":") {
		return errors.New("must be an https URL or a path relative to the project's directory")
	}
	if path.Clean(lib) != lib {
		return fmt.Errorf("must be written in its clean form, %s", path.Clean(lib))
	}
	return nil
}

func validatePacks(f *File) error {
	names := make(map[string]struct{}, len(f.Packs))
	// owner maps each file, autoload entry and plugin a pack claims to that pack, so no two packs claim one. A file's path is folded to lower case, as a case-insensitive file system such as macOS's or Windows's sees it.
	owner := map[string]string{}
	claim := func(field, pack, key, what string) error {
		if other, ok := owner[key]; ok {
			return loaderr.Errorf(field, "ensure each file, autoload entry, and plugin is claimed by at most one pack", "project: packs %q and %q both claim %s", other, pack, what)
		}
		owner[key] = pack
		return nil
	}
	for i := range f.Packs {
		p := &f.Packs[i]
		prefix := fmt.Sprintf("packs[%d]", i)
		if err := ValidatePackName(p.Name); err != nil {
			return loaderr.Errorf(prefix+".name", "use 1 to 64 lower-case ASCII letters, digits, or '-' starting with a letter or digit", "project: pack %d: %w", i, err)
		}
		if _, dup := names[p.Name]; dup {
			return loaderr.Errorf(prefix+".name", "remove the duplicate pack entry", "project: pack %q is listed twice", p.Name)
		}
		names[p.Name] = struct{}{}
		where := fmt.Sprintf("project: pack %q", p.Name)
		if !slices.Contains(PackKinds, p.Kind) {
			return loaderr.Errorf(prefix+".kind", "set kind to one of "+strings.Join(PackKinds, ", "), "%s: kind %q must be one of %s", where, p.Kind, strings.Join(PackKinds, ", "))
		}
		if err := ValidatePackVersion(p.PackVersion); err != nil {
			return loaderr.Errorf(prefix+".packVersion", "set packVersion to a semantic version such as 1.2.0", "%s: %w", where, err)
		}
		if !IsSHA256(p.SHA256) {
			return loaderr.Errorf(prefix+".sha256", "set sha256 to 64 lower-case hexadecimal digits", "%s: sha256 %q must be 64 lower-case hexadecimal digits", where, p.SHA256)
		}
		if !isProjectPath(p.Dir) {
			return loaderr.Errorf(prefix+".dir", "set dir to a slash-separated relative path inside the project", "%s: dir %q must be a slash-separated directory inside the project", where, p.Dir)
		}
		for j, file := range p.Files {
			fPath := fmt.Sprintf("%s.files[%d]", prefix, j)
			if !isProjectPath(file) {
				return loaderr.Errorf(fPath, "use a slash-separated relative path inside the pack dir", "%s: file %q must be a slash-separated path inside its dir", where, file)
			}
			if j > 0 && p.Files[j-1] >= file {
				return loaderr.Errorf(fPath, "sort files in ascending order without duplicates", "%s: files must be sorted and unique, but %q follows %q", where, file, p.Files[j-1])
			}
			what := "file " + path.Join(p.Dir, file)
			if err := claim(fPath, p.Name, strings.ToLower(what), what); err != nil {
				return err
			}
		}
		for _, ref := range []struct {
			field string
			kind  string
			names []string
			has   func(string) bool
		}{
			{"scenes", "autoload scene", p.Scenes, func(n string) bool { return f.Autoload != nil && hasEntry(f.Autoload.Scenes, n) }},
			{"resources", "autoload resource", p.Resources, func(n string) bool { return f.Autoload != nil && hasEntry(f.Autoload.Resources, n) }},
		} {
			for j, n := range ref.names {
				rPath := fmt.Sprintf("%s.%s[%d]", prefix, ref.field, j)
				if !ref.has(n) {
					return loaderr.Errorf(rPath, fmt.Sprintf("list only %s entries present in game.yaml", ref.kind), "%s: added %s %q, which the project does not have", where, ref.kind, n)
				}
				what := ref.kind + " " + strconv.Quote(n)
				if err := claim(rPath, p.Name, what, what); err != nil {
					return err
				}
			}
		}
		seenPlugins := make(map[string]struct{}, len(p.Plugins))
		for j, n := range p.Plugins {
			rPath := fmt.Sprintf("%s.plugins[%d]", prefix, j)
			if f.FindPlugin(n) == nil {
				return loaderr.Errorf(rPath, "run `game plugin add <module>` to add the plugin to plugins: in game.yaml", "%s: references plugin %q, which is not listed under plugins: in game.yaml (run `game plugin add <module>`)", where, n)
			}
			if _, dup := seenPlugins[n]; dup {
				return loaderr.Errorf(rPath, "remove duplicate plugin references in packs[].plugins", "%s: lists plugin %q twice", where, n)
			}
			seenPlugins[n] = struct{}{}
		}
	}
	return nil
}

func hasEntry(entries []Entry, name string) bool {
	return slices.ContainsFunc(entries, func(e Entry) bool { return e.Name == name })
}

// isProjectPath reports whether p is a slash-separated relative path that stays inside the directory it is relative to, and is not that directory itself.
func isProjectPath(p string) bool {
	return p != "." && fs.ValidPath(p) && !strings.Contains(p, `\`)
}

// ValidatePackName reports whether name can name a library pack: 1 to 64 lower-case ASCII letters, digits and '-', starting with a letter or digit, so that it is also a directory name on every platform.
func ValidatePackName(name string) error {
	if name == "" || len(name) > 64 || name[0] == '-' {
		return fmt.Errorf("pack name %q must be 1 to 64 lower-case letters, digits and '-', starting with a letter or digit", name)
	}
	for i := range len(name) {
		if c := name[i]; (c < 'a' || c > 'z') && (c < '0' || c > '9') && c != '-' {
			return fmt.Errorf("pack name %q must be 1 to 64 lower-case letters, digits and '-', starting with a letter or digit", name)
		}
	}
	return nil
}

// ValidatePackVersion reports whether v is a valid semantic version (MAJOR.MINOR.PATCH[-prerelease][+build]) without a leading "v", such as 1.2.0.
func ValidatePackVersion(v string) error {
	if strings.HasPrefix(v, "v") {
		return fmt.Errorf("packVersion %q must be a semantic version without a leading \"v\", such as 1.2.0", v)
	}
	if _, err := semver.Parse(v); err != nil {
		return fmt.Errorf("packVersion %q must be a semantic version such as 1.2.0: %w", v, err)
	}
	return nil
}

// IsSHA256 reports whether s is a SHA-256 digest written as 64 lower-case hexadecimal digits.
func IsSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := range len(s) {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}

// validateNameAt refuses empty names and names with spaces or control characters, which input actions, axes, buses, autoload entries and editor plugins are looked up by.
func validateNameAt(pathField, where, name string) error {
	if name == "" {
		return loaderr.Errorf(pathField, fmt.Sprintf("set %s to a non-empty name", pathField), "project: %s has an empty name", where)
	}
	if strings.IndexFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return loaderr.Errorf(pathField, fmt.Sprintf("remove spaces and control characters from %s", pathField), "project: %s name %q must have no spaces or control characters", where, name)
	}
	return nil
}

func positive(v float32) bool { return isFinite32(v) && v > 0 }

func unit32(v float32) bool { return isFinite32(v) && v >= 0 && v <= 1 }

func unit64(v float64) bool { return isFinite64(v) && v >= 0 && v <= 1 }

func isFinite32(v float32) bool { return isFinite64(float64(v)) }

func isFinite64(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
