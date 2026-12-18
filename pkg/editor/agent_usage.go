package editor

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

const (
	// UsageFileVersion is the YAML schema version of usage.yaml files.
	UsageFileVersion = 1

	// UsageFileName is the project-local, git-ignored path where agent usage totals, turn records,
	// and per-model price overrides are persisted.
	UsageFileName = ".nsgo/usage.yaml"

	// UsageSchemaURL is where the JSON Schema of version 1 usage.yaml files is published.
	UsageSchemaURL = "https://nsgo.games/schemas/usage.v1.json"

	// UsageSchemaComment is the first line EncodeUsageFile writes so editors and AI tools validate usage.yaml.
	UsageSchemaComment = "# yaml-language-server: $schema=" + UsageSchemaURL

	maxUsageFileBytes        = 4 << 20
	maxUsageTurns            = 256
	largeRequestTokenWarning = 32000
)

// ModelPrice holds the estimated price in US dollars per one million tokens for one model ID.
type ModelPrice struct {
	// InputPerMTok is the USD price per 1,000,000 uncached input tokens.
	InputPerMTok float64 `yaml:"inputPerMTok"`
	// CachedInputPerMTok is the USD price per 1,000,000 prompt-cache read input tokens.
	CachedInputPerMTok float64 `yaml:"cachedInputPerMTok,omitempty"`
	// OutputPerMTok is the USD price per 1,000,000 output tokens.
	OutputPerMTok float64 `yaml:"outputPerMTok"`
}

func addNonNegInt(a, b int) int {
	if a < 0 {
		a = 0
	}
	if b < 0 {
		b = 0
	}
	if a > math.MaxInt-b {
		return math.MaxInt
	}
	return a + b
}

func normUSD(v float64) float64 {
	if v == 0 {
		return 0
	}
	return v
}

// EstimateCost computes the estimated USD cost for the given token counts under p.
func (p ModelPrice) EstimateCost(input, cached, output int) float64 {
	if !validUSD(p.InputPerMTok) || !validUSD(p.CachedInputPerMTok) || !validUSD(p.OutputPerMTok) {
		return 0
	}
	in := float64(max(input, 0))
	ca := float64(max(cached, 0))
	out := float64(max(output, 0))
	cost := (in*p.InputPerMTok + ca*p.CachedInputPerMTok + out*p.OutputPerMTok) / 1_000_000.0
	if !validUSD(cost) {
		return 0
	}
	return roundUSD(cost)
}

// UsageTotals holds aggregated request, token, and estimated USD cost totals for one thread or scope.
type UsageTotals struct {
	// Requests is the number of agent requests recorded in this scope.
	Requests int `yaml:"requests,omitempty"`
	// InputTokens is the number of uncached input tokens.
	InputTokens int `yaml:"inputTokens,omitempty"`
	// CachedInputTokens is the number of prompt-cache read input tokens.
	CachedInputTokens int `yaml:"cachedInputTokens,omitempty"`
	// OutputTokens is the number of output tokens.
	OutputTokens int `yaml:"outputTokens,omitempty"`
	// EstimatedCostUSD is the estimated spend in US dollars.
	EstimatedCostUSD float64 `yaml:"estimatedCostUSD,omitempty"`
}

// TotalTokens returns the sum of uncached input, cached input, and output tokens.
func (u UsageTotals) TotalTokens() int {
	return addNonNegInt(addNonNegInt(u.InputTokens, u.CachedInputTokens), u.OutputTokens)
}

func (u UsageTotals) isZero() bool {
	return u.Requests == 0 && u.InputTokens == 0 && u.CachedInputTokens == 0 && u.OutputTokens == 0 && u.EstimatedCostUSD == 0
}

// WeeklyUsageRecord tracks agent request, token, and estimated spend totals for one UTC week starting on Monday.
type WeeklyUsageRecord struct {
	// WeekStart is the UTC Monday date (YYYY-MM-DD) for this week's counters.
	WeekStart string `yaml:"weekStart,omitempty"`
	// Requests is the number of agent requests (interactive and automation) made during WeekStart's week.
	Requests int `yaml:"requests,omitempty"`
	// InputTokens is the number of uncached input tokens during WeekStart's week.
	InputTokens int `yaml:"inputTokens,omitempty"`
	// CachedInputTokens is the number of prompt-cache read input tokens during WeekStart's week.
	CachedInputTokens int `yaml:"cachedInputTokens,omitempty"`
	// OutputTokens is the number of output tokens during WeekStart's week.
	OutputTokens int `yaml:"outputTokens,omitempty"`
	// EstimatedCostUSD is the estimated spend in US dollars during WeekStart's week.
	EstimatedCostUSD float64 `yaml:"estimatedCostUSD,omitempty"`
}

// TotalTokens returns the sum of uncached input, cached input, and output tokens for the week.
func (w WeeklyUsageRecord) TotalTokens() int {
	return addNonNegInt(addNonNegInt(w.InputTokens, w.CachedInputTokens), w.OutputTokens)
}

func (w WeeklyUsageRecord) isZero() bool {
	return w.WeekStart == "" && w.Requests == 0 && w.InputTokens == 0 && w.CachedInputTokens == 0 && w.OutputTokens == 0 && w.EstimatedCostUSD == 0
}

// AutomationUsageRecord tracks token, spend, daily run, and cap-queued totals for one automation rule ID.
type AutomationUsageRecord struct {
	// Requests is the total number of runs started by this automation.
	Requests int `yaml:"requests,omitempty"`
	// InputTokens is the total number of uncached input tokens used by this automation.
	InputTokens int `yaml:"inputTokens,omitempty"`
	// CachedInputTokens is the total number of prompt-cache read input tokens used by this automation.
	CachedInputTokens int `yaml:"cachedInputTokens,omitempty"`
	// OutputTokens is the total number of output tokens used by this automation.
	OutputTokens int `yaml:"outputTokens,omitempty"`
	// EstimatedCostUSD is the estimated spend in US dollars for this automation.
	EstimatedCostUSD float64 `yaml:"estimatedCostUSD,omitempty"`
	// TodayDate is the calendar date (YYYY-MM-DD) corresponding to TodayRuns.
	TodayDate string `yaml:"todayDate,omitempty"`
	// TodayRuns is how many times this automation ran on TodayDate.
	TodayRuns int `yaml:"todayRuns,omitempty"`
	// QueuedByCap is how many times this automation was queued instead of run because a spend, weekly, or daily cap was reached.
	QueuedByCap int `yaml:"queuedByCap,omitempty"`
}

