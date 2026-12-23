package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"go.yaml.in/yaml/v3"
)

// Event declares an event that objects with a component emit (ComponentType.Events), such as a button's "pressed".
type Event struct {
	// Name is the event's name as connections write it. It must be non-empty, hold no dot and be unique among its component type's events.
	Name string
	// Doc is a one-line description shown by tools such as the editor.
	Doc string
}

// HandlerFunc runs a handler for one emitted event.
type HandlerFunc func(Call)

// Handler declares something objects with a component can do when an event connected to it fires (ComponentType.Handlers), such as a door's "open".
type Handler struct {
	// Name is the handler's name as connections write it. It must be non-empty, hold no dot and be unique among its component type's handlers.
	Name string
	// Doc is a one-line description shown by tools such as the editor.
	Doc string
	// Params are the arguments a connection may pass the handler (ConnectionDoc.Args), checked as component fields are: by kind and range, with a default for one a connection leaves out.
	Params []Field
	// Func runs the handler. A registry used only to check files, such as an editor's, may leave it nil; Connect refuses a connection to a handler without one.
	Func HandlerFunc
}

// Param returns the param named name and whether the handler has it.
func (h *Handler) Param(name string) (Field, bool) {
	if h == nil {
		return Field{}, false
	}
	for _, p := range h.Params {
		if p.Name == name {
			return p, true
		}
	}
	return Field{}, false
}

// Call is what a HandlerFunc receives: the connection that fired, the objects at both ends and the values passed along.
type Call struct {
	// Signals is the dispatcher that called the handler, so a handler can emit further events.
	Signals *Signals
	// Context is the value passed to Connect, such as the game's own state or a *BuiltScene.
	Context any
	// Source is the object that emitted the event, in the document passed to Connect.
	Source *ObjectDoc
	// SourceComponent is the component of Source whose type declares the event.
	SourceComponent string
	// Event is the event's name as its component type declares it, without the component.
	Event string
	// Target is the object whose handler runs, in the document passed to Connect.
	Target *ObjectDoc
	// Component is the component of Target whose type declares the handler.
	Component string
	// Handler is the handler's name as its component type declares it, without the component.
	Handler string
	// Args holds every param of the handler: the connection's value normalized to the param's Go type (bool, int, float64 or string), or the param's default. The map is the handler's own to change.
	Args map[string]any
	// Payload is the value passed to Signals.Emit or Signals.Enqueue.
	Payload any
	// SourceEntity and TargetEntity are the entities Source and Target were spawned as when SpawnConnected made the Signals, or entities.Zero when Connect made it.
	SourceEntity, TargetEntity entities.Entity
}

// ConnectionError reports a connection (SceneDoc.Connections) that names an event, handler or argument its objects' registered component types do not declare. File, Line and Column locate it in a scene file when it came from ParseWith; they are empty or zero otherwise.
type ConnectionError struct {
	// File is ParseOptions.File, or empty.
	File string
	// Line and Column are the 1-based position of the offending value, or 0 when unknown.
	Line, Column int
	// Index is the connection's index in SceneDoc.Connections.
	Index int
	// From, Event, To and Handler are the connection's fields as written.
	From, Event, To, Handler string
	// Field is the connection's key at fault: "from", "event", "to", "handler", "args" or "when".
	Field string
	// Arg is the argument at fault when Field is "args", or empty.
	Arg string
	// Msg says what is wrong.
	Msg string
}

// Error formats the error as `file:line:col: sceneformat: connection 0 ("button" pressed -> "door" open) argument "speed": msg`, leaving out the parts that are unknown.
func (e *ConnectionError) Error() string {
	var b strings.Builder
	if e.File != "" {
		b.WriteString(e.File)
		if e.Line > 0 {
			b.WriteByte(':')
			b.WriteString(strconv.Itoa(e.Line))
			if e.Column > 0 {
				b.WriteByte(':')
				b.WriteString(strconv.Itoa(e.Column))
			}
		}
		b.WriteString(": ")
	} else if e.Line > 0 {
		fmt.Fprintf(&b, "line %d: ", e.Line)
	}
	fmt.Fprintf(&b, "sceneformat: connection %d (%q %s -> %q %s)", e.Index, e.From, e.Event, e.To, e.Handler)
	if e.Arg != "" {
		fmt.Fprintf(&b, " argument %q", e.Arg)
	}
	b.WriteString(": ")
	b.WriteString(e.Msg)
	return b.String()
}

// ValidateConnections checks every connection of doc against reg: each event must be declared by exactly one registered component type of its From object (or by the component it names, as in "button.pressed", or as a custom "scene.<name>" event), each handler likewise on its To object (or a built-in "scene.*" handler on any object, or a built-in "game" target handler when To is "game"), and each argument must match a param of the handler in kind and range. doc must not instance or inherit other scene files; pass it through Resolve first. The error is a *ConnectionError without a position; ParseWith with ParseOptions.Components reports the same errors with the file and line.
func ValidateConnections(doc *SceneDoc, reg *ComponentRegistry) error {
	return ValidateConnectionsWith(doc, reg, ConnectOptions{})
}

// ValidateConnectionsWith is ValidateConnections with optional variable declarations and custom functions
// (opts.Vars / opts.VarsDoc and opts.Funcs) to type-check When expressions, expression-valued Args, and
// built-in game vars.set/vars.add handlers.
func ValidateConnectionsWith(doc *SceneDoc, reg *ComponentRegistry, opts ConnectOptions) error {
	if doc == nil {
		return nil
	}
	if doc.RefersToScenes() {
		return errUnresolved
	}
	if reg == nil {
		if opts.Vars != nil || opts.VarsDoc != nil {
			vs := makeVarSchema(opts.Vars, opts.VarsDoc)
			return validateConnectionRulesSchema(doc, vs, opts.Funcs)
		}
		return nil
	}
	_, err := bindConnectionsWith(doc, reg, opts)
	return err
}

// MaxEmitDepth is how deeply Signals.Emit nests: a handler that emits an event is one level, and a handler that event runs and emits another is two. Emit refuses to go deeper, which stops connections that trigger each other from looping forever.
const MaxEmitDepth = 64

// Signals dispatches the events a scene's objects emit to the handlers its connections name and to the listeners Listen adds. Connect makes one, and SpawnConnected makes one whose events also address the entities the objects were spawned as. Emit runs the handlers and listeners at once; Enqueue holds the event until Flush, which a game calls once per update step so that events raised during the step run after it, in the order they were raised. Update advances the scene's built-in timer components on the same clock. It is not safe for concurrent use: emit from the goroutine that runs the game's update.
type Signals struct {
	ctx any
	reg *ComponentRegistry
	// names maps every object ID to the events its registered components declare, keyed both "component.event" and by the bare event name; a bare name two components declare maps to an empty key.
	names map[string]map[string]memberRef
	// objects maps every object ID to its document, for the source of a listener's Call.
	objects map[string]*ObjectDoc
	// bindings maps an object ID and its event's "component.event" key to its connections in document order.
	bindings map[bindKey][]*binding
	// inBindings indexes bindings by their target object ID for O(deg) Remove and doc pointer rebinding.
	inBindings map[string][]*binding
	// listeners maps an event's "component.event" key to the listener entries on it, in the order Listen added them; a wildcard listener holds one entry per object that declares the event.
	listeners map[string][]*listenerEntry
	// listenersByObj indexes listener entries by their source object ID for O(deg) Remove and doc pointer rebinding.
	listenersByObj map[string][]*listenerEntry
	// wildcards tracks active wildcard Listen("", event, ...) subscriptions so objects added via Add also receive them.
	wildcards []*wildcardListener
	// bindingSlicePool recycles emptied []*binding slices from Remove for zero-allocation steady-state Add/Remove.
	bindingSlicePool [][]*binding
	depth            int
	dirtyBindings    bool
	dirtyListeners   bool
	// queue holds the events Enqueue added and the runs of deferred listeners since the last Flush began, and spare the backing array of the batch the last Flush ran, reused for the next queue.
	queue, spare []queued
	flushing     bool
	// timers is the run-time state of every object's built-in timer component, in document order; timerOf finds one by object ID.
	timers  []*sceneTimer
	timerOf map[string]*sceneTimer
	// world, entityOf and objectOf are set by SpawnConnected: the world the objects were spawned into, each object ID's entity, and each entity's object ID.
	world    *entities.World
	entityOf map[string]entities.Entity
	objectOf map[entities.Entity]string
	// animators binds object IDs to their runtime AnimatorController for the built-in "animator" component's setState and trigger handlers.
	animators map[string]AnimatorController
	// rules holds the values, flow.Vars store, and custom functions that connections' When expressions and expression args read (SetRuleContext / SetVars / ConnectWith).
	rules RuleContext
	// varsDoc optionally retains static variable declarations passed to ConnectWith when no live flow.Vars was supplied yet.
	varsDoc *flow.VarsDoc
	// game holds the host callbacks for built-in "game" target handlers and optional BuiltScene/Resolver overrides for scene.* handlers.
	game GameActions
	// hidden tracks objects currently hidden by scene.hide (or scene.set visible=false).
	hidden map[string]bool
	// layerNames holds the scene's layer names for validating scene.spawn layer arguments added via Add.
	layerNames map[string]struct{}
	// destroyed and pendingDestroys defer scene.destroy teardown until the active dispatch unwinds,
	// skipping subsequent connections targeting the destroyed object while letting remaining outgoing
	// connections of the already-firing event (such as to: game) finish in document order.
	destroyed       map[string]bool
	pendingDestroys []pendingDestroy
}

