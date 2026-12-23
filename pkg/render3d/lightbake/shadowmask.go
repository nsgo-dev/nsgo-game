package lightbake

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"math"
	"path"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

// MaxShadowmaskChannels is the maximum number of mixed lights packed into one RGBA8 shadowmask atlas (R, G, B, A).
const MaxShadowmaskChannels = render3d.MaxShadowmaskChannels

// ShadowmaskLight pairs a scene light object ID with its baked [StaticLight] definition for mixed/shadowmask baking.
type ShadowmaskLight struct {
	// ID is the scene object ID written to LightmapAtlasDoc.ShadowmaskLights for this channel.
	ID string
	// Light holds the world-space light transform, shape, and color/intensity used for static shadow occlusion and indirect GI bounces.
	Light StaticLight
}

// ShadowmaskAtlas holds the baked 4-channel linear visibility buffer produced for one atlas alongside [AtlasData].
type ShadowmaskAtlas struct {
	Width  int
	Height int
	// Lights lists up to MaxShadowmaskChannels mixed light IDs in RGBA channel order.
	Lights []string
	// Mask stores row-major linear static visibility [0, 1] for channels R/G/B/A (unused channels hold 1.0).
	Mask  [][4]float32
	Valid []bool
}

// BakeShadowmask bakes lightmaps for scene together with 4-channel static shadowmask atlases for mixedLights.
// Static lights in scene.Lights contribute both direct lighting and indirect bounces to the irradiance lightmap.
// Mixed lights in mixedLights (directional, point, or spot; area lights are refused because real-time lightmap
// pipelines only evaluate directional, point, and spot lights) contribute ONLY indirect bounces to the irradiance
// lightmap (avoiding direct diffuse double-counting because mixed lights remain active in real time) and have
// their static shadow occlusion baked into the R/G/B/A channels of the returned shadowmask atlases (up to
// MaxShadowmaskChannels lights).
func BakeShadowmask(scene *Scene, mixedLights []ShadowmaskLight, opts Options) (*LowLevelBakeResult, []ShadowmaskAtlas, error) {
	if scene == nil {
		return nil, nil, fmt.Errorf("lightbake: nil scene")
	}
	opts, err := opts.normalized()
	if err != nil {
		return nil, nil, err
	}
	seenMixed := make(map[string]bool, len(mixedLights))
	for i, ml := range mixedLights {
		id := strings.TrimSpace(ml.ID)
		if id == "" {
			return nil, nil, fmt.Errorf("lightbake: mixedLights[%d] has empty ID", i)
		}
		if seenMixed[ml.ID] {
			return nil, nil, fmt.Errorf("lightbake: duplicate mixed light ID %q", ml.ID)
		}
		seenMixed[ml.ID] = true
		if ml.Light.Kind == LightArea {
			return nil, nil, fmt.Errorf("lightbake: mixed light %q has kind area; shadowmask baking supports directional, point, and spot lights", ml.ID)
		}
	}
	if len(scene.Meshes) == 0 {
		return &LowLevelBakeResult{}, nil, nil
	}

	// 1. Unwrap meshes lacking UV2 (or when ForceUnwrap is set) and compute object UV2 grid sizes.
	bakedObjs := make([]BakedObject, len(scene.Meshes))
	objSizes := make([][2]int, len(scene.Meshes))
	objUV2s := make([][]math3d.Vec2, len(scene.Meshes))
	objPerCorner := make([]bool, len(scene.Meshes))

	maxObjSize := max(minChartTexels, opts.Resolution-2*opts.Padding)
	for i := range scene.Meshes {
		sm := &scene.Meshes[i]
		if err := sm.Mesh.Validate(); err != nil {
			return nil, nil, fmt.Errorf("lightbake: object %q part %d invalid mesh: %w", sm.Object, sm.Part, err)
		}
		world := sm.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		tScale := sm.TexelScale
		if !isFinite32(tScale) || tScale < 0 {
			return nil, nil, fmt.Errorf("lightbake: object %q part %d texelScale %v must be finite and non-negative", sm.Object, sm.Part, tScale)
		}
		if tScale == 0 {
			tScale = 1
		}
		effTPU := opts.TexelsPerUnit * tScale
		if sm.HasUV2 && !opts.ForceUnwrap && len(sm.Mesh.UV2s) == len(sm.Mesh.Positions) {
			area := meshWorldArea(sm.Mesh, world)
			sideF := math.Ceil(math.Sqrt(float64(area)) * float64(effTPU))
			side := maxObjSize
			if !math.IsNaN(sideF) && !math.IsInf(sideF, 0) && sideF < float64(maxObjSize) {
				side = max(minChartTexels*2, int(sideF))
			}
			objSizes[i] = [2]int{side, side}
			objUV2s[i] = sm.Mesh.UV2s
			bakedObjs[i] = BakedObject{
				Object:       sm.Object,
				Part:         sm.Part,
				UsedTexCoord: true,
			}
			continue
		}
		unwrapped, err := UnwrapMesh(sm.Mesh, world, effTPU, opts.Padding, maxObjSize)
		if err != nil {
			return nil, nil, fmt.Errorf("lightbake: object %q part %d: %w", sm.Object, sm.Part, err)
		}
		objSizes[i] = [2]int{unwrapped.Width, unwrapped.Height}
		objUV2s[i] = unwrapped.UV2
		objPerCorner[i] = unwrapped.PerCorner
		bakedObjs[i] = BakedObject{
			Object:       sm.Object,
			Part:         sm.Part,
			GeneratedUV2: unwrapped.UV2,
			PerCorner:    unwrapped.PerCorner,
			Charts:       unwrapped.Charts,
		}
	}

	// 2. Pack all objects into Resolution x Resolution atlases.
	placements, numAtlases := packObjectsIntoAtlases(objSizes, opts.Resolution, opts.Padding)
	for i := range bakedObjs {
		bakedObjs[i].AtlasIndex = placements[i].AtlasIndex
		bakedObjs[i].Scale = placements[i].Scale
		bakedObjs[i].Offset = placements[i].Offset
	}

	// 3. Build world-space BVH triangles and emissive CDF.
	materials := make([]Material, len(scene.Meshes))
	var bvhTris []bvhTriangle
	type triAtlasInfo struct {
		atlasIdx int
		chartID  int32
		uv0, uv1 math3d.Vec2
		uv2      math3d.Vec2
	}
	var triAtlas []triAtlasInfo

	nextChartID := int32(1)
	surf := newSurfaceMaps(len(scene.Meshes))
	for i := range scene.Meshes {
		sm := &scene.Meshes[i]
		materials[i] = sm.Material
		world := sm.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		ma := surf.addMesh(i, sm, world)

		m := sm.Mesh
		triCount := len(m.Positions) / 3
		if len(m.Indices) > 0 {
			triCount = len(m.Indices) / 3
		}
		triChart := make([]int32, triCount)
		if len(bakedObjs[i].Charts) > 0 {
			for _, ch := range bakedObjs[i].Charts {
				cid := nextChartID
				nextChartID++
				for _, t := range ch.Triangles {
					if t >= 0 && t < triCount {
						triChart[t] = cid
					}
				}
			}
		} else {
			cid := nextChartID
			nextChartID++
			for t := range triCount {
				triChart[t] = cid
			}
		}

		uv2Data := objUV2s[i]
		perCorner := objPerCorner[i]
		pl := placements[i]
		mirrored := world.Mat3().Det() < 0
		forEachWorldTriangle(m, world, mirrored, func(t int, idx [3]uint32, tri bvhTriangle) {
			var luv [3]math3d.Vec2
			for k := range 3 {
				var raw math3d.Vec2
				if perCorner {
					c := k
					if mirrored && k > 0 {
						c = 3 - k
					}
					raw = uv2Data[t*3+c]
				} else if int(idx[k]) < len(uv2Data) {
					raw = uv2Data[idx[k]]
				}
				luv[k] = math3d.Vec2{
					X: raw.X*pl.Scale[0] + pl.Offset[0],
					Y: raw.Y*pl.Scale[1] + pl.Offset[1],
				}
			}
			tri.matIdx = i
			tri.doubleSided = sm.Material.DoubleSided
			tri.alphaTested = ma.alphaTested()
			tri.effect = sm.Material.isEffect()
			tri.origIdx = len(bvhTris)
			surf.addTri(&ma, len(bvhTris), idx)
			bvhTris = append(bvhTris, tri)
			triAtlas = append(triAtlas, triAtlasInfo{
				atlasIdx: pl.AtlasIndex,
				chartID:  triChart[t],
				uv0:      luv[0],
				uv1:      luv[1],
				uv2:      luv[2],
			})
		})
	}

	bvh := buildBVH(bvhTris)
	surf.attach(bvh)
	bvh.seeThroughEffects = true
	emissives, totalEmissiveFlux := buildEmissiveTable(bvhTris, materials, false)

	// 4. Rasterize static triangles into per-atlas texel G-buffers.
	res := opts.Resolution
	gbufs := make([][]texelSample, numAtlases)
	for ai := range numAtlases {
		gbufs[ai] = make([]texelSample, res*res)
	}
	for ti := range bvhTris {
		t := &bvhTris[ti]
		info := triAtlas[ti]
		rasterizeTriangleTexels(gbufs[info.atlasIdx], res, res, t, info.uv0, info.uv1, info.uv2, info.chartID)
	}

	// Build direct tracer (static lights only) and indirect bounce tracer (static + mixed lights)
	// so mixed lights contribute indirect GI bounce without double-counting direct diffuse.
	allBounceLights := make([]StaticLight, 0, len(scene.Lights)+len(mixedLights))
	allBounceLights = append(allBounceLights, scene.Lights...)
	for i := range mixedLights {
		allBounceLights = append(allBounceLights, mixedLights[i].Light)
	}
	rtDirect := &rayTracer{
		bvh:               bvh,
		tris:              bvhTris,
		materials:         materials,
		maps:              bvh.maps,
		triData:           bvh.triData,
		lights:            scene.Lights,
		spotCookies:       buildSpotCookies(scene.Lights),
		sky:               &scene.Sky,
		emissives:         emissives,
		totalEmissiveFlux: totalEmissiveFlux,
		opts:              opts,
	}
	rtIndirect := &rayTracer{
		bvh:               bvh,
		tris:              bvhTris,
		materials:         materials,
		maps:              bvh.maps,
		triData:           bvh.triData,
		lights:            allBounceLights,
		spotCookies:       buildSpotCookies(allBounceLights),
		sky:               &scene.Sky,
		emissives:         emissives,
		totalEmissiveFlux: totalEmissiveFlux,
		opts:              opts,
	}

	channelCount := min(len(mixedLights), MaxShadowmaskChannels)
	channelLights := make([]StaticLight, channelCount)
	channelIDs := make([]string, channelCount)
	for c := range channelCount {
		channelLights[c] = mixedLights[c].Light
		channelIDs[c] = mixedLights[c].ID
	}
	smSamples := opts.ShadowmaskSamples
	if smSamples <= 0 {
		smSamples = min(opts.Samples, 16)
	}
	if smSamples < 1 {
		smSamples = 1
	}

	// 5. Trace every covered texel in parallel with deterministic per-texel RNG seeds.
	atlases := make([]AtlasData, numAtlases)
	smAtlases := make([]ShadowmaskAtlas, numAtlases)
	totalCovered := 0

	for ai := range numAtlases {
		gb := gbufs[ai]
		irr := make([]math3d.Vec3, res*res)
		valid := make([]bool, res*res)
		var dirBuf []math3d.Vec3
		var dirWeight []float32
		if opts.Directional {
			dirBuf = make([]math3d.Vec3, res*res)
			dirWeight = make([]float32, res*res)
		}
		var maskBuf [][4]float32
		if channelCount > 0 {
			maskBuf = make([][4]float32, res*res)
			for i := range maskBuf {
				maskBuf[i] = [4]float32{1, 1, 1, 1}
			}
		}

		var wg sync.WaitGroup
		rowCh := make(chan int, res)
		for y := range res {
			rowCh <- y
		}
		close(rowCh)

		workers := min(opts.Workers, res)
		wg.Add(workers)
		for range workers {
			go func() {
				defer wg.Done()
				for y := range rowCh {
					rowOff := y * res
					for x := range res {
						idx := rowOff + x
						ts := &gb[idx]
						if ts.priority == 0 {
							continue
						}
						valid[idx] = true
						rng := newTexelRNG(opts.Seed, uint64(ai), uint64(y), uint64(x))
						col, domDir, domCoh := integrateMixedTexel(rtDirect, rtIndirect, ts, &rng)
						irr[idx] = col
						if opts.Directional {
							dirBuf[idx] = domDir
							dirWeight[idx] = domCoh
						}
						if channelCount > 0 {
							smRng := newTexelRNG(opts.Seed^0x5a17d03a5b19c421, uint64(ai), uint64(y), uint64(x))
							maskBuf[idx] = traceShadowmaskTexel(bvh, ts, channelLights, smSamples, &smRng)
						}
					}
				}
			}()
		}
		wg.Wait()

		for _, v := range valid {
			if v {
				totalCovered++
			}
		}

		// 6. Denoise irradiance before dilation.
		switch opts.Denoise {
		case DenoiseATrous:
			irr = denoiseATrous(irr, gb, res, res, opts.DenoiseIterations)
		case DenoiseBilateral:
			irr = denoiseBilateral(irr, gb, res, res)
		}

		// 7. Dilate irradiance, direction, and shadowmask across chart seams.
		if opts.Dilation > 0 {
			dilateAtlas(irr, dirBuf, dirWeight, valid, res, res, opts.Dilation)
			if channelCount > 0 {
				dilateShadowmask(maskBuf, valid, res, res, opts.Dilation)
			}
		}

		atlases[ai] = AtlasData{
			Width:          res,
			Height:         res,
			Irradiance:     irr,
			Direction:      dirBuf,
			Directionality: dirWeight,
			Valid:          valid,
		}
		if channelCount > 0 {
			ids := make([]string, len(channelIDs))
			copy(ids, channelIDs)
			smAtlases[ai] = ShadowmaskAtlas{
				Width:  res,
				Height: res,
				Lights: ids,
				Mask:   maskBuf,
				Valid:  valid,
			}
		}
	}

	return &LowLevelBakeResult{
		Atlases: atlases,
		Objects: bakedObjs,
		BVH:     bvh,
		Stats: Stats{
			Atlases:         numAtlases,
			Objects:         len(bakedObjs),
			StaticTriangles: len(bvhTris),
			CoveredTexels:   totalCovered,
		},
	}, smAtlases, nil
}

