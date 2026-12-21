package editor

import (
	"fmt"
	"math"
	"slices"
	"strconv"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/ui"
)

const (
	// RulerThickness2D is the width of the left vertical ruler and height of the top horizontal ruler in canvas points.
	RulerThickness2D float32 = 20
	// rulerMinMajorSpacingPx is the minimum canvas point spacing between labeled major ticks on 2D rulers.
	rulerMinMajorSpacingPx float64 = 60
	// rulerMinMinorSpacingPx is the minimum canvas point spacing between minor subdivision ticks on 2D rulers.
	rulerMinMinorSpacingPx float64 = 6
	// maxRulerTicksPerAxis caps ticks emitted per ruler axis so extreme zoom values never hang.
	maxRulerTicksPerAxis = 512
	// MaxGuidesPerAxis2D caps the number of horizontal or vertical 2D guides stored per scene.
	MaxGuidesPerAxis2D = 256
	// guidePickTolerancePx is how close in canvas points a pointer must be to hit an existing 2D guide line.
	guidePickTolerancePx float32 = 5
	// smartSnapTolerancePx is the magnetic snap radius in canvas points for 2D guide lines and sibling object edges/centers.
	smartSnapTolerancePx float64 = 6
)

// GuideAxis2D identifies the orientation of a 2D viewport guide line or alignment snap line.
type GuideAxis2D int

const (
	// GuideAxisNone indicates no guide axis.
	GuideAxisNone GuideAxis2D = iota
	// GuideHorizontal is a horizontal line at a constant world Y coordinate (pulled from the top ruler).
	GuideHorizontal
	// GuideVertical is a vertical line at a constant world X coordinate (pulled from the left ruler).
	GuideVertical
)

// String returns "Horizontal", "Vertical", or "None".
func (a GuideAxis2D) String() string {
	switch a {
	case GuideHorizontal:
		return "Horizontal"
	case GuideVertical:
		return "Vertical"
	default:
		return "None"
	}
}

// Guides2D stores per-scene 2D editor guide lines in world coordinates.
// Guides are editor viewstate persisted in .game/editor.yaml (ViewStateFile), never in scene YAML files.
type Guides2D struct {
	// Horizontal holds world Y coordinates of horizontal guide lines.
	Horizontal []float32 `yaml:"horizontal,omitempty,flow"`
	// Vertical holds world X coordinates of vertical guide lines.
	Vertical []float32 `yaml:"vertical,omitempty,flow"`
}

func (g Guides2D) empty() bool {
	return len(g.Horizontal) == 0 && len(g.Vertical) == 0
}

func (g Guides2D) clone() Guides2D {
	return Guides2D{
		Horizontal: slices.Clone(g.Horizontal),
		Vertical:   slices.Clone(g.Vertical),
	}
}

func (g Guides2D) canonical() *Guides2D {
	if g.empty() {
		return nil
	}
	norm := func(in []float32) []float32 {
		if len(in) == 0 {
			return nil
		}
		out := make([]float32, 0, len(in))
		for _, v := range in {
			if !isFiniteFloat32(v) {
				continue
			}
			if v == 0 {
				v = 0
			}
			out = append(out, v)
		}
		if len(out) == 0 {
			return nil
		}
		slices.Sort(out)
		out = slices.Compact(out)
		if len(out) > MaxGuidesPerAxis2D {
			out = out[:MaxGuidesPerAxis2D]
		}
		return out
	}
	h := norm(g.Horizontal)
	v := norm(g.Vertical)
	if len(h) == 0 && len(v) == 0 {
		return nil
	}
	return &Guides2D{Horizontal: h, Vertical: v}
}

// RulerTick2D describes one tick mark along a 2D viewport ruler.
type RulerTick2D struct {
	// World is the tick's world coordinate along the ruler axis.
	World float32
	// Canvas is the tick's position in canvas points along the ruler axis.
	Canvas float32
	// Major reports whether this is a labeled major tick (true) or a minor subdivision tick (false).
	Major bool
	// Label is the formatted world coordinate string for major ticks (empty for minor ticks).
	Label string
}

// SnapGuideLine2D describes a temporary visual alignment line drawn during a 2D drag
// when SmartSnap or a user guide snaps a dragged object edge or center.
type SnapGuideLine2D struct {
	// Axis is GuideVertical (constant X) or GuideHorizontal (constant Y).
	Axis GuideAxis2D
	// Coord is the snapped coordinate in the active layer's coordinate space (X for vertical, Y for horizontal).
	Coord float32
	// Start and End are the visual span endpoints along the perpendicular axis in layer space.
	Start float32
	End   float32
	// Space and Parallax record the layer coordinate space so DrawViewport transforms the line accurately.
	Space     sceneformat.Space
	ParallaxX float32
	ParallaxY float32
	// FromGuide reports whether the snap came from a user guide line rather than a sibling object.
	FromGuide bool
	// TargetID is the sibling object ID that produced the snap (empty when FromGuide is true).
	TargetID string
}

// guideDrag2DState tracks an interactive guide creation or move drag in the 2D viewport.
type guideDrag2DState struct {
	active     bool
	axis       GuideAxis2D
	index      int
	creating   bool
	origCoord  float32
	curCoord   float32
	willDelete bool
}

// rect2D is an axis-aligned 2D bounding box in float64 precision.
type rect2D struct {
	minX, minY, maxX, maxY float64
}

func (r rect2D) centerX() float64 { return (r.minX + r.maxX) * 0.5 }
func (r rect2D) centerY() float64 { return (r.minY + r.maxY) * 0.5 }
func (r rect2D) width() float64   { return r.maxX - r.minX }
func (r rect2D) height() float64  { return r.maxY - r.minY }

func (r rect2D) translate(dx, dy float64) rect2D {
	return rect2D{
		minX: r.minX + dx,
		minY: r.minY + dy,
		maxX: r.maxX + dx,
		maxY: r.maxY + dy,
	}
}

func (r rect2D) union(o rect2D) rect2D {
	return rect2D{
		minX: min(r.minX, o.minX),
		minY: min(r.minY, o.minY),
		maxX: max(r.maxX, o.maxX),
		maxY: max(r.maxY, o.maxY),
	}
}

// objectLayerBounds2D computes bo's axis-aligned bounding box in its layer's coordinate space,
// accounting for sprite frame/marker outline, origin, rotation, scale, and all ancestor transforms.
func objectLayerBounds2D(bo *sceneformat.BuiltObject) (rect2D, bool) {
	if bo == nil || bo.Doc == nil {
		return rect2D{}, false
	}
	rx, ry, rw, rh := objectOutline(bo)
	return outlineBoundsUnderAffine(bo.World, rx, ry, rw, rh)
}

