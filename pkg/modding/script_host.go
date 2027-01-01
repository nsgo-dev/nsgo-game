package modding

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-tsx/pkg/bundler"
	"github.com/nsgo-dev/nsgo-tsx/pkg/nsgopkg"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
)

// ScriptModule is the TSX module specifier exposed to gameplay scripts for entity access.
const ScriptModule = "game/script"

const (
	scriptHarnessEntry        = "__nsgo_script_harness__.js"
	maxScriptPropDepth        = 32
	maxScriptStateSize        = 1 << 20 // 1 MiB JSON state snapshot ceiling per entity
	maxScriptEventPayloadSize = 1 << 20 // 1 MiB JSON event payload ceiling
)

var (
	// ErrInvalidScriptPath is returned when a gameplay script path is empty, absolute, escapes the project root, or uses an unsupported extension.
	ErrInvalidScriptPath = errors.New("modding: invalid gameplay script path")
	// ErrScriptPropValidation is returned when a scene object's script props do not match the script's declared prop schema.
	ErrScriptPropValidation = errors.New("modding: invalid gameplay script props")
	// ErrScriptHostClosed is returned when operating on a closed ScriptHost.
	ErrScriptHostClosed = errors.New("modding: script host is closed")
	// ErrScriptNotBound is returned when querying or updating an entity that has no bound gameplay script.
	ErrScriptNotBound = errors.New("modding: entity has no bound gameplay script")
)

// ScriptPropSpec describes one declared property exported by a gameplay script's prop schema.
type ScriptPropSpec struct {
	// Type is the property's value type: "boolean", "int", "number", "string", "array", or "object".
	Type string `json:"type"`
	// Default is the optional default value filled in when a scene object omits the property.
	Default any `json:"default,omitempty"`
	// Required refuses scene objects that omit this property when no Default is set.
	Required bool `json:"required,omitempty"`
	// Min and Max are optional inclusive numeric bounds for "int" and "number" properties.
	Min *float64 `json:"min,omitempty"`
	Max *float64 `json:"max,omitempty"`
	// Enum optionally restricts "string" properties to one of the listed values.
	Enum []string `json:"enum,omitempty"`
	// Doc is an optional one-line description shown by tools and inspectors.
	Doc string `json:"doc,omitempty"`
}

// ScriptEvent describes an event emitted by a gameplay script via ctx.emit.
type ScriptEvent struct {
	Entity     entities.Entity
	ObjectID   string
	ScriptPath string
	Name       string
	Payload    any
}

// ScriptLogEntry records one log line emitted by a gameplay script via ctx.log.
type ScriptLogEntry struct {
	Entity     entities.Entity
	ObjectID   string
	ScriptPath string
	Message    string
	At         time.Time
}

// ScriptHostOptions configures a [ScriptHost].
type ScriptHostOptions struct {
	// FS provides the project's gameplay script files (such as os.DirFS(projectDir) in development or an embed.FS in release builds).
	FS fs.FS
	// Dir is a shorthand for os.DirFS(Dir) when FS is nil.
	Dir string
	// WatchPrefix optionally prepends a slash-separated prefix (such as "scripts") when ReloadScript receives a path relative to a watched subdirectory (for example from hotreload.NewDevScriptWatcher).
	WatchPrefix string
	// Limits overrides [DefaultModLimits] for each gameplay script's sandbox.
	Limits *tsx.Limits
	// StepBudget caps the wall-clock duration a single gameplay script may consume during one [ScriptHost.Step] call (defaults to [DefaultStepBudget], or Limits.Call when Limits sets a value other than [DefaultCallLimit]; negative disables consecutive-overrun auto-faulting). It counts timers and event handlers and resolves Limits.Call as [ManagerOptions].StepBudget does.
	StepBudget time.Duration
	// StepOverrunLimit is the number of consecutive [ScriptHost.Step] ticks a script may exceed StepBudget before faulting (defaults to [DefaultStepOverrunLimit]; negative disables auto-faulting).
	StepOverrunLimit int
	// MaxLogs caps the number of retained log entries across the host (defaults to 256).
	MaxLogs int
	// WebUnisolated is forwarded to tsx.Sandbox.WebUnisolated on web targets.
	WebUnisolated bool
	// OnEvent is called whenever a gameplay script calls ctx.emit(name, payload).
	OnEvent func(ev ScriptEvent)
	// OnLog is called whenever a gameplay script calls ctx.log(...args).
	OnLog func(entry ScriptLogEntry)
	// OnError is called whenever a gameplay script throws or exceeds its step budget during Step, Emit, or Destroy.
	OnError func(scriptPath string, e entities.Entity, err error)
	// OnReload is called whenever ReloadScript reloads or fails to reload a tracked script.
	OnReload func(scriptPath string, err error)
}

type scriptEntityKey struct {
	world  *entities.World
	entity entities.Entity
}

type scriptHooks struct {
	onSpawn        bool
	onStep         bool
	onEvent        bool
	onDestroy      bool
	onSaveState    bool
	onRestoreState bool
}

type compiledScriptInstance struct {
	scriptPath string
	scope      *core.Scope
	plugin     *tsx.Plugin
	session    *scriptSession
	propSchema map[string]ScriptPropSpec
	hasSchema  bool
	hooks      scriptHooks
	deps       map[string]struct{}
	// steppedTime is scriptTime at the end of the last step.
	steppedTime time.Duration
}

func (c *compiledScriptInstance) close() {
	if c == nil {
		return
	}
	if c.session != nil {
		c.session.closed = true
	}
	if c.plugin != nil {
		c.plugin.Close()
		c.plugin = nil
	}
	if c.scope != nil {
		c.scope.Dispose()
		c.scope = nil
	}
}

type loadedScript struct {
	path                string
	active              *compiledScriptInstance
	generation          uint64
	faulted             bool
	lastErr             error
	consecutiveOverruns int
	budgetOverruns      int
}

// fault keeps ls from running until a reload gives it a new sandbox. It stops the sandbox for err, whose waiting timers would otherwise go on holding the game up.
func (ls *loadedScript) fault(err error) {
	ls.faulted = true
	if ls.active != nil {
		ls.active.plugin.Interrupt(err)
	}
}

type scriptBinding struct {
	key        scriptEntityKey
	entityKey  string
	world      *entities.World
	entity     entities.Entity
	objectID   string
	layer      string
	scriptPath string
	enabled    bool
	rawProps   map[string]any
	resolved   map[string]any
	spawned    bool
	destroying bool
	unbound    bool
}

type scriptPhase uint8

const (
	phaseLoad scriptPhase = iota
	phaseLive
	phaseSave
	phaseRestore
)

func (p scriptPhase) String() string {
	switch p {
	case phaseLoad:
		return "module load"
	case phaseLive:
		return "live hook"
	case phaseSave:
		return "onSaveState"
	case phaseRestore:
		return "onRestoreState"
	default:
		return "unknown phase"
	}
}

type scriptSession struct {
	host             *ScriptHost
	scriptPath       string
	phase            scriptPhase
	currentEntityKey string
	closed           bool
}

