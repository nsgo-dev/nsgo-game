package inventory

import (
	"errors"
	"fmt"
)

var (
	// ErrUnknownItem reports an item ID the catalog does not define.
	ErrUnknownItem = errors.New("inventory: unknown item")
	// ErrInvalidCount reports a non-positive count, or a count larger than a stack holds.
	ErrInvalidCount = errors.New("inventory: invalid count")
	// ErrSlotOutOfRange reports a container slot index outside [0, Len).
	ErrSlotOutOfRange = errors.New("inventory: slot out of range")
	// ErrEmptySlot reports an operation that needs an item in a slot that holds none.
	ErrEmptySlot = errors.New("inventory: slot is empty")
	// ErrSlotOccupied reports a destination slot holding a different item or different per-stack data, or one without room for the items being moved.
	ErrSlotOccupied = errors.New("inventory: slot is occupied")
	// ErrFull reports that a container has no room for all of the items asked for.
	ErrFull = errors.New("inventory: container is full")
	// ErrNotEnough reports a container holding fewer of an item than asked for.
	ErrNotEnough = errors.New("inventory: not enough items")
	// ErrCatalogMismatch reports an operation across containers or equipment built from different catalogs.
	ErrCatalogMismatch = errors.New("inventory: different catalogs")
)

// Stack is a count of one item in a slot, with optional per-stack Data. The zero Stack is an empty slot.
type Stack struct {
	// Item is the item's ID in the catalog; empty for an empty slot.
	Item string `json:"item" yaml:"item"`
	// Count is how many of the item the slot holds; 0 for an empty slot.
	Count int `json:"count,omitempty" yaml:"count,omitempty"`
	// Data holds optional per-stack instance fields declared on the item's ItemDef, such as durability, quality or a custom name.
	Data StackData `json:"data,omitempty" yaml:"data,omitempty"`
}

// Empty reports whether the stack holds nothing.
func (s Stack) Empty() bool { return s.Item == "" || s.Count <= 0 }

// Clone returns an independent copy of s, including a copy of s.Data.
func (s Stack) Clone() Stack {
	if s.Empty() {
		return Stack{}
	}
	return Stack{Item: s.Item, Count: s.Count, Data: s.Data.Clone()}
}

// Equal reports whether s and other represent the same item, count and per-stack data.
// Any two empty stacks are equal.
func (s Stack) Equal(other Stack) bool {
	if s.Empty() && other.Empty() {
		return true
	}
	return s.Item == other.Item && s.Count == other.Count && s.Data.Equal(other.Data)
}

// Container is a fixed number of slots holding item stacks from one Catalog. The zero Container is not usable; create one with NewContainer.
type Container struct {
	catalog *Catalog
	slots   []Stack
}

// NewContainer returns an empty container with size slots, in [1, MaxContainerSize], holding items from catalog.
func NewContainer(catalog *Catalog, size int) (*Container, error) {
	if catalog == nil {
		return nil, errors.New("inventory: nil catalog")
	}
	if size < 1 || size > MaxContainerSize {
		return nil, fmt.Errorf("inventory: container size %d must be in [1, %d]", size, MaxContainerSize)
	}
	return &Container{catalog: catalog, slots: make([]Stack, size)}, nil
}

// Catalog returns the catalog the container's items come from.
func (c *Container) Catalog() *Catalog { return c.catalog }

// Len returns the number of slots.
func (c *Container) Len() int { return len(c.slots) }

// Slot returns a copy of the stack in slot i, or an empty Stack when i is out of range.
func (c *Container) Slot(i int) Stack {
	if i < 0 || i >= len(c.slots) {
		return Stack{}
	}
	return c.slots[i].Clone()
}

// Slots returns a copy of every slot in order.
func (c *Container) Slots() []Stack {
	out := make([]Stack, len(c.slots))
	for i, s := range c.slots {
		out[i] = s.Clone()
	}
	return out
}

// Count returns how many of item the container holds across all slots, regardless of per-stack data.
func (c *Container) Count(item string) int {
	n := 0
	for _, s := range c.slots {
		if s.Item == item {
			n += s.Count
		}
	}
	return n
}

