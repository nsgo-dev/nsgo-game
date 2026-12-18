package liveops_test

import (
	"errors"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type consentMem struct {
	mu     sync.Mutex
	v      map[string]string
	setErr error
}

func (m *consentMem) Get(k string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, ok := m.v[k]
	return v, ok
}

func (m *consentMem) Set(k, v string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setErr != nil {
		return m.setErr
	}
	m.v[k] = v
	return nil
}

func TestConsentPurposePolicyAndOptOut(t *testing.T) {
	fixed := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	m := &consentMem{v: map[string]string{}}
	c := liveops.NewConsentWithOptions(liveops.ConsentOptions{
		Store:  m,
		Policy: "v1",
		Regime: liveops.OptIn,
		Now:    func() time.Time { return fixed },
	})
	if c.Allowed(liveops.AnalyticsPurpose) || !c.RequiresPrompt(liveops.AnalyticsPurpose) || !c.NeedsPrompt() {
		t.Fatal("opt-in default should deny and require prompt")
	}

	// Per-purpose gating: allow crash diagnostics while refusing analytics.
	if err := c.Set(liveops.CrashPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatalf("grant crash: %v", err)
	}
	if err := c.Set(liveops.AnalyticsPurpose, liveops.DeniedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatalf("deny analytics: %v", err)
	}
	if !c.Allowed(liveops.CrashPurpose) || c.Allowed(liveops.AnalyticsPurpose) {
		t.Fatalf("per-purpose gating failed: crash=%v analytics=%v", c.Allowed(liveops.CrashPurpose), c.Allowed(liveops.AnalyticsPurpose))
	}
	if c.RequiresPrompt(liveops.CrashPurpose) || c.RequiresPrompt(liveops.AnalyticsPurpose) {
		t.Fatal("answered purposes should not require prompt under same policy")
	}
	if !c.RequiresPrompt(liveops.MarketingPurpose) || !c.NeedsPrompt() {
		t.Fatal("unanswered purpose should still require prompt")
	}

	rec, ok := c.Record(liveops.CrashPurpose)
	if !ok || rec.Choice != liveops.GrantedChoice || !rec.At.Equal(fixed) || rec.Policy != "v1" || rec.Source != liveops.ConsentSourcePrompt {
		t.Fatalf("unexpected crash record: ok=%v rec=%+v", ok, rec)
	}

	// Policy bump re-prompts and fails closed under OptIn while preserving old record metadata.
	c2 := liveops.NewConsentWithOptions(liveops.ConsentOptions{
		Store:  m,
		Policy: "v2",
		Regime: liveops.OptIn,
	})
	if c2.Allowed(liveops.CrashPurpose) {
		t.Fatal("policy bump should revoke allowance under opt-in until re-consented")
	}
	if !c2.RequiresPrompt(liveops.CrashPurpose) || !c2.RequiresPromptForPolicy("v2") || !c2.NeedsPrompt() {
		t.Fatal("policy bump should require prompt")
	}
	oldRec, ok := c2.Record(liveops.CrashPurpose)
	if !ok || oldRec.Policy != "v1" {
		t.Fatalf("expected previous policy v1 record to remain inspectable, got ok=%v rec=%+v", ok, oldRec)
	}

	// OptOut defaults allow collection until denied.
	o := liveops.NewConsent(nil, "", "v1", liveops.OptOut)
	if !o.Allowed(liveops.MarketingPurpose) || !o.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("opt-out default should allow unanswered purposes")
	}
	if err := o.Set(liveops.MarketingPurpose, liveops.DeniedChoice, liveops.ConsentSourceSettings); err != nil {
		t.Fatalf("opt-out deny: %v", err)
	}
	if o.Allowed(liveops.MarketingPurpose) || !o.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("opt-out denial should only block denied purpose")
	}
}

