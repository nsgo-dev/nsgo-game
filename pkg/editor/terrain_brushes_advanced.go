package editor

import (
	"image"
	"image/color"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// TerrainNoiseMode controls whether TerrainBrushNoise applies centered bipolar,
// additive, or subtractive procedural FBM detail.
type TerrainNoiseMode int

const (
	// TerrainNoiseBipolar applies centered detail in [-1, +1] around the current height.
	TerrainNoiseBipolar TerrainNoiseMode = iota
	// TerrainNoiseAdd applies strictly non-negative detail in [0, +1].
	TerrainNoiseAdd
	// TerrainNoiseSubtract applies strictly non-positive detail in [-1, 0].
	TerrainNoiseSubtract
)

// String returns a human-readable label for m.
func (m TerrainNoiseMode) String() string {
	switch m {
	case TerrainNoiseBipolar:
		return "Bipolar"
	case TerrainNoiseAdd:
		return "Add"
	case TerrainNoiseSubtract:
		return "Subtract"
	default:
		return "Unknown"
	}
}

// TerrainStampPreset selects a built-in procedural alpha heightmap stamp for TerrainBrushStamp.
type TerrainStampPreset int

const (
	// TerrainStampCustom uses TerrainBrush.StampGrid when populated, or falls back to TerrainStampPlateau.
	TerrainStampCustom TerrainStampPreset = iota
	// TerrainStampPlateau stamps a flat-topped mesa with smooth sloped sides.
	TerrainStampPlateau
	// TerrainStampCrater stamps a raised circular rim surrounding a recessed basin.
	TerrainStampCrater
	// TerrainStampRidge stamps an elongated mountain ridge aligned along the stamp X axis.
	TerrainStampRidge
	// TerrainStampCone stamps a smooth conical peak.
	TerrainStampCone
)

// String returns a human-readable label for p.
func (p TerrainStampPreset) String() string {
	switch p {
	case TerrainStampCustom:
		return "Custom"
	case TerrainStampPlateau:
		return "Plateau"
	case TerrainStampCrater:
		return "Crater"
	case TerrainStampRidge:
		return "Ridge"
	case TerrainStampCone:
		return "Cone"
	default:
		return "Unknown"
	}
}

// TerrainStampMode selects how TerrainBrushStamp combines stamp heights with existing terrain heights.
type TerrainStampMode int

const (
	// TerrainStampAdd raises terrain proportionally to the stamp alpha and brush strength.
	TerrainStampAdd TerrainStampMode = iota
	// TerrainStampSubtract carves terrain proportionally to the stamp alpha and brush strength.
	TerrainStampSubtract
	// TerrainStampSet blends terrain heights toward TargetHeight * stampAlpha (or stampAlpha when TargetHeight <= 0).
	TerrainStampSet
	// TerrainStampMax raises terrain up to the stamp envelope without lowering already-higher vertices.
	TerrainStampMax
)

// String returns a human-readable label for m.
func (m TerrainStampMode) String() string {
	switch m {
	case TerrainStampAdd:
		return "Add"
	case TerrainStampSubtract:
		return "Subtract"
	case TerrainStampSet:
		return "Set"
	case TerrainStampMax:
		return "Max"
	default:
		return "Unknown"
	}
}

func (b TerrainBrush) effectiveRampWidth() float32 {
	if !finite32(b.RampWidth) || b.RampWidth <= 0 {
		return b.effectiveRadius() * 2
	}
	return b.RampWidth
}

func (b TerrainBrush) effectiveTerraceSteps() int {
	if b.TerraceSteps <= 0 {
		return 8
	}
	return clampInt(b.TerraceSteps, 1, 256)
}

func (b TerrainBrush) effectiveTerraceStepHeight() float32 {
	if !finite32(b.TerraceStepHeight) || b.TerraceStepHeight <= 0 {
		return 0
	}
	return b.TerraceStepHeight
}

func (b TerrainBrush) effectiveTerraceSharpness() float32 {
	if !finite32(b.TerraceSharpness) || b.TerraceSharpness <= 0 {
		return 0.75
	}
	if b.TerraceSharpness > 1 {
		return 1
	}
	return b.TerraceSharpness
}

func (b TerrainBrush) effectiveNoiseScale() float32 {
	if !finite32(b.NoiseScale) || b.NoiseScale <= 0 {
		return 0.08
	}
	return b.NoiseScale
}

func (b TerrainBrush) effectiveNoiseOctaves() int {
	if b.NoiseOctaves <= 0 {
		return 4
	}
	return clampInt(b.NoiseOctaves, 1, 8)
}

func (b TerrainBrush) effectiveErosionIterations() int {
	if b.ErosionIterations <= 0 {
		return 4
	}
	return clampInt(b.ErosionIterations, 1, 32)
}

func (b TerrainBrush) effectiveTalusAngle() float32 {
	if !finite32(b.TalusAngle) || b.TalusAngle <= 0 {
		return 35
	}
	if b.TalusAngle < 1 {
		return 1
	}
	if b.TalusAngle > 89 {
		return 89
	}
	return b.TalusAngle
}

func (b TerrainBrush) effectiveStampScale() float32 {
	if !finite32(b.StampScale) || b.StampScale <= 0 {
		return 1
	}
	return b.StampScale
}

func (b TerrainBrush) effectiveStampRotation() float32 {
	if !finite32(b.StampRotation) {
		return 0
	}
	return b.StampRotation
}

// LoadTerrainStampImage converts an image into a normalized [0, 1] row-major
// grayscale heightmap stamp grid suitable for TerrainBrush.StampGrid.
func LoadTerrainStampImage(img image.Image) (grid []float32, width, height int) {
	if img == nil {
		return nil, 0, 0
	}
	b := img.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil, 0, 0
	}
	out := make([]float32, w*h)
	const inv65535 = float32(1.0 / 65535.0)
	for y := range h {
		rowBase := y * w
		for x := range w {
			g := color.Gray16Model.Convert(img.At(b.Min.X+x, b.Min.Y+y)).(color.Gray16)
			out[rowBase+x] = float32(g.Y) * inv65535
		}
	}
	return out, w, h
}

