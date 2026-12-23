package sceneformat

import (
	"errors"
	"fmt"
	"io/fs"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// maxChunkViewRadius caps the chunks a streamed tile layer keeps loaded on each side of the chunk under its view's centre, the view's own extent plus TilemapChunksDoc.Radius, so a view zoomed far out cannot load an unbounded number of chunk files.
const maxChunkViewRadius = 64

// layerChunks is the streaming state of a layer whose map streams its tile layers from chunk files (BuiltLayer.ChunkStreams).
type layerChunks struct {
	// doc names the chunk files.
	doc *TilemapChunksDoc
	// loc locates the layer's tilemap in the document, for Build's errors.
	loc tilemapLoc
	// err is the first chunk file that failed to load since streamChunks last returned.
	err error
}

// LastChunkError returns the most recent error Update met loading a chunk file of a streamed tilemap (TilemapDoc.Chunks), such as a file that does not decode or places a tile its tileset lacks, or nil. Such a chunk streams in empty, and loads again once it has unloaded.
func (s *BuiltScene) LastChunkError() error {
	if s == nil {
		return nil
	}
	return s.lastChunkErr
}

// streamed builds the streamed layered grid tm of layer bl, located by loc, into bl.Map, a tilemap.Tilemap of unbounded chunked tile layers with tm's tileset at GID 1, and bl.ChunkStreams, which read each layer's chunk files through the resolver's FileResolver. It loads no chunk; Build streams the first ones in once the layer is built.
func (b *tilemapBuilder) streamed(bl *BuiltLayer, tm *TilemapDoc, loc tilemapLoc) error {
	where := fmt.Sprintf("layer %q tilemap", bl.Name)
	files, ok := b.resolver.(FileResolver)
	if !ok {
		return loc.err(fmt.Errorf("sceneformat: %s: streaming chunks dir %q requires a FileResolver (such as FSAssets)", where, tm.Chunks.Dir), "chunks", "dir")
	}
	tileset, err := b.tileset(where, tm.TilesetFile)
	if err != nil {
		return loc.err(err, "tilesetFile")
	}
	m := tilemap.NewInfinite(float32(tm.TileWidth), float32(tm.TileHeight))
	applyTilemapProjection(m, tm)
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		m.Origin = core.Point{X: core.Points(tm.OffsetX), Y: core.Points(tm.OffsetY)}
	}
	assets := tilemap.TilesetAssets{Image: b.image, Atlas: b.getAtlas}
	if _, err := m.AddTilesetDoc(tileset, 1, assets); err != nil {
		return loc.err(fmt.Errorf("sceneformat: %s tileset %q: %w", where, tm.TilesetFile, err), "tilesetFile")
	}
	chunks := tm.Chunks
	state := &layerChunks{doc: chunks, loc: loc}
	m.Layers = make([]tilemap.TileLayer, 0, len(tm.TileLayers))
	for i := range tm.TileLayers {
		l := &tm.TileLayers[i]
		tl := tilemap.NewChunkedTileLayer(l.Name, chunks.Size)
		tl.Visible = l.IsVisible()
		tl.Opacity = l.EffectiveOpacity()
		m.Layers = append(m.Layers, tl)
	}
	streams := make([]*tilemap.ChunkStream, len(tm.TileLayers))
	for i := range tm.TileLayers {
		layer := tm.TileLayers[i].Name
		streams[i] = tilemap.NewChunkStream(tilemap.ChunkStreamConfig{
			Map:        m,
			LayerIndex: i,
			LoadRadius: chunks.Radius,
			Format:     chunks.tilemapFormat(),
			// Edited chunks are kept here when they unload, so they load back as the game left them rather than as their files hold them.
			Store: tilemap.NewMemoryChunkStore(),
			Generator: func(coord tilemap.ChunkCoord, ch *tilemap.Chunk) error {
				if err := readChunkFile(files, chunks, layer, coord, ch, tileset, tm.TilesetFile); err != nil && state.err == nil {
					state.err = fmt.Errorf("sceneformat: %s: %w", where, err)
				}
				// A chunk that fails stays empty rather than failing the load, so the stream installs it and does not read the bad file again on every update.
				return nil
			},
			OnError: func(_ tilemap.ChunkCoord, err error) {
				if state.err == nil {
					state.err = fmt.Errorf("sceneformat: %s: %w", where, err)
				}
			},
		})
	}
	bl.Map = m
	bl.ChunkStreams = streams
	bl.chunks = state
	return nil
}

