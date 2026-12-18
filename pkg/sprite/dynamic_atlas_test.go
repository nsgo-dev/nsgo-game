package sprite_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func makePatternRGBA(w, h, seed int) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	rBase := uint8((seed*53+41)%200 + 40)
	gBase := uint8((seed*97+73)%200 + 40)
	bBase := uint8((seed*151+19)%200 + 40)
	for y := range h {
		for x := range w {
			c := color.RGBA{R: rBase, G: gBase, B: bBase, A: 255}
			if x == 0 || y == 0 || x == w-1 || y == h-1 {
				// Distinct border color so extrusion and edge alignment are visibly verifiable.
				c = color.RGBA{R: 255 - rBase/2, G: gBase / 2, B: 255 - bBase/2, A: 255}
			} else if (x+y+seed)%4 == 0 {
				c = color.RGBA{R: min(rBase+30, 255), G: min(gBase+30, 255), B: min(bBase+30, 255), A: 255}
			}
			img.SetRGBA(x, y, c)
		}
	}
	return img
}

func makeTranslucentNRGBA(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			a := uint8(255)
			if x >= w/2 && y >= h/2 {
				a = 128
			}
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(40 + x*10), G: uint8(180 - y*8), B: 220, A: a})
		}
	}
	return img
}

func encodeTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func TestDynamicAtlasPackRemoveAndReuse(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 128,
			MaxFrame: 64,
			Padding:  1,
			Extrude:  1,
		})

		// Each 16x16 frame occupies (16 + 2*1) = 18px block + 1px padding = 19px stride.
		f0, ok := pages.AddImage("a", makePatternRGBA(16, 16, 0))
		if !ok {
			t.Fatal("failed to add a")
		}
		f1, ok := pages.AddImage("b", makePatternRGBA(16, 16, 1))
		if !ok {
			t.Fatal("failed to add b")
		}
		f2, ok := pages.AddImage("c", makePatternRGBA(16, 16, 2))
		if !ok {
			t.Fatal("failed to add c")
		}

		// Frame coordinates exclude extrusion: first frame starts at (1, 1), second at (20, 1), third at (39, 1).
		if f0.X != 1 || f0.Y != 1 || f0.W != 16 || f0.H != 16 || f0.Width != 16 || f0.Height != 16 {
			t.Fatalf("f0 = %+v, want (1,1,16,16)", f0)
		}
		if f1.X != 20 || f1.Y != 1 {
			t.Fatalf("f1 = (%v,%v), want (20,1)", f1.X, f1.Y)
		}
		if f2.X != 39 || f2.Y != 1 {
			t.Fatalf("f2 = (%v,%v), want (39,1)", f2.X, f2.Y)
		}

		// Remove middle frame "b" and verify the next 16x16 frame reuses its exact rectangle.
		if !pages.Remove("b") {
			t.Fatal("Remove(b) = false, want true")
		}
		if pages.Remove("b") {
			t.Fatal("second Remove(b) = true, want false")
		}
		if _, ok := pages.Frame("b"); ok {
			t.Fatal("Frame(b) still found after Remove")
		}
		if _, ok := pages.Atlas(0).Frames["b"]; ok {
			t.Fatal("Atlas(0).Frames still contains b after Remove")
		}

		fReused, ok := pages.AddImage("b2", makePatternRGBA(16, 16, 3))
		if !ok {
			t.Fatal("failed to add b2")
		}
		if fReused.X != f1.X || fReused.Y != f1.Y {
			t.Fatalf("b2 placed at (%v,%v), want reused slot (%v,%v)", fReused.X, fReused.Y, f1.X, f1.Y)
		}

		// Remove two adjacent frames ("a" and "b2") so their free spans coalesce into width 38,
		// allowing a 34x16 frame (block 36 + pad 1 = 37 <= 38) to reuse the combined span at x=1.
		if !pages.Remove("a") || !pages.Remove("b2") {
			t.Fatal("failed to remove a and b2")
		}
		fWide, ok := pages.AddImage("wide", makePatternRGBA(34, 16, 4))
		if !ok {
			t.Fatal("failed to add wide")
		}
		if fWide.X != 1 || fWide.Y != 1 {
			t.Fatalf("wide placed at (%v,%v), want coalesced span (1,1)", fWide.X, fWide.Y)
		}

		// Vertical empty-shelf merging: fill shelf 0, shelf 1, and shelf 2, remove shelves 0 and 1,
		// then verify a taller frame reuses the merged vertical space at y=1.
		pages2 := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 64,
			MaxFrame: 64,
			Padding:  0,
			Extrude:  0,
		})
		s0, ok := pages2.AddImage("s0", makePatternRGBA(64, 16, 10))
		if !ok || s0.Y != 0 {
			t.Fatalf("s0 = %+v, ok=%v", s0, ok)
		}
		s1, ok := pages2.AddImage("s1", makePatternRGBA(64, 16, 11))
		if !ok || s1.Y != 16 {
			t.Fatalf("s1 = %+v, ok=%v", s1, ok)
		}
		s2, ok := pages2.AddImage("s2", makePatternRGBA(64, 16, 12))
		if !ok || s2.Y != 32 {
			t.Fatalf("s2 = %+v, ok=%v", s2, ok)
		}
		pages2.Remove("s0")
		pages2.Remove("s1")
		tall, ok := pages2.AddImage("tall", makePatternRGBA(64, 32, 13))
		if !ok {
			t.Fatal("failed to pack tall frame into merged empty shelves")
		}
		if tall.X != 0 || tall.Y != 0 || pages2.PageCount() != 1 {
			t.Fatalf("tall = %+v (pages=%d), want (0,0) on 1 page", tall, pages2.PageCount())
		}

		// Removing every frame resets the page completely so a full 64x64 fits on page 0.
		pages2.Remove("tall")
		pages2.Remove("s2")
		full, ok := pages2.AddImage("full", makePatternRGBA(64, 64, 14))
		if !ok || full.X != 0 || full.Y != 0 || pages2.PageCount() != 1 {
			t.Fatalf("full = %+v, ok=%v, pages=%d; want (0,0) on 1 page", full, ok, pages2.PageCount())
		}
		return core.View{}
	})
}

