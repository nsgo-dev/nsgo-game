package render3d_test

import (
	"errors"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func encodeRGBToYUVBytes(r, g, b byte, space render3d.VideoColorSpace, rng render3d.VideoColorRange) (yOut, uOut, vOut byte) {
	rf := float64(r) / 255.0
	gf := float64(g) / 255.0
	bf := float64(b) / 255.0
	var kr, kb float64
	if space == render3d.VideoColorBT601 {
		kr, kb = 0.299, 0.114
	} else {
		kr, kb = 0.2126, 0.0722
	}
	kg := 1.0 - kr - kb
	y := kr*rf + kg*gf + kb*bf
	cb := (bf - y) / (2.0 * (1.0 - kb))
	cr := (rf - y) / (2.0 * (1.0 - kr))

	clampByte := func(v float64) byte {
		iv := int(math.Round(v))
		if iv < 0 {
			return 0
		}
		if iv > 255 {
			return 255
		}
		return byte(iv)
	}
	if rng == render3d.VideoRangeFull {
		return clampByte(y * 255.0), clampByte(128.0 + cb*255.0), clampByte(128.0 + cr*255.0)
	}
	return clampByte(16.0 + y*219.0), clampByte(128.0 + cb*224.0), clampByte(128.0 + cr*224.0)
}

func makeSolidNV12Frame(w, h uint32, yVal, uVal, vVal byte, stridePad, uvStridePad int, space render3d.VideoColorSpace, rng render3d.VideoColorRange, seq uint64, pts time.Duration) render3d.VideoFrame {
	cw := (w + 1) / 2
	ch := (h + 1) / 2
	yStride := int(w) + stridePad
	uvStride := int(cw)*2 + uvStridePad
	yData := make([]byte, int(h)*yStride)
	for i := range yData {
		yData[i] = 0xAA // sentinel in padding
	}
	for row := range int(h) {
		for col := range int(w) {
			yData[row*yStride+col] = yVal
		}
	}
	uvData := make([]byte, int(ch)*uvStride)
	for i := range uvData {
		uvData[i] = 0x55 // sentinel in padding
	}
	for row := range int(ch) {
		for col := range int(cw) {
			off := row*uvStride + col*2
			uvData[off] = uVal
			uvData[off+1] = vVal
		}
	}
	return render3d.VideoFrame{
		Width:      w,
		Height:     h,
		Format:     render3d.VideoFrameNV12,
		ColorSpace: space,
		ColorRange: rng,
		PTS:        pts,
		Sequence:   seq,
		Data:       yData,
		Stride:     yStride,
		UV:         uvData,
		UVStride:   uvStride,
	}
}

func makeSolidI420Frame(w, h uint32, yVal, uVal, vVal byte, stridePad, uvStridePad int, space render3d.VideoColorSpace, rng render3d.VideoColorRange, seq uint64, pts time.Duration) render3d.VideoFrame {
	cw := (w + 1) / 2
	ch := (h + 1) / 2
	yStride := int(w) + stridePad
	cStride := int(cw) + uvStridePad
	yData := make([]byte, int(h)*yStride)
	uData := make([]byte, int(ch)*cStride)
	vData := make([]byte, int(ch)*cStride)
	for i := range yData {
		yData[i] = 0xEE
	}
	for i := range uData {
		uData[i] = 0xDD
		vData[i] = 0xCC
	}
	for row := range int(h) {
		for col := range int(w) {
			yData[row*yStride+col] = yVal
		}
	}
	for row := range int(ch) {
		for col := range int(cw) {
			uData[row*cStride+col] = uVal
			vData[row*cStride+col] = vVal
		}
	}
	return render3d.VideoFrame{
		Width:      w,
		Height:     h,
		Format:     render3d.VideoFrameI420,
		ColorSpace: space,
		ColorRange: rng,
		PTS:        pts,
		Sequence:   seq,
		Data:       yData,
		Stride:     yStride,
		U:          uData,
		UStride:    cStride,
		V:          vData,
		VStride:    cStride,
	}
}

func absDiffByte(a, b byte) int {
	if a > b {
		return int(a - b)
	}
	return int(b - a)
}

func srgbToLinearRef(v float64) float64 {
	if v <= 0.04045 {
		return v / 12.92
	}
	return math.Pow((v+0.055)/1.055, 2.4)
}

func TestVideoTextureRGBA8StreamingAndPlaybackControls(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	red := [4]byte{230, 30, 20, 255}
	green := [4]byte{25, 220, 40, 255}
	blue := [4]byte{20, 60, 240, 255}

	frames := []render3d.VideoFrame{
		{
			Width:  4,
			Height: 4,
			Format: render3d.VideoFrameRGBA8,
			Data:   solidPixels(4, 4, red),
		},
		{
			Width:  4,
			Height: 4,
			Format: render3d.VideoFrameRGBA8,
			Stride: 24, // padded stride (> 16) with 0xEE sentinel bytes
			Data:   solidPaddedPixels(4, 4, 24, green, 0xEE),
		},
		{
			Width:  4,
			Height: 4,
			Format: render3d.VideoFrameRGBA8,
			Data:   solidPixels(4, 4, blue),
		},
	}

	// 10 fps -> 100ms per frame, total duration 300ms.
	src, err := render3d.NewFrameSequenceSource(frames, 10)
	if err != nil {
		t.Fatalf("NewFrameSequenceSource: %v", err)
	}
	if src.FrameCount() != 3 || src.FPS() != 10 || src.Duration() != 300*time.Millisecond {
		t.Fatalf("source metadata = (count=%d, fps=%v, dur=%v), want (3, 10, 300ms)", src.FrameCount(), src.FPS(), src.Duration())
	}

	vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{
		Label: "test.rgba8",
	})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}

	// Initial state: Stopped, no texture allocated yet.
	if vt.State() != render3d.VideoStateStopped || vt.Texture() != nil || vt.HasFrame() || vt.UploadedFrames() != 0 {
		t.Fatalf("initial state unexpected: state=%v tex=%v has=%v uploads=%d", vt.State(), vt.Texture(), vt.HasFrame(), vt.UploadedFrames())
	}
	if updated, err := vt.Update(50 * time.Millisecond); err != nil || updated || vt.UploadedFrames() != 0 {
		t.Fatalf("Update while stopped = (%v, %v) uploads=%d, want (false, nil) 0", updated, err, vt.UploadedFrames())
	}

	// Play and upload frame 0 at t=0.
	vt.Play()
	if vt.State() != render3d.VideoStatePlaying {
		t.Fatalf("State after Play = %v, want Playing", vt.State())
	}
	updated, err := vt.Update(0)
	if err != nil || !updated || vt.UploadedFrames() != 1 || vt.LastPTS() != 0 {
		t.Fatalf("first Update(0) = (%v, %v) uploads=%d pts=%v", updated, err, vt.UploadedFrames(), vt.LastPTS())
	}
	gen0 := vt.Generation()
	tex0 := vt.Texture()
	if tex0 == nil || !tex0.Valid() || tex0.Width() != 4 || tex0.Height() != 4 || tex0.SRGB() {
		t.Fatalf("frame 0 texture unexpected: %+v", tex0)
	}
	got0 := readTexMipSync(t, dev, sr, tex0.Texture(), 0)
	if [4]byte{got0[0], got0[1], got0[2], got0[3]} != red {
		t.Fatalf("frame 0 pixel = %v, want %v", got0[:4], red)
	}

	// Same frame window (t=40ms still maps to frame 0) -> ZERO GPU upload.
	if updated, err := vt.Update(40 * time.Millisecond); err != nil || updated || vt.UploadedFrames() != 1 {
		t.Fatalf("same-frame Update = (%v, %v) uploads=%d, want (false, nil) 1", updated, err, vt.UploadedFrames())
	}

	// Negative dt must not rewind clock or trigger upload.
	if updated, err := vt.Update(-50 * time.Millisecond); err != nil || updated || vt.CurrentTime() != 40*time.Millisecond {
		t.Fatalf("negative dt Update = (%v, %v) time=%v", updated, err, vt.CurrentTime())
	}

	// Pause freezes playback and performs zero uploads.
	vt.Pause()
	if vt.State() != render3d.VideoStatePaused {
		t.Fatalf("State after Pause = %v, want Paused", vt.State())
	}
	if updated, err := vt.Update(200 * time.Millisecond); err != nil || updated || vt.CurrentTime() != 40*time.Millisecond || vt.UploadedFrames() != 1 {
		t.Fatalf("paused Update = (%v, %v) time=%v uploads=%d", updated, err, vt.CurrentTime(), vt.UploadedFrames())
	}

	// Seek while paused presents frame 1 (strided green) once, then zero uploads while paused.
	if err := vt.Seek(120 * time.Millisecond); err != nil {
		t.Fatalf("Seek(120ms): %v", err)
	}
	if updated, err := vt.Update(0); err != nil || !updated || vt.UploadedFrames() != 2 || vt.LastPTS() != 100*time.Millisecond {
		t.Fatalf("Update after paused Seek = (%v, %v) uploads=%d pts=%v", updated, err, vt.UploadedFrames(), vt.LastPTS())
	}
	// Steady-state same-size RGBA8 must reuse the exact same *GPUTexture without bumping Generation.
	if vt.Generation() != gen0 || vt.Texture() != tex0 {
		t.Fatalf("same-size frame changed handle/gen: gen %d->%d samePtr=%v", gen0, vt.Generation(), vt.Texture() == tex0)
	}
	got1 := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)
	for i := 0; i < len(got1); i += 4 {
		px := [4]byte{got1[i], got1[i+1], got1[i+2], got1[i+3]}
		if px != green {
			t.Fatalf("strided frame 1 pixel %d = %v, want %v", i/4, px, green)
		}
	}
	if updated, err := vt.Update(500 * time.Millisecond); err != nil || updated || vt.UploadedFrames() != 2 {
		t.Fatalf("second paused Update = (%v, %v) uploads=%d, want (false, nil) 2", updated, err, vt.UploadedFrames())
	}

	// PlaybackRate validation guards against zero/negative/NaN/Inf without mutating rate.
	for _, bad := range []float64{0, -1.5, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if err := vt.SetPlaybackRate(bad); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
			t.Fatalf("SetPlaybackRate(%v) = %v, want ErrInvalidVideoTexture", bad, err)
		}
		if vt.PlaybackRate() != 1.0 {
			t.Fatalf("PlaybackRate mutated to %v after bad rate %v", vt.PlaybackRate(), bad)
		}
	}
	if err := vt.SetPlaybackRate(2.0); err != nil {
		t.Fatalf("SetPlaybackRate(2.0): %v", err)
	}

	// Resume at 2x speed: 120ms + 2*50ms = 220ms -> frame 2 (blue).
	vt.Play()
	if updated, err := vt.Update(50 * time.Millisecond); err != nil || !updated || vt.UploadedFrames() != 3 || vt.LastPTS() != 200*time.Millisecond {
		t.Fatalf("2x Update(50ms) = (%v, %v) uploads=%d pts=%v time=%v", updated, err, vt.UploadedFrames(), vt.LastPTS(), vt.CurrentTime())
	}
	got2 := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)
	if [4]byte{got2[0], got2[1], got2[2], got2[3]} != blue {
		t.Fatalf("frame 2 pixel = %v, want %v", got2[:4], blue)
	}

	// Reach EOF without loop -> clamps CurrentTime to Duration and stops.
	if updated, err := vt.Update(100 * time.Millisecond); err != nil || updated || vt.State() != render3d.VideoStateStopped || vt.CurrentTime() != 300*time.Millisecond {
		t.Fatalf("EOF Update = (%v, %v) state=%v time=%v", updated, err, vt.State(), vt.CurrentTime())
	}

	// Play again after EOF restarts from 0 -> frame 0 (red).
	vt.Play()
	if updated, err := vt.Update(0); err != nil || !updated || vt.UploadedFrames() != 4 || vt.CurrentTime() != 0 {
		t.Fatalf("restart Play Update = (%v, %v) uploads=%d time=%v", updated, err, vt.UploadedFrames(), vt.CurrentTime())
	}

	// Enable Loop and wrap past duration (0 + 2*175ms = 350ms -> 50ms -> frame 0; then +2*50ms = 150ms -> frame 1).
	vt.SetLoop(true)
	if !vt.Loop() {
		t.Fatal("Loop() = false after SetLoop(true)")
	}
	if updated, err := vt.Update(175 * time.Millisecond); err != nil || updated || vt.State() != render3d.VideoStatePlaying || vt.CurrentTime() != 50*time.Millisecond {
		t.Fatalf("loop wrap Update = (%v, %v) state=%v time=%v", updated, err, vt.State(), vt.CurrentTime())
	}
	if updated, err := vt.Update(50 * time.Millisecond); err != nil || !updated || vt.UploadedFrames() != 5 || vt.LastPTS() != 100*time.Millisecond {
		t.Fatalf("post-loop Update = (%v, %v) uploads=%d pts=%v", updated, err, vt.UploadedFrames(), vt.LastPTS())
	}

	// Seek clamping: negative clamps to 0, beyond duration clamps to Duration.
	if err := vt.Seek(-5 * time.Second); err != nil || vt.CurrentTime() != 0 {
		t.Fatalf("Seek(-5s) err=%v time=%v, want nil, 0", err, vt.CurrentTime())
	}
	if err := vt.Seek(10 * time.Second); err != nil || vt.CurrentTime() != 300*time.Millisecond {
		t.Fatalf("Seek(10s) err=%v time=%v, want nil, 300ms", err, vt.CurrentTime())
	}

	// Stop resets time to 0 and state to Stopped.
	vt.Stop()
	if vt.State() != render3d.VideoStateStopped || vt.CurrentTime() != 0 {
		t.Fatalf("after Stop: state=%v time=%v", vt.State(), vt.CurrentTime())
	}

	// Seek while paused with an async source that returns ok=false before delivering the sought frame.
	asyncReady := false
	asyncSrc := &render3d.CallbackFrameSource{
		TotalDuration: 500 * time.Millisecond,
		Acquire: func(at time.Duration) (render3d.VideoFrame, bool, error) {
			if !asyncReady {
				return render3d.VideoFrame{}, false, nil
			}
			return render3d.VideoFrame{
				Width:    2,
				Height:   2,
				Format:   render3d.VideoFrameRGBA8,
				PTS:      at,
				Sequence: 1,
				Data:     solidPixels(2, 2, green),
			}, true, nil
		},
	}
	asyncVT, err := render3d.NewVideoTexture(nil, dev, asyncSrc, render3d.VideoTextureOptions{Label: "async-seek"})
	if err != nil {
		t.Fatalf("NewVideoTexture async: %v", err)
	}
	asyncVT.Play()
	asyncVT.Pause()
	if err := asyncVT.Seek(200 * time.Millisecond); err != nil {
		t.Fatalf("async Seek: %v", err)
	}
	if updated, err := asyncVT.Update(0); err != nil || updated || asyncVT.UploadedFrames() != 0 {
		t.Fatalf("async Update before ready = (%v, %v) uploads=%d", updated, err, asyncVT.UploadedFrames())
	}
	asyncReady = true
	if updated, err := asyncVT.Update(0); err != nil || !updated || asyncVT.UploadedFrames() != 1 {
		t.Fatalf("async Update once ready = (%v, %v) uploads=%d", updated, err, asyncVT.UploadedFrames())
	}
	if updated, err := asyncVT.Update(100 * time.Millisecond); err != nil || updated || asyncVT.UploadedFrames() != 1 {
		t.Fatalf("async paused Update after delivery = (%v, %v) uploads=%d", updated, err, asyncVT.UploadedFrames())
	}
	if err := asyncVT.Close(); err != nil {
		t.Fatalf("asyncVT.Close: %v", err)
	}

	if err := vt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	// Idempotent Close.
	if err := vt.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked after Close: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func TestVideoTextureYUVConversionAccuracy(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	testColors := [][3]byte{
		{235, 35, 30},  // saturated red
		{35, 220, 45},  // saturated green
		{30, 75, 235},  // saturated blue
		{180, 140, 70}, // warm mid-tone
		{128, 128, 128},
	}

	for _, srgb := range []bool{false, true} {
		for _, format := range []render3d.VideoFrameFormat{render3d.VideoFrameNV12, render3d.VideoFrameI420} {
			for _, space := range []render3d.VideoColorSpace{render3d.VideoColorBT709, render3d.VideoColorBT601} {
				for _, rng := range []render3d.VideoColorRange{render3d.VideoRangeLimited, render3d.VideoRangeFull} {
					var curFrame render3d.VideoFrame
					src := &render3d.CallbackFrameSource{
						Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) {
							return curFrame, true, nil
						},
					}
					vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{
						Label:    "yuv-test",
						SRGB:     srgb,
						AutoPlay: true,
					})
					if err != nil {
						t.Fatalf("NewVideoTexture: %v", err)
					}

					for i, col := range testColors {
						yB, uB, vB := encodeRGBToYUVBytes(col[0], col[1], col[2], space, rng)
						// Use odd dimensions (5x3) with strided rows to test non-even 4:2:0 padding too.
						if format == render3d.VideoFrameNV12 {
							curFrame = makeSolidNV12Frame(5, 3, yB, uB, vB, 3, 4, space, rng, uint64(i+1), time.Duration(i)*time.Millisecond)
						} else {
							curFrame = makeSolidI420Frame(5, 3, yB, uB, vB, 3, 2, space, rng, uint64(i+1), time.Duration(i)*time.Millisecond)
						}

						// Alternate standalone Update and in-frame UpdatePass (BeginFrame/EndFrame).
						if i%2 == 0 {
							updated, err := vt.Update(time.Millisecond)
							if err != nil || !updated {
								t.Fatalf("%s/%s/%s/srgb=%v Update(%d) = (%v, %v)", format, space, rng, srgb, i, updated, err)
							}
						} else {
							vt.BeginFrame()
							frame := dev.BeginFrame(time.Time{})
							updated, err := vt.UpdatePass(frame, time.Millisecond)
							if err != nil || !updated {
								dev.EndFrame(frame)
								t.Fatalf("%s/%s/%s/srgb=%v UpdatePass(%d) = (%v, %v)", format, space, rng, srgb, i, updated, err)
							}
							dev.EndFrame(frame)
						}

						ref := render3d.VideoYUVToRGB(yB, uB, vB, space, rng)
						wantR := byte(math.Round(float64(ref[0]) * 255.0))
						wantG := byte(math.Round(float64(ref[1]) * 255.0))
						wantB := byte(math.Round(float64(ref[2]) * 255.0))

						got := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)
						// Check center texel (2, 1).
						off := (1*5 + 2) * 4
						if absDiffByte(got[off+0], wantR) > 1 || absDiffByte(got[off+1], wantG) > 1 || absDiffByte(got[off+2], wantB) > 1 || got[off+3] != 255 {
							t.Fatalf("%s/%s/%s/srgb=%v color %v: got RGBA %v, want [%d %d %d 255]",
								format, space, rng, srgb, col, got[off:off+4], wantR, wantG, wantB)
						}
					}

					// When SRGB=true, sampling vt.Texture() into an RGBA16Float RenderTexture must decode to linear light!
					if srgb && format == render3d.VideoFrameNV12 && space == render3d.VideoColorBT709 && rng == render3d.VideoRangeLimited {
						// Last color was mid-gray (128,128,128) -> sRGB ~0.502 -> linear ~0.216.
						rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
							Label:       "yuv-linear-probe",
							Width:       4,
							Height:      4,
							ColorFormat: gpu.FormatRGBA16Float,
						})
						if err != nil {
							t.Fatalf("NewRenderTexture: %v", err)
						}
						copyPass, err := render3d.NewCopyColorPass(nil, dev, render3d.CopyColorPassOptions{
							Label: "yuv-linear-probe",
						})
						if err != nil {
							t.Fatalf("NewCopyColorPass: %v", err)
						}
						enc := dev.BeginEncoder()
						if err := copyPass.Copy(enc, vt.Texture().Texture(), rt.ColorTexture()); err != nil {
							t.Fatalf("CopyColorPass.Copy: %v", err)
						}
						dev.Submit(enc.Finish())
						sr.WaitIdle()
						pix, w, h, err := rt.ReadPixelsFloat32(dev)
						if err != nil || w != 4 || h != 4 {
							t.Fatalf("ReadPixelsFloat32: err=%v %dx%d", err, w, h)
						}
						wantLin := srgbToLinearRef(128.0 / 255.0)
						if !(math.Abs(float64(pix[0])-wantLin) <= 0.02) || !(math.Abs(float64(pix[1])-wantLin) <= 0.02) || !(math.Abs(float64(pix[2])-wantLin) <= 0.02) {
							t.Fatalf("sRGB VideoTexture sampled as linear = (%.4f, %.4f, %.4f), want ~%.4f", pix[0], pix[1], pix[2], wantLin)
						}
						_ = copyPass.Close()
						_ = rt.Close()
					}

					if err := vt.Close(); err != nil {
						t.Fatalf("vt.Close: %v", err)
					}
				}
			}
		}
	}

	// Explicitly verify BT.709 vs BT.601 and Limited vs Full produce distinct outputs for the same raw YUV bytes.
	var probeFrame render3d.VideoFrame
	probeSrc := &render3d.CallbackFrameSource{
		Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return probeFrame, true, nil },
	}
	vt, err := render3d.NewVideoTexture(nil, dev, probeSrc, render3d.VideoTextureOptions{AutoPlay: true})
	if err != nil {
		t.Fatalf("NewVideoTexture probe: %v", err)
	}
	// Same raw YUV bytes decoded as BT.709 Limited vs BT.601 Limited vs BT.709 Full.
	probeFrame = makeSolidNV12Frame(4, 4, 81, 90, 240, 0, 0, render3d.VideoColorBT601, render3d.VideoRangeLimited, 1, 0)
	if _, err := vt.Update(0); err != nil {
		t.Fatalf("Update BT.601: %v", err)
	}
	px601 := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)[:4]

	probeFrame = makeSolidNV12Frame(4, 4, 81, 90, 240, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 2, time.Millisecond)
	if _, err := vt.Update(time.Millisecond); err != nil {
		t.Fatalf("Update BT.709: %v", err)
	}
	px709 := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)[:4]
	if absDiffByte(px601[1], px709[1]) < 15 {
		t.Fatalf("BT.601 %v and BT.709 %v green channel did not diverge as expected", px601, px709)
	}

	// Y=16, U=128, V=128 -> Limited = 0, Full = 16.
	probeFrame = makeSolidNV12Frame(4, 4, 16, 128, 128, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 3, 2*time.Millisecond)
	if _, err := vt.Update(time.Millisecond); err != nil {
		t.Fatalf("Update Limited Y=16: %v", err)
	}
	pxLim := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)[:4]
	probeFrame = makeSolidNV12Frame(4, 4, 16, 128, 128, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeFull, 4, 3*time.Millisecond)
	if _, err := vt.Update(time.Millisecond); err != nil {
		t.Fatalf("Update Full Y=16: %v", err)
	}
	pxFull := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)[:4]
	if pxLim[0] != 0 || absDiffByte(pxFull[0], 16) > 1 {
		t.Fatalf("range mismatch for Y=16: limited=%v (want 0), full=%v (want ~16)", pxLim, pxFull)
	}

	_ = vt.Close()
	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked after YUV tests: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func TestVideoTextureExternalTextureImportAndZeroCopy(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// ImportExternalTexture reports ErrUnsupported on SoftwareRenderer (no IOSurface/DMABuf/D3D11Shared feature).
	if _, err := render3d.ImportExternalTexture(nil, dev, gpu.ExternalTextureDesc{
		Kind:   gpu.ExternalIOSurface,
		Width:  4,
		Height: 4,
		Format: gpu.FormatRGBA8Unorm,
		Handle: 1,
	}); !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("ImportExternalTexture on software device = %v, want gpu.ErrUnsupported", err)
	}

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	// 1. Caller-owned (non-owning) single-plane external textures: zero Resources() delta, caller keeps ownership on Close.
	extA, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ext-A", Dimension: gpu.Dim2D, Width: 4, Height: 4,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture extA: %v", err)
	}
	defer func() { _ = extA.Close() }()
	extB, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ext-B", Dimension: gpu.Dim2D, Width: 8, Height: 4,
		Format: gpu.FormatRGBA8UnormSRGB, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture extB: %v", err)
	}
	defer func() { _ = extB.Close() }()

	dev.WriteTextureMip(extA, 0, 0, solidPixels(4, 4, [4]byte{250, 10, 10, 255}), 16)
	dev.WriteTextureMip(extB, 0, 0, solidPixels(8, 4, [4]byte{10, 250, 10, 255}), 32)

	releasedA, releasedB := 0, 0
	var cur render3d.VideoFrame
	src := &render3d.CallbackFrameSource{
		Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return cur, true, nil },
	}
	vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{Label: "ext-vt", AutoPlay: true})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}

	cur = render3d.VideoFrame{
		Width:    4, // omit Height only to verify independent dimension derivation from extA.Desc()
		Format:   render3d.VideoFrameExternal,
		External: extA,
		Sequence: 1,
		Release:  func() { releasedA++ },
	}
	if updated, err := vt.Update(0); err != nil || !updated {
		t.Fatalf("Update(extA) = (%v, %v)", updated, err)
	}
	if vt.Texture().Texture() != extA || vt.Texture().Owned() || vt.Width() != 4 || vt.Height() != 4 || vt.Generation() != 1 {
		t.Fatalf("extA metadata unexpected: sameTex=%v owned=%v %dx%d gen=%d", vt.Texture().Texture() == extA, vt.Texture().Owned(), vt.Width(), vt.Height(), vt.Generation())
	}
	// Zero-copy external wrap must add zero bytes to Resources().
	texB, bufB := render3d.ResourceTotals()
	if texB != baseTexBytes || bufB != baseBufBytes {
		t.Fatalf("zero-copy external frame added to ResourceTotals: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, texB, bufB)
	}

	// Duplicate external frame -> zero switch, zero release.
	if updated, err := vt.Update(time.Millisecond); err != nil || updated || releasedA != 0 {
		t.Fatalf("duplicate extA Update = (%v, %v) releasedA=%d", updated, err, releasedA)
	}

	// Switch to extB inside UpdatePass: extA's Release must defer until BeginFrame/Close!
	frame := dev.BeginFrame(time.Time{})
	cur = render3d.VideoFrame{
		Format:   render3d.VideoFrameExternal,
		External: extB,
		Sequence: 2,
		Release:  func() { releasedB++ },
	}
	if updated, err := vt.UpdatePass(frame, time.Millisecond); err != nil || !updated {
		dev.EndFrame(frame)
		t.Fatalf("UpdatePass(extB) = (%v, %v)", updated, err)
	}
	if releasedA != 0 {
		t.Fatalf("extA released mid-encoder before BeginFrame: releasedA=%d", releasedA)
	}
	dev.EndFrame(frame)
	if vt.Texture().Texture() != extB || vt.Width() != 8 || vt.Height() != 4 || vt.Generation() != 2 {
		t.Fatalf("extB metadata unexpected: sameTex=%v %dx%d gen=%d", vt.Texture().Texture() == extB, vt.Width(), vt.Height(), vt.Generation())
	}
	vt.BeginFrame()
	if releasedA != 1 {
		t.Fatalf("extA not released on BeginFrame: releasedA=%d", releasedA)
	}

	// 2. ExternalOwned=true texture is closed automatically when replaced or on Close().
	ownedExt1, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "owned-ext-1", Dimension: gpu.Dim2D, Width: 4, Height: 4,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture ownedExt1: %v", err)
	}
	cur = render3d.VideoFrame{
		Format:        render3d.VideoFrameExternal,
		External:      ownedExt1,
		ExternalOwned: true,
		Sequence:      3,
	}
	if updated, err := vt.Update(time.Millisecond); err != nil || !updated || releasedB != 1 {
		t.Fatalf("Update(ownedExt1) = (%v, %v) releasedB=%d", updated, err, releasedB)
	}

	// 3. External hardware-decoded NV12 plane pair (External R8 + ExternalUV RG8) converted on GPU.
	extY, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ext-nv12-y", Dimension: gpu.Dim2D, Width: 4, Height: 4,
		Format: gpu.FormatR8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture extY: %v", err)
	}
	extUV, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ext-nv12-uv", Dimension: gpu.Dim2D, Width: 2, Height: 2,
		Format: gpu.FormatRG8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture extUV: %v", err)
	}
	yByte, uByte, vByte := encodeRGBToYUVBytes(40, 210, 90, render3d.VideoColorBT709, render3d.VideoRangeLimited)
	dev.WriteTextureMip(extY, 0, 0, makeBytesRepeat(16, yByte), 4)
	dev.WriteTextureMip(extUV, 0, 0, []byte{uByte, vByte, uByte, vByte, uByte, vByte, uByte, vByte}, 4)

	cur = render3d.VideoFrame{
		Format:        render3d.VideoFrameExternal,
		External:      extY,
		ExternalUV:    extUV,
		ExternalOwned: true,
		ColorSpace:    render3d.VideoColorBT709,
		ColorRange:    render3d.VideoRangeLimited,
		Sequence:      4,
	}
	if updated, err := vt.Update(time.Millisecond); err != nil || !updated {
		t.Fatalf("Update(extNV12) = (%v, %v)", updated, err)
	}
	if ownedExt1.Valid() {
		t.Fatal("replaced ExternalOwned texture ownedExt1 was not closed")
	}
	gotNV12 := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)
	ref := render3d.VideoYUVToRGB(yByte, uByte, vByte, render3d.VideoColorBT709, render3d.VideoRangeLimited)
	if absDiffByte(gotNV12[0], byte(math.Round(float64(ref[0])*255))) > 1 ||
		absDiffByte(gotNV12[1], byte(math.Round(float64(ref[1])*255))) > 1 ||
		absDiffByte(gotNV12[2], byte(math.Round(float64(ref[2])*255))) > 1 {
		t.Fatalf("external NV12 converted pixel = %v, want ~[%v %v %v]", gotNV12[:4], ref[0]*255, ref[1]*255, ref[2]*255)
	}

	// Close releases owned external NV12 planes and all Resources(), while caller-owned extA/extB remain valid!
	if err := vt.Close(); err != nil {
		t.Fatalf("vt.Close: %v", err)
	}
	if extY.Valid() || extUV.Valid() {
		t.Fatal("ExternalOwned NV12 textures were not closed on vt.Close()")
	}
	if !extA.Valid() || !extB.Valid() {
		t.Fatal("caller-owned extA/extB were unexpectedly closed by vt.Close()")
	}
	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked after external tests: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func makeBytesRepeat(n int, b byte) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

