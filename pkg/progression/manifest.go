package progression

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"go.yaml.in/yaml/v3"
)

const (
	// ManifestVersion is the current multi-pack level manifest YAML schema version.
	ManifestVersion = 1

	// SchemaURL is where the JSON Schema of the version 1 level-pack manifest is published.
	SchemaURL = "https://nsgo.games/schemas/progression.v1.json"

	// SchemaComment is the leading YAML comment that points editors at SchemaURL.
	SchemaComment = "# yaml-language-server: $schema=" + SchemaURL

	// PackSchemaURL is where the JSON Schema of the single-pack format (Pack) is published.
	PackSchemaURL = "https://nsgo.games/schemas/progression-pack.v1.json"
)

const fixManifest = "write the progression manifest as version: 1 YAML with at least one pack and unique pack and level IDs"

// MetricDirection selects whether higher or lower metric values earn more stars.
type MetricDirection string

const (
	// HigherIsBetter awards more stars for larger metric values (for example score or moves left).
	HigherIsBetter MetricDirection = "higher"
	// LowerIsBetter awards more stars for smaller metric values (for example moves taken or time elapsed).
	LowerIsBetter MetricDirection = "lower"
)

// Valid reports whether d is empty (defaults to HigherIsBetter), HigherIsBetter, or LowerIsBetter.
func (d MetricDirection) Valid() bool {
	return d == "" || d == HigherIsBetter || d == LowerIsBetter
}

// StarThresholds configures how a named metric maps to 0–3 stars.
type StarThresholds struct {
	// Metric names the score, moves, time, or other value evaluated (such as "score", "moves", or "time").
	Metric string `yaml:"metric" json:"metric" schema:"required"`
	// Direction is "higher" (default when omitted) or "lower".
	Direction MetricDirection `yaml:"direction,omitempty" json:"direction,omitempty" schema:"enum=higher|lower"`
	// One optionally sets the minimum ("higher") or maximum ("lower") value needed for 1 star. When omitted, any completed run earns at least 1 star.
	One *float64 `yaml:"one,omitempty" json:"one,omitempty"`
	// Two is the threshold that earns 2 stars.
	Two float64 `yaml:"two" json:"two" schema:"required"`
	// Three is the threshold that earns 3 stars.
	Three float64 `yaml:"three" json:"three" schema:"required"`
}

// EffectiveDirection returns HigherIsBetter when Direction is empty, otherwise Direction.
func (s StarThresholds) EffectiveDirection() MetricDirection {
	if s.Direction == LowerIsBetter {
		return LowerIsBetter
	}
	return HigherIsBetter
}

// Evaluate returns the stars (0 to 3) earned for value under s.
// NaN always returns 0. When One is nil, any non-NaN value earns at least 1 star.
func (s StarThresholds) Evaluate(value float64) int {
	if math.IsNaN(value) {
		return 0
	}
	if s.EffectiveDirection() == LowerIsBetter {
		switch {
		case value <= s.Three:
			return 3
		case value <= s.Two:
			return 2
		case s.One != nil && value > *s.One:
			return 0
		default:
			return 1
		}
	}
	switch {
	case value >= s.Three:
		return 3
	case value >= s.Two:
		return 2
	case s.One != nil && value < *s.One:
		return 0
	default:
		return 1
	}
}

func (s StarThresholds) validateAt(path string) error {
	if s.Metric == "" || strings.TrimSpace(s.Metric) != s.Metric {
		return loaderr.Errorf(path+".metric", "set metric to a non-empty name without surrounding spaces", "progression: %s has an empty or padded metric %q", path, s.Metric)
	}
	if !s.Direction.Valid() {
		return loaderr.Errorf(path+".direction", `set direction to "higher" or "lower"`, "progression: %s has unknown direction %q", path, s.Direction)
	}
	if s.One != nil && (math.IsNaN(*s.One) || math.IsInf(*s.One, 0)) {
		return loaderr.Errorf(path+".one", "set one to a finite number", "progression: %s.one must be finite", path)
	}
	if math.IsNaN(s.Two) || math.IsInf(s.Two, 0) {
		return loaderr.Errorf(path+".two", "set two to a finite number", "progression: %s.two must be finite", path)
	}
	if math.IsNaN(s.Three) || math.IsInf(s.Three, 0) {
		return loaderr.Errorf(path+".three", "set three to a finite number", "progression: %s.three must be finite", path)
	}
	if s.EffectiveDirection() == LowerIsBetter {
		if s.Three > s.Two {
			return loaderr.Errorf(path+".three", "for lower-is-better, keep three <= two", "progression: %s has three (%g) > two (%g)", path, s.Three, s.Two)
		}
		if s.One != nil && s.Two > *s.One {
			return loaderr.Errorf(path+".two", "for lower-is-better, keep two <= one", "progression: %s has two (%g) > one (%g)", path, s.Two, *s.One)
		}
		return nil
	}
	if s.One != nil && *s.One > s.Two {
		return loaderr.Errorf(path+".one", "for higher-is-better, keep one <= two", "progression: %s has one (%g) > two (%g)", path, *s.One, s.Two)
	}
	if s.Two > s.Three {
		return loaderr.Errorf(path+".two", "for higher-is-better, keep two <= three", "progression: %s has two (%g) > three (%g)", path, s.Two, s.Three)
	}
	return nil
}

