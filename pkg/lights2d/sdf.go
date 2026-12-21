package lights2d

import (
	"image"
	"math"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo/core"
)

// MaxOccluderSDFResolution caps the longest texture dimension (in texels) built
// by Scene.BuildOccluderSDF so malformed or oversized inputs cannot cause OOM.
const MaxOccluderSDFResolution = 1024

var nextSDFVersion atomic.Uint64

// OccluderSDF is a 2D signed distance field generated from a Scene's occluders
// over a world-space bounding rectangle.
//
// Distances are negative inside closed polygon occluders (RectOccluder,
// PolygonOccluder), zero on occluder edges, and positive outside (open
// SegmentOccluder chains contribute non-negative unsigned distance).
//
// ImageSource returns a premultiplied-safe RGBA texture (alpha 255 everywhere)
// suitable for custom Kage shaders (raymarched soft shadows, 2D AO, or 2D
// global illumination). Signed distance is normalized by MaxDist into [0, 1]
// via norm = clamp(0.5 + 0.5*(dist/MaxDist), 0, 1) and stored in 16-bit RG8
// (R = high byte, G = low byte, B = 8-bit rounded preview, A = 255). Decode in
// Kage with:
//
//	norm := (tex.r*65280.0 + tex.g*255.0) / 65535.0
//	dist := (norm*2.0 - 1.0) * MaxDist
type OccluderSDF struct {
	bounds  core.Bounds
	width   int
	height  int
	maxDist float32
	dist    []float32
	img     core.ImageSource
}

type closedPoly64 struct {
	verts [][2]float64
	minX  float64
	maxX  float64
	minY  float64
	maxY  float64
}

func (p *closedPoly64) contains(px, py float64) bool {
	if px < p.minX || px > p.maxX || py < p.minY || py > p.maxY {
		return false
	}
	n := len(p.verts)
	inside := false
	j := n - 1
	for i := range n {
		xi, yi := p.verts[i][0], p.verts[i][1]
		xj, yj := p.verts[j][0], p.verts[j][1]
		if (yi > py) != (yj > py) {
			xIntersect := (xj-xi)*(py-yi)/(yj-yi) + xi
			if px < xIntersect {
				inside = !inside
			}
		}
		j = i
	}
	return inside
}

