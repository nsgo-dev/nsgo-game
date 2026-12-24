package main

import (
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/online/liveops"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const fixedFrame = time.Second / 60

func TestMain(m *testing.M) { nsgotest.Main(m) }

const step = time.Second / 60

func launchTapApp(t *testing.T, opts ...nsgotest.Option) (*nsgotest.App, *tapGame) {
	t.Helper()
	configureTapResources(t)
	var g *tapGame
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return root(cx, func(tg *tapGame) { g = tg })
	}, opts...)
	app.WaitFor("game-canvas", 5*time.Second)
	if g == nil {
		t.Fatal("the game did not start")
	}
	return app, g
}

func startTapApp(t *testing.T, opts ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	return startTapAppWithOptions(t, tapOptions{}, opts...)
}

func startTapAppWithOptions(t *testing.T, tapOpts tapOptions, opts ...nsgotest.Option) *nsgotest.App {
	t.Helper()
	configureTapResources(t)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return newTapRoot(cx, tapOpts)
	}, opts...)
	app.WaitFor("game-canvas", 5*time.Second)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * step)
	}
	return app
}

func arenaTapPoint(app *nsgotest.App) core.Point {
	frame := app.Find("arena").Frame
	return core.Point{X: frame.Size.Width / 2, Y: frame.Size.Height * 0.45}
}

type fakeAdCall struct {
	kind      liveops.AdKind
	placement string
}

type fakeAdHost struct {
	mu      sync.Mutex
	calls   []fakeAdCall
	nextEnd bool
	nextErr error
	pending func(ended bool, err error)
	deferCb bool
}

func (f *fakeAdHost) Show(kind liveops.AdKind, placement string, done func(ended bool, err error)) error {
	f.mu.Lock()
	f.calls = append(f.calls, fakeAdCall{kind: kind, placement: placement})
	if f.deferCb {
		f.pending = done
		f.mu.Unlock()
		return nil
	}
	ended, err := f.nextEnd, f.nextErr
	f.mu.Unlock()
	done(ended, err)
	return nil
}

func (f *fakeAdHost) finishPending(ended bool, err error) {
	f.mu.Lock()
	cb := f.pending
	f.pending = nil
	f.mu.Unlock()
	if cb != nil {
		cb(ended, err)
	}
}

func (f *fakeAdHost) snapshotCalls() []fakeAdCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func TestLoadingScreenLoadsDifficultyFromResources(t *testing.T) {
	app := startTapApp(t)
	if app.Exists("id:loading-screen") {
		t.Fatal("loading screen remained mounted after gameplay group loaded")
	}
	app.Find("text:Score: 0")
	app.Press("game-canvas")
	app.Find("text:Score: 1")
}

func TestTapScoresAndRetryStartsFreshRun(t *testing.T) {
	app := startTapApp(t)
	app.Find("text:Score: 0")
	app.Press("game-canvas")
	app.Find("text:Score: 1")
	app.Press("game-canvas")
	app.Find("text:Score: 2")
	app.Press("role:button Retry")
	app.Find("text:Score: 0")
}

func TestTapAfterGameOverStartsTheNextRun(t *testing.T) {
	app := startTapApp(t)
	app.Press("game-canvas")
	app.Find("text:Score: 1")
	app.Advance(5 * time.Second)
	app.Press("game-canvas")
	app.Find("text:Score: 0")
	app.Press("game-canvas")
	app.Find("text:Score: 1")
}

func TestRunDifficultyRampsAndRetryIsImmediate(t *testing.T) {
	r := newRun(defaultDifficulty())
	for range 5 {
		r.Tap()
	}
	if r.Score != 5 {
		t.Fatalf("score = %d, want 5", r.Score)
	}
	if !(r.speed() > r.Difficulty.StartSpeed) {
		t.Fatal("speed did not ramp")
	}
	r.GameOver = true
	if r.Tap() {
		t.Fatal("game-over run accepted a tap")
	}
	r.Reset()
	if r.GameOver || r.Score != 0 {
		t.Fatalf("reset = %+v", r)
	}
}

