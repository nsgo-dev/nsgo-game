package gameui

import (
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// QuitGuardOptions connects a game's unsaved progress to desktop close and quit requests.
type QuitGuardOptions struct {
	// Guard decides which requests may proceed and when to try saving.
	Guard save.QuitGuard
	// Ask presents a confirmation and calls answer on the scope's goroutine.
	// Passing true allows the request. When Ask is nil the request is canceled.
	Ask func(answer func(quit bool))
	// Pause receives true while a confirmation is open and false when it is answered.
	Pause func(bool)
	// Report receives an error from an attempted save.
	Report func(error)
}

// GuardQuit registers handlers for application quit and for the window that owns cx.
// Ordinary requests wait for confirmation when the guard asks. Forced requests
// proceed after any best-effort save. The handlers live as long as the scope.
func GuardQuit(cx *core.Scope, opts QuitGuardOptions) {
	type question struct{ reply func(bool) }
	var pending *question
	finish := func(q *question, quit bool) {
		if pending != q {
			return
		}
		pending = nil
		if opts.Pause != nil {
			opts.Pause(false)
		}
		q.reply(quit)
	}
	ask := func(reply func(bool)) {
		q := &question{reply: reply}
		pending = q
		if opts.Pause != nil {
			opts.Pause(true)
		}
		opts.Ask(func(quit bool) { finish(q, quit) })
	}
	allow := func(forced bool) bool {
		switch opts.Guard.Decide(forced) {
		case save.QuitAsk:
			return false
		case save.QuitSave, save.QuitSaveAndAllow:
			err := opts.Guard.Save()
			if err != nil && opts.Report != nil {
				opts.Report(err)
			}
			return err == nil || forced
		default:
			return true
		}
	}
	if w := desktop.CurrentWindow(cx); w != nil {
		w.OnClosing(cx, func(c *desktop.WindowClosing) {
			if pending == nil && allow(false) {
				return
			}
			c.Cancel()
			if pending == nil && opts.Ask != nil {
				ask(func(quit bool) {
					if quit {
						cx.Post(w.Close)
					}
				})
			}
		})
	}
	desktop.OnQuitRequest(cx, func(q *desktop.QuitRequest) {
		if q.Forced() {
			if pending != nil {
				finish(pending, false)
			}
			allow(true)
			return
		}
		if pending != nil {
			q.Cancel()
			return
		}
		if allow(false) {
			return
		}
		if opts.Ask == nil {
			q.Cancel()
			return
		}
		ask(q.Defer())
	})
	cx.Cleanup(func() {
		if pending != nil {
			finish(pending, false)
		}
	})
}