// BuildOccluderSDF builds a 2D signed distance field covering bounds from the
// scene's active occluders (empty when DisableShadows is true).
//
// resolution sets the longest texture dimension in texels and is clamped to
// MaxOccluderSDFResolution; the shorter dimension preserves bounds' aspect
// ratio (at least 1 texel). BuildOccluderSDF returns nil when s is nil,
// resolution <= 0, or bounds is empty or contains non-finite values.
func (s *Scene) BuildOccluderSDF(bounds core.Bounds, resolution int) *OccluderSDF {
	if s == nil || resolution <= 0 {
		return nil
	}
	bx := float64(bounds.Origin.X)
	by := float64(bounds.Origin.Y)
	bw := float64(bounds.Size.Width)
	bh := float64(bounds.Size.Height)
	if !isFinite64(bx) || !isFinite64(by) || !isFinite64(bw) || !isFinite64(bh) || bw <= 0 || bh <= 0 {
		return nil
	}

	if resolution > MaxOccluderSDFResolution {
		resolution = MaxOccluderSDFResolution
	}

	var w, h int
	if bw >= bh {
		w = resolution
		h = max(1, int(math.Round(float64(resolution)*(bh/bw))))
	} else {
		h = resolution
		w = max(1, int(math.Round(float64(resolution)*(bw/bh))))
	}
	if w > MaxOccluderSDFResolution {
		w = MaxOccluderSDFResolution
	}
	if h > MaxOccluderSDFResolution {
		h = MaxOccluderSDFResolution
	}

	maxDist64 := math.Hypot(bw, bh)
	if !isFinite64(maxDist64) || maxDist64 <= 0 {
		return nil
	}
	maxDist := float32(maxDist64)
	if !isFinite32(maxDist) || maxDist <= 0 {
		return nil
	}

	occs := s.shadowOccluders()
	var segs []seg64
	var polys []closedPoly64
	for _, occ := range occs {
		// Sanitize polygon vertices: for open polylines skip only segments with
		// non-finite endpoints so invalid middle vertices never bridge across;
		// for closed polygons filter finite points and detect non-degenerate
		// polygons (>= 3 finite vertices with non-zero signed area).
		if occ.Open {
			for i := 0; i+1 < len(occ.Vertices); i++ {
				a, b := occ.Vertices[i], occ.Vertices[i+1]
				if sg, ok := makeSeg64(float64(a.X), float64(a.Y), float64(b.X), float64(b.Y), CullDisabled); ok {
					segs = append(segs, sg)
				}
			}
		} else if len(occ.Vertices) == 2 {
			a, b := occ.Vertices[0], occ.Vertices[1]
			if sg, ok := makeSeg64(float64(a.X), float64(a.Y), float64(b.X), float64(b.Y), CullDisabled); ok {
				segs = append(segs, sg)
			}
		} else if len(occ.Vertices) >= 3 {
			verts := make([][2]float64, 0, len(occ.Vertices))
			for _, pt := range occ.Vertices {
				px, py := float64(pt.X), float64(pt.Y)
				if isFinite64(px) && isFinite64(py) {
					verts = append(verts, [2]float64{px, py})
				}
			}
			n := len(verts)
			if n == 2 {
				if sg, ok := makeSeg64(verts[0][0], verts[0][1], verts[1][0], verts[1][1], CullDisabled); ok {
					segs = append(segs, sg)
				}
			} else if n >= 3 {
				minX, maxX := math.Inf(1), math.Inf(-1)
				minY, maxY := math.Inf(1), math.Inf(-1)
				var area2 float64
				for i := range n {
					a := verts[i]
					b := verts[(i+1)%n]
					if a[0] < minX {
						minX = a[0]
					}
					if a[0] > maxX {
						maxX = a[0]
					}
					if a[1] < minY {
						minY = a[1]
					}
					if a[1] > maxY {
						maxY = a[1]
					}
					area2 += a[0]*b[1] - b[0]*a[1]
					if sg, ok := makeSeg64(a[0], a[1], b[0], b[1], CullDisabled); ok {
						segs = append(segs, sg)
					}
				}
				// Check bounding-box extent as well as shoelace area so self-intersecting
				// polygons (whose net signed area can cancel to 0) still classify interior
				// cells deterministically via even-odd ray casting, while strictly
				// collinear/degenerate polygons stay unsigned.
				if math.Abs(area2) > 1e-9 || ((maxX-minX) > 1e-6 && (maxY-minY) > 1e-6 && !allCollinear(verts)) {
					polys = append(polys, closedPoly64{
						verts: verts,
						minX:  minX,
						maxX:  maxX,
						minY:  minY,
						maxY:  maxY,
					})
				}
			}
		}

		for _, seg := range occ.Segments {
			if sg, ok := makeSeg64(float64(seg.A.X), float64(seg.A.Y), float64(seg.B.X), float64(seg.B.Y), CullDisabled); ok {
				segs = append(segs, sg)
			}
		}
	}

	distGrid := make([]float32, w*h)
	rgba := image.NewRGBA(image.Rect(0, 0, w, h))

	cellW := bw / float64(w)
	cellH := bh / float64(h)
	invMaxDist := 1.0 / maxDist64

	if len(segs) == 0 {
		for iy := range h {
			rowOff := iy * rgba.Stride
			gRow := iy * w
			for ix := range w {
				distGrid[gRow+ix] = maxDist
				off := rowOff + ix*4
				rgba.Pix[off+0] = 255
				rgba.Pix[off+1] = 255
				rgba.Pix[off+2] = 255
				rgba.Pix[off+3] = 255
			}
		}
	} else {
		// Precompute segment vectors and inverse squared lengths to avoid
		// repeated division in the inner loop.
		type sdfSeg struct {
			ax, ay, vx, vy, invLenSq float64
			minX, maxX, minY, maxY   float64
		}
		preSegs := make([]sdfSeg, len(segs))
		for i, sg := range segs {
			vx, vy := sg.bx-sg.ax, sg.by-sg.ay
			preSegs[i] = sdfSeg{
				ax:       sg.ax,
				ay:       sg.ay,
				vx:       vx,
				vy:       vy,
				invLenSq: 1.0 / (vx*vx + vy*vy),
				minX:     sg.minX,
				maxX:     sg.maxX,
				minY:     sg.minY,
				maxY:     sg.maxY,
			}
		}

		for iy := range h {
			wy := by + (float64(iy)+0.5)*cellH
			rowOff := iy * rgba.Stride
			gRow := iy * w
			for ix := range w {
				wx := bx + (float64(ix)+0.5)*cellW
				minDistSq := math.Inf(1)
				for i := range preSegs {
					sg := &preSegs[i]
					// Fast AABB lower-bound rejection before exact projection.
					var bdx, bdy float64
					if wx < sg.minX {
						bdx = sg.minX - wx
					} else if wx > sg.maxX {
						bdx = wx - sg.maxX
					}
					if wy < sg.minY {
						bdy = sg.minY - wy
					} else if wy > sg.maxY {
						bdy = wy - sg.maxY
					}
					if bdx*bdx+bdy*bdy >= minDistSq {
						continue
					}
					t := ((wx-sg.ax)*sg.vx + (wy-sg.ay)*sg.vy) * sg.invLenSq
					if t < 0 {
						t = 0
					} else if t > 1 {
						t = 1
					}
					dx := wx - (sg.ax + t*sg.vx)
					dy := wy - (sg.ay + t*sg.vy)
					dSq := dx*dx + dy*dy
					if dSq < minDistSq {
						minDistSq = dSq
					}
				}

				d := math.Sqrt(minDistSq)
				for i := range polys {
					if polys[i].contains(wx, wy) {
						d = -d
						break
					}
				}
				distGrid[gRow+ix] = float32(d)

				norm := clamp01(0.5 + 0.5*(d*invMaxDist))
				v16 := uint16(math.Round(norm * 65535.0))
				off := rowOff + ix*4
				rgba.Pix[off+0] = uint8(v16 >> 8)
				rgba.Pix[off+1] = uint8(v16 & 0xff)
				rgba.Pix[off+2] = uint8(u8(norm))
				rgba.Pix[off+3] = 255
			}
		}
	}

	ver := nextSDFVersion.Add(1)
	return &OccluderSDF{
		bounds:  bounds,
		width:   w,
		height:  h,
		maxDist: maxDist,
		dist:    distGrid,
		img: core.ImageSource{
			Pixels:  rgba,
			Version: ver,
			Frozen:  true,
			Size:    core.Size{Width: core.Points(w), Height: core.Points(h)},
		},
	}
}

