package inbox

import (
	"bytes"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

// NewsVersion is the news.yaml schema version this package reads and writes.
const NewsVersion = 1

// NewsSchemaURL is the published JSON Schema URL for version 1 news.yaml files.
const NewsSchemaURL = "https://nsgo.games/schemas/liveops-news.v1.json"

const (
	fixNews          = "write news.yaml starting with version: 1 and a posts list"
	fixNewsVersion   = "set version: 1 at the top of news.yaml"
	fixNewsTimestamp = "write an RFC 3339 timestamp with an explicit time-zone offset such as 2026-12-01T00:00:00Z or 2026-12-01T09:00:00+09:00"
)

// NewsConfig holds a game's versioned news and announcement posts loaded from news.yaml.
//
// Unknown fields, duplicate keys and trailing documents are refused. Marshal writes
// canonical 2-space YAML that round-trips byte for byte.
type NewsConfig struct {
	// Version is the schema version; it must equal NewsVersion (1).
	Version int `yaml:"version"`
	// Posts lists announcements in display order.
	Posts []NewsPost `yaml:"posts,omitempty"`
}

// NewsPost declares one news or announcement entry in news.yaml.
type NewsPost struct {
	// ID uniquely identifies the post (letters, digits, '.', '_' or '-').
	ID string `yaml:"id"`
	// TitleKey is an optional localization key resolved by the client's l10n catalog.
	TitleKey string `yaml:"titleKey,omitempty"`
	// BodyKey is an optional localization key resolved by the client's l10n catalog.
	BodyKey string `yaml:"bodyKey,omitempty"`
	// Title holds optional inline per-language title text keyed by BCP 47 locale tag (such as "en" or "zh-Hans").
	Title map[string]string `yaml:"title,omitempty"`
	// Body holds optional inline per-language body text keyed by BCP 47 locale tag.
	Body map[string]string `yaml:"body,omitempty"`
	// Image is an optional image asset path or HTTPS URL for a banner or card.
	Image string `yaml:"image,omitempty"`
	// Audience restricts which clients see this post; nil matches all clients.
	Audience *NewsAudience `yaml:"audience,omitempty"`
	// EventID optionally names an event in a schedule.Schedule whose [Start, End) window gates visibility.
	EventID string `yaml:"eventId,omitempty"`
	// Start is an optional inclusive RFC 3339 timestamp with explicit timezone offset when the post becomes visible.
	Start *time.Time `yaml:"start,omitempty"`
	// End is an optional exclusive RFC 3339 timestamp with explicit timezone offset when the post expires.
	End *time.Time `yaml:"end,omitempty"`
}

// NewsAudience restricts a NewsPost by platform, minimum app version and locale.
type NewsAudience struct {
	// Platforms restricts visibility to the listed lowercase platform names (for example "ios", "android", "darwin", "linux", "windows", "web"). Empty matches all platforms.
	Platforms []string `yaml:"platforms,omitempty"`
	// MinAppVersion restricts visibility to clients running at least this semantic version (for example "1.2.0"). Empty matches any version.
	MinAppVersion string `yaml:"minAppVersion,omitempty"`
	// Locales restricts visibility to clients whose locale matches one of the listed BCP 47 prefixes (for example "en", "zh-Hans", "ja"). Empty matches all locales.
	Locales []string `yaml:"locales,omitempty"`
}

// NewsQuery describes the requesting client when filtering NewsConfig posts.
type NewsQuery struct {
	// Platform is the client platform name (for example "ios", "android", "web", "darwin").
	Platform string
	// AppVersion is the client semantic version (for example "1.2.0").
	AppVersion string
	// Locale is the client BCP 47 locale tag (for example "en-US", "zh-Hans").
	Locale string
}

// NewsFeedItem is one filtered news post serialized in the GET /v1/news JSON response.
type NewsFeedItem struct {
	ID       string            `json:"id"`
	TitleKey string            `json:"titleKey,omitempty"`
	BodyKey  string            `json:"bodyKey,omitempty"`
	Title    map[string]string `json:"title,omitempty"`
	Body     map[string]string `json:"body,omitempty"`
	Image    string            `json:"image,omitempty"`
	EventID  string            `json:"eventId,omitempty"`
	Start    *time.Time        `json:"start,omitempty"`
	End      *time.Time        `json:"end,omitempty"`
}

type newsWire struct {
	Version int            `yaml:"version"`
	Posts   []newsPostWire `yaml:"posts,omitempty"`
}

type newsPostWire struct {
	ID       string            `yaml:"id"`
	TitleKey string            `yaml:"titleKey,omitempty"`
	BodyKey  string            `yaml:"bodyKey,omitempty"`
	Title    map[string]string `yaml:"title,omitempty"`
	Body     map[string]string `yaml:"body,omitempty"`
	Image    string            `yaml:"image,omitempty"`
	Audience *NewsAudience     `yaml:"audience,omitempty"`
	EventID  string            `yaml:"eventId,omitempty"`
	Start    yaml.Node         `yaml:"start,omitempty"`
	End      yaml.Node         `yaml:"end,omitempty"`
}

// ParseNews decodes and validates a strict version 1 news.yaml document.
// Unknown fields, duplicate keys, trailing YAML documents, missing or unsupported versions,
// invalid timestamps, invalid audience filters and duplicate post IDs are refused with a
// *loaderr.Error naming the line, field and fix.
func ParseNews(data []byte) (NewsConfig, error) {
	cfg, err := parseNews(data)
	if err != nil {
		return NewsConfig{}, loaderr.Locate(err, "", data, fixNews)
	}
	return cfg, nil
}

func parseNews(data []byte) (NewsConfig, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return NewsConfig{}, loaderr.Errorf("", fixNews, "inbox: empty news.yaml")
	}
	if err := checkDuplicateYAMLKeys(data, "inbox: news"); err != nil {
		return NewsConfig{}, err
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var wire newsWire
	if err := dec.Decode(&wire); err != nil {
		return NewsConfig{}, fmt.Errorf("inbox: news: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return NewsConfig{}, loaderr.Errorf("", "keep a single YAML document in news.yaml and remove any trailing --- separator", "inbox: news: unexpected trailing YAML document")
		}
		return NewsConfig{}, fmt.Errorf("inbox: news: %w", err)
	}
	var posts []NewsPost
	if len(wire.Posts) > 0 {
		posts = make([]NewsPost, len(wire.Posts))
		for i, pw := range wire.Posts {
			var startPtr, endPtr *time.Time
			if pw.Start.Kind != 0 {
				t, err := parseTimestampNode(pw.Start, loaderr.Path("posts", i, "start"), "start", fixNewsTimestamp)
				if err != nil {
					return NewsConfig{}, err
				}
				startPtr = &t
			}
			if pw.End.Kind != 0 {
				t, err := parseTimestampNode(pw.End, loaderr.Path("posts", i, "end"), "end", fixNewsTimestamp)
				if err != nil {
					return NewsConfig{}, err
				}
				endPtr = &t
			}
			var aud *NewsAudience
			if pw.Audience != nil {
				a := *pw.Audience
				if len(a.Platforms) == 0 {
					a.Platforms = nil
				}
				if len(a.Locales) == 0 {
					a.Locales = nil
				}
				if len(a.Platforms) > 0 || a.MinAppVersion != "" || len(a.Locales) > 0 {
					aud = &a
				}
			}
			title := pw.Title
			if len(title) == 0 {
				title = nil
			}
			body := pw.Body
			if len(body) == 0 {
				body = nil
			}
			posts[i] = NewsPost{
				ID:       pw.ID,
				TitleKey: pw.TitleKey,
				BodyKey:  pw.BodyKey,
				Title:    title,
				Body:     body,
				Image:    pw.Image,
				Audience: aud,
				EventID:  pw.EventID,
				Start:    startPtr,
				End:      endPtr,
			}
		}
	}
	cfg := NewsConfig{
		Version: wire.Version,
		Posts:   posts,
	}
	if err := cfg.Validate(); err != nil {
		return NewsConfig{}, err
	}
	return cfg, nil
}

// Validate checks that c is a valid version 1 NewsConfig.
func (c NewsConfig) Validate() error {
	if c.Version != NewsVersion {
		return loaderr.Errorf("version", fixNewsVersion, "inbox: unsupported news version %d (want %d)", c.Version, NewsVersion)
	}
	seen := make(map[string]struct{}, len(c.Posts))
	for i, p := range c.Posts {
		prefix := fmt.Sprintf("posts[%d]", i)
		if !validID(p.ID) {
			return loaderr.Errorf(prefix+".id", "give each post an ID of 1..64 ASCII letters, digits, '.', '_' or '-'", "inbox: invalid post id %q", p.ID)
		}
		if _, dup := seen[p.ID]; dup {
			return loaderr.Errorf(prefix+".id", "give each post a unique id", "inbox: duplicate post id %q", p.ID)
		}
		seen[p.ID] = struct{}{}

		if strings.TrimSpace(p.TitleKey) == "" && len(p.Title) == 0 {
			return loaderr.Errorf(prefix, "set titleKey or at least one language entry under title", "inbox: post %q must set titleKey or title", p.ID)
		}
		if strings.TrimSpace(p.BodyKey) == "" && len(p.Body) == 0 {
			return loaderr.Errorf(prefix, "set bodyKey or at least one language entry under body", "inbox: post %q must set bodyKey or body", p.ID)
		}
		if p.TitleKey != "" && strings.TrimSpace(p.TitleKey) != p.TitleKey {
			return loaderr.Errorf(prefix+".titleKey", "remove leading or trailing whitespace from titleKey", "inbox: post %q: invalid titleKey %q", p.ID, p.TitleKey)
		}
		if p.BodyKey != "" && strings.TrimSpace(p.BodyKey) != p.BodyKey {
			return loaderr.Errorf(prefix+".bodyKey", "remove leading or trailing whitespace from bodyKey", "inbox: post %q: invalid bodyKey %q", p.ID, p.BodyKey)
		}
		if err := validateLocalizedMap(prefix+".title", p.Title); err != nil {
			return err
		}
		if err := validateLocalizedMap(prefix+".body", p.Body); err != nil {
			return err
		}
		if p.Image != "" && (strings.TrimSpace(p.Image) != p.Image || hasControlChar(p.Image)) {
			return loaderr.Errorf(prefix+".image", "set image to a relative asset path or https URL without surrounding spaces", "inbox: post %q: invalid image %q", p.ID, p.Image)
		}
		if p.EventID != "" {
			if strings.TrimSpace(p.EventID) != p.EventID || hasControlChar(p.EventID) {
				return loaderr.Errorf(prefix+".eventId", "set eventId to an event ID declared in schedule.yaml", "inbox: post %q: invalid eventId %q", p.ID, p.EventID)
			}
			if p.Start != nil || p.End != nil {
				return loaderr.Errorf(prefix+".eventId", "use either eventId or start/end on a post, not both", "inbox: post %q sets both eventId and start/end", p.ID)
			}
		}
		if p.Start != nil && p.Start.IsZero() {
			return loaderr.Errorf(prefix+".start", fixNewsTimestamp, "inbox: post %q: start must be non-zero", p.ID)
		}
		if p.End != nil && p.End.IsZero() {
			return loaderr.Errorf(prefix+".end", fixNewsTimestamp, "inbox: post %q: end must be non-zero", p.ID)
		}
		if p.Start != nil && p.End != nil && !p.End.After(*p.Start) {
			return loaderr.Errorf(prefix+".end", "set end strictly after start", "inbox: post %q: end (%s) must be after start (%s)", p.ID, p.End.Format(time.RFC3339), p.Start.Format(time.RFC3339))
		}
		if p.Audience != nil {
			if err := validateNewsAudience(prefix+".audience", *p.Audience); err != nil {
				return err
			}
		}
	}
	return nil
}

// ValidateWithSchedule validates c and additionally checks that every post's EventID exists in sched.
func (c NewsConfig) ValidateWithSchedule(sched *schedule.Schedule) error {
	if err := c.Validate(); err != nil {
		return err
	}
	events := make(map[string]struct{})
	if sched != nil {
		for _, ev := range sched.Events {
			events[ev.ID] = struct{}{}
		}
	}
	for i, p := range c.Posts {
		if p.EventID == "" {
			continue
		}
		if _, ok := events[p.EventID]; !ok {
			return loaderr.Errorf(fmt.Sprintf("posts[%d].eventId", i), "declare this event ID in schedule.yaml or remove eventId", "inbox: post %q references unknown schedule event %q", p.ID, p.EventID)
		}
	}
	return nil
}

func validateLocalizedMap(path string, m map[string]string) error {
	for lang, text := range m {
		if strings.TrimSpace(lang) == "" || strings.TrimSpace(lang) != lang || hasControlChar(lang) {
			return loaderr.Errorf(path, "use non-empty BCP 47 locale keys such as en or zh-Hans", "inbox: invalid locale key %q", lang)
		}
		if strings.TrimSpace(text) == "" {
			return loaderr.Errorf(path+"."+lang, "provide non-empty text for locale "+lang, "inbox: empty text for locale %q", lang)
		}
	}
	return nil
}

func validateNewsAudience(prefix string, a NewsAudience) error {
	seenPlat := make(map[string]struct{}, len(a.Platforms))
	for i, pl := range a.Platforms {
		norm := strings.ToLower(strings.TrimSpace(pl))
		if norm == "" || norm != pl || hasControlChar(pl) {
			return loaderr.Errorf(fmt.Sprintf("%s.platforms[%d]", prefix, i), `set each platform to a lowercase name such as "ios", "android", "web", "darwin", "linux" or "windows"`, "inbox: invalid platform %q", pl)
		}
		if _, dup := seenPlat[norm]; dup {
			return loaderr.Errorf(fmt.Sprintf("%s.platforms[%d]", prefix, i), "remove duplicate platform "+pl, "inbox: duplicate platform %q", pl)
		}
		seenPlat[norm] = struct{}{}
	}
	if a.MinAppVersion != "" {
		if _, ok := parseSemver(a.MinAppVersion); !ok {
			return loaderr.Errorf(prefix+".minAppVersion", `set minAppVersion to a semantic version such as "1.2.0"`, "inbox: invalid minAppVersion %q", a.MinAppVersion)
		}
	}
	seenLoc := make(map[string]struct{}, len(a.Locales))
	for i, loc := range a.Locales {
		norm := strings.ToLower(strings.TrimSpace(loc))
		if norm == "" || strings.TrimSpace(loc) != loc || hasControlChar(loc) {
			return loaderr.Errorf(fmt.Sprintf("%s.locales[%d]", prefix, i), `set each locale to a BCP 47 tag such as "en", "zh-Hans" or "ja"`, "inbox: invalid locale %q", loc)
		}
		if _, dup := seenLoc[norm]; dup {
			return loaderr.Errorf(fmt.Sprintf("%s.locales[%d]", prefix, i), "remove duplicate locale "+loc, "inbox: duplicate locale %q", loc)
		}
		seenLoc[norm] = struct{}{}
	}
	return nil
}

// Marshal validates c and encodes it as deterministic 2-space YAML.
func (c NewsConfig) Marshal() ([]byte, error) {
	if err := c.Validate(); err != nil {
		return nil, err
	}
	clean := NewsConfig{Version: c.Version}
	if len(c.Posts) > 0 {
		clean.Posts = make([]NewsPost, len(c.Posts))
		for i, p := range c.Posts {
			cp := p
			if cp.Start != nil {
				t := cp.Start.Round(0)
				cp.Start = &t
			}
			if cp.End != nil {
				t := cp.End.Round(0)
				cp.End = &t
			}
			if len(cp.Title) == 0 {
				cp.Title = nil
			}
			if len(cp.Body) == 0 {
				cp.Body = nil
			}
			if cp.Audience != nil {
				a := *cp.Audience
				if len(a.Platforms) == 0 {
					a.Platforms = nil
				}
				if len(a.Locales) == 0 {
					a.Locales = nil
				}
				if len(a.Platforms) == 0 && a.MinAppVersion == "" && len(a.Locales) == 0 {
					cp.Audience = nil
				} else {
					cp.Audience = &a
				}
			}
			clean.Posts[i] = cp
		}
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(clean); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("inbox: news: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("inbox: news: %w", err)
	}
	return buf.Bytes(), nil
}

// FilterNews evaluates cfg against sched, q and now, returning the active posts matching q's
// platform, minimum app version, locale and schedule window in declaration order.
func FilterNews(cfg NewsConfig, sched *schedule.Schedule, q NewsQuery, now time.Time) []NewsFeedItem {
	if len(cfg.Posts) == 0 {
		return []NewsFeedItem{}
	}
	activeEvents := make(map[string]schedule.Event)
	if sched != nil {
		for _, ev := range sched.Active(now) {
			activeEvents[ev.ID] = ev
		}
	}
	out := make([]NewsFeedItem, 0, len(cfg.Posts))
	for _, p := range cfg.Posts {
		start, end, ok := postWindowActive(p, activeEvents, now)
		if !ok {
			continue
		}
		if p.Audience != nil && !audienceMatches(*p.Audience, q) {
			continue
		}
		item := NewsFeedItem{
			ID:       p.ID,
			TitleKey: p.TitleKey,
			BodyKey:  p.BodyKey,
			Image:    p.Image,
			EventID:  p.EventID,
			Start:    start,
			End:      end,
		}
		if len(p.Title) > 0 {
			item.Title = make(map[string]string, len(p.Title))
			for k, v := range p.Title {
				item.Title[k] = v
			}
		}
		if len(p.Body) > 0 {
			item.Body = make(map[string]string, len(p.Body))
			for k, v := range p.Body {
				item.Body[k] = v
			}
		}
		out = append(out, item)
	}
	return out
}

func postWindowActive(p NewsPost, activeEvents map[string]schedule.Event, now time.Time) (*time.Time, *time.Time, bool) {
	if p.EventID != "" {
		ev, ok := activeEvents[p.EventID]
		if !ok {
			return nil, nil, false
		}
		s := ev.Start.UTC()
		e := ev.End.UTC()
		return &s, &e, true
	}
	if p.Start != nil && p.End != nil {
		// Reuse schedule.Schedule's half-open [Start, End) evaluation directly.
		tmp := &schedule.Schedule{
			Version: schedule.FormatVersion,
			Events:  []schedule.Event{{ID: p.ID, Start: *p.Start, End: *p.End}},
		}
		if len(tmp.Active(now)) == 0 {
			return nil, nil, false
		}
		s := p.Start.UTC()
		e := p.End.UTC()
		return &s, &e, true
	}
	if p.Start != nil && now.Before(*p.Start) {
		return nil, nil, false
	}
	if p.End != nil && !now.Before(*p.End) {
		return nil, nil, false
	}
	var startPtr, endPtr *time.Time
	if p.Start != nil {
		s := p.Start.UTC()
		startPtr = &s
	}
	if p.End != nil {
		e := p.End.UTC()
		endPtr = &e
	}
	return startPtr, endPtr, true
}

func audienceMatches(a NewsAudience, q NewsQuery) bool {
	if len(a.Platforms) > 0 {
		plat := strings.ToLower(strings.TrimSpace(q.Platform))
		if plat == "" || !slices.Contains(a.Platforms, plat) {
			return false
		}
	}
	if a.MinAppVersion != "" {
		minV, okMin := parseSemver(a.MinAppVersion)
		clientV, okClient := parseSemver(q.AppVersion)
		if !okMin || !okClient || compareSemver(clientV, minV) < 0 {
			return false
		}
	}
	if len(a.Locales) > 0 {
		if !localeListMatches(a.Locales, q.Locale) {
			return false
		}
	}
	return true
}

type semver struct {
	major int
	minor int
	patch int
	pre   string
}

func parseSemver(s string) (semver, bool) {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "v")
	if s == "" {
		return semver{}, false
	}
	if idx := strings.IndexByte(s, '+'); idx >= 0 {
		s = s[:idx]
	}
	var pre string
	if idx := strings.IndexByte(s, '-'); idx >= 0 {
		pre = s[idx+1:]
		s = s[:idx]
		if pre == "" {
			return semver{}, false
		}
	}
	parts := strings.Split(s, ".")
	if len(parts) < 1 || len(parts) > 3 {
		return semver{}, false
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" {
			return semver{}, false
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 {
			return semver{}, false
		}
		nums[i] = n
	}
	return semver{major: nums[0], minor: nums[1], patch: nums[2], pre: pre}, true
}

func compareSemver(a, b semver) int {
	if a.major != b.major {
		if a.major < b.major {
			return -1
		}
		return 1
	}
	if a.minor != b.minor {
		if a.minor < b.minor {
			return -1
		}
		return 1
	}
	if a.patch != b.patch {
		if a.patch < b.patch {
			return -1
		}
		return 1
	}
	// Release > prerelease.
	if a.pre == b.pre {
		return 0
	}
	if a.pre == "" {
		return 1
	}
	if b.pre == "" {
		return -1
	}
	return strings.Compare(a.pre, b.pre)
}

func localeListMatches(allowed []string, client string) bool {
	client = normalizeLocale(client)
	if client == "" {
		return false
	}
	for _, want := range allowed {
		w := normalizeLocale(want)
		if w == "" {
			continue
		}
		if client == w || strings.HasPrefix(client, w+"-") {
			return true
		}
	}
	return false
}

func normalizeLocale(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, "_", "-")
	return strings.ToLower(s)
}

