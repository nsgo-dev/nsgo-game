//go:build release

package gamedebug

import (
	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo/core"
)

// BehaviorTreeSnapshot is a no-op returning the zero AISnapshot in release builds.
func BehaviorTreeSnapshot(string, *ai.BTInspector) AISnapshot { return AISnapshot{} }

// BlackboardSnapshot is a no-op returning nil in release builds.
func BlackboardSnapshot(*ai.Blackboard) []AIBlackboardEntry { return nil }

// BehaviorTreeBlackboardSnapshot is a no-op returning the zero AISnapshot in release builds.
func BehaviorTreeBlackboardSnapshot(string, *ai.BTInspector, *ai.Blackboard) AISnapshot {
	return AISnapshot{}
}

// StateMachineSnapshot is a no-op returning the zero AISnapshot in release builds.
func StateMachineSnapshot(string, flow.MachineInspector) AISnapshot { return AISnapshot{} }

// CloneAISnapshot returns a zero AISnapshot in release builds.
func CloneAISnapshot(AISnapshot) AISnapshot { return AISnapshot{} }

// SetAI is a no-op in release builds.
func (*Overlay) SetAI(AISnapshot) {}

// SetAIs is a no-op in release builds.
func (*Overlay) SetAIs([]AISnapshot) {}

// ClearAI is a no-op in release builds.
func (*Overlay) ClearAI() {}

// RefreshAI is a no-op in release builds.
func (*Overlay) RefreshAI() {}

// HasAI always returns false in release builds.
func (*Overlay) HasAI() bool { return false }

// AISnapshot always returns the zero AISnapshot in release builds.
func (*Overlay) AISnapshot() AISnapshot { return AISnapshot{} }

// AISnapshots always returns nil in release builds.
func (*Overlay) AISnapshots() []AISnapshot { return nil }

// DrawVector is a no-op in release builds.
func (*Overlay) DrawVector(*core.Drawing, core.Point, core.Point, core.Color) {}

// DrawPath is a no-op in release builds.
func (*Overlay) DrawPath(*core.Drawing, []core.Point, core.Color) {}

// DrawTarget is a no-op in release builds.
func (*Overlay) DrawTarget(*core.Drawing, core.Point, core.Color) {}

// DrawSteering is a no-op in release builds.
func (*Overlay) DrawSteering(*core.Drawing, SteeringDebug) {}

// DrawVector is a no-op in release builds.
func (*ShapeOverlay) DrawVector(*core.Drawing, core.Point, core.Point, core.Color) {}

// DrawPath is a no-op in release builds.
func (*ShapeOverlay) DrawPath(*core.Drawing, []core.Point, core.Color) {}

// DrawTarget is a no-op in release builds.
func (*ShapeOverlay) DrawTarget(*core.Drawing, core.Point, core.Color) {}

// DrawSteering is a no-op in release builds.
func (*ShapeOverlay) DrawSteering(*core.Drawing, SteeringDebug) {}
