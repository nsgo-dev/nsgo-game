package remoteconfig

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/internal/cors"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

// ServerResponseVersion is the JSON wire schema version returned by GET /v1/config.
const ServerResponseVersion = 1

// TokenVerifier verifies a bearer account token. *authtoken.Verifier implements it.
type TokenVerifier interface {
	Verify(token string) (authtoken.Claims, error)
}

// ProfileProvider looks up per-account first-seen timestamps and custom scalar
// properties (#1646), such as *analytics.Service or an analytics.Sink.
type ProfileProvider interface {
	Profile(ctx context.Context, account string) (analytics.AccountProfile, error)
}

// ServerResponse is the JSON payload returned by GET /v1/config. Its signature proves the server produced it but does not bind it to a player: it covers no account, install ID or issue time, so HTTPS, not the signature, ties a response to the request that asked for it.
type ServerResponse struct {
	Version   int                      `json:"version"`
	Serial    int64                    `json:"serial,omitempty"`
	Values    map[string]ResolvedValue `json:"values"`
	Exposures []Exposure               `json:"exposures,omitempty"`
	Update    *UpdateInfo              `json:"update,omitempty"`
	Signature string                   `json:"signature,omitempty"`
}

// Result converts resp into a *Result with typed getters.
func (resp *ServerResponse) Result() *Result {
	if resp == nil {
		return &Result{Values: make(map[string]ResolvedValue)}
	}
	vals := make(map[string]ResolvedValue, len(resp.Values))
	for k, v := range resp.Values {
		vals[k] = v
	}
	var exps []Exposure
	if len(resp.Exposures) > 0 {
		exps = append([]Exposure(nil), resp.Exposures...)
	}
	var upd *UpdateInfo
	if resp.Update != nil {
		u := *resp.Update
		upd = &u
	}
	return &Result{
		Serial:    resp.Serial,
		Values:    vals,
		Exposures: exps,
		Update:    upd,
	}
}

// SignResponse computes an Ed25519 signature over resp's canonical unsigned JSON
// bytes (with domain separator "nsgo-remoteconfig-eval-v1"), stores it in
// resp.Signature and returns it.
func SignResponse(resp *ServerResponse, key ed25519.PrivateKey) (string, error) {
	if resp == nil {
		return "", errors.New("remoteconfig: nil server response")
	}
	if len(key) != ed25519.PrivateKeySize {
		return "", errors.New("remoteconfig: not an Ed25519 private key")
	}
	canonical, err := canonicalResponseJSON(resp)
	if err != nil {
		return "", err
	}
	sig := signPayload(evaluationSignatureDomain, canonical, key)
	resp.Signature = sig
	return sig, nil
}

// VerifyResponse verifies resp.Signature against one or more pinned Ed25519 public keys.
func VerifyResponse(resp *ServerResponse, keys ...ed25519.PublicKey) error {
	if resp == nil {
		return ErrInvalidSignature
	}
	if resp.Signature == "" {
		return ErrMissingSignature
	}
	canonical, err := canonicalResponseJSON(resp)
	if err != nil {
		return err
	}
	return verifyPayload(evaluationSignatureDomain, canonical, resp.Signature, keys)
}