var (
	scriptSessionKey        = core.NewKey[*scriptSession]("game.modding.script.session", nil)
	registerScriptModOnce   sync.Once
	jsStackLocationPattern  = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.(?:tsx|ts|js)):(\d+):(\d+)`)
	jsStackLineOnlyPattern  = regexp.MustCompile(`([A-Za-z0-9_./\\-]+\.(?:tsx|ts|js)):(\d+)`)
	scriptBaseNameForbidden = map[string]bool{".": true, "..": true}
)

func init() {
	ensureScriptModuleRegistered()
}

func ensureScriptModuleRegistered() {
	registerScriptModOnce.Do(func() {
		tsx.RegisterFunctions(ScriptModule, map[string]any{
			"alive":        jsScriptAlive,
			"getTransform": jsScriptGetTransform,
			"setTransform": jsScriptSetTransform,
			"getPosition":  jsScriptGetPosition,
			"setPosition":  jsScriptSetPosition,
			"getComponent": jsScriptGetComponent,
			"setComponent": jsScriptSetComponent,
			"hasComponent": jsScriptHasComponent,
			"emit":         jsScriptEmit,
			"log":          jsScriptLog,
			"destroy":      jsScriptDestroy,
		})
	})
}

// ScriptHost compiles and runs sandboxed .ts, .tsx, and .js gameplay scripts bound to entities in an [entities.World],
// supporting declared prop schemas, per-entity lifecycle hooks (onSpawn, onStep, onEvent, onDestroy),
// and hot-reload state handoff (onSaveState -> onRestoreState) while keeping the last working version active on errors.
//
// *ScriptHost directly implements sceneformat.ScriptBinder and hotreload.ScriptReloader.
// All methods run on the NSGo engine goroutine.
type ScriptHost struct {
	cx          *core.Scope
	opts        ScriptHostOptions
	fsys        fs.FS
	watchPrefix string

	overlay      map[string][]byte
	scripts      map[string]*loadedScript
	scriptOrder  []string
	bindings     map[scriptEntityKey]*scriptBinding
	bindingOrder []scriptEntityKey
	byEntityKey  map[string]*scriptBinding
	worldIDs     map[*entities.World]uint64
	nextWorldID  uint64
	logs         []ScriptLogEntry
	lastErrors   map[string]error

	revision   uint64
	eventDepth int
	stepping   int
	closed     bool

	trust    *nsgopkg.Trust
	release  ed25519.PrivateKey
	cert     *nsgopkg.Certificate
	buildSeq uint64
}

// NewScriptHost creates a new gameplay [ScriptHost] owned by cx. Disposing cx automatically closes the host and disposes all script sandboxes.
func NewScriptHost(cx *core.Scope, opts ScriptHostOptions) *ScriptHost {
	fsys := opts.FS
	if fsys == nil && strings.TrimSpace(opts.Dir) != "" {
		fsys = os.DirFS(filepath.Clean(opts.Dir))
	}
	prefix := strings.Trim(strings.ReplaceAll(strings.TrimSpace(opts.WatchPrefix), "\\", "/"), "/")
	h := &ScriptHost{
		cx:          cx,
		opts:        opts,
		fsys:        fsys,
		watchPrefix: prefix,
		overlay:     map[string][]byte{},
		scripts:     map[string]*loadedScript{},
		bindings:    map[scriptEntityKey]*scriptBinding{},
		byEntityKey: map[string]*scriptBinding{},
		worldIDs:    map[*entities.World]uint64{},
		lastErrors:  map[string]error{},
	}
	if cx != nil {
		cx.Cleanup(h.Close)
	}
	return h
}

// Close tears down every bound gameplay script controller (calling onDestroy on active enabled instances)
// and disposes all script sandboxes. Safe to call more than once or on a nil host.
func (h *ScriptHost) Close() {
	if h == nil || h.closed {
		return
	}
	h.closed = true

	// Invoke onDestroy on active bindings in reverse spawn order before closing sandboxes.
	for i := len(h.bindingOrder) - 1; i >= 0; i-- {
		k := h.bindingOrder[i]
		b := h.bindings[k]
		if b == nil || b.unbound || b.destroying {
			continue
		}
		b.destroying = true
		if b.spawned {
			if ls := h.scripts[b.scriptPath]; ls != nil && ls.active != nil && !ls.faulted {
				if ls.active.hooks.onDestroy {
					_, _ = h.callScript(ls.active, phaseLive, b.entityKey, "__destroy", []any{b.entityKey})
				}
			}
			b.spawned = false
		}
		b.unbound = true
	}
	for _, p := range h.scriptOrder {
		if ls := h.scripts[p]; ls != nil && ls.active != nil {
			ls.active.close()
			ls.active = nil
		}
	}
	h.scripts = map[string]*loadedScript{}
	h.scriptOrder = nil
	h.bindings = map[scriptEntityKey]*scriptBinding{}
	h.bindingOrder = nil
	h.byEntityKey = map[string]*scriptBinding{}
	h.worldIDs = map[*entities.World]uint64{}
}

func (h *ScriptHost) worldID(w *entities.World) uint64 {
	if id, ok := h.worldIDs[w]; ok {
		return id
	}
	h.nextWorldID++
	h.worldIDs[w] = h.nextWorldID
	return h.nextWorldID
}

// BindEntityScript compiles (if not already loaded) the gameplay script at scriptPath, validates props
// against the script's declared prop schema, binds a controller instance to entity e in world w,
// and invokes onSpawn(ctx) when enabled is true.
//
// Implements sceneformat.ScriptBinder.
func (h *ScriptHost) BindEntityScript(w *entities.World, e entities.Entity, objectID, layer, scriptPath string, enabled bool, props map[string]any) error {
	if h == nil {
		return errors.New("modding: nil ScriptHost")
	}
	if h.closed {
		return ErrScriptHostClosed
	}
	if w == nil {
		return errors.New("modding: BindEntityScript requires a non-nil *entities.World")
	}
	if w.Disposed() {
		return entities.ErrWorldDisposed
	}
	if e == entities.Zero || !w.Alive(e) {
		return fmt.Errorf("modding: entity %v is not alive", e)
	}
	cleanPath, err := normalizeScriptPath(scriptPath)
	if err != nil {
		return err
	}

	ls, err := h.ensureScriptLoaded(cleanPath)
	if err != nil {
		return err
	}

	resolvedProps, err := validateAndResolveScriptProps(cleanPath, ls.active.propSchema, ls.active.hasSchema, props)
	if err != nil {
		return err
	}

	key := scriptEntityKey{world: w, entity: e}
	if prev, exists := h.bindings[key]; exists && !prev.unbound {
		h.UnbindEntityScript(w, e)
	}

	entKey := formatScriptEntity(h.worldID(w), e)
	b := &scriptBinding{
		key:        key,
		entityKey:  entKey,
		world:      w,
		entity:     e,
		objectID:   objectID,
		layer:      layer,
		scriptPath: cleanPath,
		enabled:    enabled,
		rawProps:   cloneScriptValueMap(props),
		resolved:   resolvedProps,
	}
	h.bindings[key] = b
	h.bindingOrder = append(h.bindingOrder, key)
	h.byEntityKey[entKey] = b

	if enabled && !ls.faulted {
		if _, err := h.callScript(ls.active, phaseLive, entKey, "__spawn", []any{entKey, objectID, layer, cloneScriptValueMap(resolvedProps)}); err != nil {
			h.removeBinding(b, false)
			le := scriptLoadError(cleanPath, "onSpawn", err)
			h.lastErrors[cleanPath] = le
			return le
		}
		if !b.unbound {
			b.spawned = true
		}
	}
	return nil
}

// UnbindEntityScript detaches the gameplay script controller bound to e in w, calling onDestroy(ctx) if spawned.
// Implements sceneformat.ScriptBinder.
func (h *ScriptHost) UnbindEntityScript(w *entities.World, e entities.Entity) {
	if h == nil || h.closed || w == nil || e == entities.Zero {
		return
	}
	b, ok := h.bindings[scriptEntityKey{world: w, entity: e}]
	if !ok || b == nil || b.unbound {
		return
	}
	h.removeBinding(b, true)
}

func (h *ScriptHost) removeBinding(b *scriptBinding, callDestroy bool) {
	if b == nil || b.unbound || b.destroying {
		return
	}
	b.destroying = true
	if callDestroy && b.spawned {
		if ls := h.scripts[b.scriptPath]; ls != nil && ls.active != nil && !ls.faulted {
			if _, err := h.callScript(ls.active, phaseLive, b.entityKey, "__destroy", []any{b.entityKey}); err != nil {
				le := scriptLoadError(b.scriptPath, "onDestroy", err)
				h.reportRuntimeError(ls, b.entity, le)
			}
		}
		b.spawned = false
	}
	b.unbound = true
	delete(h.bindings, b.key)
	if h.byEntityKey[b.entityKey] == b {
		delete(h.byEntityKey, b.entityKey)
	}
	if h.stepping == 0 {
		h.compactBindingOrder()
	}
}

func (h *ScriptHost) compactBindingOrder() {
	if len(h.bindingOrder) == 0 {
		return
	}
	kept := h.bindingOrder[:0]
	for _, k := range h.bindingOrder {
		if b, ok := h.bindings[k]; ok && b != nil && !b.unbound {
			kept = append(kept, k)
		}
	}
	if len(kept) < len(h.bindingOrder) {
		clear(h.bindingOrder[len(kept):])
		h.bindingOrder = kept
	}
}

// SetEnabled enables or disables the gameplay script controller bound to entity e in world w.
func (h *ScriptHost) SetEnabled(w *entities.World, e entities.Entity, enabled bool) error {
	if h == nil || h.closed {
		return ErrScriptHostClosed
	}
	b, ok := h.bindings[scriptEntityKey{world: w, entity: e}]
	if !ok || b == nil || b.unbound {
		return ErrScriptNotBound
	}
	if b.enabled == enabled {
		return nil
	}
	ls := h.scripts[b.scriptPath]
	if ls == nil || ls.active == nil {
		b.enabled = enabled
		return nil
	}
	if enabled {
		b.enabled = true
		if !b.spawned && !ls.faulted {
			if _, err := h.callScript(ls.active, phaseLive, b.entityKey, "__spawn", []any{b.entityKey, b.objectID, b.layer, cloneScriptValueMap(b.resolved)}); err != nil {
				b.enabled = false
				le := scriptLoadError(b.scriptPath, "onSpawn", err)
				h.lastErrors[b.scriptPath] = le
				return le
			}
			if !b.unbound {
				b.spawned = true
			}
		}
		return nil
	}
	b.enabled = false
	if b.spawned && !ls.faulted {
		if _, err := h.callScript(ls.active, phaseLive, b.entityKey, "__destroy", []any{b.entityKey}); err != nil {
			le := scriptLoadError(b.scriptPath, "onDestroy", err)
			h.reportRuntimeError(ls, b.entity, le)
		}
		b.spawned = false
	}
	return nil
}

// UpdateProps validates props against the bound script's declared prop schema and updates ctx.props in place.
func (h *ScriptHost) UpdateProps(w *entities.World, e entities.Entity, props map[string]any) error {
	if h == nil || h.closed {
		return ErrScriptHostClosed
	}
	b, ok := h.bindings[scriptEntityKey{world: w, entity: e}]
	if !ok || b == nil || b.unbound {
		return ErrScriptNotBound
	}
	ls := h.scripts[b.scriptPath]
	if ls == nil || ls.active == nil {
		return ErrScriptNotBound
	}
	resolved, err := validateAndResolveScriptProps(b.scriptPath, ls.active.propSchema, ls.active.hasSchema, props)
	if err != nil {
		return err
	}
	b.rawProps = cloneScriptValueMap(props)
	b.resolved = resolved
	if b.spawned && !ls.faulted {
		if _, err := h.callScript(ls.active, phaseLive, b.entityKey, "__updateProps", []any{b.entityKey, cloneScriptValueMap(resolved)}); err != nil {
			le := scriptLoadError(b.scriptPath, "updateProps", err)
			h.reportRuntimeError(ls, b.entity, le)
			return le
		}
	}
	return nil
}

// Step advances every active, enabled gameplay script controller in deterministic spawn order by dt seconds.
// Entities destroyed in their World since the previous Step receive onDestroy and are unbound automatically.
// Runtime throws or step budget overruns are isolated per script and reported via ScriptHostOptions.OnError.
func (h *ScriptHost) Step(dt float64) {
	if h == nil || h.closed || len(h.bindingOrder) == 0 {
		return
	}
	if math.IsNaN(dt) || math.IsInf(dt, 0) {
		return
	}
	h.stepping++
	defer func() {
		h.stepping--
		if h.stepping == 0 {
			h.compactBindingOrder()
		}
	}()

	budget := h.effectiveStepBudget()
	overrunLimit := h.effectiveStepOverrunLimit()
	order := slices.Clone(h.bindingOrder)

	// Track per-script accumulated step duration for this tick.
	scriptDur := make(map[*loadedScript]time.Duration, len(h.scripts))
	for _, ls := range h.scripts {
		if ls.active != nil {
			if between := scriptTime(ls.active.plugin) - ls.active.steppedTime; between > 0 {
				scriptDur[ls] = between
			}
		}
	}

	for _, k := range order {
		b := h.bindings[k]
		if b == nil || b.unbound {
			continue
		}
		if b.world == nil || b.world.Disposed() || !b.world.Alive(b.entity) {
			h.removeBinding(b, true)
			continue
		}
		if !b.enabled || !b.spawned {
			continue
		}
		ls := h.scripts[b.scriptPath]
		if ls == nil || ls.active == nil || ls.faulted {
			continue
		}
		if !ls.active.hooks.onStep {
			continue
		}
		if ls.active.plugin != nil && ls.active.plugin.Stopped() {
			le := scriptLoadError(ls.path, "onStep", ls.active.plugin.Err())
			ls.faulted = true
			h.reportRuntimeError(ls, b.entity, le)
			continue
		}

		start := monotonicNow()
		_, err := h.callScript(ls.active, phaseLive, b.entityKey, "__step", []any{b.entityKey, dt})
		elapsed := monotonicNow().Sub(start)
		scriptDur[ls] += elapsed

		if err != nil {
			le := scriptLoadError(ls.path, "onStep", err)
			if errors.Is(err, tsx.ErrBudget) || (ls.active.plugin != nil && ls.active.plugin.Stopped()) {
				ls.fault(err)
			}
			h.reportRuntimeError(ls, b.entity, le)
		}
	}
	for _, ls := range h.scripts {
		if ls.active != nil {
			ls.active.steppedTime = scriptTime(ls.active.plugin)
		}
	}

	if budget > 0 {
		for _, p := range h.scriptOrder {
			ls := h.scripts[p]
			if ls == nil || ls.faulted {
				continue
			}
			if scriptDur[ls] > budget {
				ls.budgetOverruns++
				ls.consecutiveOverruns++
				if overrunLimit > 0 && ls.consecutiveOverruns >= overrunLimit {
					ls.fault(ErrStepBudgetExceeded)
					le := &loaderr.Error{
						File:    ls.path,
						Problem: fmt.Sprintf("script exceeded %v step budget %d consecutive times: %v", budget, ls.consecutiveOverruns, ErrStepBudgetExceeded),
						Fix:     "reduce per-frame work in onStep and save again to reload",
						Err:     ErrStepBudgetExceeded,
					}
					h.reportRuntimeError(ls, entities.Zero, le)
				}
			} else {
				ls.consecutiveOverruns = 0
			}
		}
	}
}

// Emit dispatches a named event to every active, enabled gameplay script controller that exports onEvent(ctx, name, payload).
func (h *ScriptHost) Emit(name string, payload any) error {
	if h == nil || h.closed {
		return ErrScriptHostClosed
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("modding: script event name is required")
	}
	return h.dispatchScriptEvent(ScriptEvent{Name: name, Payload: payload}, nil)
}

// EmitTo dispatches a named event to the specific gameplay script controller bound to e in w.
func (h *ScriptHost) EmitTo(w *entities.World, e entities.Entity, name string, payload any) error {
	if h == nil || h.closed {
		return ErrScriptHostClosed
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("modding: script event name is required")
	}
	b, ok := h.bindings[scriptEntityKey{world: w, entity: e}]
	if !ok || b == nil || b.unbound {
		return ErrScriptNotBound
	}
	return h.dispatchScriptEvent(ScriptEvent{Name: name, Payload: payload}, b)
}

func (h *ScriptHost) dispatchScriptEvent(ev ScriptEvent, target *scriptBinding) error {
	if h.eventDepth >= maxEventDepth {
		return fmt.Errorf("modding: script event %q exceeded maximum dispatch depth (%d)", ev.Name, maxEventDepth)
	}
	h.eventDepth++
	defer func() { h.eventDepth-- }()

	if ev.Entity != entities.Zero && h.opts.OnEvent != nil {
		h.opts.OnEvent(ev)
	}

	var list []*scriptBinding
	if target != nil {
		list = []*scriptBinding{target}
	} else {
		list = make([]*scriptBinding, 0, len(h.bindingOrder))
		for _, k := range h.bindingOrder {
			if b := h.bindings[k]; b != nil && !b.unbound {
				list = append(list, b)
			}
		}
	}

	var errs []error
	for _, b := range list {
		if b == nil || b.unbound || !b.enabled || !b.spawned {
			continue
		}
		if b.world == nil || b.world.Disposed() || !b.world.Alive(b.entity) {
			h.removeBinding(b, true)
			continue
		}
		ls := h.scripts[b.scriptPath]
		if ls == nil || ls.active == nil || ls.faulted || !ls.active.hooks.onEvent {
			continue
		}
		if _, err := h.callScript(ls.active, phaseLive, b.entityKey, "__event", []any{b.entityKey, ev.Name, cloneScriptValue(ev.Payload)}); err != nil {
			le := scriptLoadError(ls.path, "onEvent", err)
			if errors.Is(err, tsx.ErrBudget) || (ls.active.plugin != nil && ls.active.plugin.Stopped()) {
				ls.fault(err)
			}
			h.reportRuntimeError(ls, b.entity, le)
			errs = append(errs, le)
		}
	}
	return errors.Join(errs...)
}

// ReloadScript recompiles any loaded gameplay script affected by relPath (either directly or as an imported relative module),
// preserves all bound entity IDs, transfers per-entity state via onSaveState(ctx) -> onRestoreState(ctx, prev),
// and swaps the new script in atomically on the engine goroutine.
//
// On any syntax, compile, prop-schema, or runtime error in the edited script, ReloadScript keeps the previous working
// script version and entity handles active and returns a structured *loaderr.Error.
// If no loaded script uses relPath, ReloadScript returns (false, nil).
//
// Implements hotreload.ScriptReloader.
func (h *ScriptHost) ReloadScript(relPath string, data []byte) (bool, error) {
	if h == nil || h.closed {
		return false, nil
	}
	clean := cleanOverlayPath(relPath)
	if clean == "" {
		return false, nil
	}

	candidates := []string{clean}
	if h.watchPrefix != "" && !strings.HasPrefix(clean, h.watchPrefix+"/") && clean != h.watchPrefix {
		candidates = append(candidates, path.Join(h.watchPrefix, clean))
	}

	// Collect all matching candidate overlay keys and every affected script.
	var matchedKeys []string
	seenMatched := make(map[string]struct{}, len(candidates))
	affected := make([]*loadedScript, 0, 1)
	seen := make(map[string]struct{})
	for _, cand := range candidates {
		for _, p := range h.scriptOrder {
			ls := h.scripts[p]
			if ls == nil {
				continue
			}
			hit := p == cand
			if !hit && ls.active != nil {
				_, hit = ls.active.deps[cand]
			}
			if hit {
				if _, ok := seenMatched[cand]; !ok {
					seenMatched[cand] = struct{}{}
					matchedKeys = append(matchedKeys, cand)
				}
				if _, dup := seen[p]; !dup {
					seen[p] = struct{}{}
					affected = append(affected, ls)
				}
			}
		}
	}
	if len(affected) == 0 {
		return false, nil
	}

	// Stage overlay updates in a copy so a failed reload never leaves broken bytes in h.overlay.
	staged := maps.Clone(h.overlay)
	if staged == nil {
		staged = make(map[string][]byte, len(matchedKeys))
	}
	for _, k := range matchedKeys {
		if data != nil {
			cp := make([]byte, len(data))
			copy(cp, data)
			staged[k] = cp
		} else {
			delete(staged, k)
		}
	}

	var errs []error
	for _, ls := range affected {
		err := h.reloadLoadedScript(ls, staged)
		if err != nil {
			h.lastErrors[ls.path] = err
			ls.lastErr = err
			errs = append(errs, err)
		} else {
			delete(h.lastErrors, ls.path)
			ls.lastErr = nil
		}
		if h.opts.OnReload != nil {
			h.opts.OnReload(ls.path, err)
		}
	}
	if len(errs) == 0 {
		for _, k := range matchedKeys {
			if data != nil {
				cp := make([]byte, len(data))
				copy(cp, data)
				h.overlay[k] = cp
			} else {
				delete(h.overlay, k)
			}
		}
	}
	return true, errors.Join(errs...)
}

func (h *ScriptHost) reloadLoadedScript(ls *loadedScript, overlay map[string][]byte) error {
	// 1. Compile and start the candidate in an isolated child scope (never touches ls.active yet).
	candidate, err := h.compileAndStartScript(ls.path, overlay)
	if err != nil {
		return err
	}

	// 2. Collect live bindings for this script and validate their props against the candidate's prop schema.
	h.stepping++
	defer func() {
		h.stepping--
		if h.stepping == 0 {
			h.compactBindingOrder()
		}
	}()
	order := slices.Clone(h.bindingOrder)

	var liveBindings []*scriptBinding
	resolvedByBinding := make(map[*scriptBinding]map[string]any)
	for _, k := range order {
		b := h.bindings[k]
		if b == nil || b.unbound || b.scriptPath != ls.path {
			continue
		}
		if b.world == nil || b.world.Disposed() || !b.world.Alive(b.entity) {
			h.removeBinding(b, true)
			continue
		}
		resolved, propErr := validateAndResolveScriptProps(ls.path, candidate.propSchema, candidate.hasSchema, b.rawProps)
		if propErr != nil {
			candidate.close()
			return propErr
		}
		liveBindings = append(liveBindings, b)
		resolvedByBinding[b] = resolved
	}

	// 3. Snapshot per-entity state from the currently running script via onSaveState(ctx).
	// If the currently running v1 script's onSaveState throws or returns non-JSON-serializable data,
	// report the diagnostic via OnError and fall back to nil handoff state so the fixed candidate can still load.
	snapshots := make(map[*scriptBinding]any, len(liveBindings))
	if ls.active != nil && !ls.faulted && ls.active.hooks.onSaveState {
		for _, b := range liveBindings {
			if !b.enabled || !b.spawned {
				continue
			}
			rawState, saveErr := h.callScript(ls.active, phaseSave, b.entityKey, "__saveState", []any{b.entityKey})
			if saveErr != nil {
				h.reportRuntimeError(ls, b.entity, scriptLoadError(ls.path, "onSaveState", saveErr))
				snapshots[b] = nil
				continue
			}
			var (
				cleanState any
				snapErr    error
			)
			if rawJSON, ok := rawState.(string); ok {
				cleanState, snapErr = sanitizeStateJSON(ls.path, rawJSON)
			} else {
				cleanState, snapErr = sanitizeStateSnapshot(ls.path, rawState)
			}
			if snapErr != nil {
				h.reportRuntimeError(ls, b.entity, scriptLoadError(ls.path, "onSaveState", snapErr))
				snapshots[b] = nil
				continue
			}
			snapshots[b] = cleanState
		}
	}

	// 4. Initialize every live enabled entity inside the candidate and invoke onRestoreState(ctx, prev).
	for _, b := range liveBindings {
		if !b.enabled {
			continue
		}
		resolved := resolvedByBinding[b]
		prevState := snapshots[b]
		if _, restoreErr := h.callScript(candidate, phaseRestore, b.entityKey, "__restoreState", []any{b.entityKey, b.objectID, b.layer, cloneScriptValueMap(resolved), prevState}); restoreErr != nil {
			candidate.close()
			return scriptLoadError(ls.path, "onRestoreState", restoreErr)
		}
	}

	// 5. Commit swap atomically and dispose the old sandbox cleanly.
	old := ls.active
	ls.active = candidate
	ls.generation++
	ls.faulted = false
	ls.consecutiveOverruns = 0
	ls.lastErr = nil
	h.revision++
	for _, b := range liveBindings {
		b.resolved = resolvedByBinding[b]
		b.spawned = b.enabled
	}
	if old != nil {
		old.close()
	}
	return nil
}

// PropSchema returns a copy of the declared prop schema exported by scriptPath, if loaded and declared.
func (h *ScriptHost) PropSchema(scriptPath string) (map[string]ScriptPropSpec, bool) {
	if h == nil {
		return nil, false
	}
	clean, err := normalizeScriptPath(scriptPath)
	if err != nil {
		return nil, false
	}
	ls := h.scripts[clean]
	if ls == nil || ls.active == nil || !ls.active.hasSchema {
		return nil, false
	}
	out := make(map[string]ScriptPropSpec, len(ls.active.propSchema))
	for k, spec := range ls.active.propSchema {
		cp := spec
		if spec.Min != nil {
			v := *spec.Min
			cp.Min = &v
		}
		if spec.Max != nil {
			v := *spec.Max
			cp.Max = &v
		}
		cp.Enum = slices.Clone(spec.Enum)
		cp.Default = cloneScriptValue(spec.Default)
		out[k] = cp
	}
	return out, true
}

// LastError returns the most recent unresolved *loaderr.Error for scriptPath, or nil when healthy.
func (h *ScriptHost) LastError(scriptPath string) error {
	if h == nil {
		return nil
	}
	clean := cleanOverlayPath(scriptPath)
	return h.lastErrors[clean]
}

// Revision returns the total number of successful script reloads across the host.
func (h *ScriptHost) Revision() uint64 {
	if h == nil {
		return 0
	}
	return h.revision
}

// ScriptGeneration returns the reload generation of scriptPath (1 on initial load, incremented on each successful reload, 0 if not loaded).
func (h *ScriptHost) ScriptGeneration(scriptPath string) uint64 {
	if h == nil {
		return 0
	}
	clean := cleanOverlayPath(scriptPath)
	if ls := h.scripts[clean]; ls != nil {
		return ls.generation
	}
	return 0
}

// BoundCount returns the number of entities currently bound to gameplay scripts on h.
func (h *ScriptHost) BoundCount() int {
	if h == nil {
		return 0
	}
	return len(h.bindings)
}

// Logs returns a copy of log entries emitted by gameplay scripts via ctx.log.
func (h *ScriptHost) Logs() []ScriptLogEntry {
	if h == nil {
		return nil
	}
	return slices.Clone(h.logs)
}

func (h *ScriptHost) ensureScriptLoaded(cleanPath string) (*loadedScript, error) {
	if ls, ok := h.scripts[cleanPath]; ok && ls.active != nil {
		return ls, nil
	}
	inst, err := h.compileAndStartScript(cleanPath, h.overlay)
	if err != nil {
		h.lastErrors[cleanPath] = err
		return nil, err
	}
	ls := &loadedScript{
		path:       cleanPath,
		active:     inst,
		generation: 1,
	}
	h.scripts[cleanPath] = ls
	h.scriptOrder = append(h.scriptOrder, cleanPath)
	slices.Sort(h.scriptOrder)
	delete(h.lastErrors, cleanPath)
	return ls, nil
}

func (h *ScriptHost) compileAndStartScript(cleanPath string, overlay map[string][]byte) (inst *compiledScriptInstance, outErr error) {
	if h.cx == nil {
		return nil, &loaderr.Error{
			File:    cleanPath,
			Problem: "ScriptHost requires a non-nil *core.Scope attached to a view tree",
			Fix:     "pass the application's *core.Scope to modding.NewScriptHost",
		}
	}
	if h.fsys == nil && len(overlay) == 0 {
		return nil, &loaderr.Error{
			File:    cleanPath,
			Problem: "ScriptHost has no script filesystem configured",
			Fix:     "set ScriptHostOptions.FS or ScriptHostOptions.Dir",
		}
	}

	harness := buildScriptHarnessSource(cleanPath)
	recFS := &recordingScriptFS{
		base:    h.fsys,
		overlay: overlay,
		harness: harness,
		deps:    map[string]struct{}{cleanPath: {}},
	}

	code, err := bundler.Compile(recFS, scriptHarnessEntry)
	if err != nil {
		return nil, scriptCompileError(cleanPath, err)
	}

	pkg, err := h.buildScriptPackage(cleanPath, code)
	if err != nil {
		return nil, scriptLoadError(cleanPath, "package", err)
	}

	var scriptScope *core.Scope
	h.cx.Run(func() {
		scriptScope = h.cx.Child()
	})
	sess := &scriptSession{
		host:       h,
		scriptPath: cleanPath,
	}

	limits := h.effectiveLimits()
	var plugin *tsx.Plugin
	var loadErr error
	sandbox := tsx.Sandbox{
		Limits:         &limits,
		Modules:        []string{ScriptModule},
		DisableStorage: true,
		WebUnisolated:  h.opts.WebUnisolated,
		OnError: func(err error) {
			if h.closed || sess.closed {
				return
			}
			if ls := h.scripts[cleanPath]; ls != nil {
				if errors.Is(err, tsx.ErrBudget) && ls.active != nil && ls.active.session == sess {
					ls.fault(err)
				}
				le := scriptLoadError(cleanPath, "callback", err)
				h.reportRuntimeError(ls, entities.Zero, le)
			}
		},
	}

	scriptScope.Run(func() {
		scriptSessionKey.Provide(scriptScope, sess)
		defer func() {
			if r := recover(); r != nil {
				if e, ok := r.(error); ok {
					loadErr = e
				} else {
					loadErr = fmt.Errorf("script %q panicked during load: %v", cleanPath, r)
				}
			}
		}()
		ensureScriptModuleRegistered()
		plugin, loadErr = loadTSXPlugin(scriptScope, pkg, sandbox)
	})
	if loadErr != nil {
		sess.closed = true
		scriptScope.Dispose()
		if errors.Is(loadErr, tsx.ErrUnisolated) && !h.opts.WebUnisolated {
			loadErr = fmt.Errorf("%w: %w", ErrWebUnisolated, loadErr)
		}
		return nil, scriptLoadError(cleanPath, "load", loadErr)
	}

	inst = &compiledScriptInstance{
		scriptPath: cleanPath,
		scope:      scriptScope,
		plugin:     plugin,
		session:    sess,
		deps:       recFS.deps,
	}

	descRaw, err := h.callScript(inst, phaseLoad, "", "__describe", nil)
	if err != nil {
		inst.close()
		return nil, scriptLoadError(cleanPath, "describe", err)
	}
	schema, hasSchema, hooks, err := parseScriptDescription(cleanPath, descRaw)
	if err != nil {
		inst.close()
		return nil, err
	}
	inst.propSchema = schema
	inst.hasSchema = hasSchema
	inst.hooks = hooks
	inst.steppedTime = scriptTime(plugin)
	return inst, nil
}

func (h *ScriptHost) callScript(inst *compiledScriptInstance, phase scriptPhase, entityKey, fnName string, args []any) (any, error) {
	if inst == nil || inst.plugin == nil || inst.scope == nil || inst.session == nil || inst.session.closed {
		return nil, ErrScriptHostClosed
	}
	prevPhase := inst.session.phase
	prevEntity := inst.session.currentEntityKey
	inst.session.phase = phase
	inst.session.currentEntityKey = entityKey
	defer func() {
		inst.session.phase = prevPhase
		inst.session.currentEntityKey = prevEntity
	}()
	var (
		res    any
		resErr error
		called bool
	)
	inst.scope.Run(func() {
		defer func() {
			if r := recover(); r != nil {
				called = true
				if e, ok := r.(error); ok {
					resErr = e
				} else {
					resErr = fmt.Errorf("script %q panicked in %s: %v", inst.scriptPath, fnName, r)
				}
			}
		}()
		inst.plugin.Call(fnName, args, func(v any, err error) {
			called = true
			res = v
			resErr = err
		})
	})
	if !called {
		return nil, fmt.Errorf("gameplay script hook %s must be synchronous (returned an unresolved promise)", fnName)
	}
	return res, resErr
}

func (h *ScriptHost) reportRuntimeError(ls *loadedScript, e entities.Entity, le *loaderr.Error) {
	if ls != nil {
		ls.lastErr = le
		h.lastErrors[ls.path] = le
	}
	if h.opts.OnError != nil {
		path := ""
		if ls != nil {
			path = ls.path
		}
		h.opts.OnError(path, e, le)
	}
}

func (h *ScriptHost) effectiveLimits() tsx.Limits {
	return sandboxLimits(h.opts.Limits, h.opts.StepBudget)
}

func (h *ScriptHost) effectiveStepBudget() time.Duration {
	return stepBudgetFor(h.opts.Limits, h.opts.StepBudget)
}

func (h *ScriptHost) effectiveStepOverrunLimit() int {
	if h.opts.StepOverrunLimit < 0 {
		return 0
	}
	if h.opts.StepOverrunLimit > 0 {
		return h.opts.StepOverrunLimit
	}
	return DefaultStepOverrunLimit
}

func (h *ScriptHost) maxLogs() int {
	if h.opts.MaxLogs > 0 {
		return h.opts.MaxLogs
	}
	return defaultMaxLogs
}

func (h *ScriptHost) ensureScriptSigner() error {
	if h.trust != nil {
		return nil
	}
	root, err := nsgopkg.GenerateKey()
	if err != nil {
		return err
	}
	release, err := nsgopkg.GenerateKey()
	if err != nil {
		return err
	}
	now := time.Now()
	cert, err := nsgopkg.Certify(
		root,
		release.Public().(ed25519.PublicKey),
		[]string{"*"},
		now.Add(-time.Hour),
		now.Add(365*24*time.Hour),
	)
	if err != nil {
		return err
	}
	trust := nsgopkg.NewTrust()
	trust.AddRoot(root.Public().(ed25519.PublicKey))
	h.trust = trust
	h.release = release
	h.cert = cert
	return nil
}

func (h *ScriptHost) buildScriptPackage(scriptPath, source string) (*nsgopkg.Package, error) {
	if err := h.ensureScriptSigner(); err != nil {
		return nil, err
	}
	h.buildSeq++
	id := "script." + sanitizeScriptPackageID(scriptPath)
	data, err := nsgopkg.Build(nsgopkg.Contents{
		App: nsgopkg.App{
			ID:      id,
			Name:    scriptPath,
			Version: "0.0.0",
			Build:   h.buildSeq,
		},
		Source:       source,
		Capabilities: nsgopkg.Capabilities{},
	}, h.release, h.cert)
	if err != nil {
		return nil, err
	}
	return h.trust.Verify(data)
}

func sanitizeScriptPackageID(p string) string {
	var b strings.Builder
	b.Grow(len(p))
	for _, r := range p {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '.' || r == '-' || r == '_' {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	if b.Len() == 0 {
		return "entry"
	}
	return b.String()
}

func buildScriptHarnessSource(cleanPath string) string {
	importSpec := strconv.Quote("./" + cleanPath)
	return fmt.Sprintf(`import * as __host from %q;