func TestDynamicAtlasReplaceExistingAndRefusals(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 64,
			MaxFrame: 32,
			Padding:  1,
			Extrude:  1,
			MaxPages: 1,
		})

		// Refusals: empty name, nil image, oversized width/height, unknown-size URI, zero ImageSource.
		if _, ok := pages.AddImage("", makePatternRGBA(8, 8, 1)); ok {
			t.Fatal("empty name should be refused")
		}
		if _, ok := pages.AddImage("nil", nil); ok {
			t.Fatal("nil image should be refused")
		}
		if _, ok := pages.AddImage("empty-bounds", image.NewRGBA(image.Rectangle{})); ok {
			t.Fatal("empty image should be refused")
		}
		if _, ok := pages.AddImage("too-wide", makePatternRGBA(33, 16, 1)); ok {
			t.Fatal("image wider than MaxFrame should be refused")
		}
		if _, ok := pages.AddImage("too-tall", makePatternRGBA(16, 33, 1)); ok {
			t.Fatal("image taller than MaxFrame should be refused")
		}
		if _, ok := pages.Add("uri-no-size", core.Src("asset:icon.png")); ok {
			t.Fatal("URI source without Size should be refused")
		}
		if _, ok := pages.Add("zero-src", core.ImageSource{}); ok {
			t.Fatal("zero ImageSource should be refused")
		}
		if pages.PageCount() != 0 {
			t.Fatalf("refused adds allocated %d pages, want 0", pages.PageCount())
		}

		// Valid add + same-size replacement keeps exact rectangle.
		orig, ok := pages.AddImage("potion", makePatternRGBA(32, 32, 1))
		if !ok {
			t.Fatal("failed to add potion")
		}
		replaced, ok := pages.AddImage("potion", makePatternRGBA(32, 32, 2))
		if !ok {
			t.Fatal("failed same-size replacement")
		}
		if !reflect.DeepEqual(replaced, orig) {
			t.Fatalf("same-size replace moved frame from %+v to %+v", orig, replaced)
		}

		// Oversized replacement fails without losing existing frame.
		if _, ok := pages.AddImage("potion", makePatternRGBA(40, 40, 3)); ok {
			t.Fatal("oversized replacement should be refused")
		}
		if got, ok := pages.Frame("potion"); !ok || !reflect.DeepEqual(got, orig) {
			t.Fatalf("failed replacement clobbered potion: got=%+v ok=%v", got, ok)
		}

		// Self-referencing page OffscreenImage is refused.
		if _, ok := pages.Add("self", pages.Atlas(0).Image); ok {
			t.Fatal("adding atlas's own page OffscreenImage should be refused")
		}

		// Fill page 0 up to MaxPages=1; potion uses 35x35 of bin 65x65, leaving 30px to its right and 30px below.
		// Three 27x27 frames (each 30x30 with extrude+padding) fill the remaining three quadrants completely.
		if _, ok := pages.AddImage("b", makePatternRGBA(27, 27, 4)); !ok {
			t.Fatal("expected second frame to fit on page 0")
		}
		if _, ok := pages.AddImage("c", makePatternRGBA(27, 27, 5)); !ok {
			t.Fatal("expected third frame to fit on page 0")
		}
		if _, ok := pages.AddImage("d", makePatternRGBA(27, 27, 6)); !ok {
			t.Fatal("expected fourth frame to fit on page 0")
		}
		if _, ok := pages.AddImage("overflow", makePatternRGBA(27, 27, 7)); ok {
			t.Fatal("expected overflow frame to be refused when MaxPages=1")
		}

		// Replacing an existing frame with a smaller/different size on a full MaxPages=1 page works by freeing its old slot.
		if _, ok := pages.AddImage("potion", makePatternRGBA(24, 24, 8)); !ok {
			t.Fatal("expected different-size replacement on full MaxPages=1 page to reuse freed space")
		}

		// Extrude exceeding PageSize refuses without panicking.
		tiny := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 16,
			MaxFrame: 16,
			Extrude:  8,
		})
		if _, ok := tiny.AddImage("x", makePatternRGBA(1, 1, 0)); ok {
			t.Fatal("frame whose extruded size exceeds PageSize should be refused")
		}

		// Release refuses subsequent adds.
		pages.Release()
		if _, ok := pages.AddImage("after-release", makePatternRGBA(8, 8, 9)); ok {
			t.Fatal("AddImage after Release should be refused")
		}
		return core.View{}
	})
}