// CountTag returns how many items carrying tag (or a child tag under it) the container holds across all slots.
func (c *Container) CountTag(tag string) int {
	if tag == "" {
		return 0
	}
	n := 0
	for _, s := range c.slots {
		if s.Empty() {
			continue
		}
		if def, ok := c.catalog.def(s.Item); ok && def.HasTag(tag) {
			n += s.Count
		}
	}
	return n
}

// IsEmpty reports whether every slot is empty.
func (c *Container) IsEmpty() bool {
	for _, s := range c.slots {
		if !s.Empty() {
			return false
		}
	}
	return true
}

// AddOptions configures how RoomWithOptions, AddWithOptions and AddAllWithOptions measure or place items.
// The zero AddOptions matches Add (default per-stack data, merging into any compatible stack).
type AddOptions struct {
	// Data holds optional per-stack instance fields validated against ItemDef.Data with defaults applied.
	Data StackData
	// CanMerge, when non-nil, reports whether the added items may merge into the compatible non-full stack at slot.
	// It is called only for non-empty slots whose Item and resolved Data match and whose Count is below MaxStack, with a cloned Stack.
	// Returning false skips merging into that slot; remaining items still try later compatible slots and then empty slots.
	CanMerge func(slot int, existing Stack) bool
}

// Room returns how many more of item (with its default per-stack data) the container can hold: the free space in its stacks of item with matching data plus a full stack per empty slot. It returns 0 for an item the catalog does not define.
func (c *Container) Room(item string) int {
	return c.RoomWithData(item, nil)
}

// RoomWithData returns how many more of item carrying data (with declared defaults applied) the container can hold. It returns 0 for an unknown item or invalid data.
func (c *Container) RoomWithData(item string, data StackData) int {
	return c.RoomWithOptions(item, AddOptions{Data: data})
}

// RoomWithOptions returns how many more of item can be placed under opts, respecting opts.Data and opts.CanMerge. It returns 0 for an unknown item or invalid data.
func (c *Container) RoomWithOptions(item string, opts AddOptions) int {
	def, ok := c.catalog.def(item)
	if !ok {
		return 0
	}
	resolved, err := def.resolveData(opts.Data)
	if err != nil {
		return 0
	}
	return c.room(item, def.EffectiveMaxStack(), resolved, opts.CanMerge)
}

func (c *Container) room(item string, max int, data StackData, canMerge func(slot int, existing Stack) bool) int {
	n := 0
	for i, s := range c.slots {
		switch {
		case s.Empty():
			n += max
		case s.Item == item && s.Data.Equal(data) && s.Count < max:
			if canMerge == nil || canMerge(i, s.Clone()) {
				n += max - s.Count
			}
		}
	}
	return n
}

// Add puts up to count of item (with any declared default data) into the container and returns how many did not fit. It first tops up existing stacks of item with matching data in slot order, then fills empty slots in slot order. It returns ErrUnknownItem or ErrInvalidCount, adding nothing, when item is not in the catalog or count is not positive.
func (c *Container) Add(item string, count int) (remaining int, err error) {
	return c.AddWithData(item, count, nil)
}

// AddWithData puts up to count of item carrying data (validated against ItemDef.Data with defaults applied) into the container and returns how many did not fit. Stacks only merge when their items and data are equal.
func (c *Container) AddWithData(item string, count int, data StackData) (remaining int, err error) {
	return c.AddWithOptions(item, count, AddOptions{Data: data})
}

// AddWithOptions puts up to count of item into the container under opts and returns how many did not fit. It first tops up existing stacks of item with equal Data (skipping slots for which opts.CanMerge returns false) in slot order, then fills empty slots in slot order. It returns ErrUnknownItem, ErrInvalidCount or ErrInvalidData, adding nothing, when the inputs are invalid.
func (c *Container) AddWithOptions(item string, count int, opts AddOptions) (remaining int, err error) {
	def, err := c.lookup(item, count)
	if err != nil {
		return count, err
	}
	resolved, err := def.resolveData(opts.Data)
	if err != nil {
		return count, err
	}
	return c.addResolved(item, count, def.EffectiveMaxStack(), resolved, opts.CanMerge), nil
}

