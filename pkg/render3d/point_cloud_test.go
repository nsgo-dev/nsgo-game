package render3d_test

import (
	"errors"
	"image"
	"image/color"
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

func TestPointCloudValidationAndConstructors(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	invalid := []struct {
		name string
		c    render3d.PointCloud
	}{
		{"empty", render3d.PointCloud{}},
		{"nan_pos", render3d.PointCloud{Positions: []math3d.Vec3{{X: nan}}}},
		{"inf_pos", render3d.PointCloud{Positions: []math3d.Vec3{{Y: inf}}}},
		{"bad_color_len", render3d.PointCloud{
			Positions: []math3d.Vec3{{}, {X: 1}},
			Colors:    []color.RGBA{{R: 255, A: 255}},
		}},
		{"bad_linear_color_len", render3d.PointCloud{
			Positions:    []math3d.Vec3{{}, {X: 1}},
			LinearColors: [][4]float32{{1, 0, 0, 1}},
		}},
		{"nan_linear_color", render3d.PointCloud{
			Positions:    []math3d.Vec3{{}},
			LinearColors: [][4]float32{{nan, 0, 0, 1}},
		}},
		{"bad_size_len", render3d.PointCloud{
			Positions: []math3d.Vec3{{}, {X: 1}},
			Sizes:     []float32{2},
		}},
		{"neg_size", render3d.PointCloud{
			Positions: []math3d.Vec3{{}},
			Sizes:     []float32{-1},
		}},
		{"nan_size", render3d.PointCloud{
			Positions: []math3d.Vec3{{}},
			Sizes:     []float32{nan},
		}},
	}
	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.c.Validate()
			if !errors.Is(err, render3d.ErrInvalidPointCloud) {
				t.Fatalf("Validate() = %v, want wrapping ErrInvalidPointCloud", err)
			}
		})
	}

	pc := render3d.NewPointCloud([]math3d.Vec3{{X: -1, Y: 2, Z: -3}, {X: 4, Y: -5, Z: 6}})
	if err := pc.Validate(); err != nil {
		t.Fatalf("NewPointCloud Validate: %v", err)
	}
	if pc.Count() != 2 {
		t.Fatalf("Count() = %d, want 2", pc.Count())
	}
	b := pc.Bounds()
	if b.Min != (math3d.Vec3{X: -1, Y: -5, Z: -3}) || b.Max != (math3d.Vec3{X: 4, Y: 2, Z: 6}) {
		t.Fatalf("Bounds() = %+v, want [-1,-5,-3]..[4,2,6]", b)
	}
	if !(render3d.PointCloud{}).Bounds().Empty() {
		t.Fatalf("empty PointCloud Bounds() should be empty")
	}

	cc := render3d.NewColoredPointCloud(pc.Positions, []color.RGBA{{R: 255, A: 255}, {G: 255, A: 255}})
	if err := cc.Validate(); err != nil {
		t.Fatalf("NewColoredPointCloud Validate: %v", err)
	}
	lc := render3d.NewLinearColoredPointCloud(pc.Positions, [][4]float32{{1, 0, 0, 1}, {0, 1, 0, 1}})
	if err := lc.Validate(); err != nil {
		t.Fatalf("NewLinearColoredPointCloud Validate: %v", err)
	}

	// Material validation and defaults.
	dm := render3d.DefaultPointsMaterial()
	if err := dm.Validate(); err != nil {
		t.Fatalf("DefaultPointsMaterial Validate: %v", err)
	}
	if dm.EffectiveSize() != render3d.DefaultPointSize {
		t.Fatalf("DefaultPointsMaterial EffectiveSize = %v, want %v", dm.EffectiveSize(), render3d.DefaultPointSize)
	}
	if (render3d.PointsMaterial{}).EffectiveSize() != render3d.DefaultPointSize {
		t.Fatalf("zero PointsMaterial EffectiveSize should default to DefaultPointSize")
	}
	badMats := []render3d.PointsMaterial{
		{Color: [4]float32{-1, 0, 0, 1}},
		{Color: [4]float32{1, 1, 1, 2}},
		{Emissive: [3]float32{0, -0.1, 0}},
		{Size: -2},
		{AlphaMode: render3d.AlphaMode(99)},
		{AlphaCutoff: 1.5},
	}
	for i, bm := range badMats {
		if err := bm.Validate(); !errors.Is(err, render3d.ErrInvalidPointCloud) {
			t.Fatalf("badMats[%d].Validate() = %v, want ErrInvalidPointCloud", i, err)
		}
	}

	// WGSL size and compilation checks.
	if len(render3d.PointsQuadWGSL) > 256*1024 || len(render3d.PointsListWGSL) > 256*1024 {
		t.Fatalf("WGSL exceeds 256 KiB limit")
	}
	if _, err := gpu.CompileWGSL(render3d.PointsQuadWGSL); err != nil {
		t.Fatalf("CompileWGSL(PointsQuadWGSL): %v", err)
	}
	if _, err := gpu.CompileWGSL(render3d.PointsListWGSL); err != nil {
		t.Fatalf("CompileWGSL(PointsListWGSL): %v", err)
	}
}

func countMatchingPixels(img *image.RGBA, pred func(c color.RGBA) bool) int {
	b := img.Bounds()
	n := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			if pred(img.RGBAAt(x, y)) {
				n++
			}
		}
	}
	return n
}

func TestPointsPipelineColorsTintAndUpdate(t *testing.T) {
	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))

	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.colors",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	defer pipe.Close()

	// Left point: sRGB red, right point: sRGB green.
	srgbCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions: []math3d.Vec3{{X: -0.9, Y: 0, Z: 0}, {X: 0.9, Y: 0, Z: 0}},
		Colors:    []color.RGBA{{R: 255, G: 0, B: 0, A: 255}, {R: 0, G: 255, B: 0, A: 255}},
	}, render3d.PointCloudUpload{Label: "srgb"})
	if err != nil {
		t.Fatalf("UploadPointCloud srgb: %v", err)
	}
	defer srgbCloud.Close()

	mat := render3d.DefaultPointsMaterial()
	mat.Size = 14

	img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), srgbCloud, mat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw srgb: %v", err)
		}
	})

	redPx := countMatchingPixels(img, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
	greenPx := countMatchingPixels(img, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
	if redPx < 100 || greenPx < 100 {
		t.Fatalf("expected red (%d) and green (%d) sRGB points >= 100 px each", redPx, greenPx)
	}

	// Material tint multiplies per-point linear color: white * (0.5, 0, 1) -> purple-ish.
	linCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{1, 1, 1, 1}},
	}, render3d.PointCloudUpload{Label: "linear"})
	if err != nil {
		t.Fatalf("UploadPointCloud linear: %v", err)
	}
	defer linCloud.Close()

	origBuf := linCloud.Buffer()
	origCap := linCloud.Capacity()

	tintMat := render3d.DefaultPointsMaterial()
	tintMat.Size = 16
	tintMat.Color = [4]float32{0.25, 0, 1, 1}
	pipe.BeginFrame()
	imgTint := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), linCloud, tintMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw tinted: %v", err)
		}
	})
	c := imgTint.RGBAAt(sz/2, sz/2)
	// Linear 0.25 -> sRGB ~0.537 (~137); linear 1.0 -> 255.
	if c.R < 110 || c.R > 165 || c.G > 10 || c.B < 240 {
		t.Fatalf("tinted center pixel = %+v, want sRGB (~137, 0, 255)", c)
	}

	// In-place Update (same count <= capacity) keeps the same GPU buffer.
	if err := linCloud.Update(dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{0, 1, 1, 1}},
	}); err != nil {
		t.Fatalf("in-place Update: %v", err)
	}
	if linCloud.Buffer() != origBuf || linCloud.Capacity() != origCap {
		t.Fatalf("in-place Update unexpectedly reallocated GPU buffer")
	}

	// Growing Update (more points than capacity) reallocates and renders all new points.
	if err := linCloud.Update(dev, render3d.PointCloud{
		Positions: []math3d.Vec3{
			{X: -1.0, Y: 0, Z: 0},
			{X: 0, Y: 0, Z: 0},
			{X: 1.0, Y: 0, Z: 0},
		},
		LinearColors: [][4]float32{
			{1, 1, 0, 1},
			{1, 1, 0, 1},
			{1, 1, 0, 1},
		},
	}); err != nil {
		t.Fatalf("growing Update: %v", err)
	}
	if linCloud.Count() != 3 || linCloud.Capacity() < 3 {
		t.Fatalf("after growing Update: count=%d cap=%d, want >= 3", linCloud.Count(), linCloud.Capacity())
	}
	pipe.BeginFrame()
	imgGrown := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), linCloud, mat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw grown: %v", err)
		}
	})
	yellowPx := countMatchingPixels(imgGrown, func(c color.RGBA) bool { return c.R > 200 && c.G > 200 && c.B < 30 })
	if yellowPx < 350 {
		t.Fatalf("expected 3 yellow 14x14 points (>= 350 px), got %d", yellowPx)
	}
}

