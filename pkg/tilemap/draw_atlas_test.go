package tilemap_test

import (
	"image"
	"image/color"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func requireAtlasRun(t *testing.T, op core.DrawOp, want int) {
	t.Helper()
	if op.Kind != core.DrawAtlas {
		t.Fatalf("op = %+v, want DrawAtlas with %d tiles", op, want)
	}
}

func TestDrawLayerBatchesVisiblePlainTiles(t *testing.T) {
	const size = 100
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:tiles.png"}, 16, 16, 8, 64)
	data := make([]uint32, size*size)
	for i := range data {
		data[i] = uint32(i%8 + 1)
	}
	m := tilemap.New(size, size, 16, 16, ts)
	m.SetAtlasBatching(true)
	m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("ground", size, size, data)}
	cam := &tilemap.Camera{X: 240, Y: 320, Zoom: 1, Width: 480, Height: 640}
	d := core.Drawing{Ops: make([]core.DrawOp, 0, 1)}
	m.DrawLayer(&d, &m.Layers[0], cam)
	if len(d.Ops) != 1 {
		t.Fatalf("DrawLayer emitted %d ops, want one DrawAtlas: %+v", len(d.Ops), d.Ops)
	}
	requireAtlasRun(t, d.Ops[0], 30*40)

	// Tilemap reuses its run buffers. The remaining allocations are NSGo's three copies for the DrawAtlas op.
	allocs := testing.AllocsPerRun(20, func() {
		d.Ops = d.Ops[:0]
		m.DrawLayer(&d, &m.Layers[0], cam)
	})
	if !(allocs <= 3) {
		t.Fatalf("steady-state DrawLayer allocated %v times, want only NSGo's 3 DrawAtlas allocations", allocs)
	}
}

func TestDrawLayerAtlasRunsFlushAtFlipsAndImageChanges(t *testing.T) {
	first := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:first.png"}, 16, 16, 4, 4)
	second := tilemap.NewGridTileset(9, core.ImageSource{URI: "asset:second.png"}, 16, 16, 4, 4)
	m := tilemap.New(7, 1, 16, 16, first, second)
	m.SetAtlasBatching(true)
	m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("mixed", 7, 1, []uint32{
		1, 2, tilemap.FlipHorizontal | 1, 3, 9, 10, 4,
	})}
	var got core.Drawing
	m.DrawLayer(&got, &m.Layers[0], nil)

	if len(got.Ops) != 8 {
		t.Fatalf("got %d ops, want 8: %+v", len(got.Ops), got.Ops)
	}
	requireAtlasRun(t, got.Ops[0], 2)
	for i, kind := range []core.DrawKind{core.DrawSave, core.DrawTransform, core.DrawImage, core.DrawRestore} {
		if got.Ops[i+1].Kind != kind {
			t.Fatalf("flipped tile op %d kind = %v, want %v", i+1, got.Ops[i+1].Kind, kind)
		}
	}
	if got.Ops[5].Kind != core.DrawImage {
		t.Fatalf("single plain tile kind = %v, want DrawImage", got.Ops[5].Kind)
	}
	requireAtlasRun(t, got.Ops[6], 2)
	if got.Image(&got.Ops[6]) == nil || got.Image(&got.Ops[6]).URI != "asset:second.png" {
		t.Fatalf("second image run = %+v, want asset:second.png", got.Ops[6])
	}
	if got.Ops[7].Kind != core.DrawImage {
		t.Fatalf("final op = %+v, want a single DrawImage", got.Ops[7])
	}

	var want core.Drawing
	want.DrawImageFrom(first.Image, 0, 0, 16, 16, 0, 0, 16, 16)
	want.DrawImageFrom(first.Image, 16, 0, 16, 16, 16, 0, 16, 16)
	want.Save().Transform(-1, 0, 0, 1, 48, 0).DrawImageFrom(first.Image, 0, 0, 16, 16, 0, 0, 16, 16).Restore()
	want.DrawImageFrom(first.Image, 32, 0, 16, 16, 48, 0, 16, 16)
	want.DrawImageFrom(second.Image, 0, 0, 16, 16, 64, 0, 16, 16)
	want.DrawImageFrom(second.Image, 16, 0, 16, 16, 80, 0, 16, 16)
	want.DrawImageFrom(first.Image, 48, 0, 16, 16, 96, 0, 16, 16)
	gametest.AssertSameImages(t, &got, &want)
}