type pendingDestroy struct {
	id  string
	ids []string
	bs  *BuiltScene
}

func (s *Signals) builtScene() *BuiltScene {
	if s == nil {
		return nil
	}
	if s.game.BuiltScene != nil {
		return s.game.BuiltScene
	}
	if b, ok := s.ctx.(*BuiltScene); ok && b != nil {
		return b
	}
	if p, ok := s.ctx.(BuiltSceneProvider); ok && p != nil {
		return p.BuiltScene()
	}
	return nil
}

func (s *Signals) isObjectDead(id string) bool {
	if s == nil || id == "" {
		return false
	}
	if s.destroyed != nil && s.destroyed[id] {
		return true
	}
	if s.world != nil && !s.world.Alive(s.entityOf[id]) {
		return true
	}
	if bs := s.builtScene(); bs != nil {
		if bo, ok := bs.Objects[id]; ok && bo.isDead() {
			return true
		}
	}
	return false
}

func (s *Signals) flushPendingDestroys() {
	if len(s.pendingDestroys) == 0 && len(s.destroyed) == 0 {
		return
	}
	pending := s.pendingDestroys
	s.pendingDestroys = nil
	clear(s.destroyed)
	for _, pd := range pending {
		if pd.bs != nil {
			pd.bs.FlushFree()
			ownedByScene := pd.bs.Signals == s || pd.bs.ScreenSignals == s || slices.Contains(pd.bs.boundSignals, s)
			if !ownedByScene {
				s.destroyObjectsNow(pd.ids)
			}
			continue
		}
		s.destroyObjectsNow(pd.ids)
	}
}

func (s *Signals) destroyObjectsNow(ids []string) {
	if s.world != nil {
		for _, id := range ids {
			if e, ok := s.entityOf[id]; ok && s.world.Alive(e) {
				s.world.Destroy(e)
			}
		}
	}
	s.Remove(ids...)
}

// SetRuleContext sets the values, flow.Vars store, and custom functions that connections' When expressions and expression-valued Args read (ConnectionDoc.When). Signals keeps ctx's maps and Vars pointer, not copies, so a game changes a value by mutating them, and each event's conditions read the values as they are when it fires.
func (s *Signals) SetRuleContext(ctx RuleContext) {
	if s != nil {
		s.rules = ctx
	}
}

// SetVars attaches a flow.Vars store to s so When conditions and expression-valued Args can read its
// declared global and per-object self variables, and the built-in game target's vars.set and vars.add
// handlers can mutate it.
func (s *Signals) SetVars(v *flow.Vars) {
	if s != nil {
		s.rules.Vars = v
	}
}

// SetGameActions configures the host callbacks for the built-in "game" target (sound.play, scene.change,
// save.slot) and optional BuiltScene/Resolver overrides for built-in scene.* handlers.
func (s *Signals) SetGameActions(actions GameActions) {
	if s != nil {
		s.game = actions
	}
}

// SetBuiltScene attaches built (and an optional resolver override) for built-in scene.* handlers
// (scene.destroy, scene.spawn, scene.set, scene.show, scene.hide). Passing a *BuiltScene as Call.Context
// to Connect/ConnectWith also enables them automatically.
func (s *Signals) SetBuiltScene(built *BuiltScene, resolver AssetResolver) {
	if s != nil {
		s.game.BuiltScene = built
		if resolver != nil {
			s.game.Resolver = resolver
		}
	}
}

// IsHidden reports whether objectID is currently hidden via scene.hide (or scene.set visible=false).
func (s *Signals) IsHidden(objectID string) bool {
	if s == nil || s.hidden == nil {
		return false
	}
	return s.hidden[objectID]
}

// queued is an event Enqueue added, or a deferred listener's run Listen scheduled: the object's ID and event as written, for errors, the binding key they name, the payload and, for a listener's run, the entry to call.
type queued struct {
	from, event string
	key         bindKey
	payload     any
	listen      *listenerEntry
}

// memberRef names an event or handler of one component.
type memberRef struct {
	component, name string
	joined          string
}

func makeMemberRef(component, name string) memberRef {
	return memberRef{component: component, name: name, joined: component + "." + name}
}

func (m memberRef) key() string {
	if m.joined != "" {
		return m.joined
	}
	return m.component + "." + m.name
}

type bindKey struct {
	from, event string
}

// binding is one connection made ready to call.
type binding struct {
	index          int
	source, target *ObjectDoc
	targetID       string
	event, handler memberRef
	fn             HandlerFunc
	builtinFn      builtinHandlerFunc
	args           map[string]any
	argExprs       map[string]*argExpr
	once, done     bool
	removed        bool
	// when is the connection's parsed When expression, or nil when the connection always runs.
	when *whenExpr
	// dedupKey uniquely identifies this connection's canonical endpoints, args, and when condition.
	dedupKey string
}

// Connect checks doc's components and connections against reg and returns the Signals that run them; ctx is passed to every handler as Call.Context. doc must be valid, must not instance or inherit other scene files (pass it through Resolve first, or use BuiltScene.Doc), and every connected handler must have a Func. Calls point into doc, so handlers see and may change its objects. Use Add (or BuiltScene.Instantiate) and Remove (or BuiltScene.Free) to add or remove objects and connections in place without dropping pending enqueued events or once-connection state for the rest of the scene.
func Connect(doc *SceneDoc, reg *ComponentRegistry, ctx any) (*Signals, error) {
	return ConnectWith(doc, reg, ctx, ConnectOptions{})
}

// ConnectWith is Connect with optional variable declarations, custom functions, and built-in game
// action hooks (ConnectOptions). When opts.Vars or opts.VarsDoc is provided, every When condition,
// expression-valued argument, and game vars.set/vars.add connection is type-checked before ConnectWith returns.
func ConnectWith(doc *SceneDoc, reg *ComponentRegistry, ctx any, opts ConnectOptions) (*Signals, error) {
	if reg == nil {
		return nil, errors.New("sceneformat: connect with nil component registry")
	}
	if err := Validate(doc); err != nil {
		return nil, err
	}
	if doc.RefersToScenes() {
		return nil, errUnresolved
	}
	if err := ValidateComponents(doc, reg); err != nil {
		return nil, err
	}
	bs, err := bindConnectionsWith(doc, reg, opts)
	if err != nil {
		return nil, err
	}
	layerNames := make(map[string]struct{}, len(doc.Layers))
	for li := range doc.Layers {
		layerNames[doc.Layers[li].Name] = struct{}{}
	}
	s := &Signals{
		ctx:        ctx,
		reg:        reg,
		names:      make(map[string]map[string]memberRef),
		objects:    make(map[string]*ObjectDoc),
		bindings:   make(map[bindKey][]*binding, len(bs)),
		inBindings: make(map[string][]*binding, len(bs)),
		rules: RuleContext{
			Vars:  opts.Vars,
			Funcs: opts.Funcs,
		},
		varsDoc:    opts.VarsDoc,
		game:       opts.Game,
		layerNames: layerNames,
	}
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			s.names[o.ID] = eventNames(o, reg)
			s.objects[o.ID] = o
			return true
		})
	}
	for _, b := range bs {
		if b.fn == nil && b.builtinFn == nil {
			c := &doc.Connections[b.index]
			return nil, &ConnectionError{Index: b.index, From: c.From, Event: c.Event, To: c.To, Handler: c.Handler, Field: "handler", Msg: fmt.Sprintf("handler %q of component type %q has no Func", b.handler.name, b.handler.component)}
		}
		if b.event.component == SceneHandlerSet {
			if s.names[b.source.ID] == nil {
				s.names[b.source.ID] = make(map[string]memberRef)
			}
			s.names[b.source.ID][b.event.key()] = b.event
		}
		k := bindKey{b.source.ID, b.event.key()}
		s.bindings[k] = append(s.bindings[k], b)
		if b.target != nil {
			s.inBindings[b.target.ID] = append(s.inBindings[b.target.ID], b)
		}
	}
	s.addTimers(doc)
	return s, nil
}

// SpawnConnected checks doc as Connect does and spawns its objects into w via SpawnEntitiesWith with reg (so every registered ComponentType.Spawn runs on its entity and rolls back on error), and returns each object ID's entity and the Signals that runs doc's connections between those entities: EmitEntity and EnqueueEntity address an object by its entity, and every Call carries the entities at both ends. doc must be valid and refer to no other scene file (pass it through Resolve first, or use BuiltScene.Doc). Every check runs before the first entity is spawned, so a scene whose connections name a missing object, event, handler or Func, or whose components break their registered types, spawns nothing.
//
// Once an entity is destroyed, its object emits nothing: Emit, Enqueue and their entity forms refuse it, Flush drops the events it enqueued before, and the connections to it are skipped, a once connection staying connected.
func SpawnConnected(doc *SceneDoc, w *entities.World, reg *ComponentRegistry, ctx any) (map[string]entities.Entity, *Signals, error) {
	return SpawnConnectedWith(doc, w, SpawnOptions{Components: reg}, ctx)
}