// GenerateTerrainStampPreset generates a size x size normalized [0, 1] procedural
// alpha stamp grid for preset. When size < 2, size defaults to 32.
func GenerateTerrainStampPreset(preset TerrainStampPreset, size int) (grid []float32, width, height int) {
	if size < 2 {
		size = 32
	}
	if size > 512 {
		size = 512
	}
	if preset == TerrainStampCustom {
		preset = TerrainStampPlateau
	}
	out := make([]float32, size*size)
	denom := float32(size - 1)
	for y := range size {
		v := float32(y) / denom
		row := y * size
		for x := range size {
			u := float32(x) / denom
			out[row+x] = evalStampPreset(preset, u, v)
		}
	}
	return out, size, size
}

func evalStampPreset(preset TerrainStampPreset, u, v float32) float32 {
	nx := u*2 - 1
	ny := v*2 - 1
	r := float32(math.Hypot(float64(nx), float64(ny)))
	if r >= 1 {
		return 0
	}
	switch preset {
	case TerrainStampCrater:
		// Smooth raised rim peaking around r=0.58 with recessed interior bowl.
		rim := float32(math.Exp(-math.Pow(float64((r-0.58)/0.18), 2)))
		bowl := float32(0)
		if r < 0.55 {
			t := r / 0.55
			bowl = 0.25 * t * t
		} else {
			t := clamp01f32((r - 0.55) / 0.45)
			bowl = 0.25 * (1 - t*t*(3-2*t))
		}
		edge := 1 - clamp01f32((r-0.75)/0.25)
		edge = edge * edge * (3 - 2*edge)
		return clamp01f32((0.25 + 0.75*rim - (0.25 - bowl)) * edge)
	case TerrainStampRidge:
		// Elongated ridge along local X axis with smooth Gaussian cross-section and tapered ends.
		along := 1 - clamp01f32(float32(math.Abs(float64(nx))))
		along = along * along * (3 - 2*along)
		across := float32(math.Abs(float64(ny)))
		cross := float32(math.Exp(-float64(across*across) * 7.5))
		radMask := 1 - clamp01f32((r-0.75)/0.25)
		radMask = radMask * radMask * (3 - 2*radMask)
		return clamp01f32(along * cross * radMask)
	case TerrainStampCone:
		return clamp01f32(1 - r)
	default:
		// Plateau: flat top for r <= 0.45, smooth C1 ramp down to 0 at r = 1.
		if r <= 0.45 {
			return 1
		}
		t := clamp01f32((r - 0.45) / 0.55)
		return 1 - t*t*(3-2*t)
	}
}

const maxTerrainStampDim = 4096

