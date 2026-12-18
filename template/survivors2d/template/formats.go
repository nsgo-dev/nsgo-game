package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/spawn"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// formatVersion is the schema version of the game's own data files (data/stage.yaml, data/enemies.yaml and data/weapons.yaml) that the parsers accept and the encoders write.
const formatVersion = 1

// decodeStrict decodes one YAML document into v, refusing unknown fields, an empty file and a second document. what names the file's kind in errors.
func decodeStrict(what string, data []byte, v any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return fmt.Errorf("%s: empty file", what)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("%s: decode: %w", what, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("%s: unexpected trailing YAML document", what)
		}
		return fmt.Errorf("%s: decode: %w", what, err)
	}
	return nil
}

// encodeYAML writes v as YAML with 2-space indents and its fields in their declared order, so the same value always encodes to the same bytes.
func encodeYAML(what string, v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("%s: encode: %w", what, err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("%s: encode: %w", what, err)
	}
	return buf.Bytes(), nil
}

// ---- data/stage.yaml ----

// stageFile is the stage: the hero, how much XP each level takes, the XP gems and when and where enemies arrive. It is written in YAML, data/stage.yaml, so a designer tunes a run without touching Go.
type stageFile struct {
	// Version is the schema version; it must equal formatVersion.
	Version int `yaml:"version"`
	// Name is what the stage is called, shown on the title screen.
	Name string `yaml:"name"`
	// Seed seeds every random choice of a run: where enemies spawn and which upgrades a level-up offers, so a run plays out the same way for the same inputs.
	Seed uint64 `yaml:"seed"`
	// Hero is the player's character.
	Hero heroDef `yaml:"hero"`
	// XP is how much experience each level takes.
	XP xpDef `yaml:"xp"`
	// Gems are the XP gems enemies drop.
	Gems gemsDef `yaml:"gems"`
	// Spawns is the spawn director's schedule, in the spawn package's format: curves that ramp the horde over the run, and timed waves for the elites and the final boss. Every enemy it names must be in data/enemies.yaml.
	Spawns spawn.Document `yaml:"spawns"`
}

// heroDef is the hero a run starts with.
type heroDef struct {
	// HP is the hero's health.
	HP float32 `yaml:"hp"`
	// Speed is how fast the hero walks, in points a second.
	Speed float32 `yaml:"speed"`
	// Radius is the hero's hit radius.
	Radius float32 `yaml:"radius"`
	// Pickup is how near a gem or chest must be for the hero to pull it in.
	Pickup float32 `yaml:"pickup"`
	// Invulnerable is how long the hero cannot be hurt again after a hit.
	Invulnerable time.Duration `yaml:"invulnerable"`
	// Weapon is the id of the weapon the hero starts with, from data/weapons.yaml.
	Weapon string `yaml:"weapon"`
}

// xpDef is the level curve: reaching level n+1 from level n takes First + Step*(n-1) experience.
type xpDef struct {
	First int `yaml:"first"`
	Step  int `yaml:"step"`
}

// gemsDef tunes the XP gems.
type gemsDef struct {
	// Max is the most gems on the ground at once; the gem farthest from the hero then merges into each new one, which carries both values.
	Max int `yaml:"max"`
	// Speed is how fast a gem flies to the hero once pulled in, in points a second.
	Speed float32 `yaml:"speed"`
	// Large is the value at and above which a gem draws as a large gem.
	Large int `yaml:"large"`
}

// parseStage decodes and validates a stage file.
func parseStage(data []byte) (*stageFile, error) {
	var s stageFile
	if err := decodeStrict("stage", data, &s); err != nil {
		return nil, err
	}
	if err := s.validate(); err != nil {
		return nil, err
	}
	return &s, nil
}

// encodeStage validates s and writes it in the canonical form parseStage reads back unchanged.
func encodeStage(s *stageFile) ([]byte, error) {
	if err := s.validate(); err != nil {
		return nil, err
	}
	return encodeYAML("stage", s)
}

// xpFor returns the experience reaching level+1 from level takes.
func (s *stageFile) xpFor(level int) int { return s.XP.First + s.XP.Step*(level-1) }

