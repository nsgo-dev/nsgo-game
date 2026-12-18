package lights2d_test

import (
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeWindowCookie() core.ImageSource {
	const sz = 48
	img := image.NewRGBA(image.Rect(0, 0, sz, sz))
	for y := range sz {
		for x := range sz {
			// Arched window panes with soft radial falloff and cross mullions.
			nx := (float64(x) + 0.5 - sz*0.5) / (sz * 0.45)
			ny := (float64(y) + 0.5 - sz*0.5) / (sz * 0.45)
			r := math.Hypot(nx, ny)
			if r >= 1.0 {
				continue
			}
			// Cross mullions.
			if (x >= sz/2-2 && x <= sz/2+1) || (y >= sz/2-2 && y <= sz/2+1) {
				continue
			}
			// Outer frame edge.
			if x < 4 || x >= sz-4 || y < 4 || y >= sz-4 {
				continue
			}
			v := uint8(math.Round((1.0 - r*r*0.55) * 255))
			img.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v, A: v})
		}
	}
	return core.ImageSource{
		Pixels:  img,
		Version: 1,
		Size:    core.Size{Width: sz, Height: sz},
	}
}

func makeNormalStatue(size int) (diffuse, normalMap *image.NRGBA) {
	diffuse = image.NewNRGBA(image.Rect(0, 0, size, size))
	normalMap = image.NewNRGBA(image.Rect(0, 0, size, size))
	center := float64(size) * 0.5
	radius := center - 2
	for y := range size {
		for x := range size {
			dx := (float64(x) + 0.5 - center) / radius
			dy := (float64(y) + 0.5 - center) / radius
			r2 := dx*dx + dy*dy
			if r2 > 1 {
				normalMap.SetNRGBA(x, y, color.NRGBA{128, 128, 255, 255})
				continue
			}
			nz := math.Sqrt(math.Max(0, 1-r2))
			// Carved stone medallion with subtle gold rim.
			c := color.NRGBA{R: 0xd4, G: 0xd8, B: 0xe2, A: 0xff}
			if r2 > 0.72 {
				c = color.NRGBA{R: 0xdf, G: 0xba, B: 0x6a, A: 0xff}
			}
			diffuse.SetNRGBA(x, y, c)
			normalMap.SetNRGBA(x, y, color.NRGBA{
				R: uint8(math.Round((dx + 1) * 0.5 * 255)),
				G: uint8(math.Round((dy + 1) * 0.5 * 255)),
				B: uint8(math.Round((nz + 1) * 0.5 * 255)),
				A: 255,
			})
		}
	}
	return diffuse, normalMap
}

