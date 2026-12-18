package liveops

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
	"github.com/nsgo-dev/nsgo/core"
)

// RemoteConfigCacheVersion is the JSON schema version of RemoteConfig's on-disk
// and core.Storage cache envelope.
const RemoteConfigCacheVersion = 1

// DefaultRemoteConfigCacheKey is the core.Storage key used by RemoteConfig when
// Storage is set and StorageKey is empty.
const DefaultRemoteConfigCacheKey = "liveops.remoteconfig.cache"

// DefaultRemoteConfigTimeout is the default HTTP timeout for RemoteConfig.Fetch.
const DefaultRemoteConfigTimeout = 10 * time.Second

// DefaultRemoteConfigMaxBytes caps the HTTP response body RemoteConfig.Fetch reads (1 MiB).
const DefaultRemoteConfigMaxBytes = 1 << 20

// ExposureEventName is the analytics event name emitted when a player is exposed
// to an active A/B experiment variant.
const ExposureEventName = "experiment_exposure"

// Sentinel errors returned by RemoteConfig.
var (
	// ErrRemoteConfigTooLarge is returned when a remote config HTTP response exceeds MaxResponseBytes.
	ErrRemoteConfigTooLarge = errors.New("liveops: remote config response exceeds size cap")
	// ErrRemoteConfigUnavailable is returned when fetching remote config fails over the network or with a non-200/304 status.
	ErrRemoteConfigUnavailable = errors.New("liveops: remote config unavailable")
)

const (
	cacheModeDocument = "document"
	cacheModeServer   = "server"
)

type remoteConfigCache struct {
	Version  int    `json:"version"`
	ETag     string `json:"etag,omitempty"`
	Serial   int64  `json:"serial,omitempty"`
	Mode     string `json:"mode"`
	Document string `json:"document,omitempty"`
	Response string `json:"response,omitempty"`
}

// RemoteConfigOptions configures NewRemoteConfig.
type RemoteConfigOptions struct {
	// Endpoint is the HTTPS URL of either a signed remoteconfig.yaml document
	// (such as on a CDN or GET /v1/config/document) or a per-player GET /v1/config
	// server when ServerEvaluated is true. Loopback http:// (localhost, 127.0.0.1,
	// ::1) is permitted for local development and tests. Optional; when empty,
	// RemoteConfig operates offline from Defaults and any verified cache.
	Endpoint string
	// ServerEvaluated switches Fetch to call Endpoint as GET /v1/config returning
	// a signed remoteconfig.ServerResponse JSON payload instead of raw signed YAML.
	ServerEvaluated bool
	// PublicKeys pins one or more Ed25519 public keys used to verify fetched and
	// cached configs. At least one valid 32-byte Ed25519 public key is required.
	PublicKeys []ed25519.PublicKey
	// Defaults supplies embedded fallback keys and defaults shipped with the game
	// binary so offline first launches still return typed YAML defaults.
	Defaults *remoteconfig.Document
	// DefaultsYAML is an alternative to Defaults that parses embedded remoteconfig.yaml bytes.
	DefaultsYAML []byte
	// Identity describes the player and client environment for local evaluation
	// and server targeting hints.
	Identity remoteconfig.Identity
	// Schedule optionally resolves #1333 experiment event windows during local evaluation.
	Schedule *schedule.Schedule
	// CachePath is the file path in the app's data directory used to cache the
	// last verified signed config and ETag across launches.
	CachePath string
	// Storage is an optional core.Storage cache backend used when CachePath is empty
	// (for example on the web target).
	Storage core.Storage
	// StorageKey overrides DefaultRemoteConfigCacheKey when using Storage.
	StorageKey string
	// Analytics optionally receives consent-gated ExposureEventName ("experiment_exposure")
	// events for active experiment assignments. When nil or when consent is not granted,
	// zero exposure events are sent or buffered.
	Analytics *Analytics
	// Token optionally supplies a bearer token attached as Authorization: Bearer <token>.
	Token func(ctx context.Context) (string, error)
	// HTTPClient sends fetch requests; a client with Timeout is used when nil.
	// Redirects are refused on a copy of the client so tokens never leak and HTTPS
	// cannot be downgraded.
	HTTPClient *http.Client
	// Timeout sets the HTTP client timeout when HTTPClient is nil (DefaultRemoteConfigTimeout when <= 0).
	Timeout time.Duration
	// MaxResponseBytes caps the HTTP body size read by Fetch (DefaultRemoteConfigMaxBytes when <= 0).
	MaxResponseBytes int
	// Now overrides the evaluation clock for tests (defaults to time.Now).
	Now func() time.Time
	// OnError optionally receives non-fatal cache load or persistence errors.
	OnError func(error)
}

