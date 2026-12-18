package inbox

import (
	"bytes"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
)

// CodesVersion is the codes.yaml schema version this package reads and writes.
const CodesVersion = 1

// CodesSchemaURL is the published JSON Schema URL for version 1 codes.yaml files.
const CodesSchemaURL = "https://nsgo.games/schemas/liveops-codes.v1.json"

// Default code generation and rate-limit parameters.
const (
	// DefaultCodeLength is the total number of Crockford Base32 characters in a generated unique code (11 payload characters + 1 GF(32) check digit, formatted as XXXX-XXXX-XXXX).
	DefaultCodeLength = 12
	// MinCodeLength is the shortest generated unique code length (3 payload characters + 1 check digit).
	MinCodeLength = 4
	// MaxCodeLength is the longest generated unique code length.
	MaxCodeLength = 32
	// DefaultRateLimitPerAccount is the default maximum redemption attempts per account per window.
	DefaultRateLimitPerAccount = 5
	// DefaultRateLimitPerIP is the default maximum redemption attempts per client IP per window.
	DefaultRateLimitPerIP = 20
	// DefaultRateLimitWindow is the default rate-limit window duration.
	DefaultRateLimitWindow = time.Minute
)

const (
	fixCodes          = "write codes.yaml starting with version: 1 and a campaigns list"
	fixCodesVersion   = "set version: 1 at the top of codes.yaml"
	fixCodesTimestamp = "write an RFC 3339 timestamp with an explicit time-zone offset such as 2026-12-01T00:00:00Z"
)

// CodeKind distinguishes a shared promo code from generated single-use unique codes.
type CodeKind string

const (
	// CodeKindShared defines a campaign with one well-known promo code string (such as "WELCOME2026").
	CodeKindShared CodeKind = "shared"
	// CodeKindUnique defines a campaign backed by generated single-use Crockford Base32 codes with a check digit.
	CodeKindUnique CodeKind = "unique"
)

// CodesConfig holds versioned redeemable gift and promo code campaigns loaded from codes.yaml.
//
// Unknown fields, duplicate keys and trailing documents are refused. Marshal writes
// canonical 2-space YAML that round-trips byte for byte.
type CodesConfig struct {
	// Version is the schema version; it must equal CodesVersion (1).
	Version int `yaml:"version"`
	// RateLimit optionally overrides the default per-account and per-IP code redemption rate limits.
	RateLimit *CodeRateLimit `yaml:"rateLimit,omitempty"`
	// Campaigns lists code campaigns in declaration order.
	Campaigns []CodeCampaign `yaml:"campaigns,omitempty"`
}

// CodeRateLimit configures per-account and per-IP rate limiting on Redeem.
type CodeRateLimit struct {
	// PerAccount is the maximum redemption attempts per account per Window (DefaultRateLimitPerAccount when 0).
	PerAccount int `yaml:"perAccount,omitempty"`
	// PerIP is the maximum redemption attempts per client IP per Window (DefaultRateLimitPerIP when 0).
	PerIP int `yaml:"perIP,omitempty"`
	// Window is the rate-limit window as a Go duration string such as "1m" (DefaultRateLimitWindow when 0).
	Window time.Duration `yaml:"window,omitempty"`
}

// CodeCampaign declares one redeemable gift or promo code campaign.
type CodeCampaign struct {
	// ID uniquely identifies the campaign (letters, digits, '.', '_' or '-').
	ID string `yaml:"id"`
	// Kind is "shared" (one shared code string) or "unique" (generated single-use Crockford Base32 codes with a check digit).
	Kind CodeKind `yaml:"kind"`
	// Code is the shared promo code string (required for kind: shared, forbidden for kind: unique).
	Code string `yaml:"code,omitempty"`
	// Currencies lists the economy currencies granted on redemption.
	Currencies []economy.Amount `yaml:"currencies,omitempty"`
	// Items lists the economy items granted on redemption.
	Items []economy.Amount `yaml:"items,omitempty"`
	// Start is the inclusive RFC 3339 timestamp with explicit timezone offset when redemption opens.
	Start time.Time `yaml:"start"`
	// End is the exclusive RFC 3339 timestamp with explicit timezone offset when redemption closes; must be after Start.
	End time.Time `yaml:"end"`
	// TotalLimit caps total redemptions across all accounts (0 means unlimited).
	TotalLimit int64 `yaml:"totalLimit,omitempty"`
	// PerAccountLimit caps redemptions per account for this campaign (0 defaults to 1).
	PerAccountLimit int64 `yaml:"perAccountLimit,omitempty"`
	// Disabled prevents any further redemptions for this campaign when true.
	Disabled bool `yaml:"disabled,omitempty"`
}

