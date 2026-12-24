package render3d_test

import (
	"errors"
	"image"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

const (
	planarTestW = 64
	planarTestH = 64
)

const planarFlatSceneWGSL = render3d.CameraWGSL + `
struct PlanarTestDraw {
	model: mat4x4<f32>,
	color: vec4<f32>,
}

@group(1) @binding(0) var<uniform> draw_u: PlanarTestDraw;

struct PlanarTestIn {
	@location(0) pos: vec3<f32>,
	@location(1) normal: vec3<f32>,
	@location(2) uv: vec2<f32>,
}

struct PlanarTestOut {
	@builtin(position) clip: vec4<f32>,
}

@vertex
fn vs_main(in: PlanarTestIn) -> PlanarTestOut {
	var out: PlanarTestOut;
	out.clip = camera.view_proj * (draw_u.model * vec4<f32>(in.pos, 1.0));
	return out;
}

@fragment
fn fs_main(in: PlanarTestOut) -> @location(0) vec4<f32> {
	return draw_u.color;
}
`

type planarTestScene struct {
	dev      *gpu.Device
	cam      *render3d.CameraBuffer
	drawLay  *gpu.BindGroupLayout
	drawBuf  *gpu.Buffer
	drawBG   *gpu.BindGroup
	align    uint64
	nextSlot int
	pipeMain *gpu.Pipeline // CullBack
	pipeRefl *gpu.Pipeline // CullFront (for det == -1 reflection pass)
}

func newPlanarTestScene(t *testing.T, dev *gpu.Device, colorFmt, depthFmt gpu.TextureFormat, reversedZ bool, reflCull gpu.CullMode) *planarTestScene {
	t.Helper()
	cam, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	drawLay, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "planar.test.draw.layout",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:          0,
			Visibility:       gpu.StageVertex | gpu.StageFragment,
			Type:             gpu.BindingUniform,
			HasDynamicOffset: true,
		}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupLayoutDesc: %v", err)
	}
	align := uint64(dev.Limits().MinUniformBufferAlignment)
	if align < 256 {
		align = 256
	}
	drawBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "planar.test.draw.buf",
		Size:  32 * align,
		Usage: gpu.UsageUniform | gpu.UsageCopyDst,
	})
	if err != nil {
		t.Fatalf("CreateBuffer: %v", err)
	}
	drawBG, err := dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
		Label:   "planar.test.draw.bg",
		Layout:  drawLay,
		Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: drawBuf, Size: 80}},
	})
	if err != nil {
		t.Fatalf("CreateBindGroupDesc: %v", err)
	}
	mod, err := gpu.CompileWGSL(planarFlatSceneWGSL)
	if err != nil {
		t.Fatalf("CompileWGSL: %v", err)
	}
	mkPipe := func(cull gpu.CullMode) *gpu.Pipeline {
		p, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
			Label:         "planar.test.scene.pipe",
			Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
			Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
			Layouts:       []*gpu.BindGroupLayout{cam.Layout(), drawLay},
			VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
			Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
			DepthStencil:  render3d.DepthStencilState(depthFmt, true, reversedZ),
			Targets:       []gpu.ColorTargetState{{Format: colorFmt, WriteMask: gpu.ColorWriteAll}},
		})
		if err != nil {
			t.Fatalf("CreatePipeline: %v", err)
		}
		return p
	}
	return &planarTestScene{
		dev:      dev,
		cam:      cam,
		drawLay:  drawLay,
		drawBuf:  drawBuf,
		drawBG:   drawBG,
		align:    align,
		pipeMain: mkPipe(gpu.CullBack),
		pipeRefl: mkPipe(reflCull),
	}
}

func (s *planarTestScene) close() {
	_ = s.pipeRefl.Close()
	_ = s.pipeMain.Close()
	_ = s.drawBG.Close()
	_ = s.drawBuf.Close()
	_ = s.drawLay.Close()
	_ = s.cam.Close()
}

func (s *planarTestScene) draw(pass *gpu.RenderPass, camBuf *render3d.CameraBuffer, pipe *gpu.Pipeline, mesh *render3d.GPUMesh, model math3d.Mat4, col [4]float32) {
	if s.nextSlot >= 32 {
		s.nextSlot = 0
	}
	off := uint64(s.nextSlot) * s.align
	s.nextSlot++
	var data [80]byte
	for i, f := range model {
		putF32LE(data[i*4:], f)
	}
	for i, f := range col {
		putF32LE(data[64+i*4:], f)
	}
	s.dev.WriteBuffer(s.drawBuf, off, data[:])
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(1, s.drawBG, uint32(off))
	mesh.Draw(pass)
}

// makeHorizontalQuadMesh builds an upward-facing (+Y) XZ quad centered at the origin.
func makeHorizontalQuadMesh(t *testing.T, dev *gpu.Device, halfW, halfD float32) *render3d.GPUMesh {
	t.Helper()
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: 0, Z: halfD},
			{X: halfW, Y: 0, Z: halfD},
			{X: halfW, Y: 0, Z: -halfD},
			{X: -halfW, Y: 0, Z: -halfD},
		},
		Normals: []math3d.Vec3{
			math3d.Vec3Up(), math3d.Vec3Up(), math3d.Vec3Up(), math3d.Vec3Up(),
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	gm, err := render3d.UploadMesh(nil, dev, m, render3d.MeshUpload{Label: "planar.test.hquad"})
	if err != nil {
		t.Fatalf("UploadMesh hquad: %v", err)
	}
	return gm
}

// makeSlopedSeabedMesh builds a seabed quad sloping gently from a sandy beach
// at z = +4.0 (y = +0.6, crossing y = 0 at z = +2.5 to test shoreline foam and
// foreground occlusion) down to deep water (y = -3.4 at z = -6.0) so
// Beer-Lambert depth absorption transitions cleanly across the view.
func makeSlopedSeabedMesh(t *testing.T, dev *gpu.Device, halfW float32) *render3d.GPUMesh {
	t.Helper()
	m := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: 0.6, Z: 4.0},
			{X: halfW, Y: 0.6, Z: 4.0},
			{X: halfW, Y: -3.4, Z: -6.0},
			{X: -halfW, Y: -3.4, Z: -6.0},
		},
		Normals: []math3d.Vec3{
			math3d.Vec3Up(), math3d.Vec3Up(), math3d.Vec3Up(), math3d.Vec3Up(),
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	gm, err := render3d.UploadMesh(nil, dev, m, render3d.MeshUpload{Label: "water.test.seabed"})
	if err != nil {
		t.Fatalf("UploadMesh seabed: %v", err)
	}
	return gm
}

func readPlanarRGBA(t *testing.T, dev *gpu.Device, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	d := tex.Desc()
	var img *image.RGBA
	var readErr error
	dev.ReadTexture(tex, gpu.TextureRegion{Width: d.Width, Height: d.Height}, func(b []byte, err error) {
		readErr = err
		if err == nil {
			img = image.NewRGBA(image.Rect(0, 0, int(d.Width), int(d.Height)))
			copy(img.Pix, b)
		}
	})
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	if img == nil {
		t.Fatal("ReadTexture callback did not run")
	}
	return img
}