func (c *Container) addResolved(item string, count, max int, resolved StackData, canMerge func(slot int, existing Stack) bool) int {
	remaining := count
	for i := range c.slots {
		if remaining == 0 {
			return 0
		}
		s := &c.slots[i]
		if s.Item == item && s.Data.Equal(resolved) && s.Count < max {
			if canMerge != nil && !canMerge(i, s.Clone()) {
				continue
			}
			n := min(remaining, max-s.Count)
			s.Count += n
			remaining -= n
		}
	}
	for i := range c.slots {
		if remaining == 0 {
			return 0
		}
		s := &c.slots[i]
		if s.Empty() {
			n := min(remaining, max)
			*s = Stack{Item: item, Count: n, Data: resolved.Clone()}
			remaining -= n
		}
	}
	return remaining
}

// AddAt puts up to count of item carrying data (validated against ItemDef.Data with defaults applied) into slot without touching any other slot, and returns how many did not fit.
// Into an empty slot it places up to the item's MaxStack; onto the same item with equal Data it tops up that stack up to MaxStack (returning count unchanged when already full).
// It returns ErrSlotOutOfRange, ErrUnknownItem, ErrInvalidCount, ErrInvalidData or ErrSlotOccupied (when slot holds a different item or different Data), leaving the container unchanged.
func (c *Container) AddAt(slot int, item string, count int, data StackData) (remaining int, err error) {
	if err := c.checkSlot(slot); err != nil {
		return count, err
	}
	def, err := c.lookup(item, count)
	if err != nil {
		return count, err
	}
	resolved, err := def.resolveData(data)
	if err != nil {
		return count, err
	}
	max := def.EffectiveMaxStack()
	s := &c.slots[slot]
	if s.Empty() {
		n := min(count, max)
		*s = Stack{Item: item, Count: n, Data: resolved}
		return count - n, nil
	}
	if s.Item != item || !s.Data.Equal(resolved) {
		return count, fmt.Errorf("%w: slot %d cannot take %q", ErrSlotOccupied, slot, item)
	}
	if s.Count >= max {
		return count, nil
	}
	n := min(count, max-s.Count)
	s.Count += n
	return count - n, nil
}

// AddAll puts all count of item into the container the way Add does, or returns ErrFull and adds nothing when they do not all fit.
func (c *Container) AddAll(item string, count int) error {
	return c.AddAllWithData(item, count, nil)
}

// AddAllWithData puts all count of item carrying data into the container the way AddWithData does, or returns ErrFull and adds nothing when they do not all fit.
func (c *Container) AddAllWithData(item string, count int, data StackData) error {
	return c.AddAllWithOptions(item, count, AddOptions{Data: data})
}

// AddAllWithOptions puts all count of item into the container the way AddWithOptions does, or returns ErrFull and adds nothing when they do not all fit.
func (c *Container) AddAllWithOptions(item string, count int, opts AddOptions) error {
	def, err := c.lookup(item, count)
	if err != nil {
		return err
	}
	resolved, err := def.resolveData(opts.Data)
	if err != nil {
		return err
	}
	max := def.EffectiveMaxStack()
	if opts.CanMerge == nil {
		if c.room(item, max, resolved, nil) < count {
			return fmt.Errorf("%w: no room for %d %q", ErrFull, count, item)
		}
		c.addResolved(item, count, max, resolved, nil)
		return nil
	}
	// Evaluate CanMerge once per compatible non-full slot before mutating anything.
	var room int64
	var mergeSlots []int
	for i, s := range c.slots {
		switch {
		case s.Empty():
			room += int64(max)
		case s.Item == item && s.Data.Equal(resolved) && s.Count < max:
			if opts.CanMerge(i, s.Clone()) {
				room += int64(max - s.Count)
				mergeSlots = append(mergeSlots, i)
			}
		}
	}
	if room < int64(count) {
		return fmt.Errorf("%w: no room for %d %q", ErrFull, count, item)
	}
	remaining := count
	for _, i := range mergeSlots {
		if remaining == 0 {
			return nil
		}
		s := &c.slots[i]
		n := min(remaining, max-s.Count)
		s.Count += n
		remaining -= n
	}
	for i := range c.slots {
		if remaining == 0 {
			return nil
		}
		s := &c.slots[i]
		if s.Empty() {
			n := min(remaining, max)
			*s = Stack{Item: item, Count: n, Data: resolved.Clone()}
			remaining -= n
		}
	}
	return nil
}