func outlineBoundsUnderAffine(m math2d.Affine, rx, ry, rw, rh float32) (rect2D, bool) {
	corners := [4][2]float64{
		{float64(rx), float64(ry)},
		{float64(rx + rw), float64(ry)},
		{float64(rx + rw), float64(ry + rh)},
		{float64(rx), float64(ry + rh)},
	}
	a, b, c, d, tx, ty := float64(m.A), float64(m.B), float64(m.C), float64(m.D), float64(m.Tx), float64(m.Ty)
	var out rect2D
	for i, pt := range corners {
		wx := a*pt[0] + c*pt[1] + tx
		wy := b*pt[0] + d*pt[1] + ty
		if math.IsNaN(wx) || math.IsInf(wx, 0) || math.IsNaN(wy) || math.IsInf(wy, 0) {
			return rect2D{}, false
		}
		if i == 0 {
			out = rect2D{minX: wx, minY: wy, maxX: wx, maxY: wy}
		} else {
			out.minX = min(out.minX, wx)
			out.maxX = max(out.maxX, wx)
			out.minY = min(out.minY, wy)
			out.maxY = max(out.maxY, wy)
		}
	}
	return out, true
}

func outlineBoundsUnderAff2(m aff2, rx, ry, rw, rh float32) (rect2D, bool) {
	corners := [4][2]float64{
		{float64(rx), float64(ry)},
		{float64(rx + rw), float64(ry)},
		{float64(rx + rw), float64(ry + rh)},
		{float64(rx), float64(ry + rh)},
	}
	var out rect2D
	for i, pt := range corners {
		wx, wy := m.apply(pt[0], pt[1])
		if math.IsNaN(wx) || math.IsInf(wx, 0) || math.IsNaN(wy) || math.IsInf(wy, 0) {
			return rect2D{}, false
		}
		if i == 0 {
			out = rect2D{minX: wx, minY: wy, maxX: wx, maxY: wy}
		} else {
			out.minX = min(out.minX, wx)
			out.maxX = max(out.maxX, wx)
			out.minY = min(out.minY, wy)
			out.maxY = max(out.maxY, wy)
		}
	}
	return out, true
}

// --- 2D Rulers ---

// RulerStep2D returns zoom-adaptive major and minor world-unit tick intervals from the 1-2-5 sequence
// (for example 1, 2, 5, 10, 20, 50, 100, 200, 500, ...) so major ticks stay cleanly readable at any zoom.
func RulerStep2D(zoom float32) (major, minor float64) {
	z := float64(zoom)
	if !(z > 0) || math.IsNaN(z) || math.IsInf(z, 0) {
		return 100, 20
	}
	raw := rulerMinMajorSpacingPx / z
	if !(raw > 0) || math.IsNaN(raw) || math.IsInf(raw, 0) {
		return 100, 20
	}
	exp := math.Floor(math.Log10(raw))
	pow := math.Pow(10, exp)
	if !(pow > 0) || math.IsNaN(pow) || math.IsInf(pow, 0) {
		return 100, 20
	}
	norm := raw / pow
	var mult float64
	var divs float64
	switch {
	case norm <= 1:
		mult = 1
		divs = 5
	case norm <= 2:
		mult = 2
		divs = 4
	case norm <= 5:
		mult = 5
		divs = 5
	default:
		mult = 10
		divs = 5
	}
	major = mult * pow
	minor = major / divs
	if minor*z < rulerMinMinorSpacingPx {
		if (major/2)*z >= rulerMinMinorSpacingPx {
			minor = major / 2
		} else {
			minor = major
		}
	}
	return major, minor
}

func formatRulerLabel2D(world, major float64) string {
	if math.Abs(world) < major*1e-6 || world == 0 {
		return "0"
	}
	if major >= 1 {
		rounded := math.Round(world)
		if rounded == 0 {
			return "0"
		}
		if math.Abs(rounded) >= 1e18 {
			return strconv.FormatFloat(rounded, 'g', 4, 64)
		}
		return strconv.FormatInt(int64(rounded), 10)
	}
	// Choose minimal decimal places for fractional major steps (e.g. 0.5, 0.25, 0.1).
	dec := int(math.Ceil(-math.Log10(major))) + 1
	if dec < 1 {
		dec = 1
	}
	if dec > 4 {
		dec = 4
	}
	s := strconv.FormatFloat(world, 'f', dec, 64)
	// Strip trailing fractional zeros and trailing decimal point.
	if dot := indexByte(s, '.'); dot >= 0 {
		end := len(s)
		for end > dot+1 && s[end-1] == '0' {
			end--
		}
		if end == dot+1 {
			end = dot
		}
		s = s[:end]
	}
	if s == "-0" {
		return "0"
	}
	return s
}

func indexByte(s string, b byte) int {
	for i := range len(s) {
		if s[i] == b {
			return i
		}
	}
	return -1
}

