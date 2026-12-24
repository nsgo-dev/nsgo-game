package render3d_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// thinLinesImage returns a size x size image of 1-texel-wide opaque lines (horizontal, vertical and at several slopes, wrapping at the edges) on a transparent background, the shape of foliage, fence and hair cards that averaged alpha erodes.
func thinLinesImage(size int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	on := color.NRGBA{R: 40, G: 200, B: 60, A: 255}
	// Each line steps along its major axis one texel at a time, at minor = off + major*num/den.
	lines := []struct {
		off, num, den int
		steep         bool
	}{
		{5, 0, 1, false}, {46, 0, 1, false}, {87, 0, 1, false},
		{13, 0, 1, true}, {58, 0, 1, true}, {99, 0, 1, true},
		{3, 1, 1, false}, {40, 2, 5, false}, {9, 3, 7, true}, {70, -1, 3, false},
	}
	for _, l := range lines {
		for i := range size {
			j := ((l.off+i*l.num/l.den)%size + size) % size
			if l.steep {
				img.SetNRGBA(j, i, on)
			} else {
				img.SetNRGBA(i, j, on)
			}
		}
	}
	return img
}

// alphaTestLevelWGSL draws a clip-space quad sampling one mip level of a texture with its sampler, discarding fragments whose alpha is below a cutoff and writing white for the rest, the way an alpha-tested material resolves coverage.
const alphaTestLevelWGSL = `
@group(0) @binding(0) var tex: texture_2d<f32>;
@group(0) @binding(1) var samp: sampler;

struct VertexIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct VertexOut {
	@builtin(position) pos: vec4<f32>,
	@location(0) uv: vec2<f32>,
}

@vertex
fn vs_main(in: VertexIn) -> VertexOut {
	var out: VertexOut;
	out.pos = vec4<f32>(in.pos, 1.0);
	out.uv = in.uv;
	return out;
}

@fragment
fn fs_main(in: VertexOut) -> @location(0) vec4<f32> {
	if (textureSampleLevel(tex, samp, in.uv, %d.0).a < %g) {
		discard;
	}
	return vec4<f32>(1.0);
}
`

// renderedCoverage draws tex's mip level over the whole of sr's target through a linearly filtering sampler, discarding alpha below cutoff, and returns the share of pixels that pass: the coverage an alpha-tested surface shows when it samples that level.
func renderedCoverage(t *testing.T, sr *gpu.SoftwareRenderer, tex *render3d.GPUTexture, level int, cutoff float32) float64 {
	t.Helper()
	dev := sr.Device()
	layout, err := render3d.TextureBindingLayout(nil, dev)
	if err != nil {
		t.Fatalf("TextureBindingLayout: %v", err)
	}
	mod, err := gpu.CompileWGSL(fmt.Sprintf(alphaTestLevelWGSL, level, cutoff))
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "alpha-test-level",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{layout},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat()}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline: %v", err)
	}
	samp, err := render3d.NewGPUSampler(nil, dev, render3d.SamplerLinearClamp())
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	bg, err := render3d.BindTexture(nil, dev, layout, tex, samp)
	if err != nil {
		t.Fatalf("BindTexture: %v", err)
	}
	quad, err := render3d.UploadMesh(nil, dev, texturedQuadMesh(-1, -1, 1, 1, 0, 0, 1, 1), render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}}})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(0, bg)
	quad.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	img := sr.Image()
	pass2, n := 0, 0
	for i := 0; i < len(img.Pix); i += 4 {
		n++
		if img.Pix[i] > 128 {
			pass2++
		}
	}
	return float64(pass2) / float64(n)
}

