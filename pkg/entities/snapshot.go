package entities

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/jsonedit"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

var (
	// ErrEmptyCodecName reports registering a component codec with an empty type name.
	ErrEmptyCodecName = errors.New("entities: empty codec name")
	// ErrDuplicateCodec reports registering a codec name or component type that is already registered on the World.
	ErrDuplicateCodec = errors.New("entities: duplicate codec registration")
	// ErrUnknownCodec reports a snapshot containing a component type that has no registered codec on the target World.
	ErrUnknownCodec = errors.New("entities: unknown component codec")
	// ErrInvalidSnapshot reports a malformed WorldSnapshot (such as zero generation, duplicate entity index, or out-of-range index).
	ErrInvalidSnapshot = errors.New("entities: invalid world snapshot")
)

// maxSnapshotIndex caps the slot table size restored from a snapshot to prevent unbounded allocation from corrupted data.
const maxSnapshotIndex = 1 << 20

type componentCodec struct {
	name         string
	key          typeKey
	has          func(w *World, e Entity) bool
	encode       func(w *World, e Entity) (json.RawMessage, bool, error)
	decode       func(w *World, e Entity, raw json.RawMessage) error
	decodeStrict func(w *World, e Entity, raw json.RawMessage, patch bool) error
	remove       func(w *World, e Entity) bool
}

// WorldSnapshot is a deterministic, JSON-serializable snapshot of a World's live entities, registered components and registered world resources.
type WorldSnapshot struct {
	Entities  []EntitySnapshot   `json:"entities"`
	Resources []ResourceSnapshot `json:"resources,omitempty"`
}

// ResourceSnapshot holds a single JSON-encoded world resource tagged by its registered resource codec name.
type ResourceSnapshot struct {
	Name string          `json:"name"`
	Data json.RawMessage `json:"data"`
}

// EntitySnapshot captures one live entity's generational handle and its serialized components in sorted type-name order.
type EntitySnapshot struct {
	Index uint32 `json:"index"`
	// Parent is the slot index of this entity's hierarchy parent, when the
	// snapshot recorded one; it is nil for a root entity.
	Parent     *uint32             `json:"parent,omitempty"`
	Generation uint32              `json:"generation"`
	Components []ComponentSnapshot `json:"components,omitempty"`
}

// ComponentSnapshot holds a single JSON-encoded component tagged by its registered codec name.
type ComponentSnapshot struct {
	Type string          `json:"type"`
	Data json.RawMessage `json:"data"`
}

