package lightbake

import (
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// BakeLightProbeGrid path-traces an L2 spherical-harmonic [render3d.LightProbeGrid] covering bounds
// with lattice counts [nx, ny, nz] over scene's static geometry, static lights, emissive surfaces,
// and sky, using deterministic per-probe RNG seeds.
func BakeLightProbeGrid(bvh *BVH, scene *Scene, bounds math3d.AABB, counts [3]int, opts Options) (*render3d.LightProbeGrid, error) {
	if scene == nil {
		return nil, fmt.Errorf("lightbake: nil scene for probe grid bake")
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if err := validateProbeCounts(counts); err != nil {
		return nil, err
	}
	if err := validateLights(scene.Lights); err != nil {
		return nil, err
	}
	grid, err := render3d.NewLightProbeGrid(bounds, counts[0], counts[1], counts[2])
	if err != nil {
		return nil, fmt.Errorf("lightbake: probe grid: %w", err)
	}
	if opts.IgnoreCulling {
		scene = scene.ignoringCulling(false)
	}
	materials := make([]Material, len(scene.Meshes))
	for i := range scene.Meshes {
		materials[i] = scene.Meshes[i].Material
	}
	var tris []bvhTriangle
	var maps []*cameraMaps
	var triData cameraTriData
	if bvh != nil {
		tris, maps, triData = bvh.tris, bvh.maps, bvh.triData
	}
	emissives, totalFlux := buildEmissiveTable(tris, materials, false)
	rt := &rayTracer{
		bvh:               bvh,
		tris:              tris,
		materials:         materials,
		maps:              maps,
		triData:           triData,
		lights:            scene.Lights,
		spotCookies:       buildSpotCookies(scene.Lights),
		sky:               &scene.Sky,
		emissives:         emissives,
		totalEmissiveFlux: totalFlux,
		opts:              opts,
	}

	nx, ny, nz := counts[0], counts[1], counts[2]
	total := nx * ny * nz

	// Use GPU RayQuery compute baking when available and supported by the scene's materials;
	// if BLAS/TLAS scene setup fails or the scene has no visible GPU triangles, fall back cleanly to CPU.
	if dev, wait, lastErr, ok := opts.rayQueryDevice(); ok && bvh != nil && rt.canUseFullRayQueryBake() {
		if sc, rqErr := buildRayQueryScene(dev, wait, lastErr, rt, false); rqErr == nil && sc != nil {
			defer sc.Close()
			positions := make([]math3d.Vec3, total)
			for idx := range total {
				iz := idx / (nx * ny)
				rem := idx % (nx * ny)
				iy := rem / nx
				ix := rem % nx
				positions[idx] = grid.ProbePosition(ix, iy, iz)
			}
			shs, err := rt.bakeProbesRayQuery(sc, positions)
			if err != nil {
				return nil, err
			}
			copy(grid.Probes, shs)
			return grid, nil
		}
	}

	idxCh := make(chan int, total)
	for i := range total {
		idxCh <- i
	}
	close(idxCh)

	workers := min(opts.Workers, total)
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for idx := range idxCh {
				iz := idx / (nx * ny)
				rem := idx % (nx * ny)
				iy := rem / nx
				ix := rem % nx
				pos := grid.ProbePosition(ix, iy, iz)
				rng := newTexelRNG(opts.Seed^0x517cc1b727220a95, uint64(ix), uint64(iy), uint64(iz))
				grid.Probes[idx] = rt.bakeSingleProbe(pos, &rng)
			}
		}()
	}
	wg.Wait()
	return grid, nil
}

