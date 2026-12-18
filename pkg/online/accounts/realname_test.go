package accounts_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction"
	"github.com/nsgo-dev/nsgo-game/pkg/online/antiaddiction/nppa"
)

func makeValidID(area6, birth8, seq3 string) string {
	weights := [17]int{7, 9, 10, 5, 8, 4, 2, 1, 6, 3, 7, 9, 10, 5, 8, 4, 2}
	checks := [11]byte{'1', '0', 'X', '9', '8', '7', '6', '5', '4', '3', '2'}
	body := area6 + birth8 + seq3
	sum := 0
	for i := range 17 {
		sum += int(body[i]-'0') * weights[i]
	}
	return body + string(checks[sum%11])
}

func newComplianceService(t *testing.T, clock *time.Time, opts accounts.Options) *accounts.Service {
	t.Helper()
	key, err := authtoken.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	cfg := accounts.DefaultConfig("https://accounts.example.com", "my-game")
	cfg.Password.Argon2id = accounts.Argon2Params{Time: 1, MemoryKiB: 1024, Threads: 1}
	if opts.Store == nil {
		opts.Store = accounts.NewMemoryStore()
	}
	opts.Key = key
	if opts.Now == nil && clock != nil {
		opts.Now = func() time.Time { return *clock }
	}
	svc, err := accounts.New(cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

type fakeRealNameAuthority struct {
	mu      sync.Mutex
	verify  func(ctx context.Context, accountID, realName, idNumber string) (accounts.RealNameResult, error)
	query   func(ctx context.Context, accountID string) (accounts.RealNameResult, error)
	calls   int
	queries int
}

func (f *fakeRealNameAuthority) VerifyRealName(ctx context.Context, accountID, realName, idNumber string) (accounts.RealNameResult, error) {
	f.mu.Lock()
	f.calls++
	fn := f.verify
	f.mu.Unlock()
	return fn(ctx, accountID, realName, idNumber)
}

func (f *fakeRealNameAuthority) QueryRealName(ctx context.Context, accountID string) (accounts.RealNameResult, error) {
	f.mu.Lock()
	f.queries++
	fn := f.query
	f.mu.Unlock()
	return fn(ctx, accountID)
}

func TestRealNameVerificationStoresNoPIIAndRedactsLogs(t *testing.T) {
	var logBuf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&logBuf, nil))
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, antiaddiction.BeijingLocation())

	auth := &fakeRealNameAuthority{
		verify: func(_ context.Context, _, _, _ string) (accounts.RealNameResult, error) {
			return accounts.RealNameResult{Status: accounts.RealNamePending}, nil
		},
		query: func(_ context.Context, _ string) (accounts.RealNameResult, error) {
			return accounts.RealNameResult{Status: accounts.RealNameVerified, PI: "pi-opaque-token-123"}, nil
		},
	}

	svc := newComplianceService(t, &now, accounts.Options{
		RealNameVerifier: auth,
		Logger:           logger,
	})
	creds, err := svc.CreateGuest(t.Context())
	if err != nil {
		t.Fatal(err)
	}

	rawName := "王敏感"
	rawID := makeValidID("110105", "20120518", "001")

	// Submit verification -> pending.
	rn, err := svc.VerifyRealName(t.Context(), creds.AccountID, rawName, rawID)
	if err != nil {
		t.Fatalf("VerifyRealName: %v", err)
	}
	if rn.Status != accounts.RealNamePending || rn.BirthYear != 2012 || rn.BirthMonth != 5 || rn.PI != "" {
		t.Fatalf("pending RealName = %+v", rn)
	}

	// Poll pending verification -> verified.
	rn, err = svc.QueryRealName(t.Context(), creds.AccountID)
	if err != nil {
		t.Fatalf("QueryRealName: %v", err)
	}
	if rn.Status != accounts.RealNameVerified || rn.BirthYear != 2012 || rn.BirthMonth != 5 || rn.PI != "pi-opaque-token-123" {
		t.Fatalf("verified RealName = %+v", rn)
	}

	// DataExport JSON must never contain raw legal name, raw ID, birth day, or internal PI.
	exp, err := svc.DataExport(t.Context(), creds.AccountID)
	if err != nil {
		t.Fatal(err)
	}
	expJSON, err := json.Marshal(exp)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{rawName, rawID, "pi-opaque-token-123"} {
		if strings.Contains(string(expJSON), secret) {
			t.Fatalf("DataExport leaked %q: %s", secret, expJSON)
		}
		if strings.Contains(logBuf.String(), secret) {
			t.Fatalf("logs leaked %q: %s", secret, logBuf.String())
		}
	}

	// Bad ID rejected before calling verifier.
	prevCalls := auth.calls
	if _, err := svc.VerifyRealName(t.Context(), creds.AccountID, rawName, "110105201205180019"); !errors.Is(err, accounts.ErrInvalidRealName) {
		t.Fatalf("bad ID err = %v, want ErrInvalidRealName", err)
	}
	if auth.calls != prevCalls {
		t.Fatal("verifier should not be called for malformed ID")
	}

	// Verifier error quoting PII must not leak into error or logs.
	auth.verify = func(_ context.Context, _, name, id string) (accounts.RealNameResult, error) {
		return accounts.RealNameResult{}, errors.New("upstream failed for " + name + " " + id)
	}
	_, err = svc.VerifyRealName(t.Context(), creds.AccountID, rawName, rawID)
	if err == nil || strings.Contains(err.Error(), rawName) || strings.Contains(err.Error(), rawID) {
		t.Fatalf("verifier error leaked PII: %v", err)
	}
	if strings.Contains(logBuf.String(), rawName) || strings.Contains(logBuf.String(), rawID) {
		t.Fatalf("logs leaked verifier PII: %s", logBuf.String())
	}

	// Verified result without PI must be refused.
	auth.verify = func(_ context.Context, _, _, _ string) (accounts.RealNameResult, error) {
		return accounts.RealNameResult{Status: accounts.RealNameVerified, PI: ""}, nil
	}
	if _, err := svc.VerifyRealName(t.Context(), creds.AccountID, rawName, rawID); err == nil {
		t.Fatal("VerifyRealName with empty PI unexpectedly succeeded")
	}
}

