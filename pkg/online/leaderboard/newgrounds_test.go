package leaderboard_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/leaderboard"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type ngRoundTripFunc func(*http.Request) (*http.Response, error)

func (f ngRoundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func ngJSONResp(status int, body string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(bytes.NewBufferString(body)),
	}
}

func TestNewgroundsCatalogFormatAndValidation(t *testing.T) {
	raw := `version: 2
leaderboards:
  - name: high-score
    newgrounds: "9876"
  - name: speedrun
    steam: speedrun
    newgrounds: "5432"
`
	cat, err := leaderboard.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	b, ok := cat.Board("high-score")
	if !ok || b.ID(leaderboard.ProviderNewgrounds) != "9876" {
		t.Fatalf("Board high-score = %+v, %v", b, ok)
	}
	out, err := cat.Encode()
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != raw {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, raw)
	}

	if got := leaderboard.ProviderNewgrounds.String(); got != "newgrounds" {
		t.Fatalf("ProviderNewgrounds.String() = %q", got)
	}
	if _, err := leaderboard.Parse([]byte("version: 1\nleaderboards:\n  - name: bad\n    newgrounds: abc\n")); err == nil {
		t.Fatal("expected error for non-numeric newgrounds scoreboard ID")
	}
	if _, err := leaderboard.Parse([]byte("version: 1\nleaderboards:\n  - name: a\n    newgrounds: \"10\"\n  - name: b\n    newgrounds: \"10\"\n")); err == nil {
		t.Fatal("expected error for duplicate newgrounds scoreboard ID")
	}
}

