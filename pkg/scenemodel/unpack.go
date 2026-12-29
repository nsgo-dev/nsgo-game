package scenemodel

import (
	"image"
	"math"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// unpackWorkers is how many packed pictures unpackAhead holds decoded (and pre-mipped) at once.
const unpackWorkers = 3

var (
	unpackSRGBOnce        sync.Once
	unpackSRGBToLinearLUT [256]float64
	unpackLinearToSRGBThr [255]float64
	unpackLinearToSRGBCrs [4096]uint8
)

func ensureUnpackSRGBLUTs() {
	unpackSRGBOnce.Do(func() {
		for i := range 256 {
			s := float64(i) / 255.0
			if s <= 0.04045 {
				unpackSRGBToLinearLUT[i] = s / 12.92
			} else {
				unpackSRGBToLinearLUT[i] = math.Pow((s+0.055)/1.055, 2.4)
			}
		}
		for k := 1; k <= 255; k++ {
			s := (float64(k) - 0.5) / 255.0
			if s <= 0.04045 {
				unpackLinearToSRGBThr[k-1] = s / 12.92
			} else {
				unpackLinearToSRGBThr[k-1] = math.Pow((s+0.055)/1.055, 2.4)
			}
		}
		k := 0
		for b := range 4096 {
			v := float64(b) / 4096.0
			for k < 255 && v >= unpackLinearToSRGBThr[k] {
				k++
			}
			unpackLinearToSRGBCrs[b] = uint8(k)
		}
	})
}

// unpackSpec describes a packed texture and the upload parameters (color space,
// alpha-coverage cutoff, and optional dimension cap) that determine its mipmap chain.
type unpackSpec struct {
	tex      *Texture
	srgb     bool
	coverage float32
	maxDim   int
}

type unpackKey struct {
	tex      *Texture
	srgb     bool
	coverage uint32
}

func makeUnpackKey(t *Texture, srgb bool, coverage float32) unpackKey {
	return unpackKey{tex: t, srgb: srgb, coverage: math.Float32bits(coverage)}
}

type unpackResult struct {
	buf  render3d.PixelBuffer
	mips []render3d.PixelBuffer // populated when t.Mipmaps && coverage == 0 && mipLevels > 1
}

// unpackAhead decodes the packed pictures of a scene—and builds their CPU mipmap chains when mipmapped—in the background, a few ahead of the renderer that uploads them one after another, so the UI thread only writes texture bytes and never holds more than unpackWorkers decoded pictures at once.
type unpackAhead struct {
	mu    sync.Mutex
	jobs  map[unpackKey]*unpackJob
	slots chan struct{} // one for each picture that is being decoded/mipped or waits for its upload
	quit  chan struct{}
}

type unpackJob struct {
	done chan struct{} // nil until a worker starts it
	res  unpackResult
	err  error
}

// packedTextures lists the textures of drawables that unpackAhead can prepare, in the order in which a renderer uploads them.
func packedTextures(drawables []*Drawable) []unpackSpec {
	var out []unpackSpec
	seen := map[unpackKey]bool{}
	add := func(t *Texture, srgb bool, coverage float32) {
		if t == nil || t.Precision != render3d.TexturePrecision8 || (t.KTX2 != nil && len(t.KTX2.Bytes) > 0) {
			return
		}
		if _, ok := t.Image.(*render3d.EncodedImage); !ok {
			return
		}
		k := makeUnpackKey(t, srgb, coverage)
		if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, unpackSpec{tex: t, srgb: srgb, coverage: coverage, maxDim: max(t.MaxDimension, 0)})
	}
	visitMaterial := func(m *Material) {
		if m == nil {
			return
		}
		add(m.BaseColorTexture, true, baseColorCoverage(m))
		srgb := materialMapsSRGB(m)
		for i, t := range materialMaps(m) {
			add(t, srgb[i], 0)
		}
		add(transmissionTexture(m), false, 0)
		add(transThicknessTexture(m), false, 0)
		add(m.NormalTexture, false, 0)
		add(m.HeightTexture, false, 0)
		if m.HasOutline() {
			add(m.OutlineWidthSource.Texture, false, 0)
		}
	}
	for _, d := range drawables {
		if d == nil {
			continue
		}
		for i := range d.Parts {
			p := &d.Parts[i]
			visitMaterial(&p.Material)
			for li := range p.LODs {
				lv := &p.LODs[li]
				if lv.Material != nil {
					visitMaterial(lv.Material)
				}
				for x := range lv.Extra {
					if lv.Extra[x].Material != nil {
						visitMaterial(lv.Extra[x].Material)
					}
				}
			}
		}
	}
	return out
}

