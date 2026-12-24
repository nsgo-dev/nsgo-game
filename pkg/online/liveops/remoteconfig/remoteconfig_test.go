package remoteconfig_test

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/backend"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/remoteconfig"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/schedule"
)

func mustGenKey(t *testing.T) (ed25519.PublicKey, ed25519.PrivateKey) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate Ed25519 key: %v", err)
	}
	return pub, priv
}

func TestSignVerifyAndTamperRefusal(t *testing.T) {
	pub1, priv1 := mustGenKey(t)
	pub2, priv2 := mustGenKey(t)

	raw, err := os.ReadFile("testdata/remoteconfig.yaml")
	if err != nil {
		t.Fatal(err)
	}
	signed, err := remoteconfig.SignBytes(raw, priv1)
	if err != nil {
		t.Fatalf("SignBytes: %v", err)
	}

	// Valid verification with single pinned key and rotated key set.
	doc, err := remoteconfig.VerifyBytes(signed, pub1)
	if err != nil {
		t.Fatalf("VerifyBytes with pub1: %v", err)
	}
	if err := remoteconfig.Verify(doc, pub2, pub1); err != nil {
		t.Fatalf("Verify with rotated keys: %v", err)
	}

	// Lossless round-trip preserves valid signature.
	remarshaled, err := remoteconfig.Marshal(doc)
	if err != nil {
		t.Fatalf("Marshal signed doc: %v", err)
	}
	if string(remarshaled) != string(signed) {
		t.Fatalf("signed document did not round-trip identically:\ngot:\n%s\nwant:\n%s", remarshaled, signed)
	}
	if _, err := remoteconfig.VerifyBytes(remarshaled, pub1); err != nil {
		t.Fatalf("VerifyBytes after round-trip: %v", err)
	}

	// Wrong pinned key must fail.
	if _, err := remoteconfig.VerifyBytes(signed, pub2); !errors.Is(err, remoteconfig.ErrInvalidSignature) {
		t.Fatalf("VerifyBytes with wrong key = %v, want ErrInvalidSignature", err)
	}

	// Unsigned document must fail with ErrMissingSignature.
	if _, err := remoteconfig.VerifyBytes(raw, pub1); !errors.Is(err, remoteconfig.ErrMissingSignature) {
		t.Fatalf("VerifyBytes unsigned = %v, want ErrMissingSignature", err)
	}

	// Tampering any field invalidates signature.
	tamperCases := []struct {
		name string
		old  string
		new  string
	}{
		{"serial", "serial: 1", "serial: 2"},
		{"default", "default: 499", "default: 199"},
		{"rule override", "double_xp: true", "double_xp: false"},
		{"experiment weight", "weight: 5000", "weight: 4999"},
		{"minAppVersion", "version: 1.2.0", "version: 1.3.0"},
	}
	for _, tc := range tamperCases {
		t.Run("tamper/"+tc.name, func(t *testing.T) {
			tampered := strings.Replace(string(signed), tc.old, tc.new, 1)
			if tampered == string(signed) {
				t.Fatalf("test setup failed: %q not found in signed YAML", tc.old)
			}
			if _, err := remoteconfig.VerifyBytes([]byte(tampered), pub1); !errors.Is(err, remoteconfig.ErrInvalidSignature) {
				t.Fatalf("tampered %s accepted or wrong error: %v", tc.name, err)
			}
		})
	}

	// Signature with whitespace/newline must be refused.
	badDoc := doc.Clone()
	badDoc.Signature += "\n"
	if err := remoteconfig.Verify(badDoc, pub1); !errors.Is(err, remoteconfig.ErrInvalidSignature) {
		t.Fatalf("signature with newline = %v, want ErrInvalidSignature", err)
	}

	// Re-signing with priv2 succeeds and switches key ID.
	if _, err := remoteconfig.Sign(doc, priv2); err != nil {
		t.Fatalf("re-sign with priv2: %v", err)
	}
	if err := remoteconfig.Verify(doc, pub2); err != nil {
		t.Fatalf("verify re-signed doc: %v", err)
	}
	if err := remoteconfig.Verify(doc, pub1); !errors.Is(err, remoteconfig.ErrInvalidSignature) {
		t.Fatalf("old key verified re-signed doc: %v", err)
	}
}

