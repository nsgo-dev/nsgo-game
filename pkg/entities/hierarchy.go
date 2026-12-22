package entities

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

var (
	// ErrCycle reports a SetParent call that would create a cycle in the hierarchy, including parenting an entity to itself.
	ErrCycle = errors.New("entities: hierarchy cycle")
	// ErrDeadEntity reports a hierarchy operation attempted on Zero or an entity that is not alive in the World.
	ErrDeadEntity = errors.New("entities: dead entity")
	// ErrNotDecomposable reports a keep-world reparent whose relative transform
	// contains non-finite values or cannot be represented as a Transform2D.
	ErrNotDecomposable = errors.New("entities: relative transform is not decomposable to Transform2D")
	// ErrNoParent reports a sibling-order operation such as MoveChild on an entity that has no parent.
	ErrNoParent = errors.New("entities: entity has no parent")
	// ErrIndexOutOfRange reports a MoveChild target index outside [0, childCount).
	ErrIndexOutOfRange = errors.New("entities: child index out of range")
)

// Transform2D is an entity's local 2D transform relative to its parent (or to world space when the entity is a root).
//
// The zero value of Transform2D is visible (Hidden == false) with ScaleX == 0 and ScaleY == 0 (collapsed scale), matching game/sprite.Sprite.
// Use IdentityTransform2D or NewTransform2D to construct a visible transform with unit scale (1, 1).
type Transform2D struct {
	X        float32 `json:"x"`
	Y        float32 `json:"y"`
	Rotation float32 `json:"rotation,omitempty"`
	ScaleX   float32 `json:"scaleX"`
	ScaleY   float32 `json:"scaleY"`
	SkewX    float32 `json:"skewX,omitempty"`
	SkewY    float32 `json:"skewY,omitempty"`
	Hidden   bool    `json:"hidden,omitempty"`
	// TopLevel detaches this entity's world transform from its parent's transform matrix so
	// WorldTransform2D equals the local Transform2D while keeping parent-child tree lifetime
	// and WorldVisible inheritance intact.
	TopLevel bool `json:"topLevel,omitempty"`
}

// IdentityTransform2D returns a visible Transform2D at (0, 0) with zero rotation and unit scale (1, 1).
func IdentityTransform2D() Transform2D {
	return Transform2D{ScaleX: 1, ScaleY: 1}
}

// NewTransform2D returns a visible Transform2D at (x, y) with zero rotation and unit scale (1, 1).
func NewTransform2D(x, y float32) Transform2D {
	return Transform2D{X: x, Y: y, ScaleX: 1, ScaleY: 1}
}

// Visible reports whether this local transform is visible (!t.Hidden).
func (t Transform2D) Visible() bool { return !t.Hidden }

// SetVisible sets whether this local transform is visible.
func (t *Transform2D) SetVisible(visible bool) { t.Hidden = !visible }

// Matrix returns the local 2D affine matrix [a, b, c, d, tx, ty] mapping local points to parent space:
//
//	px = a*lx + c*ly + tx
//	py = b*lx + d*ly + ty
//
// The layout matches nsgo/core.Drawing.Transform and game/sprite.
func (t Transform2D) Matrix() [6]float32 {
	if t.SkewX == 0 && t.SkewY == 0 {
		if t.Rotation == 0 {
			return [6]float32{t.ScaleX, 0, 0, t.ScaleY, t.X, t.Y}
		}
		sn, cs := math.Sincos(float64(t.Rotation))
		sin, cos := float32(sn), float32(cs)
		return [6]float32{
			cos * t.ScaleX,
			sin * t.ScaleX,
			-sin * t.ScaleY,
			cos * t.ScaleY,
			t.X,
			t.Y,
		}
	}
	m := math2d.TRSSkew(
		math2d.Vec2{X: t.X, Y: t.Y},
		t.Rotation,
		math2d.Vec2{X: t.ScaleX, Y: t.ScaleY},
		math2d.Vec2{X: t.SkewX, Y: t.SkewY},
	)
	return [6]float32{m.A, m.B, m.C, m.D, m.Tx, m.Ty}
}

// WorldTransform2D is the cached world-space 2D transform composed from an entity's ancestor chain.
//
// Matrix holds the exact 2D affine transform [a, b, c, d, tx, ty] mapping local coordinates to world space.
// X, Y, Rotation, ScaleX, ScaleY, SkewX and SkewY hold the decomposed world position, orientation (radians), axis scales, and angular skew (radians).
// WorldVisible is true only when this entity and every ancestor are visible.
type WorldTransform2D struct {
	X            float32
	Y            float32
	Rotation     float32
	ScaleX       float32
	ScaleY       float32
	SkewX        float32
	SkewY        float32
	Matrix       [6]float32
	WorldVisible bool
}

// TransformPoint maps a point (lx, ly) in this entity's local space into world space.
func (wt WorldTransform2D) TransformPoint(lx, ly float32) (wx, wy float32) {
	m := wt.Matrix
	return m[0]*lx + m[2]*ly + m[4], m[1]*lx + m[3]*ly + m[5]
}

// InverseTransformPoint maps a point (wx, wy) in world space back into this entity's local space.
// If Matrix is singular (zero determinant), it returns (0, 0).
func (wt WorldTransform2D) InverseTransformPoint(wx, wy float32) (lx, ly float32) {
	a, b := float64(wt.Matrix[0]), float64(wt.Matrix[1])
	c, d := float64(wt.Matrix[2]), float64(wt.Matrix[3])
	det := a*d - b*c
	if math.Abs(det) < 1e-12 {
		return 0, 0
	}
	dx := float64(wx) - float64(wt.Matrix[4])
	dy := float64(wy) - float64(wt.Matrix[5])
	invDet := 1.0 / det
	return float32((d*dx - c*dy) * invDet), float32((-b*dx + a*dy) * invDet)
}

// RemovePolicy controls what happens to direct children when a parent entity is destroyed.
type RemovePolicy uint8