import * as __mod from %s;

const __def = (__mod && typeof __mod.default === "object" && __mod.default !== null) ? __mod.default : null;

function __hook(name) {
  if (__mod && typeof __mod[name] === "function") return __mod[name];
  if (__def && typeof __def[name] === "function") return __def[name];
  return null;
}

function __readPropSchema() {
  let raw = undefined;
  if (__mod && __mod.props !== undefined) raw = __mod.props;
  else if (__mod && __mod.propSchema !== undefined) raw = __mod.propSchema;
  else if (__def && __def.props !== undefined) raw = __def.props;
  else if (__def && __def.propSchema !== undefined) raw = __def.propSchema;
  if (typeof raw === "function") raw = raw();
  return raw === undefined ? null : raw;
}

function __validateJSONValue(val, seen, depth, label) {
  if (depth > 32) {
    throw new Error(label + " exceeds maximum nesting depth (32)");
  }
  if (val === null || val === undefined) return;
  const t = typeof val;
  if (t === "boolean" || t === "string") return;
  if (t === "number") {
    if (!Number.isFinite(val)) {
      throw new Error(label + " contains non-finite number (" + String(val) + ")");
    }
    return;
  }
  if (t === "symbol" || t === "bigint" || t === "function") {
    throw new Error(label + " contains non-JSON-serializable " + t);
  }
  if (t !== "object") {
    throw new Error(label + " contains unsupported value type " + t);
  }
  if (seen.has(val)) {
    throw new Error(label + " contains circular reference");
  }
  seen.add(val);
  try {
    if (Array.isArray(val)) {
      for (let i = 0; i < val.length; i++) {
        if (val[i] === undefined) {
          throw new Error(label + " array contains undefined");
        }
        __validateJSONValue(val[i], seen, depth + 1, label);
      }
    } else {
      if (Object.getOwnPropertySymbols(val).length > 0) {
        throw new Error(label + " object contains non-JSON-serializable symbol property");
      }
      const keys = Object.keys(val);
      for (let i = 0; i < keys.length; i++) {
        const v = val[keys[i]];
        if (v === undefined) continue;
        __validateJSONValue(v, seen, depth + 1, label);
      }
    }
  } finally {
    seen.delete(val);
  }
}

