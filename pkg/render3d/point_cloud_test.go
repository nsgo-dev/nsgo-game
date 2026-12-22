package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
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
	sr := gpu.NewSoftwareRendererWithConfig(sz, sz, gpu.FormatRGBA8UnormSRGB, gpu.FormatDepth24Plus, 1)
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
