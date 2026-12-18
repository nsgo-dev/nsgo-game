package render3d

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// Default spatial clustering parameters for [ExtractEmissiveClusterLights] and [SelectBudgetedClusterLights].
const (
	DefaultEmissiveCellSize       float32 = 8.0
	DefaultEmissiveMinLuminance   float32 = 0.05
	DefaultEmissiveMinIntensity   float32 = 0.25
	DefaultEmissiveMaxIntensity   float32 = 64.0
	DefaultEmissiveMinRange       float32 = 2.0
	DefaultEmissiveMaxRange       float32 = 48.0
	emissiveDegenerateAreaFloor   float32 = 0.04
	emissiveImportanceDistFalloff float32 = 0.003
)

// ErrInvalidEmissiveCluster is wrapped by every validation error [ExtractEmissiveClusterLights] returns.
var ErrInvalidEmissiveCluster = errors.New("render3d: invalid emissive light cluster")

// EmissiveMeshSource describes one static self-emissive mesh primitive to cluster into local [ClusterLight] emitters.
type EmissiveMeshSource struct {
	Mesh     Mesh
	World    math3d.Mat4 // zero Mat4{} defaults to Mat4Identity()
	Radiance math3d.Vec3 // linear RGB self-emission (e.g. Material.Emissive * EmissiveStrength)
	// Category isolates distinct emitter classes (such as streetlamps, lanterns, shopfronts, or building circuits)
	// so different categories never merge into the same spatial cell and can be scaled independently per frame.
	Category uint16
	// Priority weights this emitter during [SelectBudgetedClusterLights] (<= 0 defaults to 1.0).
	Priority float32
	// Range optionally overrides the derived point-light bounding radius (> 0); 0 derives Range from clustered area and radiance.
	Range float32
	// LightMask selects which object render layers the emitted [ClusterLight] illuminates (0 defaults to scene3d.LayerAll).
	LightMask uint32
	// Pinned exempts active clusters from MaxDistance culling and reserves budget priority ahead of unpinned emitters (for hero architectural landmarks).
	Pinned bool
}

// EmissiveClusterOptions configures [ExtractEmissiveClusterLights].
type EmissiveClusterOptions struct {
	// CellSize is the horizontal (X/Z) spatial voxel size in world units; <= 0 defaults to [DefaultEmissiveCellSize] (8.0).
	CellSize float32
	// CellSizeY optionally overrides the vertical (Y) voxel size; <= 0 uses CellSize.
	CellSizeY float32
	// MinLuminance skips sources whose Rec.709 linear luminance falls below this threshold; <= 0 defaults to [DefaultEmissiveMinLuminance] (0.05).
	MinLuminance float32
	// IntensityScale multiplies the area-integrated luminous intensity of each cluster; <= 0 defaults to 1.0.
	IntensityScale float32
	// MinIntensity clamps the minimum intensity of each emitted cluster; <= 0 defaults to [DefaultEmissiveMinIntensity] (0.25).
	MinIntensity float32
	// MaxIntensity clamps the maximum intensity of each emitted cluster; <= 0 defaults to [DefaultEmissiveMaxIntensity] (64.0).
	MaxIntensity float32
	// MinRange clamps the minimum point-light range; <= 0 defaults to [DefaultEmissiveMinRange] (2.0).
	MinRange float32
	// MaxRange clamps the maximum point-light range; <= 0 defaults to [DefaultEmissiveMaxRange] (48.0).
	MaxRange float32
	// NormalOffset shifts each cluster's position outward along its area-weighted world normal (> 0 prevents coplanar wall/window self-occlusion).
	NormalOffset float32
}

// Validate checks that every scalar in opts is finite and range bounds are ordered.
func (opts EmissiveClusterOptions) Validate() error {
	for _, v := range [...]float32{
		opts.CellSize, opts.CellSizeY, opts.MinLuminance, opts.IntensityScale,
		opts.MinIntensity, opts.MaxIntensity, opts.MinRange, opts.MaxRange, opts.NormalOffset,
	} {
		if !finite(v) {
			return fmt.Errorf("%w: non-finite option value", ErrInvalidEmissiveCluster)
		}
	}
	if opts.MinIntensity > 0 && opts.MaxIntensity > 0 && opts.MaxIntensity < opts.MinIntensity {
		return fmt.Errorf("%w: MaxIntensity %v < MinIntensity %v", ErrInvalidEmissiveCluster, opts.MaxIntensity, opts.MinIntensity)
	}
	if opts.MinRange > 0 && opts.MaxRange > 0 && opts.MaxRange < opts.MinRange {
		return fmt.Errorf("%w: MaxRange %v < MinRange %v", ErrInvalidEmissiveCluster, opts.MaxRange, opts.MinRange)
	}
	return nil
}