const (
	// RemoveDetach detaches direct children to root before destroying the parent, keeping each child's local Transform2D.
	// This is the default policy applied when World.Destroy removes a parent directly.
	RemoveDetach RemovePolicy = iota
	// RemoveDetachKeepWorld detaches direct children to root before destroying the parent, updating each child's local Transform2D to preserve its composed world transform.
	RemoveDetachKeepWorld
	// RemoveCascade recursively destroys the entity and all of its descendants.
	RemoveCascade
)

type hierarchyNode struct {
	entity      Entity
	parent      Entity
	firstChild  Entity
	lastChild   Entity
	prevSibling Entity
	nextSibling Entity
	childCount  uint32
	dirty       bool
	inDirtyList bool
}

// Hierarchy2D manages parent-child 2D transform relationships, visibility inheritance, and dirty-subtree propagation for a World.
//
// Local transforms are stored in the World's Store[Transform2D] and composed world transforms are cached in Store[WorldTransform2D], allowing ECS queries (Each1/Each2/Each3) to iterate world transforms directly with zero allocations.
// Parent-child links are maintained in an intrusive, pointer-free slice indexed by Entity.Index(), so steady-state updates, dirty propagation, reparenting, and Sync perform zero heap allocations.
//
// When World.Destroy removes a parent entity directly, Hierarchy2D automatically cleans up its links according to its configured RemovePolicy (default RemoveDetach) so dangling parent/child references never occur.
type Hierarchy2D struct {
	world         *World
	localStore    *Store[Transform2D]
	worldStore    *Store[WorldTransform2D]
	nodes         []hierarchyNode
	dirtyRoots    []Entity
	stack         []Entity
	descStack     []Entity
	ancestors     []Entity
	destroyBuf    []Entity
	defaultPolicy RemovePolicy
}

// NewHierarchy2D returns the 2D transform hierarchy bound to w, creating and attaching it on first call.
// It returns nil if w is nil.
func NewHierarchy2D(w *World) *Hierarchy2D {
	if w == nil {
		return nil
	}
	if w.hierarchy != nil {
		return w.hierarchy
	}
	if w.forbidParallelMutation("NewHierarchy2D") {
		return nil
	}
	h := &Hierarchy2D{
		world:         w,
		localStore:    ensureStore[Transform2D](w),
		worldStore:    ensureStore[WorldTransform2D](w),
		defaultPolicy: RemoveDetach,
	}
	w.hierarchy = h
	h.seedFromLocalStore()
	return h
}

// Hierarchy2D returns the World's 2D transform hierarchy, creating and attaching it on first call.
func (w *World) Hierarchy2D() *Hierarchy2D {
	return NewHierarchy2D(w)
}

// ParentOf returns e's parent entity in w's Hierarchy2D without creating a hierarchy when none is attached.
func (w *World) ParentOf(e Entity) (Entity, bool) {
	if w == nil || w.hierarchy == nil {
		return Zero, false
	}
	return w.hierarchy.Parent(e)
}

// ChildrenOf returns e's direct children in w's Hierarchy2D without creating a hierarchy when none is attached.
func (w *World) ChildrenOf(e Entity) []Entity {
	if w == nil || w.hierarchy == nil {
		return nil
	}
	return w.hierarchy.Children(e)
}

// SetRemovePolicy sets the default RemovePolicy used when World.Destroy is called directly on a parent entity.
func (h *Hierarchy2D) SetRemovePolicy(policy RemovePolicy) {
	if h == nil || (h.world != nil && h.world.forbidParallelMutation("Hierarchy2D.SetRemovePolicy")) {
		return
	}
	h.defaultPolicy = policy
}

// RemovePolicy returns the default RemovePolicy used when World.Destroy is called directly on a parent entity.
func (h *Hierarchy2D) RemovePolicy() RemovePolicy {
	if h == nil {
		return RemoveDetach
	}
	return h.defaultPolicy
}

// SetParent attaches child as the last direct child of parent in deterministic insertion order.
//
// If parent is Zero, child is detached to root (equivalent to Detach(child, keepWorld)).
// SetParent returns ErrWorldDisposed if the World is disposed, ErrDeadEntity if child (or non-Zero parent) is not alive, and ErrCycle if parenting would introduce a cycle (including child == parent).
// When keepWorld is true, child's local Transform2D is recomputed relative to parent's world transform so child stays at the same world position, rotation, and scale.
func (h *Hierarchy2D) SetParent(child, parent Entity, keepWorld bool) error {
	if h == nil || h.world == nil {
		return ErrDeadEntity
	}
	if h.world.forbidParallelMutation("Hierarchy2D.SetParent") {
		return ErrParallelMutation
	}
	if h.world.disposed {
		return ErrWorldDisposed
	}
	if !h.world.Alive(child) {
		return ErrDeadEntity
	}
	if parent == Zero {
		h.Detach(child, keepWorld)
		return nil
	}
	if !h.world.Alive(parent) {
		return ErrDeadEntity
	}
	if child == parent {
		return ErrCycle
	}

	// Reject cycles by walking up parent's ancestor chain.
	for cur := parent; cur != Zero; {
		idx := int(cur.Index())
		if idx >= len(h.nodes) || h.nodes[idx].entity != cur {
			break
		}
		p := h.nodes[idx].parent
		if p == child {
			return ErrCycle
		}
		cur = p
	}

	// Already directly parented to parent: preserve sibling order and avoid unnecessary dirtying.
	if cidx := int(child.Index()); cidx < len(h.nodes) && h.nodes[cidx].entity == child && h.nodes[cidx].parent == parent {
		return nil
	}

	// Ensure both entities have hierarchy nodes and local transforms before mutating links.
	h.ensureTransform(parent)
	h.ensureTransform(child)
	h.ensureNode(parent)
	h.ensureNode(child)

	if keepWorld {
		cw, _ := h.resolveWorld(child)
		var hidden, topLevel bool
		if lp, ok := h.localStore.Get(child); ok {
			hidden = lp.Hidden
			topLevel = lp.TopLevel
		}
		if topLevel {
			if !isFiniteMatrix(cw.Matrix) {
				return ErrNotDecomposable
			}
			h.localStore.Set(child, Transform2D{
				X:        cw.X,
				Y:        cw.Y,
				Rotation: cw.Rotation,
				ScaleX:   cw.ScaleX,
				ScaleY:   cw.ScaleY,
				SkewX:    cw.SkewX,
				SkewY:    cw.SkewY,
				Hidden:   hidden,
				TopLevel: true,
			})
		} else {
			pw, _ := h.resolveWorld(parent)
			rel, ok := relativeTransform(pw, cw, hidden)
			if !ok {
				return ErrNotDecomposable
			}
			h.localStore.Set(child, rel)
		}
	}

	h.unlinkFromParent(child)
	h.appendChild(parent, child)
	h.markDirtyRoot(child)
	return nil
}