func TestPlanarReflectionObliqueClippingStdAndReversedZ(t *testing.T) {
	for _, tc := range []struct {
		name      string
		reversedZ bool
		scale     float32
	}{
		{"stdZ_full", false, 1.0},
		{"revZ_full", true, 1.0},
		{"stdZ_halfres", false, 0.5},
		{"revZ_halfres", true, 0.5},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(planarTestW, planarTestH, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			const colorFmt = gpu.FormatRGBA8Unorm
			const depthFmt = gpu.FormatDepth32Float

			prp, err := render3d.NewPlanarReflectionPass(nil, dev, render3d.PlanarReflectionOptions{
				Label:       "test.planar",
				Width:       planarTestW,
				Height:      planarTestH,
				Scale:       tc.scale,
				ColorFormat: colorFmt,
				DepthFormat: depthFmt,
				ReversedZ:   tc.reversedZ,
			})
			if err != nil {
				t.Fatalf("NewPlanarReflectionPass: %v", err)
			}
			defer prp.Close()

			if prp.ReflectionCullMode() != gpu.CullFront {
				t.Fatalf("ReflectionCullMode = %v, want CullFront", prp.ReflectionCullMode())
			}
			wantW := uint32(float32(planarTestW) * tc.scale)
			wantH := uint32(float32(planarTestH) * tc.scale)
			if prp.ReflectionWidth() != wantW || prp.ReflectionHeight() != wantH {
				t.Fatalf("reflection size = %dx%d, want %dx%d", prp.ReflectionWidth(), prp.ReflectionHeight(), wantW, wantH)
			}

			mainRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:       "test.main",
				Width:       planarTestW,
				Height:      planarTestH,
				ColorFormat: colorFmt,
				DepthFormat: depthFmt,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture: %v", err)
			}
			defer mainRT.Close()

			scene := newPlanarTestScene(t, dev, colorFmt, depthFmt, tc.reversedZ, prp.ReflectionCullMode())
			defer scene.close()
			box := makeOutlineUnitBoxMesh(t, dev)
			defer box.Close()
			mirror := makeHorizontalQuadMesh(t, dev, 6, 6)
			defer mirror.Close()

			// Camera above mirror plane y = 0, looking down at the mirror center (0, 0, 0).
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.5, Z: 5.5}, math3d.DegToRad(55), 1.0, 0.1, 100)
			cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
			cam.Projection.ReversedZ = tc.reversedZ
			mirrorPlane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up())

			// RED box ABOVE mirror at (0, +2.0, 0): sits above the direct center ray and reflects onto mirror center.
			redModel := math3d.TRS(math3d.Vec3{X: 0, Y: 2.0, Z: 0}, math3d.QuatIdentity(), math3d.Vec3{X: 1.8, Y: 1.8, Z: 1.8})
			// GREEN box BELOW mirror at (0, -1.6, 0.6): directly along the reflected ray behind the mirror plane!
			// Without oblique clipping it would occlude the RED box in the reflection pass.
			greenModel := math3d.TRS(math3d.Vec3{X: 0, Y: -1.6, Z: 0.6}, math3d.QuatIdentity(), math3d.Vec3{X: 3.0, Y: 1.4, Z: 3.0})

			enc := dev.BeginEncoder()
			prp.BeginFrame()

			// 1. Reflection pass (with oblique near-plane clipping and CullFront winding).
			reflPass, active, err := prp.BeginReflectionPass(enc, cam, mirrorPlane, core.RGB(0x081020))
			if err != nil {
				t.Fatalf("BeginReflectionPass: %v", err)
			}
			if !active || reflPass == nil {
				t.Fatal("BeginReflectionPass expected active=true for camera above mirror")
			}
			if rc, ok := prp.ReflectedCamera(); !ok || !(rc.Camera.Pos.Y < 0) {
				t.Fatalf("ReflectedCamera unexpected: ok=%v pos=%v", ok, rc.Camera.Pos)
			}
			scene.draw(reflPass, prp.CameraBuffer(), scene.pipeRefl, box, redModel, [4]float32{1.0, 0.05, 0.05, 1.0})
			scene.draw(reflPass, prp.CameraBuffer(), scene.pipeRefl, box, greenModel, [4]float32{0.05, 1.0, 0.05, 1.0})
			reflPass.End()

			// 2. Main pass: draw mirror surface sampling the planar reflection.
			scene.cam.WriteCamera(cam)
			mainPass := enc.BeginRenderPass(mainRT.PassDesc("main", core.RGB(0x081020), render3d.ClearDepth(tc.reversedZ)))
			if err := prp.DrawReflector(mainPass, cam, mirror, math3d.Mat4Identity(), render3d.DefaultReflectorOptions()); err != nil {
				t.Fatalf("DrawReflector: %v", err)
			}
			mainPass.End()

			dev.Submit(enc.Finish())

			img := readPlanarRGBA(t, dev, mainRT.Texture())
			redPixels := 0
			greenPixels := 0
			for y := range planarTestH {
				for x := range planarTestW {
					c := img.RGBAAt(x, y)
					if c.R > 180 && c.G < 60 && c.B < 60 {
						redPixels++
					}
					if c.G > 140 && c.R < 80 {
						greenPixels++
					}
				}
			}
			if redPixels < 40 {
				t.Fatalf("expected >= 40 reflected RED pixels in mirror, got %d (green=%d)", redPixels, greenPixels)
			}
			if greenPixels != 0 {
				t.Fatalf("oblique near plane leaked %d GREEN pixels from behind mirror (red=%d)", greenPixels, redPixels)
			}

			// Verify camera behind the mirror plane skips cleanly without error.
			belowCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: -2, Z: 5}, math3d.DegToRad(55), 1, 0.1, 100)
			belowCam.Projection.ReversedZ = tc.reversedZ
			enc2 := dev.BeginEncoder()
			p2, active2, err := prp.BeginReflectionPass(enc2, belowCam, mirrorPlane, core.RGB(0))
			if err != nil || active2 || p2 != nil {
				t.Fatalf("expected behind-plane BeginReflectionPass to return (nil, false, nil), got (%v, %v, %v)", p2, active2, err)
			}
			dev.Submit(enc2.Finish())
		})
	}
}

func TestPlanarReflectionResizeScopeResourcesAndLifecycle(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(planarTestW, planarTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	baseTex, baseBuf := render3d.ResourceTotals()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	cx := root.Child()
	prp, err := render3d.NewPlanarReflectionPass(cx, dev, render3d.PlanarReflectionOptions{
		Label:       "lifecycle.planar",
		Width:       64,
		Height:      48,
		Scale:       0.5,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewPlanarReflectionPass: %v", err)
	}
	if !prp.Valid() {
		t.Fatal("expected valid PlanarReflectionPass")
	}
	afterTex, afterBuf := render3d.ResourceTotals()
	if afterTex <= baseTex || afterBuf <= baseBuf {
		t.Fatalf("expected ResourceTotals to grow after creation: base=(%d,%d) after=(%d,%d)", baseTex, baseBuf, afterTex, afterBuf)
	}

	// No-op resize at same size.
	resized, err := prp.Resize(dev, 64, 48)
	if err != nil || resized {
		t.Fatalf("same-size Resize = (%v, %v), want (false, nil)", resized, err)
	}

	// Real resize to larger viewport.
	resized, err = prp.Resize(dev, 128, 96)
	if err != nil || !resized {
		t.Fatalf("Resize(128, 96) = (%v, %v), want (true, nil)", resized, err)
	}
	if prp.ReflectionWidth() != 64 || prp.ReflectionHeight() != 48 {
		t.Fatalf("post-Resize reflection size = %dx%d, want 64x48", prp.ReflectionWidth(), prp.ReflectionHeight())
	}

	// Disposing owning scope must close prp and restore exact ResourceTotals baseline.
	cx.Dispose()
	if prp.Valid() {
		t.Fatal("expected PlanarReflectionPass invalid after scope Dispose")
	}
	endTex, endBuf := render3d.ResourceTotals()
	if endTex != baseTex || endBuf != baseBuf {
		t.Fatalf("ResourceTotals leaked after scope Dispose: got (%d, %d), want (%d, %d)", endTex, endBuf, baseTex, baseBuf)
	}

	// Idempotent Close and post-Close safety.
	if err := prp.Close(); err != nil {
		t.Fatalf("second Close returned error: %v", err)
	}
	if _, err := prp.Resize(dev, 64, 64); !errors.Is(err, render3d.ErrInvalidPlanarReflection) {
		t.Fatalf("post-Close Resize error = %v, want ErrInvalidPlanarReflection", err)
	}
	enc := dev.BeginEncoder()
	if _, _, err := prp.BeginReflectionPass(enc, scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 2}, 1, 1, 0.1, 10), math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up()), core.RGB(0)); !errors.Is(err, render3d.ErrInvalidPlanarReflection) {
		t.Fatalf("post-Close BeginReflectionPass error = %v, want ErrInvalidPlanarReflection", err)
	}
	dev.Submit(enc.Finish())

	// Disposed scope rejected at construction.
	if _, err := render3d.NewPlanarReflectionPass(cx, dev, render3d.PlanarReflectionOptions{Width: 32, Height: 32}); !errors.Is(err, render3d.ErrInvalidPlanarReflection) {
		t.Fatalf("disposed scope constructor error = %v, want ErrInvalidPlanarReflection", err)
	}
}