const __instances = new Map();

function __makeCtx(entityKey, objectId, layer, props) {
  const ctx = {
    entity: entityKey,
    objectId: objectId || "",
    layer: layer || "",
    props: props && typeof props === "object" ? props : {},
    state: {},
    alive() { return __host.alive(entityKey); },
    getTransform() { return __host.getTransform(entityKey); },
    setTransform(t) { return __host.setTransform(entityKey, t); },
    getPosition() { return __host.getPosition(entityKey); },
    setPosition(x, y) { return __host.setPosition(entityKey, x, y); },
    getComponent(name) { return __host.getComponent(entityKey, name); },
    setComponent(name, value) { return __host.setComponent(entityKey, name, value); },
    hasComponent(name) { return __host.hasComponent(entityKey, name); },
    emit(name, payload) {
      if (payload !== undefined && payload !== null) {
        __validateJSONValue(payload, new Set(), 0, "emit payload");
      }
      return __host.emit(entityKey, name, payload === undefined ? null : payload);
    },
    log(...args) { return __host.log(entityKey, ...args); },
    destroy() { return __host.destroy(entityKey); },
  };
  return ctx;
}

export function __describe() {
  return {
    props: __readPropSchema(),
    hooks: {
      onSpawn: !!__hook("onSpawn"),
      onStep: !!__hook("onStep"),
      onEvent: !!__hook("onEvent"),
      onDestroy: !!__hook("onDestroy"),
      onSaveState: !!__hook("onSaveState"),
      onRestoreState: !!__hook("onRestoreState"),
    },
  };
}