// UnlockRule defines the requirements for a pack or level to be unlocked.
// All specified conditions must be satisfied together.
type UnlockRule struct {
	// After lists level or pack IDs that must be won (at least 1 star on each level) before this entry unlocks.
	After []string `yaml:"after,omitempty,flow" json:"after,omitempty"`
	// Stars is the minimum total stars earned across the manifest needed to unlock.
	Stars int `yaml:"stars,omitempty" json:"stars,omitempty" schema:"minimum=0"`
	// Owned names an entitlement or purchase ID that must be present in UnlockContext.Owned.
	Owned string `yaml:"owned,omitempty" json:"owned,omitempty"`
	// From is an optional UTC date ("YYYY-MM-DD") or RFC 3339 timestamp from which this entry unlocks.
	From string `yaml:"from,omitempty" json:"from,omitempty"`
}

// IsZero reports whether r declares no unlock conditions.
func (r UnlockRule) IsZero() bool {
	return len(r.After) == 0 && r.Stars == 0 && r.Owned == "" && r.From == ""
}

// FromTime parses r.From into a UTC instant, returning false when From is empty or invalid.
func (r UnlockRule) FromTime() (time.Time, bool) {
	if r.From == "" {
		return time.Time{}, false
	}
	t, err := parseUnlockFrom(r.From)
	if err != nil {
		return time.Time{}, false
	}
	return t, true
}

func parseUnlockFrom(s string) (time.Time, error) {
	if s == "" || strings.TrimSpace(s) != s {
		return time.Time{}, fmt.Errorf("empty or padded date %q", s)
	}
	if len(s) == len("2006-01-02") {
		t, err := time.Parse("2006-01-02", s)
		if err != nil {
			return time.Time{}, err
		}
		return t.UTC(), nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, err
	}
	return t.UTC(), nil
}

func (r UnlockRule) validateAt(path string) error {
	seenAfter := make(map[string]bool, len(r.After))
	for i, dep := range r.After {
		if dep == "" || strings.TrimSpace(dep) != dep {
			return loaderr.Errorf(fmt.Sprintf("%s.after[%d]", path, i), "reference a non-empty pack or level id without surrounding spaces", "progression: %s.after[%d] has empty or padded id %q", path, i, dep)
		}
		if seenAfter[dep] {
			return loaderr.Errorf(fmt.Sprintf("%s.after[%d]", path, i), "list each dependency id once", "progression: %s.after repeats %q", path, dep)
		}
		seenAfter[dep] = true
	}
	if r.Stars < 0 {
		return loaderr.Errorf(path+".stars", "set stars to 0 or more", "progression: %s.stars %d is negative", path, r.Stars)
	}
	if r.Owned != "" && strings.TrimSpace(r.Owned) != r.Owned {
		return loaderr.Errorf(path+".owned", "remove surrounding spaces from owned entitlement id", "progression: %s.owned %q has surrounding spaces", path, r.Owned)
	}
	if r.From != "" {
		if _, err := parseUnlockFrom(r.From); err != nil {
			return loaderr.Errorf(path+".from", `set from to a UTC date like "2026-12-01" or an RFC 3339 timestamp like "2026-12-01T00:00:00Z"`, "progression: %s.from %q is invalid: %v", path, r.From, err)
		}
	}
	return nil
}

// UnlockContext supplies external runtime state checked by UnlockRule evaluation without reading global clocks or stores.
type UnlockContext struct {
	// Now is the current instant checked against UnlockRule.From. A zero Now keeps time-gated packs and levels locked.
	Now time.Time
	// Owned lists entitlement or purchase IDs owned by the player, checked against UnlockRule.Owned.
	Owned map[string]bool
}

