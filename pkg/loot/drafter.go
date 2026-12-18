package loot

import (
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
)

// Sentinel errors returned by Drafter methods.
var (
	// ErrUnknownOption is returned when an option ID is not declared in the pool.
	ErrUnknownOption = errors.New("loot: unknown option")
	// ErrMaxRank is returned when an option has already reached its MaxRank.
	ErrMaxRank = errors.New("loot: option at max rank")
	// ErrOutOfStock is returned when a finite-copies option has no remaining stock.
	ErrOutOfStock = errors.New("loot: option out of stock")
	// ErrBanished is returned when an option has been banished from the pool.
	ErrBanished = errors.New("loot: option banished")
	// ErrUnmetRequirement is returned when an option's Requires prerequisites are not satisfied.
	ErrUnmetRequirement = errors.New("loot: option requirement not met")
	// ErrExcluded is returned when an option is excluded by an already-held option.
	ErrExcluded = errors.New("loot: option excluded")
	// ErrStockFull is returned by Return when an option's stock is already at its pool Copies limit or no rank is held for an unlimited option.
	ErrStockFull = errors.New("loot: option stock is already full")
)

// Choice is one option presented in an Offer.
type Choice struct {
	// ID is the option's identifier.
	ID string
	// Rarity is the option's rarity label, if any.
	Rarity string
	// Rank is the option's current held rank before being taken.
	Rank int
	// NextRank is Rank + 1, the rank the option will reach if taken.
	NextRank int
	// MaxRank is the option's maximum rank, or 0 if unlimited.
	MaxRank int
	// Copies is the option's total pool stock, or 0 if unlimited.
	Copies int
	// Stock is the remaining copies in the pool (0 if depleted or if Copies is 0).
	Stock int
	// Locked reports whether this choice is pinned by Lock across Reroll and subsequent Offer calls.
	Locked bool
}

// Offer is the result of Drafter.Offer, Drafter.Reroll or Drafter.CurrentOffer.
type Offer struct {
	// Choices are the distinct offered options in presentation order (kept locked choices first, then newly drawn choices in draw order).
	Choices []Choice
	// Requested is the number of choices requested (k).
	Requested int
	// Short is true when fewer than Requested eligible options were available.
	Short bool
}

// DrafterState is a JSON- and YAML-marshalable snapshot of a Drafter, including its random.Stream state, progression level, taken ranks, remaining stock, banished and locked options, and active offer, for saves and replays.
type DrafterState struct {
	// Stream is the snapshot of the Drafter's random.Stream.
	Stream random.State `json:"stream" yaml:"stream"`
	// Level is the current progression level used to select the active step of Pool.RarityCurve.
	Level int `json:"level,omitempty" yaml:"level,omitempty"`
	// Ranks maps each option ID with rank > 0 to its current rank.
	Ranks map[string]int `json:"ranks,omitempty" yaml:"ranks,omitempty"`
	// Stock maps each finite-copies option ID to its remaining stock in the pool.
	Stock map[string]int `json:"stock,omitempty" yaml:"stock,omitempty"`
	// Banished lists banished option IDs in pool order.
	Banished []string `json:"banished,omitempty" yaml:"banished,omitempty"`
	// Locked lists locked option IDs in pool order.
	Locked []string `json:"locked,omitempty" yaml:"locked,omitempty"`
	// Offer lists the option IDs currently in the active offer, in order.
	Offer []string `json:"offer,omitempty" yaml:"offer,omitempty"`
	// OfferSize is the requested size (k) of the active offer, used by Reroll.
	OfferSize int `json:"offerSize,omitempty" yaml:"offerSize,omitempty"`
}

// Drafter draws distinct weighted offers from a compiled Pool on one random.Stream, tracking ranks, finite stock, prerequisites, exclusions, banish, lock and progression level. A Drafter is not safe for concurrent use; give each run or goroutine its own Drafter and stream.
type Drafter struct {
	pool        *compiledPool
	stream      *random.Stream
	level       int
	ranks       []int
	stock       []int
	banished    []bool
	locked      []bool
	offer       []int
	offerSize   int
	weights     []float64
	rawWeights  []float64
	raritySums  []float64
	inOfferMark []bool
}

