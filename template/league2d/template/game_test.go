package main

import (
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/random"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// TestMain gives the platform the main thread under nsgo test -target.
func TestMain(m *testing.M) { nsgotest.Main(m) }

// frame is one step of the game's 60 Hz loop.
const frame = time.Second / 60

// syncWait is how long a test waits in real time for the game to sync with a server.
const syncWait = 20 * time.Second

// launchGame starts the game as a player opens it, with opts such as kept storage.
func launchGame(t *testing.T, server string, opts ...nsgotest.Option) (*nsgotest.App, *leagueGame) {
	t.Helper()
	var g *leagueGame
	opts = append([]nsgotest.Option{nsgotest.Size(360, 600)}, opts...)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return root(cx, Launch{Server: server}, func(lg *leagueGame) { g = lg })
	}, opts...)
	app.Advance(frame)
	if g == nil {
		t.Fatal("the game did not start")
	}
	return app, g
}

// startGame starts the game against the server at server, dismisses the first-launch prompt, and returns it with the game it runs.
func startGame(t *testing.T, server string, opts ...nsgotest.Option) (*nsgotest.App, *leagueGame) {
	t.Helper()
	app, g := launchGame(t, server, opts...)
	if app.Exists("id:first-launch-continue") {
		app.Press("id:first-launch-continue")
		app.Advance(2 * frame)
	}
	return app, g
}

// controls is one way a player presses.
type controls interface {
	press()
}

// touch taps the track.
type touch struct{ app *nsgotest.App }

func (c touch) press() { c.app.Press("game-canvas") }

// keys presses Space, which game.yaml binds to press.
type keys struct{ app *nsgotest.App }

func (c keys) press() { c.app.Key("space") }

// pad presses controller 1's south button, which game.yaml binds to press.
type pad struct{ app *nsgotest.App }

func (c pad) press() {
	c.app.SetGamepadButton(1, gamepad.ButtonSouth, 1)
	c.app.Advance(frame)
	c.app.SetGamepadButton(1, gamepad.ButtonSouth, 0)
}

func TestRoundConfigParses(t *testing.T) {
	cfg := mustRoundConfig()
	if cfg.Length != time.Minute {
		t.Errorf("round length = %v, want a minute", cfg.Length)
	}
	for _, bad := range []string{
		"version: 2\nseconds: 60\n",
		"version: 1\nseconds: 60\nlives: 3\n",
		"version: 1\nseconds: 0\nspeed: {start: 1, step: 0, max: 1}\nzone: {start: .2, step: 0, min: .1}\npoints: {hit: 1, comboCap: 1}\n",
		string(roundYAML) + "---\nversion: 1\n",
	} {
		if _, err := parseRoundConfig([]byte(bad)); err == nil {
			t.Errorf("parseRoundConfig accepted:\n%s", bad)
		}
	}
}

// stepRound advances r by one fixed step, pressing when the marker is well inside the zone, as a player who always hits would.
func stepRound(r *round) {
	if r.Started && r.InZone() && insideBy(r, r.Speed*frame.Seconds()) {
		r.Press()
	}
	r.Step(frame)
}

// insideBy reports whether the marker is inside the zone with margin to spare on both sides.
func insideBy(r *round, margin float64) bool {
	d := r.Marker - r.ZoneCenter
	if d < 0 {
		d = -d
	}
	return d+margin <= r.ZoneWidth/2
}

func TestRoundIsDeterministicFromItsSeed(t *testing.T) {
	cfg := mustRoundConfig()
	if at, runA, runB, ok := random.CheckSteps(int(cfg.Length/frame)+60, func() func(int) roundState {
		r := newRound(cfg, 42)
		r.Press()
		return func(int) roundState {
			stepRound(r)
			return r.roundState
		}
	}, func(a, b roundState) bool { return a == b }); !ok {
		t.Fatalf("simulation diverged at step %d:\nrun A: %#v\nrun B: %#v", at, runA, runB)
	}

	a, b := newRound(cfg, 1), newRound(cfg, 2)
	if a.ZoneCenter == b.ZoneCenter {
		t.Errorf("seeds 1 and 2 place the first zone at the same %v", a.ZoneCenter)
	}
}