type stagedConfig struct {
	doc      *remoteconfig.Document
	response *remoteconfig.ServerResponse
	serial   int64
}

type exposureKey struct {
	experiment string
	variant    string
	serial     int64
}

// RemoteConfig fetches, verifies, caches and activates signed remote
// configuration and A/B experiments on game clients.
//
// Fetched updates are verified against pinned Ed25519 PublicKeys, checked
// against serial rollback, cached for offline launches, and staged without
// altering active values until the game calls Activate at a safe boundary
// (such as between levels or on the title screen).
//
// RemoteConfig is safe for concurrent use.
type RemoteConfig struct {
	endpoint        *url.URL
	serverEvaluated bool
	publicKeys      []ed25519.PublicKey
	defaults        *remoteconfig.Document
	defaultResult   *remoteconfig.Result
	cachePath       string
	storage         core.Storage
	hasStorage      bool
	storageKey      string
	analytics       *Analytics
	token           func(context.Context) (string, error)
	httpClient      *http.Client
	maxBytes        int
	now             func() time.Time
	onError         func(error)

	mu                  sync.RWMutex
	cacheMu             sync.Mutex
	cacheSeq            uint64
	exposureMu          sync.Mutex
	identity            remoteconfig.Identity
	schedule            *schedule.Schedule
	etag                string
	highestSerial       int64
	highestSerialDigest [sha256.Size]byte
	hasSerialDigest     bool
	activeDoc           *remoteconfig.Document
	activeResp          *remoteconfig.ServerResponse
	active              *remoteconfig.Result
	pending             *stagedConfig
	pendingReeval       bool
	reportedExposures   map[exposureKey]bool
}

// NewRemoteConfig creates a RemoteConfig client, validating pinned public keys,
// endpoint security, and embedded defaults, and immediately activating the last
// verified cached config when present so offline launches work on frame 1.
func NewRemoteConfig(opts RemoteConfigOptions) (*RemoteConfig, error) {
	if len(opts.PublicKeys) == 0 {
		return nil, errors.New("liveops: remote config requires at least one pinned Ed25519 PublicKey")
	}
	keys := make([]ed25519.PublicKey, len(opts.PublicKeys))
	for i, k := range opts.PublicKeys {
		if len(k) != ed25519.PublicKeySize {
			return nil, fmt.Errorf("liveops: remote config PublicKeys[%d] is not a 32-byte Ed25519 public key", i)
		}
		keys[i] = append(ed25519.PublicKey(nil), k...)
	}

	var endpointURL *url.URL
	if opts.Endpoint != "" {
		u, err := validateRemoteConfigEndpoint(opts.Endpoint)
		if err != nil {
			return nil, err
		}
		endpointURL = u
	}

	var defaultsDoc *remoteconfig.Document
	if opts.Defaults != nil {
		if err := opts.Defaults.Validate(); err != nil {
			return nil, fmt.Errorf("liveops: invalid remote config Defaults: %w", err)
		}
		defaultsDoc = opts.Defaults.Clone()
	} else if len(opts.DefaultsYAML) > 0 {
		parsed, err := remoteconfig.Parse(opts.DefaultsYAML)
		if err != nil {
			return nil, fmt.Errorf("liveops: parse remote config DefaultsYAML: %w", err)
		}
		defaultsDoc = parsed
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultRemoteConfigTimeout
	}
	var hc http.Client
	if opts.HTTPClient != nil {
		hc = *opts.HTTPClient
	} else {
		hc = http.Client{Timeout: timeout}
	}
	hc.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

	maxBytes := opts.MaxResponseBytes
	if maxBytes <= 0 {
		maxBytes = DefaultRemoteConfigMaxBytes
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	storageKey := opts.StorageKey
	if storageKey == "" {
		storageKey = DefaultRemoteConfigCacheKey
	}

	rc := &RemoteConfig{
		endpoint:          endpointURL,
		serverEvaluated:   opts.ServerEvaluated,
		publicKeys:        keys,
		defaults:          defaultsDoc,
		cachePath:         opts.CachePath,
		storage:           opts.Storage,
		hasStorage:        opts.Storage != (core.Storage{}),
		storageKey:        storageKey,
		analytics:         opts.Analytics,
		token:             opts.Token,
		httpClient:        &hc,
		maxBytes:          maxBytes,
		now:               now,
		onError:           opts.OnError,
		identity:          cloneIdentity(opts.Identity),
		schedule:          opts.Schedule,
		reportedExposures: make(map[exposureKey]bool),
	}

	if defaultsDoc != nil {
		rc.defaultResult = defaultsDoc.Evaluate(rc.identity, remoteconfig.EvalOptions{
			Now:      now().UTC(),
			Schedule: opts.Schedule,
		})
		if defaultsDoc.Serial > 0 {
			rc.highestSerial = defaultsDoc.Serial
		}
	} else {
		rc.defaultResult = &remoteconfig.Result{Values: make(map[string]remoteconfig.ResolvedValue)}
	}
	rc.active = rc.defaultResult

	// Load and re-verify any cached signed config so offline launches immediately use the last good document.
	rc.loadCache()
	rc.emitActiveExposures()

	return rc, nil
}

func validateRemoteConfigEndpoint(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("liveops: remote config endpoint %q is not a valid URL", raw)
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && isLoopback(u.Hostname())) {
		return nil, fmt.Errorf("liveops: remote config endpoint %q must use https", raw)
	}
	return u, nil
}

