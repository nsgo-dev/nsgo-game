package scenemodel

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// testFloatEXR writes an uncompressed scanline OpenEXR file with FLOAT R and G channels (OpenEXR lists channels alphabetically, so G comes first).
func testFloatEXR(w, h int, r, g []float32) []byte {
	var b bytes.Buffer
	le := func(v any) { _ = binary.Write(&b, binary.LittleEndian, v) }
	b.Write([]byte{0x76, 0x2f, 0x31, 0x01})
	le(uint32(2))
	var ch bytes.Buffer
	for _, n := range []string{"G", "R"} {
		ch.WriteString(n + "\x00")
		_ = binary.Write(&ch, binary.LittleEndian, []int32{2, 0, 1, 1})
	}
	ch.WriteByte(0)
	attr := func(name, typ string, v []byte) {
		b.WriteString(name + "\x00" + typ + "\x00")
		le(int32(len(v)))
		b.Write(v)
	}
	attr("channels", "chlist", ch.Bytes())
	attr("compression", "compression", []byte{0})
	var win bytes.Buffer
	_ = binary.Write(&win, binary.LittleEndian, []int32{0, 0, int32(w - 1), int32(h - 1)})
	attr("dataWindow", "box2i", win.Bytes())
	b.WriteByte(0)
	lineBytes := w * 8
	tableEnd := b.Len() + h*8
	for y := range h {
		le(uint64(tableEnd + y*(8+lineBytes)))
	}
	for y := range h {
		le(int32(y))
		le(int32(lineBytes))
		le(g[y*w : (y+1)*w])
		le(r[y*w : (y+1)*w])
	}
	return b.Bytes()
}

// TestShaderTexturePrecisionUploadsUnquantised builds a custom shader material whose params.texturePrecision names a 16-bit PNG and an OpenEXR data texture, and checks that the renderer uploads them as float textures holding the files' values, while the same PNG without a precision stays RGBA8.
func TestShaderTexturePrecisionUploadsUnquantised(t *testing.T) {
	grad := image.NewNRGBA64(image.Rect(0, 0, 4, 1))
	for x := range 4 {
		grad.SetNRGBA64(x, 0, color.NRGBA64{R: uint16(x*0x1111 + 1), G: 0x8001, B: 0x7ffe, A: 0xffff})
	}
	var png16 bytes.Buffer
	if err := png.Encode(&png16, grad); err != nil {
		t.Fatal(err)
	}
	vatR := []float32{-12.5, 3.25, 1000, -0.0625}
	vatG := []float32{0.5, -2, 7, 65504}
	fsys := fstest.MapFS{
		"textures/grad16.png": {Data: png16.Bytes()},
		"textures/vat.exr":    {Data: testFloatEXR(2, 2, vatR, vatG)},
		"shaders/vat.wgsl": {Data: []byte(`
struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}
struct VertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) uv: vec2<f32>,
}
@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.clip = camera.view_proj * vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}
@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	let p = textureSample(positions, positions_sampler, in.uv);
	return textureSample(ramp, ramp_sampler, in.uv) + (textureSample(plain, plain_sampler, in.uv) + p) * 0.0;
}
`)},
		"materials/vat.material.yaml": {Data: []byte(`type: material
version: 1
shader: shaders/vat.wgsl
filter: nearest
params:
  texture:
    positions: textures/vat.exr
    ramp: textures/grad16.png
    plain: textures/grad16.png
  texturePrecision:
    positions: half
    ramp: float
`)},
	}
	doc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name:    "level",
			Objects: []sceneformat.ObjectDoc{{ID: "cloth", Mesh: sceneformat.MeshSphere, Material: "materials/vat.material.yaml"}},
		}},
	}
	built, err := Build(doc, scene3d.NewNode("root"), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cs := built.Drawables[0].Parts[0].Material.Shader
	if cs == nil {
		t.Fatal("Material.Shader is nil")
	}
	want := map[string]render3d.TexturePrecision{"positions": render3d.TexturePrecisionHalf, "ramp": render3d.TexturePrecisionFloat, "plain": render3d.TexturePrecision8}
	textures := map[string]*Texture{}
	for _, p := range cs.Params {
		if p.Kind != render3d.ParamTexture {
			continue
		}
		textures[p.Name] = p.Texture
		if p.Texture.Precision != want[p.Name] {
			t.Errorf("%s Precision = %s, want %s", p.Name, p.Texture.Precision, want[p.Name])
		}
	}
	if textures["ramp"] == textures["plain"] {
		t.Fatal("the float and 8-bit loads of one file share a Texture")
	}
	if _, ok := textures["positions"].Image.(*render3d.FloatImage); !ok {
		t.Fatalf("EXR image = %T, want *render3d.FloatImage", textures["positions"].Image)
	}
	switch img := textures["ramp"].Image.(type) {
	case *image.NRGBA64, *image.RGBA64:
	default:
		t.Fatalf("16-bit PNG image = %T, want a 16-bit image", img)
	}

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "precision"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	sm := r.materials[r.handles[0].parts[0].matSlot]
	gpuTex := map[string]*render3d.GPUTexture{}
	for _, ct := range sm.customTex {
		gpuTex[ct.name] = ct.tex.gpu
	}
	wantFormat := map[string]gpu.TextureFormat{"positions": gpu.FormatRGBA16Float, "ramp": gpu.FormatRGBA32Float, "plain": gpu.FormatRGBA8Unorm}
	for name, f := range wantFormat {
		if got := gpuTex[name].Format(); got != f {
			t.Errorf("%s uploaded as %s, want %s", name, got, f)
		}
	}

	read := func(tex *render3d.GPUTexture) []byte {
		var out []byte
		sr.Device().ReadTexture(tex.Texture(), gpu.TextureRegion{Width: tex.Width(), Height: tex.Height()}, func(b []byte, err error) {
			if err != nil {
				t.Fatalf("ReadTexture: %v", err)
			}
			out = append([]byte(nil), b...)
		})
		sr.WaitIdle()
		return out
	}
	vat := read(gpuTex["positions"])
	for i := range vatR {
		r := render3d.HalfToFloat32(binary.LittleEndian.Uint16(vat[i*8:]))
		g := render3d.HalfToFloat32(binary.LittleEndian.Uint16(vat[i*8+2:]))
		if r != vatR[i] || g != vatG[i] {
			t.Errorf("EXR texel %d = (%v, %v), want (%v, %v)", i, r, g, vatR[i], vatG[i])
		}
	}
	ramp := read(gpuTex["ramp"])
	for x := range 4 {
		got := math.Float32frombits(binary.LittleEndian.Uint32(ramp[x*16:]))
		if want := float32(float64(x*0x1111+1) / 0xffff); got != want {
			t.Errorf("16-bit PNG texel %d red = %v, want %v", x, got, want)
		}
	}
}