func validTerrainStampGrid(b TerrainBrush) bool {
	return b.StampWidth >= 2 && b.StampHeight >= 2 &&
		b.StampWidth <= maxTerrainStampDim && b.StampHeight <= maxTerrainStampDim &&
		len(b.StampGrid) >= b.StampWidth*b.StampHeight
}

func stampSyncRadius(b TerrainBrush) float32 {
	r := b.effectiveRadius() * b.effectiveStampScale()
	if !finite32(r) || r <= 0 {
		return 0
	}
	rot := b.effectiveStampRotation()
	c := float32(math.Abs(math.Cos(float64(rot))))
	s := float32(math.Abs(math.Sin(float64(rot))))
	return r * (c + s)
}

func sampleTerrainStamp(b TerrainBrush, u, v float32) float32 {
	if u < 0 || u > 1 || v < 0 || v > 1 {
		return 0
	}
	if validTerrainStampGrid(b) {
		fx := u * float32(b.StampWidth-1)
		fy := v * float32(b.StampHeight-1)
		x0 := clampInt(int(math.Floor(float64(fx))), 0, b.StampWidth-1)
		y0 := clampInt(int(math.Floor(float64(fy))), 0, b.StampHeight-1)
		x1 := min(x0+1, b.StampWidth-1)
		y1 := min(y0+1, b.StampHeight-1)
		tx := fx - float32(x0)
		ty := fy - float32(y0)
		v00 := clamp01f32(b.StampGrid[y0*b.StampWidth+x0])
		v10 := clamp01f32(b.StampGrid[y0*b.StampWidth+x1])
		v01 := clamp01f32(b.StampGrid[y1*b.StampWidth+x0])
		v11 := clamp01f32(b.StampGrid[y1*b.StampWidth+x1])
		top := v00 + (v10-v00)*tx
		bot := v01 + (v11-v01)*tx
		return clamp01f32(top + (bot-top)*ty)
	}
	return evalStampPreset(b.StampPreset, u, v)
}

// SetTerrainRampStart records the first anchor point (worldX, worldZ) for an
// interactive two-point TerrainBrushRamp operation.
func (e *Editor) SetTerrainRampStart(worldX, worldZ float32) bool {
	if e == nil || e.playing || e.HistoryPreviewActive() || !e.TerrainOpen() {
		return false
	}
	if !finite32(worldX) || !finite32(worldZ) {
		return false
	}
	e.terrain.rampStartOK = true
	e.terrain.rampStartX = worldX
	e.terrain.rampStartZ = worldZ
	e.notify()
	return true
}

// TerrainRampStart returns the pending ramp start point if one is set.
func (e *Editor) TerrainRampStart() ([2]float32, bool) {
	if !e.TerrainOpen() || !e.terrain.rampStartOK {
		return [2]float32{}, false
	}
	return [2]float32{e.terrain.rampStartX, e.terrain.rampStartZ}, true
}

// ClearTerrainRampStart clears any pending ramp start anchor.
func (e *Editor) ClearTerrainRampStart() {
	if !e.TerrainOpen() || !e.terrain.rampStartOK {
		return
	}
	e.terrain.rampStartOK = false
	e.notify()
}

// ApplyTerrainRamp sculpts a smooth sloped ramp between (startX, startZ) and
// (endX, endZ) using the active TerrainBrush ramp width, strength, and falloff,
// recording the entire ramp as a single undoable step in History.
func (e *Editor) ApplyTerrainRamp(startX, startZ, endX, endZ float32) bool {
	if e == nil || e.playing || e.HistoryPreviewActive() || !e.TerrainOpen() {
		return false
	}
	if !finite32(startX) || !finite32(startZ) || !finite32(endX) || !finite32(endZ) {
		return false
	}
	e.endTerrainStrokeForChange()
	t := e.terrain
	t.rampStartOK = false

	b := e.terrainBrush
	b.Mode = TerrainBrushRamp
	startH := sampleTerrainNormHeight(t.hm, startX, startZ)
	stroke := &terrainStroke{
		mode:         TerrainBrushRamp,
		brush:        b,
		lastX:        endX,
		lastZ:        endZ,
		rampStartX:   startX,
		rampStartZ:   startZ,
		rampStartH:   startH,
		heightBefore: make(map[int]float32),
	}
	t.stroke = stroke
	e.applyTerrainRamp(startX, startZ, startH, endX, endZ)
	ok := e.EndTerrainStroke()
	e.notify()
	return ok
}