// SpawnConnectedWith is SpawnConnected with every SpawnOptions field: opts.Components is the registry the connections are checked against, opts.Scripts binds each object's gameplay script after its components spawn (as SpawnEntitiesWith does), and opts.Persistence with opts.ScenePath is applied to doc before both the checks and the spawn, so the connections see the same objects that are spawned.
func SpawnConnectedWith(doc *SceneDoc, w *entities.World, opts SpawnOptions, ctx any) (map[string]entities.Entity, *Signals, error) {
	if w == nil {
		return nil, nil, errors.New("sceneformat: nil entity world")
	}
	if w.Disposed() {
		return nil, nil, fmt.Errorf("sceneformat: spawn entities: %w", entities.ErrWorldDisposed)
	}
	if opts.Persistence != nil && opts.ScenePath != "" {
		doc = ApplyPersistence(doc, opts.Persistence, opts.ScenePath)
		opts.Persistence, opts.ScenePath = nil, ""
	}
	s, err := Connect(doc, opts.Components, ctx)
	if err != nil {
		return nil, nil, err
	}
	spawned, err := SpawnEntitiesWith(doc, w, opts)
	if err != nil {
		return nil, nil, err
	}
	s.world = w
	s.entityOf = maps.Clone(spawned) // the caller owns spawned and may change it
	s.objectOf = make(map[entities.Entity]string, len(spawned))
	for id, e := range spawned {
		s.objectOf[e] = id
	}
	return spawned, s, nil
}

// eventNames returns the events o's registered components declare, keyed as Signals.names keeps them.
func eventNames(o *ObjectDoc, reg *ComponentRegistry) map[string]memberRef {
	var out map[string]memberRef
	for _, comp := range slices.Sorted(maps.Keys(o.Components)) {
		t := reg.lookup(comp)
		if t == nil {
			continue
		}
		for _, ev := range t.Events {
			if out == nil {
				out = make(map[string]memberRef)
			}
			m := makeMemberRef(comp, ev.Name)
			out[m.key()] = m
			if prev, dup := out[ev.Name]; dup && prev != m {
				out[ev.Name] = memberRef{}
			} else {
				out[ev.Name] = m
			}
		}
	}
	if (o.Particles != nil || o.Particles3D != nil) && !hasComponent(o, ParticlesHandlerSet) {
		if out == nil {
			out = make(map[string]memberRef)
		}
		m := makeMemberRef(ParticlesHandlerSet, "finished")
		out[m.key()] = m
		if prev, dup := out["finished"]; dup && prev != m {
			out["finished"] = memberRef{}
		} else {
			out["finished"] = m
		}
	}
	return out
}

// Emit fires the event named event of the object with ID from, passing payload, and calls the handler of every connection from that event, in the order the scene lists them, and then the listeners Listen added for it, in the order they were added. event is a bare name, such as "pressed", or "button.pressed" to say which component when several of the object's components declare it. A once connection or listener runs the first time only. An event no connection or listener names does nothing. Handlers run before Emit returns, so a handler that emits runs the next handlers inside the first; use Enqueue to run them after the current step instead.
//
// Emit returns an error, and calls nothing, when the scene has no object from, when none of its registered components declares the event or two declare a bare name, when the object's entity has been destroyed (SpawnConnected), and when handlers that emit events have nested more than MaxEmitDepth levels. It also returns the errors of the connections' When expressions it could not evaluate (Signals.SetRuleContext), after running the rest: each such connection is skipped, as one whose condition is false is.
func (s *Signals) Emit(from, event string, payload any) error {
	if s == nil {
		return errors.New("sceneformat: emit on nil Signals")
	}
	k, err := s.lookup("emit", from, event)
	if err != nil {
		return err
	}
	if s.depth >= MaxEmitDepth {
		return fmt.Errorf("sceneformat: emit %q of object %q: handlers emitting events nest deeper than %d levels", event, from, MaxEmitDepth)
	}
	return s.dispatch(k, payload)
}

// Enqueue checks the event as Emit does and holds it, with payload, until the next Flush, which runs its handlers in the order the events were enqueued. A handler may enqueue events, its own included, without re-entering the handlers that are running: they wait for the Flush after the one that runs it.
//
// Enqueue returns an error, and queues nothing, when the scene has no object from, when none of its registered components declares the event or two declare a bare name, and when the object's entity has been destroyed (SpawnConnected).
func (s *Signals) Enqueue(from, event string, payload any) error {
	if s == nil {
		return errors.New("sceneformat: enqueue on nil Signals")
	}
	k, err := s.lookup("enqueue", from, event)
	if err != nil {
		return err
	}
	s.queue = append(s.queue, queued{from: from, event: event, key: k, payload: payload})
	return nil
}

// Pending returns how many events Enqueue holds for the next Flush.
func (s *Signals) Pending() int {
	if s == nil {
		return 0
	}
	return len(s.queue)
}