func TestWaterPassFresnelAbsorptionFoamRipplesAndReversedZ(t *testing.T) {
	for _, revZ := range []bool{false, true} {
		mode := "stdZ"
		if revZ {
			mode = "revZ"
		}
		t.Run(mode, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(planarTestW, planarTestH, gpu.FormatDepth32Float)
			defer sr.Close()
			dev := sr.Device()

			const colorFmt = gpu.FormatRGBA8Unorm
			const depthFmt = gpu.FormatDepth32Float

			baseTex, baseBuf := render3d.ResourceTotals()

			prp, err := render3d.NewPlanarReflectionPass(nil, dev, render3d.PlanarReflectionOptions{
				Label:       "water.planar",
				Width:       planarTestW,
				Height:      planarTestH,
				Scale:       1.0,
				ColorFormat: colorFmt,
				DepthFormat: depthFmt,
				ReversedZ:   revZ,
			})
			if err != nil {
				t.Fatalf("NewPlanarReflectionPass: %v", err)
			}

			// DepthFormat zero => color-only water pass with manual SceneDepth occlusion & depth absorption.
			water, err := render3d.NewWaterPass(nil, dev, render3d.WaterPassOptions{
				Label:       "test.water",
				ColorFormat: colorFmt,
				ReversedZ:   revZ,
			})
			if err != nil {
				t.Fatalf("NewWaterPass: %v", err)
			}

			snap, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{
				Label: "water.snap",
			})
			if err != nil {
				t.Fatalf("NewFramebufferSnapshot: %v", err)
			}

			mainRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
				Label:       "water.main",
				Width:       planarTestW,
				Height:      planarTestH,
				ColorFormat: colorFmt,
				DepthFormat: depthFmt,
			})
			if err != nil {
				t.Fatalf("NewRenderTexture: %v", err)
			}

			scene := newPlanarTestScene(t, dev, colorFmt, depthFmt, revZ, prp.ReflectionCullMode())
			seabed := makeSlopedSeabedMesh(t, dev, 8)
			waterMesh := makeHorizontalQuadMesh(t, dev, 8, 8)
			box := makeOutlineUnitBoxMesh(t, dev)

			waterPlane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up())

			renderFrame := func(cam *scene3d.Camera, wopts render3d.WaterOptions, withRefl bool) *image.RGBA {
				enc := dev.BeginEncoder()
				prp.BeginFrame()
				water.BeginFrame()

				// 1. Planar reflection pass: bright RED sky/beacon above water.
				if withRefl {
					rp, active, err := prp.BeginReflectionPass(enc, cam, waterPlane, core.RGB(0xf02020))
					if err != nil || !active {
						t.Fatalf("BeginReflectionPass: active=%v err=%v", active, err)
					}
					// Draw a bright magenta box above water so reflections carry geometry too.
					aboveModel := math3d.TRS(math3d.Vec3{X: 0, Y: 3.0, Z: -2.0}, math3d.QuatIdentity(), math3d.Vec3{X: 4, Y: 2, Z: 4})
					scene.draw(rp, prp.CameraBuffer(), scene.pipeRefl, box, aboveModel, [4]float32{1.0, 0.1, 0.2, 1.0})
					rp.End()
					wopts.ReflectionTexture = prp.ReflectionTexture()
				}

				// 2. Opaque main pass: sloped sandy seabed underwater.
				scene.cam.WriteCamera(cam)
				op := enc.BeginRenderPass(mainRT.PassDesc("opaque", core.RGB(0x050810), render3d.ClearDepth(revZ)))
				scene.draw(op, scene.cam, scene.pipeMain, seabed, math3d.Mat4Identity(), [4]float32{0.85, 0.78, 0.55, 1.0})
				op.End()

				// 3. Snapshot opaque scene color in pass order.
				if err := snap.CaptureRenderTexture(enc, mainRT); err != nil {
					t.Fatalf("FramebufferSnapshot.CaptureRenderTexture: %v", err)
				}
				wopts.SceneColor = snap.Texture()
				wopts.SceneDepth = mainRT.DepthTexture()

				// 4. Color-only water pass (LoadLoad, no depth attachment aliasing).
				wp := enc.BeginRenderPass(gpu.RenderPassDesc{
					Label: "water",
					ColorAttachments: []gpu.ColorAttachment{{
						Texture: mainRT.ColorTexture(),
						LoadOp:  gpu.LoadLoad,
						StoreOp: gpu.StoreStore,
					}},
				})
				if err := water.DrawWater(wp, cam, waterMesh, math3d.Mat4Identity(), wopts); err != nil {
					t.Fatalf("DrawWater: %v", err)
				}
				wp.End()

				dev.Submit(enc.Finish())
				return readPlanarRGBA(t, dev, mainRT.Texture())
			}

			// A. Depth absorption & shoreline foam along sloped seabed (near bottom = shallow, near top = deep).
			camMid := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 4.5, Z: 8.0}, math3d.DegToRad(50), 1.0, 0.2, 100)
			camMid.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
			camMid.Projection.ReversedZ = revZ

			calmOpts := render3d.DefaultWaterOptions()
			calmOpts.ShallowColor = math3d.Vec3{X: 0.10, Y: 0.85, Z: 0.85}
			calmOpts.DeepColor = math3d.Vec3{X: 0.02, Y: 0.06, Z: 0.20}
			calmOpts.AbsorptionDepth = 1.5
			calmOpts.WaveStrength = 0 // flat calm for clean absorption & foam measurement
			calmOpts.SunIntensity = 0
			calmOpts.FoamDepth = 1.2
			calmOpts.FoamColor = math3d.Vec3{X: 0.98, Y: 0.98, Z: 0.98}
			calmOpts.FoamIntensity = 1.0
			calmOpts.ReflectionStrength = 0.05 // keep underwater absorption & foam dominant

			imgAbs := renderFrame(camMid, calmOpts, false)
			// Shoreline intersection occurs at z = +2.5 (seabed slopes from y=+0.6 at z=4 to y=-3.4 at z=-6).
			avgLuma := func(img *image.RGBA, y0, y1 int) float64 {
				var sum float64
				var n int
				for y := y0; y < y1; y++ {
					for x := planarTestW / 4; x < 3*planarTestW/4; x++ {
						c := img.RGBAAt(x, y)
						sum += 0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B)
						n++
					}
				}
				return sum / float64(max(n, 1))
			}
			// Project the exact shoreline (y=0, z=2.5) into screen space so we sample
			// the shallow foam band immediately on the water side (shoreY-3..shoreY)
			// and the dry foreground beach on the land side (shoreY+4).
			shoreScr, _, _ := camMid.WorldToScreen(math3d.Vec3{X: 0, Y: 0, Z: 2.5}, planarTestW, planarTestH)
			shoreY := int(math.Round(float64(shoreScr.Y)))
			shallowY0 := max(shoreY-3, 0)
			shallowY1 := max(shoreY, shallowY0+1)

			shallowLuma := avgLuma(imgAbs, shallowY0, shallowY1)
			deepLuma := avgLuma(imgAbs, 10, 20)
			if !(shallowLuma > deepLuma+30) {
				t.Fatalf("expected shallow shoreline + foam luma (%.1f) significantly brighter than deep absorption luma (%.1f)", shallowLuma, deepLuma)
			}

			// Verify disabling foam reduces shoreline brightness cleanly.
			noFoamOpts := calmOpts
			noFoamOpts.FoamDepth = 0
			imgNoFoam := renderFrame(camMid, noFoamOpts, false)
			noFoamShallowLuma := avgLuma(imgNoFoam, shallowY0, shallowY1)
			if !(shallowLuma > noFoamShallowLuma+25) {
				t.Fatalf("expected shoreline foam luma (%.1f) brighter than foam-disabled luma (%.1f)", shallowLuma, noFoamShallowLuma)
			}

			// Even with foam disabled, Beer-Lambert depth absorption must make shallow water brighter than deep water.
			noFoamDeepLuma := avgLuma(imgNoFoam, 10, 20)
			if !(noFoamShallowLuma > noFoamDeepLuma+25) {
				t.Fatalf("expected Beer-Lambert shallow luma (%.1f) brighter than deep luma (%.1f)", noFoamShallowLuma, noFoamDeepLuma)
			}

			// Verify dry foreground beach (above y = 0) occludes the water surface cleanly.
			beachY := min(shoreY+4, planarTestH-1)
			beach := imgNoFoam.RGBAAt(planarTestW/2, beachY)
			if beach.R < 180 || beach.G < 160 || beach.B > 170 {
				t.Fatalf("expected sandy beach to occlude water at (%d, %d), got RGBA=%v", planarTestW/2, beachY, beach)
			}

			// B. Fresnel viewing angle test: grazing angle reflects far more RED planar reflection than steep angle.
			fresnelOpts := render3d.DefaultWaterOptions()
			fresnelOpts.WaveStrength = 0
			fresnelOpts.SunIntensity = 0
			fresnelOpts.FoamDepth = 0
			fresnelOpts.DeepColor = math3d.Vec3{X: 0.02, Y: 0.05, Z: 0.25}
			fresnelOpts.ShallowColor = math3d.Vec3{X: 0.02, Y: 0.10, Z: 0.30}
			fresnelOpts.AbsorptionDepth = 0.25
			fresnelOpts.FresnelF0 = 0.02
			fresnelOpts.FresnelPower = 5.0
			fresnelOpts.ReflectionStrength = 1.0

			camSteep := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 7.0, Z: 1.5}, math3d.DegToRad(50), 1.0, 0.2, 100)
			camSteep.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
			camSteep.Projection.ReversedZ = revZ

			camGrazing := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.6, Z: 6.5}, math3d.DegToRad(50), 1.0, 0.2, 100)
			camGrazing.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
			camGrazing.Projection.ReversedZ = revZ

			imgSteep := renderFrame(camSteep, fresnelOpts, true)
			imgGrazing := renderFrame(camGrazing, fresnelOpts, true)
			steepCenter := imgSteep.RGBAAt(planarTestW/2, planarTestH/2)
			grazingCenter := imgGrazing.RGBAAt(planarTestW/2, planarTestH/2)
			if int(grazingCenter.R) <= int(steepCenter.R)+60 {
				t.Fatalf("expected grazing Fresnel reflection red (%d) >> steep red (%d)", grazingCenter.R, steepCenter.R)
			}

			// C. Animated dual-scrolling normal ripples + sun specular: Time=0 vs Time=1.5 visibly shifts pixels.
			rippleOpts := render3d.DefaultWaterOptions()
			rippleOpts.Time = 0.0
			rippleOpts.WaveScale = 0.6
			rippleOpts.WaveSpeed = 0.4
			rippleOpts.WaveStrength = 0.7
			rippleOpts.SunDir = math3d.Vec3{X: 0.0, Y: -0.55, Z: -0.83}.Norm()
			rippleOpts.SunIntensity = 2.5
			rippleOpts.Roughness = 0.18
			imgT0 := renderFrame(camMid, rippleOpts, true)

			rippleOpts.Time = 1.5
			imgT1 := renderFrame(camMid, rippleOpts, true)

			changed := 0
			for y := range planarTestH {
				for x := range planarTestW {
					a := imgT0.RGBAAt(x, y)
					b := imgT1.RGBAAt(x, y)
					dr := int(a.R) - int(b.R)
					dg := int(a.G) - int(b.G)
					db := int(a.B) - int(b.B)
					if dr*dr+dg*dg+db*db > 16 {
						changed++
					}
				}
			}
			if changed < 80 {
				t.Fatalf("expected animated ripples Time=0 vs Time=1.5 to shift >= 80 pixels, got %d", changed)
			}

			// Release everything and verify ResourceTotals() returns to exact baseline.
			_ = box.Close()
			_ = waterMesh.Close()
			_ = seabed.Close()
			scene.close()
			_ = mainRT.Close()
			_ = snap.Close()
			_ = water.Close()
			_ = prp.Close()

			// Idempotent second Close & post-Close safety.
			if err := water.Close(); err != nil {
				t.Fatalf("second WaterPass.Close: %v", err)
			}
			if water.Valid() {
				t.Fatal("expected WaterPass invalid after Close")
			}

			endTex, endBuf := render3d.ResourceTotals()
			if endTex != baseTex || endBuf != baseBuf {
				t.Fatalf("ResourceTotals leaked after WaterPass + PlanarReflectionPass Close: got (%d, %d), want (%d, %d)", endTex, endBuf, baseTex, baseBuf)
			}
		})
	}
}

