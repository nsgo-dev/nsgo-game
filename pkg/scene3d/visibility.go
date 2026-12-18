package scene3d

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// VisibleOnScreenNotifier3D watches a 3D node or bounding box against one or
// more cameras and invokes [VisibleOnScreenNotifier3D.OnEnter] and
// [VisibleOnScreenNotifier3D.OnExit] whenever its on-screen visibility state
// changes (#1370).
//
// Call [VisibleOnScreenNotifier3D.Update] (or [VisibleOnScreenNotifier3D.UpdateView])
// once per frame. Steady-state calls perform zero heap allocations, and state
// transitions are committed before callbacks fire so re-entrant calls from
// inside OnEnter or OnExit observe the updated state cleanly.
type VisibleOnScreenNotifier3D struct {
	// Node is the optional scene3d node to watch. When non-nil, hidden or
	// disabled nodes (via Node.EffectiveVisible and Node.EffectiveEnabled) are
	// treated as off-screen, and LocalBounds (when non-empty) is transformed by
	// Node.WorldMatrix(); otherwise Node.WorldBounds() is used.
	Node *Node
	// LocalBounds optionally overrides Node.LocalBounds in Node's local space,
	// or provides world-space bounds directly when Node is nil.
	LocalBounds math3d.AABB
	// Margin expands the tested world AABB on exit (hysteresis deadband in world
	// units) to prevent enter/exit flicker near frustum edges. Non-positive or
	// non-finite values are treated as 0.
	Margin float32
	// BeginDistance is the optional minimum distance from the camera at which
	// the notifier counts as on-screen (0 disables the near cutoff). Non-positive
	// values are treated as 0; non-finite values safely report off-screen.
	BeginDistance float32
	// EndDistance is the optional maximum distance from the camera beyond which
	// the notifier counts as off-screen (0 disables the far cutoff). Non-positive
	// values are treated as 0; non-finite values safely report off-screen. If
	// EndDistance > 0 and EndDistance < BeginDistance, the notifier is never on-screen.
	EndDistance float32
	// OnEnter fires when the notifier transitions from off-screen to on-screen.
	OnEnter func()
	// OnExit fires when the notifier transitions from on-screen to off-screen.
	OnExit func()

	onScreen bool
}

// OnScreen reports whether the notifier was visible on the most recent update.
func (v *VisibleOnScreenNotifier3D) OnScreen() bool {
	if v == nil {
		return false
	}
	return v.onScreen
}

// Reset clears the cached on-screen state without firing callbacks.
func (v *VisibleOnScreenNotifier3D) Reset() {
	if v == nil {
		return
	}
	v.onScreen = false
}

// Update tests v against every non-nil camera in cams, updates OnScreen, fires
// OnEnter or OnExit on transitions, and returns the new OnScreen state.
func (v *VisibleOnScreenNotifier3D) Update(cams ...*Camera) bool {
	if v == nil {
		return false
	}
	visible := false
	if bounds, ok := v.worldBounds(); ok {
		for _, cam := range cams {
			if cam == nil {
				continue
			}
			if v.visibleInView(bounds, cam.ViewProj(), cam.Pos) {
				visible = true
				break
			}
		}
	}
	return v.commit(visible)
}

// UpdateView tests v against a single view-projection matrix and camera world
// position, updates OnScreen, fires OnEnter or OnExit on transitions, and
// returns the new OnScreen state.
func (v *VisibleOnScreenNotifier3D) UpdateView(viewProj math3d.Mat4, camPos math3d.Vec3) bool {
	if v == nil {
		return false
	}
	visible := false
	if bounds, ok := v.worldBounds(); ok {
		visible = v.visibleInView(bounds, viewProj, camPos)
	}
	return v.commit(visible)
}

func (v *VisibleOnScreenNotifier3D) commit(visible bool) bool {
	prev := v.onScreen
	if visible == prev {
		return visible
	}
	// Commit state before invoking callbacks so re-entrant updates observe the
	// transition and cannot double-fire.
	v.onScreen = visible
	if visible {
		if v.OnEnter != nil {
			v.OnEnter()
		}
	} else {
		if v.OnExit != nil {
			v.OnExit()
		}
	}
	return v.onScreen
}

func (v *VisibleOnScreenNotifier3D) worldBounds() (math3d.AABB, bool) {
	if v.Node != nil {
		if !v.Node.EffectiveVisible() || !v.Node.EffectiveEnabled() {
			return math3d.AABB{}, false
		}
		var b math3d.AABB
		if !v.LocalBounds.Empty() {
			b = v.LocalBounds.Transform(v.Node.WorldMatrix())
		} else {
			b = v.Node.WorldBounds()
		}
		if b.Empty() || !b.IsFinite() {
			return math3d.AABB{}, false
		}
		return b, true
	}
	if v.LocalBounds.Empty() || !v.LocalBounds.IsFinite() {
		return math3d.AABB{}, false
	}
	return v.LocalBounds, true
}

func (v *VisibleOnScreenNotifier3D) visibleInView(bounds math3d.AABB, viewProj math3d.Mat4, camPos math3d.Vec3) bool {
	if !isFinite3(camPos) || !isFiniteMat4(viewProj) {
		return false
	}
	margin := sanitizeNonNeg32(v.Margin)
	begin := sanitizeNonNeg32(v.BeginDistance)
	end := sanitizeNonNeg32(v.EndDistance)
	if isNonFinite32(v.BeginDistance) || isNonFinite32(v.EndDistance) {
		return false
	}
	if end > 0 && end < begin {
		return false
	}

	testBounds := bounds
	if v.onScreen && margin > 0 {
		pad := math3d.Vec3{X: margin, Y: margin, Z: margin}
		testBounds = math3d.AABB{
			Min: bounds.Min.Sub(pad),
			Max: bounds.Max.Add(pad),
		}
	}
	frustum := math3d.FrustumFromMat4NO(viewProj)
	if !frustum.IntersectsAABB(testBounds) {
		return false
	}

	if begin > 0 || end > 0 {
		dist := bounds.Center().Dist(camPos)
		if isNonFinite32(dist) {
			return false
		}
		effBegin := begin
		effEnd := end
		if v.onScreen && margin > 0 {
			if effBegin > 0 {
				effBegin = max(effBegin-margin, 0)
			}
			if effEnd > 0 {
				effEnd += margin
			}
		}
		if effBegin > 0 && dist < effBegin {
			return false
		}
		if effEnd > 0 && dist > effEnd {
			return false
		}
	}
	return true
}

func isNonFinite32(f float32) bool {
	v := float64(f)
	return math.IsNaN(v) || math.IsInf(v, 0)
}

func isFinite3(v math3d.Vec3) bool {
	return !isNonFinite32(v.X) && !isNonFinite32(v.Y) && !isNonFinite32(v.Z)
}

func isFiniteMat4(m math3d.Mat4) bool {
	for _, f := range m {
		if isNonFinite32(f) {
			return false
		}
	}
	return true
}

func sanitizeNonNeg32(f float32) float32 {
	if isNonFinite32(f) || f <= 0 {
		return 0
	}
	return f
}
