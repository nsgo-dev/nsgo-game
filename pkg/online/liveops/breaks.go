package liveops

import (
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
)

// BreakBridge is the subset of hostbridge.Bridge that Portal and Ads compose with, so an ad break holds the game's pause and audio, and a portal follows loading and gameplay events, through the #1486 host contract rather than duplicating it. *hostbridge.Bridge satisfies BreakBridge directly.
type BreakBridge interface {
	HoldPause() func()
	SuspendAudio() func()
	OnEvent(fn func(event string)) func()
}

// BreakHooks owns game-side state that must be suspended while an ad covers the game, for Portal's breaks and Ads' shows alike. Before an ad they call Pause, Mute and ResetInput, in that order; after it, whether it was watched, skipped, failed or timed out, Unmute and Resume. A nil hook is skipped.
type BreakHooks struct {
	Pause      func()
	Resume     func()
	Mute       func()
	Unmute     func()
	ResetInput func()
}

// composeBreakHooks returns hooks that hold bridge's pause and audio and reset actions around hooks' own calls. NewPortal and NewAds both build their hooks with it, so a web portal break and a mini-game ad suspend the game the same way (#1766, #1739). The holds are released by the next Unmute and Resume, which is sound because each owner runs one break at a time.
func composeBreakHooks(bridge BreakBridge, actions *input.Actions, hooks BreakHooks) BreakHooks {
	var (
		mu           sync.Mutex
		pauseRelease func()
		muteRelease  func()
	)
	return BreakHooks{
		Pause: func() {
			if bridge != nil {
				rel := bridge.HoldPause()
				mu.Lock()
				pauseRelease = rel
				mu.Unlock()
			}
			if hooks.Pause != nil {
				hooks.Pause()
			}
		},
		Mute: func() {
			if bridge != nil {
				rel := bridge.SuspendAudio()
				mu.Lock()
				muteRelease = rel
				mu.Unlock()
			}
			if hooks.Mute != nil {
				hooks.Mute()
			}
		},
		ResetInput: func() {
			if actions != nil {
				actions.Reset()
			}
			if hooks.ResetInput != nil {
				hooks.ResetInput()
			}
		},
		Unmute: func() {
			if hooks.Unmute != nil {
				hooks.Unmute()
			}
			mu.Lock()
			rel := muteRelease
			muteRelease = nil
			mu.Unlock()
			if rel != nil {
				rel()
			}
		},
		Resume: func() {
			if hooks.Resume != nil {
				hooks.Resume()
			}
			mu.Lock()
			rel := pauseRelease
			pauseRelease = nil
			mu.Unlock()
			if rel != nil {
				rel()
			}
		},
	}
}

// suspend runs the before-break hooks and returns the function that runs the after-break hooks, once however often it is called.
func (h BreakHooks) suspend() func() {
	if h.Pause != nil {
		h.Pause()
	}
	if h.Mute != nil {
		h.Mute()
	}
	if h.ResetInput != nil {
		h.ResetInput()
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			if h.Unmute != nil {
				h.Unmute()
			}
			if h.Resume != nil {
				h.Resume()
			}
		})
	}
}
