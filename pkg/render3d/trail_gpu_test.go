package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/particles"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestTrailRendererZeroAllocsAndErrors(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })

	if _, err := render3d.NewTrailRenderer(nil, nil, camBuf.Layout(), nil, render3d.TrailRendererOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("nil dev = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewTrailRenderer(nil, dev, nil, nil, render3d.TrailRendererOptions{}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("nil camLayout = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := render3d.NewTrailRenderer(nil, dev, camBuf.Layout(), nil, render3d.TrailRendererOptions{BlendMode: render3d.TrailBlendMode(9)}); !errors.Is(err, render3d.ErrInvalidTrail) {
		t.Fatalf("bad blend mode = %v, want ErrInvalidTrail", err)
	}

	tr, err := render3d.NewTrailRenderer(nil, dev, camBuf.Layout(), nil, render3d.TrailRendererOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
		BlendMode:   render3d.TrailBlendAlpha,
		Capacity:    256,
	})
	if err != nil {
		t.Fatalf("NewTrailRenderer: %v", err)
	}
	t.Cleanup(func() { _ = tr.Close() })

	trail := render3d.NewTrail(render3d.TrailConfig{MaxPoints: 32, Width: 0.4})
	for i := range 20 {
		trail.AddPoint(math3d.Vec3{X: float32(i) * 0.2, Y: 0, Z: -3 - float32(i)*0.3})
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1, Z: 2}, math3d.DegToRad(60), 1, 0.1, 50)
	basis := render3d.CameraBasis{Pos: cam.Pos, Right: cam.Right(), Up: cam.Up(), Forward: cam.Forward()}

	if err := tr.UploadTrail(trail, basis); err != nil {
		t.Fatalf("UploadTrail: %v", err)
	}
	if tr.TriangleCount() != 2*19 {
		t.Fatalf("TriangleCount() = %d, want %d", tr.TriangleCount(), 2*19)
	}

	if allocs := testing.AllocsPerRun(50, func() {
		tr.Reset()
		tr.AppendTrail(trail, basis)
	}); allocs != 0 {
		t.Fatalf("steady-state TrailRenderer.AppendTrail allocs = %.2f, want 0", allocs)
	}
	if allocs := testing.AllocsPerRun(50, func() {
		if err := tr.UploadTrail(trail, basis); err != nil {
			t.Fatal(err)
		}
	}); !(allocs <= 1) {
		t.Fatalf("steady-state TrailRenderer.UploadTrail allocs = %.2f, want <= 1 (WriteBuffer copy)", allocs)
	}

	// Nil receiver, empty upload, dynamic grow, and idempotent Close.
	var nilTr *render3d.TrailRenderer
	if nilTr.Valid() || nilTr.VertexCount() != 0 || nilTr.TriangleCount() != 0 {
		t.Fatal("nil TrailRenderer returned non-zero state")
	}
	if err := nilTr.Close(); err != nil {
		t.Fatalf("nil TrailRenderer.Close() = %v", err)
	}
	smallTr, err := render3d.NewTrailRenderer(nil, dev, camBuf.Layout(), nil, render3d.TrailRendererOptions{
		ColorFormat: dev.SurfaceFormat(),
		DepthFormat: gpu.FormatDepth24Plus,
		Capacity:    6,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := smallTr.UploadStrip(nil); err != nil || smallTr.VertexCount() != 0 {
		t.Fatalf("empty UploadStrip = (%v, %d), want (nil, 0)", err, smallTr.VertexCount())
	}
	if err := smallTr.UploadTrail(trail, basis); err != nil || smallTr.TriangleCount() != 2*19 {
		t.Fatalf("growing UploadTrail = (%v, tris=%d), want (nil, %d)", err, smallTr.TriangleCount(), 2*19)
	}
	if err := smallTr.Close(); err != nil {
		t.Fatalf("first smallTr.Close() = %v", err)
	}
	if err := smallTr.Close(); err != nil {
		t.Fatalf("second smallTr.Close() = %v", err)
	}
}

// TestTrailRendererTexturedNearPlaneGolden draws:
//   - a textured alpha-blended ribbon crossing the camera's near plane (from z = +1.5 behind the camera
//     straight through the near plane at z = -1.0 out to z = -10.0) and passing behind an opaque wall at z = -5.0,
//   - an additive glowing ribbon on the right side (TrailBlendAdditive),
//
// verifying perspective-correct near-plane clipping (not skipped like the 2D canvas path) and depth testing
// on both Full and NoGPUCompute profiles against trail_textured_near_plane.png.
func TestTrailRendererTexturedNearPlaneGolden(t *testing.T) {
	const (
		width  = 240
		height = 180
	)

	// Build a 32x16 ribbon texture with bright cyan/gold longitudinal stripes and soft alpha edges across V.
	ribbonImg := image.NewNRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		v := (float64(y) + 0.5) / 16.0
		edge := 1.0 - 2.0*abs64(v-0.5) // 0 at edges, 1 at center
		a := uint8(min(max(edge*1.35, 0.15), 1.0) * 255)
		for x := range 32 {
			if (x/4)%2 == 0 {
				ribbonImg.SetNRGBA(x, y, color.NRGBA{R: 50, G: 230, B: 255, A: a})
			} else {
				ribbonImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 190, B: 45, A: a})
			}
		}
	}

	wallMesh := render3d.ColoredMesh{
		Positions: []math3d.Vec3{
			{X: -2.5, Y: -1.5, Z: -5.0},
			{X: -0.1, Y: -1.5, Z: -5.0},
			{X: -0.1, Y: 1.5, Z: -5.0},
			{X: -2.5, Y: 1.5, Z: -5.0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	renderProfile := func(t *testing.T, extraOpts ...nsgotest.Option) *image.RGBA {
		t.Helper()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 1.2, Z: 0}, math3d.DegToRad(60), float32(width)/float32(height), 1.0, 50)
		cam.LookAt(math3d.Vec3{Y: 0, Z: -5}, math3d.Vec3Up())
		basis := render3d.CameraBasis{Pos: cam.Pos, Right: cam.Right(), Up: cam.Up(), Forward: cam.Forward()}

		nearTrail := render3d.NewTrail(render3d.TrailConfig{
			MaxPoints: 32,
			Lifetime:  5 * time.Second,
			Width:     0.75,
			Color:     core.RGB(0xffffff),
		})
		// Runs from behind the camera (+1.5) straight across the near plane (z = -1.0) and behind the wall (z = -5.0).
		for _, p := range []math3d.Vec3{
			{X: -1.1, Y: 0.0, Z: -9.0},
			{X: -1.0, Y: 0.0, Z: -7.0},
			{X: -0.9, Y: 0.0, Z: -5.5},
			{X: -0.8, Y: 0.0, Z: -4.0},
			{X: -0.7, Y: 0.0, Z: -2.5},
			{X: -0.6, Y: 0.0, Z: -1.0},
			{X: -0.5, Y: 0.0, Z: -0.2},
			{X: -0.4, Y: 0.0, Z: 1.5},
		} {
			nearTrail.AddPoint(p)
		}

		addTrail := render3d.NewTrail(render3d.TrailConfig{
			MaxPoints: 32,
			Lifetime:  5 * time.Second,
			Width:     0.65,
			ColorGradient: particles.ColorCurve{
				{T: 0, Color: core.RGBA(0xff6b6b, 1.0)},
				{T: 1, Color: core.RGBA(0xffd93d, 0.2)},
			},
		})
		for _, p := range []math3d.Vec3{
			{X: 1.4, Y: -0.2, Z: -9.0},
			{X: 1.0, Y: 0.3, Z: -6.5},
			{X: 1.3, Y: 0.1, Z: -4.0},
			{X: 0.8, Y: -0.1, Z: -2.0},
			{X: 0.9, Y: 0.0, Z: 0.5},
		} {
			addTrail.AddPoint(p)
		}

		var (
			camBuf    *render3d.CameraBuffer
			defaults  *render3d.MaterialDefaults
			wallGPU   *render3d.GPUColoredMesh
			wallMat   *render3d.GPUUnlitMaterial
			wallPipe  *gpu.Pipeline
			ribbonTex *render3d.GPUTexture
			alphaTr   *render3d.TrailRenderer
			addTr     *render3d.TrailRenderer
		)

		return renderGPUView(t, width, height, extraOpts, func(cx *core.Scope, dev *gpu.Device) error {
			var err error
			if camBuf, err = render3d.NewCameraBuffer(cx, dev); err != nil {
				return err
			}
			if defaults, err = render3d.NewMaterialDefaults(cx, dev, render3d.MaterialDefaultsOptions{}); err != nil {
				return err
			}
			if wallGPU, err = render3d.UploadColoredMesh(cx, dev, wallMesh, render3d.MeshUpload{Label: "wall"}); err != nil {
				return err
			}
			wm := render3d.DefaultUnlitMaterial()
			wm.BaseColorFactor = [4]float32{0.22, 0.25, 0.34, 1.0}
			if wallMat, err = render3d.NewGPUUnlitMaterial(cx, dev, defaults, wm, render3d.MaterialUpload{Label: "wall"}); err != nil {
				return err
			}
			if wallPipe, err = render3d.NewUnlitPipeline(cx, dev, camBuf.Layout(), defaults.UnlitLayout(), render3d.UnlitPipelineOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				AlphaMode:   render3d.AlphaOpaque,
			}); err != nil {
				return err
			}
			if ribbonTex, err = render3d.UploadTexture(cx, dev, ribbonImg, render3d.TextureUpload{Label: "ribbon", SRGB: true}); err != nil {
				return err
			}
			if alphaTr, err = render3d.NewTrailRenderer(cx, dev, camBuf.Layout(), defaults, render3d.TrailRendererOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				BlendMode:   render3d.TrailBlendAlpha,
				Texture:     ribbonTex,
			}); err != nil {
				return err
			}
			addTr, err = render3d.NewTrailRenderer(cx, dev, camBuf.Layout(), defaults, render3d.TrailRendererOptions{
				ColorFormat: dev.SurfaceFormat(),
				DepthFormat: gpu.FormatDepth24Plus,
				BlendMode:   render3d.TrailBlendAdditive,
				Texture:     ribbonTex,
			})
			return err
		}, func(pass *gpu.RenderPass) error {
			pass.ClearColor(core.RGB(0x0d1321))
			pass.ClearDepth(1.0)
			camBuf.WriteCamera(cam)

			// 1. Opaque wall at z = -5.
			pass.SetPipeline(wallPipe)
			pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
			wallMat.Bind(pass)
			wallGPU.Draw(pass)

			// 2. Textured alpha trail crossing the near plane and depth-tested against the wall.
			if err := alphaTr.UploadTrail(nearTrail, basis); err != nil {
				return err
			}
			alphaTr.Draw(pass, camBuf.BindGroup())

			// 3. Textured additive trail on the right side.
			if err := addTr.UploadTrail(addTrail, basis); err != nil {
				return err
			}
			addTr.Draw(pass, camBuf.BindGroup())
			return nil
		})
	}

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}
	for _, p := range profiles {
		t.Run(p.name, func(t *testing.T) {
			img := renderProfile(t, p.opts...)

			// Verify the textured near-plane-crossing trail reaches the bottom foreground rows
			// (where a 2D affine canvas renderer would skip the near-plane segment) AND is occluded behind the wall.
			var bottomNearPx, additiveRightPx int
			for y := height - 25; y < height; y++ {
				for x := range width / 2 {
					c := img.RGBAAt(x, y)
					if c.G > 140 && (c.B > 160 || c.R > 160) {
						bottomNearPx++
					}
				}
			}
			for y := range height {
				for x := width / 2; x < width; x++ {
					c := img.RGBAAt(x, y)
					if c.R > 150 && c.G > 80 {
						additiveRightPx++
					}
				}
			}
			if bottomNearPx < 80 {
				t.Errorf("near-plane textured trail missing in bottom foreground: %d pixels", bottomNearPx)
			}
			if additiveRightPx < 100 {
				t.Errorf("additive trail missing on right half: %d pixels", additiveRightPx)
			}
			assertReference(t, "trail_textured_near_plane", img)
		})
	}
}

func abs64(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
