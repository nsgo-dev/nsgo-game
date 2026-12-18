package selfhost

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"fmt"
	"io"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/admin"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
	"github.com/nsgo-dev/nsgo-game/pkg/online/servicehealth"
)

// ConfigVersion is the configuration file schema version this package reads and writes.
const ConfigVersion = 1

// DefaultAudience is the token audience the service accepts when Config.Audience is empty. The account service issues tokens for it on request (accounts.Service.RefreshFor), never at sign-in, so the token a player sends a game server cannot submit scores for the player.
const DefaultAudience = "leaderboard"

// MaxSafeScore is the largest score magnitude a board accepts, 2^53-1, so a score survives a JSON number in every client, JavaScript's included.
const MaxSafeScore = 1<<53 - 1

// DefaultProofTTL is how old a game server's score proof may be when the configuration sets no proofTTL.
const DefaultProofTTL = 10 * time.Minute

// MaxKeep is the most earlier periods a resetting board keeps readable.
const MaxKeep = 1000

// Order is the direction a board ranks scores in.
type Order string

// Operator controls how a submission changes the account's score.
type Operator string

const (
	// OperatorBest keeps the better score and is the default.
	OperatorBest Operator = "best"
	// OperatorSet replaces the account's score with the submitted score.
	OperatorSet Operator = "set"
	// OperatorIncrement adds the submitted score to the account's score.
	OperatorIncrement Operator = "increment"
	// OperatorDecrement subtracts the submitted score from the account's score.
	OperatorDecrement Operator = "decrement"
)

// MaxMetadataBytes is the largest metadata payload accepted when a board does
// not set MetadataMaxBytes. A board may lower this limit in its configuration.
const MaxMetadataBytes = 4096

// The orders a board ranks in.
const (
	// Descending ranks the highest score first, as for points.
	Descending Order = "descending"
	// Ascending ranks the lowest score first, as for a race time.
	Ascending Order = "ascending"
)

// Reset is how often a board starts over.
type Reset string

// The reset periods. By default periods are in UTC at midnight ("00:00"); a resetting board may override At and TZ to compute periods on another local wall clock via pkg/online/liveops/schedule.
const (
	// AllTime never resets.
	AllTime Reset = "allTime"
	// Daily starts over every day at the board's At time in TZ (default midnight UTC).
	Daily Reset = "daily"
	// Weekly starts over every week on the board's weekStart day at At in TZ (default midnight UTC on Monday).
	Weekly Reset = "weekly"
	// Monthly starts over on the first day of each calendar month at At in TZ (default midnight UTC).
	Monthly Reset = "monthly"
)

// Validation is how a board checks where a score came from.
type Validation string

// SignedByServer accepts a score only with a proof signed by one of the configuration's serverKeys, which the game server issues for the match result or replay it checked.
const SignedByServer Validation = "signed"

// Config is the leaderboard service's settings, kept in a YAML file:
//
//	version: 1
//	audience: leaderboard
//	proofTTL: 10m
//	boards:
//	  - name: high-score
//	    order: descending
//	    reset: allTime
//	  - name: weekly-sprint
//	    order: ascending
//	    reset: weekly
//	    weekStart: monday
//	    keep: 4
//	    validation: signed
//	    min: 1
//	    max: 3600000
//	serverKeys:
//	  - id: 2317febd373fcbcd
//	    key: hze+0cYruVRddgjkbHzgCeWWJbEsBkn6K8JNHRDf6Wg=
//	allowedOrigins:
//	  - https://play.example.com
//	metrics: 127.0.0.1:9103
//
// An optional admin: block (admin.Config) at the end gives the daemon an admin listener for operators.
//
// Unknown fields, duplicate keys and trailing documents are refused. Optional fields keep what the file says, so a parsed file marshals back to the same fields; Marshal writes them in the order above with 2-space indentation, omitting allowedOrigins when empty and metrics when unset, and a file in that form reads back and writes again byte for byte.
type Config struct {
	// Version is the schema version; it must be ConfigVersion.
	Version int `yaml:"version"`
	// Audience is the token audience Handler accepts, which the account service must list in its audiences; empty means DefaultAudience. It must differ from the audience of the key set, which names the game's servers, and must not be "accounts", the account service's own audience.
	Audience string `yaml:"audience,omitempty"`
	// ProofTTL is how old a game server's score proof may be, from 1s to 24h; zero means DefaultProofTTL.
	ProofTTL Duration `yaml:"proofTTL,omitempty"`
	// Boards are the leaderboards, in the order the service lists them.
	Boards []Board `yaml:"boards"`
	// ServerKeys are the game servers' Ed25519 public keys that sign score proofs. A board with validation: signed needs at least one.
	ServerKeys []authtoken.PublicKey `yaml:"serverKeys,omitempty"`
	// AllowedOrigins lists the web origins ("https://play.example.com") whose pages may call the service from a browser. The handler answers their CORS preflight requests; other origins get no CORS headers, so browsers refuse their requests. Native clients send no origin and need no entry.
	AllowedOrigins []string `yaml:"allowedOrigins,omitempty"`
	// Metrics, when set, is the TCP address the service's daemon (leaderboardd serve) serves GET /healthz, /readyz and /metrics on, such as 127.0.0.1:9101, on a listener of its own apart from the one players reach. The endpoints have no authentication, so keep a non-loopback address such as :9101 on a private network the public proxy does not forward to; the daemon logs a warning for one. Empty serves none of them. Service ignores it: a program that builds its own server mounts a servicehealth.Health itself.
	Metrics string `yaml:"metrics,omitempty"`
	// Admin, when set, gives the daemon an admin listener of its own for operators (package admin); without it the daemon serves no admin route.
	Admin *admin.Config `yaml:"admin,omitempty"`
}

