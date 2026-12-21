// Package modsurface is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package modsurface defines the declarative modding surface contract types
// ([HostCapability], [ModModule], [EventSpec], [FieldSpec], [PrefabSpec],
// [StateKeySpec]) and their structural validators without depending on NSGo,
// the TSX runtime, or the network stack.
//
// Package github.com/nsgo-dev/nsgo-game/pkg/modding re-exports every type here
// as a type alias, so runtime plugin packages such as pkg/gameplugin can accept
// modding contributions without linking pkg/modding into games that do not use
// modding.
package modsurface