func TestVideoTextureDynamicResolutionChangeAndScopeLifecycle(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	root := core.NewRoot(core.RootOptions{})
	t.Cleanup(root.Dispose)
	scope := root.Child()

	var cur render3d.VideoFrame
	src := &render3d.CallbackFrameSource{
		Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return cur, true, nil },
	}
	vt, err := render3d.NewVideoTexture(scope, dev, src, render3d.VideoTextureOptions{
		Label:    "dyn-res",
		SRGB:     true,
		Mipmaps:  true,
		AutoPlay: true,
	})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}

	sizes := [][2]uint32{{4, 4}, {8, 6}, {16, 16}, {4, 4}}
	var prevGen uint64
	for i, sz := range sizes {
		w, h := sz[0], sz[1]
		if i%2 == 0 {
			cur = render3d.VideoFrame{
				Width:    w,
				Height:   h,
				Format:   render3d.VideoFrameRGBA8,
				Sequence: uint64(i + 1),
				Data:     solidPixels(int(w), int(h), [4]byte{byte(40 + i*50), 120, 200, 255}),
			}
		} else {
			yB, uB, vB := encodeRGBToYUVBytes(byte(40+i*50), 120, 200, render3d.VideoColorBT709, render3d.VideoRangeLimited)
			cur = makeSolidNV12Frame(w, h, yB, uB, vB, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, uint64(i+1), time.Duration(i)*time.Millisecond)
		}
		if updated, err := vt.Update(time.Millisecond); err != nil || !updated {
			t.Fatalf("resize %d (%dx%d) Update = (%v, %v)", i, w, h, updated, err)
		}
		if vt.Width() != w || vt.Height() != h || vt.Texture().Width() != w || vt.Texture().Height() != h {
			t.Fatalf("resize %d dims = %dx%d, want %dx%d", i, vt.Width(), vt.Height(), w, h)
		}
		if vt.Generation() <= prevGen {
			t.Fatalf("resize %d did not increment Generation (%d -> %d)", i, prevGen, vt.Generation())
		}
		prevGen = vt.Generation()
	}

	// Verify Resources() does NOT retain previous 16x16 texture after resizing back down to 4x4.
	texAfterSmall, _ := render3d.ResourceTotals()
	// 4x4 RGBA8 mip chain is only 84 bytes; 16x16 mip chain would be > 1300 bytes!
	if texAfterSmall-baseTexBytes > 256 {
		t.Fatalf("stale large texture leaked in Resources() after shrink to 4x4: delta=%d bytes", texAfterSmall-baseTexBytes)
	}

	// Disposing the owning *core.Scope automatically closes VideoTexture and releases all Resources().
	scope.Dispose()
	if vt.Valid() || vt.Texture() != nil {
		t.Fatalf("VideoTexture still valid after scope.Dispose: valid=%v tex=%v", vt.Valid(), vt.Texture())
	}
	if _, err := vt.Update(time.Millisecond); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("Update after scope.Dispose = %v, want ErrInvalidVideoTexture", err)
	}
	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked after scope.Dispose: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}

	// Creating a VideoTexture with an already-disposed scope must fail cleanly.
	if _, err := render3d.NewVideoTexture(scope, dev, src, render3d.VideoTextureOptions{}); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewVideoTexture(disposed scope) = %v, want ErrInvalidVideoTexture", err)
	}
	if _, err := render3d.ImportExternalTexture(scope, dev, gpu.ExternalTextureDesc{}); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("ImportExternalTexture(disposed scope) = %v, want ErrInvalidVideoTexture", err)
	}
}

