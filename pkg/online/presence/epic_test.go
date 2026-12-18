package presence_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo-game/pkg/online/presence"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestEpicPresenceRichTextJoinInfoAndManagerFanout(t *testing.T) {
	fd := eos.NewFakeDriver()
	cfg := eos.Config{
		ProductID:    "prod",
		SandboxID:    "sand",
		DeploymentID: "dep",
		ExchangeCode: "exch-pres",
	}

	var platform *eos.Platform
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		platform, err = eos.Open(cx, cfg, eos.WithDriver(fd))
		if err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})

	var asyncErr error
	epic := presence.NewEpic(presence.EpicConfig{
		OnError: func(err error) { asyncErr = err },
	})
	if epic.Name() != "epic" {
		t.Fatalf("Name = %q, want epic", epic.Name())
	}

	// Before login, Set and Clear return ErrUnavailable (wrapping eos.ErrUnauthenticated).
	if err := epic.Set(context.Background(), presence.Activity{Mode: "Menu"}); !errors.Is(err, presence.ErrUnavailable) || !errors.Is(err, eos.ErrUnauthenticated) {
		t.Fatalf("Set before login = %v", err)
	}

	// Log into EOS.
	platform.Login(nil)
	app.Advance(16)
	app.Advance(0)
	if !platform.SignedIn() {
		t.Fatal("EOS did not sign in")
	}

	mgr := presence.NewManager(presence.ManagerConfig{}, epic)
	if err := mgr.Update(context.Background(), presence.Activity{
		Mode:       "Co-op",
		Level:      "Forest 1-2",
		Details:    "Boss Fight",
		Status:     "Phase 2",
		PartyID:    "squad-7",
		PartySize:  2,
		PartyMax:   4,
		JoinSecret: "lobby:squad-7",
		Custom: map[string]string{
			"difficulty": "hard",
		},
	}); err != nil {
		t.Fatalf("Update: %v", err)
	}
	app.Advance(16)
	app.Advance(0)

	updates := fd.Presences()
	if len(updates) != 1 {
		t.Fatalf("presences = %d, want 1", len(updates))
	}
	got := updates[0]
	if got.RichText != "Boss Fight - Phase 2" {
		t.Errorf("RichText = %q, want %q", got.RichText, "Boss Fight - Phase 2")
	}
	if got.JoinInfo != "lobby:squad-7" {
		t.Errorf("JoinInfo = %q, want %q", got.JoinInfo, "lobby:squad-7")
	}
	if got.Data["level"] != "Forest 1-2" || got.Data["mode"] != "Co-op" || got.Data["party_id"] != "squad-7" ||
		got.Data["party_size"] != "2" || got.Data["party_max"] != "4" || got.Data["difficulty"] != "hard" {
		t.Errorf("Data = %v", got.Data)
	}

	// Clear presence.
	if err := mgr.Clear(context.Background()); err != nil {
		t.Fatalf("Clear: %v", err)
	}
	app.Advance(16)
	app.Advance(0)
	if fd.ClearPresenceCount() != 1 {
		t.Fatalf("ClearPresenceCount = %d, want 1", fd.ClearPresenceCount())
	}

	// Async EOS error reaches EpicConfig.OnError on the engine goroutine.
	fd.PresenceErr = errors.New("eos presence rejected")
	if err := epic.Set(context.Background(), presence.Activity{Status: "Retrying"}); err != nil {
		t.Fatalf("Set with async error: %v", err)
	}
	app.Advance(16)
	app.Advance(0)
	if asyncErr == nil || !strings.Contains(asyncErr.Error(), "eos presence rejected") {
		t.Fatalf("asyncErr = %v", asyncErr)
	}

	// Closing Epic provider must NOT close the shared EOS platform.
	if err := mgr.Close(); err != nil {
		t.Fatalf("mgr.Close: %v", err)
	}
	if platform.Closed() {
		t.Fatal("Epic.Close closed the shared eos.Platform")
	}
	if err := epic.Set(context.Background(), presence.Activity{Status: "AfterClose"}); !errors.Is(err, presence.ErrClosed) {
		t.Fatalf("Set after Close = %v, want ErrClosed", err)
	}
}

func TestEpicPresenceValidationAndUnavailable(t *testing.T) {
	// With no open EOS platform, Set/Clear return ErrUnavailable.
	epic := presence.NewEpic(presence.EpicConfig{})
	if err := epic.Set(context.Background(), presence.Activity{Status: "Playing"}); !errors.Is(err, presence.ErrUnavailable) {
		t.Fatalf("Set without platform = %v, want ErrUnavailable", err)
	}
	if err := epic.Clear(context.Background()); !errors.Is(err, presence.ErrUnavailable) {
		t.Fatalf("Clear without platform = %v, want ErrUnavailable", err)
	}

	// Invalid custom key and too many keys are rejected before hitting the driver.
	if err := epic.Set(context.Background(), presence.Activity{Custom: map[string]string{"": "v"}}); !errors.Is(err, presence.ErrEOSKeyInvalid) {
		t.Fatalf("empty key err = %v, want ErrEOSKeyInvalid", err)
	}
	tooMany := make(map[string]string, presence.EOSMaxDataEntries+1)
	for i := 0; i < presence.EOSMaxDataEntries+1; i++ {
		tooMany[fmt.Sprintf("k%02d", i)] = "v"
	}
	if err := epic.Set(context.Background(), presence.Activity{Custom: tooMany}); !errors.Is(err, presence.ErrEOSTooManyKeys) {
		t.Fatalf("too many keys err = %v, want ErrEOSTooManyKeys", err)
	}
}

func TestEpicPresenceCloseSuppressesPendingOnError(t *testing.T) {
	fd := eos.NewFakeDriver()
	cfg := eos.Config{ProductID: "p", SandboxID: "s", DeploymentID: "d", ExchangeCode: "x"}

	var platform *eos.Platform
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var err error
		platform, err = eos.Open(cx, cfg, eos.WithDriver(fd))
		if err != nil {
			t.Fatal(err)
		}
		return core.View{}
	})
	platform.Login(nil)
	app.Advance(16)
	app.Advance(0)

	onErrorCalled := 0
	epic := presence.NewEpic(presence.EpicConfig{
		Platform: platform,
		OnError:  func(error) { onErrorCalled++ },
	})
	fd.PresenceErr = errors.New("late failure")
	if err := epic.Set(context.Background(), presence.Activity{Status: "InFlight"}); err != nil {
		t.Fatal(err)
	}
	if err := epic.Close(); err != nil {
		t.Fatal(err)
	}
	app.Advance(16)
	app.Advance(0)
	if onErrorCalled != 0 {
		t.Fatalf("OnError called %d times after Close, want 0", onErrorCalled)
	}
}