// TokenAudience is the token audience Handler accepts: Audience, or DefaultAudience when it is empty.
func (c Config) TokenAudience() string {
	if c.Audience == "" {
		return DefaultAudience
	}
	return c.Audience
}

// Board declares one leaderboard.
type Board struct {
	// Name is the board's key in URLs and the data directory: 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit.
	Name string `yaml:"name"`
	// Order is the direction scores rank in.
	Order Order `yaml:"order"`
	// Operator controls how submissions update an account. Empty means best; set, increment and decrement require validation: signed.
	Operator Operator `yaml:"operator,omitempty"`
	// MetadataMaxBytes limits the JSON metadata stored with each entry, from 0 to MaxMetadataBytes. Zero uses MaxMetadataBytes.
	MetadataMaxBytes int `yaml:"metadataMaxBytes,omitempty"`
	// Reset is how often the board starts over.
	Reset Reset `yaml:"reset"`
	// WeekStart is the day a weekly board resets on, such as "monday" (the default when empty); only a weekly board may set it.
	WeekStart string `yaml:"weekStart,omitempty"`
	// At is the local wall-clock time of day a resetting board starts over in 24-hour "HH:MM" form (00:00..23:59); empty means "00:00". An all-time board may not set it.
	At string `yaml:"at,omitempty"`
	// TZ is the IANA time zone a resetting board computes its periods in, such as "Asia/Tokyo"; empty means "UTC". An all-time board may not set it.
	TZ string `yaml:"tz,omitempty"`
	// Keep is how many earlier periods of a daily, weekly or monthly board stay readable after it resets, from 1 to MaxKeep; zero means 1. An all-time board may not set it.
	Keep int `yaml:"keep,omitempty"`
	// Validation is "signed" to accept only scores with a game server's proof, or empty to trust the player's client.
	Validation Validation `yaml:"validation,omitempty"`
	// Min is the lowest score accepted; nil means -MaxSafeScore.
	Min *int64 `yaml:"min,omitempty"`
	// Max is the highest score accepted; nil means MaxSafeScore.
	Max *int64 `yaml:"max,omitempty"`
}

func (b Board) metadataLimit() int {
	if b.MetadataMaxBytes == 0 {
		return MaxMetadataBytes
	}
	return b.MetadataMaxBytes
}

func (b Board) applyScore(delta int64, old entry, exists bool) (int64, bool) {
	if !exists || b.Operator == "" || b.Operator == OperatorBest || b.Operator == OperatorSet {
		return delta, false
	}
	if b.Operator == OperatorDecrement {
		if delta > 0 && old.score < -MaxSafeScore+delta {
			return 0, true
		}
		return old.score - delta, false
	}
	if delta > 0 && old.score > MaxSafeScore-delta {
		return 0, true
	}
	return old.score + delta, false
}

func (b Board) replaces(score, subscore int64, old entry) bool {
	if b.Operator != "" && b.Operator != OperatorBest {
		return true
	}
	if score != old.score {
		if b.Order == Ascending {
			return score < old.score
		}
		return score > old.score
	}
	return subscore > old.subscore
}