// EmissiveLightCluster holds one spatially merged emissive emitter ready for [ClusteredLightSystem] or [SelectBudgetedClusterLights].
type EmissiveLightCluster struct {
	Light    ClusterLight
	Normal   math3d.Vec3
	Area     float32
	TriCount int
	Category uint16
	Priority float32
	Pinned   bool
}

type emissiveVoxelKey struct {
	cat        uint16
	gx, gy, gz int32
}

type emissiveVoxelAcc struct {
	posSum      math3d.Vec3
	radSum      math3d.Vec3
	normSum     math3d.Vec3
	areaSum     float32
	fallbackPos math3d.Vec3
	triCount    int
	priority    float32
	maxRange    float32
	lightMask   uint32
	maskSet     bool
	pinned      bool
}

func linearLuminance(rgb math3d.Vec3) float32 {
	return 0.2126*rgb.X + 0.7152*rgb.Y + 0.0722*rgb.Z
}

// ExtractEmissiveClusterLights transforms self-emissive static triangle meshes into world space, groups nearby triangles
// into deterministic 3D spatial cells per Category, and emits area-weighted [ClusterLightPoint] records compatible with [ClusteredLightSystem].
func ExtractEmissiveClusterLights(sources []EmissiveMeshSource, opts EmissiveClusterOptions) ([]EmissiveLightCluster, error) {
	if err := opts.Validate(); err != nil {
		return nil, err
	}
	cellXZ := opts.CellSize
	if cellXZ <= 0 {
		cellXZ = DefaultEmissiveCellSize
	}
	cellY := opts.CellSizeY
	if cellY <= 0 {
		cellY = cellXZ
	}
	minLum := opts.MinLuminance
	if minLum <= 0 {
		minLum = DefaultEmissiveMinLuminance
	}
	intScale := opts.IntensityScale
	if intScale <= 0 {
		intScale = 1.0
	}
	minInt := opts.MinIntensity
	if minInt <= 0 {
		minInt = DefaultEmissiveMinIntensity
	}
	maxInt := opts.MaxIntensity
	if maxInt <= 0 {
		maxInt = DefaultEmissiveMaxIntensity
	}
	if maxInt < minInt {
		maxInt = minInt
	}
	minRange := opts.MinRange
	if minRange <= 0 {
		minRange = DefaultEmissiveMinRange
	}
	maxRange := opts.MaxRange
	if maxRange <= 0 {
		maxRange = DefaultEmissiveMaxRange
	}
	if maxRange < minRange {
		maxRange = minRange
	}
	normOffset := max(opts.NormalOffset, 0)

	for i := range sources {
		src := &sources[i]
		if len(src.Mesh.Positions) == 0 {
			continue
		}
		if err := src.Mesh.Validate(); err != nil {
			return nil, fmt.Errorf("%w: source %d: %v", ErrInvalidEmissiveCluster, i, err)
		}
		if !finite3(src.Radiance) || !finite(src.Priority) || !finite(src.Range) || src.Range < 0 {
			return nil, fmt.Errorf("%w: source %d has non-finite or negative light parameters", ErrInvalidEmissiveCluster, i)
		}
		if src.World != (math3d.Mat4{}) {
			for _, f := range src.World {
				if !finite(f) {
					return nil, fmt.Errorf("%w: source %d has non-finite World matrix", ErrInvalidEmissiveCluster, i)
				}
			}
		}
	}

	invXZ := 1.0 / float64(cellXZ)
	invY := 1.0 / float64(cellY)
	voxels := make(map[emissiveVoxelKey]*emissiveVoxelAcc, min(max(len(sources), 16), 1024))

	for i := range sources {
		src := &sources[i]
		if len(src.Mesh.Positions) < 3 {
			continue
		}
		rad := math3d.Vec3{
			X: max(src.Radiance.X, 0),
			Y: max(src.Radiance.Y, 0),
			Z: max(src.Radiance.Z, 0),
		}
		if linearLuminance(rad) < minLum {
			continue
		}
		world := src.World
		if world == (math3d.Mat4{}) {
			world = math3d.Mat4Identity()
		}
		c0 := math3d.Vec3{X: world[0], Y: world[1], Z: world[2]}
		c1 := math3d.Vec3{X: world[4], Y: world[5], Z: world[6]}
		c2 := math3d.Vec3{X: world[8], Y: world[9], Z: world[10]}
		flipWinding := c0.Cross(c1).Dot(c2) < 0

		prio := src.Priority
		if prio <= 0 {
			prio = 1.0
		}
		pos := src.Mesh.Positions
		idx := src.Mesh.Indices
		triCount := len(idx) / 3
		if len(idx) == 0 {
			triCount = len(pos) / 3
		}

		for t := range triCount {
			var i0, i1, i2 uint32
			if len(idx) > 0 {
				i0, i1, i2 = idx[t*3], idx[t*3+1], idx[t*3+2]
			} else {
				i0, i1, i2 = uint32(t*3), uint32(t*3+1), uint32(t*3+2)
			}
			if flipWinding {
				i1, i2 = i2, i1
			}
			wp0 := world.TransformPoint(pos[i0])
			wp1 := world.TransformPoint(pos[i1])
			wp2 := world.TransformPoint(pos[i2])
			centroid := wp0.Add(wp1).Add(wp2).Scale(1.0 / 3.0)
			cross := wp1.Sub(wp0).Cross(wp2.Sub(wp0))
			area := 0.5 * cross.Len()
			w := max(area, 1e-4)

			key := emissiveVoxelKey{
				cat: src.Category,
				gx:  int32(math.Floor(float64(centroid.X) * invXZ)),
				gy:  int32(math.Floor(float64(centroid.Y) * invY)),
				gz:  int32(math.Floor(float64(centroid.Z) * invXZ)),
			}
			acc := voxels[key]
			if acc == nil {
				acc = &emissiveVoxelAcc{}
				voxels[key] = acc
			}
			acc.posSum = acc.posSum.Add(centroid.Scale(w))
			acc.radSum = acc.radSum.Add(rad.Scale(w))
			acc.normSum = acc.normSum.Add(cross.Scale(0.5))
			acc.areaSum += w
			acc.fallbackPos = acc.fallbackPos.Add(centroid)
			acc.triCount++
			if prio > acc.priority {
				acc.priority = prio
			}
			if src.Range > acc.maxRange {
				acc.maxRange = src.Range
			}
			mask := EffectiveLightMask(src.LightMask)
			if !acc.maskSet {
				acc.lightMask = mask
				acc.maskSet = true
			} else {
				acc.lightMask |= mask
			}
			if src.Pinned {
				acc.pinned = true
			}
		}
	}

	if len(voxels) == 0 {
		return nil, nil
	}

	keys := make([]emissiveVoxelKey, 0, len(voxels))
	for k := range voxels {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		a, b := keys[i], keys[j]
		if a.cat != b.cat {
			return a.cat < b.cat
		}
		if a.gz != b.gz {
			return a.gz < b.gz
		}
		if a.gy != b.gy {
			return a.gy < b.gy
		}
		return a.gx < b.gx
	})

	out := make([]EmissiveLightCluster, 0, len(keys))
	for _, k := range keys {
		acc := voxels[k]
		if acc.triCount == 0 {
			continue
		}
		var center, avgRad math3d.Vec3
		if acc.areaSum > 0 {
			invW := 1.0 / acc.areaSum
			center = acc.posSum.Scale(invW)
			avgRad = acc.radSum.Scale(invW)
		} else {
			center = acc.fallbackPos.Scale(1.0 / float32(acc.triCount))
		}
		var unitNorm math3d.Vec3
		// Require directional normal coherence (> 25% of total area) so double-sided signs and omnidirectional
		// lanterns whose opposing normals cancel to float noise stay centered instead of drifting arbitrarily.
		if normLen := acc.normSum.Len(); normLen > 1e-5 && normLen > 0.25*acc.areaSum {
			unitNorm = acc.normSum.Scale(1.0 / normLen)
		}
		if normOffset > 0 && unitNorm.LenSq() > 0 {
			center = center.Add(unitNorm.Scale(normOffset))
		}

		peak := max(avgRad.X, max(avgRad.Y, avgRad.Z))
		if peak <= 1e-6 {
			continue
		}
		color := avgRad.Scale(1.0 / peak)
		effArea := max(acc.areaSum, emissiveDegenerateAreaFloor)
		rawIntensity := peak * float32(math.Sqrt(float64(effArea))) * intScale
		intensity := min(max(rawIntensity, minInt), maxInt)

		lightRange := acc.maxRange
		if lightRange <= 0 {
			lightRange = clusterRange(0, color, intensity)
			lightRange = min(max(lightRange, minRange), maxRange)
		}

		cl := NewPointClusterLight(center, color, intensity, lightRange)
		cl.LightMask = acc.lightMask
		out = append(out, EmissiveLightCluster{
			Light:    cl,
			Normal:   unitNorm,
			Area:     acc.areaSum,
			TriCount: acc.triCount,
			Category: k.cat,
			Priority: acc.priority,
			Pinned:   acc.pinned,
		})
	}
	return out, nil
}

