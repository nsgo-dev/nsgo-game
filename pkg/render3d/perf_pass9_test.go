package render3d

import (
	"bytes"
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeTestYCbCr420(w, h int) *image.YCbCr {
	img := image.NewYCbCr(image.Rect(0, 0, w, h), image.YCbCrSubsampleRatio420)
	for y := range h {
		for x := range w {
			img.Y[y*img.YStride+x] = uint8((x*7 + y*13 + 31) & 0xff)
		}
	}
	cw, ch := w/2, h/2
	for cy := range ch {
		for cx := range cw {
			off := cy*img.CStride + cx
			img.Cb[off] = uint8((cx*11 + cy*5 + 64) & 0xff)
			img.Cr[off] = uint8((cx*3 ^ cy*17 + 192) & 0xff)
		}
	}
	return img
}

func TestDownsampleYCbCr420Box2x2Parity(t *testing.T) {
	for _, dims := range [][2]int{{16, 16}, {64, 48}, {128, 96}} {
		yc := makeTestYCbCr420(dims[0], dims[1])
		pb, err := PixelBufferFromImageRGBA8(yc)
		if err != nil {
			t.Fatalf("PixelBufferFromImageRGBA8(%dx%d): %v", dims[0], dims[1], err)
		}
		dstW, dstH := dims[0]/2, dims[1]/2
		for _, srgb := range []bool{false, true} {
			want := make([]byte, dstW*dstH*4)
			DownsampleRGBA8BoxInto(want, pb.Pixels, dims[0], dims[1], dstW, dstH, srgb)

			got := make([]byte, dstW*dstH*4)
			DownsampleYCbCr420Box2x2RGBA8Into(got, yc, yc.Bounds(), srgb)

			if !bytes.Equal(got, want) {
				for i := range want {
					if got[i] != want[i] {
						t.Fatalf("dims=%dx%d srgb=%v byte %d: got %d, want %d", dims[0], dims[1], srgb, i, got[i], want[i])
					}
				}
			}
		}
	}
}

func TestPass9CameraAndShadowDirtyWriteSkip(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cb, err := NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = cb.Close() })

	u1 := CameraUniform{
		View:     math3d.Mat4Identity(),
		Proj:     math3d.Mat4Identity(),
		ViewProj: math3d.Mat4Identity(),
		Eye:      math3d.Vec4{X: 1, Y: 2, Z: 3, W: 1},
	}
	u2 := CameraUniform{
		View:     math3d.Translate(math3d.Vec3{X: 4, Y: 5, Z: 6}),
		Proj:     math3d.Mat4Identity(),
		ViewProj: math3d.Translate(math3d.Vec3{X: 4, Y: 5, Z: 6}),
		Eye:      math3d.Vec4{X: 4, Y: 5, Z: 6, W: 1},
	}
	var want1, want2 [CameraUniformSize]byte
	u1.Encode(want1[:])
	u2.Encode(want2[:])

	// First write uploads u1; repeated write skips; mutated write uploads u2.
	cb.Write(u1)
	if !cb.written || cb.uploaded != want1 {
		t.Fatalf("camera buffer did not record initial upload")
	}
	cb.Write(u1)
	if cb.uploaded != want1 {
		t.Fatalf("steady write corrupted cached uniforms")
	}
	cb.Write(u2)
	if cb.uploaded != want2 {
		t.Fatalf("mutated write did not update cached uniforms")
	}

	// Verify GPUBoneTexture uniform slot dirty-skip updates on slot/count changes.
	bt, err := NewGPUBoneTexture(nil, dev, BoneTextureOptions{Label: "pass9.bones", JointCapacity: 64})
	if err != nil {
		t.Fatalf("NewGPUBoneTexture: %v", err)
	}
	t.Cleanup(func() { _ = bt.Close() })

	mats := []math3d.Mat4{math3d.Mat4Identity(), math3d.Translate(math3d.Vec3{X: 1})}
	bt.BeginFrame()
	if err := bt.Update(dev, mats); err != nil {
		t.Fatalf("Update 1: %v", err)
	}
	firstSlot := bt.uSlotVals[0]
	if !bt.uSlotWritten[0] {
		t.Fatalf("expected uniform slot 0 to be marked written after first update")
	}
	// Steady second frame with same matrices should preserve exact cached slot state.
	bt.BeginFrame()
	if err := bt.Update(dev, mats); err != nil {
		t.Fatalf("Update 2: %v", err)
	}
	if bt.uSlotVals[0] != firstSlot {
		t.Fatalf("steady frame altered cached uniform slot bytes")
	}
	// Changing joint count must update the slot value.
	bt.BeginFrame()
	if err := bt.Update(dev, append(mats, math3d.Mat4Identity())); err != nil {
		t.Fatalf("Update 3: %v", err)
	}
	if bt.uSlotVals[0] == firstSlot {
		t.Fatalf("uniform slot did not update on joint count change")
	}
}
