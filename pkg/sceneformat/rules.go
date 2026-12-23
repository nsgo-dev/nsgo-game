package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// GameTargetID is the reserved built-in connection target for game-wide actions:
	// vars.set, vars.add, sound.play, scene.change, and save.slot.
	GameTargetID = "game"
	// SceneHandlerSet is the built-in handler namespace available on every scene object:
	// scene.destroy, scene.spawn, scene.set, scene.show, scene.hide, and scene.emit.
	SceneHandlerSet = "scene"
)

// defaultSceneTransitionDuration is used by SceneTransition and SceneManagerChanger when no positive duration is supplied.
const defaultSceneTransitionDuration = 300 * time.Millisecond

// sceneTransitionNames lists every named transition accepted by the built-in game target's scene.change handler.
var sceneTransitionNames = []string{
	"",
	"none",
	"fade",
	"crossfade",
	"fade_black",
	"fade_white",
	"wipe_left",
	"wipe_right",
	"wipe_up",
	"wipe_down",
}

// RuleContext supplies the values and functions that connection When expressions (ConnectionDoc.When)
// and expression-valued connection arguments read, plus the optional flow.Vars store mutated by
// the built-in game target's vars.set and vars.add handlers.
//
// A game hands it to Signals.SetRuleContext (or ConnectWith) and may mutate the maps or Vars store
// between events: Signals reads them each time an event fires.
type RuleContext struct {
	// Numbers are numeric values readable by expressions such as "score >= 10".
	Numbers map[string]float64
	// Strings are string values readable by expressions such as `mode == "combat"`.
	Strings map[string]string
	// Bools are boolean values readable by expressions such as "has_key".
	Bools map[string]bool
	// Vars is an optional flow.Vars store whose declared global variables (and per-object self.*
	// variables) are readable by expressions and writable by the game target's vars.set and vars.add handlers.
	Vars *flow.Vars
	// Funcs supplies optional custom functions callable from expressions (such as has_item("key")).
	Funcs map[string]expr.Func
}

// GameActions supplies the host callbacks for the built-in "game" target's handlers
// (sound.play, scene.change, save.slot) and optional BuiltScene/Resolver overrides for scene.* handlers.
// Attach it with Signals.SetGameActions or ConnectOptions.Game.
type GameActions struct {
	// PlaySound plays the sound resource or cue named by path (game target: sound.play).
	PlaySound func(path string) error
	// ChangeScene switches to the scene at path with the optional named transition
	// (game target: scene.change). Use SceneManagerChanger to wire a *scene.Manager directly.
	ChangeScene func(path, transition string) error
	// SaveSlot persists the game's current state to the named save slot (game target: save.slot).
	// Use SaveVarsSlot to snapshot a *flow.Vars directly into a *save.Store.
	SaveSlot func(name string) error
	// BuiltScene is the live BuiltScene acted on by built-in scene.* handlers (destroy, spawn, set,
	// show, hide). When nil, handlers fall back to Call.Context when it is a *BuiltScene or implements
	// BuiltSceneProvider.
	BuiltScene *BuiltScene
	// Resolver loads scene files and assets for scene.spawn. When nil, handlers fall back to the
	// AssetResolver passed to Build when BuiltScene was constructed.
	Resolver AssetResolver
}

// ConnectOptions configures variable/function type checking and built-in game action hooks
// for ConnectWith and ValidateConnectionsWith.
type ConnectOptions struct {
	// Vars supplies the live flow.Vars store for reading/writing game variables and for load-time
	// type checking of When conditions, expression-valued Args, and vars.set/vars.add.
	Vars *flow.Vars
	// VarsDoc optionally supplies variable declarations for static checking when no live flow.Vars
	// exists yet (such as in ParseWith or assetcheck). Ignored when Vars != nil.
	VarsDoc *flow.VarsDoc
	// Funcs supplies custom functions callable from When conditions and expression-valued Args.
	Funcs map[string]expr.Func
	// Game supplies runtime hooks for the built-in "game" target and scene.* handlers.
	Game GameActions
}

// ruleEventContext carries per-dispatch event metadata exposed to expressions.
type ruleEventContext struct {
	sourceID string
	targetID string
	payload  any
}

// builtinHandlerFunc executes a built-in scene.* or game handler and reports any runtime error.
type builtinHandlerFunc func(Call) error

// whenExpr is a parsed When expression, optionally pre-compiled when variable types were known at Connect/Parse time.
type whenExpr struct {
	src      string
	compiled *expr.Expr
}

// argExpr is a connection argument whose value is a pkg/expr expression evaluated when the connection fires.
type argExpr struct {
	src      string
	compiled *expr.Expr
	kind     FieldKind // FieldBool, FieldInt, FieldFloat, or 0 for dynamic scalar
	param    *Field    // optional bounds/check for numeric params
}

// varSchema holds declared variable metadata (from either *flow.Vars or *flow.VarsDoc) for static validation.
type varSchema struct {
	decls map[string]flow.VarDecl
	kinds map[string]expr.Kind
}

func makeVarSchema(vars *flow.Vars, doc *flow.VarsDoc) *varSchema {
	var decls []flow.VarDecl
	if vars != nil {
		decls = vars.Decls()
	} else if doc != nil {
		decls = doc.Vars
	} else {
		return nil
	}
	vs := &varSchema{
		decls: make(map[string]flow.VarDecl, len(decls)),
		kinds: make(map[string]expr.Kind, len(decls)+4),
	}
	addEventContextVarKinds(vs.kinds)
	for _, d := range decls {
		name := strings.TrimPrefix(d.Name, "$")
		vs.decls[name] = d
		vs.kinds[name] = flowKindToExprKind(d.Kind)
	}
	return vs
}

func flowKindToExprKind(k flow.VarKind) expr.Kind {
	switch k {
	case flow.VarBool:
		return expr.KindBool
	case flow.VarString:
		return expr.KindString
	default:
		return expr.KindNumber
	}
}

func fieldKindToExprKind(k FieldKind) (expr.Kind, bool) {
	switch k {
	case FieldBool:
		return expr.KindBool, true
	case FieldInt, FieldFloat:
		return expr.KindNumber, true
	case FieldString:
		return expr.KindString, true
	default:
		return expr.KindNumber, false
	}
}

func addEventContextVarKinds(kinds map[string]expr.Kind) {
	kinds["event.other"] = expr.KindString
	kinds["event.trigger"] = expr.KindString
	kinds["source.id"] = expr.KindString
	kinds["target.id"] = expr.KindString
}

// parseWhen parses a When expression using pkg/expr syntax validation. An empty expression parses to nil (always true).
func parseWhen(expression string) (*whenExpr, error) {
	src := strings.TrimSpace(expression)
	if src == "" {
		return nil, nil
	}
	if err := expr.CheckSyntax(src); err != nil {
		return nil, fmt.Errorf("sceneformat: when expression %q: %w", expression, err)
	}
	return &whenExpr{src: src}, nil
}

// compileWhen parses and, when vs != nil, type-checks expression against vs and funcs.
func compileWhen(expression string, vs *varSchema, funcs map[string]expr.Func) (*whenExpr, error) {
	w, err := parseWhen(expression)
	if err != nil || w == nil {
		return w, err
	}
	if vs != nil {
		e, err := parseRuleExpr(w.src, vs.kinds, funcs, true)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: when expression %q: %w", w.src, err)
		}
		if e.Kind() != expr.KindBool {
			return nil, fmt.Errorf("sceneformat: when expression %q evaluates to %s, want bool", w.src, e.Kind())
		}
		w.compiled = e
	}
	return w, nil
}

// parseRuleExpr parses src with expr.ParseVars, falling back for legacy bare-word string comparisons
// (`name == bareword` or `name != bareword`) when allowBareString is true and name is a string variable.
func parseRuleExpr(src string, varKinds map[string]expr.Kind, funcs map[string]expr.Func, allowBareString bool) (*expr.Expr, error) {
	e, err := expr.ParseVars(src, varKinds, funcs)
	if err == nil || !allowBareString {
		return e, err
	}
	if rewritten, ok := rewriteLegacyBareStringCmp(src, varKinds); ok {
		if e2, err2 := expr.ParseVars(rewritten, varKinds, funcs); err2 == nil {
			return e2, nil
		}
	}
	return nil, err
}

