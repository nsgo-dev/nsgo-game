package analytics_test

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/backend"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/analytics"
)

func TestValidationScalarsCapsAndForbiddenKeys(t *testing.T) {
	if len(analytics.ForbiddenKeys()) == 0 {
		t.Fatal("ForbiddenKeys() is empty")
	}
	for _, k := range []string{"email", "EMAIL", "phone-number", "free.text", "password", "user_input"} {
		if !analytics.IsForbiddenKey(k) {
			t.Errorf("IsForbiddenKey(%q) = false, want true", k)
		}
	}
	if analytics.IsForbiddenKey("level") || analytics.IsForbiddenKey("score") {
		t.Error("non-PII keys flagged as forbidden")
	}

	valid := analytics.Event{
		Name: "level_complete",
		Properties: map[string]any{
			"level": 3,
			"score": 42.5,
			"won":   true,
			"mode":  "arcade",
			"note":  nil,
		},
	}
	if err := analytics.ValidateEvent(valid, analytics.DefaultLimits()); err != nil {
		t.Fatalf("valid event failed: %v", err)
	}

	cases := []struct {
		name string
		ev   analytics.Event
		want error
	}{
		{"empty name", analytics.Event{Name: ""}, analytics.ErrInvalidEventName},
		{"bad name chars", analytics.Event{Name: "level complete!"}, analytics.ErrInvalidEventName},
		{"nested object", analytics.Event{Name: "e", Properties: map[string]any{"nested": map[string]any{"a": 1}}}, analytics.ErrInvalidPropertyValue},
		{"slice value", analytics.Event{Name: "e", Properties: map[string]any{"tags": []string{"a"}}}, analytics.ErrInvalidPropertyValue},
		{"nan float", analytics.Event{Name: "e", Properties: map[string]any{"x": math.NaN()}}, analytics.ErrInvalidPropertyValue},
		{"inf float", analytics.Event{Name: "e", Properties: map[string]any{"x": math.Inf(1)}}, analytics.ErrInvalidPropertyValue},
		{"forbidden email", analytics.Event{Name: "e", Properties: map[string]any{"email": "a@b.c"}}, analytics.ErrForbiddenPropertyKey},
		{"forbidden free_text", analytics.Event{Name: "e", Properties: map[string]any{"free_text": "hello"}}, analytics.ErrForbiddenPropertyKey},
		{"string too long", analytics.Event{Name: "e", Properties: map[string]any{"s": strings.Repeat("x", 300)}}, analytics.ErrPropertyTooLarge},
		{"seq exceeds int64", analytics.Event{Name: "e", Seq: math.MaxInt64 + 1}, analytics.ErrInvalidContext},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := analytics.ValidateEvent(tc.ev, analytics.DefaultLimits())
			if !errors.Is(err, tc.want) {
				t.Fatalf("ValidateEvent = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestCatalogValidationAcceptAndRefuse(t *testing.T) {
	raw, err := os.ReadFile("testdata/catalog.yaml")
	if err != nil {
		t.Fatal(err)
	}
	cat, err := analytics.ParseCatalog(raw)
	if err != nil {
		t.Fatalf("ParseCatalog: %v", err)
	}

	if err := cat.ValidateEvent(analytics.Event{
		Name:       "level_complete",
		Properties: map[string]any{"level": 2, "mode": "story", "won": true},
	}); err != nil {
		t.Fatalf("known valid event rejected: %v", err)
	}

	if err := cat.ValidateEvent(analytics.Event{Name: "unlisted_event"}); !errors.Is(err, analytics.ErrUnknownEvent) {
		t.Fatalf("unknown event under refuse = %v, want ErrUnknownEvent", err)
	}
	if err := cat.ValidateEvent(analytics.Event{Name: "level_complete", Properties: map[string]any{"won": true}}); !errors.Is(err, analytics.ErrMissingProperty) {
		t.Fatalf("missing required property = %v, want ErrMissingProperty", err)
	}
	if err := cat.ValidateEvent(analytics.Event{Name: "level_complete", Properties: map[string]any{"level": "three"}}); !errors.Is(err, analytics.ErrPropertyTypeMismatch) {
		t.Fatalf("wrong property type = %v, want ErrPropertyTypeMismatch", err)
	}
	if err := cat.ValidateEvent(analytics.Event{Name: "level_complete", Properties: map[string]any{"level": 1, "mode": strings.Repeat("a", 40)}}); !errors.Is(err, analytics.ErrPropertyTooLarge) {
		t.Fatalf("property maxLength violation = %v, want ErrPropertyTooLarge", err)
	}

	// Catalog configured to accept unknown events still enforces global caps.
	openCat, err := analytics.ParseCatalog([]byte("version: 1\nunknownEvents: accept\n"))
	if err != nil {
		t.Fatal(err)
	}
	if err := openCat.ValidateEvent(analytics.Event{Name: "custom_ev", Properties: map[string]any{"k": "v"}}); err != nil {
		t.Fatalf("unknown event under accept rejected: %v", err)
	}
}

func TestFileSinkDailyFilesDedupAcrossRestartAndProfiles(t *testing.T) {
	dir := t.TempDir()
	sink, err := analytics.OpenFileSink(analytics.FileSinkOptions{Dir: dir, Retain: 2, Sync: true})
	if err != nil {
		t.Fatalf("OpenFileSink: %v", err)
	}

	ctx := context.Background()
	day1 := time.Date(2026, 11, 28, 23, 50, 0, 0, time.UTC)
	day2 := time.Date(2026, 11, 29, 0, 10, 0, 0, time.UTC)
	day4 := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

	n, err := sink.WriteEvents(ctx, []analytics.Record{
		{V: 1, ReceivedAt: day1, Source: analytics.SourceClient, Event: analytics.Event{Name: "start", Time: day1, Install: "i1", Session: "s1", Seq: 1}},
		{V: 1, ReceivedAt: day2, Source: analytics.SourceClient, Event: analytics.Event{Name: "play", Time: day2, Install: "i1", Session: "s1", Seq: 2}},
		// Duplicate inside same batch is dropped.
		{V: 1, ReceivedAt: day2, Source: analytics.SourceClient, Event: analytics.Event{Name: "play", Time: day2, Install: "i1", Session: "s1", Seq: 2}},
	})
	if err != nil || n != 2 {
		t.Fatalf("WriteEvents = (%d, %v), want (2, nil)", n, err)
	}

	p, err := sink.UpdateProfile(ctx, "acct-42", day2, map[string]any{"vip": true, "cohort": "beta"})
	if err != nil {
		t.Fatalf("UpdateProfile: %v", err)
	}
	if !p.FirstSeen.Equal(day2) || !p.LastSeen.Equal(day2) || p.Properties["cohort"] != "beta" {
		t.Fatalf("profile = %+v", p)
	}
	_ = sink.Close()

	// Reopen sink from disk: dedup keys and profiles survive restart.
	sink2, err := analytics.OpenFileSink(analytics.FileSinkOptions{Dir: dir, Retain: 2})
	if err != nil {
		t.Fatalf("reopen FileSink: %v", err)
	}
	defer func() { _ = sink2.Close() }()

	// Retried event from day2 is dropped after restart.
	n, err = sink2.WriteEvents(ctx, []analytics.Record{
		{V: 1, ReceivedAt: day2, Source: analytics.SourceClient, Event: analytics.Event{Name: "play", Time: day2, Install: "i1", Session: "s1", Seq: 2}},
		{V: 1, ReceivedAt: day4, Source: analytics.SourceClient, Event: analytics.Event{Name: "end", Time: day4, Install: "i1", Session: "s2", Seq: 3}},
	})
	if err != nil || n != 1 {
		t.Fatalf("reopened WriteEvents = (%d, %v), want (1, nil)", n, err)
	}

	// Retain=2 relative to 2026-12-01 expires 2026-11-28 (< 2026-11-29).
	days, err := analytics.Days(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0] != "2026-11-29" || days[1] != "2026-12-01" {
		t.Fatalf("days = %v, want [2026-11-29 2026-12-01]", days)
	}

	recs, err := analytics.ReadDay(dir, "2026-11-29")
	if err != nil || len(recs) != 1 || recs[0].Name != "play" {
		t.Fatalf("ReadDay(2026-11-29) = (%+v, %v)", recs, err)
	}

	// Profile persisted and first_seen updates earlier when day1 arrives.
	p2, err := sink2.UpdateProfile(ctx, "acct-42", day1, map[string]any{"level": 10})
	if err != nil {
		t.Fatal(err)
	}
	if !p2.FirstSeen.Equal(day1) || !p2.LastSeen.Equal(day2) || p2.Properties["cohort"] != "beta" || p2.Properties["level"] != 10 {
		t.Fatalf("reopened profile = %+v", p2)
	}
}

func TestDeriveSessionsAndEvents(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	records := []analytics.Record{
		{Account: "a1", Event: analytics.Event{Name: "level_start", Time: t0.Add(2 * time.Minute), Install: "i1", Session: "s1", AppVersion: "1.0", Platform: "ios", Locale: "en-US"}},
		{Account: "a1", Event: analytics.Event{Name: "app_open", Time: t0, Install: "i1", Session: "s1", AppVersion: "1.0", Platform: "ios", Locale: "en-US"}},
		{Account: "a1", Event: analytics.Event{Name: "level_win", Time: t0.Add(5 * time.Minute), Install: "i1", Session: "s1"}},
		{Account: "a1", Event: analytics.Event{Name: "app_open", Time: t0.Add(1 * time.Hour), Install: "i1", Session: "s2"}},
	}
	sessions := analytics.DeriveSessions(records)
	if len(sessions) != 2 {
		t.Fatalf("len(sessions) = %d, want 2", len(sessions))
	}
	if sessions[0].Session != "s1" || sessions[0].Duration != 5*time.Minute || sessions[0].EventCount != 3 {
		t.Fatalf("session[0] = %+v", sessions[0])
	}
	derived := analytics.DeriveSessionEvents(records)
	if len(derived) != 4 {
		t.Fatalf("len(derived) = %d, want 4", len(derived))
	}
	if derived[0].Name != analytics.EventSessionStart || !derived[0].Time.Equal(t0) {
		t.Fatalf("derived[0] = %+v", derived[0])
	}
	if derived[1].Name != analytics.EventSessionEnd || derived[1].Properties["duration_ms"] != int64(300000) || derived[1].Properties["event_count"] != 3 {
		t.Fatalf("derived[1] = %+v", derived[1])
	}
}

func TestHTTPCollectorAuthGzipDedupServerEmitAndBackendMount(t *testing.T) {
	priv, err := authtoken.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 1, 15, 0, 0, 0, time.UTC)
	signer, err := authtoken.NewSigner(priv, "https://accounts.example.com", "gameserver", 10*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	signer.Now = func() time.Time { return now }

	verifier, err := authtoken.NewVerifierFor(signer.KeySet(), "analytics")
	if err != nil {
		t.Fatal(err)
	}
	verifier.Now = func() time.Time { return now }

	validTok, _, err := signer.IssueFor("acct-7", "analytics")
	if err != nil {
		t.Fatal(err)
	}
	wrongAudTok, _, err := signer.Issue("acct-7")
	if err != nil {
		t.Fatal(err)
	}

	cat, err := analytics.ParseCatalog([]byte(`version: 1
unknownEvents: refuse
events:
  - name: level_complete
    properties:
      - name: level
        type: number
        required: true
  - name: match_result
    properties:
      - name: winner
        type: string
        required: true
`))
	if err != nil {
		t.Fatal(err)
	}

	sink := analytics.NewMemorySink()
	svc, err := analytics.NewService(analytics.ServiceOptions{
		Sink:    sink,
		Catalog: cat,
		Tokens:  verifier,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	// Mount inside pkg/online/backend as #1694 describes.
	mux := backend.New(nil)
	if err := mux.Mount("/analytics", svc.Handler()); err != nil {
		t.Fatalf("backend.Mount: %v", err)
	}
	ts := httptest.NewServer(mux)
	defer ts.Close()

	eventsURL := ts.URL + "/analytics/v1/events"
	propsURL := ts.URL + "/analytics/v1/properties"

	evLine, _ := json.Marshal(analytics.Event{
		Name:       "level_complete",
		Properties: map[string]any{"level": 4},
		Time:       now,
		Install:    "inst-1",
		Session:    "sess-1",
		Seq:        1,
	})
	batch := append(evLine, '\n')

	// 1. Optional auth: anonymous gzipped batch succeeds.
	anonSink, err := analytics.NewHTTPSink(analytics.HTTPSinkOptions{Endpoint: eventsURL, Client: ts.Client()})
	if err != nil {
		t.Fatal(err)
	}
	if err := anonSink(batch); err != nil {
		t.Fatalf("anonymous batch failed: %v", err)
	}

	// 2. Retry same (install, seq) with valid token is idempotently deduplicated.
	authedSink, err := analytics.NewHTTPSink(analytics.HTTPSinkOptions{
		Endpoint: eventsURL,
		Client:   ts.Client(),
		Token:    func() string { return validTok },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := authedSink(batch); err != nil {
		t.Fatalf("retried batch failed: %v", err)
	}
	if got := len(sink.Records()); got != 1 {
		t.Fatalf("records after duplicate retry = %d, want 1", got)
	}

	// 3. Invalid / wrong-audience token is refused with 401.
	badSink, _ := analytics.NewHTTPSink(analytics.HTTPSinkOptions{
		Endpoint: eventsURL,
		Client:   ts.Client(),
		Token:    func() string { return wrongAudTok },
	})
	err = badSink(batch)
	var httpErr *analytics.HTTPError
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusUnauthorized {
		t.Fatalf("wrong audience error = %v, want HTTP 401", err)
	}

	// 4. Unknown event rejected by catalog with 400.
	unknownLine, _ := json.Marshal(analytics.Event{Name: "secret_debug", Time: now, Install: "inst-1", Seq: 2})
	err = authedSink(append(unknownLine, '\n'))
	if !errors.As(err, &httpErr) || httpErr.StatusCode != http.StatusBadRequest {
		t.Fatalf("unknown event error = %v, want HTTP 400", err)
	}

	// 5. Authenticated batch with new seq attaches Account and updates first_seen/last_seen.
	ev2, _ := json.Marshal(analytics.Event{Name: "level_complete", Properties: map[string]any{"level": 5}, Time: now, Install: "inst-1", Session: "sess-1", Seq: 2})
	if err := authedSink(append(ev2, '\n')); err != nil {
		t.Fatalf("authenticated batch failed: %v", err)
	}
	recs := sink.Records()
	if len(recs) != 2 || recs[1].Account != "acct-7" || recs[1].Source != analytics.SourceClient {
		t.Fatalf("records = %+v", recs)
	}

	// 6. Server-side Emit uses the exact same catalog and sink.
	if err := svc.Emit(context.Background(), "acct-7", analytics.Event{
		Name:       "match_result",
		Properties: map[string]any{"winner": "acct-7"},
	}); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	recs = sink.Records()
	if len(recs) != 3 || recs[2].Source != analytics.SourceServer || recs[2].Name != "match_result" {
		t.Fatalf("records after Emit = %+v", recs)
	}

	// 7. POST /v1/properties requires auth and merges scalar properties.
	req, _ := http.NewRequest(http.MethodPost, propsURL, strings.NewReader(`{"properties":{"segment":"whale","rank":1}}`))
	resp, err := ts.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("unauthenticated /v1/properties status = %d, want 401", resp.StatusCode)
	}

	req2, _ := http.NewRequest(http.MethodPost, propsURL, strings.NewReader(`{"properties":{"segment":"returning","rank":2}}`))
	req2.Header.Set("Authorization", "Bearer "+validTok)
	resp2, err := ts.Client().Do(req2)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp2.Body.Close() }()
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("authenticated /v1/properties status = %d, want 200", resp2.StatusCode)
	}
	var prof analytics.AccountProfile
	if err := json.NewDecoder(resp2.Body).Decode(&prof); err != nil {
		t.Fatal(err)
	}
	if prof.Account != "acct-7" || prof.Properties["segment"] != "returning" {
		t.Fatalf("profile = %+v", prof)
	}

	// 8. Gzip bomb over MaxBatchBytes is refused with 413.
	var gzBuf bytes.Buffer
	gz := gzip.NewWriter(&gzBuf)
	_, _ = gz.Write(bytes.Repeat([]byte("a"), analytics.DefaultMaxBatchBytes+1024))
	_ = gz.Close()
	bombReq, _ := http.NewRequest(http.MethodPost, eventsURL, &gzBuf)
	bombReq.Header.Set("Content-Encoding", "gzip")
	bombResp, err := ts.Client().Do(bombReq)
	if err != nil {
		t.Fatal(err)
	}
	_ = bombResp.Body.Close()
	if bombResp.StatusCode != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized gzip status = %d, want 413", bombResp.StatusCode)
	}
}

func TestCatalogValidateEventConcurrentUncompiled(t *testing.T) {
	cat := &analytics.Catalog{
		Version:       analytics.CatalogVersion,
		UnknownEvents: analytics.UnknownEventsRefuse,
		Events: []analytics.EventSpec{
			{
				Name: "level_complete",
				Properties: []analytics.PropertySpec{
					{Name: "level", Type: analytics.PropertyNumber, Required: true},
				},
			},
		},
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(level int) {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				if err := cat.ValidateEvent(analytics.Event{
					Name:       "level_complete",
					Properties: map[string]any{"level": level + j},
				}); err != nil {
					t.Errorf("ValidateEvent failed: %v", err)
				}
			}
		}(i)
	}
	wg.Wait()
}

func TestFileSinkRetentionUsesReceivedAtNotFutureClientTime(t *testing.T) {
	dir := t.TempDir()
	sink, err := analytics.OpenFileSink(analytics.FileSinkOptions{Dir: dir, Retain: 2})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sink.Close() }()

	ctx := context.Background()
	today := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	futureClientTime := time.Date(2099, 1, 1, 0, 0, 0, 0, time.UTC)

	if _, err := sink.WriteEvents(ctx, []analytics.Record{
		{V: 1, ReceivedAt: today, Source: analytics.SourceClient, Event: analytics.Event{Name: "normal", Time: today, Install: "i1", Seq: 1}},
		{V: 1, ReceivedAt: today, Source: analytics.SourceClient, Event: analytics.Event{Name: "clock_skew", Time: futureClientTime, Install: "i1", Seq: 2}},
	}); err != nil {
		t.Fatal(err)
	}

	days, err := analytics.Days(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(days) != 2 || days[0] != "2026-12-01" || days[1] != "2099-01-01" {
		t.Fatalf("days = %v, want [2026-12-01 2099-01-01] (future client clock must not expire today's file)", days)
	}
}