// RegisterCodec registers a JSON codec for component type T under typeName on w.
//
// Only component types with a registered codec are included in WorldSnapshot output. Registering the same typeName or the same Go type T twice returns ErrDuplicateCodec.
func RegisterCodec[T any](w *World, typeName string) error {
	if w == nil {
		return errors.New("entities: nil world")
	}
	if w.forbidParallelMutation("RegisterCodec") {
		return ErrParallelMutation
	}
	if typeName == "" {
		return ErrEmptyCodecName
	}
	k := typeKeyOf[T]()
	if _, exists := w.codecs[typeName]; exists {
		return fmt.Errorf("entities: codec %q: %w", typeName, ErrDuplicateCodec)
	}
	if prev, exists := w.codecByKey[k]; exists {
		return fmt.Errorf("entities: component already registered as %q: %w", prev, ErrDuplicateCodec)
	}
	if w.codecs == nil {
		w.codecs = make(map[string]componentCodec)
		w.codecByKey = make(map[typeKey]string)
	}
	w.codecs[typeName] = componentCodec{
		name: typeName,
		key:  k,
		has: func(w *World, e Entity) bool {
			return Has[T](w, e)
		},
		encode: func(w *World, e Entity) (json.RawMessage, bool, error) {
			v, ok := Get[T](w, e)
			if !ok {
				return nil, false, nil
			}
			data, err := json.Marshal(*v)
			if err != nil {
				return nil, false, err
			}
			return json.RawMessage(data), true, nil
		},
		decode: func(w *World, e Entity, raw json.RawMessage) error {
			var v T
			if err := json.Unmarshal(raw, &v); err != nil {
				return err
			}
			Set[T](w, e, v)
			return nil
		},
		decodeStrict: func(w *World, e Entity, raw json.RawMessage, patch bool) error {
			trimmed := bytes.TrimSpace(raw)
			if len(trimmed) == 0 {
				return errors.New("empty JSON value")
			}
			var v T
			if bytes.Equal(trimmed, []byte("null")) {
				zeroJSON, err := json.Marshal(v)
				if err != nil || !bytes.Equal(bytes.TrimSpace(zeroJSON), []byte("null")) {
					return errors.New("cannot decode null into non-nullable component")
				}
			} else if cur, ok := Get[T](w, e); patch && ok {
				patched, err := jsonedit.Patch(cur, trimmed)
				if err != nil {
					return err
				}
				v = patched
			} else if err := jsonedit.DecodeStrict(trimmed, &v); err != nil {
				return err
			}
			// A value the codec cannot encode, such as one holding a NaN produced by a custom UnmarshalJSON, would make every later EncodeComponent and Snapshot of e fail, so it is refused before it is stored.
			if _, err := json.Marshal(v); err != nil {
				return fmt.Errorf("decoded value cannot be encoded: %w", err)
			}
			Set[T](w, e, v)
			return nil
		},
		remove: func(w *World, e Entity) bool {
			if !Has[T](w, e) {
				return false
			}
			Remove[T](w, e)
			return true
		},
	}
	w.codecByKey[k] = typeName
	w.codecOrder = append(w.codecOrder, typeName)
	slices.Sort(w.codecOrder)
	return nil
}

// CodecNames returns the component codec names registered on w in ascending order.
func (w *World) CodecNames() []string {
	if w == nil || len(w.codecOrder) == 0 {
		return nil
	}
	return slices.Clone(w.codecOrder)
}

// CodecName returns the codec name registered for component type T on w and whether one is registered.
func CodecName[T any](w *World) (string, bool) {
	if w == nil || w.codecByKey == nil {
		return "", false
	}
	name, ok := w.codecByKey[typeKeyOf[T]()]
	return name, ok
}

// HasCodec reports whether live entity e currently carries the codec-registered component named typeName.
func (w *World) HasCodec(e Entity, typeName string) bool {
	if w == nil || w.disposed || !w.Alive(e) {
		return false
	}
	codec, ok := w.codecs[typeName]
	if !ok {
		return false
	}
	return codec.has(w, e)
}

