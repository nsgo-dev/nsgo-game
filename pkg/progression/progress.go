package progression

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// ProgressVersion is the schema version of Progress JSON saves.
const ProgressVersion = 1

// Metric returns a pointer to v for populating Result.Value or StarThresholds.One.
func Metric(v float64) *float64 {
	return &v
}

// Result is the outcome of one level attempt passed to Progress.Record.
type Result struct {
	// Stars is the earned star rating (0 to 3). When 0 and Value is set for a level with StarThresholds, Progress.Record computes Stars from the manifest's thresholds.
	Stars int `json:"stars"`
	// Value is the optional metric value achieved (such as score, moves, or time).
	Value *float64 `json:"value,omitempty"`
}

// BestResult holds the best stars and best metric value recorded for one level.
type BestResult struct {
	// Stars is the highest star count earned on the level (0 to 3).
	Stars int `json:"stars"`
	// Value is the best metric value achieved, if recorded.
	Value *float64 `json:"value,omitempty"`
	// Direction records the metric comparison direction when Value was recorded, so cloud merges remain accurate even if the level is temporarily absent from a manifest.
	Direction MetricDirection `json:"direction,omitempty"`
}

func (b BestResult) clone() BestResult {
	cp := b
	if b.Value != nil {
		v := *b.Value
		cp.Value = &v
	}
	return cp
}

// PackTotals summarizes a player's progress within one LevelPack.
type PackTotals struct {
	PackID          string
	EarnedStars     int
	MaxStars        int
	CompletedLevels int
	TotalLevels     int
}

// Progress stores per-level best results keyed by stable level ID.
// Unknown level IDs loaded from a save or merged from the cloud are preserved across saves and merges, while manifest queries (TotalStars, PackTotals, Next) ignore them until a manifest declares them again.
type Progress struct {
	// Version is ProgressVersion (1).
	Version int `json:"version"`
	// Levels maps each level ID to its best recorded result.
	Levels map[string]BestResult `json:"levels,omitempty"`

	manifest *Manifest
}

// NewProgress returns an empty version-1 Progress, optionally bound to manifest.
func NewProgress(manifest ...Manifest) Progress {
	p := Progress{
		Version: ProgressVersion,
		Levels:  make(map[string]BestResult),
	}
	if len(manifest) > 0 {
		p.Bind(manifest[0])
	}
	return p
}

// Bind attaches a copy of m to p so Record, Unlocked, TotalStars, PackTotals, Next, and Merge use m without repeating it on every call.
func (p *Progress) Bind(m Manifest) {
	cp := m.Clone()
	p.manifest = &cp
}

func (p *Progress) ensureInit() {
	if p.Version == 0 {
		p.Version = ProgressVersion
	}
	if p.Levels == nil {
		p.Levels = make(map[string]BestResult)
	}
}

// Clone returns a deep copy of p, including its bound manifest reference if any.
func (p Progress) Clone() Progress {
	out := Progress{
		Version: p.Version,
		Levels:  make(map[string]BestResult, len(p.Levels)),
	}
	if out.Version == 0 {
		out.Version = ProgressVersion
	}
	for id, rec := range p.Levels {
		out.Levels[id] = rec.clone()
	}
	if p.manifest != nil {
		cp := p.manifest.Clone()
		out.manifest = &cp
	}
	return out
}

// Validate checks that p holds a supported version, trimmed level IDs, 0–3 star counts, finite values, and valid metric directions.
func (p Progress) Validate() error {
	if p.Version != 0 && p.Version != ProgressVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", ProgressVersion), "progression: unsupported progress version %d", p.Version)
	}
	for id, rec := range p.Levels {
		if id == "" || strings.TrimSpace(id) != id {
			return loaderr.Errorf("levels", "use non-empty level IDs without surrounding spaces", "progression: invalid saved level id %q", id)
		}
		if rec.Stars < 0 || rec.Stars > 3 {
			return loaderr.Errorf("levels."+id+".stars", "keep stars between 0 and 3", "progression: level %q stars %d outside 0..3", id, rec.Stars)
		}
		if rec.Value != nil && (math.IsNaN(*rec.Value) || math.IsInf(*rec.Value, 0)) {
			return loaderr.Errorf("levels."+id+".value", "keep metric values finite", "progression: level %q value is not finite", id)
		}
		if !rec.Direction.Valid() {
			return loaderr.Errorf("levels."+id+".direction", `use "higher", "lower", or omit direction`, "progression: level %q has invalid direction %q", id, rec.Direction)
		}
	}
	return nil
}