// DecodeServerResponse strictly decodes a GET /v1/config JSON payload, refusing
// unknown fields, trailing JSON values, unsupported versions and type mismatches.
func DecodeServerResponse(data []byte) (*ServerResponse, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("remoteconfig: empty server response")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	dec.UseNumber()
	var resp ServerResponse
	if err := dec.Decode(&resp); err != nil {
		return nil, fmt.Errorf("remoteconfig: decode server response: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, errors.New("remoteconfig: trailing data in server response")
	}
	if resp.Version != ServerResponseVersion {
		return nil, fmt.Errorf("remoteconfig: unsupported server response version %d (want %d)", resp.Version, ServerResponseVersion)
	}
	if resp.Serial < 0 {
		return nil, fmt.Errorf("remoteconfig: negative serial %d in server response", resp.Serial)
	}
	if resp.Values == nil {
		resp.Values = make(map[string]ResolvedValue)
	}
	for k, rv := range resp.Values {
		if !rv.Type.Valid() {
			return nil, fmt.Errorf("remoteconfig: response key %q has unsupported type %q", k, rv.Type)
		}
		norm, err := normalizeTypedValue(rv.Type, rv.Value)
		if err != nil {
			return nil, fmt.Errorf("remoteconfig: response key %q: %w", k, err)
		}
		rv.Value = norm
		resp.Values[k] = rv
	}
	return &resp, nil
}

func canonicalResponseJSON(resp *ServerResponse) ([]byte, error) {
	cp := *resp
	cp.Signature = ""
	if cp.Values == nil {
		cp.Values = map[string]ResolvedValue{}
	}
	return json.Marshal(cp)
}

// ServiceOptions configures a self-hosted remote config evaluation Service.
type ServiceOptions struct {
	// Document provides an initial in-memory config document (used when Path is empty).
	Document *Document
	// Path points to a remoteconfig.yaml file on disk. When set, NewService loads
	// it on startup and Reload (or AutoReload) swaps in updates without restarting.
	Path string
	// VerifyKeys optionally requires every document loaded from Path or passed via
	// Document to carry a valid Ed25519 signature from one of these public keys.
	VerifyKeys []ed25519.PublicKey
	// AutoReload checks the metadata of Path and SchedulePath before serving and reloads a file whenever its size or modification time changes. When a file fails to load, its last good version stays active and OnReloadError is invoked once for that change; the file is not read again until it changes.
	AutoReload bool
	// OnReloadError optionally receives errors encountered during AutoReload.
	OnReloadError func(error)
	// Schedule optionally resolves #1333 experiment event windows.
	Schedule *schedule.Schedule
	// SchedulePath optionally loads and reloads a schedule.yaml file alongside Path.
	SchedulePath string
	// Tokens verifies Authorization: Bearer <token> headers on GET /v1/config.
	Tokens TokenVerifier
	// RequireAuth refuses unauthenticated GET /v1/config requests when true.
	// When false, anonymous requests are allowed while any present Authorization
	// header is still strictly verified.
	RequireAuth bool
	// Profiles optionally enriches authenticated accounts with AccountCreated
	// (from FirstSeen) and custom per-account properties (#1646).
	Profiles ProfileProvider
	// SigningKey optionally signs GET /v1/config JSON responses with Ed25519 so
	// clients pinning the public key can verify per-player server evaluations too.
	SigningKey ed25519.PrivateKey
	// AllowedOrigins sets browser CORS origins permitted by Handler().
	AllowedOrigins []string
	// Now overrides the service clock for tests (defaults to time.Now).
	Now func() time.Time
}

type fileMeta struct {
	modTime time.Time
	size    int64
}

func (m fileMeta) equal(o fileMeta) bool {
	return m.size == o.size && m.modTime.Equal(o.modTime)
}

// Service evaluates a live remoteconfig.yaml document for players behind
// GET /v1/config (per-player resolved JSON with ETag) and GET /v1/config/document
// (canonical YAML with ETag), supporting atomic hot-reload without restarting.
type Service struct {
	path           string
	schedulePath   string
	verifyKeys     []ed25519.PublicKey
	autoReload     bool
	onReloadError  func(error)
	tokens         TokenVerifier
	requireAuth    bool
	profiles       ProfileProvider
	signingKey     ed25519.PrivateKey
	allowedOrigins []string
	now            func() time.Time

	mu           sync.RWMutex
	reloadMu     sync.Mutex
	doc          *Document
	rawDoc       []byte
	docETag      string
	docMeta      fileMeta
	sched        *schedule.Schedule
	scheduleMeta fileMeta
}

// NewService constructs a remoteconfig evaluation Service. Either opts.Path or
// opts.Document must be provided.
func NewService(opts ServiceOptions) (*Service, error) {
	if opts.Path == "" && opts.Document == nil {
		return nil, errors.New("remoteconfig: ServiceOptions requires Path or Document")
	}
	if opts.RequireAuth && opts.Tokens == nil {
		return nil, errors.New("remoteconfig: RequireAuth needs ServiceOptions.Tokens")
	}
	if len(opts.SigningKey) != 0 && len(opts.SigningKey) != ed25519.PrivateKeySize {
		return nil, errors.New("remoteconfig: SigningKey is not an Ed25519 private key")
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s := &Service{
		path:           opts.Path,
		schedulePath:   opts.SchedulePath,
		verifyKeys:     append([]ed25519.PublicKey(nil), opts.VerifyKeys...),
		autoReload:     opts.AutoReload,
		onReloadError:  opts.OnReloadError,
		tokens:         opts.Tokens,
		requireAuth:    opts.RequireAuth,
		profiles:       opts.Profiles,
		signingKey:     append(ed25519.PrivateKey(nil), opts.SigningKey...),
		allowedOrigins: append([]string(nil), opts.AllowedOrigins...),
		now:            now,
		sched:          opts.Schedule,
	}

	if opts.Path != "" {
		if err := s.Reload(); err != nil {
			return nil, err
		}
	} else {
		doc := opts.Document.Clone()
		if err := doc.normalizeAndValidate(); err != nil {
			return nil, err
		}
		if len(s.verifyKeys) > 0 {
			if err := Verify(doc, s.verifyKeys...); err != nil {
				return nil, err
			}
		}
		raw, err := Marshal(doc)
		if err != nil {
			return nil, err
		}
		s.doc = doc
		s.rawDoc = raw
		s.docETag = strongETag(raw)
		if s.schedulePath != "" {
			if err := s.reloadSchedule(true); err != nil {
				return nil, err
			}
		}
	}
	return s, nil
}

// Reload atomically reloads the document from ServiceOptions.Path and the schedule from ServiceOptions.SchedulePath when set, without restarting the server. The two files load independently: whichever one fails to read, parse, validate or verify keeps its previous good version active while the other is still swapped in, and the errors are returned joined.
func (s *Service) Reload() error {
	s.reloadMu.Lock()
	defer s.reloadMu.Unlock()
	return s.reloadLocked(true)
}

// reloadLocked reloads the document and schedule files; s.reloadMu must be held. When force is false a file whose size and modification time match the last attempt is skipped. Every attempt records the file's metadata, even a failed one, so a broken file is re-read only after it changes again instead of on every request.
func (s *Service) reloadLocked(force bool) error {
	var errs []error
	if s.path != "" {
		if err := s.reloadDocument(force); err != nil {
			errs = append(errs, err)
		}
	}
	if s.schedulePath != "" {
		if err := s.reloadSchedule(force); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) reloadDocument(force bool) error {
	info, err := os.Stat(s.path)
	if err != nil {
		return fmt.Errorf("remoteconfig: stat %s: %w", s.path, err)
	}
	meta := fileMeta{modTime: info.ModTime(), size: info.Size()}
	s.mu.RLock()
	unchanged := meta.equal(s.docMeta)
	s.mu.RUnlock()
	if !force && unchanged {
		return nil
	}
	s.mu.Lock()
	s.docMeta = meta
	s.mu.Unlock()
	data, err := os.ReadFile(s.path)
	if err != nil {
		return fmt.Errorf("remoteconfig: read %s: %w", s.path, err)
	}
	var doc *Document
	if len(s.verifyKeys) > 0 {
		doc, err = VerifyBytes(data, s.verifyKeys...)
	} else {
		doc, err = Parse(data)
	}
	if err != nil {
		return err
	}
	raw, err := Marshal(doc)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.doc = doc
	s.rawDoc = raw
	s.docETag = strongETag(raw)
	s.mu.Unlock()
	return nil
}

func (s *Service) reloadSchedule(force bool) error {
	info, err := os.Stat(s.schedulePath)
	if err != nil {
		return fmt.Errorf("remoteconfig: stat schedule %s: %w", s.schedulePath, err)
	}
	meta := fileMeta{modTime: info.ModTime(), size: info.Size()}
	s.mu.RLock()
	unchanged := meta.equal(s.scheduleMeta)
	s.mu.RUnlock()
	if !force && unchanged {
		return nil
	}
	s.mu.Lock()
	s.scheduleMeta = meta
	s.mu.Unlock()
	data, err := os.ReadFile(s.schedulePath)
	if err != nil {
		return fmt.Errorf("remoteconfig: read schedule %s: %w", s.schedulePath, err)
	}
	sc, err := schedule.Load(data)
	if err != nil {
		return err
	}
	s.mu.Lock()
	s.sched = sc
	s.mu.Unlock()
	return nil
}

func (s *Service) maybeAutoReload() {
	if !s.autoReload || (s.path == "" && s.schedulePath == "") {
		return
	}
	s.mu.RLock()
	docMeta := s.docMeta
	schedMeta := s.scheduleMeta
	s.mu.RUnlock()
	if !fileChanged(s.path, docMeta) && !fileChanged(s.schedulePath, schedMeta) {
		return
	}
	// Requests that saw the same change queue on reloadMu; reloadLocked(false) re-checks the metadata so only the first of them reads and parses the files.
	s.reloadMu.Lock()
	err := s.reloadLocked(false)
	s.reloadMu.Unlock()
	if err != nil && s.onReloadError != nil {
		s.onReloadError(err)
	}
}

// fileChanged reports whether path exists and its size or modification time differs from meta.
func fileChanged(path string, meta fileMeta) bool {
	if path == "" {
		return false
	}
	info, err := os.Stat(path)
	if err != nil {
		return false
	}
	return !meta.equal(fileMeta{modTime: info.ModTime(), size: info.Size()})
}

// Document returns a defensive copy of the currently active Document.
func (s *Service) Document() *Document {
	s.maybeAutoReload()
	s.mu.RLock()
	doc := s.doc
	s.mu.RUnlock()
	return doc.Clone()
}

// Evaluate resolves the active Document for identity, enriching authenticated
// accounts from ServiceOptions.Profiles when configured.
func (s *Service) Evaluate(ctx context.Context, identity Identity) (*Result, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	s.maybeAutoReload()

	if identity.AccountID != "" && s.profiles != nil {
		profile, err := s.profiles.Profile(ctx, identity.AccountID)
		if err == nil {
			if identity.AccountCreated.IsZero() && !profile.FirstSeen.IsZero() {
				identity.AccountCreated = profile.FirstSeen
			}
			if len(profile.Properties) > 0 {
				merged := make(map[string]any, len(profile.Properties)+len(identity.Properties))
				for k, v := range profile.Properties {
					merged[k] = v
				}
				for k, v := range identity.Properties {
					merged[k] = v
				}
				identity.Properties = merged
			}
		} else if !errors.Is(err, analytics.ErrProfileNotFound) {
			return nil, err
		}
	}

	s.mu.RLock()
	doc := s.doc
	sched := s.sched
	s.mu.RUnlock()

	return doc.Evaluate(identity, EvalOptions{
		Now:      s.now().UTC(),
		Schedule: sched,
	}), nil
}

type httpErrorResponse struct {
	Error string `json:"error"`
}

// Handler serves the remote config HTTP contract:
//
//	GET /v1/config           per-player evaluated JSON values with ETag / If-None-Match
//	GET /v1/config/document  active canonical remoteconfig.yaml with ETag / If-None-Match
//
// GET /v1/config verifies an optional Authorization: Bearer <token> header with
// ServiceOptions.Tokens (or requires one when ServiceOptions.RequireAuth is
// true), accepts an install ID via X-Install-ID or install_id, and reads client
// targeting hints from query parameters (platform, app_version, locale, country)
// or matching X-* headers.
//
// The handler can be served standalone or mounted into pkg/online/backend via
// backend.Mount("/remoteconfig", svc.Handler()).
func (s *Service) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/config", s.handleConfig)
	mux.HandleFunc("GET /v1/config/document", s.handleDocument)
	return cors.Wrap(mux, cors.Policy{
		Origins: s.allowedOrigins,
		Methods: []string{http.MethodGet},
		Headers: []string{"Authorization", "If-None-Match", "X-Install-ID", "X-Platform", "X-App-Version", "X-Locale", "X-Country"},
	})
}

func (s *Service) handleConfig(w http.ResponseWriter, r *http.Request) {
	account, ok := s.authenticate(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	installID := firstNonEmpty(r.Header.Get("X-Install-ID"), q.Get("install_id"))
	if len(installID) > maxIdentifierLen || strings.ContainsRune(installID, 0) {
		writeJSONResponse(w, http.StatusBadRequest, httpErrorResponse{Error: "invalid_install_id"})
		return
	}
	platform := firstNonEmpty(q.Get("platform"), r.Header.Get("X-Platform"))
	appVersion := firstNonEmpty(q.Get("app_version"), r.Header.Get("X-App-Version"))
	locale := firstNonEmpty(q.Get("locale"), r.Header.Get("X-Locale"))
	country := firstNonEmpty(q.Get("country"), r.Header.Get("X-Country"))
	if len(platform) > 64 || len(appVersion) > 64 || len(locale) > 64 || len(country) > 8 {
		writeJSONResponse(w, http.StatusBadRequest, httpErrorResponse{Error: "invalid_identity"})
		return
	}

	res, err := s.Evaluate(r.Context(), Identity{
		AccountID:  account,
		InstallID:  installID,
		Platform:   platform,
		AppVersion: appVersion,
		Locale:     locale,
		Country:    country,
	})
	if err != nil {
		writeJSONResponse(w, http.StatusInternalServerError, httpErrorResponse{Error: "internal"})
		return
	}

	payload := ServerResponse{
		Version:   ServerResponseVersion,
		Serial:    res.Serial,
		Values:    res.Values,
		Exposures: res.Exposures,
		Update:    res.Update,
	}
	if len(s.signingKey) == ed25519.PrivateKeySize {
		if _, err := SignResponse(&payload, s.signingKey); err != nil {
			writeJSONResponse(w, http.StatusInternalServerError, httpErrorResponse{Error: "internal"})
			return
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		writeJSONResponse(w, http.StatusInternalServerError, httpErrorResponse{Error: "internal"})
		return
	}
	body = append(body, '\n')
	etag := strongETag(body)

	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "private, no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}

func (s *Service) handleDocument(w http.ResponseWriter, r *http.Request) {
	s.maybeAutoReload()
	s.mu.RLock()
	raw := s.rawDoc
	etag := s.docETag
	s.mu.RUnlock()

	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "public, no-cache")
	if etagMatches(r.Header.Get("If-None-Match"), etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(raw)
}

func (s *Service) authenticate(w http.ResponseWriter, r *http.Request) (string, bool) {
	hdr := r.Header.Get("Authorization")
	if hdr == "" {
		if s.requireAuth {
			writeJSONResponse(w, http.StatusUnauthorized, httpErrorResponse{Error: "invalid_token"})
			return "", false
		}
		return "", true
	}
	if s.tokens == nil {
		writeJSONResponse(w, http.StatusUnauthorized, httpErrorResponse{Error: "invalid_token"})
		return "", false
	}
	scheme, token, found := strings.Cut(hdr, " ")
	if !found || !strings.EqualFold(scheme, "Bearer") || token == "" {
		writeJSONResponse(w, http.StatusUnauthorized, httpErrorResponse{Error: "invalid_token"})
		return "", false
	}
	claims, err := s.tokens.Verify(token)
	if err != nil || claims.Subject == "" {
		writeJSONResponse(w, http.StatusUnauthorized, httpErrorResponse{Error: "invalid_token"})
		return "", false
	}
	return claims.Subject, true
}

func strongETag(data []byte) string {
	sum := sha256.Sum256(data)
	return `"` + hex.EncodeToString(sum[:16]) + `"`
}

func etagMatches(header, etag string) bool {
	if header == "" || etag == "" {
		return false
	}
	trimmed := strings.TrimSpace(header)
	if trimmed == "*" {
		return true
	}
	target := strings.TrimPrefix(etag, "W/")
	for part := range strings.SplitSeq(trimmed, ",") {
		cand := strings.TrimSpace(part)
		cand = strings.TrimPrefix(cand, "W/")
		if cand == target {
			return true
		}
	}
	return false
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func writeJSONResponse(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
