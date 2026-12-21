package sprite

import (
	"bytes"
	"image"
	"image/color"
	"math"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo/core"
)

const (
	// MaxMeshPoints is the most Points, VertexColors or UV entries a Line or Polygon draws; one with more draws nothing. It guards against quadratic blowups and unbounded allocations from untrusted inputs.
	MaxMeshPoints = 16384
	// MaxLineStops is the most WidthCurve or Gradient stops a Line draws, enough for one stop per point; a Line with more draws nothing.
	MaxLineStops = MaxMeshPoints
)

const (
	maxMeshPoints = MaxMeshPoints
	// maxMeshTriangles caps emitted triangles per Line or Polygon mesh.
	maxMeshTriangles = 65536
	// maxMeshVertices is the vertex cap corresponding to maxMeshTriangles.
	maxMeshVertices = maxMeshTriangles * 3
	maxMeshStops    = MaxLineStops
	// maxLineTileSplits caps tile subdivisions along a single line segment.
	maxLineTileSplits = 4096
)

// CurveStop is one control point mapping normalized distance T in [0, 1] along a Line
// to a width multiplier Value.
type CurveStop struct {
	T     float32
	Value float32
}

// ColorStop is one control point mapping normalized distance T in [0, 1] along a Line to a core.Color. A zero Color draws opaque white; use core.Transparent for transparent black.
type ColorStop struct {
	T     float32
	Color core.Color
}

var (
	whiteMeshOnce sync.Once
	whiteMeshSrc  core.ImageSource
)