// NewDrafter validates and compiles pool and returns a Drafter drawing from stream. Later edits to pool do not affect the Drafter.
func NewDrafter(pool *Pool, stream *random.Stream) (*Drafter, error) {
	if stream == nil {
		return nil, errors.New("loot: NewDrafter needs a non-nil random.Stream")
	}
	cp, err := compilePool(pool)
	if err != nil {
		return nil, err
	}
	n := len(cp.options)
	stock := make([]int, n)
	for i := range cp.options {
		stock[i] = cp.options[i].copies
	}
	initialLevel := 0
	if len(cp.rarityCurve) > 0 {
		initialLevel = cp.rarityCurve[0].at
	}
	return &Drafter{
		pool:        cp,
		stream:      stream,
		level:       initialLevel,
		ranks:       make([]int, n),
		stock:       stock,
		banished:    make([]bool, n),
		locked:      make([]bool, n),
		weights:     make([]float64, n),
		rawWeights:  make([]float64, n),
		raritySums:  make([]float64, len(cp.rarities)),
		inOfferMark: make([]bool, n),
	}, nil
}

// Stream returns the random.Stream d draws from.
func (d *Drafter) Stream() *random.Stream { return d.stream }

// LevelName returns the name of the progression axis configured on the pool (defaulting to "level").
func (d *Drafter) LevelName() string { return d.pool.levelName }

// Level returns the current progression level used for Pool.RarityCurve lookup.
func (d *Drafter) Level() int { return d.level }

// SetLevel updates the progression level used for Pool.RarityCurve lookup.
func (d *Drafter) SetLevel(level int) { d.level = level }

// Rank returns the current rank held for id, or 0 if id is unknown or has not been taken.
func (d *Drafter) Rank(id string) int {
	idx, ok := d.pool.byID[id]
	if !ok {
		return 0
	}
	return d.ranks[idx]
}

// Stock returns the remaining stock for id and whether id has finite copies in the pool. For an unknown option or an option with unlimited copies (Copies == 0), it returns (0, false).
func (d *Drafter) Stock(id string) (remaining int, finite bool) {
	idx, ok := d.pool.byID[id]
	if !ok || d.pool.options[idx].copies == 0 {
		return 0, false
	}
	return d.stock[idx], true
}

// IsBanished reports whether id has been banished from the pool.
func (d *Drafter) IsBanished(id string) bool {
	idx, ok := d.pool.byID[id]
	if !ok {
		return false
	}
	return d.banished[idx]
}

// IsLocked reports whether id is currently locked.
func (d *Drafter) IsLocked(id string) bool {
	idx, ok := d.pool.byID[id]
	if !ok {
		return false
	}
	return d.locked[idx]
}

// Eligible reports whether id can currently be offered at the current level and state.
func (d *Drafter) Eligible(id string) bool {
	idx, ok := d.pool.byID[id]
	if !ok {
		return false
	}
	return d.eligibleAtCurrentLevel(idx)
}

func (d *Drafter) eligibilityError(idx int) error {
	o := &d.pool.options[idx]
	if d.banished[idx] {
		return fmt.Errorf("%w %q", ErrBanished, o.id)
	}
	if o.maxRank > 0 && d.ranks[idx] >= o.maxRank {
		return fmt.Errorf("%w %q", ErrMaxRank, o.id)
	}
	if o.copies > 0 && d.stock[idx] <= 0 {
		return fmt.Errorf("%w %q", ErrOutOfStock, o.id)
	}
	for _, ex := range o.excludes {
		if d.ranks[ex] > 0 {
			return fmt.Errorf("%w %q (excluded by %q)", ErrExcluded, o.id, d.pool.options[ex].id)
		}
	}
	for _, req := range o.requires {
		if d.ranks[req.target] < req.rank {
			return fmt.Errorf("%w %q (requires %q rank %d)", ErrUnmetRequirement, o.id, d.pool.options[req.target].id, req.rank)
		}
	}
	return nil
}