// QueryCodec returns all live entities in w carrying every component codec named in with
// and none of the component codecs named in without, in deterministic order with zero reflection.
//
// When with is non-empty, iteration is driven by the smallest sparse set in with (first on ties)
// in dense order; when with is empty, live entities are visited in ascending slot-index order.
// Unknown codec names in either with or without return an error wrapping [ErrUnknownCodec].
func (w *World) QueryCodec(with []string, without []string) ([]Entity, error) {
	if w == nil {
		return nil, errors.New("entities: nil world")
	}
	if w.disposed {
		return nil, ErrWorldDisposed
	}

	var withKeys []typeKey
	if len(with) > 0 {
		withKeys = make([]typeKey, 0, len(with))
		for _, name := range with {
			codec, ok := w.codecs[name]
			if !ok {
				return nil, fmt.Errorf("entities: component %q: %w", name, ErrUnknownCodec)
			}
			if !slices.Contains(withKeys, codec.key) {
				withKeys = append(withKeys, codec.key)
			}
		}
	}
	var withoutKeys []typeKey
	conflict := false
	if len(without) > 0 {
		withoutKeys = make([]typeKey, 0, len(without))
		for _, name := range without {
			codec, ok := w.codecs[name]
			if !ok {
				return nil, fmt.Errorf("entities: component %q: %w", name, ErrUnknownCodec)
			}
			if slices.Contains(withKeys, codec.key) {
				conflict = true
			}
			if !slices.Contains(withoutKeys, codec.key) {
				withoutKeys = append(withoutKeys, codec.key)
			}
		}
	}
	if conflict || w.count == 0 {
		return nil, nil
	}

	var exclStores []anyStore
	if len(withoutKeys) > 0 && w.byType != nil {
		exclStores = make([]anyStore, 0, len(withoutKeys))
		for _, k := range withoutKeys {
			if s := w.byType[k]; s != nil && s.len() > 0 {
				exclStores = append(exclStores, s)
			}
		}
	}

	if len(withKeys) == 0 {
		out := make([]Entity, 0, w.count)
		for i := 0; i < len(w.states); i++ {
			if w.states[i] != slotAlive {
				continue
			}
			e := makeEntity(uint32(i), w.gens[i])
			excluded := false
			for _, ex := range exclStores {
				if ex.hasEntity(e) {
					excluded = true
					break
				}
			}
			if !excluded {
				out = append(out, e)
			}
		}
		if len(out) == 0 {
			return nil, nil
		}
		return out, nil
	}

	if w.byType == nil {
		return nil, nil
	}
	withStores := make([]anyStore, len(withKeys))
	driverIdx := 0
	for i, k := range withKeys {
		s := w.byType[k]
		if s == nil || s.len() == 0 {
			return nil, nil
		}
		withStores[i] = s
		if s.len() < withStores[driverIdx].len() {
			driverIdx = i
		}
	}

	driver := withStores[driverIdx]
	dense := driver.denseEntities()
	out := make([]Entity, 0, len(dense))
	for _, e := range dense {
		if !w.Alive(e) {
			continue
		}
		ok := true
		for i, s := range withStores {
			if i == driverIdx {
				continue
			}
			if !s.hasEntity(e) {
				ok = false
				break
			}
		}
		if !ok {
			continue
		}
		for _, ex := range exclStores {
			if ex.hasEntity(e) {
				ok = false
				break
			}
		}
		if ok {
			out = append(out, e)
		}
	}
	if len(out) == 0 {
		return nil, nil
	}
	return out, nil
}

// EncodeComponent encodes the codec-registered component named typeName on live entity e as JSON.
// It returns (nil, false, nil) when e is not alive, typeName is not registered, or e does not carry the component.
func (w *World) EncodeComponent(e Entity, typeName string) (json.RawMessage, bool, error) {
	if w == nil {
		return nil, false, errors.New("entities: nil world")
	}
	if w.disposed {
		return nil, false, ErrWorldDisposed
	}
	if !w.Alive(e) {
		return nil, false, nil
	}
	codec, ok := w.codecs[typeName]
	if !ok {
		return nil, false, nil
	}
	raw, present, err := codec.encode(w, e)
	if err != nil {
		return nil, false, fmt.Errorf("entities: encode %s on %s: %w", typeName, e, err)
	}
	return raw, present, nil
}

// DecodeComponent strictly decodes raw JSON into the codec-registered component named typeName and attaches or replaces it on live entity e. Unknown JSON fields, trailing data, invalid nulls for non-nullable component types and values the codec cannot encode back, such as a NaN, are rejected without mutating e.
func (w *World) DecodeComponent(e Entity, typeName string, raw json.RawMessage) error {
	return w.decodeComponentStrict(e, typeName, raw, false)
}

// PatchComponent strictly decodes raw JSON onto live entity e's existing codec-registered component (or its zero value when absent) and writes the result back atomically. Fields the patch does not change keep their current values, including unexported fields, fields tagged `json:"-"` and the identity of pointers, maps and slices. Unknown JSON fields, trailing data and values the codec cannot encode back, such as a NaN, are rejected without mutating e.
func (w *World) PatchComponent(e Entity, typeName string, raw json.RawMessage) error {
	return w.decodeComponentStrict(e, typeName, raw, true)
}