func TestConsentStoredGarbageFailsClosed(t *testing.T) {
	garbageCases := []struct {
		name string
		raw  string
	}{
		{"plain garbage", "unexpected-value"},
		{"malformed json", `{"version":1,"records":`},
		{"trailing json", `{"version":1,"records":{}}{}`},
		{"wrong version 2", `{"version":2,"records":{"analytics":{"choice":"granted","at":"2026-11-28T00:00:00Z","policy":"v1","source":"prompt"}}}`},
		{"wrong version 0", `{"version":0,"records":{}}`},
		{"unknown top field", `{"version":1,"records":{},"extra":true}`},
		{"unknown record field", `{"version":1,"records":{"analytics":{"choice":"granted","at":"2026-11-28T00:00:00Z","policy":"v1","source":"prompt","extra":1}}}`},
		{"invalid choice string", `{"version":1,"records":{"analytics":{"choice":"maybe","at":"2026-11-28T00:00:00Z","policy":"v1","source":"prompt"}}}`},
		{"invalid choice int", `{"version":1,"records":{"analytics":{"choice":99,"at":"2026-11-28T00:00:00Z","policy":"v1","source":"prompt"}}}`},
		{"null choice", `{"version":1,"records":{"analytics":{"choice":null,"at":"2026-11-28T00:00:00Z","policy":"v1","source":"prompt"}}}`},
		{"missing records", `{"version":1}`},
		{"null records", `{"version":1,"records":null}`},
		{"missing source on grant", `{"version":1,"records":{"analytics":{"choice":"granted","at":"2026-11-28T00:00:00Z","policy":"v1","source":""}}}`},
	}

	for _, tc := range garbageCases {
		for _, regime := range []liveops.Regime{liveops.OptIn, liveops.OptOut} {
			t.Run(tc.name+"/"+regime.String(), func(t *testing.T) {
				m := &consentMem{v: map[string]string{liveops.DefaultConsentManagerKey: tc.raw}}
				c := liveops.NewConsent(m, "", "v1", regime)
				if !c.Corrupt() {
					t.Fatal("expected Corrupt() to report true")
				}
				for _, spec := range c.Purposes() {
					if c.Allowed(spec.Purpose) {
						t.Fatalf("purpose %s allowed despite corrupt storage", spec.Purpose)
					}
					if !c.RequiresPrompt(spec.Purpose) {
						t.Fatalf("purpose %s did not require prompt on corrupt storage", spec.Purpose)
					}
				}
				if !c.NeedsPrompt() {
					t.Fatal("NeedsPrompt() should be true on corrupt storage")
				}
				// Saving a fresh valid choice recovers cleanly.
				if err := c.DenyAll(liveops.ConsentSourcePrompt); err != nil {
					t.Fatalf("DenyAll recovery failed: %v", err)
				}
				if c.Corrupt() || c.NeedsPrompt() {
					t.Fatalf("failed to recover after DenyAll: corrupt=%v needsPrompt=%v", c.Corrupt(), c.NeedsPrompt())
				}
			})
		}
	}

	// Legacy integer choice encoding from v1 still decodes cleanly.
	legacyInt := &consentMem{v: map[string]string{
		liveops.DefaultConsentManagerKey: `{"version":1,"records":{"analytics":{"choice":1,"at":"2026-11-28T00:00:00Z","policy":"v1","source":"prompt"}}}`,
	}}
	c := liveops.NewConsent(legacyInt, "", "v1", liveops.OptIn)
	if c.Corrupt() || !c.Allowed(liveops.AnalyticsPurpose) {
		t.Fatalf("legacy int choice failed to decode: corrupt=%v allowed=%v", c.Corrupt(), c.Allowed(liveops.AnalyticsPurpose))
	}
}

