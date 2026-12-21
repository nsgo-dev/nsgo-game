package world3d

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// ErrInvalidSplineStamp is wrapped by errors returned by [StampSpline].
var ErrInvalidSplineStamp = errors.New("world3d: invalid spline stamp")

// SplineHeightMode controls how [StampSpline] modifies [Heightmap.Heights]
// relative to the stamped curve's world Y elevation.
type SplineHeightMode uint8

const (
	// SplineHeightConform both raises low terrain and lowers high terrain to
	// match the curve elevation plus VerticalOffset (graded roads).
	SplineHeightConform SplineHeightMode = iota
	// SplineHeightCutOnly only lowers terrain sitting above the target elevation
	// (riverbeds, trenches, and carved trails).
	SplineHeightCutOnly
	// SplineHeightFillOnly only raises terrain sitting below the target elevation
	// (raised embankments, levees, and causeways).
	SplineHeightFillOnly
	// SplineHeightNone leaves Heightmap.Heights unmodified so only splat weights
	// and/or foliage density maps are stamped.
	SplineHeightNone
)

// TerrainWorldRect describes a dirty axis-aligned XZ rectangle in terrain world
// space returned by terrain modification APIs such as [StampSpline].
// Pass MinX, MinZ, MaxX, MaxZ directly to Terrain.InvalidateWorldRect.
type TerrainWorldRect struct {
	MinX  float32
	MinZ  float32
	MaxX  float32
	MaxZ  float32
	Valid bool
}

func (r *TerrainWorldRect) expand(x, z float32) {
	if !r.Valid {
		r.MinX, r.MaxX = x, x
		r.MinZ, r.MaxZ = z, z
		r.Valid = true
		return
	}
	if x < r.MinX {
		r.MinX = x
	}
	if x > r.MaxX {
		r.MaxX = x
	}
	if z < r.MinZ {
		r.MinZ = z
	}
	if z > r.MaxZ {
		r.MaxZ = z
	}
}

// SplineStampOptions configures [StampSpline] height conformation, splat layer
// painting, and foliage density clearing along a [math3d.Curve3D].
type SplineStampOptions struct {
	// Width is the full core width of the stamped corridor in world units (> 0).
	Width float32
	// ShoulderWidth is the smooth falloff width on each side beyond Width/2 in world units (>= 0).
	ShoulderWidth float32
	// HeightMode selects how terrain heights conform to the curve (default: SplineHeightConform).
	HeightMode SplineHeightMode
	// VerticalOffset shifts the target world Y elevation relative to the curve's Y
	// (e.g., negative to carve a sunken riverbed, positive for a raised causeway).
	VerticalOffset float32
	// HeightStrength scales height conformation in [0, 1]; 0 defaults to 1.0 when HeightMode != SplineHeightNone.
	HeightStrength float32

	// SplatLayer selects the target layer index in [0, splat.LayerCount()) painted
	// when splat != nil. Negative disables splat painting.
	SplatLayer int
	// SplatStrength controls the peak target layer weight painted along the core
	// in [0, 1]; 0 defaults to 1.0 when splat != nil and SplatLayer >= 0.
	SplatStrength float32
	// SplatWidth optionally overrides the core splat painting width (0 defaults to Width).
	SplatWidth float32
	// SplatFalloff optionally overrides the splat feather width on each side (0 defaults to ShoulderWidth).
	SplatFalloff float32

	// ClearFoliage clears foliage density maps in hm.FoliageDensity along the
	// stamped corridor. Setting FoliageLayers also activates foliage clearing.
	ClearFoliage bool
	// FoliageLayers optionally restricts clearing to specific layer keys in
	// hm.FoliageDensity; when empty and ClearFoliage is true, every attached layer is cleared.
	FoliageLayers []string
	// FoliageClearMargin expands the full-clear half-width beyond Width/2 on each side (>= 0).
	FoliageClearMargin float32
	// FoliageStrength controls the peak foliage density reduction in [0, 1];
	// 0 defaults to 1.0 (complete clearing in the core) when clearing is enabled.
	FoliageStrength float32

	// SampleSpacing sets the arc-length discretization step along curve in world
	// units; 0 defaults to max(hm.CellSize*0.5, 0.25).
	SampleSpacing float32
}