// Fetch downloads the latest signed remote config using ETag conditional
// requests (If-None-Match), enforces MaxResponseBytes and Ed25519 signature
// verification against PublicKeys, refuses serial rollbacks, updates the local
// cache, and stages the update for the next Activate call without modifying
// currently active values.
//
// It returns changed=true when a new verified config was staged, or
// changed=false, err=nil when the server returned 304 Not Modified.
func (rc *RemoteConfig) Fetch(ctx context.Context) (bool, error) {
	if rc == nil || rc.endpoint == nil {
		return false, fmt.Errorf("%w: no endpoint configured", ErrRemoteConfigUnavailable)
	}
	if ctx == nil {
		ctx = context.Background()
	}

	rc.mu.RLock()
	etag := rc.etag
	id := cloneIdentity(rc.identity)
	rc.mu.RUnlock()

	reqURL := *rc.endpoint
	if rc.serverEvaluated {
		q := reqURL.Query()
		if id.Platform != "" {
			q.Set("platform", id.Platform)
		}
		if id.AppVersion != "" {
			q.Set("app_version", id.AppVersion)
		}
		if id.Locale != "" {
			q.Set("locale", id.Locale)
		}
		if id.Country != "" {
			q.Set("country", id.Country)
		}
		reqURL.RawQuery = q.Encode()
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL.String(), nil)
	if err != nil {
		return false, fmt.Errorf("%w: %v", ErrRemoteConfigUnavailable, err)
	}
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if rc.serverEvaluated && id.InstallID != "" {
		req.Header.Set("X-Install-ID", id.InstallID)
	}
	if rc.token != nil {
		tok, err := rc.token(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return false, ctx.Err()
			}
			return false, fmt.Errorf("%w: token: %v", ErrRemoteConfigUnavailable, err)
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
	}

	resp, err := rc.httpClient.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, fmt.Errorf("%w: %v", ErrRemoteConfigUnavailable, err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode == http.StatusNotModified {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return false, nil
	}
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return false, fmt.Errorf("%w: HTTP %d", ErrRemoteConfigUnavailable, resp.StatusCode)
	}

	body, err := io.ReadAll(io.LimitReader(resp.Body, int64(rc.maxBytes)+1))
	if err != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		return false, fmt.Errorf("%w: read body: %v", ErrRemoteConfigUnavailable, err)
	}
	if len(body) > rc.maxBytes {
		return false, fmt.Errorf("%w (%d bytes limit)", ErrRemoteConfigTooLarge, rc.maxBytes)
	}

	respETag := strings.TrimSpace(resp.Header.Get("ETag"))

	if rc.serverEvaluated {
		sr, err := remoteconfig.DecodeServerResponse(body)
		if err != nil {
			return false, err
		}
		if err := remoteconfig.VerifyResponse(sr, rc.publicKeys...); err != nil {
			return false, err
		}
		rc.mu.Lock()
		if rc.highestSerial > 0 && sr.Serial < rc.highestSerial {
			rc.mu.Unlock()
			return false, fmt.Errorf("%w: fetched serial %d < current %d", remoteconfig.ErrRollback, sr.Serial, rc.highestSerial)
		}
		if sr.Serial > rc.highestSerial {
			rc.highestSerial = sr.Serial
		}
		rc.etag = respETag
		rc.pending = &stagedConfig{response: sr, serial: sr.Serial}
		rc.pendingReeval = false
		rc.cacheSeq++
		cacheSeq := rc.cacheSeq
		rc.mu.Unlock()

		rc.saveCache(cacheSeq, remoteConfigCache{
			Version:  RemoteConfigCacheVersion,
			ETag:     respETag,
			Serial:   sr.Serial,
			Mode:     cacheModeServer,
			Response: string(body),
		})
		return true, nil
	}

	doc, err := remoteconfig.VerifyBytes(body, rc.publicKeys...)
	if err != nil {
		return false, err
	}
	canonical, err := remoteconfig.CanonicalBytes(doc)
	if err != nil {
		return false, err
	}
	digest := sha256.Sum256(canonical)

	rc.mu.Lock()
	if rc.highestSerial > 0 {
		if doc.Serial < rc.highestSerial {
			rc.mu.Unlock()
			return false, fmt.Errorf("%w: fetched serial %d < current %d", remoteconfig.ErrRollback, doc.Serial, rc.highestSerial)
		}
		if doc.Serial == rc.highestSerial && rc.hasSerialDigest {
			if digest != rc.highestSerialDigest {
				rc.mu.Unlock()
				return false, fmt.Errorf("%w: fetched serial %d conflicts with already accepted document", remoteconfig.ErrRollback, doc.Serial)
			}
			if respETag != "" {
				rc.etag = respETag
			}
			rc.mu.Unlock()
			return false, nil
		}
	}
	if doc.Serial > rc.highestSerial || (doc.Serial > 0 && !rc.hasSerialDigest) {
		rc.highestSerial = doc.Serial
		rc.highestSerialDigest = digest
		rc.hasSerialDigest = true
	}
	rc.etag = respETag
	rc.pending = &stagedConfig{doc: doc, serial: doc.Serial}
	rc.pendingReeval = false
	rc.cacheSeq++
	cacheSeq := rc.cacheSeq
	rc.mu.Unlock()

	rc.saveCache(cacheSeq, remoteConfigCache{
		Version:  RemoteConfigCacheVersion,
		ETag:     respETag,
		Serial:   doc.Serial,
		Mode:     cacheModeDocument,
		Document: string(body),
	})
	return true, nil
}