// Detach removes child from its parent so it becomes a root entity.
// When keepWorld is true, child's local Transform2D is updated to its composed world transform before detaching.
// Detaching Zero, a dead entity, or an entity that is already a root is a no-op.
func (h *Hierarchy2D) Detach(child Entity, keepWorld bool) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.Detach") || h.world.disposed || !h.world.Alive(child) {
		return
	}
	idx := int(child.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != child || h.nodes[idx].parent == Zero {
		return
	}
	if keepWorld {
		if cw, ok := h.resolveWorld(child); ok {
			var hidden, topLevel bool
			if lp, has := h.localStore.Get(child); has {
				hidden = lp.Hidden
				topLevel = lp.TopLevel
			}
			h.localStore.Set(child, Transform2D{
				X:        cw.X,
				Y:        cw.Y,
				Rotation: cw.Rotation,
				ScaleX:   cw.ScaleX,
				ScaleY:   cw.ScaleY,
				SkewX:    cw.SkewX,
				SkewY:    cw.SkewY,
				Hidden:   hidden,
				TopLevel: topLevel,
			})
		}
	}
	h.unlinkFromParent(child)
	h.markDirtyRoot(child)
}

// Parent returns e's parent entity and true, or (Zero, false) if e is dead, not in the hierarchy, or is a root.
func (h *Hierarchy2D) Parent(e Entity) (Entity, bool) {
	if h == nil || h.world == nil || !h.world.Alive(e) {
		return Zero, false
	}
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e {
		return Zero, false
	}
	p := h.nodes[idx].parent
	if p == Zero {
		return Zero, false
	}
	return p, true
}

// ChildCount returns the number of direct children of e (0 if e is dead or has no children).
func (h *Hierarchy2D) ChildCount(e Entity) int {
	if h == nil || h.world == nil || !h.world.Alive(e) {
		return 0
	}
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e {
		return 0
	}
	return int(h.nodes[idx].childCount)
}

// Children returns a newly allocated slice of e's direct children in deterministic insertion order, or nil if e has none.
// For zero-allocation iteration, use EachChild or AppendChildren.
func (h *Hierarchy2D) Children(e Entity) []Entity {
	n := h.ChildCount(e)
	if n == 0 {
		return nil
	}
	return h.AppendChildren(make([]Entity, 0, n), e)
}

// AppendChildren appends e's direct children in deterministic insertion order to dst and returns the extended slice.
func (h *Hierarchy2D) AppendChildren(dst []Entity, e Entity) []Entity {
	if h == nil || h.world == nil || !h.world.Alive(e) {
		return dst
	}
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e {
		return dst
	}
	for ch := h.nodes[idx].firstChild; ch != Zero; ch = h.nodes[ch.Index()].nextSibling {
		dst = append(dst, ch)
	}
	return dst
}

// EachChild calls fn for each direct child of e in deterministic insertion order until fn returns false.
func (h *Hierarchy2D) EachChild(e Entity, fn func(Entity) bool) {
	if h == nil || h.world == nil || !h.world.Alive(e) {
		return
	}
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e {
		return
	}
	for ch := h.nodes[idx].firstChild; ch != Zero; {
		next := h.nodes[ch.Index()].nextSibling
		if !fn(ch) {
			return
		}
		ch = next
	}
}

// Index returns e's 0-based position among its parent's direct children,
// or -1 if e is dead, not in the hierarchy, or is a root.
func (h *Hierarchy2D) Index(e Entity) int {
	if h == nil || h.world == nil || h.world.disposed || !h.world.Alive(e) {
		return -1
	}
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e || h.nodes[idx].parent == Zero {
		return -1
	}
	pos := 0
	for cur := h.nodes[idx].prevSibling; cur != Zero; cur = h.nodes[cur.Index()].prevSibling {
		pos++
	}
	return pos
}

// MoveChild moves child to 0-based position index among its parent's direct children.
//
// It returns ErrWorldDisposed if the World is disposed, ErrDeadEntity if child is not alive,
// ErrNoParent if child has no parent, and ErrIndexOutOfRange if index is outside [0, childCount).
func (h *Hierarchy2D) MoveChild(child Entity, index int) error {
	if h == nil || h.world == nil {
		return ErrDeadEntity
	}
	if h.world.disposed {
		return ErrWorldDisposed
	}
	if !h.world.Alive(child) {
		return ErrDeadEntity
	}
	cidx := int(child.Index())
	if cidx >= len(h.nodes) || h.nodes[cidx].entity != child || h.nodes[cidx].parent == Zero {
		return ErrNoParent
	}
	parent := h.nodes[cidx].parent
	pn := &h.nodes[parent.Index()]
	count := int(pn.childCount)
	if index < 0 || index >= count {
		return fmt.Errorf("entities: child index %d out of range [0, %d): %w", index, count, ErrIndexOutOfRange)
	}
	cur := h.Index(child)
	if cur == index {
		return nil
	}
	h.unlinkFromParent(child)
	// Insert child at position index among the remaining count-1 children.
	cn := &h.nodes[cidx]
	cn.parent = parent
	if index == 0 {
		first := pn.firstChild
		cn.prevSibling = Zero
		cn.nextSibling = first
		if first != Zero {
			h.nodes[first.Index()].prevSibling = child
		} else {
			pn.lastChild = child
		}
		pn.firstChild = child
		pn.childCount++
		return nil
	}
	if index == count-1 {
		last := pn.lastChild
		cn.prevSibling = last
		cn.nextSibling = Zero
		if last != Zero {
			h.nodes[last.Index()].nextSibling = child
		} else {
			pn.firstChild = child
		}
		pn.lastChild = child
		pn.childCount++
		return nil
	}
	target := pn.firstChild
	for i := 0; i < index; i++ {
		target = h.nodes[target.Index()].nextSibling
	}
	prev := h.nodes[target.Index()].prevSibling
	cn.prevSibling = prev
	cn.nextSibling = target
	h.nodes[prev.Index()].nextSibling = child
	h.nodes[target.Index()].prevSibling = child
	pn.childCount++
	return nil
}

