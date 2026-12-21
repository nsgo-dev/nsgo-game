package entities

import "sync/atomic"

// typeKey uniquely identifies a component type T without using reflect.
// Boxing a zero-sized typeTag[T]{} into any allocates zero bytes because the Go runtime uses a static type descriptor and zerobase.
type typeKey any

type typeTag[T any] struct{}

func typeKeyOf[T any]() typeKey {
	return typeTag[T]{}
}

type anyStore interface {
	key() typeKey
	denseEntities() []Entity
	hasEntity(e Entity) bool
	hasIndex(idx uint32) bool
	isIterating() bool
	removeForDestroy(idx uint32, deferHooks bool) (bool, int)
	fireRemoveScratch(e Entity, scratchIdx int)
	popRemoveScratch(scratchIdx int)
	fireDeferredAdd(e Entity, valIdx int)
	fireDeferredRemove(e Entity, valIdx int)
	clearDeferred()
	resetDeferred()
	clearHooks()
	clear()
	reset()
	len() int
	swapFrom(other anyStore)
	reparent(w *World)
}

// Store holds all instances of component type T in a World using a typed sparse set.
//
// Dense arrays (dense and values) keep components tightly packed for cache-friendly, zero-allocation iteration, while sparse maps entity slot indices to dense indices in O(1) time.
type Store[T any] struct {
	world  *World
	dense  []Entity
	values []T
	// sparse stores (denseIndex + 1) indexed by Entity.Index(); 0 marks absence.
	sparse []int32

	iterDepth        atomic.Int32
	isGroups         bool
	addHooks         []componentHook[T]
	addHookDepth     int
	addHooksDirty    bool
	removeHooks      []componentHook[T]
	removeHookDepth  int
	removeHooksDirty bool
	removeScratch    []T
	deferredAdds     []T
	deferredRemoves  []T
}

// Component returns the typed component Store for T in w, creating it if it does not yet exist.
func Component[T any](w *World) *Store[T] {
	return ensureStore[T](w)
}

func existingStore[T any](w *World) *Store[T] {
	if w == nil || w.disposed || w.byType == nil {
		return nil
	}
	s, ok := w.byType[typeKeyOf[T]()]
	if !ok {
		return nil
	}
	return s.(*Store[T])
}

func ensureStore[T any](w *World) *Store[T] {
	k := typeKeyOf[T]()
	if w.byType != nil {
		if s, ok := w.byType[k]; ok {
			return s.(*Store[T])
		}
	}
	if w.forbidParallelMutation("Component") {
		return nil
	}
	if w.byType == nil {
		w.byType = make(map[typeKey]anyStore)
	}
	s := &Store[T]{world: w, isGroups: k == typeKeyOf[Groups]()}
	w.byType[k] = s
	w.stores = append(w.stores, s)
	return s
}

func (s *Store[T]) key() typeKey { return typeKeyOf[T]() }

func (s *Store[T]) denseEntities() []Entity { return s.dense }

func (s *Store[T]) hasEntity(e Entity) bool { return s.Has(e) }

func (s *Store[T]) len() int { return len(s.dense) }

func (s *Store[T]) reparent(w *World) { s.world = w }

func (s *Store[T]) swapFrom(other anyStore) {
	o := other.(*Store[T])
	s.dense = o.dense
	s.values = o.values
	s.sparse = o.sparse
	if len(s.removeScratch) > 0 {
		clear(s.removeScratch)
		s.removeScratch = s.removeScratch[:0]
	}
}

// Len returns the number of entities that currently carry component T.
func (s *Store[T]) Len() int {
	if s == nil {
		return 0
	}
	return len(s.dense)
}

// Set attaches or replaces component v on e. It is a no-op if e is not alive in the store's World.
func (s *Store[T]) Set(e Entity, v T) {
	if s == nil || (s.world != nil && s.world.forbidParallelMutation("Store.Set")) || !s.world.Alive(e) {
		return
	}
	idx := int(e.Index())
	if idx >= len(s.sparse) {
		need := idx + 1
		if need <= cap(s.sparse) {
			old := len(s.sparse)
			s.sparse = s.sparse[:need]
			clear(s.sparse[old:need])
		} else {
			nextCap := max(need, len(s.sparse)*2)
			grown := make([]int32, need, nextCap)
			copy(grown, s.sparse)
			s.sparse = grown
		}
	}
	if entry := s.sparse[idx]; entry != 0 {
		d := int(entry - 1)
		var oldGroups []string
		if s.isGroups {
			oldGroups = any(s).(*Store[Groups]).values[d].Names
		}
		s.dense[d] = e
		s.values[d] = v
		if s.isGroups {
			syncReplaceGroups(any(s).(*Store[Groups]), e, oldGroups, d)
		}
		s.world.recordChange(s.key(), e, ChangeChanged)
		return
	}
	d := len(s.dense)
	s.dense = append(s.dense, e)
	s.values = append(s.values, v)
	s.sparse[idx] = int32(d + 1)
	if s.isGroups {
		syncNewGroups(any(s).(*Store[Groups]), e, d)
	}
	s.world.recordChange(s.key(), e, ChangeAdded)
	if !s.world.suppressHooks && len(s.addHooks) > 0 {
		if s.iterDepth.Load() > 0 || len(s.world.deferredHooks) > 0 {
			valIdx := len(s.deferredAdds)
			s.deferredAdds = append(s.deferredAdds, v)
			s.world.enqueueDeferredHook(deferredHook{
				kind:   deferredHookAdd,
				entity: e,
				store:  s,
				valIdx: valIdx,
			})
		} else {
			s.fireAddHooks(e)
		}
	}
}