func TestRoundScoresHitsWithACombo(t *testing.T) {
	cfg := mustRoundConfig()
	r := newRound(cfg, 7)
	if got := r.Press(); got != pressStarted {
		t.Fatalf("the first press = %v, want pressStarted", got)
	}
	r.Marker = r.ZoneCenter
	if got := r.Press(); got != pressHit || r.Score != cfg.HitPoints || r.Combo != 1 {
		t.Fatalf("a press in the zone = %v with score %d combo %d, want a hit for %d", got, r.Score, r.Combo, cfg.HitPoints)
	}
	if !(r.Speed > cfg.StartSpeed) || !(r.ZoneWidth < cfg.StartZone) {
		t.Errorf("a hit left speed %v and zone %v", r.Speed, r.ZoneWidth)
	}
	r.Marker = r.ZoneCenter
	r.Press()
	if want := cfg.HitPoints * 3; r.Score != want {
		t.Errorf("score after a second hit in a row = %d, want %d", r.Score, want)
	}
	r.Marker = r.ZoneCenter + r.ZoneWidth
	if r.Marker > 1 {
		r.Marker = r.ZoneCenter - r.ZoneWidth
	}
	if got := r.Press(); got != pressMiss || r.Combo != 0 {
		t.Errorf("a press outside the zone = %v with combo %d, want a miss that breaks the combo", got, r.Combo)
	}
}

func TestRoundEndsAfterItsLength(t *testing.T) {
	cfg := mustRoundConfig()
	r := newRound(cfg, 3)
	r.Step(10 * time.Second)
	if r.Elapsed != 0 || r.Over {
		t.Fatalf("the clock ran before the first press: %+v", r.roundState)
	}
	r.Press()
	steps := 0
	for !r.Over && steps < 10000 {
		r.Step(frame)
		steps++
	}
	// A whole number of fixed steps covers the length, so the round ends on the first step that reaches it.
	if want := int((cfg.Length + frame - 1) / frame); steps != want || r.Remaining() != 0 {
		t.Fatalf("the round ended after %d steps with %v left, want %d steps and none", steps, r.Remaining(), want)
	}
	marker := r.Marker
	r.Step(time.Second)
	if r.Press() != pressIgnored || r.Marker != marker {
		t.Error("an ended round still moved or took a press")
	}
}

func TestMarkerStaysOnTheTrack(t *testing.T) {
	r := newRound(mustRoundConfig(), 9)
	for range 1000 {
		r.Step(37 * time.Millisecond)
		if !(r.Marker >= 0) || !(r.Marker <= 1) {
			t.Fatalf("marker left the track: %v", r.Marker)
		}
	}
}

func TestParseLaunch(t *testing.T) {
	l := parseLaunch([]string{"-serve", ":9000", "-data", "srv"})
	if l.Serve != ":9000" || l.Data != "srv" || l.Server != defaultServer {
		t.Errorf("parseLaunch = %+v", l)
	}
	if l := parseLaunch([]string{"-test.run", "x"}); l != (Launch{Data: defaultDataDir, Server: defaultServer}) {
		t.Errorf("a test binary's flags gave %+v", l)
	}
	if l := (Launch{Server: defaultServer}).withLink("https://play.example.com/?server=https%3A%2F%2Fscores.example.com"); l.Server != "https://scores.example.com" {
		t.Errorf("withLink server = %q", l.Server)
	}
}

func TestCanvasDrawsTheTrack(t *testing.T) {
	app, _ := startGame(t, defaultServer)
	app.Find("id:hint")
	rects := 0
	for _, op := range app.Find("game-canvas").Ops {
		if op.Kind == core.DrawRect {
			rects++
		}
	}
	if rects < 4 {
		t.Fatalf("the canvas drew %d rectangles, want the background, track, zone and marker", rects)
	}
}

func TestStringTablesMatch(t *testing.T) {
	en, _ := uiStrings.StringTable("en")
	zh, _ := uiStrings.StringTable("zh")
	if en == nil || zh == nil {
		t.Fatal("missing a string table")
	}
	for key := range en.Strings {
		if _, ok := zh.Strings[key]; !ok {
			t.Errorf("zh has no %s", key)
		}
	}
	if got := uiStrings.T("zh", "board.you"); strings.TrimSpace(got) == "" || got == "board.you" {
		t.Errorf("zh board.you = %q", got)
	}
}
