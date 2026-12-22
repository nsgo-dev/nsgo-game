package render3d

import (
	"encoding/binary"
	"math"
	"regexp"

	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// FrameBinding is the @binding index inside [CameraGroup] of the frame uniform block that [FrameWGSL] declares and [FrameBuffer] binds next to the camera block at binding 0.
const FrameBinding = 1

// FrameUniformSize is the byte size of the frame uniform block that [FrameUniform.Encode] writes and [FrameWGSL] declares.
const FrameUniformSize = 16

// FrameWGSL declares the frame uniform block at @group(0) @binding(1) as the variable frame, whose time, delta and frame fields animate a shader without a per-material parameter. Its layout matches [FrameUniform.Encode] byte for byte. A [CustomMaterial] whose [CustomShaderDesc.Frame] is set prepends it, after [CameraWGSL], to a source that reads a field of frame.
const FrameWGSL = `struct Frame {
	time: f32,
	delta: f32,
	frame: u32,
	reserved: u32,
}

@group(0) @binding(1) var<uniform> frame: Frame;
`

// FrameUniform is the per-frame data a shader reads through [FrameWGSL].
type FrameUniform struct {
	// Time is the scene time in seconds.
	Time float32
	// Delta is Time minus the previous frame's Time in seconds: negative when the scene time was moved back, and 0 on the first frame.
	Delta float32
	// Frame counts the frames drawn before this one, wrapping at 2^32.
	Frame uint32
}

// Encode writes u into dst as the little-endian block [FrameWGSL] declares and returns dst[:FrameUniformSize]. It panics if len(dst) is less than FrameUniformSize, whatever dst's capacity.
func (u *FrameUniform) Encode(dst []byte) []byte {
	if len(dst) < FrameUniformSize {
		panic("render3d: FrameUniform.Encode: dst shorter than FrameUniformSize")
	}
	dst = dst[:FrameUniformSize]
	binary.LittleEndian.PutUint32(dst[0:], math.Float32bits(u.Time))
	binary.LittleEndian.PutUint32(dst[4:], math.Float32bits(u.Delta))
	binary.LittleEndian.PutUint32(dst[8:], u.Frame)
	binary.LittleEndian.PutUint32(dst[12:], 0)
	return dst
}

// FrameBuffer holds a frame uniform buffer on a GPU device together with a bind group layout and bind group for [CameraGroup] that expose a [CameraBuffer]'s camera block at binding 0 and the frame block at [FrameBinding] to vertex and fragment shaders.
//
// A pipeline whose shader reads [FrameWGSL] lists Layout at CameraGroup in place of the camera's own layout, and a render pass binds BindGroup there before drawing with it. Call Write once a frame before recording draws. Its resources belong to the scope it was created with and are released with it, or earlier by Close; the camera buffer stays the caller's.
type FrameBuffer struct {
	dev     *gpu.Device
	buf     *gpu.Buffer
	layout  *gpu.BindGroupLayout
	group   *gpu.BindGroup
	scratch [FrameUniformSize]byte
	trackID uint64
}

// NewFrameBuffer creates a frame uniform buffer on dev and the [CameraGroup] layout and bind group that pair it with cam's camera block, owned by cx (nil for resources the caller closes itself, as in headless tests).
func NewFrameBuffer(cx *core.Scope, dev *gpu.Device, cam *CameraBuffer) (*FrameBuffer, error) {
	if dev == nil {
		return nil, gpu.Error{Code: gpu.ErrDeviceLost, Message: "render3d: nil device"}
	}
	if cam == nil || cam.Buffer() == nil {
		return nil, gpu.Error{Code: gpu.ErrInvalidDescriptor, Message: "render3d: NewFrameBuffer: nil camera buffer"}
	}
	var zero FrameUniform
	var init [FrameUniformSize]byte
	buf, err := dev.CreateBuffer(cx, gpu.BufferDesc{
		Label: "render3d.frame",
		Size:  FrameUniformSize,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
		Data:  zero.Encode(init[:]),
	})
	if err != nil {
		return nil, err
	}
	layout, err := dev.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
		Label:   "render3d.camera+frame",
		Entries: cameraGroupLayoutEntries(true),
	})
	if err != nil {
		_ = buf.Close()
		return nil, err
	}
	group, err := dev.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
		Label:  "render3d.camera+frame",
		Layout: layout,
		Entries: []gpu.BindGroupEntry{
			{Binding: 0, Buffer: cam.Buffer(), Size: CameraUniformSize},
			{Binding: FrameBinding, Buffer: buf, Size: FrameUniformSize},
		},
	})
	if err != nil {
		_ = layout.Close()
		_ = buf.Close()
		return nil, err
	}
	trackID := trackGPUResource(cx, GPUResource{
		Label: "render3d.frame",
		Kind:  GPUResourceBuffer,
		Bytes: FrameUniformSize,
		Owner: "frame",
	})
	return &FrameBuffer{dev: dev, buf: buf, layout: layout, group: group, trackID: trackID}, nil
}

// cameraGroupLayoutEntries returns the [CameraGroup] layout entries of the camera block at binding 0 and, when frame is set, the frame block at [FrameBinding].
func cameraGroupLayoutEntries(frame bool) []gpu.BindGroupLayoutEntry {
	entries := []gpu.BindGroupLayoutEntry{{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform}}
	if frame {
		entries = append(entries, gpu.BindGroupLayoutEntry{Binding: FrameBinding, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform})
	}
	return entries
}

// Write uploads u to the buffer; draws recorded after it read the new values.
func (b *FrameBuffer) Write(u FrameUniform) {
	b.dev.WriteBuffer(b.buf, 0, u.Encode(b.scratch[:]))
}

// Buffer returns the frame uniform buffer.
func (b *FrameBuffer) Buffer() *gpu.Buffer { return b.buf }

// Layout returns the bind group layout a pipeline lists at [CameraGroup] to read both the camera and the frame block.
func (b *FrameBuffer) Layout() *gpu.BindGroupLayout { return b.layout }

// BindGroup returns the bind group a render pass sets at [CameraGroup] for a pipeline created with Layout.
func (b *FrameBuffer) BindGroup() *gpu.BindGroup { return b.group }

// Close releases the bind group, layout and frame buffer now rather than with the owning scope. It returns the first error and is safe to call on a nil receiver or more than once.
func (b *FrameBuffer) Close() error {
	if b == nil {
		return nil
	}
	untrackGPUResource(b.trackID)
	b.trackID = 0
	var first error
	for _, c := range []interface{ Close() error }{b.group, b.layout, b.buf} {
		if err := c.Close(); err != nil && first == nil {
			first = err
		}
	}
	return first
}

// wgslReadsFrame matches a field access on the identifier frame, as in frame.time, in comment-stripped WGSL or Kage source.
var wgslReadsFrame = regexp.MustCompile(`\bframe\s*\.\s*[A-Za-z_]`)

// sourceReadsFrame reports whether src reads a field of frame outside comments, so [FrameWGSL] is declared only for shaders that use it and a shader that never reads a field of frame compiles exactly as before. A source that declares its own module-scope frame or Frame and reads a field of it collides with FrameWGSL and must rename it.
func sourceReadsFrame(src string) bool {
	return wgslReadsFrame.MatchString(stripWGSLComments(src))
}