// Get returns a pointer to e's component value and true, or (nil, false) if e is not alive or lacks T.
// The returned pointer remains valid until components are added or removed from this store.
func (s *Store[T]) Get(e Entity) (*T, bool) {
	d, ok := s.denseIndex(e)
	if !ok {
		return nil, false
	}
	return &s.values[d], true
}

// Has reports whether live entity e currently carries component T.
func (s *Store[T]) Has(e Entity) bool {
	_, ok := s.denseIndex(e)
	return ok
}

// Remove detaches component T from e if present. It is a no-op if e is stale or lacks T.
func (s *Store[T]) Remove(e Entity) {
	if s == nil || (s.world != nil && s.world.forbidParallelMutation("Store.Remove")) || !s.Has(e) {
		return
	}
	s.removeOne(e.Index())
}

// Each calls fn for every entity carrying T in deterministic dense order until fn returns false.
//
// A callback may destroy the entity it was handed, but not add or remove other
// entities/components of this store: a removal elsewhere swaps the last entry
// into the removed slot, which can skip or revisit an entity. When the callback needs to touch other entities of the same store, use World.Commands or collect them during Each and act after it returns. The *T is valid only until the callback adds a component to this store, which can grow it and move its values (#546).
func (s *Store[T]) Each(fn func(Entity, *T) bool) {
	if s == nil || len(s.dense) == 0 {
		return
	}
	w := s.world
	s.iterDepth.Add(1)
	if w != nil {
		w.queryDepth.Add(1)
	}
	defer func() {
		s.iterDepth.Add(-1)
		if w != nil {
			w.queryDepth.Add(-1)
			if w.parDepth.Load() == 0 && len(w.deferredHooks) > 0 {
				w.flushDeferredHooks()
			}
		}
	}()
	for i := 0; i < len(s.dense); {
		e := s.dense[i]
		if !fn(e, &s.values[i]) {
			return
		}
		if i < len(s.dense) && s.dense[i] == e {
			i++
		}
	}
}

func (s *Store[T]) hasIndex(idx uint32) bool {
	i := int(idx)
	return i < len(s.sparse) && s.sparse[i] != 0
}

func (s *Store[T]) isIterating() bool {
	return s.iterDepth.Load() > 0
}

func (s *Store[T]) denseIndex(e Entity) (int, bool) {
	if e == Zero || s == nil {
		return 0, false
	}
	idx := int(e.Index())
	if idx >= len(s.sparse) {
		return 0, false
	}
	entry := s.sparse[idx]
	if entry == 0 {
		return 0, false
	}
	d := int(entry - 1)
	if s.dense[d] != e {
		return 0, false
	}
	return d, true
}

func (s *Store[T]) detachIndex(idx uint32) (Entity, T, bool) {
	var zero T
	i := int(idx)
	if i >= len(s.sparse) {
		return Zero, zero, false
	}
	entry := s.sparse[i]
	if entry == 0 {
		return Zero, zero, false
	}
	d := int(entry - 1)
	e := s.dense[d]
	val := s.values[d]
	if s.isGroups {
		gs := any(s).(*Store[Groups])
		gs.world.groupIndexRemoveAll(e, gs.values[d].Names)
	}
	s.world.recordChange(s.key(), e, ChangeRemoved)
	last := len(s.dense) - 1
	if d != last {
		moved := s.dense[last]
		s.dense[d] = moved
		s.values[d] = s.values[last]
		s.sparse[moved.Index()] = entry
	}
	s.values[last] = zero
	s.dense = s.dense[:last]
	s.values = s.values[:last]
	s.sparse[i] = 0
	return e, val, true
}