// EachDescendant calls fn for every strict descendant of e in deterministic pre-order
// (parent before its children, siblings in child order) until fn returns false.
//
// It allocates nothing in steady state and is safe under re-entrant calls and mutations
// to the hierarchy or world inside fn.
func (h *Hierarchy2D) EachDescendant(e Entity, fn func(Entity) bool) {
	if h == nil || h.world == nil || h.world.disposed || fn == nil || !h.world.Alive(e) {
		return
	}
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e || h.nodes[idx].firstChild == Zero {
		return
	}
	startEpoch := h.world.clearEpoch
	base := len(h.descStack)
	defer func() {
		if base <= len(h.descStack) {
			h.descStack = h.descStack[:base]
		}
	}()
	for ch := h.nodes[idx].lastChild; ch != Zero; ch = h.nodes[ch.Index()].prevSibling {
		h.descStack = append(h.descStack, ch)
	}
	for len(h.descStack) > base {
		if h.world.disposed || h.world.clearEpoch != startEpoch {
			return
		}
		last := len(h.descStack) - 1
		cur := h.descStack[last]
		h.descStack = h.descStack[:last]
		if !h.world.Alive(cur) {
			continue
		}
		if !fn(cur) {
			return
		}
		if h.world.disposed || h.world.clearEpoch != startEpoch {
			return
		}
		if !h.world.Alive(cur) {
			continue
		}
		cidx := int(cur.Index())
		if cidx < len(h.nodes) && h.nodes[cidx].entity == cur {
			for ch := h.nodes[cidx].lastChild; ch != Zero; ch = h.nodes[ch.Index()].prevSibling {
				h.descStack = append(h.descStack, ch)
			}
		}
	}
}

// IsAncestor reports whether a is a strict ancestor of e in h (parent, grandparent, etc.).
// It returns false when a == e, either entity is dead or Zero, or h is nil or disposed.
func (h *Hierarchy2D) IsAncestor(a, e Entity) bool {
	if h == nil || h.world == nil || h.world.disposed || a == Zero || e == Zero || a == e {
		return false
	}
	if !h.world.Alive(a) || !h.world.Alive(e) {
		return false
	}
	maxSteps := len(h.nodes)
	cur := e
	for steps := 0; steps < maxSteps; steps++ {
		idx := int(cur.Index())
		if idx >= len(h.nodes) || h.nodes[idx].entity != cur {
			return false
		}
		p := h.nodes[idx].parent
		if p == Zero {
			return false
		}
		if p == a {
			return true
		}
		cur = p
	}
	return false
}

// Local returns e's local Transform2D and true, or (zero, false) if e is dead or has no Transform2D.
func (h *Hierarchy2D) Local(e Entity) (Transform2D, bool) {
	if h == nil || h.world == nil || !h.world.Alive(e) {
		return Transform2D{}, false
	}
	lp, ok := h.localStore.Get(e)
	if !ok {
		return Transform2D{}, false
	}
	return *lp, true
}

// SetLocal sets e's local Transform2D and marks e and its descendants dirty.
// It is a no-op if e is not alive.
func (h *Hierarchy2D) SetLocal(e Entity, t Transform2D) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.SetLocal") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	h.localStore.Set(e, t)
	h.markDirty(e)
}

// SetPosition updates e's local (X, Y) position and marks e and its descendants dirty.
// If e does not yet have a Transform2D, NewTransform2D(x, y) is attached.
func (h *Hierarchy2D) SetPosition(e Entity, x, y float32) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.SetPosition") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	if lp, ok := h.localStore.Get(e); ok {
		lp.X = x
		lp.Y = y
	} else {
		h.localStore.Set(e, NewTransform2D(x, y))
	}
	h.markDirty(e)
}

// SetRotation updates e's local rotation in radians and marks e and its descendants dirty.
// If e does not yet have a Transform2D, IdentityTransform2D with the given rotation is attached.
func (h *Hierarchy2D) SetRotation(e Entity, rotation float32) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.SetRotation") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	if lp, ok := h.localStore.Get(e); ok {
		lp.Rotation = rotation
	} else {
		t := IdentityTransform2D()
		t.Rotation = rotation
		h.localStore.Set(e, t)
	}
	h.markDirty(e)
}

// SetScale updates e's local (ScaleX, ScaleY) and marks e and its descendants dirty.
// If e does not yet have a Transform2D, IdentityTransform2D with the given scale is attached.
func (h *Hierarchy2D) SetScale(e Entity, sx, sy float32) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.SetScale") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	if lp, ok := h.localStore.Get(e); ok {
		lp.ScaleX = sx
		lp.ScaleY = sy
	} else {
		t := IdentityTransform2D()
		t.ScaleX = sx
		t.ScaleY = sy
		h.localStore.Set(e, t)
	}
	h.markDirty(e)
}

// SetSkew updates e's local angular skew (SkewX, SkewY) in radians and marks e and its descendants dirty.
// If e does not yet have a Transform2D, IdentityTransform2D with the given skew is attached.
func (h *Hierarchy2D) SetSkew(e Entity, skewX, skewY float32) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.SetSkew") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	if lp, ok := h.localStore.Get(e); ok {
		lp.SkewX = skewX
		lp.SkewY = skewY
	} else {
		t := IdentityTransform2D()
		t.SkewX = skewX
		t.SkewY = skewY
		h.localStore.Set(e, t)
	}
	h.markDirty(e)
}

