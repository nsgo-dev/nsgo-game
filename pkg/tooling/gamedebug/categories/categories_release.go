//go:build release

package categories

import (
	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/perception3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
)

type noopCategory string

func (n noopCategory) Name() string                    { return string(n) }
func (noopCategory) Snapshot(string) []gamedebug.Field { return nil }
func (noopCategory) Draw(string, *core.Drawing)        {}

// Ability returns a zero-cost no-op Category in release builds.
func Ability(func(entity string) *ability.Caster) gamedebug.Category { return noopCategory("ability") }

// Stats returns a zero-cost no-op Category in release builds.
func Stats(func(entity string) *stats.Sheet) gamedebug.Category { return noopCategory("stats") }

// Perception returns a zero-cost no-op CategoryDrawer in release builds.
func Perception(func(entity string) *ai.Perception) gamedebug.CategoryDrawer {
	return noopCategory("perception")
}

// Perception3D returns a zero-cost no-op Category in release builds.
func Perception3D(func(entity string) *perception3d.Perception) gamedebug.Category {
	return noopCategory("perception3d")
}

// NavAgent returns a zero-cost no-op CategoryDrawer in release builds.
func NavAgent(func(entity string) *pathfind.NavAgent) gamedebug.CategoryDrawer {
	return noopCategory("nav")
}

// NavAgent3D returns a zero-cost no-op Category in release builds.
func NavAgent3D(func(entity string) *pathfind3d.NavAgent) gamedebug.Category {
	return noopCategory("nav3d")
}
