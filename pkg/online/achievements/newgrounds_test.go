package achievements_test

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

	"github.com/nsgo-dev/nsgo-game/pkg/online/achievements"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gameservices"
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

func TestNewgroundsYAMLFormatAndValidation(t *testing.T) {
	raw := `version: 2
achievements:
  - id: first-win
    title: First Win
    platforms:
      newgrounds: "12345"
  - id: gem-hunter
    steps: 10
    platforms:
      steam: ACH_GEMS
      newgrounds: "67890"
`
	set, err := achievements.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	d, ok := set.Lookup("first-win")
	if !ok || d.Platforms.ID(achievements.Newgrounds) != "12345" {
		t.Fatalf("Lookup first-win = %+v, %v", d, ok)
	}
	out, err := achievements.Encode(set)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != raw {
		t.Fatalf("round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, raw)
	}

	// Reject non-numeric medal ID.
	if _, err := achievements.Parse([]byte("version: 1\nachievements:\n  - id: bad\n    platforms:\n      newgrounds: not-a-number\n")); err == nil {
		t.Fatal("expected error for non-numeric newgrounds medal ID")
	}
	// Reject duplicate medal ID.
	if _, err := achievements.Parse([]byte("version: 1\nachievements:\n  - id: a\n    platforms:\n      newgrounds: \"100\"\n  - id: b\n    platforms:\n      newgrounds: \"100\"\n")); err == nil {
		t.Fatal("expected error for duplicate newgrounds medal ID")
	}
}

func TestNewgroundsReporterWithTracker(t *testing.T) {
	set, err := achievements.Parse([]byte(`version: 1
achievements:
  - id: collector
    steps: 2
    platforms:
      newgrounds: "4201"
`))
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := achievements.NewTracker(set)
	if err != nil {
		t.Fatal(err)
	}

	var (
		mu       sync.Mutex
		unlocked []int
		failNext bool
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
			fail := failNext
			failNext = false
			if !fail && req.Call.Component == "Medal.unlock" {
				unlocked = append(unlocked, int(req.Call.Parameters["id"].(float64)))
			}
			mu.Unlock()
			if fail {
				return ngJSONResp(http.StatusOK, `{"success":true,"result":{"component":"Medal.unlock","data":{"success":false,"error":{"code":111,"message":"expired"}}}}`), nil
			}
			return ngJSONResp(http.StatusOK, `{"success":true,"result":{"component":"Medal.unlock","data":{"success":true}}}`), nil
		}),
	}

	var (
		rep     achievements.Reporter
		repErr  error
		lastErr error
		errMu   sync.Mutex
	)
	tracker.OnError(func(_ achievements.Definition, err error) {
		errMu.Lock()
		lastErr = err
		errMu.Unlock()
	})

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rep, repErr = achievements.NewgroundsReporter(cx, achievements.NewgroundsConfig{
			AppID:      "999:AbCd",
			SessionID:  "sess-1",
			HTTPClient: client,
		})
		return core.View{}
	})
	if repErr != nil {
		t.Fatalf("NewgroundsReporter: %v", repErr)
	}
	if err := tracker.Connect(achievements.Newgrounds, rep); err != nil {
		t.Fatalf("Connect: %v", err)
	}

	// Partial step (50%) must not call Medal.unlock yet.
	if err := tracker.Add("collector", 1); err != nil {
		t.Fatal(err)
	}
	app.Settle()
	mu.Lock()
	if len(unlocked) != 0 {
		mu.Unlock()
		t.Fatalf("unlocked after 50%% = %v, want empty", unlocked)
	}
	// Trigger a transient auth failure on completion.
	failNext = true
	mu.Unlock()

	if err := tracker.Add("collector", 1); err != nil {
		t.Fatal(err)
	}
	app.WaitUntil(time.Second, func() bool {
		errMu.Lock()
		defer errMu.Unlock()
		return lastErr != nil
	})
	errMu.Lock()
	gotErr := lastErr
	errMu.Unlock()
	if !errors.Is(gotErr, gameservices.ErrUnauthenticated) {
		t.Fatalf("error = %v, want ErrUnauthenticated", gotErr)
	}
	if pending := tracker.Pending(achievements.Newgrounds); len(pending) != 1 || pending[0] != "collector" {
		t.Fatalf("Pending after failure = %v, want [collector]", pending)
	}

	// Retry via Flush succeeds and unlocks medal 4201.
	tracker.Flush()
	app.WaitUntil(time.Second, func() bool {
		return len(tracker.Pending(achievements.Newgrounds)) == 0
	})
	mu.Lock()
	gotUnlocked := append([]int(nil), unlocked...)
	mu.Unlock()
	if len(gotUnlocked) != 1 || gotUnlocked[0] != 4201 {
		t.Fatalf("unlocked = %v, want [4201]", gotUnlocked)
	}
}