func TestPlanarReflectionAndWaterNoGPUComputeProfile(t *testing.T) {
	const vw, vh = 64, 48
	var (
		prp      *render3d.PlanarReflectionPass
		water    *render3d.WaterPass
		mainRT   *render3d.RenderTexture
		snap     *render3d.FramebufferSnapshot
		scene    *planarTestScene
		waterQ   *render3d.GPUMesh
		seabed   *render3d.GPUMesh
		box      *render3d.GPUMesh
		frames   int
		frameErr error
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "water-nogpu-view",
			Style:  core.Style{Width: core.Pt(vw), Height: core.Pt(vh)},
			OnReady: func(dev *gpu.Device) {
				var err error
				prp, err = render3d.NewPlanarReflectionPass(cx, dev, render3d.PlanarReflectionOptions{
					Label:           "nogpu.planar",
					Width:           vw,
					Height:          vh,
					Scale:           0.5,
					ColorFormat:     gpu.FormatRGBA8Unorm,
					DepthFormat:     gpu.FormatDepth32Float,
					MainColorFormat: dev.SurfaceFormat(),
				})
				if err != nil {
					frameErr = err
					return
				}
				water, err = render3d.NewWaterPass(cx, dev, render3d.WaterPassOptions{
					Label:       "nogpu.water",
					ColorFormat: dev.SurfaceFormat(),
				})
				if err != nil {
					frameErr = err
					return
				}
				mainRT, err = render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
					Label:       "nogpu.scene",
					Width:       vw,
					Height:      vh,
					ColorFormat: gpu.FormatRGBA8Unorm,
					DepthFormat: gpu.FormatDepth32Float,
				})
				if err != nil {
					frameErr = err
					return
				}
				snap, err = render3d.NewFramebufferSnapshot(cx, dev, render3d.FramebufferSnapshotOptions{Label: "nogpu.snap"})
				if err != nil {
					frameErr = err
					return
				}
				scene = newPlanarTestScene(t, dev, gpu.FormatRGBA8Unorm, gpu.FormatDepth32Float, false, prp.ReflectionCullMode())
				waterQ = makeHorizontalQuadMesh(t, dev, 8, 8)
				seabed = makeSlopedSeabedMesh(t, dev, 8)
				box = makeOutlineUnitBoxMesh(t, dev)
			},
			OnFrame: func(frame *gpu.Frame) {
				if prp == nil || !prp.Valid() || water == nil || !water.Valid() {
					return
				}
				prp.BeginFrame()
				water.BeginFrame()

				cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 1.5, Z: 6.0}, math3d.DegToRad(52), float32(vw)/float32(vh), 0.2, 100)
				cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
				plane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up())

				rp, active, err := prp.BeginReflectionPass(frame, cam, plane, core.RGB(0x4080e0))
				if err != nil {
					frameErr = err
					return
				}
				if active {
					above := math3d.TRS(math3d.Vec3{X: 0, Y: 2.2, Z: 0}, math3d.QuatIdentity(), math3d.Vec3{X: 2.5, Y: 2.0, Z: 2.5})
					scene.draw(rp, prp.CameraBuffer(), scene.pipeRefl, box, above, [4]float32{1.0, 0.3, 0.1, 1.0})
					rp.End()
				}

				scene.cam.WriteCamera(cam)
				op := frame.BeginRenderPass(mainRT.PassDesc("nogpu.opaque", core.RGB(0x0a1420), 1.0))
				scene.draw(op, scene.cam, scene.pipeMain, seabed, math3d.Mat4Identity(), [4]float32{0.6, 0.55, 0.35, 1.0})
				op.End()

				if err := snap.CaptureRenderTexture(frame, mainRT); err != nil {
					frameErr = err
					return
				}

				// Render water directly to swapchain surface (color-only, LoadClear).
				wp := frame.BeginRenderPass(gpu.RenderPassDesc{Label: "nogpu.water"})
				wp.ClearColor(core.RGB(0x0c1424))
				wopts := render3d.DefaultWaterOptions()
				wopts.ReflectionTexture = prp.ReflectionTexture()
				wopts.SceneColor = snap.Texture()
				wopts.SceneDepth = mainRT.DepthTexture()
				wopts.Time = 0.75
				if err := water.DrawWater(wp, cam, waterQ, math3d.Mat4Identity(), wopts); err != nil {
					frameErr = err
					return
				}
				wp.End()

				frame.Submit()
				frames++
			},
		})
	}, nsgotest.Size(vw, vh), nsgotest.NoGPUCompute())

	defer func() {
		if box != nil {
			_ = box.Close()
		}
		if seabed != nil {
			_ = seabed.Close()
		}
		if waterQ != nil {
			_ = waterQ.Close()
		}
		if scene != nil {
			scene.close()
		}
	}()

	app.Advance(32 * time.Millisecond)
	if frameErr != nil {
		t.Fatalf("NoGPUCompute water frame error: %v", frameErr)
	}
	if frames == 0 {
		t.Fatal("OnFrame did not execute under NoGPUCompute")
	}
	img, err := app.GPUReadPixels("id:water-nogpu-view")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}
	nonBg := 0
	for y := range img.Bounds().Dy() {
		for x := range img.Bounds().Dx() {
			c := img.RGBAAt(x, y)
			if c.R > 30 || c.G > 40 || c.B > 60 {
				nonBg++
			}
		}
	}
	if nonBg < 200 {
		t.Fatalf("expected >= 200 rendered water pixels under NoGPUCompute, got %d", nonBg)
	}
}