func TestParsePublicKeyFormats(t *testing.T) {
	pub, _ := mustGenKey(t)

	// Standard base64.
	b64 := remoteconfig.FormatPublicKey(pub)
	got, err := remoteconfig.ParsePublicKey(b64)
	if err != nil || !got.Equal(pub) {
		t.Fatalf("ParsePublicKey(base64) = %v, %v", got, err)
	}

	// PEM PKIX PUBLIC KEY.
	der, err := x509.MarshalPKIXPublicKey(pub)
	if err != nil {
		t.Fatal(err)
	}
	pemBytes := pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der})
	got, err = remoteconfig.ParsePublicKey(string(pemBytes))
	if err != nil || !got.Equal(pub) {
		t.Fatalf("ParsePublicKey(PEM) = %v, %v", got, err)
	}

	if _, err := remoteconfig.ParsePublicKey("not-a-key"); err == nil {
		t.Fatal("ParsePublicKey accepted garbage")
	}
}

func TestSemverComparison(t *testing.T) {
	cases := []struct {
		a, b string
		want int
	}{
		{"1.0.0", "1.0.0", 0},
		{"v1.2.3", "1.2.3+build.42", 0},
		{"1.2.0", "1.2.1", -1},
		{"1.10.0", "1.2.0", 1},
		{"2.0.0", "1.99.99", 1},
		{"1.0.0-alpha", "1.0.0-alpha.1", -1},
		{"1.0.0-alpha.1", "1.0.0-alpha.beta", -1},
		{"1.0.0-beta.2", "1.0.0-beta.11", -1},
		{"1.0.0-1", "1.0.0--1", -1},
		{"1.0.0-99999999999999999998", "1.0.0-99999999999999999999", -1},
		{"1.0.0-rc.1", "1.0.0", -1},
	}
	for _, tc := range cases {
		got, err := remoteconfig.CompareVersion(tc.a, tc.b)
		if err != nil {
			t.Fatalf("CompareVersion(%q, %q): %v", tc.a, tc.b, err)
		}
		if got != tc.want {
			t.Errorf("CompareVersion(%q, %q) = %d, want %d", tc.a, tc.b, got, tc.want)
		}
	}
	for _, bad := range []string{"", "1.2", "01.2.3", "1.2.3-", "1.2.3+", "abc"} {
		if remoteconfig.ValidVersion(bad) {
			t.Errorf("ValidVersion(%q) = true, want false", bad)
		}
	}
}