func (w *World) decodeComponentStrict(e Entity, typeName string, raw json.RawMessage, patch bool) error {
	if w == nil {
		return errors.New("entities: nil world")
	}
	if w.forbidParallelMutation("World.DecodeComponent") {
		return ErrParallelMutation
	}
	if w.disposed {
		return ErrWorldDisposed
	}
	if !w.Alive(e) {
		return ErrDeadEntity
	}
	codec, ok := w.codecs[typeName]
	if !ok {
		return fmt.Errorf("entities: component %q: %w", typeName, ErrUnknownCodec)
	}
	if err := codec.decodeStrict(w, e, raw, patch); err != nil {
		return fmt.Errorf("entities: decode %s on %s: %w", typeName, e, err)
	}
	return nil
}

// RemoveComponent detaches the codec-registered component named typeName from live entity e and reports whether it was present.
func (w *World) RemoveComponent(e Entity, typeName string) (bool, error) {
	if w == nil {
		return false, errors.New("entities: nil world")
	}
	if w.forbidParallelMutation("World.RemoveComponent") {
		return false, ErrParallelMutation
	}
	if w.disposed {
		return false, ErrWorldDisposed
	}
	if !w.Alive(e) {
		return false, ErrDeadEntity
	}
	codec, ok := w.codecs[typeName]
	if !ok {
		return false, fmt.Errorf("entities: component %q: %w", typeName, ErrUnknownCodec)
	}
	return codec.remove(w, e), nil
}

// EntityComponents encodes all codec-registered components carried by live entity e in ascending codec-name order.
func (w *World) EntityComponents(e Entity) ([]ComponentSnapshot, error) {
	if w == nil {
		return nil, errors.New("entities: nil world")
	}
	if w.disposed {
		return nil, ErrWorldDisposed
	}
	if !w.Alive(e) {
		return nil, nil
	}
	var out []ComponentSnapshot
	for _, name := range w.codecOrder {
		codec := w.codecs[name]
		raw, ok, err := codec.encode(w, e)
		if err != nil {
			return nil, fmt.Errorf("entities: encode %s on %s: %w", name, e, err)
		}
		if ok {
			out = append(out, ComponentSnapshot{
				Type: name,
				Data: raw,
			})
		}
	}
	return out, nil
}

// Snapshot encodes all live entities, their codec-registered components and all codec-registered world resources into a deterministic WorldSnapshot.
// Entities are emitted in ascending slot-index order, each entity's components in ascending codec-name order, and resources in ascending resource-codec-name order.
func (w *World) Snapshot() (WorldSnapshot, error) {
	if w == nil {
		return WorldSnapshot{}, errors.New("entities: nil world")
	}
	if w.disposed {
		return WorldSnapshot{}, ErrWorldDisposed
	}
	snap := WorldSnapshot{
		Entities: make([]EntitySnapshot, 0, w.count),
	}
	for i := 0; i < len(w.states); i++ {
		if w.states[i] != slotAlive {
			continue
		}
		e := makeEntity(uint32(i), w.gens[i])
		es := EntitySnapshot{
			Index:      uint32(i),
			Generation: w.gens[i],
		}
		if w.hierarchy != nil && int(i) < len(w.hierarchy.nodes) {
			n := &w.hierarchy.nodes[i]
			if n.entity == e && n.parent != Zero {
				pi := n.parent.Index()
				es.Parent = &pi
			}
		}
		for _, name := range w.codecOrder {
			codec := w.codecs[name]
			raw, ok, err := codec.encode(w, e)
			if err != nil {
				return WorldSnapshot{}, fmt.Errorf("entities: encode %s on %s: %w", name, e, err)
			}
			if ok {
				es.Components = append(es.Components, ComponentSnapshot{
					Type: name,
					Data: raw,
				})
			}
		}
		snap.Entities = append(snap.Entities, es)
	}
	for _, name := range w.resourceCodecOrder {
		codec := w.resourceCodecs[name]
		raw, ok, err := codec.encode(w)
		if err != nil {
			return WorldSnapshot{}, fmt.Errorf("entities: encode resource %s: %w", name, err)
		}
		if ok {
			snap.Resources = append(snap.Resources, ResourceSnapshot{
				Name: name,
				Data: raw,
			})
		}
	}
	return snap, nil
}