func TestRunAdvancesObstacles(t *testing.T) {
	r := newRun(defaultDifficulty())
	before := r.Obstacles[0].X
	r.Step(time.Second)
	if !(r.Obstacles[0].X < before) {
		t.Fatalf("obstacle did not move: %v >= %v", r.Obstacles[0].X, before)
	}
}

func TestRunEndsWhenObstacleReachesPlayer(t *testing.T) {
	r := newRun(defaultDifficulty())
	r.Step(3 * time.Second)
	if !r.GameOver {
		t.Fatalf("run remained active after obstacle reached player: %+v", r)
	}
}

func TestCanvasDrawsArena(t *testing.T) {
	app := startTapApp(t)
	ops := app.Find("game-canvas").Ops
	for _, op := range ops {
		if op.Kind == core.DrawRect {
			return
		}
	}
	t.Fatal("expected canvas rectangles")
}

func TestCanvasResolutionScaleFollowsDeviceQuality(t *testing.T) {
	lowApp := startTapApp(t, nsgotest.Environment(core.Environment{
		OS:          core.OSAndroid,
		Idiom:       core.IdiomPhone,
		DeviceModel: "Samsung SM-A045F",
		OSVersion:   core.OSVersion{Major: 33},
	}))
	if got := lowApp.Find("game-canvas").ResolutionScale; got != 0.5 {
		t.Fatalf("low-end Android canvas resolution scale = %v, want 0.5", got)
	}

	highApp := startTapApp(t, nsgotest.Environment(core.Environment{
		OS:          core.OSIOS,
		Idiom:       core.IdiomPhone,
		DeviceModel: "iPhone15,2",
	}))
	if got := highApp.Find("game-canvas").ResolutionScale; got != 1 {
		t.Fatalf("recent iPhone canvas resolution scale = %v, want 1", got)
	}
}

func TestRetryIsPlayableOnTheNextFixedFrame(t *testing.T) {
	app := startTapApp(t)
	app.Advance(5 * time.Second)
	app.Find("game-over")
	app.Press("game-canvas")
	app.Advance(fixedFrame)
	if app.Exists("game-over") {
		t.Fatal("game-over overlay remained visible after retry")
	}
	app.Find("text:Score: 0")
	app.Press("game-canvas")
	app.Find("text:Score: 1")
}

func TestPlaythroughByTouch(t *testing.T) {
	app := startTapApp(t, nsgotest.Size(390, 700))
	pt := arenaTapPoint(app)

	app.Touch("id:arena", pt).Lift()
	app.Find("text:Score: 1")
	app.Touch("id:arena", pt).Lift()
	app.Find("text:Score: 2")

	app.Advance(5 * time.Second)
	app.Find("game-over")
	app.Find("gameover-title")

	// Retry via the touchable arena and verify the next fixed frame is playable by touch.
	app.Touch("id:arena", pt).Lift()
	app.Advance(fixedFrame)
	if app.Exists("game-over") {
		t.Fatal("game-over overlay remained visible after touch retry")
	}
	app.Find("text:Score: 0")
	app.Touch("id:arena", pt).Lift()
	app.Find("text:Score: 1")
}

func TestPlaythroughByMouse(t *testing.T) {
	app := startTapApp(t, nsgotest.Size(390, 700))
	pt := arenaTapPoint(app)

	clickArena := func() {
		app.MouseDownAt("id:arena", pt, core.MouseButtonLeft)
		app.MouseUpAt("id:arena", pt, core.MouseButtonLeft)
	}

	clickArena()
	app.Find("text:Score: 1")
	clickArena()
	app.Find("text:Score: 2")

	app.Advance(5 * time.Second)
	app.Find("game-over")

	// Retry by clicking the game-over Retry button, then score on the next frame with a mouse click.
	app.Press("gameover-retry")
	app.Advance(fixedFrame)
	if app.Exists("game-over") {
		t.Fatal("game-over overlay remained visible after clicking Retry")
	}
	app.Find("text:Score: 0")
	clickArena()
	app.Find("text:Score: 1")
}

