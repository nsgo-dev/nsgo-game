package lightbake

import (
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

const (
	defaultTetraMaxVirtualOffset  float32 = 0.35
	defaultTetraBackfaceThreshold float32 = 0.25
	defaultTetraValidityRays              = 64
	maxTetraValidityRays                  = 2048
)

// TetraProbeBakeOptions configures wall-backface validity detection, virtual-offset relocation,
// and L2 SH path tracing for [BakeTetrahedralProbes].
type TetraProbeBakeOptions struct {
	// Options holds shared baking settings (ProbeSamples, Bounces, Seed, Workers, GPUDevice, GPUWaiter, Hardware).
	Options Options
	// MaxVirtualOffset caps the world-space relocation distance applied to nudge probes away from
	// enclosing or nearby walls during baking (default 0.35; set DisableVirtualOffset to disable).
	MaxVirtualOffset float32
	// DisableVirtualOffset disables automatic virtual-offset wall avoidance when true.
	DisableVirtualOffset bool
	// BackfaceThreshold is the fraction of validity rays hitting single-sided backfaces at or above
	// which a probe is marked Invalid (Validity = 0) so embedded probes never leak light (default 0.25).
	BackfaceThreshold float32
	// ValidityRays is the number of Fibonacci sphere rays cast per probe for backface validity and
	// nearby wall-normal detection (default 64).
	ValidityRays int
	// WallNormalRadius is the maximum distance within which nearby front-facing wall hits record an
	// outward room normal on the probe for thin-wall anti-leak sampling (default max(MaxVirtualOffset*2, 0.75)).
	WallNormalRadius float32
	// FallbackSH is stored on the resulting volume for queries when no valid probes exist.
	FallbackSH render3d.IrradianceSH
}

func (o TetraProbeBakeOptions) normalized() (TetraProbeBakeOptions, error) {
	var err error
	o.Options, err = o.Options.normalized()
	if err != nil {
		return o, err
	}
	if !isFinite32(o.MaxVirtualOffset) || o.MaxVirtualOffset < 0 {
		return o, fmt.Errorf("lightbake: maxVirtualOffset %v must be finite and non-negative", o.MaxVirtualOffset)
	}
	if o.DisableVirtualOffset {
		o.MaxVirtualOffset = 0
	} else if o.MaxVirtualOffset == 0 {
		o.MaxVirtualOffset = defaultTetraMaxVirtualOffset
	}
	if !isFinite32(o.BackfaceThreshold) || o.BackfaceThreshold < 0 || o.BackfaceThreshold > 1 {
		return o, fmt.Errorf("lightbake: backfaceThreshold %v must be finite and in [0, 1]", o.BackfaceThreshold)
	}
	if o.BackfaceThreshold == 0 {
		o.BackfaceThreshold = defaultTetraBackfaceThreshold
	}
	if o.ValidityRays < 0 || o.ValidityRays > maxTetraValidityRays {
		return o, fmt.Errorf("lightbake: validityRays %d must be in [0, %d]", o.ValidityRays, maxTetraValidityRays)
	}
	if o.ValidityRays == 0 {
		o.ValidityRays = defaultTetraValidityRays
	}
	if !isFinite32(o.WallNormalRadius) || o.WallNormalRadius < 0 {
		return o, fmt.Errorf("lightbake: wallNormalRadius %v must be finite and non-negative", o.WallNormalRadius)
	}
	if o.WallNormalRadius == 0 {
		o.WallNormalRadius = max(o.MaxVirtualOffset*2, 0.75)
	}
	return o, nil
}

// buildSceneBVH constructs a world-space BVH directly from scene.Meshes for callers that bake
// tetrahedral probes without first running lightmap atlas unwrapping.
func buildSceneBVH(scene *Scene) (*BVH, []Material, error) {
	materials := make([]Material, len(scene.Meshes))
	surf := newSurfaceMaps(len(scene.Meshes))
	var tris []bvhTriangle
	for i := range scene.Meshes {
		sm := &scene.Meshes[i]
		if err := sm.Mesh.Validate(); err != nil {
			return nil, nil, fmt.Errorf("lightbake: object %q part %d invalid mesh: %w", sm.Object, sm.Part, err)
		}
		materials[i] = sm.Material
		world := sm.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		ma := surf.addMesh(i, sm, world)
		mirrored := world.Mat3().Det() < 0
		forEachWorldTriangle(sm.Mesh, world, mirrored, func(_ int, idx [3]uint32, tri bvhTriangle) {
			tri.matIdx = i
			tri.doubleSided, tri.unculled = sm.Material.DoubleSided, sm.Material.unculled
			tri.alphaTested = ma.alphaTested()
			tri.effect = sm.Material.isEffect()
			tri.origIdx = len(tris)
			surf.addTri(&ma, len(tris), idx)
			tris = append(tris, tri)
		})
	}
	bvh := buildBVH(tris)
	surf.attach(bvh)
	bvh.seeThroughEffects = true
	return bvh, materials, nil
}

// BakeTetrahedralProbes path-traces L2 spherical harmonic irradiance at arbitrary 3D world positions,
// measures wall-backface hit fractions to detect embedded probes, automatically applies virtual-offset
// relocation within opts.MaxVirtualOffset to move probes clear of walls, records wall-avoidance normals,
// and constructs a Delaunay [*render3d.TetrahedralProbeVolume].
//
// When bvh is nil and scene.Meshes is non-empty, BakeTetrahedralProbes builds a temporary BVH from scene.Meshes.
// When opts.Options.GPUDevice (or opts.Options.Hardware) supports RayQuery and compute shaders, both
// backface validity / virtual-offset probing and SH9 path tracing run via BLAS/TLAS RayQuery compute
// shaders; otherwise the matching CPU BVH path runs transparently.
func BakeTetrahedralProbes(bvh *BVH, scene *Scene, positions []math3d.Vec3, opts TetraProbeBakeOptions) (*render3d.TetrahedralProbeVolume, error) {
	if scene == nil {
		return nil, fmt.Errorf("lightbake: nil scene for tetrahedral probe bake")
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, err
	}
	if err := validateLights(scene.Lights); err != nil {
		return nil, err
	}
	if len(positions) > render3d.MaxTetrahedralProbes {
		return nil, fmt.Errorf("lightbake: tetrahedral probe count %d exceeds maximum %d", len(positions), render3d.MaxTetrahedralProbes)
	}
	for i, p := range positions {
		if !isFiniteVec3(p) {
			return nil, fmt.Errorf("lightbake: tetrahedral probe %d position is not finite", i)
		}
	}
	if len(positions) == 0 {
		return render3d.BuildTetrahedralProbeVolume(nil, opts.FallbackSH)
	}

	if opts.Options.IgnoreCulling {
		scene = scene.ignoringCulling(false)
	}
	var materials []Material
	if bvh == nil && len(scene.Meshes) > 0 {
		bvh, materials, err = buildSceneBVH(scene)
		if err != nil {
			return nil, err
		}
	} else {
		materials = make([]Material, len(scene.Meshes))
		for i := range scene.Meshes {
			materials[i] = scene.Meshes[i].Material
		}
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
		opts:              opts.Options,
	}

	// When opts.Options.GPUDevice (or opts.Options.Hardware) supports RayQuery and compute shaders, both
	// backface validity / virtual-offset probing and SH9 path tracing run via BLAS/TLAS RayQuery compute
	// shaders; if the device lacks RayQuery/compute, the scene has no visible GPU triangles, or BLAS/TLAS
	// scene setup fails, the matching CPU BVH path runs transparently.
	var rqSc *rqScene
	if dev, wait, lastErr, ok := opts.Options.rayQueryDevice(); ok && bvh != nil && rt.canUseFullRayQueryBake() {
		if sc, rqErr := buildRayQueryScene(dev, wait, lastErr, rt, false); rqErr == nil && sc != nil {
			rqSc = sc
			defer rqSc.Close()
		}
	}

	evalValidity := func(pts []math3d.Vec3) ([]probeValidityResult, error) {
		if bvh == nil || len(pts) == 0 {
			out := make([]probeValidityResult, len(pts))
			for i := range out {
				out[i].minBackT = 1e20
				out[i].minFrontT = 1e20
			}
			return out, nil
		}
		if rqSc != nil {
			return probeValidityRayQuery(rqSc, pts, opts.ValidityRays, opts.WallNormalRadius)
		}
		return rt.probeValidityCPU(pts, opts.ValidityRays, opts.WallNormalRadius), nil
	}

	// Phase 1: Initial backface validity & nearby wall-normal probe at every authored position.
	baseVal, err := evalValidity(positions)
	if err != nil {
		return nil, err
	}

	probes := make([]render3d.TetraProbe, len(positions))
	bakePos := make([]math3d.Vec3, len(positions))

	type offsetCandidate struct {
		probeIdx int
		offset   math3d.Vec3
		pos      math3d.Vec3
	}
	var candidates []offsetCandidate

	for i, pos := range positions {
		v := baseVal[i]
		probes[i].Position = pos
		probes[i].BackfaceFraction = math3d.Clamp(v.backfaceFraction, 0, 1)
		if v.wallNormal.LenSq() > 1e-8 {
			probes[i].Normal = v.wallNormal.Norm()
			if v.minFrontT <= opts.WallNormalRadius {
				probes[i].WallDistance = max(v.minFrontT, 0)
			}
		}
		bakePos[i] = pos

		if opts.MaxVirtualOffset <= 0 {
			continue
		}
		// Generate virtual-offset relocation candidates for embedded or grazing probes,
		// rejecting any displacement that crosses a front-facing wall into an adjacent room.
		addCandidate := func(off math3d.Vec3) {
			candPos := pos.Add(off)
			if bvh != nil && bvh.crossedFrontFace(pos, candPos) {
				return
			}
			candidates = append(candidates, offsetCandidate{probeIdx: i, offset: off, pos: candPos})
		}
		if v.backfaceFraction > 0 {
			if v.escapeDir.LenSq() > 1e-8 && v.minBackT <= opts.MaxVirtualOffset {
				dir := v.escapeDir.Norm()
				clearance := min(0.05, opts.MaxVirtualOffset*0.25)
				step := min(v.minBackT+clearance, opts.MaxVirtualOffset)
				addCandidate(dir.Scale(step))
				for _, frac := range [...]float32{0.5, 1.0} {
					addCandidate(dir.Scale(opts.MaxVirtualOffset * frac))
				}
			}
			if v.wallNormal.LenSq() > 1e-8 {
				wn := v.wallNormal.Norm()
				for _, frac := range [...]float32{0.5, 1.0} {
					addCandidate(wn.Scale(opts.MaxVirtualOffset * frac))
				}
			}
		} else if v.minFrontT < min(0.05, opts.MaxVirtualOffset*0.25) && v.wallNormal.LenSq() > 1e-8 {
			// Grazing open-space probe: nudge slightly along outward wall normal to avoid self-shadowing.
			wn := v.wallNormal.Norm()
			step := min(0.05-v.minFrontT+0.01, opts.MaxVirtualOffset)
			if step > 0 {
				addCandidate(wn.Scale(step))
			}
		}
	}

	// Evaluate all relocation candidates in one batch (GPU RayQuery or CPU BVH) and accept the best safe offset.
	if len(candidates) > 0 {
		candPts := make([]math3d.Vec3, len(candidates))
		for i := range candidates {
			candPts[i] = candidates[i].pos
		}
		candVal, err := evalValidity(candPts)
		if err != nil {
			return nil, err
		}
		bestBF := make([]float32, len(positions))
		bestOffLenSq := make([]float32, len(positions))
		for i := range positions {
			bestBF[i] = probes[i].BackfaceFraction
			bestOffLenSq[i] = 0
		}
		for ci, c := range candidates {
			pi := c.probeIdx
			cv := candVal[ci]
			offLenSq := c.offset.LenSq()
			// For grazing open-space probes (base BF == 0), accept relocation only if it stays BF == 0 and increases wall clearance.
			if baseVal[pi].backfaceFraction == 0 {
				if cv.backfaceFraction == 0 && cv.minFrontT > baseVal[pi].minFrontT {
					probes[pi].VirtualOffset = c.offset
					bakePos[pi] = c.pos
					if cv.wallNormal.LenSq() > 1e-8 {
						wn := cv.wallNormal.Norm()
						probes[pi].Normal = wn
						if cv.minFrontT <= opts.WallNormalRadius {
							probes[pi].WallDistance = max(cv.minFrontT-c.offset.Dot(wn), 0)
						} else {
							probes[pi].WallDistance = 0
						}
					}
				}
				continue
			}
			// For backface-seeing probes, accept the candidate with strictly lower backface fraction (ties prefer shorter offset).
			better := cv.backfaceFraction+1e-4 < bestBF[pi] ||
				(math.Abs(float64(cv.backfaceFraction-bestBF[pi])) <= 1e-4 && probes[pi].VirtualOffset != (math3d.Vec3{}) && offLenSq < bestOffLenSq[pi])
			if better {
				bestBF[pi] = cv.backfaceFraction
				bestOffLenSq[pi] = offLenSq
				probes[pi].BackfaceFraction = math3d.Clamp(cv.backfaceFraction, 0, 1)
				probes[pi].VirtualOffset = c.offset
				bakePos[pi] = c.pos
				if cv.wallNormal.LenSq() > 1e-8 {
					wn := cv.wallNormal.Norm()
					probes[pi].Normal = wn
					if cv.minFrontT <= opts.WallNormalRadius {
						probes[pi].WallDistance = max(cv.minFrontT-c.offset.Dot(wn), 0)
					} else {
						probes[pi].WallDistance = 0
					}
				} else if c.offset.LenSq() > 1e-8 {
					probes[pi].Normal = c.offset.Norm()
					probes[pi].WallDistance = 0
				}
			}
		}
	}

	// Finalize per-probe validity weights and collect indices of valid probes to SH-bake.
	validIndices := make([]int, 0, len(probes))
	validPositions := make([]math3d.Vec3, 0, len(probes))
	for i := range probes {
		bf := probes[i].BackfaceFraction
		if bf >= opts.BackfaceThreshold {
			probes[i].Validity = 0
			probes[i].Invalid = true
			continue
		}
		if bf > 0 {
			probes[i].Validity = math3d.Clamp(1-bf/opts.BackfaceThreshold, 0, 1)
		} else {
			probes[i].Validity = 1
		}
		validIndices = append(validIndices, i)
		validPositions = append(validPositions, bakePos[i])
	}

	// Phase 2: Path-trace L2 SH9 irradiance for every valid probe at its (possibly relocated) bakePos.
	if len(validPositions) > 0 {
		if rqSc != nil {
			shs, err := rt.bakeProbesRayQuery(rqSc, validPositions)
			if err != nil {
				return nil, err
			}
			for k, pi := range validIndices {
				probes[pi].SH = shs[k]
			}
		} else {
			idxCh := make(chan int, len(validIndices))
			for k := range validIndices {
				idxCh <- k
			}
			close(idxCh)
			workers := min(opts.Options.Workers, len(validIndices))
			var wg sync.WaitGroup
			wg.Add(workers)
			for range workers {
				go func() {
					defer wg.Done()
					for k := range idxCh {
						pi := validIndices[k]
						rng := newTexelRNG(opts.Options.Seed^0x517cc1b727220a95, uint64(pi), 0, 0)
						probes[pi].SH = rt.bakeSingleProbe(validPositions[k], &rng)
					}
				}()
			}
			wg.Wait()
		}
	}

	return render3d.BuildTetrahedralProbeVolume(probes, opts.FallbackSH)
}

// probeValidityCPU casts Fibonacci sphere rays against rt.bvh testing both front and back faces
// so single-sided backface hits are detected identically to rqProbeValidityWGSL.
func (rt *rayTracer) probeValidityCPU(positions []math3d.Vec3, nRays int, wallNormalRadius float32) []probeValidityResult {
	out := make([]probeValidityResult, len(positions))
	if rt.bvh == nil || len(rt.bvh.nodes) == 0 {
		for i := range out {
			out[i].minBackT = 1e20
			out[i].minFrontT = 1e20
		}
		return out
	}
	golden := math.Pi * (3 - math.Sqrt(5))
	dirs := make([]math3d.Vec3, nRays)
	for i := range nRays {
		y := 1 - (2 * (float64(i) + 0.5) / float64(nRays))
		y = math.Max(-1, math.Min(1, y))
		r := math.Sqrt(math.Max(0, 1-y*y))
		theta := golden * float64(i)
		dirs[i] = math3d.Vec3{
			X: float32(math.Cos(theta) * r),
			Y: float32(y),
			Z: float32(math.Sin(theta) * r),
		}
	}

	idxCh := make(chan int, len(positions))
	for i := range positions {
		idxCh <- i
	}
	close(idxCh)
	workers := min(max(rt.opts.Workers, 1), len(positions))
	var wg sync.WaitGroup
	wg.Add(workers)
	for range workers {
		go func() {
			defer wg.Done()
			for pi := range idxCh {
				pos := positions[pi]
				backHits := 0
				minBackT := float32(1e20)
				minFrontT := float32(1e20)
				var minBackDir, backDirSum, wallNSum, minFrontN math3d.Vec3
				for _, dir := range dirs {
					t, faceN, dbl, backFace, ok := rt.bvh.intersectDoubleSidedClosest(Ray{Origin: pos, Dir: dir}, closeBias(rayBias(maxAbs(pos))), 1e20)
					if !ok {
						continue
					}
					if !dbl && backFace {
						backHits++
						w := float32(1.0 / max(t, 0.05))
						backDirSum = backDirSum.Add(dir.Scale(w))
						if t < minBackT {
							minBackT = t
							minBackDir = dir
						}
					} else {
						fn := faceN
						if dbl && fn.Dot(dir) > 0 {
							fn = fn.Scale(-1)
						}
						if t < minFrontT {
							minFrontT = t
							minFrontN = fn
						}
						if wallNormalRadius > 0 && t <= wallNormalRadius {
							w := float32(1.0 / max(t, 0.05))
							wallNSum = wallNSum.Add(fn.Scale(w))
						}
					}
				}
				esc := minBackDir
				if esc.LenSq() < 0.5 && backDirSum.LenSq() > 1e-8 {
					esc = backDirSum.Norm()
				}
				var wn math3d.Vec3
				if wallNSum.LenSq() > 1e-8 {
					wn = wallNSum.Norm()
				} else if minFrontT <= wallNormalRadius && minFrontN.LenSq() > 1e-8 {
					wn = minFrontN.Norm()
				}
				out[pi] = probeValidityResult{
					backfaceFraction: float32(backHits) / float32(nRays),
					minBackT:         minBackT,
					minFrontT:        minFrontT,
					escapeDir:        esc,
					wallNormal:       wn,
				}
			}
		}()
	}
	wg.Wait()
	return out
}

// intersectDoubleSidedClosest finds the closest non-effect, non-shadowOnly triangle hit along ray
// testing both faces regardless of doubleSided, reporting whether the hit was a backface (det < 0)
// and whether its material was authored double-sided.
func (b *BVH) intersectDoubleSidedClosest(ray Ray, tMin, tMax float32) (bestT float32, faceN math3d.Vec3, doubleSided, backFace, ok bool) {
	if b == nil || len(b.nodes) == 0 {
		return 0, math3d.Vec3{}, false, false, false
	}
	invDir := invRayDir(ray.Dir)
	if _, hitBox := intersectAABB(b.nodes[0].bounds, ray.Origin, invDir, tMin, tMax); !hitBox {
		return 0, math3d.Vec3{}, false, false, false
	}
	var stack [64]int
	sp := 1
	stack[0] = 0
	bestT = tMax
	bestTri := -1
	bestBack := false

	for sp > 0 {
		sp--
		n := &b.nodes[stack[sp]]
		if n.triCount > 0 {
			end := n.leftFirst + n.triCount
			for i := n.leftFirst; i < end; i++ {
				lt := &b.leafTris[i]
				if lt.shadowOnly || (lt.effect && b.seeThroughEffects) {
					continue
				}
				if d, u, v, det, hitTri := intersectTriangleDoubleSided(lt, ray, tMin, bestT); hitTri {
					if lt.alphaTested && b.alpha != nil && b.alpha.passes(lt, ray, u, v) {
						continue
					}
					bestT = d
					bestTri = int(i)
					bestBack = det < 0
				}
			}
			continue
		}
		lIdx := int(n.leftFirst)
		rIdx := lIdx + 1
		tl, okL := intersectAABB(b.nodes[lIdx].bounds, ray.Origin, invDir, tMin, bestT)
		tr, okR := intersectAABB(b.nodes[rIdx].bounds, ray.Origin, invDir, tMin, bestT)
		if okL && okR {
			if tl < tr {
				stack[sp] = rIdx
				sp++
				stack[sp] = lIdx
				sp++
			} else {
				stack[sp] = lIdx
				sp++
				stack[sp] = rIdx
				sp++
			}
		} else if okL {
			stack[sp] = lIdx
			sp++
		} else if okR {
			stack[sp] = rIdx
			sp++
		}
	}
	if bestTri < 0 {
		return 0, math3d.Vec3{}, false, false, false
	}
	lt := &b.leafTris[bestTri]
	return bestT, lt.faceNormal, lt.doubleSided && !lt.unculled, bestBack, true
}

// crossedFrontFace reports whether the segment from -> to intersects a front-facing (or double-sided)
// non-effect, non-shadowOnly triangle strictly between from and to. Single-sided backfaces are ignored
// so probes embedded inside a solid mesh can still escape outward, while open-space or thin-wall probes
// cannot relocate across a front-facing wall into an adjacent room.
func (b *BVH) crossedFrontFace(from, to math3d.Vec3) bool {
	if b == nil || len(b.nodes) == 0 {
		return false
	}
	delta := to.Sub(from)
	dist := delta.Len()
	bias := closeBias(rayBias(max(maxAbs(from), maxAbs(to))))
	if !(dist > 2*bias) || !isFinite32(dist) {
		return false
	}
	dir := delta.Scale(1 / dist)
	_, hit := b.Intersect(Ray{Origin: from, Dir: dir}, bias, dist-bias)
	return hit
}