func TestPlanarReflectionAndWaterValidation(t *testing.T) {
	nan := float32(math.NaN())

	badPR := []render3d.PlanarReflectionOptions{
		{Width: 0, Height: 64},
		{Width: 64, Height: 0},
		{Width: 64, Height: 64, Scale: -0.5},
		{Width: 64, Height: 64, Scale: 1.5},
		{Width: 64, Height: 64, Scale: nan},
		{Width: 64, Height: 64, ColorFormat: gpu.FormatDepth24Plus},
		{Width: 64, Height: 64, DepthFormat: gpu.FormatRGBA8Unorm},
		{Width: 64, Height: 64, SampleCount: 3},
		{Width: 64, Height: 64, ClipBias: nan},
	}
	for i, o := range badPR {
		if err := o.Validate(); !errors.Is(err, render3d.ErrInvalidPlanarReflection) {
			t.Fatalf("badPR[%d] error = %v, want ErrInvalidPlanarReflection", i, err)
		}
	}

	badRefl := []render3d.ReflectorOptions{
		{Tint: math3d.Vec3{X: -1}},
		{Reflectivity: 1.5},
		{Roughness: -0.1},
		{FresnelPower: -1},
		{FresnelF0: 2.0},
		{Distortion: nan},
		{Opacity: 1.5},
	}
	for i, o := range badRefl {
		if err := o.Validate(); !errors.Is(err, render3d.ErrInvalidPlanarReflection) {
			t.Fatalf("badRefl[%d] error = %v, want ErrInvalidPlanarReflection", i, err)
		}
	}

	badWP := []render3d.WaterPassOptions{
		{ColorFormat: gpu.FormatDepth32Float},
		{DepthFormat: gpu.FormatRGBA8Unorm},
		{SampleCount: 8},
	}
	for i, o := range badWP {
		if err := o.Validate(); !errors.Is(err, render3d.ErrInvalidWater) {
			t.Fatalf("badWP[%d] error = %v, want ErrInvalidWater", i, err)
		}
	}

	badWater := []render3d.WaterOptions{
		{AbsorptionDepth: -1},
		{FresnelF0: 1.2},
		{FresnelPower: nan},
		{ReflectionStrength: -0.1},
		{WaveStrength: -1},
		{SunIntensity: -0.5},
		{Roughness: 1.5},
		{FoamDepth: -1},
		{FoamIntensity: 2},
		{Opacity: -0.2},
	}
	for i, o := range badWater {
		if err := o.Validate(); !errors.Is(err, render3d.ErrInvalidWater) {
			t.Fatalf("badWater[%d] error = %v, want ErrInvalidWater", i, err)
		}
	}

	// Verify MSAA, 2D array, and depth-as-color textures are rejected by Validate().
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	msaaRT, err := dev.CreateRenderTarget(nil, gpu.RenderTargetDesc{
		Label:       "val.msaa",
		Width:       16,
		Height:      16,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
		SampleCount: 4,
	})
	if err != nil {
		t.Fatalf("CreateRenderTarget MSAA: %v", err)
	}
	defer msaaRT.Close()
	if err := (render3d.WaterOptions{SceneDepth: msaaRT.Depth}).Validate(); !errors.Is(err, render3d.ErrInvalidWater) {
		t.Fatalf("expected MSAA SceneDepth rejected, got %v", err)
	}

	arrRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
		Label:       "val.array",
		Width:       16,
		Height:      16,
		Layers:      2,
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture array: %v", err)
	}
	defer arrRT.Close()
	if err := (render3d.ReflectorOptions{NormalMap: arrRT.GPUTexture()}).Validate(); !errors.Is(err, render3d.ErrInvalidPlanarReflection) {
		t.Fatalf("expected 2D array NormalMap rejected on ReflectorOptions, got %v", err)
	}
	if err := (render3d.WaterOptions{ReflectionTexture: arrRT.GPUTexture()}).Validate(); !errors.Is(err, render3d.ErrInvalidWater) {
		t.Fatalf("expected 2D array ReflectionTexture rejected on WaterOptions, got %v", err)
	}
	if err := (render3d.WaterOptions{SceneColor: arrRT.GPUTexture()}).Validate(); !errors.Is(err, render3d.ErrInvalidWater) {
		t.Fatalf("expected 2D array SceneColor rejected on WaterOptions, got %v", err)
	}

	depthArrTex, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label:     "val.depth.array",
		Dimension: gpu.Dim2DArray,
		Width:     16,
		Height:    16,
		Layers:    2,
		MipLevels: 1,
		Format:    gpu.FormatDepth32Float,
		Usage:     gpu.TextureSampled | gpu.TextureRenderAttachment,
	})
	if err != nil {
		t.Fatalf("CreateTexture depth array: %v", err)
	}
	defer depthArrTex.Close()
	if err := (render3d.WaterOptions{SceneDepth: depthArrTex}).Validate(); !errors.Is(err, render3d.ErrInvalidWater) {
		t.Fatalf("expected 2D array SceneDepth rejected, got %v", err)
	}
}