func drawLitDungeonFrame(d *core.Drawing, enhanced bool) {
	const W, H = 640, 360
	bounds := core.Bounds{Size: core.Size{Width: W, Height: H}}

	// 1. Stone dungeon floor tiles.
	d.SetFillColor(core.RGB(0x525866)).FillRect(0, 0, W, H)
	for row := 0; row < H; row += 32 {
		for col := 0; col < W; col += 32 {
			shade := core.RGB(0x5c6474)
			if ((row/32)+(col/32))%2 == 0 {
				shade = core.RGB(0x4c5362)
			}
			d.SetFillColor(shade).FillRect(float32(col+1), float32(row+1), 30, 30)
		}
	}

	// Left cobalt-blue stone wall (demonstrates red-on-blue multiply vs overlay).
	d.SetFillColor(core.RGB(0x2058d8)).FillRect(16, 44, 150, 260)
	for y := 64; y < 304; y += 24 {
		d.SetFillColor(core.RGB(0x163ea0)).FillRect(16, float32(y), 150, 2)
	}

	// Right warm terracotta stone wall.
	d.SetFillColor(core.RGB(0xc87448)).FillRect(474, 44, 150, 260)
	for y := 64; y < 304; y += 24 {
		d.SetFillColor(core.RGB(0x96502d)).FillRect(474, float32(y), 150, 2)
	}

	// Two stone pillars casting shadows.
	p1 := core.Bounds{Origin: core.Point{X: 218, Y: 120}, Size: core.Size{Width: 28, Height: 68}}
	p2 := core.Bounds{Origin: core.Point{X: 392, Y: 168}, Size: core.Size{Width: 32, Height: 64}}
	for _, p := range []core.Bounds{p1, p2} {
		d.SetFillColor(core.RGB(0x3a404f)).FillRect(float32(p.Origin.X), float32(p.Origin.Y), float32(p.Size.Width), float32(p.Size.Height))
		d.SetFillColor(core.RGB(0x788296)).FillRect(float32(p.Origin.X+2), float32(p.Origin.Y+2), float32(p.Size.Width-4), 8)
	}

	// Build lights & occluders.
	redBrazier := lights2d.NewLight(152, 160, 170, core.RGB(0xff2820))
	redBrazier.Intensity = 1.15
	redBrazier.CastShadows = true

	amberTorch := lights2d.NewLight(330, 148, 210, core.RGB(0xffb44c))
	amberTorch.Intensity = 1.25
	amberTorch.CastShadows = true

	sc := &lights2d.Scene{
		Ambient: core.RGBA(0x141a2c, 0.85),
		Lights:  []*lights2d.Light{redBrazier, amberTorch},
		Occluders: []lights2d.Occluder{
			lights2d.RectOccluder(p1),
			lights2d.RectOccluder(p2),
		},
	}

	if !enhanced {
		sc.Mode = lights2d.Overlay
	} else {
		sc.Mode = lights2d.Multiply
		redBrazier.ShadowSoftness = 7
		redBrazier.ShadowColor = core.RGBA(0x281048, 0.65)
		amberTorch.ShadowSoftness = 8
		amberTorch.ShadowColor = core.RGBA(0x1e1640, 0.55)

		// Textured arched window light on the right wall.
		windowLight := &lights2d.Light{
			X:            548,
			Y:            128,
			Color:        core.RGB(0xb8dcff),
			Intensity:    1.1,
			Texture:      makeWindowCookie(),
			TextureScale: 2.3,
			Enabled:      true,
		}
		// Subtractive cursed shadow well in lower center.
		darkWell := lights2d.NewLight(310, 262, 62, core.RGB(0xffffff))
		darkWell.Blend = lights2d.BlendSubtract
		darkWell.Intensity = 0.75

		sc.Lights = append(sc.Lights, windowLight, darkWell)
		sc.DirectionalLights = []*lights2d.DirectionalLight{
			{
				Angle:          math.Pi / 6,
				Color:          core.RGB(0x5278b8),
				Energy:         0.38,
				MaxDistance:    180,
				CastShadows:    true,
				ShadowSoftness: 0.06,
			},
		}
	}

	// Normal-mapped stone medallion on the floor (CPU-shaded in both for portable
	// offscreen pixel readback; GPU path tested separately in TestGPUNormalMap...).
	diff, norm := makeNormalStatue(44)
	statue := lights2d.NewNormalSprite(diff, norm)
	statue.X, statue.Y = 282, 184
	statue.PreferCPU = true
	if enhanced {
		// In enhanced mode, draw the normal-mapped medallion after multiplying the
		// floor or pre-shaded with directional + point light heights.
		statue.LightZ = 24
	}
	statue.Draw(d, sc)

	// Draw unlit emissive runes BEFORE light pass in "before" mode (so they get dimmed/washed),
	// and AFTER light pass in "after" mode (LightMask: 0 unlit layer).
	drawEmissiveRunes := func() {
		// Glowing cyan arcane ring + brazier flames.
		d.SetFillColor(core.RGB(0x38f2ff)).FillRect(68, 256, 36, 6)
		d.SetFillColor(core.RGB(0x38f2ff)).FillRect(83, 241, 6, 36)
		d.SetFillColor(core.RGB(0xfff088)).FillRect(148, 156, 8, 8)
		d.SetFillColor(core.RGB(0xfff088)).FillRect(326, 144, 8, 8)
		d.SetFillColor(core.RGB(0xa855f7)).FillRect(304, 256, 12, 12)
	}
	if !enhanced {
		drawEmissiveRunes()
	}

	// Apply 2D lighting pass.
	sc.Draw(d, bounds)

	if enhanced {
		drawEmissiveRunes()
	}

	// Header & footer labels (screen-space HUD, always unlit).
	d.SetFillColor(core.RGBA(0x0b0f1a, 0.86)).FillRect(0, 0, W, 34)
	d.SetFillColor(core.RGBA(0x0b0f1a, 0.86)).FillRect(0, H-30, W, 30)
	titleFont := core.Font{Size: 14, Weight: core.FontWeightSemibold}
	captionFont := core.Font{Size: 11}
	if !enhanced {
		d.SetFillColor(core.RGB(0xf8fafc)).FillText("Before: Overlay lighting (red washes blue wall pink, hard black shadows, runes dimmed)", 14, 22, titleFont)
		d.SetFillColor(core.RGB(0xcbd5e1)).FillText("Blue wall + red torch (left) | Pillars & hard shadows (center) | Terracotta wall (right)", 14, H-11, captionFont)
	} else {
		d.SetFillColor(core.RGB(0xf8fafc)).FillText("After: Multiply light buffer, soft colored shadows, cookie, directional & subtract lights", 14, 22, titleFont)
		d.SetFillColor(core.RGB(0xcbd5e1)).FillText("Red on blue stays dark | Soft purple shadows | Subtract dark well | Window cookie | Unlit cyan rune", 14, H-11, captionFont)
	}
}

