// Package storetest is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package storetest checks an economy.RecordStore against the liveops inbox and redeemable code service contracts
// (concurrent claims of one message grant once, broadcast messages materialize lazily without per-player rows until read/claimed,
// unique codes redeem once across competing accounts, shared codes enforce total/per-account limits and expiry,
// admin campaign disable persists, and per-account/per-IP rate limits throttle brute-force redemption).
package storetest

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/economy"
	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops/inbox"
)

var epoch = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// Run runs the inbox and redeemable-code contract tests as subtests of t, each on a fresh store from open.
func Run(t *testing.T, open func(t *testing.T) economy.RecordStore) {
	tests := []struct {
		name string
		f    func(*testing.T, economy.RecordStore)
	}{
		{"ConcurrentClaimsGrantOnce", testConcurrentClaimsGrantOnce},
		{"BroadcastLazyMaterializationAndSegments", testBroadcastLazyMaterializationAndSegments},
		{"MessageExpiryAndNoAttachment", testMessageExpiryAndNoAttachment},
		{"UniqueCodeRedeemsOnceAcrossTwoAccounts", testUniqueCodeRedeemsOnceAcrossTwoAccounts},
		{"SharedCodeLimitsExpiryAndDisable", testSharedCodeLimitsExpiryAndDisable},
		{"RedeemRateLimitsPerAccountAndPerIP", testRedeemRateLimitsPerAccountAndPerIP},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) { tc.f(t, open(t)) })
	}
}

func testEconomyConfig() economy.Config {
	return economy.Config{
		Version:        economy.ConfigVersion,
		Audience:       economy.DefaultAudience,
		ServerAudience: economy.DefaultServerAudience,
		Currencies: []economy.Currency{
			{ID: "coins", Cap: 10000},
			{ID: "gems", Cap: 1000},
		},
		Items: []economy.Item{
			{ID: "potion", Cap: 50},
		},
	}
}

func newPair(t *testing.T, st economy.RecordStore, codes inbox.CodesConfig, segs map[string][]string, nowFn func() time.Time) (*economy.Service, *inbox.Service) {
	t.Helper()
	if nowFn == nil {
		nowFn = func() time.Time { return epoch }
	}
	econ, err := economy.New(testEconomyConfig(), economy.Options{
		Store: st,
		Now:   nowFn,
	})
	if err != nil {
		t.Fatalf("economy.New: %v", err)
	}
	svc, err := inbox.New(inbox.Options{
		Economy: econ,
		Codes:   codes,
		Now:     nowFn,
		AccountSegments: func(_ context.Context, account string) ([]string, error) {
			return segs[account], nil
		},
	})
	if err != nil {
		t.Fatalf("inbox.New: %v", err)
	}
	return econ, svc
}

