//go:build !release

package render3d

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/png"
	"math"

	"github.com/nsgo-dev/nsgo/gpu"
)

// FrameCaptureEnabled reports whether 3D frame capture is enabled in this build (true in development builds, false under -tags release).
func FrameCaptureEnabled() bool { return true }

// NewFrameCapture creates an unarmed [FrameCapture]. Call [FrameCapture.Arm] to capture the next rendered frame.
func NewFrameCapture() *FrameCapture {
	return &FrameCapture{currentPass: -1}
}

// Arm arms fc to record the next rendered frame according to opts. Capture disarms automatically when [FrameCapture.FinishFrame] completes.
func (fc *FrameCapture) Arm(opts FrameCaptureOptions) {
	if fc == nil {
		return
	}
	if opts.MaxThumbnailWidth <= 0 {
		opts.MaxThumbnailWidth = defaultCaptureThumbWidth
	} else if opts.MaxThumbnailWidth > maxCaptureThumbDim {
		opts.MaxThumbnailWidth = maxCaptureThumbDim
	}
	if opts.MaxThumbnailHeight <= 0 {
		opts.MaxThumbnailHeight = defaultCaptureThumbHeight
	} else if opts.MaxThumbnailHeight > maxCaptureThumbDim {
		opts.MaxThumbnailHeight = maxCaptureThumbDim
	}
	if opts.MaxDraws < 0 {
		opts.MaxDraws = 0
	}
	fc.mu.Lock()
	fc.opts = opts
	fc.current = nil
	fc.currentPass = -1
	fc.pending = fc.pending[:0]
	fc.active.Store(false)
	fc.armed.Store(true)
	fc.mu.Unlock()
}

// Disarm cancels an armed or in-progress capture without overwriting [FrameCapture.Last].
func (fc *FrameCapture) Disarm() {
	if fc == nil {
		return
	}
	fc.mu.Lock()
	fc.armed.Store(false)
	fc.active.Store(false)
	fc.current = nil
	fc.currentPass = -1
	fc.pending = fc.pending[:0]
	fc.mu.Unlock()
}

// Armed reports whether fc is armed to capture the next frame or currently recording one.
func (fc *FrameCapture) Armed() bool {
	return fc != nil && (fc.armed.Load() || fc.active.Load())
}

// Active reports whether fc is currently between [FrameCapture.BeginFrame] and [FrameCapture.FinishFrame].
func (fc *FrameCapture) Active() bool {
	return fc != nil && fc.active.Load()
}

// MaxDraws returns the configured "draw up to here" draw limit for the active/armed capture, or 0 for unlimited.
func (fc *FrameCapture) MaxDraws() int {
	if fc == nil || !fc.Armed() {
		return 0
	}
	fc.mu.Lock()
	n := fc.opts.MaxDraws
	fc.mu.Unlock()
	return n
}

// SetOnComplete installs an optional callback invoked with a snapshot of the captured frame once [FrameCapture.FinishFrame] completes.
func (fc *FrameCapture) SetOnComplete(fn func(*CapturedFrame)) {
	if fc == nil {
		return
	}
	fc.mu.Lock()
	fc.onComplete = fn
	fc.mu.Unlock()
}

// BeginFrame starts recording a frame of width x height pixels when fc is armed. If fc is unarmed or already active, BeginFrame is a no-op.
func (fc *FrameCapture) BeginFrame(width, height int) {
	if fc == nil || !fc.armed.Load() {
		return
	}
	fc.mu.Lock()
	if !fc.armed.Load() || fc.active.Load() {
		fc.mu.Unlock()
		return
	}
	fc.frameSeq++
	fc.current = &CapturedFrame{
		Version:  FrameCaptureVersion,
		Frame:    fc.frameSeq,
		Width:    width,
		Height:   height,
		MaxDraws: fc.opts.MaxDraws,
		Passes:   make([]CapturedPass, 0, 8),
	}
	fc.currentPass = -1
	fc.pending = fc.pending[:0]
	fc.active.Store(true)
	fc.mu.Unlock()
}

