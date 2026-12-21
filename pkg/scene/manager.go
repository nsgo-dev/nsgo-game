package scene

import (
	"reflect"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
)

// Loader is an asynchronous resource group (such as *assets.Group) that
// Manager.SwitchWhenLoaded loads before switching scenes.
type Loader interface {
	// Name returns the group's name.
	Name() string
	// Load starts loading the group asynchronously and invokes onDone on the
	// engine goroutine once finished.
	Load(onDone func(error))
	// Progress returns loading progress in [0, 1].
	Progress() float64
	// Loading reports whether the group is currently loading.
	Loading() bool
	// Done reports whether every asset in the group finished loading without error.
	Done() bool
	// Err returns the error that stopped the group's last load, or nil.
	Err() error
}

func isNilLoader(l Loader) bool {
	if l == nil {
		return true
	}
	v := reflect.ValueOf(l)
	switch v.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return v.IsNil()
	}
	return false
}

// Controller defines a managed scene's lifecycle, update, view, and draw hooks.
//
// All fields are optional. When View is set, Manager.View mounts the returned node (such as a 3D gpu.View, an Overlay3D.View, or a native UI tree) in the scene's view scope and unmounts it when the scene exits. When View is nil, Manager.View renders the scene through a 2D core.Canvas using Draw or Scene. When Draw is nil and Scene is non-nil, Manager draws Scene automatically; when Update is nil and Scene is non-nil, Manager updates Scene automatically.
type Controller struct {
	// Scene is an optional Scene drawn and updated when Draw or Update is nil, and targeted by Manager.DispatchPress and Manager.DispatchTouch.
	Scene *Scene
	// Transparent, when true on a pushed overlay scene, lets Manager.Draw and Manager.View also show the underlying scene(s) first.
	Transparent bool
	// View optionally builds a native NSGo view tree for this scene, such as a 3D gpu.View or Overlay3D.View, when Manager.View mounts the scene.
	//
	// Its cx is the mounted row's scope, not the child scope Enter receives: when the scene leaves the Manager, Exit runs and Enter's scope is disposed first, and the row (with everything created under View's cx) is unmounted right after, within the same Switch, Pop, or transition step, so no frame or OnFrame callback runs in between. State that View's nodes read every frame should therefore be created in View or on the Manager's parent scope rather than under Enter's cx.
	View func(cx *core.Scope) core.Node
	// Enter runs once when the scene becomes active, with a child Scope owned by the Manager.
	// Loops, signals, effects, timers, and cleanups created under cx are automatically disposed when the scene exits.
	Enter func(cx *core.Scope)
	// Exit runs once when the scene leaves the Manager (by Switch, Pop, PopWithTransition, or disposing the Manager's Scope).
	Exit func()
	// Pause runs when another scene is pushed on top of this scene.
	Pause func()
	// Resume runs when the scene on top of this scene is popped.
	Resume func()
	// Update advances the scene by one fixed step dt while it is the active top scene.
	Update func(dt time.Duration)
	// Draw records the scene's frame into d; alpha is the interpolation fraction in [0, 1).
	Draw func(d *core.Drawing, alpha float64)
}

type managedScene struct {
	id     uint64
	ctrl   *Controller
	scope  *core.Scope
	exited bool
	paused bool
}

type activeTransition struct {
	tr       *Transition
	old      []*managedScene
	toExit   []*managedScene
	toResume *managedScene
	isPop    bool
	progress float64
	stop     func()

	scope      *core.Scope
	oldOff     *core.OffscreenImage
	newOff     *core.OffscreenImage
	curOldDraw func(*core.Drawing)
	curNewDraw func(*core.Drawing)
}

func (at *activeTransition) invalidateOffscreens() {
	if at == nil {
		return
	}
	if at.oldOff != nil && !at.oldOff.Released() {
		at.oldOff.Invalidate()
	}
	if at.newOff != nil && !at.newOff.Released() {
		at.newOff.Invalidate()
	}
}

