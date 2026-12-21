package lightbake

import (
	"fmt"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

const (
	// DefaultCausticPhotons is the default caustic photon budget used when CameraRenderOptions.Caustics has Photons == 0.
	DefaultCausticPhotons = 100_000
	// MaxCausticPhotons is the largest caustic photon budget accepted in CausticsOptions.Photons.
	MaxCausticPhotons = 10_000_000
	// DefaultCausticBounces is the default specular bounce cap for caustic photons when MaxBounces == 0.
	DefaultCausticBounces = 8
	// MaxCausticBounces is the largest specular bounce cap accepted in CausticsOptions.MaxBounces.
	MaxCausticBounces = 32

	maxShadowTransmissiveCrossings = 32
	causticChunkSize               = 1024
	causticPhotonBias              = float32(1e-4)
	causticPhotonTMin              = float32(5e-5)
	causticMaxRefractiveRoughness  = float32(0.5)
	causticMaxReflectiveRoughness  = float32(0.2)
	causticSmoothRoughness         = float32(1e-4)
	causticRNGDomain               = uint64(0xca0571c5)
)

// CausticsOptions configures deterministic caustic photon mapping from punctual lights
// (point, spot and directional) in [RenderCamera].
type CausticsOptions struct {
	// Photons is the total number of caustic photons emitted across punctual lights toward
	// specular targets (default DefaultCausticPhotons, at most MaxCausticPhotons).
	Photons int
	// GatherRadius is the world-space lookup radius for gathering caustic photons at diffuse
	// hits; 0 chooses a radius automatically from the specular targets' size and photon count.
	GatherRadius float32
	// MaxBounces is the maximum number of specular reflections or refractions a caustic photon
	// traces before landing on a diffuse surface (default DefaultCausticBounces, at most MaxCausticBounces).
	MaxBounces int
}

// Validate reports whether o holds valid caustic settings.
func (o CausticsOptions) Validate() error {
	_, err := o.normalized()
	return err
}

func (o CausticsOptions) normalized() (CausticsOptions, error) {
	if o.Photons < 0 || o.Photons > MaxCausticPhotons {
		return o, fmt.Errorf("lightbake: caustic photons %d must be within 0..%d (0 uses the default)", o.Photons, MaxCausticPhotons)
	}
	if o.Photons == 0 {
		o.Photons = DefaultCausticPhotons
	}
	if !isFinite32(o.GatherRadius) || o.GatherRadius < 0 {
		return o, fmt.Errorf("lightbake: caustic gather radius %v must be finite and non-negative", o.GatherRadius)
	}
	if o.MaxBounces < 0 || o.MaxBounces > MaxCausticBounces {
		return o, fmt.Errorf("lightbake: caustic max bounces %d must be within 0..%d (0 uses the default)", o.MaxBounces, MaxCausticBounces)
	}
	if o.MaxBounces == 0 {
		o.MaxBounces = DefaultCausticBounces
	}
	return o, nil
}

// shadowVisibility returns the RGB transmittance along shadow ray r within [tMin, tMax]
// and whether any light passes through. When TransmissiveShadows is disabled or the scene
// has no transmissive surfaces, it delegates directly to binary occlusion.
func (rt *rayTracer) shadowVisibility(query *rayQuery, r Ray, tMin, tMax float32, punctual bool) (math3d.Vec3, bool) {
	if !rt.transmissiveShadows || !rt.hasTransmissive {
		if query.occluded(rt.bvh, r, tMin, tMax) {
			return math3d.Vec3{}, false
		}
		return math3d.Vec3One(), true
	}
	tr := rt.shadowTransmittance(r, tMin, tMax, punctual && rt.causticMap != nil)
	if !(tr.X > 0 || tr.Y > 0 || tr.Z > 0) {
		return math3d.Vec3{}, false
	}
	return tr, true
}

type shadowMedium struct {
	matIdx int
	entryT float32
}

// shadowTransmittance accumulates RGB transmittance along r within [tMin, tMax] across
// transmissive triangles. Opaque blockers return zero; effect, noShadow and alpha-passing
// triangles are skipped by BVH.intersectShadow. When skipCausticRefractive is true, smooth
// transmissive surfaces already handled by the caustic photon map block straight-line
// punctual shadow rays so transmitted energy is not double-counted.
func (rt *rayTracer) shadowTransmittance(r Ray, tMin, tMax float32, skipCausticRefractive bool) math3d.Vec3 {
	if !rt.hasTransmissive {
		if rt.bvh.Occluded(r, tMin, tMax) {
			return math3d.Vec3{}
		}
		return math3d.Vec3One()
	}
	trans := math3d.Vec3One()
	curT := tMin
	var inside [maxShadowTransmissiveCrossings]shadowMedium
	insideLen := 0

	for range maxShadowTransmissiveCrossings {
		hit, ok := rt.bvh.intersectShadow(r, curT, tMax)
		if !ok {
			return trans
		}
		mat := &rt.materials[hit.MatIdx]
		tri := &rt.tris[hit.TriIdx]
		if mat.Unlit || !(mat.Transmission > 0) {
			return math3d.Vec3{}
		}
		if skipCausticRefractive && rt.causticMap != nil && rt.causticMap.handlesTransmissive(hit.MatIdx) {
			return math3d.Vec3{}
		}

		base, metal, tr := rt.shadowTransmissionParams(&hit, tri, mat)
		k := (1 - metal) * tr
		if !(k > 1e-6) {
			return math3d.Vec3{}
		}

		n := hit.Normal
		if n.LenSq() <= 1e-12 {
			n = hit.FaceNormal
		}
		cosI := math3d.Clamp(float32(math.Abs(float64(n.Dot(r.Dir)))), 0, 1)
		ior := effectiveIOR(mat.IOR)
		oneMinusF := max(1-fresnelDielectric(cosI, ior), 0)
		cc := unitOrZero(mat.Clearcoat)
		ccAtten := 1 - cc*schlickScalar(0.04, cosI)

		backFace := tri.faceNormal.Dot(r.Dir) > 0
		if backFace {
			matched := -1
			for i := insideLen - 1; i >= 0; i-- {
				if inside[i].matIdx == hit.MatIdx {
					matched = i
					break
				}
			}
			if matched >= 0 {
				absAtten := volumeAbsorption(mat, max(hit.T-inside[matched].entryT, 0))
				trans = mulVec3(trans, absAtten.Scale(oneMinusF))
				copy(inside[matched:], inside[matched+1:insideLen])
				insideLen--
			} else {
				// Unmatched back face (for example a single-quad thin pane facing the light).
				trans = mulVec3(trans, base.Scale(k*ccAtten*oneMinusF))
			}
		} else {
			trans = mulVec3(trans, base.Scale(k*ccAtten*oneMinusF))
			if insideLen < len(inside) {
				inside[insideLen] = shadowMedium{matIdx: hit.MatIdx, entryT: hit.T}
				insideLen++
			}
		}
		if trans.X < 1e-5 && trans.Y < 1e-5 && trans.Z < 1e-5 {
			return math3d.Vec3{}
		}

		eps := max(shadowTMin, hit.T*1e-5)
		nextT := hit.T + eps
		if nextT <= hit.T {
			nextT = math.Nextafter32(hit.T, float32(math.Inf(1)))
		}
		if !(nextT < tMax) {
			return trans
		}
		curT = nextT
	}
	// Exceeded crossing cap (e.g. coincident coplanar glass stacks): stop safely.
	return math3d.Vec3{}
}

func (rt *rayTracer) shadowTransmissionParams(hit *Hit, tri *bvhTriangle, mat *Material) (base math3d.Vec3, metal, tr float32) {
	metal = mat.Metallic
	tr = mat.Transmission
	if cm := rt.mapsFor(hit.MatIdx); cm != nil && cm.hasTextures {
		tc := rt.hitTexCoord(hit, tri)
		base = rt.texturedBase(hit, tri, &tc)
		if cm.mr != nil {
			metal *= tc.sample(cm.mr).Z
		}
		if cm.transmit != nil {
			tr *= tc.sample(cm.transmit).X
		}
	} else {
		base = mat.BaseColor
	}
	base = math3d.Vec3{
		X: nonNegativeOrZero(base.X),
		Y: nonNegativeOrZero(base.Y),
		Z: nonNegativeOrZero(base.Z),
	}
	return base, unitOrZero(metal), unitOrZero(tr)
}

func isCausticRefractive(m *Material) bool {
	return !m.Unlit && unitOrZero(m.Transmission) > 0 && unitOrZero(m.Roughness) <= causticMaxRefractiveRoughness
}

func isCausticReflective(m *Material) bool {
	return !m.Unlit && unitOrZero(m.Roughness) <= causticMaxReflectiveRoughness && (unitOrZero(m.Metallic) >= 0.2 || unitOrZero(m.Clearcoat) >= 0.2)
}

func isCausticMaterial(m *Material) bool {
	return isCausticRefractive(m) || isCausticReflective(m)
}

type causticTarget struct {
	matIdx int
	center math3d.Vec3
	radius float32
}

type causticJob struct {
	lightIdx     int
	targetIdx    int
	photons      int
	weight       float64
	coneAxis     math3d.Vec3
	coneCosMax   float32
	solidAngle   float32
	upstreamDist float32
	diskArea     float32
}

type causticPhoton struct {
	pos    math3d.Vec3
	wi     math3d.Vec3
	normal math3d.Vec3
	flux   math3d.Vec3
}

type causticMap struct {
	photons         []causticPhoton
	bucketStart     []uint32
	bucketEnd       []uint32
	bucketMask      uint32
	radius          float32
	radiusSq        float32
	invRadiusSq     float32
	invCellSize     float32
	kernelNorm      float32
	normalThickness float32
	refractiveMats  []bool
}

func (cm *causticMap) handlesTransmissive(matIdx int) bool {
	return cm != nil && matIdx >= 0 && matIdx < len(cm.refractiveMats) && cm.refractiveMats[matIdx]
}

func (cm *causticMap) empty() bool {
	return cm == nil || len(cm.photons) == 0
}

// buildCausticMap traces deterministic L-S+-D caustic photons from punctual lights (point,
// spot and directional) through specular transmissive and reflective targets onto diffuse
// surfaces, returning a read-only spatial hash grid for gathering during camera shading.
func (rt *rayTracer) buildCausticMap(rawOpts *CausticsOptions, seed uint64, workers int) *causticMap {
	if rawOpts == nil || len(rt.lights) == 0 || len(rt.tris) == 0 {
		return nil
	}
	opts, err := rawOpts.normalized()
	if err != nil {
		return nil
	}

	// Identify caustic-eligible materials and build tight per-mesh bounding spheres.
	refractiveMats := make([]bool, len(rt.materials))
	matToTarget := make([]int, len(rt.materials))
	for i := range matToTarget {
		matToTarget[i] = -1
	}
	var targetBoxes []math3d.AABB
	var targetMats []int
	sceneBounds := math3d.AABBEmpty()

	for i := range rt.tris {
		tri := &rt.tris[i]
		sceneBounds = sceneBounds.Union(tri.bounds)
		m := &rt.materials[tri.matIdx]
		if tri.effect || tri.noShadow || tri.shadowOnly {
			continue
		}
		if isCausticRefractive(m) {
			refractiveMats[tri.matIdx] = true
		}
		if !isCausticMaterial(m) {
			continue
		}
		ti := matToTarget[tri.matIdx]
		if ti < 0 {
			ti = len(targetMats)
			matToTarget[tri.matIdx] = ti
			targetMats = append(targetMats, tri.matIdx)
			targetBoxes = append(targetBoxes, tri.bounds)
		} else {
			targetBoxes[ti] = targetBoxes[ti].Union(tri.bounds)
		}
	}
	if len(targetMats) == 0 {
		return nil
	}

	targets := make([]causticTarget, len(targetMats))
	maxRadSq := make([]float32, len(targetMats))
	for ti, matIdx := range targetMats {
		targets[ti] = causticTarget{
			matIdx: matIdx,
			center: targetBoxes[ti].Center(),
		}
	}
	for i := range rt.tris {
		tri := &rt.tris[i]
		if tri.effect || tri.noShadow || tri.shadowOnly {
			continue
		}
		ti := matToTarget[tri.matIdx]
		if ti < 0 {
			continue
		}
		c := targets[ti].center
		p0 := tri.v0
		p1 := p0.Add(tri.e1)
		p2 := p0.Add(tri.e2)
		maxRadSq[ti] = max(maxRadSq[ti], p0.Sub(c).LenSq(), p1.Sub(c).LenSq(), p2.Sub(c).LenSq())
	}
	for ti := range targets {
		r := float32(math.Sqrt(float64(maxRadSq[ti])))*1.005 + 1e-4
		targets[ti].radius = r
	}

	// Build active (light, target) emission jobs for all punctual lights.
	var jobs []causticJob
	var totalWeight float64
	for li := range rt.lights {
		l := &rt.lights[li]
		if !(l.Intensity > 0) || !isFinite32(l.Intensity) {
			continue
		}
		lColor := sanitizeColor(l.Color)
		lLum := float64(luminance(lColor))
		if !(lLum > 0) {
			continue
		}
		switch l.Kind {
		case LightPoint:
			if !isFiniteVec3(l.Position) {
				continue
			}
			lRange := sanitizeRange(l.Range)
			for ti := range targets {
				tgt := &targets[ti]
				delta := tgt.center.Sub(l.Position)
				dist := delta.Len()
				if !isFinite32(dist) {
					continue
				}
				if lRange > 0 && dist-tgt.radius >= lRange {
					continue
				}
				var axis math3d.Vec3
				var cosMax, solidAngle float32
				if dist <= tgt.radius*1.001 {
					axis = math3d.Vec3{Y: -1}
					cosMax = -1
					solidAngle = float32(4 * math.Pi)
				} else {
					axis = delta.Scale(1 / dist)
					sinT := min(float64(tgt.radius)/float64(dist), 1)
					cosMax = float32(math.Sqrt(max(1-sinT*sinT, 0)))
					solidAngle = float32(2 * math.Pi * (1 - float64(cosMax)))
				}
				if !(solidAngle > 0) {
					continue
				}
				w := lLum * float64(l.Intensity) * float64(solidAngle)
				if !(w > 0) || math.IsInf(w, 0) || math.IsNaN(w) {
					continue
				}
				jobs = append(jobs, causticJob{
					lightIdx:   li,
					targetIdx:  ti,
					weight:     w,
					coneAxis:   axis,
					coneCosMax: cosMax,
					solidAngle: solidAngle,
				})
				totalWeight += w
			}
		case LightSpot:
			if !isFiniteVec3(l.Position) || !isFiniteVec3(l.Direction) || !isFinite32(l.OuterConeAngle) || !(l.OuterConeAngle > 0) {
				continue
			}
			sl := l.Direction.Len()
			if !(sl > 1e-8) || !isFinite32(sl) {
				continue
			}
			spotDir := l.Direction.Scale(1 / sl)
			outer := min(l.OuterConeAngle, float32(math.Pi/2))
			lRange := sanitizeRange(l.Range)
			for ti := range targets {
				tgt := &targets[ti]
				delta := tgt.center.Sub(l.Position)
				dist := delta.Len()
				if !isFinite32(dist) {
					continue
				}
				if lRange > 0 && dist-tgt.radius >= lRange {
					continue
				}
				var axis math3d.Vec3
				var coneAngle float32
				if dist <= tgt.radius*1.001 {
					axis = spotDir
					coneAngle = outer
				} else {
					tAxis := delta.Scale(1 / dist)
					tTheta := float32(math.Asin(min(float64(tgt.radius)/float64(dist), 1)))
					sep := float32(math.Acos(float64(math3d.Clamp(spotDir.Dot(tAxis), -1, 1))))
					if sep >= tTheta+outer {
						continue
					}
					if tTheta <= outer {
						axis = tAxis
						coneAngle = tTheta
					} else {
						axis = spotDir
						coneAngle = outer
					}
				}
				cosMax := float32(math.Cos(float64(coneAngle)))
				solidAngle := float32(2 * math.Pi * (1 - float64(cosMax)))
				if !(solidAngle > 0) {
					continue
				}
				w := lLum * float64(l.Intensity) * float64(solidAngle)
				if !(w > 0) || math.IsInf(w, 0) || math.IsNaN(w) {
					continue
				}
				jobs = append(jobs, causticJob{
					lightIdx:   li,
					targetIdx:  ti,
					weight:     w,
					coneAxis:   axis,
					coneCosMax: cosMax,
					solidAngle: solidAngle,
				})
				totalWeight += w
			}
		case LightDirectional:
			if !isFiniteVec3(l.Direction) {
				continue
			}
			dl := l.Direction.Len()
			if !(dl > 1e-8) || !isFinite32(dl) {
				continue
			}
			lightDir := l.Direction.Scale(1 / dl)
			for ti := range targets {
				tgt := &targets[ti]
				diskArea := float32(math.Pi) * tgt.radius * tgt.radius
				if !(diskArea > 0) || !isFinite32(diskArea) {
					continue
				}
				upstream := upstreamDistance(sceneBounds, tgt.center, lightDir, tgt.radius)
				w := lLum * float64(l.Intensity) * float64(diskArea)
				if !(w > 0) || math.IsInf(w, 0) || math.IsNaN(w) {
					continue
				}
				jobs = append(jobs, causticJob{
					lightIdx:     li,
					targetIdx:    ti,
					weight:       w,
					coneAxis:     lightDir,
					upstreamDist: upstream,
					diskArea:     diskArea,
				})
				totalWeight += w
			}
		}
	}
	if len(jobs) == 0 || !(totalWeight > 0) {
		return nil
	}

	// Allocate integer photon counts deterministically across jobs.
	allocated := 0
	for ji := range jobs {
		n := int(math.Floor(float64(opts.Photons) * (jobs[ji].weight / totalWeight)))
		jobs[ji].photons = n
		allocated += n
	}
	for ji := range jobs {
		if jobs[ji].photons == 0 && allocated < opts.Photons {
			jobs[ji].photons = 1
			allocated++
		}
	}
	// Distribute any rounding remainder to the highest-weight job.
	if allocated < opts.Photons {
		best := 0
		for ji := 1; ji < len(jobs); ji++ {
			if jobs[ji].weight > jobs[best].weight {
				best = ji
			}
		}
		jobs[best].photons += opts.Photons - allocated
	}

	// Build fixed-size work chunks so the resulting photon slice is identical for any Workers.
	type chunkTask struct {
		jobIdx int
		start  int
		end    int
	}
	var chunks []chunkTask
	for ji := range jobs {
		n := jobs[ji].photons
		for s := 0; s < n; s += causticChunkSize {
			chunks = append(chunks, chunkTask{jobIdx: ji, start: s, end: min(s+causticChunkSize, n)})
		}
	}
	chunkOut := make([][]causticPhoton, len(chunks))

	runChunk := func(ci int) {
		ct := chunks[ci]
		job := &jobs[ct.jobIdx]
		tgt := &targets[job.targetIdx]
		l := &rt.lights[job.lightIdx]
		local := make([]causticPhoton, 0, ct.end-ct.start)
		for p := ct.start; p < ct.end; p++ {
			rng := newTexelRNG(seed, causticRNGDomain, uint64(ct.jobIdx), uint64(p))
			rt.traceCausticPhoton(l, job, tgt, opts.MaxBounces, &rng, &local)
		}
		chunkOut[ci] = local
	}

	numWorkers := min(max(workers, 1), len(chunks))
	if numWorkers <= 1 {
		for ci := range chunks {
			runChunk(ci)
		}
	} else {
		ch := make(chan int, len(chunks))
		for ci := range chunks {
			ch <- ci
		}
		close(ch)
		var wg sync.WaitGroup
		wg.Add(numWorkers)
		for range numWorkers {
			go func() {
				defer wg.Done()
				for ci := range ch {
					runChunk(ci)
				}
			}()
		}
		wg.Wait()
	}

	totalPhotons := 0
	for _, s := range chunkOut {
		totalPhotons += len(s)
	}
	cm := &causticMap{
		refractiveMats: refractiveMats,
	}
	if totalPhotons == 0 {
		return cm
	}

	rawPhotons := make([]causticPhoton, 0, totalPhotons)
	for _, s := range chunkOut {
		rawPhotons = append(rawPhotons, s...)
	}

	// Determine gather radius automatically if unset.
	radius := opts.GatherRadius
	if radius == 0 {
		var weightedRadius float64
		for ji := range jobs {
			weightedRadius += float64(targets[jobs[ji].targetIdx].radius) * jobs[ji].weight
		}
		meanTargetRadius := weightedRadius / totalWeight
		avgPhotonsPerTarget := max(float64(opts.Photons)/float64(len(targets)), 1)
		frac := math3d.Clamp(float32(10.0/math.Sqrt(avgPhotonsPerTarget)), 0.005, 0.25)
		radius = max(float32(meanTargetRadius)*frac, 1e-4)
	}

	cm.buildGrid(rawPhotons, radius)
	return cm
}

func sanitizeColor(c math3d.Vec3) math3d.Vec3 {
	return math3d.Vec3{
		X: nonNegativeOrZero(c.X),
		Y: nonNegativeOrZero(c.Y),
		Z: nonNegativeOrZero(c.Z),
	}
}

func sanitizeRange(r float32) float32 {
	if !isFinite32(r) || r <= 0 {
		return 0
	}
	return r
}

func upstreamDistance(box math3d.AABB, center, lightDir math3d.Vec3, radius float32) float32 {
	// Project every corner of scene bounds onto -lightDir relative to center so the ray
	// originates strictly behind all potential occluders in the scene.
	back := lightDir.Scale(-1)
	maxProj := float32(0)
	if !box.Empty() {
		xs := [2]float32{box.Min.X, box.Max.X}
		ys := [2]float32{box.Min.Y, box.Max.Y}
		zs := [2]float32{box.Min.Z, box.Max.Z}
		for _, x := range xs {
			for _, y := range ys {
				for _, z := range zs {
					p := math3d.Vec3{X: x, Y: y, Z: z}.Sub(center).Dot(back)
					if p > maxProj {
						maxProj = p
					}
				}
			}
		}
	}
	return maxProj + radius + 1
}

func sampleUniformCone(axis math3d.Vec3, cosMax, u1, u2 float32) math3d.Vec3 {
	cosT := 1 - float64(u1)*(1-float64(cosMax))
	sinT := math.Sqrt(max(1-cosT*cosT, 0))
	phi := 2 * math.Pi * float64(u2)
	t, b := orthonormalBasis(axis)
	d := t.Scale(float32(sinT * math.Cos(phi))).Add(b.Scale(float32(sinT * math.Sin(phi)))).Add(axis.Scale(float32(cosT)))
	if l := d.Len(); l > 1e-8 {
		return d.Scale(1 / l)
	}
	return axis
}

func pointRangeWindow(dist, lightRange float32) float32 {
	if !(lightRange > 0) {
		return 1
	}
	if dist >= lightRange {
		return 0
	}
	ratio := dist / lightRange
	ratio2 := ratio * ratio
	w := math3d.Clamp(1-ratio2*ratio2, 0, 1)
	return w * w
}

func (rt *rayTracer) traceCausticPhoton(l *StaticLight, job *causticJob, tgt *causticTarget, maxBounces int, rng *texelRNG, out *[]causticPhoton) {
	lColor := sanitizeColor(l.Color)
	var r Ray
	var flux math3d.Vec3
	maxFirstT := float32(math.Inf(1))
	hasRange := false
	lRange := sanitizeRange(l.Range)

	switch l.Kind {
	case LightPoint:
		dir := sampleUniformCone(job.coneAxis, job.coneCosMax, rng.float32(), rng.float32())
		r = Ray{Origin: l.Position, Dir: dir}
		flux = lColor.Scale(l.Intensity * job.solidAngle / float32(job.photons))
		if lRange > 0 {
			maxFirstT = lRange
			hasRange = true
		}
	case LightSpot:
		dir := sampleUniformCone(job.coneAxis, job.coneCosMax, rng.float32(), rng.float32())
		spotDir := l.Direction.Norm()
		coneAtten := spotConeAttenuation(l, spotDir, dir.Scale(-1))
		if !(coneAtten > 0) {
			return
		}
		r = Ray{Origin: l.Position, Dir: dir}
		flux = lColor.Scale(l.Intensity * coneAtten * job.solidAngle / float32(job.photons))
		if lRange > 0 {
			maxFirstT = lRange
			hasRange = true
		}
	case LightDirectional:
		dir := job.coneAxis
		if l.Angle > 0 && isFinite32(l.Angle) {
			toLight, ok := sampleSunLight(l, rng)
			if !ok {
				return
			}
			dir = toLight.Scale(-1)
		}
		t, b := orthonormalBasis(dir)
		rad := tgt.radius * float32(math.Sqrt(float64(rng.float32())))
		phi := 2 * math.Pi * float64(rng.float32())
		offset := t.Scale(rad * float32(math.Cos(phi))).Add(b.Scale(rad * float32(math.Sin(phi))))
		origin := tgt.center.Sub(dir.Scale(job.upstreamDist)).Add(offset)
		r = Ray{Origin: origin, Dir: dir}
		flux = lColor.Scale(l.Intensity * job.diskArea / float32(job.photons))
	default:
		return
	}

	if !(flux.X > 0 || flux.Y > 0 || flux.Z > 0) || !isFiniteVec3(flux) {
		return
	}

	// First hit must land on this job's target mesh so overlapping targets partition first hits disjointly without double-counting.
	hit, ok := rt.bvh.intersectShadow(r, shadowTMin, maxFirstT)
	if !ok || hit.MatIdx != tgt.matIdx {
		return
	}
	pathDist := hit.T
	specularBounces := 0

	for {
		tri := &rt.tris[hit.TriIdx]
		if tri.shadowOnly {
			return
		}
		mat := &rt.materials[hit.MatIdx]
		if mat.Unlit {
			return
		}

		wi := r.Dir.Scale(-1)
		n, fn := hit.Normal, hit.FaceNormal
		if n.Dot(wi) <= 0 {
			n = fn
		}
		backFace := tri.faceNormal.Dot(r.Dir) > 0

		// Inside a transmissive solid: apply volume absorption, then reflect by exact Fresnel (including TIR) or refract out.
		if mat.Transmission > 0 && backFace && !mat.DoubleSided {
			if specularBounces >= maxBounces {
				return
			}
			flux = mulVec3(flux, volumeAbsorption(mat, hit.T))
			rough := unitOrZero(mat.Roughness)
			var h math3d.Vec3
			var alpha float32
			if rough <= causticSmoothRoughness {
				h = n
			} else {
				alpha = rough * rough
				h = sampleGGXVisibleNormal(n, wi, alpha, rng.float32(), rng.float32())
			}
			ior := effectiveIOR(mat.IOR)
			var nextDir math3d.Vec3
			if rng.float32() < fresnelDielectric(wi.Dot(h), 1/ior) {
				nextDir = reflectDir(wi, h)
				if nextDir.Dot(fn) <= 0 {
					return
				}
				r = Ray{Origin: hit.Pos.Add(fn.Scale(causticPhotonBias)), Dir: nextDir}
			} else {
				tDir, ok := refractDir(wi, h, ior)
				if !ok || tDir.Dot(fn) >= 0 {
					return
				}
				nextDir = tDir
				r = Ray{Origin: hit.Pos.Sub(fn.Scale(causticPhotonBias)), Dir: nextDir}
			}
			if alpha > 0 {
				flux = flux.Scale(smithG1(float32(math.Abs(float64(n.Dot(nextDir)))), alpha))
			}
			specularBounces++
		} else {
			// Front face (or double-sided surface).
			var base math3d.Vec3
			var metal, rough, tr float32
			if rt.mapsFor(hit.MatIdx) != nil {
				sp := rt.shade(&hit, tri, r, n)
				base = math3d.Vec3{
					X: nonNegativeOrZero(sp.base.X),
					Y: nonNegativeOrZero(sp.base.Y),
					Z: nonNegativeOrZero(sp.base.Z),
				}
				metal = unitOrZero(sp.metallic)
				rough = unitOrZero(sp.roughness)
				tr = unitOrZero(sp.transmission)
				if sp.n.Dot(wi) > 0 {
					n = sp.n
				}
			} else {
				base = sanitizeColor(mat.BaseColor)
				metal = unitOrZero(mat.Metallic)
				rough = unitOrZero(mat.Roughness)
				tr = unitOrZero(mat.Transmission)
			}
			cc := unitOrZero(mat.Clearcoat)
			ccRough := unitOrZero(mat.ClearcoatRoughness)

			hasDiffuse := (1-metal)*(1-tr) > 1e-4
			canRefract := tr > 0 && rough <= causticMaxRefractiveRoughness
			canReflect := rough <= causticMaxReflectiveRoughness && (metal >= 0.2 || tr > 0)
			canCoat := cc >= 0.2 && ccRough <= causticMaxReflectiveRoughness

			// Deposit photon on diffuse receiver after at least one specular bounce.
			if specularBounces > 0 && hasDiffuse {
				depFlux := flux
				if hasRange {
					w := pointRangeWindow(pathDist, lRange)
					if w > 0 {
						depFlux = depFlux.Scale(w)
					} else {
						depFlux = math3d.Vec3{}
					}
				}
				if isFiniteVec3(depFlux) && (depFlux.X > 0 || depFlux.Y > 0 || depFlux.Z > 0) {
					*out = append(*out, causticPhoton{
						pos:    hit.Pos,
						wi:     wi,
						normal: n,
						flux:   depFlux,
					})
				}
				if !canRefract && !canReflect && !canCoat {
					return
				}
			}
			if specularBounces >= maxBounces {
				return
			}

			cosI := math3d.Clamp(n.Dot(wi), 1e-4, 1)
			ior := effectiveIOR(mat.IOR)
			fDielectric := fresnelDielectric(cosI, ior)
			fMetal := schlick(base, cosI)
			ccF := cc * schlickScalar(0.04, cosI)
			ccAtten := 1 - ccF

			var pTrans, pSpec, pCoat float32
			if canRefract {
				pTrans = (1 - metal) * tr * ccAtten * max(1-fDielectric, 0)
			}
			var wSpec math3d.Vec3
			if canReflect {
				dSpec := (1 - metal) * fDielectric * ccAtten
				wSpec = math3d.Vec3{
					X: dSpec + metal*fMetal.X*ccAtten,
					Y: dSpec + metal*fMetal.Y*ccAtten,
					Z: dSpec + metal*fMetal.Z*ccAtten,
				}
				pSpec = max(wSpec.X, max(wSpec.Y, wSpec.Z))
			}
			if canCoat {
				pCoat = ccF
			}

			totalP := pTrans + pSpec + pCoat
			if !(totalP > 1e-6) {
				return
			}
			scaleP := float32(1)
			if totalP > 1 {
				scaleP = 1 / totalP
				pTrans *= scaleP
				pSpec *= scaleP
				pCoat *= scaleP
			}

			u := rng.float32()
			switch {
			case u < pTrans:
				var h math3d.Vec3
				var alpha float32
				if rough <= causticSmoothRoughness {
					h = n
				} else {
					alpha = rough * rough
					h = sampleGGXVisibleNormal(n, wi, alpha, rng.float32(), rng.float32())
				}
				tDir, ok := refractDir(wi, h, 1/ior)
				if !ok || tDir.Dot(fn) >= 0 {
					return
				}
				w := base.Scale(1 / scaleP)
				if alpha > 0 {
					fh := fresnelDielectric(math3d.Clamp(wi.Dot(h), 0, 1), ior)
					w = w.Scale(max(1-fh, 0) / max(1-fDielectric, 1e-4) * smithG1(-n.Dot(tDir), alpha))
				}
				flux = mulVec3(flux, w)
				r = Ray{Origin: hit.Pos.Sub(fn.Scale(causticPhotonBias)), Dir: tDir}
				specularBounces++
			case u < pTrans+pSpec:
				var h math3d.Vec3
				var alpha float32
				if rough <= causticSmoothRoughness {
					h = n
				} else {
					alpha = rough * rough
					h = sampleGGXVisibleNormal(n, wi, alpha, rng.float32(), rng.float32())
				}
				nextDir := reflectDir(wi, h)
				if nextDir.Dot(fn) <= 0 || nextDir.Dot(n) <= 0 {
					return
				}
				w := wSpec.Scale(1 / pSpec)
				if alpha > 0 {
					w = w.Scale(smithG1(n.Dot(nextDir), alpha))
				}
				flux = mulVec3(flux, w)
				r = Ray{Origin: hit.Pos.Add(fn.Scale(causticPhotonBias)), Dir: nextDir}
				specularBounces++
			case u < pTrans+pSpec+pCoat:
				var h math3d.Vec3
				var alpha float32
				if ccRough <= causticSmoothRoughness {
					h = n
				} else {
					alpha = ccRough * ccRough
					h = sampleGGXVisibleNormal(n, wi, alpha, rng.float32(), rng.float32())
				}
				nextDir := reflectDir(wi, h)
				if nextDir.Dot(fn) <= 0 || nextDir.Dot(n) <= 0 {
					return
				}
				w := float32(1) / scaleP
				if alpha > 0 {
					w *= smithG1(n.Dot(nextDir), alpha)
				}
				flux = flux.Scale(w)
				r = Ray{Origin: hit.Pos.Add(fn.Scale(causticPhotonBias)), Dir: nextDir}
				specularBounces++
			default:
				return
			}
		}

		if !isFiniteVec3(flux) || (flux.X < 1e-9 && flux.Y < 1e-9 && flux.Z < 1e-9) {
			return
		}
		nextHit, ok := rt.bvh.intersectShadow(r, causticPhotonTMin, float32(math.Inf(1)))
		if !ok {
			return
		}
		hit = nextHit
		pathDist += hit.T
	}
}

func causticCellHash(ix, iy, iz int32, mask uint32) uint32 {
	h := uint32(ix)*73856093 ^ uint32(iy)*19349663 ^ uint32(iz)*83492791
	h ^= h >> 16
	return h & mask
}

func causticCellCoord(v, invCellSize float32) (int32, bool) {
	f := math.Floor(float64(v) * float64(invCellSize))
	if math.IsNaN(f) || math.IsInf(f, 0) || f < -1e8 || f > 1e8 {
		return 0, false
	}
	return int32(f), true
}

func (cm *causticMap) buildGrid(raw []causticPhoton, radius float32) {
	cm.radius = radius
	cm.radiusSq = radius * radius
	cm.invRadiusSq = 1 / cm.radiusSq
	// Cell size = 2*radius ensures any query sphere of radius R overlaps at most 2 cells per axis (8 cells total).
	cm.invCellSize = 1 / (2 * radius)
	cm.kernelNorm = 2 * invPi * cm.invRadiusSq
	cm.normalThickness = 0.35 * radius

	numBuckets := uint32(1024)
	for numBuckets < uint32(len(raw)) && numBuckets < (1<<20) {
		numBuckets <<= 1
	}
	cm.bucketMask = numBuckets - 1
	counts := make([]uint32, numBuckets)
	valid := make([]bool, len(raw))
	hashes := make([]uint32, len(raw))
	kept := 0
	for i := range raw {
		p := &raw[i]
		ix, okX := causticCellCoord(p.pos.X, cm.invCellSize)
		iy, okY := causticCellCoord(p.pos.Y, cm.invCellSize)
		iz, okZ := causticCellCoord(p.pos.Z, cm.invCellSize)
		if !okX || !okY || !okZ {
			continue
		}
		h := causticCellHash(ix, iy, iz, cm.bucketMask)
		hashes[i] = h
		valid[i] = true
		counts[h]++
		kept++
	}
	if kept == 0 {
		return
	}

	cm.bucketStart = make([]uint32, numBuckets)
	cm.bucketEnd = make([]uint32, numBuckets)
	var offset uint32
	for b := range numBuckets {
		cm.bucketStart[b] = offset
		offset += counts[b]
		cm.bucketEnd[b] = offset
	}

	cursor := make([]uint32, numBuckets)
	copy(cursor, cm.bucketStart)
	cm.photons = make([]causticPhoton, kept)
	// Preserve deterministic input photon order inside every bucket.
	for i := range raw {
		if !valid[i] {
			continue
		}
		b := hashes[i]
		cm.photons[cursor[b]] = raw[i]
		cursor[b]++
	}
}

// gather estimates reflected caustic radiance at pos with shading normal n, face normal fn,
// view direction v, and surface s (or normal-mapped microsurface ms) using a flux-conserving
// Epanechnikov kernel over stored caustic photons within cm.radius.
func (cm *causticMap) gather(pos, n, fn, v math3d.Vec3, s *surface, ms *microsurface) math3d.Vec3 {
	if cm.empty() || !isFiniteVec3(pos) {
		return math3d.Vec3{}
	}
	r := cm.radius
	x0, okX0 := causticCellCoord(pos.X-r, cm.invCellSize)
	x1, okX1 := causticCellCoord(pos.X+r, cm.invCellSize)
	y0, okY0 := causticCellCoord(pos.Y-r, cm.invCellSize)
	y1, okY1 := causticCellCoord(pos.Y+r, cm.invCellSize)
	z0, okZ0 := causticCellCoord(pos.Z-r, cm.invCellSize)
	z1, okZ1 := causticCellCoord(pos.Z+r, cm.invCellSize)
	if !okX0 || !okX1 || !okY0 || !okY1 || !okZ0 || !okZ1 {
		return math3d.Vec3{}
	}

	var visited [27]uint32
	nVisited := 0
	var out math3d.Vec3

	for ix := x0; ix <= x1; ix++ {
		for iy := y0; iy <= y1; iy++ {
			for iz := z0; iz <= z1; iz++ {
				b := causticCellHash(ix, iy, iz, cm.bucketMask)
				seen := false
				for k := range nVisited {
					if visited[k] == b {
						seen = true
						break
					}
				}
				if seen {
					continue
				}
				if nVisited < len(visited) {
					visited[nVisited] = b
					nVisited++
				}
				start, end := cm.bucketStart[b], cm.bucketEnd[b]
				for idx := start; idx < end; idx++ {
					p := &cm.photons[idx]
					if p.normal.Dot(n) <= 0.5 {
						continue
					}
					delta := p.pos.Sub(pos)
					d2 := delta.LenSq()
					if d2 >= cm.radiusSq {
						continue
					}
					if float32(math.Abs(float64(delta.Dot(n)))) > cm.normalThickness {
						continue
					}
					cosI := n.Dot(p.wi)
					if cosI <= 1e-4 || fn.Dot(p.wi) <= 0 {
						continue
					}
					kWeight := cm.kernelNorm * (1 - d2*cm.invRadiusSq)
					var f math3d.Vec3
					if ms != nil {
						f = ms.evalCos(p.wi).Scale(1 / cosI)
					} else {
						f = s.evalReflect(n, v, p.wi)
						if s.pSub > 0 {
							f = f.Add(s.subEvalCos(n, p.wi).Scale(1 / cosI))
						}
					}
					out = out.Add(mulVec3(f, p.flux.Scale(kWeight)))
				}
			}
		}
	}
	return out
}