var weekdays = map[string]time.Weekday{
	"sunday": time.Sunday, "monday": time.Monday, "tuesday": time.Tuesday, "wednesday": time.Wednesday,
	"thursday": time.Thursday, "friday": time.Friday, "saturday": time.Saturday,
}

// keep returns how many earlier periods stay readable.
func (b Board) keep() int {
	if b.Reset == AllTime {
		return 0
	}
	if b.Keep == 0 {
		return 1
	}
	return b.Keep
}

// bounds returns the lowest and highest score the board accepts.
func (b Board) bounds() (lo, hi int64) {
	lo, hi = -MaxSafeScore, MaxSafeScore
	if b.Min != nil {
		lo = *b.Min
	}
	if b.Max != nil {
		hi = *b.Max
	}
	return lo, hi
}

// proofTTL returns how old a proof may be.
func (c Config) proofTTL() time.Duration {
	if c.ProofTTL == 0 {
		return DefaultProofTTL
	}
	return time.Duration(c.ProofTTL)
}

// Board returns the board named name and whether it exists.
func (c Config) Board(name string) (Board, bool) {
	for _, b := range c.Boards {
		if b.Name == name {
			return b, true
		}
	}
	return Board{}, false
}

// Validate checks that c is a complete version 1 configuration.
func (c Config) Validate() error {
	if c.Version != ConfigVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d at the top of the leaderboard server config", ConfigVersion), "selfhost: unsupported config version %d (want %d)", c.Version, ConfigVersion)
	}
	if c.Audience == authtoken.AccountServiceAudience {
		return loaderr.Errorf("audience", fmt.Sprintf("set audience to the name the account service lists in its audiences for this service, such as %q, not %q, which names the account service itself", DefaultAudience, authtoken.AccountServiceAudience), "selfhost: audience %q is reserved for the account service", authtoken.AccountServiceAudience)
	}
	if c.Audience == authtoken.AdminAudience {
		return loaderr.Errorf("audience", fmt.Sprintf("set audience to the name the account service lists in its audiences for this service, such as %q, not %q, which names operator tokens", DefaultAudience, authtoken.AdminAudience), "selfhost: audience %q is reserved for operator tokens", authtoken.AdminAudience)
	}
	if ttl := time.Duration(c.ProofTTL); ttl != 0 && (ttl < time.Second || ttl > 24*time.Hour || ttl%time.Second != 0) {
		return loaderr.Errorf("proofTTL", "set proofTTL to whole seconds from 1s to 24h such as 10m, or omit it for the default", "selfhost: proofTTL %v must be whole seconds from 1s to 24h", ttl)
	}
	if len(c.Boards) == 0 {
		return loaderr.Errorf("boards", "declare at least one board under boards", "selfhost: config has no boards")
	}
	names := make(map[string]bool, len(c.Boards))
	signed := false
	for i, b := range c.Boards {
		bPath := fmt.Sprintf("boards[%d]", i)
		if err := b.validateAt(bPath); err != nil {
			return err
		}
		if names[b.Name] {
			return loaderr.Errorf(bPath+".name", "give each board a unique name", "selfhost: board %q declared twice", b.Name)
		}
		names[b.Name] = true
		signed = signed || b.Validation == SignedByServer
	}
	ids := make(map[string]bool, len(c.ServerKeys))
	for i, k := range c.ServerKeys {
		kPath := fmt.Sprintf("serverKeys[%d]", i)
		pub, err := parsePublicKey(k)
		if err != nil {
			return loaderr.Errorf(kPath+".key", "set key to a 32-byte Ed25519 public key encoded in standard base64", "%s", err.Error())
		}
		if id := authtoken.KeyID(pub); k.ID != id {
			return loaderr.Errorf(kPath+".id", fmt.Sprintf("set id to %q to match the public key", id), "selfhost: server key id %q does not match its key (want %q)", k.ID, id)
		}
		if ids[k.ID] {
			return loaderr.Errorf(kPath+".id", "remove the duplicate server key entry", "selfhost: server key %q listed twice", k.ID)
		}
		ids[k.ID] = true
	}
	if signed && len(c.ServerKeys) == 0 {
		return loaderr.Errorf("serverKeys", "add at least one Ed25519 public key under serverKeys or remove validation: signed from boards", "selfhost: a board validates signed scores but the config has no serverKeys")
	}
	if err := cors.ValidateOrigins(c.AllowedOrigins); err != nil {
		return loaderr.Errorf("allowedOrigins", "set each allowedOrigins entry to an origin such as https://play.example.com with no path, query or fragment", "selfhost: %w", err)
	}
	if c.Metrics != "" {
		if err := servicehealth.CheckAddr(c.Metrics); err != nil {
			return loaderr.Errorf("metrics", "set metrics to a listen address with a port such as 127.0.0.1:9101, or remove it to serve no metrics", "selfhost: metrics: %w", err)
		}
	}
	return c.Admin.Validate("admin")
}

