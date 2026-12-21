package fog

import (
	"fmt"
	"image"
	"math"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// DefaultFadeSpeed is the default transition rate used by FogMask and WorldFog
	// when MaskOptions.FadeSpeed or WorldFogOptions.FadeSpeed is <= 0 or non-finite.
	DefaultFadeSpeed = 8.0
	// MaxBlurRadius caps separable feathering blur radius in mask pixels.
	MaxBlurRadius = 32
	// MaxMaskDim caps the width or height of a FogMask or WorldFog texture in pixels.
	MaxMaskDim = 2048
	// MaxMaskPixels caps the total pixel count of a FogMask or WorldFog texture to prevent OOM.
	MaxMaskPixels = MaxMaskDim * MaxMaskDim
	// MaxMaskScale caps MaskOptions.Scale (mask pixels per grid cell).
	MaxMaskScale = 16

	fadeSnapEps = 1e-3
)

// FadeMode selects how FogMask and WorldFog interpolate fog transitions over Step(dt).
type FadeMode uint8

const (
	// FadeExponential smoothly approaches target visibility with 1 - exp(-speed*dt) (default).
	FadeExponential FadeMode = iota
	// FadeLinear advances visibility toward its target at a constant speed*dt rate.
	FadeLinear
)

// String returns "exponential" or "linear".
func (m FadeMode) String() string {
	switch m {
	case FadeExponential:
		return "exponential"
	case FadeLinear:
		return "linear"
	}
	return fmt.Sprintf("fog.FadeMode(%d)", uint8(m))
}

// MaskOptions configures a FogMask's colors, temporal fade behavior, edge feathering, and mask resolution.
type MaskOptions struct {
	// Style controls the Unseen and Explored fog colors. When both Unseen and Explored are zero,
	// DefaultStyle() is used; pass Style{Unseen: core.Transparent} or call SetStyle(Style{}) for transparent fog.
	Style Style
	// FadeMode selects exponential (default) or linear interpolation in Step(dt).
	FadeMode FadeMode
	// FadeSpeed is the transition speed per second (rate constant for FadeExponential,
	// normalized units per second for FadeLinear). Values <= 0 or non-finite default to DefaultFadeSpeed.
	FadeSpeed float64
	// BlurRadius sets the separable Gaussian feathering radius in mask pixels (0 = crisp edges).
	// Negative values clamp to 0; large values clamp to MaxBlurRadius.
	BlurRadius int
	// Scale is the mask texture resolution multiplier per grid cell (default 1 on orthogonal grids,
	// minimum 4 on projected isometric/staggered/hexagonal grids so every diamond or hexagon has
	// interior pixel coverage; capped to MaxMaskScale). Higher values produce smoother feathered edges.
	Scale int
}

var maskVersions atomic.Uint64

func nextMaskVersion() uint64 { return maskVersions.Add(1) }

type premulRGBA struct{ r, g, b, a float32 }

func colorToPremul(c core.Color) premulRGBA {
	a := float32(c&0xff) / 255.0
	return premulRGBA{
		r: (float32((c>>24)&0xff) / 255.0) * a,
		g: (float32((c>>16)&0xff) / 255.0) * a,
		b: (float32((c>>8)&0xff) / 255.0) * a,
		a: a,
	}
}

func floatToU8(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(float32(v*255.0) + 0.5)
}

func blendFogColor(unseen, explored premulRGBA, expF, visF float32) (r, g, b, a uint8) {
	invVis := 1 - visF
	rf := (unseen.r + float32((explored.r-unseen.r)*expF)) * invVis
	gf := (unseen.g + float32((explored.g-unseen.g)*expF)) * invVis
	bf := (unseen.b + float32((explored.b-unseen.b)*expF)) * invVis
	af := (unseen.a + float32((explored.a-unseen.a)*expF)) * invVis
	A := floatToU8(af)
	R := min(floatToU8(rf), A)
	G := min(floatToU8(gf), A)
	B := min(floatToU8(bf), A)
	return R, G, B, A
}

func normalizeStyle(s Style) Style {
	if s.Unseen == 0 && s.Explored == 0 {
		return DefaultStyle()
	}
	return s
}

func normalizeFadeSpeed(speed float64) float64 {
	if !isFinite64(speed) || speed <= 0 {
		return DefaultFadeSpeed
	}
	return speed
}

