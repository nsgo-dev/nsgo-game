package leaderboard

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/ngio"
	"go.yaml.in/yaml/v3"
)

const (
	// MinVersion is the oldest leaderboard catalog schema version this package reads and writes.
	MinVersion = 1
	// CurrentVersion is the newest leaderboard catalog schema version this package reads and writes. Version 2 adds Steam leaderboard sort, display and upload settings under steam; version 3 adds Epic Online Services configuration under epic; version 4 adds the self-hosted leaderboard board name under selfHost.
	CurrentVersion = 4
)

// MaxIDLength is the longest platform leaderboard ID a catalog accepts, matching Game Center's limit of 100 characters.
const MaxIDLength = 100

// MaxMiniGameKeys is the most mini-game cloud storage keys a catalog may declare, matching WeChat's limit of 128 KV pairs per player.
const MaxMiniGameKeys = 128

// MaxMiniGameKeyLength is the longest mini-game cloud storage key in bytes, matching WeChat's 128-byte key limit.
const MaxMiniGameKeyLength = 128

// MaxMiniGameValueBytes is the maximum byte length of one serialized key-value pair (len(key) + len(value)) in mini-game user cloud storage (1 KiB).
const MaxMiniGameValueBytes = 1024

// Order chooses whether higher or lower scores rank first on a mini-game board.
type Order string

const (
	// OrderDesc ranks higher scores first (for example, points). It is the default when MiniGameBoard.Order is omitted.
	OrderDesc Order = "desc"
	// OrderAsc ranks lower scores first (for example, race times).
	OrderAsc Order = "asc"
)

// MiniGameBoard configures a leaderboard on WeChat and Douyin mini games through the host's user cloud storage and open data context.
type MiniGameBoard struct {
	// Key is the host user cloud storage key (at most MaxMiniGameKeyLength bytes, unique across boards in the catalog).
	Key string `yaml:"key"`
	// Order is the sort order ("desc" or "asc"); empty defaults to OrderDesc.
	Order Order `yaml:"order,omitempty"`
}

// EffectiveOrder returns m.Order, defaulting to OrderDesc when omitted.
func (m MiniGameBoard) EffectiveOrder() Order {
	if m.Order == "" {
		return OrderDesc
	}
	return m.Order
}

// SteamDisplayType selects how Steam displays scores on a Steamworks leaderboard (ELeaderboardDisplayType).
type SteamDisplayType string

const (
	// SteamDisplayNumeric displays scores as plain integers (the default when omitted).
	SteamDisplayNumeric SteamDisplayType = "numeric"
	// SteamDisplaySeconds displays scores as seconds.
	SteamDisplaySeconds SteamDisplayType = "seconds"
	// SteamDisplayMilliseconds displays scores as milliseconds.
	SteamDisplayMilliseconds SteamDisplayType = "milliseconds"
)

// SteamUploadMethod selects how Steam handles a submitted score when the player already has one on the board (ELeaderboardUploadScoreMethod).
type SteamUploadMethod string

const (
	// SteamUploadKeepBest keeps the player's better score according to the board's sort order (the default when omitted).
	SteamUploadKeepBest SteamUploadMethod = "keepBest"
	// SteamUploadForceUpdate always replaces the player's previous score with the newly submitted value.
	SteamUploadForceUpdate SteamUploadMethod = "forceUpdate"
)

// SteamBoard configures a leaderboard on Valve Steamworks.
//
// In YAML, a board with default settings (sort: desc, display: numeric,
// upload: keepBest) may be written as a bare string ("steam: global_high"), or
// in version 2 catalogs as a mapping with name and optional sort, display and
// upload fields.
type SteamBoard struct {
	// Name is the Steamworks leaderboard name (up to MaxIDLength ASCII letters, digits, '.', '_' or '-', unique across boards).
	Name string `yaml:"name"`
	// Sort is the sort order ("desc" or "asc"); omitted defaults to OrderDesc (version 2+).
	Sort Order `yaml:"sort,omitempty"`
	// Display is how Steam formats scores ("numeric", "seconds" or "milliseconds"); omitted defaults to SteamDisplayNumeric (version 2+).
	Display SteamDisplayType `yaml:"display,omitempty"`
	// Upload chooses "keepBest" (default) or "forceUpdate" (version 2+).
	Upload SteamUploadMethod `yaml:"upload,omitempty"`
}

// IsZero reports whether s has no Steamworks leaderboard configuration.
func (s SteamBoard) IsZero() bool {
	return s.Name == "" && s.Sort == "" && s.Display == "" && s.Upload == ""
}