func TestPointsPipelinePerPointSizesAndAttenuation(t *testing.T) {
	const sz = 160
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))

	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.sizes",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	defer pipe.Close()

	// 1. Per-point sizes at equal distance: left red (multiplier 1.0), right green (multiplier 2.5), center blue (multiplier 0 -> invisible).
	sizeCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions: []math3d.Vec3{
			{X: -1.0, Y: 0, Z: 0},
			{X: 1.0, Y: 0, Z: 0},
			{X: 0, Y: 0, Z: 0},
		},
		LinearColors: [][4]float32{
			{1, 0, 0, 1},
			{0, 1, 0, 1},
			{0, 0, 1, 1},
		},
		Sizes: []float32{1.0, 2.5, 0.0},
	}, render3d.PointCloudUpload{Label: "per_point_sizes"})
	if err != nil {
		t.Fatalf("UploadPointCloud sizes: %v", err)
	}
	defer sizeCloud.Close()

	mat := render3d.DefaultPointsMaterial()
	mat.Size = 8
	mat.SizeAttenuation = false

	imgSizes := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), sizeCloud, mat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw sizes: %v", err)
		}
	})
	smallRed := countMatchingPixels(imgSizes, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
	largeGreen := countMatchingPixels(imgSizes, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
	zeroBlue := countMatchingPixels(imgSizes, func(c color.RGBA) bool { return c.B > 200 && c.R < 30 && c.G < 30 })
	if smallRed < 40 {
		t.Fatalf("small red point too few pixels: %d", smallRed)
	}
	if largeGreen < smallRed*4 {
		t.Fatalf("expected 2.5x larger green point (%d px) to cover > 4x area of small red point (%d px)", largeGreen, smallRed)
	}
	if zeroBlue != 0 {
		t.Fatalf("zero-size blue point should emit 0 pixels, got %d", zeroBlue)
	}

	// 2. SizeAttenuation true vs false across camera distance.
	// Near red point at z = +1 (distance 3 from camera at z=4), far green point at z = -2 (distance 6, 2x farther).
	distCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions: []math3d.Vec3{
			{X: -0.6, Y: 0, Z: 1.0},
			{X: 1.2, Y: 0, Z: -2.0},
		},
		LinearColors: [][4]float32{
			{1, 0, 0, 1},
			{0, 1, 0, 1},
		},
	}, render3d.PointCloudUpload{Label: "distance"})
	if err != nil {
		t.Fatalf("UploadPointCloud distance: %v", err)
	}
	defer distCloud.Close()

	// SizeAttenuation: true -> near red point (dist 3) should have ~4x the pixel area of far green point (dist 6).
	attenMat := render3d.DefaultPointsMaterial()
	attenMat.Size = 0.6 // world-space diameter
	attenMat.SizeAttenuation = true
	pipe.BeginFrame()
	imgAtten := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), distCloud, attenMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw attenuated: %v", err)
		}
	})
	nearAtten := countMatchingPixels(imgAtten, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
	farAtten := countMatchingPixels(imgAtten, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
	if farAtten < 40 || nearAtten < farAtten*3 {
		t.Fatalf("SizeAttenuation=true: near=%d px, far=%d px; expected near >= 3x far and far >= 40", nearAtten, farAtten)
	}

	// SizeAttenuation: false -> both points keep constant pixel size regardless of distance.
	constMat := render3d.DefaultPointsMaterial()
	constMat.Size = 14
	constMat.SizeAttenuation = false
	pipe.BeginFrame()
	imgConst := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), distCloud, constMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw unattenuated: %v", err)
		}
	})
	nearConst := countMatchingPixels(imgConst, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
	farConst := countMatchingPixels(imgConst, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
	diff := nearConst - farConst
	if diff < 0 {
		diff = -diff
	}
	if nearConst < 120 || farConst < 120 || diff > 35 {
		t.Fatalf("SizeAttenuation=false: near=%d px, far=%d px; expected nearly equal pixel areas (~196 px)", nearConst, farConst)
	}
}

func TestPointsPipelineCircleDiscAndTexturedAlphaMask(t *testing.T) {
	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))

	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.disc_sprite",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	defer pipe.Close()

	cloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{1, 0, 0, 1}},
	}, render3d.PointCloudUpload{Label: "center"})
	if err != nil {
		t.Fatalf("UploadPointCloud: %v", err)
	}
	defer cloud.Close()

	// 1. CircleDisc = true (AlphaOpaque): center is red, corners of the 40x40 quad are discarded (black).
	discMat := render3d.DefaultPointsMaterial()
	discMat.Size = 40
	discMat.CircleDisc = true
	imgDisc := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, discMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw disc: %v", err)
		}
	})
	center := imgDisc.RGBAAt(sz/2, sz/2)
	corner := imgDisc.RGBAAt(sz/2-18, sz/2-18) // distance ~25.4 px > radius 20 px
	if center.R < 220 || center.G > 20 || center.B > 20 {
		t.Fatalf("CircleDisc center = %+v, want red", center)
	}
	if corner.R > 10 || corner.G > 10 || corner.B > 10 {
		t.Fatalf("CircleDisc corner = %+v, want discarded black background", corner)
	}
	discPx := countMatchingPixels(imgDisc, func(c color.RGBA) bool { return c.R > 200 })
	// Area of circle r=20 is pi*400 ≈ 1256 vs square 1600.
	if discPx < 1050 || discPx > 1400 {
		t.Fatalf("CircleDisc pixel count = %d, want ~1256 (inscribed circle of 40x40 quad)", discPx)
	}

	// 2. CircleDisc = true with AlphaBlend (soft anti-aliased edge) over non-zero background.
	blendMat := render3d.DefaultPointsMaterial()
	blendMat.Size = 40
	blendMat.CircleDisc = true
	blendMat.AlphaMode = render3d.AlphaBlend
	blendMat.Color = [4]float32{1, 1, 1, 0.5}
	pipe.BeginFrame()
	imgBlend := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, blendMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw blend disc: %v", err)
		}
	})
	blendCenter := imgBlend.RGBAAt(sz/2, sz/2)
	blendCorner := imgBlend.RGBAAt(sz/2-18, sz/2-18)
	if blendCenter.R < 100 || blendCenter.R > 160 {
		t.Fatalf("AlphaBlend 0.5 CircleDisc center = %+v, want half-blended red", blendCenter)
	}
	if blendCorner.R > 5 {
		t.Fatalf("AlphaBlend CircleDisc corner = %+v, want discarded", blendCorner)
	}

	// 3. Textured AlphaMask sprite with AlphaCutoff.
	// Build a 16x16 sprite: opaque cyan 8x8 center (alpha=255), outer ring alpha=40 (~0.16).
	spriteImg := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			if x >= 4 && x < 12 && y >= 4 && y < 12 {
				spriteImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 255, A: 255})
			} else {
				spriteImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 255, A: 40})
			}
		}
	}
	spriteTex, err := render3d.UploadTexture(nil, dev, spriteImg, render3d.TextureUpload{
		Label: "test.sprite",
		SRGB:  true,
	})
	if err != nil {
		t.Fatalf("UploadTexture sprite: %v", err)
	}
	defer spriteTex.Close()

	sampOpts := render3d.SamplerNearestClamp()
	sampOpts.Label = "test.sprite.nearest"
	spriteSamp, err := render3d.NewGPUSampler(nil, dev, sampOpts)
	if err != nil {
		t.Fatalf("NewGPUSampler: %v", err)
	}
	defer spriteSamp.Close()

	whiteCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
	}, render3d.PointCloudUpload{Label: "white"})
	if err != nil {
		t.Fatalf("UploadPointCloud white: %v", err)
	}
	defer whiteCloud.Close()

	spriteMat := render3d.DefaultPointsMaterial()
	spriteMat.Size = 32
	spriteMat.Texture = spriteTex
	spriteMat.Sampler = spriteSamp
	spriteMat.AlphaMode = render3d.AlphaMask
	spriteMat.AlphaCutoff = 0.5

	pipe.BeginFrame()
	imgSprite := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), whiteCloud, spriteMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw sprite: %v", err)
		}
	})
	sc := imgSprite.RGBAAt(sz/2, sz/2)
	sCorner := imgSprite.RGBAAt(sz/2-14, sz/2-14)
	if sc.R > 20 || sc.G < 220 || sc.B < 220 {
		t.Fatalf("sprite center = %+v, want opaque cyan", sc)
	}
	if sCorner.R > 10 || sCorner.G > 10 || sCorner.B > 10 {
		t.Fatalf("sprite corner (alpha=40 < cutoff 0.5) = %+v, want discarded black", sCorner)
	}

	// Lowering AlphaCutoff below 40/255 (~0.157) lets the outer magenta border survive.
	spriteMat.AlphaCutoff = 0.1
	pipe.BeginFrame()
	imgSpriteLow := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), whiteCloud, spriteMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw sprite low cutoff: %v", err)
		}
	})
	sCornerLow := imgSpriteLow.RGBAAt(sz/2-14, sz/2-14)
	if sCornerLow.R < 200 || sCornerLow.B < 200 || sCornerLow.G > 20 {
		t.Fatalf("sprite corner with cutoff=0.1 = %+v, want magenta border to survive", sCornerLow)
	}
}