func clampBlurRadius(r int) int {
	if r <= 0 {
		return 0
	}
	return min(r, MaxBlurRadius)
}

func buildGaussianKernel(radius int) []float32 {
	if radius <= 0 {
		return nil
	}
	size := 2*radius + 1
	k := make([]float32, size)
	sigma := math.Max(float64(radius)*0.5, 0.5)
	twoSigmaSq := 2 * sigma * sigma
	var sum float64
	for i := -radius; i <= radius; i++ {
		w := math.Exp(-float64(i*i) / twoSigmaSq)
		k[i+radius] = float32(w)
		sum += w
	}
	inv := float32(1.0 / sum)
	for i := range k {
		k[i] *= inv
	}
	return k
}

// blurRGBA applies a 2-pass separable Gaussian blur in place on premultiplied RGBA pixels using kernel,
// reusing scratch (returned so callers retain capacity).
func blurRGBA(img *image.RGBA, kernel []float32, scratch []float32) []float32 {
	r := (len(kernel) - 1) / 2
	if img == nil || r <= 0 {
		return scratch
	}
	w, h := img.Rect.Dx(), img.Rect.Dy()
	if w <= 0 || h <= 0 {
		return scratch
	}
	need := w * h * 4
	if cap(scratch) < need {
		scratch = make([]float32, need)
	} else {
		scratch = scratch[:need]
	}
	pix := img.Pix
	stride := img.Stride

	// Horizontal pass: img.Pix -> scratch.
	for y := range h {
		rowPix := y * stride
		rowTmp := y * w * 4
		for x := range w {
			var sr, sg, sb, sa float32
			for k := -r; k <= r; k++ {
				sx := x + k
				if sx < 0 {
					sx = 0
				} else if sx >= w {
					sx = w - 1
				}
				wt := kernel[k+r]
				off := rowPix + sx*4
				sr += float32(float32(pix[off]) * wt)
				sg += float32(float32(pix[off+1]) * wt)
				sb += float32(float32(pix[off+2]) * wt)
				sa += float32(float32(pix[off+3]) * wt)
			}
			out := rowTmp + x*4
			scratch[out] = sr
			scratch[out+1] = sg
			scratch[out+2] = sb
			scratch[out+3] = sa
		}
	}

	// Vertical pass: scratch -> img.Pix.
	for y := range h {
		rowPix := y * stride
		for x := range w {
			var sr, sg, sb, sa float32
			for k := -r; k <= r; k++ {
				sy := y + k
				if sy < 0 {
					sy = 0
				} else if sy >= h {
					sy = h - 1
				}
				wt := kernel[k+r]
				off := (sy*w + x) * 4
				sr += float32(scratch[off] * wt)
				sg += float32(scratch[off+1] * wt)
				sb += float32(scratch[off+2] * wt)
				sa += float32(scratch[off+3] * wt)
			}
			a := clampByte(sa)
			rv := min(clampByte(sr), a)
			gv := min(clampByte(sg), a)
			bv := min(clampByte(sb), a)
			out := rowPix + x*4
			pix[out] = rv
			pix[out+1] = gv
			pix[out+2] = bv
			pix[out+3] = a
		}
	}
	return scratch
}

func clampByte(v float32) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint8(v + 0.5)
}

func stepFade(cur, target float32, mode FadeMode, speed, dt float64) (float32, bool) {
	diff := float64(target - cur)
	if math.Abs(diff) <= fadeSnapEps {
		return target, true
	}
	var next float64
	if mode == FadeLinear {
		step := float64(speed * dt)
		if math.IsInf(step, 0) || step >= math.Abs(diff) {
			return target, true
		}
		if diff > 0 {
			next = float64(cur) + step
		} else {
			next = float64(cur) - step
		}
	} else {
		factor := 1 - math.Exp(-speed*dt)
		next = float64(cur) + float64(diff*factor)
	}
	if next < 0 {
		next = 0
	} else if next > 1 {
		next = 1
	}
	if math.Abs(float64(target)-next) <= fadeSnapEps {
		return target, true
	}
	return float32(next), false
}

