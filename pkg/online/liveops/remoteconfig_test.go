package liveops

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
)

type spyAnalyticsProvider struct {
	mu     sync.Mutex
	events []Event
}

func (p *spyAnalyticsProvider) Send(ev Event) error {
	p.mu.Lock()
	p.events = append(p.events, ev)
	p.mu.Unlock()
	return nil
}

func (p *spyAnalyticsProvider) Flush() error { return nil }

func (p *spyAnalyticsProvider) Snapshot() []Event {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]Event(nil), p.events...)
}

func mustGenRCKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return pub, priv
}

func TestRemoteConfigFetchETagActivateIsolationAndOfflineCache(t *testing.T) {
	pub, priv := mustGenRCKey(t)

	defaultsYAML := []byte(`version: 1
keys:
  - name: double_xp
    type: bool
    default: false
  - name: starter_price
    type: int
    default: 499
  - name: drop_scale
    type: float
    default: 1.0
  - name: motd
    type: string
    default: Default MOTD
`)
	v1YAML := []byte(`version: 1
serial: 1
minAppVersion:
  version: 1.5.0
  storeURL: https://example.com/update
keys:
  - name: double_xp
    type: bool
    default: true
  - name: starter_price
    type: int
    default: 399
  - name: drop_scale
    type: float
    default: 1.75
  - name: motd
    type: string
    default: Live v1
`)
	v1Signed, err := remoteconfig.SignBytes(v1YAML, priv)
	if err != nil {
		t.Fatal(err)
	}
	v2YAML := []byte(`version: 1
serial: 2
keys:
  - name: double_xp
    type: bool
    default: true
  - name: starter_price
    type: int
    default: 199
  - name: drop_scale
    type: float
    default: 2.5
  - name: motd
    type: string
    default: Live v2
`)
	v2Signed, err := remoteconfig.SignBytes(v2YAML, priv)
	if err != nil {
		t.Fatal(err)
	}

	var mu sync.Mutex
	served := v1Signed
	etag := `"etag-v1"`
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		mu.Lock()
		body := served
		tag := etag
		mu.Unlock()
		w.Header().Set("ETag", tag)
		if r.Header.Get("If-None-Match") == tag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("Content-Type", "application/yaml")
		_, _ = w.Write(body)
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "remoteconfig.cache.json")
	rc, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:     srv.URL + "/remoteconfig.yaml",
		PublicKeys:   []ed25519.PublicKey{pub},
		DefaultsYAML: defaultsYAML,
		Identity: remoteconfig.Identity{
			AccountID:  "player-1",
			Platform:   "ios",
			AppVersion: "1.4.0",
		},
		CachePath: cachePath,
	})
	if err != nil {
		t.Fatalf("NewRemoteConfig: %v", err)
	}

	// Before any fetch: YAML defaults are active.
	if rc.Bool("double_xp") != false || rc.Int("starter_price") != 499 || rc.Float("drop_scale") != 1.0 || rc.String("motd") != "Default MOTD" {
		t.Fatalf("initial defaults wrong: bool=%v int=%d float=%v str=%q", rc.Bool("double_xp"), rc.Int("starter_price"), rc.Float("drop_scale"), rc.String("motd"))
	}

	// Fetch v1: stages into pending WITHOUT mutating active values (Activate isolation!).
	changed, err := rc.Fetch(context.Background())
	if err != nil || !changed {
		t.Fatalf("Fetch v1 = (%v, %v), want (true, nil)", changed, err)
	}
	if !rc.HasPending() {
		t.Fatal("HasPending = false after Fetch")
	}
	if rc.Int("starter_price") != 499 || rc.String("motd") != "Default MOTD" {
		t.Fatalf("values changed before Activate: price=%d motd=%q", rc.Int("starter_price"), rc.String("motd"))
	}

	// Activate promotes v1 into active values.
	if !rc.Activate() {
		t.Fatal("Activate = false, want true")
	}
	if rc.HasPending() {
		t.Fatal("HasPending = true after Activate")
	}
	if rc.Bool("double_xp") != true || rc.Int("starter_price") != 399 || rc.Float("drop_scale") != 1.75 || rc.String("motd") != "Live v1" {
		t.Fatalf("active v1 wrong: bool=%v int=%d float=%v str=%q", rc.Bool("double_xp"), rc.Int("starter_price"), rc.Float("drop_scale"), rc.String("motd"))
	}
	if upd, req := rc.UpdateRequired(); !req || upd.MinVersion != "1.5.0" || upd.StoreURL != "https://example.com/update" {
		t.Fatalf("UpdateRequired = (%+v, %v), want required 1.5.0", upd, req)
	}

	// Second Fetch sends ETag -> 304 Not Modified -> changed=false.
	changed, err = rc.Fetch(context.Background())
	if err != nil || changed {
		t.Fatalf("Fetch 304 = (%v, %v), want (false, nil)", changed, err)
	}

	// Update server to v2; Fetch stages v2 while v1 stays active mid-level.
	mu.Lock()
	served = v2Signed
	etag = `"etag-v2"`
	mu.Unlock()

	changed, err = rc.Fetch(context.Background())
	if err != nil || !changed {
		t.Fatalf("Fetch v2 = (%v, %v), want (true, nil)", changed, err)
	}
	if rc.Int("starter_price") != 399 {
		t.Fatalf("v2 leaked before Activate: price=%d", rc.Int("starter_price"))
	}
	rc.Activate()
	if rc.Int("starter_price") != 199 || rc.Serial() != 2 {
		t.Fatalf("after Activate v2: price=%d serial=%d", rc.Int("starter_price"), rc.Serial())
	}

	// Anti-rollback: server serving older v1 (serial 1 < 2) must be refused!
	mu.Lock()
	served = v1Signed
	etag = `"etag-v1-replay"`
	mu.Unlock()
	if _, err := rc.Fetch(context.Background()); !errors.Is(err, remoteconfig.ErrRollback) {
		t.Fatalf("rollback fetch err = %v, want ErrRollback", err)
	}

	// Same-serial equivocation: server serving a DIFFERENT signed document with the SAME serial (2) must be refused!
	v2EquivSigned, err := remoteconfig.SignBytes([]byte(`version: 1
serial: 2
keys:
  - name: double_xp
    type: bool
    default: true
  - name: starter_price
    type: int
    default: 999
  - name: drop_scale
    type: float
    default: 2.5
  - name: motd
    type: string
    default: Equivocated v2
`), priv)
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	served = v2EquivSigned
	etag = `"etag-v2-equiv"`
	mu.Unlock()
	if _, err := rc.Fetch(context.Background()); !errors.Is(err, remoteconfig.ErrRollback) {
		t.Fatalf("same-serial equivocation fetch err = %v, want ErrRollback", err)
	}
	if rc.Int("starter_price") != 199 || rc.HasPending() {
		t.Fatalf("equivocated doc mutated client state: price=%d pending=%v", rc.Int("starter_price"), rc.HasPending())
	}

	// Same-serial identical document without 304 is accepted as unchanged (no pending churn).
	mu.Lock()
	served = v2Signed
	etag = `"etag-v2-same-body"`
	mu.Unlock()
	if changed, err := rc.Fetch(context.Background()); err != nil || changed {
		t.Fatalf("identical same-serial Fetch = (%v, %v), want (false, nil)", changed, err)
	}

	// Same-serial equivocation must also be rejected across restarts when serial digest was restored from cache.
	mu.Lock()
	served = v2EquivSigned
	etag = `"etag-v2-equiv-restart"`
	mu.Unlock()
	restartedRC, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:     srv.URL + "/remoteconfig.yaml",
		PublicKeys:   []ed25519.PublicKey{pub},
		DefaultsYAML: defaultsYAML,
		Identity:     remoteconfig.Identity{AccountID: "player-1"},
		CachePath:    cachePath,
	})
	if err != nil {
		t.Fatalf("restarted NewRemoteConfig: %v", err)
	}
	if _, err := restartedRC.Fetch(context.Background()); !errors.Is(err, remoteconfig.ErrRollback) {
		t.Fatalf("same-serial equivocation after restart err = %v, want ErrRollback", err)
	}

	// Offline launch: shut down server and construct fresh RemoteConfig pointing at cachePath.
	srv.Close()
	offlineRC, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:     srv.URL + "/remoteconfig.yaml",
		PublicKeys:   []ed25519.PublicKey{pub},
		DefaultsYAML: defaultsYAML,
		Identity:     remoteconfig.Identity{AccountID: "player-1"},
		CachePath:    cachePath,
	})
	if err != nil {
		t.Fatalf("offline NewRemoteConfig: %v", err)
	}
	if offlineRC.Int("starter_price") != 199 || offlineRC.String("motd") != "Live v2" || offlineRC.Serial() != 2 {
		t.Fatalf("offline cache did not restore v2: price=%d motd=%q serial=%d", offlineRC.Int("starter_price"), offlineRC.String("motd"), offlineRC.Serial())
	}
	// Fetching while offline returns ErrRemoteConfigUnavailable and keeps cached values intact.
	if _, err := offlineRC.Fetch(context.Background()); !errors.Is(err, ErrRemoteConfigUnavailable) {
		t.Fatalf("offline Fetch err = %v, want ErrRemoteConfigUnavailable", err)
	}
	if offlineRC.Int("starter_price") != 199 {
		t.Fatal("failed offline Fetch cleared active values")
	}
}