func allCollinear(verts [][2]float64) bool {
	if len(verts) < 3 {
		return true
	}
	x0, y0 := verts[0][0], verts[0][1]
	// Find first vertex distinct from verts[0].
	k := 1
	for k < len(verts) && (verts[k][0]-x0)*(verts[k][0]-x0)+(verts[k][1]-y0)*(verts[k][1]-y0) < 1e-18 {
		k++
	}
	if k >= len(verts)-1 {
		return true
	}
	dx, dy := verts[k][0]-x0, verts[k][1]-y0
	scale := math.Hypot(dx, dy)
	for i := k + 1; i < len(verts); i++ {
		cross := math.Abs((verts[i][0]-x0)*dy - (verts[i][1]-y0)*dx)
		if cross > 1e-6*scale {
			return false
		}
	}
	return true
}

// ImageSource returns the encoded 2D signed distance texture as a
// premultiplied-safe core.ImageSource (A=255) ready for custom shaders.
// Returns an empty ImageSource when sdf is nil.
func (sdf *OccluderSDF) ImageSource() core.ImageSource {
	if sdf == nil {
		return core.ImageSource{}
	}
	return sdf.img
}

// Bounds returns the world-space rectangle covered by sdf.
func (sdf *OccluderSDF) Bounds() core.Bounds {
	if sdf == nil {
		return core.Bounds{}
	}
	return sdf.bounds
}

