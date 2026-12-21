// Package spriteframes is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package spriteframes turns a run of raster frames from a renderer, a video model or a capture into atlas-ready frames: chroma key with despill, loop seam selection, a shared anchor and nearest-neighbor scaling. Every function is pure and deterministic and returns new images, leaving its input untouched.
package spriteframes

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
)

// KeyOptions controls ChromaKey.
type KeyOptions struct {
	// Color is the background colour to remove; its alpha is ignored.
	Color color.NRGBA
	// Tolerance is the RGB Euclidean distance from Color at or below which a pixel becomes fully transparent. It is also how far the screen may stray from Color, so it bounds how far an edge pixel may miss the blend between its interior colour and Color and still be unmixed.
	Tolerance uint8
	// Softness is the width of the linear alpha ramp above Tolerance, so pixels between Tolerance and Tolerance+Softness keep part of their alpha.
	Softness uint8
	// Despill is the strength, from 0 (off) to 1, with which the key colour is removed from edge pixels (see EdgeWidth). An edge pixel that lies on the blend between its interior colour and Color, with the key's dominant channel above the interior colour's, is unmixed: it takes the interior colour and loses alpha by the key's share. Any other edge pixel whose largest channel is the key's has that channel pulled down to the mean of the other two.
	Despill float64
	// EdgeWidth is how many pixels deep into the opaque subject, from a removed or partly transparent pixel, Despill reaches (2 when 0); partly transparent pixels are always edge pixels. Opaque pixels deeper than that are interior, and an edge pixel's interior colour is that of the nearest interior pixel at most 2*EdgeWidth+1 steps away through edge pixels.
	EdgeWidth int
}

// defaultEdgeWidth is the EdgeWidth used when it is 0: an anti-aliased edge is usually two pixels deep.
const defaultEdgeWidth = 2

// unmixSlack is added to Tolerance as the RGB distance by which an edge pixel may miss the blend between its interior colour and the key and still be unmixed; it absorbs 8-bit rounding in the source.
const unmixSlack = 8

// ChromaKey returns copies of frames with the key colour made transparent. Each pixel is keyed on its own, so key-coloured holes enclosed by the subject (between an arm and the body, say) are cleared as well as the background around it. Fully transparent pixels come out as transparent black, so filtering or mipmapping the frames never picks up the key colour.
func ChromaKey(frames []*image.NRGBA, opts KeyOptions) ([]*image.NRGBA, error) {
	if err := checkFrames(frames); err != nil {
		return nil, err
	}
	if math.IsNaN(opts.Despill) || opts.Despill < 0 || opts.Despill > 1 {
		return nil, fmt.Errorf("spriteframes: despill %v must be between 0 and 1", opts.Despill)
	}
	if opts.EdgeWidth < 0 {
		return nil, fmt.Errorf("spriteframes: edge width %d must not be negative", opts.EdgeWidth)
	}
	width := opts.EdgeWidth
	if width == 0 {
		width = defaultEdgeWidth
	}
	out := make([]*image.NRGBA, len(frames))
	for fi, src := range frames {
		b := src.Bounds()
		dst := image.NewNRGBA(b)
		cut, soft := float64(opts.Tolerance), float64(opts.Softness)
		for y := b.Min.Y; y < b.Max.Y; y++ {
			for x := b.Min.X; x < b.Max.X; x++ {
				p := src.NRGBAAt(x, y)
				d := colorDistance(p, opts.Color)
				switch {
				case d <= cut:
					p.A = 0
				case d < cut+soft:
					p.A = uint8(math.Round(float64(p.A) * (d - cut) / soft))
				}
				if p.A == 0 {
					p = color.NRGBA{}
				}
				dst.SetNRGBA(x, y, p)
			}
		}
		if opts.Despill > 0 {
			despill(dst, src, opts, width)
		}
		out[fi] = dst
	}
	return out, nil
}