func TestPointsPipelineDepthOcclusionStandardAndReversedZ(t *testing.T) {
	for _, reversedZ := range []bool{false, true} {
		name := "standard_z"
		if reversedZ {
			name = "reversed_z"
		}
		t.Run(name, func(t *testing.T) {
			const sz = 128
			sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer camBuf.Close()

			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
			cam.Projection.ReversedZ = reversedZ
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			camBuf.Write(render3d.NewCameraUniform(cam))

			// Opaque blue quad at z = 0 spanning [-0.6, 0.6]^2.
			occPipe, occBG, occUBuf := makeSolidQuadPipeline(t, dev, camBuf.Layout(), gpu.FormatRGBA8Unorm, gpu.FormatDepth24Plus, reversedZ)
			defer occPipe.Close()
			defer occBG.Close()
			defer occUBuf.Close()
			gpuOcc := makeOccluderMesh(t, dev)
			defer gpuOcc.Close()

			ptsPipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
				Label:        "test.points.depth." + name,
				ColorFormat:  gpu.FormatRGBA8Unorm,
				DepthFormat:  gpu.FormatDepth24Plus,
				ReversedZ:    reversedZ,
				CameraLayout: camBuf.Layout(),
			})
			if err != nil {
				t.Fatalf("NewPointsPipeline: %v", err)
			}
			defer ptsPipe.Close()

			// 3 points:
			//  - red at (0, +0.2, +0.6): IN FRONT of blue quad -> visible
			//  - green at (0, -0.2, -0.6): BEHIND blue quad -> occluded
			//  - yellow at (1.5, 0, -0.6): OUTSIDE blue quad -> visible
			cloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
				Positions: []math3d.Vec3{
					{X: 0, Y: 0.2, Z: 0.6},
					{X: 0, Y: -0.2, Z: -0.6},
					{X: 1.5, Y: 0, Z: -0.6},
				},
				LinearColors: [][4]float32{
					{1, 0, 0, 1},
					{0, 1, 0, 1},
					{1, 1, 0, 1},
				},
			}, render3d.PointCloudUpload{Label: "depth_pts"})
			if err != nil {
				t.Fatalf("UploadPointCloud: %v", err)
			}
			defer cloud.Close()

			mat := render3d.DefaultPointsMaterial()
			mat.Size = 10

			clearDepth := render3d.ClearDepth(reversedZ)
			img := renderSoftwareFrame(t, sr, clearDepth, func(pass *gpu.RenderPass) {
				pass.SetPipeline(occPipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(1, occBG)
				gpuOcc.Bind(pass)
				gpuOcc.Draw(pass)

				if err := ptsPipe.Draw(pass, camBuf.BindGroup(), cloud, mat, render3d.PointsDrawOptions{
					Resolution: math3d.Vec2{X: sz, Y: sz},
				}); err != nil {
					t.Errorf("Draw points: %v", err)
				}
			})

			redPx := countMatchingPixels(img, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
			greenPx := countMatchingPixels(img, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
			yellowPx := countMatchingPixels(img, func(c color.RGBA) bool { return c.R > 200 && c.G > 200 && c.B < 30 })
			bluePx := countMatchingPixels(img, func(c color.RGBA) bool { return c.B > 200 && c.R < 30 && c.G < 30 })

			if bluePx < 200 {
				t.Fatalf("expected blue occluder visible, got %d px", bluePx)
			}
			if redPx < 50 {
				t.Fatalf("expected front red point visible in front of occluder, got %d px", redPx)
			}
			if greenPx != 0 {
				t.Fatalf("expected back green point fully occluded by blue quad, got %d px", greenPx)
			}
			if yellowPx < 50 {
				t.Fatalf("expected unoccluded yellow side point visible, got %d px", yellowPx)
			}
		})
	}
}