export function __spawn(entityKey, objectId, layer, props) {
  const ctx = __makeCtx(entityKey, objectId, layer, props);
  __instances.set(entityKey, ctx);
  const fn = __hook("onSpawn");
  if (fn) fn(ctx);
  return true;
}

export function __step(entityKey, dt) {
  const ctx = __instances.get(entityKey);
  if (!ctx) return;
  const fn = __hook("onStep");
  if (fn) fn(ctx, dt);
}

export function __event(entityKey, name, payload) {
  const ctx = __instances.get(entityKey);
  if (!ctx) return;
  const fn = __hook("onEvent");
  if (fn) fn(ctx, name, payload);
}

export function __saveState(entityKey) {
  const ctx = __instances.get(entityKey);
  if (!ctx) return null;
  const fn = __hook("onSaveState");
  if (!fn) return null;
  const out = fn(ctx);
  if (out === undefined || out === null) return null;
  __validateJSONValue(out, new Set(), 0, "onSaveState");
  return JSON.stringify(out);
}

export function __restoreState(entityKey, objectId, layer, props, prev) {
  const ctx = __makeCtx(entityKey, objectId, layer, props);
  __instances.set(entityKey, ctx);
  const fn = __hook("onRestoreState");
  if (fn) fn(ctx, prev);
  return true;
}

export function __updateProps(entityKey, props) {
  const ctx = __instances.get(entityKey);
  if (!ctx) return;
  ctx.props = props && typeof props === "object" ? props : {};
}

