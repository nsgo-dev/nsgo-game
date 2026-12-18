package achievements_test

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/achievements"
	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gameservices"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestEpicCatalogV3RoundTrip(t *testing.T) {
	data, err := os.ReadFile("testdata/achievements_v3.yaml")
	if err != nil {
		t.Fatal(err)
	}
	set, err := achievements.Parse(data)
	if err != nil {
		t.Fatalf("Parse v3: %v", err)
	}
	if set.Version != 3 {
		t.Fatalf("Version = %d, want 3", set.Version)
	}
	first, ok := set.Lookup("first-match")
	if !ok || first.Platforms.ID(achievements.Epic) != "EPIC_FIRST_MATCH" || first.Platforms.Epic.Stat != "" {
		t.Fatalf("first-match = %+v", first)
	}
	gems, ok := set.Lookup("gem-collector")
	if !ok || gems.Platforms.Epic.Achievement != "EPIC_GEMS" || gems.Platforms.Epic.Stat != "gems_cleared" {
		t.Fatalf("gem-collector = %+v", gems)
	}
	out, err := achievements.Encode(set)
	if err != nil {
		t.Fatalf("Encode v3: %v", err)
	}
	if !bytes.Equal(out, data) {
		t.Fatalf("v3 round-trip mismatch:\ngot:\n%s\nwant:\n%s", out, data)
	}
	if !achievements.Epic.Valid() {
		t.Fatal("achievements.Epic.Valid() = false")
	}
}

func TestEOSReporterUnlockStatStepsAndSignIn(t *testing.T) {
	src := `version: 3
achievements:
  - id: first-win
    platforms:
      epic: EPIC_FIRST_WIN
  - id: gem-hunter
    steps: 100
    platforms:
      epic:
        achievement: EPIC_GEMS
        stat: gems_stat
  - id: pct-only
    steps: 50
    platforms:
      epic: EPIC_PCT
`
	set, err := achievements.Parse([]byte(src))
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := achievements.NewTracker(set)
	if err != nil {
		t.Fatal(err)
	}
	// Record offline progress before SignIn.
	if err := tracker.Add("gem-hunter", 40); err != nil {
		t.Fatal(err)
	}

	fd := eos.NewFakeDriver()
	fd.Player = eos.Player{ProductUserID: "puid-ach-1", DisplayName: "Hero"}
	cfg := eos.Config{
		ProductID:    "prod",
		SandboxID:    "sand",
		DeploymentID: "dep",
		ExchangeCode: "code-1",
	}

	var (
		platform     *eos.Platform
		signedPlayer gameservices.Player
		signInErr    error
		signInDone   bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var openErr error
		platform, openErr = eos.Open(cx, cfg, eos.WithDriver(fd))
		if openErr != nil {
			t.Fatal(openErr)
		}
		if svc := achievements.ServiceFor(core.OSWindows); svc != achievements.Epic {
			t.Errorf("ServiceFor(OSWindows) = %q, want %q", svc, achievements.Epic)
		}
		if svc := achievements.ServiceFor(core.OSLinux); svc != achievements.Epic {
			t.Errorf("ServiceFor(OSLinux) = %q, want %q", svc, achievements.Epic)
		}
		if svc := achievements.ServiceFor(core.OSMacOS); svc != achievements.Epic {
			t.Errorf("ServiceFor(OSMacOS) = %q, want %q", svc, achievements.Epic)
		}
		if svc := achievements.ServiceFor(core.OSIOS); svc != achievements.GameCenter {
			t.Errorf("ServiceFor(OSIOS) = %q, want GameCenter", svc)
		}
		achievements.SignIn(cx, tracker, func(p gameservices.Player, err error) {
			signedPlayer, signInErr, signInDone = p, err, true
		})
		return core.View{}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))

	// Pump frames so EOS login completes and flushes pending offline progress (40 steps).
	for i := 0; i < 4; i++ {
		app.Advance(16)
		app.Advance(0)
	}
	if !signInDone || signInErr != nil || !signedPlayer.Authenticated || signedPlayer.ID != "puid-ach-1" {
		t.Fatalf("SignIn done=%v err=%v player=%+v", signInDone, signInErr, signedPlayer)
	}
	if fd.StatTotal("gems_stat") != 40 {
		t.Fatalf("after offline flush StatTotal(gems_stat) = %d, want 40", fd.StatTotal("gems_stat"))
	}
	if len(fd.Unlocks()) != 0 {
		t.Fatalf("unexpected unlocks before completion: %v", fd.Unlocks())
	}

	// Unlock one-shot achievement, advance pct-only halfway, and finish gem-hunter (+60 delta).
	if err := tracker.Unlock("first-win"); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Add("pct-only", 25); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Add("gem-hunter", 60); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 4; i++ {
		app.Advance(16)
		app.Advance(0)
	}

	if fd.StatTotal("gems_stat") != 100 {
		t.Fatalf("StatTotal(gems_stat) = %d, want 100", fd.StatTotal("gems_stat"))
	}
	unlocks := fd.Unlocks()
	if len(unlocks) != 2 {
		t.Fatalf("unlocks = %v, want 2 (EPIC_FIRST_WIN, EPIC_GEMS)", unlocks)
	}
	if reports := fd.ProgressReports(); len(reports) != 1 || reports[0].ID != "EPIC_PCT" || reports[0].Percent != 50 {
		t.Fatalf("progress reports = %+v", reports)
	}
	if pending := tracker.Pending(achievements.Epic); len(pending) != 0 {
		t.Fatalf("pending = %v, want empty", pending)
	}

	// Progress document with reported.epic round-trips cleanly.
	progBytes, err := achievements.EncodeProgress(tracker.Progress())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := achievements.ParseProgress(progBytes); err != nil {
		t.Fatalf("ParseProgress with epic: %v", err)
	}

	// Closing the EOS platform disconnects the tracker cleanly.
	if err := platform.Close(); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Unlock("pct-only"); err != nil {
		t.Fatal(err)
	}
	app.Advance(16)
	app.Advance(0)
	if len(fd.Unlocks()) != 2 {
		t.Fatalf("unlock reached closed EOS platform: %v", fd.Unlocks())
	}
}

