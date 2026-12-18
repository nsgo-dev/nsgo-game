package sceneformat_test

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"

	_ "github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makeDemoAtlas(t *testing.T) *sprite.Atlas {
	t.Helper()
	// 192x64 sprite sheet:
	//   [0..96, 0..64): fluffy white cloud
	//   [96..144, 0..64): armored hero sprite (light silver/white so modulate hues read clearly)
	//   [144..168, 0..64): child sword sprite
	//   [168..192, 0..64): warm lantern sprite
	img := image.NewNRGBA(image.Rect(0, 0, 192, 64))

	fillCircle := func(cx, cy, r int, c color.NRGBA) {
		r2 := r * r
		for y := cy - r; y <= cy+r; y++ {
			for x := cx - r; x <= cx+r; x++ {
				dx, dy := x-cx, y-cy
				if dx*dx+dy*dy <= r2 && x >= 0 && x < 192 && y >= 0 && y < 64 {
					img.SetNRGBA(x, y, c)
				}
			}
		}
	}
	fillRect := func(x0, y0, w, h int, c color.NRGBA) {
		for y := y0; y < y0+h; y++ {
			for x := x0; x < x0+w; x++ {
				if x >= 0 && x < 192 && y >= 0 && y < 64 {
					img.SetNRGBA(x, y, c)
				}
			}
		}
	}

	// Cloud [0..96, 0..64)
	cloudShadow := color.NRGBA{R: 0xd8, G: 0xe2, B: 0xf0, A: 0xff}
	cloudBody := color.NRGBA{R: 0xf6, G: 0xf9, B: 0xff, A: 0xff}
	fillCircle(28, 38, 16, cloudShadow)
	fillCircle(48, 34, 20, cloudShadow)
	fillCircle(68, 39, 15, cloudShadow)
	fillRect(26, 38, 44, 16, cloudShadow)
	fillCircle(28, 34, 15, cloudBody)
	fillCircle(48, 28, 19, cloudBody)
	fillCircle(68, 35, 14, cloudBody)
	fillRect(26, 34, 44, 14, cloudBody)

	// Knight body [96..144, 0..64)
	outline := color.NRGBA{R: 0x26, G: 0x2d, B: 0x3d, A: 0xff}
	armorHi := color.NRGBA{R: 0xf2, G: 0xf5, B: 0xfc, A: 0xff}
	armorMid := color.NRGBA{R: 0xc9, G: 0xd4, B: 0xe8, A: 0xff}
	visor := color.NRGBA{R: 0x2a, G: 0x36, B: 0x4f, A: 0xff}
	plume := color.NRGBA{R: 0xff, G: 0xe8, B: 0xb0, A: 0xff}
	// Plume
	fillRect(114, 4, 12, 8, plume)
	// Helmet
	fillRect(108, 12, 24, 18, outline)
	fillRect(110, 14, 20, 14, armorHi)
	fillRect(114, 19, 12, 4, visor)
	// Torso
	fillRect(104, 30, 32, 22, outline)
	fillRect(106, 32, 28, 18, armorMid)
	fillRect(108, 34, 14, 14, armorHi)
	// Boots
	fillRect(108, 52, 10, 10, outline)
	fillRect(122, 52, 10, 10, outline)
	fillRect(110, 54, 6, 6, armorMid)
	fillRect(124, 54, 6, 6, armorMid)

	// Sword [144..168, 0..64)
	blade := color.NRGBA{R: 0xf4, G: 0xf7, B: 0xff, A: 0xff}
	hilt := color.NRGBA{R: 0xdf, G: 0xc4, B: 0x7a, A: 0xff}
	fillRect(153, 8, 6, 34, outline)
	fillRect(154, 10, 4, 30, blade)
	fillRect(148, 40, 16, 5, outline)
	fillRect(149, 41, 14, 3, hilt)
	fillRect(154, 45, 4, 10, hilt)

	// Lantern [168..192, 0..64)
	glow := color.NRGBA{R: 0xff, G: 0xf4, B: 0xc2, A: 0xff}
	frameC := color.NRGBA{R: 0x52, G: 0x48, B: 0x3b, A: 0xff}
	fillRect(175, 18, 10, 4, frameC)
	fillRect(173, 22, 14, 20, frameC)
	fillRect(175, 24, 10, 16, glow)
	fillRect(174, 42, 12, 4, frameC)

	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return &sprite.Atlas{
		Image: core.ImageSource{Data: buf.Bytes(), Size: core.Size{Width: 192, Height: 64}},
		Frames: map[string]sprite.Frame{
			"cloud":   {Name: "cloud", X: 0, Y: 0, W: 96, H: 64, Width: 96, Height: 64},
			"hero":    {Name: "hero", X: 96, Y: 0, W: 48, H: 64, Width: 48, Height: 64},
			"sword":   {Name: "sword", X: 144, Y: 0, W: 24, H: 64, Width: 24, Height: 64},
			"lantern": {Name: "lantern", X: 168, Y: 0, W: 24, H: 64, Width: 24, Height: 64},
		},
	}
}