func sampleTerrainNormHeight(hm *world3d.Heightmap, wx, wz float32) float32 {
	if hm == nil || hm.Cols < 2 || hm.Rows < 2 || hm.CellSize <= 0 {
		return 0
	}
	var y float32
	if hy, ok := hm.HeightAt(wx, wz); ok {
		y = hy
	} else {
		col := clampInt(int(math.Round(float64((wx-hm.Origin.X)/hm.CellSize))), 0, hm.Cols-1)
		row := clampInt(int(math.Round(float64((wz-hm.Origin.Z)/hm.CellSize))), 0, hm.Rows-1)
		y = hm.SampleHeight(col, row)
	}
	if hm.HeightScale <= 0 {
		return 0
	}
	return clamp01f32((y - hm.Origin.Y) / hm.HeightScale)
}

func (e *Editor) applyTerrainRamp(x0, z0, h0, x1, z1 float32) {
	t := e.terrain
	s := t.stroke
	hm := t.hm
	if hm == nil || s == nil || hm.CellSize <= 0 || hm.Cols < 2 || hm.Rows < 2 || len(hm.Heights) < hm.Cols*hm.Rows {
		return
	}
	// Restore pre-stroke heights so interactive dragging previews a single clean ramp without smearing.
	for idx, old := range s.heightBefore {
		if idx >= 0 && idx < len(hm.Heights) {
			hm.Heights[idx] = old
		}
	}

	h1 := sampleTerrainNormHeight(hm, x1, z1)
	dx := x1 - x0
	dz := z1 - z0
	segLenSq := dx*dx + dz*dz
	halfWidth := s.brush.effectiveRampWidth() * 0.5
	if halfWidth <= 0 {
		return
	}
	strength := s.brush.effectiveStrength()
	falloff := s.brush.Falloff

	minX := min(x0, x1) - halfWidth
	maxX := max(x0, x1) + halfWidth
	minZ := min(z0, z1) - halfWidth
	maxZ := max(z0, z1) + halfWidth
	cMin := clampInt(int(math.Floor(float64((minX-hm.Origin.X)/hm.CellSize))), 0, hm.Cols-1)
	cMax := clampInt(int(math.Ceil(float64((maxX-hm.Origin.X)/hm.CellSize))), 0, hm.Cols-1)
	rMin := clampInt(int(math.Floor(float64((minZ-hm.Origin.Z)/hm.CellSize))), 0, hm.Rows-1)
	rMax := clampInt(int(math.Ceil(float64((maxZ-hm.Origin.Z)/hm.CellSize))), 0, hm.Rows-1)

	for r := rMin; r <= rMax; r++ {
		sz := hm.Origin.Z + float32(r)*hm.CellSize
		rowBase := r * hm.Cols
		for c := cMin; c <= cMax; c++ {
			sx := hm.Origin.X + float32(c)*hm.CellSize
			var proj float32
			if segLenSq > 1e-8 {
				proj = ((sx-x0)*dx + (sz-z0)*dz) / segLenSq
			}
			// Allow slight rounded end caps within halfWidth, clamping interpolated height to [h0, h1].
			tClamped := clamp01f32(proj)
			cx := x0 + dx*tClamped
			cz := z0 + dz*tClamped
			dist := float32(math.Hypot(float64(sx-cx), float64(sz-cz)))
			if dist > halfWidth {
				continue
			}
			w := evalTerrainFalloff(dist/halfWidth, falloff)
			if w <= 0 {
				continue
			}
			idx := rowBase + c
			old := hm.Heights[idx]
			if _, seen := s.heightBefore[idx]; !seen {
				s.heightBefore[idx] = old
			}
			targetH := h0 + (h1-h0)*tClamped
			alpha := clamp01f32(strength * w)
			hm.Heights[idx] = clamp01f32(old + (targetH-old)*alpha)
		}
	}
	syncMinX, syncMinZ, syncMaxX, syncMaxZ := minX, minZ, maxX, maxZ
	if s.rampPrevValid {
		syncMinX = min(syncMinX, s.rampPrevMinX)
		syncMinZ = min(syncMinZ, s.rampPrevMinZ)
		syncMaxX = max(syncMaxX, s.rampPrevMaxX)
		syncMaxZ = max(syncMaxZ, s.rampPrevMaxZ)
	}
	s.rampPrevValid = true
	s.rampPrevMinX, s.rampPrevMinZ, s.rampPrevMaxX, s.rampPrevMaxZ = minX, minZ, maxX, maxZ
	e.terrainDiagRev++
	e.syncEditedTerrainToScene3D(syncMinX, syncMinZ, syncMaxX, syncMaxZ, false, true, false, false)
}