func TestEOSReporterErrorStaysPendingForRetry(t *testing.T) {
	set, err := achievements.Parse([]byte("version: 3\nachievements:\n  - id: win\n    platforms:\n      epic: EPIC_WIN\n"))
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := achievements.NewTracker(set)
	if err != nil {
		t.Fatal(err)
	}

	fd := eos.NewFakeDriver()
	fd.UnlockErr = errors.New("temporary network failure")
	cfg := eos.Config{ProductID: "p", SandboxID: "s", DeploymentID: "d", ExchangeCode: "x"}

	var gotErr error
	tracker.OnError(func(_ achievements.Definition, err error) {
		gotErr = err
	})

	var platform *eos.Platform
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var openErr error
		platform, openErr = eos.Open(cx, cfg, eos.WithDriver(fd))
		if openErr != nil {
			t.Fatal(openErr)
		}
		platform.Login(nil)
		if err := tracker.Connect(achievements.Epic, achievements.EOS(cx, platform)); err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})
	// Complete login.
	app.Advance(16)
	app.Advance(0)

	if err := tracker.Unlock("win"); err != nil {
		t.Fatal(err)
	}
	app.Advance(16)
	app.Advance(0)
	if gotErr == nil {
		t.Fatal("expected error callback on failed unlock")
	}
	if pending := tracker.Pending(achievements.Epic); len(pending) != 1 || pending[0] != "win" {
		t.Fatalf("pending after failure = %v", pending)
	}

	// Clear error and Flush; retry must succeed.
	fd.UnlockErr = nil
	tracker.Flush()
	app.Advance(16)
	app.Advance(0)
	if pending := tracker.Pending(achievements.Epic); len(pending) != 0 {
		t.Fatalf("pending after retry = %v", pending)
	}
}

func TestEOSSignInDropsCallbackAfterChildScopeDisposed(t *testing.T) {
	set, err := achievements.Parse([]byte("version: 3\nachievements:\n  - id: win\n    platforms:\n      epic: EPIC_WIN\n"))
	if err != nil {
		t.Fatal(err)
	}
	tracker, err := achievements.NewTracker(set)
	if err != nil {
		t.Fatal(err)
	}

	fd := eos.NewFakeDriver()
	cfg := eos.Config{ProductID: "p", SandboxID: "s", DeploymentID: "d", ExchangeCode: "x"}

	var (
		showChild *core.Signal[bool]
		signInRan bool
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		if _, err := eos.Open(cx, cfg, eos.WithDriver(fd)); err != nil {
			t.Fatal(err)
		}
		showChild = core.NewSignal(cx, true)
		return core.Show{
			When: showChild.Get,
			Then: func(child *core.Scope) core.Node {
				achievements.SignIn(child, tracker, func(gameservices.Player, error) {
					signInRan = true
				})
				return core.View{}
			},
		}
	}, nsgotest.Environment(core.Environment{OS: core.OSWindows}))

	// Dispose child scope before EOS Login completes.
	showChild.Set(false)
	app.Advance(0)

	// Now let EOS tick and finish Login on the still-alive root platform.
	app.Advance(16)
	app.Advance(0)
	if signInRan {
		t.Fatal("SignIn callback ran after its child scope was disposed")
	}
	if err := tracker.Unlock("win"); err != nil {
		t.Fatal(err)
	}
	app.Advance(16)
	app.Advance(0)
	if len(fd.Unlocks()) != 0 {
		t.Fatalf("tracker remained connected after disposed SignIn scope: unlocks=%v", fd.Unlocks())
	}
}