func TestRefreshPlayWindowAndGuestTrialEnforcement(t *testing.T) {
	loc := antiaddiction.BeijingLocation()
	cal, err := antiaddiction.ParseCalendar([]byte("version: 1\nholidays:\n  - \"2026-10-01\"\nworkdays:\n  - \"2026-10-10\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	gp := antiaddiction.DefaultGuestPolicy()
	now := time.Date(2026, 10, 2, 19, 59, 59, 0, loc) // Friday 19:59:59 CST

	svc := newComplianceService(t, &now, accounts.Options{
		RealNameVerifier: accounts.RealNameVerifierFunc(func(_ context.Context, _, _, _ string) (accounts.RealNameResult, error) {
			return accounts.RealNameResult{Status: accounts.RealNameVerified, PI: "pi-1"}, nil
		}),
		AntiAddiction: &accounts.AntiAddictionPolicy{
			Calendar:           cal,
			GuestPolicy:        &gp,
			EnforcePlayWindow:  true,
			GraceWarningWindow: 5 * time.Minute,
		},
	})

	// Unverified guest: allowed within 1-hour trial, refused once expired.
	guest, err := svc.CreateGuest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(t.Context(), guest.Session); err != nil {
		t.Fatalf("guest Refresh inside trial failed: %v", err)
	}
	now = now.Add(time.Hour) // Friday 20:59:59 CST -> guest trial expired
	if _, err := svc.Refresh(t.Context(), guest.Session); !errors.Is(err, accounts.ErrGuestTrialExpired) {
		t.Fatalf("guest Refresh after expiry = %v, want ErrGuestTrialExpired", err)
	}
	// ServiceAudience refresh remains allowed so the player can complete real-name verification.
	if _, err := svc.RefreshFor(t.Context(), guest.Session, accounts.ServiceAudience); err != nil {
		t.Fatalf("ServiceAudience refresh refused for expired guest: %v", err)
	}

	// Verify as a minor (born 2012-01 -> age 14).
	if _, err := svc.VerifyRealName(t.Context(), guest.AccountID, "张未成年", makeValidID("110105", "20120115", "001")); err != nil {
		t.Fatal(err)
	}
	// At Friday 20:59:59 CST: inside window + grace warning active!
	if _, err := svc.Refresh(t.Context(), guest.Session); err != nil {
		t.Fatalf("minor Refresh at Friday 20:59:59 failed: %v", err)
	}
	st, err := svc.PlayStatus(t.Context(), guest.AccountID)
	if err != nil || !st.Allowed || !st.GraceWarning || st.Remaining != time.Second {
		t.Fatalf("PlayStatus at 20:59:59 = %+v, err=%v", st, err)
	}

	// At Friday 21:00:00 CST: window closed -> Refresh refused with *PlayWindowError!
	now = time.Date(2026, 10, 2, 21, 0, 0, 0, loc)
	_, err = svc.Refresh(t.Context(), guest.Session)
	var pwErr *accounts.PlayWindowError
	if !errors.As(err, &pwErr) || !errors.Is(err, accounts.ErrPlayWindowClosed) {
		t.Fatalf("Refresh at 21:00:00 = %v, want *PlayWindowError", err)
	}
	if !pwErr.Until.Equal(time.Date(2026, 10, 3, 0, 0, 0, 0, loc)) {
		t.Fatalf("PlayWindowError.Until = %v, want next midnight", pwErr.Until)
	}

	// Thursday statutory holiday 20:30 CST -> allowed.
	now = time.Date(2026, 10, 1, 20, 30, 0, 0, loc)
	if _, err := svc.Refresh(t.Context(), guest.Session); err != nil {
		t.Fatalf("minor Refresh on holiday 20:30 failed: %v", err)
	}

	// Saturday workday override (2026-10-10) 20:30 CST -> refused.
	now = time.Date(2026, 10, 10, 20, 30, 0, 0, loc)
	if _, err := svc.Refresh(t.Context(), guest.Session); !errors.Is(err, accounts.ErrPlayWindowClosed) {
		t.Fatalf("minor Refresh on workday override = %v, want ErrPlayWindowClosed", err)
	}

	// Verified adult -> always allowed even on workday override.
	adult, err := svc.CreateGuest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.VerifyRealName(t.Context(), adult.AccountID, "李成年", makeValidID("110105", "19950601", "001")); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Refresh(t.Context(), adult.Session); err != nil {
		t.Fatalf("adult Refresh on workday override failed: %v", err)
	}
}

func TestSpendCapsMonthlyRolloverAndConcurrentRace(t *testing.T) {
	now := time.Date(2026, 3, 31, 15, 59, 0, 0, time.UTC) // 2026-03-31 23:59 CST
	svc := newComplianceService(t, &now, accounts.Options{
		RealNameVerifier: accounts.RealNameVerifierFunc(func(_ context.Context, _, _, _ string) (accounts.RealNameResult, error) {
			return accounts.RealNameResult{Status: accounts.RealNameVerified, PI: "pi-spend"}, nil
		}),
	})

	// Unverified guest cannot pay.
	minor, err := svc.CreateGuest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.CheckAndRecordSpend(t.Context(), minor.AccountID, 100); !errors.Is(err, accounts.ErrPaymentNotAllowed) {
		t.Fatalf("unverified spend = %v, want ErrPaymentNotAllowed", err)
	}

	// Verify as 12-year-old (born 2014-01 -> age 12: 5000 fen/payment, 20000 fen/month).
	if _, err := svc.VerifyRealName(t.Context(), minor.AccountID, "张少年", makeValidID("110105", "20140101", "001")); err != nil {
		t.Fatal(err)
	}
	// Over single-payment cap (5001 fen).
	if _, err := svc.CheckSpend(t.Context(), minor.AccountID, 5001); !errors.Is(err, accounts.ErrSpendCapExceeded) {
		t.Fatalf("over per-payment cap = %v, want ErrSpendCapExceeded", err)
	}

	// 16 concurrent goroutines each trying to spend 5000 fen against 20000 fen cap -> exactly 4 succeed!
	const workers = 16
	var okCount atomic.Int32
	var wg sync.WaitGroup
	gate := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-gate
			if _, err := svc.CheckAndRecordSpend(t.Context(), minor.AccountID, 5000); err == nil {
				okCount.Add(1)
			}
		}()
	}
	close(gate)
	wg.Wait()
	if got := okCount.Load(); got != 4 {
		t.Fatalf("concurrent spend successes = %d, want 4", got)
	}
	if _, err := svc.CheckSpend(t.Context(), minor.AccountID, 100); !errors.Is(err, accounts.ErrSpendCapExceeded) {
		t.Fatalf("after cap exhausted CheckSpend = %v, want ErrSpendCapExceeded", err)
	}

	// Advance 2 minutes across Beijing midnight -> 2026-04-01 00:01 CST -> monthly budget resets!
	now = now.Add(2 * time.Minute)
	res, err := svc.CheckAndRecordSpend(t.Context(), minor.AccountID, 5000)
	if err != nil || !res.Allowed || res.MonthKey != "2026-04" || res.MonthTotalFen != 5000 {
		t.Fatalf("April rollover spend = (%+v, %v)", res, err)
	}
}