type progressJSON struct {
	Version int                   `json:"version"`
	Levels  map[string]BestResult `json:"levels,omitempty"`
}

// MarshalJSON writes p as versioned deterministic JSON (encoding/json sorts map keys).
func (p Progress) MarshalJSON() ([]byte, error) {
	if err := p.Validate(); err != nil {
		return nil, err
	}
	v := p.Version
	if v == 0 {
		v = ProgressVersion
	}
	wire := progressJSON{
		Version: v,
	}
	if len(p.Levels) > 0 {
		wire.Levels = make(map[string]BestResult, len(p.Levels))
		for id, rec := range p.Levels {
			wire.Levels[id] = rec.clone()
		}
	}
	return json.Marshal(wire)
}

// UnmarshalJSON strictly decodes versioned Progress JSON, refusing unknown fields, trailing tokens, and out-of-range values while preserving unknown level IDs.
func (p *Progress) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var wire progressJSON
	if err := dec.Decode(&wire); err != nil {
		return fmt.Errorf("progression: decode progress: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return errors.New("progression: unexpected trailing JSON data in progress")
	}
	if wire.Version != ProgressVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version to %d", ProgressVersion), "progression: unsupported progress version %d", wire.Version)
	}
	next := Progress{
		Version:  wire.Version,
		Levels:   wire.Levels,
		manifest: p.manifest,
	}
	if err := next.Validate(); err != nil {
		return err
	}
	next.ensureInit()
	*p = next
	return nil
}

// Record updates the best result for levelID using the manifest bound via NewProgress or Bind (if any) and reports whether p improved.
func (p *Progress) Record(levelID string, res Result) bool {
	if p.manifest != nil {
		return p.RecordWith(*p.manifest, levelID, res)
	}
	return p.recordInternal(nil, levelID, res)
}

// RecordWith updates the best result for levelID against m (computing stars from StarThresholds when res.Stars is 0 and res.Value is set) and reports whether p improved.
func (p *Progress) RecordWith(m Manifest, levelID string, res Result) bool {
	return p.recordInternal(&m, levelID, res)
}

func (p *Progress) recordInternal(m *Manifest, levelID string, res Result) bool {
	if levelID == "" || strings.TrimSpace(levelID) != levelID {
		return false
	}
	if res.Value != nil && (math.IsNaN(*res.Value) || math.IsInf(*res.Value, 0)) {
		return false
	}
	p.ensureInit()

	var (
		hasLevel  bool
		spec      LevelSpec
		direction MetricDirection
	)
	if m != nil {
		_, spec, hasLevel = m.Level(levelID)
		if hasLevel && spec.Stars != nil {
			direction = spec.Stars.EffectiveDirection()
		}
	}

	stars := res.Stars
	if stars <= 0 && res.Value != nil && hasLevel && spec.Stars != nil {
		stars = spec.Stars.Evaluate(*res.Value)
	}
	if stars < 0 {
		stars = 0
	}
	if stars > 3 {
		stars = 3
	}
	if stars == 0 && res.Value == nil {
		return false
	}

	existing, exists := p.Levels[levelID]
	if direction == "" {
		if existing.Direction != "" {
			direction = existing.Direction
		} else {
			direction = HigherIsBetter
		}
	}

	if !exists {
		next := BestResult{Stars: stars}
		if res.Value != nil {
			v := *res.Value
			if v == 0 {
				v = 0
			}
			next.Value = &v
			if direction == LowerIsBetter || hasLevel {
				next.Direction = direction
			}
		}
		p.Levels[levelID] = next
		return true
	}

	improved := false
	next := existing.clone()
	if stars > next.Stars {
		next.Stars = stars
		improved = true
	}
	if res.Value != nil {
		if next.Value == nil || betterMetric(*res.Value, *next.Value, direction) {
			v := *res.Value
			if v == 0 {
				v = 0
			}
			next.Value = &v
			improved = true
		}
		if direction == LowerIsBetter || hasLevel {
			next.Direction = direction
		}
	}
	if improved {
		p.Levels[levelID] = next
	}
	return improved
}