func TestConsentMigratesLegacyAnalyticsKey(t *testing.T) {
	fixed := time.Date(2026, 11, 29, 9, 30, 0, 0, time.UTC)

	t.Run("migrates granted from DefaultConsentKey over core.Storage", func(t *testing.T) {
		var c *liveops.Consent
		app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
			c = liveops.NewConsentWithOptions(liveops.ConsentOptions{
				Storage: cx.Storage(),
				Policy:  "v1",
				Regime:  liveops.OptIn,
				Now:     func() time.Time { return fixed },
			})
			return core.View{}
		}, nsgotest.Storage(map[string]string{
			liveops.DefaultConsentKey: "granted",
		}))

		if !c.Allowed(liveops.AnalyticsPurpose) {
			t.Fatal("migrated analytics consent should be allowed")
		}
		if c.Allowed(liveops.CrashPurpose) {
			t.Fatal("migration must not grant other purposes")
		}
		rec, ok := c.Record(liveops.AnalyticsPurpose)
		if !ok || rec.Choice != liveops.GrantedChoice || rec.Source != liveops.ConsentSourceMigration || rec.Policy != "v1" || !rec.At.Equal(fixed) {
			t.Fatalf("unexpected migrated record: ok=%v rec=%+v", ok, rec)
		}
		raw, exists := app.Storage().GetItem(liveops.DefaultConsentManagerKey)
		if !exists || !strings.Contains(raw, `"version":1`) || !strings.Contains(raw, `"choice":"granted"`) {
			t.Fatalf("migrated envelope not written: exists=%v raw=%s", exists, raw)
		}

		// Policy bump re-prompts even after migration.
		cV2 := liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Storage: app.Storage(),
			Policy:  "v2",
			Regime:  liveops.OptIn,
		})
		if cV2.Allowed(liveops.AnalyticsPurpose) || !cV2.RequiresPrompt(liveops.AnalyticsPurpose) {
			t.Fatal("policy bump after migration should require prompt")
		}
	})

	t.Run("migrates denied from DefaultConsentKey", func(t *testing.T) {
		m := &consentMem{v: map[string]string{liveops.DefaultConsentKey: "denied"}}
		c := liveops.NewConsent(m, "", "v1", liveops.OptOut)
		if c.Allowed(liveops.AnalyticsPurpose) {
			t.Fatal("migrated denial should remain denied even under OptOut")
		}
		if c.RequiresPrompt(liveops.AnalyticsPurpose) {
			t.Fatal("migrated denial should not re-prompt under same policy")
		}
	})

	t.Run("migrates in-place when legacy bare string stored under manager key", func(t *testing.T) {
		m := &consentMem{v: map[string]string{liveops.DefaultConsentManagerKey: "granted"}}
		c := liveops.NewConsent(m, "", "v1", liveops.OptIn)
		if !c.Allowed(liveops.AnalyticsPurpose) {
			t.Fatal("in-place legacy grant did not migrate")
		}
		if !strings.Contains(m.v[liveops.DefaultConsentManagerKey], `"version":1`) {
			t.Fatalf("in-place migration did not upgrade stored format: %s", m.v[liveops.DefaultConsentManagerKey])
		}
	})

	t.Run("corrupt legacy analytics key fails closed", func(t *testing.T) {
		m := &consentMem{v: map[string]string{liveops.DefaultConsentKey: "maybe"}}
		c := liveops.NewConsent(m, "", "v1", liveops.OptOut)
		if !c.Corrupt() || c.Allowed(liveops.AnalyticsPurpose) {
			t.Fatalf("corrupt legacy value should fail closed: corrupt=%v allowed=%v", c.Corrupt(), c.Allowed(liveops.AnalyticsPurpose))
		}
	})

	t.Run("DisableLegacyMigration skips legacy key", func(t *testing.T) {
		m := &consentMem{v: map[string]string{liveops.DefaultConsentKey: "granted"}}
		c := liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Store:                  m,
			Policy:                 "v1",
			Regime:                 liveops.OptIn,
			DisableLegacyMigration: true,
		})
		if c.Allowed(liveops.AnalyticsPurpose) {
			t.Fatal("migration ran despite DisableLegacyMigration")
		}
	})

	t.Run("custom purposes without analytics ignore legacy analytics key", func(t *testing.T) {
		m := &consentMem{v: map[string]string{liveops.DefaultConsentKey: "granted"}}
		c := liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Store:  m,
			Policy: "v1",
			Regime: liveops.OptOut,
			Purposes: []liveops.PurposeSpec{
				{Purpose: liveops.CrashPurpose},
			},
		})
		if c.Corrupt() {
			t.Fatal("legacy analytics key should not corrupt custom consent without analytics purpose")
		}
		if !c.Allowed(liveops.CrashPurpose) {
			t.Fatal("crash purpose should follow OptOut default")
		}
	})
}