func TestPointsPipelineFastPathAndMultiDrawUniformIsolation(t *testing.T) {
	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))

	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.fast_multi",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	defer pipe.Close()

	cloud1px, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{1, 1, 1, 1}},
	}, render3d.PointCloudUpload{Label: "1px"})
	if err != nil {
		t.Fatalf("UploadPointCloud 1px: %v", err)
	}
	defer cloud1px.Close()

	cloudLargeSize, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions: []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
		Sizes:     []float32{2.0},
	}, render3d.PointCloudUpload{Label: "large_sz"})
	if err != nil {
		t.Fatalf("UploadPointCloud large_sz: %v", err)
	}
	defer cloudLargeSize.Close()

	tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8UnormSRGB, Pixels: []byte{255, 255, 255, 255},
	}, render3d.TextureUpload{Label: "1x1", SRGB: true})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	defer tex.Close()

	// Verify CanUsePointListFastPath eligibility matrix.
	fastMat := render3d.DefaultPointsMaterial()
	fastMat.Size = 1.0
	if !pipe.CanUsePointListFastPath(cloud1px, fastMat) {
		t.Fatalf("expected 1 px unattenuated untextured square point to qualify for TopologyPointList fast path")
	}
	if pipe.CanUsePointListFastPath(cloudLargeSize, fastMat) {
		t.Fatalf("cloud with per-point size > 1 must not use TopologyPointList fast path")
	}
	m2 := fastMat
	m2.Size = 2.0
	if pipe.CanUsePointListFastPath(cloud1px, m2) {
		t.Fatalf("Size > 1 must not use TopologyPointList fast path")
	}
	m3 := fastMat
	m3.SizeAttenuation = true
	if pipe.CanUsePointListFastPath(cloud1px, m3) {
		t.Fatalf("SizeAttenuation must not use TopologyPointList fast path")
	}
	m4 := fastMat
	m4.CircleDisc = true
	if pipe.CanUsePointListFastPath(cloud1px, m4) {
		t.Fatalf("CircleDisc must not use TopologyPointList fast path")
	}
	m5 := fastMat
	m5.Texture = tex
	if pipe.CanUsePointListFastPath(cloud1px, m5) {
		t.Fatalf("textured PointsMaterial must not use TopologyPointList fast path")
	}

	// Render 1 px fast-path point and verify it hits the center pixel cleanly.
	img1px := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud1px, fastMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw 1px fast path: %v", err)
		}
	})
	whitePx := countMatchingPixels(img1px, func(c color.RGBA) bool { return c.R > 200 && c.G > 200 && c.B > 200 })
	if whitePx == 0 || whitePx > 9 {
		t.Fatalf("1 px fast-path point rendered %d pixels, want 1..9", whitePx)
	}

	// Multi-draw uniform isolation in a SINGLE encoder/pass, exceeding initial 64-slot ring cap (70 draws)
	// to verify pinned-slot isolation and deferred ring retirement (zero .Close() mid-encoder).
	pipe.BeginFrame()
	imgMulti := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		// Draw 0: red point on the left.
		mRed := render3d.DefaultPointsMaterial()
		mRed.Color = [4]float32{1, 0, 0, 1}
		mRed.Size = 12
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud1px, mRed, render3d.PointsDrawOptions{
			Model:      math3d.Translate(math3d.Vec3{X: -1.1, Y: 0, Z: 0}),
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw red: %v", err)
		}
		// 68 off-screen filler draws to force mid-encoder ring growth past 64 slots.
		mOff := render3d.DefaultPointsMaterial()
		mOff.Color = [4]float32{0, 0, 1, 1}
		mOff.Size = 4
		for i := range 68 {
			if err := pipe.Draw(pass, camBuf.BindGroup(), cloud1px, mOff, render3d.PointsDrawOptions{
				Model:      math3d.Translate(math3d.Vec3{X: float32(20 + i), Y: 0, Z: 0}),
				Resolution: math3d.Vec2{X: sz, Y: sz},
			}); err != nil {
				t.Errorf("Draw filler %d: %v", i, err)
			}
		}
		// Final draw: green point on the right.
		mGreen := render3d.DefaultPointsMaterial()
		mGreen.Color = [4]float32{0, 1, 0, 1}
		mGreen.Size = 12
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud1px, mGreen, render3d.PointsDrawOptions{
			Model:      math3d.Translate(math3d.Vec3{X: 1.1, Y: 0, Z: 0}),
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw green: %v", err)
		}
	})
	redPx := countMatchingPixels(imgMulti, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
	greenPx := countMatchingPixels(imgMulti, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
	if redPx < 80 || greenPx < 80 {
		t.Fatalf("multi-draw isolation across ring growth failed: red=%d px, green=%d px", redPx, greenPx)
	}
	// BeginFrame flushes retired rings cleanly.
	pipe.BeginFrame()
}

func TestPointsLifecycleGuardsAndZeroLeaks(t *testing.T) {
	// Nil receiver guards.
	var nilCloud *render3d.GPUPointCloud
	if nilCloud.Valid() || nilCloud.Count() != 0 || nilCloud.ByteSize() != 0 || nilCloud.Buffer() != nil || !nilCloud.Bounds().Empty() {
		t.Fatalf("nil GPUPointCloud methods returned unexpected non-zero values")
	}
	if err := nilCloud.Close(); err != nil {
		t.Fatalf("nil GPUPointCloud.Close: %v", err)
	}
	if err := nilCloud.Update(nil, render3d.NewPointCloud([]math3d.Vec3{{}})); !errors.Is(err, render3d.ErrInvalidPointCloud) {
		t.Fatalf("nil GPUPointCloud.Update = %v, want ErrInvalidPointCloud", err)
	}

	var nilPipe *render3d.PointsPipeline
	if nilPipe.Valid() || nilPipe.CanUsePointListFastPath(nil, render3d.DefaultPointsMaterial()) {
		t.Fatalf("nil PointsPipeline methods returned unexpected values")
	}
	nilPipe.BeginFrame()
	nilPipe.SetDevice(nil)
	if err := nilPipe.Close(); err != nil {
		t.Fatalf("nil PointsPipeline.Close: %v", err)
	}

	// Nil device guards.
	if _, err := render3d.UploadPointCloud(nil, nil, render3d.NewPointCloud([]math3d.Vec3{{}}), render3d.PointCloudUpload{}); err == nil {
		t.Fatalf("UploadPointCloud(nil dev) should fail")
	}
	if _, err := render3d.NewPointsPipeline(nil, nil, render3d.PointsPipelineOptions{}); err == nil {
		t.Fatalf("NewPointsPipeline(nil dev) should fail")
	}

	// Disposed scope guards & zero resource leaks on Close().
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()

	root := testNewRootScope(t)
	disposed := testChildScope(root)
	disposed.Dispose()
	if _, err := render3d.UploadPointCloud(disposed, dev, render3d.NewPointCloud([]math3d.Vec3{{}}), render3d.PointCloudUpload{}); !errors.Is(err, render3d.ErrInvalidPointCloud) {
		t.Fatalf("UploadPointCloud(disposed scope) = %v, want ErrInvalidPointCloud", err)
	}
	if _, err := render3d.NewPointsPipeline(disposed, dev, render3d.PointsPipelineOptions{CameraLayout: camBuf.Layout()}); !errors.Is(err, render3d.ErrInvalidPointCloud) {
		t.Fatalf("NewPointsPipeline(disposed scope) = %v, want ErrInvalidPointCloud", err)
	}

	countTracked := func() int {
		n := 0
		for _, r := range render3d.Resources() {
			if r.Owner == "point_cloud" {
				n++
			}
		}
		return n
	}
	before := countTracked()

	sc := testChildScope(root)
	cloud, err := render3d.UploadPointCloud(sc, dev, render3d.NewPointCloud([]math3d.Vec3{{}, {X: 1}}), render3d.PointCloudUpload{
		Label:    "leak_check",
		Retained: true,
	})
	if err != nil {
		t.Fatalf("UploadPointCloud: %v", err)
	}
	pipe, err := render3d.NewPointsPipeline(sc, dev, render3d.PointsPipelineOptions{
		Label:        "leak_check.pipe",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
		Retained:     true,
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	if countTracked() <= before {
		t.Fatalf("expected point_cloud resources to be tracked in render3d.Resources()")
	}
	if cloud.ByteSize() != 2*render3d.PointCloudStride {
		t.Fatalf("ByteSize() = %d, want %d", cloud.ByteSize(), 2*render3d.PointCloudStride)
	}

	// Disposing the owning scope must release everything with zero leaks.
	sc.Dispose()
	if cloud.Valid() || pipe.Valid() {
		t.Fatalf("expected cloud and pipe invalid after scope disposal")
	}
	if got := countTracked(); got != before {
		t.Fatalf("tracked point_cloud resources after scope disposal = %d, want %d (leak!)", got, before)
	}
	// Double Close is safe.
	if err := cloud.Close(); err != nil {
		t.Fatalf("cloud.Close after dispose: %v", err)
	}
	if err := pipe.Close(); err != nil {
		t.Fatalf("pipe.Close after dispose: %v", err)
	}
}

func TestPointsPipelineSingleGammaSRGBTarget(t *testing.T) {
	const sz = 64
	sr := gpu.NewSoftwareRendererFromConfig(sz, sz, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8UnormSRGB, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))

	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.srgb",
		ColorFormat:  gpu.FormatRGBA8UnormSRGB,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline sRGB: %v", err)
	}
	defer pipe.Close()

	// Linear 0.214 -> sRGB ~0.50 (128). If double-gamma occurred it would jump to ~0.73 (186).
	cloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{0.214, 0.214, 0.214, 1}},
	}, render3d.PointCloudUpload{Label: "midgray"})
	if err != nil {
		t.Fatalf("UploadPointCloud: %v", err)
	}
	defer cloud.Close()

	mat := render3d.DefaultPointsMaterial()
	mat.Size = 16
	img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, mat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw sRGB target: %v", err)
		}
	})
	c := img.RGBAAt(sz/2, sz/2)
	if c.R < 115 || c.R > 142 {
		t.Fatalf("sRGB target mid-gray center = %+v, want ~128 (single gamma, no double encoding)", c)
	}
}

