package sprite_test

import (
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestMain(m *testing.M) { nsgotest.Main(m) }

// sheet is an atlas of a 16 by 16 hero and a coin trimmed to 8 by 10 of its 16 by 16.
var sheet = &sprite.Atlas{
	Image: core.ImageSource{URI: "asset:sheet.png"},
	Frames: map[string]sprite.Frame{
		"hero": {Name: "hero", X: 0, Y: 0, W: 16, H: 16, Width: 16, Height: 16},
		"coin": {Name: "coin", X: 16, Y: 0, W: 8, H: 10, OffsetX: 4, OffsetY: 3, Width: 16, Height: 16},
	},
}

func TestABatchDrawsWhatHandWrittenCallsDraw(t *testing.T) {
	place := func(frame string, edit func(s *sprite.Sprite)) *sprite.Sprite {
		s := sprite.NewSprite(sheet.Frames[frame])
		edit(&s)
		return &s
	}
	batch := &sprite.Batch{Atlas: sheet, Sprites: []*sprite.Sprite{
		// Listed first, drawn last.
		place("hero", func(s *sprite.Sprite) { s.X, s.Y, s.Z = 10, 20, 1 }),
		place("hero", func(s *sprite.Sprite) { s.X, s.Y, s.OriginX, s.OriginY, s.ScaleX, s.ScaleY = 50, 50, 8, 8, 2, 2 }),
		place("hero", func(s *sprite.Sprite) { s.X, s.Y, s.OriginX, s.OriginY, s.Rotation = 100, 100, 8, 8, math.Pi/2 }),
		place("coin", func(s *sprite.Sprite) { s.X, s.FlipX = 200, true }),
		place("coin", func(s *sprite.Sprite) { s.X, s.Y, s.Alpha = 300, 40, 0.5 }),
		place("hero", func(s *sprite.Sprite) { s.Alpha = 0 }),
		place("hero", func(s *sprite.Sprite) { s.Frame = sprite.Frame{} }),
	}}
	first := batch.Sprites[0]
	img := sheet.Image
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "batch", Style: core.Style{Width: core.Pt(400), Height: core.Pt(200)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.Translate(5, 5)
				batch.Draw(d)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(400), Height: core.Pt(200)}, Draw: func(d *core.Drawing, _ core.Size) {
				d.Translate(5, 5)
				// Twice the size about its center at 50, 50, and a quarter turn about its center at 100, 100, in one DrawAtlas.
				hero := core.Bounds{Size: core.Size{Width: 16, Height: 16}}
				d.DrawAtlas(img, []core.AtlasSprite{
					{Rect: hero, Transform: core.AtlasTransform{A: 2, D: 2, TX: 34, TY: 34}},
					{Rect: hero, Transform: core.AtlasTransform{B: 1, C: -1, TX: 108, TY: 92}},
				})
				// Mirrored in its 16-point box at 200, 0: the trimmed part's left edge, 4 in, goes to 212.
				d.Save().Transform(-1, 0, 0, 1, 216, 0).DrawImageFrom(img, 16, 0, 8, 10, 4, 3, 8, 10).Restore()
				d.Save().SetAlpha(0.5).DrawImageFrom(img, 16, 0, 8, 10, 304, 43, 8, 10).Restore()
				d.DrawImageFrom(img, 0, 0, 16, 16, 10, 20, 16, 16)
			}},
		}}
	})
	gotD, wantD := app.Find("batch").Drawing, app.Find("hand").Drawing
	if len(gotD.Ops) == 0 {
		t.Fatal("the batch drew nothing")
	}
	sameOps(t, gotD, wantD)
	if batch.Sprites[0] != first {
		t.Fatal("drawing reordered the batch's sprites")
	}
}

