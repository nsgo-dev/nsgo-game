package scene_test

import (
	"image/color"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func TestSplitScreenMultiSceneDrawAndInputRouting(t *testing.T) {
	atlas := makeWhiteSquareAtlas()

	// Scene A (red world, sprite at world (20, 20), own camera with original size 999x888).
	camA := &tilemap.Camera{X: 20, Y: 20, Width: 999, Height: 888, Zoom: 1}
	spA := sprite.NewSprite(atlas.Frames["box"])
	spA.X, spA.Y = 20, 20
	spA.OriginX, spA.OriginY = 10, 10
	sceneA := scene.NewScene(camA)
	layerA := scene.NewLayer("a", scene.SpaceWorld, 0)
	layerA.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0xff0000)).FillRect(-200, -200, 400, 400)
	}))
	layerA.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&spA}})
	sceneA.AddLayer(layerA)

	// Scene B (blue world, sprite at world (300, 300)).
	camB := &tilemap.Camera{X: 300, Y: 300, Width: 777, Height: 666, Zoom: 1}
	spB := sprite.NewSprite(atlas.Frames["box"])
	spB.X, spB.Y = 300, 300
	spB.OriginX, spB.OriginY = 10, 10
	sceneB := scene.NewScene(camB)
	layerB := scene.NewLayer("b", scene.SpaceWorld, 0)
	layerB.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		d.SetFillColor(core.RGB(0x0000ff)).FillRect(100, 100, 400, 400)
	}))
	layerB.AddBatch(&sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&spB}})
	sceneB.AddLayer(layerB)

	pressed := ""
	sceneA.SetSpriteHit(&spA, scene.HitOptions{
		OnPress: func(_ scene.HitResult, _ core.PressEvent) { pressed += "A" },
	})
	sceneB.SetSpriteHit(&spB, scene.HitOptions{
		OnPress: func(_ scene.HitResult, _ core.PressEvent) { pressed += "B" },
	})

	// Left viewport uses SceneA with v.Camera == nil (should use sceneA.Camera without mutating its size).
	// Right viewport uses SceneB with explicit v.Camera.
	vpCamB := &tilemap.Camera{X: 300, Y: 300, Zoom: 1}
	ss := scene.NewSplitScreen(
		scene.SplitViewport{
			Scene:  sceneA,
			Region: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 40, Height: 40}},
		},
		scene.SplitViewport{
			Scene:  sceneB,
			Camera: vpCamB,
			Region: core.Bounds{Origin: core.Point{X: 40, Y: 0}, Size: core.Size{Width: 40, Height: 40}},
		},
	)

	// Draw with nil fallback scene: both viewports still render their own Scene cleanly.
	d := core.NewDrawing(nil)
	ss.Draw(d, nil)
	img := renderTransitionDrawing(t, d, 80, 40)

	// Left half is red (sceneA) with white sprite at center (20,20); right half is blue (sceneB) with white sprite at center (60,20).
	assertPixelNear(t, img, 4, 20, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 3, "left viewport sceneA bg")
	assertPixelNear(t, img, 20, 20, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3, "left viewport sceneA sprite")
	assertPixelNear(t, img, 76, 20, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 3, "right viewport sceneB bg")
	assertPixelNear(t, img, 60, 20, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 3, "right viewport sceneB sprite")

	// Cameras and sizes restored on both scenes.
	if sceneA.Camera != camA || camA.Width != 999 || camA.Height != 888 {
		t.Fatalf("sceneA camera mutated: cam=%p size=(%v,%v)", sceneA.Camera, camA.Width, camA.Height)
	}
	if sceneB.Camera != camB || camB.Width != 777 || camB.Height != 666 {
		t.Fatalf("sceneB camera mutated: cam=%p size=(%v,%v)", sceneB.Camera, camB.Width, camB.Height)
	}

	// HitTest, HitTestAll, DispatchPress, and DispatchTouch route to each viewport's Scene.
	vi, hit, ok := ss.HitTest(nil, core.Point{X: 20, Y: 20})
	if !ok || vi != 0 || hit.Sprite != &spA {
		t.Fatalf("HitTest left = (vi=%d, hit=%+v, ok=%v), want spA", vi, hit, ok)
	}
	vi, hit, ok = ss.HitTest(nil, core.Point{X: 60, Y: 20})
	if !ok || vi != 1 || hit.Sprite != &spB {
		t.Fatalf("HitTest right = (vi=%d, hit=%+v, ok=%v), want spB", vi, hit, ok)
	}
	if viAll, hits := ss.HitTestAll(nil, core.Point{X: 60, Y: 20}); viAll != 1 || len(hits) != 1 || hits[0].Sprite != &spB {
		t.Fatalf("HitTestAll right = (vi=%d, hits=%+v), want spB", viAll, hits)
	}
	if vi, handled := ss.DispatchPress(nil, core.PressEvent{Position: core.Point{X: 20, Y: 20}}); vi != 0 || !handled {
		t.Fatalf("DispatchPress left = (%d, %v), want (0, true)", vi, handled)
	}
	if handled := ss.DispatchTouch(nil, core.TouchEvent{
		Phase:   core.TouchStart,
		Touches: []core.Touch{{ID: 1, Position: core.Point{X: 60, Y: 20}, Changed: true}},
	}); !handled {
		t.Fatal("DispatchTouch right returned false, want true")
	}
	if pressed != "AB" {
		t.Fatalf("dispatched presses = %q, want %q", pressed, "AB")
	}
	if sceneA.Camera != camA || camA.Width != 999 || camA.Height != 888 {
		t.Fatalf("HitTest/Dispatch mutated sceneA camera size: (%v,%v)", camA.Width, camA.Height)
	}
}

