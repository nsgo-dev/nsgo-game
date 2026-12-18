package stats

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo-game/pkg/save/savepart"
)

// ErrInvalidSnapshot reports a Snapshot that Sheet.Restore refuses because a stat is unknown,
// a value is non-finite, an op is invalid, or modifier/effect IDs or remaining steps are invalid.
var ErrInvalidSnapshot = errors.New("stats: invalid snapshot")

// BaseState is one stat's base value in a Snapshot.
type BaseState struct {
	// Stat is the stat's name.
	Stat string `json:"stat" yaml:"stat"`
	// Base is the stat's base value before modifiers.
	Base float64 `json:"base" yaml:"base"`
}

// ModifierState is one active standalone modifier in a Snapshot.
type ModifierState struct {
	// ID is the modifier's handle.
	ID ID `json:"id" yaml:"id"`
	// Source is the modifier's source tag.
	Source string `json:"source,omitempty" yaml:"source,omitempty"`
	// Stat is the target stat name.
	Stat string `json:"stat" yaml:"stat"`
	// Op is OpAdd, OpMul or OpOverride.
	Op Op `json:"op" yaml:"op"`
	// Value is the modifier's numeric operand.
	Value float64 `json:"value" yaml:"value"`
	// Priority orders override modifiers.
	Priority int `json:"priority,omitempty" yaml:"priority,omitempty"`
	// Remaining is how many Step calls the modifier lasts (0 for permanent).
	Remaining int `json:"remaining,omitempty" yaml:"remaining,omitempty"`
}

// EffectState is one active gameplay effect in a Snapshot.
type EffectState struct {
	// Handle is the effect's unique handle on the sheet.
	Handle EffectHandle `json:"handle" yaml:"handle"`
	// Source is the source tag the effect was applied with.
	Source string `json:"source,omitempty" yaml:"source,omitempty"`
	// Effect is the full effect definition.
	Effect Effect `json:"effect" yaml:"effect"`
	// Stacks is the current stack count (>= 1).
	Stacks int `json:"stacks" yaml:"stacks"`
	// Remaining is how many Step calls the effect lasts (0 for infinite).
	Remaining int `json:"remaining,omitempty" yaml:"remaining,omitempty"`
	// PeriodLeft is how many Step calls remain until the next periodic tick.
	PeriodLeft int `json:"periodLeft,omitempty" yaml:"periodLeft,omitempty"`
	// Ticks is how many periodic ticks the effect has already fired.
	Ticks int `json:"ticks,omitempty" yaml:"ticks,omitempty"`
	// Suppressed reports whether the effect's Ongoing query is currently false.
	Suppressed bool `json:"suppressed,omitempty" yaml:"suppressed,omitempty"`
	// ModIDs preserves the modifier IDs of attached non-periodic modifiers so override tie-breaking and Sheet.Modifiers remain identical across Restore.
	ModIDs []ID `json:"modIds,omitempty" yaml:"modIds,omitempty"`
}

// TagState is one explicit sheet tag and its reference count in a Snapshot.
type TagState struct {
	// Tag is the tag name.
	Tag string `json:"tag" yaml:"tag"`
	// Count is the tag's reference count (>= 1).
	Count int `json:"count" yaml:"count"`
}

// Snapshot is a deterministic, JSON- and YAML-serializable snapshot of a Sheet's base values,
// active modifiers, active gameplay effects, explicit tags, counters and optional random stream state.
type Snapshot struct {
	// Bases lists each defined stat's base value in definition order.
	Bases []BaseState `json:"bases,omitempty" yaml:"bases,omitempty"`
	// Modifiers lists every standalone active modifier in the order it was added.
	Modifiers []ModifierState `json:"modifiers,omitempty" yaml:"modifiers,omitempty"`
	// Effects lists every active gameplay effect in the order it was applied.
	Effects []EffectState `json:"effects,omitempty" yaml:"effects,omitempty"`
	// Tags lists explicit sheet tags (added via Sheet.AddTag) in sorted order.
	Tags []TagState `json:"tags,omitempty" yaml:"tags,omitempty"`
	// NextID is the last issued modifier ID so newly added modifiers never reuse an ID.
	NextID ID `json:"nextId,omitempty" yaml:"nextId,omitempty"`
	// NextEffectHandle is the last issued effect handle so newly applied effects never reuse a handle.
	NextEffectHandle EffectHandle `json:"nextEffectHandle,omitempty" yaml:"nextEffectHandle,omitempty"`
	// Steps is the number of Step calls completed.
	Steps uint64 `json:"steps,omitempty" yaml:"steps,omitempty"`
	// Random captures Sheet.Random's generator state when Sheet.Random is non-nil.
	Random *random.State `json:"random,omitempty" yaml:"random,omitempty"`
}