func (at *activeTransition) dispose() {
	if at == nil {
		return
	}
	if at.stop != nil {
		at.stop()
		at.stop = nil
	}
	if at.oldOff != nil {
		at.oldOff.Release()
		at.oldOff = nil
	}
	if at.newOff != nil {
		at.newOff.Release()
		at.newOff = nil
	}
	at.curOldDraw = nil
	at.curNewDraw = nil
	if at.scope != nil && !at.scope.Disposed() {
		at.scope.Dispose()
	}
	at.scope = nil
}

func (at *activeTransition) captureOffscreen(size core.Size, drawOld, drawNew func(*core.Drawing)) (oldSrc, newSrc core.ImageSource) {
	if at == nil || at.scope == nil || at.scope.Disposed() || !validTransitionSize(size) {
		return core.ImageSource{}, core.ImageSource{}
	}
	at.curOldDraw = drawOld
	at.curNewDraw = drawNew
	defer func() {
		at.curOldDraw = nil
		at.curNewDraw = nil
	}()
	at.scope.Run(func() {
		core.Untracked(at.scope, func() struct{} {
			if at.oldOff == nil || at.oldOff.Released() {
				at.oldOff = at.scope.NewOffscreenImage(size, 0, func(dst *core.Drawing) {
					if at.curOldDraw != nil {
						at.curOldDraw(dst)
					}
				})
			} else {
				at.oldOff.Resize(size, 0)
				at.oldOff.Invalidate()
			}
			if at.newOff == nil || at.newOff.Released() {
				at.newOff = at.scope.NewOffscreenImage(size, 0, func(dst *core.Drawing) {
					if at.curNewDraw != nil {
						at.curNewDraw(dst)
					}
				})
			} else {
				at.newOff.Resize(size, 0)
				at.newOff.Invalidate()
			}
			oldSrc = at.oldOff.Source()
			newSrc = at.newOff.Source()
			return struct{}{}
		})
	})
	return oldSrc, newSrc
}

// Manager owns a stack of scenes under a core.Scope, driving their lifecycle hooks, child-scope disposal, view mounting for 2D and 3D scenes, shared input, and animated transitions.
//
// Audio needs no Manager support to outlive a switch: a sound.Mixer created on the Manager's parent scope (the cx passed to NewManager, or an ancestor of it) is not disposed when scenes exit, so its music keeps playing and its SFX groups stay live while scenes reach it through their own closures. A Mixer created under a scene's Enter scope is disposed with that scene.
type Manager struct {
	// Actions is an optional input action map shared across all 2D and 3D scenes managed by this Manager.
	//
	// When non-nil, Manager.View attaches Actions to its persistent stage view so touch, mouse, pointer-lock, and focused key input survive scene switches without re-binding. Set Actions before calling Manager.View: the stage is wired once when View builds it, so assigning Actions afterwards attaches nothing. Key events reach the stage only while it holds focus (focus it through HostOptions.Ref); to read keys regardless of focus, also call Actions.WatchKeys on the Manager's scope. Switch, Push, PushWithTransition, Pop, and PopWithTransition call Actions.Reset() by default (unless KeepInputOnSwitch is true) so transient press edges and held keys do not leak into the newly active scene while bindings, axes, and pointer lock remain intact.
	Actions *input.Actions
	// KeepInputOnSwitch, when true, skips calling Actions.Reset() on Switch, Push, PushWithTransition, Pop, and PopWithTransition so held keys and buttons stay continuously active across scene changes.
	KeepInputOnSwitch bool
	// OnLoadError, when non-nil, is called on the engine goroutine if a group passed to SwitchWhenLoaded fails to load. The current scene stays active.
	OnLoadError func(error)
	// LoadingView, when non-nil, builds an overlay node shown by Manager.View while SwitchWhenLoaded is waiting for a group to load. When nil, the current scene keeps rendering until the load finishes.
	LoadingView func(cx *core.Scope, g Loader) core.Node

	cx              *core.Scope
	rev             *core.Signal[uint64]
	entriesRev      *core.Signal[uint64]
	nextID          uint64
	opGen           uint64
	stack           []*managedScene
	trans           *activeTransition
	loadGen         uint64
	pendingGroup    Loader
	loadWatchScope  *core.Scope
	loadingGroupSig *core.Signal[Loader]
	loadErrSig      *core.Signal[error]
}

