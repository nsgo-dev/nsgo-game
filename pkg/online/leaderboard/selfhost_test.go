//go:build !js || !wasm

package leaderboard_test

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts"
	"github.com/nsgo-dev/nsgo-game/pkg/online/accounts/authtoken"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost"
	selfhostclient "github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard/selfhost/client"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type shHandlerRT struct{ h http.Handler }

func (rt shHandlerRT) RoundTrip(r *http.Request) (*http.Response, error) {
	rec := httptest.NewRecorder()
	rt.h.ServeHTTP(rec, r)
	return rec.Result(), nil
}

func TestSelfHostCatalogRoundTrip(t *testing.T) {
	raw := []byte("version: 4\nleaderboards:\n  - name: high-score\n    selfHost: high-score\n")
	c, err := leaderboard.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := c.Leaderboards[0].ID(leaderboard.ProviderSelfHost); got != "high-score" {
		t.Fatalf("ID(ProviderSelfHost) = %q, want %q", got, "high-score")
	}
	if leaderboard.ProviderSelfHost.String() != "selfHost" {
		t.Fatalf("ProviderSelfHost.String() = %q, want %q", leaderboard.ProviderSelfHost.String(), "selfHost")
	}
	encoded, err := c.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(encoded) != string(raw) {
		t.Fatalf("Encode mismatch:\ngot:\n%s\nwant:\n%s", encoded, raw)
	}

	// Empty SelfHost must be omitted in deterministic YAML output.
	gcRaw := []byte("version: 4\nleaderboards:\n  - name: high-score\n    gameCenter: com.example.gc\n")
	gcCat, err := leaderboard.Parse(gcRaw)
	if err != nil {
		t.Fatalf("Parse(gcRaw): %v", err)
	}
	gcEnc, err := gcCat.Encode()
	if err != nil {
		t.Fatalf("Encode(gcCat): %v", err)
	}
	if string(gcEnc) != string(gcRaw) {
		t.Fatalf("gc encode mismatch:\ngot:\n%s\nwant:\n%s", gcEnc, gcRaw)
	}

	// selfHost is a version 4 field; older catalogs refuse it.
	for _, v := range []int{1, 2, 3} {
		src := fmt.Sprintf("version: %d\nleaderboards:\n  - name: a\n    selfHost: a\n", v)
		if _, err := leaderboard.Parse([]byte(src)); err == nil || !strings.Contains(err.Error(), "does not support selfHost") {
			t.Fatalf("Parse(version %d with selfHost) = %v, want version error", v, err)
		}
	}

	// Duplicate selfHost IDs and unknown YAML fields must be refused.
	for _, bad := range []string{
		"version: 4\nleaderboards:\n  - name: a\n    selfHost: dup\n  - name: b\n    selfHost: dup\n",
		"version: 4\nleaderboards:\n  - name: a\n    selfHost: bad/id\n",
		"version: 4\nleaderboards:\n  - name: a\n    selfHost: ok\n    extraField: nope\n",
	} {
		if _, err := leaderboard.Parse([]byte(bad)); err == nil {
			t.Fatalf("Parse(%q) succeeded, want error", bad)
		}
	}
}

func TestWithSelfHostNilLeavesPlatformUnchanged(t *testing.T) {
	cat, err := leaderboard.Parse([]byte("version: 4\nleaderboards:\n  - name: high-score\n    selfHost: high-score\n"))
	if err != nil {
		t.Fatal(err)
	}
	var svc *leaderboard.Service
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var newErr error
		svc, newErr = leaderboard.New(cx, cat, leaderboard.WithSelfHost(nil))
		if newErr != nil {
			t.Fatalf("leaderboard.New: %v", newErr)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux}))
	if got := svc.Provider(); got != leaderboard.ProviderNone {
		t.Fatalf("Provider() with WithSelfHost(nil) = %v, want ProviderNone", got)
	}
	if svc.Available() {
		t.Fatal("Available() with WithSelfHost(nil) on Linux = true, want false")
	}
}