// Snapshot returns s's runtime state as plain data. It shares no memory with s.
func (s *Sheet) Snapshot() Snapshot {
	if s == nil {
		return Snapshot{}
	}
	bases := make([]BaseState, len(s.stats))
	for i, st := range s.stats {
		bases[i] = BaseState{Stat: st.def.Name, Base: st.def.Base}
	}
	var mods []ModifierState
	for _, e := range s.mods {
		if e.effectHandle != 0 {
			continue
		}
		mods = append(mods, ModifierState{
			ID:        e.id,
			Source:    e.source,
			Stat:      e.mod.Stat,
			Op:        e.mod.Op,
			Value:     e.mod.Value,
			Priority:  e.mod.Priority,
			Remaining: e.remaining,
		})
	}
	var effects []EffectState
	if len(s.effects) > 0 {
		effects = make([]EffectState, len(s.effects))
		for i, inst := range s.effects {
			var modIDs []ID
			if len(inst.entries) > 0 {
				modIDs = make([]ID, len(inst.entries))
				for j, e := range inst.entries {
					modIDs[j] = e.id
				}
			}
			effects[i] = EffectState{
				Handle:     inst.handle,
				Source:     inst.source,
				Effect:     inst.effect.Clone(),
				Stacks:     inst.stacks,
				Remaining:  inst.remaining,
				PeriodLeft: inst.periodLeft,
				Ticks:      inst.ticks,
				Suppressed: inst.suppressed,
				ModIDs:     modIDs,
			}
		}
	}
	var explicitTags []TagState
	if len(s.explicitTags) > 0 {
		explicitTags = make([]TagState, len(s.explicitTags))
		for i, tc := range s.explicitTags {
			explicitTags[i] = TagState{Tag: tc.name, Count: tc.count}
		}
	}
	var rngState *random.State
	if s.Random != nil {
		st := s.Random.State()
		rngState = &st
	}
	return Snapshot{
		Bases:            bases,
		Modifiers:        mods,
		Effects:          effects,
		Tags:             explicitTags,
		NextID:           s.nextID,
		NextEffectHandle: s.nextHandle,
		Steps:            s.steps,
		Random:           rngState,
	}
}

type preparedSheet struct {
	bases        []float64
	mods         []*entry
	byStat       [][]*entry
	effects      []*effectInstance
	explicitTags []tagCount
	grantedTags  []tagCount
	nextID       ID
	nextHandle   EffectHandle
	steps        uint64
	random       *random.State
}

// Restore validates snap against s's defined stats and replaces s's base values, active modifiers,
// active gameplay effects, tags, random stream state and counters without firing OnChange or OnEffect.
// On error s is left unchanged.
func (s *Sheet) Restore(snap Snapshot) error {
	if s == nil {
		return fmt.Errorf("%w: nil sheet", ErrInvalidSnapshot)
	}
	p, err := s.prepareRestore(snap)
	if err != nil {
		return err
	}
	s.commitRestore(p)
	return nil
}