// Activate atomically swaps any staged config (or identity/schedule update)
// into the active set so getters reflect the new values and exposure events are
// dispatched through Analytics (when consent permits). It returns true if active
// state was updated.
func (rc *RemoteConfig) Activate() bool {
	if rc == nil {
		return false
	}
	rc.mu.Lock()
	if rc.pending == nil && !rc.pendingReeval {
		rc.mu.Unlock()
		return false
	}
	now := rc.now().UTC()
	if rc.pending != nil {
		if rc.pending.response != nil {
			rc.activeResp = rc.pending.response
			rc.activeDoc = nil
			rc.active = rc.mergeWithDefaults(rc.pending.response.Result())
		} else if rc.pending.doc != nil {
			rc.activeDoc = rc.pending.doc
			rc.activeResp = nil
			evaluated := rc.pending.doc.Evaluate(rc.identity, remoteconfig.EvalOptions{
				Now:      now,
				Schedule: rc.schedule,
			})
			rc.active = rc.mergeWithDefaults(evaluated)
		}
		rc.pending = nil
		rc.pendingReeval = false
	} else if rc.pendingReeval {
		rc.pendingReeval = false
		if rc.activeDoc != nil {
			evaluated := rc.activeDoc.Evaluate(rc.identity, remoteconfig.EvalOptions{
				Now:      now,
				Schedule: rc.schedule,
			})
			rc.active = rc.mergeWithDefaults(evaluated)
		} else if rc.defaults != nil && rc.activeResp == nil {
			rc.active = rc.defaults.Evaluate(rc.identity, remoteconfig.EvalOptions{
				Now:      now,
				Schedule: rc.schedule,
			})
		}
	}
	rc.mu.Unlock()

	rc.emitActiveExposures()
	return true
}

