package sprite

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type probeCaptureFilter struct {
	ids      []uint64
	versions []uint64
}

func (p *probeCaptureFilter) Active() bool           { return true }
func (p *probeCaptureFilter) Padding() FilterPadding { return FilterPadding{} }
func (p *probeCaptureFilter) Apply(_ *core.Drawing, src core.ImageSource, _, _, _, _ float32) bool {
	if src.Offscreen != nil {
		p.ids = append(p.ids, src.Offscreen.ID)
		p.versions = append(p.versions, src.Offscreen.Version)
	}
	return false
}

func TestFilterStackOffscreenSlotIDReuseAndDisjointNamespace(t *testing.T) {
	probe := &probeCaptureFilter{}
	fs := NewFilterStack(
		probe,
		&DropShadowFilter{OffsetX: 3, OffsetY: 3, Blur: 2, Alpha: 0.8},
		&ColorMatrixFilter{Matrix: Grayscale()},
		&GlowFilter{Radius: 2, Color: core.RGB(0x00ffff), Intensity: 1.0},
	)

	var d core.Drawing
	drawBox := func(off *core.Drawing) {
		off.SetFillColor(core.RGB(0xff4040)).FillRect(0, 0, 16, 16)
	}

	// Initial draw at 16x16.
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 16, H: 16}, drawBox)
	if len(fs.slots) == 0 {
		t.Fatal("slots was not allocated")
	}
	capID1 := fs.slots[0].captureID
	if capID1 == 0 {
		t.Fatal("captureID was not allocated")
	}
	if len(fs.slots[0].passIDs) != 3 {
		t.Fatalf("len(passIDs) = %d, want 3 for 4 active filters", len(fs.slots[0].passIDs))
	}
	pass0, pass1, pass2 := fs.slots[0].passIDs[0], fs.slots[0].passIDs[1], fs.slots[0].passIDs[2]
	if capID1 == pass0 || capID1 == pass1 || capID1 == pass2 || pass0 == pass1 || pass0 == pass2 || pass1 == pass2 {
		t.Fatalf("offscreen slot IDs collide: capture=%#x pass=(%#x,%#x,%#x)", capID1, pass0, pass1, pass2)
	}
	for _, id := range []uint64{capID1, pass0, pass1, pass2} {
		// Strictly inside 1<<60 namespace, disjoint from postfx (1<<61) and lights2d/scene (1<<62).
		if id&(1<<60) == 0 || id&(1<<61) != 0 || id&(1<<62) != 0 {
			t.Fatalf("offscreen ID %#x outside spriteFilterOffscreenIDBase (1<<60)", id)
		}
	}

	// Same-size redraw MUST bump Version while reusing exact slot IDs and NOT bumping ResizeCount.
	d.Reset()
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 16, H: 16}, drawBox)
	if fs.ResizeCount() != 0 {
		t.Fatalf("same-size redraw ResizeCount = %d, want 0", fs.ResizeCount())
	}
	if len(probe.versions) != 2 || probe.ids[0] != probe.ids[1] || probe.versions[1] <= probe.versions[0] {
		t.Fatalf("same-size redraw version/ID invalid: ids=%v versions=%v", probe.ids, probe.versions)
	}

	// Resize to 48x32: ResizeCount increments, ALL offscreen slot IDs MUST be reused in place!
	d.Reset()
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 48, H: 32}, drawBox)
	if fs.ResizeCount() != 1 {
		t.Fatalf("ResizeCount = %d, want 1", fs.ResizeCount())
	}
	if fs.slots[0].captureID != capID1 || fs.slots[0].passIDs[0] != pass0 || fs.slots[0].passIDs[1] != pass1 || fs.slots[0].passIDs[2] != pass2 {
		t.Fatalf("offscreen slot IDs leaked/changed across resize")
	}
	if len(probe.versions) != 3 || probe.versions[2] <= probe.versions[1] {
		t.Fatalf("resize did not advance Version: %v", probe.versions)
	}

	// Resize again to 24x24: ResizeCount == 2, still exact same slot IDs.
	d.Reset()
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 24, H: 24}, drawBox)
	if fs.ResizeCount() != 2 {
		t.Fatalf("ResizeCount = %d, want 2", fs.ResizeCount())
	}
	if fs.slots[0].captureID != capID1 || fs.slots[0].passIDs[0] != pass0 || fs.slots[0].passIDs[1] != pass1 || fs.slots[0].passIDs[2] != pass2 {
		t.Fatal("offscreen slot IDs changed on second resize")
	}

	// Dispose clears IDs cleanly.
	fs.Dispose()
	if !fs.Disposed() || fs.slots != nil {
		t.Fatalf("Dispose did not release offscreen slot metadata: disposed=%v slots=%v", fs.disposed, fs.slots)
	}
}

