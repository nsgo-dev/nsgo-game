package world3d

import (
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ErrInvalidAutoSplat is wrapped by errors returned by [GenerateAutoSplatMap].
var ErrInvalidAutoSplat = errors.New("world3d: invalid auto-splat configuration")

const defaultAutoSplatNoiseScale float32 = 0.05

// AutoSplatRule defines procedural placement weights for one terrain splat layer
// based on world-space elevation, surface slope, compass aspect, local terrain
// curvature, and optional deterministic value noise.
//
// Each active constraint evaluates a smooth factor in [0, 1] and multiplies
// into the rule's raw weight alongside Weight. Multiple rules may target the
// same LayerIndex; their raw contributions are summed before per-texel
// normalization.
type AutoSplatRule struct {
	// LayerIndex selects the target splat channel in [0, MaxTerrainLayers).
	LayerIndex int
	// Name is the optional gameplay layer name recorded on the returned [TerrainSplatMap].
	// When multiple rules share LayerIndex, the first non-empty Name is kept.
	Name string
	// Weight scales this rule's contribution (> 0; 0 defaults to 1.0).
	Weight float32

	// UseHeight enables elevation filtering even when both MinHeight and MaxHeight are 0.
	// Elevation filtering is also active whenever MinHeight != 0 or MaxHeight != 0.
	UseHeight bool
	// MinHeight and MaxHeight restrict placement to world-space Y elevation in [MinHeight, MaxHeight].
	MinHeight float32
	MaxHeight float32
	// HeightFalloff is the smooth transition width in world units outside [MinHeight, MaxHeight] (>= 0).
	HeightFalloff float32

	// UseSlope enables slope filtering even when both MinSlopeDeg and MaxSlopeDeg are 0.
	// Slope filtering is also active whenever MinSlopeDeg != 0 or MaxSlopeDeg != 0.
	UseSlope bool
	// MinSlopeDeg and MaxSlopeDeg restrict placement by surface slope angle in [0, 90] degrees.
	MinSlopeDeg float32
	MaxSlopeDeg float32
	// SlopeFalloff is the smooth transition width in degrees outside [MinSlopeDeg, MaxSlopeDeg] (>= 0).
	SlopeFalloff float32

	// AspectDeg is the target horizontal facing azimuth in degrees
	// (0 = +Z, 90 = +X, 180 = -Z, 270 = -X, computed from atan2(normal.X, normal.Z) wrapped to [0, 360)).
	AspectDeg float32
	// AspectSpreadDeg is the angular half-width tolerance in (0, 180] around AspectDeg; 0 disables aspect filtering.
	AspectSpreadDeg float32
	// AspectFalloff is the smooth angular feather width in degrees beyond AspectSpreadDeg (>= 0).
	AspectFalloff float32

	// UseCurvature enables curvature filtering even when both MinCurvature and MaxCurvature are 0.
	// Curvature filtering is also active whenever MinCurvature != 0 or MaxCurvature != 0.
	UseCurvature bool
	// MinCurvature and MaxCurvature restrict placement by local discrete Laplacian
	// curvature (positive = convex ridges/peaks, negative = concave valleys/basins).
	MinCurvature float32
	MaxCurvature float32
	// CurvatureFalloff is the smooth transition width outside [MinCurvature, MaxCurvature] (>= 0).
	CurvatureFalloff float32

	// NoiseStrength modulates this rule's weight with deterministic 2D fractal
	// value noise in [0, 1]. Zero disables noise modulation.
	NoiseStrength float32
	// NoiseScale sets the world-space noise frequency (cycles per world unit); 0 defaults to 0.05.
	NoiseScale float32
	// NoiseSeed seeds the deterministic noise field for this rule.
	NoiseSeed uint64
}

func validateAutoSplatRules(rules []AutoSplatRule) (int, error) {
	if len(rules) == 0 {
		return 0, fmt.Errorf("%w: at least one rule is required", ErrInvalidAutoSplat)
	}
	maxLayer := -1
	for i, r := range rules {
		if r.LayerIndex < 0 || r.LayerIndex >= MaxTerrainLayers {
			return 0, fmt.Errorf("%w: rules[%d].LayerIndex = %d must be in [0, %d)", ErrInvalidAutoSplat, i, r.LayerIndex, MaxTerrainLayers)
		}
		if r.LayerIndex > maxLayer {
			maxLayer = r.LayerIndex
		}
		if !terrainFinite(r.Weight) || r.Weight < 0 {
			return 0, fmt.Errorf("%w: rules[%d].Weight = %v must be finite and >= 0", ErrInvalidAutoSplat, i, r.Weight)
		}
		if !terrainFinite(r.MinHeight) || !terrainFinite(r.MaxHeight) || !terrainFinite(r.HeightFalloff) || r.HeightFalloff < 0 {
			return 0, fmt.Errorf("%w: rules[%d] has invalid height bounds/falloff (%v, %v, %v)", ErrInvalidAutoSplat, i, r.MinHeight, r.MaxHeight, r.HeightFalloff)
		}
		if (r.UseHeight || r.MinHeight != 0 || r.MaxHeight != 0) && r.MinHeight > r.MaxHeight {
			return 0, fmt.Errorf("%w: rules[%d].MinHeight (%v) > MaxHeight (%v)", ErrInvalidAutoSplat, i, r.MinHeight, r.MaxHeight)
		}
		if !terrainFinite(r.MinSlopeDeg) || !terrainFinite(r.MaxSlopeDeg) || !terrainFinite(r.SlopeFalloff) || r.SlopeFalloff < 0 {
			return 0, fmt.Errorf("%w: rules[%d] has invalid slope bounds/falloff (%v, %v, %v)", ErrInvalidAutoSplat, i, r.MinSlopeDeg, r.MaxSlopeDeg, r.SlopeFalloff)
		}
		if r.MinSlopeDeg < 0 || r.MinSlopeDeg > 90 || r.MaxSlopeDeg < 0 || r.MaxSlopeDeg > 90 {
			return 0, fmt.Errorf("%w: rules[%d] slope bounds [%v, %v] must be in [0, 90]", ErrInvalidAutoSplat, i, r.MinSlopeDeg, r.MaxSlopeDeg)
		}
		if (r.UseSlope || r.MinSlopeDeg != 0 || r.MaxSlopeDeg != 0) && r.MinSlopeDeg > r.MaxSlopeDeg {
			return 0, fmt.Errorf("%w: rules[%d].MinSlopeDeg (%v) > MaxSlopeDeg (%v)", ErrInvalidAutoSplat, i, r.MinSlopeDeg, r.MaxSlopeDeg)
		}
		if !terrainFinite(r.AspectDeg) || !terrainFinite(r.AspectSpreadDeg) || !terrainFinite(r.AspectFalloff) || r.AspectSpreadDeg < 0 || r.AspectSpreadDeg > 180 || r.AspectFalloff < 0 {
			return 0, fmt.Errorf("%w: rules[%d] has invalid aspect parameters (deg=%v, spread=%v, falloff=%v)", ErrInvalidAutoSplat, i, r.AspectDeg, r.AspectSpreadDeg, r.AspectFalloff)
		}
		if !terrainFinite(r.MinCurvature) || !terrainFinite(r.MaxCurvature) || !terrainFinite(r.CurvatureFalloff) || r.CurvatureFalloff < 0 {
			return 0, fmt.Errorf("%w: rules[%d] has invalid curvature bounds/falloff (%v, %v, %v)", ErrInvalidAutoSplat, i, r.MinCurvature, r.MaxCurvature, r.CurvatureFalloff)
		}
		if (r.UseCurvature || r.MinCurvature != 0 || r.MaxCurvature != 0) && r.MinCurvature > r.MaxCurvature {
			return 0, fmt.Errorf("%w: rules[%d].MinCurvature (%v) > MaxCurvature (%v)", ErrInvalidAutoSplat, i, r.MinCurvature, r.MaxCurvature)
		}
		if !terrainFinite(r.NoiseStrength) || r.NoiseStrength < 0 || r.NoiseStrength > 1 {
			return 0, fmt.Errorf("%w: rules[%d].NoiseStrength = %v must be finite in [0, 1]", ErrInvalidAutoSplat, i, r.NoiseStrength)
		}
		if !terrainFinite(r.NoiseScale) || r.NoiseScale < 0 {
			return 0, fmt.Errorf("%w: rules[%d].NoiseScale = %v must be finite and >= 0", ErrInvalidAutoSplat, i, r.NoiseScale)
		}
	}
	return maxLayer + 1, nil
}

func validateHeightmapFinite(hm *Heightmap, wrapErr error) error {
	if hm == nil || !hm.valid() {
		return fmt.Errorf("%w: invalid or nil heightmap", wrapErr)
	}
	if !terrainFinite(hm.CellSize) || hm.CellSize <= 0 {
		return fmt.Errorf("%w: heightmap CellSize = %v must be finite and > 0", wrapErr, hm.CellSize)
	}
	if !terrainFinite(hm.HeightScale) {
		return fmt.Errorf("%w: heightmap HeightScale = %v must be finite", wrapErr, hm.HeightScale)
	}
	if !terrainFinite(hm.Origin.X) || !terrainFinite(hm.Origin.Y) || !terrainFinite(hm.Origin.Z) {
		return fmt.Errorf("%w: heightmap Origin %v contains non-finite values", wrapErr, hm.Origin)
	}
	total := hm.Cols * hm.Rows
	for i := range total {
		if !terrainFinite(hm.Heights[i]) {
			return fmt.Errorf("%w: heightmap Heights[%d] = %v is non-finite", wrapErr, i, hm.Heights[i])
		}
	}
	return nil
}

// GenerateAutoSplatMap procedurally derives a deterministic, normalized
// [TerrainSplatMap] (weights summing to 1.0 at every texel) over hm from rules
// evaluated against world elevation, slope, aspect, local curvature, and
// seeded 2D fractal noise.
//
// The returned splat map matches hm.Cols × hm.Rows, covers up to 8 layers
// (layer count = max(rule.LayerIndex) + 1), and sets Origin and Size to match
// hm's world-space XZ footprint.
func GenerateAutoSplatMap(hm *Heightmap, rules []AutoSplatRule) (*TerrainSplatMap, error) {
	if err := validateHeightmapFinite(hm, ErrInvalidAutoSplat); err != nil {
		return nil, err
	}
	layerCount, err := validateAutoSplatRules(rules)
	if err != nil {
		return nil, err
	}

	layers := make([]TerrainLayerInfo, layerCount)
	for _, r := range rules {
		if r.Name != "" && layers[r.LayerIndex].Name == "" {
			layers[r.LayerIndex].Name = r.Name
		}
	}

	w, h := hm.Cols, hm.Rows
	spanX := float32(w-1) * hm.CellSize
	spanZ := float32(h-1) * hm.CellSize
	step := hm.CellSize
	origX, origY, origZ := hm.Origin.X, hm.Origin.Y, hm.Origin.Z
	maxX, maxZ := origX+spanX, origZ+spanZ
	heightScale := hm.HeightScale
	heights := hm.Heights
	hasHoles := len(hm.Holes) > 0
	maxC := float32(w - 1)
	maxR := float32(h - 1)
	invCell := 1 / step

	type preparedRule struct {
		r             *AutoSplatRule
		weight        float32
		noiseScale    float64
		invHeightFall float32
		invSlopeFall  float32
		invAspectFall float32
		invCurvFall   float32
		aspectDegNorm float32
		useHeight     bool
		useSlope      bool
		useAspect     bool
		useCurvature  bool
		useNoise      bool
	}
	var prepBuf [16]preparedRule
	var prep []preparedRule
	if len(rules) <= len(prepBuf) {
		prep = prepBuf[:len(rules)]
	} else {
		prep = make([]preparedRule, len(rules))
	}
	var needHeight, needSlope, needAspect, needCurvature bool
	for i := range rules {
		r := &rules[i]
		wt := r.Weight
		if wt == 0 {
			wt = 1
		}
		uh := r.UseHeight || r.MinHeight != 0 || r.MaxHeight != 0
		us := r.UseSlope || r.MinSlopeDeg != 0 || r.MaxSlopeDeg != 0
		ua := r.AspectSpreadDeg > 0
		uc := r.UseCurvature || r.MinCurvature != 0 || r.MaxCurvature != 0
		un := r.NoiseStrength > 0
		ns := r.NoiseScale
		if ns == 0 {
			ns = defaultAutoSplatNoiseScale
		}
		var invHF, invSF, invAF, invCF float32
		if r.HeightFalloff > 0 {
			invHF = 1 / r.HeightFalloff
		}
		if r.SlopeFalloff > 0 {
			invSF = 1 / r.SlopeFalloff
		}
		if r.AspectFalloff > 0 {
			invAF = 1 / r.AspectFalloff
		}
		if r.CurvatureFalloff > 0 {
			invCF = 1 / r.CurvatureFalloff
		}
		aDeg := float32(math.Mod(float64(r.AspectDeg), 360.0))
		if aDeg < 0 {
			aDeg += 360
		}
		prep[i] = preparedRule{
			r:             r,
			weight:        wt,
			noiseScale:    float64(ns),
			invHeightFall: invHF,
			invSlopeFall:  invSF,
			invAspectFall: invAF,
			invCurvFall:   invCF,
			aspectDegNorm: aDeg,
			useHeight:     uh,
			useSlope:      us,
			useAspect:     ua,
			useCurvature:  uc,
			useNoise:      un,
		}
		needHeight = needHeight || uh
		needSlope = needSlope || us
		needAspect = needAspect || ua
		needCurvature = needCurvature || uc
	}
	needNormal := needSlope || needAspect

	splat0 := make([]byte, w*h*4)
	var splat1 []byte
	if layerCount > 4 {
		splat1 = make([]byte, w*h*4)
	}

	sampleClampedHeight := func(wx, wz float32) float32 {
		if wx < origX {
			wx = origX
		} else if wx > maxX {
			wx = maxX
		}
		if wz < origZ {
			wz = origZ
		} else if wz > maxZ {
			wz = maxZ
		}
		gx := (wx - origX) * invCell
		gz := (wz - origZ) * invCell
		if !(gx >= 0 && gz >= 0 && gx <= maxC && gz <= maxR) {
			return 0
		}
		icx := int(gx)
		icz := int(gz)
		if icx >= w-1 {
			icx = w - 2
		}
		if icz >= h-1 {
			icz = h - 2
		}
		fx := gx - float32(icx)
		if fx < 0 {
			fx = 0
		} else if fx > 1 {
			fx = 1
		}
		fz := gz - float32(icz)
		if fz < 0 {
			fz = 0
		} else if fz > 1 {
			fz = 1
		}
		r0 := icz * w
		r1 := r0 + w
		h00 := origY + heights[r0+icx]*heightScale
		h10 := origY + heights[r0+icx+1]*heightScale
		h01 := origY + heights[r1+icx]*heightScale
		h11 := origY + heights[r1+icx+1]*heightScale
		if fx+fz <= 1 {
			return (1-fx-fz)*h00 + fx*h10 + fz*h01
		}
		return (1-fz)*h10 + (1-fx)*h01 + (fx+fz-1)*h11
	}

	invW := float32(1) / float32(w)
	invH := float32(1) / float32(h)
	needCenterCell := needHeight || needNormal || needCurvature
	const radToDeg = 180.0 / math.Pi

	processRows := func(yStart, yEnd int) {
		for py := yStart; py < yEnd; py++ {
			v := (float32(py) + 0.5) * invH
			wz := origZ + v*spanZ
			var gz float32
			var icz int
			var fz float32
			var cellZOK bool
			if needCenterCell {
				gz = (wz - origZ) * invCell
				if gz >= 0 && gz <= maxR {
					cellZOK = true
					icz = int(gz)
					if icz >= h-1 {
						icz = h - 2
					}
					fz = gz - float32(icz)
					if fz < 0 {
						fz = 0
					} else if fz > 1 {
						fz = 1
					}
				}
			}
			r0 := icz * w
			r1 := r0 + w
			var zD, zU, dD, dU float32
			var needCurvZ bool
			if needCurvature {
				zD = wz - step
				if zD < origZ {
					zD = origZ
				}
				zU = wz + step
				if zU > maxZ {
					zU = maxZ
				}
				dD = wz - zD
				dU = zU - wz
				needCurvZ = dD > 1e-6 && dU > 1e-6
			}
			rowOff := py * w
			for px := range w {
				u := (float32(px) + 0.5) * invW
				wx := origX + u*spanX

				var wy float32
				var n math3d.Vec3
				if needCenterCell {
					gx := (wx - origX) * invCell
					if cellZOK && gx >= 0 && gx <= maxC {
						icx := int(gx)
						if icx >= w-1 {
							icx = w - 2
						}
						fx := gx - float32(icx)
						if fx < 0 {
							fx = 0
						} else if fx > 1 {
							fx = 1
						}
						h00 := origY + heights[r0+icx]*heightScale
						h10 := origY + heights[r0+icx+1]*heightScale
						h01 := origY + heights[r1+icx]*heightScale
						h11 := origY + heights[r1+icx+1]*heightScale
						if fx+fz <= 1 {
							wy = (1-fx-fz)*h00 + fx*h10 + fz*h01
							if needNormal {
								if hasHoles && hm.IsHole(icx, icz) {
									n = math3d.Vec3Up()
								} else {
									nx := -(h10 - h00) * invCell
									nz := -(h01 - h00) * invCell
									invL := float32(1 / math.Sqrt(float64(nx*nx+1+nz*nz)))
									n = math3d.Vec3{X: nx * invL, Y: invL, Z: nz * invL}
								}
							}
						} else {
							wy = (1-fz)*h10 + (1-fx)*h01 + (fx+fz-1)*h11
							if needNormal {
								if hasHoles && hm.IsHole(icx, icz) {
									n = math3d.Vec3Up()
								} else {
									nx := -(h11 - h01) * invCell
									nz := -(h11 - h10) * invCell
									invL := float32(1 / math.Sqrt(float64(nx*nx+1+nz*nz)))
									n = math3d.Vec3{X: nx * invL, Y: invL, Z: nz * invL}
								}
							}
						}
					} else if needNormal {
						n = math3d.Vec3Up()
					}
				}

				var slopeDeg float32
				if needSlope {
					ny := n.Y
					if ny >= 1 {
						slopeDeg = 0
					} else if ny <= -1 {
						slopeDeg = 180
					} else {
						slopeDeg = float32(math.Acos(float64(ny)) * radToDeg)
					}
				}

				var aspectDeg, aspectHorizWeight float32
				if needAspect {
					horizLen := float32(math.Sqrt(float64(n.X*n.X + n.Z*n.Z)))
					aspectHorizWeight = smoothstep01((horizLen - 0.01) * 25.0)
					if aspectHorizWeight > 0 {
						aspectDeg = float32(math.Atan2(float64(n.X), float64(n.Z)) * radToDeg)
						if aspectDeg < 0 {
							aspectDeg += 360
						}
					}
				}

				var curvature float32
				if needCurvature {
					xL := wx - step
					if xL < origX {
						xL = origX
					}
					xR := wx + step
					if xR > maxX {
						xR = maxX
					}
					dL := wx - xL
					dR := xR - wx
					var curvX, curvZ float32
					if dL > 1e-6 && dR > 1e-6 {
						hL := sampleClampedHeight(xL, wz)
						hR := sampleClampedHeight(xR, wz)
						curvX = -2 * ((hR-wy)/dR - (wy-hL)/dL) / (dL + dR)
					}
					if needCurvZ {
						hD := sampleClampedHeight(wx, zD)
						hU := sampleClampedHeight(wx, zU)
						curvZ = -2 * ((hU-wy)/dU - (wy-hD)/dD) / (dD + dU)
					}
					curvature = curvX + curvZ
				}

				var raw [MaxTerrainLayers]float32
				for ri := range prep {
					pr := &prep[ri]
					r := pr.r
					wt := pr.weight
					if pr.useHeight {
						wt *= smoothBandFast(wy, r.MinHeight, r.MaxHeight, r.HeightFalloff, pr.invHeightFall)
						if wt <= 0 {
							continue
						}
					}
					if pr.useSlope {
						wt *= smoothBandFast(slopeDeg, r.MinSlopeDeg, r.MaxSlopeDeg, r.SlopeFalloff, pr.invSlopeFall)
						if wt <= 0 {
							continue
						}
					}
					if pr.useAspect {
						if aspectHorizWeight <= 0 {
							continue
						}
						delta := angularDiffDegFast(aspectDeg, pr.aspectDegNorm)
						af := aspectHorizWeight * smoothUpperLimitFast(delta, r.AspectSpreadDeg, r.AspectFalloff, pr.invAspectFall)
						wt *= af
						if wt <= 0 {
							continue
						}
					}
					if pr.useCurvature {
						wt *= smoothBandFast(curvature, r.MinCurvature, r.MaxCurvature, r.CurvatureFalloff, pr.invCurvFall)
						if wt <= 0 {
							continue
						}
					}
					if pr.useNoise {
						nv := autoSplatFBM2D(float64(wx)*pr.noiseScale, float64(wz)*pr.noiseScale, r.NoiseSeed)
						wt *= (1 - r.NoiseStrength) + r.NoiseStrength*nv
					}
					if wt > 0 {
						raw[r.LayerIndex] += wt
					}
				}

				q := quantizeNormalizedWeights(raw[:layerCount])
				off := (rowOff + px) * 4
				for c := range min(layerCount, 4) {
					splat0[off+c] = q[c]
				}
				if layerCount > 4 {
					for c := 4; c < layerCount; c++ {
						splat1[off+(c-4)] = q[c]
					}
				}
			}
		}
	}

	workers := runtime.GOMAXPROCS(0)
	if workers > 1 && w*h >= 4096 && h >= 16 {
		if workers > h/8 {
			workers = h / 8
		}
		var wg sync.WaitGroup
		wg.Add(workers)
		for wi := range workers {
			y0 := wi * h / workers
			y1 := (wi + 1) * h / workers
			go func(start, end int) {
				defer wg.Done()
				processRows(start, end)
			}(y0, y1)
		}
		wg.Wait()
	} else {
		processRows(0, h)
	}

	sm, err := NewTerrainSplatMapFromRGBA(w, h, layers, splat0, splat1)
	if err != nil {
		return nil, err
	}
	sm.Origin = math3d.Vec2{X: hm.Origin.X, Y: hm.Origin.Z}
	sm.Size = math3d.Vec2{X: spanX, Y: spanZ}
	return sm, nil
}

func smoothstep01(t float32) float32 {
	if t <= 0 {
		return 0
	}
	if t >= 1 {
		return 1
	}
	return t * t * (3 - 2*t)
}

func smoothBandFast(v, lo, hi, falloff, invFalloff float32) float32 {
	if v < lo {
		if invFalloff == 0 || v <= lo-falloff {
			return 0
		}
		return smoothstep01((v - (lo - falloff)) * invFalloff)
	}
	if v > hi {
		if invFalloff == 0 || v >= hi+falloff {
			return 0
		}
		return smoothstep01(((hi + falloff) - v) * invFalloff)
	}
	return 1
}

func smoothUpperLimitFast(v, limit, falloff, invFalloff float32) float32 {
	if v <= limit {
		return 1
	}
	if invFalloff == 0 || v >= limit+falloff {
		return 0
	}
	return smoothstep01(((limit + falloff) - v) * invFalloff)
}

func angularDiffDegFast(a, bNorm float32) float32 {
	d := a - bNorm
	if d > 180 {
		d -= 360
	} else if d < -180 {
		d += 360
	}
	if d < 0 {
		return -d
	}
	return d
}

func smoothBand(v, lo, hi, falloff float32) float32 {
	if math.IsNaN(float64(v)) {
		return 0
	}
	if v < lo {
		if falloff <= 0 || v <= lo-falloff {
			return 0
		}
		return smoothstep01((v - (lo - falloff)) / falloff)
	}
	if v > hi {
		if falloff <= 0 || v >= hi+falloff {
			return 0
		}
		return smoothstep01(((hi + falloff) - v) / falloff)
	}
	return 1
}

func smoothUpperLimit(v, limit, falloff float32) float32 {
	if math.IsNaN(float64(v)) {
		return 0
	}
	if v <= limit {
		return 1
	}
	if falloff <= 0 || v >= limit+falloff {
		return 0
	}
	return smoothstep01(((limit + falloff) - v) / falloff)
}

func angularDiffDeg(a, b float32) float32 {
	d := math.Mod(float64(a)-float64(b)+540.0, 360.0)
	if d < 0 {
		d += 360.0
	}
	d -= 180.0
	return float32(math.Abs(d))
}

// quantizeNormalizedWeights normalizes non-negative weights (falling back to
// layer 0 = 1 when total <= 1e-6) and quantizes them into uint8 channels
// summing strictly to 255 using deterministic largest-remainder apportionment.
func quantizeNormalizedWeights(raw []float32) [MaxTerrainLayers]uint8 {
	var out [MaxTerrainLayers]uint8
	n := min(len(raw), MaxTerrainLayers)
	if n == 0 {
		return out
	}
	var sum float64
	var norm [MaxTerrainLayers]float64
	for i := range n {
		v := float64(raw[i])
		if v > 0 && !math.IsNaN(v) && !math.IsInf(v, 0) {
			norm[i] = v
			sum += v
		}
	}
	if sum <= 1e-6 {
		out[0] = 255
		return out
	}
	inv := 255.0 / sum
	var rem [MaxTerrainLayers]float64
	used := 0
	for i := range n {
		scaled := norm[i] * inv
		fl := int(math.Floor(scaled))
		if fl > 255 {
			fl = 255
		}
		out[i] = uint8(fl)
		rem[i] = scaled - float64(fl)
		used += fl
	}
	leftover := 255 - used
	for range leftover {
		bestIdx := 0
		bestRem := -1.0
		for i := range n {
			if out[i] < 255 && rem[i] > bestRem {
				bestRem = rem[i]
				bestIdx = i
			}
		}
		out[bestIdx]++
		rem[bestIdx] = -1.0
	}
	return out
}

func hashGrid2D(ix, iz int64, seed uint64) float64 {
	x := uint64(ix)*0x9e3779b97f4a7c15 ^ uint64(iz)*0xbf58476d1ce4e5b9 ^ (seed * 0x94d049bb133111eb)
	x += 0x9e3779b97f4a7c15
	x = (x ^ (x >> 30)) * 0xbf58476d1ce4e5b9
	x = (x ^ (x >> 27)) * 0x94d049bb133111eb
	x = x ^ (x >> 31)
	// Map top 53 bits to [0, 1).
	return float64(x>>11) * (1.0 / (1 << 53))
}

func valueNoise2D(x, z float64, seed uint64) float64 {
	ix := int64(x)
	if float64(ix) > x {
		ix--
	}
	iz := int64(z)
	if float64(iz) > z {
		iz--
	}
	fx := x - float64(ix)
	fz := z - float64(iz)
	sx := fx * fx * (3 - 2*fx)
	sz := fz * fz * (3 - 2*fz)

	n00 := hashGrid2D(ix, iz, seed)
	n10 := hashGrid2D(ix+1, iz, seed)
	n01 := hashGrid2D(ix, iz+1, seed)
	n11 := hashGrid2D(ix+1, iz+1, seed)

	top := n00 + (n10-n00)*sx
	bot := n01 + (n11-n01)*sx
	return top + (bot-top)*sz
}

// autoSplatFBM2D evaluates deterministic 3-octave value noise normalized to [0, 1].
func autoSplatFBM2D(x, z float64, seed uint64) float32 {
	const (
		octaves = 3
		gain    = 0.5
		lacun   = 2.0
	)
	amp := 1.0
	freq := 1.0
	var total, ampSum float64
	for o := range octaves {
		total += valueNoise2D(x*freq, z*freq, seed+uint64(o)*0x517cc1b727220a95) * amp
		ampSum += amp
		amp *= gain
		freq *= lacun
	}
	return float32(total / ampSum)
}