func testConcurrentClaimsGrantOnce(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	econ, svc := newPair(t, st, inbox.CodesConfig{Version: inbox.CodesVersion}, nil, nil)

	msg, err := svc.SendMessage(ctx, inbox.SendMessageRequest{
		ID:      "comp-2026-12-01",
		Account: "p1",
		Title:   "Downtime compensation",
		Body:    "Sorry for the outage.",
		Attachment: &inbox.Attachment{
			Currencies: []economy.Amount{{ID: "gems", Amount: 200}},
			Items:      []economy.Amount{{ID: "potion", Amount: 3}},
		},
	})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}

	const workers = 16
	var (
		wg          sync.WaitGroup
		mu          sync.Mutex
		firstClaims int
		already     int
		seqSeen     int64
	)
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := svc.Claim(ctx, "p1", msg.ID)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				t.Errorf("Claim: %v", err)
				return
			}
			if res.Entry == nil {
				t.Errorf("Claim returned nil Entry")
				return
			}
			if seqSeen == 0 {
				seqSeen = res.Entry.Seq
			} else if res.Entry.Seq != seqSeen {
				t.Errorf("Entry.Seq = %d, want %d", res.Entry.Seq, seqSeen)
			}
			if res.Entry.Key != msg.ID {
				t.Errorf("Entry.Key = %q, want message ID %q", res.Entry.Key, msg.ID)
			}
			if res.Already {
				already++
			} else {
				firstClaims++
			}
		}()
	}
	wg.Wait()

	if firstClaims != 1 || already != workers-1 {
		t.Fatalf("firstClaims=%d already=%d, want 1/%d", firstClaims, already, workers-1)
	}
	state, err := econ.State(ctx, "p1")
	if err != nil {
		t.Fatal(err)
	}
	if state.Balances["gems"] != 200 || state.Inventory["potion"] != 3 {
		t.Fatalf("wallet after concurrent claims = %+v, want gems=200 potion=3", state)
	}
	// Repeating Claim after completion remains idempotent.
	replay, err := svc.Claim(ctx, "p1", msg.ID)
	if err != nil || !replay.Already || replay.Entry == nil || replay.Entry.Seq != seqSeen {
		t.Fatalf("replay Claim = %+v, %v", replay, err)
	}
}

func testBroadcastLazyMaterializationAndSegments(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	segs := map[string][]string{
		"p1": {"beta"},
		"p2": {},
	}
	econ, svc := newPair(t, st, inbox.CodesConfig{Version: inbox.CodesVersion}, segs, nil)

	allMsg, err := svc.Broadcast(ctx, inbox.BroadcastRequest{
		ID:    "bcast-all",
		Title: "Season Launch",
		Body:  "Enjoy 100 coins.",
		Attachment: &inbox.Attachment{
			Currencies: []economy.Amount{{ID: "coins", Amount: 100}},
		},
	})
	if err != nil {
		t.Fatalf("Broadcast(all): %v", err)
	}
	betaMsg, err := svc.Broadcast(ctx, inbox.BroadcastRequest{
		ID:      "bcast-beta",
		Segment: "beta",
		Title:   "Beta Gift",
		Body:    "Thank you for testing.",
		Attachment: &inbox.Attachment{
			Currencies: []economy.Amount{{ID: "gems", Amount: 50}},
		},
	})
	if err != nil {
		t.Fatalf("Broadcast(beta): %v", err)
	}

	// Listing inbox must materialize ZERO per-player rows!
	list1, err := svc.ListInbox(ctx, "p1")
	if err != nil || len(list1) != 2 {
		t.Fatalf("ListInbox(p1) = %d, %v; want 2", len(list1), err)
	}
	list2, err := svc.ListInbox(ctx, "p2")
	if err != nil || len(list2) != 1 || list2[0].ID != allMsg.ID {
		t.Fatalf("ListInbox(p2) = %+v, %v; want only %s", list2, err, allMsg.ID)
	}
	if recs, err := st.List(ctx, "p1", inbox.CollectionBroadcastReceipt); err != nil || len(recs) != 0 {
		t.Fatalf("p1 receipts before read/claim = %d, %v; want 0", len(recs), err)
	}
	if recs, err := st.List(ctx, "p2", inbox.CollectionBroadcastReceipt); err != nil || len(recs) != 0 {
		t.Fatalf("p2 receipts before read/claim = %d, %v; want 0", len(recs), err)
	}

	// p2 cannot read or claim beta-only broadcast.
	if _, err := svc.Claim(ctx, "p2", betaMsg.ID); !errors.Is(err, inbox.ErrMessageNotFound) {
		t.Fatalf("p2 claiming beta broadcast = %v, want ErrMessageNotFound", err)
	}

	// MarkRead lazily creates receipt for p1.
	readMsg, err := svc.MarkRead(ctx, "p1", allMsg.ID)
	if err != nil || !readMsg.Read || readMsg.Claimed {
		t.Fatalf("MarkRead = %+v, %v", readMsg, err)
	}
	if recs, err := st.List(ctx, "p1", inbox.CollectionBroadcastReceipt); err != nil || len(recs) != 1 {
		t.Fatalf("p1 receipts after MarkRead = %d, %v; want 1", len(recs), err)
	}

	// Concurrent claims of broadcast by p1 grant once; p2 claims independently.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := svc.Claim(ctx, "p1", allMsg.ID); err != nil {
				t.Errorf("p1 Claim(all): %v", err)
			}
		}()
	}
	wg.Wait()
	if _, err := svc.Claim(ctx, "p2", allMsg.ID); err != nil {
		t.Fatalf("p2 Claim(all): %v", err)
	}
	if bal, _ := econ.Balance(ctx, "p1", "coins"); bal != 100 {
		t.Fatalf("p1 coins = %d, want 100", bal)
	}
	if bal, _ := econ.Balance(ctx, "p2", "coins"); bal != 100 {
		t.Fatalf("p2 coins = %d, want 100", bal)
	}
}

