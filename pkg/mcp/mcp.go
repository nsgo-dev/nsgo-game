//go:build !release

package mcp

import (
	"bytes"
	"context"
	"encoding"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/automation"
	"github.com/nsgo-dev/nsgo/core"
)

type compTypeKey any

type compTypeTag[T any] struct{}

func compTypeKeyOf[T any]() compTypeKey {
	return compTypeTag[T]{}
}

type componentEntry struct {
	name    string
	typeKey compTypeKey
	has     func(w *entities.World, e entities.Entity) bool
	read    func(w *entities.World, e entities.Entity) (any, bool, error)
	write   func(w *entities.World, e entities.Entity, raw json.RawMessage, replace bool) error
	remove  func(w *entities.World, e entities.Entity) (bool, error)
}

// Bridge exposes a running game's subsystems to nsgo mcp via automation.Register.
//
// Create a Bridge with New or Attach, optionally register additional component inspectors, editors or prefabs, and attach it to a core.Scope on the engine goroutine. Disposing the scope or calling Detach unregisters every tool automatically.
type Bridge struct {
	cfg Config
	sub *core.Scope

	components    map[string]componentEntry
	compOrder     []string
	compByType    map[compTypeKey]string
	pointerButton core.MouseButton

	prefabs     map[string]prefabEntry
	prefabOrder []string

	customAssets        *assetRegistry
	stateCaptures       *stateCaptureStore
	screenshotBaselines *screenshotBaselineStore
	logBuf              *LogBuffer
	movieSess           *gamedebug.MovieSession
	movieRelDir         string
	profileMu           sync.Mutex
	profileCancel       context.CancelFunc
	profileDone         chan struct{}
	lastSeed            uint64
	hasLastSeed         bool
	camOverride         cameraOverrideState

	extraMu        sync.RWMutex
	extraTools     []automation.Tool
	extraToolNames map[string]struct{}
}

// New constructs a Bridge for cfg without registering its tools yet.
// Call Bridge.Attach on the engine goroutine to register its tools on a core.Scope.
func New(cfg Config) *Bridge {
	if len(cfg.NamedScenes) > 0 {
		copied := make(map[string]*scene.Scene, len(cfg.NamedScenes))
		for k, v := range cfg.NamedScenes {
			copied[k] = v
		}
		cfg.NamedScenes = copied
	}
	b := &Bridge{
		cfg:                 cfg,
		stateCaptures:       newStateCaptureStore(),
		screenshotBaselines: newScreenshotBaselineStore(),
	}
	b.initPrefabs(cfg.Prefabs)
	b.cfg.Prefabs = nil
	b.initLog()
	return b
}

// Attach constructs a Bridge for cfg and registers its tools on cx until cx is disposed.
// Call it on the engine goroutine.
func Attach(cx *core.Scope, cfg Config) (*Bridge, error) {
	b := New(cfg)
	if err := b.Attach(cx); err != nil {
		return nil, err
	}
	return b, nil
}

// Attach registers all of b's tools on a child scope of cx via automation.Register.
// If any registration fails, all tools registered by this call are cleaned up before returning the error.
// Call Attach on the engine goroutine.
func (b *Bridge) Attach(cx *core.Scope) error {
	if b == nil {
		return ErrNilBridge
	}
	if cx == nil || cx.Disposed() {
		return errors.New("mcp: attach needs a live scope")
	}
	if b.Attached() {
		return ErrAlreadyAttached
	}
	var sub *core.Scope
	cx.Run(func() {
		sub = cx.Child()
	})
	if sub == nil {
		return errors.New("mcp: failed to create child scope")
	}
	for _, tool := range b.Tools() {
		if err := automation.Register(sub, tool); err != nil {
			sub.Dispose()
			return err
		}
	}
	unregisterWeb := b.attachWebBridge(sub)
	restoreLog := b.attachDefaultLogger()
	b.sub = sub
	sub.Run(func() {
		sub.Cleanup(func() {
			b.stopProfileOnCleanup()
			b.stopMovieOnCleanup()
			b.clearCameraOverride()
			restoreLog()
			unregisterWeb()
			if b.sub == sub {
				b.sub = nil
			}
		})
	})
	return nil
}