// SetVisible updates e's local visibility and marks e and its descendants dirty.
// If e does not yet have a Transform2D, IdentityTransform2D with the given visibility is attached.
func (h *Hierarchy2D) SetVisible(e Entity, visible bool) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.SetVisible") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	if lp, ok := h.localStore.Get(e); ok {
		lp.Hidden = !visible
	} else {
		t := IdentityTransform2D()
		t.Hidden = !visible
		h.localStore.Set(e, t)
	}
	h.markDirty(e)
}

// SetTopLevel updates e's local TopLevel flag and marks e and its descendants dirty.
// When topLevel is true, e's WorldTransform2D equals its local Transform2D without multiplying
// by its parent's matrix, while still keeping parent-child lifetime and WorldVisible inheritance.
// If e does not yet have a Transform2D, IdentityTransform2D with the given TopLevel is attached.
func (h *Hierarchy2D) SetTopLevel(e Entity, topLevel bool) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.SetTopLevel") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	if lp, ok := h.localStore.Get(e); ok {
		lp.TopLevel = topLevel
	} else {
		t := IdentityTransform2D()
		t.TopLevel = topLevel
		h.localStore.Set(e, t)
	}
	h.markDirty(e)
}

// MarkDirty marks e and all of its descendants as needing world-transform recomputation.
// Call MarkDirty after mutating a *Transform2D pointer obtained directly from Store[Transform2D].
func (h *Hierarchy2D) MarkDirty(e Entity) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.MarkDirty") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.ensureNode(e)
	h.markDirty(e)
}

// IsDirty reports whether e currently needs world-transform recomputation.
func (h *Hierarchy2D) IsDirty(e Entity) bool {
	if h == nil || h.world == nil || !h.world.Alive(e) {
		return false
	}
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e {
		return h.localStore.Has(e)
	}
	return h.nodes[idx].dirty
}

// Sync updates WorldTransform2D for all dirty subtrees in topological parent-before-child order, skipping clean nodes completely.
// It returns the number of entities whose WorldTransform2D was recomputed and performs zero heap allocations in steady state.
func (h *Hierarchy2D) Sync() int {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.Sync") || h.world.disposed || len(h.dirtyRoots) == 0 {
		return 0
	}
	updated := 0
	for i := 0; i < len(h.dirtyRoots); i++ {
		r := h.dirtyRoots[i]
		idx := int(r.Index())
		if idx >= len(h.nodes) || h.nodes[idx].entity != r {
			continue
		}
		h.nodes[idx].inDirtyList = false
		if !h.nodes[idx].dirty {
			continue
		}

		// Climb to the highest dirty ancestor so parents are always computed before children.
		top := r
		for {
			p := h.nodes[top.Index()].parent
			if p == Zero {
				break
			}
			pidx := int(p.Index())
			if pidx >= len(h.nodes) || h.nodes[pidx].entity != p || !h.nodes[pidx].dirty {
				break
			}
			top = p
		}

		// Iterative top-down DFS in deterministic child order.
		h.stack = append(h.stack[:0], top)
		for len(h.stack) > 0 {
			last := len(h.stack) - 1
			cur := h.stack[last]
			h.stack = h.stack[:last]

			cn := &h.nodes[cur.Index()]
			if cn.entity != cur || !cn.dirty {
				continue
			}
			h.computeWorld(cur, cn)
			cn.dirty = false
			updated++

			for ch := cn.lastChild; ch != Zero; ch = h.nodes[ch.Index()].prevSibling {
				h.stack = append(h.stack, ch)
			}
		}
	}
	h.dirtyRoots = h.dirtyRoots[:0]
	h.stack = h.stack[:0]
	return updated
}

// WorldTransform returns e's up-to-date WorldTransform2D and true, resolving e's dirty ancestor chain lazily on demand if needed.
// It returns (zero, false) if e is dead or has no Transform2D and is not part of the hierarchy.
func (h *Hierarchy2D) WorldTransform(e Entity) (WorldTransform2D, bool) {
	if h == nil || h.world == nil || h.world.disposed || !h.world.Alive(e) {
		return WorldTransform2D{}, false
	}
	idx := int(e.Index())
	inHierarchy := idx < len(h.nodes) && h.nodes[idx].entity == e
	if inHierarchy && !h.nodes[idx].dirty {
		if wp, ok := h.worldStore.Get(e); ok {
			return *wp, true
		}
	}
	if !inHierarchy && !h.localStore.Has(e) {
		return WorldTransform2D{}, false
	}
	if h.world.forbidParallelMutation("Hierarchy2D.WorldTransform") {
		return WorldTransform2D{}, false
	}
	if !inHierarchy {
		h.ensureNode(e)
	}
	return h.resolveWorld(e)
}

// DestroyWithPolicy destroys e in the World after applying policy to its children:
//   - RemoveDetach: detaches direct children to root, keeping each child's local Transform2D.
//   - RemoveDetachKeepWorld: detaches direct children to root while preserving their world transforms.
//   - RemoveCascade: recursively destroys e and all of its descendants, children before parents.
//
// In all cases, parent/child links are cleaned up so no dangling handles remain.
func (h *Hierarchy2D) DestroyWithPolicy(e Entity, policy RemovePolicy) {
	if h == nil || h.world == nil || h.world.forbidParallelMutation("Hierarchy2D.DestroyWithPolicy") || h.world.disposed || !h.world.Alive(e) {
		return
	}
	h.world.destroy(e, policy)
}

