package achievements

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/ngio"
	"go.yaml.in/yaml/v3"
)

const (
	// MinVersion is the oldest achievements file schema version this package reads and writes.
	MinVersion = 1
	// CurrentVersion is the newest achievements file schema version this package reads and writes. Version 2 adds Steam stat and progress threshold configuration under platforms.steam; version 3 adds Epic Online Services configuration under platforms.epic.
	CurrentVersion = 3
	// ProgressVersion is the schema version of the progress document (Progress) this package reads and writes.
	ProgressVersion = 1
)

// MaxSteps is the largest step count a Definition may declare.
const MaxSteps = math.MaxInt32

const (
	maxIDLength         = 128
	maxPlatformIDLength = 255
)

// Service names a platform game service an achievement is reported to.
type Service string

const (
	// GameCenter is Apple's Game Center, reached through GameKit on macOS, iOS and tvOS.
	GameCenter Service = "gameCenter"
	// PlayGames is Google Play Games Services on Android.
	PlayGames Service = "playGames"
	// Steam is Valve Steamworks.
	Steam Service = "steam"
	// Newgrounds is Newgrounds.io medals on the web.
	Newgrounds Service = "newgrounds"
	// Epic is Epic Online Services on the Epic Games Store.
	Epic Service = "epic"
)

// services lists every known Service in a fixed order.
var services = [...]Service{GameCenter, PlayGames, Steam, Newgrounds, Epic}

// Valid reports whether s is a known Service.
func (s Service) Valid() bool { return slices.Contains(services[:], s) }

// Set is the root of a versioned YAML achievements file.
type Set struct {
	// Version is the schema version; it must be between MinVersion (1) and CurrentVersion (3).
	Version int `yaml:"version"`
	// Achievements lists the game's achievements in the order the game presents them.
	Achievements []Definition `yaml:"achievements,omitempty"`
}

// Definition declares one achievement.
type Definition struct {
	// ID is the game-wide identifier game code passes to Tracker: 1 to 128 ASCII letters, digits, '.', '_' or '-'.
	ID string `yaml:"id"`
	// Title is an optional display name for the game's own UI; the platform services show the name configured in their consoles.
	Title string `yaml:"title,omitempty"`
	// Description is an optional explanation for the game's own UI.
	Description string `yaml:"description,omitempty"`
	// Hidden marks an achievement the game's own UI should not reveal before it is unlocked.
	Hidden bool `yaml:"hidden,omitempty"`
	// Steps is the number of steps that complete the achievement, 1 to MaxSteps; 0 (omitted) means 1, a one-shot achievement.
	Steps int `yaml:"steps,omitempty"`
	// Platforms holds the ID each platform service knows the achievement by.
	Platforms Platforms `yaml:"platforms,omitempty"`
}

// TotalSteps returns the steps that complete d: Steps, or 1 when Steps is 0.
func (d Definition) TotalSteps() int {
	if d.Steps <= 0 {
		return 1
	}
	return d.Steps
}

// SteamTarget configures an achievement on Valve Steamworks.
//
// In YAML, a one-shot achievement may be written as a bare string
// (steam: ACH_FIRST_MATCH), or in version 2 files as a mapping with
// achievement, optional stat (the Steamworks INT stat backing a stepped
// achievement), and optional thresholds (step counts at which
// IndicateAchievementProgress displays a progress toast).
type SteamTarget struct {
	// Achievement is the Steamworks achievement API name (such as "ACH_GEMS").
	Achievement string `yaml:"achievement"`
	// Stat is the optional Steamworks INT stat API name linked to a stepped achievement (version 2+).
	Stat string `yaml:"stat,omitempty"`
	// Thresholds are optional strictly increasing step counts in 1..TotalSteps-1 at which IndicateAchievementProgress is called (version 2+).
	Thresholds []int `yaml:"thresholds,omitempty"`
}

// IsZero reports whether t has no Steamworks configuration.
func (t SteamTarget) IsZero() bool {
	return t.Achievement == "" && t.Stat == "" && len(t.Thresholds) == 0
}