// whiteMeshTexture returns a lazily initialized 1x1 opaque white ImageSource so
// untextured Line and Polygon meshes draw their vertex colors via Drawing.DrawVertices.
func whiteMeshTexture() core.ImageSource {
	whiteMeshOnce.Do(func() {
		img := image.NewRGBA(image.Rect(0, 0, 1, 1))
		img.SetRGBA(0, 0, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		whiteMeshSrc = core.ImageSource{
			Pixels: img,
			Size:   core.Size{Width: 1, Height: 1},
		}
	})
	return whiteMeshSrc
}

// meshTextureSize resolves the point dimensions of src for UV coordinate generation.
// It returns ok == false when src is empty or its dimensions cannot be determined.
func meshTextureSize(src core.ImageSource) (w, h float32, ok bool) {
	if src.Empty() {
		return 0, 0, false
	}
	if src.Size.Width > 0 && src.Size.Height > 0 {
		w, h = float32(src.Size.Width), float32(src.Size.Height)
		if finite(w) && finite(h) && w > 0 && h > 0 {
			return w, h, true
		}
	}
	if src.Pixels != nil {
		b := src.Pixels.Bounds()
		if b.Dx() > 0 && b.Dy() > 0 {
			return float32(b.Dx()), float32(b.Dy()), true
		}
	}
	if src.Offscreen != nil {
		s := src.Offscreen.Size
		w, h = float32(s.Width), float32(s.Height)
		if finite(w) && finite(h) && w > 0 && h > 0 {
			return w, h, true
		}
	}
	if len(src.Data) > 0 {
		if cfg, _, err := image.DecodeConfig(bytes.NewReader(src.Data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
			density := src.Density()
			if !(density > 0) || !finite(density) {
				density = 1
			}
			w, h = float32(cfg.Width)/density, float32(cfg.Height)/density
			if finite(w) && finite(h) && w > 0 && h > 0 {
				return w, h, true
			}
		}
	}
	return 0, 0, false
}

func clamp01f32(v float32) float32 {
	if !(v > 0) {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}

func prepareCurveStops(src, scratch []CurveStop) []CurveStop {
	out := scratch[:0]
	sorted := true
	var prevT float32
	for _, s := range src {
		if !finite(s.T) || !finite(s.Value) {
			continue
		}
		t := clamp01f32(s.T)
		val := s.Value
		if val < 0 {
			val = 0
		}
		if len(out) > 0 && t < prevT {
			sorted = false
		}
		prevT = t
		out = append(out, CurveStop{T: t, Value: val})
	}
	if !sorted {
		slices.SortStableFunc(out, func(a, b CurveStop) int {
			if a.T < b.T {
				return -1
			}
			if a.T > b.T {
				return 1
			}
			return 0
		})
	}
	return out
}

func sampleCurveStops(stops []CurveStop, t float32) float32 {
	if len(stops) == 0 {
		return 1
	}
	t = clamp01f32(t)
	if len(stops) == 1 || t <= stops[0].T {
		return stops[0].Value
	}
	last := stops[len(stops)-1]
	if t >= last.T {
		return last.Value
	}
	lo, hi := 1, len(stops)-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		if stops[mid].T < t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	a, b := stops[lo-1], stops[lo]
	span := b.T - a.T
	if span <= 0 {
		return b.Value
	}
	return a.Value + (b.Value-a.Value)*((t-a.T)/span)
}

func prepareColorStops(src, scratch []ColorStop) []ColorStop {
	out := scratch[:0]
	sorted := true
	var prevT float32
	for _, s := range src {
		if !finite(s.T) {
			continue
		}
		t := clamp01f32(s.T)
		if len(out) > 0 && t < prevT {
			sorted = false
		}
		prevT = t
		out = append(out, ColorStop{T: t, Color: s.Color})
	}
	if !sorted {
		slices.SortStableFunc(out, func(a, b ColorStop) int {
			if a.T < b.T {
				return -1
			}
			if a.T > b.T {
				return 1
			}
			return 0
		})
	}
	return out
}

func sampleColorStops(stops []ColorStop, fallback core.Color, t float32) core.Color {
	if len(stops) == 0 {
		if fallback == 0 {
			return core.RGB(0xffffff)
		}
		return fallback
	}
	t = clamp01f32(t)
	if len(stops) == 1 || t <= stops[0].T {
		return normalizeVertexColor(stops[0].Color)
	}
	last := stops[len(stops)-1]
	if t >= last.T {
		return normalizeVertexColor(last.Color)
	}
	lo, hi := 1, len(stops)-1
	for lo < hi {
		mid := lo + (hi-lo)/2
		if stops[mid].T < t {
			lo = mid + 1
		} else {
			hi = mid
		}
	}
	a, b := stops[lo-1], stops[lo]
	span := b.T - a.T
	if span <= 0 {
		return normalizeVertexColor(b.Color)
	}
	return lerpMeshColor(normalizeVertexColor(a.Color), normalizeVertexColor(b.Color), (t-a.T)/span)
}

// normalizeVertexColor converts core.Color(0) (which Drawing.DrawVertices treats as
// opaque white) into explicit RGBA(255,255,255,255) before interpolation so lerping
// against an explicit transparent color never accidentally produces zero.
func normalizeVertexColor(c core.Color) core.Color {
	if c == 0 {
		return core.RGB(0xffffff)
	}
	return c
}

func unpackMeshColor(c core.Color) (r, g, b, a float32) {
	return float32(c >> 24 & 0xff),
		float32(c >> 16 & 0xff),
		float32(c >> 8 & 0xff),
		float32(c & 0xff)
}

func packMeshColor(r, g, b, a float32) core.Color {
	return core.Color(clampByteMesh(r)<<24 | clampByteMesh(g)<<16 | clampByteMesh(b)<<8 | clampByteMesh(a))
}

func clampByteMesh(v float32) uint32 {
	if !(v > 0) {
		return 0
	}
	if v >= 255 {
		return 255
	}
	return uint32(v + 0.5)
}

func lerpMeshColor(a, b core.Color, t float32) core.Color {
	t = clamp01f32(t)
	ar, ag, ab, aa := unpackMeshColor(a)
	br, bg, bb, ba := unpackMeshColor(b)
	c := packMeshColor(
		ar+(br-ar)*t,
		ag+(bg-ag)*t,
		ab+(bb-ab)*t,
		aa+(ba-aa)*t,
	)
	if c == 0 {
		// Distinguish transparent black from DrawVertices' zero-means-white sentinel.
		return core.Transparent
	}
	return c
}

// tintMeshVertices returns verts with every vertex color multiplied by tint, written into *scratch, or verts itself when tint is zero or opaque white. It returns nil for any other tint with alpha 0, which draws nothing.
func tintMeshVertices(scratch *[]core.CanvasVertex, verts []core.CanvasVertex, tint core.Color) []core.CanvasVertex {
	if tint == 0 || tint == untinted {
		return verts
	}
	if tint&0xff == 0 {
		return nil
	}
	out := slices.Grow((*scratch)[:0], len(verts))
	for _, v := range verts {
		v.Color = multiplyMeshColor(v.Color, tint)
		out = append(out, v)
	}
	*scratch = out
	return out
}

func multiplyMeshColor(a, b core.Color) core.Color {
	if a == 0 || a == core.RGB(0xffffff) {
		if b == 0 {
			return core.RGB(0xffffff)
		}
		return b
	}
	if b == 0 || b == core.RGB(0xffffff) {
		return a
	}
	ar, ag, ab, aa := unpackMeshColor(a)
	br, bg, bb, ba := unpackMeshColor(b)
	c := packMeshColor(
		ar*br/255,
		ag*bg/255,
		ab*bb/255,
		aa*ba/255,
	)
	if c == 0 {
		return core.Transparent
	}
	return c
}

func meshBounds(verts []core.CanvasVertex) core.Bounds {
	var minX, minY, maxX, maxY float64
	have := false
	for _, v := range verts {
		x, y := float64(v.Position.X), float64(v.Position.Y)
		if math.IsNaN(x) || math.IsNaN(y) || math.IsInf(x, 0) || math.IsInf(y, 0) {
			continue
		}
		if !have {
			minX, minY, maxX, maxY = x, y, x, y
			have = true
			continue
		}
		if x < minX {
			minX = x
		}
		if y < minY {
			minY = y
		}
		if x > maxX {
			maxX = x
		}
		if y > maxY {
			maxY = y
		}
	}
	if !have {
		return core.Bounds{}
	}
	return core.Bounds{
		Origin: core.Point{X: core.Points(minX), Y: core.Points(minY)},
		Size:   core.Size{Width: core.Points(maxX - minX), Height: core.Points(maxY - minY)},
	}
}
