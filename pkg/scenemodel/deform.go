package scenemodel

import (
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// deformObject applies o.Deform to the geometry built for o: every part of the drawables from startDrawables on, each of their LOD levels, and the CSG collision meshes queued from startColliders on. Every deform measures its bounds once over the parts' finest meshes, so all parts, LOD levels and colliders of the object bend as one shape. Each deformed mesh is a fresh copy with a MeshID of its own (the one it already held alone, or a new one in place of a shared canonical ID, see replacedMeshID) and no canonical mesh key, so the shared primitive and CSG caches, and the GPU meshes the renderer shares through them, are never changed.
func (b *builder) deformObject(o *sceneformat.ObjectDoc, startDrawables, startColliders int) {
	drawables := b.built.Drawables[startDrawables:]
	colliders := b.pendingCSGColliders[startColliders:]
	if len(drawables) == 0 && len(colliders) == 0 {
		return
	}
	for _, doc := range o.Deform {
		bounds := math3d.AABBEmpty()
		for _, d := range drawables {
			if d.LODLevel() > 0 {
				continue
			}
			for i := range d.Parts {
				bounds = bounds.Union(d.Parts[i].Mesh.Bounds())
			}
		}
		if len(drawables) == 0 {
			for i := range colliders {
				bounds = bounds.Union(colliders[i].mesh.Bounds())
			}
		}
		df, ok := newMeshDeform(doc, bounds)
		if !ok {
			continue
		}
		for _, d := range drawables {
			for i := range d.Parts {
				p := &d.Parts[i]
				if len(p.Mesh.LinearColors) == 0 && len(p.VertexColors) > 0 {
					p.Mesh.LinearColors = p.VertexColors
				}
				p.Mesh = df.apply(p.Mesh)
				if len(p.Mesh.LinearColors) > 0 {
					p.VertexColors = p.Mesh.LinearColors
				}
				for k := 1; k < len(p.LODs); k++ {
					for x := range 1 + len(p.LODs[k].Extra) {
						lv := p.lodItem(k, x)
						if len(lv.Mesh.LinearColors) == 0 && len(lv.VertexColors) > 0 {
							lv.Mesh.LinearColors = lv.VertexColors
						}
						lv.Mesh = df.apply(lv.Mesh)
						if len(lv.Mesh.LinearColors) > 0 {
							lv.VertexColors = lv.Mesh.LinearColors
						}
					}
				}
			}
		}
		for i := range colliders {
			colliders[i].mesh = df.apply(colliders[i].mesh)
		}
	}
	for _, d := range drawables {
		bounds := math3d.AABBEmpty()
		for i := range d.Parts {
			p := &d.Parts[i]
			refreshPartGeometry(p, b.replacedMeshID)
			bounds = bounds.Union(p.Mesh.Bounds())
		}
		if d.Node != nil {
			d.Node.SetLocalBounds(bounds)
		}
	}
}

// meshDeform is one sceneformat.DeformDoc resolved against the bounds of the mesh it deforms.
type meshDeform struct {
	kind   string
	axis   render3d.DeformAxis
	bounds math3d.AABB
	limits *[2]float32
	slices int
	angle  float32
	factor float32
}

// newMeshDeform resolves d against bounds, reporting false when it cannot change the mesh: empty or flat bounds along its axis, or a zero angle or factor.
func newMeshDeform(d sceneformat.DeformDoc, bounds math3d.AABB) (meshDeform, bool) {
	axis := render3d.DeformAxisY
	axisIdx := 1
	switch d.Axis {
	case "x":
		axis = render3d.DeformAxisX
		axisIdx = 0
	case "z":
		axis = render3d.DeformAxisZ
		axisIdx = 2
	}
	lo, hi := float64(vecAxis(bounds.Min, axisIdx)), float64(vecAxis(bounds.Max, axisIdx))
	length := hi - lo
	if !(length > 0) || math.IsInf(length, 0) {
		return meshDeform{}, false
	}
	slices := d.Slices
	if slices == 0 {
		slices = sceneformat.DefaultDeformSlices
	}
	var limits *[2]float32
	if d.Limits != nil {
		lim := *d.Limits
		limits = &lim
	}
	m := meshDeform{
		kind:   d.Kind,
		axis:   axis,
		bounds: bounds,
		limits: limits,
		slices: slices,
		angle:  float32(float64(d.Angle) * math.Pi / 180),
		factor: d.Factor,
	}
	switch d.Kind {
	case sceneformat.DeformTwist, sceneformat.DeformBend:
		return m, m.angle != 0
	case sceneformat.DeformTaper:
		return m, m.factor != 0
	}
	return meshDeform{}, false
}

// apply returns a deformed copy of mesh by delegating to render3d's public mesh modifiers.
// The input mesh is never changed.
func (m meshDeform) apply(mesh render3d.Mesh) render3d.Mesh {
	bounds := m.bounds
	var (
		out render3d.Mesh
		err error
	)
	switch m.kind {
	case sceneformat.DeformTwist:
		out, err = render3d.TwistMesh(mesh, render3d.TwistOptions{
			Axis:   m.axis,
			Angle:  m.angle,
			Limits: m.limits,
			Slices: m.slices,
			Bounds: &bounds,
		})
	case sceneformat.DeformBend:
		out, err = render3d.BendMesh(mesh, render3d.BendOptions{
			Axis:   m.axis,
			Angle:  m.angle,
			Limits: m.limits,
			Slices: m.slices,
			Bounds: &bounds,
		})
	case sceneformat.DeformTaper:
		out, err = render3d.TaperMesh(mesh, render3d.TaperOptions{
			Axis:   m.axis,
			Factor: m.factor,
			Limits: m.limits,
			Slices: m.slices,
			Bounds: &bounds,
		})
	default:
		return mesh
	}
	if err != nil {
		return mesh
	}
	return out
}

// slicePlane delegates to [render3d.SliceMesh] for internal tests.
func slicePlane(mesh render3d.Mesh, axis int, at float32) render3d.Mesh {
	da := render3d.DeformAxisY
	switch axis {
	case 0:
		da = render3d.DeformAxisX
	case 2:
		da = render3d.DeformAxisZ
	}
	out, err := render3d.SliceMesh(mesh, da, at)
	if err != nil {
		return mesh
	}
	return out
}

func vecAxis(v math3d.Vec3, axis int) float32 {
	switch axis {
	case 0:
		return v.X
	case 2:
		return v.Z
	}
	return v.Y
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

func dot3(a, b [3]float64) float64 { return a[0]*b[0] + a[1]*b[1] + a[2]*b[2] }

func cross3(a, b [3]float64) [3]float64 {
	return [3]float64{a[1]*b[2] - a[2]*b[1], a[2]*b[0] - a[0]*b[2], a[0]*b[1] - a[1]*b[0]}
}

func normalize3(v [3]float64) ([3]float64, bool) {
	l := math.Sqrt(dot3(v, v))
	if !(l > 1e-12) {
		return v, false
	}
	return [3]float64{v[0] / l, v[1] / l, v[2] / l}, true
}