// integrateMixedTexel evaluates bounce-0 direct lighting using rtDirect (static lights + emissives only)
// and indirect bounces >= 1 using rtIndirect (static + mixed lights + emissives + sky).
func integrateMixedTexel(rtDirect, rtIndirect *rayTracer, ts *texelSample, rng *texelRNG) (irr, domDir math3d.Vec3, coherence float32) {
	p := ts.worldPos
	n := ts.normal
	fn := ts.faceNormal
	samples := rtDirect.opts.Samples
	bounces := rtDirect.opts.Bounces

	// Bounce 0: static direct analytical lights only (mixed lights are evaluated in real time).
	directLight, dirSum, lumSum := rtDirect.evalDirectLights(p, n, fn)

	gridN := int(math.Round(math.Sqrt(float64(samples))))
	useSquareGrid := gridN > 0 && gridN*gridN == samples
	var invGrid float32
	var cpU1, cpU2 float64
	if useSquareGrid {
		invGrid = 1.0 / float32(gridN)
	} else {
		cpU1 = float64(rng.float32())
		cpU2 = float64(rng.float32())
	}
	const (
		r2Alpha1 = 0.7548776662466927
		r2Alpha2 = 0.5698402909980532
	)

	var emissiveAccum math3d.Vec3
	var indirectAccum math3d.Vec3
	var indDirSum math3d.Vec3
	var indLumSum float32

	for s := range samples {
		if len(rtDirect.emissives) > 0 {
			ec, eDir := rtDirect.sampleDirectEmissive(p, n, fn, rng)
			emissiveAccum = emissiveAccum.Add(ec)
			if rtDirect.opts.Directional {
				el := luminance(ec)
				indDirSum = indDirSum.Add(eDir.Scale(el))
				indLumSum += el
			}
		}

		// Area and soft sun direct NEE for static lights only.
		ac, aDir, aLum := rtDirect.sampleAreaLights(p, n, fn, rng)
		emissiveAccum = emissiveAccum.Add(ac)
		indDirSum = indDirSum.Add(aDir)
		indLumSum += aLum

		if bounces == 0 {
			continue
		}

		var u1, u2 float32
		if useSquareGrid {
			gx := s % gridN
			gy := s / gridN
			u1 = (float32(gx) + rng.float32()) * invGrid
			u2 = (float32(gy) + rng.float32()) * invGrid
		} else {
			f1 := cpU1 + float64(s+1)*r2Alpha1
			f2 := cpU2 + float64(s+1)*r2Alpha2
			u1 = float32(f1 - math.Floor(f1))
			u2 = float32(f2 - math.Floor(f2))
		}
		firstDir := sampleCosineHemisphere(n, u1, u2)
		if firstDir.Dot(fn) <= 0 {
			firstDir = sampleCosineHemisphere(fn, u1, u2)
		}

		// Indirect bounces >= 1 include both static and mixed lights for GI bounce.
		pathRad := rtIndirect.traceIndirectPath(p.Add(fn.Scale(rayNormalBias)), firstDir, bounces, rng)
		pathRad = clampRadianceMax(pathRad, maxIndirectClamp)
		indirectAccum = indirectAccum.Add(pathRad)
		if rtDirect.opts.Directional {
			pl := luminance(pathRad)
			indDirSum = indDirSum.Add(firstDir.Scale(pl))
			indLumSum += pl
		}
	}

	invS := 1.0 / float32(samples)
	directTotal := directLight.Add(emissiveAccum.Scale(invS))
	indirectTotal := indirectAccum.Scale(invS)

	if rtDirect.opts.AORadius > 0 && rtDirect.opts.AOStrength > 0 {
		ao := rtDirect.evalAO(p, n, fn, rng)
		aoFactor := 1 - rtDirect.opts.AOStrength*(1-ao)
		indirectTotal = indirectTotal.Scale(aoFactor)
	}

	irr = directTotal.Add(indirectTotal)
	if rtDirect.opts.Directional {
		totalDir := dirSum.Add(indDirSum.Scale(invS))
		totalLum := lumSum + indLumSum*invS
		if totalLum > 1e-6 {
			dlen := totalDir.Len()
			if dlen > 1e-6 {
				domDir = totalDir.Scale(1 / dlen)
				coherence = math3d.Clamp(dlen/totalLum, 0, 1)
			} else {
				domDir = n
			}
		} else {
			domDir = n
		}
	}
	return irr, domDir, coherence
}