// Restore atomically replaces w's entities, components and typed world resources with snap using w's registered codecs.
//
// Entity indices and generations are preserved verbatim so cross-entity references stored inside components remain valid, while slots omitted from snap keep bumped generations so stale handles from before Restore never alias newly spawned entities. If decoding fails (for example due to an unknown codec or invalid JSON), w is left completely unchanged.
//
// An error about the snapshot's contents is a *loaderr.Error that names the field at fault, such as "entities[2].parent", and how to fix it, and matches ErrInvalidSnapshot or ErrUnknownCodec with errors.Is.
func (w *World) Restore(snap WorldSnapshot) error {
	if w == nil {
		return errors.New("entities: nil world")
	}
	if w.forbidParallelMutation("World.Restore") {
		return ErrParallelMutation
	}
	if w.disposed {
		return ErrWorldDisposed
	}
	r, err := w.prepareRestore(snap)
	if err != nil {
		return err
	}
	return w.commitRestore(r)
}

// restored is a snapshot decoded into a world of its own, ready for commitRestore to move into the world it was prepared for.
type restored struct {
	tmp   *World
	links [][2]Entity
}

// fixSnapshot is the fix for a snapshot this build cannot restore.
const fixSnapshot = "save the world again with SaveWorld from this build; a snapshot edited by hand must keep the indices, generations and parents SaveWorld wrote"