func TestConsentCustomPurposesGPCAndDeterministicJSON(t *testing.T) {
	fixed := time.Date(2026, 11, 30, 8, 15, 0, 0, time.UTC)
	m := &consentMem{v: map[string]string{}}
	custom := liveops.Purpose("telemetry")
	c := liveops.NewConsentWithOptions(liveops.ConsentOptions{
		Store:  m,
		Policy: "2026-11",
		Regime: liveops.OptOut,
		GPC:    true,
		Now:    func() time.Time { return fixed },
		Purposes: []liveops.PurposeSpec{
			{Purpose: custom, Title: "Telemetry", Description: "Frame timing metrics.", RespectsGPC: true},
			{Purpose: liveops.CrashPurpose, Title: "Crash diagnostics", Description: "Stack traces.", RespectsGPC: false},
		},
	})
	if !c.GPCActive() {
		t.Fatal("expected GPCActive to be true")
	}
	if c.Allowed(custom) {
		t.Fatal("GPC should opt out RespectsGPC purpose under OptOut")
	}
	if !c.Allowed(liveops.CrashPurpose) {
		t.Fatal("non-GPC purpose should remain allowed under OptOut")
	}
	if c.Allowed(liveops.MarketingPurpose) {
		t.Fatal("undeclared purpose must fail closed")
	}
	if err := c.Set(liveops.MarketingPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); !errors.Is(err, liveops.ErrInvalidConsentRecord) {
		t.Fatalf("Set undeclared err=%v, want ErrInvalidConsentRecord", err)
	}
	rec, ok := c.Record(custom)
	if !ok || rec.Source != liveops.ConsentSourceGPC || rec.Choice != liveops.DeniedChoice {
		t.Fatalf("unexpected GPC record: ok=%v rec=%+v", ok, rec)
	}

	// Explicit settings choice overrides GPC for the player.
	if err := c.Set(custom, liveops.GrantedChoice, liveops.ConsentSourceSettings); err != nil {
		t.Fatalf("explicit settings grant: %v", err)
	}
	if !c.Allowed(custom) {
		t.Fatal("explicit grant should allow custom purpose")
	}

	// Deterministic round-trip through load and save.
	firstRaw := m.v[liveops.DefaultConsentManagerKey]
	c2 := liveops.NewConsentWithOptions(liveops.ConsentOptions{
		Store:  m,
		Policy: "2026-11",
		Regime: liveops.OptOut,
		Now:    func() time.Time { return fixed },
		Purposes: []liveops.PurposeSpec{
			{Purpose: custom, RespectsGPC: true},
			{Purpose: liveops.CrashPurpose, RespectsGPC: false},
		},
	})
	if err := c2.Set(custom, liveops.GrantedChoice, liveops.ConsentSourceSettings); err != nil {
		t.Fatalf("resave: %v", err)
	}
	if m.v[liveops.DefaultConsentManagerKey] != firstRaw {
		t.Fatalf("non-deterministic round-trip:\ngot:  %s\nwant: %s", m.v[liveops.DefaultConsentManagerKey], firstRaw)
	}
}

func TestConsentFailedSaveFailsClosed(t *testing.T) {
	m := &consentMem{v: map[string]string{}}
	c := liveops.NewConsent(m, "", "v1", liveops.OptIn)

	m.setErr = errors.New("quota exceeded")
	if err := c.Set(liveops.AnalyticsPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err == nil {
		t.Fatal("expected storage error on grant")
	}
	if c.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("failed grant save must not allow analytics in memory")
	}

	m.setErr = nil
	if err := c.Set(liveops.AnalyticsPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatalf("grant failed: %v", err)
	}
	m.setErr = errors.New("quota exceeded")
	if err := c.Set(liveops.AnalyticsPurpose, liveops.DeniedChoice, liveops.ConsentSourceSettings); err == nil {
		t.Fatal("expected storage error on revoke")
	}
	if c.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("failed revocation save must still stop collection immediately")
	}

	// Failed ApplyGPC save must also keep GPC denials active on subsequent reads.
	m2 := &consentMem{v: map[string]string{}}
	c2 := liveops.NewConsent(m2, "", "v1", liveops.OptOut)
	if err := c2.Set(liveops.AnalyticsPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatalf("grant failed: %v", err)
	}
	m2.setErr = errors.New("quota exceeded")
	if err := c2.ApplyGPC(); err == nil {
		t.Fatal("expected storage error on ApplyGPC")
	}
	if c2.Allowed(liveops.AnalyticsPurpose) {
		t.Fatal("failed ApplyGPC save must not revert to stored grant")
	}
}

