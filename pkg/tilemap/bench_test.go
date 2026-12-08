package tilemap_test

import (
	"image"
	"image/color"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func buildBenchTilemap1000() *tilemap.Tilemap {
	const size = 1000
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:bench-tiles.png"}, 16, 16, 8, 64)
	m := tilemap.New(size, size, 16, 16, ts)

	ground := make([]uint32, size*size)
	props := make([]uint32, size*size)
	for row := range size {
		rowOff := row * size
		for col := range size {
			gid := uint32((row+col)%8 + 1)
			ground[rowOff+col] = gid
			if (col%17 == 0 && row%17 == 0) || col == 550 {
				props[rowOff+col] = 9
			}
		}
	}
	m.Layers = []tilemap.TileLayer{
		tilemap.NewTileLayer("ground", size, size, ground),
		tilemap.NewTileLayer("props", size, size, props),
	}
	m.SetFlags(9, tilemap.TileSolid)
	m.SetAtlasBatching(true)
	return m
}

func BenchmarkTilemapDrawVisible1000x1000(b *testing.B) {
	m := buildBenchTilemap1000()
	cam := &tilemap.Camera{
		X:      8000,
		Y:      8000,
		Zoom:   1,
		Width:  640,
		Height: 360,
	}
	d := core.Drawing{Ops: make([]core.DrawOp, 0, 2048)}
	m.Draw(&d, cam)

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		d.Ops = d.Ops[:0]
		m.Draw(&d, cam)
	}
	b.StopTimer()
	atlasRuns := 0
	for _, op := range d.Ops {
		if op.Kind == core.DrawAtlas {
			atlasRuns++
		}
	}
	if atlasRuns != 2 || len(d.Ops) != 2 {
		b.Fatalf("got %d ops with %d DrawAtlas runs, want one DrawAtlas per layer", len(d.Ops), atlasRuns)
	}
}

func BenchmarkLoadTiled(b *testing.B) {
	mapData, err := os.ReadFile(filepath.Join("testdata", "sample.tmj"))
	if err != nil {
		b.Fatal(err)
	}
	propsData, err := os.ReadFile(filepath.Join("testdata", "tilesets", "props.tsj"))
	if err != nil {
		b.Fatal(err)
	}
	loader := tilemap.TilesetLoader{
		LoadJSON: func(string) ([]byte, error) {
			return propsData, nil
		},
		LoadImage: func(imagePath string) (core.ImageSource, error) {
			return core.ImageSource{URI: "asset:" + imagePath}, nil
		},
	}

	b.ReportAllocs()
	b.ResetTimer()
	var last *tilemap.Tilemap
	for range b.N {
		m, err := tilemap.LoadTiled(mapData, loader)
		if err != nil {
			b.Fatal(err)
		}
		last = m
	}
	if last == nil || len(last.Layers) == 0 {
		b.Fatal("expected loaded layers")
	}
}

func BenchmarkRaycast(b *testing.B) {
	m := buildBenchTilemap1000()
	from := core.Point{X: 500*16 + 8, Y: 500*16 + 8}
	to := core.Point{X: 560*16 + 8, Y: 525*16 + 8}

	b.ReportAllocs()
	b.ResetTimer()
	var hit tilemap.RaycastHit
	var ok bool
	for range b.N {
		hit, ok = m.Raycast(from, to, tilemap.TileSolid)
	}
	if !ok || hit.Col != 550 {
		b.Fatalf("unexpected raycast hit: ok=%v hit=%+v", ok, hit)
	}
}

// BenchmarkChunkedWalker10000StreamAndDraw steps a walker across 10,000 tiles in +X, -X, +Y, and -Y
// while streaming chunks on demand and culling/drawing each frame, verifying bounded active chunks and smooth frame time.
func BenchmarkChunkedWalker10000StreamAndDraw(b *testing.B) {
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:bench-tiles.png"}, 16, 16, 8, 64)
	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}

	const loadR, unloadR = 2, 3
	maxAllowed := (2*unloadR + 1) * (2*unloadR + 1)
	stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
		Map:          m,
		LayerIndex:   0,
		LoadRadius:   loadR,
		UnloadRadius: unloadR,
		Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
			base := coord.X*31 + coord.Y*17
			for ly := range ch.Size {
				rowOff := ly * ch.Size
				for lx := range ch.Size {
					ch.Tiles[rowOff+lx] = uint32(((base + lx + ly) & 7) + 1)
				}
			}
			return nil
		},
	})
	defer func() { _ = stream.Close() }()

	cam := &tilemap.Camera{Zoom: 1, Width: 320, Height: 180}
	d := core.Drawing{Ops: make([]core.DrawOp, 0, 512)}

	// Pre-build a 4-leg path crossing 10,000 tiles in +X, -X, +Y, -Y (40,000 tiles total).
	const legTiles = 10000
	const strideTiles = 1
	stepsPerLeg := legTiles / strideTiles
	totalSteps := stepsPerLeg * 4
	posAt := func(step int) core.Point {
		idx := step % totalSteps
		leg := idx / stepsPerLeg
		off := core.Points((idx % stepsPerLeg) * strideTiles * 16)
		switch leg {
		case 0:
			return core.Point{X: off, Y: 0}
		case 1:
			return core.Point{X: -off, Y: 0}
		case 2:
			return core.Point{X: 0, Y: off}
		default:
			return core.Point{X: 0, Y: -off}
		}
	}

	// Warm initial neighborhood around origin.
	stream.Update(core.Point{})
	m.Draw(&d, cam)

	maxChunks := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		p := posAt(i)
		stream.Update(p)
		cam.X, cam.Y = float32(p.X), float32(p.Y)
		d.Ops = d.Ops[:0]
		m.Draw(&d, cam)
		if n := m.Layers[0].ChunkCount(); n > maxChunks {
			maxChunks = n
		}
	}
	b.StopTimer()
	if maxChunks > maxAllowed {
		b.Fatalf("loaded chunks %d exceeded bound %d", maxChunks, maxAllowed)
	}
	b.ReportMetric(float64(maxChunks), "max_chunks")
}