// RulerTicks2D computes the visible ticks for the top horizontal (axis == 0, world X)
// or left vertical (axis == 1, world Y) 2D viewport ruler from the current View2D and CanvasSize.
func (e *Editor) RulerTicks2D(axis int) []RulerTick2D {
	if e == nil || (axis != 0 && axis != 1) {
		return nil
	}
	cw, ch := e.CanvasSize()
	if !(cw > 0 && ch > 0) || !isFiniteFloat32(cw) || !isFiniteFloat32(ch) {
		return nil
	}
	v := e.View2D()
	if !(v.Zoom > 0) || !isFiniteFloat32(v.Zoom) || !isFiniteFloat32(v.X) || !isFiniteFloat32(v.Y) {
		return nil
	}
	if !isFiniteFloat32(v.Rotation) || math.Abs(float64(v.Rotation)) > 1e-5 {
		return nil
	}
	var startPx, endPx, halfSpan, viewCenter float64
	if axis == 0 {
		startPx = float64(RulerThickness2D)
		endPx = float64(cw)
		halfSpan = float64(cw) * 0.5
		viewCenter = float64(v.X)
	} else {
		startPx = float64(RulerThickness2D)
		endPx = float64(ch)
		halfSpan = float64(ch) * 0.5
		viewCenter = float64(v.Y)
	}
	if endPx <= startPx {
		return nil
	}
	zoom := float64(v.Zoom)
	major, minor := RulerStep2D(v.Zoom)
	if !(major > 0 && minor > 0) {
		return nil
	}

	wMin := viewCenter + (startPx-halfSpan)/zoom
	wMax := viewCenter + (endPx-halfSpan)/zoom
	if math.IsNaN(wMin) || math.IsInf(wMin, 0) || math.IsNaN(wMax) || math.IsInf(wMax, 0) || wMax <= wMin {
		return nil
	}

	// Ensure minor step produces a bounded tick count.
	span := wMax - wMin
	if span/minor > float64(maxRulerTicksPerAxis) {
		minor = major
	}
	for i := 0; i < 64 && span/minor > float64(maxRulerTicksPerAxis); i++ {
		major *= 2
		minor = major
	}
	subsPerMajor := int(math.Round(major / minor))
	if subsPerMajor < 1 {
		subsPerMajor = 1
	}

	startIdxF := math.Floor(wMin / minor)
	endIdxF := math.Ceil(wMax / minor)
	const maxIdx = 1e14
	if math.IsNaN(startIdxF) || math.IsInf(startIdxF, 0) || math.IsNaN(endIdxF) || math.IsInf(endIdxF, 0) ||
		math.Abs(startIdxF) > maxIdx || math.Abs(endIdxF) > maxIdx ||
		endIdxF-startIdxF > float64(maxRulerTicksPerAxis)+4 {
		return nil
	}
	startIdx := int64(startIdxF)
	endIdx := int64(endIdxF)
	out := make([]RulerTick2D, 0, int(endIdx-startIdx+1))
	for idx := startIdx; idx <= endIdx; idx++ {
		w := float64(idx) * minor
		c := halfSpan + (w-viewCenter)*zoom
		if c < startPx-0.5 || c > endPx+0.5 || math.IsNaN(c) || math.IsInf(c, 0) {
			continue
		}
		isMajor := subsPerMajor == 1 || idx%int64(subsPerMajor) == 0
		label := ""
		if isMajor {
			label = formatRulerLabel2D(w, major)
		}
		w32 := float32(w)
		if w32 == 0 {
			w32 = 0
		}
		out = append(out, RulerTick2D{
			World:  w32,
			Canvas: float32(c),
			Major:  isMajor,
			Label:  label,
		})
	}
	return out
}

// RulerCursor2D returns the live cursor marker position on the 2D rulers in canvas points,
// or false when rulers are hidden, Play mode or history preview is active, or the pointer is outside the 2D viewport.
func (e *Editor) RulerCursor2D() (canvasX, canvasY float32, ok bool) {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D || !e.ShowRulers || !e.hasPointer2D {
		return 0, 0, false
	}
	return e.pointer2D.X, e.pointer2D.Y, true
}

// PickRuler2D reports which ruler strip lies under canvas point (x, y) when 2D rulers are visible:
// GuideHorizontal on the top ruler (dragging down creates a horizontal guide),
// GuideVertical on the left ruler (dragging right creates a vertical guide), or GuideAxisNone elsewhere.
func (e *Editor) PickRuler2D(x, y float32) GuideAxis2D {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D || !e.ShowRulers ||
		!isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return GuideAxisNone
	}
	cw, ch := e.CanvasSize()
	if y >= 0 && y <= RulerThickness2D && x > RulerThickness2D && x <= cw {
		return GuideHorizontal
	}
	if x >= 0 && x <= RulerThickness2D && y > RulerThickness2D && y <= ch {
		return GuideVertical
	}
	return GuideAxisNone
}

// pointInRulerChrome2D reports whether (x, y) lies anywhere on the top ruler, left ruler, or top-left corner square.
func (e *Editor) pointInRulerChrome2D(x, y float32) bool {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D || !e.ShowRulers || !isFiniteFloat32(x) || !isFiniteFloat32(y) {
		return false
	}
	return x >= 0 && y >= 0 && (x <= RulerThickness2D || y <= RulerThickness2D)
}

// drawRulers2D renders the optional top (X) and left (Y) world-coordinate rulers with zoom-adaptive ticks
// and live cursor indicator markers along the edges of the 2D edit canvas.
func (e *Editor) drawRulers2D(d *core.Drawing) {
	if e == nil || d == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D || !e.ShowRulers {
		return
	}
	cw, ch := e.CanvasSize()
	if !(cw > RulerThickness2D && ch > RulerThickness2D) || !isFiniteFloat32(cw) || !isFiniteFloat32(ch) {
		return
	}
	spec := e.Palette(nil)
	t := RulerThickness2D
	bg := ui.Alpha(spec.Raised, 0.94)
	cornerBg := spec.Raised
	border := spec.LineRaised
	tickMajor := spec.TextMuted
	tickMinor := ui.Alpha(spec.TextFaint, 0.72)
	labelCol := spec.TextMuted
	cursorCol := spec.Accent.Edge
	font := core.Font{Size: 9, Weight: core.FontWeightMedium}

	d.Save()
	d.SetLineDash()

	// Top horizontal ruler background and bottom border.
	d.SetFillColor(bg).FillRect(t, 0, cw-t, t)
	// Left vertical ruler background and right border.
	d.SetFillColor(bg).FillRect(0, t, t, ch-t)

	// Top ruler ticks & labels (world X).
	topTicks := e.RulerTicks2D(0)
	d.SetLineWidth(1)
	d.SetStrokeColor(tickMinor).BeginPath()
	for _, tk := range topTicks {
		if tk.Major {
			continue
		}
		x := float32(math.Round(float64(tk.Canvas))) + 0.5
		d.MoveTo(x, t-5).LineTo(x, t)
	}
	d.Stroke()
	d.SetStrokeColor(tickMajor).BeginPath()
	for _, tk := range topTicks {
		if !tk.Major {
			continue
		}
		x := float32(math.Round(float64(tk.Canvas))) + 0.5
		d.MoveTo(x, t-10).LineTo(x, t)
	}
	d.Stroke()
	d.SetFillColor(labelCol)
	for _, tk := range topTicks {
		if !tk.Major || tk.Label == "" {
			continue
		}
		if tk.Canvas+3 < cw-12 {
			d.FillText(tk.Label, tk.Canvas+3, 10, font)
		}
	}

	// Left ruler ticks & labels (world Y).
	leftTicks := e.RulerTicks2D(1)
	d.SetStrokeColor(tickMinor).BeginPath()
	for _, tk := range leftTicks {
		if tk.Major {
			continue
		}
		y := float32(math.Round(float64(tk.Canvas))) + 0.5
		d.MoveTo(t-5, y).LineTo(t, y)
	}
	d.Stroke()
	d.SetStrokeColor(tickMajor).BeginPath()
	for _, tk := range leftTicks {
		if !tk.Major {
			continue
		}
		y := float32(math.Round(float64(tk.Canvas))) + 0.5
		d.MoveTo(t-10, y).LineTo(t, y)
	}
	d.Stroke()
	d.SetFillColor(labelCol)
	for _, tk := range leftTicks {
		if !tk.Major || tk.Label == "" {
			continue
		}
		if tk.Canvas+10 < ch-4 {
			d.Save()
			d.Translate(10, tk.Canvas+3)
			d.Rotate(float32(-math.Pi / 2))
			d.FillText(tk.Label, 0, 0, font)
			d.Restore()
		}
	}

	// Live cursor indicator markers on top and left rulers.
	if cx, cy, ok := e.RulerCursor2D(); ok {
		d.SetStrokeColor(cursorCol).SetLineWidth(1.5)
		if cx >= t && cx <= cw {
			d.BeginPath().MoveTo(cx, 0).LineTo(cx, t).Stroke()
			d.SetFillColor(cursorCol).BeginPath().
				MoveTo(cx, t).LineTo(cx-3.5, t-5).LineTo(cx+3.5, t-5).ClosePath().Fill()
		}
		if cy >= t && cy <= ch {
			d.BeginPath().MoveTo(0, cy).LineTo(t, cy).Stroke()
			d.SetFillColor(cursorCol).BeginPath().
				MoveTo(t, cy).LineTo(t-5, cy-3.5).LineTo(t-5, cy+3.5).ClosePath().Fill()
		}
	}

	// Ruler separator hairlines and top-left corner square.
	d.SetStrokeColor(border).SetLineWidth(1).BeginPath().
		MoveTo(t, t-0.5).LineTo(cw, t-0.5).
		MoveTo(t-0.5, t).LineTo(t-0.5, ch).Stroke()
	d.SetFillColor(cornerBg).FillRect(0, 0, t, t)
	d.SetStrokeColor(border).SetLineWidth(1).BeginPath().
		MoveTo(0, t-0.5).LineTo(t, t-0.5).
		MoveTo(t-0.5, 0).LineTo(t-0.5, t).Stroke()
	// Subtle corner origin glyph.
	d.SetStrokeColor(ui.Alpha(spec.TextFaint, 0.8)).SetLineWidth(1).BeginPath().
		MoveTo(6, t-6).LineTo(t-6, t-6).
		MoveTo(t-6, 6).LineTo(t-6, t-6).Stroke()

	d.Restore()
}