// sameOps fails t unless got and want are the same operations, their numbers within float rounding, as a turn's sine and cosine are.
func sameOps(t *testing.T, gotD, wantD *core.Drawing) {
	t.Helper()
	got, want := gotD.Ops, wantD.Ops
	if len(got) != len(want) {
		t.Fatalf("%d ops, want %d:\n%+v\nwant:\n%+v", len(got), len(want), got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		near := func(a, b float32) bool { return math.Abs(float64(a-b)) < 1e-4 }
		gf := []float32{g.X, g.Y, g.X1, g.Y1, g.X2, g.Y2, g.W, g.H, g.R, g.A, g.A0, g.A1, g.RY}
		wf := []float32{w.X, w.Y, w.X1, w.Y1, w.X2, w.Y2, w.W, w.H, w.R, w.A, w.A0, w.A1, w.RY}
		for j := range gf {
			if !near(gf[j], wf[j]) {
				t.Fatalf("op %d is %+v, want %+v", i, g, w)
			}
		}
		if g.Kind != w.Kind || g.ImageIndex != w.ImageIndex {
			t.Fatalf("op %d is %+v, want %+v", i, g, w)
		}
		if g.Kind == core.DrawAtlas && w.Kind == core.DrawAtlas {
			ga, wa := gotD.AtlasSprites(&g), wantD.AtlasSprites(&w)
			if len(ga) != len(wa) {
				t.Fatalf("op %d draws %d sprites, want %d: %+v, want %+v", i, len(ga), len(wa), ga, wa)
			}
			for j := range wa {
				a, b := ga[j], wa[j]
				at, bt := a.Transform, b.Transform
				if a.Rect != b.Rect || !near(at.A, bt.A) || !near(at.B, bt.B) || !near(at.C, bt.C) || !near(at.D, bt.D) ||
					!near(at.TX, bt.TX) || !near(at.TY, bt.TY) || a.Color != b.Color {
					t.Fatalf("op %d sprite %d is %+v, want %+v", i, j, a, b)
				}
			}
			g.SpriteStart = w.SpriteStart
		}
		// The rest are the same exactly.
		g.X, g.Y, g.X1, g.Y1, g.X2, g.Y2, g.W, g.H, g.R, g.A, g.A0, g.A1, g.RY = w.X, w.Y, w.X1, w.Y1, w.X2, w.Y2, w.W, w.H, w.R, w.A, w.A0, w.A1, w.RY
		g.ImageIndex = w.ImageIndex
		if !reflect.DeepEqual(g, w) {
			t.Fatalf("op %d is %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestNewSpriteDrawsTheFrameAtItsTopLeft(t *testing.T) {
	s := sprite.NewSprite(sheet.Frames["coin"])
	s.X, s.Y = 7, 9
	b := sprite.Batch{Atlas: sheet, Sprites: []*sprite.Sprite{&s}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "batch", Style: core.Style{Width: core.Pt(40), Height: core.Pt(40)}, Draw: func(d *core.Drawing, _ core.Size) { b.Draw(d) }},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(40), Height: core.Pt(40)}, Draw: func(d *core.Drawing, _ core.Size) {
				// The trimmed part sits 4, 3 into the untrimmed frame.
				d.DrawImageFrom(sheet.Image, 16, 0, 8, 10, 11, 12, 8, 10)
			}},
		}}
	})
	sameOps(t, app.Find("batch").Drawing, app.Find("hand").Drawing)
}

func TestNewSpriteUsesTheFramesPivotAsItsOrigin(t *testing.T) {
	atlas, err := sprite.LoadAtlas(core.ImageSource{URI: "asset:items@2x.png"}, texturePackerHash)
	if err != nil {
		t.Fatal(err)
	}
	coin := sprite.NewSprite(atlas.Frames["coin.png"])
	if coin.OriginX != 10 || coin.OriginY != 10 {
		t.Fatalf("coin origin is %v, %v, want 10, 10", coin.OriginX, coin.OriginY)
	}
	coin.X, coin.Y = 30, 40

	flag := sprite.NewSprite(atlas.Frames["flag.png"])
	if flag.OriginX != 4 || flag.OriginY != 20 {
		t.Fatalf("flag origin is %v, %v, want 4, 20", flag.OriginX, flag.OriginY)
	}
	flag.X, flag.Y = 50, 60

	b := sprite.Batch{Atlas: atlas, Sprites: []*sprite.Sprite{&coin, &flag}}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "batch", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) { b.Draw(d) }},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(100), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				// coin's untrimmed box sits at 20, 30 (30-10, 40-10) and its trimmed part 4, 3 inside it; flag's sits at 46, 40 (50-4, 60-20) and its trimmed part 2, 1 inside it.
				d.DrawAtlas(atlas.Image, []core.AtlasSprite{
					{Rect: core.Bounds{Origin: core.Point{X: 22, Y: 1}, Size: core.Size{Width: 12, Height: 14}}, Transform: core.AtlasTransform{A: 1, D: 1, TX: 24, TY: 33}},
					{Rect: core.Bounds{Origin: core.Point{X: 35, Y: 1}, Size: core.Size{Width: 10, Height: 18}}, Transform: core.AtlasTransform{A: 1, D: 1, TX: 48, TY: 41}},
				})
			}},
		}}
	})
	sameOps(t, app.Find("batch").Drawing, app.Find("hand").Drawing)
}