// traceShadowmaskTexel computes static shadow visibility in [0, 1] for up to 4 mixed lights at ts.
// Unused channels remain 1.0.
func traceShadowmaskTexel(bvh *BVH, ts *texelSample, lights []StaticLight, softSamples int, rng *texelRNG) [4]float32 {
	out := [4]float32{1, 1, 1, 1}
	origin := ts.worldPos.Add(ts.faceNormal.Scale(rayNormalBias))
	for c := range lights {
		if c >= MaxShadowmaskChannels {
			break
		}
		l := &lights[c]
		out[c] = traceMixedLightVisibility(bvh, origin, ts.worldPos, ts.faceNormal, l, softSamples, rng)
	}
	return out
}

func traceMixedLightVisibility(bvh *BVH, origin, pos, fn math3d.Vec3, l *StaticLight, softSamples int, rng *texelRNG) float32 {
	if !(l.Intensity > 0) || !isFinite32(l.Intensity) {
		return 1
	}
	switch l.Kind {
	case LightDirectional:
		if l.Angle > 0 {
			n := max(softSamples, 1)
			vis := 0
			valid := 0
			for range n {
				toLight, ok := sampleSunLight(l, rng)
				if !ok {
					continue
				}
				valid++
				if fn.Dot(toLight) <= 0 {
					continue
				}
				if !bvh.Occluded(Ray{Origin: origin, Dir: toLight}, shadowTMin, float32(math.Inf(1))) {
					vis++
				}
			}
			if valid == 0 {
				return 1
			}
			return float32(vis) / float32(valid)
		}
		toLight, _, maxT, ok := punctualLight(l, pos)
		if !ok {
			return 1
		}
		if fn.Dot(toLight) <= 0 {
			return 0
		}
		if bvh.Occluded(Ray{Origin: origin, Dir: toLight}, shadowTMin, maxT) {
			return 0
		}
		return 1

	case LightPoint, LightSpot:
		toLight, _, maxT, ok := punctualLight(l, pos)
		if !ok {
			// Out of light range/cone: leave unoccluded so bilinear filtering at range boundaries never bleeds dark edges.
			return 1
		}
		if fn.Dot(toLight) <= 0 {
			return 0
		}
		if bvh.Occluded(Ray{Origin: origin, Dir: toLight}, shadowTMin, maxT) {
			return 0
		}
		return 1

	case LightArea:
		n := max(softSamples, 1)
		vis := 0
		valid := 0
		for range n {
			as, ok := sampleAreaLight(l, pos, rng)
			if !ok {
				continue
			}
			valid++
			if fn.Dot(as.toLight) <= 0 {
				continue
			}
			if !bvh.Occluded(Ray{Origin: origin, Dir: as.toLight}, shadowTMin, max(as.dist-rayNormalBias, shadowTMin)) {
				vis++
			}
		}
		if valid == 0 {
			return 1
		}
		return float32(vis) / float32(valid)

	default:
		return 1
	}
}