func TestPointCloudBoundsMixedFiniteAndNonFinite(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))
	pc := render3d.PointCloud{
		Positions: []math3d.Vec3{
			{X: nan, Y: 10, Z: 10},
			{X: -2, Y: 3, Z: -4},
			{X: inf, Y: -99, Z: 0},
			{X: 5, Y: -1, Z: 2},
			{X: 0, Y: float32(math.Inf(-1)), Z: 0},
		},
	}
	b := pc.Bounds()
	if b.Min != (math3d.Vec3{X: -2, Y: -1, Z: -4}) || b.Max != (math3d.Vec3{X: 5, Y: 3, Z: 2}) {
		t.Fatalf("Bounds() with mixed finite/NaN/Inf = %+v, want [-2,-1,-4]..[5,3,2]", b)
	}
}

func TestPointsPipelineMidFrameGrowthUpdateDeferredRetirement(t *testing.T) {
	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))

	countTracked := func() int {
		n := 0
		for _, r := range render3d.Resources() {
			if r.Owner == "point_cloud" {
				n++
			}
		}
		return n
	}
	before := countTracked()

	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.midframe_growth",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	defer pipe.Close()

	// Start with capacity 1 (red point on the left).
	cloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: -1.1, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{1, 0, 0, 1}},
	}, render3d.PointCloudUpload{Label: "midframe"})
	if err != nil {
		t.Fatalf("UploadPointCloud: %v", err)
	}
	defer cloud.Close()

	cloud.BeginFrame()
	pipe.BeginFrame()
	trackedBeforeGrowth := countTracked()

	mat := render3d.DefaultPointsMaterial()
	mat.Size = 14

	// Record Draw 1, grow cloud mid-encoder, record Draw 2, THEN submit the encoder.
	img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, mat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw 1: %v", err)
		}
		// Reallocate cloud (> capacity 1) mid-encoder; old buffer must stay alive until BeginFrame.
		if err := cloud.Update(dev, render3d.PointCloud{
			Positions: []math3d.Vec3{
				{X: 1.0, Y: -0.4, Z: 0},
				{X: 1.0, Y: 0.4, Z: 0},
				{X: 1.4, Y: 0.0, Z: 0},
			},
			LinearColors: [][4]float32{
				{0, 1, 0, 1},
				{0, 1, 0, 1},
				{0, 1, 0, 1},
			},
		}); err != nil {
			t.Errorf("mid-encoder Update: %v", err)
		}
		if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, mat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: sz, Y: sz},
		}); err != nil {
			t.Errorf("Draw 2: %v", err)
		}
	})

	redPx := countMatchingPixels(img, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
	greenPx := countMatchingPixels(img, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
	if redPx < 100 || greenPx < 250 {
		t.Fatalf("mid-encoder growth Update broke earlier or later draw: red=%d px, green=%d px", redPx, greenPx)
	}
	// Retired old buffer is still tracked until BeginFrame drains it.
	if got := countTracked(); got != trackedBeforeGrowth+1 {
		t.Fatalf("tracked resources before BeginFrame = %d, want %d (old buffer retired, not yet closed)", got, trackedBeforeGrowth+1)
	}
	cloud.BeginFrame()
	if got := countTracked(); got != trackedBeforeGrowth {
		t.Fatalf("tracked resources after cloud.BeginFrame = %d, want %d (retired buffer drained)", got, trackedBeforeGrowth)
	}
	_ = cloud.Close()
	_ = pipe.Close()
	if got := countTracked(); got != before {
		t.Fatalf("tracked resources after Close = %d, want %d (leak!)", got, before)
	}
}

func TestPointsPipelineOrthographicCameraAndBehindClipping(t *testing.T) {
	const sz = 128
	for _, reversedZ := range []bool{false, true} {
		name := "std_z"
		if reversedZ {
			name = "rev_z"
		}
		t.Run("ortho_"+name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer camBuf.Close()

			// Orthographic camera: height 4 world units across 128 px -> 32 px per world unit.
			ortho := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, 4, 1, 0.5, 20)
			ortho.Projection.ReversedZ = reversedZ
			ortho.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			camBuf.Write(render3d.NewCameraUniform(ortho))

			pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
				Label:        "test.points.ortho." + name,
				ColorFormat:  gpu.FormatRGBA8Unorm,
				DepthFormat:  gpu.FormatDepth24Plus,
				ReversedZ:    reversedZ,
				CameraLayout: camBuf.Layout(),
			})
			if err != nil {
				t.Fatalf("NewPointsPipeline: %v", err)
			}
			defer pipe.Close()

			cloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
				Positions: []math3d.Vec3{
					{X: -0.8, Y: 0, Z: 1.0}, // nearer
					{X: 0.8, Y: 0, Z: -2.0}, // farther
					{X: 0.0, Y: 0, Z: 3.8},  // behind near plane (z_dist = 0.2 < near 0.5)
				},
				LinearColors: [][4]float32{
					{1, 0, 0, 1},
					{0, 1, 0, 1},
					{0, 0, 1, 1},
				},
			}, render3d.PointCloudUpload{Label: "ortho_pts"})
			if err != nil {
				t.Fatalf("UploadPointCloud: %v", err)
			}
			defer cloud.Close()

			// 1. Ortho with SizeAttenuation=true (world-space diameter 0.5 -> ~16 px for both near & far in ortho!).
			matWorld := render3d.DefaultPointsMaterial()
			matWorld.Size = 0.5
			matWorld.SizeAttenuation = true
			imgW := renderSoftwareFrame(t, sr, render3d.ClearDepth(reversedZ), func(pass *gpu.RenderPass) {
				if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, matWorld, render3d.PointsDrawOptions{
					Resolution: math3d.Vec2{X: sz, Y: sz},
				}); err != nil {
					t.Errorf("Draw ortho world: %v", err)
				}
			})
			redW := countMatchingPixels(imgW, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
			greenW := countMatchingPixels(imgW, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 && c.B < 30 })
			blueW := countMatchingPixels(imgW, func(c color.RGBA) bool { return c.B > 200 && c.R < 30 && c.G < 30 })
			if redW < 180 || greenW < 180 || !(math.Abs(float64(redW-greenW)) <= 40) {
				t.Fatalf("ortho SizeAttenuation=true: red=%d green=%d, want ~256 px each", redW, greenW)
			}
			if blueW != 0 {
				t.Fatalf("ortho near-clipped blue point rendered %d px, want 0", blueW)
			}

			// 2. Ortho with SizeAttenuation=false (10 px constant).
			matPx := render3d.DefaultPointsMaterial()
			matPx.Size = 10
			matPx.SizeAttenuation = false
			pipe.BeginFrame()
			imgP := renderSoftwareFrame(t, sr, render3d.ClearDepth(reversedZ), func(pass *gpu.RenderPass) {
				if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, matPx, render3d.PointsDrawOptions{
					Resolution: math3d.Vec2{X: sz, Y: sz},
				}); err != nil {
					t.Errorf("Draw ortho px: %v", err)
				}
			})
			redP := countMatchingPixels(imgP, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 && c.B < 30 })
			if redP < 70 || redP > 130 {
				t.Fatalf("ortho SizeAttenuation=false (10 px): red=%d px, want ~100 px", redP)
			}
		})

		// Perspective clipping of points behind camera (clip.w <= 0) and behind near plane.
		t.Run("persp_clip_"+name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer camBuf.Close()
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 1.0, 50)
			cam.Projection.ReversedZ = reversedZ
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			camBuf.Write(render3d.NewCameraUniform(cam))

			pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
				Label:        "test.points.clip." + name,
				ColorFormat:  gpu.FormatRGBA8Unorm,
				DepthFormat:  gpu.FormatDepth24Plus,
				ReversedZ:    reversedZ,
				CameraLayout: camBuf.Layout(),
			})
			if err != nil {
				t.Fatalf("NewPointsPipeline: %v", err)
			}
			defer pipe.Close()

			// Behind camera (z=6 -> clip.w = -2), at camera (z=4 -> clip.w = 0), behind near plane (z=3.5 -> dist 0.5 < near 1.0).
			cloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
				Positions: []math3d.Vec3{
					{X: 0, Y: 0, Z: 6.0},
					{X: 0, Y: 0, Z: 4.0},
					{X: 0, Y: 0, Z: 3.5},
				},
				LinearColors: [][4]float32{
					{1, 0, 0, 1},
					{0, 1, 0, 1},
					{0, 0, 1, 1},
				},
			}, render3d.PointCloudUpload{Label: "behind"})
			if err != nil {
				t.Fatalf("UploadPointCloud: %v", err)
			}
			defer cloud.Close()

			mat := render3d.DefaultPointsMaterial()
			mat.Size = 1.0
			mat.SizeAttenuation = true
			img := renderSoftwareFrame(t, sr, render3d.ClearDepth(reversedZ), func(pass *gpu.RenderPass) {
				if err := pipe.Draw(pass, camBuf.BindGroup(), cloud, mat, render3d.PointsDrawOptions{
					Resolution: math3d.Vec2{X: sz, Y: sz},
				}); err != nil {
					t.Errorf("Draw behind: %v", err)
				}
			})
			anyLit := countMatchingPixels(img, func(c color.RGBA) bool { return c.R > 0 || c.G > 0 || c.B > 0 })
			if anyLit != 0 {
				t.Fatalf("points behind camera / near plane rendered %d pixels, want 0", anyLit)
			}
		})
	}
}

