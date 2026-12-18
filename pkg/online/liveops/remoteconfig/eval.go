package remoteconfig

import (
	"crypto/sha256"
	"encoding/binary"
	"math"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

// BucketCount is the number of uniform hash buckets (basis points, 0..9999).
const BucketCount = 10000

const bucketDomain = "nsgo-remoteconfig-bucket-v1"

// Bucket deterministically maps (salt, subject) to a uniform integer in
// [0, 10000) using SHA-256 with domain and NUL field separation:
//
//	uint64_be(SHA-256("nsgo-remoteconfig-bucket-v1\x00" || salt || "\x00" || subject)[0:8]) % 10000
//
// The output is identical across platforms, CPU architectures, restarts, and
// server replicas.
func Bucket(salt, subject string) int {
	h := sha256.New()
	h.Write([]byte(bucketDomain))
	h.Write([]byte{0})
	h.Write([]byte(salt))
	h.Write([]byte{0})
	h.Write([]byte(subject))
	var sum [sha256.Size]byte
	h.Sum(sum[:0])
	return int(binary.BigEndian.Uint64(sum[:8]) % BucketCount)
}

// Identity describes the player and client environment evaluated against a Document.
type Identity struct {
	// AccountID is the authenticated player account ID; preferred over InstallID
	// for sticky cross-device bucketing.
	AccountID string `json:"account_id,omitempty"`
	// InstallID is the stable per-install identifier used for bucketing when AccountID is empty.
	InstallID string `json:"install_id,omitempty"`
	// Platform is the client platform identifier (for example "ios", "android", "windows", "macos", "linux", "web").
	Platform string `json:"platform,omitempty"`
	// AppVersion is the client semantic version (for example "1.2.3").
	AppVersion string `json:"app_version,omitempty"`
	// Locale is the player's BCP 47 locale tag (for example "en-US", "ja-JP").
	Locale string `json:"locale,omitempty"`
	// Country is an optional ISO 3166-1 alpha-2 country hint (for example "US", "JP").
	Country string `json:"country,omitempty"`
	// AccountCreated is when the account was first seen or created, used by minAccountAge and maxAccountAge rules.
	AccountCreated time.Time `json:"account_created,omitempty"`
	// Properties holds custom per-account scalar properties (for example from analytics.AccountProfile.Properties).
	Properties map[string]any `json:"properties,omitempty"`
}

// Subject returns the stable bucketing identifier: AccountID when set, otherwise InstallID.
func (id Identity) Subject() string {
	if id.AccountID != "" {
		return id.AccountID
	}
	return id.InstallID
}

// EvalOptions provides evaluation-time inputs shared by client and server.
type EvalOptions struct {
	// Now is the evaluation timestamp; defaults to time.Now().UTC() when zero.
	Now time.Time
	// Schedule optionally resolves experiment event windows declared via Experiment.Event (#1333).
	Schedule *schedule.Schedule
}

// ValueSource describes which precedence layer supplied a key's resolved value.
type ValueSource string

const (
	// SourceDefault indicates the key fell back to its declared default value.
	SourceDefault ValueSource = "default"
	// SourceRule indicates a targeting rule supplied the key's value.
	SourceRule ValueSource = "rule"
	// SourceExperiment indicates an active A/B experiment variant supplied the key's value.
	SourceExperiment ValueSource = "experiment"
)

// ResolvedValue holds one key's resolved typed value and its provenance.
type ResolvedValue struct {
	Type         ValueType   `json:"type"`
	Value        any         `json:"value"`
	Source       ValueSource `json:"source"`
	RuleID       string      `json:"rule_id,omitempty"`
	ExperimentID string      `json:"experiment_id,omitempty"`
	VariantID    string      `json:"variant_id,omitempty"`
}

// Exposure records one active experiment assignment for consent-gated analytics reporting.
type Exposure struct {
	ExperimentID string `json:"experiment_id"`
	VariantID    string `json:"variant_id"`
	Bucket       int    `json:"bucket"`
}

// UpdateInfo reports whether the client's app version falls below Document.MinAppVersion.
type UpdateInfo struct {
	Required   bool   `json:"required"`
	MinVersion string `json:"min_version,omitempty"`
	StoreURL   string `json:"store_url,omitempty"`
}

// Result is the deterministic evaluation of a Document for one Identity.
type Result struct {
	Serial    int64                    `json:"serial,omitempty"`
	Values    map[string]ResolvedValue `json:"values"`
	Exposures []Exposure               `json:"exposures,omitempty"`
	Update    *UpdateInfo              `json:"update,omitempty"`
}

// Lookup returns the resolved value and provenance for key.
func (r *Result) Lookup(key string) (ResolvedValue, bool) {
	if r == nil || r.Values == nil {
		return ResolvedValue{}, false
	}
	v, ok := r.Values[key]
	return v, ok
}

// Bool returns the boolean value for key, or fallback when absent or of another type.
func (r *Result) Bool(key string, fallback bool) bool {
	v, ok := r.Lookup(key)
	if !ok || v.Type != TypeBool {
		return fallback
	}
	b, ok := v.Value.(bool)
	if !ok {
		return fallback
	}
	return b
}

// Int returns the int64 value for key, or fallback when absent or of another type.
func (r *Result) Int(key string, fallback int64) int64 {
	v, ok := r.Lookup(key)
	if !ok || v.Type != TypeInt {
		return fallback
	}
	n, ok := toInt64Exact(v.Value)
	if !ok {
		return fallback
	}
	return n
}

// Float returns the float64 value for key, or fallback when absent or of another type.
func (r *Result) Float(key string, fallback float64) float64 {
	v, ok := r.Lookup(key)
	if !ok || v.Type != TypeFloat {
		return fallback
	}
	f, ok := toFiniteFloat64(v.Value)
	if !ok {
		return fallback
	}
	return f
}

// String returns the string value for key, or fallback when absent or of another type.
func (r *Result) String(key string, fallback string) string {
	v, ok := r.Lookup(key)
	if !ok || v.Type != TypeString {
		return fallback
	}
	s, ok := v.Value.(string)
	if !ok {
		return fallback
	}
	return s
}

// Evaluate resolves every key in d for id at opts.Now in strict precedence order:
//  1. First active experiment (in declaration order) whose assigned variant overrides the key.
//  2. First matching targeting rule (in declaration order) that overrides the key.
//  3. The key's declared default value.
//
// It also records active experiment exposures (including control variants that
// override no keys) and checks MinAppVersion against id.AppVersion and id.Platform.
func (d *Document) Evaluate(id Identity, opts EvalOptions) *Result {
	res := &Result{
		Values: make(map[string]ResolvedValue),
	}
	if d == nil {
		return res
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}

	res.Serial = d.Serial
	res.Update = d.CheckUpdate(id.AppVersion, id.Platform)

	// Layer 3 (lowest precedence): declared key defaults.
	keyTypes := make(map[string]ValueType, len(d.Keys))
	for _, k := range d.Keys {
		keyTypes[k.Name] = k.Type
		norm, err := normalizeTypedValue(k.Type, k.Default)
		if err != nil {
			continue
		}
		res.Values[k.Name] = ResolvedValue{
			Type:   k.Type,
			Value:  norm,
			Source: SourceDefault,
		}
	}

	// Layer 2: first matching rule wins per key.
	ruleApplied := make(map[string]bool, len(d.Keys))
	for _, rule := range d.Rules {
		if !rule.When.Matches(id, now) {
			continue
		}
		for k, rawVal := range rule.Values {
			if ruleApplied[k] {
				continue
			}
			kt, ok := keyTypes[k]
			if !ok {
				continue
			}
			norm, err := normalizeTypedValue(kt, rawVal)
			if err != nil {
				continue
			}
			res.Values[k] = ResolvedValue{
				Type:   kt,
				Value:  norm,
				Source: SourceRule,
				RuleID: rule.ID,
			}
			ruleApplied[k] = true
		}
	}

	// Layer 1 (highest precedence): active experiments, first overriding experiment wins per key.
	var activeEvents map[string]struct{}
	if opts.Schedule != nil {
		evs := opts.Schedule.Active(now)
		if len(evs) > 0 {
			activeEvents = make(map[string]struct{}, len(evs))
			for _, ev := range evs {
				activeEvents[ev.ID] = struct{}{}
			}
		}
	}

	expApplied := make(map[string]bool, len(d.Keys))
	subject := id.Subject()
	for _, exp := range d.Experiments {
		if !experimentActive(exp, now, activeEvents) {
			continue
		}
		if exp.When != nil && !exp.When.Matches(id, now) {
			continue
		}
		if subject == "" {
			continue
		}
		bucket := Bucket(exp.Salt, subject)
		variant, assigned := assignVariant(exp.Variants, bucket)
		if !assigned {
			continue
		}
		res.Exposures = append(res.Exposures, Exposure{
			ExperimentID: exp.ID,
			VariantID:    variant.ID,
			Bucket:       bucket,
		})
		for k, rawVal := range variant.Values {
			if expApplied[k] {
				continue
			}
			kt, ok := keyTypes[k]
			if !ok {
				continue
			}
			norm, err := normalizeTypedValue(kt, rawVal)
			if err != nil {
				continue
			}
			res.Values[k] = ResolvedValue{
				Type:         kt,
				Value:        norm,
				Source:       SourceExperiment,
				ExperimentID: exp.ID,
				VariantID:    variant.ID,
			}
			expApplied[k] = true
		}
	}

	return res
}

// CheckUpdate checks appVersion against d.MinAppVersion (applying any matching
// per-platform override for platform). Returns nil when d has no MinAppVersion.
func (d *Document) CheckUpdate(appVersion, platform string) *UpdateInfo {
	if d == nil || d.MinAppVersion == nil {
		return nil
	}
	minVer := d.MinAppVersion.Version
	storeURL := d.MinAppVersion.StoreURL
	if platform != "" {
		for _, p := range d.MinAppVersion.Platforms {
			if strings.EqualFold(p.Platform, platform) {
				minVer = p.Version
				if p.StoreURL != "" {
					storeURL = p.StoreURL
				}
				break
			}
		}
	}
	info := &UpdateInfo{
		MinVersion: minVer,
		StoreURL:   storeURL,
	}
	if appVersion != "" {
		if cmp, err := CompareVersion(appVersion, minVer); err == nil && cmp < 0 {
			info.Required = true
		}
	}
	return info
}

func experimentActive(exp Experiment, now time.Time, activeEvents map[string]struct{}) bool {
	if exp.Event != "" {
		if len(activeEvents) == 0 {
			return false
		}
		_, ok := activeEvents[exp.Event]
		return ok
	}
	if !exp.Start.IsZero() && now.Before(exp.Start) {
		return false
	}
	if !exp.End.IsZero() && !now.Before(exp.End) {
		return false
	}
	return true
}

func assignVariant(variants []Variant, bucket int) (Variant, bool) {
	if bucket < 0 || bucket >= BucketCount {
		return Variant{}, false
	}
	cursor := 0
	for _, v := range variants {
		if v.Weight <= 0 {
			continue
		}
		cursor += v.Weight
		if bucket < cursor {
			return v, true
		}
	}
	return Variant{}, false
}

// Matches reports whether id satisfies every non-empty predicate in c at now.
func (c Condition) Matches(id Identity, now time.Time) bool {
	if len(c.Platforms) > 0 {
		if id.Platform == "" || !containsFold(c.Platforms, id.Platform) {
			return false
		}
	}
	if c.MinAppVersion != "" || c.MaxAppVersion != "" {
		if id.AppVersion == "" {
			return false
		}
		if c.MinAppVersion != "" {
			cmp, err := CompareVersion(id.AppVersion, c.MinAppVersion)
			if err != nil || cmp < 0 {
				return false
			}
		}
		if c.MaxAppVersion != "" {
			cmp, err := CompareVersion(id.AppVersion, c.MaxAppVersion)
			if err != nil || cmp > 0 {
				return false
			}
		}
	}
	if len(c.Locales) > 0 {
		if id.Locale == "" || !matchesAnyLocale(c.Locales, id.Locale) {
			return false
		}
	}
	if len(c.Countries) > 0 {
		if id.Country == "" || !containsFold(c.Countries, id.Country) {
			return false
		}
	}
	if c.MinAccountAge > 0 || c.MaxAccountAge > 0 {
		if id.AccountCreated.IsZero() {
			return false
		}
		age := now.Sub(id.AccountCreated)
		if age < 0 {
			return false
		}
		if c.MinAccountAge > 0 && age < c.MinAccountAge {
			return false
		}
		if c.MaxAccountAge > 0 && age > c.MaxAccountAge {
			return false
		}
	}
	for _, pc := range c.Properties {
		if !matchProperty(pc, id.Properties) {
			return false
		}
	}
	if c.Percentage != nil {
		subject := id.Subject()
		if subject == "" {
			return false
		}
		b := Bucket(c.Percentage.Salt, subject)
		if b < c.Percentage.Min || b >= c.Percentage.Max {
			return false
		}
	}
	return true
}

func containsFold(list []string, target string) bool {
	for _, item := range list {
		if strings.EqualFold(item, target) {
			return true
		}
	}
	return false
}

func normalizeLocale(s string) string {
	return strings.ToLower(strings.ReplaceAll(strings.TrimSpace(s), "_", "-"))
}

func matchesAnyLocale(allowed []string, actual string) bool {
	act := normalizeLocale(actual)
	if act == "" {
		return false
	}
	for _, ruleLoc := range allowed {
		rl := normalizeLocale(ruleLoc)
		if rl == "" {
			continue
		}
		if act == rl || strings.HasPrefix(act, rl+"-") {
			return true
		}
	}
	return false
}

func matchProperty(pc PropertyCondition, props map[string]any) bool {
	op := pc.Op
	if op == "" {
		op = OpEq
	}
	actual, present := props[pc.Key]
	if !present || actual == nil {
		return false
	}
	if op == OpExists {
		return true
	}
	switch op {
	case OpEq:
		return scalarEqual(actual, pc.Value)
	case OpNeq:
		return !scalarEqual(actual, pc.Value)
	case OpIn:
		list, ok := pc.Value.([]any)
		if !ok {
			return false
		}
		for _, elem := range list {
			if scalarEqual(actual, elem) {
				return true
			}
		}
		return false
	case OpGt, OpGte, OpLt, OpLte:
		af, aok := asFloat64(actual)
		bf, bok := asFloat64(pc.Value)
		if !aok || !bok {
			return false
		}
		switch op {
		case OpGt:
			return af > bf
		case OpGte:
			return af >= bf
		case OpLt:
			return af < bf
		case OpLte:
			return af <= bf
		}
	}
	return false
}

func scalarEqual(a, b any) bool {
	if ai, aok := toInt64Exact(a); aok {
		if bi, bok := toInt64Exact(b); bok {
			return ai == bi
		}
	}
	if af, aok := asFloat64(a); aok {
		if bf, bok := asFloat64(b); bok {
			return !math.IsNaN(af) && !math.IsNaN(bf) && af == bf
		}
		return false
	}
	switch av := a.(type) {
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	default:
		return false
	}
}