func validateSplineStampOptions(hm *Heightmap, splat *TerrainSplatMap, curve math3d.Curve3D, opts SplineStampOptions) error {
	if err := validateHeightmapFinite(hm, ErrInvalidSplineStamp); err != nil {
		return err
	}
	if curve == nil {
		return fmt.Errorf("%w: nil curve", ErrInvalidSplineStamp)
	}
	if !terrainFinite(opts.Width) || opts.Width <= 0 {
		return fmt.Errorf("%w: Width = %v must be finite and > 0", ErrInvalidSplineStamp, opts.Width)
	}
	if !terrainFinite(opts.ShoulderWidth) || opts.ShoulderWidth < 0 {
		return fmt.Errorf("%w: ShoulderWidth = %v must be finite and >= 0", ErrInvalidSplineStamp, opts.ShoulderWidth)
	}
	if opts.HeightMode > SplineHeightNone {
		return fmt.Errorf("%w: unknown HeightMode %d", ErrInvalidSplineStamp, opts.HeightMode)
	}
	if !terrainFinite(opts.VerticalOffset) {
		return fmt.Errorf("%w: VerticalOffset = %v must be finite", ErrInvalidSplineStamp, opts.VerticalOffset)
	}
	if !terrainFinite(opts.HeightStrength) || opts.HeightStrength < 0 || opts.HeightStrength > 1 {
		return fmt.Errorf("%w: HeightStrength = %v must be finite in [0, 1]", ErrInvalidSplineStamp, opts.HeightStrength)
	}
	if opts.HeightMode != SplineHeightNone && (!terrainFinite(hm.HeightScale) || hm.HeightScale <= 0) {
		return fmt.Errorf("%w: heightmap HeightScale = %v must be finite and > 0 for height stamping", ErrInvalidSplineStamp, hm.HeightScale)
	}
	if !terrainFinite(opts.SplatStrength) || opts.SplatStrength < 0 || opts.SplatStrength > 1 {
		return fmt.Errorf("%w: SplatStrength = %v must be finite in [0, 1]", ErrInvalidSplineStamp, opts.SplatStrength)
	}
	if !terrainFinite(opts.SplatWidth) || opts.SplatWidth < 0 {
		return fmt.Errorf("%w: SplatWidth = %v must be finite and >= 0", ErrInvalidSplineStamp, opts.SplatWidth)
	}
	if !terrainFinite(opts.SplatFalloff) || opts.SplatFalloff < 0 {
		return fmt.Errorf("%w: SplatFalloff = %v must be finite and >= 0", ErrInvalidSplineStamp, opts.SplatFalloff)
	}
	if splat != nil && opts.SplatLayer >= 0 {
		sw, sh := splat.Width(), splat.Height()
		if splat.LayerCount() == 0 || sw <= 0 || sh <= 0 || len(splat.splat0.rgba) < sw*sh*4 {
			return fmt.Errorf("%w: splat map is empty or truncated", ErrInvalidSplineStamp)
		}
		if opts.SplatLayer >= splat.LayerCount() {
			return fmt.Errorf("%w: SplatLayer %d out of range [0, %d)", ErrInvalidSplineStamp, opts.SplatLayer, splat.LayerCount())
		}
		if splat.LayerCount() > 4 {
			if !splat.hasSplat1 || splat.splat1.width != sw || splat.splat1.height != sh || len(splat.splat1.rgba) < sw*sh*4 {
				return fmt.Errorf("%w: splat1 (%dx%d) must exist and match splat0 dimensions (%dx%d) for %d layers",
					ErrInvalidSplineStamp, splat.splat1.width, splat.splat1.height, sw, sh, splat.LayerCount())
			}
		}
	}
	if !terrainFinite(opts.FoliageClearMargin) || opts.FoliageClearMargin < 0 {
		return fmt.Errorf("%w: FoliageClearMargin = %v must be finite and >= 0", ErrInvalidSplineStamp, opts.FoliageClearMargin)
	}
	if !terrainFinite(opts.FoliageStrength) || opts.FoliageStrength < 0 || opts.FoliageStrength > 1 {
		return fmt.Errorf("%w: FoliageStrength = %v must be finite in [0, 1]", ErrInvalidSplineStamp, opts.FoliageStrength)
	}
	if !terrainFinite(opts.SampleSpacing) || opts.SampleSpacing < 0 {
		return fmt.Errorf("%w: SampleSpacing = %v must be finite and >= 0", ErrInvalidSplineStamp, opts.SampleSpacing)
	}
	return nil
}