// EffectiveSort returns s.Sort, defaulting to OrderDesc when omitted.
func (s SteamBoard) EffectiveSort() Order {
	if s.Sort == "" {
		return OrderDesc
	}
	return s.Sort
}

// EffectiveDisplay returns s.Display, defaulting to SteamDisplayNumeric when omitted.
func (s SteamBoard) EffectiveDisplay() SteamDisplayType {
	if s.Display == "" {
		return SteamDisplayNumeric
	}
	return s.Display
}

// EffectiveUpload returns s.Upload, defaulting to SteamUploadKeepBest when omitted.
func (s SteamBoard) EffectiveUpload() SteamUploadMethod {
	if s.Upload == "" {
		return SteamUploadKeepBest
	}
	return s.Upload
}

// UnmarshalYAML decodes either a bare leaderboard name string or a strict
// mapping with name and optional sort, display and upload fields.
func (s *SteamBoard) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			*s = SteamBoard{}
			return nil
		}
		var name string
		if err := value.Decode(&name); err != nil {
			return err
		}
		*s = SteamBoard{Name: name}
		return nil
	case yaml.MappingNode:
		var out SteamBoard
		seen := make(map[string]struct{}, len(value.Content)/2)
		for i := 0; i+1 < len(value.Content); i += 2 {
			kNode := value.Content[i]
			vNode := value.Content[i+1]
			key := kNode.Value
			if _, dup := seen[key]; dup {
				return fmt.Errorf("line %d: mapping key %q already defined in steam board", kNode.Line, key)
			}
			seen[key] = struct{}{}
			switch key {
			case "name":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field %s must be a string", vNode.Line, key)
				}
				if err := vNode.Decode(&out.Name); err != nil {
					return err
				}
			case "sort":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field %s must be a string", vNode.Line, key)
				}
				if err := vNode.Decode(&out.Sort); err != nil {
					return err
				}
			case "display":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field %s must be a string", vNode.Line, key)
				}
				if err := vNode.Decode(&out.Display); err != nil {
					return err
				}
			case "upload":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field %s must be a string", vNode.Line, key)
				}
				if err := vNode.Decode(&out.Upload); err != nil {
					return err
				}
			default:
				return fmt.Errorf("line %d: field %s not found in type leaderboard.SteamBoard", kNode.Line, key)
			}
		}
		*s = out
		return nil
	default:
		return fmt.Errorf("line %d: steam must be a string or mapping", value.Line)
	}
}

// MarshalYAML encodes s as a bare string when only Name is set, or as a mapping
// when Sort, Display or Upload is set.
func (s SteamBoard) MarshalYAML() (any, error) {
	if s.Sort == "" && s.Display == "" && s.Upload == "" {
		return s.Name, nil
	}
	type rawSteamBoard SteamBoard
	return rawSteamBoard(s), nil
}

// EpicBoard configures a leaderboard on Epic Online Services (version 3+).
//
// In YAML, a board whose EOS leaderboard ID and backing stat name are identical
// may be written as a bare string ("epic: high_score"), or as a mapping with id
// and optional stat (the EOS stat name ingested by Submit).
type EpicBoard struct {
	// ID is the EOS leaderboard ID configured in the Epic Developer Portal (up to MaxIDLength ASCII letters, digits, '.', '_' or '-', unique across boards).
	ID string `yaml:"id"`
	// Stat is the optional EOS stat name ingested when submitting a score; omitted defaults to ID.
	Stat string `yaml:"stat,omitempty"`
}

// IsZero reports whether e has no Epic Online Services leaderboard configuration.
func (e EpicBoard) IsZero() bool {
	return e.ID == "" && e.Stat == ""
}

// EffectiveStat returns e.Stat, defaulting to e.ID when omitted.
func (e EpicBoard) EffectiveStat() string {
	if e.Stat == "" {
		return e.ID
	}
	return e.Stat
}

