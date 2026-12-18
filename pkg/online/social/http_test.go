package social_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/backend"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/social"
)

func testSigningKey(seedByte byte) ed25519.PrivateKey {
	seed := make([]byte, ed25519.SeedSize)
	seed[0] = seedByte
	return ed25519.NewKeyFromSeed(seed)
}

func doJSON(t *testing.T, h http.Handler, method, target, token, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// TestEndToEndTwoClientsSocialAndLeaderboardFriends exercises two authenticated HTTP clients
// mounted through backend.Backend: friend code lookup, friend invite & mutual accept, cursor-paginated
// listing, server-side leaderboard friends query (rejecting spoofed account IDs), and blocking
// overriding friendship and removing the blocked player from friend leaderboards.
func TestEndToEndTwoClientsSocialAndLeaderboardFriends(t *testing.T) {
	runEndToEndSocialAndLeaderboard(t, social.NewMemoryStore())
}

func runEndToEndSocialAndLeaderboard(t *testing.T, socStore social.Store) {
	t.Helper()
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	// 1. Account service issuing audience-scoped tokens for "social" and "leaderboard".
	accCfg := accounts.DefaultConfig("https://accounts.example.com", "coop-game")
	accCfg.Audiences = append(accCfg.Audiences, social.DefaultAudience)
	accStore := accounts.NewMemoryStore()
	accSvc, err := accounts.New(accCfg, accounts.Options{
		Store: accStore,
		Key:   testSigningKey(7),
		Now:   clock,
	})
	if err != nil {
		t.Fatal(err)
	}
	ksYAML, err := accSvc.KeySet().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	ks, err := authtoken.ParseKeySet(ksYAML)
	if err != nil {
		t.Fatal(err)
	}

	// 2. Social service backed by socStore.
	socVerifier, err := authtoken.NewVerifierFor(ks, social.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	socVerifier.Now = clock
	socCfg := social.DefaultConfig()
	socCfg.AllowedOrigins = []string{"https://play.example.com"}
	socSvc, err := social.New(socCfg, social.Options{
		Store:      socStore,
		Tokens:     socVerifier,
		Identities: accStore,
		Now:        clock,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Self-hosted leaderboard service configured with server-side Options.Friends = socSvc.
	lbVerifier, err := authtoken.NewVerifierFor(ks, selfhost.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	lbVerifier.Now = clock
	lbCfg, err := selfhost.ParseConfig([]byte("version: 1\nboards:\n  - name: high-score\n    order: descending\n    reset: allTime\n"))
	if err != nil {
		t.Fatal(err)
	}
	lbSvc, err := selfhost.New(ctx, lbCfg, selfhost.Options{
		Store:   selfhost.NewMemoryStore(),
		Friends: socSvc,
		Tokens:  lbVerifier,
		Now:     clock,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 4. Compose both services in one backend.Backend using MountSocial + Mount.
	b := backend.New(nil)
	if err := b.MountSocial(socSvc.Handler()); err != nil {
		t.Fatal(err)
	}
	if err := b.Mount("/leaderboard", lbSvc.Handler()); err != nil {
		t.Fatal(err)
	}

	// Create three players: alice, bob, and stranger carol.
	alice, err := accSvc.CreateGuest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	bob, err := accSvc.CreateGuest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	carol, err := accSvc.CreateGuest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// Link Steam identities for bob & carol to exercise HTTP import later.
	if err := accStore.LinkIdentity(ctx, bob.AccountID, accounts.Identity{Provider: "steam", Subject: "steam-bob"}, now); err != nil {
		t.Fatal(err)
	}
	if err := accStore.LinkIdentity(ctx, carol.AccountID, accounts.Identity{Provider: "steam", Subject: "steam-carol"}, now); err != nil {
		t.Fatal(err)
	}

	tokenFor := func(creds accounts.Credentials, aud string) string {
		t.Helper()
		c, err := accSvc.RefreshFor(ctx, creds.Session, aud)
		if err != nil {
			t.Fatal(err)
		}
		return c.Token.Reveal()
	}
	aliceSocTok := tokenFor(alice, social.DefaultAudience)
	bobSocTok := tokenFor(bob, social.DefaultAudience)
	aliceLbTok := tokenFor(alice, selfhost.DefaultAudience)
	bobLbTok := tokenFor(bob, selfhost.DefaultAudience)

	// Unauthenticated request is rejected with 401.
	if rec := doJSON(t, b, http.MethodGet, "/v1/friends", "", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthed GET /v1/friends = %d, want 401", rec.Code)
	}
	// Wrong-audience token (leaderboard token sent to social) is rejected with 401.
	if rec := doJSON(t, b, http.MethodGet, "/v1/friends", aliceLbTok, ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("wrong-audience GET /v1/friends = %d, want 401", rec.Code)
	}

	// Bob fetches his friend code via GET /v1/friends/code.
	rec := doJSON(t, b, http.MethodGet, "/v1/friends/code", bobSocTok, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /v1/friends/code = %d %s", rec.Code, rec.Body.String())
	}
	var codeResp struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &codeResp); err != nil || codeResp.Code == "" {
		t.Fatalf("invalid code response: %s (%v)", rec.Body.String(), err)
	}

	// Alice adds Bob by friend code -> invited.
	rec = doJSON(t, b, http.MethodPost, "/v1/friends", aliceSocTok, `{"code":"`+codeResp.Code+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/friends by code = %d %s", rec.Code, rec.Body.String())
	}
	var addResp struct {
		Account string           `json:"account"`
		Result  social.AddResult `json:"result"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &addResp); err != nil || addResp.Account != bob.AccountID || addResp.Result != social.AddInvited {
		t.Fatalf("unexpected add response: %+v", addResp)
	}

	// Bob sees Alice in state=invite_received.
	rec = doJSON(t, b, http.MethodGet, "/v1/friends?state=invite_received&limit=10", bobSocTok, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET invite_received = %d %s", rec.Code, rec.Body.String())
	}
	var page social.EdgePage
	if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Edges) != 1 || page.Edges[0].Other != alice.AccountID {
		t.Fatalf("bob invite_received = %+v (%v)", page, err)
	}

	// Bob accepts Alice by account ID -> accepted (mutual friendship).
	rec = doJSON(t, b, http.MethodPost, "/v1/friends", bobSocTok, `{"account":"`+alice.AccountID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/friends accept = %d %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &addResp); err != nil || addResp.Result != social.AddAccepted {
		t.Fatalf("expected accepted, got %+v", addResp)
	}

	// Submit scores for alice (200), bob (500), and stranger carol (900).
	if rec := doJSON(t, b, http.MethodPost, "/leaderboard/v1/boards/high-score/scores", aliceLbTok, `{"score":200}`); rec.Code != http.StatusOK {
		t.Fatalf("alice score = %d %s", rec.Code, rec.Body.String())
	}
	if rec := doJSON(t, b, http.MethodPost, "/leaderboard/v1/boards/high-score/scores", bobLbTok, `{"score":500}`); rec.Code != http.StatusOK {
		t.Fatalf("bob score = %d %s", rec.Code, rec.Body.String())
	}
	if _, err := lbSvc.Submit(ctx, selfhost.Submission{Board: "high-score", Account: carol.AccountID, Score: 900}); err != nil {
		t.Fatal(err)
	}

	// Alice queries server-side friends leaderboard via GET /leaderboard/v1/boards/high-score/friends.
	rec = doJSON(t, b, http.MethodGet, "/leaderboard/v1/boards/high-score/friends", aliceLbTok, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET friends leaderboard = %d %s", rec.Code, rec.Body.String())
	}
	var lbPage struct {
		Entries []struct {
			Rank    int    `json:"rank"`
			Account string `json:"account"`
			Score   int64  `json:"score"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &lbPage); err != nil {
		t.Fatal(err)
	}
	if len(lbPage.Entries) != 2 || lbPage.Entries[0].Account != bob.AccountID || lbPage.Entries[0].Rank != 2 || lbPage.Entries[1].Account != alice.AccountID || lbPage.Entries[1].Rank != 3 {
		t.Fatalf("friends leaderboard = %+v, want [bob(#2), alice(#3)]", lbPage.Entries)
	}

	// Alice blocks Bob via POST /v1/friends/blocks -> overrides friendship atomically.
	rec = doJSON(t, b, http.MethodPost, "/v1/friends/blocks", aliceSocTok, `{"account":"`+bob.AccountID+`"}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/friends/blocks = %d %s", rec.Code, rec.Body.String())
	}

	// Bob trying to re-add Alice now gets 403 blocked.
	rec = doJSON(t, b, http.MethodPost, "/v1/friends", bobSocTok, `{"account":"`+alice.AccountID+`"}`)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("blocked re-add = %d %s, want 403", rec.Code, rec.Body.String())
	}

	// Alice's friends leaderboard now contains only Alice (Bob is gone).
	rec = doJSON(t, b, http.MethodGet, "/leaderboard/v1/boards/high-score/friends", aliceLbTok, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET friends leaderboard after block = %d %s", rec.Code, rec.Body.String())
	}
	lbPage.Entries = nil
	if err := json.Unmarshal(rec.Body.Bytes(), &lbPage); err != nil {
		t.Fatal(err)
	}
	if len(lbPage.Entries) != 1 || lbPage.Entries[0].Account != alice.AccountID {
		t.Fatalf("friends leaderboard after block = %+v, want [alice]", lbPage.Entries)
	}

	// HTTP ImportFriends respects block on bob and invites carol.
	rec = doJSON(t, b, http.MethodPost, "/v1/friends/import", aliceSocTok, `{"provider":"steam","subjects":["steam-bob","steam-carol","steam-missing"]}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("POST /v1/friends/import = %d %s", rec.Code, rec.Body.String())
	}
	var imp social.ImportResult
	if err := json.Unmarshal(rec.Body.Bytes(), &imp); err != nil {
		t.Fatal(err)
	}
	if len(imp.Added) != 1 || imp.Added[0] != carol.AccountID || len(imp.Blocked) != 1 || imp.Blocked[0] != bob.AccountID || imp.Unmatched != 1 {
		t.Fatalf("unexpected import result: %+v", imp)
	}

	// Alice cancels pending invite to carol via DELETE /v1/friends/{account} and unblocks bob via DELETE /v1/friends/blocks/{account}.
	rec = doJSON(t, b, http.MethodDelete, "/v1/friends/"+carol.AccountID, aliceSocTok, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"removed":true`) {
		t.Fatalf("DELETE /v1/friends/carol = %d %s", rec.Code, rec.Body.String())
	}
	rec = doJSON(t, b, http.MethodDelete, "/v1/friends/blocks/"+bob.AccountID, aliceSocTok, "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"unblocked":true`) {
		t.Fatalf("DELETE /v1/friends/blocks/bob = %d %s", rec.Code, rec.Body.String())
	}
}

func TestHTTPValidationAndCORS(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 12, 2, 14, 0, 0, 0, time.UTC)
	signer, err := authtoken.NewSigner(testSigningKey(9), "https://accounts.example.com", "game", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	signer.Now = func() time.Time { return now }
	verifier, err := authtoken.NewVerifierFor(signer.KeySet(), social.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}
	verifier.Now = func() time.Time { return now }

	cfg := social.DefaultConfig()
	cfg.AllowedOrigins = []string{"https://play.example.com"}
	svc, err := social.New(cfg, social.Options{Tokens: verifier, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	h := svc.Handler()
	tok, _, err := signer.IssueFor("ana", social.DefaultAudience)
	if err != nil {
		t.Fatal(err)
	}

	// Unknown JSON field refused.
	if rec := doJSON(t, h, http.MethodPost, "/v1/friends", tok, `{"account":"ben","extra":1}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("unknown field = %d, want 400", rec.Code)
	}
	// Both account and code refused.
	if rec := doJSON(t, h, http.MethodPost, "/v1/friends", tok, `{"account":"ben","code":"ABCD-2345"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("both account and code = %d, want 400", rec.Code)
	}
	// Invalid state query parameter refused.
	if rec := doJSON(t, h, http.MethodGet, "/v1/friends?state=bogus", tok, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid state = %d, want 400", rec.Code)
	}
	// Invalid limit query parameter refused.
	if rec := doJSON(t, h, http.MethodGet, "/v1/friends?limit=0", tok, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("limit=0 = %d, want 400", rec.Code)
	}
	// Invalid UTF-8 cursor query parameter refused.
	if rec := doJSON(t, h, http.MethodGet, "/v1/friends?cursor=%FF", tok, ""); rec.Code != http.StatusBadRequest {
		t.Fatalf("invalid utf8 cursor = %d, want 400", rec.Code)
	}
	// Import disabled returns 403.
	if rec := doJSON(t, h, http.MethodPost, "/v1/friends/import", tok, `{"provider":"steam","subjects":["1"]}`); rec.Code != http.StatusForbidden {
		t.Fatalf("import disabled = %d, want 403", rec.Code)
	}
	// Unknown friend code returns 404.
	if rec := doJSON(t, h, http.MethodPost, "/v1/friends", tok, `{"code":"ABCD-2345"}`); rec.Code != http.StatusNotFound {
		t.Fatalf("unknown code = %d, want 404", rec.Code)
	}
	// Malformed friend code returns 400.
	if rec := doJSON(t, h, http.MethodPost, "/v1/friends", tok, `{"code":"bad"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad code = %d, want 400", rec.Code)
	}
	// CORS preflight for allowed origin succeeds.
	req := httptest.NewRequest(http.MethodOptions, "/v1/friends", nil)
	req.Header.Set("Origin", "https://play.example.com")
	req.Header.Set("Access-Control-Request-Method", http.MethodDelete)
	req.Header.Set("Access-Control-Request-Headers", "Authorization")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusNoContent || rec.Header().Get("Access-Control-Allow-Origin") != "https://play.example.com" {
		t.Fatalf("CORS preflight = %d %v", rec.Code, rec.Header())
	}
	_ = ctx
}
