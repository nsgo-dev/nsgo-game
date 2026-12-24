package tilemap_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func makeChunkTestSheet() (*image.RGBA, *tilemap.Tileset, map[string]image.Image) {
	sheet := image.NewRGBA(image.Rect(0, 0, 64, 16))
	colors := []color.RGBA{
		{R: 220, G: 50, B: 50, A: 255},
		{R: 50, G: 200, B: 60, A: 255},
		{R: 60, G: 110, B: 230, A: 255},
		{R: 235, G: 200, B: 40, A: 255},
	}
	for ti, c := range colors {
		for y := range 16 {
			for x := range 16 {
				px := c
				// Give tile 0 distinct quadrants so flip verification works.
				if ti == 0 && x >= 8 && y < 8 {
					px = color.RGBA{R: 10, G: 240, B: 240, A: 255}
				}
				sheet.SetRGBA(ti*16+x, y, px)
			}
		}
	}
	imgSrc := core.ImageSource{URI: "asset:chunk-sheet.png"}
	ts := tilemap.NewGridTileset(1, imgSrc, 16, 16, 4, 4)
	return sheet, ts, map[string]image.Image{"asset:chunk-sheet.png": sheet}
}

func TestChunkedLayerNegativeCoordsFlagsRectAndRaycast(t *testing.T) {
	_, ts, _ := makeChunkTestSheet()
	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
	m.SetFlags(1, tilemap.TileSolid)
	m.SetFlags(2, tilemap.TileOneWay)

	// Setting 0 on unloaded space must not allocate chunks.
	m.SetTile(0, -100, -100, 0)
	if n := m.Layers[0].ChunkCount(); n != 0 {
		t.Fatalf("setting 0 allocated %d chunks, want 0", n)
	}

	// Place tiles across negative and positive quadrants (including flip bits).
	m.SetTile(0, -1, -1, tilemap.FlipHorizontal|1)
	m.SetTile(0, -17, -16, 1)
	m.SetTile(0, 0, 0, 2)
	m.SetTile(0, 32, -5, 1)

	if got := m.TileAt(0, -1, -1); got != tilemap.FlipHorizontal|1 {
		t.Fatalf("TileAt(-1,-1) = %#x, want %#x", got, tilemap.FlipHorizontal|1)
	}
	if got := m.TileAt(0, -17, -16); got != 1 {
		t.Fatalf("TileAt(-17,-16) = %d, want 1", got)
	}
	if got := m.TileAt(0, 0, 0); got != 2 {
		t.Fatalf("TileAt(0,0) = %d, want 2", got)
	}
	if got := m.TileAt(0, 32, -5); got != 1 {
		t.Fatalf("TileAt(32,-5) = %d, want 1", got)
	}
	if got := m.TileAt(0, -5000, 5000); got != 0 {
		t.Fatalf("unloaded TileAt(-5000,5000) = %d, want 0", got)
	}
	if n := m.Layers[0].ChunkCount(); n != 4 {
		t.Fatalf("ChunkCount = %d, want 4", n)
	}

	// Verify chunk coordinates for negative boundaries.
	coord, lx, ly := tilemap.TileToChunk(-1, -1, 16)
	if coord != (tilemap.ChunkCoord{X: -1, Y: -1}) || lx != 15 || ly != 15 {
		t.Fatalf("TileToChunk(-1,-1,16) = (%+v, %d, %d), want (-1,-1, 15, 15)", coord, lx, ly)
	}
	coord, lx, ly = tilemap.TileToChunk(-17, -16, 16)
	if coord != (tilemap.ChunkCoord{X: -2, Y: -1}) || lx != 15 || ly != 0 {
		t.Fatalf("TileToChunk(-17,-16,16) = (%+v, %d, %d), want (-2,-1, 15, 0)", coord, lx, ly)
	}

	// Flags & negative cell flag override.
	if f := m.FlagsAt(-1, -1); f != tilemap.TileSolid {
		t.Fatalf("FlagsAt(-1,-1) = %v, want TileSolid", f)
	}
	if f := m.FlagsAt(0, 0); f != tilemap.TileOneWay {
		t.Fatalf("FlagsAt(0,0) = %v, want TileOneWay", f)
	}
	m.SetCellFlags(-1, -1, 0)
	if f := m.FlagsAt(-1, -1); f != 0 {
		t.Fatalf("overridden FlagsAt(-1,-1) = %v, want 0", f)
	}
	m.ClearCellFlags(-1, -1)
	if f := m.FlagsAt(-1, -1); f != tilemap.TileSolid {
		t.Fatalf("restored FlagsAt(-1,-1) = %v, want TileSolid", f)
	}

	// TilesInRect spanning negative and positive coordinates.
	hits := m.TilesInRect(core.Bounds{
		Origin: core.Point{X: -32, Y: -32},
		Size:   core.Size{Width: 64, Height: 64},
	}, 0)
	if len(hits) != 2 || hits[0].Col != -1 || hits[0].Row != -1 || hits[0].TileID != 1 ||
		hits[1].Col != 0 || hits[1].Row != 0 || hits[1].TileID != 2 {
		t.Fatalf("TilesInRect(-32,-32,64,64) = %+v, want [(-1,-1,1), (0,0,2)]", hits)
	}
	solidHits := m.TilesInRect(core.Bounds{
		Origin: core.Point{X: -32, Y: -32},
		Size:   core.Size{Width: 64, Height: 64},
	}, tilemap.TileSolid)
	if len(solidHits) != 1 || solidHits[0].Col != -1 || solidHits[0].Row != -1 {
		t.Fatalf("solid TilesInRect = %+v, want [(-1,-1)]", solidHits)
	}

	// Raycast into negative coordinates from positive side.
	hit, ok := m.Raycast(core.Point{X: 24, Y: -8}, core.Point{X: -40, Y: -8}, tilemap.TileSolid)
	if !ok || hit.Col != -1 || hit.Row != -1 || hit.Normal != (core.Point{X: 1, Y: 0}) {
		t.Fatalf("Raycast(+X -> -X) = (%+v, %v), want (-1,-1) normal (1,0)", hit, ok)
	}
	// Raycast strictly inside negative coordinates hitting (-17, -16).
	hit2, ok2 := m.Raycast(core.Point{X: -400, Y: -248}, core.Point{X: -200, Y: -248}, tilemap.TileSolid)
	if !ok2 || hit2.Col != -17 || hit2.Row != -16 || hit2.Normal != (core.Point{X: -1, Y: 0}) {
		t.Fatalf("Raycast in negative space = (%+v, %v), want (-17,-16) normal (-1,0)", hit2, ok2)
	}
	// Raycast missing all solid tiles in sparse empty region.
	if miss, ok := m.Raycast(core.Point{X: -100, Y: 100}, core.Point{X: 100, Y: 100}, tilemap.TileSolid); ok {
		t.Fatalf("expected miss in empty space, got %+v", miss)
	}

	// FillRect across negative/positive chunk boundaries.
	m.FillRect(0, -2, -2, 4, 4, 3)
	for r := -2; r < 2; r++ {
		for c := -2; c < 2; c++ {
			if got := m.TileAt(0, c, r); got != 3 {
				t.Fatalf("FillRect TileAt(%d,%d) = %d, want 3", c, r, got)
			}
		}
	}
}