// EmissiveBudgetParams configures per-frame distance and importance selection in [SelectBudgetedClusterLights] and [EmissiveLightSelector.Select].
type EmissiveBudgetParams struct {
	Eye math3d.Vec3
	// MaxLights caps the number of returned [ClusterLight] entries; <= 0 defaults to [DefaultClusterMaxLights] (512).
	MaxLights int
	// MaxDistance culls clusters whose center is farther than MaxDistance + Light.Range from Eye (<= 0 disables).
	MaxDistance float32
	// NearBoostDistance and NearBoostFactor boost priority for clusters within NearBoostDistance of Eye (<= 0 or <= 1 disables).
	NearBoostDistance float32
	NearBoostFactor   float32
	// GlobalScale multiplies every cluster's intensity (0 defaults to 1.0; negative values mute all lights).
	GlobalScale float32
	// CategoryScale optionally multiplies intensity per Category when int(Category) < len(CategoryScale); values <= 0 mute that category.
	CategoryScale []float32
}

type scoredEmissiveCluster struct {
	index     int
	score     float32
	intensity float32
	pinned    bool
}

func compareScoredEmissive(a, b scoredEmissiveCluster) int {
	if a.pinned != b.pinned {
		if a.pinned {
			return -1
		}
		return 1
	}
	if a.score != b.score {
		return cmp.Compare(b.score, a.score)
	}
	return cmp.Compare(a.index, b.index)
}