func TestSplitScreenPerViewportDrawLitShaderAndZeroStateLeakage(t *testing.T) {
	origCam := &tilemap.Camera{X: 0, Y: 0, Width: 123, Height: 456, Zoom: 1}
	sc := scene.NewScene(origCam)
	sc.CullMask = 0xdeadbeef
	world := scene.NewLayer("world", scene.SpaceWorld, 0).SetLightMask(1 << 2)
	world.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
		// Solid white across world so lighting color shows directly.
		d.SetFillColor(core.RGB(0xffffff)).FillRect(-100, -100, 200, 200)
	}))
	sc.AddLayer(world)

	camL := &tilemap.Camera{X: 0, Y: 0, Zoom: 1}
	camR := &tilemap.Camera{X: 0, Y: 0, Zoom: 1}

	var leftMasks []uint32
	ss := scene.NewSplitScreen(
		// Empty and NaN regions must be skipped cleanly without leaking state.
		scene.SplitViewport{Region: core.Bounds{Size: core.Size{Width: 0, Height: 40}}},
		scene.SplitViewport{Region: core.Bounds{Origin: core.Point{X: core.Points(math.NaN())}, Size: core.Size{Width: 40, Height: 40}}},
		// Left viewport: DrawLit intentionally mutates CompositeOp & FillColor without restoring;
		// SplitScreen must isolate it so right viewport stays pure white!
		scene.SplitViewport{
			Camera: camL,
			Region: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 40, Height: 40}},
			DrawLit: func(d *core.Drawing, mask uint32) {
				leftMasks = append(leftMasks, mask)
				d.SetComposite(core.CompositeMultiply)
				d.SetFillColor(core.RGB(0x00ff00)).FillRect(0, 0, 40, 40)
				// Intentionally leave dirty state (no Restore) to test SplitScreen isolation!
				d.Translate(999, 999)
				d.SetAlpha(0.1)
			},
		},
		// Right viewport: unlit (DrawLit == nil), must render crisp bright white unaffected by left viewport!
		scene.SplitViewport{
			Camera: camR,
			Region: core.Bounds{Origin: core.Point{X: 40, Y: 0}, Size: core.Size{Width: 40, Height: 40}},
		},
	)

	d := core.NewDrawing(nil)
	ss.Draw(d, sc)
	img := renderTransitionDrawing(t, d, 80, 40)

	if len(leftMasks) != 1 || leftMasks[0] != (1<<2) {
		t.Fatalf("left DrawLit masks = %v, want [4]", leftMasks)
	}
	assertPixelNear(t, img, 20, 20, color.RGBA{R: 0, G: 255, B: 0, A: 255}, 4, "left lit green")
	assertPixelNear(t, img, 60, 20, color.RGBA{R: 255, G: 255, B: 255, A: 255}, 4, "right unlit white (zero leakage)")

	if sc.Camera != origCam || sc.CullMask != 0xdeadbeef {
		t.Fatalf("SplitScreen.Draw did not restore Scene state: cam=%p mask=%#x", sc.Camera, sc.CullMask)
	}

	// Standalone DrawLit when both fallback Scene and v.Scene are nil still invokes DrawLit(d, CullMask).
	var standaloneMask uint32
	ssStandalone := scene.NewSplitScreen(scene.SplitViewport{
		Region:   core.Bounds{Size: core.Size{Width: 20, Height: 20}},
		CullMask: 0x7,
		DrawLit: func(d *core.Drawing, mask uint32) {
			standaloneMask = mask
			d.SetFillColor(core.RGB(0xff00ff)).FillRect(0, 0, 20, 20)
		},
	})
	dStandalone := core.NewDrawing(nil)
	ssStandalone.Draw(dStandalone, nil)
	if standaloneMask != 0x7 {
		t.Fatalf("standalone DrawLit mask = %#x, want 0x7", standaloneMask)
	}
	imgStandalone := renderTransitionDrawing(t, dStandalone, 20, 20)
	assertPixelNear(t, imgStandalone, 10, 10, color.RGBA{R: 255, G: 0, B: 255, A: 255}, 3, "standalone DrawLit")

	// Per-viewport Shader isolates via 0xC offscreen canvas and never leaks to sibling viewport.
	if supportsWindowlessCanvasShaders(t) {
		prog, err := core.CompileShader(`package main
func Fragment(dst vec4, pos vec2) vec4 {
	c := image0At(dst.xy)
	return vec4(c.b, c.g, c.r, c.a)
}
`)
		if err != nil {
			t.Fatalf("CompileShader: %v", err)
		}
		redScene := scene.NewScene(&tilemap.Camera{X: 20, Y: 20, Zoom: 1})
		rl := scene.NewLayer("red", scene.SpaceWorld, 0)
		rl.AddDrawable(scene.NewDrawable(func(d *core.Drawing) {
			d.SetFillColor(core.RGB(0xff0000)).FillRect(-50, -50, 200, 200)
		}))
		redScene.AddLayer(rl)

		ssSh := scene.NewSplitScreen(
			scene.SplitViewport{
				Camera: &tilemap.Camera{X: 20, Y: 20, Zoom: 1},
				Region: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 32, Height: 32}},
				Shader: prog.Paint(nil),
			},
			scene.SplitViewport{
				Camera: &tilemap.Camera{X: 20, Y: 20, Zoom: 1},
				Region: core.Bounds{Origin: core.Point{X: 32, Y: 0}, Size: core.Size{Width: 32, Height: 32}},
			},
		)
		dSh := core.NewDrawing(nil)
		ssSh.Draw(dSh, redScene)

		// Verify offscreen ID uses reserved 0xC prefix.
		const top4Mask uint64 = 0xF << 60
		const wantPrefix uint64 = uint64(0xC) << 60
		foundOff := false
		for _, imgSrc := range dSh.Images {
			if imgSrc.Offscreen != nil {
				foundOff = true
				if got := imgSrc.Offscreen.ID & top4Mask; got != wantPrefix {
					t.Fatalf("SplitViewport.Shader offscreen prefix = %#x, want %#x", got, wantPrefix)
				}
			}
		}
		if !foundOff {
			t.Fatal("SplitViewport.Shader did not emit an offscreen canvas")
		}

		imgSh := renderTransitionDrawing(t, dSh, 64, 32)
		// Left viewport swapped red->blue; right viewport stayed red.
		assertPixelNear(t, imgSh, 16, 16, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 4, "shaded left viewport")
		assertPixelNear(t, imgSh, 48, 16, color.RGBA{R: 255, G: 0, B: 0, A: 255}, 4, "unshaded right viewport")

		// Shaded viewport at non-zero Region.Origin (right-bottom pane at (32, 16, 32, 32)):
		// verify shaded pixels land at Region.Origin rather than (0, 0).
		ssOffset := scene.NewSplitScreen(
			scene.SplitViewport{
				Camera: &tilemap.Camera{X: 20, Y: 20, Zoom: 1},
				Region: core.Bounds{Origin: core.Point{X: 32, Y: 16}, Size: core.Size{Width: 32, Height: 32}},
				Shader: prog.Paint(nil),
			},
		)
		dOffset := core.NewDrawing(nil)
		ssOffset.Draw(dOffset, redScene)
		imgOffset := renderTransitionDrawing(t, dOffset, 64, 48)
		// Top-left (0,0) outside Region remains empty transparent; (48,32) inside Region is shaded blue.
		assertPixelNear(t, imgOffset, 8, 8, color.RGBA{R: 0, G: 0, B: 0, A: 0}, 2, "outside non-zero shaded Region")
		assertPixelNear(t, imgOffset, 48, 32, color.RGBA{R: 0, G: 0, B: 255, A: 255}, 4, "inside non-zero shaded Region")

		// Clamped >4096 Shader viewport scales offscreen coordinates to fit capSize cleanly.
		ssHuge := scene.NewSplitScreen(
			scene.SplitViewport{
				Camera: &tilemap.Camera{X: 20, Y: 20, Zoom: 1},
				Region: core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 8192, Height: 2048}},
				Shader: prog.Paint(nil),
			},
		)
		dHuge := core.NewDrawing(nil)
		ssHuge.Draw(dHuge, redScene)
		if len(dHuge.Images) != 1 || dHuge.Images[0].Offscreen == nil {
			t.Fatal("clamped >4096 Shader viewport did not emit an offscreen canvas")
		}
		hugeOff := dHuge.Images[0].Offscreen
		if hugeOff.Size.Width != 4096 || hugeOff.Size.Height != 2048 {
			t.Fatalf("clamped >4096 Shader offscreen size = %v, want 4096x2048", hugeOff.Size)
		}
		if len(hugeOff.Drawing.Ops) == 0 || hugeOff.Drawing.Ops[0].Kind != core.DrawScale ||
			!(math.Abs(float64(hugeOff.Drawing.Ops[0].X-0.5)) <= 1e-4) || !(math.Abs(float64(hugeOff.Drawing.Ops[0].Y-1)) <= 1e-4) {
			t.Fatalf("clamped >4096 Shader offscreen missing Scale(0.5, 1) op: %+v", hugeOff.Drawing.Ops)
		}
	}
}