// NewManager returns a Manager whose scenes run inside child scopes of cx.
// Disposing cx exits any active scenes and cancels any running transition.
func NewManager(cx *core.Scope) *Manager {
	m := &Manager{cx: cx}
	if cx != nil {
		cx.Run(func() {
			m.rev = core.NewSignal[uint64](cx, 0)
			m.entriesRev = core.NewSignal[uint64](cx, 0)
			m.loadingGroupSig = core.NewSignalFunc[Loader](cx, nil, func(a, b Loader) bool {
				return a == nil && b == nil
			})
			m.loadErrSig = core.NewSignalFunc[error](cx, nil, func(a, b error) bool {
				return a == nil && b == nil
			})
			cx.Cleanup(func() {
				m.disposeAll()
			})
		})
	}
	return m
}

func (m *Manager) nextOpGen() uint64 {
	m.opGen++
	return m.opGen
}

func (m *Manager) cancelPendingLoad() {
	m.loadGen++
	m.pendingGroup = nil
	if m.loadWatchScope != nil {
		if !m.loadWatchScope.Disposed() {
			m.loadWatchScope.Dispose()
		}
		m.loadWatchScope = nil
	}
	if m.loadingGroupSig != nil && m.cx != nil && !m.cx.Disposed() {
		m.loadingGroupSig.Set(nil)
	}
}

func (m *Manager) disposeAll() {
	m.nextOpGen()
	m.cancelPendingLoad()
	for m.trans != nil {
		t := m.trans
		m.trans = nil
		t.dispose()
		for i := len(t.toExit) - 1; i >= 0; i-- {
			m.exitScene(t.toExit[i])
		}
	}
	for len(m.stack) > 0 {
		stack := m.stack
		m.stack = nil
		for i := len(stack) - 1; i >= 0; i-- {
			m.exitScene(stack[i])
		}
	}
}

func (m *Manager) newManagedScene(ctrl *Controller) *managedScene {
	var child *core.Scope
	m.cx.Run(func() {
		child = m.cx.Child()
	})
	m.nextID++
	return &managedScene{id: m.nextID, ctrl: ctrl, scope: child}
}

func (m *Manager) runEnter(ms *managedScene) {
	if ms == nil || ms.exited || ms.ctrl == nil || ms.ctrl.Enter == nil || ms.scope == nil || ms.scope.Disposed() {
		return
	}
	ms.scope.Run(func() {
		ms.ctrl.Enter(ms.scope)
	})
}

func (m *Manager) pauseScene(ms *managedScene) {
	if ms == nil || ms.exited || ms.paused || ms.scope == nil || ms.scope.Disposed() {
		return
	}
	ms.paused = true
	if ms.ctrl != nil && ms.ctrl.Pause != nil {
		ms.scope.Run(func() {
			ms.ctrl.Pause()
		})
	}
}

func (m *Manager) resumeScene(ms *managedScene) {
	if ms == nil || ms.exited || !ms.paused || ms.scope == nil || ms.scope.Disposed() {
		return
	}
	ms.paused = false
	if ms.ctrl != nil && ms.ctrl.Resume != nil {
		ms.scope.Run(func() {
			ms.ctrl.Resume()
		})
	}
}

func (m *Manager) exitScene(ms *managedScene) {
	if ms == nil || ms.exited {
		return
	}
	ms.exited = true
	ms.paused = false
	if ms.ctrl != nil && ms.ctrl.Exit != nil {
		if ms.scope != nil && !ms.scope.Disposed() {
			ms.scope.Run(func() {
				ms.ctrl.Exit()
			})
		} else {
			ms.ctrl.Exit()
		}
	}
	if ms.scope != nil && !ms.scope.Disposed() {
		ms.scope.Dispose()
	}
}

func (m *Manager) finishTransition() {
	if m.trans == nil {
		return
	}
	t := m.trans
	m.trans = nil
	t.dispose()
	for i := len(t.toExit) - 1; i >= 0; i-- {
		m.exitScene(t.toExit[i])
	}
	if t.toResume != nil && !t.toResume.exited && len(m.stack) > 0 && m.stack[len(m.stack)-1] == t.toResume {
		m.resumeScene(t.toResume)
	}
	m.bumpEntries()
	m.bump()
}

