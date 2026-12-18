package profiler

import (
	"bytes"
	"context"
	"image"
	"image/draw"
	"image/png"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
)

// CaptureFrame captures one 3D frame (optionally stopping after maxDraws draws
// when maxDraws > 0 for "draw up to here" scrubbing) through Host.CaptureFrame,
// stores the captured frame in s, and refreshes the UI.
func (s *State) CaptureFrame(ctx context.Context, maxDraws int) (*render3d.CapturedFrame, error) {
	if s == nil {
		return nil, nil
	}
	if maxDraws < 0 {
		maxDraws = 0
	}
	var captureFn func(context.Context, int) (*render3d.CapturedFrame, error)
	if s.host.CaptureFrame != nil {
		captureFn = s.host.CaptureFrame
	}
	if captureFn == nil {
		s.mu.Lock()
		existing := s.frameCapture.Clone()
		s.mu.Unlock()
		return existing, nil
	}

	frame, err := captureFn(ctx, maxDraws)
	s.mu.Lock()
	if err != nil {
		s.frameCaptureErr = err.Error()
		s.seq++
		s.mu.Unlock()
		s.postOrNotify()
		return nil, err
	}
	s.setFrameCaptureLocked(frame, maxDraws)
	cp := s.frameCapture.Clone()
	s.mu.Unlock()
	s.postOrNotify()
	return cp, nil
}

// CaptureFrameFromUI triggers a full 3D frame capture from the Profiler panel's
// Capture Frame button and switches to the Frame Debug tab.
func (s *State) CaptureFrameFromUI() {
	if s == nil {
		return
	}
	s.SetMetric(MetricFrameDebug)
	if _, err := s.CaptureFrame(context.Background(), 0); err != nil {
		if s.host.Report != nil {
			s.host.Report(err)
		}
	}
}

// SetFrameCapture stores an already-captured 3D frame directly in s (used by
// fixtures, external capture callbacks, or live game hooks) and refreshes the UI.
func (s *State) SetFrameCapture(frame *render3d.CapturedFrame) {
	if s == nil {
		return
	}
	s.mu.Lock()
	maxDraws := 0
	if frame != nil {
		maxDraws = frame.MaxDraws
	}
	s.setFrameCaptureLocked(frame, maxDraws)
	s.mu.Unlock()
	s.postOrNotify()
}

func (s *State) setFrameCaptureLocked(frame *render3d.CapturedFrame, maxDraws int) {
	s.frameCapture = frame.Clone()
	s.frameCaptureErr = ""
	s.frameCaptureSeq++
	if maxDraws < 0 {
		maxDraws = 0
	}
	if s.frameCapture != nil && maxDraws > s.frameCapture.TotalDraws {
		maxDraws = 0
	}
	s.frameMaxDraws = maxDraws
	s.framePassRGBA = nil
	if s.frameCapture == nil || len(s.frameCapture.Passes) == 0 {
		s.frameSelectedPass = 0
		s.frameSelectedDraw = 0
		s.seq++
		return
	}
	if s.frameSelectedPass < 0 || s.frameSelectedPass >= len(s.frameCapture.Passes) {
		s.frameSelectedPass = len(s.frameCapture.Passes) - 1
	}
	if s.frameSelectedDraw < 0 {
		s.frameSelectedDraw = 0
	}
	if s.frameSelectedDraw > s.frameCapture.TotalDraws {
		s.frameSelectedDraw = s.frameCapture.TotalDraws
	}
	s.framePassRGBA = make([]*image.RGBA, len(s.frameCapture.Passes))
	for i, p := range s.frameCapture.Passes {
		if len(p.Target.PNG) > 0 {
			s.framePassRGBA[i] = decodePNGToRGBA(p.Target.PNG)
		}
	}
	s.seq++
}

// FrameCapture returns an independent copy of the most recently captured 3D frame, or nil.
func (s *State) FrameCapture() *render3d.CapturedFrame {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	cp := s.frameCapture.Clone()
	s.mu.Unlock()
	return cp
}

