package fog

import (
	"image"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// WorldSource is a continuous world-space vision source for WorldFog.
type WorldSource struct {
	// Team is the side this source reveals terrain for.
	Team Team
	// X and Y are the source's position in world coordinates.
	X, Y float32
	// Radius is the maximum sight distance in world units. Non-positive or non-finite values reveal nothing.
	Radius float32
	// Angle is the center facing direction of a directional field-of-view cone in radians (0 = +X, pi/2 = +Y).
	// Ignored when Spread <= 0 or Spread >= 2*pi. When 0 < Spread < 2*pi and Angle is non-finite, the source reveals nothing.
	Angle float32
	// Spread is the total angular width of a directional field-of-view cone in radians.
	// Values <= 0, >= 2*pi, or non-finite produce a full 360-degree visibility circle.
	Spread float32
}

// WorldFogOptions configures a WorldFog's mask resolution, colors, temporal fade, and edge feathering.
type WorldFogOptions struct {
	// Resolution is the desired number of mask pixels per world unit (defaults to 1.0 when <= 0 or non-finite).
	// Resulting dimensions are automatically capped to MaxMaskDim on each axis and MaxMaskPixels in total.
	Resolution float32
	// MaskWidth and MaskHeight optionally set explicit mask texture dimensions in pixels.
	// When both are > 0 they override Resolution, still subject to MaxMaskDim and MaxMaskPixels caps.
	MaskWidth  int
	MaskHeight int
	// Style controls Unseen and Explored fog colors. When both Unseen and Explored are zero,
	// DefaultStyle() is used; pass Style{Unseen: core.Transparent} or call SetStyle(Style{}) for transparent fog.
	Style Style
	// FadeMode selects exponential (default) or linear interpolation in Step(dt).
	FadeMode FadeMode
	// FadeSpeed is the transition speed per second (defaults to DefaultFadeSpeed when <= 0 or non-finite).
	FadeSpeed float64
	// BlurRadius sets the separable Gaussian feathering radius in mask pixels (0 = crisp edges, capped to MaxBlurRadius).
	BlurRadius int
}

// WorldFog tracks continuous world-space fog of war driven by lights2d.VisibilityPolygon
// against arbitrary lights2d.Occluder walls, maintaining explored and currently visible regions
// in a world-aligned premultiplied RGBA mask texture (core.ImageSource).
//
// A WorldFog is not safe for concurrent use.
type WorldFog struct {
	bounds     core.Bounds
	maskW      int
	maskH      int
	cellW      float64
	cellH      float64
	style      Style
	fadeMode   FadeMode
	fadeSpeed  float64
	blurRadius int
	kernel     []float32

	occluders []lights2d.Occluder
	sources   map[SourceID]WorldSource
	nextID    SourceID
	teams     map[Team]*worldLayer

	unseenPixels  *image.RGBA
	unseenVersion uint64
	unseenDirty   bool

	visScratch  []uint64
	scanScratch []float64
	blurScratch []float32
}

type worldLayer struct {
	visible    []uint64
	explored   []uint64
	expSmooth  []float32
	visSmooth  []float32
	pixels     *image.RGBA
	version    uint64
	revision   uint64
	dirty      bool
	settled    bool
	baked      bool
	styleDirty bool
}

func validWorldBounds(b core.Bounds) bool {
	return isFinite64(float64(b.Origin.X)) &&
		isFinite64(float64(b.Origin.Y)) &&
		isFinite64(float64(b.Size.Width)) &&
		isFinite64(float64(b.Size.Height)) &&
		b.Size.Width > 0 && b.Size.Height > 0
}

// NewWorldFog returns a WorldFog covering bounds with opts.
// If bounds has non-positive or non-finite origin or size, the returned WorldFog is inactive:
// MaskSize returns (0, 0), queries return Unseen, and Draw emits nothing.
func NewWorldFog(bounds core.Bounds, opts WorldFogOptions) *WorldFog {
	blur := clampBlurRadius(opts.BlurRadius)
	wf := &WorldFog{
		style:       normalizeStyle(opts.Style),
		fadeMode:    opts.FadeMode,
		fadeSpeed:   normalizeFadeSpeed(opts.FadeSpeed),
		blurRadius:  blur,
		kernel:      buildGaussianKernel(blur),
		sources:     make(map[SourceID]WorldSource),
		teams:       make(map[Team]*worldLayer),
		unseenDirty: true,
	}
	if !validWorldBounds(bounds) {
		return wf
	}
	var rawW, rawH float64
	if opts.MaskWidth > 0 && opts.MaskHeight > 0 {
		rawW = float64(opts.MaskWidth)
		rawH = float64(opts.MaskHeight)
	} else {
		res := float64(opts.Resolution)
		if !isFinite64(res) || res <= 0 {
			res = 1.0
		}
		rawW = float64(bounds.Size.Width) * res
		rawH = float64(bounds.Size.Height) * res
	}
	w, h := clampMaskDims(rawW, rawH)
	if w <= 0 || h <= 0 {
		return wf
	}
	wf.bounds = bounds
	wf.maskW = w
	wf.maskH = h
	wf.cellW = float64(bounds.Size.Width) / float64(w)
	wf.cellH = float64(bounds.Size.Height) / float64(h)
	return wf
}

// Bounds returns the world-space rectangle covered by this WorldFog.
func (w *WorldFog) Bounds() core.Bounds {
	if w == nil {
		return core.Bounds{}
	}
	return w.bounds
}

// MaskSize returns the mask texture dimensions in pixels, or (0, 0) if inactive.
func (w *WorldFog) MaskSize() (width, height int) {
	if w == nil {
		return 0, 0
	}
	return w.maskW, w.maskH
}

// Style returns the current fog rendering style.
func (w *WorldFog) Style() Style {
	if w == nil {
		return Style{}
	}
	return w.style
}

// SetStyle replaces the fog colors and marks mask textures for re-baking without resetting fade progress.
func (w *WorldFog) SetStyle(style Style) {
	if w == nil || w.style == style {
		return
	}
	w.style = style
	w.unseenDirty = true
	for _, l := range w.teams {
		l.styleDirty = true
	}
}

// SetOccluders replaces the sight-blocking walls used by Update and marks every team dirty.
// The slice and each occluder's geometry are copied so subsequent caller mutations do not alias internal state.
func (w *WorldFog) SetOccluders(occluders []lights2d.Occluder) {
	if w == nil {
		return
	}
	if len(occluders) == 0 {
		if len(w.occluders) == 0 {
			return
		}
		w.occluders = nil
	} else {
		cp := make([]lights2d.Occluder, len(occluders))
		for i, occ := range occluders {
			c := lights2d.Occluder{LightMask: occ.LightMask}
			if len(occ.Vertices) > 0 {
				c.Vertices = slices.Clone(occ.Vertices)
			}
			if len(occ.Segments) > 0 {
				c.Segments = slices.Clone(occ.Segments)
			}
			cp[i] = c
		}
		w.occluders = cp
	}
	for _, l := range w.teams {
		l.dirty = true
	}
}

func (w *WorldFog) layer(team Team) *worldLayer {
	l := w.teams[team]
	if l != nil {
		return l
	}
	pixels := w.maskW * w.maskH
	words := wordsFor(pixels)
	l = &worldLayer{
		visible:   make([]uint64, words),
		explored:  make([]uint64, words),
		expSmooth: make([]float32, pixels),
		visSmooth: make([]float32, pixels),
		pixels:    image.NewRGBA(image.Rect(0, 0, w.maskW, w.maskH)),
	}
	w.teams[team] = l
	return l
}

// AddSource adds a world-space vision source and returns its ID; its team sees from it at the next Update.
func (w *WorldFog) AddSource(s WorldSource) SourceID {
	if w == nil {
		return 0
	}
	w.nextID++
	id := w.nextID
	w.sources[id] = s
	if w.maskW > 0 && w.maskH > 0 {
		w.layer(s.Team).dirty = true
	}
	return id
}

// Source returns the world vision source with id and whether it exists.
func (w *WorldFog) Source(id SourceID) (WorldSource, bool) {
	if w == nil {
		return WorldSource{}, false
	}
	s, ok := w.sources[id]
	return s, ok
}

// SetSource replaces the source with id and marks the old and new teams dirty when changed.
func (w *WorldFog) SetSource(id SourceID, s WorldSource) bool {
	if w == nil {
		return false
	}
	old, ok := w.sources[id]
	if !ok {
		return false
	}
	if old == s {
		return true
	}
	w.sources[id] = s
	if w.maskW > 0 && w.maskH > 0 {
		w.layer(old.Team).dirty = true
		w.layer(s.Team).dirty = true
	}
	return true
}

// Move moves the source with id to world coordinates (x, y) and reports whether it exists.
func (w *WorldFog) Move(id SourceID, x, y float32) bool {
	if w == nil {
		return false
	}
	s, ok := w.sources[id]
	if !ok {
		return false
	}
	s.X, s.Y = x, y
	return w.SetSource(id, s)
}

// MoveTo moves the source with id to world point p and reports whether it exists.
func (w *WorldFog) MoveTo(id SourceID, p core.Point) bool {
	return w.Move(id, float32(p.X), float32(p.Y))
}

// RemoveSource removes the source with id and reports whether it existed.
// Its team keeps what it has explored.
func (w *WorldFog) RemoveSource(id SourceID) bool {
	if w == nil {
		return false
	}
	s, ok := w.sources[id]
	if !ok {
		return false
	}
	delete(w.sources, id)
	if w.maskW > 0 && w.maskH > 0 {
		w.layer(s.Team).dirty = true
	}
	return true
}

// Sources returns the IDs of every world vision source in increasing order.
func (w *WorldFog) Sources() []SourceID {
	if w == nil {
		return nil
	}
	ids := make([]SourceID, 0, len(w.sources))
	for id := range w.sources {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return ids
}

// Teams returns every team that has had a source or explored area, in increasing order.
func (w *WorldFog) Teams() []Team {
	if w == nil {
		return nil
	}
	teams := make([]Team, 0, len(w.teams))
	for t := range w.teams {
		teams = append(teams, t)
	}
	slices.Sort(teams)
	return teams
}

// Update recomputes every dirty team's continuous visibility polygons against occluders,
// updates its visible and explored bitsets, and reports whether any team changed.
func (w *WorldFog) Update() bool {
	if w == nil || w.maskW == 0 || w.maskH == 0 {
		return false
	}
	changed := false
	for team, l := range w.teams {
		if !l.dirty {
			continue
		}
		l.dirty = false
		if w.recomputeTeam(team, l) {
			l.revision = nextRevision()
			l.settled = false
			changed = true
		}
	}
	return changed
}

func (w *WorldFog) recomputeTeam(team Team, l *worldLayer) bool {
	words := len(l.visible)
	if cap(w.visScratch) < words {
		w.visScratch = make([]uint64, words)
	}
	next := w.visScratch[:words]
	clear(next)
	for _, s := range w.sources {
		if s.Team == team {
			w.seeSource(s, next)
		}
	}
	changed := false
	for i, word := range next {
		if word != l.visible[i] {
			changed = true
		}
		if e := l.explored[i] | word; e != l.explored[i] {
			l.explored[i] = e
			changed = true
		}
	}
	l.visible, w.visScratch = next, l.visible
	return changed
}

func (w *WorldFog) seeSource(s WorldSource, vis []uint64) {
	if !isFinite32(s.X) || !isFinite32(s.Y) || !isFinite32(s.Radius) || s.Radius <= 0 {
		return
	}
	directional := isFinite32(s.Spread) && s.Spread > 0 && float64(s.Spread) < 2*math.Pi
	var fx, fy, cosMin float64
	if directional {
		if !isFinite32(s.Angle) {
			return
		}
		half := float64(float64(s.Spread) * 0.5)
		fy, fx = math.Sincos(float64(s.Angle))
		cosMin = math.Cos(min(half+coneAngleEps, math.Pi))
	}

	sx, sy := float64(s.X), float64(s.Y)
	r := float64(s.Radius)
	ox, oy := float64(w.bounds.Origin.X), float64(w.bounds.Origin.Y)
	bx1, by1 := ox+float64(w.bounds.Size.Width), oy+float64(w.bounds.Size.Height)

	// Reject sources whose circle does not intersect the WorldFog bounds.
	clampedX := min(max(sx, ox), bx1)
	clampedY := min(max(sy, oy), by1)
	dxNear, dyNear := sx-clampedX, sy-clampedY
	if float64(dxNear*dxNear)+float64(dyNear*dyNear) > r*r {
		return
	}

	// Clamp the visibility polygon bounding radius to the farthest corner of WorldFog bounds
	// so huge finite radii (e.g. 1e30) do not degrade polygon epsilons or scan distant occluders.
	maxCornerDist := 0.0
	for _, cx := range [2]float64{ox, bx1} {
		for _, cy := range [2]float64{oy, by1} {
			d := math.Hypot(cx-sx, cy-sy)
			if d > maxCornerDist {
				maxCornerDist = d
			}
		}
	}
	polyRadius := min(r, maxCornerDist+1)
	if polyRadius > math.MaxFloat32 {
		polyRadius = math.MaxFloat32
	}
	if !isFinite64(polyRadius) || polyRadius <= 0 {
		return
	}

	// Always reveal the pixel containing the source origin when inside bounds,
	// even if the source sits directly on an occluder edge where VisibilityPolygon degenerates.
	if px, py, ok := w.worldToPixel(s.X, s.Y); ok {
		setBit(vis, py*w.maskW+px)
	}

	poly := lights2d.VisibilityPolygon(core.Point{X: core.Points(s.X), Y: core.Points(s.Y)}, float32(polyRadius), w.occluders)
	if len(poly) < 3 {
		return
	}

	// Clamp float64 pixel bounds BEFORE casting to int to avoid float64->int overflow UB on x86_64.
	minPY := clampFloatToInt(math.Floor((sy-r-oy)/w.cellH), 0, w.maskH)
	maxPY := clampFloatToInt(math.Floor((sy+r-oy)/w.cellH), -1, w.maskH-1)
	minPX := clampFloatToInt(math.Floor((sx-r-ox)/w.cellW), 0, w.maskW)
	maxPX := clampFloatToInt(math.Floor((sx+r-ox)/w.cellW), -1, w.maskW-1)
	if minPX > maxPX || minPY > maxPY {
		return
	}

	rSq := float64(r * r)
	n := len(poly)
	for py := minPY; py <= maxPY; py++ {
		wy := oy + float64((float64(py)+0.5)*w.cellH)
		dy := wy - sy
		rem := rSq - float64(dy*dy)
		if rem < 0 {
			continue
		}
		chord := math.Sqrt(rem)
		circMinX := sx - chord
		circMaxX := sx + chord

		xs := w.scanScratch[:0]
		j := n - 1
		for i := range n {
			yi := float64(poly[i].Y)
			yj := float64(poly[j].Y)
			if (yi > wy) != (yj > wy) {
				xi := float64(poly[i].X)
				xj := float64(poly[j].X)
				ix := xi + (wy-yi)*(xj-xi)/(yj-yi)
				xs = append(xs, ix)
			}
			j = i
		}
		w.scanScratch = xs
		if len(xs) < 2 {
			continue
		}
		// Insertion sort small scanline intersection list.
		for i := 1; i < len(xs); i++ {
			v := xs[i]
			k := i - 1
			for k >= 0 && xs[k] > v {
				xs[k+1] = xs[k]
				k--
			}
			xs[k+1] = v
		}

		rowBase := py * w.maskW
		for i := 0; i+1 < len(xs); i += 2 {
			x0 := max(xs[i], circMinX)
			x1 := min(xs[i+1], circMaxX)
			if x0 > x1 {
				continue
			}
			// Pixel center wx = ox + (px+0.5)*cellW lies in [x0, x1].
			p0 := clampFloatToInt(math.Ceil((x0-ox)/w.cellW-0.5), minPX, maxPX+1)
			p1 := clampFloatToInt(math.Floor((x1-ox)/w.cellW-0.5), minPX-1, maxPX)
			if p0 > p1 {
				continue
			}
			if !directional {
				for px := p0; px <= p1; px++ {
					setBit(vis, rowBase+px)
				}
				continue
			}
			for px := p0; px <= p1; px++ {
				wx := ox + float64((float64(px)+0.5)*w.cellW)
				dx := wx - sx
				distSq := float64(dx*dx) + float64(dy*dy)
				if distSq == 0 || float64(dx*fx)+float64(dy*fy) >= cosMin*math.Sqrt(distSq) {
					setBit(vis, rowBase+px)
				}
			}
		}
	}
}

func clampFloatToInt(v float64, lo, hi int) int {
	if math.IsNaN(v) || v <= float64(lo) {
		return lo
	}
	if v >= float64(hi) {
		return hi
	}
	return int(v)
}

func (w *WorldFog) worldToPixel(x, y float32) (px, py int, ok bool) {
	if w == nil || w.maskW == 0 || w.maskH == 0 || !isFinite32(x) || !isFinite32(y) {
		return 0, 0, false
	}
	lx := float64(x) - float64(w.bounds.Origin.X)
	ly := float64(y) - float64(w.bounds.Origin.Y)
	if lx < 0 || ly < 0 || lx >= float64(w.bounds.Size.Width) || ly >= float64(w.bounds.Size.Height) {
		return 0, 0, false
	}
	px = clampFloatToInt(math.Floor(lx/w.cellW), 0, w.maskW-1)
	py = clampFloatToInt(math.Floor(ly/w.cellH), 0, w.maskH-1)
	return px, py, true
}

// StateAt returns what team knows about world point (x, y) as of the last Update.
// Points outside Bounds, non-finite coordinates, and unknown teams report Unseen.
func (w *WorldFog) StateAt(team Team, x, y float32) State {
	if w == nil || w.maskW == 0 || w.maskH == 0 {
		return Unseen
	}
	l := w.teams[team]
	if l == nil {
		return Unseen
	}
	px, py, ok := w.worldToPixel(x, y)
	if !ok {
		return Unseen
	}
	i := py*w.maskW + px
	switch {
	case bit(l.visible, i):
		return Visible
	case bit(l.explored, i):
		return Explored
	}
	return Unseen
}

// VisibleAt reports whether team can currently see world point (x, y) as of the last Update.
func (w *WorldFog) VisibleAt(team Team, x, y float32) bool {
	return w.StateAt(team, x, y) == Visible
}

// ExploredAt reports whether team has ever seen world point (x, y), including points visible now.
func (w *WorldFog) ExploredAt(team Team, x, y float32) bool {
	return w.StateAt(team, x, y) != Unseen
}

// ResetExplored clears team's explored memory except for regions currently visible to its sources,
// matching Fog.Forget. Call Update after removing sources to clear everything to Unseen.
func (w *WorldFog) ResetExplored(team Team) {
	if w == nil {
		return
	}
	l := w.teams[team]
	if l == nil {
		return
	}
	if !slices.Equal(l.explored, l.visible) {
		copy(l.explored, l.visible)
		l.revision = nextRevision()
		l.settled = false
	}
}

// ResetAllExplored calls ResetExplored for every team.
func (w *WorldFog) ResetAllExplored() {
	if w == nil {
		return
	}
	for team := range w.teams {
		w.ResetExplored(team)
	}
}

// ExploreAll marks the entire world bounds explored for team without making it visible.
func (w *WorldFog) ExploreAll(team Team) {
	if w == nil || w.maskW == 0 || w.maskH == 0 {
		return
	}
	l := w.layer(team)
	total := w.maskW * w.maskH
	changed := false
	for i := range total {
		if !bit(l.explored, i) {
			setBit(l.explored, i)
			changed = true
		}
	}
	if changed {
		l.revision = nextRevision()
		l.settled = false
	}
}

// Revision returns a monotonically increasing number that grows whenever team's visible or explored mask changes.
func (w *WorldFog) Revision(team Team) uint64 {
	if w == nil {
		return 0
	}
	if l := w.teams[team]; l != nil {
		return l.revision
	}
	return 0
}

// Step advances every team's smooth visibility and exploration mask by dt seconds and re-bakes changed textures.
// Non-positive, NaN, and infinite dt values are ignored and return false.
func (w *WorldFog) Step(dt float64) bool {
	if w == nil || w.maskW == 0 || w.maskH == 0 || !isFinite64(dt) || dt <= 0 {
		return false
	}
	changed := false
	for team := range w.teams {
		if w.stepTeam(team, dt) {
			changed = true
		}
	}
	return changed
}

// StepTeam advances a single team's smooth world fog mask by dt seconds and reports whether its texture changed.
func (w *WorldFog) StepTeam(team Team, dt float64) bool {
	if w == nil || w.maskW == 0 || w.maskH == 0 || !isFinite64(dt) || dt <= 0 {
		return false
	}
	return w.stepTeam(team, dt)
}

func (w *WorldFog) stepTeam(team Team, dt float64) bool {
	l := w.layer(team)
	if l.baked && l.settled && !l.styleDirty {
		return false
	}
	total := w.maskW * w.maskH
	allSettled := true
	anyMoved := !l.baked || l.styleDirty

	for i := range total {
		var tgtExp, tgtVis float32
		if bit(l.visible, i) {
			tgtExp, tgtVis = 1, 1
		} else if bit(l.explored, i) {
			tgtExp, tgtVis = 1, 0
		}
		ne, se := stepFade(l.expSmooth[i], tgtExp, w.fadeMode, w.fadeSpeed, dt)
		nv, sv := stepFade(l.visSmooth[i], tgtVis, w.fadeMode, w.fadeSpeed, dt)
		if ne != l.expSmooth[i] || nv != l.visSmooth[i] {
			l.expSmooth[i] = ne
			l.visSmooth[i] = nv
			anyMoved = true
		}
		if !se || !sv {
			allSettled = false
		}
	}

	l.settled = allSettled
	if anyMoved {
		w.bakeLayer(l)
		return true
	}
	return false
}

// Snap immediately snaps every team's smooth mask texture to its current visible/explored state without fading.
func (w *WorldFog) Snap() {
	if w == nil || w.maskW == 0 || w.maskH == 0 {
		return
	}
	for team := range w.teams {
		w.SnapTeam(team)
	}
}

// SnapTeam immediately snaps team's smooth mask texture to its current visible/explored state without fading.
func (w *WorldFog) SnapTeam(team Team) {
	if w == nil || w.maskW == 0 || w.maskH == 0 {
		return
	}
	l := w.layer(team)
	total := w.maskW * w.maskH
	for i := range total {
		if bit(l.visible, i) {
			l.expSmooth[i] = 1
			l.visSmooth[i] = 1
		} else if bit(l.explored, i) {
			l.expSmooth[i] = 1
			l.visSmooth[i] = 0
		} else {
			l.expSmooth[i] = 0
			l.visSmooth[i] = 0
		}
	}
	l.settled = true
	w.bakeLayer(l)
}

func (w *WorldFog) bakeLayer(l *worldLayer) {
	u := colorToPremul(w.style.Unseen)
	e := colorToPremul(w.style.Explored)
	pix := l.pixels.Pix
	stride := l.pixels.Stride
	for py := range w.maskH {
		base := py * w.maskW
		rowOff := py * stride
		for px := range w.maskW {
			idx := base + px
			r, g, b, a := blendFogColor(u, e, l.expSmooth[idx], l.visSmooth[idx])
			p := rowOff + px*4
			pix[p] = r
			pix[p+1] = g
			pix[p+2] = b
			pix[p+3] = a
		}
	}
	if len(w.kernel) > 0 {
		w.blurScratch = blurRGBA(l.pixels, w.kernel, w.blurScratch)
	}
	l.version = nextMaskVersion()
	l.baked = true
	l.styleDirty = false
}

func (w *WorldFog) bakeUnseen() {
	if w.unseenPixels == nil || w.unseenPixels.Rect.Dx() != w.maskW || w.unseenPixels.Rect.Dy() != w.maskH {
		w.unseenPixels = image.NewRGBA(image.Rect(0, 0, w.maskW, w.maskH))
	}
	u := colorToPremul(w.style.Unseen)
	r, g, b, a := blendFogColor(u, u, 0, 0)
	pix := w.unseenPixels.Pix
	stride := w.unseenPixels.Stride
	for py := range w.maskH {
		rowOff := py * stride
		for px := range w.maskW {
			p := rowOff + px*4
			pix[p] = r
			pix[p+1] = g
			pix[p+2] = b
			pix[p+3] = a
		}
	}
	w.unseenVersion = nextMaskVersion()
	w.unseenDirty = false
}

// ImageSource returns team's premultiplied RGBA world fog mask image.
// For a team that has not been stepped or snapped yet, it returns a uniform Unseen mask.
// Returns an empty ImageSource if the WorldFog is inactive.
func (w *WorldFog) ImageSource(team Team) core.ImageSource {
	if w == nil || w.maskW == 0 || w.maskH == 0 {
		return core.ImageSource{}
	}
	if l := w.teams[team]; l != nil && l.baked {
		if l.styleDirty {
			w.bakeLayer(l)
		}
		return core.ImageSource{
			Pixels:  l.pixels,
			Version: l.version,
			Size:    core.Size{Width: core.Points(w.maskW), Height: core.Points(w.maskH)},
		}
	}
	if w.unseenDirty || w.unseenPixels == nil {
		w.bakeUnseen()
	}
	return core.ImageSource{
		Pixels:  w.unseenPixels,
		Version: w.unseenVersion,
		Size:    core.Size{Width: core.Points(w.maskW), Height: core.Points(w.maskH)},
	}
}

// Draw draws team's continuous fog mask over WorldFog.Bounds onto d.
// Like Fog.Draw, Draw expects d to carry the camera transform (cam.Apply(d)) and uses cam
// only to skip drawing when Bounds lies outside cam.VisibleBounds(); a nil cam always draws.
func (w *WorldFog) Draw(d *core.Drawing, team Team, cam *tilemap.Camera) {
	if w == nil || d == nil || w.maskW == 0 || w.maskH == 0 {
		return
	}
	if w.style.Unseen&0xff == 0 && w.style.Explored&0xff == 0 {
		return
	}
	if cam != nil {
		vb := cam.VisibleBounds()
		if !boundsIntersect(w.bounds, vb) {
			return
		}
	}
	src := w.ImageSource(team)
	if src.Empty() {
		return
	}
	d.DrawImageIn(src, float32(w.bounds.Origin.X), float32(w.bounds.Origin.Y), float32(w.bounds.Size.Width), float32(w.bounds.Size.Height))
}