// FetchAndActivate fetches the latest signed config and activates it when new
// data arrived. Intended for app startup before gameplay begins.
func (rc *RemoteConfig) FetchAndActivate(ctx context.Context) (bool, error) {
	changed, err := rc.Fetch(ctx)
	if err != nil {
		return false, err
	}
	if !changed {
		return false, nil
	}
	return rc.Activate(), nil
}

// SetIdentity updates the player identity for subsequent Fetch calls and stages
// a local re-evaluation for the next Activate call without mutating currently
// active values mid-level.
func (rc *RemoteConfig) SetIdentity(id remoteconfig.Identity) {
	if rc == nil {
		return
	}
	rc.mu.Lock()
	rc.identity = cloneIdentity(id)
	if !rc.serverEvaluated {
		rc.pendingReeval = true
	}
	rc.mu.Unlock()
}

// SetSchedule updates the #1333 schedule used to evaluate experiment event
// windows and stages a re-evaluation for the next Activate call.
func (rc *RemoteConfig) SetSchedule(sched *schedule.Schedule) {
	if rc == nil {
		return
	}
	rc.mu.Lock()
	rc.schedule = sched
	if !rc.serverEvaluated {
		rc.pendingReeval = true
	}
	rc.mu.Unlock()
}

// HasPending reports whether Fetch, SetIdentity or SetSchedule has staged
// changes waiting for Activate.
func (rc *RemoteConfig) HasPending() bool {
	if rc == nil {
		return false
	}
	rc.mu.RLock()
	has := rc.pending != nil || rc.pendingReeval
	rc.mu.RUnlock()
	return has
}

// Serial returns the serial number of the currently active config (0 when unset).
func (rc *RemoteConfig) Serial() int64 {
	if rc == nil {
		return 0
	}
	rc.mu.RLock()
	var s int64
	if rc.active != nil {
		s = rc.active.Serial
	}
	rc.mu.RUnlock()
	return s
}

// Bool returns the active boolean value for key, falling back to the YAML
// default or false when undeclared or of another type.
func (rc *RemoteConfig) Bool(key string) bool {
	if rc == nil {
		return false
	}
	rc.mu.RLock()
	res := rc.active
	rc.mu.RUnlock()
	return res.Bool(key, false)
}

// Int returns the active int64 value for key, falling back to the YAML default
// or 0 when undeclared or of another type.
func (rc *RemoteConfig) Int(key string) int64 {
	if rc == nil {
		return 0
	}
	rc.mu.RLock()
	res := rc.active
	rc.mu.RUnlock()
	return res.Int(key, 0)
}

// Float returns the active float64 value for key, falling back to the YAML
// default or 0 when undeclared or of another type.
func (rc *RemoteConfig) Float(key string) float64 {
	if rc == nil {
		return 0
	}
	rc.mu.RLock()
	res := rc.active
	rc.mu.RUnlock()
	return res.Float(key, 0)
}

// String returns the active string value for key, falling back to the YAML
// default or "" when undeclared or of another type.
func (rc *RemoteConfig) String(key string) string {
	if rc == nil {
		return ""
	}
	rc.mu.RLock()
	res := rc.active
	rc.mu.RUnlock()
	return res.String(key, "")
}

// Lookup returns the active resolved value and provenance for key.
func (rc *RemoteConfig) Lookup(key string) (remoteconfig.ResolvedValue, bool) {
	if rc == nil {
		return remoteconfig.ResolvedValue{}, false
	}
	rc.mu.RLock()
	res := rc.active
	rc.mu.RUnlock()
	return res.Lookup(key)
}

// UpdateRequired reports whether the active config's minAppVersion requires the
// player to update, along with the minimum version and store link.
func (rc *RemoteConfig) UpdateRequired() (remoteconfig.UpdateInfo, bool) {
	if rc == nil {
		return remoteconfig.UpdateInfo{}, false
	}
	rc.mu.RLock()
	res := rc.active
	rc.mu.RUnlock()
	if res == nil || res.Update == nil {
		return remoteconfig.UpdateInfo{}, false
	}
	return *res.Update, res.Update.Required
}