// rewriteLegacyBareStringCmp converts the legacy three-token form `name == value` or `name != value`
// where name is a declared string variable and value is an undeclared bare identifier into a quoted string literal.
func rewriteLegacyBareStringCmp(src string, varKinds map[string]expr.Kind) (string, bool) {
	parts := strings.Fields(src)
	if len(parts) != 3 {
		return "", false
	}
	if parts[1] != "==" && parts[1] != "!=" {
		return "", false
	}
	if k, ok := varKinds[parts[0]]; !ok || k != expr.KindString {
		return "", false
	}
	rhs := parts[2]
	if rhs == "" || rhs[0] == '"' || rhs[0] == '\'' || rhs == "true" || rhs == "false" {
		return "", false
	}
	if _, known := varKinds[rhs]; known {
		return "", false
	}
	if !isBareIdentifier(rhs) {
		return "", false
	}
	return parts[0] + " " + parts[1] + " " + strconv.Quote(rhs), true
}

func isBareIdentifier(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if i == 0 {
			if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
				return false
			}
		} else {
			if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
				return false
			}
		}
	}
	return true
}

// buildRuleEnv builds the expr variable kind table and runtime Env for ctx and evCtx.
func buildRuleEnv(ctx RuleContext, evCtx ruleEventContext) (map[string]expr.Kind, *expr.Env) {
	kinds := make(map[string]expr.Kind, len(ctx.Numbers)+len(ctx.Strings)+len(ctx.Bools)+8)
	addEventContextVarKinds(kinds)

	if ctx.Vars != nil {
		for _, d := range ctx.Vars.Decls() {
			kinds[d.Name] = flowKindToExprKind(d.Kind)
		}
		if evCtx.sourceID != "" {
			for k, v := range ctx.Vars.Self(evCtx.sourceID).Map() {
				if kind, ok := runtimeValueKind(v); ok {
					kinds["self."+k] = kind
				}
			}
		}
	}
	// Legacy lookup order: Numbers, then Strings, then Bools.
	for name := range ctx.Bools {
		kinds[name] = expr.KindBool
	}
	for name := range ctx.Strings {
		kinds[name] = expr.KindString
	}
	for name := range ctx.Numbers {
		kinds[name] = expr.KindNumber
	}

	var trigOther, trigID string
	if tev, ok := evCtx.payload.(PhysicsTriggerEvent); ok {
		trigOther = tev.BodyID
		trigID = tev.TriggerID
	}

	env := &expr.Env{
		Funcs: ctx.Funcs,
		Vars: func(name string) (expr.Value, bool) {
			switch name {
			case "event.other":
				return expr.String(trigOther), true
			case "event.trigger":
				return expr.String(trigID), true
			case "source.id":
				return expr.String(evCtx.sourceID), true
			case "target.id":
				return expr.String(evCtx.targetID), true
			}
			if n, ok := ctx.Numbers[name]; ok {
				return expr.Number(n), true
			}
			if s, ok := ctx.Strings[name]; ok {
				return expr.String(s), true
			}
			if b, ok := ctx.Bools[name]; ok {
				return expr.Bool(b), true
			}
			if ctx.Vars != nil {
				if key, isSelf := strings.CutPrefix(name, "self."); isSelf && evCtx.sourceID != "" {
					if v, ok := ctx.Vars.Self(evCtx.sourceID).Get(key); ok {
						return toExprValue(v)
					}
				}
				if v, ok := ctx.Vars.Get(name); ok {
					return toExprValue(v)
				}
			}
			return expr.Value{}, false
		},
	}
	return kinds, env
}

func runtimeValueKind(v any) (expr.Kind, bool) {
	switch v.(type) {
	case bool:
		return expr.KindBool, true
	case string:
		return expr.KindString, true
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		return expr.KindNumber, true
	default:
		return expr.KindNumber, false
	}
}

func toExprValue(v any) (expr.Value, bool) {
	switch x := v.(type) {
	case bool:
		return expr.Bool(x), true
	case string:
		return expr.String(x), true
	case int:
		return expr.Number(float64(x)), true
	case int64:
		return expr.Number(float64(x)), true
	case float64:
		return expr.Number(x), true
	case float32:
		return expr.Number(float64(x)), true
	default:
		return expr.Value{}, false
	}
}

// eval evaluates w against ctx and evCtx.
func (w *whenExpr) eval(ctx RuleContext, evCtx ruleEventContext) (bool, error) {
	kinds, env := buildRuleEnv(ctx, evCtx)
	if w.compiled != nil {
		return w.compiled.Bool(env)
	}
	e, err := parseRuleExpr(w.src, kinds, env.Funcs, true)
	if err != nil {
		return false, fmt.Errorf("sceneformat: when %q: %w", w.src, err)
	}
	if e.Kind() != expr.KindBool {
		return false, fmt.Errorf("sceneformat: when %q: evaluates to %s, want bool", w.src, e.Kind())
	}
	return e.Bool(env)
}

// EvaluateWhen evaluates a connection's When expression (pkg/expr syntax) against ctx.
// An empty expression returns true. Names are read from ctx.Numbers, ctx.Strings, ctx.Bools,
// and ctx.Vars, and custom functions from ctx.Funcs. Legacy unquoted string comparisons such as
// `mode == combat` remain supported when `mode` is a string variable.
func EvaluateWhen(expression string, ctx RuleContext) (bool, error) {
	w, err := parseWhen(expression)
	if err != nil || w == nil {
		return err == nil, err
	}
	return w.eval(ctx, ruleEventContext{})
}

// parseArgExpr checks whether raw string s is a valid expression for expectedKind (FieldBool,
// FieldInt, or FieldFloat). When vs != nil, s is type-checked strictly against vs and funcs.
// When vs == nil, s is accepted as a deferred expression when it contains expression structure
// (operators/calls/dots) and passes expr.CheckSyntax, or when allowBareIdent is true and s is
// a bare variable identifier (excluding bool literals). Otherwise it returns (nil, "") so the
// caller falls back to the literal Field.check error.
func parseArgExpr(s string, expectedKind FieldKind, param *Field, vs *varSchema, funcs map[string]expr.Func, allowBareIdent bool) (*argExpr, string) {
	trimmed := strings.TrimSpace(s)
	wantKind, ok := fieldKindToExprKind(expectedKind)
	if !ok || expectedKind == FieldString {
		return nil, ""
	}
	if vs != nil {
		e, err := expr.ParseVars(trimmed, vs.kinds, funcs)
		if err != nil {
			return nil, fmt.Sprintf("want %s (invalid expression %q: %v)", expectedKind, s, err)
		}
		if e.Kind() != wantKind {
			return nil, fmt.Sprintf("want %s, got %s expression %q", expectedKind, e.Kind(), s)
		}
		return &argExpr{src: trimmed, compiled: e, kind: expectedKind, param: param}, ""
	}
	// Without a variable schema, accept strings with expression structure (operators/calls/dots)
	// or (for built-in rule actions) bare variable identifiers; reject invalid expression syntax
	// and let non-expression strings fall through to Field.check.
	if strings.ContainsAny(trimmed, "+-*/%()!<>?=&|:.") {
		if err := expr.CheckSyntax(trimmed); err != nil {
			return nil, fmt.Sprintf("want %s (invalid expression %q: %v)", expectedKind, s, err)
		}
		return &argExpr{src: trimmed, kind: expectedKind, param: param}, ""
	}
	if allowBareIdent && trimmed != "true" && trimmed != "false" && isBareIdentifier(trimmed) {
		return &argExpr{src: trimmed, kind: expectedKind, param: param}, ""
	}
	return nil, ""
}