func (m *Manager) interruptTransitions() {
	for m.trans != nil && m.cx != nil && !m.cx.Disposed() {
		m.finishTransition()
	}
}

func (m *Manager) startTransition(at *activeTransition) {
	if at.tr != nil && at.tr.needsOffscreen() {
		m.cx.Run(func() {
			at.scope = m.cx.Child()
		})
	}
	m.trans = at
	m.cx.Run(func() {
		at.stop = m.cx.Animate(at.tr.Duration, core.Linear, func(raw float64) {
			if m.trans != at {
				return
			}
			if raw >= 1 {
				m.finishTransition()
				return
			}
			at.progress = clamp01(at.tr.Curve.At(raw))
			at.invalidateOffscreens()
			m.bump()
		})
	})
	m.bumpEntries()
	m.bump()
}

func (m *Manager) bump() {
	if m.rev == nil || m.cx == nil || m.cx.Disposed() {
		return
	}
	m.rev.Set(m.rev.GetUntracked() + 1)
}

func (m *Manager) bumpEntries() {
	if m.entriesRev == nil || m.cx == nil || m.cx.Disposed() {
		return
	}
	m.entriesRev.Set(m.entriesRev.GetUntracked() + 1)
}

func (m *Manager) resetInput() {
	if m.Actions != nil && !m.KeepInputOnSwitch {
		m.Actions.Reset()
	}
}

// Invalidate marks the manager's 2D canvases dirty so they redraw on the next frame without rebuilding or unmounting mounted 3D views.
func (m *Manager) Invalidate() {
	if m == nil {
		return
	}
	if m.trans != nil {
		m.trans.invalidateOffscreens()
	}
	m.bump()
}

// Switch replaces the current scene stack with next.
//
// When transition is nil or has a non-positive Duration, the old scenes exit and dispose their child scopes immediately before next enters.
// When transition has a positive Duration, next enters immediately while the old scenes remain alive to render until the transition completes on the frame clock, at which point the old scenes exit and dispose their child scopes.
func (m *Manager) Switch(next *Controller, transition *Transition) {
	if m == nil || m.cx == nil || m.cx.Disposed() {
		return
	}
	m.cancelPendingLoad()
	m.interruptTransitions()
	if m.cx.Disposed() {
		return
	}
	gen := m.nextOpGen()
	old := m.stack
	m.stack = nil
	m.resetInput()

	if next == nil {
		for i := len(old) - 1; i >= 0; i-- {
			m.exitScene(old[i])
		}
		if !m.cx.Disposed() && m.opGen == gen {
			m.bumpEntries()
			m.bump()
		}
		return
	}

	if transition == nil || transition.Duration <= 0 {
		for i := len(old) - 1; i >= 0; i-- {
			m.exitScene(old[i])
		}
		if m.cx.Disposed() || m.opGen != gen {
			return
		}
		ms := m.newManagedScene(next)
		m.stack = []*managedScene{ms}
		m.runEnter(ms)
		if !m.cx.Disposed() && m.opGen == gen {
			m.bumpEntries()
			m.bump()
		}
		return
	}

	ms := m.newManagedScene(next)
	m.stack = []*managedScene{ms}
	at := &activeTransition{
		tr:       transition,
		old:      old,
		toExit:   old,
		progress: 0,
	}
	m.trans = at
	m.runEnter(ms)
	if m.cx.Disposed() || m.opGen != gen || m.trans != at {
		return
	}
	m.startTransition(at)
}