func TestEvaluationOrderAndRules(t *testing.T) {
	raw := []byte(`version: 1
serial: 7
minAppVersion:
  version: 1.5.0
  storeURL: https://example.com/store
  platforms:
    - platform: ios
      version: 1.6.0
      storeURL: https://apps.apple.com/app/id999
keys:
  - name: price
    type: int
    default: 500
  - name: bonus
    type: float
    default: 1.0
  - name: banner
    type: string
    default: default-banner
  - name: feature_x
    type: bool
    default: false
rules:
  - id: rule-first
    when:
      platforms: [ios]
      minAppVersion: 1.2.0
      maxAppVersion: 2.0.0
      locales: [en]
      countries: [US]
      minAccountAge: 24h
      maxAccountAge: 720h
      properties:
        - key: level
          op: gte
          value: 10
        - key: tier
          op: in
          value: [gold, platinum]
        - key: banned
          op: neq
          value: true
        - key: guild
          op: exists
    values:
      price: 400
      banner: rule-first-banner
  - id: rule-second
    when:
      platforms: [ios]
    values:
      price: 350
      banner: rule-second-banner
      feature_x: true
experiments:
  - id: pricing-ab
    salt: pricing-salt-1
    start: "2026-10-01T00:00:00Z"
    end: "2026-11-01T00:00:00Z"
    variants:
      - id: discount
        weight: 10000
        values:
          price: 250
`)
	doc, err := remoteconfig.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	now := time.Date(2026, 10, 15, 12, 0, 0, 0, time.UTC)

	id := remoteconfig.Identity{
		AccountID:      "acct-100",
		Platform:       "iOS", // case-insensitive
		AppVersion:     "1.5.5",
		Locale:         "en-US", // prefix matches "en"
		Country:        "us",    // case-insensitive
		AccountCreated: now.Add(-48 * time.Hour),
		Properties: map[string]any{
			"level":  15,
			"tier":   "gold",
			"banned": false,
			"guild":  "knights",
		},
	}

	res := doc.Evaluate(id, remoteconfig.EvalOptions{Now: now})

	// 1. Experiment beats both rules and default for "price".
	if got := res.Int("price", 0); got != 250 {
		t.Errorf("price = %d, want 250 (experiment override)", got)
	}
	if rv, _ := res.Lookup("price"); rv.Source != remoteconfig.SourceExperiment || rv.ExperimentID != "pricing-ab" || rv.VariantID != "discount" {
		t.Errorf("price provenance = %+v, want experiment pricing-ab/discount", rv)
	}

	// 2. First matching rule beats second matching rule for "banner".
	if got := res.String("banner", ""); got != "rule-first-banner" {
		t.Errorf("banner = %q, want rule-first-banner", got)
	}
	if rv, _ := res.Lookup("banner"); rv.Source != remoteconfig.SourceRule || rv.RuleID != "rule-first" {
		t.Errorf("banner provenance = %+v, want rule-first", rv)
	}

	// 3. Second matching rule applies to keys not overridden by rule-first ("feature_x").
	if got := res.Bool("feature_x", false); !got {
		t.Errorf("feature_x = false, want true from rule-second")
	}
	if rv, _ := res.Lookup("feature_x"); rv.Source != remoteconfig.SourceRule || rv.RuleID != "rule-second" {
		t.Errorf("feature_x provenance = %+v, want rule-second", rv)
	}

	// 4. Default applies to keys overridden by nothing ("bonus").
	if got := res.Float("bonus", 0); got != 1.0 {
		t.Errorf("bonus = %v, want 1.0", got)
	}
	if rv, _ := res.Lookup("bonus"); rv.Source != remoteconfig.SourceDefault {
		t.Errorf("bonus provenance = %+v, want default", rv)
	}

	// 5. Platform-specific minAppVersion: iOS 1.5.5 < 1.6.0 requires update with iOS storeURL.
	if res.Update == nil || !res.Update.Required || res.Update.MinVersion != "1.6.0" || res.Update.StoreURL != "https://apps.apple.com/app/id999" {
		t.Errorf("Update = %+v, want required iOS 1.6.0", res.Update)
	}

	// 6. Outside experiment window: experiment stops, rule-first takes over "price".
	afterEnd := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC) // exclusive end
	resAfter := doc.Evaluate(id, remoteconfig.EvalOptions{Now: afterEnd})
	if got := resAfter.Int("price", 0); got != 400 {
		t.Errorf("price after experiment end = %d, want 400 (rule-first)", got)
	}
	if len(resAfter.Exposures) != 0 {
		t.Errorf("exposures after experiment end = %+v, want empty", resAfter.Exposures)
	}

	// 7. Account age condition fails closed when AccountCreated is zero.
	noAge := id
	noAge.AccountCreated = time.Time{}
	resNoAge := doc.Evaluate(noAge, remoteconfig.EvalOptions{Now: afterEnd})
	if got := resNoAge.String("banner", ""); got != "rule-second-banner" {
		t.Errorf("banner with zero AccountCreated = %q, want rule-second-banner", got)
	}
}