// SetData replaces the per-stack data of slot i after validating data against the item's declared ItemDef.Data fields (applying declared defaults for omitted fields). On any error the slot is left unchanged.
func (c *Container) SetData(i int, data StackData) error {
	if err := c.checkSlot(i); err != nil {
		return err
	}
	s := &c.slots[i]
	if s.Empty() {
		return fmt.Errorf("%w: slot %d", ErrEmptySlot, i)
	}
	def, ok := c.catalog.def(s.Item)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownItem, s.Item)
	}
	resolved, err := def.resolveData(data)
	if err != nil {
		return err
	}
	s.Data = resolved
	return nil
}

// SetDataField updates one declared per-stack data field on slot i, keeping the stack's other fields intact. On any error the slot is left unchanged.
func (c *Container) SetDataField(i int, field string, value DataValue) error {
	if err := c.checkSlot(i); err != nil {
		return err
	}
	s := &c.slots[i]
	if s.Empty() {
		return fmt.Errorf("%w: slot %d", ErrEmptySlot, i)
	}
	def, ok := c.catalog.def(s.Item)
	if !ok {
		return fmt.Errorf("%w: %q", ErrUnknownItem, s.Item)
	}
	next := s.Data.Clone()
	if next == nil {
		next = make(StackData, 1)
	}
	next[field] = value
	resolved, err := def.resolveData(next)
	if err != nil {
		return err
	}
	s.Data = resolved
	return nil
}

// Remove takes count of item out of the container, from the last slot holding it backwards, or returns ErrNotEnough and removes nothing when the container holds fewer.
func (c *Container) Remove(item string, count int) error {
	if _, err := c.lookup(item, count); err != nil {
		return err
	}
	if have := c.Count(item); have < count {
		return fmt.Errorf("%w: have %d %q, want %d", ErrNotEnough, have, item, count)
	}
	for i := len(c.slots) - 1; i >= 0 && count > 0; i-- {
		s := &c.slots[i]
		if s.Item != item {
			continue
		}
		n := min(count, s.Count)
		s.Count -= n
		count -= n
		if s.Count == 0 {
			*s = Stack{}
		}
	}
	return nil
}

// RemoveAt takes count items out of slot i and returns them as a Stack. It returns ErrEmptySlot for an empty slot and ErrInvalidCount when count is not in [1, the slot's count].
func (c *Container) RemoveAt(i, count int) (Stack, error) {
	if err := c.checkSlot(i); err != nil {
		return Stack{}, err
	}
	s := &c.slots[i]
	if s.Empty() {
		return Stack{}, fmt.Errorf("%w: slot %d", ErrEmptySlot, i)
	}
	if count < 1 || count > s.Count {
		return Stack{}, fmt.Errorf("%w: %d from a stack of %d", ErrInvalidCount, count, s.Count)
	}
	out := Stack{Item: s.Item, Count: count, Data: s.Data.Clone()}
	s.Count -= count
	if s.Count == 0 {
		*s = Stack{}
	}
	return out, nil
}

// Clear empties every slot.
func (c *Container) Clear() {
	clear(c.slots)
}

// Move moves the stack in slot from to slot to within the container, as MoveTo does.
func (c *Container) Move(from, to int) error {
	return c.MoveTo(from, c, to)
}