type codesWire struct {
	Version   int                `yaml:"version"`
	RateLimit *CodeRateLimit     `yaml:"rateLimit,omitempty"`
	Campaigns []codeCampaignWire `yaml:"campaigns,omitempty"`
}

type codeCampaignWire struct {
	ID              string           `yaml:"id"`
	Kind            CodeKind         `yaml:"kind"`
	Code            string           `yaml:"code,omitempty"`
	Currencies      []economy.Amount `yaml:"currencies,omitempty"`
	Items           []economy.Amount `yaml:"items,omitempty"`
	Start           yaml.Node        `yaml:"start"`
	End             yaml.Node        `yaml:"end"`
	TotalLimit      int64            `yaml:"totalLimit,omitempty"`
	PerAccountLimit int64            `yaml:"perAccountLimit,omitempty"`
	Disabled        bool             `yaml:"disabled,omitempty"`
}

// ParseCodes decodes and validates a strict version 1 codes.yaml document.
// Unknown fields, duplicate keys, trailing YAML documents, invalid timestamps, invalid limits
// and duplicate campaign IDs or shared codes are refused with a *loaderr.Error.
func ParseCodes(data []byte) (CodesConfig, error) {
	cfg, err := parseCodes(data)
	if err != nil {
		return CodesConfig{}, loaderr.Locate(err, "", data, fixCodes)
	}
	return cfg, nil
}

func parseCodes(data []byte) (CodesConfig, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return CodesConfig{}, loaderr.Errorf("", fixCodes, "inbox: empty codes.yaml")
	}
	if err := checkDuplicateYAMLKeys(data, "inbox: codes"); err != nil {
		return CodesConfig{}, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var wire codesWire
	if err := dec.Decode(&wire); err != nil {
		return CodesConfig{}, fmt.Errorf("inbox: codes: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return CodesConfig{}, loaderr.Errorf("", "keep a single YAML document in codes.yaml and remove any trailing --- separator", "inbox: codes: unexpected trailing YAML document")
		}
		return CodesConfig{}, fmt.Errorf("inbox: codes: %w", err)
	}
	var campaigns []CodeCampaign
	if len(wire.Campaigns) > 0 {
		campaigns = make([]CodeCampaign, len(wire.Campaigns))
		for i, cw := range wire.Campaigns {
			start, err := parseTimestampNode(cw.Start, loaderr.Path("campaigns", i, "start"), "start", fixCodesTimestamp)
			if err != nil {
				return CodesConfig{}, err
			}
			end, err := parseTimestampNode(cw.End, loaderr.Path("campaigns", i, "end"), "end", fixCodesTimestamp)
			if err != nil {
				return CodesConfig{}, err
			}
			cur := cw.Currencies
			if len(cur) == 0 {
				cur = nil
			}
			it := cw.Items
			if len(it) == 0 {
				it = nil
			}
			campaigns[i] = CodeCampaign{
				ID:              cw.ID,
				Kind:            cw.Kind,
				Code:            cw.Code,
				Currencies:      cur,
				Items:           it,
				Start:           start,
				End:             end,
				TotalLimit:      cw.TotalLimit,
				PerAccountLimit: cw.PerAccountLimit,
				Disabled:        cw.Disabled,
			}
		}
	}
	var rl *CodeRateLimit
	if wire.RateLimit != nil && (wire.RateLimit.PerAccount != 0 || wire.RateLimit.PerIP != 0 || wire.RateLimit.Window != 0) {
		cp := *wire.RateLimit
		rl = &cp
	}
	cfg := CodesConfig{
		Version:   wire.Version,
		RateLimit: rl,
		Campaigns: campaigns,
	}
	if err := cfg.Validate(); err != nil {
		return CodesConfig{}, err
	}
	return cfg, nil
}