func (e *Editor) applyTerrainTerrace(wx, wz float32) {
	t := e.terrain
	s := t.stroke
	hm := t.hm
	radius := s.brush.effectiveRadius()
	strength := s.brush.effectiveStrength()
	falloff := s.brush.Falloff
	sharpness := s.brush.effectiveTerraceSharpness()

	var stepNorm float32
	if sh := s.brush.effectiveTerraceStepHeight(); sh > 0 && hm.HeightScale > 0 {
		stepNorm = sh / hm.HeightScale
	} else {
		stepNorm = 1.0 / float32(s.brush.effectiveTerraceSteps())
	}
	if !finite32(stepNorm) || stepNorm <= 1e-6 {
		return
	}

	scanRadius := stampSyncRadius(s.brush)
	cMin, cMax, rMin, rMax := heightGridRange(hm, wx, wz, scanRadius)
	for r := rMin; r <= rMax; r++ {
		sz := hm.Origin.Z + float32(r)*hm.CellSize
		dz := sz - wz
		rowBase := r * hm.Cols
		for c := cMin; c <= cMax; c++ {
			sx := hm.Origin.X + float32(c)*hm.CellSize
			dist := float32(math.Hypot(float64(sx-wx), float64(dz)))
			if dist > radius {
				continue
			}
			w := evalTerrainFalloff(dist/radius, falloff)
			if w <= 0 {
				continue
			}
			idx := rowBase + c
			old := hm.Heights[idx]
			if _, seen := s.heightBefore[idx]; !seen {
				s.heightBefore[idx] = old
			}
			// Quantize toward nearest contour band, shaping riser steepness with sharpness.
			bandF := old / stepNorm
			bandIdx := float32(math.Floor(float64(bandF)))
			frac := bandF - bandIdx
			// Smooth transition across riser: sharpness=1 produces hard steps around 0.5, lower sharpness keeps gentler slopes.
			var steppedFrac float32
			if sharpness >= 1-1e-6 {
				if frac >= 0.5 {
					steppedFrac = 1
				}
			} else {
				edgeWidth := (1 - sharpness) * 0.5
				lo := 0.5 - edgeWidth
				hi := 0.5 + edgeWidth
				if frac <= lo {
					steppedFrac = 0
				} else if frac >= hi {
					steppedFrac = 1
				} else {
					u := (frac - lo) / (hi - lo)
					steppedFrac = u * u * (3 - 2*u)
				}
			}
			target := clamp01f32((bandIdx + steppedFrac) * stepNorm)
			alpha := clamp01f32(strength * w)
			hm.Heights[idx] = clamp01f32(old + (target-old)*alpha)
		}
	}
}

func (e *Editor) applyTerrainNoise(wx, wz float32) {
	t := e.terrain
	s := t.stroke
	hm := t.hm
	radius := s.brush.effectiveRadius()
	strength := s.brush.effectiveStrength()
	falloff := s.brush.Falloff
	scale := s.brush.effectiveNoiseScale()
	octaves := s.brush.effectiveNoiseOctaves()
	seed := s.brush.NoiseSeed
	mode := s.brush.NoiseMode
	const noiseAmp float32 = 0.06

	scanRadius := stampSyncRadius(s.brush)
	cMin, cMax, rMin, rMax := heightGridRange(hm, wx, wz, scanRadius)
	for r := rMin; r <= rMax; r++ {
		sz := hm.Origin.Z + float32(r)*hm.CellSize
		dz := sz - wz
		rowBase := r * hm.Cols
		for c := cMin; c <= cMax; c++ {
			sx := hm.Origin.X + float32(c)*hm.CellSize
			dist := float32(math.Hypot(float64(sx-wx), float64(dz)))
			if dist > radius {
				continue
			}
			w := evalTerrainFalloff(dist/radius, falloff)
			if w <= 0 {
				continue
			}
			// fbm2D returns deterministic value in [-1, 1].
			n := fbm2D(float64(sx)*float64(scale), float64(sz)*float64(scale), octaves, seed)
			var delta float32
			switch mode {
			case TerrainNoiseAdd:
				delta = float32(n*0.5 + 0.5)
			case TerrainNoiseSubtract:
				delta = -float32(n*0.5 + 0.5)
			default:
				delta = float32(n)
			}
			idx := rowBase + c
			old := hm.Heights[idx]
			if _, seen := s.heightBefore[idx]; !seen {
				s.heightBefore[idx] = old
			}
			hm.Heights[idx] = clamp01f32(old + delta*strength*w*noiseAmp)
		}
	}
}