// clampMaskDims scales raw floating-point pixel dimensions down uniformly if needed
// so width and height stay within [1, MaxMaskDim] and width*height <= MaxMaskPixels.
func clampMaskDims(rawW, rawH float64) (int, int) {
	if !isFinite64(rawW) || !isFinite64(rawH) || rawW <= 0 || rawH <= 0 {
		return 0, 0
	}
	scale := 1.0
	if rawW > MaxMaskDim {
		scale = min(scale, MaxMaskDim/rawW)
	}
	if rawH > MaxMaskDim {
		scale = min(scale, MaxMaskDim/rawH)
	}
	if area := (rawW * scale) * (rawH * scale); area > MaxMaskPixels {
		scale *= math.Sqrt(MaxMaskPixels / area)
	}
	w := max(1, min(MaxMaskDim, int(math.Round(rawW*scale))))
	h := max(1, min(MaxMaskDim, int(math.Round(rawH*scale))))
	for int64(w)*int64(h) > MaxMaskPixels {
		if w >= h && w > 1 {
			w--
		} else if h > 1 {
			h--
		} else {
			break
		}
	}
	return w, h
}

func boundsIntersect(a, b core.Bounds) bool {
	if a.Size.Width <= 0 || a.Size.Height <= 0 || b.Size.Width <= 0 || b.Size.Height <= 0 {
		return false
	}
	return a.Origin.X < b.Origin.X+b.Size.Width &&
		a.Origin.X+a.Size.Width > b.Origin.X &&
		a.Origin.Y < b.Origin.Y+b.Size.Height &&
		a.Origin.Y+a.Size.Height > b.Origin.Y
}

// FogMask maintains per-team temporally smoothed and optionally feathered fog textures
// (core.ImageSource) for a grid Fog, rendered via Fog.DrawSoft or FogMask.Draw.
//
// A FogMask tracks its attached Fog's grid dimensions and projection fields automatically,
// resizing and re-baking if the Fog is reloaded via UnmarshalJSON or its projection changes.
// A FogMask is not safe for concurrent use.
type FogMask struct {
	fog        *Fog
	style      Style
	fadeMode   FadeMode
	fadeSpeed  float64
	blurRadius int
	kernel     []float32
	scale      int

	gridW, gridH int
	maskW, maskH int
	teams        map[Team]*teamMask

	unseenPixels  *image.RGBA
	unseenVersion uint64
	unseenDirty   bool

	projSynced bool
	projKey    projCacheKey
	pixelCell  []int32
	scratch    []float32
}

const minProjectedMaskScale = 4

type projCacheKey struct {
	orientation   tilemap.Orientation
	staggerAxis   tilemap.StaggerAxis
	staggerIndex  tilemap.StaggerIndex
	tileWidth     float32
	tileHeight    float32
	hexSideLength float32
	origin        core.Point
	gridW, gridH  int
}

type teamMask struct {
	expSmooth    []float32
	visSmooth    []float32
	pixels       *image.RGBA
	version      uint64
	lastRevision uint64
	settled      bool
	baked        bool
	styleDirty   bool
}

// NewFogMask returns a FogMask attached to f using opts.
// If f is nil or has a zero-sized grid, the returned mask is inactive until f gains cells (e.g. via UnmarshalJSON).
func NewFogMask(f *Fog, opts MaskOptions) *FogMask {
	scale := opts.Scale
	if scale < 0 {
		scale = 0
	} else if scale > MaxMaskScale {
		scale = MaxMaskScale
	}
	blur := clampBlurRadius(opts.BlurRadius)
	m := &FogMask{
		fog:         f,
		style:       normalizeStyle(opts.Style),
		fadeMode:    opts.FadeMode,
		fadeSpeed:   normalizeFadeSpeed(opts.FadeSpeed),
		blurRadius:  blur,
		kernel:      buildGaussianKernel(blur),
		scale:       scale,
		teams:       make(map[Team]*teamMask),
		unseenDirty: true,
	}
	m.syncFog()
	return m
}

func (m *FogMask) effectiveScale() int {
	if m.fog != nil && m.fog.Orientation != tilemap.OrientationOrthogonal {
		return max(m.scale, minProjectedMaskScale)
	}
	if m.scale <= 0 {
		return 1
	}
	return m.scale
}