func (h *Hierarchy2D) prepareRemove(e Entity, policy RemovePolicy) {
	idx := int(e.Index())
	if idx >= len(h.nodes) || h.nodes[idx].entity != e {
		return
	}
	switch policy {
	case RemoveCascade:
		h.unlinkFromParent(e)
		base := len(h.destroyBuf)
		stackBase := len(h.stack)
		// Collect descendants in iterative post-order DFS (children before parents, sibling order preserved)
		// by pushing children in sibling order onto h.stack, recording pops into h.destroyBuf[base:], and reversing.
		for ch := h.nodes[idx].firstChild; ch != Zero; ch = h.nodes[ch.Index()].nextSibling {
			h.stack = append(h.stack, ch)
		}
		for len(h.stack) > stackBase {
			last := len(h.stack) - 1
			cur := h.stack[last]
			h.stack = h.stack[:last]
			cn := &h.nodes[cur.Index()]
			if cn.entity != cur {
				continue
			}
			h.destroyBuf = append(h.destroyBuf, cur)
			for ch := cn.firstChild; ch != Zero; ch = h.nodes[ch.Index()].nextSibling {
				h.stack = append(h.stack, ch)
			}
		}
		h.stack = h.stack[:stackBase]
		end := len(h.destroyBuf)
		for lo, hi := base, end-1; lo < hi; lo, hi = lo+1, hi-1 {
			h.destroyBuf[lo], h.destroyBuf[hi] = h.destroyBuf[hi], h.destroyBuf[lo]
		}
		// Clear all node slots before destroying entities in World.
		h.nodes[idx] = hierarchyNode{}
		for i := base; i < end; i++ {
			h.nodes[h.destroyBuf[i].Index()] = hierarchyNode{}
		}
		defer func() {
			if base <= len(h.destroyBuf) {
				h.destroyBuf = h.destroyBuf[:base]
			}
		}()
		startEpoch := h.world.clearEpoch
		for i := base; i < end; i++ {
			if h.world.disposed || h.world.clearEpoch != startEpoch || i >= len(h.destroyBuf) {
				break
			}
			h.world.destroy(h.destroyBuf[i], RemoveDetach)
		}

	case RemoveDetachKeepWorld:
		if h.nodes[idx].firstChild == Zero {
			h.unlinkFromParent(e)
			h.nodes[idx] = hierarchyNode{}
			return
		}
		startEpoch := h.world.clearEpoch
		// Compute e's up-to-date world transform without writing to e's worldStore:
		// e is in slotDestroying so Store.Set would drop the write and must not fire hooks on a dying entity.
		var parentWT WorldTransform2D
		hasGrandparent := false
		if gp := h.nodes[idx].parent; gp != Zero {
			if gpWT, ok := h.resolveWorld(gp); ok {
				parentWT = gpWT
				hasGrandparent = true
			}
			if h.world.disposed || h.world.clearEpoch != startEpoch || idx >= len(h.nodes) || h.nodes[idx].entity != e {
				return
			}
		}
		parentLocal := IdentityTransform2D()
		if lp, ok := h.localStore.Get(e); ok {
			parentLocal = *lp
		}
		eWT := h.computeWorldValue(parentLocal, parentWT, hasGrandparent)

		base := len(h.destroyBuf)
		for ch := h.nodes[idx].firstChild; ch != Zero; ch = h.nodes[ch.Index()].nextSibling {
			h.destroyBuf = append(h.destroyBuf, ch)
		}
		end := len(h.destroyBuf)
		h.detachAllChildren(idx)
		h.unlinkFromParent(e)
		h.nodes[idx] = hierarchyNode{}

		defer func() {
			if base <= len(h.destroyBuf) {
				h.destroyBuf = h.destroyBuf[:base]
			}
		}()
		for i := base; i < end; i++ {
			if h.world.disposed || h.world.clearEpoch != startEpoch || i >= len(h.destroyBuf) {
				break
			}
			ch := h.destroyBuf[i]
			if !h.world.Alive(ch) {
				continue
			}
			chLocal := IdentityTransform2D()
			if lp, ok := h.localStore.Get(ch); ok {
				chLocal = *lp
			}
			cw := h.computeWorldValue(chLocal, eWT, true)
			h.localStore.Set(ch, Transform2D{
				X:        cw.X,
				Y:        cw.Y,
				Rotation: cw.Rotation,
				ScaleX:   cw.ScaleX,
				ScaleY:   cw.ScaleY,
				SkewX:    cw.SkewX,
				SkewY:    cw.SkewY,
				Hidden:   chLocal.Hidden,
				TopLevel: chLocal.TopLevel,
			})
		}

	default: // RemoveDetach
		h.detachAllChildren(idx)
		h.unlinkFromParent(e)
		h.nodes[idx] = hierarchyNode{}
	}
}

func (h *Hierarchy2D) detachAllChildren(parentIdx int) {
	for ch := h.nodes[parentIdx].firstChild; ch != Zero; {
		chn := &h.nodes[ch.Index()]
		next := chn.nextSibling
		chn.parent = Zero
		chn.prevSibling = Zero
		chn.nextSibling = Zero
		h.markDirtyRoot(ch)
		ch = next
	}
	h.nodes[parentIdx].firstChild = Zero
	h.nodes[parentIdx].lastChild = Zero
	h.nodes[parentIdx].childCount = 0
}

func (h *Hierarchy2D) clear() {
	clear(h.nodes)
	h.nodes = h.nodes[:0]
	h.dirtyRoots = h.dirtyRoots[:0]
	h.stack = h.stack[:0]
	h.descStack = h.descStack[:0]
	h.ancestors = h.ancestors[:0]
	h.destroyBuf = h.destroyBuf[:0]
}

func (h *Hierarchy2D) reset() {
	h.nodes = nil
	h.dirtyRoots = nil
	h.stack = nil
	h.descStack = nil
	h.ancestors = nil
	h.destroyBuf = nil
}

func (h *Hierarchy2D) onWorldRestore() {
	h.clear()
	h.seedFromLocalStore()
}

func (h *Hierarchy2D) seedFromLocalStore() {
	if h.localStore == nil || len(h.localStore.dense) == 0 {
		return
	}
	for _, e := range h.localStore.dense {
		h.ensureNode(e)
	}
}

func (h *Hierarchy2D) ensureTransform(e Entity) {
	if !h.localStore.Has(e) {
		h.localStore.Set(e, IdentityTransform2D())
	}
}