// MoveTo moves the whole stack in slot from into slot to of dst, which may be c itself:
//   - into an empty slot, the stack moves there, keeping its per-stack data;
//   - onto a stack of the same item with equal per-stack data, as many as that stack has room for merge into it and the rest stay in from;
//   - onto a different item, or onto the same item with different per-stack data, the two stacks swap.
//
// Moving a slot onto itself does nothing. It returns ErrEmptySlot when slot from is empty and ErrCatalogMismatch when dst uses a different catalog.
func (c *Container) MoveTo(from int, dst *Container, to int) error {
	if err := c.checkPair(from, dst, to); err != nil {
		return err
	}
	src := &c.slots[from]
	if src.Empty() {
		return fmt.Errorf("%w: slot %d", ErrEmptySlot, from)
	}
	if dst == c && from == to {
		return nil
	}
	d := &dst.slots[to]
	switch {
	case d.Empty():
		*d, *src = *src, Stack{}
	case d.Item == src.Item && d.Data.Equal(src.Data):
		def, _ := c.catalog.def(src.Item)
		n := min(src.Count, def.EffectiveMaxStack()-d.Count)
		if n <= 0 {
			return nil
		}
		d.Count += n
		src.Count -= n
		if src.Count == 0 {
			*src = Stack{}
		}
	default:
		*d, *src = *src, *d
	}
	return nil
}

// Split moves count items from slot from to slot to within the container, as SplitTo does.
func (c *Container) Split(from, to, count int) error {
	return c.SplitTo(from, c, to, count)
}

// SplitTo moves count items, in [1, the stack's count], from slot from into slot to of dst, which must be empty or hold the same item with equal per-stack data and room for all count. Splitting into an empty slot copies per-stack data. It returns ErrSlotOccupied, moving nothing, when slot to holds a different item, different data, or lacks the room, and does nothing when from and to are the same slot.
func (c *Container) SplitTo(from int, dst *Container, to int, count int) error {
	if err := c.checkPair(from, dst, to); err != nil {
		return err
	}
	src := &c.slots[from]
	if src.Empty() {
		return fmt.Errorf("%w: slot %d", ErrEmptySlot, from)
	}
	if count < 1 || count > src.Count {
		return fmt.Errorf("%w: %d from a stack of %d", ErrInvalidCount, count, src.Count)
	}
	if dst == c && from == to {
		return nil
	}
	d := &dst.slots[to]
	if !d.Empty() {
		def, _ := c.catalog.def(src.Item)
		if d.Item != src.Item || !d.Data.Equal(src.Data) || d.Count+count > def.EffectiveMaxStack() {
			return fmt.Errorf("%w: slot %d cannot take %d %q", ErrSlotOccupied, to, count, src.Item)
		}
		d.Count += count
	} else {
		*d = Stack{Item: src.Item, Count: count, Data: src.Data.Clone()}
	}
	src.Count -= count
	if src.Count == 0 {
		*src = Stack{}
	}
	return nil
}

// Transfer quick-moves the stack in slot from into dst the way AddWithData does (topping up dst's stacks of the item with equal data, then filling its empty slots) and returns how many moved; what does not fit stays in slot from. dst must be a different container from the same catalog.
func (c *Container) Transfer(from int, dst *Container) (moved int, err error) {
	if err := c.checkSlot(from); err != nil {
		return 0, err
	}
	if dst == nil {
		return 0, errors.New("inventory: nil destination container")
	}
	if dst == c {
		return 0, errors.New("inventory: transfer into the same container")
	}
	if dst.catalog != c.catalog {
		return 0, ErrCatalogMismatch
	}
	src := &c.slots[from]
	if src.Empty() {
		return 0, fmt.Errorf("%w: slot %d", ErrEmptySlot, from)
	}
	remaining, err := dst.AddWithData(src.Item, src.Count, src.Data)
	if err != nil {
		return 0, err
	}
	moved = src.Count - remaining
	src.Count = remaining
	if src.Count == 0 {
		*src = Stack{}
	}
	return moved, nil
}