func betterMetric(candidate, current float64, dir MetricDirection) bool {
	if dir == LowerIsBetter {
		return candidate < current
	}
	return candidate > current
}

// Best returns a copy of the best recorded result for levelID, if any.
func (p Progress) Best(levelID string) (BestResult, bool) {
	rec, ok := p.Levels[levelID]
	if !ok {
		return BestResult{}, false
	}
	return rec.clone(), true
}

// Stars returns the best star count recorded for levelID (0 if unplayed).
func (p Progress) Stars(levelID string) int {
	return p.Levels[levelID].Stars
}

// TotalStars returns the sum of earned stars across the bound manifest (or across all recorded levels if no manifest is bound).
func (p Progress) TotalStars() int {
	if p.manifest != nil {
		return p.TotalStarsFor(*p.manifest)
	}
	total := 0
	for _, rec := range p.Levels {
		total += rec.Stars
	}
	return total
}

// TotalStarsFor returns the sum of earned stars across levels declared in m, ignoring unknown level IDs kept in p.
func (p Progress) TotalStarsFor(m Manifest) int {
	total := 0
	for _, pack := range m.Packs {
		for _, lvl := range pack.Levels {
			total += p.Stars(lvl.ID)
		}
	}
	return total
}

// PackTotals returns earned/max stars and completed/total level counts for packID in the bound manifest.
func (p Progress) PackTotals(packID string) (PackTotals, bool) {
	if p.manifest == nil {
		return PackTotals{}, false
	}
	return p.PackTotalsFor(*p.manifest, packID)
}

// PackTotalsFor returns earned/max stars and completed/total level counts for packID in m.
func (p Progress) PackTotalsFor(m Manifest, packID string) (PackTotals, bool) {
	pack, ok := m.Pack(packID)
	if !ok {
		return PackTotals{}, false
	}
	totals := PackTotals{
		PackID:      pack.ID,
		MaxStars:    len(pack.Levels) * 3,
		TotalLevels: len(pack.Levels),
	}
	for _, lvl := range pack.Levels {
		stars := p.Stars(lvl.ID)
		totals.EarnedStars += stars
		if stars > 0 {
			totals.CompletedLevels++
		}
	}
	return totals, true
}

// Unlocked reports whether pack or level id is unlocked in the bound manifest under ctx.
// For a level, both its containing pack's Unlock rule and the level's own Unlock rule must pass.
func (p Progress) Unlocked(id string, ctx UnlockContext) bool {
	if p.manifest == nil {
		return false
	}
	return p.UnlockedWith(*p.manifest, id, ctx)
}

// UnlockedWith reports whether pack or level id is unlocked in m under ctx.
func (p Progress) UnlockedWith(m Manifest, id string, ctx UnlockContext) bool {
	if pack, ok := m.Pack(id); ok {
		return p.evalRule(m, pack.Unlock, ctx)
	}
	pack, lvl, ok := m.Level(id)
	if !ok {
		return false
	}
	return p.evalRule(m, pack.Unlock, ctx) && p.evalRule(m, lvl.Unlock, ctx)
}

func (p Progress) evalRule(m Manifest, rule *UnlockRule, ctx UnlockContext) bool {
	if rule == nil {
		return true
	}
	if rule.Stars > 0 && p.TotalStarsFor(m) < rule.Stars {
		return false
	}
	if rule.Owned != "" && !ctx.Owned[rule.Owned] {
		return false
	}
	if rule.From != "" {
		fromTime, ok := rule.FromTime()
		if !ok || ctx.Now.IsZero() || ctx.Now.Before(fromTime) {
			return false
		}
	}
	for _, dep := range rule.After {
		if depPack, isPack := m.Pack(dep); isPack {
			for _, l := range depPack.Levels {
				if p.Stars(l.ID) <= 0 {
					return false
				}
			}
			continue
		}
		if p.Stars(dep) <= 0 {
			return false
		}
	}
	return true
}

// Next returns the first unlocked level in the bound manifest that has 0 earned stars.
func (p Progress) Next(ctx UnlockContext) (LevelSpec, bool) {
	if p.manifest == nil {
		return LevelSpec{}, false
	}
	return p.NextWith(*p.manifest, ctx)
}