func TestVideoTextureGPUMipmapsNativeAndFallback(t *testing.T) {
	modes := []struct {
		name     string
		features *gpu.Features
	}{
		{"native-mipgen", nil},
		{"shader-fallback-mipgen", &gpu.Features{Depth32Float: true}},
	}

	for _, mode := range modes {
		t.Run(mode.name, func(t *testing.T) {
			var sr *gpu.SoftwareRenderer
			if mode.features == nil {
				sr = gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
			} else {
				sr = gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: new(*mode.features)})
			}
			t.Cleanup(sr.Close)
			dev := sr.Device()

			baseTexBytes, baseBufBytes := render3d.ResourceTotals()

			var cur render3d.VideoFrame
			src := &render3d.CallbackFrameSource{
				Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return cur, true, nil },
			}
			vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{
				Label:    "video-mips",
				SRGB:     true,
				Mipmaps:  true,
				AutoPlay: true,
			})
			if err != nil {
				t.Fatalf("NewVideoTexture: %v", err)
			}

			// Frame 1: 4x4 sRGB black/white checkerboard RGBA8 via UpdatePass inside BeginFrame/EndFrame.
			bw := make([]byte, 4*4*4)
			for y := range 4 {
				for x := range 4 {
					off := (y*4 + x) * 4
					if (x+y)%2 == 0 {
						bw[off], bw[off+1], bw[off+2], bw[off+3] = 255, 255, 255, 255
					} else {
						bw[off+3] = 255
					}
				}
			}
			cur = render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameRGBA8, Sequence: 1, Data: bw}
			frame1 := dev.BeginFrame(time.Time{})
			if updated, err := vt.UpdatePass(frame1, 0); err != nil || !updated {
				dev.EndFrame(frame1)
				t.Fatalf("UpdatePass RGBA8 mips: updated=%v err=%v", updated, err)
			}
			dev.EndFrame(frame1)
			if vt.Texture().MipLevels() != 3 {
				t.Fatalf("MipLevels = %d, want 3", vt.Texture().MipLevels())
			}
			mip2 := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 2)
			// 50/50 linear average of 0 and 1 is 0.5 -> sRGB ~188.
			if len(mip2) != 4 || mip2[0] < 185 || mip2[0] > 190 || mip2[3] != 255 {
				t.Fatalf("RGBA8 sRGB mip 2 = %v, want ~[188 188 188 255]", mip2)
			}

			// Frame 2: 4x4 NV12 solid red via UpdatePass inside BeginFrame/EndFrame -> mip 2 must update to red!
			yR, uR, vR := encodeRGBToYUVBytes(255, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited)
			cur = makeSolidNV12Frame(4, 4, yR, uR, vR, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 2, time.Millisecond)
			vt.BeginFrame()
			frame2 := dev.BeginFrame(time.Time{})
			if updated, err := vt.UpdatePass(frame2, time.Millisecond); err != nil || !updated {
				dev.EndFrame(frame2)
				t.Fatalf("UpdatePass NV12 mips: updated=%v err=%v", updated, err)
			}
			dev.EndFrame(frame2)
			mip2 = readTexMipSync(t, dev, sr, vt.Texture().Texture(), 2)
			if mip2[0] < 250 || mip2[1] > 5 || mip2[2] > 5 || mip2[3] != 255 {
				t.Fatalf("NV12 mip 2 after red frame = %v, want ~[255 0 0 255]", mip2)
			}

			// Frame 3: 4x4 I420 solid green via standalone Update -> mip 2 must update to green!
			yG, uG, vG := encodeRGBToYUVBytes(0, 255, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited)
			cur = makeSolidI420Frame(4, 4, yG, uG, vG, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 3, 2*time.Millisecond)
			if updated, err := vt.Update(time.Millisecond); err != nil || !updated {
				t.Fatalf("Update I420 mips: updated=%v err=%v", updated, err)
			}
			mip2 = readTexMipSync(t, dev, sr, vt.Texture().Texture(), 2)
			if mip2[0] > 5 || mip2[1] < 250 || mip2[2] > 5 || mip2[3] != 255 {
				t.Fatalf("I420 mip 2 after green frame = %v, want ~[0 255 0 255]", mip2)
			}

			if err := vt.Close(); err != nil {
				t.Fatalf("vt.Close: %v", err)
			}
			endTexBytes, endBufBytes := render3d.ResourceTotals()
			if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
				t.Fatalf("ResourceTotals leaked after mip tests: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
			}
		})
	}
}