func TestPerChunkStaticCacheAndMinimalDirtyTracking(t *testing.T) {
	_, ts, images := makeChunkTestSheet()
	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("ground", 4)}

	// Populate 4 chunks across negative and positive quadrants: (-1,-1), (0,-1), (-1,0), (0,0).
	m.SetTile(0, -1, -1, tilemap.FlipHorizontal|1)
	m.SetTile(0, 1, -1, 2)
	m.SetTile(0, -2, 1, 3)
	m.SetTile(0, 2, 2, 4)

	// CacheStaticLayer on a chunked layer returns a clear error directing to per-chunk caching.
	if _, _, err := m.CacheStaticLayer(0, images); err == nil {
		t.Fatal("expected CacheStaticLayer to return error on chunked layer")
	}

	// Bake all 4 dirty chunks.
	baked, err := m.CacheDirtyChunks(0, images)
	if err != nil {
		t.Fatalf("CacheDirtyChunks: %v", err)
	}
	if baked != 4 {
		t.Fatalf("initial CacheDirtyChunks baked = %d, want 4", baked)
	}
	if dirty := m.Layers[0].DirtyChunks(); len(dirty) != 0 {
		t.Fatalf("DirtyChunks after bake = %v, want empty", dirty)
	}

	// Drawing all 4 cached chunks emits strictly 4 DrawImage ops (1 per chunk).
	cam := &tilemap.Camera{X: 0, Y: 0, Zoom: 1, Width: 256, Height: 256}
	var d core.Drawing
	m.Draw(&d, cam)
	if len(d.Ops) != 4 {
		t.Fatalf("cached chunked draw emitted %d ops, want 4 (1 per chunk)", len(d.Ops))
	}
	for i := range d.Ops {
		if op := &d.Ops[i]; op.Kind != core.DrawImage {
			t.Fatalf("op[%d] = %+v, want DrawImage", i, op)
		} else if img := d.Image(op); img == nil || img.Version != 1 {
			t.Fatalf("op[%d] image = %+v, want DrawImage v1", i, img)
		}
	}

	// Edit a single tile in chunk (-1, -1): ONLY chunk (-1, -1) must become dirty!
	m.SetTile(0, -2, -2, 2)
	dirty := m.Layers[0].DirtyChunks()
	wantDirty := []tilemap.ChunkCoord{{X: -1, Y: -1}}
	if len(dirty) != 1 || dirty[0] != wantDirty[0] {
		t.Fatalf("DirtyChunks after single edit = %v, want %v", dirty, wantDirty)
	}
	if c := m.ChunkCache(0, tilemap.ChunkCoord{X: 0, Y: 0}); c == nil || c.Dirty || c.Version != 1 {
		t.Fatalf("unrelated chunk (0,0) cache = %+v, want clean v1", c)
	}

	// CacheDirtyChunks rebakes strictly the 1 dirty chunk, bumping only its Version to 2.
	rebaked, err := m.CacheDirtyChunks(0, images)
	if err != nil {
		t.Fatalf("second CacheDirtyChunks: %v", err)
	}
	if rebaked != 1 {
		t.Fatalf("rebaked = %d, want 1", rebaked)
	}
	if c := m.ChunkCache(0, tilemap.ChunkCoord{X: -1, Y: -1}); c == nil || c.Dirty || c.Version != 2 {
		t.Fatalf("edited chunk (-1,-1) cache = %+v, want clean v2", c)
	}
	if c := m.ChunkCache(0, tilemap.ChunkCoord{X: 0, Y: 0}); c == nil || c.Dirty || c.Version != 1 {
		t.Fatalf("untouched chunk (0,0) cache = %+v, want clean v1", c)
	}
	// Verify flipped pixel baked into chunk (-1,-1): tile (-1,-1) is FlipHorizontal|1;
	// original top-right quadrant of tile 0 is cyan (10,240,240), so flipped top-left pixel is cyan.
	cNeg := m.ChunkCache(0, tilemap.ChunkCoord{X: -1, Y: -1})
	// Chunk (-1,-1) has tiles at (-2,-2) and (-1,-1), so tight pixel bounds start at (-32,-32),
	// making (-1,-1) start at local pixel (16, 16).
	gotPx := cNeg.Pixels.RGBAAt(17, 17)
	wantCyan := color.RGBA{R: 10, G: 240, B: 240, A: 255}
	if gotPx != wantCyan {
		t.Fatalf("chunk (-1,-1) baked FlipH pixel = %v, want %v", gotPx, wantCyan)
	}

	// Camera culling only draws visible chunks (only chunk (0,0) overlaps [16,48)x[16,48)).
	d.Ops = d.Ops[:0]
	smallCam := &tilemap.Camera{X: 32, Y: 32, Zoom: 1, Width: 32, Height: 32}
	m.Draw(&d, smallCam)
	if len(d.Ops) != 1 {
		t.Fatalf("culled cached draw emitted %d ops, want 1", len(d.Ops))
	}
}

func TestChunkPersistenceRoundTripByteForByte(t *testing.T) {
	for _, tc := range []struct {
		name   string
		format tilemap.ChunkFormat
		useDir bool
	}{
		{"yaml_memory", tilemap.ChunkFormatYAML, false},
		{"json_memory", tilemap.ChunkFormatJSON, false},
		{"yaml_dir", tilemap.ChunkFormatYAML, true},
		{"json_dir", tilemap.ChunkFormatJSON, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ts, _ := makeChunkTestSheet()
			m := tilemap.NewInfinite(16, 16, ts)
			m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
			m.SetFlags(1, tilemap.TileSolid)
			m.SetFlags(2, tilemap.TileOneWay)

			var store tilemap.ChunkStore
			var dirStore *tilemap.DirChunkStore
			var memStore *tilemap.MemoryChunkStore
			if tc.useDir {
				dirStore = tilemap.NewDirChunkStore(t.TempDir(), tc.format)
				store = dirStore
			} else {
				memStore = tilemap.NewMemoryChunkStore()
				store = memStore
			}

			genCalls := 0
			stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
				Map:          m,
				LayerIndex:   0,
				LoadRadius:   1,
				UnloadRadius: 2,
				Format:       tc.format,
				Store:        store,
				Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
					genCalls++
					// Deterministic procedural terrain.
					for ly := range ch.Size {
						for lx := range ch.Size {
							if (coord.X+coord.Y+lx+ly)&3 == 0 {
								ch.Tiles[ly*ch.Size+lx] = 1
							}
						}
					}
					return nil
				},
			})

			// Load around negative chunk (-3, -2).
			originPos := core.Point{X: core.Points(-3*16*16 + 32), Y: core.Points(-2*16*16 + 32)}
			stream.Update(originPos)

			targetCoord := tilemap.ChunkCoord{X: -3, Y: -2}
			chBefore := m.ChunkAt(0, targetCoord)
			if chBefore == nil {
				t.Fatalf("chunk %+v not loaded", targetCoord)
			}
			if chBefore.Modified {
				t.Fatal("freshly generated chunk should have Modified=false")
			}

			// Edit several tiles in (-3, -2), including flip flags and clearing a tile.
			baseCol, baseRow := targetCoord.X*16, targetCoord.Y*16
			m.SetTile(0, baseCol+0, baseRow+0, tilemap.FlipHorizontal|1)
			m.SetTile(0, baseCol+5, baseRow+7, tilemap.FlipVertical|tilemap.FlipDiagonal|2)
			m.SetTile(0, baseCol+15, baseRow+15, 3)
			m.SetTile(0, baseCol+4, baseRow+0, 0)

			if !chBefore.Modified {
				t.Fatal("edited chunk should have Modified=true")
			}

			beforeBytes, err := tilemap.EncodeChunk(chBefore, tc.format)
			if err != nil {
				t.Fatalf("EncodeChunk before unload: %v", err)
			}
			beforeTiles := append([]uint32(nil), chBefore.Tiles...)

			// Walk far away so (-3, -2) unloads and is saved to Store.
			farPos := core.Point{X: 100 * 16 * 16, Y: 100 * 16 * 16}
			stream.Update(farPos)
			if m.ChunkAt(0, targetCoord) != nil {
				t.Fatalf("chunk %+v should have unloaded", targetCoord)
			}

			// Verify only modified chunks were persisted to Store (not untouched generated chunks).
			if memStore != nil && memStore.Count() != 1 {
				t.Fatalf("MemoryChunkStore count = %d, want 1 (only modified chunk saved)", memStore.Count())
			}
			if dirStore != nil {
				diskBytes, err := os.ReadFile(dirStore.Path(targetCoord))
				if err != nil {
					t.Fatalf("read saved chunk file: %v", err)
				}
				if !bytes.Equal(diskBytes, beforeBytes) {
					t.Fatalf("saved file bytes differ from EncodeChunk output")
				}
			}

			// Walk back to (-3, -2): must reload from Store without calling Generator for targetCoord.
			genBeforeReturn := genCalls
			stream.Update(originPos)
			chAfter := m.ChunkAt(0, targetCoord)
			if chAfter == nil {
				t.Fatalf("chunk %+v did not reload", targetCoord)
			}
			if chAfter.Modified {
				t.Fatal("reloaded chunk should start with Modified=false")
			}
			// 9 chunks in LoadRadius=1 around (-3,-2): 8 untouched regenerated + 1 reloaded from Store.
			if genCalls-genBeforeReturn != 8 {
				t.Fatalf("generator calls on return = %d, want 8 (target chunk loaded from store)", genCalls-genBeforeReturn)
			}

			// Verify every tile and serialized bytes match byte-for-byte!
			for i := range beforeTiles {
				if chAfter.Tiles[i] != beforeTiles[i] {
					t.Fatalf("tile[%d] = %#x, want %#x", i, chAfter.Tiles[i], beforeTiles[i])
				}
			}
			afterBytes, err := tilemap.EncodeChunk(chAfter, tc.format)
			if err != nil {
				t.Fatalf("EncodeChunk after reload: %v", err)
			}
			if !bytes.Equal(beforeBytes, afterBytes) {
				t.Fatalf("round-trip chunk text mismatch:\nbefore:\n%s\nafter:\n%s", beforeBytes, afterBytes)
			}

			// Verify query APIs reflect restored flags & tiles.
			if f := m.FlagsAt(baseCol+0, baseRow+0); f != tilemap.TileSolid {
				t.Fatalf("restored FlagsAt = %v, want TileSolid", f)
			}
			if got := m.TileAt(0, baseCol+5, baseRow+7); got != tilemap.FlipVertical|tilemap.FlipDiagonal|2 {
				t.Fatalf("restored flipped GID = %#x, want %#x", got, tilemap.FlipVertical|tilemap.FlipDiagonal|2)
			}

			if err := stream.Close(); err != nil {
				t.Fatalf("stream.Close: %v", err)
			}
			if m.Layers[0].ChunkCount() != 0 {
				t.Fatalf("chunks remaining after Close = %d, want 0", m.Layers[0].ChunkCount())
			}
		})
	}
}