func testMessageExpiryAndNoAttachment(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	now := epoch
	_, svc := newPair(t, st, inbox.CodesConfig{Version: inbox.CodesVersion}, nil, func() time.Time { return now })

	exp := epoch.Add(time.Hour)
	mWithAtt, err := svc.SendMessage(ctx, inbox.SendMessageRequest{
		ID:         "exp-msg",
		Account:    "p1",
		Title:      "Limited",
		Body:       "Claim soon.",
		Attachment: &inbox.Attachment{Currencies: []economy.Amount{{ID: "coins", Amount: 10}}},
		Expires:    &exp,
	})
	if err != nil {
		t.Fatal(err)
	}
	mPlain, err := svc.SendMessage(ctx, inbox.SendMessageRequest{
		ID:      "plain-msg",
		Account: "p1",
		Title:   "Hello",
		Body:    "No attachment.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Claim(ctx, "p1", mPlain.ID); !errors.Is(err, inbox.ErrNoAttachment) {
		t.Fatalf("Claim without attachment = %v, want ErrNoAttachment", err)
	}

	now = exp
	list, err := svc.ListInbox(ctx, "p1")
	if err != nil || len(list) != 1 || list[0].ID != mPlain.ID {
		t.Fatalf("ListInbox after expiry = %+v, %v; want only plain-msg", list, err)
	}
	if _, err := svc.Claim(ctx, "p1", mWithAtt.ID); !errors.Is(err, inbox.ErrMessageExpired) {
		t.Fatalf("Claim expired = %v, want ErrMessageExpired", err)
	}
	if _, err := svc.MarkRead(ctx, "p1", mWithAtt.ID); !errors.Is(err, inbox.ErrMessageExpired) {
		t.Fatalf("MarkRead expired = %v, want ErrMessageExpired", err)
	}
}

func testUniqueCodeRedeemsOnceAcrossTwoAccounts(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	codesCfg := inbox.CodesConfig{
		Version: inbox.CodesVersion,
		Campaigns: []inbox.CodeCampaign{
			{
				ID:              "press-2026",
				Kind:            inbox.CodeKindUnique,
				Currencies:      []economy.Amount{{ID: "gems", Amount: 150}},
				Start:           epoch.Add(-time.Hour),
				End:             epoch.Add(24 * time.Hour),
				PerAccountLimit: 1,
			},
		},
	}
	econ, svc := newPair(t, st, codesCfg, nil, nil)
	generated, err := svc.GenerateUniqueCodes(ctx, "press-2026", 1, inbox.DefaultCodeLength)
	if err != nil {
		t.Fatalf("GenerateUniqueCodes: %v", err)
	}
	code := generated[0]
	normCode := inbox.NormalizeCode(code)

	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		wins    []string
		usedErr int
	)
	for _, acct := range []string{"p1", "p2"} {
		wg.Add(1)
		go func(acct string) {
			defer wg.Done()
			res, err := svc.Redeem(ctx, acct, code, "203.0.113.10")
			mu.Lock()
			defer mu.Unlock()
			switch {
			case err == nil:
				if res.Entry.Key != normCode {
					t.Errorf("Entry.Key = %q, want %q", res.Entry.Key, normCode)
				}
				wins = append(wins, acct)
			case errors.Is(err, inbox.ErrCodeUsed):
				usedErr++
			default:
				t.Errorf("%s unexpected Redeem err: %v", acct, err)
			}
		}(acct)
	}
	wg.Wait()

	if len(wins) != 1 || usedErr != 1 {
		t.Fatalf("wins=%v usedErr=%d, want 1 win and 1 ErrCodeUsed", wins, usedErr)
	}
	b1, _ := econ.Balance(ctx, "p1", "gems")
	b2, _ := econ.Balance(ctx, "p2", "gems")
	if b1+b2 != 150 {
		t.Fatalf("p1=%d p2=%d, want total 150", b1, b2)
	}
	// Winner retrying also receives ErrCodeUsed.
	if _, err := svc.Redeem(ctx, wins[0], code, "203.0.113.11"); !errors.Is(err, inbox.ErrCodeUsed) {
		t.Fatalf("winner retry = %v, want ErrCodeUsed", err)
	}
}