func (s *Sheet) prepareRestore(snap Snapshot) (*preparedSheet, error) {
	bases := make([]float64, len(s.stats))
	indexOf := make(map[string]int, len(s.stats))
	for i, st := range s.stats {
		bases[i] = st.initBase
		indexOf[st.def.Name] = i
	}
	seenBase := make(map[string]struct{}, len(snap.Bases))
	for _, b := range snap.Bases {
		idx, ok := indexOf[b.Stat]
		if !ok {
			return nil, fmt.Errorf("%w: %w %q", ErrInvalidSnapshot, ErrUnknownStat, b.Stat)
		}
		if _, dup := seenBase[b.Stat]; dup {
			return nil, fmt.Errorf("%w: duplicate base for stat %q", ErrInvalidSnapshot, b.Stat)
		}
		seenBase[b.Stat] = struct{}{}
		if !finite(b.Base) {
			return nil, fmt.Errorf("%w: stat %q base %w: %v", ErrInvalidSnapshot, b.Stat, ErrInvalidValue, b.Base)
		}
		bases[idx] = b.Base
	}
	byStat := make([][]*entry, len(s.stats))
	mods := make([]*entry, 0, len(snap.Modifiers))
	seenID := make(map[ID]struct{}, len(snap.Modifiers))
	var maxID ID
	for _, ms := range snap.Modifiers {
		if ms.ID == 0 {
			return nil, fmt.Errorf("%w: modifier on %q has zero ID", ErrInvalidSnapshot, ms.Stat)
		}
		if _, dup := seenID[ms.ID]; dup {
			return nil, fmt.Errorf("%w: duplicate modifier ID %d", ErrInvalidSnapshot, ms.ID)
		}
		seenID[ms.ID] = struct{}{}
		if ms.ID > maxID {
			maxID = ms.ID
		}
		m := Modifier{Stat: ms.Stat, Op: ms.Op, Value: ms.Value, Priority: ms.Priority}
		st, err := s.check(m, ms.Remaining)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
		}
		idx := indexOf[ms.Stat]
		e := &entry{
			id:        ms.ID,
			source:    ms.Source,
			mod:       m,
			remaining: ms.Remaining,
			stat:      st,
		}
		mods = append(mods, e)
		byStat[idx] = append(byStat[idx], e)
	}

	if snap.NextID < maxID {
		return nil, fmt.Errorf("%w: nextId %d is below highest modifier ID %d", ErrInvalidSnapshot, snap.NextID, maxID)
	}
	explicitMaxID := maxID
	effects := make([]*effectInstance, 0, len(snap.Effects))
	seenHandle := make(map[EffectHandle]struct{}, len(snap.Effects))
	var maxHandle EffectHandle
	var grantedTags []tagCount
	nextID := snap.NextID
	for _, es := range snap.Effects {
		if es.Handle == 0 {
			return nil, fmt.Errorf("%w: effect %q has zero handle", ErrInvalidSnapshot, es.Effect.Name)
		}
		if _, dup := seenHandle[es.Handle]; dup {
			return nil, fmt.Errorf("%w: duplicate effect handle %d", ErrInvalidSnapshot, es.Handle)
		}
		seenHandle[es.Handle] = struct{}{}
		if es.Handle > maxHandle {
			maxHandle = es.Handle
		}
		targets, err := s.checkRuntimeEffect(es.Effect)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrInvalidSnapshot, err)
		}
		kind := es.Effect.EffectiveKind()
		if kind == EffectInstant {
			return nil, fmt.Errorf("%w: instant effect %q cannot be active", ErrInvalidSnapshot, es.Effect.Name)
		}
		if es.Stacks < 1 {
			return nil, fmt.Errorf("%w: effect %q stacks %d must be >= 1", ErrInvalidSnapshot, es.Effect.Name, es.Stacks)
		}
		if es.Effect.Stacking == nil || es.Effect.Stacking.EffectiveOnReapply() == ReapplySeparate {
			if es.Stacks > 1 {
				return nil, fmt.Errorf("%w: non-merging effect %q stacks %d must be 1", ErrInvalidSnapshot, es.Effect.Name, es.Stacks)
			}
		} else if es.Stacks > es.Effect.Stacking.Limit {
			return nil, fmt.Errorf("%w: effect %q stacks %d exceeds limit %d", ErrInvalidSnapshot, es.Effect.Name, es.Stacks, es.Effect.Stacking.Limit)
		}
		if es.Remaining < 0 {
			return nil, fmt.Errorf("%w: effect %q negative remaining %d", ErrInvalidSnapshot, es.Effect.Name, es.Remaining)
		}
		if kind == EffectTimed && es.Remaining == 0 {
			return nil, fmt.Errorf("%w: timed effect %q has zero remaining steps", ErrInvalidSnapshot, es.Effect.Name)
		}
		if kind == EffectInfinite && es.Remaining != 0 {
			return nil, fmt.Errorf("%w: infinite effect %q has remaining %d", ErrInvalidSnapshot, es.Effect.Name, es.Remaining)
		}
		if es.PeriodLeft < 0 {
			return nil, fmt.Errorf("%w: effect %q negative periodLeft %d", ErrInvalidSnapshot, es.Effect.Name, es.PeriodLeft)
		}
		if es.Effect.Period == 0 && es.PeriodLeft != 0 {
			return nil, fmt.Errorf("%w: non-periodic effect %q has periodLeft %d", ErrInvalidSnapshot, es.Effect.Name, es.PeriodLeft)
		}
		if es.Effect.Period > 0 && es.PeriodLeft > es.Effect.Period {
			return nil, fmt.Errorf("%w: effect %q periodLeft %d exceeds period %d", ErrInvalidSnapshot, es.Effect.Name, es.PeriodLeft, es.Effect.Period)
		}
		if es.Ticks < 0 {
			return nil, fmt.Errorf("%w: effect %q negative ticks %d", ErrInvalidSnapshot, es.Effect.Name, es.Ticks)
		}

		eff := es.Effect.Clone()
		inst := &effectInstance{
			handle:     es.Handle,
			source:     es.Source,
			effect:     eff,
			tags:       combinedEffectTags(eff),
			stacks:     es.Stacks,
			remaining:  es.Remaining,
			periodLeft: es.PeriodLeft,
			ticks:      es.Ticks,
			suppressed: es.Suppressed,
		}
		if !es.Suppressed {
			for _, t := range eff.GrantTags {
				if t != "" {
					grantedTags = addTagCount(grantedTags, t, 1)
				}
			}
			if eff.Period == 0 && len(eff.Modifiers) > 0 {
				if len(es.ModIDs) != 0 && len(es.ModIDs) != len(eff.Modifiers) {
					return nil, fmt.Errorf("%w: effect %q has %d modIds, want %d", ErrInvalidSnapshot, eff.Name, len(es.ModIDs), len(eff.Modifiers))
				}
				inst.entries = make([]*entry, len(eff.Modifiers))
				for i, m := range eff.Modifiers {
					var id ID
					if len(es.ModIDs) > 0 {
						id = es.ModIDs[i]
						if id == 0 {
							return nil, fmt.Errorf("%w: effect %q has zero modId", ErrInvalidSnapshot, eff.Name)
						}
						if _, dup := seenID[id]; dup {
							return nil, fmt.Errorf("%w: duplicate modifier ID %d", ErrInvalidSnapshot, id)
						}
						seenID[id] = struct{}{}
						if id > maxID {
							maxID = id
						}
						if id > explicitMaxID {
							explicitMaxID = id
						}
					} else {
						if nextID < maxID {
							nextID = maxID
						}
						nextID++
						id = nextID
						seenID[id] = struct{}{}
						if id > maxID {
							maxID = id
						}
					}
					e := &entry{
						id:           id,
						source:       es.Source,
						mod:          scaleModifier(m, es.Stacks),
						remaining:    es.Remaining,
						stat:         targets[i],
						effectHandle: es.Handle,
					}
					inst.entries[i] = e
					mods = append(mods, e)
					byStat[indexOf[m.Stat]] = append(byStat[indexOf[m.Stat]], e)
				}
			} else if len(es.ModIDs) > 0 {
				return nil, fmt.Errorf("%w: effect %q should not have modIds", ErrInvalidSnapshot, eff.Name)
			}
		} else if len(es.ModIDs) > 0 {
			return nil, fmt.Errorf("%w: suppressed effect %q should not have modIds", ErrInvalidSnapshot, eff.Name)
		}
		effects = append(effects, inst)
	}

	if snap.NextID < explicitMaxID {
		return nil, fmt.Errorf("%w: nextId %d is below highest modifier ID %d", ErrInvalidSnapshot, snap.NextID, explicitMaxID)
	}
	if nextID < maxID {
		return nil, fmt.Errorf("%w: nextId %d is below highest modifier ID %d", ErrInvalidSnapshot, nextID, maxID)
	}
	nextHandle := snap.NextEffectHandle
	if nextHandle < maxHandle {
		return nil, fmt.Errorf("%w: nextEffectHandle %d is below highest effect handle %d", ErrInvalidSnapshot, nextHandle, maxHandle)
	}

	var explicitTags []tagCount
	seenTag := make(map[string]struct{}, len(snap.Tags))
	for _, ts := range snap.Tags {
		if ts.Tag == "" {
			return nil, fmt.Errorf("%w: empty tag name", ErrInvalidSnapshot)
		}
		if ts.Count < 1 {
			return nil, fmt.Errorf("%w: tag %q count %d must be >= 1", ErrInvalidSnapshot, ts.Tag, ts.Count)
		}
		if _, dup := seenTag[ts.Tag]; dup {
			return nil, fmt.Errorf("%w: duplicate tag %q", ErrInvalidSnapshot, ts.Tag)
		}
		seenTag[ts.Tag] = struct{}{}
		explicitTags = addTagCount(explicitTags, ts.Tag, ts.Count)
	}

	// Keep modifiers in deterministic ID order so override tie-breaking and Sheet.Modifiers match pre-snapshot state.
	cmpEntry := func(a, b *entry) int { return cmp.Compare(a.id, b.id) }
	slices.SortFunc(mods, cmpEntry)
	for i := range byStat {
		slices.SortFunc(byStat[i], cmpEntry)
	}

	var rngState *random.State
	if snap.Random != nil {
		st := *snap.Random
		rngState = &st
	}

	return &preparedSheet{
		bases:        bases,
		mods:         mods,
		byStat:       byStat,
		effects:      effects,
		explicitTags: explicitTags,
		grantedTags:  grantedTags,
		nextID:       nextID,
		nextHandle:   nextHandle,
		steps:        snap.Steps,
		random:       rngState,
	}, nil
}