func TestAlphaCoverageMipsKeepThinLines(t *testing.T) {
	const cutoff = 0.5
	sr := gpu.NewSoftwareRenderer(256, 256, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	img := thinLinesImage(128)
	upload := func(opts render3d.TextureUpload) *render3d.GPUTexture {
		t.Helper()
		tex, err := render3d.UploadTexture(nil, dev, img, opts)
		if err != nil {
			t.Fatalf("UploadTexture: %v", err)
		}
		return tex
	}
	box := upload(render3d.TextureUpload{SRGB: true, Mipmaps: true})
	masked := upload(render3d.TextureUpload{SRGB: true, Mipmaps: true, AlphaCoverageCutoff: cutoff})

	level0 := renderedCoverage(t, sr, masked, 0, cutoff)
	if !(level0 >= 0.05) || !(level0 <= 0.15) {
		t.Fatalf("level 0 coverage = %.4f, want a sparse line pattern", level0)
	}
	// Levels down to 8x8 still have enough texels to show the base level's share; 4x4 and smaller cannot draw lines that thin.
	const resolvedLevels = 5
	for mip := 1; mip < resolvedLevels; mip++ {
		got, plain := renderedCoverage(t, sr, masked, mip, cutoff), renderedCoverage(t, sr, box, mip, cutoff)
		t.Logf("mip %d coverage: %.4f preserved, %.4f box-filtered, %.4f at level 0", mip, got, plain, level0)
		if !(math.Abs(got-level0) <= 0.1*level0) {
			t.Errorf("coverage-preserving mip %d coverage = %.4f, want within 10%% of level 0's %.4f", mip, got, level0)
		}
		// The plain box filter erodes the lines below the cutoff.
		if mip >= 2 && !(plain <= level0/4) {
			t.Errorf("box-filtered mip %d coverage = %.4f, want it to fall toward 0 from %.4f", mip, plain, level0)
		}
	}
	// Only alpha changes: every level's RGB is the box filter's.
	for mip := range masked.MipLevels() {
		got, want := readTextureSync(t, dev, sr, masked.Texture(), mip), readTextureSync(t, dev, sr, box.Texture(), mip)
		for i := 0; i < len(got); i += 4 {
			if !bytes.Equal(got[i:i+3], want[i:i+3]) {
				t.Fatalf("mip %d texel %d RGB = %v, want the box filter's %v", mip, i/4, got[i:i+3], want[i:i+3])
			}
		}
	}

	// UpdatePixels rebuilds the chain with the cutoff the texture was uploaded with.
	updated := upload(render3d.TextureUpload{SRGB: true, Mipmaps: true, AlphaCoverageCutoff: cutoff})
	if err := updated.UpdateImage(dev, image.NewNRGBA(img.Bounds())); err != nil {
		t.Fatalf("UpdateImage clear: %v", err)
	}
	if err := updated.UpdateImage(dev, img); err != nil {
		t.Fatalf("UpdateImage: %v", err)
	}
	assertSameTexture(t, dev, sr, updated, masked)

	// GPU mipmap generation cannot rescale alpha, so GPUMipmaps still builds the chain on the CPU, on upload and on UpdatePixels.
	if !dev.Features().MipmapGeneration {
		t.Fatal("software device does not report MipmapGeneration, so GPUMipmaps would not be exercised")
	}
	gpuMips := upload(render3d.TextureUpload{SRGB: true, GPUMipmaps: true, AlphaCoverageCutoff: cutoff})
	assertSameTexture(t, dev, sr, gpuMips, masked)
	if err := gpuMips.UpdateImage(dev, img); err != nil {
		t.Fatalf("UpdateImage GPUMipmaps: %v", err)
	}
	assertSameTexture(t, dev, sr, gpuMips, masked)
}

func TestAlphaCoverageLeavesOtherMipsByteIdentical(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	solid := checkerImage(16, color.NRGBA{R: 255, G: 255, B: 255, A: 255}, color.NRGBA{R: 30, G: 90, B: 10, A: 255})
	translucent := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			translucent.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 16), G: uint8(y * 16), B: 90, A: uint8((x + y) * 8)})
		}
	}
	for _, tc := range []struct {
		name   string
		img    image.Image
		cutoff float32
	}{
		// Coverage preservation finds nothing to correct where every texel passes.
		{"opaque mask", solid, 0.5},
		// Out-of-range cutoffs keep the box filter.
		{"cutoff above 1", translucent, 1.5},
		{"negative cutoff", translucent, -0.5},
		{"NaN cutoff", translucent, float32(math.NaN())},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := render3d.UploadTexture(nil, dev, tc.img, render3d.TextureUpload{SRGB: true, Mipmaps: true, AlphaCoverageCutoff: tc.cutoff})
			if err != nil {
				t.Fatalf("UploadTexture: %v", err)
			}
			want, err := render3d.UploadTexture(nil, dev, tc.img, render3d.TextureUpload{SRGB: true, Mipmaps: true})
			if err != nil {
				t.Fatalf("UploadTexture: %v", err)
			}
			assertSameTexture(t, dev, sr, got, want)
		})
	}
}