func parseTimestampNode(n yaml.Node, field, label, fix string) (time.Time, error) {
	if n.Kind == 0 {
		return time.Time{}, loaderr.Errorf(field, fix, "inbox: %s is required", label)
	}
	if n.Kind != yaml.ScalarNode || (n.ShortTag() != "!!timestamp" && n.ShortTag() != "!!str") {
		return time.Time{}, &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Field:   field,
			Problem: fmt.Sprintf("inbox: invalid %s timestamp %q", label, n.Value),
			Fix:     fix,
		}
	}
	t, err := time.Parse(time.RFC3339Nano, n.Value)
	if err != nil {
		return time.Time{}, &loaderr.Error{
			Line:    n.Line,
			Column:  n.Column,
			Field:   field,
			Problem: fmt.Sprintf("inbox: invalid %s timestamp %q: %v", label, n.Value, err),
			Fix:     fix,
			Err:     err,
		}
	}
	return t, nil
}

func checkDuplicateYAMLKeys(data []byte, prefix string) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil // let strict decoder report syntax error
	}
	return walkUniqueKeys(&doc, prefix)
}

func walkUniqueKeys(n *yaml.Node, prefix string) error {
	if n == nil {
		return nil
	}
	if n.Kind == yaml.MappingNode {
		seen := make(map[string]struct{}, len(n.Content)/2)
		for i := 0; i+1 < len(n.Content); i += 2 {
			k := n.Content[i]
			if _, dup := seen[k.Value]; dup {
				return &loaderr.Error{
					Line:    k.Line,
					Column:  k.Column,
					Field:   k.Value,
					Problem: fmt.Sprintf("%s: duplicate key %q", prefix, k.Value),
					Fix:     fmt.Sprintf("remove the duplicate %q key", k.Value),
				}
			}
			seen[k.Value] = struct{}{}
		}
	}
	for _, child := range n.Content {
		if err := walkUniqueKeys(child, prefix); err != nil {
			return err
		}
	}
	return nil
}

func validID(s string) bool {
	if len(s) == 0 || len(s) > 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if i == 0 && !isAlphaNum {
			return false
		}
		if !isAlphaNum && c != '.' && c != '_' && c != '-' {
			return false
		}
	}
	return true
}

func hasControlChar(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}
