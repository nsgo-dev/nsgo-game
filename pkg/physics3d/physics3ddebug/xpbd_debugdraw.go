//go:build !release

package physics3ddebug

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo/core"
)

func normalizedQuat(q physics3d.Quat) physics3d.Quat {
	if q.IsIdentity() {
		return physics3d.QuatIdentity()
	}
	return q.Norm()
}

// DrawSoftWorld projects and draws XPBD structural constraint wireframes, rigid
// attachments, and pinned particle markers from sw onto d using viewProj, viewport,
// and style (respecting style.DepthNO). Release builds compile this to a no-op.
func DrawSoftWorld(d *core.Drawing, viewProj math3d.Mat4, viewport core.Bounds, sw *physics3d.SoftWorld, style DebugStyle) {
	if d == nil || sw == nil || len(sw.Particles) == 0 {
		return
	}
	st := resolveDebugStyle(style)

	// 1. Structural distance constraint edges.
	edges := sw.Edges()
	if len(edges) > 0 {
		drawEdges(d, viewProj, viewport, edges, st.SphereColor, st.LineWidth, st.DepthNO)
	}

	// 2. Rigid-body attachments.
	var attEdges [][2]physics3d.Vec3
	for _, att := range sw.Attachments {
		if att.Body == nil || att.Particle < 0 || att.Particle >= len(sw.Particles) {
			continue
		}
		anchor := att.Body.Pos.Add(normalizedQuat(att.Body.Rot).RotateVec(att.LocalAnchor))
		attEdges = append(attEdges, [2]physics3d.Vec3{sw.Particles[att.Particle].Pos, anchor})
	}
	if len(attEdges) > 0 {
		drawEdges(d, viewProj, viewport, attEdges, st.RayColor, st.LineWidth, st.DepthNO)
	}

	// 3. Pinned particle markers.
	pinR := st.LineWidth * 2
	if pinR < 3 {
		pinR = 3
	}
	pinStarted := false
	for i := range sw.Particles {
		p := &sw.Particles[i]
		if !p.IsPinned() {
			continue
		}
		pt, _, ok := project(viewProj, viewport, p.Pos, st.DepthNO)
		if !ok || !pointInBounds(viewport, pt) {
			continue
		}
		if !pinStarted {
			d.Save()
			d.SetFillColor(st.ContactColor)
			d.BeginPath()
			pinStarted = true
		}
		d.MoveTo(float32(pt.X)+pinR, float32(pt.Y))
		d.Arc(float32(pt.X), float32(pt.Y), pinR, 0, float32(2*math.Pi), false)
	}
	if pinStarted {
		d.Fill()
		d.Restore()
	}
}