func (s *stageFile) validate() error {
	if s == nil {
		return errors.New("stage: nil stage")
	}
	h := &s.Hero
	switch {
	case s.Version != formatVersion:
		return fmt.Errorf("stage: version %d, want %d", s.Version, formatVersion)
	case s.Name == "":
		return errors.New("stage: no name")
	case !positive(h.HP):
		return fmt.Errorf("stage: hero hp %v is not above 0", h.HP)
	case !positive(h.Speed):
		return fmt.Errorf("stage: hero speed %v is not above 0", h.Speed)
	case !positive(h.Radius):
		return fmt.Errorf("stage: hero radius %v is not above 0", h.Radius)
	case !positive(h.Pickup):
		return fmt.Errorf("stage: hero pickup %v is not above 0", h.Pickup)
	case h.Invulnerable < 0:
		return fmt.Errorf("stage: hero invulnerable %v is negative", h.Invulnerable)
	case h.Weapon == "":
		return errors.New("stage: the hero has no weapon")
	case s.XP.First < 1 || s.XP.Step < 0:
		return fmt.Errorf("stage: xp first %d must be at least 1 and step %d not negative", s.XP.First, s.XP.Step)
	case s.Gems.Max < 1 || s.Gems.Max > maxGems:
		return fmt.Errorf("stage: gems max %d is not from 1 to %d", s.Gems.Max, maxGems)
	case !positive(s.Gems.Speed):
		return fmt.Errorf("stage: gems speed %v is not above 0", s.Gems.Speed)
	case s.Gems.Large < 1:
		return fmt.Errorf("stage: gems large %d is not at least 1", s.Gems.Large)
	}
	if err := spawn.Validate(&s.Spawns); err != nil {
		return fmt.Errorf("stage: spawns: %w", err)
	}
	if s.Spawns.MaxLive > maxEnemies {
		return fmt.Errorf("stage: spawns maxLive %d is above %d, the most enemies a run holds", s.Spawns.MaxLive, maxEnemies)
	}
	return nil
}