// UnmarshalYAML decodes either a bare achievement ID string or a strict mapping
// with achievement, optional stat, and optional thresholds.
func (t *SteamTarget) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			*t = SteamTarget{}
			return nil
		}
		var id string
		if err := value.Decode(&id); err != nil {
			return err
		}
		*t = SteamTarget{Achievement: id}
		return nil
	case yaml.MappingNode:
		var out SteamTarget
		seen := make(map[string]struct{}, len(value.Content)/2)
		for i := 0; i+1 < len(value.Content); i += 2 {
			kNode := value.Content[i]
			vNode := value.Content[i+1]
			key := kNode.Value
			if _, dup := seen[key]; dup {
				return fmt.Errorf("line %d: mapping key %q already defined in steam target", kNode.Line, key)
			}
			seen[key] = struct{}{}
			switch key {
			case "achievement":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field achievement must be a string", vNode.Line)
				}
				if err := vNode.Decode(&out.Achievement); err != nil {
					return err
				}
			case "stat":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field stat must be a string", vNode.Line)
				}
				if err := vNode.Decode(&out.Stat); err != nil {
					return err
				}
			case "thresholds":
				if vNode.Kind != yaml.SequenceNode {
					return fmt.Errorf("line %d: field thresholds must be a list of integers", vNode.Line)
				}
				if err := vNode.Decode(&out.Thresholds); err != nil {
					return err
				}
			default:
				return fmt.Errorf("line %d: field %s not found in type achievements.SteamTarget", kNode.Line, key)
			}
		}
		*t = out
		return nil
	default:
		return fmt.Errorf("line %d: steam must be a string or mapping", value.Line)
	}
}

// MarshalYAML encodes t as a bare string when only Achievement is set, or as a
// mapping when Stat or Thresholds are present.
func (t SteamTarget) MarshalYAML() (any, error) {
	if t.Stat == "" && len(t.Thresholds) == 0 {
		return t.Achievement, nil
	}
	type rawSteamTarget SteamTarget
	return rawSteamTarget(t), nil
}

// EpicTarget configures an achievement on Epic Online Services (version 3+).
//
// In YAML, a one-shot achievement may be written as a bare string
// (epic: ACH_FIRST_MATCH), or as a mapping with achievement and optional stat
// (the EOS stat name ingested for stepped achievement progress).
type EpicTarget struct {
	// Achievement is the EOS achievement ID configured in the Epic Developer Portal.
	Achievement string `yaml:"achievement"`
	// Stat is the optional EOS stat name ingested on progress updates for a stepped achievement.
	Stat string `yaml:"stat,omitempty"`
}

// IsZero reports whether t has no Epic Online Services configuration.
func (t EpicTarget) IsZero() bool {
	return t.Achievement == "" && t.Stat == ""
}

// UnmarshalYAML decodes either a bare achievement ID string or a strict mapping
// with achievement and optional stat.
func (t *EpicTarget) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			*t = EpicTarget{}
			return nil
		}
		var id string
		if err := value.Decode(&id); err != nil {
			return err
		}
		*t = EpicTarget{Achievement: id}
		return nil
	case yaml.MappingNode:
		var out EpicTarget
		seen := make(map[string]struct{}, len(value.Content)/2)
		for i := 0; i+1 < len(value.Content); i += 2 {
			kNode := value.Content[i]
			vNode := value.Content[i+1]
			key := kNode.Value
			if _, dup := seen[key]; dup {
				return fmt.Errorf("line %d: mapping key %q already defined in epic target", kNode.Line, key)
			}
			seen[key] = struct{}{}
			switch key {
			case "achievement":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field achievement must be a string", vNode.Line)
				}
				if err := vNode.Decode(&out.Achievement); err != nil {
					return err
				}
			case "stat":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field stat must be a string", vNode.Line)
				}
				if err := vNode.Decode(&out.Stat); err != nil {
					return err
				}
			default:
				return fmt.Errorf("line %d: field %s not found in type achievements.EpicTarget", kNode.Line, key)
			}
		}
		*t = out
		return nil
	default:
		return fmt.Errorf("line %d: epic must be a string or mapping", value.Line)
	}
}

// MarshalYAML encodes t as a bare string when only Achievement is set, or as a
// mapping when Stat is present.
func (t EpicTarget) MarshalYAML() (any, error) {
	if t.Stat == "" {
		return t.Achievement, nil
	}
	type rawEpicTarget EpicTarget
	return rawEpicTarget(t), nil
}