func TestDynamicAtlasMultiPageAndSinglePageInvalidation(t *testing.T) {
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 64,
			MaxFrame: 64,
			Padding:  0,
			Extrude:  0,
		})

		// Two 64x32 frames fill page 0 completely; a third overflows onto page 1.
		for i := range 2 {
			if _, ok := pages.AddImage(fmt.Sprintf("p0_%d", i), makePatternRGBA(64, 32, i)); !ok {
				t.Fatalf("failed to add p0_%d", i)
			}
		}
		if pages.PageCount() != 1 {
			t.Fatalf("PageCount = %d, want 1", pages.PageCount())
		}
		// Coalescing: 2 adds before first Atlas(0) record only once (Version == 1).
		v0 := pages.Atlas(0).Image.Version
		if v0 != 1 {
			t.Fatalf("page 0 initial Version = %d, want 1", v0)
		}

		// Adding to page 1 must NOT invalidate page 0.
		if _, ok := pages.AddImage("p1_0", makePatternRGBA(64, 32, 10)); !ok {
			t.Fatal("failed to add p1_0")
		}
		if pages.PageCount() != 2 {
			t.Fatalf("PageCount = %d, want 2", pages.PageCount())
		}
		if pageIdx, ok := pages.PageOf("p1_0"); !ok || pageIdx != 1 {
			t.Fatalf("PageOf(p1_0) = (%d, %v), want (1, true)", pageIdx, ok)
		}
		if _, ok := pages.Frame("p1_0"); !ok {
			t.Fatal("Frame(p1_0) not found across pages")
		}
		if pages.Atlas(-1) != nil || pages.Atlas(2) != nil {
			t.Fatal("out-of-range Atlas index should return nil")
		}

		v1 := pages.Atlas(1).Image.Version
		if v1 != 1 {
			t.Fatalf("page 1 initial Version = %d, want 1", v1)
		}
		if gotV0 := pages.Atlas(0).Image.Version; gotV0 != v0 {
			t.Fatalf("adding to page 1 invalidated page 0: version %d -> %d", v0, gotV0)
		}

		// Adding another frame to page 1 bumps page 1's version only.
		if _, ok := pages.AddImage("p1_1", makePatternRGBA(64, 32, 11)); !ok {
			t.Fatal("failed to add p1_1")
		}
		if gotV1 := pages.Atlas(1).Image.Version; gotV1 != v1+1 {
			t.Fatalf("page 1 Version = %d, want %d", gotV1, v1+1)
		}
		if gotV0 := pages.Atlas(0).Image.Version; gotV0 != v0 {
			t.Fatalf("second add to page 1 invalidated page 0: version %d -> %d", v0, gotV0)
		}

		// Removing from page 0 bumps page 0's version only.
		v1Now := pages.Atlas(1).Image.Version
		if !pages.Remove("p0_0") {
			t.Fatal("Remove(p0_0) = false")
		}
		if gotV0 := pages.Atlas(0).Image.Version; gotV0 != v0+1 {
			t.Fatalf("page 0 Version = %d, want %d", gotV0, v0+1)
		}
		if gotV1 := pages.Atlas(1).Image.Version; gotV1 != v1Now {
			t.Fatalf("removing from page 0 invalidated page 1: version %d -> %d", v1Now, gotV1)
		}
		return core.View{}
	})
}