// BenchmarkChunkedWalker10000CachedDraw benchmarks per-chunk static caching + culled drawing
// as a walker moves across 10,000 tiles in each direction (+X, -X, +Y, -Y).
func BenchmarkChunkedWalker10000CachedDraw(b *testing.B) {
	sheet := image.NewRGBA(image.Rect(0, 0, 64, 16))
	for i := range 4 {
		c := color.RGBA{R: uint8(40 + i*50), G: uint8(180 - i*30), B: uint8(60 + i*40), A: 255}
		for y := range 16 {
			for x := range 16 {
				sheet.SetRGBA(i*16+x, y, c)
			}
		}
	}
	ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:bench-cached.png", Pixels: sheet}, 16, 16, 4, 4)
	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}

	const loadR, unloadR = 2, 3
	maxAllowed := (2*unloadR + 1) * (2*unloadR + 1)
	stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
		Map:          m,
		LayerIndex:   0,
		LoadRadius:   loadR,
		UnloadRadius: unloadR,
		Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
			base := coord.X*31 + coord.Y*17
			for ly := range ch.Size {
				rowOff := ly * ch.Size
				for lx := range ch.Size {
					ch.Tiles[rowOff+lx] = uint32(((base + lx + ly) & 3) + 1)
				}
			}
			return nil
		},
		OnLoad: func(coord tilemap.ChunkCoord, _ *tilemap.Chunk) {
			_, _ = m.CacheStaticChunk(0, coord, nil)
		},
	})
	defer func() { _ = stream.Close() }()

	cam := &tilemap.Camera{Zoom: 1, Width: 320, Height: 180}
	d := core.Drawing{Ops: make([]core.DrawOp, 0, 32)}

	const stepsPerLeg = 10000
	const totalSteps = stepsPerLeg * 4
	posAt := func(step int) core.Point {
		idx := step % totalSteps
		leg := idx / stepsPerLeg
		off := core.Points((idx % stepsPerLeg) * 16)
		switch leg {
		case 0:
			return core.Point{X: off, Y: 0}
		case 1:
			return core.Point{X: -off, Y: 0}
		case 2:
			return core.Point{X: 0, Y: off}
		default:
			return core.Point{X: 0, Y: -off}
		}
	}

	stream.Update(core.Point{})
	m.Draw(&d, cam)

	maxChunks := 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		p := posAt(i)
		stream.Update(p)
		cam.X, cam.Y = float32(p.X), float32(p.Y)
		d.Ops = d.Ops[:0]
		m.Draw(&d, cam)
		if n := m.Layers[0].ChunkCount(); n > maxChunks {
			maxChunks = n
		}
	}
	b.StopTimer()
	if maxChunks > maxAllowed {
		b.Fatalf("loaded chunks %d exceeded bound %d", maxChunks, maxAllowed)
	}
	b.ReportMetric(float64(maxChunks), "max_chunks")
}

type genericTileImage struct{ image.Image }