// --- 2D Draggable Guides ---

// Guides2D returns a copy of the active scene's horizontal (Y) and vertical (X) world-coordinate guides.
func (e *Editor) Guides2D() Guides2D {
	if e == nil {
		return Guides2D{}
	}
	return e.guides2D.clone()
}

func (e *Editor) hasGuides2D() bool {
	return e != nil && !e.guides2D.empty()
}

// AddGuide2D adds a horizontal (Y) or vertical (X) guide line in world coordinates for the active scene.
// If a guide already exists at worldCoord on axis, it returns the existing guide's index without adding a duplicate.
// Returns -1 if axis is invalid, worldCoord is not finite, or MaxGuidesPerAxis2D has been reached.
// Guides are editor viewstate persisted in .game/editor.yaml and never mark the scene dirty.
func (e *Editor) AddGuide2D(axis GuideAxis2D, worldCoord float32) int {
	if e == nil || !isFiniteFloat32(worldCoord) {
		return -1
	}
	if worldCoord == 0 {
		worldCoord = 0
	}
	var list *[]float32
	switch axis {
	case GuideHorizontal:
		list = &e.guides2D.Horizontal
	case GuideVertical:
		list = &e.guides2D.Vertical
	default:
		return -1
	}
	for i, existing := range *list {
		if existing == worldCoord {
			return i
		}
	}
	if len(*list) >= MaxGuidesPerAxis2D {
		return -1
	}
	idx := len(*list)
	*list = append(*list, worldCoord)
	e.saveViewStateQuietly()
	e.notify()
	return idx
}

// SetGuide2D moves the guide line at index along axis to worldCoord.
// If another guide on axis already sits at worldCoord, the moved guide coalesces with it (removing the duplicate).
// Returns false if axis or index is out of range or worldCoord is not finite.
func (e *Editor) SetGuide2D(axis GuideAxis2D, index int, worldCoord float32) bool {
	if e == nil || !isFiniteFloat32(worldCoord) || index < 0 {
		return false
	}
	if worldCoord == 0 {
		worldCoord = 0
	}
	var list *[]float32
	switch axis {
	case GuideHorizontal:
		list = &e.guides2D.Horizontal
	case GuideVertical:
		list = &e.guides2D.Vertical
	default:
		return false
	}
	if index >= len(*list) {
		return false
	}
	if (*list)[index] == worldCoord {
		return true
	}
	for i, existing := range *list {
		if i != index && existing == worldCoord {
			*list = slices.Delete(*list, index, index+1)
			e.saveViewStateQuietly()
			e.notify()
			return true
		}
	}
	(*list)[index] = worldCoord
	e.saveViewStateQuietly()
	e.notify()
	return true
}

// RemoveGuide2D removes the guide line at index along axis for the active scene.
func (e *Editor) RemoveGuide2D(axis GuideAxis2D, index int) bool {
	if e == nil || index < 0 {
		return false
	}
	switch axis {
	case GuideHorizontal:
		if index >= len(e.guides2D.Horizontal) {
			return false
		}
		e.guides2D.Horizontal = slices.Delete(e.guides2D.Horizontal, index, index+1)
		if len(e.guides2D.Horizontal) == 0 {
			e.guides2D.Horizontal = nil
		}
	case GuideVertical:
		if index >= len(e.guides2D.Vertical) {
			return false
		}
		e.guides2D.Vertical = slices.Delete(e.guides2D.Vertical, index, index+1)
		if len(e.guides2D.Vertical) == 0 {
			e.guides2D.Vertical = nil
		}
	default:
		return false
	}
	if e.guideDrag.active && e.guideDrag.axis == axis {
		e.guideDrag = guideDrag2DState{}
	}
	e.saveViewStateQuietly()
	e.notify()
	return true
}

// ClearGuides2D removes all horizontal and vertical guides for the active scene.
// Returns false when no guides were present.
func (e *Editor) ClearGuides2D() bool {
	if e == nil {
		return false
	}
	hadDrag := e.guideDrag.active
	e.guideDrag = guideDrag2DState{}
	if e.guides2D.empty() {
		if hadDrag {
			e.notify()
		}
		return false
	}
	e.guides2D = Guides2D{}
	e.saveViewStateQuietly()
	e.notify()
	return true
}