func TestPlanarReflectionVerticalMirrorStylingAndNegativeClipBias(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(planarTestW, planarTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	const colorFmt = gpu.FormatRGBA8Unorm
	const depthFmt = gpu.FormatDepth32Float

	// 1. Vertical mirror at z = 0 with Normal = +Z and negative ClipBias larger than camera height in subtest 2.
	t.Run("vertical_mirror", func(t *testing.T) {
		prp, err := render3d.NewPlanarReflectionPass(nil, dev, render3d.PlanarReflectionOptions{
			Label:       "vert.planar",
			Width:       planarTestW,
			Height:      planarTestH,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
		})
		if err != nil {
			t.Fatalf("NewPlanarReflectionPass: %v", err)
		}
		defer prp.Close()

		mainRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "vert.main",
			Width:       planarTestW,
			Height:      planarTestH,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer mainRT.Close()

		scene := newPlanarTestScene(t, dev, colorFmt, depthFmt, false, prp.ReflectionCullMode())
		defer scene.close()
		box := makeOutlineUnitBoxMesh(t, dev)
		defer box.Close()
		wallMirror := makeOutlineQuadMesh(t, dev, 4, 4, false) // lies on z = 0 facing +Z
		defer wallMirror.Close()

		// Camera at (0, 0, 5) looking at vertical mirror z = 0.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, math3d.DegToRad(55), 1.0, 0.1, 100)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		wallPlane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3UnitZ())

		// RED box in front of mirror at z = +2.5 (visible in reflection); GREEN box behind mirror at z = -1.5 (must be clipped!).
		redModel := math3d.TRS(math3d.Vec3{X: 0, Y: 0, Z: 2.5}, math3d.QuatIdentity(), math3d.Vec3{X: 1.6, Y: 1.6, Z: 1.6})
		greenModel := math3d.TRS(math3d.Vec3{X: 0, Y: 0, Z: -1.5}, math3d.QuatIdentity(), math3d.Vec3{X: 3.0, Y: 3.0, Z: 1.0})

		// Build a non-flat tangent normal map for testing NormalMap + Distortion + Tint + Roughness + Fresnel.
		normPixels := make([]byte, 16*16*4)
		for i := 0; i < len(normPixels); i += 4 {
			normPixels[i+0] = 190
			normPixels[i+1] = 150
			normPixels[i+2] = 240
			normPixels[i+3] = 255
		}
		normTex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
			Width:  16,
			Height: 16,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: normPixels,
		}, render3d.TextureUpload{Label: "vert.norm"})
		if err != nil {
			t.Fatalf("UploadTexturePixels: %v", err)
		}
		defer normTex.Close()

		enc := dev.BeginEncoder()
		prp.BeginFrame()
		rp, active, err := prp.BeginReflectionPass(enc, cam, wallPlane, core.RGB(0x081020))
		if err != nil || !active {
			t.Fatalf("BeginReflectionPass vertical: active=%v err=%v", active, err)
		}
		scene.draw(rp, prp.CameraBuffer(), scene.pipeRefl, box, redModel, [4]float32{1.0, 0.05, 0.05, 1.0})
		scene.draw(rp, prp.CameraBuffer(), scene.pipeRefl, box, greenModel, [4]float32{0.05, 1.0, 0.05, 1.0})
		rp.End()

		mp := enc.BeginRenderPass(mainRT.PassDesc("vert.main", core.RGB(0x081020), 1.0))
		opts := render3d.ReflectorOptions{
			Tint:          math3d.Vec3{X: 1.0, Y: 0.9, Z: 0.9},
			BaseColor:     math3d.Vec3{X: 0.05, Y: 0.05, Z: 0.15},
			Reflectivity:  0.9,
			Roughness:     0.15,
			RoughnessFade: 0.5,
			FresnelPower:  3.0,
			FresnelF0:     0.5,
			Distortion:    0.03,
			NormalMap:     normTex,
			NormalUVScale: math3d.Vec2{X: 2, Y: 2},
			Opacity:       1.0,
		}
		if err := prp.DrawReflector(mp, cam, wallMirror, math3d.Mat4Identity(), opts); err != nil {
			t.Fatalf("DrawReflector vertical: %v", err)
		}
		mp.End()
		dev.Submit(enc.Finish())

		img := readPlanarRGBA(t, dev, mainRT.Texture())
		redPx, greenPx := 0, 0
		for y := range planarTestH {
			for x := range planarTestW {
				c := img.RGBAAt(x, y)
				if c.R > 90 && c.G < 60 {
					redPx++
				}
				if c.G > 120 && c.R < 80 {
					greenPx++
				}
			}
		}
		if redPx < 30 {
			t.Fatalf("expected >= 30 reflected RED pixels on vertical mirror, got %d", redPx)
		}
		if greenPx != 0 {
			t.Fatalf("vertical mirror leaked %d GREEN pixels from behind plane", greenPx)
		}
	})

	// 2. Negative ClipBias whose magnitude exceeds camera height must clamp cleanly and keep clipping active.
	t.Run("negative_clip_bias_clamped", func(t *testing.T) {
		prp, err := render3d.NewPlanarReflectionPass(nil, dev, render3d.PlanarReflectionOptions{
			Label:       "bias.planar",
			Width:       planarTestW,
			Height:      planarTestH,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
			ClipBias:    -0.5, // larger than camera height 0.15!
		})
		if err != nil {
			t.Fatalf("NewPlanarReflectionPass: %v", err)
		}
		defer prp.Close()

		mainRT, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "bias.main",
			Width:       planarTestW,
			Height:      planarTestH,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer mainRT.Close()

		scene := newPlanarTestScene(t, dev, colorFmt, depthFmt, false, prp.ReflectionCullMode())
		defer scene.close()
		box := makeOutlineUnitBoxMesh(t, dev)
		defer box.Close()
		mirror := makeHorizontalQuadMesh(t, dev, 8, 8)
		defer mirror.Close()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.15, Z: 4.5}, math3d.DegToRad(50), 1.0, 0.05, 100)
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: 0}, math3d.Vec3Up())
		plane := math3d.PlaneFromPointNormal(math3d.Vec3Zero(), math3d.Vec3Up())

		redAbove := math3d.TRS(math3d.Vec3{X: 0, Y: 1.5, Z: -1.0}, math3d.QuatIdentity(), math3d.Vec3{X: 2.5, Y: 2.0, Z: 2.5})
		greenBelow := math3d.TRS(math3d.Vec3{X: 0, Y: -1.5, Z: 0.5}, math3d.QuatIdentity(), math3d.Vec3{X: 4.0, Y: 1.4, Z: 4.0})

		enc := dev.BeginEncoder()
		rp, active, err := prp.BeginReflectionPass(enc, cam, plane, core.RGB(0x081020))
		if err != nil || !active {
			t.Fatalf("BeginReflectionPass bias: active=%v err=%v", active, err)
		}
		scene.draw(rp, prp.CameraBuffer(), scene.pipeRefl, box, redAbove, [4]float32{1.0, 0.05, 0.05, 1.0})
		scene.draw(rp, prp.CameraBuffer(), scene.pipeRefl, box, greenBelow, [4]float32{0.05, 1.0, 0.05, 1.0})
		rp.End()

		mp := enc.BeginRenderPass(mainRT.PassDesc("bias.main", core.RGB(0x081020), 1.0))
		if err := prp.DrawReflector(mp, cam, mirror, math3d.Mat4Identity(), render3d.DefaultReflectorOptions()); err != nil {
			t.Fatalf("DrawReflector bias: %v", err)
		}
		mp.End()
		dev.Submit(enc.Finish())

		img := readPlanarRGBA(t, dev, mainRT.Texture())
		greenPx := 0
		for y := range planarTestH {
			for x := range planarTestW {
				c := img.RGBAAt(x, y)
				if c.G > 140 && c.R < 80 {
					greenPx++
				}
			}
		}
		if greenPx != 0 {
			t.Fatalf("clamped negative ClipBias leaked %d GREEN pixels from behind plane", greenPx)
		}
	})
}