// newUnpackAhead starts to decode (and pre-mip) textures in their order. It returns nil, which take and stop accept, when there are none.
func newUnpackAhead(specs []unpackSpec) *unpackAhead {
	if len(specs) == 0 {
		return nil
	}
	u := &unpackAhead{
		jobs:  make(map[unpackKey]*unpackJob, len(specs)),
		slots: make(chan struct{}, unpackWorkers),
		quit:  make(chan struct{}),
	}
	// Snapshot each texture's MaxDimension on the caller goroutine before workers read it.
	snap := make([]unpackSpec, len(specs))
	for i, sp := range specs {
		if sp.maxDim <= 0 && sp.tex != nil {
			sp.maxDim = max(sp.tex.MaxDimension, 0)
		}
		snap[i] = sp
		u.jobs[makeUnpackKey(sp.tex, sp.srgb, sp.coverage)] = &unpackJob{}
	}
	go func() {
		for _, sp := range snap {
			select {
			case u.slots <- struct{}{}:
			case <-u.quit:
				return
			}
			k := makeUnpackKey(sp.tex, sp.srgb, sp.coverage)
			u.mu.Lock()
			job := u.jobs[k]
			if job != nil {
				job.done = make(chan struct{})
			}
			u.mu.Unlock()
			if job == nil { // the renderer needed it earlier and decoded it itself
				<-u.slots
				continue
			}
			go func(spec unpackSpec, j *unpackJob) {
				defer close(j.done)
				buf, err := render3d.PixelBufferFromImageRGBA8(spec.tex.Image)
				if err != nil {
					j.err = err
					return
				}
				if spec.maxDim > 0 {
					buf = downscaleRGBA8(buf, spec.maxDim, spec.srgb)
				}
				var mips []render3d.PixelBuffer
				if spec.tex.Mipmaps && spec.coverage == 0 {
					mips = buildRGBA8MipChain(buf, spec.srgb)
				}
				j.res = unpackResult{buf: buf, mips: mips}
			}(sp, job)
		}
	}()
	return u
}

// take hands over the decoded pixels (and precomputed mip chain, if built) of t and makes room for the next picture. ok is false when no worker has started t, which the caller then decodes itself: waiting could last forever, as all slots may hold pictures it uploads later.
func (u *unpackAhead) take(t *Texture, srgb bool, coverage float32) (res unpackResult, ok bool, err error) {
	if u == nil {
		return unpackResult{}, false, nil
	}
	k := makeUnpackKey(t, srgb, coverage)
	u.mu.Lock()
	job := u.jobs[k]
	delete(u.jobs, k)
	started := job != nil && job.done != nil
	u.mu.Unlock()
	if !started {
		return unpackResult{}, false, nil
	}
	<-job.done
	<-u.slots
	return job.res, true, job.err
}

// stop ends the decoding of pictures nobody took.
func (u *unpackAhead) stop() {
	if u != nil {
		close(u.quit)
	}
}

