package rpgdata

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
)

// ErrInvalidSnapshot reports a ProgressionSnapshot that Progression.Restore refuses.
var ErrInvalidSnapshot = errors.New("rpgdata: invalid progression snapshot")

// LevelUpEvent reports one level gained during Progression.GainExperience.
type LevelUpEvent struct {
	// FromLevel is the level immediately before this level-up.
	FromLevel int
	// Level is the new level reached.
	Level int
	// SkillsLearned are the skill IDs the class learns at Level, in class declaration order.
	SkillsLearned []string
	// Stats are the class's base stat values at Level for every stat defined on the class.
	Stats map[string]int
}

// ProgressionSnapshot is a JSON- and YAML-serializable snapshot of a Progression's runtime state.
type ProgressionSnapshot struct {
	// ClassID is the ID of the class this progression was bound to, or empty for a standalone progression.
	ClassID string `json:"classId,omitempty" yaml:"classId,omitempty"`
	// Level is the current level, 1 or more.
	Level int `json:"level" yaml:"level"`
	// Experience is the experience gathered since reaching Level, 0 or more.
	Experience int `json:"experience" yaml:"experience"`
	// MaxLevel is the level cap, or 0 for none.
	MaxLevel int `json:"maxLevel,omitempty" yaml:"maxLevel,omitempty"`
	// LevelXP scales the linear experience rule when no ExpCurve is attached.
	LevelXP int `json:"levelXP,omitempty" yaml:"levelXP,omitempty"`
}

// Progression is a character's level and the experience gathered toward the next one.
// When created with NewProgression, going from level n to n+1 takes n × LevelXP experience.
// When created with NewClassProgression or NewActorProgression, it uses the class's ExpCurve (table or pkg/expr formula) or LevelXP, can update a stats.Sheet with class stat curves and traits, and reports LevelUpEvents with learned skills.
// At MaxLevel, when above 0, experience no longer levels up.
type Progression struct {
	// Level is the current level, 1 or more.
	Level int `yaml:"level"`
	// Experience is the experience gathered since reaching Level.
	Experience int `yaml:"experience"`
	// MaxLevel is the level cap, or 0 for none.
	MaxLevel int `yaml:"maxLevel"`
	// LevelXP scales the experience each level takes; 0 or less never levels up unless a class ExpCurve is attached.
	LevelXP int `yaml:"levelXP"`

	class   *Class
	expExpr *expr.Expr
}

// NewProgression returns a progression at level, raised to 1 and lowered to maxLevel when it has one, with no experience gathered.
func NewProgression(level, maxLevel, levelXP int) Progression {
	level = max(level, 1)
	if maxLevel > 0 {
		level = min(level, maxLevel)
	}
	return Progression{Level: level, MaxLevel: maxLevel, LevelXP: levelXP}
}

// NewClassProgression returns a Progression bound to class c at initial level (clamped to [1, c.MaxLevel] when capped).
// It compiles c.ExpCurve.Formula when present and returns an error if c is nil or its curve is invalid.
func NewClassProgression(c *Class, level int) (*Progression, error) {
	if c == nil {
		return nil, errors.New("rpgdata: nil class")
	}
	if _, err := validateClasses([]Class{*c}, nil); err != nil {
		return nil, err
	}
	var compiled *expr.Expr
	if c.ExpCurve != nil && strings.TrimSpace(c.ExpCurve.Formula) != "" {
		var err error
		compiled, err = compileLevelExpr(c.ExpCurve.Formula, true, c.MaxLevel)
		if err != nil {
			return nil, fmt.Errorf("rpgdata: class %q expCurve.formula: %w", c.ID, err)
		}
	}
	level = max(level, 1)
	if c.MaxLevel > 0 {
		level = min(level, c.MaxLevel)
	}
	return &Progression{
		Level:    level,
		MaxLevel: c.MaxLevel,
		LevelXP:  c.LevelXP,
		class:    cloneClass(c),
		expExpr:  compiled,
	}, nil
}