func TestPlanarReflectionAndWaterRingGrowthAndUnframedResizes(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	baseTex, baseBuf := render3d.ResourceTotals()

	root := core.NewRoot(core.RootOptions{})
	defer root.Dispose()
	cx := root.Child()

	prp, err := render3d.NewPlanarReflectionPass(cx, dev, render3d.PlanarReflectionOptions{
		Label:       "ring.planar",
		Width:       32,
		Height:      32,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewPlanarReflectionPass: %v", err)
	}
	water, err := render3d.NewWaterPass(cx, dev, render3d.WaterPassOptions{
		Label:       "ring.water",
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewWaterPass: %v", err)
	}
	rt, err := render3d.NewRenderTexture(cx, dev, render3d.RenderTextureDesc{
		Label:       "ring.target",
		Width:       32,
		Height:      32,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewRenderTexture: %v", err)
	}
	quad := makeHorizontalQuadMesh(t, dev, 2, 2)
	defer quad.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 5}, math3d.DegToRad(50), 1.0, 0.1, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	// 1. Exercise >64 draws in a single framed encoder to force uniform ring growth on both passes,
	// then call BeginFrame() to verify retired buffers & bind groups flush cleanly.
	enc := dev.BeginEncoder()
	prp.BeginFrame()
	water.BeginFrame()
	pass := enc.BeginRenderPass(rt.PassDesc("ring.draws", core.RGB(0), 1.0))
	for i := range 72 {
		opts := render3d.DefaultReflectorOptions()
		opts.Tint = math3d.Vec3{X: float32(i%5) * 0.2, Y: 0.5, Z: 0.8}
		if err := prp.DrawReflector(pass, cam, quad, math3d.Mat4Identity(), opts); err != nil {
			t.Fatalf("DrawReflector[%d]: %v", i, err)
		}
	}
	pass.End()

	wpass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label: "ring.water.draws",
		ColorAttachments: []gpu.ColorAttachment{{
			Texture: rt.ColorTexture(),
			LoadOp:  gpu.LoadLoad,
			StoreOp: gpu.StoreStore,
		}},
	})
	for i := range 72 {
		wopts := render3d.DefaultWaterOptions()
		wopts.Time = float32(i) * 0.1
		if err := water.DrawWater(wpass, cam, quad, math3d.Mat4Identity(), wopts); err != nil {
			t.Fatalf("DrawWater[%d]: %v", i, err)
		}
	}
	wpass.End()
	dev.Submit(enc.Finish())

	// Next frame BeginFrame flushes retired buffers and bind groups.
	prp.BeginFrame()
	water.BeginFrame()

	// 2. Repeated unframed resizes (24x) without calling BeginFrame on a fresh pass must stay bounded and leak-free.
	prpUnframed, err := render3d.NewPlanarReflectionPass(cx, dev, render3d.PlanarReflectionOptions{
		Label:       "unframed.planar",
		Width:       16,
		Height:      16,
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth32Float,
	})
	if err != nil {
		t.Fatalf("NewPlanarReflectionPass unframed: %v", err)
	}
	for i := range 24 {
		sz := uint32(16 + (i%4)*4)
		if _, err := prpUnframed.Resize(dev, sz, sz); err != nil {
			t.Fatalf("unframed Resize[%d]: %v", i, err)
		}
		enc2 := dev.BeginEncoder()
		p2 := enc2.BeginRenderPass(rt.PassDesc("unframed.draw", core.RGB(0), 1.0))
		if err := prpUnframed.DrawReflector(p2, cam, quad, math3d.Mat4Identity(), render3d.DefaultReflectorOptions()); err != nil {
			t.Fatalf("unframed DrawReflector[%d]: %v", i, err)
		}
		p2.End()
		dev.Submit(enc2.Finish())
	}

	cx.Dispose()
	_ = quad.Close()

	endTex, endBuf := render3d.ResourceTotals()
	if endTex != baseTex || endBuf != baseBuf {
		t.Fatalf("ResourceTotals leaked after ring growth + unframed resizes + scope Dispose: got (%d, %d), want (%d, %d)", endTex, endBuf, baseTex, baseBuf)
	}
}

