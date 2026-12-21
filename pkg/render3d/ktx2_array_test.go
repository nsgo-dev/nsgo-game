package render3d_test

import (
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// arraySampleWGSL draws each strip of the target from the layer of the texture array its vertices name, as a terrain or decal shader picks a slice by index.
const arraySampleWGSL = `
@group(0) @binding(0) var layers: texture_2d_array<f32>;
@group(0) @binding(1) var layersSampler: sampler;

struct VertexIn {
	@location(0) pos: vec2<f32>,
	@location(1) layer: i32,
}

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) @interpolate(flat) layer: i32,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.pos = vec4<f32>(in.pos, 0.5, 1.0);
	out.layer = in.layer;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	return textureSample(layers, layersSampler, vec2<f32>(0.5, 0.5), in.layer);
}
`

// arrayColors are the solid colors of the layers the tests below encode, one per layer.
var arrayColors = []color.NRGBA{{R: 230, G: 30, B: 30, A: 255}, {R: 30, G: 200, B: 40, A: 255}, {R: 40, G: 60, B: 220, A: 255}, {R: 240, G: 220, B: 30, A: 255}}

func solidLayers(size int) []image.Image {
	layers := make([]image.Image, len(arrayColors))
	for i, c := range arrayColors {
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for p := 0; p < len(img.Pix); p += 4 {
			img.Pix[p], img.Pix[p+1], img.Pix[p+2], img.Pix[p+3] = c.R, c.G, c.B, c.A
		}
		layers[i] = img
	}
	return layers
}

// drawArrayStrips samples layer i of tex into the i-th of len(arrayColors) vertical strips of sr's target and returns the color at the middle of each strip.
func drawArrayStrips(t *testing.T, sr *gpu.SoftwareRenderer, tex *render3d.GPUTexture, sampler render3d.SamplerOptions) []color.RGBA {
	t.Helper()
	dev := sr.Device()
	samp, err := render3d.NewGPUSampler(nil, dev, sampler)
	if err != nil {
		t.Fatal(err)
	}
	bgl, err := dev.CreateBindGroupLayout(nil, []gpu.BindGroupLayoutEntry{
		{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
		{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
	})
	if err != nil {
		t.Fatal(err)
	}
	bg, err := dev.CreateBindGroup(nil, bgl, []gpu.BindGroupEntry{{Binding: 0, Texture: tex.Texture()}, {Binding: 1, Sampler: samp.Sampler()}})
	if err != nil {
		t.Fatal(err)
	}
	mod := gpu.MustCompileWGSL(arraySampleWGSL)
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Vertex:   gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment: gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:  []*gpu.BindGroupLayout{bgl},
		VertexBuffers: []gpu.VertexBufferLayout{{
			Stride: 12,
			Attributes: []gpu.VertexAttribute{
				{Location: 0, Offset: 0, Format: gpu.VertexFloat32x2},
				{Location: 1, Offset: 8, Format: gpu.VertexSint32},
			},
		}},
		Targets: []gpu.ColorTargetState{{Format: gpu.FormatRGBA8Unorm}},
	})
	if err != nil {
		t.Fatal(err)
	}
	n := len(arrayColors)
	var verts []byte
	for l := range n {
		x0, x1 := -1+2*float32(l)/float32(n), -1+2*float32(l+1)/float32(n)
		for _, p := range [][2]float32{{x0, -1}, {x1, -1}, {x1, 1}, {x0, -1}, {x1, 1}, {x0, 1}} {
			verts = binary.LittleEndian.AppendUint32(verts, math.Float32bits(p[0]))
			verts = binary.LittleEndian.AppendUint32(verts, math.Float32bits(p[1]))
			verts = binary.LittleEndian.AppendUint32(verts, uint32(l))
		}
	}
	vb, err := dev.CreateBuffer(nil, gpu.BufferDesc{Usage: gpu.UsageVertex, Data: verts})
	if err != nil {
		t.Fatal(err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}}})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	pass.SetVertexBuffer(0, vb, 0)
	pass.Draw(uint32(6*n), 0)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()
	w := img.Bounds().Dx()
	out := make([]color.RGBA, n)
	for l := range n {
		out[l] = img.RGBAAt(w*l/n+w/(2*n), img.Bounds().Dy()/2)
	}
	return out
}