// SwitchWhenLoaded loads g (such as an *assets.Group) in the background while
// keeping the current scene active (and mounting Manager.LoadingView when set
// in Manager.View), then calls next on the engine goroutine and switches to the
// returned Controller with transition once g finishes loading.
//
// If g fails to load, the current scene remains active, LoadErr records the
// error, and OnLoadError is called when non-nil. If Switch, Push,
// PushWithTransition, Pop, PopWithTransition, Reload, or another
// SwitchWhenLoaded runs before g completes, or if g is released while loading,
// the pending switch is cancelled. Passing a nil group switches immediately.
func (m *Manager) SwitchWhenLoaded(g Loader, next func() *Controller, transition *Transition) {
	if m == nil || m.cx == nil || m.cx.Disposed() {
		return
	}
	m.cancelPendingLoad()
	if m.loadErrSig != nil {
		m.loadErrSig.Set(nil)
	}
	if isNilLoader(g) {
		var ctrl *Controller
		if next != nil {
			ctrl = next()
		}
		m.Switch(ctrl, transition)
		return
	}
	gen := m.loadGen
	m.pendingGroup = g
	if m.loadingGroupSig != nil {
		m.loadingGroupSig.Set(g)
	}
	g.Load(func(err error) {
		if m.cx == nil || m.cx.Disposed() || m.loadGen != gen {
			return
		}
		m.cancelPendingLoad()
		if err != nil {
			if m.loadErrSig != nil {
				m.loadErrSig.Set(err)
			}
			if m.OnLoadError != nil {
				m.OnLoadError(err)
			}
			return
		}
		var ctrl *Controller
		if next != nil {
			ctrl = next()
		}
		m.Switch(ctrl, transition)
	})
	if m.loadGen == gen && m.pendingGroup == g {
		m.cx.Run(func() {
			watch := m.cx.Child()
			m.loadWatchScope = watch
			watch.Run(func() {
				watch.Effect(func() {
					loading := g.Loading()
					done := g.Done()
					err := g.Err()
					if m.loadGen == gen && m.pendingGroup == g && !loading && !done && err == nil {
						m.cancelPendingLoad()
					}
				})
			})
		})
	}
}

// Reload exits and re-enters the top controller in a fresh child Scope.
// When the stack is empty, Reload is a no-op. When transition has a positive
// Duration, the freshly entered top controller runs alongside the outgoing one
// until the transition finishes, at which point the outgoing instance exits.
func (m *Manager) Reload(transition *Transition) {
	if m == nil || m.cx == nil || m.cx.Disposed() {
		return
	}
	m.cancelPendingLoad()
	m.interruptTransitions()
	if m.cx.Disposed() || len(m.stack) == 0 {
		return
	}
	gen := m.nextOpGen()
	m.resetInput()

	topIdx := len(m.stack) - 1
	oldTop := m.stack[topIdx]
	ctrl := oldTop.ctrl

	if transition == nil || transition.Duration <= 0 {
		m.exitScene(oldTop)
		if m.cx.Disposed() || m.opGen != gen {
			return
		}
		if ctrl != nil {
			ms := m.newManagedScene(ctrl)
			m.stack[topIdx] = ms
			m.runEnter(ms)
		} else {
			m.stack = m.stack[:topIdx]
		}
		if !m.cx.Disposed() && m.opGen == gen {
			m.bumpEntries()
			m.bump()
		}
		return
	}

	oldStack := slices.Clone(m.stack)
	var ms *managedScene
	if ctrl != nil {
		ms = m.newManagedScene(ctrl)
		m.stack[topIdx] = ms
	} else {
		m.stack = m.stack[:topIdx]
	}
	at := &activeTransition{
		tr:       transition,
		old:      oldStack,
		toExit:   []*managedScene{oldTop},
		progress: 0,
	}
	m.trans = at
	if ms != nil {
		m.runEnter(ms)
		if m.cx.Disposed() || m.opGen != gen || m.trans != at {
			return
		}
	}
	m.startTransition(at)
}

// Loading reports whether a SwitchWhenLoaded call is currently waiting for an
// asset group to finish loading. Read in a reactive computation, it subscribes
// to updates.
func (m *Manager) Loading() bool {
	return m.LoadingGroup() != nil
}

// LoadingGroup returns the loader (such as an *assets.Group) currently being
// loaded by SwitchWhenLoaded, or nil when no load is pending. Read in a
// reactive computation, it subscribes to updates.
func (m *Manager) LoadingGroup() Loader {
	if m == nil || m.loadingGroupSig == nil {
		return nil
	}
	return m.loadingGroupSig.Get()
}