// BeginPass records the start of a render pass with its target metadata and optional readback texture. It returns the 0-based pass index, or -1 when fc is not actively recording.
func (fc *FrameCapture) BeginPass(label, kind string, target CapturedTarget, tex *gpu.Texture, isDepth bool) int {
	if fc == nil || !fc.active.Load() {
		return -1
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if !fc.active.Load() || fc.current == nil {
		return -1
	}
	if label == "" {
		label = "pass"
	}
	if target.Label == "" {
		target.Label = label
	}
	if target.Width <= 0 {
		target.Width = fc.current.Width
	}
	if target.Height <= 0 {
		target.Height = fc.current.Height
	}
	idx := len(fc.current.Passes)
	fc.current.Passes = append(fc.current.Passes, CapturedPass{
		Index:  idx,
		Label:  label,
		Kind:   kind,
		Target: target,
	})
	fc.currentPass = idx
	if !fc.opts.SkipTargetReadback && target.Width > 0 && target.Height > 0 {
		fc.pending = append(fc.pending, pendingPassReadback{
			passIndex: idx,
			tex:       tex,
			width:     target.Width,
			height:    target.Height,
			isDepth:   isDepth,
		})
	}
	return idx
}

// RecordDraw appends draw to the active pass and reports whether the caller should execute the GPU draw call.
//
// When [FrameCaptureOptions.MaxDraws] is positive and that many draws have already executed in this frame, RecordDraw marks the draw with Skipped=true and returns false so the renderer stops drawing at the scrubbed draw boundary. When fc is nil or inactive, RecordDraw always returns true at zero cost.
func (fc *FrameCapture) RecordDraw(draw CapturedDraw) bool {
	if fc == nil || !fc.active.Load() {
		return true
	}
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if !fc.active.Load() || fc.current == nil {
		return true
	}
	if fc.currentPass < 0 || fc.currentPass >= len(fc.current.Passes) {
		idx := len(fc.current.Passes)
		fc.current.Passes = append(fc.current.Passes, CapturedPass{
			Index: idx,
			Label: "main",
			Kind:  "viewport",
			Target: CapturedTarget{
				Label:  "main",
				Width:  fc.current.Width,
				Height: fc.current.Height,
			},
		})
		fc.currentPass = idx
	}
	if draw.InstanceCount <= 0 {
		draw.InstanceCount = 1
	}
	if len(draw.Keywords) > 0 {
		draw.Keywords = append([]string(nil), draw.Keywords...)
	}
	fc.current.TotalDraws++
	draw.Index = fc.current.TotalDraws

	execute := true
	if fc.opts.MaxDraws > 0 && fc.current.ExecutedDraws >= fc.opts.MaxDraws {
		draw.Skipped = true
		execute = false
	} else {
		fc.current.ExecutedDraws++
		fc.current.TotalTriangles += draw.Triangles
		p := &fc.current.Passes[fc.currentPass]
		p.TotalDraws++
		p.TotalTriangles += draw.Triangles
	}
	p := &fc.current.Passes[fc.currentPass]
	p.Draws = append(p.Draws, draw)
	return execute
}

// EndPass closes the current pass inside the active capture.
func (fc *FrameCapture) EndPass() {
	if fc == nil || !fc.active.Load() {
		return
	}
	fc.mu.Lock()
	fc.currentPass = -1
	fc.mu.Unlock()
}

// SetPassTimings attaches measured GPU pass durations (from [GPUTimer.Last]) to matching captured passes by label.
func (fc *FrameCapture) SetPassTimings(passes []PassTime) {
	if fc == nil || len(passes) == 0 {
		return
	}
	byLabel := make(map[string]float64, len(passes))
	for _, pt := range passes {
		byLabel[pt.Label] = pt.Ms()
	}
	fc.mu.Lock()
	apply := func(f *CapturedFrame) {
		if f == nil {
			return
		}
		for i := range f.Passes {
			if ms, ok := byLabel[f.Passes[i].Label]; ok {
				f.Passes[i].DurationMs = ms
			}
		}
	}
	apply(fc.current)
	apply(fc.last)
	fc.mu.Unlock()
}

// CapturePassTarget immediately reads back passIndex's target texture via dev.ReadTexture (or dev.ReadSurface when tex is nil), encodes a bounded RGBA PNG thumbnail, and attaches it to the pass. Call this after submitting the command buffer containing passIndex when per-pass intermediate snapshots are needed on a shared render target.
func (fc *FrameCapture) CapturePassTarget(dev *gpu.Device, passIndex int, tex *gpu.Texture, isDepth bool) {
	if fc == nil || dev == nil {
		return
	}
	fc.mu.Lock()
	targetFrame := fc.current
	if targetFrame == nil {
		targetFrame = fc.last
	}
	if targetFrame == nil || passIndex < 0 || passIndex >= len(targetFrame.Passes) || fc.opts.SkipTargetReadback {
		fc.mu.Unlock()
		return
	}
	p := targetFrame.Passes[passIndex]
	w, h := p.Target.Width, p.Target.Height
	maxW, maxH := fc.opts.MaxThumbnailWidth, fc.opts.MaxThumbnailHeight
	for i := range fc.pending {
		if fc.pending[i].passIndex == passIndex {
			fc.pending[i].done = true
		}
	}
	fc.mu.Unlock()

	if w <= 0 || h <= 0 {
		return
	}
	fc.readbackPassTarget(dev, targetFrame, passIndex, tex, w, h, maxW, maxH, isDepth)
}

// FinishFrame completes the active capture, snapshots live GPU resources from [Resources], flushes any pending pass target readbacks via dev.ReadTexture / dev.ReadSurface, disarms fc, and stores the immutable result in [FrameCapture.Last].
//
// Call FinishFrame after submitting the frame's GPU commands so readback captures the rendered pixels.
func (fc *FrameCapture) FinishFrame(dev *gpu.Device) {
	if fc == nil || !fc.active.Load() {
		return
	}
	fc.mu.Lock()
	if !fc.active.Load() || fc.current == nil {
		fc.mu.Unlock()
		return
	}
	cur := fc.current
	cur.TotalPasses = len(cur.Passes)
	res := Resources()
	texBytes, bufBytes := ResourceTotalsFromList(res)
	cur.Resources = res
	cur.TextureBytes = texBytes
	cur.BufferBytes = bufBytes

	opts := fc.opts
	pending := make([]pendingPassReadback, len(fc.pending))
	copy(pending, fc.pending)
	fc.pending = fc.pending[:0]
	fc.current = nil
	fc.currentPass = -1
	fc.last = cur
	fc.active.Store(false)
	fc.armed.Store(false)
	onComplete := fc.onComplete
	fc.mu.Unlock()

	if dev != nil && !opts.SkipTargetReadback {
		for _, job := range pending {
			if job.done || job.width <= 0 || job.height <= 0 {
				continue
			}
			fc.readbackPassTarget(dev, cur, job.passIndex, job.tex, job.width, job.height, opts.MaxThumbnailWidth, opts.MaxThumbnailHeight, job.isDepth)
		}
	}

	if onComplete != nil {
		onComplete(fc.Last())
	}
}

func (fc *FrameCapture) readbackPassTarget(
	dev *gpu.Device,
	frame *CapturedFrame,
	passIndex int,
	tex *gpu.Texture,
	width, height, maxW, maxH int,
	isDepth bool,
) {
	var texFormat gpu.TextureFormat
	readW, readH := width, height
	if tex != nil && tex.Valid() {
		td := tex.Desc()
		texFormat = td.Format
		if td.Width > 0 && uint32(readW) > td.Width {
			readW = int(td.Width)
		}
		if td.Height > 0 && uint32(readH) > td.Height {
			readH = int(td.Height)
		}
	}
	if readW <= 0 || readH <= 0 {
		return
	}

	handle := func(raw []byte, err error) {
		if err != nil || len(raw) == 0 {
			return
		}
		pngBytes, tw, th := encodeTargetThumbnailPNGWithFormat(raw, readW, readH, maxW, maxH, isDepth, texFormat)
		if len(pngBytes) == 0 {
			return
		}
		fc.mu.Lock()
		if frame != nil && passIndex >= 0 && passIndex < len(frame.Passes) {
			frame.Passes[passIndex].Target.PNG = pngBytes
			frame.Passes[passIndex].Target.ThumbnailWidth = tw
			frame.Passes[passIndex].Target.ThumbnailHeight = th
		}
		fc.mu.Unlock()
	}

	if tex != nil && tex.Valid() {
		dev.ReadTexture(tex, gpu.TextureRegion{
			Width:  uint32(readW),
			Height: uint32(readH),
		}, handle)
		return
	}
	dev.ReadSurface(handle)
}

// Last returns an independent deep copy of the most recently completed [CapturedFrame], or nil when no frame has been captured yet. Safe to call concurrently from any goroutine.
func (fc *FrameCapture) Last() *CapturedFrame {
	if fc == nil {
		return nil
	}
	fc.mu.Lock()
	cp := fc.last.Clone()
	fc.mu.Unlock()
	return cp
}

// JSON returns the deterministic JSON encoding of [FrameCapture.Last], or (nil, nil) when no frame has been captured yet.
func (fc *FrameCapture) JSON() ([]byte, error) {
	last := fc.Last()
	if last == nil {
		return nil, nil
	}
	return json.Marshal(last)
}

func encodeTargetThumbnailPNG(raw []byte, srcW, srcH, maxW, maxH int, isDepth bool) ([]byte, int, int) {
	return encodeTargetThumbnailPNGWithFormat(raw, srcW, srcH, maxW, maxH, isDepth, gpu.FormatUndefined)
}

func encodeTargetThumbnailPNGWithFormat(raw []byte, srcW, srcH, maxW, maxH int, isDepth bool, format gpu.TextureFormat) ([]byte, int, int) {
	if srcW <= 0 || srcH <= 0 || len(raw) == 0 {
		return nil, 0, 0
	}
	if maxW <= 0 {
		maxW = defaultCaptureThumbWidth
	}
	if maxH <= 0 {
		maxH = defaultCaptureThumbHeight
	}
	dstW, dstH := fitThumbnailDimensions(srcW, srcH, maxW, maxH)
	rgba := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))

	pixelCount := int64(srcW) * int64(srcH)
	rawLen := int64(len(raw))

	var (
		isRGBA16F  bool
		isDepthF32 bool
		bpp        int
	)
	switch {
	case isDepth:
		isDepthF32 = true
		bpp = 4
	case format == gpu.FormatRGBA16Float:
		isRGBA16F = true
		bpp = 8
	case format == gpu.FormatUndefined && rawLen == pixelCount*8:
		isRGBA16F = true
		bpp = 8
	default:
		bpp = 4
	}

	minRowBytes := int64(srcW) * int64(bpp)
	if minRowBytes <= 0 || rawLen < minRowBytes*int64(srcH) {
		return nil, 0, 0
	}
	rowStride := int(minRowBytes)
	if rawLen > minRowBytes*int64(srcH) && rawLen%int64(srcH) == 0 {
		candidate := rawLen / int64(srcH)
		if candidate >= minRowBytes {
			rowStride = int(candidate)
		}
	}

	for dy := range dstH {
		sy := (dy * srcH) / dstH
		if sy >= srcH {
			sy = srcH - 1
		}
		rowOff := sy * rowStride
		for dx := range dstW {
			sx := (dx * srcW) / dstW
			if sx >= srcW {
				sx = srcW - 1
			}
			off := rowOff + sx*bpp
			if off < 0 || off+bpp > len(raw) {
				continue
			}
			dstOff := dy*rgba.Stride + dx*4
			switch {
			case isDepthF32:
				d := math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
				if math.IsNaN(float64(d)) || d < 0 {
					d = 0
				} else if d > 1 {
					d = 1
				}
				v := uint8(math.Round(float64(d) * 255))
				rgba.Pix[dstOff] = v
				rgba.Pix[dstOff+1] = v
				rgba.Pix[dstOff+2] = v
				rgba.Pix[dstOff+3] = 255
			case isRGBA16F:
				r := float16ToFloat32(binary.LittleEndian.Uint16(raw[off : off+2]))
				g := float16ToFloat32(binary.LittleEndian.Uint16(raw[off+2 : off+4]))
				b := float16ToFloat32(binary.LittleEndian.Uint16(raw[off+4 : off+6]))
				a := float16ToFloat32(binary.LittleEndian.Uint16(raw[off+6 : off+8]))
				rgba.Pix[dstOff] = tonemapChannelByte(r)
				rgba.Pix[dstOff+1] = tonemapChannelByte(g)
				rgba.Pix[dstOff+2] = tonemapChannelByte(b)
				rgba.Pix[dstOff+3] = clampUnitByte(a)
			default:
				rgba.Pix[dstOff] = raw[off]
				rgba.Pix[dstOff+1] = raw[off+1]
				rgba.Pix[dstOff+2] = raw[off+2]
				rgba.Pix[dstOff+3] = raw[off+3]
			}
		}
	}

	var buf bytes.Buffer
	if err := png.Encode(&buf, rgba); err != nil {
		return nil, 0, 0
	}
	return buf.Bytes(), dstW, dstH
}

func fitThumbnailDimensions(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW <= maxW && srcH <= maxH {
		return srcW, srcH
	}
	scaleW := float64(maxW) / float64(srcW)
	scaleH := float64(maxH) / float64(srcH)
	scale := math.Min(scaleW, scaleH)
	dstW := max(int(math.Round(float64(srcW)*scale)), 1)
	dstH := max(int(math.Round(float64(srcH)*scale)), 1)
	if dstW > maxW {
		dstW = maxW
	}
	if dstH > maxH {
		dstH = maxH
	}
	return dstW, dstH
}

func tonemapChannelByte(v float32) uint8 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if math.IsInf(float64(v), 1) {
		return 255
	}
	mapped := float64(v) / (1.0 + float64(v))
	srgb := math.Pow(mapped, 1.0/2.2)
	if srgb >= 1 {
		return 255
	}
	return uint8(math.Round(srgb * 255))
}

func clampUnitByte(v float32) uint8 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return uint8(math.Round(float64(v) * 255))
}