// prepareRestore decodes snap without touching w.
func (w *World) prepareRestore(snap WorldSnapshot) (*restored, error) {
	tmp := &World{}
	var links [][2]Entity
	var aliveSize int
	if len(snap.Entities) > 0 {
		var maxIdx uint32
		gens := make(map[uint32]uint32, len(snap.Entities))
		// position maps an entity index to where it is in snap.Entities, for errors.
		position := make(map[uint32]int, len(snap.Entities))
		for i, es := range snap.Entities {
			at := loaderr.Path("entities", i)
			if es.Generation == 0 {
				return nil, loaderr.Errorf(loaderr.Join(at, "generation"), fixSnapshot, "index %d has zero generation: %w", es.Index, ErrInvalidSnapshot)
			}
			if es.Index >= maxSnapshotIndex {
				return nil, loaderr.Errorf(loaderr.Join(at, "index"), fixSnapshot, "index %d exceeds limit: %w", es.Index, ErrInvalidSnapshot)
			}
			if _, dup := gens[es.Index]; dup {
				return nil, loaderr.Errorf(loaderr.Join(at, "index"), fixSnapshot, "duplicate entity index %d: %w", es.Index, ErrInvalidSnapshot)
			}
			position[es.Index] = i
			gens[es.Index] = es.Generation
			if es.Index > maxIdx {
				maxIdx = es.Index
			}
		}
		// Validate the recorded parent links before touching w: the parent must
		// exist in the snapshot and the links must form a forest, born in the
		// same order Restore writes them.
		for i, es := range snap.Entities {
			if es.Parent == nil {
				continue
			}
			if *es.Parent == es.Index {
				return nil, loaderr.Errorf(loaderr.Path("entities", i, "parent"), fixSnapshot, "entity %d is its own parent: %w", es.Index, ErrInvalidSnapshot)
			}
			parentGen, ok := gens[*es.Parent]
			if !ok {
				return nil, loaderr.Errorf(loaderr.Path("entities", i, "parent"), fixSnapshot, "entity %d has unknown parent %d: %w", es.Index, *es.Parent, ErrInvalidSnapshot)
			}
			links = append(links, [2]Entity{
				makeEntity(es.Index, es.Generation),
				makeEntity(*es.Parent, parentGen),
			})
		}
		parentOf := make(map[uint32]uint32, len(snap.Entities))
		for _, es := range snap.Entities {
			if es.Parent != nil {
				parentOf[es.Index] = *es.Parent
			}
		}
		// Walked in snapshot order, so the same cycle is reported every time.
		for _, es := range snap.Entities {
			start := es.Index
			if _, ok := parentOf[start]; !ok {
				continue
			}
			steps := 0
			for at := start; ; {
				parent, ok := parentOf[at]
				if !ok {
					break
				}
				steps++
				if steps > len(parentOf) {
					return nil, loaderr.Errorf(loaderr.Path("entities", position[start], "parent"), fixSnapshot, "hierarchy cycle through entity %d: %w", start, ErrInvalidSnapshot)
				}
				at = parent
			}
		}
		aliveSize = int(maxIdx) + 1
	}

	gensSize := max(aliveSize, len(w.gens))
	if gensSize > 0 {
		tmp.gens = make([]uint32, gensSize)
		for i := range tmp.gens {
			// A dead slot must not reuse a generation this world already
			// issued, or a stale handle would alias after the load.
			tmp.gens[i] = w.nextSlotGen(i)
		}
	}
	if aliveSize > 0 {
		tmp.states = make([]uint8, aliveSize)
		tmp.spawnSeqs = make([]uint64, aliveSize)
		for _, es := range snap.Entities {
			// If this world already issued generations beyond es.Generation for
			// es.Index, keep a floor so destroying this restored entity never
			// re-issues a generation that an older handle still holds.
			if prevNext := tmp.gens[es.Index]; prevNext > es.Generation && prevNext > nextGen(es.Generation) {
				if tmp.floorGens == nil {
					tmp.floorGens = make([]uint32, aliveSize)
				}
				tmp.floorGens[es.Index] = prevNext
			}
			tmp.gens[es.Index] = es.Generation
			tmp.states[es.Index] = slotAlive
			tmp.nextSpawnSeq++
			tmp.spawnSeqs[es.Index] = tmp.nextSpawnSeq
			tmp.count++
		}
		if freeCap := aliveSize - tmp.count; freeCap > 0 {
			tmp.free = make([]uint32, 0, freeCap)
		}
		for i := aliveSize - 1; i >= 0; i-- {
			if tmp.states[i] != slotAlive {
				tmp.free = append(tmp.free, uint32(i))
			}
		}

		for i, es := range snap.Entities {
			e := makeEntity(es.Index, es.Generation)
			for j, cs := range es.Components {
				at := loaderr.Path("entities", i, "components", j)
				codec, ok := w.codecs[cs.Type]
				if !ok {
					return nil, loaderr.Errorf(loaderr.Join(at, "type"), "register the component's codec with RegisterCodec before loading, or remove the component", "component %q on %s: %w", cs.Type, e, ErrUnknownCodec)
				}
				if err := codec.decode(tmp, e, cs.Data); err != nil {
					return nil, loaderr.Errorf(loaderr.Join(at, "data"), "write the data as the component type's JSON, as SaveWorld does", "decode %q on %s: %w", cs.Type, e, err)
				}
			}
		}
	}
	if len(snap.Resources) > 0 {
		seenResources := make(map[string]struct{}, len(snap.Resources))
		for i, rs := range snap.Resources {
			at := loaderr.Path("resources", i)
			if strings.TrimSpace(rs.Name) == "" {
				return nil, loaderr.Errorf(loaderr.Join(at, "name"), fixSnapshot, "empty resource name: %w", ErrInvalidSnapshot)
			}
			if _, dup := seenResources[rs.Name]; dup {
				return nil, loaderr.Errorf(loaderr.Join(at, "name"), fixSnapshot, "duplicate resource %q: %w", rs.Name, ErrInvalidSnapshot)
			}
			seenResources[rs.Name] = struct{}{}
			codec, ok := w.resourceCodecs[rs.Name]
			if !ok {
				return nil, loaderr.Errorf(loaderr.Join(at, "name"), "register the resource's codec with RegisterResourceCodec before loading, or remove the resource", "resource %q: %w", rs.Name, ErrUnknownCodec)
			}
			if err := codec.decode(tmp, rs.Data); err != nil {
				return nil, loaderr.Errorf(loaderr.Join(at, "data"), "write the data as the resource type's JSON, as SaveWorld does", "decode resource %q: %w", rs.Name, err)
			}
		}
	}
	return &restored{tmp: tmp, links: links}, nil
}