func TestSelfHostProviderSubmitSignInAndScores(t *testing.T) {
	now := time.Date(2026, 11, 24, 12, 0, 0, 0, time.UTC)
	var seed [ed25519.SeedSize]byte
	seed[0] = 9
	acc, err := accounts.New(accounts.DefaultConfig("https://accounts.example.com", "my-game"), accounts.Options{
		Store: accounts.NewMemoryStore(),
		Key:   ed25519.NewKeyFromSeed(seed[:]),
		Now:   func() time.Time { return now },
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
	cfg := selfhost.Config{
		Version:  selfhost.ConfigVersion,
		Audience: selfhost.DefaultAudience,
		Boards: []selfhost.Board{
			{Name: "high-score", Order: selfhost.Descending, Reset: selfhost.AllTime},
		},
	}
	v, err := authtoken.NewVerifierFor(ks, cfg.TokenAudience())
	if err != nil {
		t.Fatal(err)
	}
	v.Now = func() time.Time { return now }
	shSvc, err := selfhost.New(context.Background(), cfg, selfhost.Options{
		Store:  selfhost.NewMemoryStore(),
		Tokens: v,
		Now:    func() time.Time { return now },
	})
	if err != nil {
		t.Fatal(err)
	}

	makeToken := func() (string, string) {
		creds, err := acc.CreateGuest(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		tok, err := acc.RefreshFor(context.Background(), creds.Session, cfg.TokenAudience())
		if err != nil {
			t.Fatal(err)
		}
		return creds.AccountID, tok.Token.Reveal()
	}
	p1ID, p1Tok := makeToken()
	p2ID, _ := makeToken()
	if _, err := shSvc.Submit(context.Background(), selfhost.Submission{Board: "high-score", Account: p2ID, Score: 900}); err != nil {
		t.Fatal(err)
	}

	var tokenMu sync.Mutex
	curTok := p1Tok
	shClient, err := selfhostclient.New(selfhostclient.Options{
		URL: "https://scores.example.com",
		Token: func(context.Context) (string, error) {
			tokenMu.Lock()
			defer tokenMu.Unlock()
			return curTok, nil
		},
		Transport: selfhostclient.HTTPTransport(&http.Client{Transport: shHandlerRT{h: shSvc.Handler()}}),
	})
	if err != nil {
		t.Fatal(err)
	}

	cat, err := leaderboard.Parse([]byte("version: 4\nleaderboards:\n  - name: high-score\n    selfHost: high-score\n  - name: gc-only\n    gameCenter: com.example.gc\n"))
	if err != nil {
		t.Fatal(err)
	}

	var svc *leaderboard.Service
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var newErr error
		svc, newErr = leaderboard.New(cx, cat, leaderboard.WithSelfHost(shClient))
		if newErr != nil {
			t.Fatalf("leaderboard.New: %v", newErr)
		}
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSLinux}))

	if got := svc.Provider(); got != leaderboard.ProviderSelfHost {
		t.Fatalf("Provider() = %v, want ProviderSelfHost", got)
	}
	if !svc.Available() {
		t.Fatal("Available() = false, want true")
	}
	if !svc.Supports("high-score") || svc.Supports("gc-only") {
		t.Fatalf("Supports(high-score)=%v, Supports(gc-only)=%v", svc.Supports("high-score"), svc.Supports("gc-only"))
	}
	if err := svc.Show("high-score"); !errors.Is(err, leaderboard.ErrUnsupported) {
		t.Fatalf("Show(high-score) = %v, want ErrUnsupported", err)
	}
	if err := svc.Show("no-such-board"); !errors.Is(err, leaderboard.ErrUnknownLeaderboard) {
		t.Fatalf("Show(unknown) = %v, want ErrUnknownLeaderboard", err)
	}
	if err := svc.Show("gc-only"); !errors.Is(err, leaderboard.ErrNoPlatformID) {
		t.Fatalf("Show(gc-only) = %v, want ErrNoPlatformID", err)
	}
	if err := svc.Hide(); err != nil {
		t.Fatalf("Hide() = %v, want nil", err)
	}

	waitSettle := func(done <-chan struct{}) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			app.Settle()
			select {
			case <-done:
				return
			default:
			}
			if time.Now().After(deadline) {
				t.Fatal("timed out waiting for async callback")
			}
			time.Sleep(time.Millisecond)
		}
	}

	// SignIn succeeds and updates SignedIn signal.
	signInDone := make(chan struct{})
	var signedPlayer leaderboard.Player
	var signInErr error
	svc.SignIn(func(p leaderboard.Player, err error) {
		signedPlayer = p
		signInErr = err
		close(signInDone)
	})
	waitSettle(signInDone)
	if signInErr != nil || !signedPlayer.Authenticated {
		t.Fatalf("SignIn = (%+v, %v)", signedPlayer, signInErr)
	}
	if !svc.SignedIn() {
		t.Fatal("SignedIn() = false after SignIn")
	}

	// Submit posts a score to selfhost.
	submitDone := make(chan struct{})
	var submitErr error
	svc.Submit("high-score", 1200, func(err error) {
		submitErr = err
		close(submitDone)
	})
	waitSettle(submitDone)
	if submitErr != nil {
		t.Fatalf("Submit: %v", submitErr)
	}
	if got := svc.Player().ID; got != p1ID {
		t.Fatalf("Player().ID = %q, want %q", got, p1ID)
	}

	// Subsequent SignIn preserves known Player.ID.
	reSignInDone := make(chan struct{})
	var reSignedPlayer leaderboard.Player
	var reSignInErr error
	svc.SignIn(func(p leaderboard.Player, err error) {
		reSignedPlayer = p
		reSignInErr = err
		close(reSignInDone)
	})
	waitSettle(reSignInDone)
	if reSignInErr != nil || !reSignedPlayer.Authenticated || reSignedPlayer.ID != p1ID {
		t.Fatalf("re-SignIn = (%+v, %v), want ID %q preserved", reSignedPlayer, reSignInErr, p1ID)
	}

	// Unknown board and missing selfHost mapping fail cleanly on Submit and Scores.
	for _, tc := range []struct {
		board string
		want  error
	}{
		{"no-such-board", leaderboard.ErrUnknownLeaderboard},
		{"gc-only", leaderboard.ErrNoPlatformID},
	} {
		subDone := make(chan struct{})
		var subErr error
		svc.Submit(tc.board, 100, func(err error) {
			subErr = err
			close(subDone)
		})
		waitSettle(subDone)
		if !errors.Is(subErr, tc.want) {
			t.Fatalf("Submit(%q) = %v, want %v", tc.board, subErr, tc.want)
		}

		scDone := make(chan struct{})
		var scErr error
		svc.Scores(tc.board, leaderboard.Query{}, func(_ []leaderboard.Entry, err error) {
			scErr = err
			close(scDone)
		})
		waitSettle(scDone)
		if !errors.Is(scErr, tc.want) {
			t.Fatalf("Scores(%q) = %v, want %v", tc.board, scErr, tc.want)
		}
	}

	// Scores returns ranked global entries.
	scoresDone := make(chan struct{})
	var gotEntries []leaderboard.Entry
	var scoresErr error
	svc.Scores("high-score", leaderboard.Query{Limit: 10}, func(e []leaderboard.Entry, err error) {
		gotEntries = e
		scoresErr = err
		close(scoresDone)
	})
	waitSettle(scoresDone)
	if scoresErr != nil {
		t.Fatalf("Scores: %v", scoresErr)
	}
	if len(gotEntries) != 2 || gotEntries[0].PlayerID != p1ID || gotEntries[0].Score != 1200 || gotEntries[0].Rank != 1 || gotEntries[1].PlayerID != p2ID || gotEntries[1].Rank != 2 {
		t.Fatalf("Scores entries = %+v", gotEntries)
	}

	// Friends query returns ErrUnsupported on ProviderSelfHost.
	friendsDone := make(chan struct{})
	var friendsErr error
	svc.Scores("high-score", leaderboard.Query{Players: leaderboard.Friends}, func(_ []leaderboard.Entry, err error) {
		friendsErr = err
		close(friendsDone)
	})
	waitSettle(friendsDone)
	if !errors.Is(friendsErr, leaderboard.ErrUnsupported) {
		t.Fatalf("Scores(Friends) = %v, want ErrUnsupported", friendsErr)
	}

	// Week and Today cannot map onto a self-hosted board's fixed period and fail with ErrUnsupported.
	for _, scope := range []leaderboard.TimeScope{leaderboard.Week, leaderboard.Today} {
		timeDone := make(chan struct{})
		var timeErr error
		svc.Scores("high-score", leaderboard.Query{Time: scope}, func(_ []leaderboard.Entry, err error) {
			timeErr = err
			close(timeDone)
		})
		waitSettle(timeDone)
		if !errors.Is(timeErr, leaderboard.ErrUnsupported) {
			t.Fatalf("Scores(Time: %v) = %v, want ErrUnsupported", scope, timeErr)
		}
	}

	// Invalid token maps to ErrUnauthenticated and clears SignedIn.
	tokenMu.Lock()
	curTok = "invalid-token"
	tokenMu.Unlock()
	unauthDone := make(chan struct{})
	var unauthErr error
	svc.Submit("high-score", 1500, func(err error) {
		unauthErr = err
		close(unauthDone)
	})
	waitSettle(unauthDone)
	if !errors.Is(unauthErr, leaderboard.ErrUnauthenticated) {
		t.Fatalf("Submit with bad token = %v, want ErrUnauthenticated", unauthErr)
	}
	if svc.SignedIn() {
		t.Fatal("SignedIn() = true after 401, want false")
	}
}
