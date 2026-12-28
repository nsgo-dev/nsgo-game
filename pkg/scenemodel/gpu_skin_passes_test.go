package scenemodel_test

import (
	"image"
	"image/color"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	_ "github.com/nsgo-dev/nsgo/gpu/headless"
)

const skinPassSize = 64

// skinPassTarget is a device to draw on and the means to read its frames back: the software renderer or the host's GPU.
type skinPassTarget struct {
	dev   *gpu.Device
	wait  func()
	err   func() error
	image func() (*image.RGBA, error)
}

func softwareSkinPassTarget(t *testing.T) skinPassTarget {
	sr := gpu.NewSoftwareRendererFromConfig(skinPassSize, skinPassSize, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	t.Cleanup(sr.Close)
	return skinPassTarget{dev: sr.Device(), wait: sr.WaitIdle, err: sr.LastError, image: func() (*image.RGBA, error) { return sr.Image(), nil }}
}

func hardwareSkinPassTarget(t *testing.T) skinPassTarget {
	hr := gametest.OpenHardwareRenderer(t, skinPassSize, skinPassSize, gpu.FormatDepth32Float)
	return skinPassTarget{dev: hr.Device(), wait: hr.WaitIdle, err: hr.LastError, image: hr.Image}
}

// skinPassFrame draws one frame of the 256-joint scene through every pass its environment and lights ask for: shadows, depth prepass, SSAO, color and SSR.
func skinPassFrame(t *testing.T, target skinPassTarget, disableGPU bool, opts scenemodel.RendererOptions, setup func(*scenemodel.Built, *scenemodel.Drawable), prepare func(*scenemodel.Renderer)) (*image.RGBA, *scenemodel.Renderer) {
	t.Helper()
	const size = skinPassSize
	built, bone, char, cam := build256JointSkinnedScene(t)
	// A bent box: its top follows the moved joint and its bottom stays with joint 0, and it has a silhouette for an outline.
	p := &char.Parts[0]
	p.Mesh = clipBoxMesh(1.4, 1.4, 0.6)
	p.Material.NormalTexture = nil
	p.Material.DoubleSided = false
	n := len(p.Mesh.Positions)
	p.VertexColors = make([]math3d.Vec4, n)
	p.Skin = &scenemodel.PartSkin{Joints: make([][4]uint16, n), Weights: make([]math3d.Vec4, n)}
	for i, pos := range p.Mesh.Positions {
		p.VertexColors[i] = math3d.Vec4{X: 1, Y: 0.4, Z: 0.3, W: 1}
		p.Skin.Weights[i] = math3d.Vec4{X: 1}
		if pos.Y > 0 {
			p.Skin.Joints[i][0] = 255
		}
	}
	bone.SetPosition(math3d.Vec3{X: 0.4, Z: 0.2})
	bone.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5))
	built.Lights[0].Node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.4))
	built.Environment.HasFog = false
	setup(built, char)

	opts.ColorFormat, opts.DepthFormat = gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float
	opts.ShadowResolution, opts.PointShadowResolution = 128, 128
	opts.DisableGPUSkinning = disableGPU
	r, err := scenemodel.NewRenderer(nil, target.dev, built, opts)
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetViewport(size, size)
	if prepare != nil {
		prepare(r)
	}
	rt, err := target.dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{Label: "skin.passes", Width: size, Height: size, ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth32Float})
	if err != nil {
		t.Fatalf("CreateRenderTarget: %v", err)
	}
	t.Cleanup(func() { _ = rt.Close() })
	var out *image.RGBA
	// The second frame moves the joint, as an animated character does.
	for frame := range 2 {
		if frame == 1 {
			bone.SetPosition(math3d.Vec3{X: 0.5, Z: 0.3})
		}
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatalf("PrepareScene: %v", err)
		}
		enc := target.dev.BeginEncoder()
		r.RecordShadows(enc)
		r.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{Texture: rt.Color, LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
			DepthStencil:     &gpu.DepthStencilAttachment{Texture: rt.Depth, DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreStore, ClearDepth: 1},
		})
		if err := r.RecordPost(enc, rt.Color, rt.Depth, nil); err != nil {
			t.Fatalf("RecordPost: %v", err)
		}
		target.dev.Submit(enc.Finish())
		target.wait()
		if err := target.err(); err != nil {
			t.Fatalf("frame %d: %v", frame, err)
		}
		src, err := target.image()
		if err != nil {
			t.Fatalf("read frame %d: %v", frame, err)
		}
		out = image.NewRGBA(src.Bounds())
		copy(out.Pix, src.Pix)
	}
	return out, r
}