// Exposures returns a copy of the active experiment assignments.
func (rc *RemoteConfig) Exposures() []remoteconfig.Exposure {
	if rc == nil {
		return nil
	}
	rc.mu.RLock()
	res := rc.active
	rc.mu.RUnlock()
	if res == nil || len(res.Exposures) == 0 {
		return nil
	}
	return append([]remoteconfig.Exposure(nil), res.Exposures...)
}

// ReportExposures attempts to emit ExposureEventName ("experiment_exposure")
// events for any active experiment assignments that have not yet been reported
// to Analytics (for example after the player grants analytics consent). It
// returns the number of newly sent exposure events.
func (rc *RemoteConfig) ReportExposures() int {
	if rc == nil {
		return 0
	}
	return rc.emitActiveExposures()
}

func (rc *RemoteConfig) emitActiveExposures() int {
	if rc.analytics == nil {
		return 0
	}
	rc.exposureMu.Lock()
	defer rc.exposureMu.Unlock()

	rc.mu.RLock()
	res := rc.active
	if res == nil || len(res.Exposures) == 0 {
		rc.mu.RUnlock()
		return 0
	}
	serial := res.Serial
	var toSend []remoteconfig.Exposure
	for _, exp := range res.Exposures {
		k := exposureKey{experiment: exp.ExperimentID, variant: exp.VariantID, serial: serial}
		if !rc.reportedExposures[k] {
			toSend = append(toSend, exp)
		}
	}
	rc.mu.RUnlock()

	sent := 0
	for _, exp := range toSend {
		props := map[string]any{
			"experiment": exp.ExperimentID,
			"variant":    exp.VariantID,
			"bucket":     exp.Bucket,
		}
		if serial > 0 {
			props["serial"] = serial
		}
		// Only mark as reported when Analytics.Track actually accepted it (i.e. consent allowed).
		if rc.analytics.Track(ExposureEventName, props) {
			rc.mu.Lock()
			rc.reportedExposures[exposureKey{experiment: exp.ExperimentID, variant: exp.VariantID, serial: serial}] = true
			rc.mu.Unlock()
			sent++
		}
	}
	return sent
}

func (rc *RemoteConfig) mergeWithDefaults(res *remoteconfig.Result) *remoteconfig.Result {
	if res == nil {
		res = &remoteconfig.Result{Values: make(map[string]remoteconfig.ResolvedValue)}
	}
	if rc.defaults == nil {
		return res
	}
	merged := &remoteconfig.Result{
		Serial:    res.Serial,
		Values:    make(map[string]remoteconfig.ResolvedValue, len(rc.defaults.Keys)+len(res.Values)),
		Exposures: append([]remoteconfig.Exposure(nil), res.Exposures...),
		Update:    res.Update,
	}
	for _, k := range rc.defaults.Keys {
		merged.Values[k.Name] = remoteconfig.ResolvedValue{
			Type:   k.Type,
			Value:  k.Default,
			Source: remoteconfig.SourceDefault,
		}
	}
	for k, v := range res.Values {
		merged.Values[k] = v
	}
	return merged
}

func (rc *RemoteConfig) loadCache() {
	raw, ok := rc.readCacheBytes()
	if !ok || len(raw) == 0 {
		return
	}
	c, err := decodeRemoteConfigCache(raw)
	if err != nil {
		rc.reportError(err)
		return
	}
	switch c.Mode {
	case cacheModeDocument:
		if rc.serverEvaluated {
			return
		}
		doc, err := remoteconfig.VerifyBytes([]byte(c.Document), rc.publicKeys...)
		if err != nil {
			rc.reportError(err)
			return
		}
		if rc.highestSerial > 0 && doc.Serial < rc.highestSerial {
			rc.reportError(fmt.Errorf("%w: cached serial %d < defaults %d", remoteconfig.ErrRollback, doc.Serial, rc.highestSerial))
			return
		}
		canonical, err := remoteconfig.CanonicalBytes(doc)
		if err != nil {
			rc.reportError(err)
			return
		}
		evaluated := doc.Evaluate(rc.identity, remoteconfig.EvalOptions{
			Now:      rc.now().UTC(),
			Schedule: rc.schedule,
		})
		rc.activeDoc = doc
		rc.active = rc.mergeWithDefaults(evaluated)
		rc.etag = c.ETag
		if doc.Serial >= rc.highestSerial && doc.Serial > 0 {
			rc.highestSerial = doc.Serial
			rc.highestSerialDigest = sha256.Sum256(canonical)
			rc.hasSerialDigest = true
		}
	case cacheModeServer:
		if !rc.serverEvaluated {
			return
		}
		sr, err := remoteconfig.DecodeServerResponse([]byte(c.Response))
		if err != nil {
			rc.reportError(err)
			return
		}
		if err := remoteconfig.VerifyResponse(sr, rc.publicKeys...); err != nil {
			rc.reportError(err)
			return
		}
		if rc.highestSerial > 0 && sr.Serial < rc.highestSerial {
			rc.reportError(fmt.Errorf("%w: cached serial %d < defaults %d", remoteconfig.ErrRollback, sr.Serial, rc.highestSerial))
			return
		}
		rc.activeResp = sr
		rc.active = rc.mergeWithDefaults(sr.Result())
		rc.etag = c.ETag
		if sr.Serial > rc.highestSerial {
			rc.highestSerial = sr.Serial
		}
	default:
		rc.reportError(fmt.Errorf("liveops: unknown remote config cache mode %q", c.Mode))
	}
}