func (s *Store[T]) removeOne(idx uint32) {
	e, val, ok := s.detachIndex(idx)
	if !ok || s.world.suppressHooks || len(s.removeHooks) == 0 {
		return
	}
	if s.iterDepth.Load() > 0 || len(s.world.deferredHooks) > 0 {
		valIdx := len(s.deferredRemoves)
		s.deferredRemoves = append(s.deferredRemoves, val)
		s.world.enqueueDeferredHook(deferredHook{
			kind:   deferredHookRemove,
			entity: e,
			store:  s,
			valIdx: valIdx,
		})
		return
	}
	depth := len(s.removeScratch)
	s.removeScratch = append(s.removeScratch, val)
	defer s.popRemoveScratch(depth)
	s.fireRemoveHooks(e, &s.removeScratch[depth])
}

func (s *Store[T]) removeForDestroy(idx uint32, deferHooks bool) (bool, int) {
	e, val, ok := s.detachIndex(idx)
	if !ok || s.world.suppressHooks || len(s.removeHooks) == 0 {
		return false, 0
	}
	if deferHooks || s.iterDepth.Load() > 0 || len(s.world.deferredHooks) > 0 {
		valIdx := len(s.deferredRemoves)
		s.deferredRemoves = append(s.deferredRemoves, val)
		s.world.enqueueDeferredHook(deferredHook{
			kind:   deferredHookRemove,
			entity: e,
			store:  s,
			valIdx: valIdx,
		})
		return false, 0
	}
	scratchIdx := len(s.removeScratch)
	s.removeScratch = append(s.removeScratch, val)
	return true, scratchIdx
}

func (s *Store[T]) fireRemoveScratch(e Entity, scratchIdx int) {
	if scratchIdx < len(s.removeScratch) {
		s.fireRemoveHooks(e, &s.removeScratch[scratchIdx])
	}
}

func (s *Store[T]) popRemoveScratch(scratchIdx int) {
	if scratchIdx < len(s.removeScratch) {
		var zero T
		s.removeScratch[scratchIdx] = zero
		if scratchIdx == len(s.removeScratch)-1 {
			s.removeScratch = s.removeScratch[:scratchIdx]
		}
	}
}

func (s *Store[T]) removeAddHook(id uint64) {
	for i := range s.addHooks {
		if s.addHooks[i].id == id {
			if s.addHookDepth > 0 {
				s.addHooks[i].fn = nil
				s.addHooksDirty = true
			} else {
				copy(s.addHooks[i:], s.addHooks[i+1:])
				s.addHooks[len(s.addHooks)-1] = componentHook[T]{}
				s.addHooks = s.addHooks[:len(s.addHooks)-1]
			}
			return
		}
	}
}

func (s *Store[T]) removeRemoveHook(id uint64) {
	for i := range s.removeHooks {
		if s.removeHooks[i].id == id {
			if s.removeHookDepth > 0 {
				s.removeHooks[i].fn = nil
				s.removeHooksDirty = true
			} else {
				copy(s.removeHooks[i:], s.removeHooks[i+1:])
				s.removeHooks[len(s.removeHooks)-1] = componentHook[T]{}
				s.removeHooks = s.removeHooks[:len(s.removeHooks)-1]
			}
			return
		}
	}
}

func (s *Store[T]) compactAddHooks() {
	dst := 0
	for i := range s.addHooks {
		if s.addHooks[i].fn != nil {
			s.addHooks[dst] = s.addHooks[i]
			dst++
		}
	}
	clear(s.addHooks[dst:])
	s.addHooks = s.addHooks[:dst]
	s.addHooksDirty = false
}

func (s *Store[T]) compactRemoveHooks() {
	dst := 0
	for i := range s.removeHooks {
		if s.removeHooks[i].fn != nil {
			s.removeHooks[dst] = s.removeHooks[i]
			dst++
		}
	}
	clear(s.removeHooks[dst:])
	s.removeHooks = s.removeHooks[:dst]
	s.removeHooksDirty = false
}

func (s *Store[T]) fireAddHooks(e Entity) {
	n := len(s.addHooks)
	if n == 0 || s.world.suppressHooks || s.world.disposed {
		return
	}
	startEpoch := s.world.clearEpoch
	s.addHookDepth++
	defer func() {
		s.addHookDepth--
		if s.addHookDepth == 0 && s.addHooksDirty {
			s.compactAddHooks()
		}
	}()
	for i := 0; i < n; i++ {
		if s.world.disposed || s.world.clearEpoch != startEpoch || i >= len(s.addHooks) {
			return
		}
		fn := s.addHooks[i].fn
		if fn == nil {
			continue
		}
		d, ok := s.denseIndex(e)
		if !ok {
			return
		}
		fn(e, &s.values[d])
	}
}