// NextWith returns the first unlocked level in m that has 0 earned stars.
func (p Progress) NextWith(m Manifest, ctx UnlockContext) (LevelSpec, bool) {
	for _, pack := range m.Packs {
		if !p.evalRule(m, pack.Unlock, ctx) {
			continue
		}
		for _, lvl := range pack.Levels {
			if p.Stars(lvl.ID) > 0 {
				continue
			}
			if p.evalRule(m, lvl.Unlock, ctx) {
				return lvl, true
			}
		}
	}
	return LevelSpec{}, false
}

// Merge combines other into p using the best-per-level conflict rule (highest stars and best metric value per level, keeping unknown level IDs from both copies), and reports whether p changed.
func (p *Progress) Merge(other Progress) bool {
	p.ensureInit()
	changed := false
	for id, rb := range other.Levels {
		ra, exists := p.Levels[id]
		merged := mergeBestResult(p.manifest, id, ra, exists, rb)
		if !exists || !bestResultsEqual(ra, merged) {
			p.Levels[id] = merged
			changed = true
		}
	}
	return changed
}

// Merge combines two Progress snapshots commutatively by taking the best stars and best metric value for every level ID in either snapshot, preserving unknown level IDs.
// Pass an optional Manifest so metric comparisons use each level's configured StarThresholds.Direction.
func Merge(a, b Progress, manifest ...Manifest) Progress {
	var m *Manifest
	if len(manifest) > 0 {
		cp := manifest[0].Clone()
		m = &cp
	} else if a.manifest != nil {
		cp := a.manifest.Clone()
		m = &cp
	} else if b.manifest != nil {
		cp := b.manifest.Clone()
		m = &cp
	}
	out := Progress{
		Version:  ProgressVersion,
		Levels:   make(map[string]BestResult, max(len(a.Levels), len(b.Levels))),
		manifest: m,
	}
	for id, ra := range a.Levels {
		out.Levels[id] = ra.clone()
	}
	out.Merge(b)
	return out
}

func mergeBestResult(m *Manifest, levelID string, ra BestResult, existsA bool, rb BestResult) BestResult {
	if !existsA {
		return rb.clone()
	}
	dir := resolveMergeDirection(m, levelID, ra.Direction, rb.Direction)
	out := BestResult{
		Stars: max(ra.Stars, rb.Stars),
	}
	if dir == LowerIsBetter || ra.Direction != "" || rb.Direction != "" {
		out.Direction = dir
	}
	switch {
	case ra.Value == nil && rb.Value == nil:
	case ra.Value == nil:
		v := *rb.Value
		out.Value = &v
	case rb.Value == nil:
		v := *ra.Value
		out.Value = &v
	default:
		v := *ra.Value
		if betterMetric(*rb.Value, *ra.Value, dir) {
			v = *rb.Value
		}
		out.Value = &v
	}
	return out
}

func resolveMergeDirection(m *Manifest, levelID string, da, db MetricDirection) MetricDirection {
	if m != nil {
		if _, lvl, ok := m.Level(levelID); ok && lvl.Stars != nil {
			return lvl.Stars.EffectiveDirection()
		}
	}
	if da == LowerIsBetter || db == LowerIsBetter {
		return LowerIsBetter
	}
	if da != "" {
		return da
	}
	if db != "" {
		return db
	}
	return HigherIsBetter
}

func bestResultsEqual(a, b BestResult) bool {
	if a.Stars != b.Stars || a.Direction != b.Direction {
		return false
	}
	if (a.Value == nil) != (b.Value == nil) {
		return false
	}
	if a.Value != nil && *a.Value != *b.Value {
		return false
	}
	return true
}

// SaveProgress validates p and saves it as versioned JSON in store under slot.
func SaveProgress(store *save.Store, slot string, p Progress) error {
	if store == nil {
		return errors.New("progression: save store is nil")
	}
	if err := p.Validate(); err != nil {
		return err
	}
	p.ensureInit()
	return store.Save(slot, p)
}

// LoadProgress loads Progress from slot in store and validates it.
// When store returns an error (such as save.ErrNotFound, a damaged save, or save.ErrFutureVersion), LoadProgress returns an empty NewProgress() alongside the error so the game can still start.
func LoadProgress(store *save.Store, slot string) (Progress, error) {
	if store == nil {
		return NewProgress(), errors.New("progression: save store is nil")
	}
	p := NewProgress()
	if err := store.LoadChecked(slot, &p, p.Validate); err != nil {
		return NewProgress(), err
	}
	p.ensureInit()
	return p, nil
}