export function __destroy(entityKey) {
  const ctx = __instances.get(entityKey);
  if (!ctx) return;
  __instances.delete(entityKey);
  const fn = __hook("onDestroy");
  if (fn) fn(ctx);
}
`, ScriptModule, importSpec)
}

// recordingScriptFS overlays edited file bytes and the synthetic harness entry on top of base,
// and records every file read during bundler.Compile so edits to imported relative modules reload dependents.
type recordingScriptFS struct {
	base    fs.FS
	overlay map[string][]byte
	harness string
	deps    map[string]struct{}
}

func (r *recordingScriptFS) Open(name string) (fs.File, error) {
	clean := path.Clean(name)
	if clean == scriptHarnessEntry {
		return newMemScriptFile(clean, []byte(r.harness)), nil
	}
	if data, ok := r.overlay[clean]; ok {
		r.deps[clean] = struct{}{}
		return newMemScriptFile(clean, data), nil
	}
	if r.base == nil {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	f, err := r.base.Open(clean)
	if err != nil {
		return nil, err
	}
	if fi, serr := f.Stat(); serr == nil && !fi.IsDir() {
		r.deps[clean] = struct{}{}
	}
	return f, nil
}

type memScriptFile struct {
	name string
	data []byte
	r    *bytes.Reader
}

func newMemScriptFile(name string, data []byte) *memScriptFile {
	return &memScriptFile{name: name, data: data, r: bytes.NewReader(data)}
}

func (f *memScriptFile) Stat() (fs.FileInfo, error) {
	return memScriptFileInfo{f.name, int64(len(f.data))}, nil
}
func (f *memScriptFile) Read(p []byte) (int, error) { return f.r.Read(p) }
func (f *memScriptFile) Close() error               { return nil }

type memScriptFileInfo struct {
	name string
	size int64
}

func (fi memScriptFileInfo) Name() string       { return path.Base(fi.name) }
func (fi memScriptFileInfo) Size() int64        { return fi.size }
func (fi memScriptFileInfo) Mode() fs.FileMode  { return 0o444 }
func (fi memScriptFileInfo) ModTime() time.Time { return time.Time{} }
func (fi memScriptFileInfo) IsDir() bool        { return false }
func (fi memScriptFileInfo) Sys() any           { return nil }

// Path validation & normalization.

func normalizeScriptPath(raw string) (string, error) {
	if raw == "" || strings.ContainsRune(raw, '\\') || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", &loaderr.Error{
			File:    raw,
			Field:   "script.path",
			Problem: fmt.Sprintf("%v: %q must be a slash-separated project-relative .ts, .tsx, or .js file", ErrInvalidScriptPath, raw),
			Fix:     "set script.path to a relative path such as scripts/patrol.tsx",
			Err:     ErrInvalidScriptPath,
		}
	}
	if !fs.ValidPath(raw) || raw == "." || strings.Contains(raw, ":") {
		return "", &loaderr.Error{
			File:    raw,
			Field:   "script.path",
			Problem: fmt.Sprintf("%v: %q must be a slash-separated project-relative .ts, .tsx, or .js file", ErrInvalidScriptPath, raw),
			Fix:     "set script.path to a relative path such as scripts/patrol.tsx",
			Err:     ErrInvalidScriptPath,
		}
	}
	lower := strings.ToLower(raw)
	if strings.HasSuffix(lower, ".d.ts") {
		return "", &loaderr.Error{
			File:    raw,
			Field:   "script.path",
			Problem: fmt.Sprintf("%v: %q is a TypeScript declaration file, not an executable script", ErrInvalidScriptPath, raw),
			Fix:     "point script.path to a .ts, .tsx, or .js gameplay script",
			Err:     ErrInvalidScriptPath,
		}
	}
	ext := path.Ext(lower)
	switch ext {
	case ".ts", ".tsx", ".js":
	default:
		return "", &loaderr.Error{
			File:    raw,
			Field:   "script.path",
			Problem: fmt.Sprintf("%v: unsupported extension %q (want .ts, .tsx, or .js)", ErrInvalidScriptPath, ext),
			Fix:     "point script.path to a .ts, .tsx, or .js gameplay script",
			Err:     ErrInvalidScriptPath,
		}
	}
	base := path.Base(lower)
	if len(base) <= len(ext) || scriptBaseNameForbidden[base] {
		return "", &loaderr.Error{
			File:    raw,
			Field:   "script.path",
			Problem: fmt.Sprintf("%v: invalid script filename %q", ErrInvalidScriptPath, raw),
			Fix:     "set script.path to a relative path such as scripts/patrol.tsx",
			Err:     ErrInvalidScriptPath,
		}
	}
	return path.Clean(raw), nil
}

func cleanOverlayPath(relPath string) string {
	s := strings.TrimSpace(strings.ReplaceAll(relPath, "\\", "/"))
	s = strings.TrimPrefix(s, "./")
	if s == "" || s == "." {
		return ""
	}
	clean := path.Clean(s)
	if !fs.ValidPath(clean) || clean == "." {
		return ""
	}
	return clean
}

// Prop schema parsing and validation.

func parseScriptDescription(scriptPath string, raw any) (map[string]ScriptPropSpec, bool, scriptHooks, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false, scriptHooks{}, &loaderr.Error{
			File:    scriptPath,
			Problem: "script descriptor returned unexpected value",
			Fix:     "check script exports and save again",
		}
	}
	var hooks scriptHooks
	if hm, ok := m["hooks"].(map[string]any); ok {
		hooks.onSpawn, _ = hm["onSpawn"].(bool)
		hooks.onStep, _ = hm["onStep"].(bool)
		hooks.onEvent, _ = hm["onEvent"].(bool)
		hooks.onDestroy, _ = hm["onDestroy"].(bool)
		hooks.onSaveState, _ = hm["onSaveState"].(bool)
		hooks.onRestoreState, _ = hm["onRestoreState"].(bool)
	}
	rawProps, present := m["props"]
	if !present || rawProps == nil {
		return nil, false, hooks, nil
	}
	pm, ok := rawProps.(map[string]any)
	if !ok {
		return nil, false, hooks, &loaderr.Error{
			File:    scriptPath,
			Field:   "props",
			Problem: fmt.Sprintf("%v: exported props schema must be an object, got %T", ErrScriptPropValidation, rawProps),
			Fix:     "export props as a mapping of prop names to { type, default?, min?, max?, enum?, required?, doc? }",
			Err:     ErrScriptPropValidation,
		}
	}
	schema := make(map[string]ScriptPropSpec, len(pm))
	for _, key := range slices.Sorted(maps.Keys(pm)) {
		spec, err := parsePropSpec(scriptPath, key, pm[key])
		if err != nil {
			return nil, false, hooks, err
		}
		schema[key] = spec
	}
	return schema, true, hooks, nil
}

func parsePropSpec(scriptPath, name string, raw any) (ScriptPropSpec, error) {
	// Shorthand: export const props = { speed: "number" }
	if typeStr, ok := raw.(string); ok {
		normType, ok := normalizePropType(typeStr)
		if !ok {
			return ScriptPropSpec{}, &loaderr.Error{
				File:    scriptPath,
				Field:   "props." + name,
				Problem: fmt.Sprintf("%v: prop %q has unknown type %q", ErrScriptPropValidation, name, typeStr),
				Fix:     `use one of "boolean", "int", "number", "string", "array", or "object"`,
				Err:     ErrScriptPropValidation,
			}
		}
		return ScriptPropSpec{Type: normType}, nil
	}
	obj, ok := raw.(map[string]any)
	if !ok {
		return ScriptPropSpec{}, &loaderr.Error{
			File:    scriptPath,
			Field:   "props." + name,
			Problem: fmt.Sprintf("%v: prop %q schema must be an object or type name", ErrScriptPropValidation, name),
			Fix:     "describe each prop with { type, default?, min?, max?, enum?, required?, doc? }",
			Err:     ErrScriptPropValidation,
		}
	}
	typeStr, _ := obj["type"].(string)
	normType, ok := normalizePropType(typeStr)
	if !ok {
		return ScriptPropSpec{}, &loaderr.Error{
			File:    scriptPath,
			Field:   "props." + name + ".type",
			Problem: fmt.Sprintf("%v: prop %q has unknown or missing type %q", ErrScriptPropValidation, name, typeStr),
			Fix:     `set type to "boolean", "int", "number", "string", "array", or "object"`,
			Err:     ErrScriptPropValidation,
		}
	}
	spec := ScriptPropSpec{Type: normType}
	if req, ok := obj["required"].(bool); ok {
		spec.Required = req
	}
	if doc, ok := obj["doc"].(string); ok {
		spec.Doc = doc
	}
	if rawMin, has := obj["min"]; has && rawMin != nil {
		v, ok := asFiniteFloat64(rawMin)
		if !ok || (normType != "number" && normType != "int") {
			return ScriptPropSpec{}, &loaderr.Error{
				File:    scriptPath,
				Field:   "props." + name + ".min",
				Problem: fmt.Sprintf("%v: prop %q min requires a finite number on an int or number prop", ErrScriptPropValidation, name),
				Fix:     "set min to a finite number only on int/number props",
				Err:     ErrScriptPropValidation,
			}
		}
		spec.Min = &v
	}
	if rawMax, has := obj["max"]; has && rawMax != nil {
		v, ok := asFiniteFloat64(rawMax)
		if !ok || (normType != "number" && normType != "int") {
			return ScriptPropSpec{}, &loaderr.Error{
				File:    scriptPath,
				Field:   "props." + name + ".max",
				Problem: fmt.Sprintf("%v: prop %q max requires a finite number on an int or number prop", ErrScriptPropValidation, name),
				Fix:     "set max to a finite number only on int/number props",
				Err:     ErrScriptPropValidation,
			}
		}
		spec.Max = &v
	}
	if spec.Min != nil && spec.Max != nil && *spec.Min > *spec.Max {
		return ScriptPropSpec{}, &loaderr.Error{
			File:    scriptPath,
			Field:   "props." + name,
			Problem: fmt.Sprintf("%v: prop %q min (%v) exceeds max (%v)", ErrScriptPropValidation, name, *spec.Min, *spec.Max),
			Fix:     "make min <= max",
			Err:     ErrScriptPropValidation,
		}
	}
	if rawEnum, has := obj["enum"]; has && rawEnum != nil {
		if normType != "string" {
			return ScriptPropSpec{}, &loaderr.Error{
				File:    scriptPath,
				Field:   "props." + name + ".enum",
				Problem: fmt.Sprintf("%v: prop %q enum is only supported on string props", ErrScriptPropValidation, name),
				Fix:     "remove enum or set type to string",
				Err:     ErrScriptPropValidation,
			}
		}
		arr, ok := rawEnum.([]any)
		if !ok {
			return ScriptPropSpec{}, &loaderr.Error{
				File:    scriptPath,
				Field:   "props." + name + ".enum",
				Problem: fmt.Sprintf("%v: prop %q enum must be an array of strings", ErrScriptPropValidation, name),
				Fix:     "list allowed string values in enum",
				Err:     ErrScriptPropValidation,
			}
		}
		spec.Enum = make([]string, len(arr))
		for i, item := range arr {
			s, ok := item.(string)
			if !ok {
				return ScriptPropSpec{}, &loaderr.Error{
					File:    scriptPath,
					Field:   "props." + name + ".enum",
					Problem: fmt.Sprintf("%v: prop %q enum[%d] must be a string", ErrScriptPropValidation, name, i),
					Fix:     "use string values in enum",
					Err:     ErrScriptPropValidation,
				}
			}
			spec.Enum[i] = s
		}
	}
	if rawDef, has := obj["default"]; has && rawDef != nil {
		if err := validateRawPropValue(scriptPath, name+".default", rawDef, 0); err != nil {
			return ScriptPropSpec{}, err
		}
		normDef, err := coercePropValue(scriptPath, name, spec, rawDef)
		if err != nil {
			return ScriptPropSpec{}, err
		}
		spec.Default = normDef
	}
	return spec, nil
}

func normalizePropType(raw string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "bool", "boolean":
		return "boolean", true
	case "int", "integer":
		return "int", true
	case "number", "float":
		return "number", true
	case "string":
		return "string", true
	case "array":
		return "array", true
	case "object":
		return "object", true
	default:
		return "", false
	}
}

func validateAndResolveScriptProps(scriptPath string, schema map[string]ScriptPropSpec, hasSchema bool, props map[string]any) (map[string]any, error) {
	if err := validateRawPropMap(scriptPath, props); err != nil {
		return nil, err
	}
	if !hasSchema {
		if len(props) == 0 {
			return map[string]any{}, nil
		}
		return cloneScriptValueMap(props), nil
	}
	for _, k := range slices.Sorted(maps.Keys(props)) {
		if _, declared := schema[k]; !declared {
			return nil, &loaderr.Error{
				File:    scriptPath,
				Field:   "props." + k,
				Problem: fmt.Sprintf("%v: unknown prop %q (not declared by %s)", ErrScriptPropValidation, k, scriptPath),
				Fix:     "remove the unknown prop or declare it in the script's exported props schema",
				Err:     ErrScriptPropValidation,
			}
		}
	}
	out := make(map[string]any, len(schema))
	for _, k := range slices.Sorted(maps.Keys(schema)) {
		spec := schema[k]
		if v, present := props[k]; present {
			norm, err := coercePropValue(scriptPath, k, spec, v)
			if err != nil {
				return nil, err
			}
			out[k] = norm
			continue
		}
		if spec.Default != nil {
			out[k] = cloneScriptValue(spec.Default)
			continue
		}
		if spec.Required {
			return nil, &loaderr.Error{
				File:    scriptPath,
				Field:   "props." + k,
				Problem: fmt.Sprintf("%v: missing required prop %q", ErrScriptPropValidation, k),
				Fix:     fmt.Sprintf("provide props.%s in the scene object or set a default in %s", k, scriptPath),
				Err:     ErrScriptPropValidation,
			}
		}
	}
	return out, nil
}

func coercePropValue(scriptPath, name string, spec ScriptPropSpec, v any) (any, error) {
	switch spec.Type {
	case "boolean":
		b, ok := v.(bool)
		if !ok {
			return nil, propTypeError(scriptPath, name, "boolean", v)
		}
		return b, nil
	case "int":
		iv, ok := asExactInt64(v)
		if !ok {
			return nil, propTypeError(scriptPath, name, "int", v)
		}
		f := float64(iv)
		if spec.Min != nil && f < *spec.Min {
			return nil, propRangeError(scriptPath, name, fmt.Sprintf("%d is below min %v", iv, *spec.Min))
		}
		if spec.Max != nil && f > *spec.Max {
			return nil, propRangeError(scriptPath, name, fmt.Sprintf("%d exceeds max %v", iv, *spec.Max))
		}
		return iv, nil
	case "number":
		f, ok := asFiniteFloat64(v)
		if !ok {
			return nil, propTypeError(scriptPath, name, "number", v)
		}
		if spec.Min != nil && f < *spec.Min {
			return nil, propRangeError(scriptPath, name, fmt.Sprintf("%v is below min %v", f, *spec.Min))
		}
		if spec.Max != nil && f > *spec.Max {
			return nil, propRangeError(scriptPath, name, fmt.Sprintf("%v exceeds max %v", f, *spec.Max))
		}
		return f, nil
	case "string":
		s, ok := v.(string)
		if !ok {
			return nil, propTypeError(scriptPath, name, "string", v)
		}
		if len(spec.Enum) > 0 && !slices.Contains(spec.Enum, s) {
			return nil, &loaderr.Error{
				File:     scriptPath,
				Field:    "props." + name,
				Problem:  fmt.Sprintf("%v: prop %q value %q is not in enum %v", ErrScriptPropValidation, name, s, spec.Enum),
				Expected: strings.Join(spec.Enum, ", "),
				Fix:      "choose one of the allowed enum values",
				Err:      ErrScriptPropValidation,
			}
		}
		return s, nil
	case "array":
		arr, ok := normalizeArrayProp(v)
		if !ok {
			return nil, propTypeError(scriptPath, name, "array", v)
		}
		return arr, nil
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return nil, propTypeError(scriptPath, name, "object", v)
		}
		return cloneScriptValueMap(m), nil
	default:
		return nil, propTypeError(scriptPath, name, spec.Type, v)
	}
}

func normalizeArrayProp(v any) ([]any, bool) {
	switch xs := v.(type) {
	case []any:
		out := make([]any, len(xs))
		for i, elem := range xs {
			out[i] = cloneScriptValue(elem)
		}
		return out, true
	case []string:
		out := make([]any, len(xs))
		for i, elem := range xs {
			out[i] = elem
		}
		return out, true
	case []int:
		out := make([]any, len(xs))
		for i, elem := range xs {
			out[i] = elem
		}
		return out, true
	case []int64:
		out := make([]any, len(xs))
		for i, elem := range xs {
			out[i] = elem
		}
		return out, true
	case []float64:
		out := make([]any, len(xs))
		for i, elem := range xs {
			out[i] = elem
		}
		return out, true
	case []float32:
		out := make([]any, len(xs))
		for i, elem := range xs {
			out[i] = float64(elem)
		}
		return out, true
	case []bool:
		out := make([]any, len(xs))
		for i, elem := range xs {
			out[i] = elem
		}
		return out, true
	default:
		return nil, false
	}
}

func propTypeError(scriptPath, name, want string, got any) *loaderr.Error {
	return &loaderr.Error{
		File:     scriptPath,
		Field:    "props." + name,
		Problem:  fmt.Sprintf("%v: prop %q expects %s, got %T (%v)", ErrScriptPropValidation, name, want, got, got),
		Expected: want,
		Fix:      fmt.Sprintf("set props.%s to a %s value", name, want),
		Err:      ErrScriptPropValidation,
	}
}

func propRangeError(scriptPath, name, msg string) *loaderr.Error {
	return &loaderr.Error{
		File:    scriptPath,
		Field:   "props." + name,
		Problem: fmt.Sprintf("%v: prop %q: %s", ErrScriptPropValidation, name, msg),
		Fix:     fmt.Sprintf("set props.%s within the script schema bounds", name),
		Err:     ErrScriptPropValidation,
	}
}

func validateRawPropMap(scriptPath string, props map[string]any) error {
	for _, k := range slices.Sorted(maps.Keys(props)) {
		if err := validateRawPropValue(scriptPath, k, props[k], 0); err != nil {
			return err
		}
	}
	return nil
}

func validateRawPropValue(scriptPath, field string, v any, depth int) error {
	if depth > maxScriptPropDepth {
		return &loaderr.Error{
			File:    scriptPath,
			Field:   "props." + field,
			Problem: fmt.Sprintf("%v: prop %q exceeds max nesting depth (%d)", ErrScriptPropValidation, field, maxScriptPropDepth),
			Fix:     "flatten nested script props",
			Err:     ErrScriptPropValidation,
		}
	}
	switch x := v.(type) {
	case nil, bool, string,
		int, int8, int16, int32, int64,
		uint, uint8, uint16, uint32, uint64,
		[]string, []bool, []int, []int64:
		return nil
	case float64:
		if math.IsNaN(x) || math.IsInf(x, 0) {
			return propRangeError(scriptPath, field, fmt.Sprintf("must be finite, got %v", x))
		}
		return nil
	case float32:
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return propRangeError(scriptPath, field, fmt.Sprintf("must be finite, got %v", x))
		}
		return nil
	case []float64:
		for i, elem := range x {
			if math.IsNaN(elem) || math.IsInf(elem, 0) {
				return propRangeError(scriptPath, fmt.Sprintf("%s[%d]", field, i), fmt.Sprintf("must be finite, got %v", elem))
			}
		}
		return nil
	case []float32:
		for i, elem := range x {
			if math.IsNaN(float64(elem)) || math.IsInf(float64(elem), 0) {
				return propRangeError(scriptPath, fmt.Sprintf("%s[%d]", field, i), fmt.Sprintf("must be finite, got %v", elem))
			}
		}
		return nil
	case []any:
		for i, elem := range x {
			if err := validateRawPropValue(scriptPath, fmt.Sprintf("%s[%d]", field, i), elem, depth+1); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		for _, k := range slices.Sorted(maps.Keys(x)) {
			if err := validateRawPropValue(scriptPath, field+"."+k, x[k], depth+1); err != nil {
				return err
			}
		}
		return nil
	default:
		return propTypeError(scriptPath, field, "bool, number, string, array, object, or null", v)
	}
}

func asExactInt64(v any) (int64, bool) {
	switch n := v.(type) {
	case int:
		return int64(n), true
	case int8:
		return int64(n), true
	case int16:
		return int64(n), true
	case int32:
		return int64(n), true
	case int64:
		return n, true
	case uint:
		if uint64(n) > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case uint8:
		return int64(n), true
	case uint16:
		return int64(n), true
	case uint32:
		return int64(n), true
	case uint64:
		if n > math.MaxInt64 {
			return 0, false
		}
		return int64(n), true
	case float64:
		if math.IsNaN(n) || math.IsInf(n, 0) || math.Trunc(n) != n || n < -9223372036854775808 || n >= 9223372036854775808 {
			return 0, false
		}
		return int64(n), true
	case float32:
		f := float64(n)
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f || f < -9223372036854775808 || f >= 9223372036854775808 {
			return 0, false
		}
		return int64(f), true
	default:
		return 0, false
	}
}

func asFiniteFloat64(v any) (float64, bool) {
	var f float64
	switch n := v.(type) {
	case float64:
		f = n
	case float32:
		f = float64(n)
	case int:
		f = float64(n)
	case int8:
		f = float64(n)
	case int16:
		f = float64(n)
	case int32:
		f = float64(n)
	case int64:
		f = float64(n)
	case uint:
		f = float64(n)
	case uint8:
		f = float64(n)
	case uint16:
		f = float64(n)
	case uint32:
		f = float64(n)
	case uint64:
		f = float64(n)
	default:
		return 0, false
	}
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0, false
	}
	return f, true
}

func sanitizeStateJSON(scriptPath, rawJSON string) (any, error) {
	if len(rawJSON) > maxScriptStateSize {
		return nil, &loaderr.Error{
			File:    scriptPath,
			Problem: fmt.Sprintf("onSaveState snapshot exceeds maximum size (%d bytes)", maxScriptStateSize),
			Fix:     "keep hot-reload state snapshots compact",
		}
	}
	var decoded any
	if err := json.Unmarshal([]byte(rawJSON), &decoded); err != nil {
		return nil, &loaderr.Error{
			File:    scriptPath,
			Problem: fmt.Sprintf("onSaveState snapshot decode failed: %v", err),
			Fix:     "return JSON-serializable state from onSaveState",
			Err:     err,
		}
	}
	return decoded, nil
}

func sanitizeStateSnapshot(scriptPath string, raw any) (any, error) {
	if raw == nil {
		return nil, nil
	}
	data, err := json.Marshal(raw)
	if err != nil {
		return nil, &loaderr.Error{
			File:    scriptPath,
			Problem: fmt.Sprintf("onSaveState returned non-JSON-serializable value: %v", err),
			Fix:     "return plain JSON-serializable objects, arrays, strings, finite numbers, booleans, or null from onSaveState",
			Err:     err,
		}
	}
	return sanitizeStateJSON(scriptPath, string(data))
}

func sanitizeEventPayload(scriptPath, eventName string, payload any) (any, error) {
	if payload == nil {
		return nil, nil
	}
	if err := validateRawPropValue(scriptPath, "event."+eventName, payload, 0); err != nil {
		return nil, fmt.Errorf("game/script: emit %q payload must be JSON-serializable: %w", eventName, err)
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("game/script: emit %q payload is not JSON-serializable: %w", eventName, err)
	}
	if len(data) > maxScriptEventPayloadSize {
		return nil, fmt.Errorf("game/script: emit %q payload exceeds maximum size (%d bytes)", eventName, maxScriptEventPayloadSize)
	}
	var decoded any
	if err := json.Unmarshal(data, &decoded); err != nil {
		return nil, fmt.Errorf("game/script: emit %q payload decode failed: %w", eventName, err)
	}
	return decoded, nil
}

func cloneScriptValueMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneScriptValue(v)
	}
	return out
}

func cloneScriptValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneScriptValueMap(x)
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = cloneScriptValue(elem)
		}
		return out
	case []string:
		return slices.Clone(x)
	case []int:
		return slices.Clone(x)
	case []int64:
		return slices.Clone(x)
	case []float64:
		return slices.Clone(x)
	case []float32:
		return slices.Clone(x)
	case []bool:
		return slices.Clone(x)
	default:
		return v
	}
}

// Structured error conversion to *loaderr.Error.

func scriptCompileError(scriptPath string, err error) *loaderr.Error {
	if le, ok := loaderr.As(err); ok {
		cp := *le
		if cp.File == "" || cp.File == scriptHarnessEntry {
			cp.File = scriptPath
		}
		return &cp
	}
	var be *bundler.Error
	if errors.As(err, &be) {
		file := be.File
		if file == "" || file == scriptHarnessEntry {
			file = scriptPath
		}
		return &loaderr.Error{
			File:    file,
			Line:    be.Line,
			Column:  be.Column,
			Problem: be.Message,
			Fix:     "fix the syntax or import error and save again; the previous script version stays active until it compiles",
			Err:     err,
		}
	}
	return scriptLoadError(scriptPath, "compile", err)
}

func scriptLoadError(scriptPath, stage string, err error) *loaderr.Error {
	if err == nil {
		return nil
	}
	if le, ok := loaderr.As(err); ok {
		cp := *le
		if cp.File == "" || cp.File == scriptHarnessEntry {
			cp.File = scriptPath
		}
		return &cp
	}
	msg := strings.TrimSpace(err.Error())
	file, line, col := extractScriptLocation(scriptPath, msg)
	problem := msg
	if idx := strings.Index(problem, "; fix: "); idx >= 0 {
		problem = strings.TrimSpace(problem[:idx])
	}
	if strings.HasPrefix(problem, file+": ") {
		problem = strings.TrimPrefix(problem, file+": ")
	}
	if stage != "" && !strings.Contains(problem, stage) {
		problem = fmt.Sprintf("%s: %s", stage, problem)
	}
	return &loaderr.Error{
		File:    file,
		Line:    line,
		Column:  col,
		Problem: problem,
		Fix:     "fix the script error and save again; the previous working script stays active until fixed",
		Err:     err,
	}
}

func extractScriptLocation(defaultFile, msg string) (file string, line, col int) {
	file = defaultFile
	if m := jsStackLocationPattern.FindStringSubmatch(msg); len(m) == 4 {
		if m[1] != "" && m[1] != scriptHarnessEntry {
			file = m[1]
		}
		l, _ := strconv.Atoi(m[2])
		c, _ := strconv.Atoi(m[3])
		return file, l, c
	}
	if m := jsStackLineOnlyPattern.FindStringSubmatch(msg); len(m) == 3 {
		if m[1] != "" && m[1] != scriptHarnessEntry {
			file = m[1]
		}
		l, _ := strconv.Atoi(m[2])
		return file, l, 0
	}
	return file, 0, 0
}

// "game/script" host module callbacks.

func formatScriptEntity(worldID uint64, e entities.Entity) string {
	return fmt.Sprintf("w%d:entity:%d:%d", worldID, e.Index(), e.Generation())
}

func currentScriptSession(cx *core.Scope) (*scriptSession, error) {
	if cx == nil {
		return nil, errors.New("modding: game/script called outside a script scope")
	}
	sess := scriptSessionKey.Use(cx)
	if sess == nil || sess.host == nil {
		return nil, errors.New("modding: game/script called outside a ScriptHost")
	}
	if sess.closed || sess.host.closed {
		return nil, ErrScriptHostClosed
	}
	return sess, nil
}

func lookupScriptBinding(cx *core.Scope, entityKey string, allowMutate bool) (*scriptSession, *scriptBinding, error) {
	sess, err := currentScriptSession(cx)
	if err != nil {
		return nil, nil, err
	}
	if sess.phase == phaseLoad {
		return nil, nil, errors.New("game/script: entity API cannot be called during module load")
	}
	if entityKey == "" || entityKey != sess.currentEntityKey {
		return nil, nil, errors.New("game/script: script may only access its own bound entity")
	}
	b := sess.host.byEntityKey[entityKey]
	if b == nil || b.unbound || b.world == nil {
		return nil, nil, ErrScriptNotBound
	}
	if b.scriptPath != sess.scriptPath {
		return nil, nil, errors.New("game/script: script may only access entities bound to itself")
	}
	if allowMutate && sess.phase != phaseLive {
		return nil, nil, fmt.Errorf("game/script: world mutation is not allowed during %s", sess.phase)
	}
	return sess, b, nil
}

func jsScriptAlive(cx *core.Scope, entityKey string) (bool, error) {
	_, b, err := lookupScriptBinding(cx, entityKey, false)
	if err != nil {
		if errors.Is(err, ErrScriptNotBound) {
			return false, nil
		}
		return false, err
	}
	if b.world.Disposed() {
		return false, nil
	}
	return b.world.Alive(b.entity), nil
}

func jsScriptGetTransform(cx *core.Scope, entityKey string) (map[string]any, error) {
	_, b, err := lookupScriptBinding(cx, entityKey, false)
	if err != nil {
		return nil, err
	}
	if b.world.Disposed() || !b.world.Alive(b.entity) {
		return nil, nil
	}
	tr, ok := b.world.Hierarchy2D().Local(b.entity)
	if !ok {
		tr = entities.Transform2D{ScaleX: 1, ScaleY: 1}
	}
	return map[string]any{
		"x":        float64(tr.X),
		"y":        float64(tr.Y),
		"rotation": float64(tr.Rotation),
		"scaleX":   float64(tr.ScaleX),
		"scaleY":   float64(tr.ScaleY),
		"hidden":   tr.Hidden,
	}, nil
}

func jsScriptSetTransform(cx *core.Scope, entityKey string, patch map[string]any) error {
	_, b, err := lookupScriptBinding(cx, entityKey, true)
	if err != nil {
		return err
	}
	if b.world.Disposed() || !b.world.Alive(b.entity) {
		return nil
	}
	h2d := b.world.Hierarchy2D()
	tr, ok := h2d.Local(b.entity)
	if !ok {
		tr = entities.Transform2D{ScaleX: 1, ScaleY: 1}
	}
	if v, has := patch["x"]; has {
		f, ok := asFiniteFloat64(v)
		if !ok {
			return errors.New("game/script: setTransform x must be a finite number")
		}
		tr.X = float32(f)
	}
	if v, has := patch["y"]; has {
		f, ok := asFiniteFloat64(v)
		if !ok {
			return errors.New("game/script: setTransform y must be a finite number")
		}
		tr.Y = float32(f)
	}
	if v, has := patch["rotation"]; has {
		f, ok := asFiniteFloat64(v)
		if !ok {
			return errors.New("game/script: setTransform rotation must be a finite number")
		}
		tr.Rotation = float32(f)
	}
	if v, has := patch["scaleX"]; has {
		f, ok := asFiniteFloat64(v)
		if !ok {
			return errors.New("game/script: setTransform scaleX must be a finite number")
		}
		tr.ScaleX = float32(f)
	}
	if v, has := patch["scaleY"]; has {
		f, ok := asFiniteFloat64(v)
		if !ok {
			return errors.New("game/script: setTransform scaleY must be a finite number")
		}
		tr.ScaleY = float32(f)
	}
	if v, has := patch["hidden"]; has {
		hid, ok := v.(bool)
		if !ok {
			return errors.New("game/script: setTransform hidden must be a boolean")
		}
		tr.Hidden = hid
	}
	h2d.SetLocal(b.entity, tr)
	return nil
}

func jsScriptGetPosition(cx *core.Scope, entityKey string) (map[string]any, error) {
	_, b, err := lookupScriptBinding(cx, entityKey, false)
	if err != nil {
		return nil, err
	}
	if b.world.Disposed() || !b.world.Alive(b.entity) {
		return map[string]any{"x": 0.0, "y": 0.0}, nil
	}
	tr, _ := b.world.Hierarchy2D().Local(b.entity)
	return map[string]any{
		"x": float64(tr.X),
		"y": float64(tr.Y),
	}, nil
}

func jsScriptSetPosition(cx *core.Scope, entityKey string, x, y float64) error {
	_, b, err := lookupScriptBinding(cx, entityKey, true)
	if err != nil {
		return err
	}
	if math.IsNaN(x) || math.IsInf(x, 0) || math.IsNaN(y) || math.IsInf(y, 0) {
		return errors.New("game/script: setPosition coordinates must be finite numbers")
	}
	if b.world.Disposed() || !b.world.Alive(b.entity) {
		return nil
	}
	b.world.Hierarchy2D().SetPosition(b.entity, float32(x), float32(y))
	return nil
}

func jsScriptHasComponent(cx *core.Scope, entityKey, name string) (bool, error) {
	_, b, err := lookupScriptBinding(cx, entityKey, false)
	if err != nil {
		return false, err
	}
	if b.world.Disposed() || !b.world.Alive(b.entity) {
		return false, nil
	}
	return b.world.HasCodec(b.entity, name), nil
}

func jsScriptGetComponent(cx *core.Scope, entityKey, name string) (any, error) {
	_, b, err := lookupScriptBinding(cx, entityKey, false)
	if err != nil {
		return nil, err
	}
	if b.world.Disposed() || !b.world.Alive(b.entity) {
		return nil, nil
	}
	raw, ok, err := b.world.EncodeComponent(b.entity, name)
	if err != nil || !ok {
		return nil, err
	}
	var decoded any
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return nil, fmt.Errorf("game/script: decode component %q: %w", name, err)
	}
	return decoded, nil
}

func jsScriptSetComponent(cx *core.Scope, entityKey, name string, value any) error {
	_, b, err := lookupScriptBinding(cx, entityKey, true)
	if err != nil {
		return err
	}
	if b.world.Disposed() || !b.world.Alive(b.entity) {
		return nil
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("game/script: encode component %q: %w", name, err)
	}
	return b.world.DecodeComponent(b.entity, name, raw)
}

func jsScriptEmit(cx *core.Scope, entityKey, name string, payload any) error {
	sess, b, err := lookupScriptBinding(cx, entityKey, true)
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		return errors.New("game/script: emit requires a non-empty event name")
	}
	cleanPayload, err := sanitizeEventPayload(b.scriptPath, name, payload)
	if err != nil {
		return err
	}
	return sess.host.dispatchScriptEvent(ScriptEvent{
		Entity:     b.entity,
		ObjectID:   b.objectID,
		ScriptPath: b.scriptPath,
		Name:       name,
		Payload:    cleanPayload,
	}, nil)
}

func jsScriptLog(cx *core.Scope, entityKey string, args ...any) error {
	sess, b, err := lookupScriptBinding(cx, entityKey, false)
	if err != nil {
		return err
	}
	parts := make([]string, len(args))
	for i, arg := range args {
		if arg == nil {
			parts[i] = "null"
		} else {
			parts[i] = fmt.Sprint(arg)
		}
	}
	entry := ScriptLogEntry{
		Entity:     b.entity,
		ObjectID:   b.objectID,
		ScriptPath: b.scriptPath,
		Message:    strings.Join(parts, " "),
		At:         sess.host.cx.Now(),
	}
	maxLogs := sess.host.maxLogs()
	if len(sess.host.logs) >= maxLogs {
		copy(sess.host.logs, sess.host.logs[1:])
		sess.host.logs[len(sess.host.logs)-1] = entry
	} else {
		sess.host.logs = append(sess.host.logs, entry)
	}
	if sess.host.opts.OnLog != nil {
		sess.host.opts.OnLog(entry)
	}
	return nil
}

func jsScriptDestroy(cx *core.Scope, entityKey string) error {
	sess, b, err := lookupScriptBinding(cx, entityKey, true)
	if err != nil {
		return err
	}
	if b.world != nil && !b.world.Disposed() && b.world.Alive(b.entity) {
		b.world.Destroy(b.entity)
	}
	sess.host.removeBinding(b, true)
	return nil
}

// ScriptAPIDTS is the TypeScript declaration text for authoring gameplay scripts (.ts/.tsx/.js).
const ScriptAPIDTS = `// TypeScript declarations for NSGo Game gameplay scripts.