func (b Board) validateAt(bPath string) error {
	if !validName(b.Name) {
		return loaderr.Errorf(bPath+".name", "set name to 1..64 lowercase letters, digits, '.', '_' or '-', starting with a letter or digit", "selfhost: invalid board name %q: want 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit", b.Name)
	}
	switch b.Order {
	case Descending, Ascending:
	default:
		return loaderr.Errorf(bPath+".order", "set order to descending or ascending", "selfhost: board %q: order %q must be descending or ascending", b.Name, b.Order)
	}
	switch b.Reset {
	case AllTime:
		if b.Keep != 0 {
			return loaderr.Errorf(bPath+".keep", "remove keep on an allTime board or change reset to daily or weekly", "selfhost: board %q: an allTime board has no earlier periods to keep", b.Name)
		}
		if b.At != "" {
			return loaderr.Errorf(bPath+".at", "remove at on an allTime board or change reset to daily, weekly or monthly", "selfhost: board %q: an allTime board has no reset time", b.Name)
		}
		if b.TZ != "" {
			return loaderr.Errorf(bPath+".tz", "remove tz on an allTime board or change reset to daily, weekly or monthly", "selfhost: board %q: an allTime board has no reset time zone", b.Name)
		}
	case Daily, Weekly, Monthly:
		if b.Keep < 0 || b.Keep > MaxKeep {
			return loaderr.Errorf(bPath+".keep", fmt.Sprintf("set keep to an integer from 1 to %d or omit it for the default (1)", MaxKeep), "selfhost: board %q: keep %d must be from 1 to %d", b.Name, b.Keep, MaxKeep)
		}
	default:
		return loaderr.Errorf(bPath+".reset", "set reset to allTime, daily, weekly or monthly", "selfhost: board %q: unsupported reset %q", b.Name, b.Reset)
	}
	switch b.Operator {
	case "", OperatorBest, OperatorSet, OperatorIncrement, OperatorDecrement:
	default:
		return loaderr.Errorf(bPath+".operator", "set operator to best, set, increment or decrement", "selfhost: board %q: operator %q is unsupported", b.Name, b.Operator)
	}
	if b.MetadataMaxBytes < 0 || b.MetadataMaxBytes > MaxMetadataBytes {
		return loaderr.Errorf(bPath+".metadataMaxBytes", fmt.Sprintf("set metadataMaxBytes from 0 to %d", MaxMetadataBytes), "selfhost: board %q: metadataMaxBytes %d is outside 0..%d", b.Name, b.MetadataMaxBytes, MaxMetadataBytes)
	}
	if b.Operator != "" && b.Operator != OperatorBest && b.Validation != SignedByServer {
		return loaderr.Errorf(bPath+".validation", "set validation: signed for set, increment and decrement boards", "selfhost: board %q: operator %q requires validation: signed", b.Name, b.Operator)
	}
	if b.WeekStart != "" {
		if b.Reset != Weekly {
			return loaderr.Errorf(bPath+".weekStart", "remove weekStart or set reset: weekly", "selfhost: board %q: only a weekly board has a weekStart", b.Name)
		}
		if _, ok := weekdays[b.WeekStart]; !ok {
			return loaderr.Errorf(bPath+".weekStart", "set weekStart to a lowercase English weekday such as monday", "selfhost: board %q: weekStart %q must be a lowercase English weekday such as monday", b.Name, b.WeekStart)
		}
	}
	if b.Reset != AllTime {
		if err := b.scheduleReset().Validate(); err != nil {
			if le, ok := loaderr.As(err); ok {
				field := bPath
				if le.Field != "" {
					field = bPath + "." + le.Field
				}
				return loaderr.Errorf(field, le.Fix, "selfhost: board %q: %s", b.Name, strings.TrimPrefix(le.Problem, "schedule: "))
			}
			return loaderr.Errorf(bPath, "check reset, weekStart, at and tz on this board", "selfhost: board %q: %v", b.Name, err)
		}
	}
	if b.Validation != "" && b.Validation != SignedByServer {
		return loaderr.Errorf(bPath+".validation", "set validation to signed or omit it", "selfhost: board %q: validation %q must be signed or absent", b.Name, b.Validation)
	}
	if b.Min != nil && (*b.Min < -MaxSafeScore || *b.Min > MaxSafeScore) {
		return loaderr.Errorf(bPath+".min", fmt.Sprintf("set min within [%d, %d]", -int64(MaxSafeScore), int64(MaxSafeScore)), "selfhost: board %q: score bound %d is beyond ±%d", b.Name, *b.Min, int64(MaxSafeScore))
	}
	if b.Max != nil && (*b.Max < -MaxSafeScore || *b.Max > MaxSafeScore) {
		return loaderr.Errorf(bPath+".max", fmt.Sprintf("set max within [%d, %d]", -int64(MaxSafeScore), int64(MaxSafeScore)), "selfhost: board %q: score bound %d is beyond ±%d", b.Name, *b.Max, int64(MaxSafeScore))
	}
	if lo, hi := b.bounds(); lo > hi {
		return loaderr.Errorf(bPath+".min", "set min less than or equal to max", "selfhost: board %q: min %d is above max %d", b.Name, lo, hi)
	}
	return nil
}