// Platforms holds an achievement's ID on each platform service. An empty ID means the achievement is not reported to that service.
type Platforms struct {
	// GameCenter is the achievement ID configured in App Store Connect.
	GameCenter string `yaml:"gameCenter,omitempty"`
	// PlayGames is the achievement ID Play Console generated.
	PlayGames string `yaml:"playGames,omitempty"`
	// Steam is the Steamworks achievement configuration (bare API name or version 2 mapping with stat and thresholds).
	Steam SteamTarget `yaml:"steam,omitempty"`
	// Newgrounds is the positive integer medal ID configured in Newgrounds Project Settings (encoded as a decimal string such as "12345").
	Newgrounds string `yaml:"newgrounds,omitempty"`
	// Epic is the Epic Online Services achievement configuration (version 3+, bare ID or mapping with stat).
	Epic EpicTarget `yaml:"epic,omitempty"`
}

// IsZero reports whether p declares no platform service IDs.
func (p Platforms) IsZero() bool {
	return p.GameCenter == "" && p.PlayGames == "" && p.Steam.IsZero() && p.Newgrounds == "" && p.Epic.IsZero()
}

// ID returns the achievement's ID on service s, or "" when it has none there or s is unknown.
func (p Platforms) ID(s Service) string {
	switch s {
	case GameCenter:
		return p.GameCenter
	case PlayGames:
		return p.PlayGames
	case Steam:
		return p.Steam.Achievement
	case Newgrounds:
		return p.Newgrounds
	case Epic:
		return p.Epic.Achievement
	default:
		return ""
	}
}

func cloneDefinition(d Definition) Definition {
	if d.Platforms.Steam.Thresholds != nil {
		d.Platforms.Steam.Thresholds = slices.Clone(d.Platforms.Steam.Thresholds)
	}
	return d
}

// Lookup returns the definition whose ID is id.
func (s *Set) Lookup(id string) (Definition, bool) {
	if s == nil {
		return Definition{}, false
	}
	for _, d := range s.Achievements {
		if d.ID == id {
			return cloneDefinition(d), true
		}
	}
	return Definition{}, false
}

// Clone returns a deep copy of s.
func (s *Set) Clone() *Set {
	if s == nil {
		return nil
	}
	var out []Definition
	if s.Achievements != nil {
		out = make([]Definition, len(s.Achievements))
		for i, d := range s.Achievements {
			out[i] = cloneDefinition(d)
		}
	}
	return &Set{Version: s.Version, Achievements: out}
}

// Parse decodes a YAML achievements file and validates it. Unknown fields and trailing YAML documents are refused.
func Parse(data []byte) (*Set, error) {
	var set Set
	if err := decodeStrict(data, &set, "achievements file"); err != nil {
		return nil, loaderr.Locate(err, "", data, "check the YAML syntax and field names in the achievements file")
	}
	if err := Validate(&set); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &set, nil
}

// Encode validates set and writes it as deterministic 2-space YAML that Parse reads back unchanged.
func Encode(set *Set) ([]byte, error) {
	if err := Validate(set); err != nil {
		return nil, err
	}
	return encode(set)
}