func TestScheduleEventWindowIntegration(t *testing.T) {
	sched, err := schedule.Load([]byte(`version: 1
events:
  - id: halloween-2026
    start: 2026-10-24T04:00:00+09:00
    end: 2026-11-01T04:00:00+09:00
`))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := remoteconfig.Parse([]byte(`version: 1
keys:
  - name: drop_rate
    type: float
    default: 1.0
experiments:
  - id: halloween-drops
    salt: hw-2026
    event: halloween-2026
    variants:
      - id: boosted
        weight: 10000
        values:
          drop_rate: 2.5
`))
	if err != nil {
		t.Fatal(err)
	}
	id := remoteconfig.Identity{AccountID: "player-1"}

	// Before window: inactive.
	before := time.Date(2026, 10, 23, 18, 59, 59, 0, time.UTC)
	if r := doc.Evaluate(id, remoteconfig.EvalOptions{Now: before, Schedule: sched}); r.Float("drop_rate", 0) != 1.0 {
		t.Errorf("before event: drop_rate = %v, want 1.0", r.Float("drop_rate", 0))
	}

	// Inside window: active.
	during := time.Date(2026, 10, 25, 0, 0, 0, 0, time.UTC)
	if r := doc.Evaluate(id, remoteconfig.EvalOptions{Now: during, Schedule: sched}); r.Float("drop_rate", 0) != 2.5 || len(r.Exposures) != 1 {
		t.Errorf("during event: drop_rate = %v exposures = %+v, want 2.5 and 1 exposure", r.Float("drop_rate", 0), r.Exposures)
	}

	// Nil schedule fails closed.
	if r := doc.Evaluate(id, remoteconfig.EvalOptions{Now: during}); r.Float("drop_rate", 0) != 1.0 {
		t.Errorf("nil schedule: drop_rate = %v, want 1.0", r.Float("drop_rate", 0))
	}
}

func TestBucketingStabilityAndDistribution(t *testing.T) {
	// Cross-restart / cross-replica golden vector check.
	b1 := remoteconfig.Bucket("starter-pack-2026", "player-42")
	b2 := remoteconfig.Bucket("starter-pack-2026", "player-42")
	if b1 != b2 {
		t.Fatalf("Bucket not deterministic: %d != %d", b1, b2)
	}
	if b1 < 0 || b1 >= remoteconfig.BucketCount {
		t.Fatalf("Bucket out of range: %d", b1)
	}
	// Different salt produces independent bucketing.
	bOtherSalt := remoteconfig.Bucket("other-salt", "player-42")
	if bOtherSalt == b1 {
		// Check another ID just in case of 1-in-10000 collision.
		if remoteconfig.Bucket("other-salt", "player-43") == remoteconfig.Bucket("starter-pack-2026", "player-43") {
			t.Fatal("different salts produced identical buckets across multiple IDs")
		}
	}

	doc, err := remoteconfig.Parse([]byte(`version: 1
keys:
  - name: tier
    type: string
    default: default
experiments:
  - id: split-test
    salt: dist-check-v1
    variants:
      - id: control
        weight: 3000
      - id: treatment_a
        weight: 5000
        values:
          tier: a
      - id: treatment_b
        weight: 2000
        values:
          tier: b
`))
	if err != nil {
		t.Fatal(err)
	}

	// Same AccountID across two different devices/install IDs gets the exact same variant.
	rDev1 := doc.Evaluate(remoteconfig.Identity{AccountID: "acct-sticky", InstallID: "dev-phone"}, remoteconfig.EvalOptions{})
	rDev2 := doc.Evaluate(remoteconfig.Identity{AccountID: "acct-sticky", InstallID: "dev-tablet"}, remoteconfig.EvalOptions{})
	if len(rDev1.Exposures) != 1 || len(rDev2.Exposures) != 1 || rDev1.Exposures[0] != rDev2.Exposures[0] {
		t.Fatalf("sticky assignment differed across devices: %+v vs %+v", rDev1.Exposures, rDev2.Exposures)
	}

	// Empty subject fails closed (no assignment).
	rAnon := doc.Evaluate(remoteconfig.Identity{}, remoteconfig.EvalOptions{})
	if len(rAnon.Exposures) != 0 {
		t.Fatalf("empty subject was assigned: %+v", rAnon.Exposures)
	}

	// Distribution across 20,000 IDs within statistical tolerance (1.5% absolute).
	const total = 20000
	counts := map[string]int{}
	for i := range total {
		res := doc.Evaluate(remoteconfig.Identity{AccountID: fmt.Sprintf("user-%d", i)}, remoteconfig.EvalOptions{})
		if len(res.Exposures) != 1 {
			t.Fatalf("user-%d exposures = %d, want 1", i, len(res.Exposures))
		}
		counts[res.Exposures[0].VariantID]++
	}
	wantFrac := map[string]float64{
		"control":     0.30,
		"treatment_a": 0.50,
		"treatment_b": 0.20,
	}
	for variant, target := range wantFrac {
		got := float64(counts[variant]) / float64(total)
		if !(math.Abs(got-target) <= 0.015) {
			t.Errorf("variant %q share = %.4f (%d/%d), want %.2f +/- 0.015", variant, got, counts[variant], total, target)
		}
	}
}