func (h *Hierarchy2D) ensureNode(e Entity) {
	idx := int(e.Index())
	if idx >= len(h.nodes) {
		need := idx + 1
		if need <= cap(h.nodes) {
			old := len(h.nodes)
			h.nodes = h.nodes[:need]
			clear(h.nodes[old:need])
		} else {
			nextCap := max(need, len(h.nodes)*2)
			grown := make([]hierarchyNode, need, nextCap)
			copy(grown, h.nodes)
			h.nodes = grown
		}
	}
	n := &h.nodes[idx]
	if n.entity != e {
		*n = hierarchyNode{
			entity:      e,
			dirty:       true,
			inDirtyList: true,
		}
		h.dirtyRoots = append(h.dirtyRoots, e)
	}
}

func (h *Hierarchy2D) unlinkFromParent(child Entity) {
	cn := &h.nodes[child.Index()]
	p := cn.parent
	if p == Zero {
		return
	}
	pn := &h.nodes[p.Index()]
	prev := cn.prevSibling
	next := cn.nextSibling
	if prev != Zero {
		h.nodes[prev.Index()].nextSibling = next
	} else {
		pn.firstChild = next
	}
	if next != Zero {
		h.nodes[next.Index()].prevSibling = prev
	} else {
		pn.lastChild = prev
	}
	pn.childCount--
	cn.parent = Zero
	cn.prevSibling = Zero
	cn.nextSibling = Zero
}

func (h *Hierarchy2D) appendChild(parent, child Entity) {
	pn := &h.nodes[parent.Index()]
	cn := &h.nodes[child.Index()]
	cn.parent = parent
	cn.prevSibling = pn.lastChild
	cn.nextSibling = Zero
	if pn.lastChild != Zero {
		h.nodes[pn.lastChild.Index()].nextSibling = child
	} else {
		pn.firstChild = child
	}
	pn.lastChild = child
	pn.childCount++
}

// markDirty marks e and any clean descendants dirty and queues e in dirtyRoots if not already dirty.
// Invariant: whenever a node is dirty, all of its descendants are dirty and some dirty ancestor (or itself) is queued in dirtyRoots.
func (h *Hierarchy2D) markDirty(e Entity) {
	n := &h.nodes[e.Index()]
	if n.dirty {
		return
	}
	h.markDirtyRoot(e)
}

// markDirtyRoot unconditionally ensures e is queued in dirtyRoots and its entire subtree is marked dirty.
// Used after structural changes (SetParent / Detach) where e may already be dirty under a different ancestor.
func (h *Hierarchy2D) markDirtyRoot(e Entity) {
	n := &h.nodes[e.Index()]
	if !n.inDirtyList {
		n.inDirtyList = true
		h.dirtyRoots = append(h.dirtyRoots, e)
	}
	if n.dirty {
		return
	}
	n.dirty = true
	if n.firstChild == Zero {
		return
	}
	h.stack = append(h.stack[:0], n.firstChild)
	for len(h.stack) > 0 {
		last := len(h.stack) - 1
		cur := h.stack[last]
		h.stack = h.stack[:last]

		for s := cur; s != Zero; s = h.nodes[s.Index()].nextSibling {
			sn := &h.nodes[s.Index()]
			if sn.dirty {
				continue
			}
			sn.dirty = true
			if sn.firstChild != Zero {
				h.stack = append(h.stack, sn.firstChild)
			}
		}
	}
}

func (h *Hierarchy2D) resolveWorld(e Entity) (WorldTransform2D, bool) {
	n := &h.nodes[e.Index()]
	if !n.dirty {
		if wp, ok := h.worldStore.Get(e); ok {
			return *wp, true
		}
		// Node was marked clean but lacks cached WorldTransform2D (e.g. newly registered node).
		wt := h.computeWorld(e, n)
		return wt, true
	}

	// Collect dirty ancestor chain from e upward.
	h.ancestors = h.ancestors[:0]
	for cur := e; cur != Zero; {
		cn := &h.nodes[cur.Index()]
		if cn.entity != cur || !cn.dirty {
			break
		}
		h.ancestors = append(h.ancestors, cur)
		cur = cn.parent
	}

	// Clean from highest dirty ancestor down to e, promoting remaining dirty sibling branches to dirtyRoots.
	var lastWT WorldTransform2D
	for i := len(h.ancestors) - 1; i >= 0; i-- {
		cur := h.ancestors[i]
		cn := &h.nodes[cur.Index()]
		lastWT = h.computeWorld(cur, cn)
		cn.dirty = false

		var nextOnPath Entity
		if i > 0 {
			nextOnPath = h.ancestors[i-1]
		}
		for ch := cn.firstChild; ch != Zero; ch = h.nodes[ch.Index()].nextSibling {
			if ch == nextOnPath {
				continue
			}
			chn := &h.nodes[ch.Index()]
			if chn.dirty && !chn.inDirtyList {
				chn.inDirtyList = true
				h.dirtyRoots = append(h.dirtyRoots, ch)
			}
		}
	}
	h.ancestors = h.ancestors[:0]
	return lastWT, true
}

func (h *Hierarchy2D) computeWorldValue(local Transform2D, parentWT WorldTransform2D, hasParent bool) WorldTransform2D {
	if !hasParent || local.TopLevel {
		vis := !local.Hidden
		if hasParent {
			vis = parentWT.WorldVisible && !local.Hidden
		}
		return WorldTransform2D{
			X:            local.X,
			Y:            local.Y,
			Rotation:     local.Rotation,
			ScaleX:       local.ScaleX,
			ScaleY:       local.ScaleY,
			SkewX:        local.SkewX,
			SkewY:        local.SkewY,
			Matrix:       local.Matrix(),
			WorldVisible: vis,
		}
	}
	wm := mulAffine(parentWT.Matrix, local.Matrix())
	x, y, rot, sx, sy, skewX, skewY := decomposeAffine(wm)
	return WorldTransform2D{
		X:            x,
		Y:            y,
		Rotation:     rot,
		ScaleX:       sx,
		ScaleY:       sy,
		SkewX:        skewX,
		SkewY:        skewY,
		Matrix:       wm,
		WorldVisible: parentWT.WorldVisible && !local.Hidden,
	}
}