func TestChunkDocValidationErrors(t *testing.T) {
	badYAML := []struct {
		name string
		data string
	}{
		{"empty", "   \n"},
		{"unknown field", "version: 1\nx: 0\ny: 0\nsize: 2\nruns: [\"0*4\"]\nextra: true\n"},
		{"wrong version", "version: 2\nx: 0\ny: 0\nsize: 2\nruns: [\"0*4\"]\n"},
		{"non-pow2 size", "version: 1\nx: 0\ny: 0\nsize: 3\nruns: [\"0*9\"]\n"},
		{"short runs", "version: 1\nx: 0\ny: 0\nsize: 2\nruns: [\"0*3\"]\n"},
		{"long runs", "version: 1\nx: 0\ny: 0\nsize: 2\nruns: [\"0*5\"]\n"},
		{"bad token", "version: 1\nx: 0\ny: 0\nsize: 2\nruns: [\"abc\"]\n"},
		{"zero count", "version: 1\nx: 0\ny: 0\nsize: 2\nruns: [\"1*0\", \"0*4\"]\n"},
		{"trailing doc", "version: 1\nx: 0\ny: 0\nsize: 2\nruns: [\"0*4\"]\n---\nversion: 1\n"},
	}
	for _, tc := range badYAML {
		if _, err := tilemap.DecodeChunkYAML([]byte(tc.data)); err == nil {
			t.Errorf("DecodeChunkYAML(%s): expected error, got nil", tc.name)
		}
	}

	badJSON := []struct {
		name string
		data string
	}{
		{"empty", " "},
		{"unknown field", `{"version":1,"x":0,"y":0,"size":2,"runs":["0*4"],"extra":1}`},
		{"wrong version", `{"version":99,"x":0,"y":0,"size":2,"runs":["0*4"]}`},
		{"trailing data", `{"version":1,"x":0,"y":0,"size":2,"runs":["0*4"]} {}`},
	}
	for _, tc := range badJSON {
		if _, err := tilemap.DecodeChunkJSON([]byte(tc.data)); err == nil {
			t.Errorf("DecodeChunkJSON(%s): expected error, got nil", tc.name)
		}
	}
}

func TestWalker10000TilesFourDirectionsBoundedMemory(t *testing.T) {
	_, ts, _ := makeChunkTestSheet()
	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 16)}
	m.SetFlags(1, tilemap.TileSolid)

	store := tilemap.NewMemoryChunkStore()
	const loadR, unloadR = 2, 3
	maxAllowedChunks := (2*unloadR + 1) * (2*unloadR + 1)

	stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
		Map:          m,
		LayerIndex:   0,
		LoadRadius:   loadR,
		UnloadRadius: unloadR,
		Format:       tilemap.ChunkFormatYAML,
		Store:        store,
		Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
			for ly := range ch.Size {
				rowOff := ly * ch.Size
				for lx := range ch.Size {
					if (coord.X*31+coord.Y*17+lx+ly)&7 == 0 {
						ch.Tiles[rowOff+lx] = 1
					} else {
						ch.Tiles[rowOff+lx] = 2
					}
				}
			}
			return nil
		},
	})
	defer func() { _ = stream.Close() }()

	cam := &tilemap.Camera{Zoom: 1, Width: 320, Height: 180}
	d := core.Drawing{Ops: make([]core.DrawOp, 0, 512)}

	maxObserved := 0
	walk := func(dxTiles, dyTiles, steps int) {
		for s := range steps {
			wx := float32(dxTiles * s * 16)
			wy := float32(dyTiles * s * 16)
			stream.Update(core.Point{X: core.Points(wx), Y: core.Points(wy)})
			cam.X, cam.Y = wx, wy
			d.Ops = d.Ops[:0]
			m.Draw(&d, cam)
			if len(d.Ops) == 0 {
				t.Fatalf("expected non-empty draw ops at (%g,%g)", wx, wy)
			}
			if n := m.Layers[0].ChunkCount(); n > maxObserved {
				maxObserved = n
			}
			if n := m.Layers[0].ChunkCount(); n > maxAllowedChunks {
				t.Fatalf("loaded chunks %d exceeded bound %d at (%g,%g)", n, maxAllowedChunks, wx, wy)
			}
		}
	}

	// Cross 10,000 tiles in +X, -X, +Y, -Y (stepping 4 tiles per frame = 2,500 frames per direction).
	walk(4, 0, 2501)
	walk(-4, 0, 2501)
	walk(0, 4, 2501)
	walk(0, -4, 2501)

	if maxObserved == 0 || maxObserved > maxAllowedChunks {
		t.Fatalf("maxObserved chunks = %d, want in (0, %d]", maxObserved, maxAllowedChunks)
	}
}