// PickGuide2D returns the closest existing guide line within guidePickTolerancePx canvas points
// of (canvasX, canvasY), or (GuideAxisNone, -1) if none is hit.
func (e *Editor) PickGuide2D(canvasX, canvasY float32) (GuideAxis2D, int) {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D ||
		e.guides2D.empty() || !isFiniteFloat32(canvasX) || !isFiniteFloat32(canvasY) {
		return GuideAxisNone, -1
	}
	if e.ShowRulers && (canvasX <= RulerThickness2D || canvasY <= RulerThickness2D) {
		return GuideAxisNone, -1
	}
	v := e.View2D()
	if !(v.Zoom > 0) || !isFiniteFloat32(v.Zoom) {
		return GuideAxisNone, -1
	}
	wx, wy := e.CanvasToWorld(canvasX, canvasY)
	if !isFiniteFloat32(wx) || !isFiniteFloat32(wy) {
		return GuideAxisNone, -1
	}
	bestDist := float64(guidePickTolerancePx) + 1e-6
	bestAxis := GuideAxisNone
	bestIdx := -1
	for i, gy := range e.guides2D.Horizontal {
		dist := math.Abs(float64(wy-gy)) * float64(v.Zoom)
		if dist < bestDist {
			bestDist = dist
			bestAxis = GuideHorizontal
			bestIdx = i
		}
	}
	for i, gx := range e.guides2D.Vertical {
		dist := math.Abs(float64(wx-gx)) * float64(v.Zoom)
		if dist < bestDist {
			bestDist = dist
			bestAxis = GuideVertical
			bestIdx = i
		}
	}
	return bestAxis, bestIdx
}

// GuideDragging2D reports whether a 2D guide line drag (create or move) is currently in progress.
func (e *Editor) GuideDragging2D() bool {
	return e != nil && e.guideDrag.active
}

// ActiveGuideDrag2D returns the state of an active 2D guide drag: axis, live world coordinate,
// whether a new guide is being pulled from a ruler, whether releasing now will delete/discard it, and active flag.
func (e *Editor) ActiveGuideDrag2D() (axis GuideAxis2D, worldCoord float32, creating, willDelete, active bool) {
	if e == nil || !e.guideDrag.active {
		return GuideAxisNone, 0, false, false, false
	}
	st := e.guideDrag
	return st.axis, st.curCoord, st.creating, st.willDelete, true
}

func (e *Editor) guideCoordAndDeleteAt(axis GuideAxis2D, canvasX, canvasY float32) (coord float32, willDelete bool) {
	cw, ch := e.CanvasSize()
	wx, wy := e.CanvasToWorld(canvasX, canvasY)
	var minEdge float32
	if e.ShowRulers {
		minEdge = RulerThickness2D
	}
	if axis == GuideHorizontal {
		willDelete = canvasY <= minEdge || (ch > 0 && canvasY >= ch)
		sn := e.SnapAxis2D(float64(wy), 1)
		return float32(sn), willDelete
	}
	willDelete = canvasX <= minEdge || (cw > 0 && canvasX >= cw)
	sn := e.SnapAxis2D(float64(wx), 0)
	return float32(sn), willDelete
}

// BeginGuideDrag2D starts creating a new guide if (canvasX, canvasY) is on the top or left 2D ruler,
// or starts dragging an existing guide line under (canvasX, canvasY).
func (e *Editor) BeginGuideDrag2D(canvasX, canvasY float32) bool {
	if e == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D ||
		e.guideDrag.active || !isFiniteFloat32(canvasX) || !isFiniteFloat32(canvasY) {
		return false
	}
	if axis := e.PickRuler2D(canvasX, canvasY); axis != GuideAxisNone {
		coord, willDel := e.guideCoordAndDeleteAt(axis, canvasX, canvasY)
		if !isFiniteFloat32(coord) {
			return false
		}
		e.guideDrag = guideDrag2DState{
			active:     true,
			axis:       axis,
			index:      -1,
			creating:   true,
			curCoord:   coord,
			willDelete: willDel,
		}
		e.notify()
		return true
	}
	axis, idx := e.PickGuide2D(canvasX, canvasY)
	if axis == GuideAxisNone || idx < 0 {
		return false
	}
	var orig float32
	if axis == GuideHorizontal {
		orig = e.guides2D.Horizontal[idx]
	} else {
		orig = e.guides2D.Vertical[idx]
	}
	coord, willDel := e.guideCoordAndDeleteAt(axis, canvasX, canvasY)
	if !isFiniteFloat32(coord) {
		coord = orig
	}
	e.guideDrag = guideDrag2DState{
		active:     true,
		axis:       axis,
		index:      idx,
		creating:   false,
		origCoord:  orig,
		curCoord:   coord,
		willDelete: willDel,
	}
	e.notify()
	return true
}

// UpdateGuideDrag2D updates an active guide drag to canvas point (canvasX, canvasY).
// Dragging onto or past the ruler strip (or outside the viewport) marks the guide for deletion on release.
func (e *Editor) UpdateGuideDrag2D(canvasX, canvasY float32) {
	if e == nil || !e.guideDrag.active || !isFiniteFloat32(canvasX) || !isFiniteFloat32(canvasY) {
		return
	}
	if e.playing || e.ViewMode != ViewMode2D {
		e.CancelGuideDrag2D()
		return
	}
	coord, willDel := e.guideCoordAndDeleteAt(e.guideDrag.axis, canvasX, canvasY)
	if !isFiniteFloat32(coord) {
		return
	}
	e.guideDrag.curCoord = coord
	e.guideDrag.willDelete = willDel
	e.notify()
}

// EndGuideDrag2D finishes an active guide drag, adding, moving, or deleting the guide as appropriate.
// Returns true if the scene's guides changed.
func (e *Editor) EndGuideDrag2D() bool {
	if e == nil || !e.guideDrag.active {
		return false
	}
	st := e.guideDrag
	e.guideDrag = guideDrag2DState{}
	if st.willDelete {
		if st.creating {
			e.notify()
			return false
		}
		return e.RemoveGuide2D(st.axis, st.index)
	}
	if !isFiniteFloat32(st.curCoord) {
		e.notify()
		return false
	}
	if st.creating {
		before := len(e.guides2D.Horizontal) + len(e.guides2D.Vertical)
		idx := e.AddGuide2D(st.axis, st.curCoord)
		changed := idx >= 0 && (len(e.guides2D.Horizontal)+len(e.guides2D.Vertical)) != before
		if !changed {
			e.notify()
		}
		return changed
	}
	changed := e.SetGuide2D(st.axis, st.index, st.curCoord) && st.curCoord != st.origCoord
	if !changed {
		e.notify()
	}
	return changed
}

// CancelGuideDrag2D aborts an active guide drag without modifying the scene's guides.
func (e *Editor) CancelGuideDrag2D() bool {
	if e == nil || !e.guideDrag.active {
		return false
	}
	e.guideDrag = guideDrag2DState{}
	e.notify()
	return true
}