// sceneHasMixedLights reports whether doc declares any visible light with bake: mixed.
func sceneHasMixedLights(doc *sceneformat.SceneDoc) bool {
	if doc == nil {
		return false
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if l.Visible != nil && !*l.Visible {
			continue
		}
		if objectsHaveMixedLight(l.Objects) {
			return true
		}
	}
	return false
}

func objectsHaveMixedLight(objs []sceneformat.ObjectDoc) bool {
	for i := range objs {
		o := &objs[i]
		if o.Visible != nil && !*o.Visible {
			continue
		}
		if o.Light != nil && o.Light.Bake == sceneformat.LightBakeMixed {
			return true
		}
		if len(o.Children) > 0 && objectsHaveMixedLight(o.Children) {
			return true
		}
	}
	return false
}

// bakeSceneMixed executes [BakeScene] when doc contains one or more bake: mixed lights,
// baking static lights (direct + indirect), mixed lights (indirect bounce into irradiance +
// static occlusion into 4-channel linear RGBA8 shadowmask atlases), and writing ShadowmaskPath
// and ShadowmaskLights into the sidecar.
func bakeSceneMixed(doc *sceneformat.SceneDoc, resolver scenemodel.ModelResolver, scenePath string, opts Options) (*BakeResult, error) {
	root := scene3d.NewNode("")
	built, err := scenemodel.Build(doc, root, resolver)
	if err != nil {
		return nil, fmt.Errorf("lightbake: build scene: %w", err)
	}

	staticSettings := make(map[string]sceneformat.LightmapDoc)
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if l.Visible != nil && !*l.Visible {
			continue
		}
		sceneformat.WalkObjects(l.Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.Lightmap != nil && o.Lightmap.Static {
				staticSettings[o.ID] = *o.Lightmap
			}
			return true
		})
	}

	partCounters := make(map[string]int)
	var staticMeshes []StaticMesh
	staticBounds := math3d.AABBEmpty()
	ktx2Cache := make(map[*scenemodel.Texture]image.Image)

	for _, d := range built.Drawables {
		if d == nil || d.Node == nil || !d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled() {
			continue
		}
		lmDoc, isStatic := staticSettings[d.Object]
		if !isStatic {
			continue
		}
		world := d.Node.WorldMatrix()
		tScale := lmDoc.EffectiveTexelScale()
		for pi := range d.Parts {
			p := &d.Parts[pi]
			partIdx := partCounters[d.Object]
			partCounters[d.Object] = partIdx + 1
			mat := partMaterial(p)
			applyObjectColor(&mat, d)
			if err := decodeKTX2Textures(&mat, p, ktx2Cache); err != nil {
				return nil, fmt.Errorf("lightbake: object %q part %d: %w", d.Object, partIdx, err)
			}
			mesh := p.Mesh
			if mat.VertexColors && len(p.VertexColors) == len(mesh.Positions) {
				mesh.LinearColors = p.VertexColors
			}
			hasUV2 := len(p.Mesh.UV2s) == len(p.Mesh.Positions) && len(p.Mesh.UV2s) > 0
			staticMeshes = append(staticMeshes, StaticMesh{
				Object:     d.Object,
				Part:       partIdx,
				Mesh:       mesh,
				World:      world,
				Material:   mat,
				TexelScale: tScale,
				HasUV2:     hasUV2,
			})
			staticBounds = staticBounds.Union(p.Mesh.Bounds().Transform(world))
		}
	}

	if len(staticMeshes) == 0 {
		return nil, fmt.Errorf("lightbake: scene has no visible static objects marked lightmap.static: true")
	}

	sidecarPath := strings.TrimSpace(opts.SidecarPath)
	if sidecarPath == "" {
		if strings.TrimSpace(doc.Lightmaps) != "" {
			sidecarPath = strings.TrimSpace(doc.Lightmaps)
		} else if scenePath != "" {
			sidecarPath = render3d.LightmapSidecarPath(scenePath)
		} else {
			sidecarPath = "scene.lightmaps.yaml"
		}
	}
	if !validProjectPath(sidecarPath) {
		return nil, fmt.Errorf("lightbake: invalid sidecar path %q", sidecarPath)
	}
	stem := strings.TrimSuffix(sidecarPath, render3d.LightmapSidecarSuffix)
	if stem == sidecarPath {
		stem = strings.TrimSuffix(sidecarPath, path.Ext(sidecarPath))
	}
	if stem == "" || stem == "." || !validProjectPath(stem+".uv2.bin") {
		return nil, fmt.Errorf("lightbake: invalid sidecar path %q", sidecarPath)
	}

	var explicitProbeBounds bool
	probeBounds := staticBounds
	probeCounts := opts.ProbeCounts
	probeGridPath := stem + ".probes.yaml"
	if opts.GenerateProbeGrid {
		for _, lpg := range built.LightProbeGrids {
			if lpg == nil || (lpg.Node != nil && (!lpg.Node.EffectiveVisible() || !lpg.Node.EffectiveEnabled())) {
				continue
			}
			probeBounds = lpg.WorldBounds()
			probeCounts = lpg.Doc.EffectiveCounts()
			explicitProbeBounds = true
			if lpg.Doc.Data != "" {
				probeGridPath = lpg.Doc.Data
			}
			break
		}
		if !validProjectPath(probeGridPath) {
			return nil, fmt.Errorf("lightbake: invalid probe grid path %q", probeGridPath)
		}
		if err := validateProbeCounts(probeCounts); err != nil {
			return nil, err
		}
	}

	// Collect static lights and mixed lights (prioritizing shadow-casting directional mixed lights
	// first for shadowmask channels so the primary sun always gets channel 0 / R).
	var staticLights []StaticLight
	var mixedDirShadow, mixedOther []ShadowmaskLight
	for _, l := range built.Lights {
		if l == nil || l.Node == nil || !l.Node.EffectiveVisible() || !l.Node.EffectiveEnabled() {
			continue
		}
		switch l.Doc.Bake {
		case sceneformat.LightBakeStatic:
			sl, ok, err := staticLightFromScene(l, ktx2Cache)
			if err != nil {
				return nil, err
			}
			if ok {
				staticLights = append(staticLights, sl)
			}
		case sceneformat.LightBakeMixed:
			if l.Doc.Kind == sceneformat.LightArea {
				return nil, fmt.Errorf("lightbake: light %q is an area light with bake: mixed (supported for directional, point, and spot lights)", l.Object)
			}
			sl, ok, err := staticLightFromScene(l, ktx2Cache)
			if err != nil {
				return nil, err
			}
			if ok {
				ml := ShadowmaskLight{ID: l.Object, Light: sl}
				if l.Doc.Kind == sceneformat.LightDirectional && l.Doc.Shadows {
					mixedDirShadow = append(mixedDirShadow, ml)
				} else {
					mixedOther = append(mixedOther, ml)
				}
			}
		}
	}
	mixedLights := append(mixedDirShadow, mixedOther...)

	sky := buildBakeSky(&built.Environment)
	bakeScene := &Scene{
		Meshes: staticMeshes,
		Lights: staticLights,
		Sky:    sky,
	}

	low, smAtlases, err := BakeShadowmask(bakeScene, mixedLights, opts)
	if err != nil {
		return nil, err
	}

	files := make(map[string][]byte)
	atlasDocs := make([]render3d.LightmapAtlasDoc, len(low.Atlases))
	for ai := range low.Atlases {
		a := &low.Atlases[ai]
		id := fmt.Sprintf("atlas%d", ai)
		var atlasPath string
		var encoding string
		var rgbmMax float32
		if opts.Format == AtlasHDR {
			atlasPath = fmt.Sprintf("%s.lightmap_%d.hdr", stem, ai)
			encoding = "hdr"
			hdrImg, err := render3d.NewHDRImage(a.Width, a.Height)
			if err != nil {
				return nil, fmt.Errorf("lightbake: atlas %d HDR image: %w", ai, err)
			}
			for i, c := range a.Irradiance {
				hdrImg.RGB[i] = [3]float32{max(c.X, 0), max(c.Y, 0), max(c.Z, 0)}
			}
			var buf bytes.Buffer
			if err := render3d.EncodeHDR(&buf, hdrImg); err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d HDR: %w", ai, err)
			}
			files[atlasPath] = buf.Bytes()
		} else {
			atlasPath = fmt.Sprintf("%s.lightmap_%d.png", stem, ai)
			encoding = "rgbm"
			rgbmMax = opts.RGBMMaxRange
			rgbmImg, err := render3d.EncodeRGBMImage(a.Irradiance, a.Width, a.Height, rgbmMax)
			if err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d RGBM: %w", ai, err)
			}
			var buf bytes.Buffer
			if err := png.Encode(&buf, rgbmImg); err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d PNG: %w", ai, err)
			}
			files[atlasPath] = buf.Bytes()
		}

		var dirPath string
		if opts.Directional && len(a.Direction) == a.Width*a.Height {
			dirPath = fmt.Sprintf("%s.lightmap_%d_dir.png", stem, ai)
			dimg := encodeDirectionalImage(a.Direction, a.Directionality, a.Width, a.Height)
			var buf bytes.Buffer
			if err := png.Encode(&buf, dimg); err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d directional PNG: %w", ai, err)
			}
			files[dirPath] = buf.Bytes()
		}

		var smPath string
		var smLights []string
		if ai < len(smAtlases) && len(smAtlases[ai].Lights) > 0 && len(smAtlases[ai].Mask) == a.Width*a.Height {
			smPath = fmt.Sprintf("%s.lightmap_%d_shadowmask.png", stem, ai)
			smImg := encodeShadowmaskImage(smAtlases[ai].Mask, a.Width, a.Height)
			var buf bytes.Buffer
			if err := png.Encode(&buf, smImg); err != nil {
				return nil, fmt.Errorf("lightbake: encode atlas %d shadowmask PNG: %w", ai, err)
			}
			files[smPath] = buf.Bytes()
			smLights = smAtlases[ai].Lights
		}

		atlasDocs[ai] = render3d.LightmapAtlasDoc{
			ID:               id,
			Path:             atlasPath,
			DirectionalPath:  dirPath,
			ShadowmaskPath:   smPath,
			ShadowmaskLights: smLights,
			Width:            a.Width,
			Height:           a.Height,
			Encoding:         encoding,
			RGBMMaxRange:     rgbmMax,
		}
	}

	uv2BinPath := stem + ".uv2.bin"
	var uv2Bin bytes.Buffer
	objDocs := make([]render3d.LightmapObjectDoc, len(low.Objects))
	for i, bo := range low.Objects {
		var uv2Doc render3d.LightmapUV2Doc
		if bo.UsedTexCoord {
			uv2Doc = render3d.LightmapUV2Doc{Source: render3d.LightmapUV2TexCoord1}
		} else {
			offset := uv2Bin.Len()
			rawUV2, err := render3d.EncodeUV2Buffer(bo.GeneratedUV2)
			if err != nil {
				return nil, fmt.Errorf("lightbake: encode UV2 for %q: %w", bo.Object, err)
			}
			uv2Bin.Write(rawUV2)
			uv2Doc = render3d.LightmapUV2Doc{
				Source:      render3d.LightmapUV2Bin,
				Buffer:      uv2BinPath,
				ByteOffset:  offset,
				VertexCount: len(bo.GeneratedUV2),
				PerCorner:   bo.PerCorner,
			}
		}
		objDocs[i] = render3d.LightmapObjectDoc{
			Object:    bo.Object,
			Part:      bo.Part,
			Atlas:     atlasDocs[bo.AtlasIndex].ID,
			Scale:     render3d.LightmapVec2{bo.Scale[0], bo.Scale[1]},
			Offset:    render3d.LightmapVec2{bo.Offset[0], bo.Offset[1]},
			Intensity: 1,
			UV2:       uv2Doc,
		}
	}
	if uv2Bin.Len() > 0 {
		files[uv2BinPath] = uv2Bin.Bytes()
	}

	var probeGrid *render3d.LightProbeGrid
	var sidecarProbeGrid string
	stats := low.Stats
	if opts.GenerateProbeGrid {
		sidecarProbeGrid = probeGridPath
		if probeBounds.Empty() {
			probeBounds = math3d.AABB{Min: math3d.Vec3{X: -1, Y: 0, Z: -1}, Max: math3d.Vec3{X: 1, Y: 2, Z: 1}}
		}
		if !explicitProbeBounds {
			probeBounds = insetProbeBounds(probeBounds)
		}
		// Bake probes with static lights so dynamic objects lit by real-time mixed lights do not double-count mixed direct light.
		probeGrid, err = BakeLightProbeGrid(low.BVH, bakeScene, probeBounds, probeCounts, opts)
		if err != nil {
			return nil, err
		}
		pgDoc, err := render3d.LightProbeGridToDoc(probeGrid)
		if err != nil {
			return nil, fmt.Errorf("lightbake: probe grid doc: %w", err)
		}
		pgYAML, err := render3d.EncodeLightProbeGrid(pgDoc)
		if err != nil {
			return nil, fmt.Errorf("lightbake: encode probe grid: %w", err)
		}
		files[probeGridPath] = pgYAML
		stats.Probes = len(probeGrid.Probes)
	}

	sidecar := &render3d.LightmapSidecarDoc{
		Version:     render3d.LightmapSidecarVersion,
		SceneHash:   sceneformat.LightmapSceneHash(doc),
		Directional: opts.Directional,
		ProbeGrid:   sidecarProbeGrid,
		Atlases:     atlasDocs,
		Objects:     objDocs,
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(sidecar)
	if err != nil {
		return nil, fmt.Errorf("lightbake: encode sidecar: %w", err)
	}
	files[sidecarPath] = sidecarYAML

	return &BakeResult{
		SidecarPath: sidecarPath,
		Sidecar:     sidecar,
		ProbeGrid:   probeGrid,
		Files:       files,
		Stats:       stats,
	}, nil
}