func TestEndToEndNPPAIntegrationWithAccountsService(t *testing.T) {
	keyHex := hex.EncodeToString([]byte{
		0xaa, 0xbb, 0xcc, 0xdd, 0x11, 0x22, 0x33, 0x44,
		0x55, 0x66, 0x77, 0x88, 0x99, 0x00, 0xfe, 0xdc,
	})
	now := time.Date(2026, 12, 4, 20, 15, 0, 0, antiaddiction.BeijingLocation()) // Friday 20:15 CST

	var mu sync.Mutex
	var reported []int
	var nppaClient *nppa.Client
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawBody, _ := io.ReadAll(r.Body)
		headers := map[string]string{
			"appId":      r.Header.Get("appId"),
			"bizId":      r.Header.Get("bizId"),
			"timestamps": r.Header.Get("timestamps"),
		}
		if !nppaClient.VerifySignature(headers, r.URL.Query(), string(rawBody), r.Header.Get("sign")) {
			http.Error(w, "bad sign", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/authentication/check":
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"OK","data":{"result":{"status":0,"pi":"pi-nppa-e2e"}}}`))
		case "/behavior/collection/loginout":
			var env struct {
				Data string `json:"data"`
			}
			_ = json.Unmarshal(rawBody, &env)
			plain, err := nppaClient.DecryptData(env.Data)
			if err != nil {
				http.Error(w, "bad cipher", http.StatusBadRequest)
				return
			}
			var payload struct {
				Collections []struct {
					BT int `json:"bt"`
				} `json:"collections"`
			}
			_ = json.Unmarshal(plain, &payload)
			mu.Lock()
			for _, item := range payload.Collections {
				reported = append(reported, item.BT)
			}
			mu.Unlock()
			_, _ = w.Write([]byte(`{"errcode":0,"errmsg":"OK","data":{"results":[]}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	var err error
	nppaClient, err = nppa.NewClient(nppa.Config{
		AppID:   "app-e2e",
		BizID:   "1101000001",
		Key:     keyHex,
		BaseURL: srv.URL,
		Now:     func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}
	batcher := nppa.NewBatchReporter(nppaClient, 16)

	svc := newComplianceService(t, &now, accounts.Options{
		RealNameVerifier: accounts.RealNameVerifierFunc(func(ctx context.Context, accountID, realName, idNumber string) (accounts.RealNameResult, error) {
			res, err := nppaClient.Check(ctx, accountID, realName, idNumber)
			if err != nil {
				return accounts.RealNameResult{}, err
			}
			status := accounts.RealNameFailed
			switch res.Status {
			case nppa.StatusVerified:
				status = accounts.RealNameVerified
			case nppa.StatusPending:
				status = accounts.RealNamePending
			}
			return accounts.RealNameResult{Status: status, PI: res.PI}, nil
		}),
		BehaviorReporter: accounts.BehaviorReporterFunc(func(_ context.Context, ev accounts.BehaviorEvent) error {
			rec := nppa.BehaviorRecord{
				SessionID:    ev.SessionID,
				BehaviorType: int(ev.Kind),
				OccurredAt:   ev.At,
			}
			if ev.Verified {
				rec.UserType = nppa.UserTypeVerified
				rec.PI = ev.PI
			} else {
				rec.UserType = nppa.UserTypeGuest
				rec.DeviceID = ev.AccountID
			}
			batcher.Enqueue(rec)
			return nil
		}),
	})

	creds, err := svc.CreateGuest(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.VerifyRealName(t.Context(), creds.AccountID, "赵测试", makeValidID("110105", "19980101", "001")); err != nil {
		t.Fatalf("VerifyRealName via NPPA: %v", err)
	}
	if err := svc.SignOut(t.Context(), creds.Session); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if err := batcher.Flush(t.Context()); err != nil {
		t.Fatalf("Flush behavior batch: %v", err)
	}

	mu.Lock()
	got := append([]int(nil), reported...)
	mu.Unlock()
	if len(got) != 2 || got[0] != nppa.BehaviorLogin || got[1] != nppa.BehaviorLogout {
		t.Fatalf("reported behavior types = %v, want [1 0]", got)
	}
}