func TestWaterPassInfiniteReversedZOrthoHardwareDepthAndBleedClamping(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(planarTestW, planarTestH, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	const colorFmt = gpu.FormatRGBA8Unorm
	const depthFmt = gpu.FormatDepth32Float

	// 1. Infinite reversed-Z (Far = +Inf) distant occlusion at Z = 600 where fixed 1e-5 epsilon would fail.
	t.Run("infinite_reversedZ_distant_occlusion", func(t *testing.T) {
		water, err := render3d.NewWaterPass(nil, dev, render3d.WaterPassOptions{
			Label:       "inf.water",
			ColorFormat: colorFmt,
			ReversedZ:   true,
		})
		if err != nil {
			t.Fatalf("NewWaterPass: %v", err)
		}
		defer water.Close()

		rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "inf.rt",
			Width:       planarTestW,
			Height:      planarTestH,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer rt.Close()

		scene := newPlanarTestScene(t, dev, colorFmt, depthFmt, true, gpu.CullFront)
		defer scene.close()
		box := makeOutlineUnitBoxMesh(t, dev)
		defer box.Close()
		waterMesh := makeHorizontalQuadMesh(t, dev, 1200, 1200)
		defer waterMesh.Close()

		// Camera looking at distant water around z = -600; bright yellow pillar stands ABOVE water at z = -550.
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 40, Z: 0}, math3d.DegToRad(40), 1.0, 0.2, float32(math.Inf(1)))
		cam.LookAt(math3d.Vec3{X: 0, Y: 0, Z: -600}, math3d.Vec3Up())
		cam.Projection.ReversedZ = true

		pillarModel := math3d.TRS(math3d.Vec3{X: 0, Y: 40, Z: -520}, math3d.QuatIdentity(), math3d.Vec3{X: 90, Y: 120, Z: 40})

		enc := dev.BeginEncoder()
		scene.cam.WriteCamera(cam)
		op := enc.BeginRenderPass(rt.PassDesc("inf.opaque", core.RGB(0x050810), render3d.ClearDepth(true)))
		scene.draw(op, scene.cam, scene.pipeMain, box, pillarModel, [4]float32{0.95, 0.85, 0.10, 1.0})
		op.End()

		wp := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label: "inf.water",
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: rt.ColorTexture(),
				LoadOp:  gpu.LoadLoad,
				StoreOp: gpu.StoreStore,
			}},
		})
		wopts := render3d.DefaultWaterOptions()
		wopts.SceneDepth = rt.DepthTexture()
		wopts.DeepColor = math3d.Vec3{X: 0.02, Y: 0.08, Z: 0.35}
		wopts.WaveStrength = 0
		wopts.SunIntensity = 0
		if err := water.DrawWater(wp, cam, waterMesh, math3d.Mat4Identity(), wopts); err != nil {
			t.Fatalf("DrawWater inf revZ: %v", err)
		}
		wp.End()
		dev.Submit(enc.Finish())

		// Center pixel sits on the yellow foreground pillar at z=-520 (in front of water at z=-600).
		// Proportional reversed-Z depth epsilon must keep the pillar unoccluded by water!
		img := readPlanarRGBA(t, dev, rt.Texture())
		center := img.RGBAAt(planarTestW/2, planarTestH/2)
		if center.R < 200 || center.G < 180 || center.B > 60 {
			t.Fatalf("distant reversed-Z pillar overwritten by water at center: got RGBA=%v", center)
		}
	})

	// 2. Orthographic camera + hardware depth mode + nil SceneColor/SceneDepth analytical sky fallback.
	t.Run("ortho_hw_depth_fallback", func(t *testing.T) {
		water, err := render3d.NewWaterPass(nil, dev, render3d.WaterPassOptions{
			Label:       "ortho.water",
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
			DepthWrite:  true,
		})
		if err != nil {
			t.Fatalf("NewWaterPass hw depth: %v", err)
		}
		defer water.Close()

		rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "ortho.rt",
			Width:       planarTestW,
			Height:      planarTestH,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer rt.Close()

		waterMesh := makeHorizontalQuadMesh(t, dev, 6, 6)
		defer waterMesh.Close()

		ortho := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 4, Z: 6}, 8, 1.0, 0.1, 50)
		ortho.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		enc := dev.BeginEncoder()
		wp := enc.BeginRenderPass(rt.PassDesc("ortho.water", core.RGB(0x000000), 1.0))
		wopts := render3d.DefaultWaterOptions()
		wopts.SkyColor = math3d.Vec3{X: 0.2, Y: 0.6, Z: 1.0}
		wopts.HorizonColor = math3d.Vec3{X: 0.5, Y: 0.8, Z: 1.0}
		if err := water.DrawWater(wp, ortho, waterMesh, math3d.Mat4Identity(), wopts); err != nil {
			t.Fatalf("DrawWater ortho hw depth: %v", err)
		}
		wp.End()
		dev.Submit(enc.Finish())

		img := readPlanarRGBA(t, dev, rt.Texture())
		c := img.RGBAAt(planarTestW/2, planarTestH/2)
		if c.B < 40 {
			t.Fatalf("expected blue water/sky fallback under ortho + hw depth, got RGBA=%v", c)
		}
	})

	// 3. Refraction bleed clamping: bright red above-water pillar and bright cyan sky-cleared background
	// must NOT bleed into refracted underwater floor pixels even with strong RefractionDistortion.
	t.Run("refraction_bleed_clamping", func(t *testing.T) {
		water, err := render3d.NewWaterPass(nil, dev, render3d.WaterPassOptions{
			Label:       "bleed.water",
			ColorFormat: colorFmt,
		})
		if err != nil {
			t.Fatalf("NewWaterPass: %v", err)
		}
		defer water.Close()

		rt, err := render3d.NewRenderTexture(nil, dev, render3d.RenderTextureDesc{
			Label:       "bleed.rt",
			Width:       planarTestW,
			Height:      planarTestH,
			ColorFormat: colorFmt,
			DepthFormat: depthFmt,
		})
		if err != nil {
			t.Fatalf("NewRenderTexture: %v", err)
		}
		defer rt.Close()

		snap, err := render3d.NewFramebufferSnapshot(nil, dev, render3d.FramebufferSnapshotOptions{Label: "bleed.snap"})
		if err != nil {
			t.Fatalf("NewFramebufferSnapshot: %v", err)
		}
		defer snap.Close()

		scene := newPlanarTestScene(t, dev, colorFmt, depthFmt, false, gpu.CullFront)
		defer scene.close()
		box := makeOutlineUnitBoxMesh(t, dev)
		defer box.Close()
		waterMesh := makeHorizontalQuadMesh(t, dev, 10, 10)
		defer waterMesh.Close()

		// Constant normal map pushing refract_uv strongly to the right (+U) so pixels immediately to the
		// left of the red pillar or sky gap attempt to sample into the pillar/sky!
		pushNormPix := make([]byte, 4*4*4)
		for i := 0; i < len(pushNormPix); i += 4 {
			pushNormPix[i+0] = 255 // nx = +1 -> shifts refract_uv +U
			pushNormPix[i+1] = 128 // ny = 0
			pushNormPix[i+2] = 128
			pushNormPix[i+3] = 255
		}
		pushNorm, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
			Width:  4,
			Height: 4,
			Format: gpu.FormatRGBA8Unorm,
			Pixels: pushNormPix,
		}, render3d.TextureUpload{Label: "bleed.norm"})
		if err != nil {
			t.Fatalf("UploadTexturePixels: %v", err)
		}
		defer pushNorm.Close()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 5, Z: 5}, math3d.DegToRad(50), 1.0, 0.2, 50)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		// Left half (x in [-2, 0]): dark blue submerged platform at y = -0.3.
		// Right half (x in [0.5, 2.5]): bright RED above-water wall rising to y = +2.5.
		// Gap between them (x in [0, 0.5]): sky-cleared bright GREEN background (no floor!).
		submerged := math3d.TRS(math3d.Vec3{X: -1.2, Y: -0.5, Z: 0}, math3d.QuatIdentity(), math3d.Vec3{X: 2.0, Y: 0.4, Z: 4.0})
		abovePillar := math3d.TRS(math3d.Vec3{X: 1.5, Y: 1.0, Z: 0}, math3d.QuatIdentity(), math3d.Vec3{X: 1.6, Y: 2.5, Z: 4.0})

		enc := dev.BeginEncoder()
		scene.cam.WriteCamera(cam)
		// Clear background to bright GREEN sky to detect sky-depth bleed!
		op := enc.BeginRenderPass(rt.PassDesc("bleed.opaque", core.RGB(0x00ff00), 1.0))
		scene.draw(op, scene.cam, scene.pipeMain, box, submerged, [4]float32{0.05, 0.10, 0.60, 1.0})
		scene.draw(op, scene.cam, scene.pipeMain, box, abovePillar, [4]float32{1.0, 0.0, 0.0, 1.0})
		op.End()

		if err := snap.CaptureRenderTexture(enc, rt); err != nil {
			t.Fatalf("CaptureRenderTexture: %v", err)
		}

		wp := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label: "bleed.water",
			ColorAttachments: []gpu.ColorAttachment{{
				Texture: rt.ColorTexture(),
				LoadOp:  gpu.LoadLoad,
				StoreOp: gpu.StoreStore,
			}},
		})
		wopts := render3d.DefaultWaterOptions()
		wopts.SceneColor = snap.Texture()
		wopts.SceneDepth = rt.DepthTexture()
		wopts.NormalMap = pushNorm
		wopts.WaveStrength = 1.0
		wopts.RefractionDistortion = 0.25 // aggressive +U push across the sky gap and into the red pillar!
		wopts.ReflectionStrength = 0.01
		wopts.FresnelF0 = 0.01
		wopts.SunIntensity = 0
		wopts.FoamDepth = 0
		wopts.ShallowColor = math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.9}
		wopts.DeepColor = math3d.Vec3{X: 0.02, Y: 0.04, Z: 0.2}
		if err := water.DrawWater(wp, cam, waterMesh, math3d.Mat4Identity(), wopts); err != nil {
			t.Fatalf("DrawWater bleed: %v", err)
		}
		wp.End()
		dev.Submit(enc.Finish())

		img := readPlanarRGBA(t, dev, rt.Texture())
		// Sample right on the submerged blue platform near its right edge (just left of the sky gap & red pillar).
		scr, _, vis := cam.WorldToScreen(math3d.Vec3{X: -0.4, Y: 0, Z: 0}, planarTestW, planarTestH)
		if !vis {
			t.Fatal("expected submerged test point visible")
		}
		c := img.RGBAAt(int(scr.X), int(scr.Y))
		if c.R > 80 {
			t.Fatalf("above-water red pillar bled into underwater refraction at (%d,%d): RGBA=%v", int(scr.X), int(scr.Y), c)
		}
		if c.G > 100 {
			t.Fatalf("sky-cleared bright green background bled into underwater refraction at (%d,%d): RGBA=%v", int(scr.X), int(scr.Y), c)
		}
	})
}