// TotalTokens returns the sum of uncached input, cached input, and output tokens for this automation.
func (a AutomationUsageRecord) TotalTokens() int {
	return addNonNegInt(addNonNegInt(a.InputTokens, a.CachedInputTokens), a.OutputTokens)
}

func (a AutomationUsageRecord) isZero() bool {
	return a.Requests == 0 && a.InputTokens == 0 && a.CachedInputTokens == 0 && a.OutputTokens == 0 &&
		a.EstimatedCostUSD == 0 && a.TodayDate == "" && a.TodayRuns == 0 && a.QueuedByCap == 0
}

// TurnUsageRecord records token counts and estimated cost for one completed or in-progress agent turn.
type TurnUsageRecord struct {
	// ID is the unique turn identifier (for example "turn-1" or "auto-turn-3").
	ID string `yaml:"id" schema:"required"`
	// ThreadID is the thread this turn belongs to, when applicable.
	ThreadID string `yaml:"threadId,omitempty"`
	// AutomationID is the automation rule ID that triggered this turn, when applicable.
	AutomationID string `yaml:"automationId,omitempty"`
	// Model is the model ID that served this turn, when known.
	Model string `yaml:"model,omitempty"`
	// InputTokens is the total uncached input tokens across every iteration of this turn.
	InputTokens int `yaml:"inputTokens,omitempty"`
	// CachedInputTokens is the total prompt-cache read input tokens across every iteration of this turn.
	CachedInputTokens int `yaml:"cachedInputTokens,omitempty"`
	// OutputTokens is the total output tokens across every iteration of this turn.
	OutputTokens int `yaml:"outputTokens,omitempty"`
	// EstimatedCostUSD is the total estimated or provider-reported cost in US dollars for this turn.
	EstimatedCostUSD float64 `yaml:"estimatedCostUSD,omitempty"`
	// RecordedAt is the RFC 3339 UTC timestamp when this turn record was created.
	RecordedAt string `yaml:"recordedAt,omitempty"`
}

// TotalTokens returns the sum of uncached input, cached input, and output tokens for this turn.
func (t TurnUsageRecord) TotalTokens() int {
	return addNonNegInt(addNonNegInt(t.InputTokens, t.CachedInputTokens), t.OutputTokens)
}

// UsageFile is the plain-text YAML format persisted in usage.yaml (.nsgo/usage.yaml in a project).
// A file looks like this:
//
//	# yaml-language-server: $schema=https://nsgo.games/schemas/usage.v1.json
//	version: 1
//	prices:
//	  claude-sonnet-4-6:
//	    inputPerMTok: 3
//	    cachedInputPerMTok: 0.3
//	    outputPerMTok: 15
//	week:
//	  weekStart: "2026-11-23"
//	  requests: 4
//	  inputTokens: 12000
//	  cachedInputTokens: 36000
//	  outputTokens: 2400
//	  estimatedCostUSD: 0.0828
//
// ParseUsageFile decodes it strictly and EncodeUsageFile writes it back in canonical form,
// so a file EncodeUsageFile wrote survives a load and save byte for byte.
type UsageFile struct {
	// Version is the schema version; it must equal UsageFileVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Prices maps model IDs to user-editable USD per-million-token pricing entries.
	Prices map[string]ModelPrice `yaml:"prices,omitempty"`
	// Week records the current UTC week's aggregated request, token, and estimated spend totals.
	Week *WeeklyUsageRecord `yaml:"week,omitempty"`
	// Threads maps thread IDs to per-thread accumulated token and spend totals.
	Threads map[string]UsageTotals `yaml:"threads,omitempty"`
	// Automations maps automation rule IDs to per-automation token, spend, daily run, and cap-queued totals.
	Automations map[string]AutomationUsageRecord `yaml:"automations,omitempty"`
	// Turns lists recent per-turn token and estimated cost records in chronological order.
	Turns []TurnUsageRecord `yaml:"turns,omitempty"`
}

// DefaultModelPrices returns the built-in USD per-million-token reference price table for common models.
// Authors can override or add entries in usage.yaml (or Settings › Usage and privacy).
func DefaultModelPrices() map[string]ModelPrice {
	return map[string]ModelPrice{
		"claude-3-5-haiku":  {InputPerMTok: 0.80, CachedInputPerMTok: 0.08, OutputPerMTok: 4.00},
		"claude-3-5-sonnet": {InputPerMTok: 3.00, CachedInputPerMTok: 0.30, OutputPerMTok: 15.00},
		"claude-haiku-4-5":  {InputPerMTok: 1.00, CachedInputPerMTok: 0.10, OutputPerMTok: 5.00},
		"claude-opus-4-6":   {InputPerMTok: 15.00, CachedInputPerMTok: 1.50, OutputPerMTok: 75.00},
		"claude-sonnet-4-5": {InputPerMTok: 3.00, CachedInputPerMTok: 0.30, OutputPerMTok: 15.00},
		"claude-sonnet-4-6": {InputPerMTok: 3.00, CachedInputPerMTok: 0.30, OutputPerMTok: 15.00},
		"gpt-4o":            {InputPerMTok: 2.50, CachedInputPerMTok: 1.25, OutputPerMTok: 10.00},
		"gpt-4o-mini":       {InputPerMTok: 0.15, CachedInputPerMTok: 0.075, OutputPerMTok: 0.60},
		"gpt-5":             {InputPerMTok: 1.25, CachedInputPerMTok: 0.125, OutputPerMTok: 10.00},
		"gpt-5-mini":        {InputPerMTok: 0.25, CachedInputPerMTok: 0.025, OutputPerMTok: 2.00},
		"o3-mini":           {InputPerMTok: 1.10, CachedInputPerMTok: 0.55, OutputPerMTok: 4.40},
	}
}

