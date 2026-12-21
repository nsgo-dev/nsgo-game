//go:build !js || !wasm

package client_test

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
)

type testClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *testClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *testClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func seedEd25519(b byte) ed25519.PrivateKey {
	var seed [ed25519.SeedSize]byte
	seed[0] = b
	return ed25519.NewKeyFromSeed(seed[:])
}

type handlerRoundTripper struct {
	h http.Handler
}

func (rt handlerRoundTripper) RoundTrip(req *http.Request) (*http.Response, error) {
	if err := req.Context().Err(); err != nil {
		return nil, err
	}
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, req)
	return rec.Result(), nil
}

type testFixture struct {
	clock    *testClock
	accounts *accounts.Service
	service  *selfhost.Service
	signer   *selfhost.ProofSigner
	handler  http.Handler
}

func newTestFixture(t *testing.T) *testFixture {
	t.Helper()
	clk := &testClock{t: time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)}
	acc, err := accounts.New(accounts.DefaultConfig("https://accounts.example.com", "my-game"), accounts.Options{
		Store: accounts.NewMemoryStore(),
		Key:   seedEd25519(1),
		Now:   clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	ksYAML, err := acc.KeySet().Marshal()
	if err != nil {
		t.Fatal(err)
	}
	ks, err := authtoken.ParseKeySet(ksYAML)
	if err != nil {
		t.Fatal(err)
	}

	proofKey := seedEd25519(2)
	signer, err := selfhost.NewProofSigner(proofKey)
	if err != nil {
		t.Fatal(err)
	}
	signer.Now = clk.Now
	pub := signer.PublicKey()

	minScore := int64(0)
	maxScore := int64(100000)
	cfg := selfhost.Config{
		Version:  selfhost.ConfigVersion,
		Audience: selfhost.DefaultAudience,
		Boards: []selfhost.Board{
			{
				Name:             "high-score",
				Order:            selfhost.Descending,
				Reset:            selfhost.AllTime,
				MetadataMaxBytes: 256,
				Min:              &minScore,
				Max:              &maxScore,
			},
			{
				Name:       "daily-sprint",
				Order:      selfhost.Ascending,
				Reset:      selfhost.Daily,
				Keep:       2,
				Validation: selfhost.SignedByServer,
			},
		},
		ServerKeys: []authtoken.PublicKey{
			{ID: pub.ID, Key: pub.Key},
		},
	}
	// Sanity-check key encoding round-trip.
	if _, err := base64.StdEncoding.DecodeString(pub.Key); err != nil {
		t.Fatal(err)
	}

	v, err := authtoken.NewVerifierFor(ks, cfg.TokenAudience())
	if err != nil {
		t.Fatal(err)
	}
	v.Now = clk.Now

	svc, err := selfhost.New(context.Background(), cfg, selfhost.Options{
		Store:  selfhost.NewMemoryStore(),
		Tokens: v,
		Now:    clk.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return &testFixture{
		clock:    clk,
		accounts: acc,
		service:  svc,
		signer:   signer,
		handler:  svc.Handler(),
	}
}

func (f *testFixture) newPlayer(t *testing.T) (accountID string, tokenFunc func(context.Context) (string, error), gameServerToken string) {
	t.Helper()
	creds, err := f.accounts.CreateGuest(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	aud := f.service.Config().TokenAudience()
	tokFn := func(ctx context.Context) (string, error) {
		lb, err := f.accounts.RefreshFor(ctx, creds.Session, aud)
		if err != nil {
			return "", err
		}
		return lb.Token.Reveal(), nil
	}
	return creds.AccountID, tokFn, creds.Token.Reveal()
}

func (f *testFixture) inProcessClient(t *testing.T, tokenFunc func(context.Context) (string, error)) *client.Client {
	t.Helper()
	c, err := client.New(client.Options{
		URL:       "https://scores.example.com",
		Token:     tokenFunc,
		Transport: client.HTTPTransport(&http.Client{Transport: handlerRoundTripper{h: f.handler}}),
		Now:       f.clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestNewValidation(t *testing.T) {
	tok := client.StaticToken("tok")
	cases := []struct {
		name    string
		opts    client.Options
		wantErr bool
	}{
		{name: "missing token", opts: client.Options{URL: "https://scores.example.com"}, wantErr: true},
		{name: "empty URL", opts: client.Options{Token: tok}, wantErr: true},
		{name: "plain http non-loopback", opts: client.Options{URL: "http://scores.example.com", Token: tok}, wantErr: true},
		{name: "URL with query", opts: client.Options{URL: "https://scores.example.com?a=1", Token: tok}, wantErr: true},
		{name: "URL with bare query marker", opts: client.Options{URL: "https://scores.example.com?", Token: tok}, wantErr: true},
		{name: "URL with fragment", opts: client.Options{URL: "https://scores.example.com#x", Token: tok}, wantErr: true},
		{name: "URL with bare fragment marker", opts: client.Options{URL: "https://scores.example.com#", Token: tok}, wantErr: true},
		{name: "URL with userinfo", opts: client.Options{URL: "https://user:pass@scores.example.com", Token: tok}, wantErr: true},
		{name: "URL with empty hostname", opts: client.Options{URL: "https://:8082", Token: tok}, wantErr: true},
		{name: "URL with control char", opts: client.Options{URL: "https://scores.example.com/\u0085", Token: tok}, wantErr: true},
		{name: "URL with trailing space", opts: client.Options{URL: "https://scores.example.com ", Token: tok}, wantErr: true},
		{name: "http ipv4-mapped ipv6 loopback rejected", opts: client.Options{URL: "http://[::ffff:127.0.0.1]:8082", Token: tok}, wantErr: true},
		{name: "http ipv6 loopback with zone rejected", opts: client.Options{URL: "http://[::1%25lo0]:8082", Token: tok}, wantErr: true},
		{name: "negative max response", opts: client.Options{URL: "https://scores.example.com", Token: tok, MaxResponseBytes: -1}, wantErr: true},
		{name: "https base", opts: client.Options{URL: "https://scores.example.com/", Token: tok}},
		{name: "https multiple trailing slashes", opts: client.Options{URL: "https://scores.example.com///", Token: tok}},
		{name: "http localhost", opts: client.Options{URL: "http://localhost:8082", Token: tok}},
		{name: "http ipv4 loopback", opts: client.Options{URL: "http://127.0.0.1:8082", Token: tok}},
		{name: "http ipv6 loopback", opts: client.Options{URL: "http://[::1]:8082", Token: tok}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := client.New(tc.opts)
			if tc.wantErr && err == nil {
				t.Fatalf("New(%+v) = %v, want error", tc.opts, c)
			}
			if !tc.wantErr && err != nil {
				t.Fatalf("New(%+v) unexpected error: %v", tc.opts, err)
			}
		})
	}
}

func TestEndToEndInProcessAndHTTPServer(t *testing.T) {
	f := newTestFixture(t)
	srv := httptest.NewServer(f.handler)
	t.Cleanup(srv.Close)

	adaID, adaTok, adaGameTok := f.newPlayer(t)
	bobID, bobTok, _ := f.newPlayer(t)
	carolID, carolTok, _ := f.newPlayer(t)

	// Ada uses real HTTP against httptest.Server (loopback http allowed); Bob and Carol use direct in-process RoundTripper.
	ada, err := client.New(client.Options{
		URL:   srv.URL + "/", // trailing slash must be normalized
		Token: adaTok,
		Now:   f.clock.Now,
	})
	if err != nil {
		t.Fatal(err)
	}
	bob := f.inProcessClient(t, bobTok)
	carol := f.inProcessClient(t, carolTok)
	ctx := context.Background()

	// 1. Boards list.
	boards, err := ada.Boards(ctx)
	if err != nil {
		t.Fatalf("Boards: %v", err)
	}
	if len(boards) != 2 {
		t.Fatalf("len(boards) = %d, want 2", len(boards))
	}
	if boards[0].Name != "high-score" || boards[0].Order != "descending" || boards[0].Reset != "allTime" || boards[0].MetadataMaxBytes != 256 || boards[0].Current.ID != client.AllTimePeriod {
		t.Fatalf("boards[0] = %+v", boards[0])
	}
	if !boards[0].Current.Start.IsZero() || !boards[0].Current.End.IsZero() {
		t.Fatalf("all-time board should have zero start/end: %+v", boards[0].Current)
	}
	if boards[1].Name != "daily-sprint" || boards[1].Validation != "signed" || boards[1].Current.ID != "2026-11-24" || len(boards[1].Previous) != 2 {
		t.Fatalf("boards[1] = %+v", boards[1])
	}

	// 2. Submit scores (including 0 score, subscore tie-breaking, and JSON metadata).
	res0, err := carol.Submit(ctx, "high-score", client.Submission{
		Score:    0,
		Metadata: json.RawMessage(`{"character":"mage"}`),
	})
	if err != nil {
		t.Fatalf("carol submit 0: %v", err)
	}
	if res0.Entry.Score != 0 || !res0.Improved || res0.Entry.Rank != 1 || string(res0.Entry.Metadata) != `{"character":"mage"}` {
		t.Fatalf("carol submit 0 = %+v", res0)
	}

	f.clock.Advance(time.Second)
	resAda, err := ada.Submit(ctx, "high-score", client.Submission{
		Score:    500,
		Subscore: 20,
		Metadata: json.RawMessage(`{"character":"knight"}`),
	})
	if err != nil {
		t.Fatalf("ada submit: %v", err)
	}
	if resAda.Entry.Rank != 1 || resAda.Total != 2 || !resAda.Improved || resAda.Entry.Subscore != 20 || string(resAda.Entry.Metadata) != `{"character":"knight"}` {
		t.Fatalf("ada submit = %+v", resAda)
	}

	// Worse score does not improve.
	f.clock.Advance(time.Second)
	resAdaWorse, err := ada.Submit(ctx, "high-score", client.Submission{Score: 100})
	if err != nil {
		t.Fatalf("ada worse submit: %v", err)
	}
	if resAdaWorse.Improved || resAdaWorse.Entry.Score != 500 {
		t.Fatalf("ada worse submit = %+v", resAdaWorse)
	}

	// Bob ties score 500 with higher subscore -> ranks #1.
	f.clock.Advance(time.Second)
	resBob, err := bob.Submit(ctx, "high-score", client.Submission{
		Score:    500,
		Subscore: 30,
	})
	if err != nil {
		t.Fatalf("bob submit: %v", err)
	}
	if resBob.Entry.Rank != 1 || resBob.Total != 3 || !resBob.Improved {
		t.Fatalf("bob submit = %+v", resBob)
	}

	// 3. Top with offset and limit.
	top, err := ada.Top(ctx, "high-score", client.TopOptions{Offset: 0, Limit: 2})
	if err != nil {
		t.Fatalf("Top: %v", err)
	}
	if top.Board != "high-score" || top.Total != 3 || len(top.Entries) != 2 {
		t.Fatalf("top = %+v", top)
	}
	if top.Entries[0].Account != bobID || top.Entries[0].Rank != 1 || top.Entries[1].Account != adaID || top.Entries[1].Rank != 2 {
		t.Fatalf("top entries = %+v", top.Entries)
	}

	topPage2, err := ada.Top(ctx, "high-score", client.TopOptions{Offset: 2, Limit: 2})
	if err != nil {
		t.Fatalf("Top page 2: %v", err)
	}
	if len(topPage2.Entries) != 1 || topPage2.Entries[0].Account != carolID || topPage2.Entries[0].Rank != 3 {
		t.Fatalf("top page 2 = %+v", topPage2)
	}

	// 4. Around and Rank.
	around, err := ada.Around(ctx, "high-score", client.AroundOptions{Radius: 1})
	if err != nil {
		t.Fatalf("Around: %v", err)
	}
	if len(around.Entries) != 3 || around.Entries[1].Account != adaID {
		t.Fatalf("around = %+v", around)
	}

	rankEntry, err := ada.Rank(ctx, "high-score", "")
	if err != nil {
		t.Fatalf("Rank: %v", err)
	}
	if rankEntry.Account != adaID || rankEntry.Rank != 2 || rankEntry.Score != 500 {
		t.Fatalf("rankEntry = %+v", rankEntry)
	}

	// 5. Friends (duplicates ignored, unranked omitted, nil slice handled cleanly).
	friends, err := ada.Friends(ctx, "high-score", []string{carolID, bobID, carolID, "unranked-friend"}, client.FriendsOptions{})
	if err != nil {
		t.Fatalf("Friends: %v", err)
	}
	if len(friends.Entries) != 2 || friends.Entries[0].Account != bobID || friends.Entries[0].Rank != 1 || friends.Entries[1].Account != carolID || friends.Entries[1].Rank != 3 {
		t.Fatalf("friends = %+v", friends)
	}
	emptyFriends, err := ada.Friends(ctx, "high-score", nil, client.FriendsOptions{})
	if err != nil {
		t.Fatalf("Friends(nil): %v", err)
	}
	if len(emptyFriends.Entries) != 0 {
		t.Fatalf("Friends(nil) entries = %+v, want empty", emptyFriends.Entries)
	}

	// 6. Signed board: missing proof -> ErrProofRequired, bad proof -> ErrInvalidProof, valid proof -> OK, expired proof -> ErrProofExpired.
	_, err = ada.Submit(ctx, "daily-sprint", client.Submission{Score: 1234})
	if !errors.Is(err, client.ErrProofRequired) {
		t.Fatalf("signed submit without proof = %v, want ErrProofRequired", err)
	}
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusForbidden || apiErr.Code != "proof_required" {
		t.Fatalf("APIError = %+v", apiErr)
	}

	_, err = ada.Submit(ctx, "daily-sprint", client.Submission{Score: 1234, Proof: "v1.bogus.1.sig"})
	if !errors.Is(err, client.ErrInvalidProof) {
		t.Fatalf("signed submit invalid proof = %v, want ErrInvalidProof", err)
	}

	proof, err := f.signer.Sign("daily-sprint", adaID, 1234)
	if err != nil {
		t.Fatal(err)
	}
	resSigned, err := ada.Submit(ctx, "daily-sprint", client.Submission{Score: 1234, Proof: proof})
	if err != nil {
		t.Fatalf("signed submit valid proof: %v", err)
	}
	if resSigned.Period.ID != "2026-11-24" || resSigned.Entry.Score != 1234 || resSigned.Entry.Rank != 1 {
		t.Fatalf("resSigned = %+v", resSigned)
	}

	// Advance past daily reset and query "previous" period + verify expired proof rejection.
	f.clock.Advance(25 * time.Hour)
	_, err = ada.Submit(ctx, "daily-sprint", client.Submission{Score: 1234, Proof: proof})
	if !errors.Is(err, client.ErrProofExpired) {
		t.Fatalf("signed submit expired proof = %v, want ErrProofExpired", err)
	}

	prevPage, err := ada.Top(ctx, "daily-sprint", client.TopOptions{Period: "previous"})
	if err != nil {
		t.Fatalf("Top previous: %v", err)
	}
	if prevPage.Period.ID != "2026-11-24" || len(prevPage.Entries) != 1 || prevPage.Entries[0].Account != adaID {
		t.Fatalf("prevPage = %+v", prevPage)
	}

	// Unranked on new current daily period -> ErrNotRanked.
	if _, err := ada.Around(ctx, "daily-sprint", client.AroundOptions{}); !errors.Is(err, client.ErrNotRanked) {
		t.Fatalf("Around unranked = %v, want ErrNotRanked", err)
	}
	if _, err := ada.Rank(ctx, "daily-sprint", "current"); !errors.Is(err, client.ErrNotRanked) {
		t.Fatalf("Rank unranked = %v, want ErrNotRanked", err)
	}

	// 7. Auth rejection: game server audience token rejected with 401 invalid_token.
	wrongAud := f.inProcessClient(t, client.StaticToken(adaGameTok))
	_, err = wrongAud.Boards(ctx)
	if !errors.Is(err, client.ErrInvalidToken) {
		t.Fatalf("Boards with wrong audience = %v, want ErrInvalidToken", err)
	}
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusUnauthorized || apiErr.Code != "invalid_token" {
		t.Fatalf("wrong audience APIError = %+v", apiErr)
	}
}

func TestErrorDecodingAndEdgeCases(t *testing.T) {
	f := newTestFixture(t)
	_, adaTok, _ := f.newPlayer(t)
	ada := f.inProcessClient(t, adaTok)
	ctx := context.Background()

	// Unknown board.
	if _, err := ada.Top(ctx, "no-such-board", client.TopOptions{}); !errors.Is(err, client.ErrUnknownBoard) {
		t.Fatalf("unknown board = %v, want ErrUnknownBoard", err)
	}
	// Unknown period.
	if _, err := ada.Top(ctx, "high-score", client.TopOptions{Period: "previous"}); !errors.Is(err, client.ErrUnknownPeriod) {
		t.Fatalf("unknown period = %v, want ErrUnknownPeriod", err)
	}
	// Score out of range.
	if _, err := ada.Submit(ctx, "high-score", client.Submission{Score: -1}); !errors.Is(err, client.ErrScoreOutOfRange) {
		t.Fatalf("score out of range = %v, want ErrScoreOutOfRange", err)
	}
	// Metadata exceeding board MetadataMaxBytes (256).
	bigMeta := json.RawMessage(`{"pad":"` + strings.Repeat("a", 300) + `"}`)
	if _, err := ada.Submit(ctx, "high-score", client.Submission{Score: 10, Metadata: bigMeta}); !errors.Is(err, client.ErrInvalidMetadata) {
		t.Fatalf("oversized metadata = %v, want ErrInvalidMetadata", err)
	}
	// Bad query (limit > 100).
	if _, err := ada.Top(ctx, "high-score", client.TopOptions{Limit: 101}); !errors.Is(err, client.ErrBadRequest) {
		t.Fatalf("limit 101 = %v, want ErrBadRequest", err)
	}

	// Board name validation and strict path escaping.
	for _, bad := range []string{"", ".", ".."} {
		if _, err := ada.Top(ctx, bad, client.TopOptions{}); err == nil {
			t.Fatalf("Top(%q) succeeded, want validation error", bad)
		}
	}
	// Board names containing '/', '?', '#' must be percent-escaped and never traverse routes.
	var capturedURL string
	escapeClient, err := client.New(client.Options{
		URL:   "https://scores.example.com",
		Token: adaTok,
		Transport: client.TransportFunc(func(ctx context.Context, req client.Request, maxBytes int64) (client.Response, error) {
			capturedURL = req.URL
			return client.HTTPTransport(&http.Client{Transport: handlerRoundTripper{h: f.handler}}).Do(ctx, req, maxBytes)
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := escapeClient.Top(ctx, "foo/bar?x=1#frag", client.TopOptions{}); !errors.Is(err, client.ErrUnknownBoard) {
		t.Fatalf("escaped board Top = %v, want ErrUnknownBoard", err)
	}
	if want := "https://scores.example.com/v1/boards/foo%2Fbar%3Fx=1%23frag/top"; capturedURL != want {
		t.Fatalf("capturedURL = %q, want %q", capturedURL, want)
	}

	// Empty, whitespace, control-char, or non-ASCII bearer tokens rejected locally before hitting transport.
	for _, badTok := range []string{"", "   ", "abc\r\nX-Evil: 1", "abc\r\n", "abc\n", " abc", "abc ", "abc def", "abc\tdef", "abc\x00def", "abc\x7fdef", "tok\u00e9"} {
		c, err := client.New(client.Options{
			URL:   "https://scores.example.com",
			Token: client.StaticToken(badTok),
			Transport: client.TransportFunc(func(context.Context, client.Request, int64) (client.Response, error) {
				t.Fatalf("transport called for bad token %q", badTok)
				return client.Response{}, nil
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Boards(ctx); !errors.Is(err, client.ErrInvalidToken) {
			t.Fatalf("Boards(badTok=%q) = %v, want ErrInvalidToken", badTok, err)
		}
	}

	// Multiple trailing slashes on base URL must normalize cleanly to a single path separator.
	var multiSlashURL string
	slashClient, err := client.New(client.Options{
		URL:   "https://scores.example.com/sub///",
		Token: client.StaticToken("tok"),
		Transport: client.TransportFunc(func(_ context.Context, req client.Request, _ int64) (client.Response, error) {
			multiSlashURL = req.URL
			return client.Response{StatusCode: http.StatusOK, Body: []byte(`{"boards":[]}`)}, nil
		}),
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := slashClient.Boards(ctx); err != nil {
		t.Fatalf("slashClient.Boards: %v", err)
	}
	if want := "https://scores.example.com/sub/v1/boards"; multiSlashURL != want {
		t.Fatalf("multiSlashURL = %q, want %q", multiSlashURL, want)
	}
}

func TestRateLimitRetryAfterAndProxyErrors(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)

	t.Run("429 delta seconds", func(t *testing.T) {
		c, err := client.New(client.Options{
			URL:   "https://scores.example.com",
			Token: client.StaticToken("tok"),
			Now:   func() time.Time { return now },
			Transport: client.TransportFunc(func(context.Context, client.Request, int64) (client.Response, error) {
				return client.Response{
					StatusCode: 429,
					RetryAfter: "45",
					Body:       []byte(`{"error":"rate_limited","message":"slow down"}`),
				}, nil
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Boards(context.Background())
		if !errors.Is(err, client.ErrRateLimited) {
			t.Fatalf("err = %v, want ErrRateLimited", err)
		}
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("err is not *APIError: %v", err)
		}
		if apiErr.StatusCode != 429 || apiErr.Code != "rate_limited" || apiErr.Message != "slow down" || apiErr.RetryAfter != 45*time.Second || apiErr.RawRetryAfter != "45" {
			t.Fatalf("apiErr = %+v", apiErr)
		}
	})

	t.Run("429 HTTP-date", func(t *testing.T) {
		target := now.Add(90 * time.Second).Format(time.RFC1123)
		c, err := client.New(client.Options{
			URL:   "https://scores.example.com",
			Token: client.StaticToken("tok"),
			Now:   func() time.Time { return now },
			Transport: client.TransportFunc(func(context.Context, client.Request, int64) (client.Response, error) {
				return client.Response{
					StatusCode: 429,
					RetryAfter: target,
					Body:       []byte(`too many requests`),
				}, nil
			}),
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Boards(context.Background())
		if !errors.Is(err, client.ErrRateLimited) {
			t.Fatalf("err = %v, want ErrRateLimited", err)
		}
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) || apiErr.RetryAfter != 90*time.Second {
			t.Fatalf("apiErr = %+v, want RetryAfter=90s", apiErr)
		}
	})

	t.Run("repeated Retry-After uses the first value", func(t *testing.T) {
		c, err := client.New(client.Options{
			URL:   "https://scores.example.com",
			Token: client.StaticToken("tok"),
			Now:   func() time.Time { return now },
			Transport: client.HTTPTransport(&http.Client{Transport: handlerRoundTripper{h: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header()["Retry-After"] = []string{"30", "60"}
				w.WriteHeader(http.StatusTooManyRequests)
			})}}),
		})
		if err != nil {
			t.Fatal(err)
		}
		_, err = c.Boards(context.Background())
		var apiErr *client.APIError
		if !errors.As(err, &apiErr) {
			t.Fatalf("err = %v, want *APIError", err)
		}
		if apiErr.RawRetryAfter != "30" || apiErr.RetryAfter != 30*time.Second {
			t.Fatalf("RawRetryAfter = %q, RetryAfter = %v, want the first header, 30s", apiErr.RawRetryAfter, apiErr.RetryAfter)
		}
	})

	t.Run("Retry-After edge cases", func(t *testing.T) {
		const maxSecs = int64(^uint64(0)>>1) / int64(time.Second)
		maxDur := time.Duration(maxSecs) * time.Second
		jst := time.FixedZone("JST", 9*3600)
		cases := []struct {
			name string
			raw  string
			want time.Duration
		}{
			{name: "negative seconds", raw: "-10", want: 0},
			{name: "zero seconds", raw: "0", want: 0},
			{name: "int64 overflow seconds", raw: "9223372036854775807", want: maxDur},
			{name: "huge overflow seconds", raw: "99999999999999999999999999", want: maxDur},
			{name: "GMT IMF-fixdate", raw: now.Add(30 * time.Second).Format("Mon, 02 Jan 2006 15:04:05 GMT"), want: 30 * time.Second},
			{name: "HTTP-date in the past", raw: now.Add(-30 * time.Second).Format("Mon, 02 Jan 2006 15:04:05 GMT"), want: 0},
			{name: "numeric non-UTC offset", raw: now.Add(2 * time.Minute).In(jst).Format(time.RFC1123Z), want: 2 * time.Minute},
			{name: "ambiguous named non-UTC zone ignored", raw: "Tue, 24 Nov 2026 12:01:30 PST", want: 0},
			{name: "RFC850 GMT", raw: now.Add(40 * time.Second).Format("Monday, 02-Jan-06 15:04:05 GMT"), want: 40 * time.Second},
			{name: "ANSIC UTC", raw: now.Add(50 * time.Second).Format(time.ANSIC), want: 50 * time.Second},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				c, err := client.New(client.Options{
					URL:   "https://scores.example.com",
					Token: client.StaticToken("tok"),
					Now:   func() time.Time { return now },
					Transport: client.TransportFunc(func(context.Context, client.Request, int64) (client.Response, error) {
						return client.Response{StatusCode: 429, RetryAfter: tc.raw}, nil
					}),
				})
				if err != nil {
					t.Fatal(err)
				}
				_, err = c.Boards(context.Background())
				var apiErr *client.APIError
				if !errors.As(err, &apiErr) {
					t.Fatalf("err = %v, want *APIError", err)
				}
				if apiErr.RetryAfter != tc.want {
					t.Fatalf("RetryAfter(%q) = %v, want %v", tc.raw, apiErr.RetryAfter, tc.want)
				}
			})
		}
	})

	t.Run("503 unavailable and 500 internal", func(t *testing.T) {
		for _, tc := range []struct {
			status int
			body   string
			want   error
		}{
			{503, `{"error":"unavailable"}`, client.ErrUnavailable},
			{500, `{"error":"internal"}`, client.ErrInternal},
			{413, `{"error":"request_too_large"}`, client.ErrRequestTooLarge},
		} {
			c, err := client.New(client.Options{
				URL:   "https://scores.example.com",
				Token: client.StaticToken("tok"),
				Transport: client.TransportFunc(func(context.Context, client.Request, int64) (client.Response, error) {
					return client.Response{StatusCode: tc.status, Body: []byte(tc.body)}, nil
				}),
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := c.Boards(context.Background()); !errors.Is(err, tc.want) {
				t.Fatalf("status %d: err = %v, want %v", tc.status, err, tc.want)
			}
		}
	})
}

func TestOversizedResponseAndNoRedirect(t *testing.T) {
	// Chunked oversized body (no Content-Length) must be rejected with ErrResponseTooLarge.
	bigSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/redirect/v1/boards" {
			http.Redirect(w, r, "https://attacker.example.com/steal", http.StatusFound)
			return
		}
		flusher, _ := w.(http.Flusher)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		chunk := bytes.Repeat([]byte("a"), 512)
		for range 10 {
			_, _ = w.Write(chunk)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	t.Cleanup(bigSrv.Close)

	c, err := client.New(client.Options{
		URL:              bigSrv.URL,
		Token:            client.StaticToken("secret-token"),
		MaxResponseBytes: 1024,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Boards(context.Background()); !errors.Is(err, client.ErrResponseTooLarge) {
		t.Fatalf("oversized response = %v, want ErrResponseTooLarge", err)
	}

	// Redirect must NOT be followed; returns 302 APIError instead of leaking token.
	redirClient, err := client.New(client.Options{
		URL:   bigSrv.URL + "/redirect",
		Token: client.StaticToken("secret-token"),
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = redirClient.Boards(context.Background())
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.StatusCode != http.StatusFound {
		t.Fatalf("redirect err = %v, want HTTP 302 APIError", err)
	}
}

func TestContextCancellation(t *testing.T) {
	started := make(chan struct{})
	slowSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
	}))
	t.Cleanup(slowSrv.Close)

	c, err := client.New(client.Options{
		URL:   slowSrv.URL,
		Token: client.StaticToken("tok"),
	})
	if err != nil {
		t.Fatal(err)
	}

	// Pre-canceled context returns immediately.
	canceled, cancelNow := context.WithCancel(context.Background())
	cancelNow()
	if _, err := c.Boards(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("pre-canceled Boards = %v, want context.Canceled", err)
	}

	// In-flight cancellation aborts the request.
	ctx, cancel := context.WithCancel(context.Background())
	errCh := make(chan error, 1)
	go func() {
		_, err := c.Boards(ctx)
		errCh <- err
	}()
	<-started
	cancel()
	if err := <-errCh; !errors.Is(err, context.Canceled) {
		t.Fatalf("in-flight cancel Boards = %v, want context.Canceled", err)
	}
}

func TestConcurrentClientUse(t *testing.T) {
	f := newTestFixture(t)
	const players = 8
	clients := make([]*client.Client, players)
	ids := make([]string, players)
	for i := range players {
		id, tok, _ := f.newPlayer(t)
		ids[i] = id
		clients[i] = f.inProcessClient(t, tok)
	}

	var wg sync.WaitGroup
	errs := make(chan error, players*2)
	for i := range players {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			ctx := context.Background()
			if _, err := clients[idx].Submit(ctx, "high-score", client.Submission{Score: int64((idx + 1) * 100)}); err != nil {
				errs <- fmt.Errorf("submit %d: %w", idx, err)
				return
			}
			if _, err := clients[idx].Top(ctx, "high-score", client.TopOptions{Limit: 10}); err != nil {
				errs <- fmt.Errorf("top %d: %w", idx, err)
				return
			}
			if _, err := clients[idx].Friends(ctx, "high-score", ids, client.FriendsOptions{}); err != nil {
				errs <- fmt.Errorf("friends %d: %w", idx, err)
				return
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}

	// Verify final ranking has all players in descending order.
	top, err := clients[0].Top(context.Background(), "high-score", client.TopOptions{Limit: players})
	if err != nil {
		t.Fatal(err)
	}
	if top.Total != players || len(top.Entries) != players || top.Entries[0].Score != players*100 {
		t.Fatalf("final top = %+v", top)
	}
}

// Verify HTTPTransport rejects oversized Content-Length before reading the body.
func TestHTTPTransportContentLengthLimit(t *testing.T) {
	rt := client.HTTPTransport(&http.Client{
		Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
			return &http.Response{
				StatusCode:    http.StatusOK,
				ContentLength: 2048,
				Header:        http.Header{},
				Body:          io.NopCloser(strings.NewReader("{}")),
			}, nil
		}),
	})
	_, err := rt.Do(context.Background(), client.Request{Method: "GET", URL: "https://scores.example.com/v1/boards"}, 1024)
	if !errors.Is(err, client.ErrResponseTooLarge) {
		t.Fatalf("err = %v, want ErrResponseTooLarge", err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