// skinPassRigid binds every vertex of d to the moved joint. The renderer smooths outline normals by the triangles' corner angles, on the GPU path those of the rest pose, so the two paths outline a bent or stretched mesh slightly differently and the parity tests outline a rigid one.
func skinPassRigid(d *scenemodel.Drawable) {
	for i := range d.Parts[0].Skin.Joints {
		d.Parts[0].Skin.Joints[i][0] = 255
	}
}

func skinPassHoles() *scenemodel.Texture {
	img := image.NewNRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			a := uint8(255)
			if x == 1 || x == 2 {
				a = 0
			}
			img.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: a})
		}
	}
	return &scenemodel.Texture{Image: img}
}

func TestGPUSkinnedPassesMatchCPU(t *testing.T) {
	testGPUSkinnedPasses(t, softwareSkinPassTarget)
}

// TestGPUSkinnedPassesMatchCPUOnHardware runs the same passes on the host's GPU, where skinning needs a bone texture in FormatRGBA32Float. The test requires that no part falls back to the CPU, which would draw the same picture. Without a GPU it is skipped, or fails when gametest.EnvRequireHardwareGPU is set.
func TestGPUSkinnedPassesMatchCPUOnHardware(t *testing.T) {
	testGPUSkinnedPasses(t, hardwareSkinPassTarget)
}