func TestDrawLayerAtlasPreservesAnimatedOpacityAndTint(t *testing.T) {
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:animated.png"}, 16, 16, 4, 4)
	ts.Animations = map[uint32]*tilemap.TileAnimation{
		0: {Frames: []tilemap.TileAnimFrame{{TileID: 0, Duration: time.Second}, {TileID: 2, Duration: time.Second}}},
	}
	m := tilemap.New(4, 1, 16, 16, ts)
	m.SetAtlasBatching(true)
	animated := tilemap.NewTileLayer("animated", 4, 1, []uint32{1, 1, 2, 2})
	animated.Opacity = 0.5
	m.Layers = []tilemap.TileLayer{animated}
	m.Update(time.Second)
	var got core.Drawing
	m.DrawLayer(&got, &m.Layers[0], nil)
	if len(got.Ops) != 4 || got.Ops[0].Kind != core.DrawSave || got.Ops[1].Kind != core.DrawAlpha || got.Ops[3].Kind != core.DrawRestore {
		t.Fatalf("opacity ops = %+v, want Save Alpha DrawAtlas Restore", got.Ops)
	}
	requireAtlasRun(t, got.Ops[2], 4)

	var want core.Drawing
	want.Save().SetAlpha(0.5)
	for col, localID := range []uint32{2, 2, 1, 1} {
		want.DrawImageFrom(ts.Image, float32(localID*16), 0, 16, 16, float32(col*16), 0, 16, 16)
	}
	want.Restore()
	gametest.AssertSameImages(t, &got, &want)

	m.Layers[0].TintColor = core.RGB(0x80ff80)
	m.Layers[0].Tinted = true
	got.Ops = nil
	m.DrawLayer(&got, &m.Layers[0], nil)
	for _, op := range got.Ops {
		if op.Kind == core.DrawAtlas {
			t.Fatalf("tinted layer joined a DrawAtlas: %+v", got.Ops)
		}
	}
	want.Ops = nil
	want.Save().SetAlpha(0.5)
	for col, localID := range []uint32{2, 2, 1, 1} {
		want.DrawTintedImageFrom(ts.Image, m.Layers[0].TintColor, float32(localID*16), 0, 16, 16, float32(col*16), 0, 16, 16)
	}
	want.Restore()
	gametest.AssertSameImages(t, &got, &want)
}

func TestDrawLayerAtlasDenseChunkedAndProjected(t *testing.T) {
	for _, tc := range []struct {
		name        string
		chunked     bool
		orientation tilemap.Orientation
	}{
		{name: "dense_orthogonal"},
		{name: "chunked_orthogonal", chunked: true},
		{name: "dense_isometric", orientation: tilemap.OrientationIsometric},
		{name: "chunked_isometric", chunked: true, orientation: tilemap.OrientationIsometric},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:tiles.png"}, 16, 16, 4, 4)
			m := tilemap.New(4, 4, 16, 16, ts)
			m.SetAtlasBatching(true)
			m.Orientation = tc.orientation
			if tc.chunked {
				m = tilemap.NewInfinite(16, 16, ts)
				m.SetAtlasBatching(true)
				m.Orientation = tc.orientation
				m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 4)}
				for row := range 4 {
					for col := range 4 {
						m.SetTile(0, col, row, uint32((row+col)%4+1))
					}
				}
			} else {
				data := make([]uint32, 16)
				for i := range data {
					data[i] = uint32(i%4 + 1)
				}
				m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("world", 4, 4, data)}
			}
			var d core.Drawing
			m.DrawLayer(&d, &m.Layers[0], nil)
			if len(d.Ops) != 1 {
				t.Fatalf("got %d ops, want one DrawAtlas: %+v", len(d.Ops), d.Ops)
			}
			requireAtlasRun(t, d.Ops[0], 16)
		})
	}
}