func TestDynamicAtlasDeterministicPlacement(t *testing.T) {
	run := func(cx *core.Scope) (map[string]sprite.Frame, map[string]int) {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 128,
			MaxFrame: 64,
			Padding:  1,
			Extrude:  1,
		})
		sizes := [][2]int{{16, 16}, {24, 16}, {32, 32}, {12, 12}, {20, 28}, {48, 24}, {16, 16}, {24, 24}}
		for i, sz := range sizes {
			pages.AddImage(fmt.Sprintf("item_%d", i), makePatternRGBA(sz[0], sz[1], i))
		}
		pages.Remove("item_1")
		pages.Remove("item_4")
		pages.AddImage("reused_a", makePatternRGBA(20, 16, 100))
		pages.AddImage("reused_b", makePatternRGBA(18, 24, 101))

		frames := make(map[string]sprite.Frame)
		pageMap := make(map[string]int)
		for _, name := range []string{"item_0", "item_2", "item_3", "item_5", "item_6", "item_7", "reused_a", "reused_b"} {
			f, ok := pages.Frame(name)
			if !ok {
				t.Fatalf("missing frame %q", name)
			}
			p, _ := pages.PageOf(name)
			frames[name] = f
			pageMap[name] = p
		}
		return frames, pageMap
	}

	var fA, fB map[string]sprite.Frame
	var pA, pB map[string]int
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		fA, pA = run(cx)
		fB, pB = run(cx)
		return core.View{}
	})
	for name, wantF := range fA {
		if !reflect.DeepEqual(fB[name], wantF) || pB[name] != pA[name] {
			t.Fatalf("non-deterministic placement for %q: run A=(page %d, %+v), run B=(page %d, %+v)",
				name, pA[name], wantF, pB[name], fB[name])
		}
	}
}

func TestDynamicAtlasFiftyIconsDrawInOneDrawAtlas(t *testing.T) {
	const (
		iconCount = 50
		iconSize  = 24
		cols      = 10
		rows      = 5
		canvasW   = cols * iconSize
		canvasH   = rows * iconSize
	)

	icons := make([]*image.RGBA, iconCount)
	for i := range iconCount {
		icons[i] = makePatternRGBA(iconSize, iconSize, i+1)
	}

	var counter sprite.DrawCounter
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 1024,
			MaxFrame: 256,
			Padding:  1,
			Extrude:  1,
		})
		sprites := make([]*sprite.Sprite, iconCount)
		for i, img := range icons {
			f, ok := pages.AddImage(fmt.Sprintf("icon_%02d", i), img)
			if !ok {
				t.Fatalf("failed to pack icon_%02d", i)
			}
			s := sprite.NewSprite(f)
			s.X = float32((i % cols) * iconSize)
			s.Y = float32((i / cols) * iconSize)
			sprites[i] = &s
		}
		if pages.PageCount() != 1 {
			t.Fatalf("50 icons used %d pages, want 1", pages.PageCount())
		}
		batch := &sprite.Batch{
			Stats:   &counter,
			Atlas:   pages.Atlas(0),
			Sprites: sprites,
		}
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "packed",
				Style:  core.Style{Width: core.Pt(canvasW), Height: core.Pt(canvasH)},
				Draw: func(d *core.Drawing, _ core.Size) {
					counter.Reset()
					batch.Draw(d)
				},
			},
			core.Canvas{
				TestID: "loose",
				Style:  core.Style{Width: core.Pt(canvasW), Height: core.Pt(canvasH)},
				Draw: func(d *core.Drawing, _ core.Size) {
					for i, img := range icons {
						src := core.ImageSource{Pixels: img, Version: uint64(i + 1)}
						d.DrawImage(src, float32((i%cols)*iconSize), float32((i/cols)*iconSize))
					}
				},
			},
		}}
	})

	packedD := app.Find("packed").Drawing
	looseD := app.Find("loose").Drawing

	atlasOps := 0
	atlasSprites := 0
	imageOps := 0
	for i := range packedD.Ops {
		op := &packedD.Ops[i]
		switch op.Kind {
		case core.DrawAtlas:
			atlasOps++
			atlasSprites += len(packedD.AtlasSprites(op))
		case core.DrawImage:
			imageOps++
		}
	}
	if atlasOps != 1 || atlasSprites != iconCount || imageOps != 0 {
		t.Fatalf("packed drawing has %d DrawAtlas ops (%d sprites) and %d DrawImage ops, want 1 DrawAtlas (%d sprites) and 0 DrawImage",
			atlasOps, atlasSprites, imageOps, iconCount)
	}
	_ = counter

	got := gametest.RenderOps(canvasW, canvasH, packedD)
	want := gametest.RenderOps(canvasW, canvasH, looseD)
	if _, mismatched := gametest.DiffImage(got, want); mismatched != 0 {
		t.Fatalf("50 packed icons differed from 50 loose images by %d pixels", mismatched)
	}
}