// spawnedEnemies returns every enemy id the stage's spawn schedule names, sorted.
func (s *stageFile) spawnedEnemies() []string {
	var ids []string
	add := func(id string) {
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, w := range s.Spawns.Waves {
		for _, g := range w.Groups {
			add(g.Enemy)
		}
	}
	for _, c := range s.Spawns.Curves {
		for _, k := range c.Keyframes {
			for id := range k.Mix {
				add(id)
			}
		}
	}
	slices.Sort(ids)
	return ids
}

// ---- data/enemies.yaml ----

// Roles an enemy kind plays, as its role field names them.
const (
	// roleMinion is the horde: it drops a gem.
	roleMinion = "minion"
	// roleElite is a tougher enemy that drops a chest as well as a gem.
	roleElite = "elite"
	// roleBoss is the final boss: defeating it wins the run.
	roleBoss = "boss"
)

// Sprite sheets of the placeholder pack an enemy kind draws with.
const (
	sheetBat   = "bat"
	sheetSlime = "slime"
)

// enemiesFile is the enemy kinds, data/enemies.yaml.
type enemiesFile struct {
	// Version is the schema version; it must equal formatVersion.
	Version int `yaml:"version"`
	// Enemies are the kinds, each with a unique id that data/stage.yaml's spawns name.
	Enemies []enemyKind `yaml:"enemies"`
}

// enemyKind is one kind of enemy.
type enemyKind struct {
	// ID names the kind for the spawn schedule.
	ID string `yaml:"id"`
	// Name is what the HUD calls it, shown over a boss's health bar.
	Name string `yaml:"name"`
	// Role is minion, elite or boss.
	Role string `yaml:"role"`
	// Sheet is the placeholder sprite sheet that draws it: bat or slime.
	Sheet string `yaml:"sheet"`
	// Tint colors the sheet's picture, as a CSS color.
	Tint string `yaml:"tint"`
	// Scale is how many times its picture's 16 points it draws.
	Scale float32 `yaml:"scale"`
	// HP is its health.
	HP float32 `yaml:"hp"`
	// Speed is how fast it walks towards the hero, in points a second.
	Speed float32 `yaml:"speed"`
	// Radius is its hit radius.
	Radius float32 `yaml:"radius"`
	// Damage is the health a touch takes off the hero.
	Damage float32 `yaml:"damage"`
	// XP is the value of the gem it drops.
	XP int `yaml:"xp"`

	// tint is Tint parsed, set by validate.
	tint core.Color
}

func parseEnemies(data []byte) (*enemiesFile, error) {
	var f enemiesFile
	if err := decodeStrict("enemies", data, &f); err != nil {
		return nil, err
	}
	if err := f.validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

func encodeEnemies(f *enemiesFile) ([]byte, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	return encodeYAML("enemies", f)
}

// kind returns the enemy kind called id.
func (f *enemiesFile) kind(id string) (*enemyKind, bool) {
	for i := range f.Enemies {
		if f.Enemies[i].ID == id {
			return &f.Enemies[i], true
		}
	}
	return nil, false
}

func (f *enemiesFile) validate() error {
	if f == nil {
		return errors.New("enemies: nil file")
	}
	if f.Version != formatVersion {
		return fmt.Errorf("enemies: version %d, want %d", f.Version, formatVersion)
	}
	if len(f.Enemies) == 0 {
		return errors.New("enemies: no enemies")
	}
	for i := range f.Enemies {
		e := &f.Enemies[i]
		if e.ID == "" {
			return fmt.Errorf("enemies: enemy %d has no id", i)
		}
		if slices.ContainsFunc(f.Enemies[:i], func(o enemyKind) bool { return o.ID == e.ID }) {
			return fmt.Errorf("enemies: enemy %q is defined twice", e.ID)
		}
		fail := func(format string, args ...any) error {
			return fmt.Errorf("enemies: enemy %q: %s", e.ID, fmt.Sprintf(format, args...))
		}
		switch {
		case e.Name == "":
			return fail("no name")
		case e.Role != roleMinion && e.Role != roleElite && e.Role != roleBoss:
			return fail("role %q is not minion, elite or boss", e.Role)
		case e.Sheet != sheetBat && e.Sheet != sheetSlime:
			return fail("sheet %q is not bat or slime", e.Sheet)
		case !positive(e.Scale):
			return fail("scale %v is not above 0", e.Scale)
		case !positive(e.HP):
			return fail("hp %v is not above 0", e.HP)
		case !positive(e.Speed):
			return fail("speed %v is not above 0", e.Speed)
		case !positive(e.Radius) || e.Radius > maxEnemyRadius:
			return fail("radius %v is not above 0 and at most %v", e.Radius, maxEnemyRadius)
		case !finite(e.Damage) || e.Damage < 0:
			return fail("damage %v is negative", e.Damage)
		case e.XP < 1:
			return fail("xp %d is not at least 1", e.XP)
		}
		c, err := core.ParseColor(e.Tint)
		if err != nil {
			return fail("tint %q: %v", e.Tint, err)
		}
		e.tint = c
	}
	return nil
}

// ---- data/weapons.yaml ----

// Kinds of weapon, as a weapon's kind field names them.
const (
	// kindBolt fires a bullet pattern from data/patterns.yaml at the nearest enemy in range.
	kindBolt = "bolt"
	// kindAura hurts every enemy within a radius of the hero, once every interval.
	kindAura = "aura"
	// kindOrbit spins blades around the hero that hurt the enemies they touch.
	kindOrbit = "orbit"
)

// Stats a passive raises, as a passive's stat field names them.
const (
	// statDamage raises the damage of every weapon by a fraction.
	statDamage = "damage"
	// statSpeed raises the hero's walking speed by a fraction.
	statSpeed = "speed"
	// statPickup raises the hero's pickup radius by a fraction.
	statPickup = "pickup"
)

// weaponsFile is the weapons and passives a level-up offers, data/weapons.yaml. data/upgrades.yaml, a draft pool, says how often each is offered, how many ranks it has and what an evolution requires.
type weaponsFile struct {
	// Version is the schema version; it must equal formatVersion.
	Version int `yaml:"version"`
	// Weapons are the weapons, each with a unique id.
	Weapons []weaponDef `yaml:"weapons"`
	// Passives are the passives, each with a unique id.
	Passives []passiveDef `yaml:"passives"`
}

// weaponDef is one weapon.
type weaponDef struct {
	// ID names the weapon for data/upgrades.yaml.
	ID string `yaml:"id"`
	// Name and Summary are what the level-up screen shows.
	Name    string `yaml:"name"`
	Summary string `yaml:"summary"`
	// Kind is bolt, aura or orbit.
	Kind string `yaml:"kind"`
	// Evolves is the id of the weapon this one replaces when taken, for an evolution; empty for a weapon of its own.
	Evolves string `yaml:"evolves,omitempty"`
	// Range is how far a bolt weapon looks for a target.
	Range float32 `yaml:"range,omitempty"`
	// Ranks are the weapon's stats at each rank, the first when it is taken.
	Ranks []weaponRank `yaml:"ranks"`
}

// weaponRank is a weapon's stats at one rank. Which fields a rank needs depends on its weapon's kind.
type weaponRank struct {
	// Damage is the health one hit takes, before passives.
	Damage float32 `yaml:"damage"`
	// Pattern is the bullet pattern a bolt weapon fires, from data/patterns.yaml.
	Pattern string `yaml:"pattern,omitempty"`
	// Radius is an aura's radius, or how far an orbit's blades circle from the hero.
	Radius float32 `yaml:"radius,omitempty"`
	// Every is how often an aura hurts what is inside it.
	Every time.Duration `yaml:"every,omitempty"`
	// Count is how many blades an orbit spins.
	Count int `yaml:"count,omitempty"`
	// Size is a blade's hit radius.
	Size float32 `yaml:"size,omitempty"`
	// Spin is how fast the blades circle, in degrees a second.
	Spin float32 `yaml:"spin,omitempty"`
}

// passiveDef is one passive.
type passiveDef struct {
	// ID names the passive for data/upgrades.yaml.
	ID string `yaml:"id"`
	// Name and Summary are what the level-up screen shows.
	Name    string `yaml:"name"`
	Summary string `yaml:"summary"`
	// Stat is the stat it raises: damage, speed or pickup.
	Stat string `yaml:"stat"`
	// Ranks is the fraction it raises the stat by at each rank, such as 0.1 for 10 percent.
	Ranks []float32 `yaml:"ranks"`
}

func parseWeapons(data []byte) (*weaponsFile, error) {
	var f weaponsFile
	if err := decodeStrict("weapons", data, &f); err != nil {
		return nil, err
	}
	if err := f.validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

func encodeWeapons(f *weaponsFile) ([]byte, error) {
	if err := f.validate(); err != nil {
		return nil, err
	}
	return encodeYAML("weapons", f)
}

// weapon returns the weapon called id.
func (f *weaponsFile) weapon(id string) (*weaponDef, bool) {
	for i := range f.Weapons {
		if f.Weapons[i].ID == id {
			return &f.Weapons[i], true
		}
	}
	return nil, false
}

// passive returns the passive called id.
func (f *weaponsFile) passive(id string) (*passiveDef, bool) {
	for i := range f.Passives {
		if f.Passives[i].ID == id {
			return &f.Passives[i], true
		}
	}
	return nil, false
}

// ranks returns how many ranks the weapon or passive called id has, and false when there is none.
func (f *weaponsFile) ranks(id string) (int, bool) {
	if w, ok := f.weapon(id); ok {
		return len(w.Ranks), true
	}
	if p, ok := f.passive(id); ok {
		return len(p.Ranks), true
	}
	return 0, false
}

func (f *weaponsFile) validate() error {
	if f == nil {
		return errors.New("weapons: nil file")
	}
	if f.Version != formatVersion {
		return fmt.Errorf("weapons: version %d, want %d", f.Version, formatVersion)
	}
	if len(f.Weapons) == 0 {
		return errors.New("weapons: no weapons")
	}
	var ids []string
	for i := range f.Weapons {
		w := &f.Weapons[i]
		if w.ID == "" || slices.Contains(ids, w.ID) {
			return fmt.Errorf("weapons: weapon %d has no id or one used before (%q)", i, w.ID)
		}
		ids = append(ids, w.ID)
		if err := w.validate(); err != nil {
			return fmt.Errorf("weapons: weapon %q: %w", w.ID, err)
		}
	}
	for i := range f.Weapons {
		w := &f.Weapons[i]
		if w.Evolves == "" {
			continue
		}
		base, ok := f.weapon(w.Evolves)
		switch {
		case !ok:
			return fmt.Errorf("weapons: weapon %q evolves %q, which is not a weapon", w.ID, w.Evolves)
		case base.Evolves != "":
			return fmt.Errorf("weapons: weapon %q evolves %q, which is an evolution itself", w.ID, w.Evolves)
		}
	}
	for i := range f.Passives {
		p := &f.Passives[i]
		if p.ID == "" || slices.Contains(ids, p.ID) {
			return fmt.Errorf("weapons: passive %d has no id or one used before (%q)", i, p.ID)
		}
		ids = append(ids, p.ID)
		fail := func(format string, args ...any) error {
			return fmt.Errorf("weapons: passive %q: %s", p.ID, fmt.Sprintf(format, args...))
		}
		switch {
		case p.Name == "" || p.Summary == "":
			return fail("no name or summary")
		case p.Stat != statDamage && p.Stat != statSpeed && p.Stat != statPickup:
			return fail("stat %q is not damage, speed or pickup", p.Stat)
		case len(p.Ranks) == 0:
			return fail("no ranks")
		}
		for r, v := range p.Ranks {
			if !positive(v) || (r > 0 && v < p.Ranks[r-1]) {
				return fail("rank %d: %v is not above 0 and at least the rank before", r+1, v)
			}
		}
	}
	return nil
}

func (w *weaponDef) validate() error {
	switch {
	case w.Name == "" || w.Summary == "":
		return errors.New("no name or summary")
	case len(w.Ranks) == 0:
		return errors.New("no ranks")
	case w.Kind == kindBolt && !positive(w.Range):
		return fmt.Errorf("range %v is not above 0", w.Range)
	case w.Kind != kindBolt && w.Range != 0:
		return fmt.Errorf("a %s weapon takes no range", w.Kind)
	case w.Evolves == w.ID:
		return errors.New("evolves itself")
	}
	for i, r := range w.Ranks {
		fail := func(format string, args ...any) error {
			return fmt.Errorf("rank %d: %s", i+1, fmt.Sprintf(format, args...))
		}
		if !positive(r.Damage) {
			return fail("damage %v is not above 0", r.Damage)
		}
		switch w.Kind {
		case kindBolt:
			if r.Pattern == "" || r.Radius != 0 || r.Every != 0 || r.Count != 0 || r.Size != 0 || r.Spin != 0 {
				return fail("a bolt rank takes a pattern and damage only")
			}
		case kindAura:
			switch {
			case !positive(r.Radius) || r.Every <= 0:
				return fail("an aura rank needs a radius above 0 and an every above 0")
			case r.Pattern != "" || r.Count != 0 || r.Size != 0 || r.Spin != 0:
				return fail("an aura rank takes damage, radius and every only")
			}
		case kindOrbit:
			switch {
			case r.Count < 1 || r.Count > maxBlades || !positive(r.Radius) || !positive(r.Size) || !finite(r.Spin) || r.Spin == 0:
				return fail("an orbit rank needs a count from 1 to %d, a radius and size above 0 and a spin other than 0", maxBlades)
			case r.Pattern != "" || r.Every != 0:
				return fail("an orbit rank takes damage, count, radius, size and spin only")
			}
		default:
			return fmt.Errorf("kind %q is not bolt, aura or orbit", w.Kind)
		}
	}
	return nil
}

func finite(v float32) bool { return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0) }

func positive(v float32) bool { return finite(v) && v > 0 }
