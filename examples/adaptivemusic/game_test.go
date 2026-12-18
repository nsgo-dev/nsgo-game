package main

import (
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

func TestAdaptiveMusicSceneSwitchesExploreAndCombatOnBar(t *testing.T) {
	var ctrl *Controller
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var node core.Node
		// Use default asset: URIs in headless nsgotest so AudioDurations controls clip lengths deterministically.
		ctrl, node = newViewWithOptions(cx, sound.InteractiveOptions{})
		return node
	}, nsgotest.Environment(core.Environment{Audio: true, AudioSchedule: true}), func(a *nsgotest.App) {
		a.AudioDurations = map[string]time.Duration{
			"asset:music/explore.wav":      2 * time.Second,
			"asset:music/combat_drums.wav": 2 * time.Second,
			"asset:music/combat_lead.wav":  2 * time.Second,
			"asset:music/sting.wav":        1 * time.Second,
		}
	})

	if ctrl.Music.CurrentClip() != "explore" {
		t.Fatalf("initial clip = %q, want explore", ctrl.Music.CurrentClip())
	}

	// Advance 1 beat (500ms) and trigger combat switch.
	app.Advance(500 * time.Millisecond)
	ctrl.EnterCombat()
	app.Settle()

	if ctrl.Music.CurrentClip() != "explore" || ctrl.Music.PendingClip() != "combat" {
		t.Fatalf("queued combat: current=%q pending=%q", ctrl.Music.CurrentClip(), ctrl.Music.PendingClip())
	}

	// Reach bar 1 (1.5s more): stinger plays once.
	app.Advance(1500 * time.Millisecond)
	if ctrl.Music.CurrentClip() != "sting" {
		t.Fatalf("at bar 1: current=%q, want sting", ctrl.Music.CurrentClip())
	}

	// After 1s stinger finishes: combat plays with both stems started on the same sample time.
	app.Advance(1000 * time.Millisecond)
	if ctrl.Music.CurrentClip() != "combat" {
		t.Fatalf("after sting: current=%q, want combat", ctrl.Music.CurrentClip())
	}

	// Toggle lead stem off and verify smooth fade to 0.
	ctrl.ToggleLeadStem()
	app.Advance(450 * time.Millisecond)
	if v := ctrl.Music.StemVolume("combat", 1); v != 0 {
		t.Fatalf("lead stem after fade = %v, want 0", v)
	}

	// Switch back to explore at next bar.
	ctrl.EnterExplore()
	app.Advance(2 * time.Second)
	if ctrl.Music.CurrentClip() != "explore" {
		t.Fatalf("after returning to explore: current=%q, want explore", ctrl.Music.CurrentClip())
	}
}