// eval evaluates ae against ctx and evCtx and normalizes the result to ae.kind (checking bounds when param is set).
func (ae *argExpr) eval(ctx RuleContext, evCtx ruleEventContext) (any, error) {
	kinds, env := buildRuleEnv(ctx, evCtx)
	e := ae.compiled
	if e == nil {
		var err error
		e, err = expr.ParseVars(ae.src, kinds, env.Funcs)
		if err != nil {
			return nil, fmt.Errorf("expression %q: %w", ae.src, err)
		}
	}
	v, err := e.Eval(env)
	if err != nil {
		return nil, fmt.Errorf("expression %q: %w", ae.src, err)
	}
	switch ae.kind {
	case FieldBool:
		b, ok := v.AsBool()
		if !ok {
			return nil, fmt.Errorf("expression %q evaluated to %s, want bool", ae.src, v.Kind)
		}
		return b, nil
	case FieldInt:
		n, ok := v.AsNumber()
		if !ok {
			return nil, fmt.Errorf("expression %q evaluated to %s, want int", ae.src, v.Kind)
		}
		iv, ok := float64ToInt(n)
		if !ok {
			return nil, fmt.Errorf("expression %q evaluated to %v, want whole int", ae.src, n)
		}
		if ae.param != nil {
			norm, msg := ae.param.check(iv)
			if msg != "" {
				return nil, fmt.Errorf("expression %q: %s", ae.src, msg)
			}
			return norm, nil
		}
		return iv, nil
	case FieldFloat:
		n, ok := v.AsNumber()
		if !ok {
			return nil, fmt.Errorf("expression %q evaluated to %s, want float", ae.src, v.Kind)
		}
		if !isFinite64(n) {
			return nil, fmt.Errorf("expression %q evaluated to non-finite float %v", ae.src, n)
		}
		if n == 0 {
			n = 0
		}
		if ae.param != nil {
			norm, msg := ae.param.check(n)
			if msg != "" {
				return nil, fmt.Errorf("expression %q: %s", ae.src, msg)
			}
			return norm, nil
		}
		return n, nil
	default:
		// Dynamic scalar result.
		switch v.Kind {
		case expr.KindBool:
			b, _ := v.AsBool()
			return b, nil
		case expr.KindString:
			s, _ := v.AsString()
			return s, nil
		default:
			n, _ := v.AsNumber()
			if !isFinite64(n) {
				return nil, fmt.Errorf("expression %q evaluated to non-finite float %v", ae.src, n)
			}
			if n == 0 {
				n = 0
			}
			return n, nil
		}
	}
}

// --- Built-in scene.* handler set (available on every object) ---

type builtinHandlerDef struct {
	component string
	handler   Handler
}

func (d *builtinHandlerDef) execFunc() builtinHandlerFunc {
	switch d {
	case &sceneHandlerDestroy:
		return execSceneDestroy
	case &sceneHandlerSpawn:
		return execSceneSpawn
	case &sceneHandlerSet:
		return execSceneSet
	case &sceneHandlerShow:
		return execSceneShow
	case &sceneHandlerHide:
		return execSceneHide
	case &sceneHandlerEmit:
		return execSceneEmit
	case &particlesHandlerStart:
		return execParticlesStart
	case &particlesHandlerStop:
		return execParticlesStop
	case &particlesHandlerRestart:
		return execParticlesRestart
	case &gameHandlerVarsSet:
		return execGameVarsSet
	case &gameHandlerVarsAdd:
		return execGameVarsAdd
	case &gameHandlerSoundPlay:
		return execGameSoundPlay
	case &gameHandlerSceneChange:
		return execGameSceneChange
	case &gameHandlerSaveSlot:
		return execGameSaveSlot
	default:
		return nil
	}
}

// BuiltinSceneHandlers returns the built-in "scene" handler set available on every scene object
// (written as scene.destroy, scene.spawn, scene.set, scene.show, scene.hide, and scene.emit).
func BuiltinSceneHandlers() []Handler {
	defs := builtinSceneHandlerDefs()
	out := make([]Handler, len(defs))
	for i, d := range defs {
		out[i] = cloneHandler(d.handler)
	}
	return out
}

// BuiltinGameHandlerGroups returns the built-in handler groups exposed on the reserved "game" target:
// vars (set, add), sound (play), scene (change), and save (slot).
func BuiltinGameHandlerGroups() []ComponentType {
	return []ComponentType{
		{
			Name: "vars",
			Doc:  "Built-in game flow variable actions.",
			Handlers: []Handler{
				cloneHandler(gameHandlerVarsSet.handler),
				cloneHandler(gameHandlerVarsAdd.handler),
			},
		},
		{
			Name: "sound",
			Doc:  "Built-in game audio actions.",
			Handlers: []Handler{
				cloneHandler(gameHandlerSoundPlay.handler),
			},
		},
		{
			Name: "scene",
			Doc:  "Built-in game scene transition actions.",
			Handlers: []Handler{
				cloneHandler(gameHandlerSceneChange.handler),
			},
		},
		{
			Name: "save",
			Doc:  "Built-in game save slot actions.",
			Handlers: []Handler{
				cloneHandler(gameHandlerSaveSlot.handler),
			},
		},
	}
}

func cloneHandler(h Handler) Handler {
	cp := h
	if h.Params != nil {
		cp.Params = make([]Field, len(h.Params))
		for i, p := range h.Params {
			np := p
			if p.Min != nil {
				np.Min = Float64(*p.Min)
			}
			if p.Max != nil {
				np.Max = Float64(*p.Max)
			}
			if p.Enum != nil {
				np.Enum = slices.Clone(p.Enum)
			}
			cp.Params[i] = np
		}
	}
	return cp
}