func (m *FogMask) computeMaskSize() (int, int) {
	f := m.fog
	if f == nil || f.width <= 0 || f.height <= 0 {
		return 0, 0
	}
	sc := m.effectiveScale()
	if f.Orientation == tilemap.OrientationOrthogonal {
		return clampMaskDims(float64(f.width*sc), float64(f.height*sc))
	}
	// Size projected masks from the projected world bounds in tile units so non-square
	// isometric, staggered, and hexagonal maps maintain uniform per-tile sampling without distortion.
	proj := f.projectionMap()
	proj.Origin = core.Point{}
	if !isFinite32(proj.TileWidth) || proj.TileWidth <= 0 || !isFinite32(proj.TileHeight) || proj.TileHeight <= 0 {
		proj.TileWidth = 1
		proj.TileHeight = 1
		proj.HexSideLength = 0
	} else if !isFinite32(proj.HexSideLength) || proj.HexSideLength < 0 {
		proj.HexSideLength = 0
	}
	wb := proj.WorldBounds()
	tilesW := float64(wb.Size.Width) / float64(proj.TileWidth)
	tilesH := float64(wb.Size.Height) / float64(proj.TileHeight)
	return clampMaskDims(tilesW*float64(sc), tilesH*float64(sc))
}

func (m *FogMask) syncFog() {
	if m == nil || m.fog == nil {
		return
	}
	f := m.fog
	curKey := projCacheKey{
		orientation:   f.Orientation,
		staggerAxis:   f.StaggerAxis,
		staggerIndex:  f.StaggerIndex,
		tileWidth:     f.TileWidth,
		tileHeight:    f.TileHeight,
		hexSideLength: f.HexSideLength,
		origin:        f.Origin,
		gridW:         f.width,
		gridH:         f.height,
	}
	if m.projSynced && curKey == m.projKey {
		return
	}
	gridChanged := !m.projSynced || f.width != m.gridW || f.height != m.gridH
	newW, newH := m.computeMaskSize()
	sizeChanged := newW != m.maskW || newH != m.maskH

	m.gridW = f.width
	m.gridH = f.height
	m.maskW = newW
	m.maskH = newH
	m.projKey = curKey
	m.projSynced = true
	m.pixelCell = nil
	m.unseenDirty = true
	if sizeChanged {
		m.unseenPixels = nil
	}

	cells := f.width * f.height
	for _, tm := range m.teams {
		if gridChanged {
			if cells > 0 {
				tm.expSmooth = make([]float32, cells)
				tm.visSmooth = make([]float32, cells)
			} else {
				tm.expSmooth = nil
				tm.visSmooth = nil
			}
			tm.lastRevision = 0
			tm.settled = false
			tm.baked = false
		}
		if sizeChanged {
			if newW > 0 && newH > 0 {
				tm.pixels = image.NewRGBA(image.Rect(0, 0, newW, newH))
			} else {
				tm.pixels = nil
			}
		}
		tm.styleDirty = true
	}
}

// MaskSize returns the pixel dimensions of the fog mask texture.
func (m *FogMask) MaskSize() (width, height int) {
	if m == nil {
		return 0, 0
	}
	m.syncFog()
	return m.maskW, m.maskH
}

// Style returns the current fog rendering style.
func (m *FogMask) Style() Style {
	if m == nil {
		return Style{}
	}
	return m.style
}

// SetStyle replaces the fog colors and marks all team mask textures for re-baking without resetting fade progress.
func (m *FogMask) SetStyle(style Style) {
	if m == nil || m.style == style {
		return
	}
	m.style = style
	m.unseenDirty = true
	for _, tm := range m.teams {
		tm.styleDirty = true
	}
}

func (m *FogMask) ensureTeam(team Team) *teamMask {
	tm := m.teams[team]
	if tm != nil {
		return tm
	}
	cells := m.fog.width * m.fog.height
	tm = &teamMask{
		expSmooth: make([]float32, cells),
		visSmooth: make([]float32, cells),
		pixels:    image.NewRGBA(image.Rect(0, 0, m.maskW, m.maskH)),
	}
	m.teams[team] = tm
	return tm
}

// Step advances every team's smooth visibility and exploration values by dt seconds toward the
// attached Fog's current state and re-bakes any changed mask textures.
//
// Non-positive, NaN, and infinite dt values are ignored and return false. Large finite dt values
// snap smoothly to the target state without overflow.
func (m *FogMask) Step(dt float64) bool {
	if m == nil || m.fog == nil {
		return false
	}
	m.syncFog()
	if m.maskW == 0 || m.maskH == 0 {
		return false
	}
	if !isFinite64(dt) || dt <= 0 {
		return false
	}
	changed := false
	for team := range m.fog.teams {
		if m.stepTeam(team, dt) {
			changed = true
		}
	}
	for team := range m.teams {
		if _, inFog := m.fog.teams[team]; !inFog {
			if m.stepTeam(team, dt) {
				changed = true
			}
		}
	}
	return changed
}