export type ScriptPropType = "boolean" | "int" | "number" | "string" | "array" | "object";

export interface ScriptPropSpec {
  type: ScriptPropType;
  default?: unknown;
  required?: boolean;
  min?: number;
  max?: number;
  enum?: string[];
  doc?: string;
}

export type ScriptPropSchema = Record<string, ScriptPropType | ScriptPropSpec>;

export interface Transform2D {
  x: number;
  y: number;
  rotation: number;
  scaleX: number;
  scaleY: number;
  hidden: boolean;
}

export interface ScriptContext<P = Record<string, any>, S = Record<string, any>> {
  readonly entity: string;
  readonly objectId: string;
  readonly layer: string;
  readonly props: P;
  state: S;
  alive(): boolean;
  getTransform(): Transform2D | null;
  setTransform(patch: Partial<Transform2D>): void;
  getPosition(): { x: number; y: number };
  setPosition(x: number, y: number): void;
  getComponent(name: string): unknown;
  setComponent(name: string, value: unknown): void;
  hasComponent(name: string): boolean;
  emit(name: string, payload?: unknown): void;
  log(...args: unknown[]): void;
  destroy(): void;
}
`

// WriteScriptAPIDTS writes [ScriptAPIDTS] to dstPath for TypeScript editor/typechecker support.
func WriteScriptAPIDTS(dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dstPath, []byte(ScriptAPIDTS), 0o644)
}

var _ io.Closer = (*memScriptFile)(nil)