// validName reports whether s is a valid board name: 1 to 64 characters of a-z, 0-9, '.', '_' and '-', starting with a letter or digit.
func validName(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case (c == '.' || c == '_' || c == '-') && i > 0:
		default:
			return false
		}
	}
	return true
}

func parsePublicKey(k authtoken.PublicKey) (ed25519.PublicKey, error) {
	raw, err := base64.StdEncoding.Strict().DecodeString(k.Key)
	if err != nil || len(raw) != ed25519.PublicKeySize {
		return nil, fmt.Errorf("selfhost: server key %q is not a base64 Ed25519 public key", k.ID)
	}
	return ed25519.PublicKey(raw), nil
}

// ParseConfig decodes and validates a YAML configuration. Unknown fields, duplicate keys and trailing documents are refused.
func ParseConfig(data []byte) (Config, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Config{}, loaderr.Locate(loaderr.Errorf("", fmt.Sprintf("add a leaderboard server config starting with version: %d", ConfigVersion), "selfhost: empty config"), "", data, "")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var c Config
	if err := dec.Decode(&c); err != nil {
		return Config{}, loaderr.Locate(fmt.Errorf("selfhost: config: %w", err), "", data, "check the YAML syntax and field names in the leaderboard server config")
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Config{}, loaderr.Locate(loaderr.Errorf("", "keep a single YAML document in the leaderboard server config and remove any --- separator", "selfhost: config: unexpected trailing YAML document"), "", data, "")
		}
		return Config{}, loaderr.Locate(fmt.Errorf("selfhost: config: %w", err), "", data, "remove trailing YAML content after the leaderboard server config")
	}
	if len(c.AllowedOrigins) == 0 {
		c.AllowedOrigins = nil
	}
	c.Admin.Normalize()
	if err := c.Validate(); err != nil {
		return Config{}, loaderr.Locate(err, "", data, "")
	}
	return c, nil
}

// Marshal validates c and encodes it as deterministic 2-space YAML.
func (c Config) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(c); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("selfhost: config: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("selfhost: config: %w", err)
	}
	return buf.Bytes(), nil
}

// Duration is a time.Duration written in YAML as Go duration text ("10m", "1h30m").
type Duration time.Duration

// IsZero reports whether d is zero, so an omitted duration stays omitted.
func (d Duration) IsZero() bool { return d == 0 }

// MarshalYAML writes d as its shortest Go duration text: "10m" rather than "10m0s".
func (d Duration) MarshalYAML() (any, error) {
	s := time.Duration(d).String()
	if strings.HasSuffix(s, "m0s") {
		s = s[:len(s)-2]
	}
	if strings.HasSuffix(s, "h0m") {
		s = s[:len(s)-2]
	}
	return s, nil
}

// UnmarshalYAML reads Go duration text.
func (d *Duration) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!str" {
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("line %d: want a duration such as 10m", n.Line),
			Fix:     "write the duration as a Go duration string such as 10m or 1h",
		}
	}
	v, err := time.ParseDuration(n.Value)
	if err != nil {
		return &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Problem: fmt.Sprintf("line %d: %v", n.Line, err),
			Fix:     "write a valid Go duration string such as 10m or 1h30m",
			Err:     err,
		}
	}
	*d = Duration(v)
	return nil
}