func (c *Container) lookup(item string, count int) (*ItemDef, error) {
	def, ok := c.catalog.def(item)
	if !ok {
		return nil, fmt.Errorf("%w: %q", ErrUnknownItem, item)
	}
	if count < 1 {
		return nil, fmt.Errorf("%w: %d", ErrInvalidCount, count)
	}
	return def, nil
}

func (c *Container) checkSlot(i int) error {
	if i < 0 || i >= len(c.slots) {
		return fmt.Errorf("%w: %d not in [0, %d)", ErrSlotOutOfRange, i, len(c.slots))
	}
	return nil
}

func (c *Container) checkPair(from int, dst *Container, to int) error {
	if dst == nil {
		return errors.New("inventory: nil destination container")
	}
	if dst.catalog != c.catalog {
		return ErrCatalogMismatch
	}
	if err := c.checkSlot(from); err != nil {
		return err
	}
	return dst.checkSlot(to)
}

// ContainerState is a container's contents in a form encoding/json writes deterministically, for storing in a save slot.
type ContainerState struct {
	// Slots lists the non-empty slots in ascending slot order.
	Slots []SlotState `json:"slots"`
}

// SlotState is one non-empty slot in a ContainerState.
type SlotState struct {
	// Slot is the slot index.
	Slot int `json:"slot"`
	// Item is the item's ID.
	Item string `json:"item"`
	// Count is how many of the item the slot holds.
	Count int `json:"count"`
	// Data holds optional per-stack instance fields declared on the item's ItemDef.
	Data StackData `json:"data,omitempty"`
}

// Snapshot returns the container's non-empty slots in ascending order.
func (c *Container) Snapshot() ContainerState {
	st := ContainerState{Slots: []SlotState{}}
	for i, s := range c.slots {
		if !s.Empty() {
			st.Slots = append(st.Slots, SlotState{Slot: i, Item: s.Item, Count: s.Count, Data: s.Data.Clone()})
		}
	}
	return st
}

// Restore replaces the container's contents with st after checking every entry: the slot must be in range and listed once, the item defined by the catalog, the count in [1, the item's maximum stack], and any per-stack data valid for the item's declared fields. On error the container is left unchanged. Use RestoreContent to apply the catalog's declared renames and retirements instead.
func (c *Container) Restore(st ContainerState) error {
	slots, err := c.prepareRestore(st)
	if err != nil {
		return err
	}
	c.slots = slots
	return nil
}

func (c *Container) prepareRestore(st ContainerState) ([]Stack, error) {
	slots := make([]Stack, len(c.slots))
	seen := make(map[int]struct{}, len(st.Slots))
	for _, e := range st.Slots {
		if err := c.checkSlot(e.Slot); err != nil {
			return nil, err
		}
		if _, dup := seen[e.Slot]; dup {
			return nil, fmt.Errorf("inventory: restore lists slot %d twice", e.Slot)
		}
		seen[e.Slot] = struct{}{}
		def, ok := c.catalog.def(e.Item)
		if !ok {
			return nil, fmt.Errorf("%w: %q in slot %d", ErrUnknownItem, e.Item, e.Slot)
		}
		if e.Count < 1 || e.Count > def.EffectiveMaxStack() {
			return nil, fmt.Errorf("%w: %d %q in slot %d (max stack %d)", ErrInvalidCount, e.Count, e.Item, e.Slot, def.EffectiveMaxStack())
		}
		resolved, err := def.resolveData(e.Data)
		if err != nil {
			return nil, fmt.Errorf("%w in slot %d", err, e.Slot)
		}
		slots[e.Slot] = Stack{Item: e.Item, Count: e.Count, Data: resolved}
	}
	return slots, nil
}

// RestoreChange describes one content migration applied while restoring a save.
type RestoreChange struct {
	// Slot is the slot index the saved stack was in for a container, written in decimal, or the slot name for equipment.
	Slot string
	// From is the item ID the save held.
	From string
	// To is the item ID it was renamed to, or empty when the item was retired and dropped.
	To string
	// Count is how many of the item the saved stack held.
	Count int
}