// Detach unregisters all tools registered by b on its attached scope.
// Calling Detach when b is nil or not attached is a no-op.
func (b *Bridge) Detach() {
	if b == nil || b.sub == nil {
		return
	}
	b.stopProfileOnCleanup()
	b.clearCameraOverride()
	sub := b.sub
	b.sub = nil
	b.pointerButton = core.MouseButtonNone
	if !sub.Disposed() {
		sub.Dispose()
	}
}

// Attached reports whether b is currently attached to a live scope.
func (b *Bridge) Attached() bool {
	return b != nil && b.sub != nil && !b.sub.Disposed()
}

// SetWorld replaces the static World configured on b.
// If Config.WorldFunc is set and returns a non-nil world, WorldFunc continues to take precedence.
func (b *Bridge) SetWorld(w *entities.World) {
	if b == nil {
		return
	}
	b.cfg.World = w
}

// SetScene replaces the static standalone Scene configured on b.
// If Config.Scenes has an active scene or Config.SceneFunc returns a non-nil scene, those take precedence.
func (b *Bridge) SetScene(s *scene.Scene) {
	if b == nil {
		return
	}
	b.cfg.Scene = s
}

// SetActions replaces the static Actions configured on b.
// If Config.ActionsFunc is set and returns a non-nil *input.Actions, ActionsFunc continues to take precedence.
func (b *Bridge) SetActions(a *input.Actions) {
	if b == nil {
		return
	}
	b.cfg.Actions = a
}

// SetViewport replaces the static Viewport configured on b.
// If Config.ViewportFunc is set and returns a viewport with positive dimensions, ViewportFunc continues to take precedence.
func (b *Bridge) SetViewport(vp *screen.Viewport) {
	if b == nil {
		return
	}
	b.cfg.Viewport = vp
}

// SetConsole replaces the static debug Console configured on b. If Config.ConsoleFunc is set and returns a non-nil console, ConsoleFunc continues to take precedence.
func (b *Bridge) SetConsole(c *gamedebug.Console) {
	if b == nil {
		return
	}
	b.cfg.Console = c
}

// SetVars replaces the static flow.Vars store configured on b. If Config.VarsFunc is set and returns a non-nil store, VarsFunc continues to take precedence.
func (b *Bridge) SetVars(v *flow.Vars) {
	if b == nil {
		return
	}
	b.cfg.Vars = v
}

// ScreenshotDir returns the configured screenshot root directory, or "" when unset.
func (b *Bridge) ScreenshotDir() string {
	if b == nil {
		return ""
	}
	return b.cfg.ScreenshotDir
}

// Viewport returns the bridge's active screen.Viewport and whether one is configured.
func (b *Bridge) Viewport() (screen.Viewport, bool) {
	return b.activeViewport()
}

// ViewSize returns the bridge's current view size in points from Config.ViewSizeFunc, the attached window, or the configured viewport.
func (b *Bridge) ViewSize() core.Size {
	vp, hasVP := b.activeViewport()
	return b.activeViewSize(vp, hasVP)
}

// RegisterTool registers one additional automation.Tool on b.
// Optional extension packages (such as pkg/mcp/mcp3d and pkg/mcp/mcpui) use this to attach tools onto an existing Bridge without coupling pkg/mcp to their dependencies.
// When b is already attached to a live scope, the tool is also registered immediately on that scope; call RegisterTool on the engine goroutine.
func (b *Bridge) RegisterTool(tool automation.Tool) error {
	return b.RegisterTools(tool)
}