func TestPointsPipelineNonUniformScaleSubRangeAspectLinearAndSubUnitFastPath(t *testing.T) {
	// 1. Non-square viewport (160x80): CircleDisc stays circular in pixels (dx ≈ dy) + non-uniform scale + sub-range + sub-unit fast path.
	const w, h = 160, 80
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), float32(w)/float32(h), 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))

	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.aspect",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	defer pipe.Close()

	// CircleDisc on 2:1 non-square viewport must have horizontal span ≈ vertical span.
	centerCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{1, 0, 0, 1}},
	}, render3d.PointCloudUpload{Label: "center"})
	if err != nil {
		t.Fatalf("UploadPointCloud: %v", err)
	}
	defer centerCloud.Close()

	discMat := render3d.DefaultPointsMaterial()
	discMat.Size = 30
	discMat.CircleDisc = true
	imgCircle := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		_ = pipe.Draw(pass, camBuf.BindGroup(), centerCloud, discMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: w, Y: h},
		})
	})
	minX, maxX, minY, maxY := w, -1, h, -1
	for y := range h {
		for x := range w {
			if imgCircle.RGBAAt(x, y).R > 200 {
				minX, maxX = min(minX, x), max(maxX, x)
				minY, maxY = min(minY, y), max(maxY, y)
			}
		}
	}
	spanX, spanY := maxX-minX+1, maxY-minY+1
	if spanX < 24 || spanY < 24 || !(math.Abs(float64(spanX-spanY)) <= 3) {
		t.Fatalf("non-square viewport CircleDisc spans = %dx%d, want circular (~30x30)", spanX, spanY)
	}

	// Non-uniform model scale (3, 1, 1): scales SizeAttenuation=true, does NOT scale SizeAttenuation=false.
	nonUni := math3d.Scale(math3d.Vec3{X: 3, Y: 1, Z: 1})
	renderArea := func(model math3d.Mat4, mat render3d.PointsMaterial) int {
		pipe.BeginFrame()
		img := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			_ = pipe.Draw(pass, camBuf.BindGroup(), centerCloud, mat, render3d.PointsDrawOptions{
				Model:      model,
				Resolution: math3d.Vec2{X: w, Y: h},
			})
		})
		return countMatchingPixels(img, func(c color.RGBA) bool { return c.R > 200 })
	}
	attenMat := render3d.DefaultPointsMaterial()
	attenMat.Size = 0.6
	attenMat.SizeAttenuation = true
	areaUnitAtten := renderArea(math3d.Mat4Identity(), attenMat)
	areaScaledAtten := renderArea(nonUni, attenMat)
	if areaScaledAtten <= areaUnitAtten*2 {
		t.Fatalf("non-uniform scale (3,1,1) under SizeAttenuation=true: scaled=%d px, unit=%d px; expected > 2x area", areaScaledAtten, areaUnitAtten)
	}
	constMat := render3d.DefaultPointsMaterial()
	constMat.Size = 14
	constMat.SizeAttenuation = false
	areaUnitConst := renderArea(math3d.Mat4Identity(), constMat)
	areaScaledConst := renderArea(nonUni, constMat)
	if !(math.Abs(float64(areaScaledConst-areaUnitConst)) <= 4) {
		t.Fatalf("non-uniform scale under SizeAttenuation=false should keep constant pixel area: scaled=%d, unit=%d", areaScaledConst, areaUnitConst)
	}

	// Sub-range draw (FirstPoint=1, PointCount=2 out of 4 points): only green & blue render, red & yellow skipped.
	fourCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions: []math3d.Vec3{
			{X: -2.0, Y: 0, Z: 0},
			{X: -0.7, Y: 0, Z: 0},
			{X: 0.7, Y: 0, Z: 0},
			{X: 2.0, Y: 0, Z: 0},
		},
		LinearColors: [][4]float32{
			{1, 0, 0, 1},
			{0, 1, 0, 1},
			{0, 0, 1, 1},
			{1, 1, 0, 1},
		},
	}, render3d.PointCloudUpload{Label: "four"})
	if err != nil {
		t.Fatalf("UploadPointCloud four: %v", err)
	}
	defer fourCloud.Close()

	pipe.BeginFrame()
	imgSub := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		_ = pipe.Draw(pass, camBuf.BindGroup(), fourCloud, constMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: w, Y: h},
			FirstPoint: 1,
			PointCount: 2,
		})
	})
	if countMatchingPixels(imgSub, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 }) != 0 {
		t.Fatalf("sub-range draw unexpectedly rendered index 0 (red)")
	}
	if countMatchingPixels(imgSub, func(c color.RGBA) bool { return c.R > 200 && c.G > 200 }) != 0 {
		t.Fatalf("sub-range draw unexpectedly rendered index 3 (yellow)")
	}
	if countMatchingPixels(imgSub, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 }) < 100 ||
		countMatchingPixels(imgSub, func(c color.RGBA) bool { return c.B > 200 && c.R < 30 }) < 100 {
		t.Fatalf("sub-range draw missed index 1 (green) or index 2 (blue)")
	}

	// Sub-unit per-point size (0.25) under 1 px fast path must render visibly (matching hardware TopologyPointList),
	// while size 0.0 is still culled.
	subUnitCloud, err := render3d.UploadPointCloud(nil, dev, render3d.PointCloud{
		Positions:    []math3d.Vec3{{X: -0.5, Y: 0, Z: 0}, {X: 0.5, Y: 0, Z: 0}},
		LinearColors: [][4]float32{{1, 0, 0, 1}, {0, 1, 0, 1}},
		Sizes:        []float32{0.25, 0.0},
	}, render3d.PointCloudUpload{Label: "subunit"})
	if err != nil {
		t.Fatalf("UploadPointCloud subunit: %v", err)
	}
	defer subUnitCloud.Close()

	fastMat := render3d.DefaultPointsMaterial()
	fastMat.Size = 1.0
	if !pipe.CanUsePointListFastPath(subUnitCloud, fastMat) {
		t.Fatalf("sub-unit cloud should qualify for 1 px fast path")
	}
	pipe.BeginFrame()
	imgSubUnit := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		_ = pipe.Draw(pass, camBuf.BindGroup(), subUnitCloud, fastMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: w, Y: h},
		})
	})
	if countMatchingPixels(imgSubUnit, func(c color.RGBA) bool { return c.R > 200 && c.G < 30 }) == 0 {
		t.Fatalf("sub-unit per-point size (0.25) dropped under 1 px fast path on software GPU")
	}
	if countMatchingPixels(imgSubUnit, func(c color.RGBA) bool { return c.G > 200 && c.R < 30 }) != 0 {
		t.Fatalf("zero per-point size rendered pixels under 1 px fast path")
	}

	// LinearOutput: true outputs linear RGB without sRGB gamma encoding (0.25 -> ~64 instead of ~137).
	linPipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.linear_hdr",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline LinearOutput: %v", err)
	}
	defer linPipe.Close()

	linMat := render3d.DefaultPointsMaterial()
	linMat.Color = [4]float32{0.25, 0.25, 0.25, 1}
	linMat.Size = 16
	imgLin := renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
		_ = linPipe.Draw(pass, camBuf.BindGroup(), centerCloud, linMat, render3d.PointsDrawOptions{
			Resolution: math3d.Vec2{X: w, Y: h},
		})
	})
	lc := imgLin.RGBAAt(w/2, h/2)
	if lc.R < 55 || lc.R > 74 {
		t.Fatalf("LinearOutput=true center = %+v, want linear ~64 (not sRGB ~137)", lc)
	}
}