// bakeSingleProbe integrates incoming radiance over the full 4π sphere at pos (including direct static
// lights at pos plus multi-bounce path-traced environment radiance) and projects it onto L2 IrradianceSH.
func (rt *rayTracer) bakeSingleProbe(pos math3d.Vec3, rng *texelRNG) render3d.IrradianceSH {
	nRays := rt.opts.ProbeSamples
	dOmega := float32(4 * math.Pi / float64(nRays))
	goldenAngle := math.Pi * (3 - math.Sqrt(5))

	var sh render3d.IrradianceSH
	bias := closeBias(rayBias(maxAbs(pos)))

	// 1. Add direct static lights visible from the probe position into SH.
	for i := range rt.lights {
		l := &rt.lights[i]
		if !(l.Intensity > 0) || !isFinite32(l.Intensity) || !isFiniteVec3(l.Color) {
			continue
		}
		var toLight math3d.Vec3
		var maxT float32
		var atten float32 = 1
		switch l.Kind {
		case LightDirectional:
			toLight = l.Direction.Scale(-1)
			if ll := toLight.Len(); ll > 1e-8 {
				toLight = toLight.Scale(1 / ll)
			} else {
				continue
			}
			maxT = float32(math.Inf(1))
		case LightPoint:
			delta := l.Position.Sub(pos)
			distSq := delta.LenSq()
			if distSq <= 1e-12 {
				continue
			}
			dist := float32(math.Sqrt(float64(distSq)))
			toLight = delta.Scale(1 / dist)
			// Clamp minimum probe-to-light distance so a probe placed near a point light never explodes SH energy.
			atten = render3d.PointLightAttenuation(max(distSq, 0.25), l.Range)
			if atten <= 0 {
				continue
			}
			maxT = shadowReach(dist, bias)
		case LightSpot:
			if !isFiniteVec3(l.Position) || !isFiniteVec3(l.Direction) {
				continue
			}
			delta := l.Position.Sub(pos)
			distSq := delta.LenSq()
			if !(distSq > 1e-12) || !isFinite32(distSq) {
				continue
			}
			dist := float32(math.Sqrt(float64(distSq)))
			toLight = delta.Scale(1 / dist)
			spotDir := l.Direction
			if sl := spotDir.Len(); sl > 1e-8 && isFinite32(sl) {
				spotDir = spotDir.Scale(1 / sl)
			} else {
				continue
			}
			r := l.Range
			if !isFinite32(r) || r < 0 {
				r = 0
			}
			atten = render3d.PointLightAttenuation(max(distSq, 0.25), r) * spotConeAttenuation(l, spotDir, toLight)
			if !(atten > 0) {
				continue
			}
			maxT = shadowReach(dist, bias)
		}
		cookie, hasCookie := rt.evalSpotCookie(i, pos)
		if hasCookie && !(cookie.X > 0 || cookie.Y > 0 || cookie.Z > 0) {
			continue
		}
		if rt.bvh != nil && rt.bvh.Occluded(Ray{Origin: pos, Dir: toLight}, bias, maxT) {
			continue
		}
		// Directional delta light radiance integrated against cosine lobe: ProjectDirectionIrradianceSH(toLight, E).
		e := l.Color.Scale(l.Intensity * atten)
		if hasCookie {
			e = mulVec3(e, cookie)
		}
		sh = sh.Add(render3d.ProjectDirectionIrradianceSH(toLight, [3]float32{e.X, e.Y, e.Z}))
	}

	// 2. Sample Fibonacci sphere directions for bounced indirect light, emissives, and sky.
	for i := range nRays {
		y := 1 - (2 * (float64(i) + float64(rng.float32())) / float64(nRays))
		y = math.Max(-1, math.Min(1, y))
		r := math.Sqrt(math.Max(0, 1-y*y))
		theta := goldenAngle * float64(i)
		dir := math3d.Vec3{
			X: float32(math.Cos(theta) * r),
			Y: float32(y),
			Z: float32(math.Sin(theta) * r),
		}
		rad := rt.traceProbeRay(pos, dir, rng)
		rad = clampRadiance(rad)
		sampleSH := render3d.ProjectDirectionIrradianceSH(dir, [3]float32{rad.X, rad.Y, rad.Z})
		sh = sh.Add(sampleSH.Scale(dOmega))
	}
	return sh
}

func (rt *rayTracer) traceProbeRay(orig, dir math3d.Vec3, rng *texelRNG) math3d.Vec3 {
	if rt.bvh == nil {
		return rt.sky.eval(dir)
	}
	hit, ok := rt.bvh.Intersect(Ray{Origin: orig, Dir: dir}, closeBias(rayBias(maxAbs(orig))), float32(math.Inf(1)))
	if !ok {
		return rt.sky.eval(dir)
	}
	tc := rt.hitTexCoord(&hit, &rt.tris[hit.TriIdx])
	rad := rt.emission(hit.MatIdx, &tc)
	albedo := rt.bounceAlbedo(&hit)
	if albedo.X > 1e-4 || albedo.Y > 1e-4 || albedo.Z > 1e-4 {
		edge := rt.terminatorAt(&hit, rt.triangle(hit.TriIdx), hit.Normal)
		dl, _, _ := rt.evalDirectLights(hit.Pos, hit.Normal, hit.FaceNormal, hit.bias, &edge)
		if len(rt.emissives) > 0 {
			ec, _ := rt.sampleDirectEmissive(hit.Pos, hit.Normal, hit.FaceNormal, hit.bias, &edge, rng)
			dl = dl.Add(ec)
		}
		ac, _, _ := rt.sampleAreaLights(hit.Pos, hit.Normal, hit.FaceNormal, hit.bias, &edge, rng)
		dl = dl.Add(ac)
		rad = rad.Add(mulVec3(albedo, dl))
		if rt.opts.Bounces > 1 {
			nextDir := sampleCosineHemisphere(hit.Normal, rng.float32(), rng.float32())
			if nextDir.Dot(hit.FaceNormal) <= 0 && !edge.curved {
				nextDir = sampleCosineHemisphere(hit.FaceNormal, rng.float32(), rng.float32())
			}
			if ray, ok := edge.leave(rt.bvh, hit.Pos, hit.Normal, hit.FaceNormal, nextDir, hit.bias); ok {
				rad = rad.Add(mulVec3(albedo, rt.traceIndirectPath(ray, rt.opts.Bounces-1, rng)))
			}
		}
	}
	return rad
}