// Validate checks that c is a valid version 1 CodesConfig.
func (c CodesConfig) Validate() error {
	if c.Version != CodesVersion {
		return loaderr.Errorf("version", fixCodesVersion, "inbox: unsupported codes version %d (want %d)", c.Version, CodesVersion)
	}
	if c.RateLimit != nil {
		if c.RateLimit.PerAccount < 0 {
			return loaderr.Errorf("rateLimit.perAccount", "set perAccount to 0 (default) or a positive integer", "inbox: rateLimit.perAccount %d must be >= 0", c.RateLimit.PerAccount)
		}
		if c.RateLimit.PerIP < 0 {
			return loaderr.Errorf("rateLimit.perIP", "set perIP to 0 (default) or a positive integer", "inbox: rateLimit.perIP %d must be >= 0", c.RateLimit.PerIP)
		}
		if c.RateLimit.Window < 0 {
			return loaderr.Errorf("rateLimit.window", `set window to a positive duration such as "1m"`, "inbox: rateLimit.window %s must be >= 0", c.RateLimit.Window)
		}
		effAcct, effIP, effWin := c.effectiveRateLimit()
		if effWin/time.Duration(effAcct) <= 0 {
			return loaderr.Errorf("rateLimit.window", "increase window or decrease perAccount", "inbox: rateLimit.window %s too short for perAccount %d", effWin, effAcct)
		}
		if effWin/time.Duration(effIP) <= 0 {
			return loaderr.Errorf("rateLimit.window", "increase window or decrease perIP", "inbox: rateLimit.window %s too short for perIP %d", effWin, effIP)
		}
	}
	seenID := make(map[string]struct{}, len(c.Campaigns))
	seenShared := make(map[string]string, len(c.Campaigns))
	for i, camp := range c.Campaigns {
		prefix := fmt.Sprintf("campaigns[%d]", i)
		if !validID(camp.ID) {
			return loaderr.Errorf(prefix+".id", "give each campaign an ID of 1..64 ASCII letters, digits, '.', '_' or '-'", "inbox: invalid campaign id %q", camp.ID)
		}
		if _, dup := seenID[camp.ID]; dup {
			return loaderr.Errorf(prefix+".id", "give each campaign a unique id", "inbox: duplicate campaign id %q", camp.ID)
		}
		seenID[camp.ID] = struct{}{}

		switch camp.Kind {
		case CodeKindShared:
			norm := normalizeSharedCode(camp.Code)
			if len(norm) < 4 || len(norm) > 64 || hasControlChar(camp.Code) {
				return loaderr.Errorf(prefix+".code", "set code to a 4..64 character shared promo code string", "inbox: campaign %q: invalid shared code %q", camp.ID, camp.Code)
			}
			if other, dup := seenShared[norm]; dup {
				return loaderr.Errorf(prefix+".code", "give each shared campaign a distinct code", "inbox: campaign %q: shared code %q duplicates campaign %q", camp.ID, camp.Code, other)
			}
			seenShared[norm] = camp.ID
		case CodeKindUnique:
			if camp.Code != "" {
				return loaderr.Errorf(prefix+".code", "remove code on a unique campaign; generate unique codes with economyd codes generate", "inbox: campaign %q: unique campaign must not set code", camp.ID)
			}
		default:
			return loaderr.Errorf(prefix+".kind", `set kind to "shared" or "unique"`, "inbox: campaign %q: unsupported kind %q", camp.ID, camp.Kind)
		}

		if len(camp.Currencies) == 0 && len(camp.Items) == 0 {
			return loaderr.Errorf(prefix, "declare at least one reward in currencies or items", "inbox: campaign %q must grant at least one currency or item", camp.ID)
		}
		if err := validateRewardAmounts(prefix+".currencies", camp.Currencies, "currency"); err != nil {
			return err
		}
		if err := validateRewardAmounts(prefix+".items", camp.Items, "item"); err != nil {
			return err
		}
		if camp.Start.IsZero() {
			return loaderr.Errorf(prefix+".start", fixCodesTimestamp, "inbox: campaign %q: start is required", camp.ID)
		}
		if camp.End.IsZero() {
			return loaderr.Errorf(prefix+".end", fixCodesTimestamp, "inbox: campaign %q: end is required", camp.ID)
		}
		if !camp.End.After(camp.Start) {
			return loaderr.Errorf(prefix+".end", "set end strictly after start", "inbox: campaign %q: end (%s) must be after start (%s)", camp.ID, camp.End.Format(time.RFC3339), camp.Start.Format(time.RFC3339))
		}
		if camp.TotalLimit < 0 {
			return loaderr.Errorf(prefix+".totalLimit", "set totalLimit to 0 (unlimited) or a positive integer", "inbox: campaign %q: totalLimit %d must be >= 0", camp.ID, camp.TotalLimit)
		}
		if camp.PerAccountLimit < 0 {
			return loaderr.Errorf(prefix+".perAccountLimit", "set perAccountLimit to 0 (default 1) or a positive integer", "inbox: campaign %q: perAccountLimit %d must be >= 0", camp.ID, camp.PerAccountLimit)
		}
	}
	return nil
}