func (s *Store[T]) fireAddHooksWithPtr(e Entity, ptr *T) {
	n := len(s.addHooks)
	if n == 0 || s.world.suppressHooks || s.world.disposed {
		return
	}
	startEpoch := s.world.clearEpoch
	s.addHookDepth++
	defer func() {
		s.addHookDepth--
		if s.addHookDepth == 0 && s.addHooksDirty {
			s.compactAddHooks()
		}
	}()
	for i := 0; i < n; i++ {
		if s.world.disposed || s.world.clearEpoch != startEpoch || i >= len(s.addHooks) {
			return
		}
		if fn := s.addHooks[i].fn; fn != nil {
			fn(e, ptr)
		}
	}
}

func (s *Store[T]) fireRemoveHooks(e Entity, ptr *T) {
	n := len(s.removeHooks)
	if n == 0 || s.world.suppressHooks || s.world.disposed {
		return
	}
	startEpoch := s.world.clearEpoch
	s.removeHookDepth++
	defer func() {
		s.removeHookDepth--
		if s.removeHookDepth == 0 && s.removeHooksDirty {
			s.compactRemoveHooks()
		}
	}()
	for i := 0; i < n; i++ {
		if s.world.disposed || s.world.clearEpoch != startEpoch || i >= len(s.removeHooks) {
			return
		}
		if fn := s.removeHooks[i].fn; fn != nil {
			fn(e, ptr)
		}
	}
}

func (s *Store[T]) fireDeferredAdd(e Entity, valIdx int) {
	if len(s.addHooks) == 0 {
		return
	}
	if _, ok := s.denseIndex(e); ok {
		s.fireAddHooks(e)
		return
	}
	if valIdx < len(s.deferredAdds) {
		s.fireAddHooksWithPtr(e, &s.deferredAdds[valIdx])
	}
}

func (s *Store[T]) fireDeferredRemove(e Entity, valIdx int) {
	if len(s.removeHooks) == 0 || valIdx >= len(s.deferredRemoves) {
		return
	}
	s.fireRemoveHooks(e, &s.deferredRemoves[valIdx])
}

func (s *Store[T]) clearDeferred() {
	if len(s.deferredAdds) > 0 {
		clear(s.deferredAdds)
		s.deferredAdds = s.deferredAdds[:0]
	}
	if len(s.deferredRemoves) > 0 {
		clear(s.deferredRemoves)
		s.deferredRemoves = s.deferredRemoves[:0]
	}
}

func (s *Store[T]) resetDeferred() {
	s.deferredAdds = nil
	s.deferredRemoves = nil
}

func (s *Store[T]) clearHooks() {
	s.addHooks = nil
	s.addHooksDirty = false
	s.removeHooks = nil
	s.removeHooksDirty = false
}

func (s *Store[T]) clear() {
	for _, e := range s.dense {
		s.sparse[e.Index()] = 0
	}
	clear(s.values)
	s.dense = s.dense[:0]
	s.values = s.values[:0]
	if len(s.removeScratch) > 0 {
		clear(s.removeScratch)
		s.removeScratch = s.removeScratch[:0]
	}
	s.clearDeferred()
}

func (s *Store[T]) reset() {
	s.dense = nil
	s.values = nil
	s.sparse = nil
	s.removeScratch = nil
	s.resetDeferred()
}

// Set attaches or replaces component v on entity e in w. It is a no-op if e is not alive in w.
// Setting a Transform2D while the World has a Hierarchy2D marks e and its descendants dirty, exactly like Hierarchy2D.SetLocal, so WorldTransform2D never goes stale (#546). Writing through a pointer from Get or a Store still needs Hierarchy2D.MarkDirty.
func Set[T any](w *World, e Entity, v T) {
	if w == nil || w.forbidParallelMutation("Set") || !w.Alive(e) {
		return
	}
	if t, ok := any(v).(Transform2D); ok && w.hierarchy != nil {
		w.hierarchy.SetLocal(e, t)
		return
	}
	ensureStore[T](w).Set(e, v)
}

// Get returns a pointer to entity e's component of type T in w, or (nil, false) if absent or if e is not alive.
func Get[T any](w *World, e Entity) (*T, bool) {
	s := existingStore[T](w)
	if s == nil {
		return nil, false
	}
	return s.Get(e)
}

// Has reports whether live entity e carries component T in w.
func Has[T any](w *World, e Entity) bool {
	s := existingStore[T](w)
	if s == nil {
		return false
	}
	return s.Has(e)
}

// Remove detaches component T from entity e in w if present.
func Remove[T any](w *World, e Entity) {
	if w == nil || w.forbidParallelMutation("Remove") {
		return
	}
	s := existingStore[T](w)
	if s == nil {
		return
	}
	s.Remove(e)
}