// Validate checks that set follows the version 1..3 schema: known version, valid unique IDs, step counts in range, well-formed platform IDs that no two achievements share on the same service, valid version 2 Steam stat/threshold settings, and valid version 3 Epic Online Services settings.
func Validate(set *Set) error {
	if set == nil {
		return loaderr.Errorf("", "pass a non-nil *achievements.Set to Validate", "achievements: nil achievements file")
	}
	if set.Version < MinVersion || set.Version > CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version between %d and %d at the top of the achievements file", MinVersion, CurrentVersion), "achievements: unsupported version %d (want %d..%d)", set.Version, MinVersion, CurrentVersion)
	}
	ids := make(map[string]struct{}, len(set.Achievements))
	platformIDs := make(map[Service]map[string]string, len(services))
	for i, d := range set.Achievements {
		aPath := fmt.Sprintf("achievements[%d]", i)
		if err := validateID(d.ID); err != nil {
			return loaderr.Errorf(aPath+".id", "set id to 1..128 ASCII letters, digits, '.', '_' or '-'", "achievements: %s: %w", aPath, err)
		}
		where := fmt.Sprintf("achievement %q", d.ID)
		if _, dup := ids[d.ID]; dup {
			return loaderr.Errorf(aPath+".id", "give each achievement a unique id", "achievements: %s is declared more than once", where)
		}
		ids[d.ID] = struct{}{}
		if d.Steps < 0 || d.Steps > MaxSteps {
			return loaderr.Errorf(aPath+".steps", fmt.Sprintf("set steps to an integer between 1 and %d, or omit it for a one-shot achievement", MaxSteps), "achievements: %s: steps %d must be between 1 and %d", where, d.Steps, MaxSteps)
		}
		if !utf8.ValidString(d.Title) {
			return loaderr.Errorf(aPath+".title", "use valid UTF-8 text for title", "achievements: %s: title and description must be valid UTF-8", where)
		}
		if !utf8.ValidString(d.Description) {
			return loaderr.Errorf(aPath+".description", "use valid UTF-8 text for description", "achievements: %s: title and description must be valid UTF-8", where)
		}
		st := d.Platforms.Steam
		if !st.IsZero() {
			if st.Achievement == "" {
				return loaderr.Errorf(aPath+".platforms.steam.achievement", "set platforms.steam.achievement to the Steamworks achievement API name", "achievements: %s: steam.achievement is required when steam.stat or steam.thresholds is set", where)
			}
			if set.Version < 2 && (st.Stat != "" || len(st.Thresholds) > 0) {
				return loaderr.Errorf(aPath+".platforms.steam", "set version: 2 (or 3) to use steam.stat or steam.thresholds", "achievements: %s: version %d does not support steam.stat or steam.thresholds (use version 2 or later)", where, set.Version)
			}
			if st.Stat != "" {
				if err := validatePlatformID(st.Stat); err != nil {
					return loaderr.Errorf(aPath+".platforms.steam.stat", fmt.Sprintf("set platforms.steam.stat to a valid UTF-8 identifier of at most %d bytes without spaces or control characters", maxPlatformIDLength), "achievements: %s: steam stat: %w", where, err)
				}
			}
			if len(st.Thresholds) > 0 {
				total := d.TotalSteps()
				if total <= 1 {
					return loaderr.Errorf(aPath+".platforms.steam.thresholds", "remove steam.thresholds for a single-step achievement or increase steps above 1", "achievements: %s: steam.thresholds requires steps > 1 (got %d)", where, total)
				}
				prev := 0
				for j, th := range st.Thresholds {
					if th <= 0 || th >= total {
						return loaderr.Errorf(fmt.Sprintf("%s.platforms.steam.thresholds[%d]", aPath, j), fmt.Sprintf("set each threshold between 1 and %d", total-1), "achievements: %s: steam threshold %d must be between 1 and %d", where, th, total-1)
					}
					if th <= prev {
						return loaderr.Errorf(fmt.Sprintf("%s.platforms.steam.thresholds[%d]", aPath, j), "list steam.thresholds in strictly increasing order without duplicates", "achievements: %s: steam threshold %d must be greater than previous threshold %d", where, th, prev)
					}
					prev = th
				}
			}
		}
		if d.Platforms.Newgrounds != "" {
			if _, err := ngio.ParseID(d.Platforms.Newgrounds); err != nil {
				return loaderr.Errorf(aPath+".platforms.newgrounds", "set platforms.newgrounds to a positive integer Newgrounds medal ID (such as \"12345\")", "achievements: %s: newgrounds ID: %w", where, err)
			}
		}
		ep := d.Platforms.Epic
		if !ep.IsZero() {
			if set.Version < 3 {
				return loaderr.Errorf(aPath+".platforms.epic", fmt.Sprintf("set version: %d to use platforms.epic", CurrentVersion), "achievements: %s: version %d does not support platforms.epic (use version %d)", where, set.Version, CurrentVersion)
			}
			if ep.Achievement == "" {
				return loaderr.Errorf(aPath+".platforms.epic.achievement", "set platforms.epic.achievement to the EOS achievement ID", "achievements: %s: epic.achievement is required when epic.stat is set", where)
			}
			if ep.Stat != "" {
				if err := validatePlatformID(ep.Stat); err != nil {
					return loaderr.Errorf(aPath+".platforms.epic.stat", fmt.Sprintf("set platforms.epic.stat to a valid UTF-8 identifier of at most %d bytes without spaces or control characters", maxPlatformIDLength), "achievements: %s: epic stat: %w", where, err)
				}
			}
		}
		for _, s := range services {
			pid := d.Platforms.ID(s)
			if pid == "" {
				continue
			}
			pField := aPath + ".platforms." + string(s)
			if err := validatePlatformID(pid); err != nil {
				return loaderr.Errorf(pField, fmt.Sprintf("set %s to a valid UTF-8 identifier of at most %d bytes without spaces or control characters", s, maxPlatformIDLength), "achievements: %s: %s ID: %w", where, s, err)
			}
			seen := platformIDs[s]
			if seen == nil {
				seen = map[string]string{}
				platformIDs[s] = seen
			}
			if other, dup := seen[pid]; dup {
				return loaderr.Errorf(pField, fmt.Sprintf("assign a unique %s ID to each achievement", s), "achievements: %s: %s ID %q is also used by %q", where, s, pid, other)
			}
			seen[pid] = d.ID
		}
	}
	return nil
}