func TestVideoTextureOn3DPBRMeshAndEquirectangularSkybox(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	// Build a 2-frame NV12 video stream:
	//   Frame 0: vivid red
	//   Frame 1: vivid blue
	yRed, uRed, vRed := encodeRGBToYUVBytes(240, 20, 20, render3d.VideoColorBT709, render3d.VideoRangeLimited)
	yBlue, uBlue, vBlue := encodeRGBToYUVBytes(20, 40, 240, render3d.VideoColorBT709, render3d.VideoRangeLimited)
	seqSrc, err := render3d.NewFrameSequenceSource([]render3d.VideoFrame{
		makeSolidNV12Frame(8, 8, yRed, uRed, vRed, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 1, 0),
		makeSolidNV12Frame(8, 8, yBlue, uBlue, vBlue, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 2, 100*time.Millisecond),
	}, 10)
	if err != nil {
		t.Fatalf("NewFrameSequenceSource: %v", err)
	}

	vt, err := render3d.NewVideoTexture(nil, dev, seqSrc, render3d.VideoTextureOptions{
		Label:    "pbr-video",
		SRGB:     true,
		AutoPlay: true,
	})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}
	defer func() { _ = vt.Close() }()

	// Upload initial frame 0 so vt.Texture() is live before binding to GPUMaterial.
	if updated, err := vt.Update(0); err != nil || !updated {
		t.Fatalf("initial Update(0) = (%v, %v)", updated, err)
	}

	// 1. Render VideoTexture.Texture() on a 3D PBR quad mesh (BaseColorTexture).
	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer func() { _ = camBuf.Close() }()

	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	defer func() { _ = defaults.Close() }()

	matPipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
		Label:       "vid-pbr-pipe",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}
	defer func() { _ = matPipe.Close() }()

	mat := render3d.DefaultMaterial()
	mat.BaseColorTexture = vt.Texture()
	gpuMat, err := render3d.NewGPUMaterial(nil, dev, defaults, mat, render3d.MaterialUpload{Label: "vid-pbr-mat"})
	if err != nil {
		t.Fatalf("NewGPUMaterial: %v", err)
	}
	defer func() { _ = gpuMat.Close() }()

	planeMesh, err := render3d.UploadMesh(nil, dev, texturedQuadMesh(-2, -2, 2, 2, 0, 0, 1, 1), render3d.MeshUpload{Label: "vid-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer func() { _ = planeMesh.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	renderQuad := func() [4]byte {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetPipeline(matPipe)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(render3d.MaterialGroup, gpuMat.BindGroup())
		planeMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		c := sr.Image().RGBAAt(size/2, size/2)
		return [4]byte{c.R, c.G, c.B, c.A}
	}

	pxMeshFrame0 := renderQuad()
	if pxMeshFrame0[0] <= pxMeshFrame0[2]+80 || pxMeshFrame0[0] < 100 {
		t.Fatalf("PBR mesh frame 0 (red video) center pixel = %v, want strongly red-dominant", pxMeshFrame0)
	}

	// Advance inside a live BeginFrame/EndFrame pass to Frame 1 (blue) WITHOUT rebuilding gpuMat!
	vt.BeginFrame()
	frame := dev.BeginFrame(time.Time{})
	if updated, err := vt.UpdatePass(frame, 120*time.Millisecond); err != nil || !updated {
		dev.EndFrame(frame)
		t.Fatalf("UpdatePass frame 1 = (%v, %v)", updated, err)
	}
	pass := frame.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(matPipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(render3d.MaterialGroup, gpuMat.BindGroup())
	planeMesh.Draw(pass)
	pass.End()
	dev.EndFrame(frame)
	sr.WaitIdle()

	cMeshFrame1 := sr.Image().RGBAAt(size/2, size/2)
	pxMeshFrame1 := [4]byte{cMeshFrame1.R, cMeshFrame1.G, cMeshFrame1.B, cMeshFrame1.A}
	if pxMeshFrame1[2] <= pxMeshFrame1[0]+80 || pxMeshFrame1[2] < 100 {
		t.Fatalf("PBR mesh frame 1 (blue video) center pixel = %v, want strongly blue-dominant", pxMeshFrame1)
	}

	// 2. Render an equirectangular 360-degree video skybox using EquirectangularSkyboxPipeline.
	// Frame 0: upper hemisphere (v < 0.5, +Y zenith) bright green, lower hemisphere (v >= 0.5, -Y nadir) bright magenta.
	// Frame 1: swapped (upper hemisphere bright cyan, lower hemisphere bright yellow).
	makeHemispherePano := func(top, bottom [4]byte, seq uint64, pts time.Duration) render3d.VideoFrame {
		const pw, ph = 16, 8
		pix := make([]byte, pw*ph*4)
		for y := range ph {
			col := top
			if y >= ph/2 {
				col = bottom
			}
			for x := range pw {
				copy(pix[(y*pw+x)*4:], col[:])
			}
		}
		return render3d.VideoFrame{
			Width:    pw,
			Height:   ph,
			Format:   render3d.VideoFrameRGBA8,
			Sequence: seq,
			PTS:      pts,
			Data:     pix,
		}
	}

	skySrc, err := render3d.NewFrameSequenceSource([]render3d.VideoFrame{
		makeHemispherePano([4]byte{20, 235, 30, 255}, [4]byte{230, 20, 220, 255}, 1, 0),
		makeHemispherePano([4]byte{20, 220, 240, 255}, [4]byte{240, 230, 20, 255}, 2, 100*time.Millisecond),
	}, 10)
	if err != nil {
		t.Fatalf("NewFrameSequenceSource sky: %v", err)
	}
	skyVT, err := render3d.NewVideoTexture(nil, dev, skySrc, render3d.VideoTextureOptions{
		Label:    "sky-video",
		SRGB:     false, // display-encoded UNORM directly into UNORM framebuffer
		AutoPlay: true,
	})
	if err != nil {
		t.Fatalf("NewVideoTexture sky: %v", err)
	}
	if updated, err := skyVT.Update(0); err != nil || !updated {
		t.Fatalf("skyVT Update(0) = (%v, %v)", updated, err)
	}

	skyPipe, err := render3d.NewEquirectangularSkyboxPipeline(nil, dev, render3d.SkyboxPipelineDesc{
		Label:       "equirect-video-sky",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewEquirectangularSkyboxPipeline: %v", err)
	}
	skyBG, err := skyPipe.BindTexture(nil, skyVT.Texture())
	if err != nil {
		t.Fatalf("skyPipe.BindTexture: %v", err)
	}

	renderSkyLooking := func(target math3d.Vec3) [4]byte {
		skyCam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 1, 0.1, 100)
		skyCam.LookAt(target, math3d.Vec3{Z: 1})
		skyPipe.WriteCamera(skyCam)
		enc := dev.BeginEncoder()
		p := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		skyPipe.Draw(p, skyBG)
		p.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		c := sr.Image().RGBAAt(size/2, size/2)
		return [4]byte{c.R, c.G, c.B, c.A}
	}

	// Frame 0: looking +Y hits green zenith; looking -Y hits magenta nadir.
	pxZenith0 := renderSkyLooking(math3d.Vec3{Y: 1})
	if pxZenith0[1] < 200 || pxZenith0[0] > 50 || pxZenith0[2] > 50 {
		t.Fatalf("equirect skybox frame 0 +Y zenith = %v, want green", pxZenith0)
	}
	pxNadir0 := renderSkyLooking(math3d.Vec3{Y: -1})
	if pxNadir0[0] < 200 || pxNadir0[2] < 200 || pxNadir0[1] > 50 {
		t.Fatalf("equirect skybox frame 0 -Y nadir = %v, want magenta", pxNadir0)
	}

	// Advance sky video to Frame 1 -> looking +Y now hits cyan, looking -Y hits yellow!
	if updated, err := skyVT.Update(120 * time.Millisecond); err != nil || !updated {
		t.Fatalf("skyVT Update(120ms) = (%v, %v)", updated, err)
	}
	pxZenith1 := renderSkyLooking(math3d.Vec3{Y: 1})
	if pxZenith1[1] < 200 || pxZenith1[2] < 200 || pxZenith1[0] > 50 {
		t.Fatalf("equirect skybox frame 1 +Y zenith = %v, want cyan", pxZenith1)
	}
	pxNadir1 := renderSkyLooking(math3d.Vec3{Y: -1})
	if pxNadir1[0] < 200 || pxNadir1[1] < 200 || pxNadir1[2] > 50 {
		t.Fatalf("equirect skybox frame 1 -Y nadir = %v, want yellow", pxNadir1)
	}

	// Verify EquirectangularSkyboxPipeline ToneMap + ReversedZ compilation and scope-driven cleanup.
	skyScopeRoot := core.NewRoot(core.RootOptions{})
	t.Cleanup(skyScopeRoot.Dispose)
	skyScope := skyScopeRoot.Child()
	tmSkyPipe, err := render3d.NewEquirectangularSkyboxPipeline(skyScope, dev, render3d.SkyboxPipelineDesc{
		Label:       "equirect-video-sky-tm-revz",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		ToneMap:     true,
		ReversedZ:   true,
	})
	if err != nil {
		t.Fatalf("NewEquirectangularSkyboxPipeline(ToneMap+ReversedZ): %v", err)
	}
	if tmSkyPipe.Pipeline() == nil || tmSkyPipe.Layout() == nil || !tmSkyPipe.Valid() {
		t.Fatal("ToneMap+ReversedZ equirect skybox pipeline missing handles")
	}
	tmSkyPipe.SetDevice(dev)
	skyScope.Dispose()
	if tmSkyPipe.Valid() {
		t.Fatal("equirect skybox pipeline still valid after scope.Dispose()")
	}
	if _, err := skyPipe.BindTexture(skyScope, skyVT.Texture()); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("BindTexture(disposed scope) = %v, want ErrInvalidVideoTexture", err)
	}

	// Clean up everything and verify zero leaked GPU resources.
	_ = skyBG.Close()
	_ = skyPipe.Close()
	_ = skyVT.Close()
	_ = vt.Close()
	_ = planeMesh.Close()
	_ = gpuMat.Close()
	_ = matPipe.Close()
	_ = defaults.Close()
	_ = camBuf.Close()

	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked after 3D mesh + skybox test: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func TestVideoTextureValidationErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Frame validation errors.
	badFrames := []struct {
		name  string
		frame render3d.VideoFrame
	}{
		{"zero dims RGBA8", render3d.VideoFrame{Width: 0, Height: 4, Format: render3d.VideoFrameRGBA8, Data: make([]byte, 16)}},
		{"short RGBA8", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameRGBA8, Data: make([]byte, 10)}},
		{"short NV12 Y", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameNV12, Data: make([]byte, 4), UV: make([]byte, 8)}},
		{"short NV12 UV", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameNV12, Data: make([]byte, 16), UV: make([]byte, 2)}},
		{"short I420 U", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameI420, Data: make([]byte, 16), U: make([]byte, 1), V: make([]byte, 4)}},
		{"short I420 V", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameI420, Data: make([]byte, 16), U: make([]byte, 4), V: make([]byte, 1)}},
		{"nil external", render3d.VideoFrame{Format: render3d.VideoFrameExternal}},
		{"invalid format", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameFormat(99)}},
		{"invalid color space", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameRGBA8, ColorSpace: render3d.VideoColorSpace(9), Data: make([]byte, 64)}},
		{"invalid color range", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameRGBA8, ColorRange: render3d.VideoColorRange(9), Data: make([]byte, 64)}},
	}
	for _, tc := range badFrames {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.frame.Validate(); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
				t.Fatalf("Validate(%s) = %v, want ErrInvalidVideoTexture", tc.name, err)
			}
		})
	}

	// Constructor validation errors.
	src := &render3d.CallbackFrameSource{}
	if _, err := render3d.NewVideoTexture(nil, dev, nil, render3d.VideoTextureOptions{}); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewVideoTexture(nil source) = %v, want ErrInvalidVideoTexture", err)
	}
	if _, err := render3d.NewVideoTexture(nil, nil, src, render3d.VideoTextureOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewVideoTexture(nil dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{PlaybackRate: -1}); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewVideoTexture(negative rate) = %v, want ErrInvalidVideoTexture", err)
	}
	if _, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{PlaybackRate: math.NaN()}); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewVideoTexture(NaN rate) = %v, want ErrInvalidVideoTexture", err)
	}

	// FrameSequenceSource errors.
	if _, err := render3d.NewFrameSequenceSource(nil, 30); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewFrameSequenceSource(empty) = %v, want ErrInvalidVideoTexture", err)
	}
	if _, err := render3d.NewFrameSequenceSource([]render3d.VideoFrame{{}}, -5); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewFrameSequenceSource(neg fps) = %v, want ErrInvalidVideoTexture", err)
	}
	if _, err := render3d.NewFrameSequenceSource([]render3d.VideoFrame{{PTS: 2 * time.Second}, {PTS: 1 * time.Second}}, 0); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewFrameSequenceSource(decreasing PTS) = %v, want ErrInvalidVideoTexture", err)
	}

	// UpdatePass nil target rejection.
	vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}
	if _, err := vt.UpdatePass(nil, 0); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("UpdatePass(nil) = %v, want ErrInvalidDescriptor", err)
	}
	var nilEnc *gpu.Encoder
	if _, err := vt.UpdatePass(nilEnc, 0); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("UpdatePass(typed nil enc) = %v, want ErrInvalidDescriptor", err)
	}
	_ = vt.Close()

	// Nil receiver safety.
	var nilVT *render3d.VideoTexture
	nilVT.Play()
	nilVT.Pause()
	nilVT.Stop()
	nilVT.SetLoop(true)
	nilVT.BeginFrame()
	if nilVT.Valid() || nilVT.HasFrame() || nilVT.Texture() != nil || nilVT.Loop() || nilVT.PlaybackRate() != 0 || nilVT.Close() != nil {
		t.Fatal("nil VideoTexture behaved unexpectedly")
	}
	if _, err := nilVT.Update(0); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("nil.Update = %v, want ErrInvalidVideoTexture", err)
	}
	if err := nilVT.Seek(0); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("nil.Seek = %v, want ErrInvalidVideoTexture", err)
	}

	// EquirectangularSkyboxPipeline nil / invalid checks.
	var nilSky *render3d.EquirectangularSkyboxPipeline
	nilSky.WriteCamera(nil)
	nilSky.Draw(nil, nil)
	if nilSky.Valid() || nilSky.Close() != nil {
		t.Fatal("nil EquirectangularSkyboxPipeline behaved unexpectedly")
	}
	if _, err := render3d.NewEquirectangularSkyboxPipeline(nil, nil, render3d.SkyboxPipelineDesc{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewEquirectangularSkyboxPipeline(nil dev) = %v, want ErrDeviceLost", err)
	}

	// Negative and too-small strides.
	strideCases := []struct {
		name  string
		frame render3d.VideoFrame
	}{
		{"negative RGBA8 stride", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameRGBA8, Stride: -16, Data: make([]byte, 64)}},
		{"too-small RGBA8 stride", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameRGBA8, Stride: 8, Data: make([]byte, 64)}},
		{"negative NV12 Y stride", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameNV12, Stride: -4, Data: make([]byte, 16), UV: make([]byte, 8)}},
		{"too-small NV12 UV stride", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameNV12, Data: make([]byte, 16), UV: make([]byte, 8), UVStride: 2}},
		{"negative I420 U stride", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameI420, Data: make([]byte, 16), U: make([]byte, 4), UStride: -2, V: make([]byte, 4)}},
		{"too-small I420 V stride", render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameI420, Data: make([]byte, 16), U: make([]byte, 4), V: make([]byte, 4), VStride: 1}},
	}
	for _, tc := range strideCases {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.frame.Validate(); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
				t.Fatalf("Validate(%s) = %v, want ErrInvalidVideoTexture", tc.name, err)
			}
		})
	}

	// External texture validation: mismatched dims, closed texture, depth-stencil, and non-filterable float32.
	validExt, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ext-valid", Dimension: gpu.Dim2D, Width: 4, Height: 4,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture validExt: %v", err)
	}
	if err := (render3d.VideoFrame{Width: 8, Height: 4, Format: render3d.VideoFrameExternal, External: validExt}).Validate(); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("mismatched external dims = %v, want ErrInvalidVideoTexture", err)
	}
	_ = validExt.Close()
	if err := (render3d.VideoFrame{Format: render3d.VideoFrameExternal, External: validExt}).Validate(); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("closed external texture = %v, want ErrInvalidVideoTexture", err)
	}

	for _, badFmt := range []gpu.TextureFormat{gpu.FormatDepth24Plus, gpu.FormatDepth32Float, gpu.FormatR32Float, gpu.FormatRGBA32Float} {
		if !badFmt.IsDepthStencil() && !dev.SupportsFormat(badFmt) {
			continue
		}
		badTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
			Label: "ext-bad-fmt", Dimension: gpu.Dim2D, Width: 4, Height: 4,
			Format: badFmt, Usage: gpu.TextureSampled,
		})
		if err != nil {
			continue
		}
		err = (render3d.VideoFrame{Format: render3d.VideoFrameExternal, External: badTex}).Validate()
		_ = badTex.Close()
		if !errors.Is(err, render3d.ErrInvalidVideoTexture) {
			t.Fatalf("external texture with format %s = %v, want ErrInvalidVideoTexture", badFmt, err)
		}
	}
}