func (s *Sheet) commitRestore(p *preparedSheet) {
	s.unmirrorOwnedTags()
	s.mods = p.mods
	s.effects = p.effects
	s.explicitTags = p.explicitTags
	s.grantedTags = p.grantedTags
	s.nextID = p.nextID
	s.nextHandle = p.nextHandle
	s.steps = p.steps
	s.dirty = false
	for i, st := range s.stats {
		st.def.Base = p.bases[i]
		st.mods = p.byStat[i]
		st.dirty = false
		st.value = st.compute()
	}
	s.mirrorOwnedTags()
	if p.random != nil {
		if s.Random == nil {
			s.Random = &random.Stream{}
		}
		s.Random.SetState(*p.random)
	}
}

func (s *Sheet) resetState() {
	s.unmirrorOwnedTags()
	s.mods = nil
	s.effects = nil
	s.explicitTags = nil
	s.grantedTags = nil
	s.nextID = 0
	s.nextHandle = 0
	s.steps = 0
	s.dirty = false
	for _, st := range s.stats {
		st.def.Base = st.initBase
		st.mods = nil
		st.dirty = false
		st.value = st.compute()
	}
}

// SavePart returns a savepart.Part (structurally implementing save.Part, save.StagedPart and
// save.Resetter) that saves and restores s through save.Game. Loading validates every stat, modifier
// and effect before mutating s, and resets s to its initial base values with no modifiers or effects
// when loading an older slot that omits it.
func (s *Sheet) SavePart() savepart.Part {
	return savepart.StagedFuncPart(
		func() (Snapshot, error) {
			if s == nil {
				return Snapshot{}, errors.New("stats: nil sheet")
			}
			return s.Snapshot(), nil
		},
		func(snap Snapshot) (func(), error) {
			if s == nil {
				return nil, errors.New("stats: nil sheet")
			}
			p, err := s.prepareRestore(snap)
			if err != nil {
				return nil, err
			}
			return func() { s.commitRestore(p) }, nil
		},
		func() {
			if s != nil {
				s.resetState()
			}
		},
	)
}
