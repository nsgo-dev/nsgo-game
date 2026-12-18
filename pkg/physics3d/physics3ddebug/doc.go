// Package physics3ddebug is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package physics3ddebug projects and draws 3D collider wireframes, contacts,
// rays, characters and soft-body constraints from github.com/nsgo-dev/nsgo-game/pkg/physics3d
// onto an NSGo core.Drawing. Keeping these helpers separate lets headless
// simulations and dedicated servers import pkg/physics3d without linking NSGo.
//
// Under the release build tag (`-tags release`), all Draw* functions compile to
// zero-cost no-ops.
package physics3ddebug