func TestProjectedCollectionTilesetUsesTileImageWithoutBatching(t *testing.T) {
	tile := core.ImageSource{URI: "asset:collection-tile.png"}
	ts := &tilemap.Tileset{
		FirstGID: 1,
		TileImages: map[uint32]tilemap.TileImage{
			0: {Image: tile, Width: 16, Height: 16},
		},
	}
	m := tilemap.New(1, 1, 16, 16, ts)
	m.Orientation = tilemap.OrientationIsometric
	m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("world", 1, 1, []uint32{1})}

	var d core.Drawing
	m.DrawLayer(&d, &m.Layers[0], nil)
	if len(d.Ops) != 1 || d.Ops[0].Kind != core.DrawImage {
		t.Fatalf("projected collection tile ops = %+v, want one DrawImage", d.Ops)
	}
	if got := d.Image(&d.Ops[0]); got == nil || got.URI != tile.URI {
		t.Fatalf("projected collection tile image = %+v, want %q", got, tile.URI)
	}
	m.SetAtlasBatching(true)
	d.Ops = nil
	m.DrawLayer(&d, &m.Layers[0], nil)
	if len(d.Ops) != 1 || d.Ops[0].Kind != core.DrawImage {
		t.Fatalf("projected collection batched ops = %+v, want one DrawImage for a single tile", d.Ops)
	}
	if got := d.Image(&d.Ops[0]); got == nil || got.URI != tile.URI {
		t.Fatalf("projected collection batched image = %+v, want %q", got, tile.URI)
	}
}

func TestDrawLayerAtlasGoldenMatchesSeparateDraws(t *testing.T) {
	sheet := image.NewRGBA(image.Rect(0, 0, 32, 16))
	for y := range 16 {
		for x := range 16 {
			sheet.SetRGBA(x, y, color.RGBA{R: uint8(20 + x*10), G: uint8(30 + y*10), B: uint8(x * y), A: 255})
			sheet.SetRGBA(16+x, y, color.RGBA{R: uint8(240 - x*8), G: uint8(x * y), B: uint8(220 - y*8), A: 255})
		}
	}
	src := core.ImageSource{URI: "asset:atlas-golden.png", Pixels: sheet, Version: 1}
	ts := tilemap.NewGridTileset(1, src, 16, 16, 2, 2)
	m := tilemap.New(4, 2, 16, 16, ts)
	layer := tilemap.NewTileLayer("mixed", 4, 2, []uint32{
		1, 1, tilemap.FlipHorizontal | 1, 2,
		tilemap.FlipVertical | 2, 1, 2, 2,
	})
	layer.Opacity = 0.75
	m.Layers = []tilemap.TileLayer{layer}
	var got core.Drawing
	m.DrawLayer(&got, &m.Layers[0], nil)

	var want core.Drawing
	want.Save().SetAlpha(layer.Opacity)
	for row := range 2 {
		for col := range 4 {
			gid := layer.Data[row*4+col]
			localID := (gid & tilemap.TileIDMask) - 1
			sx := float32(localID * 16)
			dx, dy := float32(col*16), float32(row*16)
			switch flags := gid & tilemap.FlipMask; flags {
			case 0:
				want.DrawImageFrom(src, sx, 0, 16, 16, dx, dy, 16, 16)
			case tilemap.FlipHorizontal:
				want.Save().Transform(-1, 0, 0, 1, dx+16, dy).DrawImageFrom(src, sx, 0, 16, 16, 0, 0, 16, 16).Restore()
			case tilemap.FlipVertical:
				want.Save().Transform(1, 0, 0, -1, dx, dy+16).DrawImageFrom(src, sx, 0, 16, 16, 0, 0, 16, 16).Restore()
			}
		}
	}
	want.Restore()
	gametest.AssertSameImages(t, &got, &want)
	gotImage := gametest.RenderOps(64, 32, &got, gametest.RenderOptions{})
	wantImage := gametest.RenderOps(64, 32, &want, gametest.RenderOptions{})
	if _, mismatched := gametest.DiffImage(gotImage, wantImage); mismatched != 0 {
		t.Fatalf("DrawAtlas rendering differs from separate tile draws in %d pixels", mismatched)
	}
}