// hash2DF64 returns a deterministic pseudo-random value in [-1, 1] for integer grid coords (ix, iz) and seed.
func hash2DF64(ix, iz int64, seed uint64) float64 {
	h := uint64(ix)*0x9e3779b97f4a7c15 ^ uint64(iz)*0xbf58476d1ce4e5b9 ^ (seed + 0x94d049bb133111eb)
	h = (h ^ (h >> 30)) * 0xbf58476d1ce4e5b9
	h = (h ^ (h >> 27)) * 0x94d049bb133111eb
	h = h ^ (h >> 31)
	// Map upper 53 bits uniformly to [-1, 1].
	u := float64(h>>11) * (1.0 / (1 << 53))
	return u*2.0 - 1.0
}

func valueNoise2D(x, z float64, seed uint64) float64 {
	ix := int64(math.Floor(x))
	iz := int64(math.Floor(z))
	fx := x - float64(ix)
	fz := z - float64(iz)
	// Quintic fade curve for smooth derivatives.
	ux := fx * fx * fx * (fx*(fx*6-15) + 10)
	uz := fz * fz * fz * (fz*(fz*6-15) + 10)

	v00 := hash2DF64(ix, iz, seed)
	v10 := hash2DF64(ix+1, iz, seed)
	v01 := hash2DF64(ix, iz+1, seed)
	v11 := hash2DF64(ix+1, iz+1, seed)

	top := v00 + (v10-v00)*ux
	bot := v01 + (v11-v01)*ux
	return top + (bot-top)*uz
}

func fbm2D(x, z float64, octaves int, seed uint64) float64 {
	var sum, norm float64
	amp := 1.0
	freq := 1.0
	for i := range octaves {
		sum += amp * valueNoise2D(x*freq, z*freq, seed+uint64(i)*0x517cc1b727220a95)
		norm += amp
		amp *= 0.5
		freq *= 2.0
	}
	if norm <= 0 {
		return 0
	}
	return sum / norm
}