// Flush runs the events enqueued before it began, in enqueue order, each as Emit would run it, with the runs of deferred listeners in their place in the order. Events their handlers enqueue, and the runs deferred listeners schedule, are held for the next Flush, so one Flush always ends, even when handlers keep enqueueing each other. An event whose object's entity was destroyed after it was enqueued is dropped (SpawnConnected). Call it once per update step, such as at the end of gameloop.Loop's Update, to run what the step raised after it.
//
// Flush returns an error, and runs nothing, when a handler calls it: events then run only from the update, never inside another event's handlers. A handler's panic passes through Flush; the events after the one whose handler panicked stay queued, ahead of those enqueued since, for the next Flush. Otherwise it runs every event and returns the When expression errors Emit would have returned for them, joined.
func (s *Signals) Flush() error {
	if s == nil {
		return errors.New("sceneformat: flush on nil Signals")
	}
	if s.flushing || s.depth > 0 {
		return errors.New("sceneformat: flush from a handler; Flush runs from the game's update, and events a handler enqueues wait for the next one")
	}
	if len(s.queue) == 0 {
		return nil
	}
	batch := s.queue
	s.queue = s.spare[:0]
	s.spare = nil
	s.flushing = true
	next := 0
	var errs []error
	defer func() {
		if next < len(batch) {
			// A handler panicked: the events after its own stay queued, ahead of those enqueued since.
			s.queue = append(slices.Clone(batch[next:]), s.queue...)
		}
		clear(batch) // drop the payloads, so the reused array keeps nothing alive
		s.spare = batch[:0]
		s.flushing = false
	}()
	for i, q := range batch {
		next = i + 1
		if _, exists := s.objects[q.key.from]; !exists {
			continue
		}
		if s.isObjectDead(q.key.from) {
			continue
		}
		if q.listen != nil {
			if q.listen.removed || q.listen.l.done {
				continue
			}
			var src entities.Entity
			if s.world != nil {
				src = s.entityOf[q.listen.from]
			}
			q.listen.l.fn(Call{
				Signals:         s,
				Context:         s.ctx,
				Source:          q.listen.source,
				SourceComponent: q.listen.event.component,
				Event:           q.listen.event.name,
				Payload:         q.payload,
				SourceEntity:    src,
			})
			continue
		}
		if err := s.dispatch(q.key, q.payload); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Entity returns the entity the object with ID id was spawned as, and whether there is one: false when Connect made s, or the scene has no object id.
func (s *Signals) Entity(id string) (entities.Entity, bool) {
	if s == nil {
		return entities.Zero, false
	}
	e, ok := s.entityOf[id]
	return e, ok
}

// BindAnimator attaches ctrl as the runtime AnimatorController for objectID so the built-in "animator" component's setState and trigger handlers drive it. Passing a nil ctrl unbinds objectID. It returns an error when s is nil or the scene has no object with ID objectID.
func (s *Signals) BindAnimator(objectID string, ctrl AnimatorController) error {
	if s == nil {
		return errors.New("sceneformat: bind animator on nil Signals")
	}
	if _, ok := s.names[objectID]; !ok {
		return fmt.Errorf("sceneformat: bind animator: the scene has no object %q", objectID)
	}
	if ctrl == nil {
		delete(s.animators, objectID)
		return nil
	}
	if s.animators == nil {
		s.animators = make(map[string]AnimatorController)
	}
	s.animators[objectID] = ctrl
	return nil
}

// Animator returns the AnimatorController bound to objectID on s, or nil when none is bound.
func (s *Signals) Animator(objectID string) AnimatorController {
	if s == nil || s.animators == nil {
		return nil
	}
	return s.animators[objectID]
}

// EmitEntity is Emit for the object that SpawnConnected spawned as e. It returns an error when e is not one of those entities or is no longer alive.
func (s *Signals) EmitEntity(e entities.Entity, event string, payload any) error {
	id, err := s.objectOfEntity("emit", e, event)
	if err != nil {
		return err
	}
	return s.Emit(id, event, payload)
}

// EnqueueEntity is Enqueue for the object that SpawnConnected spawned as e. It returns an error when e is not one of those entities or is no longer alive.
func (s *Signals) EnqueueEntity(e entities.Entity, event string, payload any) error {
	id, err := s.objectOfEntity("enqueue", e, event)
	if err != nil {
		return err
	}
	return s.Enqueue(id, event, payload)
}

// objectOfEntity returns the object ID of the spawned entity e, for the operation verb of event.
func (s *Signals) objectOfEntity(verb string, e entities.Entity, event string) (string, error) {
	if s == nil {
		return "", fmt.Errorf("sceneformat: %s on nil Signals", verb)
	}
	if s.world == nil {
		return "", fmt.Errorf("sceneformat: %s %q of entity %v: the Signals was not made by SpawnConnected", verb, event, e)
	}
	id, ok := s.objectOf[e]
	if !ok {
		return "", fmt.Errorf("sceneformat: %s %q: entity %v was not spawned from the scene", verb, event, e)
	}
	return id, nil
}

// lookup finds the binding key of the event named event of the object from, for the operation verb, refusing what Emit refuses before it calls anything.
func (s *Signals) lookup(verb, from, event string) (bindKey, error) {
	_, m, err := s.resolveEvent(verb, from, event)
	if err != nil {
		return bindKey{}, err
	}
	return bindKey{from, m.key()}, nil
}

// resolveEvent finds the object from and the event of it that event names, for the operation verb, refusing what lookup refuses.
func (s *Signals) resolveEvent(verb, from, event string) (*ObjectDoc, memberRef, error) {
	names, ok := s.names[from]
	if !ok {
		return nil, memberRef{}, fmt.Errorf("sceneformat: %s %q: the scene has no object %q", verb, event, from)
	}
	m, ok := names[event]
	if !ok {
		if comp, evName, qualified := strings.Cut(event, "."); qualified && comp == SceneHandlerSet && validMemberRef(event) {
			if s.isObjectDead(from) {
				if s.world != nil && !s.world.Alive(s.entityOf[from]) {
					return nil, memberRef{}, fmt.Errorf("sceneformat: %s %q: the entity of object %q has been destroyed", verb, event, from)
				}
				return nil, memberRef{}, fmt.Errorf("sceneformat: %s %q: object %q has been destroyed", verb, event, from)
			}
			return s.objects[from], makeMemberRef(SceneHandlerSet, evName), nil
		}
		return nil, memberRef{}, fmt.Errorf("sceneformat: %s %q: no registered component of object %q declares the event", verb, event, from)
	}
	if m.component == "" {
		return nil, memberRef{}, fmt.Errorf("sceneformat: %s %q: several components of object %q declare the event; name it as component.%s", verb, event, from, event)
	}
	if s.isObjectDead(from) {
		if s.world != nil && !s.world.Alive(s.entityOf[from]) {
			return nil, memberRef{}, fmt.Errorf("sceneformat: %s %q: the entity of object %q has been destroyed", verb, event, from)
		}
		return nil, memberRef{}, fmt.Errorf("sceneformat: %s %q: object %q has been destroyed", verb, event, from)
	}
	return s.objects[from], m, nil
}

// dispatch calls the handlers of the connections from the event k names and then the listeners on it, one level deeper. A connection whose target's entity has been destroyed is skipped, and a once connection it skips stays connected.
// dispatch runs the connections and listeners of k and returns the errors of the When expressions, expression args, or built-in handlers that failed; each failed connection is skipped and the others still run.
func (s *Signals) dispatch(k bindKey, payload any) error {
	var errs []error
	s.depth++
	defer func() {
		s.depth--
		if s.depth == 0 {
			s.flushPendingDestroys()
			s.compactRemoved()
		}
	}()
	var src entities.Entity
	if s.world != nil {
		src = s.entityOf[k.from]
	}
	for _, b := range s.bindings[k] {
		if b == nil || b.done || b.removed {
			continue
		}
		var dst entities.Entity
		if b.target != nil {
			if s.isObjectDead(b.target.ID) {
				continue
			}
			if s.world != nil {
				dst = s.entityOf[b.target.ID]
			}
		}
		targetID := b.targetID
		if targetID == "" && b.target != nil {
			targetID = b.target.ID
		}
		evCtx := ruleEventContext{sourceID: b.source.ID, targetID: targetID, payload: payload}
		if b.when != nil {
			ok, err := b.when.eval(s.rules, evCtx)
			if err != nil {
				errs = append(errs, fmt.Errorf("connection %d (%q %s -> %q %s): %w", b.index, b.source.ID, b.event.key(), targetID, b.handler.key(), err))
				continue
			}
			if !ok {
				continue // a once connection whose condition is false stays connected
			}
		}
		callArgs := maps.Clone(b.args)
		if len(b.argExprs) > 0 {
			if callArgs == nil {
				callArgs = make(map[string]any, len(b.argExprs))
			}
			argFailed := false
			for _, name := range slices.Sorted(maps.Keys(b.argExprs)) {
				val, err := b.argExprs[name].eval(s.rules, evCtx)
				if err != nil {
					errs = append(errs, fmt.Errorf("connection %d (%q %s -> %q %s) argument %q: %w", b.index, b.source.ID, b.event.key(), targetID, b.handler.key(), name, err))
					argFailed = true
					break
				}
				callArgs[name] = val
			}
			if argFailed {
				continue
			}
		}
		if b.once {
			b.done = true
		}
		call := Call{
			Signals:         s,
			Context:         s.ctx,
			Source:          b.source,
			SourceComponent: b.event.component,
			Event:           b.event.name,
			Target:          b.target,
			Component:       b.handler.component,
			Handler:         b.handler.name,
			Args:            callArgs,
			Payload:         payload,
			SourceEntity:    src,
			TargetEntity:    dst,
		}
		if b.builtinFn != nil {
			if err := b.builtinFn(call); err != nil {
				errs = append(errs, fmt.Errorf("connection %d (%q %s -> %q %s): %w", b.index, b.source.ID, b.event.key(), targetID, b.handler.key(), err))
			}
		} else {
			b.fn(call)
		}
	}
	for _, e := range s.listeners[k.event] {
		if e == nil || e.removed || e.l.done || e.from != k.from || (e.l.once && e.l.spent) {
			continue
		}
		if e.l.once {
			e.l.spent = true
		}
		if e.l.deferred {
			s.queue = append(s.queue, queued{from: k.from, event: k.event, key: k, payload: payload, listen: e})
			continue
		}
		e.l.fn(Call{
			Signals:         s,
			Context:         s.ctx,
			Source:          e.source,
			SourceComponent: e.event.component,
			Event:           e.event.name,
			Payload:         payload,
			SourceEntity:    src,
		})
	}
	return errors.Join(errs...)
}

type signalsAddPlan struct {
	objects  []*ObjectDoc
	names    []map[string]memberRef
	bindings []*binding
}

// Add registers objects (and all of their descendants) and connects conns in place, keeping every pending enqueued event, once-connection state, timer, and listener of existing objects intact.
//
// Add validates every added object's components and every connection in conns (which may connect added objects to each other or to objects already in s) against the registry passed to Connect before mutating s; on error s is left unchanged.
func (s *Signals) Add(objects []*ObjectDoc, conns []ConnectionDoc) error {
	return s.AddEntities(objects, conns, nil)
}

// AddEntities is Add with entity mappings for a Signals made by SpawnConnected. Each added object's entity is recorded so EmitEntity, EnqueueEntity, and Call.SourceEntity/TargetEntity resolve it. When s was created with SpawnConnected (s.world != nil), every added object with an entry in spawned is mapped; passing nil behaves like Add.
func (s *Signals) AddEntities(objects []*ObjectDoc, conns []ConnectionDoc, spawned map[string]entities.Entity) error {
	plan, err := s.planAdd(objects, conns)
	if err != nil {
		return err
	}
	s.commitAdd(plan, spawned)
	return nil
}

// planAdd validates objects (and their descendants) and conns against s and s.reg without mutating s.
func (s *Signals) planAdd(objects []*ObjectDoc, conns []ConnectionDoc) (*signalsAddPlan, error) {
	if s == nil {
		return nil, errors.New("sceneformat: add on nil Signals")
	}
	if s.reg == nil {
		return nil, errors.New("sceneformat: Signals has no component registry (create it with Connect or SpawnConnected)")
	}
	var flat []*ObjectDoc
	added := make(map[string]*ObjectDoc)
	var collect func(o *ObjectDoc) error
	collect = func(o *ObjectDoc) error {
		if o == nil {
			return errors.New("sceneformat: add nil object to Signals")
		}
		if o.ID == "" {
			return errors.New("sceneformat: add object with empty id to Signals")
		}
		if _, dup := s.objects[o.ID]; dup {
			return fmt.Errorf("sceneformat: signals already holds object %q", o.ID)
		}
		if _, dup := added[o.ID]; dup {
			return fmt.Errorf("sceneformat: duplicate object id %q", o.ID)
		}
		for _, comp := range slices.Sorted(maps.Keys(o.Components)) {
			if err := s.reg.CheckComponent(comp, o.Components[comp]); err != nil {
				var ce *ComponentError
				if errors.As(err, &ce) {
					ce.Object = o.ID
				}
				return err
			}
		}
		added[o.ID] = o
		flat = append(flat, o)
		for i := range o.Children {
			if err := collect(&o.Children[i]); err != nil {
				return err
			}
		}
		return nil
	}
	for _, root := range objects {
		if err := collect(root); err != nil {
			return nil, err
		}
	}

	lookupObj := func(id string) (*ObjectDoc, bool) {
		if o, ok := added[id]; ok {
			return o, true
		}
		o, ok := s.objects[id]
		return o, ok
	}

	// Build a set of existing connection keys only when adding connections.
	var existingKeys map[string]struct{}
	if len(conns) > 0 {
		existingKeys = make(map[string]struct{})
		for _, bs := range s.bindings {
			for _, b := range bs {
				if b.removed {
					continue
				}
				existingKeys[b.dedupKey] = struct{}{}
			}
		}
	}

	vs := makeVarSchema(s.rules.Vars, s.varsDoc)
	bs, err := bindConnectionSlice(conns, lookupObj, s.reg, existingKeys, true, s.layerNames, vs, s.rules.Funcs)
	if err != nil {
		return nil, err
	}

	names := make([]map[string]memberRef, len(flat))
	for i, o := range flat {
		names[i] = eventNames(o, s.reg)
	}
	return &signalsAddPlan{
		objects:  flat,
		names:    names,
		bindings: bs,
	}, nil
}

// commitAdd applies a validated plan and optional entity map to s in place.
func (s *Signals) commitAdd(plan *signalsAddPlan, spawned map[string]entities.Entity) {
	if plan == nil {
		return
	}
	if s.objects == nil {
		s.objects = make(map[string]*ObjectDoc, len(plan.objects))
	}
	if s.names == nil {
		s.names = make(map[string]map[string]memberRef, len(plan.objects))
	}
	for i, o := range plan.objects {
		s.objects[o.ID] = o
		s.names[o.ID] = plan.names[i]
		s.addTimerObject(o)
		s.attachWildcardListeners(o, plan.names[i])
		if spawned != nil {
			if e, ok := spawned[o.ID]; ok && e != entities.Zero {
				if s.entityOf == nil {
					s.entityOf = make(map[string]entities.Entity)
				}
				if s.objectOf == nil {
					s.objectOf = make(map[entities.Entity]string)
				}
				s.entityOf[o.ID] = e
				s.objectOf[e] = o.ID
			}
		}
	}
	if len(plan.bindings) > 0 {
		if s.bindings == nil {
			s.bindings = make(map[bindKey][]*binding, len(plan.bindings))
		}
		if s.inBindings == nil {
			s.inBindings = make(map[string][]*binding, len(plan.bindings))
		}
		for _, b := range plan.bindings {
			if b.event.component == SceneHandlerSet {
				if s.names[b.source.ID] == nil {
					s.names[b.source.ID] = make(map[string]memberRef)
				}
				s.names[b.source.ID][b.event.key()] = b.event
			}
			k := bindKey{b.source.ID, b.event.key()}
			cur := s.bindings[k]
			if cur == nil {
				cur = s.popBindingSlice()
			}
			s.bindings[k] = append(cur, b)
			if b.target != nil {
				in := s.inBindings[b.target.ID]
				if in == nil {
					in = s.popBindingSlice()
				}
				s.inBindings[b.target.ID] = append(in, b)
			}
		}
	}
}

// addPooled registers pre-validated pooled objects, bindings, timers, and entities with zero allocations in steady state.
func (s *Signals) addPooled(objects []*ObjectDoc, evNames []map[string]memberRef, bindings []*binding, timers []*sceneTimer, entityIDs []string, entityVals []entities.Entity) {
	for i, o := range objects {
		s.objects[o.ID] = o
		s.names[o.ID] = evNames[i]
		s.attachWildcardListeners(o, evNames[i])
	}
	for _, t := range timers {
		if t != nil {
			s.registerSceneTimer(t)
		}
	}
	if len(entityVals) == len(entityIDs) {
		for i, id := range entityIDs {
			e := entityVals[i]
			if e != entities.Zero {
				if s.entityOf == nil {
					s.entityOf = make(map[string]entities.Entity)
				}
				if s.objectOf == nil {
					s.objectOf = make(map[entities.Entity]string)
				}
				s.entityOf[id] = e
				s.objectOf[e] = id
			}
		}
	}
	for _, b := range bindings {
		b.done = false
		b.removed = false
		if b.event.component == SceneHandlerSet {
			if s.names[b.source.ID] == nil {
				s.names[b.source.ID] = make(map[string]memberRef)
			}
			s.names[b.source.ID][b.event.key()] = b.event
		}
		k := bindKey{b.source.ID, b.event.key()}
		cur := s.bindings[k]
		if cur == nil {
			cur = s.popBindingSlice()
		}
		s.bindings[k] = append(cur, b)
		if b.target != nil {
			in := s.inBindings[b.target.ID]
			if in == nil {
				in = s.popBindingSlice()
			}
			s.inBindings[b.target.ID] = append(in, b)
		}
	}
}

// Remove removes every object named by ids from s in place, unwiring all connections from or to them, dropping their listeners, timers, animators, entity mappings, and any pending queued events they raised, while keeping pending events and once-connection state for all remaining objects intact. Removing an unknown or already-removed ID is a safe no-op.
func (s *Signals) Remove(ids ...string) {
	if s == nil || len(ids) == 0 {
		return
	}
	anyRemoved := false
	for _, id := range ids {
		if id == "" {
			continue
		}
		if _, ok := s.objects[id]; !ok {
			continue
		}
		anyRemoved = true

		// Remove outgoing bindings for id.
		if evs := s.names[id]; len(evs) > 0 {
			for _, m := range evs {
				if m.component == "" {
					continue
				}
				k := bindKey{id, m.key()}
				bs, ok := s.bindings[k]
				if !ok {
					continue
				}
				for _, b := range bs {
					b.removed = true
					if b.target != nil && b.target.ID != id {
						s.removeInBinding(b.target.ID, b)
					}
				}
				delete(s.bindings, k)
				if s.depth == 0 {
					s.putBindingSlice(bs)
				}
			}
		}

		// Remove incoming bindings targeting id.
		if ins, ok := s.inBindings[id]; ok {
			for _, b := range ins {
				if b.removed {
					continue
				}
				b.removed = true
				if b.source != nil {
					s.removeOutBinding(bindKey{b.source.ID, b.event.key()}, b)
				}
			}
			delete(s.inBindings, id)
			s.putBindingSlice(ins)
		}

		// Remove listener entries for id.
		if lents, ok := s.listenersByObj[id]; ok {
			for _, e := range lents {
				e.removed = true
				if s.depth > 0 {
					s.dirtyListeners = true
					continue
				}
				ek := e.event.key()
				list := s.listeners[ek]
				for i, cur := range list {
					if cur == e {
						copy(list[i:], list[i+1:])
						list[len(list)-1] = nil
						list = list[:len(list)-1]
						break
					}
				}
				if len(list) == 0 {
					delete(s.listeners, ek)
				} else {
					s.listeners[ek] = list
				}
			}
			delete(s.listenersByObj, id)
		}

		s.removeTimerObject(id)
		delete(s.animators, id)
		delete(s.hidden, id)
		if e, ok := s.entityOf[id]; ok {
			delete(s.entityOf, id)
			delete(s.objectOf, e)
		}
		delete(s.objects, id)
		delete(s.names, id)
	}

	// Drop any pending queued events raised by removed objects while preserving all others in order.
	if anyRemoved && len(s.queue) > 0 {
		kept := s.queue[:0]
		for _, q := range s.queue {
			if _, ok := s.objects[q.key.from]; !ok {
				continue
			}
			if q.listen != nil && q.listen.removed {
				continue
			}
			kept = append(kept, q)
		}
		clear(s.queue[len(kept):])
		s.queue = kept
	}
}

func (s *Signals) removeOutBinding(k bindKey, target *binding) {
	if s.depth > 0 {
		s.dirtyBindings = true
		return
	}
	bs, ok := s.bindings[k]
	if !ok {
		return
	}
	for i, b := range bs {
		if b == target {
			copy(bs[i:], bs[i+1:])
			bs[len(bs)-1] = nil
			bs = bs[:len(bs)-1]
			break
		}
	}
	if len(bs) == 0 {
		delete(s.bindings, k)
		s.putBindingSlice(bs)
	} else {
		s.bindings[k] = bs
	}
}

func (s *Signals) compactRemoved() {
	if s.dirtyBindings {
		s.dirtyBindings = false
		for k, bs := range s.bindings {
			kept := bs[:0]
			for _, b := range bs {
				if b == nil || b.removed {
					continue
				}
				kept = append(kept, b)
			}
			if len(kept) == 0 {
				delete(s.bindings, k)
				s.putBindingSlice(bs)
			} else if len(kept) < len(bs) {
				clear(bs[len(kept):])
				s.bindings[k] = kept
			}
		}
	}
	if s.dirtyListeners {
		s.dirtyListeners = false
		for ek, list := range s.listeners {
			kept := list[:0]
			for _, e := range list {
				if e == nil || e.removed {
					continue
				}
				kept = append(kept, e)
			}
			if len(kept) == 0 {
				delete(s.listeners, ek)
			} else if len(kept) < len(list) {
				clear(list[len(kept):])
				s.listeners[ek] = kept
			}
		}
	}
}

func (s *Signals) removeInBinding(targetID string, target *binding) {
	ins, ok := s.inBindings[targetID]
	if !ok {
		return
	}
	for i, b := range ins {
		if b == target {
			copy(ins[i:], ins[i+1:])
			ins[len(ins)-1] = nil
			ins = ins[:len(ins)-1]
			break
		}
	}
	if len(ins) == 0 {
		delete(s.inBindings, targetID)
		s.putBindingSlice(ins)
	} else {
		s.inBindings[targetID] = ins
	}
}

func (s *Signals) popBindingSlice() []*binding {
	n := len(s.bindingSlicePool)
	if n == 0 {
		return nil
	}
	bs := s.bindingSlicePool[n-1]
	s.bindingSlicePool[n-1] = nil
	s.bindingSlicePool = s.bindingSlicePool[:n-1]
	return bs[:0]
}

func (s *Signals) putBindingSlice(bs []*binding) {
	if cap(bs) == 0 {
		return
	}
	clear(bs[:cap(bs)])
	s.bindingSlicePool = append(s.bindingSlicePool, bs[:0])
}

// rebindDoc updates the stored *ObjectDoc pointer for id across objects, outgoing/incoming bindings, and listeners after BuiltScene.Doc's slice shifted or reallocated.
func (s *Signals) rebindDoc(id string, doc *ObjectDoc) {
	if s == nil || doc == nil {
		return
	}
	cur, ok := s.objects[id]
	if !ok || cur == doc {
		return
	}
	s.objects[id] = doc
	if evs := s.names[id]; len(evs) > 0 {
		for _, m := range evs {
			if m.component == "" {
				continue
			}
			for _, b := range s.bindings[bindKey{id, m.key()}] {
				b.source = doc
			}
		}
	}
	for _, b := range s.inBindings[id] {
		b.target = doc
	}
	for _, e := range s.listenersByObj[id] {
		e.source = doc
	}
}

// bindConnections checks the connections of doc, a valid scene that refers to no other scene file, against reg and returns them ready to call, in document order.
func bindConnections(doc *SceneDoc, reg *ComponentRegistry) ([]*binding, error) {
	return bindConnectionsWith(doc, reg, ConnectOptions{})
}

func bindConnectionsWith(doc *SceneDoc, reg *ComponentRegistry, opts ConnectOptions) ([]*binding, error) {
	if len(doc.Connections) == 0 {
		return nil, nil
	}
	objects := make(map[string]*ObjectDoc)
	layers := make(map[string]struct{}, len(doc.Layers))
	for li := range doc.Layers {
		layers[doc.Layers[li].Name] = struct{}{}
		indexObjects(doc.Layers[li].Objects, objects)
	}
	vs := makeVarSchema(opts.Vars, opts.VarsDoc)
	return bindConnectionSlice(doc.Connections, func(id string) (*ObjectDoc, bool) {
		o, ok := objects[id]
		return o, ok
	}, reg, nil, false, layers, vs, opts.Funcs)
}

func bindConnectionSlice(
	conns []ConnectionDoc,
	lookup func(id string) (*ObjectDoc, bool),
	reg *ComponentRegistry,
	existing map[string]struct{},
	requireFunc bool,
	layers map[string]struct{},
	vs *varSchema,
	funcs map[string]expr.Func,
) ([]*binding, error) {
	if len(conns) == 0 {
		return nil, nil
	}
	out := make([]*binding, 0, len(conns))
	seen := make(map[string]int, len(conns))
	for i := range conns {
		c := &conns[i]
		fail := func(field, arg, msg string) error {
			return &ConnectionError{Index: i, From: c.From, Event: c.Event, To: c.To, Handler: c.Handler, Field: field, Arg: arg, Msg: msg}
		}
		if c.From == "" {
			return nil, fail("from", "", "has an empty from")
		}
		if c.Event == "" {
			return nil, fail("event", "", "has an empty event")
		}
		if c.To == "" {
			return nil, fail("to", "", "has an empty to")
		}
		if c.Handler == "" {
			return nil, fail("handler", "", "has an empty handler")
		}
		if !validMemberRef(c.Event) {
			return nil, fail("event", "", fmt.Sprintf("event %q must be a name or component.name", c.Event))
		}
		if !validMemberRef(c.Handler) {
			return nil, fail("handler", "", fmt.Sprintf("handler %q must be a name or component.name", c.Handler))
		}
		src, ok := lookup(c.From)
		if !ok {
			return nil, fail("from", "", fmt.Sprintf("the scene has no object %q", c.From))
		}
		ev, msg := findMember(src, reg, c.Event, false)
		if msg != "" {
			return nil, fail("event", "", msg)
		}

		dst, hasDst := lookup(c.To)
		isGameTarget := !hasDst && c.To == GameTargetID
		if !hasDst && !isGameTarget {
			return nil, fail("to", "", fmt.Sprintf("the scene has no object %q", c.To))
		}

		var (
			hm         memberRef
			fn         HandlerFunc
			builtinDef *builtinHandlerDef
		)

		if isGameTarget {
			def, ok := lookupBuiltinGameHandler(c.Handler)
			if !ok {
				return nil, fail("handler", "", fmt.Sprintf("built-in target %q declares no handler %q (it has: %s)", GameTargetID, c.Handler, builtinGameHandlerNames()))
			}
			builtinDef = def
			hm = makeMemberRef(def.component, def.handler.Name)
		} else if comp, hName, qualified := strings.Cut(c.Handler, "."); qualified && comp == SceneHandlerSet && !hasComponent(dst, SceneHandlerSet) {
			def, ok := lookupBuiltinSceneHandler(hName)
			if !ok {
				return nil, fail("handler", "", fmt.Sprintf("built-in %q handler set declares no handler %q (it has: %s)", SceneHandlerSet, hName, builtinSceneHandlerNames()))
			}
			builtinDef = def
			hm = makeMemberRef(SceneHandlerSet, hName)
		} else if comp, hName, qualified := strings.Cut(c.Handler, "."); qualified && comp == ParticlesHandlerSet && dst.Particles != nil && !hasComponent(dst, ParticlesHandlerSet) {
			def, ok := lookupBuiltinParticlesHandler(hName)
			if !ok {
				return nil, fail("handler", "", fmt.Sprintf("built-in %q handler set declares no handler %q (it has: %s)", ParticlesHandlerSet, hName, builtinParticlesHandlerNames()))
			}
			builtinDef = def
			hm = makeMemberRef(ParticlesHandlerSet, hName)
		} else if !strings.Contains(c.Handler, ".") && dst.Particles != nil && !hasComponent(dst, ParticlesHandlerSet) {
			if def, ok := lookupBuiltinParticlesHandler(c.Handler); ok {
				var compMatches []memberRef
				for _, comp := range slices.Sorted(maps.Keys(dst.Components)) {
					if t := reg.lookup(comp); t != nil {
						if _, has := t.Handler(c.Handler); has {
							compMatches = append(compMatches, makeMemberRef(comp, c.Handler))
						}
					}
				}
				if len(compMatches) == 0 {
					builtinDef = def
					hm = makeMemberRef(ParticlesHandlerSet, c.Handler)
				} else {
					keys := make([]string, 0, len(compMatches)+1)
					for _, m := range compMatches {
						keys = append(keys, m.key())
					}
					keys = append(keys, ParticlesHandlerSet+"."+c.Handler)
					return nil, fail("handler", "", fmt.Sprintf("several components of object %q declare handler %q; write one of %s", dst.ID, c.Handler, strings.Join(keys, ", ")))
				}
			} else {
				hm, msg = findMember(dst, reg, c.Handler, true)
				if msg != "" {
					return nil, fail("handler", "", msg)
				}
				h, _ := reg.lookup(hm.component).Handler(hm.name)
				if requireFunc && h.Func == nil {
					return nil, fail("handler", "", fmt.Sprintf("handler %q of component type %q has no Func", hm.name, hm.component))
				}
				fn = h.Func
			}
		} else {
			hm, msg = findMember(dst, reg, c.Handler, true)
			if msg != "" {
				return nil, fail("handler", "", msg)
			}
			h, _ := reg.lookup(hm.component).Handler(hm.name)
			if requireFunc && h.Func == nil {
				return nil, fail("handler", "", fmt.Sprintf("handler %q of component type %q has no Func", hm.name, hm.component))
			}
			fn = h.Func
		}

		var (
			args     map[string]any
			argExprs map[string]*argExpr
		)
		if builtinDef != nil {
			var badArg, badMsg string
			args, argExprs, badArg, badMsg = checkBuiltinArgs(builtinDef, dst, c.Args, layers, reg, vs, funcs)
			if badMsg != "" {
				return nil, fail("args", badArg, badMsg)
			}
		} else {
			h, _ := reg.lookup(hm.component).Handler(hm.name)
			if len(h.Params) > 0 || len(c.Args) > 0 {
				args = make(map[string]any, len(h.Params))
			}
			for _, name := range slices.Sorted(maps.Keys(c.Args)) {
				p, ok := h.Param(name)
				if !ok {
					return nil, fail("args", name, unknownParamMsg(&h))
				}
				if s, isStr := c.Args[name].(string); isStr && p.Kind != FieldString {
					pCopy := p
					ae, errMsg := parseArgExpr(s, p.Kind, &pCopy, vs, funcs, false)
					if errMsg != "" {
						return nil, fail("args", name, errMsg)
					}
					if ae != nil {
						if argExprs == nil {
							argExprs = make(map[string]*argExpr)
						}
						argExprs[name] = ae
						args[name] = p.Default
						continue
					}
				}
				norm, msg := p.check(c.Args[name])
				if msg != "" {
					return nil, fail("args", name, msg)
				}
				args[name] = norm
			}
			for _, p := range h.Params {
				if _, set := args[p.Name]; !set {
					args[p.Name] = p.Default
				}
			}
		}

		when, err := compileWhen(c.When, vs, funcs)
		if err != nil {
			return nil, fail("when", "", err.Error())
		}

		key := connDedupKey(c.From, ev.key(), c.To, hm.key(), c.Args, c.When)
		if j, dup := seen[key]; dup {
			return nil, fail("handler", "", fmt.Sprintf("connects the same event and handler as connection %d", j))
		}
		if existing != nil {
			if _, dup := existing[key]; dup {
				return nil, fail("handler", "", "connects an event and handler already connected in Signals")
			}
		}
		seen[key] = i

		var bfn builtinHandlerFunc
		if builtinDef != nil {
			bfn = builtinDef.execFunc()
		}
		targetID := c.To
		if dst != nil {
			targetID = dst.ID
		}
		out = append(out, &binding{
			index:     i,
			source:    src,
			target:    dst,
			targetID:  targetID,
			event:     ev,
			handler:   hm,
			fn:        fn,
			builtinFn: bfn,
			args:      args,
			argExprs:  argExprs,
			once:      c.Once,
			when:      when,
			dedupKey:  key,
		})
	}
	return out, nil
}

func hasComponent(o *ObjectDoc, name string) bool {
	if o == nil || o.Components == nil {
		return false
	}
	_, ok := o.Components[name]
	return ok
}

// connDedupKey builds a deterministic canonical key for duplicate connection detection, combining
// endpoints, event, handler, raw arguments, and trimmed When condition so distinct rules on the
// same event and handler (such as two vars.add or scene.set calls, or opposite When branches) are allowed.
func connDedupKey(from, ev, to, hm string, args map[string]any, when string) string {
	var b strings.Builder
	b.WriteString(from)
	b.WriteByte(0)
	b.WriteString(ev)
	b.WriteByte(0)
	b.WriteString(to)
	b.WriteByte(0)
	b.WriteString(hm)
	b.WriteByte(0)
	b.WriteString(strings.TrimSpace(when))
	if len(args) > 0 {
		for _, k := range slices.Sorted(maps.Keys(args)) {
			b.WriteByte(1)
			b.WriteString(k)
			b.WriteByte('=')
			fmt.Fprintf(&b, "%T:%v", args[k], args[k])
		}
	}
	return b.String()
}

// validateConnectionRules checks connection When expressions, expression-valued Args, and built-in
// game/scene handlers against vars and funcs when no ComponentRegistry is provided.
func validateConnectionRules(doc *SceneDoc, vars *flow.VarsDoc, funcs map[string]expr.Func) error {
	if doc == nil || len(doc.Connections) == 0 || vars == nil {
		return nil
	}
	return validateConnectionRulesSchema(doc, makeVarSchema(nil, vars), funcs)
}

func validateConnectionRulesSchema(doc *SceneDoc, vs *varSchema, funcs map[string]expr.Func) error {
	if doc == nil || len(doc.Connections) == 0 || vs == nil {
		return nil
	}
	objects := make(map[string]*ObjectDoc)
	layers := make(map[string]struct{}, len(doc.Layers))
	for li := range doc.Layers {
		layers[doc.Layers[li].Name] = struct{}{}
		indexObjects(doc.Layers[li].Objects, objects)
	}
	for i := range doc.Connections {
		c := &doc.Connections[i]
		fail := func(field, arg, msg string) error {
			return &ConnectionError{Index: i, From: c.From, Event: c.Event, To: c.To, Handler: c.Handler, Field: field, Arg: arg, Msg: msg}
		}
		if _, err := compileWhen(c.When, vs, funcs); err != nil {
			return fail("when", "", err.Error())
		}
		dst, hasDst := objects[c.To]
		if !hasDst && c.To == GameTargetID {
			def, ok := lookupBuiltinGameHandler(c.Handler)
			if !ok {
				return fail("handler", "", fmt.Sprintf("built-in target %q declares no handler %q (it has: %s)", GameTargetID, c.Handler, builtinGameHandlerNames()))
			}
			if _, _, badArg, badMsg := checkBuiltinArgs(def, nil, c.Args, layers, nil, vs, funcs); badMsg != "" {
				return fail("args", badArg, badMsg)
			}
		} else if comp, hName, qualified := strings.Cut(c.Handler, "."); qualified && comp == SceneHandlerSet && !hasComponent(dst, SceneHandlerSet) {
			def, ok := lookupBuiltinSceneHandler(hName)
			if !ok {
				return fail("handler", "", fmt.Sprintf("built-in %q handler set declares no handler %q (it has: %s)", SceneHandlerSet, hName, builtinSceneHandlerNames()))
			}
			if _, _, badArg, badMsg := checkBuiltinArgs(def, dst, c.Args, layers, nil, vs, funcs); badMsg != "" {
				return fail("args", badArg, badMsg)
			}
		} else if comp, hName, qualified := strings.Cut(c.Handler, "."); qualified && comp == ParticlesHandlerSet && dst != nil && dst.Particles != nil && !hasComponent(dst, ParticlesHandlerSet) {
			def, ok := lookupBuiltinParticlesHandler(hName)
			if !ok {
				return fail("handler", "", fmt.Sprintf("built-in %q handler set declares no handler %q (it has: %s)", ParticlesHandlerSet, hName, builtinParticlesHandlerNames()))
			}
			if _, _, badArg, badMsg := checkBuiltinArgs(def, dst, c.Args, layers, nil, vs, funcs); badMsg != "" {
				return fail("args", badArg, badMsg)
			}
		} else if !strings.Contains(c.Handler, ".") && dst != nil && dst.Particles != nil && !hasComponent(dst, ParticlesHandlerSet) {
			if def, ok := lookupBuiltinParticlesHandler(c.Handler); ok {
				if _, _, badArg, badMsg := checkBuiltinArgs(def, dst, c.Args, layers, nil, vs, funcs); badMsg != "" {
					return fail("args", badArg, badMsg)
				}
			}
		}
	}
	return nil
}

// findMember finds the event (or, when handler is true, the handler) that name, a bare name or "component.name", names on o, and returns a message saying what is wrong when no registered component of o, or more than one, declares it.
func findMember(o *ObjectDoc, reg *ComponentRegistry, name string, handler bool) (memberRef, string) {
	noun := "event"
	if handler {
		noun = "handler"
	}
	declares := func(t *ComponentType, n string) bool {
		if handler {
			_, ok := t.Handler(n)
			return ok
		}
		_, ok := t.Event(n)
		return ok
	}
	if comp, n, qualified := strings.Cut(name, "."); qualified {
		if !handler && comp == SceneHandlerSet && !hasComponent(o, SceneHandlerSet) {
			return makeMemberRef(SceneHandlerSet, n), ""
		}
		if !handler && comp == ParticlesHandlerSet && (o.Particles != nil || o.Particles3D != nil) && !hasComponent(o, ParticlesHandlerSet) {
			if n != "finished" {
				return memberRef{}, fmt.Sprintf("built-in %q event set declares no event %q (it has: particles.finished)", ParticlesHandlerSet, n)
			}
			return makeMemberRef(ParticlesHandlerSet, n), ""
		}
		if _, has := o.Components[comp]; !has {
			return memberRef{}, fmt.Sprintf("object %q has no component %q", o.ID, comp)
		}
		t := reg.lookup(comp)
		if t == nil {
			return memberRef{}, fmt.Sprintf("component %q of object %q is not registered", comp, o.ID)
		}
		if !declares(t, n) {
			return memberRef{}, fmt.Sprintf("component type %q declares no %s %q", comp, noun, n)
		}
		return makeMemberRef(comp, n), ""
	}
	var found []memberRef
	var all []string
	for _, comp := range slices.Sorted(maps.Keys(o.Components)) {
		t := reg.lookup(comp)
		if t == nil {
			continue
		}
		if declares(t, name) {
			found = append(found, makeMemberRef(comp, name))
		}
		if handler {
			for _, h := range t.Handlers {
				all = append(all, comp+"."+h.Name)
			}
		} else {
			for _, e := range t.Events {
				all = append(all, comp+"."+e.Name)
			}
		}
	}
	if !handler && (o.Particles != nil || o.Particles3D != nil) && !hasComponent(o, ParticlesHandlerSet) {
		if name == "finished" {
			found = append(found, makeMemberRef(ParticlesHandlerSet, "finished"))
		}
		all = append(all, ParticlesHandlerSet+".finished")
	}
	switch len(found) {
	case 1:
		return found[0], ""
	case 0:
		if len(all) == 0 {
			return memberRef{}, fmt.Sprintf("no registered component of object %q declares %s %q (it has no %ss)", o.ID, noun, name, noun)
		}
		return memberRef{}, fmt.Sprintf("no registered component of object %q declares %s %q (it has: %s)", o.ID, noun, name, strings.Join(all, ", "))
	default:
		keys := make([]string, len(found))
		for i, m := range found {
			keys[i] = m.key()
		}
		return memberRef{}, fmt.Sprintf("several components of object %q declare %s %q; write one of %s", o.ID, noun, name, strings.Join(keys, ", "))
	}
}

func unknownParamMsg(h *Handler) string {
	if len(h.Params) == 0 {
		return fmt.Sprintf("unknown argument (handler %q has no params)", h.Name)
	}
	names := make([]string, len(h.Params))
	for i, p := range h.Params {
		names[i] = p.Name
	}
	return fmt.Sprintf("unknown argument (params: %s)", strings.Join(names, ", "))
}

// normalizeEvents checks the events of the component type owner names and returns a copy of them.
func normalizeEvents(owner string, events []Event) ([]Event, error) {
	seen := make(map[string]struct{}, len(events))
	for i, e := range events {
		if err := checkMemberName(owner, "event", i, e.Name, seen); err != nil {
			return nil, err
		}
	}
	return slices.Clone(events), nil
}

// normalizeHandlers checks the handlers of the component type owner names and returns copies of them with their params normalized.
func normalizeHandlers(owner string, handlers []Handler) ([]Handler, error) {
	if handlers == nil {
		return nil, nil
	}
	out := make([]Handler, len(handlers))
	seen := make(map[string]struct{}, len(handlers))
	for i, h := range handlers {
		if err := checkMemberName(owner, "handler", i, h.Name, seen); err != nil {
			return nil, err
		}
		params, err := normalizeFields(fmt.Sprintf("%s handler %q", owner, h.Name), "param", h.Params)
		if err != nil {
			return nil, err
		}
		out[i] = h
		if h.Params == nil {
			params = nil
		}
		out[i].Params = params
	}
	return out, nil
}

// checkMemberName checks the name of the i-th event or handler (noun) of owner and records it in seen.
func checkMemberName(owner, noun string, i int, name string, seen map[string]struct{}) error {
	if name == "" {
		return fmt.Errorf("sceneformat: %s %s %d has an empty name", owner, noun, i)
	}
	if strings.Contains(name, ".") {
		return fmt.Errorf("sceneformat: %s %s %q must not contain a dot", owner, noun, name)
	}
	if _, dup := seen[name]; dup {
		return fmt.Errorf("sceneformat: %s has duplicate %s %q", owner, noun, name)
	}
	seen[name] = struct{}{}
	return nil
}

// validMemberRef reports whether name is an event or handler name as a connection writes it: a bare name, or a component and a name joined by one dot.
func validMemberRef(name string) bool {
	comp, n, qualified := strings.Cut(name, ".")
	if !qualified {
		return name != ""
	}
	return comp != "" && n != "" && !strings.Contains(n, ".")
}

// validateConnections checks the connections of doc without a registry: every field set, event and handler written as a name or component.name, arguments that are bools, finite numbers or strings, no connection repeated, built-in game and scene.* handlers valid, and, in a scene that refers to no other scene file, From and To naming objects among ids (or To naming the built-in "game" target).
func validateConnections(doc *SceneDoc, ids map[string]struct{}) error {
	if len(doc.Connections) == 0 {
		return nil
	}
	selfContained := !doc.RefersToScenes()
	var objects map[string]*ObjectDoc
	var layers map[string]struct{}
	if selfContained {
		objects = make(map[string]*ObjectDoc, len(ids))
		layers = make(map[string]struct{}, len(doc.Layers))
		for li := range doc.Layers {
			layers[doc.Layers[li].Name] = struct{}{}
			indexObjects(doc.Layers[li].Objects, objects)
		}
	}
	seen := make(map[string]int, len(doc.Connections))
	for i := range doc.Connections {
		c := &doc.Connections[i]
		cp := []string{"connections", strconv.Itoa(i)}
		for _, f := range []struct{ field, v string }{{"from", c.From}, {"event", c.Event}, {"to", c.To}, {"handler", c.Handler}} {
			if f.v == "" {
				return fieldErr(at(cp, f.field), "sceneformat: connection %d has an empty %s", i, f.field)
			}
		}
		if !validMemberRef(c.Event) {
			return fieldErr(at(cp, "event"), "sceneformat: connection %d event %q must be a name or component.name", i, c.Event)
		}
		if !validMemberRef(c.Handler) {
			return fieldErr(at(cp, "handler"), "sceneformat: connection %d handler %q must be a name or component.name", i, c.Handler)
		}
		_, hasToObj := ids[c.To]
		isGameTarget := !hasToObj && c.To == GameTargetID
		if selfContained {
			if _, ok := ids[c.From]; !ok {
				return fieldErr(at(cp, "from"), "sceneformat: connection %d from %q names no object of the scene", i, c.From)
			}
			if !hasToObj && !isGameTarget {
				return fieldErr(at(cp, "to"), "sceneformat: connection %d to %q names no object of the scene", i, c.To)
			}
		}
		if _, err := parseWhen(c.When); err != nil {
			return fieldErr(at(cp, "when"), "sceneformat: connection %d: %v", i, err)
		}
		for _, name := range slices.Sorted(maps.Keys(c.Args)) {
			if name == "" {
				return fieldErr(at(cp, "args"), "sceneformat: connection %d has an argument with an empty name", i)
			}
			if !scalarArg(c.Args[name]) {
				return fieldErr(at(cp, "args", name), "sceneformat: connection %d argument %q must be a bool, a finite number or a string, got %s", i, name, describeValue(c.Args[name]))
			}
		}
		if isGameTarget {
			def, ok := lookupBuiltinGameHandler(c.Handler)
			if !ok {
				return fieldErr(at(cp, "handler"), "sceneformat: connection %d built-in target %q declares no handler %q (it has: %s)", i, GameTargetID, c.Handler, builtinGameHandlerNames())
			}
			if _, _, badArg, badMsg := checkBuiltinArgs(def, nil, c.Args, layers, nil, nil, nil); badMsg != "" {
				if badArg != "" {
					return fieldErr(at(cp, "args", badArg), "sceneformat: connection %d argument %q: %s", i, badArg, badMsg)
				}
				return fieldErr(at(cp, "args"), "sceneformat: connection %d: %s", i, badMsg)
			}
		} else if comp, hName, qualified := strings.Cut(c.Handler, "."); qualified && comp == SceneHandlerSet {
			var dst *ObjectDoc
			if objects != nil {
				dst = objects[c.To]
			}
			if !hasComponent(dst, SceneHandlerSet) {
				def, ok := lookupBuiltinSceneHandler(hName)
				if !ok {
					return fieldErr(at(cp, "handler"), "sceneformat: connection %d built-in %q handler set declares no handler %q (it has: %s)", i, SceneHandlerSet, hName, builtinSceneHandlerNames())
				}
				if _, _, badArg, badMsg := checkBuiltinArgs(def, dst, c.Args, layers, nil, nil, nil); badMsg != "" {
					if badArg != "" {
						return fieldErr(at(cp, "args", badArg), "sceneformat: connection %d argument %q: %s", i, badArg, badMsg)
					}
					return fieldErr(at(cp, "args"), "sceneformat: connection %d: %s", i, badMsg)
				}
			}
		} else if comp, hName, qualified := strings.Cut(c.Handler, "."); qualified && comp == ParticlesHandlerSet {
			var dst *ObjectDoc
			if objects != nil {
				dst = objects[c.To]
			}
			if dst != nil && dst.Particles != nil && !hasComponent(dst, ParticlesHandlerSet) {
				def, ok := lookupBuiltinParticlesHandler(hName)
				if !ok {
					return fieldErr(at(cp, "handler"), "sceneformat: connection %d built-in %q handler set declares no handler %q (it has: %s)", i, ParticlesHandlerSet, hName, builtinParticlesHandlerNames())
				}
				if _, _, badArg, badMsg := checkBuiltinArgs(def, dst, c.Args, layers, nil, nil, nil); badMsg != "" {
					if badArg != "" {
						return fieldErr(at(cp, "args", badArg), "sceneformat: connection %d argument %q: %s", i, badArg, badMsg)
					}
					return fieldErr(at(cp, "args"), "sceneformat: connection %d: %s", i, badMsg)
				}
			}
		}
		key := connDedupKey(c.From, c.Event, c.To, c.Handler, c.Args, c.When)
		if j, dup := seen[key]; dup {
			return fieldErr(cp, "sceneformat: connection %d repeats connection %d", i, j)
		}
		seen[key] = i
	}
	return nil
}

// scalarArg reports whether v is a value a connection argument may hold.
func scalarArg(v any) bool {
	switch x := v.(type) {
	case bool, string:
		return true
	case float64:
		return !math.IsNaN(x) && !math.IsInf(x, 0)
	case float32:
		return isFinite(x)
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return true
	default:
		return false
	}
}

// locateConnectionError sets the line and column of err, when it is a *ConnectionError, from the scene's YAML node tree.
func locateConnectionError(root *yaml.Node, err error) {
	var ce *ConnectionError
	if !errors.As(err, &ce) {
		return
	}
	n := resolveAlias(root)
	if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
		n = resolveAlias(n.Content[0])
	}
	seq := mappingValue(n, "connections")
	if seq == nil || seq.Kind != yaml.SequenceNode || ce.Index >= len(seq.Content) {
		return
	}
	c := resolveAlias(seq.Content[ce.Index])
	pos := c
	if v := mappingValue(c, ce.Field); v != nil {
		pos = v
		if ce.Arg != "" {
			if a := mappingValue(v, ce.Arg); a != nil {
				pos = a
			}
		}
	}
	ce.Line, ce.Column = pos.Line, pos.Column
}

// cloneConnections deep copies conns, their arguments included.
func cloneConnections(conns []ConnectionDoc) []ConnectionDoc {
	if conns == nil {
		return nil
	}
	out := make([]ConnectionDoc, len(conns))
	for i, c := range conns {
		out[i] = c
		out[i].Args = cloneAnyMap(c.Args)
	}
	return out
}