func TestRemoteConfigTamperedCacheFailsClosedToDefaults(t *testing.T) {
	pub, priv := mustGenRCKey(t)
	defaultsYAML := []byte("version: 1\nkeys:\n  - name: price\n    type: int\n    default: 500\n")
	v1Signed, err := remoteconfig.SignBytes([]byte("version: 1\nserial: 1\nkeys:\n  - name: price\n    type: int\n    default: 250\n"), priv)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(v1Signed)
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "rc.cache.json")
	rc, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:     srv.URL,
		PublicKeys:   []ed25519.PublicKey{pub},
		DefaultsYAML: defaultsYAML,
		CachePath:    cachePath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rc.FetchAndActivate(context.Background()); err != nil {
		t.Fatal(err)
	}

	// Tamper with the cached file on disk.
	rawCache, err := os.ReadFile(cachePath)
	if err != nil {
		t.Fatal(err)
	}
	tampered := strings.Replace(string(rawCache), "250", "1", 1)
	if err := os.WriteFile(cachePath, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}

	var gotErr error
	restarted, err := NewRemoteConfig(RemoteConfigOptions{
		PublicKeys:   []ed25519.PublicKey{pub},
		DefaultsYAML: defaultsYAML,
		CachePath:    cachePath,
		OnError:      func(err error) { gotErr = err },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(gotErr, remoteconfig.ErrInvalidSignature) {
		t.Fatalf("tampered cache error = %v, want ErrInvalidSignature", gotErr)
	}
	if restarted.Int("price") != 500 {
		t.Fatalf("tampered cache was accepted: price=%d, want 500", restarted.Int("price"))
	}
}

func TestRemoteConfigConsentGatedExposureEvents(t *testing.T) {
	pub, priv := mustGenRCKey(t)
	raw := []byte(`version: 1
serial: 4
keys:
  - name: price
    type: int
    default: 500
experiments:
  - id: starter_ab
    salt: starter-ab-1
    variants:
      - id: control
        weight: 5000
      - id: cheap
        weight: 5000
        values:
          price: 299
`)
	signed, err := remoteconfig.SignBytes(raw, priv)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(signed)
	}))
	defer srv.Close()

	spy := &spyAnalyticsProvider{}
	memStore := &consentFormatStore{v: map[string]string{}}
	consent := NewConsent(memStore, "", "2026-12", OptIn)
	analyticsGate := NewAnalyticsWithConsent(consent, AnalyticsPurpose, spy)
	defer analyticsGate.Close()

	rc, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:   srv.URL,
		PublicKeys: []ed25519.PublicKey{pub},
		Identity:   remoteconfig.Identity{AccountID: "player-exp-1"},
		Analytics:  analyticsGate,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Activate while consent is unknown (OptIn denies): ZERO exposure events sent!
	if _, err := rc.FetchAndActivate(context.Background()); err != nil {
		t.Fatal(err)
	}
	if evs := spy.Snapshot(); len(evs) != 0 {
		t.Fatalf("exposures emitted before consent: %+v", evs)
	}

	// Player grants analytics consent; ReportExposures emits the exposure exactly once!
	if err := consent.Set(AnalyticsPurpose, GrantedChoice, ConsentSourcePrompt); err != nil {
		t.Fatal(err)
	}
	if sent := rc.ReportExposures(); sent != 1 {
		t.Fatalf("ReportExposures = %d, want 1", sent)
	}
	// Calling ReportExposures again deduplicates within the session.
	if sent := rc.ReportExposures(); sent != 0 {
		t.Fatalf("second ReportExposures = %d, want 0", sent)
	}
	evs := spy.Snapshot()
	if len(evs) != 1 || evs[0].Name != ExposureEventName || evs[0].Properties["experiment"] != "starter_ab" {
		t.Fatalf("unexpected exposure event: %+v", evs)
	}
}