// NewActorProgression returns a Progression for the named actor in db, starting at the actor's initial Level (1 when 0) and capped by the actor's effective max level.
func NewActorProgression(db *Database, actorID string) (*Progression, error) {
	if db == nil {
		return nil, errors.New("rpgdata: nil database")
	}
	actor := db.Actor(actorID)
	if actor == nil {
		return nil, fmt.Errorf("rpgdata: unknown actor %q", actorID)
	}
	class := db.Class(actor.Class)
	if class == nil {
		return nil, fmt.Errorf("rpgdata: actor %q references unknown class %q", actor.ID, actor.Class)
	}
	p, err := NewClassProgression(class, actor.Level)
	if err != nil {
		return nil, err
	}
	effMax := actor.EffectiveMaxLevel(class)
	p.MaxLevel = effMax
	if p.class != nil {
		p.class.MaxLevel = effMax
	}
	if effMax > 0 && p.Level > effMax {
		p.Level = effMax
	}
	return p, nil
}

// Class returns a copy of the class bound to p, or nil for a standalone progression.
func (p *Progression) Class() *Class {
	if p == nil || p.class == nil {
		return nil
	}
	return cloneClass(p.class)
}

// NeedForNext returns the experience the next level takes in total, or 0 when the progression cannot level up any more.
func (p Progression) NeedForNext() int {
	if p.Level < 1 || (p.MaxLevel > 0 && p.Level >= p.MaxLevel) {
		return 0
	}
	if p.class != nil && p.class.ExpCurve != nil {
		if len(p.class.ExpCurve.Table) > 0 {
			idx := min(p.Level-1, len(p.class.ExpCurve.Table)-1)
			if p.class.ExpCurve.Table[idx] <= 0 {
				return 0
			}
			return p.class.ExpCurve.Table[idx]
		}
		if p.expExpr != nil {
			return evalExpFormula(p.expExpr, p.Level)
		}
		return p.class.ExperienceForNext(p.Level)
	}
	if p.LevelXP <= 0 {
		return 0
	}
	if p.Level > math.MaxInt/p.LevelXP {
		return math.MaxInt
	}
	return p.Level * p.LevelXP
}

// AddExperience adds xp, levels up as many times as it pays for and returns each level reached, in order. Experience left over after the last level up stays toward the next one; at the level cap it keeps accumulating without effect. A nil progression or an xp of 0 or less changes nothing.
func (p *Progression) AddExperience(xp int) []int {
	if p == nil || xp <= 0 {
		return nil
	}
	if xp > math.MaxInt-p.Experience {
		p.Experience = math.MaxInt
	} else {
		p.Experience += xp
	}
	var levels []int
	for need := p.NeedForNext(); need > 0 && p.Experience >= need; need = p.NeedForNext() {
		if p.Level == math.MaxInt {
			break
		}
		p.Experience -= need
		p.Level++
		levels = append(levels, p.Level)
	}
	return levels
}

// GainExperience adds xp, levels up as many times as it pays for, updates sheet's base values for every stat the bound class defines (when both sheet and class are non-nil), and returns a LevelUpEvent for each level reached in order.
func (p *Progression) GainExperience(xp int, sheet *stats.Sheet) ([]LevelUpEvent, error) {
	if p == nil || xp <= 0 {
		return nil, nil
	}
	levels := p.AddExperience(xp)
	if len(levels) == 0 {
		return nil, nil
	}
	events := make([]LevelUpEvent, 0, len(levels))
	for _, lvl := range levels {
		ev := LevelUpEvent{
			FromLevel: lvl - 1,
			Level:     lvl,
		}
		if p.class != nil {
			ev.SkillsLearned = p.class.SkillsLearnedAt(lvl)
			if names := p.class.StatNames(); len(names) > 0 {
				ev.Stats = make(map[string]int, len(names))
				for _, name := range names {
					ev.Stats[name] = p.class.StatAt(name, lvl)
				}
			}
		}
		events = append(events, ev)
	}
	if sheet != nil && p.class != nil {
		if err := p.ApplyToSheet(sheet); err != nil {
			return events, err
		}
	}
	return events, nil
}

// ApplyToSheet sets sheet's base value for every stat defined by p's bound class (that also exists on sheet) to its value at p.Level. Stats not defined on sheet are skipped; a nil sheet or unbound progression does nothing.
func (p *Progression) ApplyToSheet(sheet *stats.Sheet) error {
	if p == nil || p.class == nil || sheet == nil {
		return nil
	}
	for _, name := range p.class.StatNames() {
		if !sheet.Has(name) {
			continue
		}
		if err := sheet.SetBase(name, float64(p.class.StatAt(name, p.Level))); err != nil {
			return fmt.Errorf("rpgdata: set base stat %q: %w", name, err)
		}
	}
	return nil
}