func TestReentrantSharedFilterStackAndBlurFilterNoCyclicIDs(t *testing.T) {
	t.Run("shared_filter_stack_nested_uses_distinct_depth_slots", func(t *testing.T) {
		blur := &BlurFilter{Radius: 2, Passes: 1}
		probe := &probeCaptureFilter{}
		shared := NewFilterStack(probe, blur)

		var d core.Drawing
		shared.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 32, H: 32}, func(outerOff *core.Drawing) {
			// Nested re-entrant draw on the exact same *FilterStack.
			shared.Draw(outerOff, math2d.Rect{X: 4, Y: 4, W: 16, H: 16}, func(innerOff *core.Drawing) {
				innerOff.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 16, 16)
			})
		})

		if len(shared.slots) != 2 {
			t.Fatalf("len(shared.slots) = %d, want 2 for nested reuse", len(shared.slots))
		}
		if shared.slots[0].captureID == 0 || shared.slots[1].captureID == 0 {
			t.Fatalf("missing captureIDs: depth0=%#x depth1=%#x", shared.slots[0].captureID, shared.slots[1].captureID)
		}
		if shared.slots[0].captureID == shared.slots[1].captureID {
			t.Fatalf("nested FilterStack emitted cyclic captureID %#x", shared.slots[0].captureID)
		}
		if len(probe.ids) != 2 || probe.ids[0] == probe.ids[1] {
			t.Fatalf("expected 2 distinct capture IDs from inner+outer, got %v", probe.ids)
		}
		if blurProg, err := blur1DProgram(); err == nil && blurProg != nil {
			if len(blur.slots) != 2 {
				t.Fatalf("shared BlurFilter slots = %d, want 2 for nested reuse", len(blur.slots))
			}
			if blur.slots[0].ids[0] == blur.slots[1].ids[0] {
				t.Fatalf("shared BlurFilter emitted cyclic intermediate ID %#x", blur.slots[0].ids[0])
			}
		}

		// Frame 2 must reuse the exact same 2 slots without growing.
		id0, id1 := shared.slots[0].captureID, shared.slots[1].captureID
		d.Reset()
		shared.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 32, H: 32}, func(outerOff *core.Drawing) {
			shared.Draw(outerOff, math2d.Rect{X: 4, Y: 4, W: 16, H: 16}, func(innerOff *core.Drawing) {
				innerOff.SetFillColor(core.RGB(0xff0000)).FillRect(4, 4, 16, 16)
			})
		})
		if len(shared.slots) != 2 || shared.slots[0].captureID != id0 || shared.slots[1].captureID != id1 {
			t.Fatalf("frame 2 did not reuse nested depth slots")
		}
		if blurProg, err := blur1DProgram(); err == nil && blurProg != nil && len(blur.slots) != 2 {
			t.Fatalf("frame 2 grew BlurFilter slots to %d, want 2", len(blur.slots))
		}
		shared.Dispose()
	})

	t.Run("shared_blur_across_distinct_stacks_and_repeated_in_stack", func(t *testing.T) {
		blurProg, err := blur1DProgram()
		if err != nil || blurProg == nil {
			t.Skip("BlurFilter GPU slots require shader compiler")
		}
		sharedBlur := &BlurFilter{Radius: 2, Passes: 1}
		parentFS := NewFilterStack(sharedBlur)
		childFS := NewFilterStack(sharedBlur)

		var d core.Drawing
		parentFS.Draw(&d, math2d.Rect{W: 32, H: 32}, func(outerOff *core.Drawing) {
			childFS.Draw(outerOff, math2d.Rect{X: 4, Y: 4, W: 16, H: 16}, func(innerOff *core.Drawing) {
				innerOff.SetFillColor(core.RGB(0x00ff00)).FillRect(4, 4, 16, 16)
			})
		})
		if len(sharedBlur.slots) != 2 {
			t.Fatalf("shared BlurFilter across parent/child stacks got %d slots, want 2", len(sharedBlur.slots))
		}
		if sharedBlur.slots[0].ids[0] == sharedBlur.slots[1].ids[0] {
			t.Fatalf("shared BlurFilter across parent/child stacks emitted cyclic ID %#x", sharedBlur.slots[0].ids[0])
		}

		// Same BlurFilter repeated twice in a single FilterStack must also pick disjoint slots.
		dupBlur := &BlurFilter{Radius: 2, Passes: 1}
		dupFS := NewFilterStack(dupBlur, dupBlur)
		d.Reset()
		dupFS.Draw(&d, math2d.Rect{W: 24, H: 24}, func(off *core.Drawing) {
			off.SetFillColor(core.RGB(0x0000ff)).FillRect(4, 4, 12, 12)
		})
		if len(dupBlur.slots) != 2 || dupBlur.slots[0].ids[0] == dupBlur.slots[1].ids[0] {
			t.Fatalf("repeated BlurFilter in one stack did not isolate slot IDs: %+v", dupBlur.slots)
		}
		parentFS.Dispose()
		childFS.Dispose()
		dupFS.Dispose()
	})

	t.Run("excessive_nesting_falls_back_to_passthrough", func(t *testing.T) {
		fs := NewFilterStack(&DropShadowFilter{OffsetX: 2, OffsetY: 2, Alpha: 0.5})
		var recurse func(level int, dst *core.Drawing)
		leafRan := false
		recurse = func(level int, dst *core.Drawing) {
			if level > maxFilterNestDepth+2 {
				leafRan = true
				dst.SetFillColor(core.RGB(0xffffff)).FillRect(0, 0, 8, 8)
				return
			}
			fs.Draw(dst, math2d.Rect{W: 16, H: 16}, func(off *core.Drawing) {
				recurse(level+1, off)
			})
		}
		var d core.Drawing
		recurse(0, &d)
		if !leafRan {
			t.Fatal("leaf content did not execute past maxFilterNestDepth")
		}
		if len(fs.slots) != maxFilterNestDepth {
			t.Fatalf("len(fs.slots) = %d, want capped at %d", len(fs.slots), maxFilterNestDepth)
		}
		fs.Dispose()
	})
}