// LevelSpec describes one level in a LevelPack.
type LevelSpec struct {
	// ID uniquely identifies the level across the entire Manifest and keys saved progress.
	ID string `yaml:"id" json:"id" schema:"required"`
	// Name maps locale codes (such as "en", "zh") to localized display titles.
	Name map[string]string `yaml:"name,omitempty" json:"name,omitempty"`
	// NameKey optionally names a localization catalog key when titles live in l10n tables.
	NameKey string `yaml:"nameKey,omitempty" json:"nameKey,omitempty"`
	// File optionally points to the level's data or scene file.
	File string `yaml:"file,omitempty" json:"file,omitempty"`
	// Stars optionally defines named-metric thresholds for awarding 0–3 stars.
	Stars *StarThresholds `yaml:"stars,omitempty" json:"stars,omitempty"`
	// Unlock optionally restricts when the level can be played.
	Unlock *UnlockRule `yaml:"unlock,omitempty" json:"unlock,omitempty"`
}

// LocalizedName picks the best display title for locale from Name, falling back to base language tag, "en", the first sorted locale key, NameKey, and finally ID.
func (l LevelSpec) LocalizedName(locale string) string {
	return pickLocalizedName(l.Name, l.NameKey, l.ID, locale)
}

// StarsFor evaluates value against Stars when defined; without thresholds it returns 1 for any completed run.
func (l LevelSpec) StarsFor(value float64) int {
	if l.Stars == nil {
		return 1
	}
	return l.Stars.Evaluate(value)
}

// LevelPack groups an ordered sequence of levels with pack-level localization and unlock rules.
type LevelPack struct {
	// ID uniquely identifies the pack within the Manifest.
	ID string `yaml:"id" json:"id" schema:"required"`
	// Name maps locale codes (such as "en", "zh") to localized pack titles.
	Name map[string]string `yaml:"name,omitempty" json:"name,omitempty"`
	// NameKey optionally names a localization catalog key when pack titles live in l10n tables.
	NameKey string `yaml:"nameKey,omitempty" json:"nameKey,omitempty"`
	// Unlock optionally restricts when the pack and all levels inside it can be played.
	Unlock *UnlockRule `yaml:"unlock,omitempty" json:"unlock,omitempty"`
	// Levels lists the pack's levels in display/play order.
	Levels []LevelSpec `yaml:"levels" json:"levels" schema:"required,minItems=1"`
}

// LocalizedName picks the best display title for locale from Name, falling back to base language tag, "en", the first sorted locale key, NameKey, and finally ID.
func (p LevelPack) LocalizedName(locale string) string {
	return pickLocalizedName(p.Name, p.NameKey, p.ID, locale)
}

// Level returns the level with the given ID in p, if present.
func (p LevelPack) Level(id string) (LevelSpec, bool) {
	for _, l := range p.Levels {
		if l.ID == id {
			return l, true
		}
	}
	return LevelSpec{}, false
}

// Manifest is a versioned YAML catalog of level packs, star thresholds, and unlock rules.
type Manifest struct {
	// Version is the schema version; it must equal ManifestVersion (1).
	Version int `yaml:"version" json:"version" schema:"required"`
	// Packs lists the game's level packs in display order.
	Packs []LevelPack `yaml:"packs" json:"packs" schema:"required,minItems=1"`
}

// ParseManifest decodes and validates a version 1 progression manifest YAML document.
// Unknown fields, trailing YAML documents, duplicate keys, invalid thresholds, unknown After references, and dependency cycles are refused with a *loaderr.Error.
func ParseManifest(data []byte) (Manifest, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var m Manifest
	if err := dec.Decode(&m); err != nil {
		return Manifest{}, loaderr.Locate(fmt.Errorf("progression: decode manifest: %w", err), "", data, fixManifest)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			err = loaderr.Errorf("", "keep one YAML document in the progression manifest; remove the trailing --- document", "progression: unexpected trailing YAML document")
		}
		return Manifest{}, loaderr.Locate(err, "", data, fixManifest)
	}
	if err := m.Validate(); err != nil {
		return Manifest{}, loaderr.Locate(err, "", data, fixManifest)
	}
	return normalizeManifest(m), nil
}