// drawGuides2D renders all active horizontal and vertical guide lines (plus any live guide drag preview)
// across the 2D edit viewport canvas.
func (e *Editor) drawGuides2D(d *core.Drawing) {
	if e == nil || d == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D {
		return
	}
	if e.guides2D.empty() && !e.guideDrag.active {
		return
	}
	cw, ch := e.CanvasSize()
	if !(cw > 0 && ch > 0) || !isFiniteFloat32(cw) || !isFiniteFloat32(ch) {
		return
	}
	m := e.viewAffine()
	inv, ok := m.Invert()
	if !ok {
		return
	}
	scale := strokeScale(m)
	if !isFiniteFloat32(scale) || scale <= 0 {
		return
	}
	corners := [4]math2d.Vec2{
		inv.TransformPoint(math2d.Vec2{X: 0, Y: 0}),
		inv.TransformPoint(math2d.Vec2{X: cw, Y: 0}),
		inv.TransformPoint(math2d.Vec2{X: cw, Y: ch}),
		inv.TransformPoint(math2d.Vec2{X: 0, Y: ch}),
	}
	minX, maxX := corners[0].X, corners[0].X
	minY, maxY := corners[0].Y, corners[0].Y
	for _, c := range corners[1:] {
		if !isFiniteVec(c) {
			return
		}
		minX, maxX = min(minX, c.X), max(maxX, c.X)
		minY, maxY = min(minY, c.Y), max(maxY, c.Y)
	}

	spec := e.Palette(nil)
	guideCol := ui.Alpha(spec.Accent.Edge, 0.72)
	activeCol := spec.Warning.Fg
	deleteCol := spec.Removed.Edge

	d.Save()
	applyAffine(d, m)
	lw := 1 / scale
	d.SetLineWidth(lw)
	d.SetLineDash(4/scale, 3/scale)
	d.SetStrokeColor(guideCol).BeginPath()
	for i, gy := range e.guides2D.Horizontal {
		if e.guideDrag.active && !e.guideDrag.creating && e.guideDrag.axis == GuideHorizontal && e.guideDrag.index == i {
			continue
		}
		if !isFiniteFloat32(gy) {
			continue
		}
		d.MoveTo(minX, gy).LineTo(maxX, gy)
	}
	for i, gx := range e.guides2D.Vertical {
		if e.guideDrag.active && !e.guideDrag.creating && e.guideDrag.axis == GuideVertical && e.guideDrag.index == i {
			continue
		}
		if !isFiniteFloat32(gx) {
			continue
		}
		d.MoveTo(gx, minY).LineTo(gx, maxY)
	}
	d.Stroke()

	if e.guideDrag.active && isFiniteFloat32(e.guideDrag.curCoord) {
		col := activeCol
		if e.guideDrag.willDelete {
			col = deleteCol
		}
		d.SetLineDash()
		d.SetStrokeColor(col).SetLineWidth(1.5 / scale).BeginPath()
		if e.guideDrag.axis == GuideHorizontal {
			d.MoveTo(minX, e.guideDrag.curCoord).LineTo(maxX, e.guideDrag.curCoord)
		} else {
			d.MoveTo(e.guideDrag.curCoord, minY).LineTo(e.guideDrag.curCoord, maxY)
		}
		d.Stroke()
	}
	d.Restore()
}

// --- Smart Sibling Snapping & Guide Snapping ---

// ActiveSnapLines2D returns a copy of the visual alignment lines currently active during a 2D drag.
func (e *Editor) ActiveSnapLines2D() []SnapGuideLine2D {
	if e == nil || len(e.smartSnapLines) == 0 {
		return nil
	}
	return slices.Clone(e.smartSnapLines)
}

func (e *Editor) clearSmartSnapLines2D() {
	if e != nil {
		e.smartSnapLines = nil
	}
}

type smartSnapCandidate2D struct {
	id     string
	bounds rect2D
}

// collectSiblingBounds2D collects axis-aligned layer-space bounding boxes of every visible, non-hidden
// object on layerName, excluding excludeIDs and all of their descendants.
func (e *Editor) collectSiblingBounds2D(layerName string, excludeIDs []string) []smartSnapCandidate2D {
	if e == nil || !e.SmartSnap {
		return nil
	}
	scene := e.ActiveScene()
	if scene == nil {
		return nil
	}
	layer := scene.Layer(layerName)
	if layer == nil || !layer.Visible {
		return nil
	}
	excluded := make(map[string]bool, len(excludeIDs))
	for _, id := range excludeIDs {
		excluded[id] = true
	}
	var out []smartSnapCandidate2D
	var walk func(objs []*sceneformat.BuiltObject, parentHidden bool)
	walk = func(objs []*sceneformat.BuiltObject, parentHidden bool) {
		for _, bo := range objs {
			if bo == nil || bo.Doc == nil {
				continue
			}
			hidden := parentHidden || e.hidden[bo.ID] || !bo.WorldVisible
			if hidden || excluded[bo.ID] {
				// Skip hidden subtrees and dragged objects + all of their descendants.
				continue
			}
			if b, ok := objectLayerBounds2D(bo); ok {
				out = append(out, smartSnapCandidate2D{id: bo.ID, bounds: b})
			}
			if len(bo.Children) > 0 {
				walk(bo.Children, false)
			}
		}
	}
	walk(layer.Objects, false)
	return out
}

// guideCoordsInLayer converts world-space guides into layer space for (space, px, py).
func (e *Editor) guideCoordsInLayer(space sceneformat.Space, px, py float32) (horizY, vertX []float64) {
	if e == nil || e.guides2D.empty() {
		return nil, nil
	}
	if space == sceneformat.SpaceWorld && px == 1 && py == 1 {
		if len(e.guides2D.Horizontal) > 0 {
			horizY = make([]float64, 0, len(e.guides2D.Horizontal))
			for _, gy := range e.guides2D.Horizontal {
				if isFiniteFloat32(gy) {
					horizY = append(horizY, float64(gy))
				}
			}
		}
		if len(e.guides2D.Vertical) > 0 {
			vertX = make([]float64, 0, len(e.guides2D.Vertical))
			for _, gx := range e.guides2D.Vertical {
				if isFiniteFloat32(gx) {
					vertX = append(vertX, float64(gx))
				}
			}
		}
		return horizY, vertX
	}
	v := e.View2D()
	if len(e.guides2D.Horizontal) > 0 {
		horizY = make([]float64, 0, len(e.guides2D.Horizontal))
		for _, gy := range e.guides2D.Horizontal {
			if !isFiniteFloat32(gy) {
				continue
			}
			cx, cy := e.WorldToCanvas(v.X, gy)
			_, ly := e.canvasToLayerFor(space, px, py, cx, cy)
			if isFiniteFloat32(ly) {
				horizY = append(horizY, float64(ly))
			}
		}
	}
	if len(e.guides2D.Vertical) > 0 {
		vertX = make([]float64, 0, len(e.guides2D.Vertical))
		for _, gx := range e.guides2D.Vertical {
			if !isFiniteFloat32(gx) {
				continue
			}
			cx, cy := e.WorldToCanvas(gx, v.Y)
			lx, _ := e.canvasToLayerFor(space, px, py, cx, cy)
			if isFiniteFloat32(lx) {
				vertX = append(vertX, float64(lx))
			}
		}
	}
	return horizY, vertX
}