func TestLitDungeonBeforeAfterScreenshots(t *testing.T) {
	const W, H = 640, 360

	renderFrame := func(enhanced bool) *image.RGBA {
		d := core.NewDrawing(nsgotest.PlatformTextEngine())
		drawLitDungeonFrame(d, enhanced)
		img, err := nsgotest.Render(d, core.Size{Width: W, Height: H}, 1)
		if errors.Is(err, nsgotest.ErrNoPlayer) {
			t.Skip("windowless canvas player unavailable on this target")
		}
		if err != nil {
			t.Fatalf("nsgotest.Render(enhanced=%v): %v", enhanced, err)
		}
		return img
	}

	beforeImg := renderFrame(false)
	afterImg := renderFrame(true)

	// Verify key visual invariants between before (Overlay) and after (Multiply + new features):
	// 1. Blue wall next to red brazier (x=110, y=160): Overlay washes strong red over blue wall,
	//    while Multiply keeps red channel low on the blue stone.
	beforeBlueWall := beforeImg.RGBAAt(110, 160)
	afterBlueWall := afterImg.RGBAAt(110, 160)
	if beforeBlueWall.R <= afterBlueWall.R+40 {
		t.Errorf("blue wall next to red torch: before=%+v after=%+v, want Overlay red wash much higher than Multiply", beforeBlueWall, afterBlueWall)
	}

	// 2. Unlit cyan arcane rune at (86, 259): crisp full cyan in After, dimmed in Before.
	beforeRune := beforeImg.RGBAAt(86, 259)
	afterRune := afterImg.RGBAAt(86, 259)
	if afterRune.G < 220 || afterRune.B < 230 {
		t.Errorf("after unlit rune = %+v, want bright unlit cyan", afterRune)
	}
	if beforeRune.G >= afterRune.G-20 {
		t.Errorf("before rune = %+v vs after = %+v, want before dimmed by overlay", beforeRune, afterRune)
	}

	// Optional write to docs/screenshots/lights2d-dungeon when regenerating committed screenshots.
	if outDir := os.Getenv("NSGO_WRITE_LIGHTS2D_SCREENSHOTS"); outDir != "" {
		if err := os.MkdirAll(outDir, 0o755); err != nil {
			t.Fatalf("MkdirAll: %v", err)
		}
		for name, img := range map[string]*image.RGBA{"before.png": beforeImg, "after.png": afterImg} {
			f, err := os.Create(filepath.Join(outDir, name))
			if err != nil {
				t.Fatalf("create %s: %v", name, err)
			}
			if err := png.Encode(f, img); err != nil {
				_ = f.Close()
				t.Fatalf("encode %s: %v", name, err)
			}
			if err := f.Close(); err != nil {
				t.Fatalf("close %s: %v", name, err)
			}
		}
	}
}