type atomicRevokeProvider struct {
	purges atomic.Int32
}

func (p *atomicRevokeProvider) Send(liveops.Event) error { return nil }
func (p *atomicRevokeProvider) Flush() error             { return nil }
func (p *atomicRevokeProvider) Purge() error             { p.purges.Add(1); return nil }

func TestAnalyticsWithConsentConcurrentRevocationPurgesOnce(t *testing.T) {
	m := &consentMem{v: map[string]string{}}
	consent := liveops.NewConsent(m, "", "v1", liveops.OptIn)
	prov := &atomicRevokeProvider{}
	an := liveops.NewAnalyticsWithConsent(consent, liveops.AnalyticsPurpose, prov)
	defer an.Close()

	if err := an.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatalf("grant: %v", err)
	}

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = an.SetConsent(liveops.ConsentDenied)
		}()
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = an.Track("race_event", nil)
		}()
	}
	wg.Wait()

	if got := prov.purges.Load(); got != 1 {
		t.Fatalf("concurrent revocation purges=%d, want 1", got)
	}
	if an.Track("after_concurrent_revoke", nil) {
		t.Fatal("Track succeeded after concurrent revocation")
	}
}

func TestAnalyticsWithConsentGatingAndPurge(t *testing.T) {
	prov := &fakeAnalyticsProvider{}
	var consent *liveops.Consent
	var an *liveops.Analytics

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		consent = liveops.NewConsentWithOptions(liveops.ConsentOptions{
			Storage: cx.Storage(),
			Policy:  "v1",
			Regime:  liveops.OptIn,
		})
		an = liveops.NewAnalyticsWithConsent(consent, liveops.AnalyticsPurpose, prov)
		an.SetClock(cx.Now)
		return core.View{}
	})
	defer an.Close()

	if an.Purpose() != liveops.AnalyticsPurpose {
		t.Fatalf("purpose=%q, want analytics", an.Purpose())
	}
	if an.Track("before_grant", nil) || len(prov.events) != 0 {
		t.Fatal("event sent before grant")
	}

	// Granting crash does not open analytics.
	if err := consent.Set(liveops.CrashPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatal(err)
	}
	if an.Track("still_blocked", nil) || len(prov.events) != 0 {
		t.Fatal("crash consent leaked into analytics")
	}

	// Granting analytics allows events.
	if err := consent.Set(liveops.AnalyticsPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatal(err)
	}
	if an.Consent() != liveops.ConsentGranted {
		t.Fatalf("analytics consent=%v, want granted", an.Consent())
	}
	if !an.Track("level_start", map[string]any{"level": 1}) || len(prov.events) != 1 {
		t.Fatalf("tracked events=%d, want 1", len(prov.events))
	}

	// Revoking via shared Consent manager purges provider once and blocks new events.
	if err := consent.Set(liveops.AnalyticsPurpose, liveops.DeniedChoice, liveops.ConsentSourceSettings); err != nil {
		t.Fatal(err)
	}
	if prov.purges != 1 || len(prov.events) != 0 {
		t.Fatalf("purges=%d events=%d, want 1 and 0", prov.purges, len(prov.events))
	}
	if an.Track("after_revoke", nil) {
		t.Fatal("Track succeeded after revocation")
	}

	// Re-grant and revoke through Analytics.SetConsent (must purge once, not twice).
	if err := an.SetConsent(liveops.ConsentGranted); err != nil {
		t.Fatal(err)
	}
	if !an.Track("again", nil) || len(prov.events) != 1 {
		t.Fatal("expected event after re-grant")
	}
	if err := an.SetConsent(liveops.ConsentDenied); err != nil {
		t.Fatal(err)
	}
	if prov.purges != 2 || len(prov.events) != 0 {
		t.Fatalf("purges=%d events=%d, want 2 and 0", prov.purges, len(prov.events))
	}

	// External storage clear stops collection immediately.
	if err := consent.Set(liveops.AnalyticsPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatal(err)
	}
	app.Storage().RemoveItem(liveops.DefaultConsentManagerKey)
	if an.Track("after_clear", nil) {
		t.Fatal("Track succeeded after external storage clear")
	}

	// OptOut regime allows analytics until GPC or explicit denial, which purges buffered events.
	optOutProv := &fakeAnalyticsProvider{}
	optOutConsent := liveops.NewConsent(nil, "", "v1", liveops.OptOut)
	optOutAn := liveops.NewAnalyticsWithConsent(optOutConsent, liveops.AnalyticsPurpose, optOutProv)
	defer optOutAn.Close()
	if !optOutAn.Track("optout_allowed", nil) || len(optOutProv.events) != 1 {
		t.Fatal("OptOut analytics should allow by default")
	}
	if err := optOutConsent.ApplyGPC(); err != nil {
		t.Fatal(err)
	}
	if optOutProv.purges != 1 || optOutAn.Track("after_gpc", nil) {
		t.Fatalf("GPC did not purge and block: purges=%d", optOutProv.purges)
	}

	// Nil Consent fails closed.
	nilAn := liveops.NewAnalyticsWithConsent(nil, "", prov)
	if nilAn.Track("blocked", nil) || nilAn.Consent() != liveops.ConsentUnknown {
		t.Fatal("nil consent analytics must fail closed")
	}
}