func (d *Drafter) eligibleAtCurrentLevel(idx int) bool {
	if d.eligibilityError(idx) != nil {
		return false
	}
	if rw := d.pool.rarityWeightsAt(d.level); rw != nil {
		return rw[d.pool.options[idx].rarityID] > 0
	}
	return true
}

// Offer draws up to k distinct weighted choices from eligible options in the pool and replaces the active offer. Currently locked choices that remain eligible are kept first (up to k), and the remaining slots are sampled without replacement from the remaining eligible options. When fewer than k eligible options exist, Offer returns all available choices with Offer.Short set to true.
func (d *Drafter) Offer(k int) Offer {
	if k <= 0 {
		d.offer = d.offer[:0]
		d.offerSize = 0
		return Offer{}
	}
	d.offerSize = k

	// Clear inOfferMark scratch buffer.
	clear(d.inOfferMark)

	// Collect kept locked choices deterministically: first those already in the previous offer (in offer order), then any other locked options (in pool order). Ineligible locked options are automatically unlocked.
	kept := make([]int, 0, min(k, len(d.pool.options)))
	for _, idx := range d.offer {
		if !d.locked[idx] {
			continue
		}
		if !d.eligibleAtCurrentLevel(idx) {
			d.locked[idx] = false
			continue
		}
		if !d.inOfferMark[idx] && len(kept) < k {
			kept = append(kept, idx)
			d.inOfferMark[idx] = true
		}
	}
	for idx := range d.pool.options {
		if !d.locked[idx] || d.inOfferMark[idx] {
			continue
		}
		if !d.eligibleAtCurrentLevel(idx) {
			d.locked[idx] = false
			continue
		}
		if len(kept) < k {
			kept = append(kept, idx)
			d.inOfferMark[idx] = true
		}
	}

	need := k - len(kept)
	d.offer = append(d.offer[:0], kept...)
	if need > 0 {
		d.buildCandidateWeights()
		drawn := d.stream.SampleWeighted(d.weights, need)
		d.offer = append(d.offer, drawn...)
	}
	return d.buildOffer()
}

// buildCandidateWeights fills d.weights for all eligible options not already marked in d.inOfferMark.
func (d *Drafter) buildCandidateWeights() {
	rw := d.pool.rarityWeightsAt(d.level)
	if rw == nil {
		for i := range d.pool.options {
			if d.inOfferMark[i] || d.eligibilityError(i) != nil {
				d.weights[i] = 0
				continue
			}
			o := &d.pool.options[i]
			w := o.weight
			if o.copies > 0 {
				w = o.weight * float64(d.stock[i])
			}
			d.weights[i] = w
		}
		return
	}

	clear(d.raritySums)
	for i := range d.pool.options {
		if d.inOfferMark[i] || d.eligibilityError(i) != nil {
			d.rawWeights[i] = 0
			continue
		}
		o := &d.pool.options[i]
		if rw[o.rarityID] <= 0 {
			d.rawWeights[i] = 0
			continue
		}
		w := o.weight
		if o.copies > 0 {
			w = o.weight * float64(d.stock[i])
		}
		d.rawWeights[i] = w
		d.raritySums[o.rarityID] += w
	}
	for i := range d.pool.options {
		raw := d.rawWeights[i]
		if raw <= 0 {
			d.weights[i] = 0
			continue
		}
		rID := d.pool.options[i].rarityID
		d.weights[i] = rw[rID] * (raw / d.raritySums[rID])
	}
}

// CurrentOffer returns the currently active Offer without drawing from the stream.
func (d *Drafter) CurrentOffer() Offer {
	return d.buildOffer()
}

func (d *Drafter) buildOffer() Offer {
	var choices []Choice
	if len(d.offer) > 0 {
		choices = make([]Choice, len(d.offer))
		for i, idx := range d.offer {
			o := &d.pool.options[idx]
			stock := 0
			if o.copies > 0 {
				stock = d.stock[idx]
			}
			choices[i] = Choice{
				ID:       o.id,
				Rarity:   o.rarity,
				Rank:     d.ranks[idx],
				NextRank: d.ranks[idx] + 1,
				MaxRank:  o.maxRank,
				Copies:   o.copies,
				Stock:    stock,
				Locked:   d.locked[idx],
			}
		}
	}
	return Offer{
		Choices:   choices,
		Requested: d.offerSize,
		Short:     d.offerSize > 0 && len(choices) < d.offerSize,
	}
}