// testGPUSkinnedPasses draws the same moving character skinned on the GPU and on the CPU through each pass that used to force the CPU path, and requires the same picture with no vertex upload.
func testGPUSkinnedPasses(t *testing.T, open func(*testing.T) skinPassTarget) {
	outline := func(d *scenemodel.Drawable) {
		skinPassRigid(d)
		m := &d.Parts[0].Material
		m.OutlineColor, m.OutlineWidth, m.OutlineScreen = math3d.Vec4{Y: 1, W: 1}, 3, true
	}
	mask := func(m *scenemodel.Material) {
		m.BaseColorTexture, m.AlphaMode, m.AlphaCutoff = skinPassHoles(), render3d.AlphaMask, 0.5
	}
	ssao := func(b *scenemodel.Built) {
		b.Environment.HasSSAO, b.Environment.SSAO = true, render3d.DefaultSSAOConfig()
	}
	light := func(b *scenemodel.Built, kind sceneformat.LightKind, pos math3d.Vec3) {
		b.Lights[0].Doc = sceneformat.LightDoc{Kind: kind, Intensity: sceneformat.Float32(40), Range: 20, Shadows: true}
		b.Lights[0].Node.SetPosition(pos)
		b.Lights[0].Node.SetRotation(math3d.QuatIdentity())
	}
	clip := func(r *scenemodel.Renderer) {
		r.SetClipPlanes(render3d.ClipPlanes{Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{Y: -1}, Distance: 0.3}}})
	}
	cases := []struct {
		name    string
		setup   func(*scenemodel.Built, *scenemodel.Drawable)
		prepare func(*scenemodel.Renderer)
	}{
		{name: "toon outline ssao", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3, Rim: 0.5}
			outline(d)
			ssao(b)
		}},
		{name: "world outline clipped", prepare: clip, setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			outline(d)
			m.OutlineScreen, m.OutlineWidth = false, 0.12
		}},
		{name: "toon clipped", prepare: clip, setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3}
		}},
		{name: "ssr", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			d.Parts[0].Material.Roughness = 0.1
			b.Environment.HasSSR, b.Environment.SSR = true, render3d.DefaultSSRConfig()
		}},
		{name: "mtoon outline ssao", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3, ShadeColor: math3d.Vec3{X: 0.2, Y: 0.1, Z: 0.6}, RimColor: math3d.Vec3{Z: 1}}
			outline(d)
			ssao(b)
		}},
		{name: "mtoon uncolored clipped", prepare: clip, setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3, ShadeColor: math3d.Vec3{X: 0.2, Y: 0.1, Z: 0.6}}
			d.Parts[0].VertexColors = nil
		}},
		{name: "toon added double-sided", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3}
			// Low alpha, or adding to the wall would saturate both shadings to white.
			m.AlphaMode, m.BaseColor.W, m.Blend, m.DoubleSided = render3d.AlphaBlend, 0.2, scenemodel.MaterialBlendAdd, true
		}},
		{name: "toon ssao on a stretched joint", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3, Rim: 0.5}
			ssao(b)
			d.Skin.Joints[255].SetScale(math3d.Vec3{X: 1.4, Y: 0.7, Z: 0.5})
		}},
		{name: "toon outline ssr on mirrored joints", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			m := &d.Parts[0].Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3, Rim: 0.5}
			m.Roughness = 0.1
			outline(d)
			b.Environment.HasSSR, b.Environment.SSR = true, render3d.DefaultSSRConfig()
			d.Skin.Joints[0].SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
			d.Skin.Joints[255].SetScale(math3d.Vec3{X: -1, Y: 1, Z: 1})
		}},
		{name: "masked ssao directional", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			mask(&d.Parts[0].Material)
			ssao(b)
		}},
		{name: "masked uncolored clipped directional", prepare: clip, setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			mask(&d.Parts[0].Material)
			d.Parts[0].VertexColors = nil
		}},
		{name: "masked cascades", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			mask(&d.Parts[0].Material)
			b.Lights[0].Doc.Shadow.Cascades = 2
		}},
		{name: "masked spot", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			mask(&d.Parts[0].Material)
			light(b, sceneformat.LightSpot, math3d.Vec3{Z: 4})
		}},
		{name: "masked point", setup: func(b *scenemodel.Built, d *scenemodel.Drawable) {
			mask(&d.Parts[0].Material)
			light(b, sceneformat.LightPoint, math3d.Vec3{Z: 3})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			target := open(t)
			gpuImg, gr := skinPassFrame(t, target, false, scenemodel.RendererOptions{}, tc.setup, tc.prepare)
			cpuImg, cr := skinPassFrame(t, target, true, scenemodel.RendererOptions{}, tc.setup, tc.prepare)
			if n := gr.SkinVertexUploadCount(); n != 0 {
				t.Errorf("GPU skinning uploaded vertices %d times", n)
			}
			if s := gr.FramePrepStats(); s.CPUSkinnedParts != 0 {
				t.Errorf("CPU-skinned parts %d by reason %v, want none", s.CPUSkinnedParts, s.CPUSkinnedBy)
			}
			if cr.SkinVertexUploadCount() == 0 {
				t.Error("the CPU reference uploaded no vertices")
			}
			// Rasterizing the two vertex streams may round a silhouette pixel differently.
			if n := pixelsDiffer(gpuImg, cpuImg, 8); n > 12 {
				t.Errorf("%d pixels differ between GPU and CPU skinning", n)
			}
			// A cel-shaded case must draw with cel shading on the GPU path, not with the PBR pipelines it had before.
			if strings.Contains(tc.name, "toon") {
				pbr, _ := skinPassFrame(t, target, false, scenemodel.RendererOptions{}, func(b *scenemodel.Built, d *scenemodel.Drawable) {
					tc.setup(b, d)
					d.Parts[0].Material.Shading = scenemodel.MaterialPBR
				}, tc.prepare)
				if n := pixelsDiffer(gpuImg, pbr, 8); n < 40 {
					t.Errorf("only %d pixels differ from PBR shading, want cel shading", n)
				}
			}
			// The passes under test must show: without the character the picture is another one.
			empty, _ := skinPassFrame(t, target, true, scenemodel.RendererOptions{}, func(b *scenemodel.Built, d *scenemodel.Drawable) {
				tc.setup(b, d)
				b.Drawables = slices.DeleteFunc(b.Drawables, func(o *scenemodel.Drawable) bool { return o == d })
			}, tc.prepare)
			if n := pixelsDiffer(cpuImg, empty, 8); n < 100 {
				t.Errorf("only %d pixels show the character", n)
			}
		})
	}
}

