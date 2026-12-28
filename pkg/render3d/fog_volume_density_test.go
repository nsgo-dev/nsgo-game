package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func makeTestDensityGrid() *render3d.FogVolumeDensityGrid {
	const (
		nx = 8
		ny = 8
		nz = 8
	)
	n := nx * ny * nz
	dens := make([]float32, n)
	temp := make([]float32, n)
	lightT := make([]float32, n)
	for k := range nz {
		fz := (float32(k)+0.5)/float32(nz) - 0.5
		for j := range ny {
			fy := (float32(j)+0.5)/float32(ny) - 0.5
			for i := range nx {
				fx := (float32(i)+0.5)/float32(nx) - 0.5
				r2 := fx*fx + fy*fy + fz*fz
				idx := i + nx*(j+ny*k)
				if r2 < 0.18 {
					dens[idx] = (0.18 - r2) * 5.0
				}
				if fy < -0.1 && r2 < 0.14 {
					temp[idx] = 0.95
				}
				// Sunlit top, self-shadowed bottom.
				lightT[idx] = 0.25 + 0.75*(float32(j)/float32(ny-1))
			}
		}
	}
	return &render3d.FogVolumeDensityGrid{
		NX:                 nx,
		NY:                 ny,
		NZ:                 nz,
		Density:            dens,
		Temperature:        temp,
		LightTransmittance: lightT,
	}
}

