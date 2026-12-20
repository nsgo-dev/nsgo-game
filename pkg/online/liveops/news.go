package liveops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/core"

	"github.com/nsgo-dev/nsgo-game/internal/atomicfile"
)

// NewsCacheVersion is the schema version of the JSON cache file liveops.News writes to the app's data directory or core.Storage.
const NewsCacheVersion = 1

// DefaultNewsCacheFile is the cache file name created inside NewsOptions.CacheDir when NewsOptions.CachePath is empty.
const DefaultNewsCacheFile = "news-cache.json"

// DefaultNewsCacheKey is the core.Storage key used when NewsOptions.Storage is set and NewsOptions.StorageKey is empty.
const DefaultNewsCacheKey = "liveops.news.cache"

// maxNewsResponseBytes bounds the GET /v1/news JSON response body.
const maxNewsResponseBytes = 4 << 20

// ErrNewsUnavailable reports a network or server error while fetching the news feed.
var ErrNewsUnavailable = errors.New("liveops: news feed unavailable")

// NewsOptions configures NewNews.
type NewsOptions struct {
	// URL is the base URL of the service serving GET /v1/news, such as "https://economy.example.com". Must use https, except on a loopback host during development. Required.
	URL string
	// CacheDir is the app's data directory where DefaultNewsCacheFile stores the cached feed, ETag and read post IDs. Ignored when CachePath is set.
	CacheDir string
	// CachePath is the explicit JSON cache file path. Takes precedence over CacheDir.
	CachePath string
	// Storage optionally persists the JSON cache in core.Storage when CachePath and CacheDir are empty (for example on web builds without a local filesystem).
	Storage core.Storage
	// StorageKey is the core.Storage key when Storage is used; defaults to DefaultNewsCacheKey.
	StorageKey string
	// Platform identifies the client platform ("ios", "android", "darwin", "linux", "windows", "web"). Defaults to "web" on js/wasm and runtime.GOOS otherwise.
	Platform string
	// AppVersion is the client's semantic version sent as the appVersion query parameter (for example "1.2.0").
	AppVersion string
	// Locale is the client's BCP 47 locale tag sent as the locale query parameter (for example "en-US", "zh-Hans").
	Locale string
	// HTTPClient sends requests; http.DefaultClient when nil. A copy that refuses redirects is used.
	HTTPClient *http.Client
	// Now is ignored.
	//
	// Deprecated: News no longer reads the clock, so Now has no effect.
	Now func() time.Time
}

// NewsPost is one announcement returned by GET /v1/news.
type NewsPost struct {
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

// ResolveTitle returns the localized title for locale, preferring localize(TitleKey) when both are non-empty and falling back to the inline Title map.
func (p NewsPost) ResolveTitle(locale string, localize func(string) string) string {
	return resolveLocalizedText(p.TitleKey, p.Title, locale, localize)
}

// ResolveBody returns the localized body for locale, preferring localize(BodyKey) when both are non-empty and falling back to the inline Body map.
func (p NewsPost) ResolveBody(locale string, localize func(string) string) string {
	return resolveLocalizedText(p.BodyKey, p.Body, locale, localize)
}

func resolveLocalizedText(key string, inline map[string]string, locale string, localize func(string) string) string {
	if key != "" && localize != nil {
		if s := localize(key); s != "" {
			return s
		}
	}
	if len(inline) > 0 {
		want := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(locale), "_", "-"))
		if want != "" {
			for k, v := range inline {
				if strings.ToLower(strings.ReplaceAll(k, "_", "-")) == want {
					return v
				}
			}
			// Prefix fallback (e.g. client "zh-Hans-CN" -> "zh-Hans" -> "zh").
			bestLen := 0
			bestVal := ""
			for k, v := range inline {
				nk := strings.ToLower(strings.ReplaceAll(k, "_", "-"))
				if strings.HasPrefix(want, nk+"-") && len(nk) > bestLen {
					bestLen = len(nk)
					bestVal = v
				}
			}
			if bestVal != "" {
				return bestVal
			}
		}
		if v, ok := inline["en"]; ok {
			return v
		}
		keys := make([]string, 0, len(inline))
		for k := range inline {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return inline[keys[0]]
	}
	return key
}

