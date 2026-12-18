// Package steamworks is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package steamworks provides one process-wide Steamworks client for desktop
// targets (macOS, Linux, and Windows) loaded dynamically through purego without
// cgo or hand-written C. On non-desktop targets (web, iOS, Android, and
// experimental targets) [Open] returns [ErrUnavailable] unless a custom
// [Driver] is supplied in [Options].
//
// Call [Open] once on the game's root [core.Scope] to load the Steamworks
// shared library, optionally invoke SteamAPI_RestartAppIfNecessary, initialize
// Steamworks with SteamAPI_InitFlat, enable SteamAPI_ManualDispatch, and pump
// callbacks once per display frame on the engine goroutine. Disposing the last
// scope that opened the client calls SteamAPI_Shutdown.
//
// Subsystem integrations such as [github.com/nsgo-dev/nsgo-game/pkg/online/presence]
// and [github.com/nsgo-dev/nsgo-game/pkg/modding] attach to the shared [*Client] so
// they never initialize, pump, or shut down Steamworks independently.
//
// [InputActionsFor] derives a game's Steam Input action sets from game.yaml's input map and writes them as Steam's in-game actions file (game steam actions), and [Client.OpenInput] returns an [InputBridge] that feeds ISteamInput's action reads into an input.Actions.
package steamworks