func (e *Editor) smartSnapToleranceInLayer(space sceneformat.Space, px, py float32) float64 {
	m := e.layerAffineFor(space, px, py)
	sc := float64(strokeScale(m))
	if !(sc > 0) || math.IsNaN(sc) || math.IsInf(sc, 0) {
		return smartSnapTolerancePx
	}
	return smartSnapTolerancePx / sc
}

// computeSmartAndGuideSnapMove2D finds the closest guide or visible sibling snap for dragged layer-space bounds
// along X (minX, centerX, maxX) and Y (minY, centerY, maxY).
func (e *Editor) computeSmartAndGuideSnapMove2D(
	cand rect2D,
	layerName string,
	space sceneformat.Space,
	px, py float32,
	excludeIDs []string,
	allowX, allowY bool,
) (sdx, sdy float64, snappedX, snappedY bool, lines []SnapGuideLine2D) {
	if e == nil || e.snapInvert || (!e.SmartSnap && !e.hasGuides2D()) || (!allowX && !allowY) {
		return 0, 0, false, false, nil
	}
	tol := e.smartSnapToleranceInLayer(space, px, py)
	if !(tol > 0) || math.IsNaN(tol) || math.IsInf(tol, 0) {
		return 0, 0, false, false, nil
	}

	horizGuides, vertGuides := e.guideCoordsInLayer(space, px, py)
	siblings := e.collectSiblingBounds2D(layerName, excludeIDs)
	if len(horizGuides) == 0 && len(vertGuides) == 0 && len(siblings) == 0 {
		return 0, 0, false, false, nil
	}

	srcXs := [3]float64{cand.minX, cand.centerX(), cand.maxX}
	srcYs := [3]float64{cand.minY, cand.centerY(), cand.maxY}

	var bestLineX SnapGuideLine2D
	if allowX {
		bestAbs := tol + 1e-9
		for _, gx := range vertGuides {
			for _, sx := range srcXs {
				d := gx - sx
				if ad := math.Abs(d); ad < bestAbs {
					bestAbs = ad
					sdx = d
					snappedX = true
					bestLineX = SnapGuideLine2D{
						Axis:      GuideVertical,
						Coord:     float32(gx),
						Start:     float32(cand.minY),
						End:       float32(cand.maxY),
						Space:     space,
						ParallaxX: px,
						ParallaxY: py,
						FromGuide: true,
					}
				}
			}
		}
		for _, sib := range siblings {
			targets := [3]float64{sib.bounds.minX, sib.bounds.centerX(), sib.bounds.maxX}
			for _, tx := range targets {
				for _, sx := range srcXs {
					d := tx - sx
					if ad := math.Abs(d); ad < bestAbs {
						bestAbs = ad
						sdx = d
						snappedX = true
						bestLineX = SnapGuideLine2D{
							Axis:      GuideVertical,
							Coord:     float32(tx),
							Start:     float32(min(cand.minY, sib.bounds.minY)),
							End:       float32(max(cand.maxY, sib.bounds.maxY)),
							Space:     space,
							ParallaxX: px,
							ParallaxY: py,
							FromGuide: false,
							TargetID:  sib.id,
						}
					}
				}
			}
		}
	}

	var bestLineY SnapGuideLine2D
	if allowY {
		bestAbs := tol + 1e-9
		for _, gy := range horizGuides {
			for _, sy := range srcYs {
				d := gy - sy
				if ad := math.Abs(d); ad < bestAbs {
					bestAbs = ad
					sdy = d
					snappedY = true
					bestLineY = SnapGuideLine2D{
						Axis:      GuideHorizontal,
						Coord:     float32(gy),
						Start:     float32(cand.minX),
						End:       float32(cand.maxX),
						Space:     space,
						ParallaxX: px,
						ParallaxY: py,
						FromGuide: true,
					}
				}
			}
		}
		for _, sib := range siblings {
			targets := [3]float64{sib.bounds.minY, sib.bounds.centerY(), sib.bounds.maxY}
			for _, ty := range targets {
				for _, sy := range srcYs {
					d := ty - sy
					if ad := math.Abs(d); ad < bestAbs {
						bestAbs = ad
						sdy = d
						snappedY = true
						bestLineY = SnapGuideLine2D{
							Axis:      GuideHorizontal,
							Coord:     float32(ty),
							Start:     float32(min(cand.minX, sib.bounds.minX)),
							End:       float32(max(cand.maxX, sib.bounds.maxX)),
							Space:     space,
							ParallaxX: px,
							ParallaxY: py,
							FromGuide: false,
							TargetID:  sib.id,
						}
					}
				}
			}
		}
	}

	// Adjust visual line spans to reflect the snapped bounds on the orthogonal axis.
	snappedCand := cand.translate(sdx, sdy)
	if snappedX {
		bestLineX.Start = float32(min(float64(bestLineX.Start), snappedCand.minY))
		bestLineX.End = float32(max(float64(bestLineX.End), snappedCand.maxY))
		lines = append(lines, bestLineX)
	}
	if snappedY {
		bestLineY.Start = float32(min(float64(bestLineY.Start), snappedCand.minX))
		bestLineY.End = float32(max(float64(bestLineY.End), snappedCand.maxX))
		lines = append(lines, bestLineY)
	}
	return sdx, sdy, snappedX, snappedY, lines
}