// EmissiveLightSelector reuses scratch memory across frames so [EmissiveLightSelector.Select] allocates zero heap memory in steady state.
type EmissiveLightSelector struct {
	scored []scoredEmissiveCluster
}

// Select scores clusters by perceptual importance at params.Eye, keeps up to params.MaxLights highest-scoring active emitters,
// and appends their scaled [ClusterLight] values to dst.
func (s *EmissiveLightSelector) Select(dst []ClusterLight, clusters []EmissiveLightCluster, params EmissiveBudgetParams) []ClusterLight {
	if len(clusters) == 0 || !finite3(params.Eye) {
		return dst
	}
	globalScale := params.GlobalScale
	if globalScale == 0 {
		globalScale = 1.0
	}
	if !finite(globalScale) || globalScale < 0 {
		return dst
	}
	budget := params.MaxLights
	if budget <= 0 {
		budget = DefaultClusterMaxLights
	}
	nearDistSq := float32(0)
	nearBoost := float32(1.0)
	if params.NearBoostDistance > 0 && params.NearBoostFactor > 1.0 && finite(params.NearBoostDistance) && finite(params.NearBoostFactor) {
		nearDistSq = params.NearBoostDistance * params.NearBoostDistance
		nearBoost = params.NearBoostFactor
	}
	hasMaxDist := params.MaxDistance > 0 && finite(params.MaxDistance)

	var scratch []scoredEmissiveCluster
	if s != nil {
		scratch = s.scored[:0]
	}
	for i := range clusters {
		c := &clusters[i]
		catScale := float32(1.0)
		if int(c.Category) < len(params.CategoryScale) {
			catScale = params.CategoryScale[c.Category]
			if !finite(catScale) || catScale <= 0 {
				continue
			}
		}
		effInt := c.Light.Intensity * globalScale * catScale
		if effInt <= 1e-4 {
			continue
		}
		distSq := c.Light.Position.Sub(params.Eye).LenSq()
		if hasMaxDist && !c.Pinned {
			lim := params.MaxDistance + c.Light.Range
			if distSq > lim*lim {
				continue
			}
		}
		prio := c.Priority
		if prio <= 0 {
			prio = 1.0
		}
		boost := float32(1.0)
		if nearDistSq > 0 && distSq <= nearDistSq {
			boost = nearBoost
		}
		score := boost * prio * effInt / (1.0 + emissiveImportanceDistFalloff*distSq)
		scratch = append(scratch, scoredEmissiveCluster{
			index:     i,
			score:     score,
			intensity: effInt,
			pinned:    c.Pinned,
		})
	}
	if s != nil {
		s.scored = scratch
	}
	if len(scratch) == 0 {
		return dst
	}

	if len(scratch) > 1 {
		slices.SortFunc(scratch, compareScoredEmissive)
	}
	if len(scratch) > budget {
		scratch = scratch[:budget]
	}

	for _, item := range scratch {
		cl := clusters[item.index].Light
		cl.Intensity = item.intensity
		dst = append(dst, cl)
	}
	return dst
}

// SelectBudgetedClusterLights scores clusters around params.Eye and appends up to params.MaxLights scaled [ClusterLight] records to dst.
// For zero steady-state allocations per frame, call [EmissiveLightSelector.Select] on a reused selector.
func SelectBudgetedClusterLights(dst []ClusterLight, clusters []EmissiveLightCluster, params EmissiveBudgetParams) []ClusterLight {
	var sel EmissiveLightSelector
	return sel.Select(dst, clusters, params)
}
