package cues_test

import (
	"bytes"
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cues"
)

// combat maps a one-shot hit cue and a looping burning cue to their presentation handlers.
const combat = `version: 1
cues:
  - tag: cue.hit.fire
    once: true
    sound:
      file: sfx/hit.ogg
    shake:
      amplitude: 0.5
      duration: 100ms
  - tag: cue.status.burning
    whileActive: true
    particles:
      file: fx/burning.yaml
    animation: burning
`

// printHooks prints each handler call instead of spawning particles or playing sounds.
func printHooks() cues.Hooks {
	return cues.Hooks{
		Particles: func(p cues.Particles, e cues.Event) { fmt.Println("particles", p.File, e.Target) },
		Sound:     func(s cues.Sound, e cues.Event) { fmt.Println("sound", s.File, e.Target) },
		Shake:     func(s cues.Shake, e cues.Event) { fmt.Println("shake", s.Amplitude, time.Duration(s.Duration)) },
		Animation: func(a string, e cues.Event) { fmt.Println("animation", a, e.Target) },
		Stop:      func(c cues.Cue, e cues.Event) { fmt.Println("stop", c.Tag, e.Target) },
	}
}

// Parse reads a cue set and Encode writes it back in a form Parse reads to the same bytes again.
func ExampleParse() {
	set, err := cues.Parse([]byte(combat))
	if err != nil {
		fmt.Println(err)
		return
	}
	first, _ := cues.Encode(set)
	again, _ := cues.Parse(first)
	second, _ := cues.Encode(again)
	fmt.Println(len(set.Cues), set.Cues[0].Tag, set.Cues[1].WhileActive)
	fmt.Println("stable:", bytes.Equal(first, second))
	_, err = cues.Parse([]byte("version: 2\ncues: []\n"))
	fmt.Println("version 2 refused:", err != nil)
	// Output:
	// 2 cue.hit.fire true
	// stable: true
	// version 2 refused: true
}

// A Player fires a one-shot cue once per tag, target, instance and step, so a replayed event does nothing, and starts a while-active cue only once until it is removed.
func ExamplePlayer_Dispatch() {
	set, _ := cues.Parse([]byte(combat))
	p, err := cues.NewPlayer(set, printHooks())
	if err != nil {
		fmt.Println(err)
		return
	}
	hit := cues.Event{Tag: "cue.hit.fire", Target: "hero", Instance: "cast-1", Kind: cues.EventExecuted, Step: 1}
	p.Dispatch(hit)
	p.Dispatch(hit)
	burning := cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventAdded, Step: 2}
	p.Dispatch(burning)
	p.Dispatch(burning)
	p.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventRemoved, Step: 3})
	// Output:
	// sound sfx/hit.ogg hero
	// shake 0.5 100ms
	// particles fx/burning.yaml hero
	// animation burning hero
	// stop cue.status.burning hero
}

// After a rollback, Reconcile stops the cues the present state no longer holds and starts the new ones, leaving the rest playing.
func ExamplePlayer_Reconcile() {
	set, _ := cues.Parse([]byte(combat))
	p, _ := cues.NewPlayer(set, printHooks())
	p.Dispatch(cues.Event{Tag: "cue.status.burning", Target: "hero", Kind: cues.EventAdded, Step: 5})
	fmt.Println("rollback")
	p.Reconcile([]cues.Active{{Tag: "cue.status.burning", Target: "goblin"}}, 9)
	// Output:
	// particles fx/burning.yaml hero
	// animation burning hero
	// rollback
	// stop cue.status.burning hero
	// particles fx/burning.yaml goblin
	// animation burning goblin
}