func TestFogVolumeDensityEvaluateRayMatchesGPU(t *testing.T) {
	const (
		w = 48
		h = 48
	)
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	grid := makeTestDensityGrid()
	tex3D, err := render3d.UploadFogVolumeDensityTexture(nil, dev, "test.density3d", grid, false)
	if err != nil {
		t.Fatalf("UploadFogVolumeDensityTexture: %v", err)
	}
	defer tex3D.Close()

	pass, err := render3d.NewFogVolumePass(nil, dev, render3d.FogVolumePassOptions{
		Label:        "test.fv.density",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewFogVolumePass: %v", err)
	}
	defer pass.Close()

	if pass.HasDensityPipeline() {
		t.Fatal("NewFogVolumePass compiled density pipeline eagerly, want lazy compilation")
	}

	vol := render3d.FogVolume{
		Shape:      render3d.FogBox,
		Transform:  math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2}),
		Density:    2.5,
		Color:      [3]float32{0.6, 0.62, 0.66},
		Anisotropy: 0.2,
		DensityVolume: &render3d.FogVolumeDensity{
			Texture: tex3D,
			Grid:    grid,
			Fire: &render3d.FogVolumeFire{
				Ignition:  0.6,
				Intensity: 1.2,
				EmissionRamp: [][3]float32{
					{0, 0, 0},
					{1.0, 0.25, 0.02},
					{1.0, 0.85, 0.35},
				},
			},
		},
	}

	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.22, Z: 0.25}, Intensity: 1.0},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.4}.Norm(),
			Color:     math3d.Vec3{X: 1.0, Y: 0.95, Z: 0.9},
			Intensity: 1.5,
		}},
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4.5}, 50*math.Pi/180, float32(w)/float32(h), 0.1, 50)

	n, err := pass.Prepare(dev, cam, float32(w), float32(h), lights, nil, []render3d.FogVolume{vol})
	if err != nil || n != 1 {
		t.Fatalf("Prepare = (%d, %v), want (1, nil)", n, err)
	}
	if !pass.HasDensityPipeline() {
		t.Fatal("expected HasDensityPipeline() == true after preparing density volume")
	}

	enc := dev.BeginEncoder()
	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x101820),
		}},
	})
	if err := pass.Draw(dev, rp, nil); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	rp.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	invVP, ok := cam.ViewProj().Inverse()
	if !ok {
		t.Fatal("camera ViewProj not invertible")
	}
	bg := math3d.Vec3{X: 0x10 / 255.0, Y: 0x18 / 255.0, Z: 0x20 / 255.0}

	// Compare interior pixels (smoke center and lower fire core) against CPU EvaluateRay.
	fireY := (h * 62) / 100
	upperY := (h * 38) / 100
	checkPixels := [][2]int{
		{w / 2, h / 2},  // center smoke
		{w / 2, fireY},  // lower fire base
		{w / 2, upperY}, // upper sunlit smoke
		{2, 2},          // outside volume (background untouched)
	}
	var maxDiff int
	for _, pt := range checkPixels {
		px, py := pt[0], pt[1]
		u := (float32(px) + 0.5) / float32(w)
		v := (float32(py) + 0.5) / float32(h)
		ndcX := u*2 - 1
		ndcY := 1 - v*2
		pNear := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 0, W: 1})
		pFar := invVP.MulVec4(math3d.Vec4{X: ndcX, Y: ndcY, Z: 1, W: 1})
		ro := math3d.Vec3{X: pNear.X / pNear.W, Y: pNear.Y / pNear.W, Z: pNear.Z / pNear.W}
		pf := math3d.Vec3{X: pFar.X / pFar.W, Y: pFar.Y / pFar.W, Z: pFar.Z / pFar.W}
		rd := pf.Sub(ro).Norm()

		eval := vol.EvaluateRay(ro, rd, float32(math.Inf(1)), lights)
		wantLin := eval.Composite(bg)
		got := img.RGBAAt(px, py)
		wantR := clampByte(wantLin.X)
		wantG := clampByte(wantLin.Y)
		wantB := clampByte(wantLin.Z)
		for _, d := range []int{absInt(int(got.R) - int(wantR)), absInt(int(got.G) - int(wantG)), absInt(int(got.B) - int(wantB))} {
			if d > maxDiff {
				maxDiff = d
			}
		}
		if absInt(int(got.R)-int(wantR)) > 8 || absInt(int(got.G)-int(wantG)) > 8 || absInt(int(got.B)-int(wantB)) > 8 {
			t.Errorf("pixel (%d,%d) GPU=(%d,%d,%d) CPU=(%d,%d,%d) (tau=%.3f)", px, py, got.R, got.G, got.B, wantR, wantG, wantB, eval.OpticalDepth)
		}
	}
	// Fire base pixel must be visibly warmer (higher R than B) than upper smoke pixel.
	firePx := img.RGBAAt(w/2, fireY)
	if firePx.R <= firePx.B+20 {
		t.Fatalf("expected warm fire emission at base pixel, got RGBA=%v", firePx)
	}
	_ = maxDiff
}

func TestFogVolumeDensityCameraInsideVolume(t *testing.T) {
	const (
		w = 32
		h = 32
	)
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	grid := makeTestDensityGrid()
	tex3D, err := render3d.UploadFogVolumeDensityTexture(nil, dev, "test.inside", grid, false)
	if err != nil {
		t.Fatalf("UploadFogVolumeDensityTexture: %v", err)
	}
	defer tex3D.Close()

	pass, err := render3d.NewFogVolumePass(nil, dev, render3d.FogVolumePassOptions{
		ColorFormat:  gpu.FormatRGBA8Unorm,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewFogVolumePass: %v", err)
	}
	defer pass.Close()

	vol := render3d.FogVolume{
		Shape:     render3d.FogBox,
		Transform: math3d.Scale(math3d.Vec3{X: 4, Y: 4, Z: 4}),
		Density:   2.0,
		Color:     [3]float32{0.8, 0.8, 0.8},
		DensityVolume: &render3d.FogVolumeDensity{
			Texture: tex3D,
			Grid:    grid,
		},
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.7, Y: 0.7, Z: 0.7}, Intensity: 1.0},
	}
	// Camera placed right inside the [-2, 2]^3 volume.
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 0.4}, 60*math.Pi/180, 1, 0.05, 50)

	if _, err := pass.Prepare(dev, cam, w, h, lights, nil, []render3d.FogVolume{vol}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	if err := pass.Draw(dev, rp, nil); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	rp.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()

	center := sr.Image().RGBAAt(w/2, h/2)
	if center.R < 20 {
		t.Fatalf("camera inside density volume rendered black center pixel %v, want visible smoke", center)
	}
}