func (p NewsPost) clone() NewsPost {
	cp := p
	if p.Title != nil {
		cp.Title = maps.Clone(p.Title)
	}
	if p.Body != nil {
		cp.Body = maps.Clone(p.Body)
	}
	if p.Start != nil {
		t := *p.Start
		cp.Start = &t
	}
	if p.End != nil {
		t := *p.End
		cp.End = &t
	}
	return cp
}

type newsCache struct {
	Version int        `json:"version"`
	ETag    string     `json:"etag,omitempty"`
	Posts   []NewsPost `json:"posts,omitempty"`
	ReadIDs []string   `json:"readIds,omitempty"`
}

func decodeNewsCache(data []byte) (newsCache, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c newsCache
	if err := dec.Decode(&c); err != nil {
		return newsCache{}, err
	}
	var extra any
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return newsCache{}, errors.New("trailing data")
	}
	if c.Version != NewsCacheVersion {
		return newsCache{}, fmt.Errorf("unsupported news cache version %d", c.Version)
	}
	return c, nil
}

// News fetches the game's announcement feed from GET /v1/news using ETag conditional requests,
// caches the feed to the app's data directory (or core.Storage), and tracks per-post read state.
// It is safe for concurrent use and works on every target including web.
type News struct {
	base       *url.URL
	cachePath  string
	storage    core.Storage
	storageKey string
	platform   string
	appVersion string
	locale     string
	http       *http.Client

	mu    sync.RWMutex
	etag  string
	posts []NewsPost
	read  map[string]bool
}

// NewNews creates a News client for opts and loads any previously cached feed and read state.
func NewNews(opts NewsOptions) (*News, error) {
	u, err := url.Parse(opts.URL)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, fmt.Errorf("liveops: news URL %q is not a base URL such as https://economy.example.com", opts.URL)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, fmt.Errorf("liveops: news URL %q must use https", opts.URL)
	}
	u.Path, u.RawPath = strings.TrimSuffix(u.Path, "/"), strings.TrimSuffix(u.RawPath, "/")

	hc := http.DefaultClient
	if opts.HTTPClient != nil {
		hc = opts.HTTPClient
	}
	noRedirect := *hc
	noRedirect.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	cachePath := opts.CachePath
	if cachePath == "" && opts.CacheDir != "" {
		cachePath = filepath.Join(opts.CacheDir, DefaultNewsCacheFile)
	}
	storageKey := opts.StorageKey
	if storageKey == "" {
		storageKey = DefaultNewsCacheKey
	}
	platform := opts.Platform
	if platform == "" {
		if runtime.GOOS == "js" {
			platform = "web"
		} else {
			platform = runtime.GOOS
		}
	}
	n := &News{
		base:       u,
		cachePath:  cachePath,
		storage:    opts.Storage,
		storageKey: storageKey,
		platform:   platform,
		appVersion: opts.AppVersion,
		locale:     opts.Locale,
		http:       &noRedirect,
		read:       make(map[string]bool),
	}
	n.loadCache()
	return n, nil
}

func (n *News) loadCache() {
	var raw []byte
	switch {
	case n.cachePath != "":
		data, err := os.ReadFile(n.cachePath)
		if err != nil {
			return
		}
		raw = data
	case n.storage != (core.Storage{}):
		s, ok := n.storage.GetItem(n.storageKey)
		if !ok || s == "" {
			return
		}
		raw = []byte(s)
	default:
		return
	}
	c, err := decodeNewsCache(raw)
	if err != nil {
		return
	}
	n.etag = c.ETag
	n.posts = make([]NewsPost, len(c.Posts))
	for i, p := range c.Posts {
		n.posts[i] = p.clone()
	}
	for _, id := range c.ReadIDs {
		if id != "" {
			n.read[id] = true
		}
	}
}