// UnmarshalYAML decodes either a bare leaderboard ID string or a strict mapping
// with id and optional stat fields.
func (e *EpicBoard) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.AliasNode && value.Alias != nil {
		value = value.Alias
	}
	switch value.Kind {
	case yaml.ScalarNode:
		if value.Tag == "!!null" {
			*e = EpicBoard{}
			return nil
		}
		var id string
		if err := value.Decode(&id); err != nil {
			return err
		}
		*e = EpicBoard{ID: id}
		return nil
	case yaml.MappingNode:
		var out EpicBoard
		seen := make(map[string]struct{}, len(value.Content)/2)
		for i := 0; i+1 < len(value.Content); i += 2 {
			kNode := value.Content[i]
			vNode := value.Content[i+1]
			key := kNode.Value
			if _, dup := seen[key]; dup {
				return fmt.Errorf("line %d: mapping key %q already defined in epic board", kNode.Line, key)
			}
			seen[key] = struct{}{}
			switch key {
			case "id":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field %s must be a string", vNode.Line, key)
				}
				if err := vNode.Decode(&out.ID); err != nil {
					return err
				}
			case "stat":
				if vNode.Kind != yaml.ScalarNode {
					return fmt.Errorf("line %d: field %s must be a string", vNode.Line, key)
				}
				if err := vNode.Decode(&out.Stat); err != nil {
					return err
				}
			default:
				return fmt.Errorf("line %d: field %s not found in type leaderboard.EpicBoard", kNode.Line, key)
			}
		}
		*e = out
		return nil
	default:
		return fmt.Errorf("line %d: epic must be a string or mapping", value.Line)
	}
}

// MarshalYAML encodes e as a bare string when only ID is set, or as a mapping
// when Stat is set.
func (e EpicBoard) MarshalYAML() (any, error) {
	if e.Stat == "" {
		return e.ID, nil
	}
	type rawEpicBoard EpicBoard
	return rawEpicBoard(e), nil
}

// Catalog is the YAML file that declares a game's leaderboards once: each board's name in the game and its ID or storage entry in every platform game service it is registered with.
//
//	version: 1
//	leaderboards:
//	  - name: high-score
//	    gameCenter: com.example.game.high_score
//	    playGames: CgkIxxxxxxxxxxEAIQAQ
//	    miniGame:
//	      key: best
//	      order: desc
type Catalog struct {
	// Version is the schema version; it must equal CurrentVersion.
	Version int `yaml:"version"`
	// Leaderboards lists the boards in the order the file declares them.
	Leaderboards []Board `yaml:"leaderboards"`
}

// Board declares one leaderboard: the name the game's code uses and its ID or storage config in each platform game service. A board needs at least one platform entry; on a platform whose entry it lacks, Service reports ErrNoPlatformID.
type Board struct {
	// Name is the game's own key for the board, such as "high-score". It is unique within the catalog.
	Name string `yaml:"name"`
	// GameCenter is the leaderboard ID registered in App Store Connect, used on iOS, iPadOS, tvOS and macOS.
	GameCenter string `yaml:"gameCenter,omitempty"`
	// PlayGames is the leaderboard ID the Google Play Console generated, used on Android.
	PlayGames string `yaml:"playGames,omitempty"`
	// Steam configures the Steamworks leaderboard (bare leaderboard name or version 2 mapping with sort, display and upload).
	Steam SteamBoard `yaml:"steam,omitempty"`
	// Epic configures the Epic Online Services leaderboard (version 3+, bare leaderboard ID or mapping with id and stat).
	Epic EpicBoard `yaml:"epic,omitempty"`
	// SelfHost is the board name on a self-hosted leaderboard service (pkg/online/leaderboard/selfhost), used with WithSelfHost (version 4+).
	SelfHost string `yaml:"selfHost,omitempty"`
	// MiniGame configures friend rankings on WeChat and Douyin mini games through the host's cloud storage and open data context.
	MiniGame *MiniGameBoard `yaml:"miniGame,omitempty"`
	// Newgrounds is the positive integer scoreboard ID configured in Newgrounds Project Settings (encoded as a decimal string such as "12345").
	Newgrounds string `yaml:"newgrounds,omitempty"`
}

// ID returns the board's platform ID (or mini-game cloud storage key) for provider, or "" when the board declares none for it.
func (b Board) ID(provider Provider) string {
	switch provider {
	case ProviderGameCenter:
		return b.GameCenter
	case ProviderPlayGames:
		return b.PlayGames
	case ProviderSteam:
		return b.Steam.Name
	case ProviderEpic:
		return b.Epic.ID
	case ProviderSelfHost:
		return b.SelfHost
	case ProviderMiniGame:
		if b.MiniGame != nil {
			return b.MiniGame.Key
		}
	case ProviderNewgrounds:
		return b.Newgrounds
	}
	return ""
}

func cloneBoard(b Board) Board {
	if b.MiniGame != nil {
		mg := *b.MiniGame
		b.MiniGame = &mg
	}
	return b
}