func TestSceneModulateAndLayerTintScreenshots(t *testing.T) {
	atlas := makeDemoAtlas(t)
	res := sceneformat.AtlasMap{"demo": atlas}

	buildScene := func(tinted bool) *sceneformat.BuiltScene {
		t.Helper()
		cloudTint := ""
		var cloudOpacity *float32
		heroMod := ""
		allySelfMod := ""
		if tinted {
			cloudTint = "#70a8ff"
			cloudOpacity = sceneformat.Float32(0.75)
			heroMod = "#ff7070"
			allySelfMod = "#78f0a0"
		}
		doc := &sceneformat.SceneDoc{
			Version:         sceneformat.CurrentVersion,
			Name:            "Scene Modulate Demo",
			VirtualWidth:    640,
			VirtualHeight:   360,
			BackgroundColor: "#141c2c",
			Layers: []sceneformat.LayerDoc{
				{
					Name:    "clouds",
					Space:   sceneformat.SpaceWorld,
					Order:   0,
					Tint:    cloudTint,
					Opacity: cloudOpacity,
					Objects: []sceneformat.ObjectDoc{
						{ID: "c1", X: 50, Y: 58, ScaleX: sceneformat.Float32(1.4), ScaleY: sceneformat.Float32(1.4), Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "cloud"}},
						{ID: "c2", X: 255, Y: 44, ScaleX: sceneformat.Float32(1.6), ScaleY: sceneformat.Float32(1.6), Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "cloud"}},
						{ID: "c3", X: 465, Y: 62, ScaleX: sceneformat.Float32(1.3), ScaleY: sceneformat.Float32(1.3), Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "cloud"}},
					},
				},
				{
					Name:  "actors",
					Space: sceneformat.SpaceWorld,
					Order: 10,
					Objects: []sceneformat.ObjectDoc{
						{
							ID:       "hero",
							X:        150,
							Y:        170,
							ScaleX:   sceneformat.Float32(2),
							ScaleY:   sceneformat.Float32(2),
							Modulate: heroMod,
							Sprite:   &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"},
							Children: []sceneformat.ObjectDoc{{
								ID:     "sword",
								X:      44,
								Y:      4,
								Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "sword"},
							}},
						},
						{
							ID:           "ally",
							X:            395,
							Y:            170,
							ScaleX:       sceneformat.Float32(2),
							ScaleY:       sceneformat.Float32(2),
							SelfModulate: allySelfMod,
							Sprite:       &sceneformat.SpriteRef{Atlas: "demo", Frame: "hero"},
							Children: []sceneformat.ObjectDoc{{
								ID:     "lantern",
								X:      46,
								Y:      12,
								Sprite: &sceneformat.SpriteRef{Atlas: "demo", Frame: "lantern"},
							}},
						},
					},
				},
			},
		}
		built, err := sceneformat.Build(doc, res)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return built
	}

	beforeScene := buildScene(false)
	afterScene := buildScene(true)

	active := beforeScene
	banner := "Before: untinted clouds layer & objects"
	subLeft := "hero + child sword (untinted)"
	subRight := "ally + child lantern (untinted)"
	var redrawSig *core.Signal[int]
	const w, h = 640, 360

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		redrawSig = core.NewSignal(cx, 0)
		return core.Canvas{
			TestID: "scene-modulate-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, _ core.Size) {
				_ = redrawSig.Get()
				active.Draw(d)
				// Ground strip
				d.SetFillColor(core.RGB(0x1f2b42)).FillRect(0, 298, w, 62)
				d.SetFillColor(core.RGB(0x314366)).FillRect(0, 298, w, 2)
				// Labels
				titleFont := core.Font{Size: 16, Weight: core.FontWeightSemibold}
				labelFont := core.Font{Size: 12}
				d.SetFillColor(core.RGB(0xf1f5f9)).FillText(banner, 20, 30, titleFont)
				d.SetFillColor(core.RGB(0xcbd5e1)).FillText(subLeft, 120, 326, labelFont)
				d.SetFillColor(core.RGB(0xcbd5e1)).FillText(subRight, 370, 326, labelFont)
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("scene-modulate/before")

	app.Post(func() {
		active = afterScene
		banner = "After: tinted layer (#70a8ff, opacity 0.75) + modulate & selfModulate"
		subLeft = "modulate: #ff7070 (inherits to sword)"
		subRight = "selfModulate: #78f0a0 (lantern untouched)"
		redrawSig.Set(1)
	})
	app.Settle()
	app.Screenshot("scene-modulate/after")
}