// RegisterTools validates and registers one or more additional automation.Tool definitions on b.
// All tools in the batch are validated for non-empty unique names and handlers before any tool is added.
// When b is already attached to a live scope, each tool is also registered immediately on that scope; call RegisterTools on the engine goroutine.
func (b *Bridge) RegisterTools(tools ...automation.Tool) error {
	if b == nil {
		return ErrNilBridge
	}
	if len(tools) == 0 {
		return nil
	}
	b.extraMu.Lock()
	defer b.extraMu.Unlock()

	existing := make(map[string]struct{}, len(b.extraTools)+64)
	for _, t := range b.builtinTools() {
		existing[t.Name] = struct{}{}
	}
	for name := range b.extraToolNames {
		existing[name] = struct{}{}
	}
	batch := make(map[string]struct{}, len(tools))
	for _, tool := range tools {
		if strings.TrimSpace(tool.Name) == "" {
			return ErrEmptyToolName
		}
		if tool.Handler == nil && tool.Start == nil {
			return fmt.Errorf("mcp: tool %q has no handler", tool.Name)
		}
		if _, dup := existing[tool.Name]; dup {
			return fmt.Errorf("mcp: tool %q: %w", tool.Name, ErrDuplicateTool)
		}
		if _, dup := batch[tool.Name]; dup {
			return fmt.Errorf("mcp: tool %q: %w", tool.Name, ErrDuplicateTool)
		}
		batch[tool.Name] = struct{}{}
	}
	if b.Attached() {
		var batchSub *core.Scope
		b.sub.Run(func() {
			batchSub = b.sub.Child()
		})
		if batchSub == nil {
			return errors.New("mcp: failed to create tool registration scope")
		}
		for _, tool := range tools {
			if err := automation.Register(batchSub, tool); err != nil {
				batchSub.Dispose()
				return err
			}
		}
	}
	if b.extraToolNames == nil {
		b.extraToolNames = make(map[string]struct{}, len(tools))
	}
	for _, tool := range tools {
		b.extraToolNames[tool.Name] = struct{}{}
		b.extraTools = append(b.extraTools, tool)
	}
	return nil
}

func (b *Bridge) builtinTools() []automation.Tool {
	var out []automation.Tool
	out = append(out, b.inspectTools()...)
	out = append(out, b.stateDumpTools()...)
	out = append(out, b.loopTools()...)
	out = append(out, b.inputTools()...)
	out = append(out, b.consoleTools()...)
	out = append(out, b.varsTools()...)
	out = append(out, b.editTools()...)
	out = append(out, b.replayTools()...)
	out = append(out, b.perfTools()...)
	out = append(out, b.aiNetTools()...)
	out = append(out, b.profileTools()...)
	out = append(out, b.soundTools()...)
	out = append(out, b.assetTools()...)
	out = append(out, b.screenshotTools()...)
	out = append(out, b.logTools()...)
	out = append(out, b.vlogTools()...)
	out = append(out, b.movieTools()...)
	out = append(out, b.pickingTools()...)
	out = append(out, b.cameraOverrideTools()...)
	return out
}

// Tools returns the full set of automation.Tool definitions owned by b, assembled from each built-in tool group and any extension tools registered with RegisterTool or RegisterTools.
func (b *Bridge) Tools() []automation.Tool {
	if b == nil {
		return nil
	}
	out := b.builtinTools()
	b.extraMu.RLock()
	out = append(out, b.extraTools...)
	b.extraMu.RUnlock()
	return out
}