// LoadErr returns the error from the most recent failed SwitchWhenLoaded call,
// or nil. Read in a reactive computation, it subscribes to updates.
func (m *Manager) LoadErr() error {
	if m == nil || m.loadErrSig == nil {
		return nil
	}
	return m.loadErrSig.Get()
}

// Push pauses the current top scene (if any) and enters next on top of the stack in its own child Scope.
func (m *Manager) Push(next *Controller) {
	m.PushWithTransition(next, nil)
}

// PushWithTransition pauses the current top scene (if any), enters next on top of the stack in its own child Scope, and animates next in over the stack using tr.
//
// Underlying scenes remain mounted and alive (and visible underneath when next.Transparent is true).
// When tr is nil or has a non-positive Duration, PushWithTransition behaves identically to Push.
// Passing a nil next is a no-op. Any in-flight transition finishes cleanly before the push starts.
func (m *Manager) PushWithTransition(next *Controller, tr *Transition) {
	if m == nil || m.cx == nil || m.cx.Disposed() || next == nil {
		return
	}
	m.cancelPendingLoad()
	m.interruptTransitions()
	if m.cx.Disposed() {
		return
	}
	gen := m.nextOpGen()
	m.resetInput()
	if len(m.stack) > 0 {
		m.pauseScene(m.stack[len(m.stack)-1])
		if m.cx.Disposed() || m.opGen != gen {
			return
		}
	}
	oldStack := slices.Clone(m.stack)
	ms := m.newManagedScene(next)
	m.stack = append(m.stack, ms)

	if tr == nil || tr.Duration <= 0 {
		m.runEnter(ms)
		if !m.cx.Disposed() && m.opGen == gen {
			m.bumpEntries()
			m.bump()
		}
		return
	}

	at := &activeTransition{
		tr:       tr,
		old:      oldStack,
		progress: 0,
	}
	m.trans = at
	m.runEnter(ms)
	if m.cx.Disposed() || m.opGen != gen || m.trans != at {
		return
	}
	m.startTransition(at)
}

// Pop exits and disposes the top scene, resumes the underlying scene (if any), and returns the popped Controller (or nil if the stack was empty).
func (m *Manager) Pop() *Controller {
	if m == nil || m.cx == nil || m.cx.Disposed() {
		return nil
	}
	m.cancelPendingLoad()
	m.interruptTransitions()
	if m.cx.Disposed() || len(m.stack) == 0 {
		return nil
	}
	gen := m.nextOpGen()
	m.resetInput()
	top := m.stack[len(m.stack)-1]
	m.stack[len(m.stack)-1] = nil
	m.stack = m.stack[:len(m.stack)-1]
	m.exitScene(top)
	if m.cx.Disposed() || m.opGen != gen {
		return top.ctrl
	}

	if len(m.stack) > 0 {
		m.resumeScene(m.stack[len(m.stack)-1])
	}
	if !m.cx.Disposed() && m.opGen == gen {
		m.bumpEntries()
		m.bump()
	}
	return top.ctrl
}

// PopWithTransition animates the top overlay scene off the stack using tr, keeping underlying scenes mounted and visible underneath, then exits and disposes the popped scene and resumes the underlying scene when the transition completes (or is interrupted).
//
// When the stack has fewer than two scenes (empty or a single base scene with no overlay), PopWithTransition is a safe no-op and returns nil.
// When tr is nil or has a non-positive Duration and at least two scenes are stacked, PopWithTransition behaves identically to Pop.
func (m *Manager) PopWithTransition(tr *Transition) *Controller {
	if m == nil || m.cx == nil || m.cx.Disposed() {
		return nil
	}
	if len(m.stack) <= 1 && (m.trans == nil || !m.trans.isPop) {
		return nil
	}
	m.cancelPendingLoad()
	m.interruptTransitions()
	if m.cx.Disposed() || len(m.stack) <= 1 {
		return nil
	}
	gen := m.nextOpGen()
	m.resetInput()

	oldStack := slices.Clone(m.stack)
	top := m.stack[len(m.stack)-1]
	m.stack[len(m.stack)-1] = nil
	m.stack = m.stack[:len(m.stack)-1]
	under := m.stack[len(m.stack)-1]

	if tr == nil || tr.Duration <= 0 {
		m.exitScene(top)
		if m.cx.Disposed() || m.opGen != gen {
			return top.ctrl
		}
		if len(m.stack) > 0 && m.stack[len(m.stack)-1] == under {
			m.resumeScene(under)
		}
		if !m.cx.Disposed() && m.opGen == gen {
			m.bumpEntries()
			m.bump()
		}
		return top.ctrl
	}

	at := &activeTransition{
		tr:       tr,
		old:      oldStack,
		toExit:   []*managedScene{top},
		toResume: under,
		isPop:    true,
		progress: 0,
	}
	m.startTransition(at)
	return top.ctrl
}