func (e *Editor) applyTerrainErosion(wx, wz float32) {
	t := e.terrain
	s := t.stroke
	hm := t.hm
	radius := s.brush.effectiveRadius()
	strength := s.brush.effectiveStrength()
	falloff := s.brush.Falloff
	iters := s.brush.effectiveErosionIterations()
	talusDeg := s.brush.effectiveTalusAngle()

	scanRadius := stampSyncRadius(s.brush)
	cMin, cMax, rMin, rMax := heightGridRange(hm, wx, wz, scanRadius)
	if cMin > cMax || rMin > rMax || hm.HeightScale <= 0 {
		return
	}

	// Normalized talus height difference across one orthogonal cell step.
	talusOrth := float32(math.Tan(float64(talusDeg)*math.Pi/180.0)) * hm.CellSize / hm.HeightScale
	talusDiag := talusOrth * float32(math.Sqrt2)

	// Working buffer covering [c0..c1] x [r0..r1] with a 1-cell border so neighbors are safe.
	c0 := max(0, cMin-1)
	c1 := min(hm.Cols-1, cMax+1)
	r0 := max(0, rMin-1)
	r1 := min(hm.Rows-1, rMax+1)
	bw := c1 - c0 + 1
	bh := r1 - r0 + 1
	buf := make([]float32, bw*bh)
	delta := make([]float32, bw*bh)
	weight := make([]float32, bw*bh)

	for r := r0; r <= r1; r++ {
		sz := hm.Origin.Z + float32(r)*hm.CellSize
		dz := sz - wz
		for c := c0; c <= c1; c++ {
			bi := (r-r0)*bw + (c - c0)
			buf[bi] = hm.Heights[r*hm.Cols+c]
			sx := hm.Origin.X + float32(c)*hm.CellSize
			dist := float32(math.Hypot(float64(sx-wx), float64(dz)))
			if dist <= radius {
				weight[bi] = evalTerrainFalloff(dist/radius, falloff)
			}
		}
	}

	type neighborOff struct {
		dc, dr int
		talus  float32
	}
	neighbors := [8]neighborOff{
		{-1, 0, talusOrth}, {1, 0, talusOrth}, {0, -1, talusOrth}, {0, 1, talusOrth},
		{-1, -1, talusDiag}, {1, -1, talusDiag}, {-1, 1, talusDiag}, {1, 1, talusDiag},
	}

	// Bound combined thermal + hydraulic outflow per cell to <= 1/9 of the largest
	// neighbor height drop (8-neighbor Jacobi stability limit: 8*k <= 1-k => k <= 1/9),
	// preventing overshoot, ringing, and clamp-induced mass loss in 1-cell pits/valleys.
	const maxJacobiRate float32 = 1.0 / 9.0
	thermalCoeff := clamp01f32(strength) * 0.08
	hydraulicCoeff := clamp01f32(strength) * 0.03

	for range iters {
		clear(delta)
		for r := rMin; r <= rMax; r++ {
			lr := r - r0
			for c := cMin; c <= cMax; c++ {
				lc := c - c0
				bi := lr*bw + lc
				w := weight[bi]
				if w <= 0 {
					continue
				}
				hCur := buf[bi]

				// 1. Collect downhill and talus-exceeding neighbors.
				var maxDiff float32
				var maxExcess float32
				var totalExcess float32
				var excesses [8]float32
				var validCount int
				var lowerSum float32
				for ni, nb := range neighbors {
					nc, nr := c+nb.dc, r+nb.dr
					if nc < c0 || nc > c1 || nr < r0 || nr > r1 {
						continue
					}
					nbIdx := (nr-r0)*bw + (nc - c0)
					diff := hCur - buf[nbIdx]
					if diff > 0 {
						lowerSum += diff
						validCount++
						if diff > maxDiff {
							maxDiff = diff
						}
					}
					if diff > nb.talus {
						ex := diff - nb.talus
						excesses[ni] = ex
						totalExcess += ex
						if ex > maxExcess {
							maxExcess = ex
						}
					}
				}
				if validCount == 0 || maxDiff <= 1e-7 {
					continue
				}

				var moved float32
				if totalExcess > 1e-7 {
					moved = maxExcess * thermalCoeff * w
				}
				var sediment float32
				if lowerSum > 1e-7 {
					avgDrop := lowerSum / float32(validCount)
					sediment = avgDrop * hydraulicCoeff * w
				}
				maxOut := maxDiff * maxJacobiRate * w
				if totalOut := moved + sediment; totalOut > maxOut && totalOut > 0 {
					scale := maxOut / totalOut
					moved *= scale
					sediment *= scale
				}

				if moved > 0 && totalExcess > 1e-7 {
					delta[bi] -= moved
					for ni, nb := range neighbors {
						if excesses[ni] <= 0 {
							continue
						}
						nc, nr := c+nb.dc, r+nb.dr
						nbIdx := (nr-r0)*bw + (nc - c0)
						delta[nbIdx] += moved * (excesses[ni] / totalExcess)
					}
				}
				if sediment > 0 && lowerSum > 1e-7 {
					delta[bi] -= sediment
					for _, nb := range neighbors {
						nc, nr := c+nb.dc, r+nb.dr
						if nc < c0 || nc > c1 || nr < r0 || nr > r1 {
							continue
						}
						nbIdx := (nr-r0)*bw + (nc - c0)
						diff := hCur - buf[nbIdx]
						if diff > 0 {
							delta[nbIdx] += sediment * (diff / lowerSum)
						}
					}
				}
			}
		}
		for i := range buf {
			if delta[i] != 0 {
				buf[i] = clamp01f32(buf[i] + delta[i])
			}
		}
	}

	for r := r0; r <= r1; r++ {
		for c := c0; c <= c1; c++ {
			bi := (r-r0)*bw + (c - c0)
			idx := r*hm.Cols + c
			next := buf[bi]
			if next != hm.Heights[idx] {
				if _, seen := s.heightBefore[idx]; !seen {
					s.heightBefore[idx] = hm.Heights[idx]
				}
				hm.Heights[idx] = next
			}
		}
	}
}