func roundUSD(v float64) float64 {
	if !validUSD(v) || v == 0 {
		return 0
	}
	r := math.Round(v*1_000_000) / 1_000_000
	if r == 0 {
		return 0
	}
	return r
}

func lookupPriceInTable(table map[string]ModelPrice, model string) (ModelPrice, bool) {
	if len(table) == 0 {
		return ModelPrice{}, false
	}
	norm := strings.ToLower(strings.TrimSpace(model))
	if norm == "" {
		return ModelPrice{}, false
	}
	if p, ok := table[norm]; ok {
		return p, true
	}
	// Exact case-insensitive match first.
	for k, p := range table {
		if strings.ToLower(strings.TrimSpace(k)) == norm {
			return p, true
		}
	}
	// Longest prefix match for dated model IDs (e.g. claude-sonnet-4-6-20260101 -> claude-sonnet-4-6).
	bestLen := 0
	var best ModelPrice
	for _, k := range slices.Sorted(maps.Keys(table)) {
		lk := strings.ToLower(strings.TrimSpace(k))
		if lk != "" && strings.HasPrefix(norm, lk) && len(lk) > bestLen {
			nextIdx := len(lk)
			if nextIdx == len(norm) || norm[nextIdx] == '-' || norm[nextIdx] == '@' || norm[nextIdx] == ':' {
				bestLen = len(lk)
				best = table[k]
			}
		}
	}
	if bestLen > 0 {
		return best, true
	}
	return ModelPrice{}, false
}

// ParseUsageFile strictly decodes a version 1 usage.yaml document, refusing unknown fields,
// trailing documents, YAML anchors/aliases/merge keys, duplicate keys, and invalid values.
// Errors are *loaderr.Error values carrying the line, column, field path, and fix.
func ParseUsageFile(data []byte) (*UsageFile, error) {
	f, err := parseUsageFile(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, "check usage.yaml against the version 1 schema and remove unknown fields")
	}
	return f, nil
}

func parseUsageFile(data []byte) (*UsageFile, error) {
	if len(data) > maxUsageFileBytes {
		return nil, loaderr.Errorf("", "keep usage.yaml under 4 MiB", "editor: usage.yaml exceeds maximum size (%d bytes)", maxUsageFileBytes)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, loaderr.Errorf("version", "set version: 1 in usage.yaml", "editor: usage.yaml is empty")
	}
	var f UsageFile
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&f); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, loaderr.Errorf("version", "set version: 1 in usage.yaml", "editor: usage.yaml is empty")
		}
		return nil, fmt.Errorf("editor: decode usage.yaml: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		if err == nil {
			return nil, loaderr.Errorf("", "keep a single YAML document in usage.yaml", "editor: unexpected extra YAML document in usage.yaml")
		}
		return nil, fmt.Errorf("editor: decode usage.yaml: %w", err)
	}
	if err := validateUsageFile(&f); err != nil {
		return nil, err
	}
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("editor: decode usage.yaml: %w", err)
	}
	if err := checkPlainAutomationsNode(&root, f.Version); err != nil {
		return nil, err
	}
	return cloneUsageFile(&f), nil
}