func TestLoadTiledInfiniteSparseWidelySeparatedChunks(t *testing.T) {
	// Two 16x16 chunks separated by 20,000 tiles (-10000,-10000 and +10000,+10000).
	// A flattened dense array would require 20016*20016*4 > 1.6 GB; sparse chunked loading allocates only 2 chunks!
	chunkData := make([]uint32, 16*16)
	chunkData[0] = 1
	chunkData[16*16-1] = tilemap.FlipHorizontal | 2

	var dataBuf bytes.Buffer
	dataBuf.WriteByte('[')
	for i, v := range chunkData {
		if i > 0 {
			dataBuf.WriteByte(',')
		}
		fmt.Fprintf(&dataBuf, "%d", v)
	}
	dataBuf.WriteByte(']')

	raw := fmt.Sprintf(`{
		"width": 0, "height": 0, "tilewidth": 16, "tileheight": 16,
		"orientation": "orthogonal",
		"infinite": true,
		"tilesets": [{
			"firstgid": 1, "name": "t", "image": "tiles.png",
			"tilewidth": 16, "tileheight": 16, "columns": 2, "tilecount": 4,
			"tiles": [{"id": 0, "properties": [{"name": "solid", "type": "bool", "value": true}]}]
		}],
		"layers": [{
			"name": "world", "type": "tilelayer", "visible": true, "opacity": 1,
			"chunks": [
				{"x": -10000, "y": -10000, "width": 16, "height": 16, "data": %s},
				{"x": 10000, "y": 10000, "width": 16, "height": 16, "data": %s}
			]
		}]
	}`, dataBuf.String(), dataBuf.String())

	m, err := tilemap.LoadTiled([]byte(raw), tilemap.TilesetLoader{})
	if err != nil {
		t.Fatalf("LoadTiled sparse infinite: %v", err)
	}
	layer := m.Layer("world")
	if layer == nil || !layer.IsChunked() {
		t.Fatalf("expected sparse chunked layer, got %+v", layer)
	}
	if layer.EffectiveChunkSize() != 16 {
		t.Fatalf("EffectiveChunkSize = %d, want 16", layer.EffectiveChunkSize())
	}
	if got := layer.ChunkCount(); got != 2 {
		t.Fatalf("ChunkCount = %d, want 2 (sparse, not flattened)", got)
	}

	// Query negative and positive distant coordinates directly.
	if got := m.TileAt(0, -10000, -10000); got != 1 {
		t.Fatalf("TileAt(-10000,-10000) = %d, want 1", got)
	}
	if got := m.TileAt(0, -10000+15, -10000+15); got != tilemap.FlipHorizontal|2 {
		t.Fatalf("TileAt(-9985,-9985) = %#x, want %#x", got, tilemap.FlipHorizontal|2)
	}
	if got := m.TileAt(0, 10000, 10000); got != 1 {
		t.Fatalf("TileAt(10000,10000) = %d, want 1", got)
	}
	if got := m.TileAt(0, 0, 0); got != 0 {
		t.Fatalf("TileAt(0,0) = %d, want 0", got)
	}
	if f := m.FlagsAt(-10000, -10000); f != tilemap.TileSolid {
		t.Fatalf("FlagsAt(-10000,-10000) = %v, want TileSolid", f)
	}

	// TilesInRect & Raycast at negative distant chunk.
	hits := m.TilesInRect(core.Bounds{
		Origin: core.Point{X: -10000 * 16, Y: -10000 * 16},
		Size:   core.Size{Width: 16, Height: 16},
	}, tilemap.TileSolid)
	if len(hits) != 1 || hits[0].Col != -10000 || hits[0].Row != -10000 {
		t.Fatalf("TilesInRect at -10000 = %+v", hits)
	}
	hit, ok := m.Raycast(
		core.Point{X: -10002*16 + 8, Y: -10000*16 + 8},
		core.Point{X: -9999*16 + 8, Y: -10000*16 + 8},
		tilemap.TileSolid,
	)
	if !ok || hit.Col != -10000 || hit.Row != -10000 {
		t.Fatalf("Raycast at -10000 = (%+v, %v)", hit, ok)
	}

	// Culled draw centered on (-10000, -10000) draws only the 2 tiles in that chunk.
	cam := &tilemap.Camera{X: -10000*16 + 128, Y: -10000*16 + 128, Zoom: 1, Width: 300, Height: 300}
	var d core.Drawing
	m.Draw(&d, cam)
	drawCount := 0
	for _, op := range d.Ops {
		if op.Kind == core.DrawImage {
			drawCount++
		}
	}
	if drawCount != 2 {
		t.Fatalf("culled draw at (-10000,-10000) emitted %d DrawImage ops, want 2", drawCount)
	}
}

func TestChunkedLayerYSortProjectedAndAutotile(t *testing.T) {
	_, ts, _ := makeChunkTestSheet()
	m := tilemap.NewInfinite(16, 16, ts)
	layer := tilemap.NewChunkedTileLayer("trees", 8)
	layer.YSort = true
	m.Layers = []tilemap.TileLayer{layer}

	m.SetTile(0, -3, -2, 1)
	m.SetTile(0, 2, 1, 2)

	tiles := m.AppendYSortTiles(nil, &m.Layers[0], nil)
	if len(tiles) != 2 {
		t.Fatalf("AppendYSortTiles returned %d tiles, want 2", len(tiles))
	}
	if tiles[0].Col != -3 || tiles[0].Row != -2 || tiles[1].Col != 2 || tiles[1].Row != 1 {
		t.Fatalf("AppendYSortTiles order = %+v", tiles)
	}

	// Isometric chunked layer draws cleanly with negative coordinates.
	iso := tilemap.NewInfinite(32, 16, ts)
	iso.Orientation = tilemap.OrientationIsometric
	iso.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("iso", 8)}
	iso.SetTile(0, -2, -1, 1)
	iso.SetTile(0, 1, 1, 2)
	var d core.Drawing
	iso.Draw(&d, nil)
	if len(d.Ops) != 2 {
		t.Fatalf("isometric chunked draw ops = %d, want 2", len(d.Ops))
	}

	// SetAutotile and ApplyAutotile across negative coordinates.
	auto := tilemap.NewInfinite(16, 16, ts)
	auto.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("terrain", 4)}
	set := tilemap.AutotileSet{
		Mode: tilemap.Autotile4,
		Tiles: map[uint8]uint32{
			0:                 1,
			tilemap.MaskEast:  2,
			tilemap.MaskWest:  3,
			tilemap.MaskSouth: 4,
		},
		Default: 1,
	}
	auto.SetAutotile(0, -1, -1, true, set, nil)
	auto.SetAutotile(0, 0, -1, true, set, nil)
	if got := auto.TileAt(0, -1, -1); got != 2 {
		t.Fatalf("autotile(-1,-1) = %d, want 2 (MaskEast)", got)
	}
	if got := auto.TileAt(0, 0, -1); got != 3 {
		t.Fatalf("autotile(0,-1) = %d, want 3 (MaskWest)", got)
	}

	// Verify DirChunkStore filename convention for negative coordinates.
	dir := t.TempDir()
	ds := tilemap.NewDirChunkStore(dir, tilemap.ChunkFormatYAML)
	if got, want := ds.Path(tilemap.ChunkCoord{X: -4, Y: 7}), filepath.Join(dir, "chunk_-4_7.yaml"); got != want {
		t.Fatalf("DirChunkStore.Path = %q, want %q", got, want)
	}
}

func TestChunkWalkerBenchHelperSanity(t *testing.T) {
	// Ensure math import and WorldBounds on chunked maps work as expected.
	_, ts, _ := makeChunkTestSheet()
	m := tilemap.NewInfinite(16, 16, ts)
	m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("g", 4)}
	m.SetTile(0, -1, -1, 1)
	wb := m.WorldBounds()
	if !(math.Abs(float64(wb.Origin.X)-(-64)) <= 1e-4) || !(math.Abs(float64(wb.Size.Width)-64) <= 1e-4) {
		t.Fatalf("chunked WorldBounds = %+v, want origin (-64,-64) size 64x64", wb)
	}
}