func TestVideoTextureSameTargetAndBatchedMultiEncoderUpdatePass(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	var cur render3d.VideoFrame
	src := &render3d.CallbackFrameSource{
		Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return cur, true, nil },
	}
	vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{
		Label:    "same-target-test",
		AutoPlay: true,
	})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}

	red := [4]byte{235, 25, 20, 255}
	green := [4]byte{20, 230, 35, 255}
	blue := [4]byte{25, 40, 235, 255}
	yRed, uRed, vRed := encodeRGBToYUVBytes(red[0], red[1], red[2], render3d.VideoColorBT709, render3d.VideoRangeLimited)
	yBlue, uBlue, vBlue := encodeRGBToYUVBytes(blue[0], blue[1], blue[2], render3d.VideoColorBT709, render3d.VideoRangeLimited)

	// 1. Same *gpu.Frame target: NV12 red followed by same-size RGBA8 green MUST isolate targets
	// so the newer RGBA8 green frame is NOT overwritten by the earlier NV12 pass during Submit.
	frame := dev.BeginFrame(time.Time{})
	cur = makeSolidNV12Frame(4, 4, yRed, uRed, vRed, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 1, 0)
	if updated, err := vt.UpdatePass(frame, 0); err != nil || !updated {
		dev.EndFrame(frame)
		t.Fatalf("UpdatePass #1 (NV12) = (%v, %v)", updated, err)
	}
	texNV12 := vt.Texture()
	gen1 := vt.Generation()

	cur = render3d.VideoFrame{
		Width:    4,
		Height:   4,
		Format:   render3d.VideoFrameRGBA8,
		Sequence: 2,
		Data:     solidPixels(4, 4, green),
	}
	if updated, err := vt.UpdatePass(frame, time.Millisecond); err != nil || !updated {
		dev.EndFrame(frame)
		t.Fatalf("UpdatePass #2 (RGBA8 same size) = (%v, %v)", updated, err)
	}
	texRGBA := vt.Texture()
	gen2 := vt.Generation()
	if gen2 <= gen1 || texRGBA == texNV12 {
		dev.EndFrame(frame)
		t.Fatalf("same-target second upload did not isolate output texture: gen %d->%d samePtr=%v", gen1, gen2, texRGBA == texNV12)
	}
	if !texNV12.Valid() {
		dev.EndFrame(frame)
		t.Fatal("earlier same-frame texture closed mid-frame before EndFrame")
	}

	// Same-frame resize (4x4 -> 8x8) inside the same BeginFrame/EndFrame keeps previous handles alive until EndFrame/BeginFrame.
	cur = render3d.VideoFrame{
		Width:    8,
		Height:   8,
		Format:   render3d.VideoFrameRGBA8,
		Sequence: 3,
		Data:     solidPixels(8, 8, blue),
	}
	if updated, err := vt.UpdatePass(frame, time.Millisecond); err != nil || !updated {
		dev.EndFrame(frame)
		t.Fatalf("UpdatePass #3 (resize 8x8) = (%v, %v)", updated, err)
	}
	tex8x8 := vt.Texture()
	if !texNV12.Valid() || !texRGBA.Valid() || !tex8x8.Valid() {
		dev.EndFrame(frame)
		t.Fatal("same-frame textures closed prematurely before EndFrame")
	}
	dev.EndFrame(frame)
	sr.WaitIdle()

	// Verify ALL three textures produced their exact intended colors without Ops-vs-Passes clobbering!
	gotNV12 := readTexMipSync(t, dev, sr, texNV12.Texture(), 0)
	if gotNV12[0] < 220 || gotNV12[1] > 40 || gotNV12[2] > 40 {
		t.Fatalf("same-frame NV12 texture = %v, want red", gotNV12[:4])
	}
	gotRGBA := readTexMipSync(t, dev, sr, texRGBA.Texture(), 0)
	if [4]byte{gotRGBA[0], gotRGBA[1], gotRGBA[2], gotRGBA[3]} != green {
		t.Fatalf("same-frame RGBA8 texture = %v, want %v (clobbered by NV12 pass?)", gotRGBA[:4], green)
	}
	got8x8 := readTexMipSync(t, dev, sr, tex8x8.Texture(), 0)
	if [4]byte{got8x8[0], got8x8[1], got8x8[2], got8x8[3]} != blue {
		t.Fatalf("same-frame 8x8 resize texture = %v, want %v", got8x8[:4], blue)
	}
	vt.BeginFrame()
	if texNV12.Valid() || texRGBA.Valid() {
		t.Fatal("retired same-frame textures were not reclaimed on BeginFrame()")
	}

	// 2. Batched multi-encoder: enc1 and enc2 submitted together via dev.Submit(cb1, cb2).
	// Retired resources from enc1 MUST NOT be auto-flushed when enc2 begins!
	enc1 := dev.BeginEncoder()
	cur = makeSolidNV12Frame(4, 4, yRed, uRed, vRed, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 4, 2*time.Millisecond)
	if updated, err := vt.UpdatePass(enc1, time.Millisecond); err != nil || !updated {
		t.Fatalf("UpdatePass(enc1) = (%v, %v)", updated, err)
	}
	enc1Tex := vt.Texture()
	cb1 := enc1.Finish()

	enc2 := dev.BeginEncoder()
	cur = makeSolidNV12Frame(4, 4, yBlue, uBlue, vBlue, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 5, 3*time.Millisecond)
	if updated, err := vt.UpdatePass(enc2, time.Millisecond); err != nil || !updated {
		t.Fatalf("UpdatePass(enc2) = (%v, %v)", updated, err)
	}
	enc2Tex := vt.Texture()
	if !enc1Tex.Valid() {
		t.Fatal("enc1 texture was closed before batched dev.Submit(cb1, cb2)")
	}
	cb2 := enc2.Finish()

	dev.Submit(cb1, cb2)
	sr.WaitIdle()

	px1 := readTexMipSync(t, dev, sr, enc1Tex.Texture(), 0)
	if px1[0] < 220 || px1[2] > 40 {
		t.Fatalf("batched enc1 output = %v, want red", px1[:4])
	}
	px2 := readTexMipSync(t, dev, sr, enc2Tex.Texture(), 0)
	if px2[2] < 220 || px2[0] > 40 {
		t.Fatalf("batched enc2 output = %v, want blue", px2[:4])
	}

	vt.BeginFrame()
	if enc1Tex.Valid() {
		t.Fatal("batched enc1 texture not released on BeginFrame()")
	}
	if err := vt.Close(); err != nil {
		t.Fatalf("vt.Close: %v", err)
	}
	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func TestVideoTexturePreserveExternalOnFailedUpdateAndOwnershipRetention(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	extA, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "ext-preserve", Dimension: gpu.Dim2D, Width: 4, Height: 4,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled | gpu.TextureCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateTexture extA: %v", err)
	}
	defer func() { _ = extA.Close() }()

	releasedA := 0
	var cur render3d.VideoFrame
	src := &render3d.CallbackFrameSource{
		Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return cur, true, nil },
	}
	vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{Label: "preserve-ext", AutoPlay: true})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}

	// Present extA.
	cur = render3d.VideoFrame{
		Format:   render3d.VideoFrameExternal,
		External: extA,
		Sequence: 1,
		Release:  func() { releasedA++ },
	}
	if updated, err := vt.Update(0); err != nil || !updated {
		t.Fatalf("Update(extA) = (%v, %v)", updated, err)
	}
	genA := vt.Generation()

	// 1. Subsequent CPU frame failing validation preserves extA intact.
	cur = render3d.VideoFrame{Width: 4, Height: 4, Format: render3d.VideoFrameRGBA8, Sequence: 2, Data: make([]byte, 4)}
	if updated, err := vt.Update(time.Millisecond); !errors.Is(err, render3d.ErrInvalidVideoTexture) || updated {
		t.Fatalf("invalid RGBA8 Update = (%v, %v), want (false, ErrInvalidVideoTexture)", updated, err)
	}
	if vt.Texture() == nil || vt.Texture().Texture() != extA || releasedA != 0 || vt.Generation() != genA {
		t.Fatalf("extA disturbed after validation failure: tex=%v releasedA=%d gen=%d", vt.Texture(), releasedA, vt.Generation())
	}

	// 2. Subsequent CPU frames (RGBA8, NV12, I420) failing GPU allocation (Width > MaxTextureDimension2D)
	// MUST preserve extA intact (retireExternalState deferred until after allocations succeed).
	tooWide := dev.Limits().MaxTextureDimension2D + 1
	tooWideCW := (tooWide + 1) / 2
	allocFailFrames := []render3d.VideoFrame{
		{Width: tooWide, Height: 1, Format: render3d.VideoFrameRGBA8, Sequence: 3, Data: make([]byte, int(tooWide)*4)},
		{Width: tooWide, Height: 1, Format: render3d.VideoFrameNV12, Sequence: 4, Data: make([]byte, int(tooWide)), UV: make([]byte, int(tooWideCW)*2)},
		{Width: tooWide, Height: 1, Format: render3d.VideoFrameI420, Sequence: 5, Data: make([]byte, int(tooWide)), U: make([]byte, int(tooWideCW)), V: make([]byte, int(tooWideCW))},
	}
	for _, f := range allocFailFrames {
		cur = f
		if updated, err := vt.Update(time.Millisecond); err == nil || updated {
			t.Fatalf("oversized %s (%dx1) Update = (%v, %v), want error", f.Format, tooWide, updated, err)
		}
		if vt.Texture() == nil || vt.Texture().Texture() != extA || releasedA != 0 || !extA.Valid() {
			t.Fatalf("extA retired on failed %s allocation: tex=%v releasedA=%d valid=%v", f.Format, vt.Texture(), releasedA, extA.Valid())
		}
	}

	// 3. Single-plane ExternalOwned=true MUST be preserved when re-presented with ExternalOwned=false.
	ownedSingle, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "owned-single", Dimension: gpu.Dim2D, Width: 4, Height: 4,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture ownedSingle: %v", err)
	}
	cur = render3d.VideoFrame{Format: render3d.VideoFrameExternal, External: ownedSingle, ExternalOwned: true, Sequence: 6}
	if updated, err := vt.Update(time.Millisecond); err != nil || !updated || releasedA != 1 {
		t.Fatalf("Update(ownedSingle true) = (%v, %v) releasedA=%d", updated, err, releasedA)
	}
	// Re-present same handle with ExternalOwned=false (different sequence).
	cur = render3d.VideoFrame{Format: render3d.VideoFrameExternal, External: ownedSingle, ExternalOwned: false, Sequence: 7}
	if updated, err := vt.Update(time.Millisecond); err != nil || !updated {
		t.Fatalf("Update(ownedSingle false) = (%v, %v)", updated, err)
	}
	// Replace with extA (caller-owned) -> ownedSingle MUST be closed!
	cur = render3d.VideoFrame{Format: render3d.VideoFrameExternal, External: extA, ExternalOwned: false, Sequence: 8}
	if updated, err := vt.Update(time.Millisecond); err != nil || !updated {
		t.Fatalf("Update(back to extA) = (%v, %v)", updated, err)
	}
	if ownedSingle.Valid() {
		t.Fatal("ownedSingle leaked after re-presentation with ExternalOwned=false")
	}

	// 4. Per-plane ExternalOwned preservation for external NV12 pairs.
	ownedY, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "owned-y", Dimension: gpu.Dim2D, Width: 4, Height: 4,
		Format: gpu.FormatR8Unorm, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture ownedY: %v", err)
	}
	ownedUV, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "owned-uv", Dimension: gpu.Dim2D, Width: 2, Height: 2,
		Format: gpu.FormatRG8Unorm, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture ownedUV: %v", err)
	}
	callerUV, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "caller-uv", Dimension: gpu.Dim2D, Width: 2, Height: 2,
		Format: gpu.FormatRG8Unorm, Usage: gpu.TextureSampled,
	})
	if err != nil {
		t.Fatalf("CreateTexture callerUV: %v", err)
	}
	defer func() { _ = callerUV.Close() }()

	cur = render3d.VideoFrame{
		Format: render3d.VideoFrameExternal, External: ownedY, ExternalUV: ownedUV,
		ExternalOwned: true, Sequence: 9,
	}
	if updated, err := vt.Update(time.Millisecond); err != nil || !updated {
		t.Fatalf("Update(ownedY+ownedUV) = (%v, %v)", updated, err)
	}
	// Keep ownedY while swapping UV to callerUV with ExternalOwned=false.
	cur = render3d.VideoFrame{
		Format: render3d.VideoFrameExternal, External: ownedY, ExternalUV: callerUV,
		ExternalOwned: false, Sequence: 10,
	}
	if updated, err := vt.Update(time.Millisecond); err != nil || !updated {
		t.Fatalf("Update(ownedY+callerUV) = (%v, %v)", updated, err)
	}
	if ownedUV.Valid() {
		t.Fatal("replaced ownedUV was not closed")
	}
	if !ownedY.Valid() || !callerUV.Valid() {
		t.Fatal("active ownedY or callerUV closed prematurely")
	}

	if err := vt.Close(); err != nil {
		t.Fatalf("vt.Close: %v", err)
	}
	if ownedY.Valid() {
		t.Fatal("ownedY was not closed on vt.Close() despite prior ExternalOwned=true")
	}
	if !callerUV.Valid() || !extA.Valid() {
		t.Fatal("caller-owned textures closed unexpectedly on vt.Close()")
	}
	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func TestVideoTextureOddDimensionChromaAlignment(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	// Build a non-solid 5x3 4:2:0 frame (chroma 3x2):
	// Chroma columns cx=0,1 (luma x=0..3) in top chroma row cy=0 (luma y=0..1) -> red.
	// Chroma column cx=2 (luma x=4) in top chroma row cy=0 -> blue.
	// Bottom chroma row cy=1 (luma y=2) -> green across all columns.
	yR, uR, vR := encodeRGBToYUVBytes(240, 20, 20, render3d.VideoColorBT709, render3d.VideoRangeLimited)
	yB, uB, vB := encodeRGBToYUVBytes(20, 30, 240, render3d.VideoColorBT709, render3d.VideoRangeLimited)
	yG, uG, vG := encodeRGBToYUVBytes(20, 230, 30, render3d.VideoColorBT709, render3d.VideoRangeLimited)

	const w, h, cw, ch = 5, 3, 3, 2
	yPlane := make([]byte, w*h)
	for row := range h {
		for col := range w {
			switch {
			case row == 2:
				yPlane[row*w+col] = yG
			case col == 4:
				yPlane[row*w+col] = yB
			default:
				yPlane[row*w+col] = yR
			}
		}
	}
	uPlane := []byte{uR, uR, uB, uG, uG, uG}
	vPlane := []byte{vR, vR, vB, vG, vG, vG}
	uvPlane := make([]byte, cw*ch*2)
	for i := range cw * ch {
		uvPlane[i*2] = uPlane[i]
		uvPlane[i*2+1] = vPlane[i]
	}

	frames := []render3d.VideoFrame{
		{Width: w, Height: h, Format: render3d.VideoFrameNV12, ColorSpace: render3d.VideoColorBT709, ColorRange: render3d.VideoRangeLimited, Sequence: 1, Data: yPlane, UV: uvPlane},
		{Width: w, Height: h, Format: render3d.VideoFrameI420, ColorSpace: render3d.VideoColorBT709, ColorRange: render3d.VideoRangeLimited, Sequence: 2, Data: yPlane, U: uPlane, V: vPlane},
	}

	for _, f := range frames {
		t.Run(f.Format.String(), func(t *testing.T) {
			src := &render3d.CallbackFrameSource{
				Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return f, true, nil },
			}
			vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{AutoPlay: true})
			if err != nil {
				t.Fatalf("NewVideoTexture: %v", err)
			}
			defer func() { _ = vt.Close() }()
			if updated, err := vt.Update(0); err != nil || !updated {
				t.Fatalf("Update = (%v, %v)", updated, err)
			}
			got := readTexMipSync(t, dev, sr, vt.Texture().Texture(), 0)
			pxAt := func(x, y int) [4]byte {
				off := (y*w + x) * 4
				return [4]byte{got[off], got[off+1], got[off+2], got[off+3]}
			}
			// Luma column x=3 belongs to chroma cx=1 (red). Unscaled UV (0.7 = 2.1/3) leaked past 2.0/3 into blue!
			px30 := pxAt(3, 0)
			if px30[0] <= px30[2]+60 {
				t.Fatalf("%s odd 5x3 (3,0) = %v, want red-dominant (aligned to chroma cx=1)", f.Format, px30)
			}
			// Luma column x=4 belongs to chroma cx=2 (blue).
			px40 := pxAt(4, 0)
			if px40[2] <= px40[0]+60 {
				t.Fatalf("%s odd 5x3 (4,0) = %v, want blue-dominant (aligned to chroma cx=2)", f.Format, px40)
			}
			// Luma row y=1 belongs to chroma cy=0 (red at x=0); row y=2 belongs to chroma cy=1 (green at x=0).
			px01 := pxAt(0, 1)
			if px01[0] <= px01[1]+60 {
				t.Fatalf("%s odd 5x3 (0,1) = %v, want red-dominant (aligned to chroma cy=0)", f.Format, px01)
			}
			px02 := pxAt(0, 2)
			if px02[1] <= px02[0]+60 {
				t.Fatalf("%s odd 5x3 (0,2) = %v, want green-dominant (aligned to chroma cy=1)", f.Format, px02)
			}
		})
	}

	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func TestVideoTextureColorSpaceRangeDedupAndCloseZeroDims(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cur := makeSolidNV12Frame(4, 4, 81, 90, 240, 0, 0, render3d.VideoColorBT601, render3d.VideoRangeLimited, 0, 0)
	src := &render3d.CallbackFrameSource{
		Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return cur, true, nil },
	}
	vt, err := render3d.NewVideoTexture(nil, dev, src, render3d.VideoTextureOptions{AutoPlay: true})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}

	if updated, err := vt.Update(0); err != nil || !updated || vt.UploadedFrames() != 1 {
		t.Fatalf("first Update = (%v, %v) uploads=%d", updated, err, vt.UploadedFrames())
	}
	// Identical PTS=0, Sequence=0, ColorSpace, ColorRange -> deduplicated.
	if updated, err := vt.Update(0); err != nil || updated || vt.UploadedFrames() != 1 {
		t.Fatalf("duplicate Update = (%v, %v) uploads=%d", updated, err, vt.UploadedFrames())
	}
	// Toggling ColorSpace on the same PTS=0, Sequence=0 MUST trigger reconversion.
	cur.ColorSpace = render3d.VideoColorBT709
	if updated, err := vt.Update(0); err != nil || !updated || vt.UploadedFrames() != 2 {
		t.Fatalf("ColorSpace toggle Update = (%v, %v) uploads=%d", updated, err, vt.UploadedFrames())
	}
	// Toggling ColorRange on the same PTS=0, Sequence=0 MUST trigger reconversion.
	cur.ColorRange = render3d.VideoRangeFull
	if updated, err := vt.Update(0); err != nil || !updated || vt.UploadedFrames() != 3 {
		t.Fatalf("ColorRange toggle Update = (%v, %v) uploads=%d", updated, err, vt.UploadedFrames())
	}

	if vt.Width() != 4 || vt.Height() != 4 {
		t.Fatalf("dims before Close = %dx%d, want 4x4", vt.Width(), vt.Height())
	}
	if err := vt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if vt.Width() != 0 || vt.Height() != 0 || vt.HasFrame() {
		t.Fatalf("after Close: dims=%dx%d hasFrame=%v, want 0x0 false", vt.Width(), vt.Height(), vt.HasFrame())
	}
}