func cloneBoards(src []Board) []Board {
	if src == nil {
		return nil
	}
	out := make([]Board, len(src))
	for i, b := range src {
		out[i] = cloneBoard(b)
	}
	return out
}

// Board returns a copy of the board declared under name and whether it exists.
func (c *Catalog) Board(name string) (Board, bool) {
	if c == nil {
		return Board{}, false
	}
	for _, b := range c.Leaderboards {
		if b.Name == name {
			return cloneBoard(b), true
		}
	}
	return Board{}, false
}

// Parse decodes a YAML leaderboard catalog and validates it. Unknown fields, duplicate keys and trailing YAML documents are refused.
func Parse(data []byte) (*Catalog, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add a leaderboard catalog starting with version: %d and a leaderboards list", CurrentVersion), "leaderboard: empty catalog"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Catalog
	if err := dec.Decode(&c); err != nil {
		return nil, loaderr.Locate(fmt.Errorf("leaderboard: decode: %w", err), "", data, "check the YAML syntax and field names in the leaderboard catalog")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the leaderboard catalog and remove any --- separator", "leaderboard: unexpected trailing YAML document"), "", data, "")
		}
		return nil, loaderr.Locate(fmt.Errorf("leaderboard: decode: %w", err), "", data, "remove trailing YAML content after the leaderboard catalog")
	}
	if err := c.Validate(); err != nil {
		return nil, loaderr.Locate(err, "", data, "")
	}
	return &c, nil
}