func TestDynamicAtlasDrawsSamePixelsAndGolden(t *testing.T) {
	const (
		canvasW = 96
		canvasH = 64
	)

	imgRGBA := makePatternRGBA(20, 20, 7)
	imgNRGBA := makeTranslucentNRGBA(24, 18)
	srcPixels := makePatternRGBA(18, 22, 19)
	srcPixelsCopy := image.NewRGBA(srcPixels.Bounds())
	copy(srcPixelsCopy.Pix, srcPixels.Pix)
	imgPNGOrig := makePatternRGBA(22, 16, 31)
	pngData := encodeTestPNG(t, imgPNGOrig)

	var pageImg core.ImageSource
	var frames [4]sprite.Frame

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 128,
			MaxFrame: 64,
			Padding:  1,
			Extrude:  1,
		})

		var ok bool
		if frames[0], ok = pages.AddImage("rgba", imgRGBA); !ok {
			t.Fatal("failed to add rgba")
		}
		if frames[1], ok = pages.AddImage("nrgba", imgNRGBA); !ok {
			t.Fatal("failed to add nrgba")
		}
		if frames[2], ok = pages.Add("pixels", core.ImageSource{Pixels: srcPixels, Version: 1}); !ok {
			t.Fatal("failed to add pixels")
		}
		// Mutate caller's pixel buffer after Add to prove DynamicAtlas snapshotted it.
		for i := range srcPixels.Pix {
			srcPixels.Pix[i] = 0
		}
		if frames[3], ok = pages.Add("png", core.ImageSource{Data: pngData}); !ok {
			t.Fatal("failed to add png data")
		}

		// Keep batch referencing page 0 without re-fetching Atlas(0) after mutations.
		atlas := pages.Atlas(0)
		pageImg = atlas.Image

		s0 := sprite.NewSprite(frames[0])
		s0.X, s0.Y = 4, 4
		s1 := sprite.NewSprite(frames[1])
		s1.X, s1.Y = 30, 4
		s2 := sprite.NewSprite(frames[2])
		s2.X, s2.Y = 60, 4
		s3 := sprite.NewSprite(frames[3])
		s3.X, s3.Y = 4, 34

		batch := &sprite.Batch{
			Atlas:   atlas,
			Sprites: []*sprite.Sprite{&s0, &s1, &s2, &s3},
		}

		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "packed",
				Style:  core.Style{Width: core.Pt(canvasW), Height: core.Pt(canvasH)},
				Draw: func(d *core.Drawing, _ core.Size) {
					batch.Draw(d)
				},
			},
			core.Canvas{
				TestID: "loose",
				Style:  core.Style{Width: core.Pt(canvasW), Height: core.Pt(canvasH)},
				Draw: func(d *core.Drawing, _ core.Size) {
					d.DrawImage(core.ImageSource{Pixels: imgRGBA, Version: 1}, 4, 4)
					d.DrawImage(core.ImageSource{Data: encodeTestPNG(t, imgNRGBA)}, 30, 4)
					d.DrawImage(core.ImageSource{Pixels: srcPixelsCopy, Version: 2}, 60, 4)
					d.DrawImage(core.ImageSource{Data: pngData}, 4, 34)
				},
			},
		}}
	})

	bg := color.RGBA{R: 24, G: 28, B: 36, A: 255}
	got := gametest.RenderOps(canvasW, canvasH, app.Find("packed").Drawing, gametest.RenderOptions{Background: bg})
	want := gametest.RenderOps(canvasW, canvasH, app.Find("loose").Drawing, gametest.RenderOptions{Background: bg})
	if _, mismatched := gametest.DiffImage(got, want); mismatched != 0 {
		t.Fatalf("packed frames differed from source images by %d pixels", mismatched)
	}
	gametest.AssertGolden(t, "dynamic_atlas_frames", got)

	// Verify extrusion border and transparent padding directly on the rendered offscreen page.
	pageDraw := &core.Drawing{}
	pageDraw.DrawImage(pageImg, 0, 0)
	renderedPage := gametest.RenderOps(128, 128, pageDraw)

	// Frame 0 sits at (1, 1) with 1px extrusion at (0, 0)..(21, 21) and 1px transparent padding at x=22.
	f0 := frames[0]
	fx, fy := int(f0.X), int(f0.Y)
	fw, fh := int(f0.W), int(f0.H)
	wantTL := renderedPage.RGBAAt(fx, fy)
	if gotTL := renderedPage.RGBAAt(fx-1, fy-1); gotTL != wantTL {
		t.Fatalf("top-left extruded corner = %v, want %v", gotTL, wantTL)
	}
	if gotTop := renderedPage.RGBAAt(fx+fw/2, fy-1); gotTop != renderedPage.RGBAAt(fx+fw/2, fy) {
		t.Fatalf("top extruded edge = %v, want %v", gotTop, renderedPage.RGBAAt(fx+fw/2, fy))
	}
	if gotBR := renderedPage.RGBAAt(fx+fw, fy+fh); gotBR != renderedPage.RGBAAt(fx+fw-1, fy+fh-1) {
		t.Fatalf("bottom-right extruded corner = %v, want %v", gotBR, renderedPage.RGBAAt(fx+fw-1, fy+fh-1))
	}
	if padPix := renderedPage.RGBAAt(fx+fw+1, fy+fh/2); padPix.A != 0 {
		t.Fatalf("padding pixel between frames has alpha %d, want 0", padPix.A)
	}
}