func (n *News) saveCacheLocked() error {
	if n.cachePath == "" && n.storage == (core.Storage{}) {
		return nil
	}
	readIDs := make([]string, 0, len(n.read))
	for id := range n.read {
		readIDs = append(readIDs, id)
	}
	sort.Strings(readIDs)
	payload := newsCache{
		Version: NewsCacheVersion,
		ETag:    n.etag,
		Posts:   n.posts,
		ReadIDs: readIDs,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if n.cachePath != "" {
		dir := filepath.Dir(n.cachePath)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		return atomicfile.Write(n.cachePath, data, 0o644)
	}
	return n.storage.SetItem(n.storageKey, string(data))
}

// Fetch requests GET /v1/news with the configured platform, appVersion, locale and cached ETag.
// When the server replies 304 Not Modified, cached posts are returned untouched.
// When the server replies 200 OK, the cache is updated and persisted before returning the new posts.
// On network or HTTP errors, previously cached posts remain available via Posts().
func (n *News) Fetch(ctx context.Context) ([]NewsPost, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	q := url.Values{}
	if n.platform != "" {
		q.Set("platform", n.platform)
	}
	if n.appVersion != "" {
		q.Set("appVersion", n.appVersion)
	}
	if n.locale != "" {
		q.Set("locale", n.locale)
	}
	endpoint := n.base.String() + "/v1/news"
	if enc := q.Encode(); enc != "" {
		endpoint += "?" + enc
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("liveops: news fetch: %w: %v", ErrNewsUnavailable, err)
	}
	n.mu.RLock()
	etag := n.etag
	n.mu.RUnlock()
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := n.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("liveops: news fetch: %w: %v", ErrNewsUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		return n.Posts(), nil
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxNewsResponseBytes+1))
	if err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		return nil, fmt.Errorf("liveops: news fetch: %w: %v", ErrNewsUnavailable, err)
	}
	if len(data) > maxNewsResponseBytes {
		return nil, fmt.Errorf("liveops: news fetch: %w: response too large", ErrNewsUnavailable)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("liveops: news fetch: %w (status %d)", ErrNewsUnavailable, resp.StatusCode)
	}
	var feed struct {
		Posts []NewsPost `json:"posts"`
	}
	if err := json.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("liveops: news fetch: %w: decode: %v", ErrNewsUnavailable, err)
	}
	newETag := resp.Header.Get("ETag")

	n.mu.Lock()
	n.posts = make([]NewsPost, len(feed.Posts))
	for i, p := range feed.Posts {
		n.posts[i] = p.clone()
	}
	n.etag = newETag
	saveErr := n.saveCacheLocked()
	out := n.clonePostsLocked()
	n.mu.Unlock()
	if saveErr != nil {
		return out, saveErr
	}
	return out, nil
}

func (n *News) clonePostsLocked() []NewsPost {
	out := make([]NewsPost, len(n.posts))
	for i, p := range n.posts {
		out[i] = p.clone()
	}
	return out
}

// Posts returns a copy of the currently cached news posts.
func (n *News) Posts() []NewsPost {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.clonePostsLocked()
}

// Unread returns the cached news posts that have not yet been marked read via MarkRead.
func (n *News) Unread() []NewsPost {
	n.mu.RLock()
	defer n.mu.RUnlock()
	var out []NewsPost
	for _, p := range n.posts {
		if !n.read[p.ID] {
			out = append(out, p.clone())
		}
	}
	return out
}

// UnreadCount returns the number of cached news posts not yet marked read.
func (n *News) UnreadCount() int {
	n.mu.RLock()
	defer n.mu.RUnlock()
	count := 0
	for _, p := range n.posts {
		if !n.read[p.ID] {
			count++
		}
	}
	return count
}

// IsRead reports whether the post with ID id has been marked read.
func (n *News) IsRead(id string) bool {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.read[id]
}

// MarkRead records id as read and persists the updated read state to the cache.
func (n *News) MarkRead(id string) error {
	if id == "" {
		return nil
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.read[id] {
		return nil
	}
	n.read[id] = true
	return n.saveCacheLocked()
}

// ETag returns the cached ETag sent in If-None-Match on the next Fetch.
func (n *News) ETag() string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	return n.etag
}

// ReadIDs returns a sorted copy of all post IDs marked read.
func (n *News) ReadIDs() []string {
	n.mu.RLock()
	defer n.mu.RUnlock()
	ids := make([]string, 0, len(n.read))
	for id := range n.read {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}