// buildRGBA8MipChain computes the full CPU mipmap chain for a tightly packed
// RGBA8 PixelBuffer, producing levels byte-identical to render3d.UploadTexturePixels
// (box-filtered in linear light when srgb is true, and linearly in RGBA otherwise).
// Returns nil when the image has only one mip level (1x1) or invalid dimensions.
func buildRGBA8MipChain(base render3d.PixelBuffer, srgb bool) []render3d.PixelBuffer {
	if base.Width <= 0 || base.Height <= 0 {
		return nil
	}
	mipLevels := gpu.MaxMipLevels(uint32(base.Width), uint32(base.Height))
	if mipLevels <= 1 {
		return nil
	}
	const bpp = 4
	w, h := base.Width, base.Height
	rowBytes := w * bpp
	stride := base.Stride
	if stride == 0 {
		stride = rowBytes
	}

	var lvl0Pixels []byte
	if stride == rowBytes {
		lvl0Pixels = base.Pixels[:rowBytes*h]
	} else {
		lvl0Pixels = make([]byte, rowBytes*h)
		for y := range h {
			copy(lvl0Pixels[y*rowBytes:(y+1)*rowBytes], base.Pixels[y*stride:y*stride+rowBytes])
		}
	}

	if srgb {
		ensureUnpackSRGBLUTs()
	}

	// Allocate a single contiguous backing buffer for mip levels 1..mipLevels-1.
	totalBytes := 0
	cw, ch := w, h
	for lvl := uint32(1); lvl < mipLevels; lvl++ {
		cw, ch = max(1, cw>>1), max(1, ch>>1)
		totalBytes += cw * ch * bpp
	}
	backing := make([]byte, totalBytes)

	levels := make([]render3d.PixelBuffer, mipLevels)
	levels[0] = render3d.PixelBuffer{
		Width:  w,
		Height: h,
		Stride: rowBytes,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: lvl0Pixels,
	}

	cur := lvl0Pixels
	curW, curH := w, h
	off := 0
	for lvl := uint32(1); lvl < mipLevels; lvl++ {
		nextW := max(1, curW>>1)
		nextH := max(1, curH>>1)
		nBytes := nextW * nextH * bpp
		dst := backing[off : off+nBytes]
		off += nBytes
		downsampleRGBA8BoxInto(dst, cur, curW, curH, nextW, nextH, srgb)
		levels[lvl] = render3d.PixelBuffer{
			Width:  nextW,
			Height: nextH,
			Stride: nextW * bpp,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: dst,
		}
		cur = dst
		curW, curH = nextW, nextH
	}
	return levels
}