type splineSeg struct {
	ax, ay, az float32
	bx, by, bz float32
	minX, maxX float32
	minZ, maxZ float32
}

func sampleCurvePolyline(curve math3d.Curve3D, step float32) ([]splineSeg, TerrainWorldRect, error) {
	length := curve.Length()
	if !terrainFinite(length) || length < 0 {
		return nil, TerrainWorldRect{}, fmt.Errorf("%w: non-finite or negative curve length %v", ErrInvalidSplineStamp, length)
	}
	if length <= 1e-6 {
		p := curve.Point(0)
		if !terrainFinite(p.X) || !terrainFinite(p.Y) || !terrainFinite(p.Z) {
			return nil, TerrainWorldRect{}, fmt.Errorf("%w: curve contains non-finite coordinates", ErrInvalidSplineStamp)
		}
		seg := splineSeg{
			ax: p.X, ay: p.Y, az: p.Z,
			bx: p.X, by: p.Y, bz: p.Z,
			minX: p.X, maxX: p.X, minZ: p.Z, maxZ: p.Z,
		}
		return []splineSeg{seg}, TerrainWorldRect{MinX: p.X, MinZ: p.Z, MaxX: p.X, MaxZ: p.Z, Valid: true}, nil
	}

	steps := max(int(math.Ceil(float64(length)/float64(step))), 1)
	if steps > 100_000 {
		steps = 100_000
	}
	pts := make([]math3d.Vec3, steps+1)
	var bounds TerrainWorldRect
	for i := 0; i <= steps; i++ {
		var p math3d.Vec3
		switch i {
		case 0:
			p = curve.Point(0)
		case steps:
			p = curve.Point(1)
		default:
			d := length * float32(i) / float32(steps)
			p = curve.PointAtDistance(d)
		}
		if !terrainFinite(p.X) || !terrainFinite(p.Y) || !terrainFinite(p.Z) {
			return nil, TerrainWorldRect{}, fmt.Errorf("%w: curve sample %d contains non-finite coordinates", ErrInvalidSplineStamp, i)
		}
		pts[i] = p
		bounds.expand(p.X, p.Z)
	}

	segs := make([]splineSeg, steps)
	for i := range steps {
		a, b := pts[i], pts[i+1]
		segs[i] = splineSeg{
			ax: a.X, ay: a.Y, az: a.Z,
			bx: b.X, by: b.Y, bz: b.Z,
			minX: min(a.X, b.X), maxX: max(a.X, b.X),
			minZ: min(a.Z, b.Z), maxZ: max(a.Z, b.Z),
		}
	}
	return segs, bounds, nil
}