func TestPointsLostDeviceDisposedUpdateCamLayoutAndUnframedBounds(t *testing.T) {
	// 1. Disposed scope on GPUPointCloud.Update + closed camLayout invalidating PointsPipeline.Valid().
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	root := testNewRootScope(t)
	sc := testChildScope(root)
	cloud, err := render3d.UploadPointCloud(sc, dev, render3d.NewPointCloud([]math3d.Vec3{{}}), render3d.PointCloudUpload{Label: "disp_upd"})
	if err != nil {
		t.Fatalf("UploadPointCloud: %v", err)
	}
	sc.Dispose()
	if err := cloud.Update(dev, render3d.NewPointCloud([]math3d.Vec3{{X: 1}})); !errors.Is(err, render3d.ErrInvalidPointCloud) {
		t.Fatalf("Update on disposed-scope cloud = %v, want ErrInvalidPointCloud", err)
	}

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	pipe, err := render3d.NewPointsPipeline(nil, dev, render3d.PointsPipelineOptions{
		Label:        "test.points.camlayout",
		ColorFormat:  gpu.FormatRGBA8Unorm,
		DepthFormat:  gpu.FormatDepth24Plus,
		CameraLayout: camBuf.Layout(),
	})
	if err != nil {
		t.Fatalf("NewPointsPipeline: %v", err)
	}
	defer pipe.Close()
	if !pipe.Valid() {
		t.Fatalf("expected pipe.Valid() before closing camBuf")
	}

	// Unframed texture bind group churn (> 20 closed textures without BeginFrame) must prune cleanly and never error.
	c1, err := render3d.UploadPointCloud(nil, dev, render3d.NewPointCloud([]math3d.Vec3{{}}), render3d.PointCloudUpload{Label: "churn"})
	if err != nil {
		t.Fatalf("UploadPointCloud churn: %v", err)
	}
	defer c1.Close()
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.Write(render3d.NewCameraUniform(cam))
	for range 20 {
		tx, terr := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
			Width: 1, Height: 1, Format: gpu.FormatRGBA8UnormSRGB, Pixels: []byte{255, 255, 255, 255},
		}, render3d.TextureUpload{Label: "tmp", SRGB: true})
		if terr != nil {
			t.Fatalf("UploadTexturePixels: %v", terr)
		}
		m := render3d.DefaultPointsMaterial()
		m.Texture = tx
		renderSoftwareFrame(t, sr, 1.0, func(pass *gpu.RenderPass) {
			if derr := pipe.Draw(pass, camBuf.BindGroup(), c1, m, render3d.PointsDrawOptions{Resolution: math3d.Vec2{X: 64, Y: 64}}); derr != nil {
				t.Errorf("Draw churn: %v", derr)
			}
		})
		_ = tx.Close()
	}

	// Closing camBuf closes camLayout -> PointsPipeline.Valid() must report false.
	_ = camBuf.Close()
	if pipe.Valid() {
		t.Fatalf("expected pipe.Valid() == false after closing CameraLayout")
	}

	// 2. Real lost device (dev.IsLost() == true) and Retained restoration via nsgotest.
	const sz = 64
	var (
		liveDev   *gpu.Device
		camLayout *gpu.BindGroupLayout
		camUBuf   *gpu.Buffer
		camBG     *gpu.BindGroup
		retCloud  *render3d.GPUPointCloud
		retPipe   *render3d.PointsPipeline
		drawCount int
		initErr   error
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "points-view",
			Style:       core.Style{Width: core.Pt(sz), Height: core.Pt(sz)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(d *gpu.Device) {
				liveDev = d
				if retPipe != nil {
					retPipe.SetDevice(d)
					return
				}
				var cerr error
				camLayout, cerr = d.CreateBindGroupLayoutDesc(cx, gpu.BindGroupLayoutDesc{
					Label: "pts.lost.cam.layout",
					Entries: []gpu.BindGroupLayoutEntry{{
						Binding:    0,
						Visibility: gpu.StageVertex | gpu.StageFragment,
						Type:       gpu.BindingUniform,
					}},
					Retained: true,
				})
				if cerr != nil {
					initErr = cerr
					return
				}
				cu := render3d.NewCameraUniform(cam)
				buf := make([]byte, render3d.CameraUniformSize)
				cu.Encode(buf)
				camUBuf, cerr = d.CreateBuffer(cx, gpu.BufferDesc{
					Label:    "pts.lost.cam.buf",
					Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
					Data:     buf,
					Retained: true,
				})
				if cerr != nil {
					initErr = cerr
					return
				}
				camBG, cerr = d.CreateBindGroupDesc(cx, gpu.BindGroupDesc{
					Label:   "pts.lost.cam.bg",
					Layout:  camLayout,
					Entries: []gpu.BindGroupEntry{{Binding: 0, Buffer: camUBuf, Size: render3d.CameraUniformSize}},
				})
				if cerr != nil {
					initErr = cerr
					return
				}
				retCloud, cerr = render3d.UploadPointCloud(cx, d, render3d.PointCloud{
					Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}},
					LinearColors: [][4]float32{{1, 0, 0, 1}},
				}, render3d.PointCloudUpload{Label: "pts.lost.cloud", Retained: true})
				if cerr != nil {
					initErr = cerr
					return
				}
				retPipe, cerr = render3d.NewPointsPipeline(cx, d, render3d.PointsPipelineOptions{
					Label:        "pts.lost.pipe",
					ColorFormat:  d.SurfaceFormat(),
					DepthFormat:  gpu.FormatDepth24Plus,
					CameraLayout: camLayout,
					Retained:     true,
				})
				if cerr != nil {
					initErr = cerr
					return
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				if retPipe == nil || !retPipe.Valid() {
					return
				}
				retCloud.BeginFrame()
				retPipe.BeginFrame()
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{
					ColorAttachments: []gpu.ColorAttachment{{
						LoadOp:     gpu.LoadClear,
						StoreOp:    gpu.StoreStore,
						ClearColor: core.RGB(0x000000),
					}},
					DepthStencil: &gpu.DepthStencilAttachment{
						DepthLoadOp:  gpu.LoadClear,
						DepthStoreOp: gpu.StoreStore,
						ClearDepth:   1.0,
					},
				})
				m := render3d.DefaultPointsMaterial()
				m.Size = 14
				if derr := retPipe.Draw(pass, camBG, retCloud, m, render3d.PointsDrawOptions{
					Resolution: math3d.Vec2{X: sz, Y: sz},
				}); derr == nil {
					drawCount++
				}
				pass.End()
			},
		})
	}, nsgotest.Size(sz, sz), nsgotest.ManualFrames())

	app.Advance(32 * time.Millisecond)
	if initErr != nil {
		t.Fatalf("nsgotest init: %v", initErr)
	}
	if liveDev == nil || drawCount == 0 {
		t.Fatalf("expected initial frame draw before device loss")
	}

	// Trigger real device loss and verify dev.IsLost() guards on every entry point.
	app.TriggerGPUDeviceLost("id:points-view", nsgotest.GPULostContextLost, "context lost")
	if !liveDev.IsLost() {
		t.Fatalf("expected liveDev.IsLost() == true after TriggerGPUDeviceLost")
	}
	if _, err := render3d.UploadPointCloud(nil, liveDev, render3d.NewPointCloud([]math3d.Vec3{{}}), render3d.PointCloudUpload{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("UploadPointCloud(lost dev) = %v, want ErrDeviceLost", err)
	}
	if err := retCloud.Update(liveDev, render3d.NewPointCloud([]math3d.Vec3{{}})); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("GPUPointCloud.Update(lost dev) = %v, want ErrDeviceLost", err)
	}
	if _, err := render3d.NewPointsPipeline(nil, liveDev, render3d.PointsPipelineOptions{CameraLayout: camLayout}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewPointsPipeline(lost dev) = %v, want ErrDeviceLost", err)
	}
	if err := retPipe.Draw(nil, camBG, retCloud, render3d.DefaultPointsMaterial(), render3d.PointsDrawOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("PointsPipeline.Draw(lost dev) = %v, want ErrDeviceLost", err)
	}

	// Restore device and verify Retained point cloud & pipeline keep rendering.
	prevDraws := drawCount
	app.RestoreGPUDevice("id:points-view")
	app.Advance(32 * time.Millisecond)
	if drawCount <= prevDraws {
		t.Fatalf("expected Retained PointsPipeline to render after device restore (before=%d after=%d)", prevDraws, drawCount)
	}
}