// SelectFramePass selects passIndex (0-based) in the Frame Debug tab to inspect
// its pass target thumbnail and draws.
func (s *State) SelectFramePass(passIndex int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.frameCapture == nil || passIndex < 0 || passIndex >= len(s.frameCapture.Passes) {
		s.mu.Unlock()
		return
	}
	s.frameSelectedPass = passIndex
	if s.frameSelectedDraw > 0 {
		// Keep selected draw if it belongs to this pass; otherwise select the last draw in this pass.
		inPass := false
		for _, d := range s.frameCapture.Passes[passIndex].Draws {
			if d.Index == s.frameSelectedDraw {
				inPass = true
				break
			}
		}
		if !inPass && len(s.frameCapture.Passes[passIndex].Draws) > 0 {
			s.frameSelectedDraw = s.frameCapture.Passes[passIndex].Draws[len(s.frameCapture.Passes[passIndex].Draws)-1].Index
		}
	}
	s.seq++
	s.mu.Unlock()
	s.postOrNotify()
}

// SelectFrameDraw selects the 1-based drawIndex across the captured frame, jumps
// to its owning pass, and triggers a "draw up to here" re-render stopping after
// drawIndex when Host.CaptureFrame is wired.
func (s *State) SelectFrameDraw(drawIndex int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.frameCapture == nil || drawIndex <= 0 || drawIndex > s.frameCapture.TotalDraws {
		s.mu.Unlock()
		return
	}
	for pi, p := range s.frameCapture.Passes {
		for _, d := range p.Draws {
			if d.Index == drawIndex {
				s.frameSelectedPass = pi
				break
			}
		}
	}
	s.frameSelectedDraw = drawIndex
	s.frameMaxDraws = drawIndex
	captureFn := s.host.CaptureFrame
	s.seq++
	s.mu.Unlock()
	s.postOrNotify()

	if captureFn != nil {
		if _, err := s.CaptureFrame(context.Background(), drawIndex); err != nil && s.host.Report != nil {
			s.host.Report(err)
		}
	}
}

// ScrubFrameDraws updates the "draw up to here" limit (0 = full frame, >0 = stop
// after maxDraws draws) and re-renders the captured frame through Host.CaptureFrame
// when available.
func (s *State) ScrubFrameDraws(maxDraws int) {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.frameCapture == nil {
		s.mu.Unlock()
		return
	}
	if maxDraws < 0 {
		maxDraws = 0
	}
	if maxDraws > s.frameCapture.TotalDraws {
		maxDraws = 0
	}
	s.frameMaxDraws = maxDraws
	s.frameSelectedDraw = maxDraws
	if maxDraws > 0 {
		for pi, p := range s.frameCapture.Passes {
			for _, d := range p.Draws {
				if d.Index == maxDraws {
					s.frameSelectedPass = pi
					break
				}
			}
		}
	} else if len(s.frameCapture.Passes) > 0 {
		s.frameSelectedPass = len(s.frameCapture.Passes) - 1
	}
	captureFn := s.host.CaptureFrame
	s.seq++
	s.mu.Unlock()
	s.postOrNotify()

	if captureFn != nil {
		if _, err := s.CaptureFrame(context.Background(), maxDraws); err != nil && s.host.Report != nil {
			s.host.Report(err)
		}
	}
}

func (s *State) framePassTargetRGBA(passIndex int) (*image.RGBA, uint64) {
	if s == nil {
		return nil, 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if passIndex < 0 || passIndex >= len(s.framePassRGBA) {
		return nil, s.frameCaptureSeq
	}
	return s.framePassRGBA[passIndex], s.frameCaptureSeq
}

func decodePNGToRGBA(data []byte) *image.RGBA {
	if len(data) == 0 {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil || img == nil {
		return nil
	}
	if rgba, ok := img.(*image.RGBA); ok && rgba.Bounds().Min == (image.Point{}) {
		return rgba
	}
	b := img.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), img, b.Min, draw.Src)
	return dst
}