func TestCrashReporterConsentGating(t *testing.T) {
	m := &consentMem{v: map[string]string{}}
	consent := liveops.NewConsent(m, "", "v1", liveops.OptIn)
	queueDir := t.TempDir()

	captured := 0
	var reports []liveops.CrashReport
	cr := liveops.NewCrashReporter(liveops.CrashOptions{
		Consent:  consent,
		QueueDir: queueDir,
		CaptureState: func() any {
			captured++
			return map[string]any{"hp": 100}
		},
		Reporter: func(r liveops.CrashReport) {
			reports = append(reports, r)
		},
	})

	// Before crash consent: panic is recovered, but CaptureState is not invoked and nothing is queued or reported.
	if !cr.RunSafe(func() { panic("no consent crash") }) {
		t.Fatal("RunSafe did not report panic")
	}
	if captured != 0 || len(reports) != 0 {
		t.Fatalf("crash ran without consent: captured=%d reports=%d", captured, len(reports))
	}
	queued, err := liveops.LoadQueuedReports(queueDir)
	if err != nil || len(queued) != 0 {
		t.Fatalf("queue polluted without consent: err=%v queued=%d", err, len(queued))
	}

	// Granting analytics only must still keep crash diagnostics blocked.
	if err := consent.Set(liveops.AnalyticsPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatal(err)
	}
	cr.RunSafe(func() { panic("analytics only") })
	if captured != 0 || len(reports) != 0 {
		t.Fatalf("analytics consent leaked into crash reporter: captured=%d reports=%d", captured, len(reports))
	}

	// Granting crash consent enables CaptureState, QueueDir and Reporter.
	if err := consent.Set(liveops.CrashPurpose, liveops.GrantedChoice, liveops.ConsentSourcePrompt); err != nil {
		t.Fatal(err)
	}
	cr.RunSafe(func() { panic("consented crash") })
	if captured != 1 || len(reports) != 1 || reports[0].State == nil {
		t.Fatalf("consented crash did not report full state: captured=%d reports=%+v", captured, reports)
	}

	// CrashUploader wired to shared Consent respects revocation and re-grant.
	if err := consent.Set(liveops.CrashPurpose, liveops.DeniedChoice, liveops.ConsentSourceSettings); err != nil {
		t.Fatal(err)
	}
	var uploaded []liveops.CrashReport
	uploader := liveops.CrashUploader{
		QueueDir: queueDir,
		Consent:  func() bool { return consent.Allowed(liveops.CrashPurpose) },
		Upload:   func(r liveops.CrashReport) error { uploaded = append(uploaded, r); return nil },
	}
	if err := uploader.Flush(); err != nil || len(uploaded) != 0 {
		t.Fatalf("uploader flushed despite denied crash consent: err=%v uploaded=%d", err, len(uploaded))
	}
	if err := consent.Set(liveops.CrashPurpose, liveops.GrantedChoice, liveops.ConsentSourceSettings); err != nil {
		t.Fatal(err)
	}
	if err := uploader.Flush(); err != nil || len(uploaded) != 1 {
		t.Fatalf("uploader did not flush after re-grant: err=%v uploaded=%d", err, len(uploaded))
	}
}
