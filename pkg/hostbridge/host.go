// Package hostbridge is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package hostbridge connects a game's loop and mixer to an embedding page.
package hostbridge

import (
	"reflect"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
)

// Host event names. The embedding page sends EventPause, EventResume, EventMute and EventUnmute; the game posts the others.
const (
	// EventPause asks the game to pause its loop.
	EventPause = "pause"
	// EventResume ends a host pause; the loop resumes unless the game itself is paused.
	EventResume = "resume"
	// EventMute asks the game to suspend its mixer.
	EventMute = "mute"
	// EventUnmute resumes a mixer suspended by EventMute.
	EventUnmute = "unmute"
	// EventLoadingProgress carries {"loaded": n, "total": n} bytes or items.
	EventLoadingProgress = "loadingProgress"
	// EventLoaded reports that loading finished.
	EventLoaded = "loaded"
	// EventGameplayStart reports that the player is in gameplay.
	EventGameplayStart = "gameplayStart"
	// EventGameplayStop reports that gameplay stopped, such as at a menu or game over.
	EventGameplayStop = "gameplayStop"
)

type eventSubscriber struct {
	id uint64
	fn func(string)
}

// Bridge exposes the host embedding contract.
type Bridge struct {
	cx    *core.Scope
	loop  *gameloop.Loop
	mixer *sound.Mixer

	mu          sync.Mutex
	detached    bool
	pauseGen    uint64
	muteGen     uint64
	hostPause   func()
	hostMute    func()
	nextSubID   uint64
	subscribers []eventSubscriber
}