func (c CodesConfig) effectiveRateLimit() (perAccount, perIP int, window time.Duration) {
	perAccount = DefaultRateLimitPerAccount
	perIP = DefaultRateLimitPerIP
	window = DefaultRateLimitWindow
	if c.RateLimit != nil {
		if c.RateLimit.PerAccount > 0 {
			perAccount = c.RateLimit.PerAccount
		}
		if c.RateLimit.PerIP > 0 {
			perIP = c.RateLimit.PerIP
		}
		if c.RateLimit.Window > 0 {
			window = c.RateLimit.Window
		}
	}
	return perAccount, perIP, window
}

func validateRewardAmounts(basePath string, list []economy.Amount, kind string) error {
	seen := make(map[string]struct{}, len(list))
	for i, a := range list {
		path := fmt.Sprintf("%s[%d]", basePath, i)
		if !validID(a.ID) {
			return loaderr.Errorf(path+".id", fmt.Sprintf("set %s id to a declared economy %s ID", kind, kind), "inbox: invalid %s id %q", kind, a.ID)
		}
		if _, dup := seen[a.ID]; dup {
			return loaderr.Errorf(path+".id", fmt.Sprintf("combine duplicate %s %q into one entry", kind, a.ID), "inbox: duplicate %s %q", kind, a.ID)
		}
		if a.Amount <= 0 {
			return loaderr.Errorf(path+".amount", "set amount to a positive integer", "inbox: %s %q amount %d must be positive", kind, a.ID, a.Amount)
		}
		seen[a.ID] = struct{}{}
	}
	return nil
}

// Marshal validates c and encodes it as deterministic 2-space YAML.
func (c CodesConfig) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	clean := CodesConfig{Version: c.Version}
	if c.RateLimit != nil && (c.RateLimit.PerAccount != 0 || c.RateLimit.PerIP != 0 || c.RateLimit.Window != 0) {
		rl := *c.RateLimit
		clean.RateLimit = &rl
	}
	if len(c.Campaigns) > 0 {
		clean.Campaigns = make([]CodeCampaign, len(c.Campaigns))
		for i, camp := range c.Campaigns {
			cp := camp
			cp.Start = cp.Start.Round(0)
			cp.End = cp.End.Round(0)
			if len(cp.Currencies) == 0 {
				cp.Currencies = nil
			}
			if len(cp.Items) == 0 {
				cp.Items = nil
			}
			clean.Campaigns[i] = cp
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(clean); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("inbox: codes: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("inbox: codes: %w", err)
	}
	return buf.Bytes(), nil
}

// crockfordAlphabet is Douglas Crockford's 32-character Base32 alphabet, omitting I, L, O and U.
const crockfordAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var crockfordDecode = func() [128]int8 {
	var tbl [128]int8
	for i := range tbl {
		tbl[i] = -1
	}
	for i := 0; i < len(crockfordAlphabet); i++ {
		c := crockfordAlphabet[i]
		tbl[c] = int8(i)
		if c >= 'A' && c <= 'Z' {
			tbl[c-'A'+'a'] = int8(i)
		}
	}
	// Crockford lookalike aliases: O -> 0, I/L -> 1.
	tbl['O'], tbl['o'] = 0, 0
	tbl['I'], tbl['i'] = 1, 1
	tbl['L'], tbl['l'] = 1, 1
	return tbl
}()

// gf32Mul multiplies two elements of GF(2^5) modulo the primitive polynomial x^5 + x^2 + 1 (0x25).
func gf32Mul(a, b byte) byte {
	var p byte
	for range 5 {
		if b&1 != 0 {
			p ^= a
		}
		hi := a & 0x10
		a = (a << 1) & 0x1f
		if hi != 0 {
			a ^= 0x05 // x^2 + 1
		}
		b >>= 1
	}
	return p
}

// NormalizeCode strips ASCII whitespace and hyphens, uppercases letters, and applies Crockford Base32 lookalike mapping (O->0, I/L->1).
// It returns "" if any non-separator byte is outside the Crockford Base32 alphabet.
func NormalizeCode(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '-' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		if c >= 128 {
			return ""
		}
		v := crockfordDecode[c]
		if v < 0 {
			return ""
		}
		b.WriteByte(crockfordAlphabet[v])
	}
	return b.String()
}