func TestGPUSkinnedClippedShadowsMatchCPU(t *testing.T) {
	testGPUSkinnedClippedShadows(t, softwareSkinPassTarget)
}

func TestGPUSkinnedClippedShadowsMatchCPUOnHardware(t *testing.T) {
	testGPUSkinnedClippedShadows(t, hardwareSkinPassTarget)
}

// testGPUSkinnedClippedShadows requires clipping planes with ClipShadows to cut a GPU-skinned character's shadow as they cut a CPU-skinned one's in each shadow map, for an opaque caster, which casts through the cutout pipelines only because it is clipped, and for a masked one.
func testGPUSkinnedClippedShadows(t *testing.T, open func(*testing.T) skinPassTarget) {
	light := func(b *scenemodel.Built, kind sceneformat.LightKind, pos math3d.Vec3) {
		b.Lights[0].Doc = sceneformat.LightDoc{Kind: kind, Intensity: sceneformat.Float32(40), Range: 20, Shadows: true}
		b.Lights[0].Node.SetPosition(pos)
		b.Lights[0].Node.SetRotation(math3d.QuatIdentity())
	}
	for _, tc := range []struct {
		name  string
		setup func(*scenemodel.Built)
	}{
		{"directional", func(*scenemodel.Built) {}},
		{"cascades", func(b *scenemodel.Built) { b.Lights[0].Doc.Shadow.Cascades = 2 }},
		{"spot", func(b *scenemodel.Built) { light(b, sceneformat.LightSpot, math3d.Vec3{X: 1.5, Z: 4}) }},
		{"point", func(b *scenemodel.Built) { light(b, sceneformat.LightPoint, math3d.Vec3{X: 1.5, Z: 3}) }},
	} {
		for _, masked := range []bool{false, true} {
			name := tc.name
			if masked {
				name += " masked"
			}
			t.Run(name, func(t *testing.T) {
				target := open(t)
				frame := func(disableGPU, clipShadows bool) (*image.RGBA, *scenemodel.Renderer) {
					return skinPassFrame(t, target, disableGPU, scenemodel.RendererOptions{}, func(b *scenemodel.Built, d *scenemodel.Drawable) {
						tc.setup(b)
						m := &d.Parts[0].Material
						if masked {
							m.BaseColorTexture, m.AlphaMode, m.AlphaCutoff = skinPassHoles(), render3d.AlphaMask, 0.5
						}
						// The character's own plane: one of the renderer's would also clip the wall its shadow falls on.
						m.ClipPlanes = &render3d.ClipPlanes{Planes: []render3d.ClipPlane{{Normal: math3d.Vec3{Y: -1}, Distance: 0.1}}, ClipShadows: clipShadows}
					}, nil)
				}
				gpuImg, gr := frame(false, true)
				cpuImg, _ := frame(true, true)
				if s := gr.FramePrepStats(); s.CPUSkinnedParts != 0 {
					t.Errorf("CPU-skinned parts %d by reason %v, want none", s.CPUSkinnedParts, s.CPUSkinnedBy)
				}
				if n := pixelsDiffer(gpuImg, cpuImg, 8); n > 12 {
					t.Errorf("%d pixels differ between GPU and CPU skinning", n)
				}
				full, _ := frame(true, false)
				if n := pixelsDiffer(cpuImg, full, 8); n < 40 {
					t.Errorf("clipping the shadow changes %d pixels, want a visibly cut shadow", n)
				}
			})
		}
	}
}

func TestGPUSkinnedPassesMatchCPUAtCoarserLOD(t *testing.T) {
	testGPUSkinnedCoarserLOD(t, softwareSkinPassTarget)
}