func TestPlaythroughBySpaceKey(t *testing.T) {
	app := startTapApp(t, nsgotest.Size(390, 700))

	pressSpace := func() {
		app.Key("space")
		app.Advance(fixedFrame)
	}

	pressSpace()
	app.Find("text:Score: 1")
	pressSpace()
	app.Find("text:Score: 2")

	app.Advance(5 * time.Second)
	app.Find("game-over")

	// Space retries immediately and the very next fixed frame is playable.
	pressSpace()
	if app.Exists("game-over") {
		t.Fatal("game-over overlay remained visible after Space retry")
	}
	app.Find("text:Score: 0")
	pressSpace()
	app.Find("text:Score: 1")
}

func TestHapticsOnTapGameOverAndContinue(t *testing.T) {
	var (
		mu   sync.Mutex
		got  []core.Haptic
		host = &fakeAdHost{nextEnd: true}
	)
	app := startTapAppWithOptions(t, tapOptions{
		adHost: host,
		onHaptic: func(kind core.Haptic) {
			mu.Lock()
			got = append(got, kind)
			mu.Unlock()
		},
	}, nsgotest.Size(390, 700))

	app.Press("game-canvas")
	app.Press("game-canvas")
	app.Advance(5 * time.Second)
	app.Find("game-over")
	app.Press("gameover-continue")
	if app.Exists("game-over") {
		t.Fatal("game-over overlay remained visible after rewarded continue")
	}

	mu.Lock()
	snapshot := slices.Clone(got)
	mu.Unlock()
	want := []core.Haptic{core.HapticLight, core.HapticLight, core.HapticError, core.HapticSuccess}
	if !slices.Equal(snapshot, want) {
		t.Fatalf("haptics = %v, want %v", snapshot, want)
	}
}

func TestContinueHookNoOpWithoutAdHost(t *testing.T) {
	app := startTapApp(t, nsgotest.Size(390, 700))
	app.Press("game-canvas")
	app.Advance(5 * time.Second)
	app.Find("game-over")
	app.Find("gameover-retry")
	if app.Exists("gameover-continue") {
		t.Fatal("Continue button should stay hidden when no ad host is configured")
	}

	// Directly calling requestContinue on a nil-ads game is a safe no-op.
	g := &tapGame{run: newRun(defaultDifficulty())}
	g.run.GameOver = true
	g.requestContinue()
	if !g.run.GameOver || g.run.Continued {
		t.Fatalf("nil-ads requestContinue mutated run: %+v", g.run)
	}
}