// StepTeam advances a single team's smooth fog mask by dt seconds and reports whether its texture changed.
func (m *FogMask) StepTeam(team Team, dt float64) bool {
	if m == nil || m.fog == nil {
		return false
	}
	m.syncFog()
	if m.maskW == 0 || m.maskH == 0 {
		return false
	}
	if !isFinite64(dt) || dt <= 0 {
		return false
	}
	return m.stepTeam(team, dt)
}

func (m *FogMask) stepTeam(team Team, dt float64) bool {
	tm := m.ensureTeam(team)
	rev := m.fog.Revision(team)
	if tm.baked && tm.settled && tm.lastRevision == rev && !tm.styleDirty {
		return false
	}
	l := m.fog.teams[team]
	cells := m.fog.width * m.fog.height
	allSettled := true
	anyMoved := !tm.baked || tm.styleDirty

	for i := range cells {
		var tgtExp, tgtVis float32
		switch stateOf(l, i) {
		case Visible:
			tgtExp, tgtVis = 1, 1
		case Explored:
			tgtExp, tgtVis = 1, 0
		}
		ne, se := stepFade(tm.expSmooth[i], tgtExp, m.fadeMode, m.fadeSpeed, dt)
		nv, sv := stepFade(tm.visSmooth[i], tgtVis, m.fadeMode, m.fadeSpeed, dt)
		if ne != tm.expSmooth[i] || nv != tm.visSmooth[i] {
			tm.expSmooth[i] = ne
			tm.visSmooth[i] = nv
			anyMoved = true
		}
		if !se || !sv {
			allSettled = false
		}
	}

	tm.lastRevision = rev
	tm.settled = allSettled
	if anyMoved {
		m.bakeTeam(tm)
		return true
	}
	return false
}

// Snap immediately snaps every team's smooth mask to the attached Fog's current state without fading.
func (m *FogMask) Snap() {
	if m == nil || m.fog == nil {
		return
	}
	m.syncFog()
	if m.maskW == 0 || m.maskH == 0 {
		return
	}
	for team := range m.fog.teams {
		m.SnapTeam(team)
	}
	for team := range m.teams {
		if _, inFog := m.fog.teams[team]; !inFog {
			m.SnapTeam(team)
		}
	}
}

// SnapTeam immediately snaps team's smooth mask to the attached Fog's current state without fading.
func (m *FogMask) SnapTeam(team Team) {
	if m == nil || m.fog == nil {
		return
	}
	m.syncFog()
	if m.maskW == 0 || m.maskH == 0 {
		return
	}
	tm := m.ensureTeam(team)
	l := m.fog.teams[team]
	cells := m.fog.width * m.fog.height
	for i := range cells {
		switch stateOf(l, i) {
		case Visible:
			tm.expSmooth[i] = 1
			tm.visSmooth[i] = 1
		case Explored:
			tm.expSmooth[i] = 1
			tm.visSmooth[i] = 0
		default:
			tm.expSmooth[i] = 0
			tm.visSmooth[i] = 0
		}
	}
	tm.lastRevision = m.fog.Revision(team)
	tm.settled = true
	m.bakeTeam(tm)
}

// VisibilityAt returns team's current smoothed visibility factor in [0, 1] at cell (col, row).
func (m *FogMask) VisibilityAt(team Team, col, row int) float32 {
	if m == nil || m.fog == nil {
		return 0
	}
	m.syncFog()
	if !m.fog.InBounds(col, row) {
		return 0
	}
	tm := m.teams[team]
	if tm == nil {
		return 0
	}
	return tm.visSmooth[m.fog.index(col, row)]
}

// ExploredAt returns team's current smoothed exploration factor in [0, 1] at cell (col, row).
func (m *FogMask) ExploredAt(team Team, col, row int) float32 {
	if m == nil || m.fog == nil {
		return 0
	}
	m.syncFog()
	if !m.fog.InBounds(col, row) {
		return 0
	}
	tm := m.teams[team]
	if tm == nil {
		return 0
	}
	return tm.expSmooth[m.fog.index(col, row)]
}