func validateUsageFile(f *UsageFile) error {
	if f == nil {
		return loaderr.Errorf("version", "set version: 1 in usage.yaml", "editor: nil usage file")
	}
	if f.Version != UsageFileVersion {
		return loaderr.Errorf("version", fmt.Sprintf("set version: %d in usage.yaml", UsageFileVersion), "editor: unsupported usage.yaml version %d", f.Version)
	}
	for _, modelID := range slices.Sorted(maps.Keys(f.Prices)) {
		if strings.TrimSpace(modelID) == "" || hasControlChars(modelID) {
			return loaderr.Errorf("prices", "use non-empty model IDs without control characters", "editor: invalid model ID %q in usage.yaml prices", modelID)
		}
		p := f.Prices[modelID]
		prefix := "prices." + modelID
		if !validUSD(p.InputPerMTok) {
			return loaderr.Errorf(prefix+".inputPerMTok", "use a finite non-negative USD rate per 1M tokens", "editor: invalid %s.inputPerMTok %v", prefix, p.InputPerMTok)
		}
		if !validUSD(p.CachedInputPerMTok) {
			return loaderr.Errorf(prefix+".cachedInputPerMTok", "use a finite non-negative USD rate per 1M tokens", "editor: invalid %s.cachedInputPerMTok %v", prefix, p.CachedInputPerMTok)
		}
		if !validUSD(p.OutputPerMTok) {
			return loaderr.Errorf(prefix+".outputPerMTok", "use a finite non-negative USD rate per 1M tokens", "editor: invalid %s.outputPerMTok %v", prefix, p.OutputPerMTok)
		}
	}
	if f.Week != nil {
		if f.Week.WeekStart != "" {
			if _, err := time.Parse("2006-01-02", f.Week.WeekStart); err != nil {
				return loaderr.Errorf("week.weekStart", "write weekStart as YYYY-MM-DD", "editor: invalid week.weekStart %q", f.Week.WeekStart)
			}
		}
		if err := validateUsageCounts("week", f.Week.Requests, f.Week.InputTokens, f.Week.CachedInputTokens, f.Week.OutputTokens, f.Week.EstimatedCostUSD); err != nil {
			return err
		}
	}
	for _, tid := range slices.Sorted(maps.Keys(f.Threads)) {
		if strings.TrimSpace(tid) == "" || hasControlChars(tid) {
			return loaderr.Errorf("threads", "use non-empty thread IDs without control characters", "editor: invalid thread ID %q", tid)
		}
		u := f.Threads[tid]
		if err := validateUsageCounts("threads."+tid, u.Requests, u.InputTokens, u.CachedInputTokens, u.OutputTokens, u.EstimatedCostUSD); err != nil {
			return err
		}
	}
	for _, aid := range slices.Sorted(maps.Keys(f.Automations)) {
		if strings.TrimSpace(aid) == "" || hasControlChars(aid) {
			return loaderr.Errorf("automations", "use non-empty automation IDs without control characters", "editor: invalid automation ID %q", aid)
		}
		a := f.Automations[aid]
		prefix := "automations." + aid
		if err := validateUsageCounts(prefix, a.Requests, a.InputTokens, a.CachedInputTokens, a.OutputTokens, a.EstimatedCostUSD); err != nil {
			return err
		}
		if a.TodayDate != "" {
			if _, err := time.Parse("2006-01-02", a.TodayDate); err != nil {
				return loaderr.Errorf(prefix+".todayDate", "write todayDate as YYYY-MM-DD", "editor: invalid %s.todayDate %q", prefix, a.TodayDate)
			}
		}
		if a.TodayRuns < 0 {
			return loaderr.Errorf(prefix+".todayRuns", "use a non-negative run count", "editor: negative %s.todayRuns %d", prefix, a.TodayRuns)
		}
		if a.QueuedByCap < 0 {
			return loaderr.Errorf(prefix+".queuedByCap", "use a non-negative queued count", "editor: negative %s.queuedByCap %d", prefix, a.QueuedByCap)
		}
	}
	seenTurns := make(map[string]struct{}, len(f.Turns))
	for i, tr := range f.Turns {
		prefix := fmt.Sprintf("turns[%d]", i)
		if strings.TrimSpace(tr.ID) == "" || hasControlChars(tr.ID) {
			return loaderr.Errorf(prefix+".id", "set a non-empty turn ID without control characters", "editor: invalid %s.id %q", prefix, tr.ID)
		}
		if _, dup := seenTurns[tr.ID]; dup {
			return loaderr.Errorf(prefix+".id", "remove duplicate turn IDs in usage.yaml", "editor: duplicate turn ID %q in usage.yaml", tr.ID)
		}
		seenTurns[tr.ID] = struct{}{}
		if hasControlChars(tr.ThreadID) || hasControlChars(tr.AutomationID) || hasControlChars(tr.Model) {
			return loaderr.Errorf(prefix, "remove control characters from turn metadata", "editor: invalid metadata in %s", prefix)
		}
		if err := validateUsageCounts(prefix, 0, tr.InputTokens, tr.CachedInputTokens, tr.OutputTokens, tr.EstimatedCostUSD); err != nil {
			return err
		}
		if tr.RecordedAt != "" {
			if _, err := time.Parse(time.RFC3339, tr.RecordedAt); err != nil {
				return loaderr.Errorf(prefix+".recordedAt", "write recordedAt as RFC 3339 UTC timestamp", "editor: invalid %s.recordedAt %q", prefix, tr.RecordedAt)
			}
		}
	}
	return nil
}

func validateUsageCounts(prefix string, reqs, inTok, cachedTok, outTok int, cost float64) error {
	if reqs < 0 {
		return loaderr.Errorf(prefix+".requests", "use a non-negative request count", "editor: negative %s.requests %d", prefix, reqs)
	}
	if inTok < 0 {
		return loaderr.Errorf(prefix+".inputTokens", "use a non-negative token count", "editor: negative %s.inputTokens %d", prefix, inTok)
	}
	if cachedTok < 0 {
		return loaderr.Errorf(prefix+".cachedInputTokens", "use a non-negative token count", "editor: negative %s.cachedInputTokens %d", prefix, cachedTok)
	}
	if outTok < 0 {
		return loaderr.Errorf(prefix+".outputTokens", "use a non-negative token count", "editor: negative %s.outputTokens %d", prefix, outTok)
	}
	if !validUSD(cost) {
		return loaderr.Errorf(prefix+".estimatedCostUSD", "use a finite non-negative USD amount", "editor: invalid %s.estimatedCostUSD %v", prefix, cost)
	}
	return nil
}

func cloneUsageFile(f *UsageFile) *UsageFile {
	if f == nil {
		return &UsageFile{Version: UsageFileVersion}
	}
	out := &UsageFile{
		Version: f.Version,
	}
	if out.Version == 0 {
		out.Version = UsageFileVersion
	}
	if len(f.Prices) > 0 {
		out.Prices = make(map[string]ModelPrice, len(f.Prices))
		for k, v := range f.Prices {
			out.Prices[k] = ModelPrice{
				InputPerMTok:       normUSD(v.InputPerMTok),
				CachedInputPerMTok: normUSD(v.CachedInputPerMTok),
				OutputPerMTok:      normUSD(v.OutputPerMTok),
			}
		}
	}
	if f.Week != nil && !f.Week.isZero() {
		w := *f.Week
		w.EstimatedCostUSD = normUSD(w.EstimatedCostUSD)
		out.Week = &w
	}
	if len(f.Threads) > 0 {
		threads := make(map[string]UsageTotals, len(f.Threads))
		for k, v := range f.Threads {
			if !v.isZero() {
				v.EstimatedCostUSD = normUSD(v.EstimatedCostUSD)
				threads[k] = v
			}
		}
		if len(threads) > 0 {
			out.Threads = threads
		}
	}
	if len(f.Automations) > 0 {
		autos := make(map[string]AutomationUsageRecord, len(f.Automations))
		for k, v := range f.Automations {
			if !v.isZero() {
				v.EstimatedCostUSD = normUSD(v.EstimatedCostUSD)
				autos[k] = v
			}
		}
		if len(autos) > 0 {
			out.Automations = autos
		}
	}
	if len(f.Turns) > 0 {
		out.Turns = slices.Clone(f.Turns)
		for i := range out.Turns {
			out.Turns[i].EstimatedCostUSD = normUSD(out.Turns[i].EstimatedCostUSD)
		}
	}
	return out
}