func TestGPUSkinnedPassesMatchCPUAtCoarserLODOnHardware(t *testing.T) {
	testGPUSkinnedCoarserLOD(t, hardwareSkinPassTarget)
}

// testGPUSkinnedCoarserLOD requires a character drawn at a coarser level with a subset of the joints to be the same picture on both skinning paths in the cel-shaded, outline, depth prepass, SSR and masked shadow passes.
func testGPUSkinnedCoarserLOD(t *testing.T, open func(*testing.T) skinPassTarget) {
	setup := func(outlined, lod bool) func(*scenemodel.Built, *scenemodel.Drawable) {
		return func(b *scenemodel.Built, d *scenemodel.Drawable) {
			p := &d.Parts[0]
			m := &p.Material
			m.Shading, m.Toon = scenemodel.MaterialToon, scenemodel.ToonShading{Bands: 3, Rim: 0.5}
			m.BaseColorTexture, m.AlphaMode, m.AlphaCutoff = skinPassHoles(), render3d.AlphaMask, 0.5
			m.Roughness = 0.1
			b.Environment.HasSSAO, b.Environment.SSAO = true, render3d.DefaultSSAOConfig()
			b.Environment.HasSSR, b.Environment.SSR = true, render3d.DefaultSSRConfig()
			if outlined {
				skinPassRigid(d)
				m.OutlineColor, m.OutlineWidth, m.OutlineScreen = math3d.Vec4{Y: 1, W: 1}, 3, true
			}
			if !lod {
				return
			}
			// The coarser level is narrower and bound to two of the 256 joints, and the camera is past the distance the finest one is drawn to.
			level := scenemodel.PartLOD{Mesh: clipBoxMesh(0.9, 1.4, 0.6), VertexColors: p.VertexColors, Skin: p.Skin, SkinJoints: []int{0, 255}}
			p.LODs = []scenemodel.PartLOD{{Mesh: p.Mesh, VertexColors: p.VertexColors, Skin: p.Skin, MaxDistance: 0.1}, level}
		}
	}
	for _, tc := range []struct {
		name     string
		outlined bool
	}{{"bent", false}, {"outlined", true}} {
		t.Run(tc.name, func(t *testing.T) {
			target := open(t)
			gpuImg, gr := skinPassFrame(t, target, false, scenemodel.RendererOptions{}, setup(tc.outlined, true), nil)
			cpuImg, _ := skinPassFrame(t, target, true, scenemodel.RendererOptions{}, setup(tc.outlined, true), nil)
			if n := gr.SkinVertexUploadCount(); n != 0 {
				t.Errorf("GPU skinning uploaded vertices %d times", n)
			}
			if s := gr.FramePrepStats(); s.CPUSkinnedParts != 0 {
				t.Errorf("CPU-skinned parts %d by reason %v, want none", s.CPUSkinnedParts, s.CPUSkinnedBy)
			}
			if n := pixelsDiffer(gpuImg, cpuImg, 8); n > 12 {
				t.Errorf("%d pixels differ between GPU and CPU skinning", n)
			}
			finest, _ := skinPassFrame(t, target, true, scenemodel.RendererOptions{}, setup(tc.outlined, false), nil)
			if n := pixelsDiffer(cpuImg, finest, 8); n < 100 {
				t.Errorf("only %d pixels differ from the finest level, want the coarser one drawn", n)
			}
		})
	}
}