func TestSpriteBlendModesRecordCompositeAndRestore(t *testing.T) {
	img := sheet.Image
	normal := sprite.NewSprite(sheet.Frames["hero"])
	normal.X, normal.Y = 0, 0

	additive := sprite.NewSprite(sheet.Frames["hero"])
	additive.X, additive.Y = 20, 0
	additive.Blend = core.CompositeLighter

	multiplyFaded := sprite.NewSprite(sheet.Frames["coin"])
	multiplyFaded.X, multiplyFaded.Y = 40, 0
	multiplyFaded.Blend = core.CompositeMultiply
	multiplyFaded.Alpha = 0.5

	screenAfter := sprite.NewSprite(sheet.Frames["hero"])
	screenAfter.X, screenAfter.Y = 60, 0
	screenAfter.Blend = core.CompositeScreen

	trailing := sprite.NewSprite(sheet.Frames["hero"])
	trailing.X, trailing.Y = 80, 0

	batch := &sprite.Batch{
		Atlas:   sheet,
		Sprites: []*sprite.Sprite{&normal, &additive, &multiplyFaded, &screenAfter, &trailing},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "batch", Style: core.Style{Width: core.Pt(200), Height: core.Pt(60)}, Draw: func(d *core.Drawing, _ core.Size) {
				batch.Draw(d)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(200), Height: core.Pt(60)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Default CompositeSourceOver records no Save/SetComposite/Restore.
				d.DrawImageFrom(img, 0, 0, 16, 16, 0, 0, 16, 16)
				// Additive blend.
				d.Save().SetComposite(core.CompositeLighter).DrawImageFrom(img, 0, 0, 16, 16, 20, 0, 16, 16).Restore()
				// Multiply blend + alpha share one Save/Restore.
				d.Save().SetComposite(core.CompositeMultiply).SetAlpha(0.5).DrawImageFrom(img, 16, 0, 8, 10, 44, 3, 8, 10).Restore()
				// Screen blend.
				d.Save().SetComposite(core.CompositeScreen).DrawImageFrom(img, 0, 0, 16, 16, 60, 0, 16, 16).Restore()
				// Subsequent normal sprite draws without Save/Restore.
				d.DrawImageFrom(img, 0, 0, 16, 16, 80, 0, 16, 16)
			}},
		}}
	})
	sameOps(t, app.Find("batch").Drawing, app.Find("hand").Drawing)
}