// Attach listens for the stable pause and mute events sent by an embedding host.
func Attach(cx *core.Scope, loop *gameloop.Loop, mixer *sound.Mixer) *Bridge {
	b := &Bridge{cx: cx, loop: loop, mixer: mixer}
	if cx == nil {
		return b
	}
	cx.OnHostEvent(EventPause, func(any) {
		b.mu.Lock()
		if b.detached || b.hostPause != nil {
			b.mu.Unlock()
			return
		}
		gen := b.pauseGen
		b.mu.Unlock()
		rel := b.HoldPause()
		b.mu.Lock()
		if !b.detached && b.hostPause == nil && b.pauseGen == gen {
			b.hostPause = rel
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		rel()
	})
	cx.OnHostEvent(EventResume, func(any) {
		b.mu.Lock()
		b.pauseGen++
		rel := b.hostPause
		b.hostPause = nil
		b.mu.Unlock()
		if rel != nil {
			rel()
		}
	})
	cx.OnHostEvent(EventMute, func(any) {
		b.mu.Lock()
		if b.detached || b.hostMute != nil {
			b.mu.Unlock()
			return
		}
		gen := b.muteGen
		b.mu.Unlock()
		rel := b.SuspendAudio()
		b.mu.Lock()
		if !b.detached && b.hostMute == nil && b.muteGen == gen {
			b.hostMute = rel
			b.mu.Unlock()
			return
		}
		b.mu.Unlock()
		rel()
	})
	cx.OnHostEvent(EventUnmute, func(any) {
		b.mu.Lock()
		b.muteGen++
		rel := b.hostMute
		b.hostMute = nil
		b.mu.Unlock()
		if rel != nil {
			rel()
		}
	})
	cx.Cleanup(func() {
		b.mu.Lock()
		b.detached = true
		b.pauseGen++
		b.muteGen++
		pauseRel := b.hostPause
		b.hostPause = nil
		muteRel := b.hostMute
		b.hostMute = nil
		b.mu.Unlock()
		if pauseRel != nil {
			pauseRel()
		}
		if muteRel != nil {
			muteRel()
		}
	})
	return b
}

// HoldPause acquires a pause hold on the bridge's loop and returns an idempotent release function.
//
// Multiple concurrent holds (such as an embedding host pause, a portal ad break, and the game's own pause menu via gameloop.Loop.SetPaused) compose through gameloop.Loop.HoldPause: the loop stays paused until every hold is released and the game itself is not paused.
func (b *Bridge) HoldPause() func() {
	if b == nil || b.loop == nil {
		return func() {}
	}
	return b.loop.HoldPause()
}

// SuspendAudio acquires a suspension hold on the bridge's mixer and returns an idempotent release function. Multiple concurrent holds (such as an embedding host mute, a portal muteAudio setting, and an ad break) compose through sound.Mixer.Suspend.
func (b *Bridge) SuspendAudio() func() {
	if b == nil || b.mixer == nil {
		return func() {}
	}
	release := b.mixer.Suspend()
	var once sync.Once
	return func() {
		once.Do(release)
	}
}

// OnEvent registers fn to be notified whenever Loaded, GameplayStarted, or GameplayStopped runs (receiving EventLoaded, EventGameplayStart, or EventGameplayStop), and returns an idempotent unsubscribe function.
func (b *Bridge) OnEvent(fn func(event string)) func() {
	if b == nil || fn == nil {
		return func() {}
	}
	b.mu.Lock()
	b.nextSubID++
	id := b.nextSubID
	b.subscribers = append(b.subscribers, eventSubscriber{id: id, fn: fn})
	b.mu.Unlock()
	return func() {
		b.mu.Lock()
		for i, sub := range b.subscribers {
			if sub.id == id {
				b.subscribers = append(b.subscribers[:i], b.subscribers[i+1:]...)
				break
			}
		}
		b.mu.Unlock()
	}
}

func (b *Bridge) notify(event string) {
	if b == nil {
		return
	}
	b.mu.Lock()
	if len(b.subscribers) == 0 {
		b.mu.Unlock()
		return
	}
	cbs := make([]func(string), len(b.subscribers))
	for i, sub := range b.subscribers {
		cbs[i] = sub.fn
	}
	b.mu.Unlock()
	for _, fn := range cbs {
		fn(event)
	}
}

// LoadingGroup is what WatchGroup follows. *assets.Group is one; a game that loads its files without pkg/assets can pass its own, whose methods read signals so the bridge hears of each change.
type LoadingGroup interface {
	// Loaded and Total are how many of the group's items have loaded, and how many it has.
	Loaded() int
	Total() int
	// Done reports whether every item loaded.
	Done() bool
}

// WatchGroup reports g's loading progress to the host and posts EventLoaded once g finishes.
//
// It posts EventLoadingProgress whenever the group's loaded or total count changes, including the counts it starts with, and follows the group until the bridge's owner is disposed. Call it once with the first group the game loads, so a page's loader can show the game's asset loading after the module download. It does nothing without a scope or with a nil group; without an embedding host the posts are dropped.
func (b *Bridge) WatchGroup(g LoadingGroup) {
	if b == nil || b.cx == nil || g == nil {
		return
	}
	// A nil *assets.Group in the interface is not a nil interface.
	if v := reflect.ValueOf(g); v.Kind() == reflect.Pointer && v.IsNil() {
		return
	}
	var (
		lastLoaded, lastTotal int
		loadedReported        bool
	)
	b.cx.Effect(func() {
		loaded, total := g.Loaded(), g.Total()
		done := g.Done()
		if loaded == lastLoaded && total == lastTotal && !(done && !loadedReported) {
			return
		}
		lastLoaded, lastTotal = loaded, total
		b.LoadingProgress(int64(loaded), int64(total))
		if done && !loadedReported {
			loadedReported = true
			b.Loaded()
		}
	})
}

// LoadingProgress reports loading progress to the host.
func (b *Bridge) LoadingProgress(loaded, total int64) {
	if b != nil && b.cx != nil {
		b.cx.PostHost(EventLoadingProgress, map[string]int64{"loaded": loaded, "total": total})
	}
}

// Loaded reports that loading finished.
func (b *Bridge) Loaded() {
	if b != nil && b.cx != nil {
		b.cx.PostHost(EventLoaded, nil)
	}
	b.notify(EventLoaded)
}

// GameplayStarted reports gameplay start to the host.
func (b *Bridge) GameplayStarted() {
	if b != nil && b.cx != nil {
		b.cx.PostHost(EventGameplayStart, nil)
	}
	b.notify(EventGameplayStart)
}

// GameplayStopped reports gameplay stop to the host.
func (b *Bridge) GameplayStopped() {
	if b != nil && b.cx != nil {
		b.cx.PostHost(EventGameplayStop, nil)
	}
	b.notify(EventGameplayStop)
}