func TestRemoteConfigSecurityCapsAndHTTPS(t *testing.T) {
	pub, priv := mustGenRCKey(t)

	// Non-loopback plain HTTP must be refused.
	if _, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:   "http://cdn.example.com/remoteconfig.yaml",
		PublicKeys: []ed25519.PublicKey{pub},
	}); err == nil {
		t.Fatal("plain HTTP non-loopback endpoint was accepted")
	}

	// Missing pinned PublicKeys must be refused.
	if _, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint: "https://cdn.example.com/remoteconfig.yaml",
	}); err == nil {
		t.Fatal("missing PublicKeys was accepted")
	}

	// Oversized HTTP response must be refused before parsing.
	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(strings.Repeat("a", 2048)))
	}))
	defer bigSrv.Close()

	rc, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:         bigSrv.URL,
		PublicKeys:       []ed25519.PublicKey{pub},
		MaxResponseBytes: 512,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rc.Fetch(context.Background()); !errors.Is(err, ErrRemoteConfigTooLarge) {
		t.Fatalf("oversized response err = %v, want ErrRemoteConfigTooLarge", err)
	}

	// Server-evaluated mode end-to-end with signed GET /v1/config.
	doc, err := remoteconfig.Parse([]byte("version: 1\nserial: 3\nkeys:\n  - name: flag\n    type: bool\n    default: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	svc, err := remoteconfig.NewService(remoteconfig.ServiceOptions{
		Document:   doc,
		SigningKey: priv,
	})
	if err != nil {
		t.Fatal(err)
	}
	evalSrv := httptest.NewServer(svc.Handler())
	defer evalSrv.Close()

	rcServer, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:        evalSrv.URL + "/v1/config",
		ServerEvaluated: true,
		PublicKeys:      []ed25519.PublicKey{pub},
		Identity:        remoteconfig.Identity{InstallID: "inst-abc", Platform: "ios", AppVersion: "1.0.0"},
		CachePath:       filepath.Join(t.TempDir(), "server.cache.json"),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rcServer.FetchAndActivate(context.Background()); err != nil {
		t.Fatalf("server-evaluated FetchAndActivate: %v", err)
	}
	if !rcServer.Bool("flag") || rcServer.Serial() != 3 {
		t.Fatalf("server-evaluated values wrong: flag=%v serial=%d", rcServer.Bool("flag"), rcServer.Serial())
	}
}