// downsampleRGBA8BoxInto mirrors render3d's downsamplePixelsBoxInto for tightly
// packed RGBA8 (bpp=4) so precomputed mip levels match UploadTexturePixels byte-for-byte.
func downsampleRGBA8BoxInto(dst, src []byte, srcW, srcH, dstW, dstH int, srgb bool) {
	const bpp = 4
	srcRow := srcW * bpp
	dstRow := dstW * bpp

	// Fast path for even dimensions: exact 2x2 box average.
	if srcW == dstW*2 && srcH == dstH*2 {
		if srgb {
			lut := &unpackSRGBToLinearLUT
			for dy := range dstH {
				r0 := src[dy*2*srcRow : dy*2*srcRow+srcRow]
				r1 := src[(dy*2+1)*srcRow : (dy*2+1)*srcRow+srcRow]
				dr := dst[dy*dstRow : dy*dstRow+dstRow]
				_ = r0[srcRow-1]
				_ = r1[srcRow-1]
				_ = dr[dstRow-1]
				for dx := range dstW {
					sx := dx * 8
					p0 := r0[sx : sx+8]
					p1 := r1[sx : sx+8]
					_ = p0[7]
					_ = p1[7]
					out := dr[dx*4 : dx*4+4]
					_ = out[3]
					out[0] = unpackLinearToSRGBByteFast((lut[p0[0]] + lut[p0[4]] + lut[p1[0]] + lut[p1[4]]) * 0.25)
					out[1] = unpackLinearToSRGBByteFast((lut[p0[1]] + lut[p0[5]] + lut[p1[1]] + lut[p1[5]]) * 0.25)
					out[2] = unpackLinearToSRGBByteFast((lut[p0[2]] + lut[p0[6]] + lut[p1[2]] + lut[p1[6]]) * 0.25)
					out[3] = byte((int(p0[3]) + int(p0[7]) + int(p1[3]) + int(p1[7]) + 2) >> 2)
				}
			}
			return
		}
		for dy := range dstH {
			r0 := src[dy*2*srcRow : dy*2*srcRow+srcRow]
			r1 := src[(dy*2+1)*srcRow : (dy*2+1)*srcRow+srcRow]
			dr := dst[dy*dstRow : dy*dstRow+dstRow]
			_ = r0[srcRow-1]
			_ = r1[srcRow-1]
			_ = dr[dstRow-1]
			for dx := range dstW {
				sx := dx * 8
				p0 := r0[sx : sx+8]
				p1 := r1[sx : sx+8]
				_ = p0[7]
				_ = p1[7]
				out := dr[dx*4 : dx*4+4]
				_ = out[3]
				out[0] = byte((int(p0[0]) + int(p0[4]) + int(p1[0]) + int(p1[4]) + 2) >> 2)
				out[1] = byte((int(p0[1]) + int(p0[5]) + int(p1[1]) + int(p1[5]) + 2) >> 2)
				out[2] = byte((int(p0[2]) + int(p0[6]) + int(p1[2]) + int(p1[6]) + 2) >> 2)
				out[3] = byte((int(p0[3]) + int(p0[7]) + int(p1[3]) + int(p1[7]) + 2) >> 2)
			}
		}
		return
	}

	// General area-weighted box filter for odd or 1-texel-tall/wide dimensions.
	scaleX := float64(srcW) / float64(dstW)
	scaleY := float64(srcH) / float64(dstH)
	for dy := range dstH {
		sy0 := float64(dy) * scaleY
		sy1 := float64(dy+1) * scaleY
		iy0 := int(math.Floor(sy0))
		iy1 := min(srcH-1, int(math.Ceil(sy1))-1)
		for dx := range dstW {
			sx0 := float64(dx) * scaleX
			sx1 := float64(dx+1) * scaleX
			ix0 := int(math.Floor(sx0))
			ix1 := min(srcW-1, int(math.Ceil(sx1))-1)

			var sum [4]float64
			var sumW float64
			for sy := iy0; sy <= iy1; sy++ {
				wy := min(float64(sy+1), sy1) - max(float64(sy), sy0)
				if wy <= 0 {
					continue
				}
				rOff := sy * srcRow
				for sx := ix0; sx <= ix1; sx++ {
					wx := min(float64(sx+1), sx1) - max(float64(sx), sx0)
					if wx <= 0 {
						continue
					}
					w := wx * wy
					off := rOff + sx*bpp
					if srgb {
						sum[0] += unpackSRGBToLinearLUT[src[off+0]] * w
						sum[1] += unpackSRGBToLinearLUT[src[off+1]] * w
						sum[2] += unpackSRGBToLinearLUT[src[off+2]] * w
						sum[3] += float64(src[off+3]) * w
					} else {
						sum[0] += float64(src[off+0]) * w
						sum[1] += float64(src[off+1]) * w
						sum[2] += float64(src[off+2]) * w
						sum[3] += float64(src[off+3]) * w
					}
					sumW += w
				}
			}
			if sumW <= 0 {
				continue
			}
			invW := 1.0 / sumW
			out := dy*dstRow + dx*bpp
			if srgb {
				dst[out+0] = unpackLinearToSRGBByteFast(sum[0] * invW)
				dst[out+1] = unpackLinearToSRGBByteFast(sum[1] * invW)
				dst[out+2] = unpackLinearToSRGBByteFast(sum[2] * invW)
				dst[out+3] = unpackClampByte(int(math.Round(sum[3] * invW)))
			} else {
				dst[out+0] = unpackClampByte(int(math.Round(sum[0] * invW)))
				dst[out+1] = unpackClampByte(int(math.Round(sum[1] * invW)))
				dst[out+2] = unpackClampByte(int(math.Round(sum[2] * invW)))
				dst[out+3] = unpackClampByte(int(math.Round(sum[3] * invW)))
			}
		}
	}
}

func unpackLinearToSRGBByteFast(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	b := int(v * 4096.0)
	if b > 4095 {
		b = 4095
	}
	// Bucket width 1/4096 (0.000244) < minimum gap between consecutive sRGB thresholds (~0.000304),
	// so every value resolves to either k or k+1 with at most one comparison.
	k := unpackLinearToSRGBCrs[b]
	if k < 255 && v >= unpackLinearToSRGBThr[k] {
		return k + 1
	}
	return k
}

func unpackClampByte(v int) uint8 {
	if v < 0 {
		return 0
	}
	if v > 255 {
		return 255
	}
	return uint8(v)
}