// ApplyTraits applies every trait effect named by p's bound class from sf onto sheet under the given source prefix (defaulting to "class:<id>" when source is empty).
func (p *Progression) ApplyTraits(sheet *stats.Sheet, sf *stats.File, source string) error {
	if p == nil || p.class == nil || len(p.class.Traits) == 0 {
		return nil
	}
	if sheet == nil {
		return errors.New("rpgdata: nil stats sheet")
	}
	if sf == nil {
		return errors.New("rpgdata: nil stats file")
	}
	if source == "" {
		source = "class:" + p.class.ID
	}
	for _, trait := range p.class.Traits {
		eff, ok := sf.Effect(trait)
		if !ok {
			return fmt.Errorf("rpgdata: class %q trait %q not found in stats file", p.class.ID, trait)
		}
		if _, err := sheet.Apply(source+":"+trait, eff); err != nil {
			return fmt.Errorf("rpgdata: apply trait %q: %w", trait, err)
		}
	}
	return nil
}

// SkillsLearned returns every skill ID learned by p's bound class at or below p.Level, in class declaration order without duplicates.
func (p *Progression) SkillsLearned() []string {
	if p == nil || p.class == nil {
		return nil
	}
	var out []string
	for _, s := range p.class.Skills {
		if s.Level <= p.Level && !slices.Contains(out, s.ID) {
			out = append(out, s.ID)
		}
	}
	return out
}

// Snapshot captures p's runtime level and experience state as plain JSON/YAML-serializable data.
func (p *Progression) Snapshot() ProgressionSnapshot {
	if p == nil {
		return ProgressionSnapshot{}
	}
	snap := ProgressionSnapshot{
		Level:      p.Level,
		Experience: p.Experience,
		MaxLevel:   p.MaxLevel,
		LevelXP:    p.LevelXP,
	}
	if p.class != nil {
		snap.ClassID = p.class.ID
	}
	return snap
}

// Restore validates snap and restores p's level and experience state. On error p is left unchanged.
func (p *Progression) Restore(snap ProgressionSnapshot) error {
	if p == nil {
		return fmt.Errorf("%w: nil progression", ErrInvalidSnapshot)
	}
	if snap.Level < 1 {
		return fmt.Errorf("%w: level %d must be at least 1", ErrInvalidSnapshot, snap.Level)
	}
	if snap.Experience < 0 {
		return fmt.Errorf("%w: negative experience %d", ErrInvalidSnapshot, snap.Experience)
	}
	if snap.MaxLevel < 0 {
		return fmt.Errorf("%w: negative maxLevel %d", ErrInvalidSnapshot, snap.MaxLevel)
	}
	if snap.LevelXP < 0 {
		return fmt.Errorf("%w: negative levelXP %d", ErrInvalidSnapshot, snap.LevelXP)
	}
	if p.class != nil {
		if snap.ClassID != "" && snap.ClassID != p.class.ID {
			return fmt.Errorf("%w: snapshot class %q does not match progression class %q", ErrInvalidSnapshot, snap.ClassID, p.class.ID)
		}
		capLevel := p.MaxLevel
		if capLevel > 0 && snap.Level > capLevel {
			return fmt.Errorf("%w: level %d exceeds maxLevel %d", ErrInvalidSnapshot, snap.Level, capLevel)
		}
		p.Level = snap.Level
		p.Experience = snap.Experience
		return nil
	}
	if snap.MaxLevel > 0 && snap.Level > snap.MaxLevel {
		return fmt.Errorf("%w: level %d exceeds maxLevel %d", ErrInvalidSnapshot, snap.Level, snap.MaxLevel)
	}
	p.Level = snap.Level
	p.Experience = snap.Experience
	p.MaxLevel = snap.MaxLevel
	p.LevelXP = snap.LevelXP
	return nil
}

// RestoreAndApply restores snap into p and, when sheet is non-nil and p is bound to a class, applies the restored level's stat base values to sheet.
func (p *Progression) RestoreAndApply(snap ProgressionSnapshot, sheet *stats.Sheet) error {
	if err := p.Restore(snap); err != nil {
		return err
	}
	return p.ApplyToSheet(sheet)
}