func (m *FogMask) worldBounds() core.Bounds {
	if m == nil || m.fog == nil || m.fog.width == 0 || m.fog.height == 0 || m.fog.TileWidth <= 0 || m.fog.TileHeight <= 0 {
		return core.Bounds{}
	}
	if !isFinite32(m.fog.TileWidth) || !isFinite32(m.fog.TileHeight) ||
		!isFinite32(float32(m.fog.Origin.X)) || !isFinite32(float32(m.fog.Origin.Y)) {
		return core.Bounds{}
	}
	proj := m.fog.projectionMap()
	return proj.WorldBounds()
}

func (m *FogMask) ensureProjectionTable() []int32 {
	f := m.fog
	if f.Orientation == tilemap.OrientationOrthogonal {
		return nil
	}
	if len(m.pixelCell) == m.maskW*m.maskH {
		return m.pixelCell
	}
	wb := m.worldBounds()
	if wb.Size.Width <= 0 || wb.Size.Height <= 0 {
		return nil
	}
	table := make([]int32, m.maskW*m.maskH)
	invW := float64(wb.Size.Width) / float64(m.maskW)
	invH := float64(wb.Size.Height) / float64(m.maskH)
	ox, oy := float64(wb.Origin.X), float64(wb.Origin.Y)
	for py := range m.maskH {
		wy := oy + float64((float64(py)+0.5)*invH)
		rowOff := py * m.maskW
		for px := range m.maskW {
			wx := ox + float64((float64(px)+0.5)*invW)
			col, row, ok := f.CellAt(core.Point{X: core.Points(wx), Y: core.Points(wy)})
			if ok {
				table[rowOff+px] = int32(f.index(col, row))
			} else {
				table[rowOff+px] = -1
			}
		}
	}
	m.pixelCell = table
	return table
}

func (m *FogMask) bakeTeam(tm *teamMask) {
	if tm.pixels == nil || tm.pixels.Rect.Dx() != m.maskW || tm.pixels.Rect.Dy() != m.maskH {
		tm.pixels = image.NewRGBA(image.Rect(0, 0, m.maskW, m.maskH))
	}
	u := colorToPremul(m.style.Unseen)
	e := colorToPremul(m.style.Explored)
	pix := tm.pixels.Pix
	stride := tm.pixels.Stride
	gw, gh := m.fog.width, m.fog.height

	if m.fog.Orientation == tilemap.OrientationOrthogonal {
		sc := m.effectiveScale()
		if m.maskW == gw*sc && m.maskH == gh*sc {
			for row := range gh {
				base := row * gw
				for col := range gw {
					idx := base + col
					r, g, b, a := blendFogColor(u, e, tm.expSmooth[idx], tm.visSmooth[idx])
					y0 := row * sc
					x0 := col * sc
					for dy := range sc {
						off := (y0+dy)*stride + x0*4
						for dx := range sc {
							p := off + dx*4
							pix[p] = r
							pix[p+1] = g
							pix[p+2] = b
							pix[p+3] = a
						}
					}
				}
			}
		} else {
			for py := range m.maskH {
				row := (py * gh) / m.maskH
				base := row * gw
				rowOff := py * stride
				for px := range m.maskW {
					col := (px * gw) / m.maskW
					idx := base + col
					r, g, b, a := blendFogColor(u, e, tm.expSmooth[idx], tm.visSmooth[idx])
					p := rowOff + px*4
					pix[p] = r
					pix[p+1] = g
					pix[p+2] = b
					pix[p+3] = a
				}
			}
		}
	} else {
		table := m.ensureProjectionTable()
		if table == nil {
			clear(pix)
		} else {
			for py := range m.maskH {
				tOff := py * m.maskW
				rowOff := py * stride
				for px := range m.maskW {
					idx := table[tOff+px]
					p := rowOff + px*4
					if idx < 0 {
						pix[p] = 0
						pix[p+1] = 0
						pix[p+2] = 0
						pix[p+3] = 0
						continue
					}
					r, g, b, a := blendFogColor(u, e, tm.expSmooth[idx], tm.visSmooth[idx])
					pix[p] = r
					pix[p+1] = g
					pix[p+2] = b
					pix[p+3] = a
				}
			}
		}
	}

	if len(m.kernel) > 0 {
		m.scratch = blurRGBA(tm.pixels, m.kernel, m.scratch)
	}
	tm.version = nextMaskVersion()
	tm.baked = true
	tm.styleDirty = false
}

