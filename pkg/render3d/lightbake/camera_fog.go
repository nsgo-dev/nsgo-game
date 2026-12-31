package lightbake

import (
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// cameraFog lays the environment's distance and height fog over what the camera sees, as the rasterizer blends it into each fragment. It is no medium: it depends on the distance to the camera, and light on its way to a surface crosses it undimmed.
type cameraFog struct {
	render3d.Fog
	// orthographic makes the view rays start on the camera's plane instead of at its eye.
	orthographic bool
}

func newCameraFog(fog *render3d.Fog, cam *scene3d.Camera) *cameraFog {
	if fog == nil {
		return nil
	}
	return &cameraFog{Fog: fog.Sanitized(), orthographic: cam.Projection.Kind == scene3d.ProjectionOrthographic}
}

// fogAt returns the share of the fog's color in what the camera sees of a surface of mat at p.
func (rt *rayTracer) fogAt(p math3d.Vec3, mat *Material) float32 {
	if mat.NoFog || mat.overlay {
		// The rasterizer draws labels and sprites without fog.
		return 0
	}
	eye := rt.cameraPos
	if rt.fog.orthographic {
		m := &rt.viewMatrix
		eye = p.Add(math3d.Vec3{X: m[2], Y: m[6], Z: m[10]}.Scale(max(-m.TransformPoint(p).Z, 0)))
	}
	return rt.fog.Factor(eye, p)
}

// entersGlass draws one refraction into the glass of s at hit, seen from v, and returns its ray and the share of the light behind the surface it lets through, at most 1 per channel and zero when the draw does not enter. It is a draw of its own, apart from the path's, so that the fog's share is never negative whichever lobe the path takes. A normal-mapped surface is judged by its shading normal alone.
func entersGlass(s *surface, hit *Hit, n, fn, v math3d.Vec3, ior float32, rng *texelRNG) (Ray, math3d.Vec3) {
	rng.open(setBSDF, 0)
	h := sampleGGXVisibleNormal(n, v, s.alpha, rng.float32(), rng.float32())
	t, ok := refractDir(v, h, 1/ior)
	if !ok || t.Dot(fn) >= 0 {
		return Ray{}, math3d.Vec3{}
	}
	return Ray{Origin: hit.Pos.Sub(fn.Scale(hit.bias)), Dir: t, start: closeBias(hit.bias)}, s.transmissionWeight(v, h).Scale(smithG1Rounded(-n.Dot(t), s.alpha))
}

// leavesGlass is entersGlass for a ray inside a solid that meets its boundary, whose reflection back inside is not seen through.
func leavesGlass(spec *specularLayer, n, fn, v math3d.Vec3, alpha, ior float32, rng *texelRNG) float32 {
	rng.open(setBSDF, 0)
	h := sampleGGXVisibleNormal(n, v, alpha, rng.float32(), rng.float32())
	t, ok := refractDir(v, h, ior)
	if !ok || t.Dot(fn) >= 0 {
		return 0
	}
	reflects, _ := spec.boundary(v.Dot(h), 1/ior, ior)
	return (1 - reflects) * smithG1Rounded(-n.Dot(t), alpha)
}