func TestDiff(t *testing.T) {
	pub, priv := mustGenKey(t)
	_ = pub
	rawA := []byte(`version: 1
serial: 1
keys:
  - name: price
    type: int
    default: 500
  - name: legacy
    type: bool
    default: true
rules:
  - id: r1
    when:
      platforms: [ios]
    values:
      price: 450
`)
	rawB := []byte(`version: 1
serial: 2
keys:
  - name: price
    type: int
    default: 400
  - name: extra
    type: string
    default: hi
rules:
  - id: r1
    when:
      platforms: [ios, android]
    values:
      price: 350
`)
	docA, err := remoteconfig.Parse(rawA)
	if err != nil {
		t.Fatal(err)
	}
	docB, err := remoteconfig.Parse(rawB)
	if err != nil {
		t.Fatal(err)
	}

	// Signing alone produces an empty semantic diff.
	signedA := docA.Clone()
	if _, err := remoteconfig.Sign(signedA, priv); err != nil {
		t.Fatal(err)
	}
	if d := remoteconfig.Diff(docA, signedA); !d.Empty() {
		t.Fatalf("signature-only diff not empty:\n%s", d.Format())
	}

	diff := remoteconfig.Diff(docA, docB)
	if diff.Empty() {
		t.Fatal("expected non-empty diff")
	}
	out := diff.Format()
	for _, want := range []string{"~ serial: 1 -> 2", "~ price:", "+ extra:", "- legacy:", "~ r1:"} {
		if !strings.Contains(out, want) {
			t.Errorf("diff output missing %q:\n%s", want, out)
		}
	}
}

