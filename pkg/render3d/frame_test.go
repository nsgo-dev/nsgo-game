package render3d_test

import (
	"encoding/binary"
	"errors"
	"image/color"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// frameWGSLClip draws a clip-space quad colored by the frame block: red from frame.time, green from frame.delta and blue from frame.frame.
const frameWGSLClip = `
@vertex
fn vs_main(@location(0) pos: vec3<f32>) -> @builtin(position) vec4<f32> {
	return vec4<f32>(pos, 1.0);
}

@fragment
fn fs_main() -> @location(0) vec4<f32> {
	return vec4<f32>(fract(frame.time), frame.delta, f32(frame.frame) / 4.0, 1.0);
}
`

func TestFrameUniformEncodeMatchesFrameWGSL(t *testing.T) {
	u := render3d.FrameUniform{Time: 1.5, Delta: -0.25, Frame: 7}
	buf := make([]byte, render3d.FrameUniformSize+4)
	got := u.Encode(buf)
	if len(got) != render3d.FrameUniformSize {
		t.Fatalf("Encode returned %d bytes, want %d", len(got), render3d.FrameUniformSize)
	}
	if f := math.Float32frombits(binary.LittleEndian.Uint32(got[0:])); f != 1.5 {
		t.Fatalf("time = %v, want 1.5", f)
	}
	if f := math.Float32frombits(binary.LittleEndian.Uint32(got[4:])); f != -0.25 {
		t.Fatalf("delta = %v, want -0.25", f)
	}
	if n := binary.LittleEndian.Uint32(got[8:]); n != 7 {
		t.Fatalf("frame = %d, want 7", n)
	}
	for _, field := range []string{"time: f32", "delta: f32", "frame: u32", "@group(0) @binding(1) var<uniform> frame: Frame;"} {
		if !strings.Contains(render3d.FrameWGSL, field) {
			t.Fatalf("FrameWGSL lacks %q:\n%s", field, render3d.FrameWGSL)
		}
	}
	defer func() {
		if recover() == nil {
			t.Fatal("Encode into a short buffer did not panic")
		}
	}()
	u.Encode(make([]byte, render3d.FrameUniformSize-1))
}

func TestCustomMaterialFramePreamble(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	cam, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = cam.Close() })
	fb, err := render3d.NewFrameBuffer(nil, dev, cam)
	if err != nil {
		t.Fatalf("NewFrameBuffer: %v", err)
	}
	t.Cleanup(func() { _ = fb.Close() })

	desc := render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: frameWGSLClip, CameraLayout: fb.Layout(), Frame: true}
	src, err := render3d.CustomShaderWGSL(desc)
	if err != nil {
		t.Fatalf("CustomShaderWGSL: %v", err)
	}
	if !strings.HasPrefix(src, render3d.CameraWGSL+"\n"+render3d.FrameWGSL) {
		t.Fatalf("a source reading frame did not get CameraWGSL then FrameWGSL:\n%s", src)
	}
	if err := render3d.CompileCheckDesc(desc); err != nil {
		t.Fatalf("CompileCheckDesc: %v", err)
	}

	// A source that does not read frame keeps its own frame identifier free.
	own := strings.ReplaceAll(customMatWGSLClip, "let tex =", "let frame = 1.0;\n\tlet tex =")
	src, err = render3d.CustomShaderWGSL(render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: own, CameraLayout: fb.Layout(), Frame: true, Params: customMatWGSLParams()})
	if err != nil || strings.Contains(src, "struct Frame") {
		t.Fatalf("a source that does not read frame got FrameWGSL (err %v)", err)
	}

	// Without Frame, a source reading frame fails to compile rather than reading a block nobody binds.
	if err := render3d.CompileCheckDesc(render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: frameWGSLClip, CameraLayout: cam.Layout()}); !errors.Is(err, render3d.ErrInvalidCustomMaterial) {
		t.Fatalf("frame read without Frame: err = %v, want a compile error", err)
	}

	// Kage reads the frame block by the same names.
	kage := `package main

func Surface(uv vec2) vec4 {
	return vec4(fract(frame.time), 0, 0, 1)
}
`
	src, err = render3d.CustomShaderWGSL(render3d.CustomShaderDesc{Language: render3d.ShaderKage, Source: kage, CameraLayout: fb.Layout(), Frame: true})
	if err != nil || !strings.Contains(src, "var<uniform> frame: Frame;") || !strings.Contains(src, "frame.time") {
		t.Fatalf("Kage frame read: err %v, source:\n%s", err, src)
	}

	// Without CameraLayout, the material's own group 0 layout accepts the frame block at binding 1.
	manual := render3d.CameraWGSL + render3d.FrameWGSL + frameWGSLClip
	if err := render3d.CompileCheckDesc(render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: manual, Frame: true}); err != nil {
		t.Fatalf("manual frame declaration with Frame: %v", err)
	}
	if _, err := render3d.CustomShaderWGSL(render3d.CustomShaderDesc{Language: render3d.ShaderWGSL, Source: manual}); !errors.Is(err, render3d.ErrInvalidCustomMaterial) || !strings.Contains(err.Error(), "binding(1)") {
		t.Fatalf("manual frame declaration without Frame: err = %v, want a binding(1) error", err)
	}

	if _, err := render3d.NewFrameBuffer(nil, dev, nil); err == nil {
		t.Fatal("NewFrameBuffer with a nil camera buffer succeeded")
	}
}

func TestCustomMaterialReadsFrameBuffer(t *testing.T) {
	const size = 16
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	cam, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = cam.Close() })
	fb, err := render3d.NewFrameBuffer(nil, dev, cam)
	if err != nil {
		t.Fatalf("NewFrameBuffer: %v", err)
	}
	t.Cleanup(func() { _ = fb.Close() })
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{Label: "frame", Language: render3d.ShaderWGSL, Source: frameWGSLClip, CameraLayout: fb.Layout(), Frame: true})
	if err != nil {
		t.Fatalf("NewCustomMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	quad, err := render3d.UploadMesh(nil, dev, customMatClipQuad(), render3d.MeshUpload{Label: "quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quad.Close() })

	draw := func(u render3d.FrameUniform) color.RGBA {
		cam.Write(render3d.CameraUniform{View: math3d.Mat4Identity(), Proj: math3d.Mat4Identity(), ViewProj: math3d.Mat4Identity()})
		fb.Write(u)
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		})
		pass.SetBindGroup(render3d.CameraGroup, fb.BindGroup())
		mat.Draw(pass, quad)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software device: %v", err)
		}
		return sr.Image().RGBAAt(size/2, size/2)
	}
	if got, want := draw(render3d.FrameUniform{Time: 0.25, Delta: 0.5, Frame: 2}), (color.RGBA{R: 64, G: 128, B: 128, A: 255}); !customMatNearColor(got, want, 3) {
		t.Fatalf("frame 1 center = %v, want %v", got, want)
	}
	if got, want := draw(render3d.FrameUniform{Time: 3.75, Delta: 0, Frame: 4}), (color.RGBA{R: 191, G: 0, B: 255, A: 255}); !customMatNearColor(got, want, 3) {
		t.Fatalf("frame 2 center = %v, want %v", got, want)
	}
}