// Encode validates c and writes it as deterministic two-space YAML: fields in schema order, boards in declaration order, and absent entries left out, so Parse followed by Encode reproduces a file Encode wrote byte for byte.
func (c *Catalog) Encode() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("leaderboard: encode: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("leaderboard: encode: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks c against the version 1..4 schema: a supported version, at least one board, unique non-empty names without control characters or surrounding whitespace, at least one well-formed platform entry per board, no two boards sharing a Game Center, Play Games, Steam, Epic, self-hosted or mini-game key, valid version 2 Steam sort/display/upload settings, valid version 3 Epic settings, version 4 selfHost board names, and at most MaxMiniGameKeys (128) mini-game keys of at most MaxMiniGameKeyLength (128) bytes each.
func (c *Catalog) Validate() error {
	if c == nil {
		return loaderr.Errorf("", "pass a non-nil *leaderboard.Catalog to Validate", "leaderboard: nil catalog")
	}
	if c.Version < MinVersion || c.Version > CurrentVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version between %d and %d at the top of the leaderboard catalog", MinVersion, CurrentVersion), "leaderboard: unsupported version %d (want %d..%d)", c.Version, MinVersion, CurrentVersion)
	}
	if len(c.Leaderboards) == 0 {
		return loaderr.Errorf("leaderboards", "declare at least one board entry under leaderboards", "leaderboard: catalog declares no leaderboards")
	}
	seen := make(map[string]struct{}, len(c.Leaderboards))
	seenGC := make(map[string]string, len(c.Leaderboards))
	seenPG := make(map[string]string, len(c.Leaderboards))
	seenSteam := make(map[string]string, len(c.Leaderboards))
	seenEpic := make(map[string]string, len(c.Leaderboards))
	seenSelfHost := make(map[string]string, len(c.Leaderboards))
	seenMG := make(map[string]string, len(c.Leaderboards))
	seenNG := make(map[string]string, len(c.Leaderboards))
	for i, b := range c.Leaderboards {
		bPath := fmt.Sprintf("leaderboards[%d]", i)
		if err := validateName(b.Name); err != nil {
			return loaderr.Errorf(bPath+".name", "set name to a non-empty UTF-8 string without control characters or surrounding spaces", "leaderboard: board %d: %w", i, err)
		}
		if _, dup := seen[b.Name]; dup {
			return loaderr.Errorf(bPath+".name", "give each leaderboard a unique name", "leaderboard: duplicate board name %q", b.Name)
		}
		seen[b.Name] = struct{}{}
		if b.GameCenter == "" && b.PlayGames == "" && b.Steam.IsZero() && b.Epic.IsZero() && b.SelfHost == "" && b.MiniGame == nil && b.Newgrounds == "" {
			return loaderr.Errorf(bPath, "set gameCenter, playGames, steam, epic, selfHost, miniGame, newgrounds, or a combination on the leaderboard entry", "leaderboard: board %q declares no platform ID (set gameCenter, playGames, steam, epic, selfHost, miniGame or newgrounds)", b.Name)
		}
		if err := validateID(b.GameCenter); err != nil {
			return loaderr.Errorf(bPath+".gameCenter", fmt.Sprintf("set gameCenter to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q gameCenter: %w", b.Name, err)
		}
		if err := validateID(b.PlayGames); err != nil {
			return loaderr.Errorf(bPath+".playGames", fmt.Sprintf("set playGames to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q playGames: %w", b.Name, err)
		}
		checkID := func(provider, fieldPath string, ids map[string]string, id string) error {
			if id == "" {
				return nil
			}
			if other, dup := ids[id]; dup {
				return loaderr.Errorf(fieldPath, fmt.Sprintf("assign a unique %s ID to each leaderboard", provider), "leaderboard: board %q reuses the %s ID %q of board %q", b.Name, provider, id, other)
			}
			ids[id] = b.Name
			return nil
		}
		if err := checkID("gameCenter", bPath+".gameCenter", seenGC, b.GameCenter); err != nil {
			return err
		}
		if err := checkID("playGames", bPath+".playGames", seenPG, b.PlayGames); err != nil {
			return err
		}
		if !b.Steam.IsZero() {
			if b.Steam.Name == "" {
				return loaderr.Errorf(bPath+".steam.name", fmt.Sprintf("set steam.name to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q steam.name is required", b.Name)
			}
			if err := validateID(b.Steam.Name); err != nil {
				return loaderr.Errorf(bPath+".steam", fmt.Sprintf("set steam to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q steam: %w", b.Name, err)
			}
			if c.Version < 2 && (b.Steam.Sort != "" || b.Steam.Display != "" || b.Steam.Upload != "") {
				return loaderr.Errorf(bPath+".steam", "set version: 2 or later to configure steam sort, display or upload", "leaderboard: board %q: version %d does not support steam sort, display or upload (use version 2 or later)", b.Name, c.Version)
			}
			switch b.Steam.Sort {
			case "", OrderDesc, OrderAsc:
			default:
				return loaderr.Errorf(bPath+".steam.sort", `set steam.sort to "desc" or "asc" (or omit it for "desc")`, "leaderboard: board %q steam.sort %q is invalid (want %q or %q)", b.Name, b.Steam.Sort, OrderDesc, OrderAsc)
			}
			switch b.Steam.Display {
			case "", SteamDisplayNumeric, SteamDisplaySeconds, SteamDisplayMilliseconds:
			default:
				return loaderr.Errorf(bPath+".steam.display", `set steam.display to "numeric", "seconds" or "milliseconds" (or omit it for "numeric")`, "leaderboard: board %q steam.display %q is invalid (want %q, %q or %q)", b.Name, b.Steam.Display, SteamDisplayNumeric, SteamDisplaySeconds, SteamDisplayMilliseconds)
			}
			switch b.Steam.Upload {
			case "", SteamUploadKeepBest, SteamUploadForceUpdate:
			default:
				return loaderr.Errorf(bPath+".steam.upload", `set steam.upload to "keepBest" or "forceUpdate" (or omit it for "keepBest")`, "leaderboard: board %q steam.upload %q is invalid (want %q or %q)", b.Name, b.Steam.Upload, SteamUploadKeepBest, SteamUploadForceUpdate)
			}
			if err := checkID("steam", bPath+".steam", seenSteam, b.Steam.Name); err != nil {
				return err
			}
		}
		if !b.Epic.IsZero() {
			if c.Version < 3 {
				return loaderr.Errorf(bPath+".epic", "set version: 3 or later to configure epic leaderboards", "leaderboard: board %q: version %d does not support epic leaderboards (use version 3 or later)", b.Name, c.Version)
			}
			if b.Epic.ID == "" {
				return loaderr.Errorf(bPath+".epic.id", fmt.Sprintf("set epic.id to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q epic.id is required", b.Name)
			}
			if err := validateID(b.Epic.ID); err != nil {
				return loaderr.Errorf(bPath+".epic", fmt.Sprintf("set epic to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q epic: %w", b.Name, err)
			}
			if b.Epic.Stat != "" {
				if err := validateID(b.Epic.Stat); err != nil {
					return loaderr.Errorf(bPath+".epic.stat", fmt.Sprintf("set epic.stat to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q epic.stat: %w", b.Name, err)
				}
			}
			if err := checkID("epic", bPath+".epic", seenEpic, b.Epic.ID); err != nil {
				return err
			}
		}
		if b.SelfHost != "" {
			if c.Version < 4 {
				return loaderr.Errorf(bPath+".selfHost", "set version: 4 or later to configure selfHost leaderboards", "leaderboard: board %q: version %d does not support selfHost leaderboards (use version 4 or later)", b.Name, c.Version)
			}
			if err := validateID(b.SelfHost); err != nil {
				return loaderr.Errorf(bPath+".selfHost", fmt.Sprintf("set selfHost to up to %d ASCII letters, digits, '.', '_' or '-'", MaxIDLength), "leaderboard: board %q selfHost: %w", b.Name, err)
			}
			if err := checkID("selfHost", bPath+".selfHost", seenSelfHost, b.SelfHost); err != nil {
				return err
			}
		}
		if b.MiniGame != nil {
			if err := validateMiniGameKey(b.MiniGame.Key); err != nil {
				return loaderr.Errorf(bPath+".miniGame.key", fmt.Sprintf("set miniGame.key to a non-empty UTF-8 string of at most %d bytes without control characters or surrounding spaces", MaxMiniGameKeyLength), "leaderboard: board %q miniGame.key: %w", b.Name, err)
			}
			switch b.MiniGame.Order {
			case "", OrderDesc, OrderAsc:
			default:
				return loaderr.Errorf(bPath+".miniGame.order", `set miniGame.order to "desc" or "asc" (or omit it for "desc")`, "leaderboard: board %q miniGame.order %q is invalid (want %q or %q)", b.Name, b.MiniGame.Order, OrderDesc, OrderAsc)
			}
			if other, dup := seenMG[b.MiniGame.Key]; dup {
				return loaderr.Errorf(bPath+".miniGame.key", "assign a unique miniGame.key to each leaderboard", "leaderboard: board %q reuses the miniGame key %q of board %q", b.Name, b.MiniGame.Key, other)
			}
			seenMG[b.MiniGame.Key] = b.Name
			if len(seenMG) > MaxMiniGameKeys {
				return loaderr.Errorf(bPath+".miniGame", fmt.Sprintf("declare at most %d miniGame keys across the catalog", MaxMiniGameKeys), "leaderboard: catalog declares more than %d miniGame keys", MaxMiniGameKeys)
			}
		}
		if b.Newgrounds != "" {
			if _, err := ngio.ParseID(b.Newgrounds); err != nil {
				return loaderr.Errorf(bPath+".newgrounds", `set newgrounds to a positive integer Newgrounds scoreboard ID (such as "12345")`, "leaderboard: board %q newgrounds: %w", b.Name, err)
			}
			if err := checkID("newgrounds", bPath+".newgrounds", seenNG, b.Newgrounds); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateName accepts any non-empty UTF-8 name without control characters or leading or trailing spaces.
func validateName(name string) error {
	if name == "" {
		return errors.New("empty name")
	}
	if !utf8.ValidString(name) {
		return fmt.Errorf("name %q is not valid UTF-8", name)
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return fmt.Errorf("name %q contains a control character", name)
		}
	}
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("name %q has leading or trailing whitespace", name)
	}
	return nil
}

// validateMiniGameKey accepts a non-empty UTF-8 cloud storage key of at most MaxMiniGameKeyLength bytes without control characters or surrounding whitespace.
func validateMiniGameKey(key string) error {
	if key == "" {
		return errors.New("empty key")
	}
	if !utf8.ValidString(key) {
		return fmt.Errorf("key %q is not valid UTF-8", key)
	}
	for _, r := range key {
		if unicode.IsControl(r) {
			return fmt.Errorf("key %q contains a control character", key)
		}
	}
	if strings.TrimSpace(key) != key {
		return fmt.Errorf("key %q has leading or trailing whitespace", key)
	}
	if len(key) > MaxMiniGameKeyLength {
		return fmt.Errorf("key is %d bytes (at most %d)", len(key), MaxMiniGameKeyLength)
	}
	return nil
}

// validateID accepts "" (no ID for that platform) or up to MaxIDLength ASCII letters, digits, '.', '_' and '-', the characters Game Center and Play Games use in leaderboard IDs.
func validateID(id string) error {
	if id == "" {
		return nil
	}
	if len(id) > MaxIDLength {
		return fmt.Errorf("ID is %d characters (at most %d)", len(id), MaxIDLength)
	}
	for i := 0; i < len(id); i++ {
		c := id[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '.', c == '_', c == '-':
		default:
			return fmt.Errorf("ID %q contains %q (want letters, digits, '.', '_' or '-')", id, c)
		}
	}
	return nil
}
