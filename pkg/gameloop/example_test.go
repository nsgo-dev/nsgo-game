package gameloop_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo/core"
)

// Loop runs fixed updates on display frames. Here a root scope with a manual clock stands in for the app, and each RunFrame is one display frame 1/60 s after the last. The first frame starts the loop's clock, so the 59 frame intervals that follow give 29 updates at 30 Hz while every frame draws.
func ExampleLoop() {
	clock := core.NewManualClock(time.Unix(0, 0))
	frameWanted := false
	root := core.NewRoot(core.RootOptions{Clock: clock, RequestFrame: func() { frameWanted = true }})
	defer root.Dispose()

	updates, draws := 0, 0
	loop := &gameloop.Loop{
		Rate:   30,
		Update: func(dt time.Duration) { updates++ },
		Draw:   func(alpha float64) { draws++ },
	}
	stop := loop.Run(root)
	defer stop()

	for range 60 {
		clock.Advance(time.Second / 60)
		if frameWanted {
			frameWanted = false
			root.RunFrame()
		}
	}
	fmt.Println("updates:", updates, "draws:", draws)
	// Output:
	// updates: 29 draws: 60
}

// SetPaused stops updates while frames keep drawing, and Step queues single updates while paused, as a debugger's frame advance does.
func ExampleLoop_Step() {
	clock := core.NewManualClock(time.Unix(0, 0))
	frameWanted := false
	root := core.NewRoot(core.RootOptions{Clock: clock, RequestFrame: func() { frameWanted = true }})
	defer root.Dispose()

	updates := 0
	loop := &gameloop.Loop{Update: func(time.Duration) { updates++ }, Draw: func(float64) {}}
	defer loop.Run(root)()
	frame := func() {
		clock.Advance(time.Second / 60)
		if frameWanted {
			frameWanted = false
			root.RunFrame()
		}
	}

	loop.SetPaused(true)
	for range 10 {
		frame()
	}
	fmt.Println("paused:", updates)
	loop.Step(3)
	frame()
	fmt.Println("after Step(3):", updates)
	// Output:
	// paused: 0
	// after Step(3): 3
}

// PausedUpdate runs on display time while Paused and RealUpdate runs on display time regardless of pause or TimeScale, without changing Loop.Steps.
func ExampleLoop_processModes() {
	clock := core.NewManualClock(time.Unix(0, 0))
	frameWanted := false
	root := core.NewRoot(core.RootOptions{Clock: clock, RequestFrame: func() { frameWanted = true }})
	defer root.Dispose()

	var gameSteps, pausedSteps, realSteps int
	loop := &gameloop.Loop{
		Rate:         60,
		TimeScale:    0.5,
		Update:       func(time.Duration) { gameSteps++ },
		PausedUpdate: func(time.Duration) { pausedSteps++ },
		RealUpdate:   func(time.Duration) { realSteps++ },
	}
	defer loop.Run(root)()
	advance := func(frames int) {
		for range frames {
			clock.Advance(time.Second / 60)
			if frameWanted {
				frameWanted = false
				root.RunFrame()
			}
		}
	}

	// 20 frames at 0.5x give 10 game steps and 20 real steps.
	advance(20)
	fmt.Println("scaled:", gameSteps, pausedSteps, realSteps, "loop.Steps:", loop.Steps())

	loop.SetPaused(true)
	advance(10)
	fmt.Println("paused:", gameSteps, pausedSteps, realSteps, "loop.Steps:", loop.Steps())
	// Output:
	// scaled: 10 0 20 loop.Steps: 10
	// paused: 10 10 30 loop.Steps: 10
}