type recordingMemoryReporter struct {
	pages map[string]int64
}

func (r *recordingMemoryReporter) TrackAtlasPage(group, name string, bytes int64) {
	if r.pages == nil {
		r.pages = make(map[string]int64)
	}
	r.pages[group+"/"+name] = bytes
}

func (r *recordingMemoryReporter) UntrackAtlasPage(group, name string) {
	delete(r.pages, group+"/"+name)
}

func TestDynamicAtlasClearReleaseAndScopeDispose(t *testing.T) {
	const pageSize = 64
	const pageBytes = int64(pageSize * pageSize * 4)

	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		rec := &recordingMemoryReporter{}
		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize:    pageSize,
			MaxFrame:    pageSize,
			Memory:      rec,
			MemoryGroup: "icons",
		})
		if pages.MemoryBytes() != 0 || len(rec.pages) != 0 {
			t.Fatalf("initial state: bytes=%d tracked=%d, want 0", pages.MemoryBytes(), len(rec.pages))
		}
		if _, ok := pages.AddImage("a", makePatternRGBA(64, 64, 1)); !ok {
			t.Fatal("failed to add a")
		}
		if _, ok := pages.AddImage("b", makePatternRGBA(64, 64, 2)); !ok {
			t.Fatal("failed to add b")
		}
		if pages.PageCount() != 2 || pages.MemoryBytes() != 2*pageBytes || len(rec.pages) != 2 {
			t.Fatalf("after 2 pages: count=%d bytes=%d tracked=%d", pages.PageCount(), pages.MemoryBytes(), len(rec.pages))
		}

		// Clear empties frames but keeps pages allocated and reusable.
		pages.Clear()
		if pages.Len() != 0 || pages.PageCount() != 2 || len(rec.pages) != 2 {
			t.Fatalf("after Clear: len=%d pages=%d tracked=%d", pages.Len(), pages.PageCount(), len(rec.pages))
		}
		if _, ok := pages.AddImage("c", makePatternRGBA(64, 64, 3)); !ok {
			t.Fatal("failed to add after Clear")
		}
		if pages.PageCount() != 2 || pages.Len() != 1 {
			t.Fatalf("after re-add: pages=%d len=%d", pages.PageCount(), pages.Len())
		}

		// Explicit Release untracks all pages and is idempotent.
		pages.Release()
		pages.Release()
		if pages.PageCount() != 0 || pages.MemoryBytes() != 0 || len(rec.pages) != 0 {
			t.Fatalf("after Release: pages=%d bytes=%d tracked=%d", pages.PageCount(), pages.MemoryBytes(), len(rec.pages))
		}

		// Child scope disposal automatically releases and untracks all pages.
		subRec := &recordingMemoryReporter{}
		child := cx.Child()
		da := sprite.NewDynamicAtlas(child, sprite.DynamicAtlasOptions{
			PageSize:    32,
			MaxFrame:    32,
			Memory:      subRec,
			MemoryGroup: "scoped",
		})
		da.AddImage("k", makePatternRGBA(16, 16, 1))
		if len(subRec.pages) != 1 {
			t.Fatalf("scoped tracked = %d, want 1", len(subRec.pages))
		}
		child.Dispose()
		if len(subRec.pages) != 0 || da.PageCount() != 0 {
			t.Fatalf("after child.Dispose(): tracked=%d pages=%d, want 0", len(subRec.pages), da.PageCount())
		}
		return core.View{}
	})
}