func TestRemoteConfigCacheExamplesOnFormatsPage(t *testing.T) {
	for _, ex := range formattest.Examples(t, "online/liveops#remoteconfig-cache", "json") {
		c, err := decodeRemoteConfigCache(ex.Data)
		if err != nil {
			t.Errorf("%s:%d: remote config cache example failed strict decoding: %v", ex.Page, ex.Line, err)
			continue
		}
		if c.Version != RemoteConfigCacheVersion || c.Mode == "" {
			t.Errorf("%s:%d: decoded %+v, want version %d with mode", ex.Page, ex.Line, c, RemoteConfigCacheVersion)
		}
	}
}

func TestRemoteConfigDefaultsSerialPreventsStaleCacheAndRollback(t *testing.T) {
	pub, priv := mustGenRCKey(t)

	// Older serial 2 cached on disk from a previous app version.
	oldSigned, err := remoteconfig.SignBytes([]byte("version: 1\nserial: 2\nkeys:\n  - name: price\n    type: int\n    default: 99\n"), priv)
	if err != nil {
		t.Fatal(err)
	}
	// Stale serial 4 returned by a lagging CDN.
	staleSigned, err := remoteconfig.SignBytes([]byte("version: 1\nserial: 4\nkeys:\n  - name: price\n    type: int\n    default: 150\n"), priv)
	if err != nil {
		t.Fatal(err)
	}

	cachePath := filepath.Join(t.TempDir(), "rc.cache.json")
	srv1 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(oldSigned)
	}))
	oldRC, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:   srv1.URL,
		PublicKeys: []ed25519.PublicKey{pub},
		CachePath:  cachePath,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := oldRC.FetchAndActivate(context.Background()); err != nil {
		t.Fatal(err)
	}
	srv1.Close()

	// App ships an update with embedded defaults at serial 5.
	defaultsYAML := []byte("version: 1\nserial: 5\nkeys:\n  - name: price\n    type: int\n    default: 500\n")
	srv2 := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(staleSigned)
	}))
	defer srv2.Close()

	var cacheErr error
	rc, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:     srv2.URL,
		PublicKeys:   []ed25519.PublicKey{pub},
		DefaultsYAML: defaultsYAML,
		CachePath:    cachePath,
		OnError:      func(err error) { cacheErr = err },
	})
	if err != nil {
		t.Fatal(err)
	}
	if !errors.Is(cacheErr, remoteconfig.ErrRollback) {
		t.Fatalf("stale cache error = %v, want ErrRollback", cacheErr)
	}
	if rc.Int("price") != 500 || rc.Serial() != 5 {
		t.Fatalf("stale cache overrode newer defaults: price=%d serial=%d", rc.Int("price"), rc.Serial())
	}
	if _, err := rc.Fetch(context.Background()); !errors.Is(err, remoteconfig.ErrRollback) {
		t.Fatalf("stale fetch err = %v, want ErrRollback", err)
	}
	if rc.Int("price") != 500 || rc.HasPending() {
		t.Fatalf("stale fetch mutated state: price=%d pending=%v", rc.Int("price"), rc.HasPending())
	}
}