// TestLoadKTX2ArraySamplesLayerByIndex holds what a texture array is for: a KTX2 array uploaded with Array draws each layer where a shader indexes it, uncompressed, transcoded from UASTC to a block format, decoded to RGBA8, and loaded in steps.
func TestLoadKTX2ArraySamplesLayerByIndex(t *testing.T) {
	const size = 8
	encode := func(format ktx2.Format) []byte {
		data, err := ktx2.EncodeArray(solidLayers(size), ktx2.Options{Format: format, Mipmaps: true, KVD: map[string]string{importsettings.FilterKey: "nearest"}})
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	for _, tc := range []struct {
		name    string
		data    []byte
		opts    render3d.KTX2Upload
		stepped bool
		want    gpu.TextureFormat
		tol     uint8
	}{
		{"rgba8", encode(ktx2.FormatRGBA8), render3d.KTX2Upload{Array: true}, false, gpu.FormatRGBA8Unorm, 0},
		{"uastc to bc7", encode(ktx2.FormatUASTC), render3d.KTX2Upload{Array: true}, false, gpu.FormatBC7RGBAUnorm, 6},
		{"uastc decoded", encode(ktx2.FormatUASTC), render3d.KTX2Upload{Array: true, ForceRGBA8: true}, false, gpu.FormatRGBA8Unorm, 6},
		{"bc1 stepped", encode(ktx2.FormatBC1), render3d.KTX2Upload{Array: true}, true, gpu.FormatBC1RGBAUnorm, 6},
		{"uastc stepped", encode(ktx2.FormatUASTC), render3d.KTX2Upload{Array: true}, true, gpu.FormatBC7RGBAUnorm, 6},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(40, 4, gpu.FormatUndefined)
			t.Cleanup(sr.Close)
			var (
				tex     *render3d.GPUTexture
				sampler render3d.SamplerOptions
				err     error
			)
			if tc.stepped {
				l, err := render3d.StartLoadKTX2(nil, sr.Device(), tc.data, tc.opts)
				if err != nil {
					t.Fatal(err)
				}
				for !l.Step(time.Nanosecond) {
				}
				tex, sampler, err = l.Texture()
				if err != nil {
					t.Fatal(err)
				}
			} else if tex, sampler, err = render3d.LoadKTX2(nil, sr.Device(), tc.data, tc.opts); err != nil {
				t.Fatal(err)
			}
			if !tex.IsArray() || tex.Layers() != 4 || tex.MipLevels() != 4 || tex.Format() != tc.want {
				t.Fatalf("texture: array %v, %d layers, %d levels, %s; want an array of 4 layers, 4 levels, %s", tex.IsArray(), tex.Layers(), tex.MipLevels(), tex.Format(), tc.want)
			}
			var perLayer uint64
			for lvl := range uint32(4) {
				mw, mh := gpu.MipSize(size, size, lvl)
				perLayer += tc.want.ByteSize(mw, mh)
			}
			if tex.ByteSize() != 4*perLayer {
				t.Errorf("ByteSize = %d, want %d for 4 layers", tex.ByteSize(), 4*perLayer)
			}
			for l, got := range drawArrayStrips(t, sr, tex, sampler) {
				w := arrayColors[l]
				near := func(a, b uint8) bool { return max(a, b)-min(a, b) <= tc.tol }
				if !near(got.R, w.R) || !near(got.G, w.G) || !near(got.B, w.B) {
					t.Errorf("layer %d draws %v, want %v", l, got, w)
				}
			}
		})
	}
}