// computeSmartAndGuideSnapEdge2D snaps one dragged edge coordinate along X and/or Y during a 2D scale drag
// against active user guides and visible sibling bounds edges/centers.
func (e *Editor) computeSmartAndGuideSnapEdge2D(
	edgeX, edgeY float64,
	spanBounds rect2D,
	layerName string,
	space sceneformat.Space,
	px, py float32,
	excludeIDs []string,
	allowX, allowY bool,
) (sdx, sdy float64, snappedX, snappedY bool, lines []SnapGuideLine2D) {
	if e == nil || e.snapInvert || (!e.SmartSnap && !e.hasGuides2D()) || (!allowX && !allowY) {
		return 0, 0, false, false, nil
	}
	tol := e.smartSnapToleranceInLayer(space, px, py)
	if !(tol > 0) || math.IsNaN(tol) || math.IsInf(tol, 0) {
		return 0, 0, false, false, nil
	}
	horizGuides, vertGuides := e.guideCoordsInLayer(space, px, py)
	siblings := e.collectSiblingBounds2D(layerName, excludeIDs)
	if len(horizGuides) == 0 && len(vertGuides) == 0 && len(siblings) == 0 {
		return 0, 0, false, false, nil
	}

	if allowX {
		var bestLine SnapGuideLine2D
		bestAbs := tol + 1e-9
		for _, gx := range vertGuides {
			d := gx - edgeX
			if ad := math.Abs(d); ad < bestAbs {
				bestAbs = ad
				sdx = d
				snappedX = true
				bestLine = SnapGuideLine2D{
					Axis:      GuideVertical,
					Coord:     float32(gx),
					Start:     float32(spanBounds.minY),
					End:       float32(spanBounds.maxY),
					Space:     space,
					ParallaxX: px,
					ParallaxY: py,
					FromGuide: true,
				}
			}
		}
		for _, sib := range siblings {
			for _, tx := range [3]float64{sib.bounds.minX, sib.bounds.centerX(), sib.bounds.maxX} {
				d := tx - edgeX
				if ad := math.Abs(d); ad < bestAbs {
					bestAbs = ad
					sdx = d
					snappedX = true
					bestLine = SnapGuideLine2D{
						Axis:      GuideVertical,
						Coord:     float32(tx),
						Start:     float32(min(spanBounds.minY, sib.bounds.minY)),
						End:       float32(max(spanBounds.maxY, sib.bounds.maxY)),
						Space:     space,
						ParallaxX: px,
						ParallaxY: py,
						FromGuide: false,
						TargetID:  sib.id,
					}
				}
			}
		}
		if snappedX {
			lines = append(lines, bestLine)
		}
	}

	if allowY {
		var bestLine SnapGuideLine2D
		bestAbs := tol + 1e-9
		for _, gy := range horizGuides {
			d := gy - edgeY
			if ad := math.Abs(d); ad < bestAbs {
				bestAbs = ad
				sdy = d
				snappedY = true
				bestLine = SnapGuideLine2D{
					Axis:      GuideHorizontal,
					Coord:     float32(gy),
					Start:     float32(spanBounds.minX),
					End:       float32(spanBounds.maxX),
					Space:     space,
					ParallaxX: px,
					ParallaxY: py,
					FromGuide: true,
				}
			}
		}
		for _, sib := range siblings {
			for _, ty := range [3]float64{sib.bounds.minY, sib.bounds.centerY(), sib.bounds.maxY} {
				d := ty - edgeY
				if ad := math.Abs(d); ad < bestAbs {
					bestAbs = ad
					sdy = d
					snappedY = true
					bestLine = SnapGuideLine2D{
						Axis:      GuideHorizontal,
						Coord:     float32(ty),
						Start:     float32(min(spanBounds.minX, sib.bounds.minX)),
						End:       float32(max(spanBounds.maxX, sib.bounds.maxX)),
						Space:     space,
						ParallaxX: px,
						ParallaxY: py,
						FromGuide: false,
						TargetID:  sib.id,
					}
				}
			}
		}
		if snappedY {
			lines = append(lines, bestLine)
		}
	}
	return sdx, sdy, snappedX, snappedY, lines
}

// drawSmartSnapLines2D draws the crisp temporary alignment indicator lines produced by SmartSnap or guide snapping.
func (e *Editor) drawSmartSnapLines2D(d *core.Drawing) {
	if e == nil || d == nil || e.playing || e.HistoryPreviewActive() || e.ViewMode != ViewMode2D || len(e.smartSnapLines) == 0 {
		return
	}
	spec := e.Palette(nil)
	sibCol := spec.Changed.Edge
	guideHitCol := spec.Warning.Fg
	d.Save()
	d.SetLineDash()
	for _, ln := range e.smartSnapLines {
		space := ln.Space
		if space == "" {
			space = sceneformat.SpaceWorld
		}
		px, py := ln.ParallaxX, ln.ParallaxY
		if px == 0 && py == 0 && space == sceneformat.SpaceWorld {
			px, py = 1, 1
		}
		m := e.layerAffineFor(space, px, py)
		var p0, p1 math2d.Vec2
		if ln.Axis == GuideVertical {
			p0 = m.TransformPoint(math2d.Vec2{X: ln.Coord, Y: ln.Start})
			p1 = m.TransformPoint(math2d.Vec2{X: ln.Coord, Y: ln.End})
		} else {
			p0 = m.TransformPoint(math2d.Vec2{X: ln.Start, Y: ln.Coord})
			p1 = m.TransformPoint(math2d.Vec2{X: ln.End, Y: ln.Coord})
		}
		if !isFiniteVec(p0) || !isFiniteVec(p1) {
			continue
		}
		col := sibCol
		if ln.FromGuide {
			col = guideHitCol
		}
		// Extend endpoints slightly in canvas space for visual clarity and draw small end ticks.
		dir := unitVec(p1.Sub(p0))
		if vecLen(p1.Sub(p0)) < 1e-3 {
			if ln.Axis == GuideVertical {
				dir = math2d.Vec2{Y: 1}
			} else {
				dir = math2d.Vec2{X: 1}
			}
		}
		a := p0.Sub(dir.Scale(8))
		b := p1.Add(dir.Scale(8))
		perp := math2d.Vec2{X: -dir.Y, Y: dir.X}
		d.SetStrokeColor(col).SetLineWidth(1.25).BeginPath().
			MoveTo(a.X, a.Y).LineTo(b.X, b.Y).
			MoveTo(a.X-perp.X*3, a.Y-perp.Y*3).LineTo(a.X+perp.X*3, a.Y+perp.Y*3).
			MoveTo(b.X-perp.X*3, b.Y-perp.Y*3).LineTo(b.X+perp.X*3, b.Y+perp.Y*3).
			Stroke()
	}
	d.Restore()
}

// guideCoordsSummary formats a guide coordinate cleanly for status bar messages.
func formatGuideCoord2D(v float32) string {
	if math.Abs(float64(v)-math.Round(float64(v))) < 1e-3 {
		return fmt.Sprintf("%.0f", math.Round(float64(v)))
	}
	return fmt.Sprintf("%.1f", v)
}