// Reroll redraws the current offer with the same requested size as the last Offer call, keeping any still-eligible locked choices and sampling replacements for all unlocked slots. When no offer is active (OfferSize == 0), Reroll returns an empty Offer without advancing the stream.
func (d *Drafter) Reroll() Offer {
	if d.offerSize <= 0 {
		return Offer{}
	}
	return d.Offer(d.offerSize)
}

// Take selects option id, incrementing its rank, decrementing its finite stock (if Copies > 0), clearing any lock on id, and removing id from the active offer if present. It refuses unknown, banished, maxed, out-of-stock, excluded or unmet-requirement options without modifying state.
func (d *Drafter) Take(id string) error {
	idx, ok := d.pool.byID[id]
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownOption, id)
	}
	if err := d.eligibilityError(idx); err != nil {
		return err
	}
	o := &d.pool.options[idx]
	d.ranks[idx]++
	if o.copies > 0 {
		d.stock[idx]--
	}
	d.locked[idx] = false
	d.removeFromOffer(idx)
	// Taking id may exclude other currently locked or offered options; prune them so active offer and locks stay consistent.
	d.pruneIneligibleActive()
	return nil
}

// Banish permanently removes option id from future offers, clears any lock on id, and removes it from the active offer if present. Banishing an already-banished option is a no-op.
func (d *Drafter) Banish(id string) error {
	idx, ok := d.pool.byID[id]
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownOption, id)
	}
	d.banished[idx] = true
	d.locked[idx] = false
	d.removeFromOffer(idx)
	return nil
}

// Lock pins option id so Reroll and subsequent Offer calls keep it in the offer until it is taken, unlocked, banished, or becomes ineligible. Lock refuses unknown or currently ineligible options.
func (d *Drafter) Lock(id string) error {
	idx, ok := d.pool.byID[id]
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownOption, id)
	}
	if err := d.eligibilityError(idx); err != nil {
		return err
	}
	if rw := d.pool.rarityWeightsAt(d.level); rw != nil && rw[d.pool.options[idx].rarityID] <= 0 {
		return fmt.Errorf("loot: option %q is not offered at %s %d", id, d.pool.levelName, d.level)
	}
	d.locked[idx] = true
	return nil
}

// Unlock releases a lock previously placed on option id. Unlocking an unlocked option is a no-op.
func (d *Drafter) Unlock(id string) error {
	idx, ok := d.pool.byID[id]
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownOption, id)
	}
	d.locked[idx] = false
	return nil
}

// Return returns one copy of option id back to the pool (such as selling a unit in an auto-battler). For finite-copies options, stock increases by 1 (refused with ErrStockFull if already at full Copies) and rank decreases by 1 if currently positive. For unlimited-copies options, rank decreases by 1 (refused with ErrStockFull if rank is already 0). Any active offer or locked option whose Requires prerequisites become unmet is pruned.
func (d *Drafter) Return(id string) error {
	idx, ok := d.pool.byID[id]
	if !ok {
		return fmt.Errorf("%w %q", ErrUnknownOption, id)
	}
	o := &d.pool.options[idx]
	if o.copies > 0 {
		if d.stock[idx] >= o.copies {
			return fmt.Errorf("%w %q", ErrStockFull, id)
		}
		d.stock[idx]++
		if d.ranks[idx] > 0 {
			d.ranks[idx]--
			d.pruneIneligibleActive()
		}
		return nil
	}
	if d.ranks[idx] <= 0 {
		return fmt.Errorf("%w %q", ErrStockFull, id)
	}
	d.ranks[idx]--
	d.pruneIneligibleActive()
	return nil
}

func (d *Drafter) removeFromOffer(idx int) {
	d.offer = slices.DeleteFunc(d.offer, func(x int) bool { return x == idx })
}