// closestXZOnSeg returns squared XZ distance from (px, pz) to segment s and
// the interpolated world Y elevation at the closest point.
func closestXZOnSeg(px, pz float32, s splineSeg) (distSq, targetY float32) {
	dx := s.bx - s.ax
	dz := s.bz - s.az
	lenSq := dx*dx + dz*dz
	var t float32
	if lenSq > 1e-12 {
		t = ((px-s.ax)*dx + (pz-s.az)*dz) / lenSq
		if t < 0 {
			t = 0
		} else if t > 1 {
			t = 1
		}
	}
	cx := s.ax + t*dx
	cz := s.az + t*dz
	ex := px - cx
	ez := pz - cz
	return ex*ex + ez*ez, s.ay + t*(s.by-s.ay)
}

func splineShoulderFalloff(dist, halfWidth, shoulder float32) float32 {
	if dist <= halfWidth {
		return 1
	}
	if shoulder <= 0 || dist >= halfWidth+shoulder {
		return 0
	}
	t := (dist - halfWidth) / shoulder
	return 1 - t*t*(3-2*t)
}

// StampSpline conforms hm.Heights along curve (cut/fill roadbed or riverbed
// with smooth C1 shoulder falloff), optionally paints opts.SplatLayer into
// splat (preserving normalized weight sums), and optionally clears matching
// foliage masks in hm.FoliageDensity.
//
// It returns the tight dirty world XZ rectangle enclosing all modified terrain
// samples (suitable for Terrain.InvalidateWorldRect) with Valid == false when
// the curve's influence lies completely outside hm's footprint.
func StampSpline(hm *Heightmap, splat *TerrainSplatMap, curve math3d.Curve3D, opts SplineStampOptions) (TerrainWorldRect, error) {
	if err := validateSplineStampOptions(hm, splat, curve, opts); err != nil {
		return TerrainWorldRect{}, err
	}

	step := opts.SampleSpacing
	if step == 0 {
		step = max(hm.CellSize*0.5, 0.25)
	}
	segs, curveBounds, err := sampleCurvePolyline(curve, step)
	if err != nil {
		return TerrainWorldRect{}, err
	}

	heightHalfW := opts.Width * 0.5
	heightRadius := heightHalfW + opts.ShoulderWidth
	heightStrength := opts.HeightStrength
	if heightStrength == 0 && opts.HeightMode != SplineHeightNone {
		heightStrength = 1
	}

	paintSplat := splat != nil && opts.SplatLayer >= 0
	splatHalfW := heightHalfW
	if opts.SplatWidth > 0 {
		splatHalfW = opts.SplatWidth * 0.5
	}
	splatFalloff := opts.ShoulderWidth
	if opts.SplatFalloff > 0 {
		splatFalloff = opts.SplatFalloff
	}
	splatRadius := splatHalfW + splatFalloff
	splatStrength := opts.SplatStrength
	if splatStrength == 0 && paintSplat {
		splatStrength = 1
	}

	clearFoliage := (opts.ClearFoliage || len(opts.FoliageLayers) > 0) && len(hm.FoliageDensity) > 0
	foliageHalfW := heightHalfW + opts.FoliageClearMargin
	foliageFalloff := opts.ShoulderWidth
	foliageRadius := foliageHalfW + foliageFalloff
	foliageStrength := opts.FoliageStrength
	if foliageStrength == 0 && clearFoliage {
		foliageStrength = 1
	}

	maxRadius := heightRadius
	if paintSplat && splatRadius > maxRadius {
		maxRadius = splatRadius
	}
	if clearFoliage && foliageRadius > maxRadius {
		maxRadius = foliageRadius
	}

	spanX := float32(hm.Cols-1) * hm.CellSize
	spanZ := float32(hm.Rows-1) * hm.CellSize
	hmMinX, hmMaxX := hm.Origin.X, hm.Origin.X+spanX
	hmMinZ, hmMaxZ := hm.Origin.Z, hm.Origin.Z+spanZ

	if curveBounds.MaxX+maxRadius < hmMinX || curveBounds.MinX-maxRadius > hmMaxX ||
		curveBounds.MaxZ+maxRadius < hmMinZ || curveBounds.MinZ-maxRadius > hmMaxZ {
		return TerrainWorldRect{}, nil
	}

	var dirty TerrainWorldRect

	// 1. Heightmap conformation pass.
	if opts.HeightMode != SplineHeightNone && heightStrength > 0 {
		cMin := max(0, int(math.Floor(float64((curveBounds.MinX-heightRadius-hmMinX)/hm.CellSize))))
		cMax := min(hm.Cols-1, int(math.Ceil(float64((curveBounds.MaxX+heightRadius-hmMinX)/hm.CellSize))))
		rMin := max(0, int(math.Floor(float64((curveBounds.MinZ-heightRadius-hmMinZ)/hm.CellSize))))
		rMax := min(hm.Rows-1, int(math.Ceil(float64((curveBounds.MaxZ+heightRadius-hmMinZ)/hm.CellSize))))
		if cMin <= cMax && rMin <= rMax {
			bw := cMax - cMin + 1
			bh := rMax - rMin + 1
			bestD2 := make([]float32, bw*bh)
			bestY := make([]float32, bw*bh)
			rSq := heightRadius * heightRadius
			for i := range bestD2 {
				bestD2[i] = math.MaxFloat32
			}
			for _, seg := range segs {
				sc0 := max(cMin, int(math.Floor(float64((seg.minX-heightRadius-hmMinX)/hm.CellSize))))
				sc1 := min(cMax, int(math.Ceil(float64((seg.maxX+heightRadius-hmMinX)/hm.CellSize))))
				sr0 := max(rMin, int(math.Floor(float64((seg.minZ-heightRadius-hmMinZ)/hm.CellSize))))
				sr1 := min(rMax, int(math.Ceil(float64((seg.maxZ+heightRadius-hmMinZ)/hm.CellSize))))
				for r := sr0; r <= sr1; r++ {
					wz := hmMinZ + float32(r)*hm.CellSize
					rowOff := (r - rMin) * bw
					for c := sc0; c <= sc1; c++ {
						wx := hmMinX + float32(c)*hm.CellSize
						d2, ty := closestXZOnSeg(wx, wz, seg)
						idx := rowOff + (c - cMin)
						if d2 <= rSq && d2 < bestD2[idx] {
							bestD2[idx] = d2
							bestY[idx] = ty
						}
					}
				}
			}

			invHeightScale := 1.0 / hm.HeightScale
			for r := rMin; r <= rMax; r++ {
				wz := hmMinZ + float32(r)*hm.CellSize
				rowOff := (r - rMin) * bw
				hmRow := r * hm.Cols
				for c := cMin; c <= cMax; c++ {
					d2 := bestD2[rowOff+(c-cMin)]
					if d2 > rSq {
						continue
					}
					alpha := heightStrength * splineShoulderFalloff(float32(math.Sqrt(float64(d2))), heightHalfW, opts.ShoulderWidth)
					if alpha <= 0 {
						continue
					}
					targetY := bestY[rowOff+(c-cMin)] + opts.VerticalOffset
					curY := hm.Origin.Y + hm.Heights[hmRow+c]*hm.HeightScale
					switch opts.HeightMode {
					case SplineHeightCutOnly:
						if curY <= targetY {
							continue
						}
					case SplineHeightFillOnly:
						if curY >= targetY {
							continue
						}
					}
					newY := curY + (targetY-curY)*alpha
					hm.Heights[hmRow+c] = (newY - hm.Origin.Y) * invHeightScale
					dirty.expand(hmMinX+float32(c)*hm.CellSize, wz)
				}
			}
		}
	}

	// 2. Splat layer painting pass (texel-center mapping matching TerrainSplatMap.SampleUV).
	if paintSplat && splatStrength > 0 {
		sw, sh := splat.Width(), splat.Height()
		layerCount := splat.LayerCount()
		xMin := max(0, int(math.Floor(float64((curveBounds.MinX-splatRadius-hmMinX)/spanX*float32(sw)-0.5))))
		xMax := min(sw-1, int(math.Ceil(float64((curveBounds.MaxX+splatRadius-hmMinX)/spanX*float32(sw)-0.5))))
		yMin := max(0, int(math.Floor(float64((curveBounds.MinZ-splatRadius-hmMinZ)/spanZ*float32(sh)-0.5))))
		yMax := min(sh-1, int(math.Ceil(float64((curveBounds.MaxZ+splatRadius-hmMinZ)/spanZ*float32(sh)-0.5))))
		if xMin <= xMax && yMin <= yMax {
			bw := xMax - xMin + 1
			bh := yMax - yMin + 1
			bestD2 := make([]float32, bw*bh)
			rSq := splatRadius * splatRadius
			for i := range bestD2 {
				bestD2[i] = math.MaxFloat32
			}
			for _, seg := range segs {
				sx0 := max(xMin, int(math.Floor(float64((seg.minX-splatRadius-hmMinX)/spanX*float32(sw)-0.5))))
				sx1 := min(xMax, int(math.Ceil(float64((seg.maxX+splatRadius-hmMinX)/spanX*float32(sw)-0.5))))
				sy0 := max(yMin, int(math.Floor(float64((seg.minZ-splatRadius-hmMinZ)/spanZ*float32(sh)-0.5))))
				sy1 := min(yMax, int(math.Ceil(float64((seg.maxZ+splatRadius-hmMinZ)/spanZ*float32(sh)-0.5))))
				for py := sy0; py <= sy1; py++ {
					wz := hmMinZ + (float32(py)+0.5)/float32(sh)*spanZ
					rowOff := (py - yMin) * bw
					for px := sx0; px <= sx1; px++ {
						wx := hmMinX + (float32(px)+0.5)/float32(sw)*spanX
						d2, _ := closestXZOnSeg(wx, wz, seg)
						idx := rowOff + (px - xMin)
						if d2 <= rSq && d2 < bestD2[idx] {
							bestD2[idx] = d2
						}
					}
				}
			}

			var curW [MaxTerrainLayers]float32
			for py := yMin; py <= yMax; py++ {
				wz := hmMinZ + (float32(py)+0.5)/float32(sh)*spanZ
				rowOff := (py - yMin) * bw
				for px := xMin; px <= xMax; px++ {
					d2 := bestD2[rowOff+(px-xMin)]
					if d2 > rSq {
						continue
					}
					alpha := splatStrength * splineShoulderFalloff(float32(math.Sqrt(float64(d2))), splatHalfW, splatFalloff)
					if alpha <= 0 {
						continue
					}
					var sum float32
					for li := range layerCount {
						w := splat.TexelWeight(li, px, py)
						curW[li] = w
						sum += w
					}
					if sum <= 1e-6 {
						for li := range layerCount {
							curW[li] = 0
						}
						curW[0] = 1
					} else {
						inv := 1 / sum
						for li := range layerCount {
							curW[li] *= inv
						}
					}
					keep := 1 - alpha
					for li := range layerCount {
						curW[li] *= keep
					}
					curW[opts.SplatLayer] += alpha

					q := quantizeNormalizedWeights(curW[:layerCount])
					off := (py*sw + px) * 4
					for c := range min(layerCount, 4) {
						splat.splat0.rgba[off+c] = q[c]
					}
					if layerCount > 4 && splat.hasSplat1 {
						for c := 4; c < layerCount; c++ {
							splat.splat1.rgba[off+(c-4)] = q[c]
						}
					}
					dirty.expand(hmMinX+(float32(px)+0.5)/float32(sw)*spanX, wz)
				}
			}
		}
	}

	// 3. Foliage density clearing pass (vertex-aligned mapping matching DensityMap.Sample).
	if clearFoliage && foliageStrength > 0 {
		targetMaps := make([]*DensityMap, 0, len(hm.FoliageDensity))
		if len(opts.FoliageLayers) > 0 {
			for _, name := range opts.FoliageLayers {
				if dm := hm.FoliageDensity[name]; dm != nil && dm.Width > 0 && dm.Height > 0 && len(dm.Data) >= dm.Width*dm.Height {
					targetMaps = append(targetMaps, dm)
				}
			}
		} else {
			for _, dm := range hm.FoliageDensity {
				if dm != nil && dm.Width > 0 && dm.Height > 0 && len(dm.Data) >= dm.Width*dm.Height {
					targetMaps = append(targetMaps, dm)
				}
			}
		}

		rSq := foliageRadius * foliageRadius
		for _, dm := range targetMaps {
			dw, dh := dm.Width, dm.Height
			coordX := func(x int) float32 {
				if dw <= 1 {
					return hmMinX + 0.5*spanX
				}
				return hmMinX + float32(x)/float32(dw-1)*spanX
			}
			coordZ := func(y int) float32 {
				if dh <= 1 {
					return hmMinZ + 0.5*spanZ
				}
				return hmMinZ + float32(y)/float32(dh-1)*spanZ
			}
			idxRange := func(loW, hiW, minW, span float32, n int) (int, int) {
				if n <= 1 {
					return 0, 0
				}
				scale := float32(n-1) / span
				i0 := max(0, int(math.Floor(float64((loW-minW)*scale))))
				i1 := min(n-1, int(math.Ceil(float64((hiW-minW)*scale))))
				return i0, i1
			}

			xMin, xMax := idxRange(curveBounds.MinX-foliageRadius, curveBounds.MaxX+foliageRadius, hmMinX, spanX, dw)
			yMin, yMax := idxRange(curveBounds.MinZ-foliageRadius, curveBounds.MaxZ+foliageRadius, hmMinZ, spanZ, dh)
			if xMin > xMax || yMin > yMax {
				continue
			}
			bw := xMax - xMin + 1
			bh := yMax - yMin + 1
			bestD2 := make([]float32, bw*bh)
			for i := range bestD2 {
				bestD2[i] = math.MaxFloat32
			}
			for _, seg := range segs {
				sx0, sx1 := idxRange(seg.minX-foliageRadius, seg.maxX+foliageRadius, hmMinX, spanX, dw)
				sy0, sy1 := idxRange(seg.minZ-foliageRadius, seg.maxZ+foliageRadius, hmMinZ, spanZ, dh)
				sx0 = max(sx0, xMin)
				sx1 = min(sx1, xMax)
				sy0 = max(sy0, yMin)
				sy1 = min(sy1, yMax)
				for py := sy0; py <= sy1; py++ {
					wz := coordZ(py)
					rowOff := (py - yMin) * bw
					for px := sx0; px <= sx1; px++ {
						wx := coordX(px)
						d2, _ := closestXZOnSeg(wx, wz, seg)
						idx := rowOff + (px - xMin)
						if d2 <= rSq && d2 < bestD2[idx] {
							bestD2[idx] = d2
						}
					}
				}
			}

			for py := yMin; py <= yMax; py++ {
				wz := coordZ(py)
				rowOff := (py - yMin) * bw
				for px := xMin; px <= xMax; px++ {
					d2 := bestD2[rowOff+(px-xMin)]
					if d2 > rSq {
						continue
					}
					alpha := foliageStrength * splineShoulderFalloff(float32(math.Sqrt(float64(d2))), foliageHalfW, foliageFalloff)
					if alpha <= 0 {
						continue
					}
					cur := dm.At(px, py)
					next := cur * (1 - alpha)
					if next != cur {
						dm.Set(px, py, next)
						dirty.expand(coordX(px), wz)
					}
				}
			}
		}
	}

	return dirty, nil
}