func TestDynamicAtlasEdgeCasesAndOverflowSafety(t *testing.T) {
	// Nil receiver must be safe on every method.
	var nilAtlas *sprite.DynamicAtlas
	if _, ok := nilAtlas.Add("a", core.ImageSource{}); ok {
		t.Fatal("nil Add = true, want false")
	}
	if _, ok := nilAtlas.AddImage("a", makePatternRGBA(8, 8, 1)); ok {
		t.Fatal("nil AddImage = true, want false")
	}
	if nilAtlas.Remove("a") {
		t.Fatal("nil Remove = true, want false")
	}
	if _, ok := nilAtlas.Frame("a"); ok {
		t.Fatal("nil Frame = true, want false")
	}
	if p, ok := nilAtlas.PageOf("a"); ok || p != -1 {
		t.Fatalf("nil PageOf = (%d, %v), want (-1, false)", p, ok)
	}
	if nilAtlas.Atlas(0) != nil || nilAtlas.PageCount() != 0 || nilAtlas.Len() != 0 || nilAtlas.MemoryBytes() != 0 {
		t.Fatal("nil inspection methods returned non-zero values")
	}
	nilAtlas.Clear()
	nilAtlas.Release()

	// Huge Extrude / Padding must never overflow int arithmetic.
	hugeExtrude := sprite.NewDynamicAtlas(nil, sprite.DynamicAtlasOptions{
		PageSize: 64,
		MaxFrame: 64,
		Extrude:  math.MaxInt/2 + 1,
	})
	if _, ok := hugeExtrude.AddImage("x", makePatternRGBA(8, 8, 1)); ok {
		t.Fatal("expected huge Extrude to refuse cleanly without overflow")
	}
	hugePadding := sprite.NewDynamicAtlas(nil, sprite.DynamicAtlasOptions{
		PageSize: 64,
		MaxFrame: 64,
		Padding:  math.MaxInt,
	})
	if _, ok := hugePadding.AddImage("x", makePatternRGBA(8, 8, 1)); ok {
		t.Fatal("expected huge Padding to refuse cleanly without overflow")
	}

	// Non-finite, negative, underflowing, and float32-overflowing scales fall back cleanly to 1.
	for _, sc := range []float64{-2, 0, math.NaN(), math.Inf(1), math.Inf(-1), 1e40, 1e-50} {
		rec := &recordingMemoryReporter{}
		da := sprite.NewDynamicAtlas(nil, sprite.DynamicAtlasOptions{
			PageSize: 32,
			MaxFrame: 32,
			Scale:    sc,
			Memory:   rec,
		})
		if _, ok := da.AddImage("k", makePatternRGBA(16, 16, 1)); !ok {
			t.Fatalf("Scale=%v: AddImage failed", sc)
		}
		wantBytes := int64(32 * 32 * 4)
		if da.MemoryBytes() != wantBytes {
			t.Fatalf("Scale=%v: MemoryBytes = %d, want %d", sc, da.MemoryBytes(), wantBytes)
		}
	}

	// Scale == 2 tracks 2x backing bytes accurately.
	rec2x := &recordingMemoryReporter{}
	da2x := sprite.NewDynamicAtlas(nil, sprite.DynamicAtlasOptions{
		PageSize: 32,
		MaxFrame: 32,
		Scale:    2,
		Memory:   rec2x,
	})
	if _, ok := da2x.AddImage("k", makePatternRGBA(16, 16, 1)); !ok {
		t.Fatal("Scale=2 AddImage failed")
	}
	if want := int64(64 * 64 * 4); da2x.MemoryBytes() != want {
		t.Fatalf("Scale=2 MemoryBytes = %d, want %d", da2x.MemoryBytes(), want)
	}

	// Non-finite ImageSource.Size values are refused cleanly.
	da := sprite.NewDynamicAtlas(nil, sprite.DynamicAtlasOptions{PageSize: 64, MaxFrame: 64})
	for _, sz := range []core.Size{
		{Width: core.Points(math.NaN()), Height: 16},
		{Width: 16, Height: core.Points(math.Inf(1))},
		{Width: core.Points(math.Inf(1)), Height: core.Points(math.Inf(1))},
	} {
		if _, ok := da.Add("bad-uri", core.ImageSource{URI: "asset:x.png", Size: sz}); ok {
			t.Fatalf("Add with non-finite URI size %+v = true, want false", sz)
		}
		if _, ok := da.Add("bad-px", core.ImageSource{Pixels: makePatternRGBA(8, 8, 1), Size: sz}); ok {
			t.Fatalf("Add with non-finite Pixels size %+v = true, want false", sz)
		}
	}

	// Replacing a full-page entry with a different size (MaxPages==0) reuses page 0 without allocating page 1.
	reuse := sprite.NewDynamicAtlas(nil, sprite.DynamicAtlasOptions{PageSize: 64, MaxFrame: 64})
	if _, ok := reuse.AddImage("hero", makePatternRGBA(64, 64, 1)); !ok {
		t.Fatal("initial AddImage(hero) failed")
	}
	if _, ok := reuse.AddImage("hero", makePatternRGBA(48, 48, 2)); !ok {
		t.Fatal("replacement AddImage(hero) failed")
	}
	if reuse.PageCount() != 1 || reuse.Len() != 1 {
		t.Fatalf("after full-page replacement: pages=%d len=%d, want 1 and 1", reuse.PageCount(), reuse.Len())
	}

	// Non-zero image.Bounds().Min with Extrude > 1 copies pixels and extrudes all 4 edges + 4 corners accurately.
	nsgotest.Start(t, func(cx *core.Scope) core.Node {
		sub := image.NewRGBA(image.Rect(10, 20, 14, 24))
		tl := color.RGBA{R: 255, G: 0, B: 0, A: 255}
		tr := color.RGBA{R: 0, G: 255, B: 0, A: 255}
		bl := color.RGBA{R: 0, G: 0, B: 255, A: 255}
		br := color.RGBA{R: 255, G: 255, B: 0, A: 255}
		for y := 20; y < 24; y++ {
			for x := 10; x < 14; x++ {
				sub.SetRGBA(x, y, color.RGBA{R: 120, G: 120, B: 120, A: 255})
			}
		}
		sub.SetRGBA(10, 20, tl)
		sub.SetRGBA(13, 20, tr)
		sub.SetRGBA(10, 23, bl)
		sub.SetRGBA(13, 23, br)

		pages := sprite.NewDynamicAtlas(cx, sprite.DynamicAtlasOptions{
			PageSize: 32,
			MaxFrame: 32,
			Extrude:  2,
		})
		f, ok := pages.AddImage("sub", sub)
		if !ok {
			t.Fatal("AddImage(sub) failed")
		}
		if f.X != 2 || f.Y != 2 || f.W != 4 || f.H != 4 {
			t.Fatalf("sub frame = %+v, want (2,2,4,4)", f)
		}
		pageDraw := &core.Drawing{}
		pageDraw.DrawImage(pages.Atlas(0).Image, 0, 0)
		img := gametest.RenderOps(32, 32, pageDraw)
		if got := img.RGBAAt(0, 0); got != tl {
			t.Fatalf("TL extrude(2) = %v, want %v", got, tl)
		}
		if got := img.RGBAAt(7, 0); got != tr {
			t.Fatalf("TR extrude(2) = %v, want %v", got, tr)
		}
		if got := img.RGBAAt(0, 7); got != bl {
			t.Fatalf("BL extrude(2) = %v, want %v", got, bl)
		}
		if got := img.RGBAAt(7, 7); got != br {
			t.Fatalf("BR extrude(2) = %v, want %v", got, br)
		}
		return core.View{}
	})
}