func TestChunkStreamCenterChunkAndUpdateAllOrientationsAndOrigin(t *testing.T) {
	cases := []struct {
		name         string
		orientation  tilemap.Orientation
		staggerAxis  tilemap.StaggerAxis
		staggerIndex tilemap.StaggerIndex
		tw, th, side float32
		origin       core.Point
	}{
		{"orthogonal", tilemap.OrientationOrthogonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 16, 0, core.Point{X: 120, Y: -80}},
		{"isometric", tilemap.OrientationIsometric, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32, 0, core.Point{X: -200, Y: 150}},
		{"staggered_y_odd", tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerOdd, 64, 32, 0, core.Point{X: 90, Y: 40}},
		{"staggered_y_even", tilemap.OrientationStaggered, tilemap.StaggerY, tilemap.StaggerEven, 64, 32, 0, core.Point{X: -45, Y: 70}},
		{"staggered_x_odd", tilemap.OrientationStaggered, tilemap.StaggerX, tilemap.StaggerOdd, 64, 32, 0, core.Point{X: 110, Y: -30}},
		{"staggered_x_even", tilemap.OrientationStaggered, tilemap.StaggerX, tilemap.StaggerEven, 64, 32, 0, core.Point{X: -60, Y: -90}},
		{"hex_pointy_odd", tilemap.OrientationHexagonal, tilemap.StaggerY, tilemap.StaggerOdd, 32, 36, 14, core.Point{X: 50, Y: -35}},
		{"hex_flat_even", tilemap.OrientationHexagonal, tilemap.StaggerX, tilemap.StaggerEven, 36, 32, 16, core.Point{X: -75, Y: 60}},
	}

	const chunkSize = 8
	targetTiles := [][2]int{{0, 0}, {10, 5}, {-12, 9}, {-1, -1}, {19, -20}}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := tilemap.NewInfinite(tc.tw, tc.th)
			m.Orientation = tc.orientation
			m.StaggerAxis = tc.staggerAxis
			m.StaggerIndex = tc.staggerIndex
			m.HexSideLength = tc.side
			m.Origin = tc.origin
			m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", chunkSize)}

			stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
				Map:          m,
				LayerIndex:   0,
				LoadRadius:   1,
				UnloadRadius: 2,
				Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
					ch.Tiles[0] = 1
					return nil
				},
			})
			defer func() { _ = stream.Close() }()

			for _, cell := range targetTiles {
				worldPos := m.TileToWorld(cell[0], cell[1])
				wantCoord, _, _ := tilemap.TileToChunk(cell[0], cell[1], chunkSize)

				if got := stream.CenterChunk(worldPos); got != wantCoord {
					t.Fatalf("cell (%d,%d) worldPos=%+v: CenterChunk=%+v, want %+v", cell[0], cell[1], worldPos, got, wantCoord)
				}
				stream.Update(worldPos)
				if m.ChunkAt(0, wantCoord) == nil {
					t.Fatalf("cell (%d,%d) worldPos=%+v: expected chunk %+v to be loaded after Update", cell[0], cell[1], worldPos, wantCoord)
				}
			}
		})
	}
}