// Progress is the root of a versioned YAML progress document: the steps a player has made and what each service has acknowledged.
type Progress struct {
	// Version is the schema version; it must equal ProgressVersion (1).
	Version int `yaml:"version"`
	// Achievements holds one record per achievement with progress, sorted by ID.
	Achievements []Record `yaml:"achievements,omitempty"`
}

// Record is one achievement's progress.
type Record struct {
	// ID is the achievement's Definition.ID.
	ID string `yaml:"id"`
	// Steps is the number of steps the player has made, 0 to the definition's TotalSteps.
	Steps int `yaml:"steps"`
	// Reported holds, per service, the steps that service last acknowledged; never more than Steps.
	Reported map[Service]int `yaml:"reported,omitempty"`
}

// ParseProgress decodes a YAML progress document and validates it. Unknown fields and trailing YAML documents are refused.
func ParseProgress(data []byte) (*Progress, error) {
	var p Progress
	if err := decodeStrict(data, &p, "progress document"); err != nil {
		return nil, loaderr.Locate(err, "", data, "check the YAML syntax and field names in the achievements progress document")
	}
	if err := ValidateProgress(&p); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &p, nil
}

// EncodeProgress validates p and writes it as deterministic 2-space YAML with records sorted by ID and services in name order, so ParseProgress reads it back unchanged.
func EncodeProgress(p *Progress) ([]byte, error) {
	if err := ValidateProgress(p); err != nil {
		return nil, err
	}
	sorted := p.Achievements
	isSorted := true
	for i := 1; i < len(sorted); i++ {
		if sorted[i-1].ID > sorted[i].ID {
			isSorted = false
			break
		}
	}
	if !isSorted {
		sorted = slices.Clone(p.Achievements)
		sortRecords(sorted)
	}
	if out, ok := tryEncodeProgressFast(p.Version, sorted); ok {
		return out, nil
	}
	doc := Progress{Version: p.Version, Achievements: sorted}
	return encode(&doc)
}

func isSafeYAMLPlainID(s string) bool {
	if len(s) == 0 {
		return false
	}
	c0 := s[0]
	if !((c0 >= 'a' && c0 <= 'z') || (c0 >= 'A' && c0 <= 'Z')) {
		return false
	}
	switch s {
	case "y", "Y", "n", "N",
		"yes", "Yes", "YES", "no", "No", "NO",
		"true", "True", "TRUE", "false", "False", "FALSE",
		"on", "On", "ON", "off", "Off", "OFF",
		"null", "Null", "NULL":
		return false
	}
	return true
}

// knownServicesSorted matches the exact alphabetical order yaml.v3 writes map[Service]int keys.
var knownServicesSorted = [5]Service{
	Epic,
	GameCenter,
	Newgrounds,
	PlayGames,
	Steam,
}

func tryEncodeProgressFast(version int, records []Record) ([]byte, bool) {
	est := 32 + len(records)*48
	for i := range records {
		if !isSafeYAMLPlainID(records[i].ID) {
			return nil, false
		}
		if len(records[i].Reported) > 0 {
			est += 16 + len(records[i].Reported)*20
		}
	}
	buf := make([]byte, 0, est)
	buf = append(buf, "version: "...)
	buf = strconv.AppendInt(buf, int64(version), 10)
	buf = append(buf, '\n')
	if len(records) > 0 {
		buf = append(buf, "achievements:\n"...)
		for i := range records {
			r := &records[i]
			buf = append(buf, "  - id: "...)
			buf = append(buf, r.ID...)
			buf = append(buf, '\n')
			if r.Steps != 0 {
				buf = append(buf, "    steps: "...)
				buf = strconv.AppendInt(buf, int64(r.Steps), 10)
				buf = append(buf, '\n')
			}
			if len(r.Reported) > 0 {
				buf = append(buf, "    reported:\n"...)
				for _, svc := range knownServicesSorted {
					if v, ok := r.Reported[svc]; ok {
						buf = append(buf, "      "...)
						buf = append(buf, string(svc)...)
						buf = append(buf, ": "...)
						buf = strconv.AppendInt(buf, int64(v), 10)
						buf = append(buf, '\n')
					}
				}
			}
		}
	}
	return buf, true
}