// EncodeUsageFile encodes f as deterministic, canonical version 1 YAML prefixed with UsageSchemaComment.
func EncodeUsageFile(f *UsageFile) ([]byte, error) {
	if err := validateUsageFile(f); err != nil {
		return nil, err
	}
	norm := cloneUsageFile(f)
	var buf bytes.Buffer
	buf.WriteString(UsageSchemaComment)
	buf.WriteByte('\n')
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(norm); err != nil {
		return nil, fmt.Errorf("editor: encode usage.yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("editor: encode usage.yaml: %w", err)
	}
	return buf.Bytes(), nil
}

// LoadUsageFile reads and validates a usage.yaml file from disk.
func LoadUsageFile(path string) (*UsageFile, error) {
	fh, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = fh.Close() }()
	data, err := io.ReadAll(io.LimitReader(fh, maxUsageFileBytes+1))
	if err != nil {
		return nil, err
	}
	f, err := ParseUsageFile(data)
	if err != nil {
		return nil, loaderr.WithFile(err, path)
	}
	return f, nil
}

// SaveUsageFile writes f atomically in canonical YAML form to path.
func SaveUsageFile(path string, f *UsageFile) error {
	data, err := EncodeUsageFile(f)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(path, data)
}

// --- Runtime usage ledger on Editor ---

type usageRuntimeState struct {
	mu      sync.RWMutex
	saveMu  sync.Mutex
	capMu   sync.Mutex
	file    *UsageFile
	loadErr error
	rev     uint64
}

func (u *usageRuntimeState) ensureLocked() *UsageFile {
	if u.file == nil {
		u.file = &UsageFile{Version: UsageFileVersion}
	}
	return u.file
}

func (e *Editor) usageRev() uint64 {
	if e == nil {
		return 0
	}
	e.usage.mu.RLock()
	rev := e.usage.rev
	e.usage.mu.RUnlock()
	return rev
}

// UsageFilePath returns the resolved path where usage.yaml is loaded and persisted, or "" when neither
// UsagePath, an open project, nor SettingsPath is configured.
func (e *Editor) UsageFilePath() string {
	if e == nil {
		return ""
	}
	if strings.TrimSpace(e.UsagePath) != "" {
		if strings.IndexByte(e.UsagePath, 0) >= 0 {
			return ""
		}
		return filepath.Clean(e.UsagePath)
	}
	if root := e.agentProjectRoot(); root != "" {
		return filepath.Join(root, filepath.FromSlash(UsageFileName))
	}
	if strings.TrimSpace(e.SettingsPath) != "" {
		if strings.IndexByte(e.SettingsPath, 0) >= 0 {
			return ""
		}
		return filepath.Join(filepath.Dir(e.SettingsPath), "usage.yaml")
	}
	return ""
}

func (e *Editor) resetUsageForProject() {
	if e == nil {
		return
	}
	e.usage.mu.Lock()
	e.usage.file = &UsageFile{Version: UsageFileVersion}
	e.usage.loadErr = nil
	e.usage.rev++
	e.usage.mu.Unlock()
}

func (e *Editor) loadUsageForProject() {
	if e == nil {
		return
	}
	e.resetUsageForProject()
	p := e.UsageFilePath()
	if p == "" {
		return
	}
	f, err := LoadUsageFile(p)
	e.usage.mu.Lock()
	switch {
	case err == nil:
		e.usage.file = f
		e.usage.loadErr = nil
	case errors.Is(err, fs.ErrNotExist):
		e.usage.file = &UsageFile{Version: UsageFileVersion}
		e.usage.loadErr = nil
	default:
		e.usage.file = &UsageFile{Version: UsageFileVersion}
		e.usage.loadErr = err
	}
	e.usage.rev++
	e.usage.mu.Unlock()
}

// LoadUsage loads usage.yaml from path and sets Editor.UsagePath to path.
// If path does not exist yet, an empty usage ledger is initialized without error.
// Refused when invoked by an agent (ErrAgentSettingsYouOnly).
func (e *Editor) LoadUsage(path string) error {
	if e == nil {
		return nil
	}
	if e.AgentMutating() || e.AgentActorActive() {
		return ErrAgentSettingsYouOnly
	}
	if strings.IndexByte(path, 0) >= 0 {
		return loaderr.Errorf("usagePath", "remove NUL bytes from usage.yaml path", "editor: invalid usage.yaml path")
	}
	e.UsagePath = path
	f, err := LoadUsageFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		e.usage.mu.Lock()
		e.usage.file = &UsageFile{Version: UsageFileVersion}
		e.usage.loadErr = nil
		e.usage.rev++
		e.usage.mu.Unlock()
		e.notify()
		return nil
	}
	if err != nil {
		return err
	}
	e.usage.mu.Lock()
	e.usage.file = f
	e.usage.loadErr = nil
	e.usage.rev++
	e.usage.mu.Unlock()
	e.notify()
	return nil
}

func (e *Editor) persistUsageFile() error {
	if e == nil {
		return nil
	}
	p := e.UsageFilePath()
	if p == "" {
		return nil
	}
	e.usage.saveMu.Lock()
	defer e.usage.saveMu.Unlock()
	snap := e.UsageSnapshot()
	return SaveUsageFile(p, snap)
}

// UsageSnapshot returns a deep copy of the current usage.yaml state (with stale weekly counters rolled over on read).
func (e *Editor) UsageSnapshot() *UsageFile {
	if e == nil {
		return &UsageFile{Version: UsageFileVersion}
	}
	curWeek := weekStartISO(e.nowTime())
	e.usage.mu.RLock()
	cp := cloneUsageFile(e.usage.file)
	e.usage.mu.RUnlock()
	if cp.Week != nil && cp.Week.WeekStart != "" && cp.Week.WeekStart != curWeek {
		cp.Week = nil
	}
	return cp
}