// commitRestore moves r, which prepareRestore made for w, into w.
// Restore does not run lifecycle hooks.
func (w *World) commitRestore(r *restored) error {
	if w.forbidParallelMutation("World.Restore") {
		return ErrParallelMutation
	}
	tmp, links := r.tmp, r.links
	w.clearEpoch++
	w.commands.clear()
	w.clearDeferredHooks()
	if len(w.destroyRemoves) > 0 {
		clear(w.destroyRemoves)
		w.destroyRemoves = w.destroyRemoves[:0]
	}
	prevSuppress := w.suppressHooks
	w.suppressHooks = true
	defer func() { w.suppressHooks = prevSuppress }()

	// Commit decoded state into w, preserving existing *Store[T] pointers where present.
	w.gens = tmp.gens
	w.states = tmp.states
	w.free = tmp.free
	w.floorGens = tmp.floorGens
	w.spawnSeqs = tmp.spawnSeqs
	w.nextSpawnSeq = tmp.nextSpawnSeq
	w.groupIndex = tmp.groupIndex
	w.count = tmp.count

	for _, existing := range w.stores {
		if next, ok := tmp.byType[existing.key()]; ok {
			existing.swapFrom(next)
		} else {
			existing.clear()
		}
	}
	for _, next := range tmp.stores {
		if _, ok := w.byType[next.key()]; !ok {
			if w.byType == nil {
				w.byType = make(map[typeKey]anyStore)
			}
			next.reparent(w)
			w.byType[next.key()] = next
			w.stores = append(w.stores, next)
		}
	}
	w.resources = tmp.resources
	h := w.hierarchy
	if h != nil {
		h.onWorldRestore()
	}
	if len(links) > 0 {
		if h == nil {
			h = NewHierarchy2D(w)
		}
		// keepWorld=false: the local transforms already hold the saved locals.
		for _, link := range links {
			if err := h.SetParent(link[0], link[1], false); err != nil {
				return fmt.Errorf("entities: restore hierarchy: %w", err)
			}
		}
		h.Sync()
	}
	return nil
}

// SaveWorld snapshots w and writes it to slot in store through game/save.
func SaveWorld(store *save.Store, slot string, w *World) error {
	if store == nil {
		return errors.New("entities: nil save store")
	}
	snap, err := w.Snapshot()
	if err != nil {
		return err
	}
	return store.Save(slot, snap)
}

// LoadWorld reads slot from store through game/save and atomically restores it into w.
func LoadWorld(store *save.Store, slot string, w *World) error {
	if store == nil {
		return errors.New("entities: nil save store")
	}
	if w == nil {
		return errors.New("entities: nil world")
	}
	if w.disposed {
		return ErrWorldDisposed
	}
	var snap WorldSnapshot
	var r *restored
	// The snapshot is checked while the save is decoded, so its errors give the line in the slot, and a primary copy that cannot be restored falls back to the backup.
	err := store.LoadChecked(slot, &snap, func() error {
		var err error
		r, err = w.prepareRestore(snap)
		return err
	})
	if err != nil {
		return err
	}
	return w.commitRestore(r)
}