func TestVideoTextureSetDeviceRetainedRecovery(t *testing.T) {
	// 1. Live device switch (dev1 -> unrelated dev2) rebuilds all handles cleanly with zero leaks.
	sr1 := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr1.Close)
	sr2 := gpu.NewSoftwareRenderer(16, 16, gpu.FormatUndefined)
	t.Cleanup(sr2.Close)

	baseTexBytes, baseBufBytes := render3d.ResourceTotals()

	yR, uR, vR := encodeRGBToYUVBytes(230, 30, 20, render3d.VideoColorBT709, render3d.VideoRangeLimited)
	cur := makeSolidNV12Frame(4, 4, yR, uR, vR, 0, 0, render3d.VideoColorBT709, render3d.VideoRangeLimited, 1, 0)
	src := &render3d.CallbackFrameSource{
		Acquire: func(time.Duration) (render3d.VideoFrame, bool, error) { return cur, true, nil },
	}
	vt, err := render3d.NewVideoTexture(nil, sr1.Device(), src, render3d.VideoTextureOptions{
		Label:    "retained-vt",
		Retained: true,
		AutoPlay: true,
	})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}
	if updated, err := vt.Update(0); err != nil || !updated {
		t.Fatalf("Update on dev1 = (%v, %v)", updated, err)
	}

	vt.SetDevice(sr2.Device())
	if !vt.Valid() {
		t.Fatal("VideoTexture invalid after SetDevice(dev2)")
	}
	if updated, err := vt.Update(0); err != nil || !updated {
		t.Fatalf("Update after SetDevice(dev2) = (%v, %v)", updated, err)
	}
	px := readTexMipSync(t, sr2.Device(), sr2, vt.Texture().Texture(), 0)
	if px[0] < 215 || px[1] > 45 || px[2] > 45 || px[3] != 255 {
		t.Fatalf("recovered pixel on dev2 = %v, want red", px[:4])
	}
	if err := vt.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	// 2. Real NSGo Retained device-loss & restore via nsgotest (TriggerGPUDeviceLost / RestoreGPUDevice).
	const size = 16
	var (
		viewVT  *render3d.VideoTexture
		viewSky *render3d.EquirectangularSkyboxPipeline
		skyBG   *gpu.BindGroup
		skyGen  uint64
		frames  int
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "video-viewport",
			Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(dev *gpu.Device) {
				var err error
				if viewVT == nil {
					viewVT, err = render3d.NewVideoTexture(cx, dev, src, render3d.VideoTextureOptions{
						Label:    "view-retained-vt",
						Retained: true,
						AutoPlay: true,
					})
					if err != nil {
						t.Fatalf("NewVideoTexture in OnReady: %v", err)
					}
					viewSky, err = render3d.NewEquirectangularSkyboxPipeline(cx, dev, render3d.SkyboxPipelineDesc{
						Label:       "view-retained-sky",
						ColorFormat: dev.SurfaceFormat(),
						DepthFormat: gpu.FormatDepth24Plus,
						Retained:    true,
					})
					if err != nil {
						t.Fatalf("NewEquirectangularSkyboxPipeline in OnReady: %v", err)
					}
				} else {
					viewVT.SetDevice(dev)
					viewSky.SetDevice(dev)
					skyBG = nil
					skyGen = 0
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				viewVT.BeginFrame()
				if _, err := viewVT.UpdatePass(frame, time.Millisecond); err != nil {
					t.Fatalf("UpdatePass in OnFrame: %v", err)
				}
				if skyBG == nil || !skyBG.Valid() || skyGen != viewVT.Generation() {
					if skyBG != nil {
						_ = skyBG.Close()
					}
					var err error
					skyBG, err = viewSky.BindTexture(cx, viewVT.Texture())
					if err != nil {
						t.Fatalf("BindTexture in OnFrame: %v", err)
					}
					skyGen = viewVT.Generation()
				}
				cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 1, 0.1, 100)
				cam.LookAt(math3d.Vec3{Z: -1}, math3d.Vec3Up())
				viewSky.WriteCamera(cam)
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
				})
				viewSky.Draw(pass, skyBG)
				pass.End()
				frame.Submit()
				frames++
			},
		})
	}, nsgotest.Size(size, size), nsgotest.ManualFrames())

	app.Advance(16 * time.Millisecond)
	if frames == 0 || viewVT == nil || !viewVT.Valid() {
		t.Fatal("initial retained VideoTexture frame did not render")
	}
	firstTex := viewVT.Texture()
	beforeImg, err := app.GPUReadPixels("id:video-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels before loss: %v", err)
	}
	before := beforeImg.RGBAAt(size/2, size/2)
	if before.R < 200 || before.G > 50 || before.B > 50 {
		t.Fatalf("pre-loss screenshot pixel = %v, want red", before)
	}

	app.TriggerGPUDeviceLost("id:video-viewport", nsgotest.GPULostContextLost, "context lost")
	if viewVT.Valid() {
		t.Fatal("VideoTexture still valid during device loss")
	}
	app.RestoreGPUDevice("id:video-viewport")
	if !viewVT.Valid() || !viewSky.Valid() {
		t.Fatalf("retained resources not valid after RestoreGPUDevice: vt=%v sky=%v", viewVT.Valid(), viewSky.Valid())
	}
	app.Advance(16 * time.Millisecond)
	if viewVT.Texture() != firstTex {
		t.Fatal("retained owned GPUTexture handle was not preserved across device-loss restore")
	}
	afterImg, err := app.GPUReadPixels("id:video-viewport")
	if err != nil {
		t.Fatalf("GPUReadPixels after restore: %v", err)
	}
	after := afterImg.RGBAAt(size/2, size/2)
	if after.R < 200 || after.G > 50 || after.B > 50 {
		t.Fatalf("post-restore screenshot pixel = %v, want red", after)
	}
	if skyBG != nil {
		_ = skyBG.Close()
	}
	_ = viewSky.Close()
	_ = viewVT.Close()

	endTexBytes, endBufBytes := render3d.ResourceTotals()
	if endTexBytes != baseTexBytes || endBufBytes != baseBufBytes {
		t.Fatalf("ResourceTotals leaked after SetDevice recovery: before=(%d,%d) after=(%d,%d)", baseTexBytes, baseBufBytes, endTexBytes, endBufBytes)
	}
}