// Current returns the active scene at the top of the stack, or nil when empty.
func (m *Manager) Current() *Controller {
	if m == nil || len(m.stack) == 0 {
		return nil
	}
	return m.stack[len(m.stack)-1].ctrl
}

// Depth returns the number of scenes currently on the stack.
func (m *Manager) Depth() int {
	if m == nil {
		return 0
	}
	return len(m.stack)
}

// Stack returns the active scene controllers from bottom to top of the stack, or nil when the stack is empty.
func (m *Manager) Stack() []*Controller {
	if m == nil || len(m.stack) == 0 {
		return nil
	}
	out := make([]*Controller, len(m.stack))
	for i, ms := range m.stack {
		out[i] = ms.ctrl
	}
	return out
}

// Transitioning reports whether a scene transition is currently running.
func (m *Manager) Transitioning() bool {
	return m != nil && m.trans != nil
}

// TransitionProgress returns the active transition's eased progress in [0, 1], or 1 when no transition is running.
func (m *Manager) TransitionProgress() float64 {
	if m == nil || m.trans == nil {
		return 1
	}
	return clamp01(m.trans.progress)
}

// Update advances the top active scene by dt.
func (m *Manager) Update(dt time.Duration) {
	if m == nil || len(m.stack) == 0 {
		return
	}
	top := m.stack[len(m.stack)-1]
	if top.ctrl == nil || top.paused || top.scope.Disposed() {
		return
	}
	if top.ctrl.Update != nil {
		top.scope.Run(func() {
			top.ctrl.Update(dt)
		})
	} else if top.ctrl.Scene != nil {
		top.scope.Run(func() {
			top.ctrl.Scene.Update(dt)
		})
	}
}

// Draw draws the active scene (or active transition) into d for a canvas of size.
//
// Reading from Draw inside a core.Canvas subscribes the canvas to scene changes and transition frames automatically.
func (m *Manager) Draw(d *core.Drawing, size core.Size, alpha float64) {
	if m == nil || d == nil {
		return
	}
	if m.rev != nil {
		_ = m.rev.Get()
	}
	if m.trans != nil {
		m.drawTransitionFrame(d, size, alpha, nil)
		return
	}
	drawSceneStack(m.stack, d, alpha)
}