// readChunkFile fills ch, the empty chunk at coord of the tile layer named layer, with the tiles and alternative tile IDs of its chunk file, read through files, leaving it empty when the file does not exist. The file must hold the chunk at coord, of ch's size, placing only tiles and alternatives tileset (the YAML tileset at tilesetFile) has.
func readChunkFile(files FileResolver, chunks *TilemapChunksDoc, layer string, coord tilemap.ChunkCoord, ch *tilemap.Chunk, tileset *tilemap.TilesetDoc, tilesetFile string) error {
	p := chunks.ChunkFile(layer, coord)
	data, err := files.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read chunk file %q: %w", p, err)
	}
	loaded, err := tilemap.DecodeChunk(data, chunks.tilemapFormat())
	if err != nil {
		return loaderr.WithFile(err, p)
	}
	if loaded.Coord != coord {
		return fmt.Errorf("chunk file %q holds chunk (%d, %d), not (%d, %d)", p, loaded.Coord.X, loaded.Coord.Y, coord.X, coord.Y)
	}
	if loaded.Size != ch.Size {
		return fmt.Errorf("chunk file %q has size %d, but chunks size is %d", p, loaded.Size, ch.Size)
	}
	for i, gid := range loaded.Tiles {
		id := gid & tilemap.TileIDMask
		if id == 0 {
			continue
		}
		if !tileset.HasTile(int(id - 1)) {
			return fmt.Errorf("chunk file %q row %d column %d places tile %d, but tileset %q has %d tiles", p, i/ch.Size, i%ch.Size, id-1, tilesetFile, tileset.Count())
		}
		if alt := loaded.Alts[i]; alt > 0 && !tileset.HasAlternative(int(id-1), alt) {
			return fmt.Errorf("chunk file %q row %d column %d places tile %d alternative %d, which tileset %q does not define", p, i/ch.Size, i%ch.Size, id-1, alt, tilesetFile)
		}
	}
	copy(ch.Tiles, loaded.Tiles)
	ch.Alts = loaded.Alts
	return nil
}

// streamChunks loads the chunks of layer's streamed map (BuiltLayer.ChunkStreams) that the scene's view of the layer covers, with TilemapChunksDoc.Radius chunks around them, and unloads those beyond. It returns the first chunk file that failed to load since its last call, or nil.
func (s *BuiltScene) streamChunks(layer *BuiltLayer) error {
	st := layer.chunks
	if st == nil || layer.Map == nil || len(layer.ChunkStreams) == 0 {
		return nil
	}
	cx, cy, hx, hy, ok := s.chunkView(layer)
	if !ok {
		return nil
	}
	m := layer.Map
	center := core.Point{X: core.Points(cx), Y: core.Points(cy)}
	col, row := m.WorldToTile(center)
	cc, _, _ := tilemap.TileToChunk(col, row, st.doc.Size)
	radius := 0
	if hx > 0 || hy > 0 {
		for _, corner := range [4][2]float32{{cx - hx, cy - hy}, {cx + hx, cy - hy}, {cx - hx, cy + hy}, {cx + hx, cy + hy}} {
			col, row := m.WorldToTile(core.Point{X: core.Points(corner[0]), Y: core.Points(corner[1])})
			c, _, _ := tilemap.TileToChunk(col, row, st.doc.Size)
			radius = max(radius, absInt(c.X-cc.X), absInt(c.Y-cc.Y))
		}
	}
	radius = min(radius+st.doc.Radius, maxChunkViewRadius)
	for _, stream := range layer.ChunkStreams {
		stream.SetRadius(radius, radius+1)
		stream.Update(center)
	}
	err := st.err
	st.err = nil
	return err
}

// chunkView returns the centre (cx, cy) and half extents (hx, hy) of the axis-aligned rectangle the scene's view covers in the coordinates of layer's content, as Draw transforms them: the virtual viewport seen through the layer's camera (layerCameraParams, with its parallax, scroll limits, ignored zoom or rotation and followed viewport), then the layer's rotation and scale, for a layer that uses the camera, or the virtual viewport through the layer's offset, rotation and scale otherwise. A scene with no virtual size has no extent (hx and hy are 0). ok is false when the transform does not give a finite view.
func (s *BuiltScene) chunkView(layer *BuiltLayer) (cx, cy, hx, hy float32, ok bool) {
	var vw, vh float32
	if s.Doc != nil {
		vw, vh = s.Doc.VirtualWidth, s.Doc.VirtualHeight
	}
	scale := layer.effectiveScale()
	if !isFinite(scale) || scale == 0 || !isFinite(layer.Rotation) {
		return 0, 0, 0, 0, false
	}
	var px, py, zoom, rot float64
	if layer.usesCamera(s.Camera) {
		lc := s.layerCameraParams(layer, vw, vh)
		px, py = float64(lc.pcamX), float64(lc.pcamY)
		zoom, rot = float64(lc.zoom), float64(lc.rot-layer.Rotation)
	} else {
		px, py = float64(vw/2-layer.OffsetX), float64(vh/2-layer.OffsetY)
		zoom, rot = 1, float64(-layer.Rotation)
	}
	if layer.Rotation != 0 {
		sn, cs := math.Sincos(float64(-layer.Rotation))
		px, py = px*cs-py*sn, px*sn+py*cs
	}
	px /= float64(scale)
	py /= float64(scale)
	zoom *= math.Abs(float64(scale))
	if math.IsNaN(px) || math.IsInf(px, 0) || math.IsNaN(py) || math.IsInf(py, 0) {
		return 0, 0, 0, 0, false
	}
	if vw > 0 && vh > 0 && zoom > 0 && !math.IsInf(zoom, 0) {
		halfW, halfH := float64(vw)/2/zoom, float64(vh)/2/zoom
		sn, cs := math.Sincos(rot)
		ex := math.Abs(halfW*cs) + math.Abs(halfH*sn)
		ey := math.Abs(halfW*sn) + math.Abs(halfH*cs)
		if !math.IsNaN(ex) && !math.IsInf(ex, 0) && !math.IsNaN(ey) && !math.IsInf(ey, 0) {
			hx, hy = float32(ex), float32(ey)
		}
	}
	return float32(px), float32(py), hx, hy, true
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}