func TestMasksClipRectCircleEllipseAndPolygonAndRestore(t *testing.T) {
	img := sheet.Image
	polyPts := []core.Point{{X: 10, Y: 10}, {X: 50, Y: 10}, {X: 30, Y: 40}}
	polyMask := sprite.PolygonMask(polyPts)
	// Mutating the caller's slice must not alter the mask.
	polyPts[0] = core.Point{X: 999, Y: 999}

	rectMask := sprite.RectMask(core.Bounds{Origin: core.Point{X: 4, Y: 6}, Size: core.Size{Width: 20, Height: 12}})
	circleMask := sprite.CircleMask(32, 32, 16)
	ellipseMask := sprite.EllipseMask(50, 50, 20, 10)

	rectSprite := sprite.NewSprite(sheet.Frames["hero"])
	rectSprite.X, rectSprite.Y = 4, 6
	rectSprite.Mask = &rectMask

	circleSprite := sprite.NewSprite(sheet.Frames["hero"])
	circleSprite.X, circleSprite.Y = 24, 24
	circleSprite.Mask = &circleMask

	emptyCircle := sprite.CircleMask(10, 10, 0)
	hiddenSprite := sprite.NewSprite(sheet.Frames["hero"])
	hiddenSprite.Mask = &emptyCircle

	unmaskedAfter := sprite.NewSprite(sheet.Frames["hero"])
	unmaskedAfter.X, unmaskedAfter.Y = 80, 10

	spriteBatch := &sprite.Batch{
		Atlas:   sheet,
		Sprites: []*sprite.Sprite{&rectSprite, &circleSprite, &hiddenSprite, &unmaskedAfter},
	}

	batchMaskedSprite := sprite.NewSprite(sheet.Frames["hero"])
	batchMaskedSprite.X, batchMaskedSprite.Y = 12, 12
	maskedBatch := &sprite.Batch{
		Atlas:   sheet,
		Mask:    &polyMask,
		Sprites: []*sprite.Sprite{&batchMaskedSprite},
	}

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "masked", Style: core.Style{Width: core.Pt(120), Height: core.Pt(120)}, Draw: func(d *core.Drawing, _ core.Size) {
				spriteBatch.Draw(d)
				maskedBatch.Draw(d)
				sprite.DrawMasked(d, ellipseMask, func(d *core.Drawing) {
					d.DrawImageFrom(img, 0, 0, 16, 16, 42, 42, 16, 16)
				})
				// Zero mask runs draw directly without Save/Clip/Restore.
				sprite.DrawMasked(d, sprite.Mask{}, func(d *core.Drawing) {
					d.DrawImageFrom(img, 0, 0, 16, 16, 0, 80, 16, 16)
				})
				// Degenerate masks skip draw completely.
				sprite.DrawMasked(d, sprite.RectMask(core.Bounds{Size: core.Size{Width: 0, Height: 10}}), func(d *core.Drawing) {
					d.DrawImageFrom(img, 0, 0, 16, 16, 0, 0, 16, 16)
				})
				sprite.DrawMasked(d, sprite.PolygonMask([]core.Point{{X: 0, Y: 0}, {X: 10, Y: 10}}), func(d *core.Drawing) {
					d.DrawImageFrom(img, 0, 0, 16, 16, 0, 0, 16, 16)
				})
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(120), Height: core.Pt(120)}, Draw: func(d *core.Drawing, _ core.Size) {
				// Rectangular sprite mask.
				d.Save().BeginPath().Rect(4, 6, 20, 12).Clip().BeginPath().DrawImageFrom(img, 0, 0, 16, 16, 4, 6, 16, 16).Restore()
				// Circular sprite mask.
				d.Save().BeginPath().Arc(32, 32, 16, 0, 2*math.Pi, false).Clip().BeginPath().DrawImageFrom(img, 0, 0, 16, 16, 24, 24, 16, 16).Restore()
				// Unmasked sprite after clipped sprites draws normally.
				d.DrawImageFrom(img, 0, 0, 16, 16, 80, 10, 16, 16)
				// Polygonal batch mask.
				d.Save().BeginPath().MoveTo(10, 10).LineTo(50, 10).LineTo(30, 40).ClosePath().Clip().BeginPath().DrawImageFrom(img, 0, 0, 16, 16, 12, 12, 16, 16).Restore()
				// Elliptical DrawMasked.
				d.Save().BeginPath().Ellipse(50, 50, 20, 10).Clip().BeginPath().DrawImageFrom(img, 0, 0, 16, 16, 42, 42, 16, 16).Restore()
				// Zero Mask draws without Save/Clip/Restore.
				d.DrawImageFrom(img, 0, 0, 16, 16, 0, 80, 16, 16)
			}},
		}}
	})
	sameOps(t, app.Find("masked").Drawing, app.Find("hand").Drawing)
}