func (rc *RemoteConfig) readCacheBytes() ([]byte, bool) {
	if rc.cachePath != "" {
		data, err := os.ReadFile(rc.cachePath)
		if err != nil {
			if !errors.Is(err, os.ErrNotExist) {
				rc.reportError(err)
			}
			return nil, false
		}
		return data, true
	}
	if rc.hasStorage {
		raw, ok := rc.storage.GetItem(rc.storageKey)
		if !ok {
			return nil, false
		}
		return []byte(raw), true
	}
	return nil, false
}

func (rc *RemoteConfig) saveCache(seq uint64, c remoteConfigCache) {
	if rc.cachePath == "" && !rc.hasStorage {
		return
	}
	data, err := json.Marshal(c)
	if err != nil {
		rc.reportError(err)
		return
	}
	rc.cacheMu.Lock()
	defer rc.cacheMu.Unlock()
	rc.mu.RLock()
	latest := rc.cacheSeq
	rc.mu.RUnlock()
	if seq != latest {
		return
	}
	if rc.cachePath != "" {
		if err := os.MkdirAll(filepath.Dir(rc.cachePath), 0o700); err != nil {
			rc.reportError(err)
			return
		}
		if err := writeFileAtomic(rc.cachePath, append(data, '\n'), 0o600); err != nil {
			rc.reportError(err)
		}
		return
	}
	if rc.hasStorage {
		if err := rc.storage.SetItem(rc.storageKey, string(data)); err != nil {
			rc.reportError(err)
		}
	}
}

func (rc *RemoteConfig) reportError(err error) {
	if rc.onError != nil && err != nil {
		rc.onError(err)
	}
}

func decodeRemoteConfigCache(data []byte) (remoteConfigCache, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return remoteConfigCache{}, errors.New("liveops: empty remote config cache")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var c remoteConfigCache
	if err := dec.Decode(&c); err != nil {
		return remoteConfigCache{}, fmt.Errorf("liveops: decode remote config cache: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return remoteConfigCache{}, errors.New("liveops: trailing data in remote config cache")
	}
	if c.Version != RemoteConfigCacheVersion {
		return remoteConfigCache{}, fmt.Errorf("liveops: unsupported remote config cache version %d (want %d)", c.Version, RemoteConfigCacheVersion)
	}
	if c.Serial < 0 {
		return remoteConfigCache{}, fmt.Errorf("liveops: negative serial %d in remote config cache", c.Serial)
	}
	switch c.Mode {
	case cacheModeDocument:
		if c.Document == "" {
			return remoteConfigCache{}, errors.New("liveops: remote config cache missing document")
		}
	case cacheModeServer:
		if c.Response == "" {
			return remoteConfigCache{}, errors.New("liveops: remote config cache missing response")
		}
	default:
		return remoteConfigCache{}, fmt.Errorf("liveops: invalid remote config cache mode %q", c.Mode)
	}
	return c, nil
}

func cloneIdentity(id remoteconfig.Identity) remoteconfig.Identity {
	cp := id
	if len(id.Properties) > 0 {
		cp.Properties = cloneMap(id.Properties)
	}
	return cp
}