// ModelPrices returns the effective price table (DefaultModelPrices merged with user overrides from usage.yaml).
func (e *Editor) ModelPrices() map[string]ModelPrice {
	out := DefaultModelPrices()
	if e == nil {
		return out
	}
	e.usage.mu.RLock()
	if e.usage.file != nil {
		for k, v := range e.usage.file.Prices {
			out[k] = v
		}
	}
	e.usage.mu.RUnlock()
	return out
}

// ModelPriceFor returns the pricing entry for model, checking user overrides in usage.yaml first,
// then DefaultModelPrices (with prefix fallback for dated model IDs).
func (e *Editor) ModelPriceFor(model string) (ModelPrice, bool) {
	if e != nil {
		e.usage.mu.RLock()
		var p ModelPrice
		var ok bool
		if e.usage.file != nil {
			p, ok = lookupPriceInTable(e.usage.file.Prices, model)
		}
		e.usage.mu.RUnlock()
		if ok {
			return p, true
		}
		if e.BuiltInEndpointIsLoopback() {
			if _, isCloud := lookupPriceInTable(DefaultModelPrices(), model); !isCloud {
				return ModelPrice{}, true
			}
		}
	}
	return lookupPriceInTable(DefaultModelPrices(), model)
}

// EstimateModelCost estimates the USD spend for one model call using usage.yaml's price table and DefaultModelPrices.
func (e *Editor) EstimateModelCost(model string, input, cached, output int) float64 {
	if input <= 0 && cached <= 0 && output <= 0 {
		return 0
	}
	p, ok := e.ModelPriceFor(model)
	if !ok {
		return 0
	}
	return p.EstimateCost(input, cached, output)
}