var (
	sceneHandlerDestroy = builtinHandlerDef{
		component: SceneHandlerSet,
		handler: Handler{
			Name: "destroy",
			Doc:  "Destroys this object via BuiltScene.Free (deferred while stepping) and unwires its connections.",
		},
	}
	sceneHandlerSpawn = builtinHandlerDef{
		component: SceneHandlerSet,
		handler: Handler{
			Name: "spawn",
			Doc:  "Instantiates a scene/prefab file relative to this object via BuiltScene.Instantiate.",
			Params: []Field{
				{Name: "path", Kind: FieldString, Default: "", Doc: "Project-relative path to the scene/prefab YAML file to spawn."},
				{Name: "layer", Kind: FieldString, Default: "", Doc: "Target layer name; empty uses the target object's layer."},
				{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Horizontal offset from the target object's position."},
				{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Vertical offset from the target object's position."},
			},
		},
	}
	sceneHandlerSet = builtinHandlerDef{
		component: SceneHandlerSet,
		handler: Handler{
			Name: "set",
			Doc:  "Sets an object field (such as x, y, alpha, visible, flipX, sprite.frame) or component field (component.field).",
			Params: []Field{
				{Name: "property", Kind: FieldString, Default: "", Doc: "Object field name or component.field path."},
				{Name: "value", Kind: FieldString, Default: "", Doc: "Scalar value or expression matching the property's type."},
			},
		},
	}
	sceneHandlerShow = builtinHandlerDef{
		component: SceneHandlerSet,
		handler: Handler{
			Name: "show",
			Doc:  "Makes this object (and its descendants) visible.",
		},
	}
	sceneHandlerHide = builtinHandlerDef{
		component: SceneHandlerSet,
		handler: Handler{
			Name: "hide",
			Doc:  "Hides this object (and its descendants) without modifying Doc.Alpha.",
		},
	}
	sceneHandlerEmit = builtinHandlerDef{
		component: SceneHandlerSet,
		handler: Handler{
			Name: "emit",
			Doc:  "Emits an event on this object (component event or custom scene.<event>).",
			Params: []Field{
				{Name: "event", Kind: FieldString, Default: "", Doc: "Event name to emit on this object."},
			},
		},
	}

	particlesHandlerStart = builtinHandlerDef{
		component: ParticlesHandlerSet,
		handler: Handler{
			Name: "start",
			Doc:  "Starts emitting on this object's particles emitter or effect.",
		},
	}
	particlesHandlerStop = builtinHandlerDef{
		component: ParticlesHandlerSet,
		handler: Handler{
			Name: "stop",
			Doc:  "Stops emitting on this object's particles emitter or effect, letting live particles expire.",
		},
	}
	particlesHandlerRestart = builtinHandlerDef{
		component: ParticlesHandlerSet,
		handler: Handler{
			Name: "restart",
			Doc:  "Restarts this object's particles emitter or effect from the beginning.",
		},
	}

	gameHandlerVarsSet = builtinHandlerDef{
		component: "vars",
		handler: Handler{
			Name: "set",
			Doc:  "Sets a declared flow variable to a scalar value or expression.",
			Params: []Field{
				{Name: "name", Kind: FieldString, Default: "", Doc: "Declared variable name in flow.Vars."},
				{Name: "value", Kind: FieldString, Default: "", Doc: "Value or expression matching the variable's kind."},
			},
		},
	}
	gameHandlerVarsAdd = builtinHandlerDef{
		component: "vars",
		handler: Handler{
			Name: "add",
			Doc:  "Adds a number (or numeric expression) to a declared int or float flow variable.",
			Params: []Field{
				{Name: "name", Kind: FieldString, Default: "", Doc: "Declared numeric variable name in flow.Vars."},
				{Name: "value", Kind: FieldFloat, Default: 1.0, Step: 1, Doc: "Delta (or numeric expression) to add to the variable."},
			},
		},
	}
	gameHandlerSoundPlay = builtinHandlerDef{
		component: "sound",
		handler: Handler{
			Name: "play",
			Doc:  "Plays a sound asset or cue via GameActions.PlaySound.",
			Params: []Field{
				{Name: "path", Kind: FieldString, Default: "", Doc: "Sound resource path or cue name."},
			},
		},
	}
	gameHandlerSceneChange = builtinHandlerDef{
		component: "scene",
		handler: Handler{
			Name: "change",
			Doc:  "Switches to another scene via GameActions.ChangeScene (or SceneManagerChanger).",
			Params: []Field{
				{Name: "path", Kind: FieldString, Default: "", Doc: "Project-relative path to the destination scene file."},
				{Name: "transition", Kind: FieldString, Default: "", Enum: sceneTransitionNames, Doc: "Optional named transition (fade, crossfade, fade_black, fade_white, wipe_left, wipe_right, wipe_up, wipe_down)."},
			},
		},
	}
	gameHandlerSaveSlot = builtinHandlerDef{
		component: "save",
		handler: Handler{
			Name: "slot",
			Doc:  "Saves the current game state to a named save slot via GameActions.SaveSlot.",
			Params: []Field{
				{Name: "name", Kind: FieldString, Default: "", Doc: "Save slot name."},
			},
		},
	}
)

func builtinSceneHandlerDefs() []builtinHandlerDef {
	return []builtinHandlerDef{
		sceneHandlerDestroy,
		sceneHandlerSpawn,
		sceneHandlerSet,
		sceneHandlerShow,
		sceneHandlerHide,
		sceneHandlerEmit,
	}
}

func builtinGameHandlerDefs() []builtinHandlerDef {
	return []builtinHandlerDef{
		gameHandlerVarsSet,
		gameHandlerVarsAdd,
		gameHandlerSoundPlay,
		gameHandlerSceneChange,
		gameHandlerSaveSlot,
	}
}

// ParticlesHandlerSet is the built-in event and handler namespace on objects with a particles attachment.
const ParticlesHandlerSet = "particles"

func lookupBuiltinParticlesHandler(name string) (*builtinHandlerDef, bool) {
	switch name {
	case "start":
		return &particlesHandlerStart, true
	case "stop":
		return &particlesHandlerStop, true
	case "restart":
		return &particlesHandlerRestart, true
	default:
		return nil, false
	}
}

func builtinParticlesHandlerNames() string {
	return "particles.start, particles.stop, particles.restart"
}

func lookupBuiltinSceneHandler(name string) (*builtinHandlerDef, bool) {
	switch name {
	case "destroy":
		return &sceneHandlerDestroy, true
	case "spawn":
		return &sceneHandlerSpawn, true
	case "set":
		return &sceneHandlerSet, true
	case "show":
		return &sceneHandlerShow, true
	case "hide":
		return &sceneHandlerHide, true
	case "emit":
		return &sceneHandlerEmit, true
	default:
		return nil, false
	}
}

func lookupBuiltinGameHandler(ref string) (*builtinHandlerDef, bool) {
	switch ref {
	case "vars.set":
		return &gameHandlerVarsSet, true
	case "vars.add":
		return &gameHandlerVarsAdd, true
	case "sound.play":
		return &gameHandlerSoundPlay, true
	case "scene.change":
		return &gameHandlerSceneChange, true
	case "save.slot":
		return &gameHandlerSaveSlot, true
	default:
		return nil, false
	}
}

func builtinSceneHandlerNames() string {
	return "scene.destroy, scene.spawn, scene.set, scene.show, scene.hide, scene.emit"
}

func builtinGameHandlerNames() string {
	return "vars.set, vars.add, sound.play, scene.change, save.slot"
}

// --- Built-in object property schema for scene.set ---

var (
	alphaMinZero = float64(0)
	alphaMaxOne  = float64(1)
)

const supportedObjectSettableFields = "alpha, flipX, flipY, name, originX, originY, posZ, rotX, rotY, rotZ, rotation, scaleX, scaleY, scaleZ, visible, x, y, z"

func lookupObjectSettableField(prop string) (Field, bool) {
	switch prop {
	case "x", "y", "posZ", "originX", "originY", "rotation", "rotX", "rotY", "rotZ", "scaleX", "scaleY", "scaleZ":
		return Field{Name: prop, Kind: FieldFloat}, true
	case "flipX", "flipY", "visible":
		return Field{Name: prop, Kind: FieldBool}, true
	case "alpha":
		return Field{Name: "alpha", Kind: FieldFloat, Min: &alphaMinZero, Max: &alphaMaxOne}, true
	case "z":
		return Field{Name: "z", Kind: FieldInt}, true
	case "name":
		return Field{Name: "name", Kind: FieldString}, true
	default:
		return Field{}, false
	}
}

func resolveSetPropertyField(target *ObjectDoc, reg *ComponentRegistry, prop string) (Field, bool, string) {
	if prop == "" {
		return Field{}, false, "scene.set requires a non-empty property name"
	}
	if comp, fieldName, dotted := strings.Cut(prop, "."); dotted {
		if comp == "" || fieldName == "" || strings.Contains(fieldName, ".") {
			return Field{}, false, fmt.Sprintf("invalid property %q (use an object field or component.field)", prop)
		}
		if comp == "sprite" && fieldName == "frame" {
			if target != nil && target.Sprite == nil {
				return Field{}, false, fmt.Sprintf("object %q has no sprite for property %q", target.ID, prop)
			}
			return Field{Name: "frame", Kind: FieldString}, true, ""
		}
		if target != nil {
			if _, has := target.Components[comp]; !has {
				return Field{}, false, fmt.Sprintf("object %q has no component %q", target.ID, comp)
			}
		}
		if reg != nil {
			ct := reg.lookup(comp)
			if ct != nil {
				f, ok := ct.Field(fieldName)
				if !ok {
					if len(ct.Fields) == 0 {
						return Field{}, false, fmt.Sprintf("component type %q has no field %q", comp, fieldName)
					}
					return Field{}, false, fmt.Sprintf("component type %q has no field %q (fields: %s)", comp, fieldName, strings.Join(ct.FieldNames(), ", "))
				}
				return f, true, ""
			}
		}
		return Field{}, false, ""
	}
	f, ok := lookupObjectSettableField(prop)
	if !ok {
		return Field{}, false, fmt.Sprintf("unknown object property %q (supported: %s, sprite.frame, or component.field)", prop, supportedObjectSettableFields)
	}
	return f, true, ""
}

// --- Built-in handler argument validation (load / Connect time) ---

func checkBuiltinArgs(
	def *builtinHandlerDef,
	target *ObjectDoc,
	rawArgs map[string]any,
	layers map[string]struct{},
	reg *ComponentRegistry,
	vs *varSchema,
	funcs map[string]expr.Func,
) (map[string]any, map[string]*argExpr, string, string) {
	h := &def.handler
	// Check for unknown arg keys first.
	for _, name := range slices.Sorted(maps.Keys(rawArgs)) {
		if _, ok := h.Param(name); !ok {
			return nil, nil, name, unknownParamMsg(h)
		}
	}

	args := make(map[string]any, len(h.Params))
	var argExprs map[string]*argExpr

	addArgExpr := func(name string, ae *argExpr) {
		if argExprs == nil {
			argExprs = make(map[string]*argExpr)
		}
		argExprs[name] = ae
	}

	switch def {
	case &sceneHandlerDestroy, &sceneHandlerShow, &sceneHandlerHide,
		&particlesHandlerStart, &particlesHandlerStop, &particlesHandlerRestart:
		return nil, nil, "", ""

	case &sceneHandlerSpawn:
		pRaw, ok := rawArgs["path"]
		if !ok {
			return nil, nil, "path", "scene.spawn requires a non-empty path"
		}
		pStr, ok := pRaw.(string)
		if !ok || strings.TrimSpace(pStr) == "" {
			return nil, nil, "path", "scene.spawn path must be a non-empty string"
		}
		if err := validateRelativePath(pStr); err != nil {
			return nil, nil, "path", fmt.Sprintf("scene.spawn path %q: %v", pStr, err)
		}
		args["path"] = pStr

		layerStr := ""
		if lRaw, has := rawArgs["layer"]; has {
			s, ok := lRaw.(string)
			if !ok {
				return nil, nil, "layer", "want string, got " + describeValue(lRaw)
			}
			if s != "" && layers != nil {
				if _, exists := layers[s]; !exists {
					return nil, nil, "layer", fmt.Sprintf("scene has no layer %q", s)
				}
			}
			layerStr = s
		}
		args["layer"] = layerStr

		for _, axis := range []string{"offsetX", "offsetY"} {
			p, _ := h.Param(axis)
			v, set := rawArgs[axis]
			if !set {
				args[axis] = p.Default
				continue
			}
			if s, isStr := v.(string); isStr {
				pCopy := p
				ae, msg := parseArgExpr(s, FieldFloat, &pCopy, vs, funcs, true)
				if msg != "" {
					return nil, nil, axis, msg
				}
				if ae != nil {
					addArgExpr(axis, ae)
					args[axis] = p.Default
					continue
				}
			}
			norm, msg := p.check(v)
			if msg != "" {
				return nil, nil, axis, msg
			}
			args[axis] = norm
		}
		return args, argExprs, "", ""

	case &sceneHandlerSet:
		propRaw, ok := rawArgs["property"]
		if !ok {
			return nil, nil, "property", "scene.set requires a property name"
		}
		prop, ok := propRaw.(string)
		if !ok || strings.TrimSpace(prop) == "" {
			return nil, nil, "property", "scene.set property must be a non-empty string"
		}
		field, knownField, msg := resolveSetPropertyField(target, reg, prop)
		if msg != "" {
			return nil, nil, "property", msg
		}
		args["property"] = prop

		valRaw, hasVal := rawArgs["value"]
		if !hasVal {
			return nil, nil, "value", "scene.set requires a value"
		}
		if knownField {
			if s, isStr := valRaw.(string); isStr && field.Kind != FieldString {
				fCopy := field
				ae, errMsg := parseArgExpr(s, field.Kind, &fCopy, vs, funcs, true)
				if errMsg != "" {
					return nil, nil, "value", errMsg
				}
				if ae != nil {
					addArgExpr("value", ae)
					args["value"] = s
					return args, argExprs, "", ""
				}
			}
			norm, errMsg := field.check(valRaw)
			if errMsg != "" {
				return nil, nil, "value", errMsg
			}
			args["value"] = norm
			return args, argExprs, "", ""
		}
		// Without a component registry, the target component field's kind (e.g. string vs numeric) is unknown until runtime.
		args["value"] = valRaw
		return args, nil, "", ""

	case &sceneHandlerEmit:
		evRaw, ok := rawArgs["event"]
		if !ok {
			return nil, nil, "event", "scene.emit requires a non-empty event name"
		}
		evStr, ok := evRaw.(string)
		if !ok || strings.TrimSpace(evStr) == "" {
			return nil, nil, "event", "scene.emit event must be a non-empty string"
		}
		if !validMemberRef(evStr) {
			return nil, nil, "event", fmt.Sprintf("event %q must be a name or component.name", evStr)
		}
		if comp, evName, qualified := strings.Cut(evStr, "."); qualified && comp != SceneHandlerSet {
			if target != nil {
				if _, has := target.Components[comp]; !has {
					return nil, nil, "event", fmt.Sprintf("object %q has no component %q", target.ID, comp)
				}
				if reg != nil {
					ct := reg.lookup(comp)
					if ct == nil {
						return nil, nil, "event", fmt.Sprintf("component %q of object %q is not registered", comp, target.ID)
					}
					if _, hasEv := ct.Event(evName); !hasEv {
						return nil, nil, "event", fmt.Sprintf("component type %q declares no event %q", comp, evName)
					}
				}
			}
		}
		args["event"] = evStr
		return args, nil, "", ""

	case &gameHandlerVarsSet:
		nameRaw, ok := rawArgs["name"]
		if !ok {
			return nil, nil, "name", "vars.set requires a variable name"
		}
		varName, ok := nameRaw.(string)
		if !ok || strings.TrimSpace(varName) == "" {
			return nil, nil, "name", "vars.set name must be a non-empty string"
		}
		cleanName := strings.TrimPrefix(strings.TrimSpace(varName), "$")
		args["name"] = cleanName

		valRaw, hasVal := rawArgs["value"]
		if !hasVal {
			return nil, nil, "value", "vars.set requires a value"
		}
		if vs != nil {
			decl, exists := vs.decls[cleanName]
			if !exists {
				return nil, nil, "name", fmt.Sprintf("unknown variable %q (not declared in vars)", cleanName)
			}
			f := varDeclToField(decl)
			if s, isStr := valRaw.(string); isStr && f.Kind != FieldString {
				fCopy := f
				ae, errMsg := parseArgExpr(s, f.Kind, &fCopy, vs, funcs, true)
				if errMsg != "" {
					return nil, nil, "value", errMsg
				}
				if ae != nil {
					addArgExpr("value", ae)
					args["value"] = s
					return args, argExprs, "", ""
				}
			}
			norm, errMsg := f.check(valRaw)
			if errMsg != "" {
				return nil, nil, "value", errMsg
			}
			args["value"] = norm
			return args, argExprs, "", ""
		}
		// Without Vars schema, keep raw value because the target variable's kind (e.g. string vs numeric) is unknown until runtime.
		args["value"] = valRaw
		return args, nil, "", ""

	case &gameHandlerVarsAdd:
		nameRaw, ok := rawArgs["name"]
		if !ok {
			return nil, nil, "name", "vars.add requires a variable name"
		}
		varName, ok := nameRaw.(string)
		if !ok || strings.TrimSpace(varName) == "" {
			return nil, nil, "name", "vars.add name must be a non-empty string"
		}
		cleanName := strings.TrimPrefix(strings.TrimSpace(varName), "$")
		args["name"] = cleanName

		expectedKind := FieldFloat
		if vs != nil {
			decl, exists := vs.decls[cleanName]
			if !exists {
				return nil, nil, "name", fmt.Sprintf("unknown variable %q (not declared in vars)", cleanName)
			}
			if decl.Kind != flow.VarInt && decl.Kind != flow.VarFloat {
				return nil, nil, "name", fmt.Sprintf("variable %q is %s; vars.add requires an int or float variable", cleanName, decl.Kind)
			}
			if decl.Kind == flow.VarInt {
				expectedKind = FieldInt
			}
		}

		p, _ := h.Param("value")
		valRaw, set := rawArgs["value"]
		if !set {
			if expectedKind == FieldInt {
				args["value"] = 1
			} else {
				args["value"] = p.Default
			}
			return args, nil, "", ""
		}
		if s, isStr := valRaw.(string); isStr {
			ae, errMsg := parseArgExpr(s, expectedKind, nil, vs, funcs, true)
			if errMsg != "" {
				return nil, nil, "value", errMsg
			}
			if ae != nil {
				addArgExpr("value", ae)
				args["value"] = s
				return args, argExprs, "", ""
			}
		}
		checkField := Field{Name: "value", Kind: expectedKind}
		norm, errMsg := checkField.check(valRaw)
		if errMsg != "" {
			return nil, nil, "value", errMsg
		}
		args["value"] = norm
		return args, argExprs, "", ""

	case &gameHandlerSoundPlay:
		pRaw, ok := rawArgs["path"]
		if !ok {
			return nil, nil, "path", "sound.play requires a non-empty path"
		}
		pStr, ok := pRaw.(string)
		if !ok || strings.TrimSpace(pStr) == "" {
			return nil, nil, "path", "sound.play path must be a non-empty string"
		}
		if err := validateRelativePath(pStr); err != nil {
			return nil, nil, "path", fmt.Sprintf("sound.play path %q: %v", pStr, err)
		}
		args["path"] = pStr
		return args, nil, "", ""

	case &gameHandlerSceneChange:
		pRaw, ok := rawArgs["path"]
		if !ok {
			return nil, nil, "path", "scene.change requires a non-empty path"
		}
		pStr, ok := pRaw.(string)
		if !ok || strings.TrimSpace(pStr) == "" {
			return nil, nil, "path", "scene.change path must be a non-empty string"
		}
		if err := validateRelativePath(pStr); err != nil {
			return nil, nil, "path", fmt.Sprintf("scene.change path %q: %v", pStr, err)
		}
		args["path"] = pStr

		trParam, _ := h.Param("transition")
		trVal := trParam.Default
		if raw, has := rawArgs["transition"]; has {
			norm, msg := trParam.check(raw)
			if msg != "" {
				return nil, nil, "transition", msg
			}
			trVal = norm
		}
		args["transition"] = trVal
		return args, nil, "", ""

	case &gameHandlerSaveSlot:
		nRaw, ok := rawArgs["name"]
		if !ok {
			return nil, nil, "name", "save.slot requires a non-empty slot name"
		}
		nStr, ok := nRaw.(string)
		if !ok || strings.TrimSpace(nStr) == "" {
			return nil, nil, "name", "save.slot name must be a non-empty string"
		}
		if err := save.ValidateSlot(nStr); err != nil {
			return nil, nil, "name", fmt.Sprintf("save.slot name %q: %v", nStr, err)
		}
		args["name"] = nStr
		return args, nil, "", ""
	}
	return args, argExprs, "", ""
}

func varDeclToField(d flow.VarDecl) Field {
	f := Field{Name: d.Name, Min: d.Min, Max: d.Max}
	switch d.Kind {
	case flow.VarBool:
		f.Kind = FieldBool
	case flow.VarInt:
		f.Kind = FieldInt
	case flow.VarFloat:
		f.Kind = FieldFloat
	default:
		f.Kind = FieldString
	}
	return f
}

func validateRelativePath(p string) error {
	if strings.Contains(p, "\\") || hasWindowsDrivePrefix(p) || !validFilePath(p) {
		return errors.New("must be a slash-separated path relative to the project root")
	}
	return nil
}

func hasWindowsDrivePrefix(p string) bool {
	return len(p) >= 2 && p[1] == ':' && ((p[0] >= 'a' && p[0] <= 'z') || (p[0] >= 'A' && p[0] <= 'Z'))
}

// --- Built-in handler execution ---

func resolveBuiltSceneForCall(c Call) (*BuiltScene, AssetResolver) {
	var bs *BuiltScene
	var res AssetResolver
	if c.Signals != nil {
		bs = c.Signals.game.BuiltScene
		res = c.Signals.game.Resolver
	}
	if bs == nil {
		if b, ok := c.Context.(*BuiltScene); ok && b != nil {
			bs = b
		} else if p, ok := c.Context.(BuiltSceneProvider); ok && p != nil {
			bs = p.BuiltScene()
		}
	}
	if res == nil && bs != nil {
		res = bs.resolver
	}
	return bs, res
}

func collectDestroyIDs(target *ObjectDoc, bs *BuiltScene) []string {
	if target == nil {
		return nil
	}
	var ids []string
	if bs != nil {
		if bo := bs.Objects[target.ID]; bo != nil {
			var walkBO func(cur *BuiltObject)
			walkBO = func(cur *BuiltObject) {
				if cur == nil {
					return
				}
				if cur.Doc != nil && cur.Doc.ID != "" {
					ids = append(ids, cur.Doc.ID)
				}
				for _, ch := range cur.Children {
					walkBO(ch)
				}
			}
			walkBO(bo)
			if len(ids) > 0 {
				return ids
			}
		}
	}
	var walkDoc func(o *ObjectDoc)
	walkDoc = func(o *ObjectDoc) {
		if o == nil {
			return
		}
		if o.ID != "" {
			ids = append(ids, o.ID)
		}
		for i := range o.Children {
			walkDoc(&o.Children[i])
		}
	}
	walkDoc(target)
	return ids
}

func execSceneDestroy(c Call) error {
	if c.Target == nil {
		return errors.New("scene.destroy: nil target object")
	}
	id := c.Target.ID
	bs, _ := resolveBuiltSceneForCall(c)
	ids := collectDestroyIDs(c.Target, bs)
	if c.Signals != nil && c.Signals.depth > 0 {
		if bs != nil {
			bs.QueueFree(id)
		}
		if c.Signals.destroyed == nil {
			c.Signals.destroyed = make(map[string]bool, len(ids))
		}
		for _, oid := range ids {
			c.Signals.destroyed[oid] = true
		}
		c.Signals.pendingDestroys = append(c.Signals.pendingDestroys, pendingDestroy{
			id:  id,
			ids: ids,
			bs:  bs,
		})
		return nil
	}
	if bs != nil {
		bs.Free(id)
		if c.Signals != nil && bs.Signals != c.Signals && bs.ScreenSignals != c.Signals && !slices.Contains(bs.boundSignals, c.Signals) {
			c.Signals.destroyObjectsNow(ids)
		}
		return nil
	}
	if c.Signals != nil {
		c.Signals.destroyObjectsNow(ids)
	}
	return nil
}

func execSceneSpawn(c Call) error {
	bs, res := resolveBuiltSceneForCall(c)
	if bs == nil {
		return errors.New("scene.spawn: requires a *BuiltScene (pass BuiltScene as Connect context or via Signals.SetBuiltScene)")
	}
	if res == nil {
		return errors.New("scene.spawn: requires an AssetResolver implementing SceneResolver or FileResolver")
	}
	spawnPath, _ := c.Args["path"].(string)
	if spawnPath == "" {
		return errors.New("scene.spawn: empty path")
	}
	if err := validateRelativePath(spawnPath); err != nil {
		return fmt.Errorf("scene.spawn %q: %w", spawnPath, err)
	}
	var spawnDoc *SceneDoc
	if sr, ok := res.(SceneResolver); ok {
		var err error
		spawnDoc, err = sr.Scene(spawnPath)
		if err != nil {
			return fmt.Errorf("scene.spawn %q: %w", spawnPath, err)
		}
	} else if fr, ok := res.(FileResolver); ok {
		data, err := fr.ReadFile(spawnPath)
		if err != nil {
			return fmt.Errorf("scene.spawn %q: %w", spawnPath, err)
		}
		spawnDoc, err = Parse(data)
		if err != nil {
			return fmt.Errorf("scene.spawn %q: %w", spawnPath, err)
		}
	} else {
		return fmt.Errorf("scene.spawn %q: resolver must implement SceneResolver or FileResolver", spawnPath)
	}

	layerName, _ := c.Args["layer"].(string)
	var baseX, baseY float32
	if c.Target != nil {
		if bo := bs.Objects[c.Target.ID]; bo != nil {
			if layerName == "" {
				layerName = bo.Layer
			}
			baseX, baseY = bo.World.Tx, bo.World.Ty
		} else {
			baseX, baseY = c.Target.X, c.Target.Y
		}
	}
	if layerName == "" && len(bs.Layers) > 0 {
		layerName = bs.Layers[0].Name
	}
	offX, _ := c.Args["offsetX"].(float64)
	offY, _ := c.Args["offsetY"].(float64)

	opts := InstanceOptions{
		Layer:   layerName,
		X:       baseX + float32(offX),
		Y:       baseY + float32(offY),
		Source:  spawnPath,
		Signals: c.Signals,
	}
	if c.Signals != nil {
		opts.World = c.Signals.world
		opts.Components = c.Signals.reg
	}
	_, err := bs.Instantiate(spawnDoc, res, opts)
	if err != nil {
		return fmt.Errorf("scene.spawn %q: %w", spawnPath, err)
	}
	return nil
}

func execSceneSet(c Call) error {
	if c.Target == nil {
		return errors.New("scene.set: nil target object")
	}
	prop, _ := c.Args["property"].(string)
	val := c.Args["value"]
	bs, _ := resolveBuiltSceneForCall(c)
	var bo *BuiltObject
	if bs != nil {
		bo = bs.Objects[c.Target.ID]
	}

	if comp, fieldName, dotted := strings.Cut(prop, "."); dotted {
		if comp == "sprite" && fieldName == "frame" {
			frame, ok := val.(string)
			if !ok {
				return fmt.Errorf("scene.set sprite.frame: want string, got %T", val)
			}
			if c.Target.Sprite == nil {
				return fmt.Errorf("scene.set sprite.frame: object %q has no sprite", c.Target.ID)
			}
			c.Target.Sprite.Frame = frame
			if bo != nil {
				bo.Sync()
			}
			return nil
		}
		rawComp, exists := c.Target.Components[comp]
		if !exists {
			return fmt.Errorf("scene.set %q: object %q has no component %q", prop, c.Target.ID, comp)
		}
		m, ok := rawComp.(map[string]any)
		if !ok || m == nil {
			m = make(map[string]any)
			c.Target.Components[comp] = m
		}
		m[fieldName] = val
		if bs != nil {
			if fieldName == "enabled" && IsBehaviorComponent(comp) {
				if b, ok := val.(bool); ok {
					bs.SetBehaviorEnabled(c.Target.ID, comp, b)
				}
			}
			if comp == Light2DComponentName || comp == Occluder2DComponentName {
				bs.SyncLights2D()
			}
		}
		return nil
	}

	moved := false
	switch prop {
	case "x":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.X = f
		moved = true
	case "y":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.Y = f
		moved = true
	case "posZ":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.PosZ = f
	case "originX":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.OriginX = f
	case "originY":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.OriginY = f
	case "rotation":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.Rotation = f
		moved = true
	case "rotX":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.RotX = f
	case "rotY":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.RotY = f
	case "rotZ":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.RotZ = f
	case "scaleX":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.ScaleX = Float32(f)
	case "scaleY":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.ScaleY = Float32(f)
	case "scaleZ":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		c.Target.ScaleZ = Float32(f)
	case "flipX":
		b, ok := val.(bool)
		if !ok {
			return fmt.Errorf("scene.set %q: want bool, got %T", prop, val)
		}
		c.Target.FlipX = b
	case "flipY":
		b, ok := val.(bool)
		if !ok {
			return fmt.Errorf("scene.set %q: want bool, got %T", prop, val)
		}
		c.Target.FlipY = b
	case "alpha":
		f, err := asFloat32(prop, val)
		if err != nil {
			return err
		}
		if f < 0 || f > 1 {
			return fmt.Errorf("scene.set alpha: %v out of range [0, 1]", f)
		}
		c.Target.Alpha = Float32(f)
	case "z":
		iv, ok := toIntArg(val)
		if !ok {
			return fmt.Errorf("scene.set z: want int, got %T", val)
		}
		c.Target.Z = iv
	case "name":
		s, ok := val.(string)
		if !ok {
			return fmt.Errorf("scene.set name: want string, got %T", val)
		}
		c.Target.Name = s
	case "visible":
		b, ok := val.(bool)
		if !ok {
			return fmt.Errorf("scene.set visible: want bool, got %T", val)
		}
		return setObjectHidden(c, !b)
	default:
		return fmt.Errorf("scene.set: unknown property %q", prop)
	}
	if bo != nil {
		bo.Sync()
		if moved && bs.Physics != nil {
			bs.Physics.syncMovedObject2D(bo)
		}
	}
	return nil
}

func asFloat32(prop string, v any) (float32, error) {
	switch x := v.(type) {
	case float64:
		if !isFinite64(x) {
			return 0, fmt.Errorf("scene.set %q: non-finite float %v", prop, x)
		}
		return float32(x), nil
	case float32:
		if !isFinite(x) {
			return 0, fmt.Errorf("scene.set %q: non-finite float %v", prop, x)
		}
		return x, nil
	case int:
		return float32(x), nil
	case int64:
		return float32(x), nil
	default:
		return 0, fmt.Errorf("scene.set %q: want float, got %T", prop, v)
	}
}

func float64ToInt(n float64) (int, bool) {
	if !isFinite64(n) || math.Trunc(n) != n || n < float64(math.MinInt) || n > float64(math.MaxInt) {
		return 0, false
	}
	if math.MaxInt == math.MaxInt64 && n >= float64(math.MaxInt) {
		return 0, false
	}
	return int(n), true
}

func toIntArg(v any) (int, bool) {
	switch x := v.(type) {
	case int:
		return x, true
	case int64:
		if x < int64(math.MinInt) || x > int64(math.MaxInt) {
			return 0, false
		}
		return int(x), true
	case float64:
		return float64ToInt(x)
	}
	return 0, false
}

func execSceneShow(c Call) error { return setObjectHidden(c, false) }
func execSceneHide(c Call) error { return setObjectHidden(c, true) }

func execParticlesStart(c Call) error {
	if c.Target == nil {
		return errors.New("particles.start: nil target object")
	}
	if built, _ := resolveBuiltSceneForCall(c); built != nil {
		built.StartParticles(c.Target.ID)
	}
	return nil
}

func execParticlesStop(c Call) error {
	if c.Target == nil {
		return errors.New("particles.stop: nil target object")
	}
	if built, _ := resolveBuiltSceneForCall(c); built != nil {
		built.StopParticles(c.Target.ID)
	}
	return nil
}

func execParticlesRestart(c Call) error {
	if c.Target == nil {
		return errors.New("particles.restart: nil target object")
	}
	if built, _ := resolveBuiltSceneForCall(c); built != nil {
		built.RestartParticles(c.Target.ID)
	}
	return nil
}

func setObjectHidden(c Call, hidden bool) error {
	if c.Target == nil {
		return errors.New("scene.show/hide: nil target object")
	}
	id := c.Target.ID
	if !hidden && c.Target.Visible != nil && !*c.Target.Visible {
		c.Target.Visible = Bool(true)
	}
	if c.Signals != nil {
		if hidden {
			if c.Signals.hidden == nil {
				c.Signals.hidden = make(map[string]bool)
			}
			c.Signals.hidden[id] = true
		} else {
			delete(c.Signals.hidden, id)
		}
		if c.Signals.world != nil && c.TargetEntity != entities.Zero && c.Signals.world.Alive(c.TargetEntity) {
			if lt, ok := entities.Get[entities.Transform2D](c.Signals.world, c.TargetEntity); ok {
				lt.Hidden = hidden
			}
		}
	}
	if bs, _ := resolveBuiltSceneForCall(c); bs != nil {
		if bo := bs.Objects[id]; bo != nil {
			bo.Hidden = hidden
			bo.Sync()
		}
	}
	return nil
}

func execSceneEmit(c Call) error {
	if c.Signals == nil || c.Target == nil {
		return errors.New("scene.emit: missing Signals or target object")
	}
	ev, _ := c.Args["event"].(string)
	if ev == "" {
		return errors.New("scene.emit: empty event name")
	}
	// If ev is qualified or declared on a registered component of Target, emit it directly;
	// otherwise dispatch it as a custom scene.<event> signal on Target.
	if strings.Contains(ev, ".") {
		return c.Signals.Emit(c.Target.ID, ev, c.Payload)
	}
	if names := c.Signals.names[c.Target.ID]; names != nil {
		if _, ok := names[ev]; ok {
			return c.Signals.Emit(c.Target.ID, ev, c.Payload)
		}
	}
	return c.Signals.Emit(c.Target.ID, SceneHandlerSet+"."+ev, c.Payload)
}

func execGameVarsSet(c Call) error {
	if c.Signals == nil || c.Signals.rules.Vars == nil {
		return errors.New("vars.set: no flow.Vars store configured (call Signals.SetVars or ConnectWith)")
	}
	name, _ := c.Args["name"].(string)
	val := c.Args["value"]
	vars := c.Signals.rules.Vars
	decl, ok := vars.Decl(name)
	if !ok {
		return fmt.Errorf("vars.set: unknown variable %q", name)
	}
	// If value is a string targeting a non-string variable (e.g. Connect was called without Vars),
	// evaluate it as an expression now.
	if s, isStr := val.(string); isStr && decl.Kind != flow.VarString {
		f := varDeclToField(decl)
		ae := &argExpr{src: strings.TrimSpace(s), kind: f.Kind, param: &f}
		evCtx := ruleEventContext{sourceID: objectIDOf(c.Source), targetID: GameTargetID, payload: c.Payload}
		evaluated, err := ae.eval(c.Signals.rules, evCtx)
		if err != nil {
			return fmt.Errorf("vars.set %q: %w", name, err)
		}
		val = evaluated
	}
	if err := vars.SetFromExpr(name, val); err != nil {
		return fmt.Errorf("vars.set %q: %w", name, err)
	}
	return nil
}

func execGameVarsAdd(c Call) error {
	if c.Signals == nil || c.Signals.rules.Vars == nil {
		return errors.New("vars.add: no flow.Vars store configured (call Signals.SetVars or ConnectWith)")
	}
	name, _ := c.Args["name"].(string)
	vars := c.Signals.rules.Vars
	decl, ok := vars.Decl(name)
	if !ok {
		return fmt.Errorf("vars.add: unknown variable %q", name)
	}
	val := c.Args["value"]
	if s, isStr := val.(string); isStr {
		k := FieldFloat
		if decl.Kind == flow.VarInt {
			k = FieldInt
		}
		ae := &argExpr{src: strings.TrimSpace(s), kind: k}
		evCtx := ruleEventContext{sourceID: objectIDOf(c.Source), targetID: GameTargetID, payload: c.Payload}
		evaluated, err := ae.eval(c.Signals.rules, evCtx)
		if err != nil {
			return fmt.Errorf("vars.add %q: %w", name, err)
		}
		val = evaluated
	}
	switch decl.Kind {
	case flow.VarInt:
		cur, err := vars.Int(name)
		if err != nil {
			return fmt.Errorf("vars.add %q: %w", name, err)
		}
		delta, ok := toIntArg(val)
		if !ok {
			return fmt.Errorf("vars.add %q: delta %v is not a whole int", name, val)
		}
		if (delta > 0 && cur > math.MaxInt-delta) || (delta < 0 && cur < math.MinInt-delta) {
			return fmt.Errorf("vars.add %q: integer overflow (%d + %d)", name, cur, delta)
		}
		if err := vars.SetInt(name, cur+delta); err != nil {
			return fmt.Errorf("vars.add %q: %w", name, err)
		}
		return nil
	case flow.VarFloat:
		cur, err := vars.Float(name)
		if err != nil {
			return fmt.Errorf("vars.add %q: %w", name, err)
		}
		var delta float64
		switch x := val.(type) {
		case float64:
			delta = x
		case int:
			delta = float64(x)
		default:
			return fmt.Errorf("vars.add %q: want numeric delta, got %T", name, val)
		}
		next := cur + delta
		if !isFinite64(next) {
			return fmt.Errorf("vars.add %q: non-finite result %v", name, next)
		}
		if err := vars.SetFloat(name, next); err != nil {
			return fmt.Errorf("vars.add %q: %w", name, err)
		}
		return nil
	default:
		return fmt.Errorf("vars.add %q: variable is %s, want int or float", name, decl.Kind)
	}
}

func execGameSoundPlay(c Call) error {
	if c.Signals == nil || c.Signals.game.PlaySound == nil {
		return errors.New("sound.play: no PlaySound callback configured (call Signals.SetGameActions)")
	}
	p, _ := c.Args["path"].(string)
	if err := validateRelativePath(p); err != nil {
		return fmt.Errorf("sound.play %q: %w", p, err)
	}
	if err := c.Signals.game.PlaySound(p); err != nil {
		return fmt.Errorf("sound.play %q: %w", p, err)
	}
	return nil
}

func execGameSceneChange(c Call) error {
	if c.Signals == nil || c.Signals.game.ChangeScene == nil {
		return errors.New("scene.change: no ChangeScene callback configured (call Signals.SetGameActions or SceneManagerChanger)")
	}
	p, _ := c.Args["path"].(string)
	if err := validateRelativePath(p); err != nil {
		return fmt.Errorf("scene.change %q: %w", p, err)
	}
	tr, _ := c.Args["transition"].(string)
	if err := c.Signals.game.ChangeScene(p, tr); err != nil {
		return fmt.Errorf("scene.change %q: %w", p, err)
	}
	return nil
}

func execGameSaveSlot(c Call) error {
	if c.Signals == nil || c.Signals.game.SaveSlot == nil {
		return errors.New("save.slot: no SaveSlot callback configured (call Signals.SetGameActions or SaveVarsSlot)")
	}
	name, _ := c.Args["name"].(string)
	if err := save.ValidateSlot(name); err != nil {
		return fmt.Errorf("save.slot %q: %w", name, err)
	}
	if err := c.Signals.game.SaveSlot(name); err != nil {
		return fmt.Errorf("save.slot %q: %w", name, err)
	}
	return nil
}

func objectIDOf(o *ObjectDoc) string {
	if o == nil {
		return ""
	}
	return o.ID
}

// --- Host integration helpers for scene.Manager and save.Store ---

// SceneTransition parses a named transition for the built-in game target's scene.change handler
// ("", "none", "fade", "crossfade", "fade_black", "fade_white", "wipe_left", "wipe_right",
// "wipe_up", "wipe_down") into a *scene.Transition lasting duration (defaulting to 300ms when <= 0).
// Empty or "none" returns (nil, nil) for an immediate switch.
func SceneTransition(name string, duration time.Duration) (*scene.Transition, error) {
	if duration <= 0 {
		duration = defaultSceneTransitionDuration
	}
	switch name {
	case "", "none":
		return nil, nil
	case "fade", "fade_black":
		return scene.Fade(duration, core.RGB(0x000000)), nil
	case "fade_white":
		return scene.Fade(duration, core.RGB(0xffffff)), nil
	case "crossfade":
		return scene.Fade(duration, core.Transparent), nil
	case "wipe_left":
		return scene.Wipe(duration, scene.DirectionLeft), nil
	case "wipe_right":
		return scene.Wipe(duration, scene.DirectionRight), nil
	case "wipe_up":
		return scene.Wipe(duration, scene.DirectionUp), nil
	case "wipe_down":
		return scene.Wipe(duration, scene.DirectionDown), nil
	default:
		return nil, fmt.Errorf("sceneformat: unknown scene transition %q", name)
	}
}

// SceneManagerChanger returns a GameActions.ChangeScene callback that loads the target scene's
// *scene.Controller via load(path) and switches mgr to it using scene.Manager.Switch (passing the
// *scene.Transition from SceneTransition, or nil for an immediate switch).
func SceneManagerChanger(mgr *scene.Manager, load func(path string) (*scene.Controller, error), defaultDuration time.Duration) func(path, transition string) error {
	return func(scenePath, transition string) error {
		if mgr == nil {
			return errors.New("sceneformat: scene.change: nil scene.Manager")
		}
		if load == nil {
			return errors.New("sceneformat: scene.change: nil scene loader")
		}
		tr, err := SceneTransition(transition, defaultDuration)
		if err != nil {
			return err
		}
		ctrl, err := load(scenePath)
		if err != nil {
			return err
		}
		if ctrl == nil {
			return fmt.Errorf("sceneformat: scene.change %q: loader returned nil controller", scenePath)
		}
		mgr.Switch(ctrl, tr)
		return nil
	}
}

// SaveVarsSlot returns a GameActions.SaveSlot callback that writes vars.Snapshot() to slot name
// in store via save.Store.Save.
func SaveVarsSlot(store *save.Store, vars *flow.Vars) func(name string) error {
	return func(name string) error {
		if store == nil {
			return errors.New("sceneformat: save.slot: nil save.Store")
		}
		if vars == nil {
			return errors.New("sceneformat: save.slot: nil flow.Vars")
		}
		return store.Save(name, vars.Snapshot())
	}
}