func TestFrameSequenceSourceOverflowMixedSequenceAndConcurrentRead(t *testing.T) {
	// Tiny fps overflowing time.Duration and huge sub-ns fps must be rejected.
	for _, badFPS := range []float64{1e-12, 1e-15, math.SmallestNonzeroFloat64, 1e12, math.NaN(), math.Inf(1), math.Inf(-1)} {
		if _, err := render3d.NewFrameSequenceSource([]render3d.VideoFrame{{}}, badFPS); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
			t.Fatalf("NewFrameSequenceSource(fps=%v) = %v, want ErrInvalidVideoTexture", badFPS, err)
		}
	}
	// Total duration overflow across multiple frames.
	if _, err := render3d.NewFrameSequenceSource([]render3d.VideoFrame{{}, {}}, 2e-10); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewFrameSequenceSource(2 frames at 2e-10 fps) = %v, want ErrInvalidVideoTexture", err)
	}
	if _, err := render3d.NewFrameSequenceSource([]render3d.VideoFrame{{PTS: time.Duration(math.MaxInt64) - time.Millisecond}}, 1); !errors.Is(err, render3d.ErrInvalidVideoTexture) {
		t.Fatalf("NewFrameSequenceSource(PTS near MaxInt64) = %v, want ErrInvalidVideoTexture", err)
	}

	// Mixed explicit and zero Sequence values MUST NOT collide.
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	mixed := []render3d.VideoFrame{
		{Width: 2, Height: 2, Format: render3d.VideoFrameRGBA8, Sequence: 0, Data: solidPixels(2, 2, [4]byte{10, 0, 0, 255})},
		{Width: 2, Height: 2, Format: render3d.VideoFrameRGBA8, Sequence: 1, Data: solidPixels(2, 2, [4]byte{20, 0, 0, 255})},
		{Width: 2, Height: 2, Format: render3d.VideoFrameRGBA8, Sequence: 0, Data: solidPixels(2, 2, [4]byte{30, 0, 0, 255})},
		{Width: 2, Height: 2, Format: render3d.VideoFrameRGBA8, Sequence: 5, Data: solidPixels(2, 2, [4]byte{40, 0, 0, 255})},
		{Width: 2, Height: 2, Format: render3d.VideoFrameRGBA8, Sequence: 0, Data: solidPixels(2, 2, [4]byte{50, 0, 0, 255})},
	}
	seqSrc, err := render3d.NewFrameSequenceSource(mixed, 10)
	if err != nil {
		t.Fatalf("NewFrameSequenceSource(mixed): %v", err)
	}
	seenSeqs := make(map[uint64]int)
	for i := range mixed {
		f, ok, err := seqSrc.AcquireFrame(time.Duration(i) * 100 * time.Millisecond)
		if err != nil || !ok {
			t.Fatalf("AcquireFrame(%d) = (%v, %v)", i, ok, err)
		}
		if prev, dup := seenSeqs[f.Sequence]; dup {
			t.Fatalf("frame %d Sequence=%d collided with frame %d", i, f.Sequence, prev)
		}
		seenSeqs[f.Sequence] = i
	}
	vt, err := render3d.NewVideoTexture(nil, dev, seqSrc, render3d.VideoTextureOptions{AutoPlay: true})
	if err != nil {
		t.Fatalf("NewVideoTexture: %v", err)
	}
	for i := range mixed {
		dt := 100 * time.Millisecond
		if i == 0 {
			dt = 0
		}
		if updated, err := vt.Update(dt); err != nil || !updated {
			t.Fatalf("mixed frame %d Update = (%v, %v)", i, updated, err)
		}
	}
	if vt.UploadedFrames() != 5 {
		t.Fatalf("UploadedFrames = %d, want 5", vt.UploadedFrames())
	}
	_ = vt.Close()

	// Concurrent AcquireFrame + Seek across goroutines must be race-free (immutable FrameSequenceSource).
	var wg sync.WaitGroup
	for g := range 4 {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := range 50 {
				at := time.Duration((id+i)%5) * 100 * time.Millisecond
				_ = seqSrc.Seek(at)
				if _, ok, err := seqSrc.AcquireFrame(at); err != nil || !ok {
					t.Errorf("concurrent AcquireFrame failed: ok=%v err=%v", ok, err)
				}
			}
		}(g)
	}
	wg.Wait()
}