func (h *Hierarchy2D) computeWorld(e Entity, n *hierarchyNode) WorldTransform2D {
	local := IdentityTransform2D()
	if lp, ok := h.localStore.Get(e); ok {
		local = *lp
	}
	var wt WorldTransform2D
	if n.parent == Zero {
		wt = h.computeWorldValue(local, WorldTransform2D{}, false)
	} else {
		var pw WorldTransform2D
		if pp, ok := h.worldStore.Get(n.parent); ok {
			pw = *pp
		} else {
			pw = WorldTransform2D{
				ScaleX:       1,
				ScaleY:       1,
				Matrix:       [6]float32{1, 0, 0, 1, 0, 0},
				WorldVisible: true,
			}
		}
		wt = h.computeWorldValue(local, pw, true)
	}
	h.worldStore.Set(e, wt)
	return wt
}

func mulAffine(p, l [6]float32) [6]float32 {
	return [6]float32{
		p[0]*l[0] + p[2]*l[1],
		p[1]*l[0] + p[3]*l[1],
		p[0]*l[2] + p[2]*l[3],
		p[1]*l[2] + p[3]*l[3],
		p[0]*l[4] + p[2]*l[5] + p[4],
		p[1]*l[4] + p[3]*l[5] + p[5],
	}
}

func decomposeAffine(m [6]float32) (x, y, rot, sx, sy, skewX, skewY float32) {
	aff := math2d.Affine{A: m[0], B: m[1], C: m[2], D: m[3], Tx: m[4], Ty: m[5]}
	if pos, r, sc, sk, ok := aff.Decompose(); ok {
		return pos.X, pos.Y, r, sc.X, sc.Y, sk.X, sk.Y
	}
	x = m[4]
	y = m[5]
	if m[1] == 0 && m[2] == 0 && m[0] > 0 {
		return x, y, 0, m[0], m[3], 0, 0
	}
	a, b, c, d := float64(m[0]), float64(m[1]), float64(m[2]), float64(m[3])
	scaleX := math.Sqrt(a*a + b*b)
	scaleY := math.Sqrt(c*c + d*d)
	det := a*d - b*c
	if det < 0 {
		scaleY = -scaleY
	}
	if scaleX > 1e-12 {
		rot = float32(math.Atan2(b, a))
	} else if scaleY != 0 {
		rot = float32(math.Atan2(-c/scaleY, d/scaleY))
	}
	return x, y, rot, float32(scaleX), float32(scaleY), 0, 0
}

func isFiniteMatrix(m [6]float32) bool {
	for _, v := range m {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return false
		}
	}
	return true
}

func relativeTransform(parent, child WorldTransform2D, hidden bool) (Transform2D, bool) {
	if !isFiniteMatrix(parent.Matrix) || !isFiniteMatrix(child.Matrix) {
		return Transform2D{}, false
	}
	pa, pb := float64(parent.Matrix[0]), float64(parent.Matrix[1])
	pc, pd := float64(parent.Matrix[2]), float64(parent.Matrix[3])
	ptx, pty := float64(parent.Matrix[4]), float64(parent.Matrix[5])
	det := pa*pd - pb*pc
	if math.Abs(det) >= 1e-12 {
		invDet := 1.0 / det
		ia := pd * invDet
		ib := -pb * invDet
		ic := -pc * invDet
		id := pa * invDet
		itx := -(ia*ptx + ic*pty)
		ity := -(ib*ptx + id*pty)

		ca, cb := float64(child.Matrix[0]), float64(child.Matrix[1])
		cc, cd := float64(child.Matrix[2]), float64(child.Matrix[3])
		ctx, cty := float64(child.Matrix[4]), float64(child.Matrix[5])

		rel := math2d.Affine{
			A:  float32(ia*ca + ic*cb),
			B:  float32(ib*ca + id*cb),
			C:  float32(ia*cc + ic*cd),
			D:  float32(ib*cc + id*cd),
			Tx: float32(ia*ctx + ic*cty + itx),
			Ty: float32(ib*ctx + id*cty + ity),
		}
		if pos, rot, scale, skew, ok := rel.Decompose(); ok {
			return Transform2D{
				X:        pos.X,
				Y:        pos.Y,
				Rotation: rot,
				ScaleX:   scale.X,
				ScaleY:   scale.Y,
				SkewX:    skew.X,
				SkewY:    skew.Y,
				Hidden:   hidden,
			}, true
		}
		// Collapsed-axis child under an invertible parent (zero scale on one or both axes).
		// Reject non-finite matrices and non-zero collinear matrices (such as SkewX = pi/2).
		if !isFiniteMatrix([6]float32{rel.A, rel.B, rel.C, rel.D, rel.Tx, rel.Ty}) {
			return Transform2D{}, false
		}
		rsx := math.Hypot(float64(rel.A), float64(rel.B))
		rsy := math.Hypot(float64(rel.C), float64(rel.D))
		if rsx != 0 && rsy != 0 {
			return Transform2D{}, false
		}
		x, y, rot, sx, sy, skewX, skewY := decomposeAffine([6]float32{rel.A, rel.B, rel.C, rel.D, rel.Tx, rel.Ty})
		return Transform2D{
			X:        x,
			Y:        y,
			Rotation: rot,
			ScaleX:   sx,
			ScaleY:   sy,
			SkewX:    skewX,
			SkewY:    skewY,
			Hidden:   hidden,
		}, true
	}

	// Singular parent (e.g. zero scale): fall back cleanly when finite; refuse overflow/NaN.
	var sx, sy float32
	if parent.ScaleX != 0 {
		sx = child.ScaleX / parent.ScaleX
	}
	if parent.ScaleY != 0 {
		sy = child.ScaleY / parent.ScaleY
	}
	out := Transform2D{
		X:        child.X - parent.X,
		Y:        child.Y - parent.Y,
		Rotation: child.Rotation - parent.Rotation,
		ScaleX:   sx,
		ScaleY:   sy,
		SkewX:    child.SkewX,
		SkewY:    child.SkewY,
		Hidden:   hidden,
	}
	for _, v := range [7]float32{out.X, out.Y, out.Rotation, out.ScaleX, out.ScaleY, out.SkewX, out.SkewY} {
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return Transform2D{}, false
		}
	}
	return out, true
}