// normalizeSharedCode canonicalizes a shared promo code by stripping ASCII whitespace and hyphens and uppercasing.
func normalizeSharedCode(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c == '-' || c == ' ' || c == '\t' || c == '\r' || c == '\n' {
			continue
		}
		if c >= 'a' && c <= 'z' {
			c = c - 'a' + 'A'
		}
		b.WriteByte(c)
	}
	return b.String()
}

// FormatCode formats a normalized code into 4-character hyphen-separated groups (such as "4K8M-9P2Q-7X3R").
func FormatCode(code string) string {
	if len(code) <= 4 {
		return code
	}
	var b strings.Builder
	b.Grow(len(code) + len(code)/4)
	for i := 0; i < len(code); i++ {
		if i > 0 && i%4 == 0 {
			b.WriteByte('-')
		}
		b.WriteByte(code[i])
	}
	return b.String()
}

// ComputeCheckDigit computes the GF(32) Reed-Solomon check symbol (within the 32-character Crockford Base32 alphabet) for a non-empty Crockford Base32 payload.
// The check digit detects 100% of single-character substitutions and 100% of adjacent transpositions.
func ComputeCheckDigit(payload string) (byte, bool) {
	norm := NormalizeCode(payload)
	if len(norm) == 0 {
		return 0, false
	}
	var acc byte
	for i := 0; i < len(norm); i++ {
		v := byte(crockfordDecode[norm[i]])
		acc = gf32Mul(acc^v, 2)
	}
	return crockfordAlphabet[acc], true
}

// ValidateCheckDigit reports whether code is a valid Crockford Base32 code whose trailing symbol matches ComputeCheckDigit of its payload.
func ValidateCheckDigit(code string) bool {
	norm := NormalizeCode(code)
	if len(norm) < MinCodeLength || len(norm) > MaxCodeLength {
		return false
	}
	want, ok := ComputeCheckDigit(norm[:len(norm)-1])
	return ok && norm[len(norm)-1] == want
}

// GenerateCodes creates count distinct, cryptographically random Crockford Base32 codes of total length
// (including the trailing GF(32) check digit), formatted in 4-character hyphen-separated groups.
// length defaults to DefaultCodeLength (12) when 0; rng defaults to crypto/rand.Reader when nil.
func GenerateCodes(count int, length int, rng io.Reader) ([]string, error) {
	if count <= 0 {
		return nil, errors.New("inbox: count must be positive")
	}
	if length == 0 {
		length = DefaultCodeLength
	}
	if length < MinCodeLength || length > MaxCodeLength {
		return nil, fmt.Errorf("inbox: code length %d must be in [%d, %d]", length, MinCodeLength, MaxCodeLength)
	}
	if rng == nil {
		rng = rand.Reader
	}
	payloadLen := length - 1
	out := make([]string, 0, count)
	seen := make(map[string]struct{}, count)
	buf := make([]byte, payloadLen)
	payload := make([]byte, payloadLen)
	maxAttempts := count * 8
	for attempts := 0; len(out) < count && attempts < maxAttempts; attempts++ {
		if _, err := io.ReadFull(rng, buf); err != nil {
			return nil, fmt.Errorf("inbox: generate codes: %w", err)
		}
		for i, b := range buf {
			payload[i] = crockfordAlphabet[b&0x1f]
		}
		chk, _ := ComputeCheckDigit(string(payload))
		norm := string(payload) + string(chk)
		if _, dup := seen[norm]; dup {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, FormatCode(norm))
	}
	if len(out) < count {
		return nil, errors.New("inbox: failed to generate requested number of distinct codes")
	}
	return out, nil
}
