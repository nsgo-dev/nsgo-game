package cutscene

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// collectLimitedObjects indexes every scene object in p.docObjects that declares at least one transform limit, in deterministic ID order.
func (p *TimelinePlayer) collectLimitedObjects() {
	p.limitedOrder = p.limitedOrder[:0]
	for _, id := range slices.Sorted(maps.Keys(p.docObjects)) {
		if o := p.docObjects[id]; o != nil && len(o.Limits) > 0 {
			p.limitedOrder = append(p.limitedOrder, id)
		}
	}
}

func clampLimitFloat(limits map[string]sceneformat.TransformLimit, key string, v float32) float32 {
	if lim, ok := limits[key]; ok {
		return lim.Clamp(v)
	}
	return v
}

func clampVec2Limits(limits map[string]sceneformat.TransformLimit, v vec2) vec2 {
	if len(limits) == 0 {
		return v
	}
	v.x = clampLimitFloat(limits, "x", v.x)
	v.y = clampLimitFloat(limits, "y", v.y)
	return v
}

func clampVec3Limits(limits map[string]sceneformat.TransformLimit, v math3d.Vec3) math3d.Vec3 {
	if len(limits) == 0 {
		return v
	}
	v.X = clampLimitFloat(limits, "x", v.X)
	v.Y = clampLimitFloat(limits, "y", v.Y)
	v.Z = clampLimitFloat(limits, "posZ", v.Z)
	return v
}

// clampObjectLimits clamps o's local transform fields in place to o.Limits and reports which 3D channel groups changed.
func clampObjectLimits(o *sceneformat.ObjectDoc) (posChanged, rotChanged, scaleChanged bool) {
	if o == nil || len(o.Limits) == 0 {
		return false, false, false
	}
	if lim, ok := o.Limits["x"]; ok {
		if v := lim.Clamp(o.X); v != o.X {
			o.X = v
			posChanged = true
		}
	}
	if lim, ok := o.Limits["y"]; ok {
		if v := lim.Clamp(o.Y); v != o.Y {
			o.Y = v
			posChanged = true
		}
	}
	if lim, ok := o.Limits["posZ"]; ok {
		if v := lim.Clamp(o.PosZ); v != o.PosZ {
			o.PosZ = v
			posChanged = true
		}
	}
	if lim, ok := o.Limits["rotation"]; ok {
		if v := lim.Clamp(o.Rotation); v != o.Rotation {
			o.Rotation = v
		}
	}
	if lim, ok := o.Limits["rotX"]; ok {
		if v := lim.Clamp(o.RotX); v != o.RotX {
			o.RotX = v
			rotChanged = true
		}
	}
	if lim, ok := o.Limits["rotY"]; ok {
		if v := lim.Clamp(o.RotY); v != o.RotY {
			o.RotY = v
			rotChanged = true
		}
	}
	if lim, ok := o.Limits["rotZ"]; ok {
		if v := lim.Clamp(o.RotZ); v != o.RotZ {
			o.RotZ = v
			rotChanged = true
		}
	}
	if lim, ok := o.Limits["scaleX"]; ok {
		cur := o.EffectiveScaleX()
		if v := lim.Clamp(cur); v != cur {
			o.ScaleX = &v
			scaleChanged = true
		}
	}
	if lim, ok := o.Limits["scaleY"]; ok {
		cur := o.EffectiveScaleY()
		if v := lim.Clamp(cur); v != cur {
			o.ScaleY = &v
			scaleChanged = true
		}
	}
	if lim, ok := o.Limits["scaleZ"]; ok {
		cur := o.EffectiveScaleZ()
		if v := lim.Clamp(cur); v != cur {
			o.ScaleZ = &v
			scaleChanged = true
		}
	}
	return posChanged, rotChanged, scaleChanged
}

// applyLimits3DObject clamps id's ObjectDoc and scene3d.Node.Local to its declared limits and reports which channel groups changed.
func (p *TimelinePlayer) applyLimits3DObject(id string) (posChanged, rotChanged, scaleChanged bool) {
	o := p.docObjects[id]
	if o == nil || len(o.Limits) == 0 {
		return false, false, false
	}
	posChanged, rotChanged, scaleChanged = clampObjectLimits(o)
	n := p.nodes3D[id]
	if n != nil {
		if _, ok := o.Limits["x"]; ok {
			n.Local.Pos.X = o.X
		}
		if _, ok := o.Limits["y"]; ok {
			n.Local.Pos.Y = o.Y
		}
		if _, ok := o.Limits["posZ"]; ok {
			n.Local.Pos.Z = o.PosZ
		}
		if rotChanged {
			n.Local.Rot = sceneformat.ObjectLocalTransform3D(o).Rot
		}
		if _, ok := o.Limits["scaleX"]; ok {
			n.Local.Scale.X = o.EffectiveScaleX()
		}
		if _, ok := o.Limits["scaleY"]; ok {
			n.Local.Scale.Y = o.EffectiveScaleY()
		}
		if _, ok := o.Limits["scaleZ"]; ok {
			n.Local.Scale.Z = o.EffectiveScaleZ()
		}
	}
	return posChanged, rotChanged, scaleChanged
}

// applyLimits3DTransforms enforces per-object transform limits on ObjectDoc and scene3d.Node.Local without modifying playback state such as curActors3D (used by worldPos3DAtTime).
func (p *TimelinePlayer) applyLimits3DTransforms() {
	for _, id := range p.limitedOrder {
		p.applyLimits3DObject(id)
	}
}

// applyLimits3D enforces per-object transform limits as the final 3D pose step (after actors, animations, activations, driver, parent, copy, aim, ik, splineik and spring tracks, before cameras), keeping ObjectDoc, scene3d.Node.Local and curActors3D in sync.
func (p *TimelinePlayer) applyLimits3D() {
	for _, id := range p.limitedOrder {
		posChanged, rotChanged, scaleChanged := p.applyLimits3DObject(id)
		if posChanged || rotChanged || scaleChanged {
			o := p.docObjects[id]
			n := p.nodes3D[id]
			if ap, ok := p.curActors3D[id]; ok {
				ap.pos = math3d.Vec3{X: o.X, Y: o.Y, Z: o.PosZ}
				if n != nil {
					ap.rot = n.Local.Rot
					ap.scale = n.Local.Scale
				} else {
					tr := sceneformat.ObjectLocalTransform3D(o)
					ap.rot = tr.Rot
					ap.scale = tr.Scale
				}
				if rotChanged {
					if ap.rotKeyed {
						ap.yaw = yawFromQuat(ap.rot)
					} else {
						ap.yaw = o.RotY
					}
				}
				p.curActors3D[id] = ap
			}
		}
	}
}

// applyLimits2D enforces per-object transform limits as the final 2D pose step (after actors, animations, activations and drivers, before cameras), syncing BuiltObjects and tracked 2D actor positions.
func (p *TimelinePlayer) applyLimits2D() {
	for _, id := range p.limitedOrder {
		o := p.docObjects[id]
		if o == nil || len(o.Limits) == 0 {
			continue
		}
		if o.ClampLimits() {
			if bo := p.builtObjects[id]; bo != nil {
				bo.Sync()
			}
			if _, ok := p.curActors[id]; ok {
				p.curActors[id] = vec2{x: o.X, y: o.Y}
			}
		}
	}
}