func TestBlur1DProgramGPUPixelOutput(t *testing.T) {
	prog, err := blur1DProgram()
	if err != nil || prog == nil {
		t.Skip("blur1DProgram requires shader compiler")
	}

	// Probe whether windowless GPU shaders render on this host.
	probeImg := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			probeImg.SetRGBA(x, y, color.RGBA{R: 255, G: 0, B: 0, A: 255})
		}
	}
	probeDraw := core.NewDrawing(nil)
	probeDraw.DrawShader(prog.Paint(core.Uniforms{"Radius": 1.0, "Direction": []float64{1, 0}},
		core.ImageSource{Pixels: probeImg, Size: core.Size{Width: 4, Height: 4}, Version: 1}), 0, 0, 4, 4)
	probeOut, err := nsgotest.Render(probeDraw, core.Size{Width: 4, Height: 4}, 1)
	if err != nil {
		t.Skipf("windowless GPU render unavailable: %v", err)
	}
	if probeOut.RGBAAt(2, 2).A == 0 {
		t.Skip("host renderer does not execute canvas shaders")
	}

	// Build a 32x32 image with a crisp 8x8 opaque white square at [12,20) x [12,20).
	const sz = 32
	srcImg := image.NewRGBA(image.Rect(0, 0, sz, sz))
	for y := 12; y < 20; y++ {
		for x := 12; x < 20; x++ {
			srcImg.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	cSize := core.Size{Width: sz, Height: sz}

	// Horizontal blur pass.
	hDraw := core.NewDrawing(nil)
	hDraw.DrawShader(prog.Paint(core.Uniforms{"Radius": 4.0, "Direction": []float64{1, 0}},
		core.ImageSource{Pixels: srcImg, Size: cSize, Version: 10}), 0, 0, sz, sz)
	hOut, err := nsgotest.Render(hDraw, cSize, 1)
	if err != nil {
		t.Fatalf("horizontal blur render: %v", err)
	}
	// Horizontally blurred outside [12,20) at (10, 16), still transparent vertically at (16, 10).
	if pH := hOut.RGBAAt(10, 16); pH.A == 0 || pH.A == 255 {
		t.Fatalf("H-pass pixel (10,16) = %v, want soft non-zero translucent blur", pH)
	}
	if pTop := hOut.RGBAAt(16, 10); pTop.A != 0 {
		t.Fatalf("H-pass pixel (16,10) = %v, want 0 before vertical pass", pTop)
	}

	// Vertical blur pass over H-pass result.
	vDraw := core.NewDrawing(nil)
	vDraw.DrawShader(prog.Paint(core.Uniforms{"Radius": 4.0, "Direction": []float64{0, 1}},
		core.ImageSource{Pixels: hOut, Size: cSize, Version: 11}), 0, 0, sz, sz)
	vOut, err := nsgotest.Render(vDraw, cSize, 1)
	if err != nil {
		t.Fatalf("vertical blur render: %v", err)
	}
	// After H+V passes, vertical neighbor (16, 10) and diagonal corner (10, 10) both carry blurred alpha!
	if pV := vOut.RGBAAt(16, 10); pV.A == 0 || pV.A == 255 {
		t.Fatalf("H+V blur pixel (16,10) = %v, want soft blurred alpha", pV)
	}
	if pDiag := vOut.RGBAAt(10, 10); pDiag.A == 0 {
		t.Fatalf("H+V blur diagonal pixel (10,10) = %v, want non-zero blurred corner", pDiag)
	}
	if pFar := vOut.RGBAAt(0, 0); pFar.A != 0 {
		t.Fatalf("H+V blur far corner (0,0) = %v, want transparent", pFar)
	}
}

func TestSpritePaddedBoundsRotatedOutlineAndHugeBoundsClamp(t *testing.T) {
	// 45-degree rotated 10x10 sprite with 4px outline: paddedBounds must contain
	// all 4 corners of local [-4, 14] x [-4, 14] transformed by s.Transform().
	s := NewSprite(Frame{X: 0, Y: 0, W: 10, H: 10, Width: 10, Height: 10})
	s.X, s.Y = 50, 50
	s.OriginX, s.OriginY = 5, 5
	s.Rotation = float32(math.Pi / 4)
	s.Effect = &Effect{Outline: Outline{Color: core.RGB(0xffffff), Thickness: 4}}

	pb := s.paddedBounds(false)
	xf := s.Transform()
	for _, corner := range []math2d.Vec2{{X: -4, Y: -4}, {X: 14, Y: -4}, {X: -4, Y: 14}, {X: 14, Y: 14}} {
		pt := xf.TransformPoint(corner)
		if !(pt.X >= pb.X-1e-3) || !(pt.X <= pb.X+pb.W+1e-3) || !(pt.Y >= pb.Y-1e-3) || !(pt.Y <= pb.Y+pb.H+1e-3) {
			t.Fatalf("rotated outline corner %v -> %v clipped outside paddedBounds %+v", corner, pt, pb)
		}
	}

	// Huge finite bounds must clamp to maxFilterDim in float64 before int conversion.
	fs := NewFilterStack(&DropShadowFilter{OffsetX: 2, OffsetY: 2, Alpha: 0.5})
	var d core.Drawing
	fs.Draw(&d, math2d.Rect{X: 0, Y: 0, W: 1e30, H: 1e30}, func(off *core.Drawing) {
		off.FillRect(0, 0, 10, 10)
	})
	if len(fs.slots) != 1 || fs.slots[0].lastW != maxFilterDim || fs.slots[0].lastH != maxFilterDim {
		t.Fatalf("huge bounds were not clamped to %dx%d: slots=%+v", maxFilterDim, maxFilterDim, fs.slots)
	}
	fs.Dispose()
}