// ValidateProgress checks that p follows the version 1 schema: known version, valid unique IDs, non-negative steps, and acknowledged steps for known services between 0 and the record's steps.
func ValidateProgress(p *Progress) error {
	if p == nil {
		return loaderr.Errorf("", "pass a non-nil *achievements.Progress to ValidateProgress", "achievements: nil progress document")
	}
	if p.Version != ProgressVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the progress document", ProgressVersion), "achievements: unsupported progress version %d (want %d)", p.Version, ProgressVersion)
	}
	ids := make(map[string]struct{}, len(p.Achievements))
	for i := range p.Achievements {
		r := &p.Achievements[i]
		if err := validateID(r.ID); err != nil {
			rPath := fmt.Sprintf("achievements[%d]", i)
			return loaderr.Errorf(rPath+".id", "set id to 1..128 ASCII letters, digits, '.', '_' or '-'", "achievements: progress record %d: %w", i, err)
		}
		if _, dup := ids[r.ID]; dup {
			rPath := fmt.Sprintf("achievements[%d]", i)
			return loaderr.Errorf(rPath+".id", "merge duplicate progress records so each achievement id appears once", "achievements: progress for %q is recorded more than once", r.ID)
		}
		ids[r.ID] = struct{}{}
		if r.Steps < 0 || r.Steps > MaxSteps {
			rPath := fmt.Sprintf("achievements[%d]", i)
			return loaderr.Errorf(rPath+".steps", fmt.Sprintf("set steps to an integer between 0 and %d", MaxSteps), "achievements: progress for %q: steps %d must be between 0 and %d", r.ID, r.Steps, MaxSteps)
		}
		if len(r.Reported) > 0 {
			bad := false
			for s, n := range r.Reported {
				if !s.Valid() || n < 0 || n > r.Steps {
					bad = true
					break
				}
			}
			if bad {
				rPath := fmt.Sprintf("achievements[%d]", i)
				svcs := make([]Service, 0, len(r.Reported))
				for s := range r.Reported {
					svcs = append(svcs, s)
				}
				slices.Sort(svcs)
				for _, s := range svcs {
					n := r.Reported[s]
					if !s.Valid() {
						return loaderr.Errorf(rPath+".reported."+string(s), "use gameCenter, playGames, steam, newgrounds or epic as keys under reported", "achievements: progress for %q: unknown service %q", r.ID, s)
					}
					if n < 0 || n > r.Steps {
						return loaderr.Errorf(rPath+".reported."+string(s), fmt.Sprintf("set reported.%s to an integer in [0, %d]", s, r.Steps), "achievements: progress for %q: %s acknowledged %d steps, want 0 to %d", r.ID, s, n, r.Steps)
					}
				}
			}
		}
	}
	return nil
}

func validateID(id string) error {
	if id == "" {
		return errors.New("id is required")
	}
	if len(id) > maxIDLength {
		return fmt.Errorf("id %q is longer than %d bytes", id, maxIDLength)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '.' || c == '_' || c == '-' {
			continue
		}
		return fmt.Errorf("id %q may only hold ASCII letters, digits, '.', '_' and '-'", id)
	}
	return nil
}

func validatePlatformID(id string) error {
	if len(id) > maxPlatformIDLength {
		return fmt.Errorf("%q is longer than %d bytes", id, maxPlatformIDLength)
	}
	if !utf8.ValidString(id) {
		return fmt.Errorf("%q is not valid UTF-8", id)
	}
	for _, r := range id {
		if unicode.IsSpace(r) || unicode.IsControl(r) {
			return fmt.Errorf("%q holds whitespace or control characters", id)
		}
	}
	return nil
}

// decodeStrict decodes exactly one YAML document into out, refusing unknown fields.
func decodeStrict(data []byte, out any, what string) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return fmt.Errorf("achievements: empty %s", what)
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(out); err != nil {
		return fmt.Errorf("achievements: decode %s: %w", what, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("achievements: unexpected trailing YAML document in %s", what)
		}
		return fmt.Errorf("achievements: decode %s: %w", what, err)
	}
	return nil
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("achievements: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("achievements: encode: %w", err)
	}
	return buf.Bytes(), nil
}