// TestLoadKTX2ArrayFromKTXCreate draws the 4-layer array `ktx create --layers 4` writes, with its mip levels, layer by layer.
func TestLoadKTX2ArrayFromKTXCreate(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(40, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	tex, sampler, err := render3d.LoadKTX2(nil, sr.Device(), readRefFixture(t, "array_rgba8_layers4.ktx2"), render3d.KTX2Upload{Array: true, Sampler: render3d.SamplerNearestClamp()})
	if err != nil {
		t.Fatal(err)
	}
	if tex.Layers() != 4 || tex.MipLevels() != 5 {
		t.Fatalf("texture has %d layers and %d levels, want 4 and 5", tex.Layers(), tex.MipLevels())
	}
	// uv (0.5, 0.5) samples each layer's bottom-right quadrant, whose color the fixture's palette rotates by the layer index and whose alpha falls by 40 a layer.
	want := []color.RGBA{{240, 220, 30, 255}, {250, 250, 250, 215}, {20, 20, 20, 175}, {230, 30, 30, 135}}
	for l, got := range drawArrayStrips(t, sr, tex, sampler) {
		if got != want[l] {
			t.Errorf("layer %d draws %v, want %v", l, got, want[l])
		}
	}
}

func TestLoadKTX2ArrayNeedsArrayOption(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(4, 4, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	array, err := ktx2.EncodeArray(solidLayers(4), ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := render3d.LoadKTX2(nil, dev, array, render3d.KTX2Upload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("LoadKTX2 without Array: error %v, want ErrInvalidTexture", err)
	}
	if _, err := render3d.StartLoadKTX2(nil, dev, array, render3d.KTX2Upload{}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("StartLoadKTX2 without Array: error %v, want ErrInvalidTexture", err)
	}

	// A one-layer array loads as a 2D texture without Array, and a 2D texture as a one-layer array with it.
	oneLayer, err := ktx2.EncodeArray(solidLayers(4)[:1], ktx2.Options{})
	if err != nil {
		t.Fatal(err)
	}
	plain, _, err := render3d.LoadKTX2(nil, dev, oneLayer, render3d.KTX2Upload{})
	if err != nil || plain.IsArray() || plain.Layers() != 1 {
		t.Fatalf("one-layer array without Array: array %v, %d layers, %v; want a 2D texture", plain.IsArray(), plain.Layers(), err)
	}
	single := encodeKTX2(t, solidLayers(4)[0], ktx2.FormatRGBA8, false, false, "")
	asArray, _, err := render3d.LoadKTX2(nil, dev, single, render3d.KTX2Upload{Array: true})
	if err != nil || !asArray.IsArray() || asArray.Layers() != 1 {
		t.Fatalf("2D texture with Array: array %v, %d layers, %v; want a one-layer array", asArray.IsArray(), asArray.Layers(), err)
	}
	if err := asArray.UpdateImage(dev, solidLayers(4)[1]); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("UpdateImage on a texture array: error %v, want ErrInvalidTexture", err)
	}

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	mat, err := render3d.NewCustomMaterial(nil, dev, render3d.CustomShaderDesc{
		Label:        "array-refused",
		Language:     render3d.ShaderWGSL,
		Source:       customMatWGSL3D,
		CameraLayout: camBuf.Layout(),
		Params:       customMatWGSLParams(),
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	if err := mat.SetTexture("albedo", asArray, nil); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("SetTexture with a texture array: error %v, want ErrInvalidTexture", err)
	}
	if err := mat.ApplyMap(map[string]any{"albedo": asArray}); !errors.Is(err, render3d.ErrInvalidTexture) {
		t.Errorf("ApplyMap with a texture array: error %v, want ErrInvalidTexture", err)
	}
	if err := mat.SetTexture("albedo", plain, nil); err != nil {
		t.Errorf("SetTexture with a 2D texture: %v", err)
	}
}