// downscaledDimensions returns the aspect-preserving target dimensions capped
// so neither width nor height exceeds maxDim, and reports whether scaling is needed.
func downscaledDimensions(w, h, maxDim int) (dstW, dstH int, scaled bool) {
	if maxDim <= 0 || w <= 0 || h <= 0 || (w <= maxDim && h <= maxDim) {
		return w, h, false
	}
	if w >= h {
		dstW = maxDim
		dstH = max(1, int(math.Round(float64(h)*float64(maxDim)/float64(w))))
		return dstW, dstH, true
	}
	dstH = maxDim
	dstW = max(1, int(math.Round(float64(w)*float64(maxDim)/float64(h))))
	return dstW, dstH, true
}

// downscaleRGBA8 resamples a tightly packed or strided RGBA8 PixelBuffer down
// so neither dimension exceeds maxDim, preserving aspect ratio. When srgb is
// true, RGB channels are filtered in linear light and alpha linearly.
func downscaleRGBA8(buf render3d.PixelBuffer, maxDim int, srgb bool) render3d.PixelBuffer {
	dstW, dstH, scaled := downscaledDimensions(buf.Width, buf.Height, maxDim)
	if !scaled {
		return buf
	}
	const bpp = 4
	curW, curH := buf.Width, buf.Height
	rowBytes := curW * bpp
	stride := buf.Stride
	if stride == 0 {
		stride = rowBytes
	}
	var cur []byte
	if stride == rowBytes {
		cur = buf.Pixels[:rowBytes*curH]
	} else {
		cur = make([]byte, rowBytes*curH)
		for y := range curH {
			copy(cur[y*rowBytes:(y+1)*rowBytes], buf.Pixels[y*stride:y*stride+rowBytes])
		}
	}
	if srgb {
		ensureUnpackSRGBLUTs()
	}
	// Chain fast 2x2 halvings while both dimensions are at least 2x the target.
	for curW >= dstW*2 && curH >= dstH*2 {
		nextW := max(dstW, curW>>1)
		nextH := max(dstH, curH>>1)
		next := make([]byte, nextW*nextH*bpp)
		downsampleRGBA8BoxInto(next, cur, curW, curH, nextW, nextH, srgb)
		cur, curW, curH = next, nextW, nextH
	}
	if curW != dstW || curH != dstH {
		next := make([]byte, dstW*dstH*bpp)
		downsampleRGBA8BoxInto(next, cur, curW, curH, dstW, dstH, srgb)
		cur, curW, curH = next, dstW, dstH
	}
	return render3d.PixelBuffer{
		Width:  curW,
		Height: curH,
		Stride: curW * bpp,
		Format: gpu.FormatRGBA8Unorm,
		Pixels: cur,
	}
}

// textureNeedsUploadDownscale reports whether t has an active 8-bit
// MaxDimension cap that actually downscales t.Image at upload time.
// FloatImage (OpenEXR), DroppedImage, non-8-bit Precision textures, and images
// already within MaxDimension return false so they take the pooled UploadTexture path.
func textureNeedsUploadDownscale(t *Texture) bool {
	if t == nil || t.MaxDimension <= 0 || t.Precision != render3d.TexturePrecision8 || t.Image == nil {
		return false
	}
	switch t.Image.(type) {
	case *render3d.FloatImage, *render3d.DroppedImage:
		return false
	}
	b := t.Image.Bounds()
	_, _, scaled := downscaledDimensions(b.Dx(), b.Dy(), t.MaxDimension)
	return scaled
}

// downscaleImage downscales img to at most maxDim on its longest edge when
// needed, returning the resampled *image.NRGBA and true. Float/HDR, encoded,
// and dropped images are returned unchanged.
func downscaleImage(img image.Image, maxDim int, srgb bool) (image.Image, bool) {
	if img == nil || maxDim <= 0 {
		return img, false
	}
	switch img.(type) {
	case *render3d.FloatImage, *render3d.EncodedImage, *render3d.DroppedImage:
		return img, false
	}
	b := img.Bounds()
	if _, _, scaled := downscaledDimensions(b.Dx(), b.Dy(), maxDim); !scaled {
		return img, false
	}
	pb, err := render3d.PixelBufferFromImageRGBA8(img)
	if err != nil {
		return img, false
	}
	out := downscaleRGBA8(pb, maxDim, srgb)
	return &image.NRGBA{
		Pix:    out.Pixels,
		Stride: out.Stride,
		Rect:   image.Rect(0, 0, out.Width, out.Height),
	}, true
}