func testSharedCodeLimitsExpiryAndDisable(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	now := epoch
	codesCfg := inbox.CodesConfig{
		Version: inbox.CodesVersion,
		RateLimit: &inbox.CodeRateLimit{
			PerAccount: 100,
			PerIP:      100,
			Window:     time.Minute,
		},
		Campaigns: []inbox.CodeCampaign{
			{
				ID:              "launch",
				Kind:            inbox.CodeKindShared,
				Code:            "WELCOME-2026",
				Currencies:      []economy.Amount{{ID: "coins", Amount: 50}},
				Start:           epoch,
				End:             epoch.Add(2 * time.Hour),
				TotalLimit:      3,
				PerAccountLimit: 2,
			},
			{
				ID:         "future",
				Kind:       inbox.CodeKindShared,
				Code:       "FUTURE2026",
				Currencies: []economy.Amount{{ID: "coins", Amount: 10}},
				Start:      epoch.Add(time.Hour),
				End:        epoch.Add(2 * time.Hour),
			},
		},
	}
	econ, svc := newPair(t, st, codesCfg, nil, func() time.Time { return now })

	// Before window -> ErrCodeExpired.
	if _, err := svc.Redeem(ctx, "p1", "FUTURE2026", ""); !errors.Is(err, inbox.ErrCodeExpired) {
		t.Fatalf("before start = %v, want ErrCodeExpired", err)
	}
	// Unknown code -> ErrCodeUnknown.
	if _, err := svc.Redeem(ctx, "p1", "NOPE-9999", ""); !errors.Is(err, inbox.ErrCodeUnknown) {
		t.Fatalf("unknown code = %v, want ErrCodeUnknown", err)
	}

	// p1 redeems WELCOME-2026 twice (PerAccountLimit = 2), 3rd hits ErrCodeLimit.
	if _, err := svc.Redeem(ctx, "p1", "welcome 2026", ""); err != nil {
		t.Fatalf("redeem 1: %v", err)
	}
	if _, err := svc.Redeem(ctx, "p1", "WELCOME2026", ""); err != nil {
		t.Fatalf("redeem 2: %v", err)
	}
	if _, err := svc.Redeem(ctx, "p1", "WELCOME-2026", ""); !errors.Is(err, inbox.ErrCodeLimit) {
		t.Fatalf("redeem 3 (per-account limit) = %v, want ErrCodeLimit", err)
	}
	if bal, _ := econ.Balance(ctx, "p1", "coins"); bal != 100 {
		t.Fatalf("p1 coins = %d, want 100", bal)
	}

	// p2 redeems once (hits TotalLimit = 3), p3 then hits ErrCodeLimit.
	if _, err := svc.Redeem(ctx, "p2", "WELCOME-2026", ""); err != nil {
		t.Fatalf("p2 redeem: %v", err)
	}
	if _, err := svc.Redeem(ctx, "p3", "WELCOME-2026", ""); !errors.Is(err, inbox.ErrCodeLimit) {
		t.Fatalf("p3 redeem (total limit) = %v, want ErrCodeLimit", err)
	}

	// Advance into future campaign window, then disable it via DisableCampaign.
	now = epoch.Add(90 * time.Minute)
	if err := svc.DisableCampaign(ctx, "future", "op:ada", "ended early"); err != nil {
		t.Fatalf("DisableCampaign: %v", err)
	}
	if _, err := svc.Redeem(ctx, "p1", "FUTURE2026", ""); !errors.Is(err, inbox.ErrCodeDisabled) {
		t.Fatalf("disabled campaign = %v, want ErrCodeDisabled", err)
	}

	// Advance past end window -> ErrCodeExpired.
	now = epoch.Add(3 * time.Hour)
	if _, err := svc.Redeem(ctx, "p4", "WELCOME-2026", ""); !errors.Is(err, inbox.ErrCodeExpired) {
		t.Fatalf("after end = %v, want ErrCodeExpired", err)
	}
}