func (m *FogMask) bakeUnseen() {
	if m.unseenPixels == nil || m.unseenPixels.Rect.Dx() != m.maskW || m.unseenPixels.Rect.Dy() != m.maskH {
		m.unseenPixels = image.NewRGBA(image.Rect(0, 0, m.maskW, m.maskH))
	}
	u := colorToPremul(m.style.Unseen)
	r, g, b, a := blendFogColor(u, u, 0, 0)
	pix := m.unseenPixels.Pix
	stride := m.unseenPixels.Stride

	if m.fog.Orientation == tilemap.OrientationOrthogonal {
		for py := range m.maskH {
			rowOff := py * stride
			for px := range m.maskW {
				p := rowOff + px*4
				pix[p] = r
				pix[p+1] = g
				pix[p+2] = b
				pix[p+3] = a
			}
		}
	} else {
		table := m.ensureProjectionTable()
		if table == nil {
			clear(pix)
		} else {
			for py := range m.maskH {
				tOff := py * m.maskW
				rowOff := py * stride
				for px := range m.maskW {
					p := rowOff + px*4
					if table[tOff+px] < 0 {
						pix[p] = 0
						pix[p+1] = 0
						pix[p+2] = 0
						pix[p+3] = 0
						continue
					}
					pix[p] = r
					pix[p+1] = g
					pix[p+2] = b
					pix[p+3] = a
				}
			}
			if len(m.kernel) > 0 {
				m.scratch = blurRGBA(m.unseenPixels, m.kernel, m.scratch)
			}
		}
	}
	m.unseenVersion = nextMaskVersion()
	m.unseenDirty = false
}

// ImageSource returns team's premultiplied RGBA fog mask image.
// For a team that has not been stepped or snapped yet, it returns a uniform Unseen fog mask.
// Returns an empty ImageSource if the mask is inactive.
func (m *FogMask) ImageSource(team Team) core.ImageSource {
	if m == nil || m.fog == nil {
		return core.ImageSource{}
	}
	m.syncFog()
	if m.maskW == 0 || m.maskH == 0 {
		return core.ImageSource{}
	}
	if tm := m.teams[team]; tm != nil && tm.baked {
		if tm.styleDirty {
			m.bakeTeam(tm)
		}
		return core.ImageSource{
			Pixels:  tm.pixels,
			Version: tm.version,
			Size:    core.Size{Width: core.Points(m.maskW), Height: core.Points(m.maskH)},
		}
	}
	if m.unseenDirty || m.unseenPixels == nil {
		m.bakeUnseen()
	}
	return core.ImageSource{
		Pixels:  m.unseenPixels,
		Version: m.unseenVersion,
		Size:    core.Size{Width: core.Points(m.maskW), Height: core.Points(m.maskH)},
	}
}

// Draw draws team's smooth fog mask over the grid's world bounds onto d.
// Like Fog.Draw, Draw expects d to carry the camera's transform (cam.Apply(d)) and uses cam
// only to skip drawing when the grid lies outside cam.VisibleBounds(); a nil cam always draws.
func (m *FogMask) Draw(d *core.Drawing, team Team, cam *tilemap.Camera) {
	if m == nil || d == nil || m.fog == nil {
		return
	}
	m.syncFog()
	if m.maskW == 0 || m.maskH == 0 {
		return
	}
	if m.style.Unseen&0xff == 0 && m.style.Explored&0xff == 0 {
		return
	}
	wb := m.worldBounds()
	if wb.Size.Width <= 0 || wb.Size.Height <= 0 {
		return
	}
	if cam != nil {
		vb := cam.VisibleBounds()
		if !boundsIntersect(wb, vb) {
			return
		}
	}
	src := m.ImageSource(team)
	if src.Empty() {
		return
	}
	d.DrawImageIn(src, float32(wb.Origin.X), float32(wb.Origin.Y), float32(wb.Size.Width), float32(wb.Size.Height))
}

// DrawSoft renders team's soft-edge, time-interpolated fog mask onto d aligned to f's world bounds.
// It is a convenience wrapper around mask.Draw(d, team, cam); nil arguments or a mask created for a different Fog are ignored.
func (f *Fog) DrawSoft(d *core.Drawing, team Team, cam *tilemap.Camera, mask *FogMask) {
	if f == nil || d == nil || mask == nil || mask.fog != f {
		return
	}
	mask.Draw(d, team, cam)
}
