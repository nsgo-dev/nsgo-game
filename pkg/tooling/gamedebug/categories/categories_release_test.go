//go:build release

package categories_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/perception3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug/categories"
	"github.com/nsgo-dev/nsgo/core"
)

func TestReleaseCategoriesAreNoOps(t *testing.T) {
	ab := categories.Ability(func(string) *ability.Caster {
		t.Error("Ability lookup called in release build")
		return nil
	})
	st := categories.Stats(func(string) *stats.Sheet {
		t.Error("Stats lookup called in release build")
		return nil
	})
	p2 := categories.Perception(func(string) *ai.Perception {
		t.Error("Perception lookup called in release build")
		return nil
	})
	p3 := categories.Perception3D(func(string) *perception3d.Perception {
		t.Error("Perception3D lookup called in release build")
		return nil
	})
	n2 := categories.NavAgent(func(string) *pathfind.NavAgent {
		t.Error("NavAgent lookup called in release build")
		return nil
	})
	n3 := categories.NavAgent3D(func(string) *pathfind3d.NavAgent {
		t.Error("NavAgent3D lookup called in release build")
		return nil
	})

	var d core.Drawing
	if ab.Snapshot("e") != nil || st.Snapshot("e") != nil || p2.Snapshot("e") != nil || p3.Snapshot("e") != nil || n2.Snapshot("e") != nil || n3.Snapshot("e") != nil {
		t.Fatal("release category Snapshot returned non-nil")
	}
	p2.Draw("e", &d)
	n2.Draw("e", &d)
	if len(d.Ops) != 0 {
		t.Fatal("release category Draw emitted drawing ops")
	}
}