func TestFogVolumeAnalyticPathDoesNotCompileDensityPipeline(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	pass, err := render3d.NewFogVolumePass(nil, dev, render3d.FogVolumePassOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewFogVolumePass: %v", err)
	}
	defer pass.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, 50*math.Pi/180, 1, 0.1, 50)
	analytic := render3d.FogVolume{
		Shape:     render3d.FogEllipsoid,
		Transform: math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2}),
		Density:   0.5,
		Color:     [3]float32{0.8, 0.8, 0.9},
	}
	if _, err := pass.Prepare(dev, cam, 32, 32, render3d.LightRig{}, nil, []render3d.FogVolume{analytic}); err != nil {
		t.Fatalf("Prepare analytic: %v", err)
	}
	if pass.HasDensityPipeline() {
		t.Fatal("analytic-only FogVolumePass must not compile density ray-march pipeline variant")
	}
}

func TestFogVolumePrepareSlotsInactiveDensityWithActiveAnalytic(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	grid := makeTestDensityGrid()
	tex3D, err := render3d.UploadFogVolumeDensityTexture(nil, dev, "test.inactive", grid, false)
	if err != nil {
		t.Fatalf("UploadFogVolumeDensityTexture: %v", err)
	}
	defer tex3D.Close()

	pass, err := render3d.NewFogVolumePass(nil, dev, render3d.FogVolumePassOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
	})
	if err != nil {
		t.Fatalf("NewFogVolumePass: %v", err)
	}
	defer pass.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, 50*math.Pi/180, 1, 0.1, 50)
	inactiveDensity := render3d.FogVolume{
		Shape:     render3d.FogBox,
		Transform: math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2}),
		Density:   0,
		DensityVolume: &render3d.FogVolumeDensity{
			Texture: tex3D,
		},
	}
	activeAnalytic := render3d.FogVolume{
		Shape:     render3d.FogEllipsoid,
		Transform: math3d.Scale(math3d.Vec3{X: 2, Y: 2, Z: 2}),
		Density:   0.5,
		Color:     [3]float32{0.8, 0.8, 0.9},
	}
	n, err := pass.PrepareSlots(dev, cam, 32, 32, render3d.LightRig{}, nil, []render3d.FogVolume{inactiveDensity, activeAnalytic})
	if err != nil || n != 2 {
		t.Fatalf("PrepareSlots = (%d, %v), want (2, nil)", n, err)
	}
	if pass.HasDensityPipeline() {
		t.Fatal("inactive density slot must not compile density pipeline")
	}
	enc := dev.BeginEncoder()
	rp := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
	})
	if err := pass.Draw(dev, rp, nil); err != nil {
		t.Fatalf("Draw: %v", err)
	}
	rp.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
}

func TestFogVolumeDensityRequiresTexture3D(t *testing.T) {
	no3D := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{Features: &gpu.Features{Depth32Float: true}})
	defer no3D.Close()
	dev := no3D.Device()
	if dev.SupportsTexture3D() {
		t.Fatal("expected SupportsTexture3D == false")
	}
	grid := makeTestDensityGrid()
	if _, err := render3d.UploadFogVolumeDensityTexture(nil, dev, "no3d", grid, false); !errors.Is(err, gpu.ErrUnsupported) {
		t.Fatalf("UploadFogVolumeDensityTexture without Texture3D = %v, want ErrUnsupported", err)
	}
}

func clampByte(v float32) byte {
	if v <= 0 {
		return 0
	}
	if v >= 1 {
		return 255
	}
	return byte(math.Round(float64(v) * 255))
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