func TestMaskCoverageCutoff(t *testing.T) {
	nan := float32(math.NaN())
	for _, tc := range []struct {
		name                    string
		mode                    render3d.AlphaMode
		cutoff, baseAlpha, want float32
	}{
		{"mask", render3d.AlphaMask, 0.5, 1, 0.5},
		{"mask over translucent base color", render3d.AlphaMask, 0.4, 0.8, 0.5},
		{"opaque", render3d.AlphaOpaque, 0.5, 1, 0},
		{"blend", render3d.AlphaBlend, 0.5, 1, 0},
		{"zero cutoff keeps every fragment", render3d.AlphaMask, 0, 1, 0},
		{"cutoff above base alpha discards every fragment", render3d.AlphaMask, 0.9, 0.5, 0},
		{"transparent base color", render3d.AlphaMask, 0.5, 0, 0},
		{"NaN cutoff", render3d.AlphaMask, nan, 1, 0},
		{"NaN base alpha", render3d.AlphaMask, 0.5, nan, 0},
	} {
		if got := render3d.MaskCoverageCutoff(tc.mode, tc.cutoff, tc.baseAlpha); got != tc.want {
			t.Errorf("%s: MaskCoverageCutoff = %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestUploadGLTFMaterialsMaskBaseColorPreservesCoverage checks that a glTF image used as the base color of an opaque and of a MASK material uploads twice: box-filtered for the opaque one, byte for byte as before, and with coverage-preserving mips at the MASK cutoff for the other.
func TestUploadGLTFMaterialsMaskBaseColorPreservesCoverage(t *testing.T) {
	img := thinLinesImage(32)
	docJSON := func(materials string) string {
		return fmt.Sprintf(`{
			"asset": {"version": "2.0"},
			"images": [{"uri": %q}],
			"textures": [{"source": 0}],
			"materials": [%s]
		}`, pngDataURI(t, img), materials)
	}
	const (
		opaqueMat = `{"name": "Bark", "pbrMetallicRoughness": {"baseColorTexture": {"index": 0}}}`
		maskMat   = `{"name": "Leaves", "pbrMetallicRoughness": {"baseColorTexture": {"index": 0}, "baseColorFactor": [1, 1, 1, 0.8]}, "alphaMode": "MASK", "alphaCutoff": 0.4}`
	)
	sr := gpu.NewSoftwareRenderer(8, 8, gpu.FormatUndefined)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	t.Cleanup(func() { _ = defaults.Close() })
	upload := func(materials string) *render3d.GLTFMaterialSet {
		t.Helper()
		doc, err := gltf.Load([]byte(docJSON(materials)), nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		set, err := render3d.UploadGLTFMaterials(nil, dev, defaults, doc, render3d.GLTFMaterialUpload{})
		if err != nil {
			t.Fatalf("UploadGLTFMaterials: %v", err)
		}
		t.Cleanup(func() { _ = set.Close() })
		return set
	}
	info := func(set *render3d.GLTFMaterialSet, i int) render3d.GLTFMaterialInfo {
		t.Helper()
		in, ok := set.Info(i)
		if !ok {
			t.Fatalf("Info(%d) returned false", i)
		}
		return in
	}
	// The label names the image, so the references below are uploaded under the set's label.
	reference := func(set *render3d.GLTFMaterialSet, cutoff float32) *render3d.GPUTexture {
		t.Helper()
		tex, err := render3d.UploadTexture(nil, dev, img, render3d.TextureUpload{
			Label:               set.Texture(0, true).Texture().Desc().Label,
			SRGB:                true,
			Mipmaps:             true,
			AlphaCoverageCutoff: cutoff,
		})
		if err != nil {
			t.Fatalf("UploadTexture: %v", err)
		}
		return tex
	}

	both := upload(opaqueMat + "," + maskMat)
	bark, leaves := info(both, 0), info(both, 1)
	if both.TextureCount() != 2 || bark.BaseColor.Texture == leaves.BaseColor.Texture {
		t.Fatalf("TextureCount = %d with shared base color %v, want the MASK material's base color uploaded on its own", both.TextureCount(), bark.BaseColor.Texture == leaves.BaseColor.Texture)
	}
	if both.Texture(0, true) != bark.BaseColor.Texture {
		t.Error("Texture(0, true) should return the box-filtered upload when there is one")
	}
	assertSameTexture(t, dev, sr, bark.BaseColor.Texture, reference(both, 0))
	// The test passes at texture alpha 0.4 / 0.8 = 0.5.
	assertSameTexture(t, dev, sr, leaves.BaseColor.Texture, reference(both, 0.5))

	maskOnly := upload(maskMat)
	if got := maskOnly.Texture(0, true); got == nil || got != info(maskOnly, 0).BaseColor.Texture {
		t.Error("Texture(0, true) should fall back to the MASK material's upload")
	}
}