// CallTool invokes one tool registered on b by name with JSON object arguments
// and returns its JSON-encoded result. Call it on the engine goroutine.
func (b *Bridge) CallTool(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, error) {
	if b == nil {
		return nil, ErrNilBridge
	}
	if ctx == nil {
		ctx = context.Background()
	}
	if len(bytes.TrimSpace(args)) == 0 {
		args = json.RawMessage(`{}`)
	}
	for _, tool := range b.Tools() {
		if tool.Name == name {
			switch {
			case tool.Handler != nil:
				val, err := tool.Handler(ctx, args)
				if err != nil {
					return nil, err
				}
				return encodeValue(val)
			case tool.Start != nil:
				type replyRes struct {
					val any
					err error
				}
				ch := make(chan replyRes, 1)
				tool.Start(ctx, args, func(val any, err error) {
					select {
					case ch <- replyRes{val: val, err: err}:
					default:
					}
				})
				select {
				case r := <-ch:
					if r.err != nil {
						return nil, r.err
					}
					return encodeValue(r.val)
				case <-ctx.Done():
					if tool.Name == ToolProfileCPU {
						b.stopProfileOnCleanup()
					}
					return nil, ctx.Err()
				}
			default:
				return nil, fmt.Errorf("mcp: tool %q has no handler", name)
			}
		}
	}
	return nil, fmt.Errorf("mcp: unknown tool %q", name)
}

// RegisterComponent registers a typed component inspector for component type T under name on b.
//
// Use this to expose runtime components that are not registered with entities.RegisterCodec on the World, or to override how a component is named or inspected.
func RegisterComponent[T any](b *Bridge, name string) error {
	if b == nil {
		return ErrNilBridge
	}
	if name == "" {
		return ErrEmptyComponentName
	}
	if _, dup := b.components[name]; dup {
		return fmt.Errorf("mcp: component %q: %w", name, ErrDuplicateComponent)
	}
	k := compTypeKeyOf[T]()
	if b.components == nil {
		b.components = make(map[string]componentEntry)
		b.compByType = make(map[compTypeKey]string)
	}
	b.components[name] = componentEntry{
		name:    name,
		typeKey: k,
		has: func(w *entities.World, e entities.Entity) bool {
			return entities.Has[T](w, e)
		},
		read: func(w *entities.World, e entities.Entity) (any, bool, error) {
			v, ok := entities.Get[T](w, e)
			if !ok {
				return nil, false, nil
			}
			return *v, true, nil
		},
	}
	b.compOrder = append(b.compOrder, name)
	slices.Sort(b.compOrder)
	b.compByType[k] = name
	return nil
}

// RegisterComponentFunc registers a custom component reader under name on b.
// read returns (value, true, nil) when entity e carries the component, (nil, false, nil) when absent, or an error.
func RegisterComponentFunc(b *Bridge, name string, read func(w *entities.World, e entities.Entity) (any, bool, error)) error {
	if b == nil {
		return ErrNilBridge
	}
	if name == "" {
		return ErrEmptyComponentName
	}
	if read == nil {
		return errors.New("mcp: nil component reader")
	}
	if _, dup := b.components[name]; dup {
		return fmt.Errorf("mcp: component %q: %w", name, ErrDuplicateComponent)
	}
	if b.components == nil {
		b.components = make(map[string]componentEntry)
		b.compByType = make(map[compTypeKey]string)
	}
	b.components[name] = componentEntry{
		name: name,
		read: read,
	}
	b.compOrder = append(b.compOrder, name)
	slices.Sort(b.compOrder)
	return nil
}

func (b *Bridge) activeWorld() *entities.World {
	if b == nil {
		return nil
	}
	if b.cfg.WorldFunc != nil {
		if w := b.cfg.WorldFunc(); w != nil {
			return w
		}
	}
	return b.cfg.World
}

func (b *Bridge) standaloneScene() *scene.Scene {
	if b == nil {
		return nil
	}
	if b.cfg.SceneFunc != nil {
		if s := b.cfg.SceneFunc(); s != nil {
			return s
		}
	}
	return b.cfg.Scene
}

func (b *Bridge) gameCamera2D() *tilemap.Camera {
	if b == nil {
		return nil
	}
	if b.cfg.CameraFunc != nil {
		if c := b.cfg.CameraFunc(); c != nil {
			return c
		}
	}
	if b.cfg.Camera != nil {
		return b.cfg.Camera
	}
	if sc := b.currentActiveScene(); sc != nil {
		return sc.Camera
	}
	return nil
}

