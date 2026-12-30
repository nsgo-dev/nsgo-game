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

const maxPooledUnpackBytes = 16 << 20 // covers up to 2048x2048 RGBA8 transient decode/downscale buffers

var unpackScratchLimits = [...]int{
	64 << 10,
	256 << 10,
	1 << 20,
	4 << 20,
	16 << 20,
}

var unpackScratchPools [len(unpackScratchLimits)]sync.Pool

func unpackScratchBucket(n int) int {
	for i, lim := range unpackScratchLimits {
		if n <= lim {
			return i
		}
	}
	return -1
}

func acquireUnpackScratch(need int) (*[]byte, []byte) {
	b := unpackScratchBucket(need)
	if b < 0 {
		return nil, make([]byte, need)
	}
	if v := unpackScratchPools[b].Get(); v != nil {
		bp := v.(*[]byte)
		buf := *bp
		if cap(buf) >= need {
			buf = buf[:need]
			*bp = buf
			return bp, buf
		}
	}
	buf := make([]byte, need, unpackScratchLimits[b])
	bp := new([]byte)
	*bp = buf
	return bp, buf
}

func releaseUnpackScratch(bp *[]byte) {
	if bp == nil {
		return
	}
	c := cap(*bp)
	b := unpackScratchBucket(c)
	if b < 0 || c > maxPooledUnpackBytes {
		return
	}
	*bp = (*bp)[:0]
	unpackScratchPools[b].Put(bp)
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
				buf, err := decodeRGBA8MaybeDownscale(spec.tex.Image, spec.maxDim, spec.srgb)
				if err != nil {
					j.err = err
					return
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
		render3d.DownsampleRGBA8BoxInto(dst, cur, curW, curH, nextW, nextH, srgb)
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

// decodeRGBA8MaybeDownscale converts img to tightly packed RGBA8 and, when
// maxDim > 0 requires downscaling, decodes into a pooled transient staging
// buffer before resampling so oversized source pixels are not left as heap garbage.
func decodeRGBA8MaybeDownscale(img image.Image, maxDim int, srgb bool) (render3d.PixelBuffer, error) {
	if img != nil && maxDim > 0 {
		b := img.Bounds()
		if w, h := b.Dx(), b.Dy(); w > 0 && h > 0 {
			if dstW, dstH, scaled := downscaledDimensions(w, h, maxDim); scaled {
				if enc, ok := img.(*render3d.EncodedImage); ok {
					dec, err := enc.Decode()
					if err != nil {
						return render3d.PixelBuffer{}, err
					}
					img = dec
					b = img.Bounds()
					w, h = b.Dx(), b.Dy()
					if w <= 0 || h <= 0 {
						return render3d.PixelBufferFromImageRGBA8(img)
					}
					dstW, dstH, scaled = downscaledDimensions(w, h, maxDim)
					if !scaled {
						return render3d.PixelBufferFromImageRGBA8(img)
					}
				}
				// Fast path 1: tightly packed *image.NRGBA can be read directly by
				// downscaleRGBA8 without copying into a full-res staging buffer.
				if nrgba, ok := img.(*image.NRGBA); ok && nrgba.Rect.Min == (image.Point{}) && nrgba.Stride == w*4 && len(nrgba.Pix) >= w*h*4 {
					pb := render3d.PixelBuffer{
						Width:  w,
						Height: h,
						Stride: nrgba.Stride,
						Format: gpu.FormatRGBA8Unorm,
						Pixels: nrgba.Pix[:w*h*4],
					}
					return downscaleRGBA8(pb, maxDim, srgb), nil
				}
				// Fast path 2: 4:2:0 YCbCr (standard JPEG) with even dimensions >= 2x target
				// fuses YCbCr->RGB and the first 2x2 box halving into a single pass,
				// skipping the full-resolution RGBA8 staging buffer entirely.
				if yc, ok := img.(*image.YCbCr); ok && yc.SubsampleRatio == image.YCbCrSubsampleRatio420 && w >= dstW*2 && h >= dstH*2 && w&1 == 0 && h&1 == 0 {
					halfW, halfH := w>>1, h>>1
					halfNeed := halfW * halfH * 4
					if halfW == dstW && halfH == dstH {
						dst := make([]byte, halfNeed)
						render3d.DownsampleYCbCr420Box2x2RGBA8Into(dst, yc, b, srgb)
						return render3d.PixelBuffer{
							Width:  dstW,
							Height: dstH,
							Stride: dstW * 4,
							Format: gpu.FormatRGBA8Unorm,
							Pixels: dst,
						}, nil
					}
					bp, halfBuf := acquireUnpackScratch(halfNeed)
					defer releaseUnpackScratch(bp)
					render3d.DownsampleYCbCr420Box2x2RGBA8Into(halfBuf, yc, b, srgb)
					pb := render3d.PixelBuffer{
						Width:  halfW,
						Height: halfH,
						Stride: halfW * 4,
						Format: gpu.FormatRGBA8Unorm,
						Pixels: halfBuf,
					}
					return downscaleRGBA8(pb, maxDim, srgb), nil
				}
				bp, scratch := acquireUnpackScratch(w * h * 4)
				defer releaseUnpackScratch(bp)
				pb, err := render3d.PixelBufferFromImageRGBA8Into(scratch, img)
				if err != nil {
					return render3d.PixelBuffer{}, err
				}
				return downscaleRGBA8(pb, maxDim, srgb), nil
			}
		}
	}
	return render3d.PixelBufferFromImageRGBA8(img)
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
	var (
		cur      []byte
		curPool  *[]byte
		pingPool *[]byte
		pingBuf  []byte
		pongPool *[]byte
		pongBuf  []byte
	)
	defer func() {
		releaseUnpackScratch(curPool)
		releaseUnpackScratch(pingPool)
		releaseUnpackScratch(pongPool)
	}()
	if stride == rowBytes {
		cur = buf.Pixels[:rowBytes*curH]
	} else {
		curPool, cur = acquireUnpackScratch(rowBytes * curH)
		for y := range curH {
			copy(cur[y*rowBytes:(y+1)*rowBytes], buf.Pixels[y*stride:y*stride+rowBytes])
		}
	}
	step := 0
	// Chain fast 2x2 halvings while both dimensions are at least 2x the target.
	// Only the final output buffer is heap-allocated; intermediate halvings reuse pooled scratch.
	for curW >= dstW*2 && curH >= dstH*2 {
		nextW := max(dstW, curW>>1)
		nextH := max(dstH, curH>>1)
		need := nextW * nextH * bpp
		isFinal := nextW == dstW && nextH == dstH
		var next []byte
		if isFinal {
			next = make([]byte, need)
		} else if step&1 == 0 {
			if pingPool == nil {
				pingPool, pingBuf = acquireUnpackScratch(need)
			}
			next = pingBuf[:need]
		} else {
			if pongPool == nil {
				pongPool, pongBuf = acquireUnpackScratch(need)
			}
			next = pongBuf[:need]
		}
		render3d.DownsampleRGBA8BoxInto(next, cur, curW, curH, nextW, nextH, srgb)
		cur, curW, curH = next, nextW, nextH
		step++
	}
	if curW != dstW || curH != dstH {
		next := make([]byte, dstW*dstH*bpp)
		render3d.DownsampleRGBA8BoxInto(next, cur, curW, curH, dstW, dstH, srgb)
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
	out, err := decodeRGBA8MaybeDownscale(img, maxDim, srgb)
	if err != nil {
		return img, false
	}
	return &image.NRGBA{
		Pix:    out.Pixels,
		Stride: out.Stride,
		Rect:   image.Rect(0, 0, out.Width, out.Height),
	}, true
}