func testRedeemRateLimitsPerAccountAndPerIP(t *testing.T, st economy.RecordStore) {
	ctx := context.Background()
	now := epoch
	codesCfg := inbox.CodesConfig{
		Version: inbox.CodesVersion,
		RateLimit: &inbox.CodeRateLimit{
			PerAccount: 2,
			PerIP:      3,
			Window:     time.Minute,
		},
		Campaigns: []inbox.CodeCampaign{
			{
				ID:         "promo",
				Kind:       inbox.CodeKindShared,
				Code:       "PROMO2026",
				Currencies: []economy.Amount{{ID: "coins", Amount: 10}},
				Start:      epoch.Add(-time.Hour),
				End:        epoch.Add(time.Hour),
			},
		},
	}
	_, svc := newPair(t, st, codesCfg, nil, func() time.Time { return now })

	// Per-account limit = 2 (across distinct IPs).
	for i := range 2 {
		_, err := svc.Redeem(ctx, "p1", "BAD-CODE", fmt.Sprintf("198.51.100.%d", i+1))
		if !errors.Is(err, inbox.ErrCodeUnknown) {
			t.Fatalf("attempt %d = %v, want ErrCodeUnknown", i+1, err)
		}
	}
	if _, err := svc.Redeem(ctx, "p1", "PROMO2026", "198.51.100.99"); !errors.Is(err, inbox.ErrCodeRateLimited) {
		t.Fatalf("3rd per-account attempt = %v, want ErrCodeRateLimited", err)
	}

	// Per-IP limit = 3 (across distinct accounts from same IP).
	for i := range 3 {
		_, err := svc.Redeem(ctx, fmt.Sprintf("acct-%d", i), "BAD-CODE", "203.0.113.5")
		if !errors.Is(err, inbox.ErrCodeUnknown) {
			t.Fatalf("ip attempt %d = %v, want ErrCodeUnknown", i+1, err)
		}
	}
	if _, err := svc.Redeem(ctx, "acct-fresh", "PROMO2026", "203.0.113.5"); !errors.Is(err, inbox.ErrCodeRateLimited) {
		t.Fatalf("4th per-IP attempt = %v, want ErrCodeRateLimited", err)
	}

	// After window passes, both account and IP recover.
	now = now.Add(time.Minute)
	if _, err := svc.Redeem(ctx, "p1", "PROMO2026", "203.0.113.5"); err != nil {
		t.Fatalf("Redeem after window refill = %v", err)
	}
}