func TestCacheStaticLayerFastPathParity(t *testing.T) {
	rgbaSheet := image.NewRGBA(image.Rect(4, 2, 36, 18))
	nrgbaSheet := image.NewNRGBA(image.Rect(4, 2, 36, 18))
	for y := 2; y < 18; y++ {
		for x := 4; x < 36; x++ {
			a := uint8(255)
			if (x+y)%3 == 0 {
				a = 140
			} else if (x+y)%5 == 0 {
				a = 0
			}
			r := uint8((x * 13) & 0xff)
			g := uint8((y * 23) & 0xff)
			b := uint8(((x + y) * 7) & 0xff)
			nrgbaSheet.SetNRGBA(x, y, color.NRGBA{R: r, G: g, B: b, A: a})
			// Set matching premultiplied RGBA from NRGBA.RGBA()
			r16, g16, b16, a16 := nrgbaSheet.At(x, y).RGBA()
			rgbaSheet.SetRGBA(x, y, color.RGBA{R: uint8(r16 >> 8), G: uint8(g16 >> 8), B: uint8(b16 >> 8), A: uint8(a16 >> 8)})
		}
	}

	// Test all 8 flip combinations + alternative tint + non-zero bounds + overlapping tiles.
	allFlips := []uint32{
		0,
		tilemap.FlipHorizontal,
		tilemap.FlipVertical,
		tilemap.FlipDiagonal,
		tilemap.FlipHorizontal | tilemap.FlipVertical,
		tilemap.FlipHorizontal | tilemap.FlipDiagonal,
		tilemap.FlipVertical | tilemap.FlipDiagonal,
		tilemap.FlipHorizontal | tilemap.FlipVertical | tilemap.FlipDiagonal,
	}
	for _, img := range []image.Image{rgbaSheet, nrgbaSheet} {
		build := func(src image.Image) *image.RGBA {
			ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:parity.png"}, 16, 16, 2, 2)
			ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
				0: {1: {Alt: 1, Tint: core.Color(0x80c0ffc0), Tinted: true}},
			}
			data := make([]uint32, len(allFlips)*2)
			for i, fl := range allFlips {
				data[i] = 1 | fl
				data[len(allFlips)+i] = 2 | fl
			}
			m := tilemap.New(len(allFlips), 2, 16, 16, ts)
			m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("g", len(allFlips), 2, data)}
			m.SetTileAlt(0, 1, 0, 1|tilemap.FlipDiagonal, 1)
			m.SetTileAlt(0, 3, 0, 1|tilemap.FlipHorizontal, 1)
			out, _, err := m.CacheStaticLayer(0, map[string]image.Image{"asset:parity.png": src})
			if err != nil {
				t.Fatalf("CacheStaticLayer(%T): %v", src, err)
			}
			return out
		}
		got := build(img)
		want := build(genericTileImage{img})
		if got.Rect != want.Rect || len(got.Pix) != len(want.Pix) {
			t.Fatalf("bounds mismatch for %T", img)
		}
		for i := range got.Pix {
			if got.Pix[i] != want.Pix[i] {
				t.Fatalf("pixel byte %d mismatch for %T: got %d, want %d", i, img, got.Pix[i], want.Pix[i])
			}
		}
	}
}

func BenchmarkCacheStaticLayer(b *testing.B) {
	const size = 64
	rgbaSheet := image.NewRGBA(image.Rect(0, 0, 64, 16))
	nrgbaSheet := image.NewNRGBA(image.Rect(0, 0, 64, 16))
	for i := range 4 {
		c := color.RGBA{R: uint8(40 + i*50), G: uint8(180 - i*30), B: uint8(60 + i*40), A: 255}
		nc := color.NRGBA{R: uint8(40 + i*50), G: uint8(180 - i*30), B: uint8(60 + i*40), A: 200}
		if i == 0 {
			nc.A = 255
		}
		for y := range 16 {
			for x := range 16 {
				rgbaSheet.SetRGBA(i*16+x, y, c)
				nrgbaSheet.SetNRGBA(i*16+x, y, nc)
			}
		}
	}

	makeMap := func(img image.Image, flipped bool) *tilemap.Tilemap {
		ts := tilemap.NewGridTileset(1, core.ImageSource{URI: "asset:cache-bench.png"}, 16, 16, 4, 4)
		data := make([]uint32, size*size)
		for row := range size {
			off := row * size
			for col := range size {
				gid := uint32((row+col)&3 + 1)
				if flipped {
					switch (row + col) & 3 {
					case 1:
						gid |= tilemap.FlipHorizontal
					case 2:
						gid |= tilemap.FlipVertical
					case 3:
						gid |= tilemap.FlipDiagonal | tilemap.FlipHorizontal
					}
				}
				data[off+col] = gid
			}
		}
		m := tilemap.New(size, size, 16, 16, ts)
		m.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("ground", size, size, data)}
		return m
	}

	b.Run("rgba_opaque_64x64", func(b *testing.B) {
		m := makeMap(rgbaSheet, false)
		imgs := map[string]image.Image{"asset:cache-bench.png": rgbaSheet}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := m.CacheStaticLayer(0, imgs); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("nrgba_mixed_64x64", func(b *testing.B) {
		m := makeMap(nrgbaSheet, false)
		imgs := map[string]image.Image{"asset:cache-bench.png": nrgbaSheet}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := m.CacheStaticLayer(0, imgs); err != nil {
				b.Fatal(err)
			}
		}
	})

	b.Run("rgba_flipped_64x64", func(b *testing.B) {
		m := makeMap(rgbaSheet, true)
		imgs := map[string]image.Image{"asset:cache-bench.png": rgbaSheet}
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			if _, _, err := m.CacheStaticLayer(0, imgs); err != nil {
				b.Fatal(err)
			}
		}
	})
}