// RestoreReport records item renames and retirements applied during restore.
type RestoreReport struct {
	Changes []RestoreChange
}

// RestoreMigrated restores a snapshot while applying declared ID changes. A rename maps an old ID to a current ID. A retired ID is dropped. Counts are split into slots the snapshot leaves empty when the replacement's max stack is lower; the slots of the snapshot's other stacks are never used for a split.
func (c *Container) RestoreMigrated(st ContainerState, renamed map[string]string, retired map[string]struct{}) (RestoreReport, error) {
	slots, report, err := c.prepareMigrated(st, renamed, retired)
	if err != nil {
		return RestoreReport{}, err
	}
	c.slots = slots
	return report, nil
}

// RestoreContent restores a snapshot through the content updates its catalog declares: old item IDs are renamed or replaced and retired items without a replacement are dropped, as RestoreMigrated does with the maps passed in. It returns the changes it applied so the game can grant the declared refunds or show a notice. Restore stays strict for games without a migration policy.
func (c *Container) RestoreContent(st ContainerState) (RestoreReport, error) {
	return c.RestoreMigrated(st, c.catalog.rename, c.catalog.drops)
}

func (c *Container) prepareMigrated(st ContainerState, renamed map[string]string, retired map[string]struct{}) ([]Stack, RestoreReport, error) {
	var report RestoreReport
	migrated := ContainerState{Slots: make([]SlotState, 0, len(st.Slots))}
	targets := make([]string, len(st.Slots))
	// Every slot the save keeps is reserved before any stack is split, so a split never takes a slot a later entry still occupies.
	used := make(map[int]struct{}, len(st.Slots))
	for i, slot := range st.Slots {
		item := slot.Item
		seen := map[string]struct{}{}
		for renamed[item] != "" {
			if _, cycle := seen[item]; cycle {
				return nil, RestoreReport{}, fmt.Errorf("inventory: rename cycle at %q", item)
			}
			seen[item] = struct{}{}
			item = renamed[item]
		}
		targets[i] = item
		if _, drop := retired[item]; !drop {
			used[slot.Slot] = struct{}{}
		}
	}
	for i, slot := range st.Slots {
		item := targets[i]
		if _, drop := retired[item]; drop {
			report.Changes = append(report.Changes, RestoreChange{Slot: fmt.Sprint(slot.Slot), From: slot.Item, Count: slot.Count})
			continue
		}
		if item != slot.Item {
			report.Changes = append(report.Changes, RestoreChange{Slot: fmt.Sprint(slot.Slot), From: slot.Item, To: item, Count: slot.Count})
		}
		def, ok := c.catalog.def(item)
		if !ok {
			migrated.Slots = append(migrated.Slots, SlotState{Slot: slot.Slot, Item: item, Count: slot.Count, Data: slot.Data.Clone()})
			continue
		}
		if slot.Count < 1 {
			return nil, RestoreReport{}, fmt.Errorf("%w: %d %q in slot %d (max stack %d)", ErrInvalidCount, slot.Count, item, slot.Slot, def.EffectiveMaxStack())
		}
		slotData := slot.Data.Clone()
		if item != slot.Item {
			slotData = filterMigratedData(item, def.Data, slotData)
		}
		remaining, target := slot.Count, slot.Slot
		for remaining > 0 {
			count := min(remaining, def.EffectiveMaxStack())
			migrated.Slots = append(migrated.Slots, SlotState{Slot: target, Item: item, Count: count, Data: slotData.Clone()})
			used[target] = struct{}{}
			remaining -= count
			if remaining == 0 {
				break
			}
			for target = 0; target < c.Len(); target++ {
				if _, occupied := used[target]; !occupied {
					break
				}
			}
			if target >= c.Len() {
				return nil, RestoreReport{}, fmt.Errorf("inventory: migration needs more slots for %q", item)
			}
		}
	}
	slots, err := c.prepareRestore(migrated)
	if err != nil {
		return nil, RestoreReport{}, err
	}
	return slots, report, nil
}