func TestRemoteConfigConcurrentFetchAndActivate(t *testing.T) {
	pub, priv := mustGenRCKey(t)
	var serial atomic.Int64
	serial.Store(1)

	v1, err := remoteconfig.SignBytes([]byte("version: 1\nserial: 1\nkeys:\n  - name: price\n    type: int\n    default: 100\n"), priv)
	if err != nil {
		t.Fatal(err)
	}
	v2, err := remoteconfig.SignBytes([]byte("version: 1\nserial: 2\nkeys:\n  - name: price\n    type: int\n    default: 200\n"), priv)
	if err != nil {
		t.Fatal(err)
	}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if serial.Add(1)%2 == 0 {
			_, _ = w.Write(v1)
			return
		}
		_, _ = w.Write(v2)
	}))
	defer srv.Close()

	cachePath := filepath.Join(t.TempDir(), "concurrent.cache.json")
	rc, err := NewRemoteConfig(RemoteConfigOptions{
		Endpoint:   srv.URL,
		PublicKeys: []ed25519.PublicKey{pub},
		CachePath:  cachePath,
	})
	if err != nil {
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for range 15 {
				switch id % 3 {
				case 0:
					_, _ = rc.Fetch(context.Background())
				case 1:
					_ = rc.Activate()
				default:
					_ = rc.Int("price")
					_ = rc.Serial()
				}
			}
		}(i)
	}
	wg.Wait()
}