// despill removes the key colour from dst's edge pixels, judged from the alpha ChromaKey just computed; src supplies each pixel's alpha before keying. Only edge pixels change and their interior references never do, so the result does not depend on the order pixels are visited in.
func despill(dst, src *image.NRGBA, opts KeyOptions, width int) {
	b := dst.Bounds()
	w, h := b.Dx(), b.Dy()
	n := w * h
	band := int32(min(width, w+h))
	alpha := func(i int) uint8 { return dst.Pix[i*4+3] }
	neighbors := func(i int) (out [4]int) {
		out = [4]int{-1, -1, -1, -1}
		x, y := i%w, i/w
		if x > 0 {
			out[0] = i - 1
		}
		if x < w-1 {
			out[1] = i + 1
		}
		if y > 0 {
			out[2] = i - w
		}
		if y < h-1 {
			out[3] = i + w
		}
		return out
	}

	// depth is each pixel's 4-neighbour distance from a pixel that is not fully opaque, counted up to band; deeper pixels stay at -1.
	depth := make([]int32, n)
	queue := make([]int, 0, n)
	for i := range n {
		depth[i] = -1
		if alpha(i) < 255 {
			depth[i] = 0
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		i := queue[head]
		if depth[i] == band {
			continue
		}
		for _, j := range neighbors(i) {
			if j >= 0 && depth[j] < 0 {
				depth[j] = depth[i] + 1
				queue = append(queue, j)
			}
		}
	}
	edge := func(i int) bool { return alpha(i) > 0 && depth[i] >= 0 }

	// ref is, for each edge pixel, the nearest interior pixel reached through edge pixels within reach steps, or -1.
	reach := 2*band + 1
	ref := make([]int, n)
	steps := make([]int32, n)
	queue = queue[:0]
	for i := range n {
		ref[i] = -1
		if alpha(i) == 255 && depth[i] < 0 {
			ref[i] = i
			queue = append(queue, i)
		}
	}
	for head := 0; head < len(queue); head++ {
		i := queue[head]
		if steps[i] == reach {
			continue
		}
		for _, j := range neighbors(i) {
			if j >= 0 && ref[j] < 0 && edge(j) {
				ref[j], steps[j] = ref[i], steps[i]+1
				queue = append(queue, j)
			}
		}
	}

	k := dominantChannel(opts.Color)
	key := [3]float64{float64(opts.Color.R), float64(opts.Color.G), float64(opts.Color.B)}
	miss := float64(opts.Tolerance) + unmixSlack
	s := opts.Despill
	for i := range n {
		if !edge(i) {
			continue
		}
		px := dst.Pix[i*4 : i*4+4 : i*4+4]
		p := [3]float64{float64(px[0]), float64(px[1]), float64(px[2])}
		if r := ref[i]; r >= 0 {
			q := [3]float64{float64(dst.Pix[r*4]), float64(dst.Pix[r*4+1]), float64(dst.Pix[r*4+2])}
			if cover, ok := unmix(p, q, key, k, miss); ok {
				srcA := float64(src.NRGBAAt(b.Min.X+i%w, b.Min.Y+i/w).A)
				a := float64(px[3])
				a += s * (min(a, cover*srcA) - a)
				if px[3] = uint8(math.Round(a)); px[3] == 0 {
					px[0], px[1], px[2] = 0, 0, 0
					continue
				}
				for c := range 3 {
					px[c] = uint8(math.Round(p[c] + s*(q[c]-p[c])))
				}
				continue
			}
		}
		o1, o2 := p[(k+1)%3], p[(k+2)%3]
		if p[k] > max(o1, o2) {
			px[k] = uint8(math.Round(p[k] - s*(p[k]-(o1+o2)/2)))
		}
	}
}

// unmix reads p as a blend of the interior colour q and key and returns q's share of it. It refuses a p that is not greener (in the key's dominant channel k) than q, so a darker shade or an outline is never taken for spill, and one that lies farther than miss from the blend line.
func unmix(p, q, key [3]float64, k int, miss float64) (cover float64, ok bool) {
	if p[k] <= q[k] {
		return 0, false
	}
	var v, pk [3]float64
	var vv, dot float64
	for c := range 3 {
		v[c], pk[c] = q[c]-key[c], p[c]-key[c]
		vv += v[c] * v[c]
		dot += pk[c] * v[c]
	}
	if vv < 1 {
		return 0, false
	}
	cover = min(max(dot/vv, 0), 1)
	if cover == 1 {
		return 0, false
	}
	var off float64
	for c := range 3 {
		e := pk[c] - cover*v[c]
		off += e * e
	}
	if math.Sqrt(off) > miss {
		return 0, false
	}
	return cover, true
}

// dominantChannel is the index (0 red, 1 green, 2 blue) of c's largest channel, the first on a tie.
func dominantChannel(c color.NRGBA) int {
	k, v := 0, c.R
	if c.G > v {
		k, v = 1, c.G
	}
	if c.B > v {
		k = 2
	}
	return k
}

func colorDistance(a, b color.NRGBA) float64 {
	dr, dg, db := float64(a.R)-float64(b.R), float64(a.G)-float64(b.G), float64(a.B)-float64(b.B)
	return math.Sqrt(dr*dr + dg*dg + db*db)
}

// SeamOptions bounds the loop LoopSeam picks.
type SeamOptions struct {
	// MinFrames is the fewest frames the loop keeps (2 when below 2).
	MinFrames int
	// MaxFrames is the most frames the loop keeps (no limit when 0).
	MaxFrames int
}

// seamThumb is the largest side, in pixels, of the luminance thumbnails LoopSeam compares, so the choice follows the motion rather than per-pixel noise.
const seamThumb = 96

// LoopSeam finds the start and end frames that are most alike, so playing frames[start:end] in a loop jumps from end-1 back to start as smoothly as the source moved from end-1 to end. It compares the frames as alpha-weighted luminance thumbnails at most 96 pixels on a side. The end frame itself is dropped, which removes a final frame that duplicates the first. Ties keep the longer loop, then the earlier start. All frames must be the same size.
func LoopSeam(frames []*image.NRGBA, opts SeamOptions) (start, end int, loop []*image.NRGBA, err error) {
	if err := checkFrames(frames); err != nil {
		return 0, 0, nil, err
	}
	minLen := max(opts.MinFrames, 2)
	if opts.MaxFrames < 0 {
		return 0, 0, nil, fmt.Errorf("spriteframes: max frames %d must not be negative", opts.MaxFrames)
	}
	if opts.MaxFrames > 0 && opts.MaxFrames < minLen {
		return 0, 0, nil, fmt.Errorf("spriteframes: max frames %d is below min frames %d", opts.MaxFrames, minLen)
	}
	if len(frames) <= minLen {
		return 0, 0, nil, fmt.Errorf("spriteframes: a loop of at least %d frames needs at least %d frames, got %d", minLen, minLen+1, len(frames))
	}
	size := frames[0].Bounds().Size()
	thumbs := make([][]float64, len(frames))
	for i, f := range frames {
		if f.Bounds().Size() != size {
			return 0, 0, nil, fmt.Errorf("spriteframes: frame %d is %v, frame 0 is %v", i, f.Bounds().Size(), size)
		}
		thumbs[i] = lumaThumb(f)
	}
	best := math.Inf(1)
	for i := range frames {
		for j := i + minLen; j < len(frames); j++ {
			if opts.MaxFrames > 0 && j-i > opts.MaxFrames {
				break
			}
			d := thumbDistance(thumbs[i], thumbs[j])
			if d < best || (d == best && j-i > end-start) {
				best, start, end = d, i, j
			}
		}
	}
	loop = append([]*image.NRGBA(nil), frames[start:end]...)
	return start, end, loop, nil
}

// lumaThumb averages f's alpha-weighted Rec. 601 luminance over a grid at most seamThumb cells on a side.
func lumaThumb(f *image.NRGBA) []float64 {
	b := f.Bounds()
	w, h := min(b.Dx(), seamThumb), min(b.Dy(), seamThumb)
	sum := make([]float64, w*h)
	n := make([]float64, w*h)
	for y := b.Min.Y; y < b.Max.Y; y++ {
		cy := (y - b.Min.Y) * h / b.Dy()
		for x := b.Min.X; x < b.Max.X; x++ {
			cx := (x - b.Min.X) * w / b.Dx()
			p := f.NRGBAAt(x, y)
			l := (0.299*float64(p.R) + 0.587*float64(p.G) + 0.114*float64(p.B)) * float64(p.A) / 255
			sum[cy*w+cx] += l
			n[cy*w+cx]++
		}
	}
	for i := range sum {
		sum[i] /= n[i]
	}
	return sum
}

func thumbDistance(a, b []float64) float64 {
	var d float64
	for i := range a {
		d += math.Abs(a[i] - b[i])
	}
	return d
}

// AnchorMode is where Anchor places each frame's subject in the shared cell.
type AnchorMode string

const (
	// AnchorBottomCenter puts the bottom edge of each subject on the cell's bottom edge, centered horizontally: feet stay planted.
	AnchorBottomCenter AnchorMode = "bottom-center"
	// AnchorCenter centers each subject in the cell.
	AnchorCenter AnchorMode = "center"
)

// Anchor crops each frame to its non-transparent bounding box and places it in a cell as large as the largest box, at the same anchor in every frame, so a subject that drifts inside its canvas stays put. The cell's pivot is (0.5, 1) for AnchorBottomCenter and (0.5, 0.5) for AnchorCenter. A fully transparent frame is refused.
func Anchor(frames []*image.NRGBA, mode AnchorMode) ([]*image.NRGBA, error) {
	if mode != AnchorBottomCenter && mode != AnchorCenter {
		return nil, fmt.Errorf("spriteframes: unsupported anchor %q (want %q or %q)", mode, AnchorBottomCenter, AnchorCenter)
	}
	if err := checkFrames(frames); err != nil {
		return nil, err
	}
	boxes := make([]image.Rectangle, len(frames))
	cellW, cellH := 0, 0
	for i, f := range frames {
		r := alphaBounds(f)
		if r.Empty() {
			return nil, fmt.Errorf("spriteframes: frame %d is fully transparent", i)
		}
		boxes[i] = r
		cellW, cellH = max(cellW, r.Dx()), max(cellH, r.Dy())
	}
	out := make([]*image.NRGBA, len(frames))
	for i, f := range frames {
		dst := image.NewNRGBA(image.Rect(0, 0, cellW, cellH))
		r := boxes[i]
		dx := (cellW - r.Dx()) / 2
		dy := cellH - r.Dy()
		if mode == AnchorCenter {
			dy /= 2
		}
		for y := r.Min.Y; y < r.Max.Y; y++ {
			for x := r.Min.X; x < r.Max.X; x++ {
				dst.SetNRGBA(x-r.Min.X+dx, y-r.Min.Y+dy, f.NRGBAAt(x, y))
			}
		}
		out[i] = dst
	}
	return out, nil
}

// alphaBounds is the smallest rectangle holding every pixel of img with nonzero alpha, empty when there is none.
func alphaBounds(img *image.NRGBA) image.Rectangle {
	var r image.Rectangle
	b := img.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if img.NRGBAAt(x, y).A != 0 {
				r = r.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	return r
}

// ResizeNearest scales each frame to width by height with nearest-neighbor sampling, which keeps hard pixel edges when reducing a render to a pixel-art grid.
func ResizeNearest(frames []*image.NRGBA, width, height int) ([]*image.NRGBA, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("spriteframes: output size %dx%d must be positive", width, height)
	}
	if err := checkFrames(frames); err != nil {
		return nil, err
	}
	out := make([]*image.NRGBA, len(frames))
	for i, src := range frames {
		dst := image.NewNRGBA(image.Rect(0, 0, width, height))
		b := src.Bounds()
		for y := range height {
			sy := b.Min.Y + y*b.Dy()/height
			for x := range width {
				dst.SetNRGBA(x, y, src.NRGBAAt(b.Min.X+x*b.Dx()/width, sy))
			}
		}
		out[i] = dst
	}
	return out, nil
}

func checkFrames(frames []*image.NRGBA) error {
	if len(frames) == 0 {
		return errors.New("spriteframes: no frames")
	}
	for i, f := range frames {
		if f == nil {
			return fmt.Errorf("spriteframes: frame %d is nil", i)
		}
		if f.Bounds().Empty() {
			return fmt.Errorf("spriteframes: frame %d is empty", i)
		}
	}
	return nil
}