func TestSpriteAndFrameMath2D(t *testing.T) {
	coin := sheet.Frames["coin"]
	if got := coin.Rect(); got != (math2d.Rect{X: 16, Y: 0, W: 8, H: 10}) {
		t.Fatalf("Frame.Rect() = %+v", got)
	}
	if got := coin.Offset(); got != math2d.V2(4, 3) {
		t.Fatalf("Frame.Offset() = %v", got)
	}
	if got := coin.Size(); got != math2d.V2(16, 16) {
		t.Fatalf("Frame.Size() = %v", got)
	}

	s := sprite.NewSprite(sheet.Frames["hero"])
	s.X, s.Y = 50, 60
	s.OriginX, s.OriginY = 8, 8
	s.ScaleX, s.ScaleY = 2, 2
	if s.Pos() != math2d.V2(50, 60) || s.Origin() != math2d.V2(8, 8) || s.Scale() != math2d.V2(2, 2) {
		t.Fatalf("Pos/Origin/Scale mismatch: %v %v %v", s.Pos(), s.Origin(), s.Scale())
	}
	// 16×16 hero scaled 2× about center (8, 8) at (50, 60) -> [34, 66) × [44, 76).
	wantBounds := math2d.Rect{X: 34, Y: 44, W: 32, H: 32}
	if got := s.Bounds(); !got.ApproxEqual(wantBounds, 1e-4) {
		t.Fatalf("Bounds() = %+v, want %+v", got, wantBounds)
	}

	// Rotated 90° about center keeps the same 32×32 square bounds.
	s.Rotation = math.Pi / 2
	if got := s.Bounds(); !got.ApproxEqual(wantBounds, 1e-4) {
		t.Fatalf("rotated Bounds() = %+v, want %+v", got, wantBounds)
	}
	// Transform maps untrimmed center (8, 8) to (50, 60).
	if got := s.Transform().TransformPoint(math2d.V2(8, 8)); !got.ApproxEqual(math2d.V2(50, 60), 1e-4) {
		t.Fatalf("Transform(origin) = %v, want (50, 60)", got)
	}

	// Flipped coin keeps its 16×16 box at (200, 0) while mirroring points inside it.
	fc := sprite.NewSprite(coin)
	fc.X, fc.FlipX = 200, true
	if got := fc.Transform().TransformPoint(math2d.V2(4, 3)); !got.ApproxEqual(math2d.V2(212, 3), 1e-4) {
		t.Fatalf("flipped Transform(4, 3) = %v, want (212, 3)", got)
	}
	if got := fc.Bounds(); !got.ApproxEqual(math2d.Rect{X: 200, Y: 0, W: 16, H: 16}, 1e-4) {
		t.Fatalf("flipped Bounds() = %+v", got)
	}

	// Zero sprite has empty bounds.
	if got := (sprite.Sprite{}).Bounds(); !got.Empty() {
		t.Fatalf("zero Sprite.Bounds() = %+v, want empty", got)
	}
}

