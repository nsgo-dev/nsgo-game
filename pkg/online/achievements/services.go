package achievements

import (
	"errors"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo-game/pkg/online/steamworks"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gameservices"
)

// ServiceFor returns the platform game service for os: Steam on desktop
// (macOS, Windows, Linux) when a shared steamworks.Client is open, Epic on
// desktop when a shared eos.Platform is open, otherwise GameCenter on macOS and
// iOS (which includes tvOS), PlayGames on Android, and "" elsewhere.
func ServiceFor(os core.OS) Service {
	switch os {
	case core.OSMacOS, core.OSWindows, core.OSLinux:
		if c := steamworks.Current(); c != nil && !c.Closed() {
			return Steam
		}
		if p := eos.Current(); p != nil && !p.Closed() {
			return Epic
		}
	}
	switch os {
	case core.OSMacOS, core.OSIOS:
		return GameCenter
	case core.OSAndroid:
		return PlayGames
	default:
		return ""
	}
}

// GameServices returns a Reporter that reports through gameservices.ReportAchievement on cx, so its answers arrive on cx's engine goroutine. Answers stop once cx is disposed, so a report still awaiting one when that happens would hold its achievement back for the rest of the connection: pass a scope that lives as long as the connection, such as the app's root scope, or call Tracker.Disconnect when cx is disposed. SignIn does the latter.
func GameServices(cx *core.Scope) Reporter {
	return ReporterFunc(func(id string, percent float64, done func(error)) {
		gameservices.ReportAchievement(cx, id, percent, done)
	})
}

// SignIn signs the local player into the running platform's game service and, once the player is signed in, connects t to that service, which reports all pending progress.
//
// On desktop builds where a shared steamworks.Client is open, SignIn selects Steam, uses the signed-in Steam player, and connects t through Steamworks(cx, client). When a shared eos.Platform is open instead, SignIn selects Epic, authenticates through EOS if needed, and connects t through EOS(cx, platform). Elsewhere it uses gameservices.Authenticate and GameServices(cx). Disposing cx, or letting its current owner run again as a view body does, disconnects t, unless t has been connected again since, so call SignIn from an event handler, an effect or a scope that lives as long as the game; progress made after that is reported by the next SignIn. done, which may be nil, receives the player or the error on cx's engine goroutine: gameservices.ErrUnsupported where the platform has no game service, and gameservices.ErrUnauthenticated when the service answers without a signed-in player. On failure t keeps recording progress, and a later SignIn reports it.
func SignIn(cx *core.Scope, t *Tracker, done func(gameservices.Player, error)) {
	reply := func(p gameservices.Player, err error) {
		if done != nil {
			done(p, err)
		}
	}
	service := ServiceFor(core.Untracked(cx, cx.Env().OS))
	if service == Steam {
		client := steamworks.Current()
		if client == nil || client.Closed() {
			cx.Post(func() { reply(gameservices.Player{}, gameservices.ErrUnsupported) })
			return
		}
		steamID := client.SteamID()
		if steamID == 0 {
			cx.Post(func() { reply(gameservices.Player{}, gameservices.ErrUnauthenticated) })
			return
		}
		player := gameservices.Player{
			ID:            strconv.FormatUint(steamID, 10),
			DisplayName:   client.PersonaName(),
			Authenticated: true,
		}
		cx.Post(func() {
			if client.Closed() {
				reply(gameservices.Player{}, gameservices.ErrUnsupported)
				return
			}
			conn, _ := t.connect(Steam, Steamworks(cx, client))
			stopShutdown := client.OnShutdown(func(steamworks.ShutdownEvent) {
				t.disconnectIf(conn)
			})
			cx.Cleanup(func() {
				stopShutdown()
				t.disconnectIf(conn)
			})
			reply(player, nil)
		})
		return
	}
	if service == Epic {
		platform := eos.Current()
		if platform == nil || platform.Closed() {
			cx.Post(func() { reply(gameservices.Player{}, gameservices.ErrUnsupported) })
			return
		}
		disposed := false
		cx.Cleanup(func() { disposed = true })
		connectEpic := func(ep eos.Player) {
			if disposed {
				return
			}
			if platform.Closed() {
				reply(gameservices.Player{}, gameservices.ErrUnsupported)
				return
			}
			player := gameservices.Player{
				ID:            ep.ProductUserID,
				DisplayName:   ep.DisplayName,
				Authenticated: true,
			}
			conn, _ := t.connect(Epic, EOS(cx, platform))
			stopClose := platform.OnClose(func() {
				t.disconnectIf(conn)
			})
			cx.Cleanup(func() {
				stopClose()
				t.disconnectIf(conn)
			})
			reply(player, nil)
		}
		if ep := core.Untracked(cx, platform.Player); ep.ProductUserID != "" {
			cx.Post(func() { connectEpic(ep) })
			return
		}
		platform.Login(func(ep eos.Player, err error) {
			if disposed {
				return
			}
			switch {
			case err == nil:
				connectEpic(ep)
			case errors.Is(err, eos.ErrUnauthenticated):
				reply(gameservices.Player{}, gameservices.ErrUnauthenticated)
			case errors.Is(err, eos.ErrClosed), errors.Is(err, eos.ErrUnavailable):
				reply(gameservices.Player{}, gameservices.ErrUnsupported)
			default:
				reply(gameservices.Player{}, err)
			}
		})
		return
	}
	if service == "" || !core.Untracked(cx, cx.Env().CanUseGameServices) {
		cx.Post(func() { reply(gameservices.Player{}, gameservices.ErrUnsupported) })
		return
	}
	gameservices.Authenticate(cx, func(p gameservices.Player, err error) {
		if err == nil && !p.Authenticated {
			err = gameservices.ErrUnauthenticated
		}
		if err == nil {
			// connect only fails for an unknown service or a nil Reporter, neither of which can happen here.
			conn, _ := t.connect(service, GameServices(cx))
			// This callback runs with cx as the owner, so the cleanup belongs to cx: answers stop once it is disposed or runs again, and a report left unanswered would otherwise block its achievement until the next Connect.
			cx.Cleanup(func() { t.disconnectIf(conn) })
		}
		reply(p, err)
	})
}

// isUnsupported reports whether err says the platform has no game service, so retrying on this connection cannot succeed.
func isUnsupported(err error) bool {
	return errors.Is(err, gameservices.ErrUnsupported) ||
		errors.Is(err, steamworks.ErrUnavailable) ||
		errors.Is(err, steamworks.ErrClosed) ||
		errors.Is(err, eos.ErrUnavailable) ||
		errors.Is(err, eos.ErrClosed)
}