// Width returns the SDF texture width in texels.
func (sdf *OccluderSDF) Width() int {
	if sdf == nil {
		return 0
	}
	return sdf.width
}

// Height returns the SDF texture height in texels.
func (sdf *OccluderSDF) Height() int {
	if sdf == nil {
		return 0
	}
	return sdf.height
}

// MaxDist returns the world-space normalization distance used when encoding
// ImageSource (signedDist = (norm16*2 - 1) * MaxDist).
func (sdf *OccluderSDF) MaxDist() float32 {
	if sdf == nil {
		return 0
	}
	return sdf.maxDist
}

// SampleSDF returns the bilinearly interpolated signed distance in world points
// at (x, y). Points inside closed occluders are negative, edges are near zero,
// and exterior points are positive. Queries outside Bounds clamp to the nearest
// boundary texel and add Euclidean distance to Bounds when the boundary value
// is non-negative. Returns 0 for nil sdf or non-finite coordinates.
func (sdf *OccluderSDF) SampleSDF(x, y float32) float32 {
	if sdf == nil || sdf.width <= 0 || sdf.height <= 0 || len(sdf.dist) != sdf.width*sdf.height {
		return 0
	}
	if !isFinite32(x) || !isFinite32(y) {
		return 0
	}
	bx := float64(sdf.bounds.Origin.X)
	by := float64(sdf.bounds.Origin.Y)
	bw := float64(sdf.bounds.Size.Width)
	bh := float64(sdf.bounds.Size.Height)
	qx, qy := float64(x), float64(y)

	// Measure exterior distance if query lies outside bounds.
	var outDX, outDY float64
	cx, cy := qx, qy
	if cx < bx {
		outDX = bx - cx
		cx = bx
	} else if cx > bx+bw {
		outDX = cx - (bx + bw)
		cx = bx + bw
	}
	if cy < by {
		outDY = by - cy
		cy = by
	} else if cy > by+bh {
		outDY = cy - (by + bh)
		cy = by + bh
	}

	fx := (cx-bx)/bw*float64(sdf.width) - 0.5
	fy := (cy-by)/bh*float64(sdf.height) - 0.5

	if fx < 0 {
		fx = 0
	} else if fx > float64(sdf.width-1) {
		fx = float64(sdf.width - 1)
	}
	if fy < 0 {
		fy = 0
	} else if fy > float64(sdf.height-1) {
		fy = float64(sdf.height - 1)
	}

	x0 := int(math.Floor(fx))
	y0 := int(math.Floor(fy))
	x1 := min(x0+1, sdf.width-1)
	y1 := min(y0+1, sdf.height-1)
	tx := fx - float64(x0)
	ty := fy - float64(y0)

	w := sdf.width
	d00 := float64(sdf.dist[y0*w+x0])
	d10 := float64(sdf.dist[y0*w+x1])
	d01 := float64(sdf.dist[y1*w+x0])
	d11 := float64(sdf.dist[y1*w+x1])

	top := d00 + (d10-d00)*tx
	bot := d01 + (d11-d01)*tx
	val := top + (bot-top)*ty

	if (outDX > 0 || outDY > 0) && val >= 0 {
		val += math.Hypot(outDX, outDY)
	}
	return float32(val)
}