func (d *Drafter) pruneIneligibleActive() {
	for i := range d.locked {
		if d.locked[i] && d.eligibilityError(i) != nil {
			d.locked[i] = false
		}
	}
	d.offer = slices.DeleteFunc(d.offer, func(x int) bool {
		return d.eligibilityError(x) != nil
	})
}

// State returns a deterministic snapshot of d, including its random.Stream state, level, ranks, remaining stock, banished and locked options, and active offer.
func (d *Drafter) State() DrafterState {
	st := DrafterState{
		Stream:    d.stream.State(),
		Level:     d.level,
		OfferSize: d.offerSize,
	}
	for i := range d.pool.options {
		o := &d.pool.options[i]
		if d.ranks[i] > 0 {
			if st.Ranks == nil {
				st.Ranks = make(map[string]int)
			}
			st.Ranks[o.id] = d.ranks[i]
		}
		if o.copies > 0 {
			if st.Stock == nil {
				st.Stock = make(map[string]int)
			}
			st.Stock[o.id] = d.stock[i]
		}
		if d.banished[i] {
			st.Banished = append(st.Banished, o.id)
		}
		if d.locked[i] {
			st.Locked = append(st.Locked, o.id)
		}
	}
	if len(d.offer) > 0 {
		st.Offer = make([]string, len(d.offer))
		for i, idx := range d.offer {
			st.Offer[i] = d.pool.options[idx].id
		}
	}
	return st
}

// SetState restores d from a snapshot returned by State, including its random.Stream state. Unknown option IDs in st are ignored so saves outlive edits to the pool file; missing finite-copies options default to full stock. Invalid values (negative or out-of-range ranks, ranks above MaxRank, negative or out-of-range stock, stock above Copies, or negative/out-of-range OfferSize) are refused without modifying d.
func (d *Drafter) SetState(st DrafterState) error {
	if st.OfferSize < 0 || st.OfferSize > MaxCount {
		return fmt.Errorf("loot: offerSize %d must be in [0, %d]", st.OfferSize, MaxCount)
	}
	for id, r := range st.Ranks {
		if r < 0 || r > MaxCount {
			return fmt.Errorf("loot: rank %q = %d must be in [0, %d]", id, r, MaxCount)
		}
		if idx, ok := d.pool.byID[id]; ok {
			if maxR := d.pool.options[idx].maxRank; maxR > 0 && r > maxR {
				return fmt.Errorf("loot: rank %q = %d exceeds maxRank %d", id, r, maxR)
			}
		}
	}
	for id, s := range st.Stock {
		if s < 0 || s > MaxCount {
			return fmt.Errorf("loot: stock %q = %d must be in [0, %d]", id, s, MaxCount)
		}
		if idx, ok := d.pool.byID[id]; ok {
			if copies := d.pool.options[idx].copies; copies > 0 && s > copies {
				return fmt.Errorf("loot: stock %q = %d exceeds copies %d", id, s, copies)
			}
		}
	}

	// All checks passed; apply atomically.
	d.stream.SetState(st.Stream)
	d.level = st.Level
	d.offerSize = st.OfferSize

	for i := range d.pool.options {
		o := &d.pool.options[i]
		d.ranks[i] = st.Ranks[o.id]
		if o.copies > 0 {
			if s, ok := st.Stock[o.id]; ok {
				d.stock[i] = s
			} else {
				d.stock[i] = o.copies
			}
		} else {
			d.stock[i] = 0
		}
		d.banished[i] = false
		d.locked[i] = false
	}
	for _, id := range st.Banished {
		if idx, ok := d.pool.byID[id]; ok {
			d.banished[idx] = true
		}
	}
	for _, id := range st.Locked {
		if idx, ok := d.pool.byID[id]; ok && d.eligibleAtCurrentLevel(idx) {
			d.locked[idx] = true
		}
	}

	clear(d.inOfferMark)
	d.offer = d.offer[:0]
	for _, id := range st.Offer {
		idx, ok := d.pool.byID[id]
		if !ok || d.inOfferMark[idx] || !d.eligibleAtCurrentLevel(idx) {
			continue
		}
		d.inOfferMark[idx] = true
		d.offer = append(d.offer, idx)
	}
	return nil
}