func TestChunkAltsEncodeDecodeAndChunkStreamRoundTrip(t *testing.T) {
	// 1. Verify legacy YAML/JSON chunks without alts remain backwards-compatible and clean chunks omit alts.
	legacyYAML := []byte("version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 1*16\n")
	legacyJSON := []byte(`{"version":1,"x":0,"y":0,"size":4,"runs":["1*16"]}`)
	for _, tc := range []struct {
		name string
		raw  []byte
		fmt  tilemap.ChunkFormat
	}{
		{"legacy_yaml", legacyYAML, tilemap.ChunkFormatYAML},
		{"legacy_json", legacyJSON, tilemap.ChunkFormatJSON},
	} {
		ch, err := tilemap.DecodeChunk(tc.raw, tc.fmt)
		if err != nil {
			t.Fatalf("%s: DecodeChunk: %v", tc.name, err)
		}
		if len(ch.Alts) != 0 {
			t.Fatalf("%s: expected empty Alts, got %v", tc.name, ch.Alts)
		}
		enc, err := tilemap.EncodeChunk(ch, tc.fmt)
		if err != nil {
			t.Fatalf("%s: EncodeChunk: %v", tc.name, err)
		}
		if bytes.Contains(enc, []byte("alts")) {
			t.Fatalf("%s: clean chunk without alts should omit alts:\n%s", tc.name, enc)
		}
	}

	// 2. Verify unsorted ChunkDoc.Alts encodes deterministically in ascending Index order across YAML & JSON.
	unsortedDoc := &tilemap.ChunkDoc{
		Version: tilemap.ChunkFormatVersion,
		X:       -2,
		Y:       3,
		Size:    4,
		Runs:    []string{"1*4", "0*4", "2*8"},
		Alts: []tilemap.ChunkAltDoc{
			{Index: 12, Alt: 3},
			{Index: 1, Alt: 2},
			{Index: 9, Alt: 1},
		},
	}
	for _, tc := range []struct {
		name   string
		encode func(*tilemap.ChunkDoc) ([]byte, error)
		decode func([]byte) (*tilemap.ChunkDoc, error)
	}{
		{"yaml", tilemap.EncodeChunkYAML, tilemap.DecodeChunkYAML},
		{"json", tilemap.EncodeChunkJSON, tilemap.DecodeChunkJSON},
	} {
		enc1, err := tc.encode(unsortedDoc)
		if err != nil {
			t.Fatalf("%s encode: %v", tc.name, err)
		}
		doc1, err := tc.decode(enc1)
		if err != nil {
			t.Fatalf("%s decode: %v", tc.name, err)
		}
		wantAlts := []tilemap.ChunkAltDoc{{Index: 1, Alt: 2}, {Index: 9, Alt: 1}, {Index: 12, Alt: 3}}
		if !slices.Equal(doc1.Alts, wantAlts) {
			t.Fatalf("%s decoded Alts = %+v, want %+v", tc.name, doc1.Alts, wantAlts)
		}
		enc2, err := tc.encode(doc1)
		if err != nil {
			t.Fatalf("%s re-encode: %v", tc.name, err)
		}
		if !bytes.Equal(enc1, enc2) {
			t.Fatalf("%s round-trip changed bytes:\n%s\n---\n%s", tc.name, enc1, enc2)
		}
	}

	// 3. Verify strict validation of malformed alts entries in both YAML and JSON.
	badCases := []struct {
		name      string
		yaml      string
		json      string
		wantField string
	}{
		{
			name:      "negative_index",
			yaml:      "version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 1*16\nalts:\n  - {index: -1, alt: 1}\n",
			json:      `{"version":1,"x":0,"y":0,"size":4,"runs":["1*16"],"alts":[{"index":-1,"alt":1}]}`,
			wantField: "alts[0].index",
		},
		{
			name:      "oob_index",
			yaml:      "version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 1*16\nalts:\n  - {index: 16, alt: 1}\n",
			json:      `{"version":1,"x":0,"y":0,"size":4,"runs":["1*16"],"alts":[{"index":16,"alt":1}]}`,
			wantField: "alts[0].index",
		},
		{
			name:      "non_positive_alt",
			yaml:      "version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 1*16\nalts:\n  - {index: 2, alt: 0}\n",
			json:      `{"version":1,"x":0,"y":0,"size":4,"runs":["1*16"],"alts":[{"index":2,"alt":0}]}`,
			wantField: "alts[0].alt",
		},
		{
			name:      "duplicate_index",
			yaml:      "version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 1*16\nalts:\n  - {index: 3, alt: 1}\n  - {index: 3, alt: 2}\n",
			json:      `{"version":1,"x":0,"y":0,"size":4,"runs":["1*16"],"alts":[{"index":3,"alt":1},{"index":3,"alt":2}]}`,
			wantField: "alts[1].index",
		},
		{
			name:      "alt_on_empty_cell",
			yaml:      "version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 0*8\n  - 1*8\nalts:\n  - {index: 5, alt: 2}\n",
			json:      `{"version":1,"x":0,"y":0,"size":4,"runs":["0*8","1*8"],"alts":[{"index":5,"alt":2}]}`,
			wantField: "alts[0].index",
		},
		{
			name: "unknown_alt_field",
			yaml: "version: 1\nx: 0\n\"y\": 0\nsize: 4\nruns:\n  - 1*16\nalts:\n  - {index: 0, alt: 1, extra: 2}\n",
			json: `{"version":1,"x":0,"y":0,"size":4,"runs":["1*16"],"alts":[{"index":0,"alt":1,"extra":2}]}`,
		},
	}
	for _, tc := range badCases {
		t.Run("bad_"+tc.name, func(t *testing.T) {
			for _, f := range []struct {
				label string
				raw   string
				fn    func([]byte) (*tilemap.ChunkDoc, error)
			}{
				{"yaml", tc.yaml, tilemap.DecodeChunkYAML},
				{"json", tc.json, tilemap.DecodeChunkJSON},
			} {
				_, err := f.fn([]byte(f.raw))
				if err == nil {
					t.Fatalf("%s: expected error, got nil", f.label)
				}
				var le *loaderr.Error
				if !errors.As(err, &le) {
					t.Fatalf("%s: error %T is not *loaderr.Error: %v", f.label, err, err)
				}
				if tc.wantField != "" && le.Field != tc.wantField {
					t.Errorf("%s: Field = %q, want %q (err: %v)", f.label, le.Field, tc.wantField, err)
				}
			}
		})
	}

	// 4. Full ChunkStream unload/reload round-trip across YAML/JSON & Memory/Dir stores.
	for _, tc := range []struct {
		name   string
		format tilemap.ChunkFormat
		useDir bool
	}{
		{"yaml_memory", tilemap.ChunkFormatYAML, false},
		{"json_memory", tilemap.ChunkFormatJSON, false},
		{"yaml_dir", tilemap.ChunkFormatYAML, true},
		{"json_dir", tilemap.ChunkFormatJSON, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, ts, _ := makeChunkTestSheet()
			ts.TileAlternatives = map[uint32]map[int]tilemap.TileAlternative{
				0: {1: {Alt: 1, Z: 2}, 3: {Alt: 3, Z: -1}},
				1: {2: {Alt: 2, FlipFlags: tilemap.FlipHorizontal}},
			}
			m := tilemap.NewInfinite(16, 16, ts)
			m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", 8)}

			var events []struct {
				col, row         int
				oldCell, newCell tilemap.TileCell
			}
			m.OnTileChange(func(_ int, col, row int, oldCell, newCell tilemap.TileCell) {
				events = append(events, struct {
					col, row         int
					oldCell, newCell tilemap.TileCell
				}{col, row, oldCell, newCell})
			})

			var store tilemap.ChunkStore
			if tc.useDir {
				store = tilemap.NewDirChunkStore(t.TempDir(), tc.format)
			} else {
				store = tilemap.NewMemoryChunkStore()
			}
			stream := tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
				Map:          m,
				LayerIndex:   0,
				LoadRadius:   0,
				UnloadRadius: 1,
				Format:       tc.format,
				Store:        store,
				Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
					ch.SetTileAlt(0, 0, 1, 1) // generator-authored alt
					ch.SetTile(1, 0, 2)       // base tile to be modified alt-only later
					return nil
				},
			})

			// Load negative chunk (-2, -1).
			posA := m.TileToWorld(-16, -8)
			stream.Update(posA)
			coordA := tilemap.ChunkCoord{X: -2, Y: -1}
			ch := m.ChunkAt(0, coordA)
			if ch == nil {
				t.Fatalf("chunk %+v not loaded", coordA)
			}
			if ch.Modified {
				t.Fatal("freshly generated chunk should have Modified=false")
			}
			if got := m.TileCellAt(0, -16, -8); got != (tilemap.TileCell{GID: 1, Alt: 1}) {
				t.Fatalf("generated TileCellAt(-16,-8) = %+v, want {1, 1}", got)
			}
			if !m.HasAltZ() {
				t.Fatal("HasAltZ() = false on chunked layer with Z=2 alt")
			}
			if zs := m.DistinctZs(); !slices.Equal(zs, []int{0, 2}) {
				t.Fatalf("DistinctZs() = %v, want [0 2]", zs)
			}

			// Alt-only edit on (-15, -8) (same GID 2, new Alt 2) must mark chunk Modified and Dirty.
			ch.Dirty = false
			m.SetTileAlt(0, -15, -8, 2, 2)
			if !ch.Modified || !ch.Dirty {
				t.Fatalf("alt-only edit did not mark chunk Modified=%v Dirty=%v", ch.Modified, ch.Dirty)
			}
			// Place flipped tile with alt 3 at (-10, -3).
			m.SetTileAlt(0, -10, -3, tilemap.FlipHorizontal|1, 3)

			// Verify Chunk.Clone deep-copies Alts.
			cp := ch.Clone()
			cp.SetTileAlt(0, 0, 1, 9)
			if ch.AltAt(0, 0) != 1 {
				t.Fatal("Chunk.Clone mutated original Alts")
			}

			// Move far away so (-2, -1) unloads and persists to Store.
			events = nil
			stream.Update(m.TileToWorld(200, 200))
			if m.ChunkAt(0, coordA) != nil {
				t.Fatalf("chunk %+v should have unloaded", coordA)
			}
			// Verify RemoveChunk fired OnTileChange with oldCell.Alt preserved.
			sawRemoveAlt := false
			for _, ev := range events {
				if ev.col == -10 && ev.row == -3 && ev.oldCell == (tilemap.TileCell{GID: tilemap.FlipHorizontal | 1, Alt: 3}) && ev.newCell == (tilemap.TileCell{}) {
					sawRemoveAlt = true
				}
			}
			if !sawRemoveAlt {
				t.Fatalf("RemoveChunk did not emit oldCell.Alt=3 for (-10,-3); events=%+v", events)
			}

			// Move back so (-2, -1) reloads from Store via PutChunk.
			events = nil
			stream.Update(posA)
			if got := m.TileCellAt(0, -16, -8); got != (tilemap.TileCell{GID: 1, Alt: 1}) {
				t.Fatalf("reloaded (-16,-8) = %+v, want {1, 1}", got)
			}
			if got := m.TileCellAt(0, -15, -8); got != (tilemap.TileCell{GID: 2, Alt: 2}) {
				t.Fatalf("reloaded (-15,-8) = %+v, want {2, 2}", got)
			}
			if got := m.TileCellAt(0, -10, -3); got != (tilemap.TileCell{GID: tilemap.FlipHorizontal | 1, Alt: 3}) {
				t.Fatalf("reloaded (-10,-3) = %+v, want {FlipH|1, 3}", got)
			}
			if zs := m.DistinctZs(); !slices.Equal(zs, []int{-1, 0, 2}) {
				t.Fatalf("reloaded DistinctZs() = %v, want [-1 0 2]", zs)
			}
			sawPutAlt := false
			for _, ev := range events {
				if ev.col == -10 && ev.row == -3 && ev.newCell == (tilemap.TileCell{GID: tilemap.FlipHorizontal | 1, Alt: 3}) {
					sawPutAlt = true
				}
			}
			if !sawPutAlt {
				t.Fatalf("PutChunk did not emit newCell.Alt=3 for (-10,-3); events=%+v", events)
			}

			// PutChunk refuses out-of-range and negative alt entries without mutating caller's Alts on failure.
			badCh := tilemap.NewChunk(tilemap.ChunkCoord{X: 9, Y: 9}, 8)
			badCh.Alts = map[int]int{0: 1, 999: 1} // idx 0 is empty tile, idx 999 is OOB
			if err := m.PutChunk(0, badCh); err == nil {
				t.Fatal("PutChunk accepted out-of-range alt index")
			}
			if badCh.Alts[0] != 1 {
				t.Fatalf("failed PutChunk mutated caller's Alts: %v", badCh.Alts)
			}
			badCh.Alts = map[int]int{0: 1, 1: -1}
			if err := m.PutChunk(0, badCh); err == nil {
				t.Fatal("PutChunk accepted negative alt value")
			}
			if badCh.Alts[0] != 1 {
				t.Fatalf("failed PutChunk (negative alt) mutated caller's Alts: %v", badCh.Alts)
			}

			// SetTile with flip-only GID (gid&TileIDMask == 0) emits normalized newCell.GID == 0 in OnTileChange.
			events = nil
			m.SetTile(0, -16, -8, tilemap.FlipHorizontal)
			if len(events) != 1 || events[0].newCell != (tilemap.TileCell{}) {
				t.Fatalf("SetTile(flip-only GID) events = %+v, want single event with normalized zero newCell", events)
			}
			_ = stream.Close()
		})
	}
}

