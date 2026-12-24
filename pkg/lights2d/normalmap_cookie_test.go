package lights2d_test

import (
	"image"
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/lights2d"
	"github.com/nsgo-dev/nsgo/core"
)

// solidNRGBA returns a w x h image filled with c.
func solidNRGBA(w, h int, c color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

// crossCookie returns a size x size opaque white cookie with a transparent cross through its middle, like a window's mullions.
func crossCookie(size int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	lo, hi := size/2-3, size/2+2
	for y := range size {
		for x := range size {
			if (x >= lo && x <= hi) || (y >= lo && y <= hi) {
				continue
			}
			img.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	return img
}

func cookieSource(px *image.RGBA) core.ImageSource {
	return core.ImageSource{Pixels: px, Version: 1, Size: core.Size{Width: core.Points(px.Rect.Dx()), Height: core.Points(px.Rect.Dy())}}
}

// TestShadeNormalMapFollowsLightCookie lights a flat normal map with a textured light and checks that the shaded sprite follows the cookie's panes and mullions, its rotation, and its scale, instead of a round light.
func TestShadeNormalMapFollowsLightCookie(t *testing.T) {
	const size = 32
	diffuse := solidNRGBA(size, size, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	ambient := core.RGB(0x101010)

	// A window cookie covering the sprite exactly; Radius alone would light the mullions brightly.
	window := &lights2d.Light{X: 40, Y: 40, Radius: 64, Color: core.RGB(0xffffff), Intensity: 1, Enabled: true, Texture: cookieSource(crossCookie(size))}
	img := lights2d.ShadeNormalMap(diffuse, nil, 24, 24, ambient, []*lights2d.Light{window}, 32)
	for _, p := range []image.Point{{16, 16}, {16, 4}, {4, 16}, {27, 16}} {
		if got := img.NRGBAAt(p.X, p.Y); got.R > 0x12 {
			t.Errorf("mullion pixel %v = %+v, want ambient only", p, got)
		}
	}
	for _, p := range []image.Point{{6, 6}, {25, 6}, {6, 25}, {25, 25}} {
		if got := img.NRGBAAt(p.X, p.Y); got.R < 200 {
			t.Errorf("pane pixel %v = %+v, want brightly lit", p, got)
		}
	}

	// A cookie-only light (Radius 0) still lights the sprite through its cookie, and nothing outside the cookie.
	window.Radius = 0
	window.TextureScale = 0.5
	img = lights2d.ShadeNormalMap(diffuse, nil, 24, 24, ambient, []*lights2d.Light{window}, 32)
	if got := img.NRGBAAt(12, 12); got.R < 200 {
		t.Errorf("pane pixel of a Radius 0 cookie at half scale = %+v, want brightly lit", got)
	}
	if got := img.NRGBAAt(2, 2); got.R > 0x12 {
		t.Errorf("pixel outside the half-scale cookie = %+v, want ambient only", got)
	}

	// ConeAngle rotates the cookie as the light buffer does: a cookie lit on its left half, turned by pi/2, lights the sprite's top half.
	half := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 8 {
			half.SetRGBA(x, y, color.RGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	turned := &lights2d.Light{X: 40, Y: 40, Color: core.RGB(0xffffff), Intensity: 1, Enabled: true, ConeAngle: math.Pi / 2, Texture: cookieSource(half), TextureScale: 2}
	img = lights2d.ShadeNormalMap(diffuse, nil, 24, 24, ambient, []*lights2d.Light{turned}, 32)
	if top, bottom := img.NRGBAAt(16, 6), img.NRGBAAt(16, 26); top.R < 200 || bottom.R > 0x12 {
		t.Errorf("rotated half cookie: top = %+v, bottom = %+v, want the top lit and the bottom ambient", top, bottom)
	}
	// TextureOffset shifts the cookie in light-local coordinates: unrotated, the lit left half covers the sprite's left half, and an offset of +16 along X moves it onto the right half.
	turned.ConeAngle = 0
	img = lights2d.ShadeNormalMap(diffuse, nil, 24, 24, ambient, []*lights2d.Light{turned}, 32)
	if left, right := img.NRGBAAt(6, 16), img.NRGBAAt(26, 16); left.R < 200 || right.R > 0x12 {
		t.Errorf("unrotated half cookie: left = %+v, right = %+v, want the left lit and the right ambient", left, right)
	}
	turned.TextureOffset = core.Point{X: 16}
	img = lights2d.ShadeNormalMap(diffuse, nil, 24, 24, ambient, []*lights2d.Light{turned}, 32)
	if left, right := img.NRGBAAt(6, 16), img.NRGBAAt(26, 16); left.R > 0x12 || right.R < 200 {
		t.Errorf("half cookie offset by 16: left = %+v, right = %+v, want the left ambient and the right lit", left, right)
	}

	// The cookie's color tints the light per channel.
	red := image.NewRGBA(image.Rect(0, 0, 4, 4))
	for y := range 4 {
		for x := range 4 {
			red.SetRGBA(x, y, color.RGBA{R: 255, A: 255})
		}
	}
	tinted := &lights2d.Light{X: 40, Y: 40, Color: core.RGB(0xffffff), Intensity: 1, Enabled: true, Texture: cookieSource(red), TextureScale: 8}
	img = lights2d.ShadeNormalMap(diffuse, nil, 24, 24, ambient, []*lights2d.Light{tinted}, 32)
	if got := img.NRGBAAt(16, 16); got.R < 200 || got.G > 0x12 || got.B > 0x12 {
		t.Errorf("red cookie pixel = %+v, want red light only", got)
	}
}

// TestShadeNormalMapTintsOccludedPixelsWithShadowColor places an occluder with a tinted ShadowColor between lights and a normal-mapped sprite and checks that the shadowed pixels carry the tint while lit pixels do not.
func TestShadeNormalMapTintsOccludedPixelsWithShadowColor(t *testing.T) {
	const size = 32
	diffuse := solidNRGBA(size, size, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
	ambient := core.RGB(0x101010)
	wall := lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 40, Y: 38}, Size: core.Size{Width: 4, Height: 4}})

	torch := lights2d.NewLight(10, 40, 200, core.RGB(0xffe0a0))
	torch.CastShadows = true
	torch.ShadowColor = core.RGBA(0x3020c0, 0.8)
	scene := &lights2d.Scene{Ambient: ambient, Lights: []*lights2d.Light{torch}, Occluders: []lights2d.Occluder{wall}}

	img := scene.ShadeNormalMap(diffuse, nil, 60, 24, 32)
	shadowed := img.NRGBAAt(8, 16) // world (68.5, 40.5), behind the wall
	lit := img.NRGBAAt(8, 2)       // world (68.5, 26.5), in the open
	if int(shadowed.B) <= int(shadowed.R)+30 {
		t.Errorf("shadowed pixel = %+v, want the blue ShadowColor tint (B > R+30)", shadowed)
	}
	if lit.R <= lit.B {
		t.Errorf("lit pixel = %+v, want the warm light untouched by the tint", lit)
	}
	// The tint matches EvaluateAt's: blend toward ShadowColor by (1 - visibility) * attenuation * alpha.
	er, eg, eb := scene.EvaluateAt(68.5, 40.5)
	for i, pair := range [][2]float64{{float64(shadowed.R), float64(er)}, {float64(shadowed.G), float64(eg)}, {float64(shadowed.B), float64(eb)}} {
		if want := math.Round(pair[1] * 255); !(math.Abs(pair[0]-want) <= 2) {
			t.Errorf("shadowed channel %d = %v, want EvaluateAt's %v", i, pair[0], want)
		}
	}

	// A transparent ShadowColor leaves the shadow at ambient, as before.
	torch.ShadowColor = 0
	if got := scene.ShadeNormalMap(diffuse, nil, 60, 24, 32).NRGBAAt(8, 16); got.R != 0x10 || got.B != 0x10 {
		t.Errorf("shadowed pixel without ShadowColor = %+v, want ambient 0x10", got)
	}

	// Directional lights tint their occluded pixels too.
	sun := &lights2d.DirectionalLight{Angle: 0, Color: core.RGB(0xffffff), Energy: 0.8, CastShadows: true, ShadowColor: core.RGBA(0x20c040, 0.7)}
	dirScene := &lights2d.Scene{Ambient: ambient, DirectionalLights: []*lights2d.DirectionalLight{sun}, Occluders: []lights2d.Occluder{wall}}
	img = dirScene.ShadeNormalMap(diffuse, nil, 60, 24, 32)
	if got := img.NRGBAAt(8, 16); int(got.G) <= int(got.R)+30 {
		t.Errorf("directional shadowed pixel = %+v, want the green ShadowColor tint", got)
	}
	if got := img.NRGBAAt(8, 2); got.R < 90 || got.R != got.G {
		t.Errorf("directional lit pixel = %+v, want untinted white light", got)
	}

	// NormalSprite re-shades when only the ShadowColor changes.
	ns := lights2d.NewNormalSprite(diffuse, nil)
	ns.X, ns.Y = 60, 24
	first := ns.ImageSource(dirScene)
	sun.ShadowColor = core.RGBA(0xc02020, 0.7)
	second := ns.ImageSource(dirScene)
	if second.Version == first.Version {
		t.Fatal("changing DirectionalLight.ShadowColor kept the NormalSprite's cached shading")
	}
	if got := second.Pixels.RGBAAt(8, 16); int(got.R) <= int(got.G)+30 {
		t.Errorf("re-shaded pixel = %+v, want the new red tint", got)
	}
}

// TestShadeNormalMapSpecularHighlight checks the Blinn-Phong term a specular map adds and that a missing specular map leaves diffuse-only shading unchanged.
func TestShadeNormalMapSpecularHighlight(t *testing.T) {
	const size = 32
	diffuse := solidNRGBA(size, size, color.NRGBA{R: 64, G: 64, B: 64, A: 255})
	// The specular map is white on the left half and transparent on the right.
	spec := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size / 2 {
			spec.SetNRGBA(x, y, color.NRGBA{R: 255, G: 255, B: 255, A: 255})
		}
	}
	light := lights2d.NewLight(16, 16, 80, core.RGB(0xffffff))
	light.Intensity = 0.5
	lights := []*lights2d.Light{light}

	plain := lights2d.ShadeNormalMapWithOccluders(diffuse, nil, 0, 0, 0, lights, 32, nil)
	shiny := lights2d.ShadeNormalMapSpecular(diffuse, nil, spec, 16, 0, 0, 0, lights, 32, nil)
	if none := lights2d.ShadeNormalMapSpecular(diffuse, nil, nil, 16, 0, 0, 0, lights, 32, nil); string(none.Pix) != string(plain.Pix) {
		t.Fatal("ShadeNormalMapSpecular without a specular map differs from ShadeNormalMapWithOccluders")
	}
	if p, s := plain.NRGBAAt(15, 16).R, shiny.NRGBAAt(15, 16).R; int(s) < int(p)+60 {
		t.Errorf("specular pixel under the light = %d, diffuse only %d, want a strong highlight", s, p)
	}
	if p, s := plain.NRGBAAt(17, 16), shiny.NRGBAAt(17, 16); p != s {
		t.Errorf("pixel outside the specular map = %+v, want the diffuse-only %+v", s, p)
	}
	// Higher shininess tightens the highlight: away from the light's foot it fades faster.
	tight := lights2d.ShadeNormalMapSpecular(diffuse, nil, spec, 256, 0, 0, 0, lights, 32, nil)
	if wide, narrow := shiny.NRGBAAt(2, 16).R, tight.NRGBAAt(2, 16).R; narrow >= wide {
		t.Errorf("off-center highlight with shininess 256 = %d, with 16 = %d, want it dimmer", narrow, wide)
	}
	// Subtractive lights add no highlight.
	light.Blend = lights2d.BlendSubtract
	plainSub := lights2d.ShadeNormalMapWithOccluders(diffuse, nil, 0, 0, core.RGB(0xffffff), lights, 32, nil)
	shinySub := lights2d.ShadeNormalMapSpecular(diffuse, nil, spec, 16, 0, 0, core.RGB(0xffffff), lights, 32, nil)
	if string(plainSub.Pix) != string(shinySub.Pix) {
		t.Error("a BlendSubtract light added a specular highlight")
	}
}

// renderNormalSprite draws ns into a w x h canvas and renders it, skipping where no windowless player exists.
func renderNormalSprite(t *testing.T, ns *lights2d.NormalSprite, scene *lights2d.Scene, w, h int) (*image.RGBA, bool) {
	t.Helper()
	d := core.NewDrawing(nil)
	ns.Draw(d, scene)
	return renderSceneOrSkip(t, d, w, h), d.Shaded()
}

// maxChannelDiff returns the largest per-channel difference between a and b inside r, and where it occurs.
func maxChannelDiff(a, b *image.RGBA, r image.Rectangle) (int, image.Point) {
	worst, at := 0, r.Min
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			pa, pb := a.RGBAAt(x, y), b.RGBAAt(x, y)
			for _, d := range []int{int(pa.R) - int(pb.R), int(pa.G) - int(pb.G), int(pa.B) - int(pb.B), int(pa.A) - int(pb.A)} {
				if d < 0 {
					d = -d
				}
				if d > worst {
					worst, at = d, image.Pt(x, y)
				}
			}
		}
	}
	return worst, at
}

// TestNormalSpriteGPUMatchesCPUWithCookiesShadowTintAndSpecular renders a normal-mapped sprite through the Kage shader and through the CPU path and checks that they match within a tolerance for an offset, rotated textured light with a specular map, and for point and directional lights casting tinted shadows, away from the shadow edges where the GPU's shadow map and the CPU's raycast round differently.
func TestNormalSpriteGPUMatchesCPUWithCookiesShadowTintAndSpecular(t *testing.T) {
	const W, H = 96, 96
	const tolerance = 6
	diffuse, normalMap := makeHemisphereSprite(48)
	// A smooth striped cookie, so half-texel sampling differences stay small; at TextureScale 3 its period is 36 world units, so the X offset of 18 inverts the stripes wherever the shader ignored it.
	stripes := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for y := range 24 {
		for x := range 24 {
			v := 0.5 + 0.5*math.Sin(float64(x)*2*math.Pi/12)
			stripes.SetRGBA(x, y, color.RGBA{R: uint8(v * 255), G: uint8(v * 200), B: uint8(v * 160), A: uint8(v * 255)})
		}
	}
	spec := image.NewNRGBA(image.Rect(0, 0, 48, 48))
	for y := range 48 {
		for x := range 48 {
			spec.SetNRGBA(x, y, color.NRGBA{R: uint8(x * 5), G: uint8(x * 5), B: uint8(x * 5), A: 255})
		}
	}

	cookieLight := &lights2d.Light{X: 40, Y: 44, Radius: 30, Color: core.RGB(0xffffff), Intensity: 1.2, Enabled: true, ConeAngle: 0.4, Texture: cookieSource(stripes), TextureScale: 3, TextureOffset: core.Point{X: 18, Y: -4}, Height: 40}
	rim := lights2d.NewLight(80, 30, 90, core.RGB(0x4060ff))
	rim.Height = 24
	sun := &lights2d.DirectionalLight{Angle: math.Pi / 2, Color: core.RGB(0x203020), Energy: 0.5, Height: 0.6}
	scene := &lights2d.Scene{Ambient: core.RGB(0x101418), Lights: []*lights2d.Light{cookieLight, rim}, DirectionalLights: []*lights2d.DirectionalLight{sun}}

	newSprite := func(preferCPU bool) *lights2d.NormalSprite {
		ns := lights2d.NewNormalSprite(diffuse, normalMap)
		ns.X, ns.Y = 24, 24
		ns.SpecularMap = spec
		ns.Shininess = 12
		ns.PreferCPU = preferCPU
		return ns
	}
	gpu, cpu := newSprite(false), newSprite(true)
	sprite := image.Rect(24, 24, 72, 72)

	// compare renders both sprites and requires every opaque pixel for which edge reports false to match within tolerance.
	compare := func(name string, edge func(x, y int) bool) (gpuImg *image.RGBA) {
		t.Helper()
		gpuImg, gpuShaded := renderNormalSprite(t, gpu, scene, W, H)
		cpuImg, cpuShaded := renderNormalSprite(t, cpu, scene, W, H)
		if !gpuShaded || cpuShaded {
			t.Fatalf("%s: Draw shaded on the GPU = %v and with PreferCPU = %v, want true and false", name, gpuShaded, cpuShaded)
		}
		opaque, checked := 0, 0
		for y := sprite.Min.Y; y < sprite.Max.Y; y++ {
			for x := sprite.Min.X; x < sprite.Max.X; x++ {
				if cpuImg.RGBAAt(x, y).A < 255 {
					continue
				}
				opaque++
				if edge(x, y) {
					continue
				}
				if d, _ := maxChannelDiff(gpuImg, cpuImg, image.Rect(x, y, x+1, y+1)); d > tolerance {
					t.Fatalf("%s: GPU and CPU differ by %d at (%d, %d) (GPU %+v, CPU %+v), want <= %d", name, d, x, y, gpuImg.RGBAAt(x, y), cpuImg.RGBAAt(x, y), tolerance)
				}
				checked++
			}
		}
		if checked < opaque/2 {
			t.Fatalf("%s: compared %d of %d opaque pixels, want most of the sprite", name, checked, opaque)
		}
		return gpuImg
	}
	compare("cookie and specular", func(int, int) bool { return false })

	// Two textured lights with different cookies keep Draw on the CPU, which samples both.
	second := *cookieLight
	second.Texture = cookieSource(crossCookie(16))
	scene.Lights = append(scene.Lights, &second)
	d := core.NewDrawing(nil)
	gpu.Draw(d, scene)
	if d.Shaded() {
		t.Error("Draw used the GPU shader with two different light cookies reaching the sprite")
	}
	scene.Lights = scene.Lights[:2]

	// Tinted point and directional shadows: the shader samples its shadow map and tint, and matches the CPU away from shadow edges.
	rim.CastShadows = true
	rim.ShadowColor = core.RGBA(0xff2000, 0.9)
	sun.CastShadows = true
	sun.ShadowColor = core.RGBA(0x20ff40, 0.6)
	scene.Occluders = []lights2d.Occluder{
		lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 74, Y: 40}, Size: core.Size{Width: 3, Height: 6}}),
		lights2d.RectOccluder(core.Bounds{Origin: core.Point{X: 30, Y: 10}, Size: core.Size{Width: 10, Height: 4}}),
	}
	rimPos := core.Point{X: core.Points(rim.X), Y: core.Points(rim.Y)}
	// The sun shines along +Y, so a pixel sees it when nothing lies straight above it.
	rimVisible := func(x, y int) bool {
		return lights2d.Visible(rimPos, core.Point{X: core.Points(x) + 0.5, Y: core.Points(y) + 0.5}, scene.Occluders)
	}
	sunVisible := func(x, y int) bool {
		p := core.Point{X: core.Points(x) + 0.5, Y: core.Points(y) + 0.5}
		return lights2d.Visible(core.Point{X: p.X, Y: p.Y - 1000}, p, scene.Occluders)
	}
	nearEdge := func(x, y int) bool {
		rv, sv := rimVisible(x, y), sunVisible(x, y)
		for dy := -2; dy <= 2; dy++ {
			for dx := -2; dx <= 2; dx++ {
				if rimVisible(x+dx, y+dy) != rv || sunVisible(x+dx, y+dy) != sv {
					return true
				}
			}
		}
		return false
	}
	tintedImg := compare("tinted shadows", nearEdge)

	rim.ShadowColor = 0
	sun.ShadowColor = 0
	plainImg, _ := renderNormalSprite(t, gpu, scene, W, H)
	rimTinted, sunTinted := 0, 0
	for y := sprite.Min.Y; y < sprite.Max.Y; y++ {
		for x := sprite.Min.X; x < sprite.Max.X; x++ {
			if tintedImg.RGBAAt(x, y).A < 255 || nearEdge(x, y) {
				continue
			}
			p, o := tintedImg.RGBAAt(x, y), plainImg.RGBAAt(x, y)
			switch {
			case !rimVisible(x, y) && sunVisible(x, y):
				if int(p.R) > int(o.R)+20 {
					rimTinted++
				}
			case rimVisible(x, y) && !sunVisible(x, y):
				if int(p.G) > int(o.G)+20 {
					sunTinted++
				}
			case rimVisible(x, y) && sunVisible(x, y):
				if dd, _ := maxChannelDiff(tintedImg, plainImg, image.Rect(x, y, x+1, y+1)); dd > 1 {
					t.Fatalf("lit pixel (%d, %d) changed with the shadow tint: %+v, untinted %+v", x, y, p, o)
				}
			}
		}
	}
	if rimTinted == 0 || sunTinted == 0 {
		t.Errorf("GPU pixels carrying the point tint = %d, the directional tint = %d, want both > 0", rimTinted, sunTinted)
	}
}