func (b *Bridge) gameCamera3D() *scene3d.Camera {
	if b == nil {
		return nil
	}
	if b.cfg.Camera3DFunc != nil {
		if c := b.cfg.Camera3DFunc(); c != nil {
			return c
		}
	}
	return b.cfg.Camera3D
}

func (b *Bridge) activeScene3D() *scene3d.Scene {
	if b == nil {
		return nil
	}
	if b.cfg.Scene3DFunc != nil {
		if s := b.cfg.Scene3DFunc(); s != nil {
			return s
		}
	}
	return b.cfg.Scene3D
}

// decodeArgs strictly decodes a JSON object argument payload into T, refusing unknown fields and trailing data.
func decodeArgs[T any](raw json.RawMessage) (T, error) {
	var zero T
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return zero, nil
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&zero); err != nil {
		return zero, fmt.Errorf("mcp: invalid arguments: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return zero, errors.New("mcp: invalid arguments: unexpected trailing data")
	}
	return zero, nil
}

const maxEncodeDepth = 32

var (
	jsonMarshalerType = reflect.TypeFor[json.Marshaler]()
	textMarshalerType = reflect.TypeFor[encoding.TextMarshaler]()
)

// encodeValue converts a Go component value to a JSON-safe json.RawMessage.
// It uses encoding/json directly on the fast path, and falls back to a safe reflection sanitizer when encoding/json fails (for example on NaN/Inf floats, callback fields, channels, or cyclic pointers).
func encodeValue(v any) (json.RawMessage, error) {
	if raw, ok := v.(json.RawMessage); ok {
		if len(raw) == 0 {
			return json.RawMessage("null"), nil
		}
		if json.Valid(raw) {
			return bytes.Clone(raw), nil
		}
		return nil, errors.New("mcp: component returned invalid JSON")
	}
	if b, err := json.Marshal(v); err == nil {
		return json.RawMessage(b), nil
	}
	seen := make(map[visitKey]bool)
	sanitized := sanitizeValue(reflect.ValueOf(v), 0, seen)
	b, err := json.Marshal(sanitized)
	if err != nil {
		return nil, fmt.Errorf("mcp: encode component value: %w", err)
	}
	return json.RawMessage(b), nil
}

type visitKey struct {
	ptr uintptr
	typ reflect.Type
}