func TestApplyAutotileRectAndReconcileChunkAutotile(t *testing.T) {
	// Encode mask directly into GID = 100 + uint32(mask) so every 4-bit and 8-bit mask is uniquely verifiable.
	makeSet := func(mode tilemap.AutotileMode) tilemap.AutotileSet {
		tiles := make(map[uint8]uint32, 256)
		for mask := range 256 {
			m8 := uint8(mask)
			if tilemap.ValidTerrainMask(mode, m8) {
				tiles[m8] = 100 + uint32(m8)
			}
		}
		return tilemap.AutotileSet{Mode: mode, Tiles: tiles, Default: 100}
	}
	isTerr := func(gid uint32) bool {
		return gid == 1 || (gid >= 100 && gid <= 355)
	}

	// 1. ApplyAutotileRect across chunk boundaries (negative & positive) reads cross-chunk neighbors without touching outside cells.
	t.Run("ApplyAutotileRect_chunked_and_dense", func(t *testing.T) {
		set := makeSet(tilemap.Autotile8)
		m := tilemap.NewInfinite(16, 16)
		m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("ground", 4)}
		// Fill a 6x6 terrain block spanning chunks (-1,-1), (0,-1), (-1,0), (0,0) plus an unrelated distant chunk (20,20).
		m.FillRect(0, -3, -3, 6, 6, 1)
		m.FillRect(0, 80, 80, 4, 4, 1)
		m.ChunkAt(0, tilemap.ChunkCoord{X: 20, Y: 20}).Dirty = false
		m.ChunkAt(0, tilemap.ChunkCoord{X: 20, Y: 20}).Modified = false

		calls := 0
		counted := func(gid uint32) bool {
			calls++
			return isTerr(gid)
		}
		// Apply ONLY to the 2x2 seam straddling (-1,-1)..(0,0).
		m.ApplyAutotileRect(0, -1, -1, 2, 2, set, counted)

		// All 4 cells inside [-1, 1) x [-1, 1) have full 8 neighbors (all 8 bits = 255).
		for r := -1; r < 1; r++ {
			for c := -1; c < 1; c++ {
				if got := m.TileAt(0, c, r); got != 100+255 {
					t.Errorf("ApplyAutotileRect(%d,%d) = %d, want %d", c, r, got, 100+255)
				}
			}
		}
		// Neighbor outside rect (-2, -1) must remain raw GID 1.
		if got := m.TileAt(0, -2, -1); got != 1 {
			t.Errorf("outside cell (-2,-1) = %d, want untouched 1", got)
		}
		// Distant chunk (20,20) must remain untouched and clean.
		far := m.ChunkAt(0, tilemap.ChunkCoord{X: 20, Y: 20})
		if far.Dirty || far.Modified || m.TileAt(0, 80, 80) != 1 {
			t.Fatalf("unrelated chunk (20,20) was touched: Dirty=%v Modified=%v tile=%d", far.Dirty, far.Modified, m.TileAt(0, 80, 80))
		}
		// Only the padded 4x4 window (16 cells) should have been evaluated.
		if calls > 16 {
			t.Fatalf("ApplyAutotileRect evaluated %d cells, want <= 16", calls)
		}

		// Dense layer verification.
		dm := tilemap.New(6, 6, 16, 16)
		dm.Layers = []tilemap.TileLayer{tilemap.NewTileLayer("ground", 6, 6, nil)}
		dm.FillRect(0, 1, 1, 4, 4, 1)
		dm.ApplyAutotileRect(0, 2, 2, 2, 2, set, isTerr)
		if got := dm.TileAt(0, 2, 2); got != 100+255 {
			t.Fatalf("dense ApplyAutotileRect(2,2) = %d, want %d", got, 100+255)
		}
		if got := dm.TileAt(0, 1, 1); got != 1 {
			t.Fatalf("dense outside cell (1,1) = %d, want untouched 1", got)
		}
	})

	// 2. ReconcileChunkAutotile O(chunkSize) work on a 100-chunk map matches full ApplyAutotile on all seams (including 3x3 Blob diagonal corners!).
	for _, mode := range []tilemap.AutotileMode{tilemap.Autotile4, tilemap.Autotile8, tilemap.AutotileCorner} {
		modeName := "cardinal"
		switch mode {
		case tilemap.Autotile8:
			modeName = "blob"
		case tilemap.AutotileCorner:
			modeName = "corner"
		}
		t.Run("ReconcileChunkAutotile_"+modeName+"_100_chunks", func(t *testing.T) {
			const chunkSize = 16
			set := makeSet(mode)

			// Build two identical 10x10 chunk worlds (100 chunks, coordinates [-5..4] x [-5..4]),
			// initially missing center chunk (0, 0).
			m := tilemap.NewInfinite(16, 16)
			m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", chunkSize)}
			ref := tilemap.NewInfinite(16, 16)
			ref.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("world", chunkSize)}

			populateChunk := func(coord tilemap.ChunkCoord) *tilemap.Chunk {
				ch := tilemap.NewChunk(coord, chunkSize)
				for ly := range chunkSize {
					for lx := range chunkSize {
						// Leave a deterministic hole pattern so masks vary along seams while corners remain terrain.
						wx, wy := coord.X*chunkSize+lx, coord.Y*chunkSize+ly
						if (wx == 3 && wy == 0) || (wx == -1 && wy == 4) || (wx == 5 && wy == 16) {
							continue
						}
						ch.Tiles[ly*chunkSize+lx] = 1
					}
				}
				return ch
			}

			for cy := -5; cy < 5; cy++ {
				for cx := -5; cx < 5; cx++ {
					coord := tilemap.ChunkCoord{X: cx, Y: cy}
					if coord == (tilemap.ChunkCoord{X: 0, Y: 0}) {
						continue
					}
					_ = m.PutChunk(0, populateChunk(coord))
					_ = ref.PutChunk(0, populateChunk(coord))
				}
			}
			// Autotile initial 99 chunks so every loaded chunk has valid pre-stream masks.
			m.ApplyAutotile(0, set, isTerr)
			// Mark all 99 chunks clean so we can assert which chunks are modified when (0,0) streams in.
			for _, c := range m.Layers[0].ChunkCoords() {
				ch := m.ChunkAt(0, c)
				ch.Dirty = false
				ch.Modified = false
			}

			// Stream in chunk (0, 0) on both maps.
			newCh := populateChunk(tilemap.ChunkCoord{X: 0, Y: 0})
			// Autotile interior of newCh (simulating generator or ApplyAutotileRect on the new chunk) before reconciling seams.
			_ = m.PutChunk(0, newCh)
			m.ApplyAutotileRect(0, 0, 0, chunkSize, chunkSize, set, isTerr)
			// Mark interior of (0,0) clean? No, track calls during ReconcileChunkAutotile specifically!
			_ = ref.PutChunk(0, populateChunk(tilemap.ChunkCoord{X: 0, Y: 0}))
			ref.ApplyAutotile(0, set, isTerr)

			evalCalls := 0
			countedTerr := func(gid uint32) bool {
				evalCalls++
				return isTerr(gid)
			}
			m.ReconcileChunkAutotile(0, tilemap.ChunkCoord{X: 0, Y: 0}, set, countedTerr)

			// Verify O(chunkSize) work: 100 chunks hold 25,600 tiles, whereas reconciling chunk (0,0) must visit only O(16) seam + halo cells (< 400).
			if evalCalls >= 400 {
				t.Fatalf("ReconcileChunkAutotile evaluated %d cells on 100-chunk map (want O(chunkSize) < 400)", evalCalls)
			}

			// Verify EVERY cell across all 100 chunks matches full ApplyAutotile reference!
			for cy := -5; cy < 5; cy++ {
				for cx := -5; cx < 5; cx++ {
					coord := tilemap.ChunkCoord{X: cx, Y: cy}
					chGot := m.ChunkAt(0, coord)
					chWant := ref.ChunkAt(0, coord)
					if !slices.Equal(chGot.Tiles, chWant.Tiles) {
						t.Fatalf("chunk %+v tiles differ from full ApplyAutotile after ReconcileChunkAutotile", coord)
					}
					// Every chunk outside the 3x3 neighborhood of (0,0) must remain completely untouched.
					if cx < -1 || cx > 1 || cy < -1 || cy > 1 {
						if chGot.Dirty || chGot.Modified {
							t.Errorf("unrelated chunk %+v was marked Dirty=%v Modified=%v", coord, chGot.Dirty, chGot.Modified)
						}
					}
					// In Autotile4, diagonal neighbors must also remain untouched.
					if mode == tilemap.Autotile4 && (cx == -1 || cx == 1) && (cy == -1 || cy == 1) {
						if chGot.Dirty || chGot.Modified {
							t.Errorf("Autotile4 diagonal chunk %+v should remain untouched, got Dirty=%v Modified=%v", coord, chGot.Dirty, chGot.Modified)
						}
					}
				}
			}

			// Verify diagonal corners in Autotile8 and AutotileCorner actually stitched when (0,0) arrived!
			if mode == tilemap.Autotile8 || mode == tilemap.AutotileCorner {
				// Bottom-right cell (-1,-1) of NW chunk (-1,-1) must now have MaskSouthEast set.
				if got := m.TileAt(0, -1, -1); (got-100)&uint32(tilemap.MaskSouthEast) == 0 {
					t.Fatalf("NW diagonal corner (-1,-1) mask = %#x, want MaskSouthEast set", got-100)
				}
				// Top-left cell (16,16) of SE chunk (1,1) must now have MaskNorthWest set.
				if got := m.TileAt(0, chunkSize, chunkSize); (got-100)&uint32(tilemap.MaskNorthWest) == 0 {
					t.Fatalf("SE diagonal corner (16,16) mask = %#x, want MaskNorthWest set", got-100)
				}
			}

			// Now unload (0,0) and reconcile again: neighbor borders must un-stitch back to match ref without (0,0).
			m.RemoveChunk(0, tilemap.ChunkCoord{X: 0, Y: 0})
			m.ReconcileChunkAutotile(0, tilemap.ChunkCoord{X: 0, Y: 0}, set, isTerr)
			ref.RemoveChunk(0, tilemap.ChunkCoord{X: 0, Y: 0})
			ref.ApplyAutotile(0, set, isTerr)
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					if dx == 0 && dy == 0 {
						continue
					}
					coord := tilemap.ChunkCoord{X: dx, Y: dy}
					if !slices.Equal(m.ChunkAt(0, coord).Tiles, ref.ChunkAt(0, coord).Tiles) {
						t.Fatalf("after RemoveChunk + ReconcileChunkAutotile, neighbor %+v differs from reference", coord)
					}
				}
			}
		})
	}

	// 3. Verify ApplyTerrainRect and ReconcileChunkTerrain YAML terrain convenience wrappers.
	t.Run("ApplyTerrainRect_and_ReconcileChunkTerrain", func(t *testing.T) {
		doc, err := tilemap.ParseTileset([]byte(`version: 1
tileWidth: 16
tileHeight: 16
image: tiles/rock.png
columns: 4
tileCount: 4
terrains:
  - name: rock
    mode: cardinal
tiles:
  - id: 0
    terrain: rock
  - id: 1
    terrain: rock
    neighbors: [east]
  - id: 2
    terrain: rock
    neighbors: [west]
  - id: 3
    terrain: rock
    neighbors: [east, west]
`))
		if err != nil {
			t.Fatal(err)
		}
		m := tilemap.NewInfinite(16, 16)
		if _, err := m.AddTilesetDoc(doc, 1, tilemap.TilesetAssets{}); err != nil {
			t.Fatal(err)
		}
		m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("ground", 4)}
		m.SetTile(0, 3, 0, 1) // chunk (0,0) right edge
		m.SetTile(0, 4, 0, 1) // chunk (1,0) left edge
		if !m.ApplyTerrainRect(0, 3, 0, 1, 1, "rock") {
			t.Fatal("ApplyTerrainRect returned false")
		}
		if got := m.TileAt(0, 3, 0); got != 2 { // local ID 1 (east) => GID 2
			t.Fatalf("TileAt(3,0) = %d, want 2 (east)", got)
		}
		if got := m.TileAt(0, 4, 0); got != 1 { // untouched outside rect
			t.Fatalf("TileAt(4,0) = %d, want 1", got)
		}
		if !m.ReconcileChunkTerrain(0, tilemap.ChunkCoord{X: 1, Y: 0}, "rock") {
			t.Fatal("ReconcileChunkTerrain returned false")
		}
		if got := m.TileAt(0, 4, 0); got != 3 { // local ID 2 (west) => GID 3
			t.Fatalf("TileAt(4,0) after ReconcileChunkTerrain = %d, want 3 (west)", got)
		}
		if m.ApplyTerrainRect(0, 0, 0, 2, 2, "unknown") || m.ReconcileChunkTerrain(0, tilemap.ChunkCoord{}, "unknown") {
			t.Fatal("unknown terrain should return false")
		}
	})

	// 4. Verify ApplyAutotileRect and ReconcileChunkAutotile preserve Alt > 0 and clean flags on unchanged tiles.
	t.Run("preserve_alt_and_clean_on_unchanged_tiles", func(t *testing.T) {
		set := makeSet(tilemap.Autotile4)
		m := tilemap.NewInfinite(16, 16)
		m.Layers = []tilemap.TileLayer{tilemap.NewChunkedTileLayer("ground", 4)}
		// Chunk (0,0) has a single isolated terrain tile at (0,0) already holding its exact mask-0 GID (100) with Alt=2.
		// Chunk (1,0) is adjacent on the east with no touching tile at (4,0), so (0,0) and (3,0) stay unchanged.
		m.SetTileAlt(0, 0, 0, 100, 2)
		m.SetTileAlt(0, 5, 0, 100, 3)
		ch0 := m.ChunkAt(0, tilemap.ChunkCoord{X: 0, Y: 0})
		ch1 := m.ChunkAt(0, tilemap.ChunkCoord{X: 1, Y: 0})
		ch0.Dirty, ch0.Modified = false, false
		ch1.Dirty, ch1.Modified = false, false

		m.ApplyAutotileRect(0, 0, 0, 4, 4, set, isTerr)
		if got := m.TileCellAt(0, 0, 0); got != (tilemap.TileCell{GID: 100, Alt: 2}) {
			t.Fatalf("ApplyAutotileRect wiped alt on unchanged cell (0,0): got %+v", got)
		}
		if ch0.Dirty || ch0.Modified {
			t.Fatalf("ApplyAutotileRect dirtied unchanged chunk (0,0): Dirty=%v Modified=%v", ch0.Dirty, ch0.Modified)
		}

		m.ReconcileChunkAutotile(0, tilemap.ChunkCoord{X: 1, Y: 0}, set, isTerr)
		if got := m.TileCellAt(0, 0, 0); got != (tilemap.TileCell{GID: 100, Alt: 2}) {
			t.Fatalf("ReconcileChunkAutotile wiped alt on unchanged cell (0,0): got %+v", got)
		}
		if ch0.Dirty || ch0.Modified {
			t.Fatalf("ReconcileChunkAutotile dirtied unchanged neighbor chunk (0,0): Dirty=%v Modified=%v", ch0.Dirty, ch0.Modified)
		}
	})
}