func (m *Manager) drawTransitionFrame(d *core.Drawing, size core.Size, alpha float64, vp *screenViewport) {
	at := m.trans
	if at == nil {
		return
	}
	tr := at.tr
	if tr == nil || tr.Draw == nil {
		if vp != nil {
			drawSceneStackWithViewport(m.stack, d, size, alpha, vp.vp)
		} else {
			drawSceneStack(m.stack, d, alpha)
		}
		return
	}
	p := clamp01(at.progress)
	drawSlice := func(scenes []*managedScene) func(*core.Drawing) {
		if len(scenes) == 0 {
			return nil
		}
		return func(dst *core.Drawing) {
			if vp != nil {
				drawManagedScenesWithViewport(scenes, dst, size, alpha, vp.vp)
			} else {
				drawManagedScenes(scenes, dst, alpha)
			}
		}
	}

	kind := tr.hostKind()
	if kind == transitionCrossfade || kind == transitionSlide || kind == transitionPush {
		shared, oldRem, newRem := sharedVisiblePrefix(at.old, m.stack)
		if len(shared) > 0 {
			d.Save()
			if vp != nil {
				drawManagedScenesWithViewport(shared, d, size, alpha, vp.vp)
			} else {
				drawManagedScenes(shared, d, alpha)
			}
			d.Restore()
			drawOld := drawSlice(oldRem)
			drawNew := drawSlice(newRem)
			switch kind {
			case transitionCrossfade:
				drawCrossfadeFrame(d, size, p, drawOld, drawNew)
			case transitionPush:
				drawPushFrame(d, size, p, tr.wipeDir, drawOld, drawNew)
			case transitionSlide:
				if drawNew == nil && drawOld != nil {
					drawSlideOutFrame(d, size, p, tr.wipeDir, drawOld)
				} else {
					drawSlideFrame(d, size, p, tr.wipeDir, drawOld, drawNew)
				}
			}
			return
		}
	}

	var drawOld, drawNew func(*core.Drawing)
	if vp != nil {
		drawOld = func(dst *core.Drawing) { drawSceneStackWithViewport(at.old, dst, size, alpha, vp.vp) }
		drawNew = func(dst *core.Drawing) { drawSceneStackWithViewport(m.stack, dst, size, alpha, vp.vp) }
	} else {
		drawOld = func(dst *core.Drawing) { drawSceneStack(at.old, dst, alpha) }
		drawNew = func(dst *core.Drawing) { drawSceneStack(m.stack, dst, alpha) }
	}
	if at.isPop && kind == transitionSlide {
		drawSlidePopFrame(d, size, p, tr.wipeDir, drawOld, drawNew)
		return
	}
	if tr.needsOffscreen() && at.scope != nil && !at.scope.Disposed() {
		tr.drawWithCapture(d, size, p, drawOld, drawNew, at.captureOffscreen)
		return
	}
	tr.Draw(d, size, p, drawOld, drawNew)
}

func visibleSlice(stack []*managedScene) []*managedScene {
	if len(stack) == 0 {
		return nil
	}
	return stack[visibleStackStart(stack):]
}

func sharedVisiblePrefix(oldStack, newStack []*managedScene) (shared, oldRem, newRem []*managedScene) {
	oldVis := visibleSlice(oldStack)
	newVis := visibleSlice(newStack)
	n := 0
	for n < len(oldVis) && n < len(newVis) && oldVis[n] == newVis[n] {
		n++
	}
	return oldVis[:n], oldVis[n:], newVis[n:]
}

func drawManagedScenes(scenes []*managedScene, d *core.Drawing, alpha float64) {
	for _, ms := range scenes {
		if ms == nil || ms.ctrl == nil {
			continue
		}
		if ms.ctrl.Draw != nil {
			ms.ctrl.Draw(d, alpha)
		} else if ms.ctrl.Scene != nil {
			ms.ctrl.Scene.Draw(d)
		}
	}
}

func drawSceneStack(stack []*managedScene, d *core.Drawing, alpha float64) {
	if len(stack) == 0 {
		return
	}
	drawManagedScenes(visibleSlice(stack), d, alpha)
}

func (m *Manager) activeTopController() *Controller {
	if m == nil || len(m.stack) == 0 {
		return nil
	}
	top := m.stack[len(m.stack)-1]
	if top == nil || top.ctrl == nil || top.paused || (top.scope != nil && top.scope.Disposed()) {
		return nil
	}
	return top.ctrl
}

// DispatchPress forwards ev to the active scene's Scene.DispatchPress when present.
func (m *Manager) DispatchPress(ev core.PressEvent) bool {
	cur := m.activeTopController()
	if cur == nil || cur.Scene == nil {
		return false
	}
	return cur.Scene.DispatchPress(ev)
}

// DispatchTouch forwards ev to the active scene's Scene.DispatchTouch when present.
func (m *Manager) DispatchTouch(ev core.TouchEvent) bool {
	cur := m.activeTopController()
	if cur == nil || cur.Scene == nil {
		return false
	}
	return cur.Scene.DispatchTouch(ev)
}