func sanitizeValue(rv reflect.Value, depth int, seen map[visitKey]bool) any {
	if !rv.IsValid() {
		return nil
	}
	if depth >= maxEncodeDepth {
		return "<max-depth>"
	}
	// Honor custom marshalers when they succeed cleanly.
	if rv.CanInterface() {
		t := rv.Type()
		if t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType) {
			if b, err := json.Marshal(rv.Interface()); err == nil {
				return json.RawMessage(b)
			}
		}
	}

	switch rv.Kind() {
	case reflect.Bool:
		return rv.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return rv.Int()
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return rv.Uint()
	case reflect.Float32, reflect.Float64:
		f := rv.Float()
		switch {
		case math.IsNaN(f):
			return "NaN"
		case math.IsInf(f, 1):
			return "+Inf"
		case math.IsInf(f, -1):
			return "-Inf"
		default:
			return f
		}
	case reflect.Complex64, reflect.Complex128:
		c := rv.Complex()
		return fmt.Sprintf("(%v+%vi)", real(c), imag(c))
	case reflect.String:
		return rv.String()
	case reflect.Interface:
		if rv.IsNil() {
			return nil
		}
		return sanitizeValue(rv.Elem(), depth+1, seen)
	case reflect.Pointer:
		if rv.IsNil() {
			return nil
		}
		key := visitKey{ptr: rv.Pointer(), typ: rv.Type()}
		if seen[key] {
			return "<cycle>"
		}
		seen[key] = true
		defer delete(seen, key)
		return sanitizeValue(rv.Elem(), depth+1, seen)
	case reflect.Slice:
		if rv.IsNil() {
			return nil
		}
		if rv.Type().Elem().Kind() == reflect.Uint8 {
			if b, err := json.Marshal(rv.Bytes()); err == nil {
				return json.RawMessage(b)
			}
		}
		key := visitKey{ptr: rv.Pointer(), typ: rv.Type()}
		if rv.Len() > 0 {
			if seen[key] {
				return "<cycle>"
			}
			seen[key] = true
			defer delete(seen, key)
		}
		out := make([]any, rv.Len())
		for i := range rv.Len() {
			out[i] = sanitizeValue(rv.Index(i), depth+1, seen)
		}
		return out
	case reflect.Array:
		out := make([]any, rv.Len())
		for i := range rv.Len() {
			out[i] = sanitizeValue(rv.Index(i), depth+1, seen)
		}
		return out
	case reflect.Map:
		if rv.IsNil() {
			return nil
		}
		key := visitKey{ptr: rv.Pointer(), typ: rv.Type()}
		if seen[key] {
			return "<cycle>"
		}
		seen[key] = true
		defer delete(seen, key)
		out := make(map[string]any, rv.Len())
		iter := rv.MapRange()
		for iter.Next() {
			k := formatMapKey(iter.Key())
			out[k] = sanitizeValue(iter.Value(), depth+1, seen)
		}
		return out
	case reflect.Struct:
		out := make(map[string]any)
		collectStructFields(out, rv, depth, seen)
		return out
	case reflect.Func:
		if rv.IsNil() {
			return nil
		}
		return "<func>"
	case reflect.Chan:
		if rv.IsNil() {
			return nil
		}
		return "<chan>"
	case reflect.UnsafePointer:
		return fmt.Sprintf("0x%x", rv.Pointer())
	default:
		return fmt.Sprintf("<%s>", rv.Kind())
	}
}

func collectStructFields(dst map[string]any, rv reflect.Value, depth int, seen map[visitKey]bool) {
	rt := rv.Type()
	for i := range rt.NumField() {
		sf := rt.Field(i)
		if !sf.IsExported() {
			continue
		}
		name, omitempty, skip := parseJSONTag(sf)
		if skip {
			continue
		}
		fv := rv.Field(i)
		// Flatten anonymous embedded structs when no explicit JSON tag name is given.
		if sf.Anonymous && sf.Tag.Get("json") == "" {
			embedded := fv
			if embedded.Kind() == reflect.Pointer {
				if embedded.IsNil() {
					continue
				}
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct {
				collectStructFields(dst, embedded, depth+1, seen)
				continue
			}
		}
		if omitempty && isJSONEmpty(fv) {
			continue
		}
		dst[name] = sanitizeValue(fv, depth+1, seen)
	}
}

func parseJSONTag(sf reflect.StructField) (name string, omitempty, skip bool) {
	tag := sf.Tag.Get("json")
	if tag == "-" {
		return "", false, true
	}
	if tag == "" {
		return sf.Name, false, false
	}
	parts := strings.Split(tag, ",")
	name = parts[0]
	if name == "" {
		name = sf.Name
	}
	for _, opt := range parts[1:] {
		if opt == "omitempty" || opt == "omitzero" {
			omitempty = true
		}
	}
	return name, omitempty, false
}

func isJSONEmpty(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer, reflect.Func, reflect.Chan:
		return v.IsNil()
	default:
		return v.IsZero()
	}
}

func formatMapKey(k reflect.Value) string {
	switch k.Kind() {
	case reflect.String:
		return k.String()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return strconv.FormatInt(k.Int(), 10)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return strconv.FormatUint(k.Uint(), 10)
	default:
		if k.CanInterface() {
			if tm, ok := k.Interface().(encoding.TextMarshaler); ok {
				if b, err := tm.MarshalText(); err == nil {
					return string(b)
				}
			}
			return fmt.Sprint(k.Interface())
		}
		return k.String()
	}
}