// EncodeManifest validates m and writes its deterministic 2-space YAML representation.
func EncodeManifest(m Manifest) ([]byte, error) {
	if err := m.Validate(); err != nil {
		return nil, err
	}
	clean := normalizeManifest(m)
	var b bytes.Buffer
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(clean); err != nil {
		_ = enc.Close()
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// Validate checks m against the version 1 schema and returns a *loaderr.Error naming the first offending field.
func (m Manifest) Validate() error {
	if m.Version != ManifestVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d", ManifestVersion), "progression: unsupported manifest version %d", m.Version)
	}
	if len(m.Packs) == 0 {
		return loaderr.Errorf("packs", "list at least one level pack", "progression: manifest has no packs")
	}
	ids := make(map[string]bool)
	for pi, p := range m.Packs {
		ppath := fmt.Sprintf("packs[%d]", pi)
		if p.ID == "" || strings.TrimSpace(p.ID) != p.ID {
			return loaderr.Errorf(ppath+".id", "give the pack a non-empty id without surrounding spaces", "progression: pack %d has an empty or padded id %q", pi, p.ID)
		}
		if ids[p.ID] {
			return loaderr.Errorf(ppath+".id", "give each pack and level a unique id", "progression: duplicate id %q", p.ID)
		}
		ids[p.ID] = true
		if err := validateNameMap(p.Name, ppath+".name"); err != nil {
			return err
		}
		if p.NameKey != "" && strings.TrimSpace(p.NameKey) != p.NameKey {
			return loaderr.Errorf(ppath+".nameKey", "remove surrounding spaces from nameKey", "progression: pack %q nameKey %q has surrounding spaces", p.ID, p.NameKey)
		}
		if p.Unlock != nil {
			if err := p.Unlock.validateAt(ppath + ".unlock"); err != nil {
				return err
			}
		}
		if len(p.Levels) == 0 {
			return loaderr.Errorf(ppath+".levels", "list at least one level in the pack", "progression: pack %q has no levels", p.ID)
		}
		for li, l := range p.Levels {
			lpath := fmt.Sprintf("%s.levels[%d]", ppath, li)
			if l.ID == "" || strings.TrimSpace(l.ID) != l.ID {
				return loaderr.Errorf(lpath+".id", "give the level a non-empty id without surrounding spaces", "progression: level %d in pack %q has an empty or padded id %q", li, p.ID, l.ID)
			}
			if ids[l.ID] {
				return loaderr.Errorf(lpath+".id", "give each pack and level a unique id", "progression: duplicate id %q", l.ID)
			}
			ids[l.ID] = true
			if err := validateNameMap(l.Name, lpath+".name"); err != nil {
				return err
			}
			if l.NameKey != "" && strings.TrimSpace(l.NameKey) != l.NameKey {
				return loaderr.Errorf(lpath+".nameKey", "remove surrounding spaces from nameKey", "progression: level %q nameKey %q has surrounding spaces", l.ID, l.NameKey)
			}
			if l.File != "" && strings.TrimSpace(l.File) != l.File {
				return loaderr.Errorf(lpath+".file", "remove surrounding spaces from file", "progression: level %q file %q has surrounding spaces", l.ID, l.File)
			}
			if l.Stars != nil {
				if err := l.Stars.validateAt(lpath + ".stars"); err != nil {
					return err
				}
			}
			if l.Unlock != nil {
				if err := l.Unlock.validateAt(lpath + ".unlock"); err != nil {
					return err
				}
			}
		}
	}

	// Verify every After reference exists and build dependency graph to reject cycles.
	deps := make(map[string][]string, len(ids))
	for pi, p := range m.Packs {
		ppath := fmt.Sprintf("packs[%d]", pi)
		if p.Unlock != nil {
			for ai, dep := range p.Unlock.After {
				if !ids[dep] {
					return loaderr.Errorf(fmt.Sprintf("%s.unlock.after[%d]", ppath, ai), "reference an existing pack or level id", "progression: pack %q unlock.after references unknown id %q", p.ID, dep)
				}
				deps[p.ID] = append(deps[p.ID], dep)
			}
		}
		for li, l := range p.Levels {
			lpath := fmt.Sprintf("%s.levels[%d]", ppath, li)
			deps[l.ID] = append(deps[l.ID], p.ID)
			if l.Unlock != nil {
				for ai, dep := range l.Unlock.After {
					if !ids[dep] {
						return loaderr.Errorf(fmt.Sprintf("%s.unlock.after[%d]", lpath, ai), "reference an existing pack or level id", "progression: level %q unlock.after references unknown id %q", l.ID, dep)
					}
					deps[l.ID] = append(deps[l.ID], dep)
				}
			}
		}
	}

	// Standard 3-state DFS (0 unvisited, 1 visiting, 2 done) in deterministic manifest order.
	state := make(map[string]uint8, len(ids))
	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			return loaderr.Errorf("packs", "remove the circular unlock.after dependency", "progression: unlock dependency cycle involving %q", id)
		case 2:
			return nil
		}
		state[id] = 1
		for _, dep := range deps[id] {
			if err := visit(dep); err != nil {
				return err
			}
		}
		state[id] = 2
		return nil
	}
	for _, p := range m.Packs {
		if err := visit(p.ID); err != nil {
			return err
		}
		for _, l := range p.Levels {
			if err := visit(l.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// Pack returns the pack with the given ID, if present.
func (m Manifest) Pack(id string) (LevelPack, bool) {
	for _, p := range m.Packs {
		if p.ID == id {
			return p, true
		}
	}
	return LevelPack{}, false
}

// Level returns the containing pack and level spec for id, if present.
func (m Manifest) Level(id string) (LevelPack, LevelSpec, bool) {
	for _, p := range m.Packs {
		for _, l := range p.Levels {
			if l.ID == id {
				return p, l, true
			}
		}
	}
	return LevelPack{}, LevelSpec{}, false
}

// AllLevels returns all levels across all packs in manifest order.
func (m Manifest) AllLevels() []LevelSpec {
	total := 0
	for _, p := range m.Packs {
		total += len(p.Levels)
	}
	out := make([]LevelSpec, 0, total)
	for _, p := range m.Packs {
		out = append(out, p.Levels...)
	}
	return out
}

// EvaluateStars computes the stars (0 to 3) for value on levelID, returning false if levelID is unknown.
func (m Manifest) EvaluateStars(levelID string, value float64) (int, bool) {
	_, l, ok := m.Level(levelID)
	if !ok {
		return 0, false
	}
	return l.StarsFor(value), true
}

// Clone returns a deep copy of m.
func (m Manifest) Clone() Manifest {
	return normalizeManifest(m)
}

func validateNameMap(name map[string]string, path string) error {
	if len(name) == 0 {
		return nil
	}
	keys := make([]string, 0, len(name))
	for k := range name {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		if k == "" || strings.TrimSpace(k) != k {
			return loaderr.Errorf(path, "use non-empty locale keys without surrounding spaces", "progression: %s has an empty or padded locale key %q", path, k)
		}
		if strings.TrimSpace(name[k]) == "" {
			return loaderr.Errorf(path+"."+k, "give the locale a non-empty name", "progression: %s.%s is empty", path, k)
		}
	}
	return nil
}

func pickLocalizedName(names map[string]string, nameKey, id, locale string) string {
	if len(names) > 0 {
		if locale != "" {
			if v, ok := names[locale]; ok && v != "" {
				return v
			}
			if base, _, ok := strings.Cut(locale, "-"); ok && base != "" {
				if v, ok := names[base]; ok && v != "" {
					return v
				}
			}
			if base, _, ok := strings.Cut(locale, "_"); ok && base != "" {
				if v, ok := names[base]; ok && v != "" {
					return v
				}
			}
		}
		if v, ok := names["en"]; ok && v != "" {
			return v
		}
		keys := make([]string, 0, len(names))
		for k := range names {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if names[k] != "" {
				return names[k]
			}
		}
	}
	if nameKey != "" {
		return nameKey
	}
	return id
}

func normalizeManifest(m Manifest) Manifest {
	out := Manifest{
		Version: m.Version,
		Packs:   make([]LevelPack, len(m.Packs)),
	}
	for pi, p := range m.Packs {
		np := LevelPack{
			ID:      p.ID,
			Name:    cloneStringMap(p.Name),
			NameKey: p.NameKey,
			Unlock:  cloneUnlockRule(p.Unlock),
			Levels:  make([]LevelSpec, len(p.Levels)),
		}
		for li, l := range p.Levels {
			nl := LevelSpec{
				ID:      l.ID,
				Name:    cloneStringMap(l.Name),
				NameKey: l.NameKey,
				File:    l.File,
				Stars:   cloneStarThresholds(l.Stars),
				Unlock:  cloneUnlockRule(l.Unlock),
			}
			np.Levels[li] = nl
		}
		out.Packs[pi] = np
	}
	return out
}

func cloneStringMap(m map[string]string) map[string]string {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func cloneStarThresholds(s *StarThresholds) *StarThresholds {
	if s == nil {
		return nil
	}
	cp := *s
	if s.One != nil {
		v := *s.One
		cp.One = &v
	}
	return &cp
}

func cloneUnlockRule(u *UnlockRule) *UnlockRule {
	if u == nil || u.IsZero() {
		return nil
	}
	cp := *u
	if len(u.After) > 0 {
		cp.After = slices.Clone(u.After)
	}
	return &cp
}