// TestGPUSkinnedOutlineDraws requires both skinning paths to draw an outline around the character, so the parity test cannot pass with both outlines missing.
func TestGPUSkinnedOutlineDraws(t *testing.T) {
	for _, disableGPU := range []bool{false, true} {
		frame := func(width float32) *image.RGBA {
			img, _ := skinPassFrame(t, softwareSkinPassTarget(t), disableGPU, scenemodel.RendererOptions{}, func(b *scenemodel.Built, d *scenemodel.Drawable) {
				m := &d.Parts[0].Material
				m.OutlineColor, m.OutlineWidth, m.OutlineScreen = math3d.Vec4{Y: 1, W: 1}, width, true
			}, nil)
			return img
		}
		with, without := frame(3), frame(0)
		greener := 0
		var sample color.RGBA
		for i := 0; i+3 < len(with.Pix); i += 4 {
			if int(with.Pix[i+1]) > int(with.Pix[i])+60 && int(with.Pix[i+1]) > int(without.Pix[i+1])+60 {
				greener++
				sample = color.RGBA{R: with.Pix[i], G: with.Pix[i+1], B: with.Pix[i+2], A: with.Pix[i+3]}
			}
		}
		if greener < 40 {
			t.Errorf("DisableGPUSkinning %v: %d outline pixels (such as %v), %d pixels differ from no outline, want a line around the character", disableGPU, greener, sample, pixelsDiffer(with, without, 8))
		}
	}
}

// TestCPUSkinnedReasons requires FramePrepStats to say why a part is skinned on the CPU, and the shadow passes without a skinned caster to keep the character's shadow by doing so.
func TestCPUSkinnedReasons(t *testing.T) {
	cases := []struct {
		name    string
		disable bool
		setup   func(*scenemodel.Built, *scenemodel.Drawable)
		prepare func(*scenemodel.Renderer)
		want    scenemodel.CPUSkinReason
	}{
		{name: "disabled", disable: true, want: scenemodel.CPUSkinDisabled},
		{name: "collider", want: scenemodel.CPUSkinCollider, setup: func(_ *scenemodel.Built, d *scenemodel.Drawable) { d.Node.Collider = &scene3d.MeshCollider{} }},
		{name: "vsm", want: scenemodel.CPUSkinShadow, setup: func(b *scenemodel.Built, _ *scenemodel.Drawable) {
			b.Lights[0].Doc.Shadow.Filter = sceneformat.ShadowFilterVSM
		}},
		{name: "contact shadows", want: scenemodel.CPUSkinShadow, prepare: func(r *scenemodel.Renderer) {
			cfg := render3d.DefaultContactShadowConfig()
			if err := r.SetContactShadows(&cfg); err != nil {
				t.Fatalf("SetContactShadows: %v", err)
			}
		}},
		{name: "sheen", want: scenemodel.CPUSkinMaterial, setup: func(_ *scenemodel.Built, d *scenemodel.Drawable) {
			d.Parts[0].Material.Sheen.Color = [3]float32{1, 1, 1}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setup := tc.setup
			if setup == nil {
				setup = func(*scenemodel.Built, *scenemodel.Drawable) {}
			}
			_, r := skinPassFrame(t, softwareSkinPassTarget(t), tc.disable, scenemodel.RendererOptions{}, setup, tc.prepare)
			s := r.FramePrepStats()
			if s.CPUSkinnedParts != 1 || s.CPUSkinnedBy[tc.want] != 1 {
				t.Fatalf("CPU-skinned parts %d by reason %v, want one for %v", s.CPUSkinnedParts, s.CPUSkinnedBy, tc.want)
			}
		})
	}
	if got := scenemodel.CPUSkinShadow.String(); got != "shadow" {
		t.Errorf("CPUSkinShadow.String() = %q", got)
	}
}

// TestVSMShadowOfSkinnedCharacter requires a variance shadow map to hold a skinned character's shadow, which a GPU-skinned part left out.
func TestVSMShadowOfSkinnedCharacter(t *testing.T) {
	frame := func(shadow render3d.ShadowMode) *image.RGBA {
		img, _ := skinPassFrame(t, softwareSkinPassTarget(t), false, scenemodel.RendererOptions{}, func(b *scenemodel.Built, d *scenemodel.Drawable) {
			b.Lights[0].Doc.Shadow.Filter = sceneformat.ShadowFilterVSM
			b.Lights[0].Node.SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, math.Pi/4))
			d.Shadow = shadow
		}, nil)
		return img
	}
	if n := pixelsDiffer(frame(render3d.ShadowOn), frame(render3d.ShadowOff), 8); n < 40 {
		t.Fatalf("the character's shadow changes %d pixels", n)
	}
}