func TestRewardedContinueAndFrequencyCappedInterstitial(t *testing.T) {
	now := time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)
	host := &fakeAdHost{}
	cfg := &liveops.AdsConfig{
		Version:              liveops.AdsVersion,
		InterstitialCap:      1,
		InterstitialInterval: time.Minute,
		Placements: []liveops.AdPlacement{
			{Name: adPlacementContinue, Kind: liveops.Rewarded, UnitID: "unit-continue"},
			{Name: adPlacementRetry, Kind: liveops.Interstitial, UnitID: "unit-retry"},
		},
	}
	app := startTapAppWithOptions(t, tapOptions{
		adHost:   host,
		adConfig: cfg,
		adNow:    func() time.Time { return now },
	}, nsgotest.Size(390, 700))

	// Score 2 and reach game over.
	app.Press("game-canvas")
	app.Press("game-canvas")
	app.Find("text:Score: 2")
	app.Advance(5 * time.Second)
	app.Find("game-over")
	app.Find("gameover-continue")

	// A skipped rewarded ad must not grant the continue.
	host.nextEnd = false
	app.Press("gameover-continue")
	app.Find("game-over")
	app.Find("gameover-continue")
	app.Find("text:Score: 2")

	// A completed rewarded ad pauses the game while open, then resumes with score preserved and danger cleared.
	host.deferCb = true
	app.Press("gameover-continue")
	app.Advance(2 * time.Second)
	app.Find("game-over")
	app.Post(func() { host.finishPending(true, nil) })
	app.Settle()
	if app.Exists("game-over") {
		t.Fatal("game-over overlay remained visible after completed rewarded continue")
	}
	app.Find("text:Score: 2")
	app.Advance(fixedFrame)
	app.Press("game-canvas")
	app.Find("text:Score: 3")

	// After a second game over in the same run, Continue is no longer offered.
	app.Advance(5 * time.Second)
	app.Find("game-over")
	if app.Exists("gameover-continue") {
		t.Fatal("Continue was offered more than once in the same run")
	}

	// First retry from game over shows the interstitial up to the frequency cap, then resets once closed.
	host.deferCb = true
	app.Press("gameover-retry")
	app.Find("game-over")
	app.Post(func() { host.finishPending(false, nil) })
	app.Settle()
	if app.Exists("game-over") {
		t.Fatal("game-over overlay remained visible after interstitial closed")
	}
	app.Find("text:Score: 0")

	// Second game over + retry in the same session hits the cap and resets immediately within one frame.
	app.Advance(5 * time.Second)
	app.Find("game-over")
	host.deferCb = false
	app.Press("gameover-retry")
	app.Advance(fixedFrame)
	if app.Exists("game-over") {
		t.Fatal("capped retry did not clear game-over immediately")
	}
	app.Find("text:Score: 0")
	app.Press("game-canvas")
	app.Find("text:Score: 1")

	wantCalls := []fakeAdCall{
		{kind: liveops.Rewarded, placement: "unit-continue"},
		{kind: liveops.Rewarded, placement: "unit-continue"},
		{kind: liveops.Interstitial, placement: "unit-retry"},
	}
	if gotCalls := host.snapshotCalls(); !slices.Equal(gotCalls, wantCalls) {
		t.Fatalf("ad host calls = %+v, want %+v", gotCalls, wantCalls)
	}
}

func TestParseDifficultyValidation(t *testing.T) {
	valid := []byte("version: 1\nstartSpeed: 0.22\nspeedStep: 0.012\ngap: 0.58\nobstacleWidth: 0.08\n")
	if _, err := parseDifficulty(valid); err != nil {
		t.Fatalf("parseDifficulty(valid): %v", err)
	}
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{"unknown_field", "version: 1\nstartSpeed: 0.22\nspeedStep: 0.01\ngap: 0.5\nobstacleWidth: 0.08\nextra: 1\n"},
		{"wrong_version", "version: 2\nstartSpeed: 0.22\nspeedStep: 0.01\ngap: 0.5\nobstacleWidth: 0.08\n"},
		{"zero_speed", "version: 1\nstartSpeed: 0\nspeedStep: 0.01\ngap: 0.5\nobstacleWidth: 0.08\n"},
		{"negative_step", "version: 1\nstartSpeed: 0.22\nspeedStep: -0.01\ngap: 0.5\nobstacleWidth: 0.08\n"},
		{"nan_speed", "version: 1\nstartSpeed: .nan\nspeedStep: 0.01\ngap: 0.5\nobstacleWidth: 0.08\n"},
		{"inf_gap", "version: 1\nstartSpeed: 0.22\nspeedStep: 0.01\ngap: .inf\nobstacleWidth: 0.08\n"},
		{"trailing_doc", "version: 1\nstartSpeed: 0.22\nspeedStep: 0.01\ngap: 0.5\nobstacleWidth: 0.08\n---\nversion: 1\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseDifficulty([]byte(tc.yaml)); err == nil {
				t.Fatalf("parseDifficulty(%s) succeeded, want error", tc.name)
			}
		})
	}
}

func TestGameOverScreenshots(t *testing.T) {
	app := startTapAppWithOptions(t, tapOptions{adHost: &fakeAdHost{nextEnd: true}},
		nsgotest.Size(390, 700), nsgotest.Environment(core.Environment{Locale: "en"}))
	app.Press("game-canvas")
	app.Press("game-canvas")
	app.Advance(5 * time.Second)
	app.Find("game-over")
	app.Screenshot("tap2d-game-over-with-continue")
}