func (e *Editor) applyTerrainStamp(wx, wz float32) {
	t := e.terrain
	s := t.stroke
	hm := t.hm
	radius := s.brush.effectiveRadius() * s.brush.effectiveStampScale()
	if !finite32(radius) || radius <= 0 {
		return
	}
	strength := s.brush.effectiveStrength()
	rot := s.brush.effectiveStampRotation()
	cosR := float32(math.Cos(float64(-rot)))
	sinR := float32(math.Sin(float64(-rot)))
	const stampStep float32 = 0.25

	targetScale := float32(1)
	if s.brush.StampMode == TerrainStampSet || s.brush.StampMode == TerrainStampMax {
		if hm.HeightScale > 0 && s.brush.TargetHeight > hm.Origin.Y {
			targetScale = clamp01f32((s.brush.TargetHeight - hm.Origin.Y) / hm.HeightScale)
		}
	}

	scanRadius := stampSyncRadius(s.brush)
	cMin, cMax, rMin, rMax := heightGridRange(hm, wx, wz, scanRadius)
	for r := rMin; r <= rMax; r++ {
		sz := hm.Origin.Z + float32(r)*hm.CellSize
		dz := sz - wz
		rowBase := r * hm.Cols
		for c := cMin; c <= cMax; c++ {
			sx := hm.Origin.X + float32(c)*hm.CellSize
			dx := sx - wx
			// Rotate local offset into stamp space [-1, 1] -> [0, 1].
			rx := (dx*cosR - dz*sinR) / radius
			rz := (dx*sinR + dz*cosR) / radius
			u := rx*0.5 + 0.5
			v := rz*0.5 + 0.5
			if u < 0 || u > 1 || v < 0 || v > 1 {
				continue
			}
			alpha := sampleTerrainStamp(s.brush, u, v)
			if alpha <= 1e-6 {
				continue
			}
			idx := rowBase + c
			old := hm.Heights[idx]
			if _, seen := s.heightBefore[idx]; !seen {
				s.heightBefore[idx] = old
			}
			switch s.brush.StampMode {
			case TerrainStampSubtract:
				hm.Heights[idx] = clamp01f32(old - alpha*strength*stampStep)
			case TerrainStampSet:
				target := clamp01f32(alpha * targetScale)
				hm.Heights[idx] = clamp01f32(old + (target-old)*strength)
			case TerrainStampMax:
				env := clamp01f32(alpha * targetScale * strength)
				if env > old {
					hm.Heights[idx] = env
				}
			default:
				hm.Heights[idx] = clamp01f32(old + alpha*strength*stampStep)
			}
		}
	}
}

func (e *Editor) applyTerrainHole(wx, wz float32) {
	t := e.terrain
	s := t.stroke
	hm := t.hm
	if hm == nil || hm.Cols < 2 || hm.Rows < 2 || hm.CellSize <= 0 {
		return
	}
	radius := s.brush.effectiveRadius()
	paintHole := !s.brush.HoleErase
	cellCols := hm.Cols - 1
	cellRows := hm.Rows - 1

	cMin := clampInt(int(math.Floor(float64((wx-radius-hm.Origin.X)/hm.CellSize))), 0, cellCols-1)
	cMax := clampInt(int(math.Ceil(float64((wx+radius-hm.Origin.X)/hm.CellSize))), 0, cellCols-1)
	rMin := clampInt(int(math.Floor(float64((wz-radius-hm.Origin.Z)/hm.CellSize))), 0, cellRows-1)
	rMax := clampInt(int(math.Ceil(float64((wz+radius-hm.Origin.Z)/hm.CellSize))), 0, cellRows-1)

	for r := rMin; r <= rMax; r++ {
		cz := hm.Origin.Z + (float32(r)+0.5)*hm.CellSize
		dz := cz - wz
		rowBase := r * cellCols
		for c := cMin; c <= cMax; c++ {
			cx := hm.Origin.X + (float32(c)+0.5)*hm.CellSize
			dist := float32(math.Hypot(float64(cx-wx), float64(dz)))
			if dist > radius {
				continue
			}
			cellIdx := rowBase + c
			prev := hm.IsHole(c, r)
			if _, seen := s.holeBefore[cellIdx]; !seen {
				s.holeBefore[cellIdx] = prev
			}
			if prev != paintHole {
				hm.SetHole(c, r, paintHole)
			}
		}
	}
}

// raycastHeightmapRaw intersects ray against hm ignoring carved hole masks so
// TerrainBrushHole with HoleErase enabled can target and restore carved holes.
func raycastHeightmapRaw(hm *world3d.Heightmap, ray math3d.Ray, maxDist float32) (world3d.TerrainHit, bool) {
	if hm == nil || hm.Cols < 2 || hm.Rows < 2 || hm.CellSize <= 0 || len(hm.Heights) < hm.Cols*hm.Rows {
		return world3d.TerrainHit{}, false
	}
	// Create a lightweight header sharing hm.Heights without Holes so world3d.Heightmap.Raycast visits carved cells.
	raw := *hm
	raw.Holes = nil
	return raw.Raycast(ray, maxDist)
}