func TestServiceHTTPETagReloadAuthAndProfiles(t *testing.T) {
	pub, priv := mustGenKey(t)
	_, authPriv := mustGenKey(t)
	signer, err := authtoken.NewSigner(authPriv, "https://accounts.example.com", "remoteconfig", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := authtoken.NewVerifier(signer.KeySet())
	if err != nil {
		t.Fatal(err)
	}

	// Populate per-account analytics profile (#1646).
	now := time.Date(2026, 11, 10, 0, 0, 0, 0, time.UTC)
	sink := analytics.NewMemorySink()
	if _, err := sink.UpdateProfile(context.Background(), "acct-vip", now.Add(-10*24*time.Hour), map[string]any{
		"vip_tier": 3,
	}); err != nil {
		t.Fatal(err)
	}

	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "remoteconfig.yaml")
	v1Raw := []byte(`version: 1
serial: 1
keys:
  - name: reward_coins
    type: int
    default: 100
rules:
  - id: vip-reward
    when:
      minAccountAge: 168h
      properties:
        - key: vip_tier
          op: gte
          value: 2
    values:
      reward_coins: 500
`)
	v1Signed, err := remoteconfig.SignBytes(v1Raw, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, v1Signed, 0o644); err != nil {
		t.Fatal(err)
	}

	var reloadErrs []error
	svc, err := remoteconfig.NewService(remoteconfig.ServiceOptions{
		Path:          cfgPath,
		VerifyKeys:    []ed25519.PublicKey{pub},
		AutoReload:    true,
		OnReloadError: func(err error) { reloadErrs = append(reloadErrs, err) },
		Tokens:        verifier,
		Profiles:      sink,
		SigningKey:    priv,
		Now:           func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}

	// Mount inside pkg/online/backend to verify integration (#1694).
	b := backend.New(nil)
	if err := b.Mount("/remoteconfig", svc.Handler()); err != nil {
		t.Fatalf("backend.Mount: %v", err)
	}
	srv := httptest.NewServer(b)
	defer srv.Close()

	tok, _, err := signer.Issue("acct-vip")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Authenticated VIP player gets enriched from analytics profile -> 500 coins + valid Ed25519 signature + ETag.
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/remoteconfig/v1/config?platform=ios&app_version=1.2.0", nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /v1/config status = %d, want 200", resp.StatusCode)
	}
	etag1 := resp.Header.Get("ETag")
	if etag1 == "" {
		t.Fatal("missing ETag header")
	}
	var bodyBuf strings.Builder
	buf := make([]byte, 4096)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			bodyBuf.Write(buf[:n])
		}
		if rerr != nil {
			break
		}
	}
	sr, err := remoteconfig.DecodeServerResponse([]byte(bodyBuf.String()))
	if err != nil {
		t.Fatalf("DecodeServerResponse: %v", err)
	}
	if err := remoteconfig.VerifyResponse(sr, pub); err != nil {
		t.Fatalf("VerifyResponse: %v", err)
	}
	if got := sr.Result().Int("reward_coins", 0); got != 500 {
		t.Errorf("VIP reward_coins = %d, want 500", got)
	}

	// 2. Conditional GET with matching ETag returns 304 Not Modified.
	req304, _ := http.NewRequest(http.MethodGet, srv.URL+"/remoteconfig/v1/config?platform=ios&app_version=1.2.0", nil)
	req304.Header.Set("Authorization", "Bearer "+tok)
	req304.Header.Set("If-None-Match", etag1)
	resp304, err := http.DefaultClient.Do(req304)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp304.Body.Close()
	if resp304.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional GET status = %d, want 304", resp304.StatusCode)
	}

	// 3. Invalid bearer token is refused with 401.
	reqBadTok, _ := http.NewRequest(http.MethodGet, srv.URL+"/remoteconfig/v1/config", nil)
	reqBadTok.Header.Set("Authorization", "Bearer not-a-token")
	respBadTok, err := http.DefaultClient.Do(reqBadTok)
	if err != nil {
		t.Fatal(err)
	}
	_ = respBadTok.Body.Close()
	if respBadTok.StatusCode != http.StatusUnauthorized {
		t.Fatalf("invalid token status = %d, want 401", respBadTok.StatusCode)
	}

	// 4. Hot-reload without restart: overwrite file with serial: 2 and 750 coins.
	v2Raw := []byte(`version: 1
serial: 2
keys:
  - name: reward_coins
    type: int
    default: 100
rules:
  - id: vip-reward
    when:
      minAccountAge: 168h
      properties:
        - key: vip_tier
          op: gte
          value: 2
    values:
      reward_coins: 750
`)
	v2Signed, err := remoteconfig.SignBytes(v2Raw, priv)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfgPath, v2Signed, 0o644); err != nil {
		t.Fatal(err)
	}
	futureTime := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(cfgPath, futureTime, futureTime)

	// Re-requesting with old ETag gets 200 OK with updated value 750 and new ETag.
	reqV2, _ := http.NewRequest(http.MethodGet, srv.URL+"/remoteconfig/v1/config?platform=ios&app_version=1.2.0", nil)
	reqV2.Header.Set("Authorization", "Bearer "+tok)
	reqV2.Header.Set("If-None-Match", etag1)
	respV2, err := http.DefaultClient.Do(reqV2)
	if err != nil {
		t.Fatal(err)
	}
	defer respV2.Body.Close()
	if respV2.StatusCode != http.StatusOK {
		t.Fatalf("after hot-reload status = %d, want 200", respV2.StatusCode)
	}
	if respV2.Header.Get("ETag") == etag1 {
		t.Fatal("ETag did not change after hot-reload")
	}
	resEval, err := svc.Evaluate(context.Background(), remoteconfig.Identity{AccountID: "acct-vip"})
	if err != nil {
		t.Fatal(err)
	}
	if got := resEval.Int("reward_coins", 0); got != 750 {
		t.Errorf("after reload reward_coins = %d, want 750", got)
	}

	// 5. Writing an unsigned/corrupt file keeps last good document active!
	if err := os.WriteFile(cfgPath, []byte("version: 1\nserial: 3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	futureTime2 := futureTime.Add(2 * time.Second)
	_ = os.Chtimes(cfgPath, futureTime2, futureTime2)
	resStillGood, err := svc.Evaluate(context.Background(), remoteconfig.Identity{AccountID: "acct-vip"})
	if err != nil {
		t.Fatal(err)
	}
	if got := resStillGood.Int("reward_coins", 0); got != 750 {
		t.Errorf("after bad reload reward_coins = %d, want 750 (last good kept)", got)
	}
	if len(reloadErrs) == 0 {
		t.Error("expected OnReloadError to record unsigned file rejection")
	}

	// 6. GET /v1/config/document returns verified signed YAML with ETag / 304.
	docResp, err := http.Get(srv.URL + "/remoteconfig/v1/config/document")
	if err != nil {
		t.Fatal(err)
	}
	docETag := docResp.Header.Get("ETag")
	_ = docResp.Body.Close()
	if docResp.StatusCode != http.StatusOK || docETag == "" {
		t.Fatalf("GET /v1/config/document status=%d etag=%q", docResp.StatusCode, docETag)
	}
	docReq304, _ := http.NewRequest(http.MethodGet, srv.URL+"/remoteconfig/v1/config/document", nil)
	docReq304.Header.Set("If-None-Match", docETag)
	docResp304, err := http.DefaultClient.Do(docReq304)
	if err != nil {
		t.Fatal(err)
	}
	_ = docResp304.Body.Close()
	if docResp304.StatusCode != http.StatusNotModified {
		t.Fatalf("conditional GET /v1/config/document status = %d, want 304", docResp304.StatusCode)
	}
	// The broken file was reported once; later requests do not re-read it until it changes again.
	if len(reloadErrs) != 1 {
		t.Errorf("OnReloadError called %d times for one bad edit, want 1", len(reloadErrs))
	}

	// 7. Concurrent Evaluate + Reload race test.
	_ = os.WriteFile(cfgPath, v2Signed, 0o644)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for range 20 {
				if i == 0 {
					_ = svc.Reload()
				} else {
					_, _ = svc.Evaluate(context.Background(), remoteconfig.Identity{AccountID: "acct-vip"})
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestServiceReloadLoadsDocumentAndScheduleIndependently(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "remoteconfig.yaml")
	schedPath := filepath.Join(dir, "schedule.yaml")
	writeCfg := func(coins int) {
		t.Helper()
		data := fmt.Sprintf("version: 1\nserial: %d\nkeys:\n  - name: reward_coins\n    type: int\n    default: %d\n", coins, coins)
		if err := os.WriteFile(cfgPath, []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	writeCfg(100)
	if err := os.WriteFile(schedPath, []byte("version: 1\nevents:\n  - id: launch\n    start: 2026-10-24T04:00:00+09:00\n    end: 2026-11-01T04:00:00+09:00\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var reloadErrs int
	svc, err := remoteconfig.NewService(remoteconfig.ServiceOptions{
		Path:          cfgPath,
		SchedulePath:  schedPath,
		AutoReload:    true,
		OnReloadError: func(error) { reloadErrs++ },
	})
	if err != nil {
		t.Fatalf("NewService: %v", err)
	}
	bump := func(path string, d time.Duration) {
		t.Helper()
		ts := time.Now().Add(d)
		if err := os.Chtimes(path, ts, ts); err != nil {
			t.Fatal(err)
		}
	}
	coins := func() int64 {
		t.Helper()
		res, err := svc.Evaluate(context.Background(), remoteconfig.Identity{InstallID: "i"})
		if err != nil {
			t.Fatal(err)
		}
		return res.Int("reward_coins", 0)
	}

	// A broken schedule does not hold back a valid document edited at the same time.
	if err := os.WriteFile(schedPath, []byte("version: 1\nevents: [\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bump(schedPath, 2*time.Second)
	writeCfg(200)
	bump(cfgPath, 2*time.Second)
	if err := svc.Reload(); err == nil {
		t.Fatal("Reload with a broken schedule returned nil")
	}
	if got := coins(); got != 200 {
		t.Errorf("reward_coins = %d after reload with a broken schedule, want 200", got)
	}

	// AutoReload reports the broken schedule once, not on every request.
	if err := os.WriteFile(schedPath, []byte("version: 1\nevents: [[\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bump(schedPath, 4*time.Second)
	for range 5 {
		coins()
		_ = svc.Document()
	}
	if reloadErrs != 1 {
		t.Errorf("OnReloadError called %d times for one broken schedule edit, want 1", reloadErrs)
	}
	// A later edit is picked up again.
	writeCfg(300)
	bump(cfgPath, 6*time.Second)
	if got := coins(); got != 300 {
		t.Errorf("reward_coins = %d after fixing the document, want 300", got)
	}
}