func TestNewgroundsServiceSignInSubmitAndScores(t *testing.T) {
	cat, err := leaderboard.Parse([]byte(`version: 1
leaderboards:
  - name: high-score
    newgrounds: "1337"
  - name: steam-only
    steam: steam_only
`))
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		posted   []int64
		queries  []map[string]any
		failAuth bool
	)
	client := &http.Client{
		Transport: ngRoundTripFunc(func(r *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Fatal(err)
			}
			vals, err := url.ParseQuery(string(body))
			if err != nil {
				t.Fatal(err)
			}
			var req struct {
				Call struct {
					Component  string         `json:"component"`
					Parameters map[string]any `json:"parameters"`
				} `json:"call"`
			}
			if err := json.Unmarshal([]byte(vals.Get("input")), &req); err != nil {
				t.Fatal(err)
			}
			mu.Lock()
			expired := failAuth
			mu.Unlock()
			if expired {
				return ngJSONResp(http.StatusOK, `{"success":true,"result":{"component":"`+req.Call.Component+`","data":{"success":false,"error":{"code":111,"message":"expired"}}}}`), nil
			}
			switch req.Call.Component {
			case "App.checkSession":
				return ngJSONResp(http.StatusOK, `{"success":true,"result":{"component":"App.checkSession","data":{"success":true,"session":{"id":"s1","expired":false,"user":{"id":77,"name":"Tankman"}}}}}`), nil
			case "ScoreBoard.postScore":
				mu.Lock()
				posted = append(posted, int64(req.Call.Parameters["value"].(float64)))
				mu.Unlock()
				return ngJSONResp(http.StatusOK, `{"success":true,"result":{"component":"ScoreBoard.postScore","data":{"success":true}}}`), nil
			case "ScoreBoard.getScores":
				mu.Lock()
				queries = append(queries, req.Call.Parameters)
				mu.Unlock()
				return ngJSONResp(http.StatusOK, `{"success":true,"result":{"component":"ScoreBoard.getScores","data":{"success":true,"scores":[{"value":9000,"user":{"id":77,"name":"Tankman"}},{"value":7500,"user":{"id":88,"name":"Pico"}}]}}}`), nil
			default:
				t.Fatalf("unexpected component %q", req.Call.Component)
				return nil, nil
			}
		}),
	}

	var (
		svc    *leaderboard.Service
		svcErr error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		svc, svcErr = leaderboard.New(cx, cat, leaderboard.WithNewgrounds(leaderboard.NewgroundsConfig{
			AppID:      "5555:Secret",
			SessionID:  "s1",
			HTTPClient: client,
		}))
		return core.View{}
	})
	if svcErr != nil {
		t.Fatalf("New: %v", svcErr)
	}

	var provider leaderboard.Provider
	var available, supportsHigh, supportsSteam bool
	app.Post(func() {
		provider = svc.Provider()
		available = svc.Available()
		supportsHigh = svc.Supports("high-score")
		supportsSteam = svc.Supports("steam-only")
	})
	app.Settle()
	if provider != leaderboard.ProviderNewgrounds || !available || !supportsHigh || supportsSteam {
		t.Fatalf("provider=%v available=%v supportsHigh=%v supportsSteam=%v", provider, available, supportsHigh, supportsSteam)
	}

	// SignIn populates Player signal.
	var (
		signInDone   bool
		signedPlayer leaderboard.Player
		signInErr    error
	)
	app.Post(func() {
		svc.SignIn(func(p leaderboard.Player, err error) {
			signedPlayer = p
			signInErr = err
			signInDone = true
		})
	})
	app.WaitUntil(time.Second, func() bool { return signInDone })
	if signInErr != nil || !signedPlayer.Authenticated || signedPlayer.ID != "77" || signedPlayer.DisplayName != "Tankman" {
		t.Fatalf("SignIn = %+v, %v", signedPlayer, signInErr)
	}

	// Submit sends ScoreBoard.postScore.
	var (
		submitDone bool
		submitErr  error
	)
	app.Post(func() {
		svc.Submit("high-score", 9000, func(err error) {
			submitErr = err
			submitDone = true
		})
	})
	app.WaitUntil(time.Second, func() bool { return submitDone })
	if submitErr != nil {
		t.Fatalf("Submit: %v", submitErr)
	}

	// Scores sends ScoreBoard.getScores with mapped period and social flag.
	var (
		scoresDone bool
		entries    []leaderboard.Entry
		scoresErr  error
	)
	app.Post(func() {
		svc.Scores("high-score", leaderboard.Query{
			Players: leaderboard.Friends,
			Time:    leaderboard.Today,
			Limit:   10,
		}, func(e []leaderboard.Entry, err error) {
			entries = e
			scoresErr = err
			scoresDone = true
		})
	})
	app.WaitUntil(time.Second, func() bool { return scoresDone })
	if scoresErr != nil || len(entries) != 2 || entries[0].Rank != 1 || entries[0].DisplayName != "Tankman" || entries[0].Score != 9000 || entries[0].LeaderboardID != "1337" {
		t.Fatalf("Scores = %+v, %v", entries, scoresErr)
	}
	mu.Lock()
	if len(queries) != 1 || queries[0]["period"] != "D" || queries[0]["social"] != true || queries[0]["limit"] != float64(10) {
		mu.Unlock()
		t.Fatalf("queries = %+v", queries)
	}
	if len(posted) != 1 || posted[0] != 9000 {
		mu.Unlock()
		t.Fatalf("posted = %v", posted)
	}
	mu.Unlock()

	// Show has no native overlay on Newgrounds.
	var showErr error
	app.Post(func() { showErr = svc.Show("high-score") })
	app.Settle()
	if !errors.Is(showErr, leaderboard.ErrUnsupported) {
		t.Fatalf("Show = %v, want ErrUnsupported", showErr)
	}

	// Session expiry clears SignedIn and reports ErrUnauthenticated.
	mu.Lock()
	failAuth = true
	mu.Unlock()
	submitDone = false
	app.Post(func() {
		svc.Submit("high-score", 9100, func(err error) {
			submitErr = err
			submitDone = true
		})
	})
	app.WaitUntil(time.Second, func() bool { return submitDone })
	if !errors.Is(submitErr, leaderboard.ErrUnauthenticated) {
		t.Fatalf("expired Submit = %v, want ErrUnauthenticated", submitErr)
	}
	var stillSignedIn bool
	app.Post(func() { stillSignedIn = svc.SignedIn() })
	app.Settle()
	if stillSignedIn {
		t.Fatal("SignedIn stayed true after ErrUnauthenticated")
	}
}