func TestTintedSpritesTintOnlyTheirOwnPixels(t *testing.T) {
	img := sheet.Image
	red := core.RGB(0xff4020)
	place := func(frame string, edit func(s *sprite.Sprite)) *sprite.Sprite {
		s := sprite.NewSprite(sheet.Frames[frame])
		edit(&s)
		return &s
	}
	spriteMask := sprite.RectMask(core.Bounds{Origin: core.Point{X: 12, Y: 62}, Size: core.Size{Width: 8, Height: 8}})
	batch := &sprite.Batch{Atlas: sheet, Sprites: []*sprite.Sprite{
		// Tinted alone: one tinted draw, no state to save.
		place("hero", func(s *sprite.Sprite) { s.X, s.Y, s.Tint = 10, 10, red }),
		// Turned, faded and blended: the tint rides on the same draw inside Save and Restore.
		place("hero", func(s *sprite.Sprite) {
			s.X, s.Y, s.OriginX, s.OriginY, s.Rotation, s.Alpha, s.Blend, s.Tint = 60, 60, 8, 8, math.Pi/2, 0.5, core.CompositeLighter, core.RGBA(0x00ff80, 0.5)
		}),
		// Trimmed and mirrored.
		place("coin", func(s *sprite.Sprite) { s.X, s.FlipX, s.Tint = 100, true, red }),
		// Opaque white and the zero color leave the picture as it is, so these sprites draw untinted, with the plain one beside them, in one DrawAtlas run.
		place("hero", func(s *sprite.Sprite) { s.X, s.Tint = 120, core.RGB(0xffffff) }),
		place("hero", func(s *sprite.Sprite) { s.X = 140 }),
		// A tint with no alpha draws nothing.
		place("hero", func(s *sprite.Sprite) { s.X, s.Tint = 160, core.RGBA(0xff0000, 0) }),
		// A tint lerped toward transparent black draws nothing until it reaches it, where it is the zero value and draws untinted.
		place("hero", func(s *sprite.Sprite) { s.X, s.Tint = 160, core.RGBA(0x000001, 0) }),
		place("hero", func(s *sprite.Sprite) { s.X, s.Tint = 180, core.RGBA(0x000000, 0) }),
		// Masked: the tinted draw sits inside the mask's Save, clip and Restore.
		place("hero", func(s *sprite.Sprite) { s.X, s.Y, s.Tint, s.Mask = 10, 60, red, &spriteMask }),
	}}
	batchMask := sprite.CircleMask(150, 60, 10)
	maskedBatch := &sprite.Batch{Atlas: sheet, Mask: &batchMask, Sprites: []*sprite.Sprite{
		place("hero", func(s *sprite.Sprite) { s.X, s.Y, s.Tint = 140, 50, red }),
	}}
	backdrop := func(d *core.Drawing) { d.SetFillColor(core.RGB(0x204060)).FillRect(0, 0, 200, 100) }
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{TestID: "batch", Style: core.Style{Width: core.Pt(200), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				backdrop(d)
				batch.Draw(d)
				maskedBatch.Draw(d)
			}},
			core.Canvas{TestID: "hand", Style: core.Style{Width: core.Pt(200), Height: core.Pt(100)}, Draw: func(d *core.Drawing, _ core.Size) {
				backdrop(d)
				d.DrawTintedImageFrom(img, red, 0, 0, 16, 16, 10, 10, 16, 16)
				d.Save().SetComposite(core.CompositeLighter).SetAlpha(0.5).Transform(0, 1, -1, 0, 68, 52).DrawTintedImageFrom(img, core.RGBA(0x00ff80, 0.5), 0, 0, 16, 16, 0, 0, 16, 16).Restore()
				d.Save().Transform(-1, 0, 0, 1, 116, 0).DrawTintedImageFrom(img, red, 16, 0, 8, 10, 4, 3, 8, 10).Restore()
				// The untinted sprites, consecutive and only moved, draw as one atlas run.
				hero := core.Bounds{Size: core.Size{Width: 16, Height: 16}}
				d.DrawAtlas(img, []core.AtlasSprite{
					{Rect: hero, Transform: core.AtlasTransform{A: 1, D: 1, TX: 120}},
					{Rect: hero, Transform: core.AtlasTransform{A: 1, D: 1, TX: 140}},
					{Rect: hero, Transform: core.AtlasTransform{A: 1, D: 1, TX: 180}},
				})
				d.Save().BeginPath().Rect(12, 62, 8, 8).Clip().BeginPath().DrawTintedImageFrom(img, red, 0, 0, 16, 16, 10, 60, 16, 16).Restore()
				d.Save().BeginPath().Arc(150, 60, 10, 0, 2*math.Pi, false).Clip().BeginPath().DrawTintedImageFrom(img, red, 0, 0, 16, 16, 140, 50, 16, 16).Restore()
			}},
		}}
	})
	gotD := app.Find("batch").Drawing
	sameOps(t, gotD, app.Find("hand").Drawing)

	// The tint belongs to the image draw alone: only the blended sprite changes the composite, so nothing recolors the backdrop drawn before the sprites.
	tinted := 0
	for _, op := range gotD.Ops {
		if op.Kind == core.DrawComposite && op.Composite != core.CompositeLighter {
			t.Fatalf("a tinted sprite set composite %v", op.Composite)
		}
		if op.Kind == core.DrawImage && op.Tinted {
			tinted++
		}
	}
	if tinted != 5 {
		t.Fatalf("%d tinted image draws, want 5", tinted)
	}
}