// SetModelPrice stores a person-only per-model price override in usage.yaml.
// Refused when invoked by an agent (ErrAgentSettingsYouOnly).
func (e *Editor) SetModelPrice(model string, price ModelPrice) error {
	if e == nil {
		return nil
	}
	if e.AgentMutating() || e.AgentActorActive() {
		return ErrAgentSettingsYouOnly
	}
	model = strings.TrimSpace(model)
	if model == "" || hasControlChars(model) {
		return loaderr.Errorf("prices", "use a non-empty model ID without control characters", "editor: invalid model ID %q", model)
	}
	if !validUSD(price.InputPerMTok) || !validUSD(price.CachedInputPerMTok) || !validUSD(price.OutputPerMTok) {
		return loaderr.Errorf("prices."+model, "use finite non-negative USD rates per 1M tokens", "editor: invalid model price for %q", model)
	}
	e.usage.mu.Lock()
	f := e.usage.ensureLocked()
	if f.Prices == nil {
		f.Prices = make(map[string]ModelPrice)
	}
	f.Prices[model] = ModelPrice{
		InputPerMTok:       roundUSD(price.InputPerMTok),
		CachedInputPerMTok: roundUSD(price.CachedInputPerMTok),
		OutputPerMTok:      roundUSD(price.OutputPerMTok),
	}
	e.usage.rev++
	e.usage.mu.Unlock()
	if err := e.persistUsageFile(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// ResetModelPrices clears custom price overrides in usage.yaml, returning to DefaultModelPrices.
// Refused when invoked by an agent (ErrAgentSettingsYouOnly).
func (e *Editor) ResetModelPrices() error {
	if e == nil {
		return nil
	}
	if e.AgentMutating() || e.AgentActorActive() {
		return ErrAgentSettingsYouOnly
	}
	e.usage.mu.Lock()
	f := e.usage.ensureLocked()
	f.Prices = nil
	e.usage.rev++
	e.usage.mu.Unlock()
	if err := e.persistUsageFile(); err != nil {
		e.notify()
		return err
	}
	e.notify()
	return nil
}

// ThreadUsage returns accumulated request, token, and estimated cost totals for threadID.
func (e *Editor) ThreadUsage(threadID string) UsageTotals {
	if e == nil || strings.TrimSpace(threadID) == "" {
		return UsageTotals{}
	}
	e.usage.mu.RLock()
	defer e.usage.mu.RUnlock()
	if e.usage.file == nil || e.usage.file.Threads == nil {
		return UsageTotals{}
	}
	return e.usage.file.Threads[threadID]
}

// AutomationUsage returns accumulated token, spend, daily run, and cap-queued totals for automationID.
func (e *Editor) AutomationUsage(automationID string) AutomationUsageRecord {
	if e == nil || strings.TrimSpace(automationID) == "" {
		return AutomationUsageRecord{}
	}
	today := e.nowTime().Format("2006-01-02")
	e.usage.mu.RLock()
	defer e.usage.mu.RUnlock()
	if e.usage.file == nil || e.usage.file.Automations == nil {
		return AutomationUsageRecord{}
	}
	rec := e.usage.file.Automations[automationID]
	if rec.TodayDate != "" && rec.TodayDate != today {
		rec.TodayRuns = 0
	}
	return rec
}

// TurnUsage returns the recorded token and cost breakdown for turnID, if present.
func (e *Editor) TurnUsage(turnID string) (TurnUsageRecord, bool) {
	if e == nil || strings.TrimSpace(turnID) == "" {
		return TurnUsageRecord{}, false
	}
	e.usage.mu.RLock()
	defer e.usage.mu.RUnlock()
	if e.usage.file == nil {
		return TurnUsageRecord{}, false
	}
	for _, tr := range e.usage.file.Turns {
		if tr.ID == turnID {
			return tr, true
		}
	}
	return TurnUsageRecord{}, false
}

// AutomationDailyRuns returns how many times automationID has run today (in the editor's clock location).
func (e *Editor) AutomationDailyRuns(automationID string) int {
	if e == nil || strings.TrimSpace(automationID) == "" {
		return 0
	}
	today := e.nowTime().Format("2006-01-02")
	fromUsage := e.AutomationUsage(automationID).TodayRuns

	// Also count in-memory automation runHistory for today so callers without usage.yaml stay consistent.
	fromHistory := 0
	e.automations.mu.Lock()
	for _, ts := range e.automations.runHistory[automationID] {
		if ts.In(e.nowTime().Location()).Format("2006-01-02") == today {
			fromHistory++
		}
	}
	e.automations.mu.Unlock()
	return max(fromUsage, fromHistory)
}

// AutomationDailyLimitReached reports whether automationID has reached the person-only AutomationDailyRunLimit today.
func (e *Editor) AutomationDailyLimitReached(automationID string) bool {
	if e == nil {
		return false
	}
	limit := e.AutomationDailyRunLimit()
	if limit <= 0 {
		return false
	}
	return e.AutomationDailyRuns(automationID) >= limit
}

func (e *Editor) checkAutomationCapReason(ruleID string) string {
	switch {
	case e.AgentSpendCapReached():
		return "weekly_spend"
	case e.AgentWeeklyLimitReached():
		return "weekly_requests"
	case e.AutomationDailyLimitReached(ruleID):
		return "automation_daily"
	default:
		return ""
	}
}

// tryReserveAutomationRun atomically checks weekly spend, weekly request, and per-automation daily
// caps and, if allowed, increments the request counters before releasing capMu so concurrent
// automation starts cannot overrun a cap (TOCTOU).
func (e *Editor) tryReserveAutomationRun(threadID, ruleID string) (string, bool) {
	if e == nil {
		return "", false
	}
	e.usage.capMu.Lock()
	if capReason := e.checkAutomationCapReason(ruleID); capReason != "" {
		e.usage.capMu.Unlock()
		return capReason, false
	}
	e.recordAgentRequestInMemory(1)
	e.recordUsageRequestCountInMemory(threadID, ruleID, 1)
	e.usage.capMu.Unlock()

	e.refreshAgentLimitStatus()
	_ = e.persistEditorSettings()
	_ = e.persistUsageFile()
	return "", true
}

func (e *Editor) recordUsageRequestCountInMemory(threadID, automationID string, count int) bool {
	if e == nil || count <= 0 {
		return false
	}
	now := e.nowTime()
	week := weekStartISO(now)
	today := now.Format("2006-01-02")

	e.usage.mu.Lock()
	f := e.usage.ensureLocked()
	if f.Week == nil {
		f.Week = &WeeklyUsageRecord{WeekStart: week}
	} else if f.Week.WeekStart != week {
		f.Week = &WeeklyUsageRecord{WeekStart: week}
	}
	f.Week.Requests = addNonNegInt(f.Week.Requests, count)

	if tid := strings.TrimSpace(threadID); tid != "" {
		if f.Threads == nil {
			f.Threads = make(map[string]UsageTotals)
		}
		t := f.Threads[tid]
		t.Requests = addNonNegInt(t.Requests, count)
		f.Threads[tid] = t
	}
	if aid := strings.TrimSpace(automationID); aid != "" {
		if f.Automations == nil {
			f.Automations = make(map[string]AutomationUsageRecord)
		}
		a := f.Automations[aid]
		if a.TodayDate != today {
			a.TodayDate = today
			a.TodayRuns = 0
		}
		a.Requests = addNonNegInt(a.Requests, count)
		a.TodayRuns = addNonNegInt(a.TodayRuns, count)
		f.Automations[aid] = a
	}
	e.usage.rev++
	e.usage.mu.Unlock()
	return true
}

func (e *Editor) recordUsageRequestCount(threadID, automationID string, count int) {
	if !e.recordUsageRequestCountInMemory(threadID, automationID, count) {
		return
	}
	_ = e.persistUsageFile()
}

func (e *Editor) recordAutomationQueuedByCap(automationID string) {
	if e == nil || strings.TrimSpace(automationID) == "" {
		return
	}
	e.usage.mu.Lock()
	f := e.usage.ensureLocked()
	if f.Automations == nil {
		f.Automations = make(map[string]AutomationUsageRecord)
	}
	a := f.Automations[automationID]
	a.QueuedByCap = addNonNegInt(a.QueuedByCap, 1)
	f.Automations[automationID] = a
	e.usage.rev++
	e.usage.mu.Unlock()
	_ = e.persistUsageFile()
}

// recordTurnUsageEvent accounts one streamed AgentEventUsage across the turn, thread, automation,
// weekly editor.yaml counters, and usage.yaml ledger.
func (e *Editor) recordTurnUsageEvent(turn *AgentTurn, ev AgentEvent) {
	if e == nil || turn == nil {
		return
	}
	inTok := max(ev.InputTokens, 0)
	cachedTok := max(ev.CachedInputTokens, 0)
	outTok := max(ev.OutputTokens, 0)

	model := strings.TrimSpace(ev.Model)
	if model == "" {
		model = strings.TrimSpace(turn.Model)
	}
	costUSD := 0.0
	if ev.CostUSD > 0 && validUSD(ev.CostUSD) {
		costUSD = roundUSD(ev.CostUSD)
	} else if inTok > 0 || cachedTok > 0 || outTok > 0 {
		costUSD = e.EstimateModelCost(model, inTok, cachedTok, outTok)
	}
	if inTok == 0 && cachedTok == 0 && outTok == 0 && costUSD == 0 {
		return
	}

	turn.InputTokens = addNonNegInt(turn.InputTokens, inTok)
	turn.CachedInputTokens = addNonNegInt(turn.CachedInputTokens, cachedTok)
	turn.OutputTokens = addNonNegInt(turn.OutputTokens, outTok)
	turn.EstimatedCostUSD = roundUSD(turn.EstimatedCostUSD + costUSD)

	now := e.nowTime()
	week := weekStartISO(now)

	e.usage.mu.Lock()
	f := e.usage.ensureLocked()
	if f.Week == nil {
		f.Week = &WeeklyUsageRecord{WeekStart: week}
	} else if f.Week.WeekStart != week {
		f.Week = &WeeklyUsageRecord{WeekStart: week}
	}
	f.Week.InputTokens = addNonNegInt(f.Week.InputTokens, inTok)
	f.Week.CachedInputTokens = addNonNegInt(f.Week.CachedInputTokens, cachedTok)
	f.Week.OutputTokens = addNonNegInt(f.Week.OutputTokens, outTok)
	f.Week.EstimatedCostUSD = roundUSD(f.Week.EstimatedCostUSD + costUSD)

	if tid := strings.TrimSpace(turn.ThreadID); tid != "" {
		if f.Threads == nil {
			f.Threads = make(map[string]UsageTotals)
		}
		t := f.Threads[tid]
		t.InputTokens = addNonNegInt(t.InputTokens, inTok)
		t.CachedInputTokens = addNonNegInt(t.CachedInputTokens, cachedTok)
		t.OutputTokens = addNonNegInt(t.OutputTokens, outTok)
		t.EstimatedCostUSD = roundUSD(t.EstimatedCostUSD + costUSD)
		f.Threads[tid] = t
	}
	if aid := strings.TrimSpace(turn.AutomationID); aid != "" {
		if f.Automations == nil {
			f.Automations = make(map[string]AutomationUsageRecord)
		}
		a := f.Automations[aid]
		a.InputTokens = addNonNegInt(a.InputTokens, inTok)
		a.CachedInputTokens = addNonNegInt(a.CachedInputTokens, cachedTok)
		a.OutputTokens = addNonNegInt(a.OutputTokens, outTok)
		a.EstimatedCostUSD = roundUSD(a.EstimatedCostUSD + costUSD)
		f.Automations[aid] = a
	}
	if turn.ID != "" {
		updated := false
		for i := range f.Turns {
			if f.Turns[i].ID == turn.ID {
				f.Turns[i].InputTokens = addNonNegInt(f.Turns[i].InputTokens, inTok)
				f.Turns[i].CachedInputTokens = addNonNegInt(f.Turns[i].CachedInputTokens, cachedTok)
				f.Turns[i].OutputTokens = addNonNegInt(f.Turns[i].OutputTokens, outTok)
				f.Turns[i].EstimatedCostUSD = roundUSD(f.Turns[i].EstimatedCostUSD + costUSD)
				if f.Turns[i].Model == "" && model != "" {
					f.Turns[i].Model = model
				}
				updated = true
				break
			}
		}
		if !updated {
			f.Turns = append(f.Turns, TurnUsageRecord{
				ID:                turn.ID,
				ThreadID:          strings.TrimSpace(turn.ThreadID),
				AutomationID:      strings.TrimSpace(turn.AutomationID),
				Model:             model,
				InputTokens:       inTok,
				CachedInputTokens: cachedTok,
				OutputTokens:      outTok,
				EstimatedCostUSD:  costUSD,
				RecordedAt:        now.UTC().Format(time.RFC3339),
			})
			if len(f.Turns) > maxUsageTurns {
				f.Turns = slices.Clone(f.Turns[len(f.Turns)-maxUsageTurns:])
			}
		}
	}
	e.usage.rev++
	e.usage.mu.Unlock()

	e.RecordAgentSpend(inTok, cachedTok, outTok, costUSD)
	_ = e.persistUsageFile()
}

// EstimateComposerRequestTokens returns an input-token estimate for the current composer draft,
// active context chips, viewport/reference images, and conversation history.
func (e *Editor) EstimateComposerRequestTokens() int {
	if e == nil {
		return 0
	}
	draft := strings.TrimSpace(e.composerDraft)
	if draft == "" {
		draft = strings.TrimSpace(e.agent.composerText)
	}
	tokens := addNonNegInt(e.effectiveTokenUsage().Total(), (len(draft)+3)/4)
	for _, img := range e.agent.attachedImages {
		if len(img.Data) > 0 || img.Pixels != nil {
			tokens = addNonNegInt(tokens, 1600)
		}
	}
	return tokens
}

// ComposerLargeRequestWarning returns a localized warning string when the pending composer request
// is unusually large (exceeds the token warning threshold or half the configured per-request spend cap),
// or "" when the request is normal-sized.
func (e *Editor) ComposerLargeRequestWarning() string {
	if e == nil {
		return ""
	}
	estTokens := e.EstimateComposerRequestTokens()
	if estTokens <= 0 {
		return ""
	}
	model := e.AgentBuiltInModelForRoute(e.effectiveRouteForTask(AgentTaskSceneEdit))
	estCost := e.EstimateModelCost(model, estTokens, 0, 0)
	reqCap := e.RequestSpendLimitUSD()
	if estTokens >= largeRequestTokenWarning || (reqCap > 0 && estCost >= reqCap*0.5) {
		return e.T("composer.largeRequestWarning",
			l10n.Param("tokens", formatTokenCountLocalized(estTokens)),
			l10n.Param("cost", formatUSD(estCost)),
		)
	}
	return ""
}

// --- Display formatting helpers (strictly locale-safe for EN and ZH) ---

func formatUSD(v float64) string {
	if !validUSD(v) || v == 0 {
		return "$0.00"
	}
	if v < 0.01 {
		return fmt.Sprintf("$%.4f", v)
	}
	return fmt.Sprintf("$%.2f", v)
}

func formatTokenCountLocalized(n int) string {
	if n < 0 {
		n = 0
	}
	s := fmt.Sprintf("%d", n)
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	rem := len(s) % 3
	if rem > 0 {
		b.WriteString(s[:rem])
	}
	for i := rem; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteByte(',')
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func (e *Editor) formatUsageSummaryShort(totalTokens int, costUSD float64) string {
	if totalTokens <= 0 && costUSD <= 0 {
		return ""
	}
	return e.T("usage.summaryShort",
		l10n.Param("cost", formatUSD(costUSD)),
		l10n.Param("tokens", formatTokenCountLocalized(totalTokens)),
	)
}
