package sceneformat

import (
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

type sceneTileKey struct {
	layerName      string
	tileLayerIndex int
	col            int
	row            int
}

type pendingSceneTile struct {
	layer          *BuiltLayer
	tileLayerIndex int
	col            int
	row            int
	gid            uint32
}

// LastSceneTileError returns the most recent error produced while instancing a scene tile at run time via Tilemap.SetTile, or nil.
func (s *BuiltScene) LastSceneTileError() error {
	if s == nil {
		return nil
	}
	return s.lastSceneTileErr
}

func docHasTilesetFile(doc *SceneDoc) bool {
	if doc == nil {
		return false
	}
	for _, tm := range doc.Tilemaps {
		if tm != nil && tm.TilesetFile != "" {
			return true
		}
	}
	for i := range doc.Layers {
		if doc.Layers[i].Tilemap != nil && doc.Layers[i].Tilemap.TilesetFile != "" {
			return true
		}
	}
	return false
}

func sceneTileObjectID(bl *BuiltLayer, tileLayerIndex, col, row int) string {
	prefix := ""
	if bl != nil {
		prefix = bl.Name
		if bl.Map != nil && tileLayerIndex >= 0 && tileLayerIndex < len(bl.Map.Layers) && bl.Map.Layers[tileLayerIndex].Name != "" {
			prefix = bl.Map.Layers[tileLayerIndex].Name
		}
	}
	return fmt.Sprintf("%s/%d_%d", prefix, col, row)
}

// fileSceneResolver adapts an AssetResolver that implements FileResolver (but not SceneResolver) so Resolve/Instantiate can load scene tile files.
type fileSceneResolver struct {
	AssetResolver
	files FileResolver
}

func (r fileSceneResolver) Scene(p string) (*SceneDoc, error) {
	data, err := r.files.ReadFile(p)
	if err != nil {
		return nil, err
	}
	return ParseWith(data, ParseOptions{File: p})
}

func (r fileSceneResolver) Atlas(name string) (*sprite.Atlas, error) {
	return r.AssetResolver.Atlas(name)
}

func (r fileSceneResolver) ReadFile(p string) ([]byte, error) {
	return r.files.ReadFile(p)
}

func wrapSceneTileResolver(resolver AssetResolver) AssetResolver {
	if resolver == nil {
		return nil
	}
	if _, ok := resolver.(SceneResolver); ok {
		return resolver
	}
	if fr, ok := resolver.(FileResolver); ok {
		return fileSceneResolver{AssetResolver: resolver, files: fr}
	}
	return resolver
}

func (s *BuiltScene) loadSceneTileDoc(scenePath string) (*SceneDoc, error) {
	if s.sceneTileDocs != nil {
		if doc, ok := s.sceneTileDocs[scenePath]; ok {
			return doc, nil
		}
	}
	if s.sceneTileResolver == nil {
		return nil, fmt.Errorf("sceneformat: scene tile %q requires a SceneResolver or FileResolver (such as FSAssets)", scenePath)
	}
	var doc *SceneDoc
	var err error
	switch r := s.sceneTileResolver.(type) {
	case SceneResolver:
		doc, err = r.Scene(scenePath)
	case FileResolver:
		var data []byte
		data, err = r.ReadFile(scenePath)
		if err == nil {
			doc, err = ParseWith(data, ParseOptions{File: scenePath})
		}
	default:
		return nil, fmt.Errorf("sceneformat: scene tile %q requires a SceneResolver or FileResolver (such as FSAssets)", scenePath)
	}
	if err != nil {
		return nil, fmt.Errorf("sceneformat: scene tile %q: %w", scenePath, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("sceneformat: scene tile %q resolved to nil", scenePath)
	}
	if s.sceneTileDocs == nil {
		s.sceneTileDocs = make(map[string]*SceneDoc)
	}
	s.sceneTileDocs[scenePath] = doc
	return doc, nil
}

func (s *BuiltScene) activeSceneTileRuntime() (*entities.World, *Signals, *ComponentRegistry) {
	var sig *Signals
	switch {
	case s.Signals != nil:
		sig = s.Signals
	case s.ScreenSignals != nil:
		sig = s.ScreenSignals
	case len(s.boundSignals) > 0:
		sig = s.boundSignals[0]
	}
	if sig == nil {
		return nil, nil, nil
	}
	return sig.world, sig, sig.reg
}

func (s *BuiltScene) initSceneTiles() error {
	for _, bl := range s.Layers {
		if bl == nil || bl.Map == nil || !bl.Map.HasSceneTiles() {
			continue
		}
		m := bl.Map
		for li := range m.Layers {
			tl := &m.Layers[li]
			if tl.IsChunked() {
				for _, coord := range tl.ChunkCoords() {
					ch := tl.Chunk(coord)
					if ch == nil {
						continue
					}
					baseCol := coord.X * ch.Size
					baseRow := coord.Y * ch.Size
					for lr := range ch.Size {
						rowOff := lr * ch.Size
						row := baseRow + lr
						for lc := range ch.Size {
							idx := rowOff + lc
							if idx >= len(ch.Tiles) {
								continue
							}
							gid := ch.Tiles[idx]
							if gid == 0 {
								continue
							}
							if _, ok := m.SceneTile(gid); ok {
								if err := s.instantiateSceneTile(bl, li, baseCol+lc, row, gid); err != nil {
									return err
								}
							}
						}
					}
				}
				continue
			}
			lw, lh := tl.Width, tl.Height
			if lw <= 0 {
				lw = m.Width
			}
			if lh <= 0 {
				lh = m.Height
			}
			for row := range lh {
				rowStart := row * lw
				for col := range lw {
					idx := rowStart + col
					if idx >= len(tl.Data) {
						continue
					}
					gid := tl.Data[idx]
					if gid == 0 {
						continue
					}
					if _, ok := m.SceneTile(gid); ok {
						if err := s.instantiateSceneTile(bl, li, col, row, gid); err != nil {
							return err
						}
					}
				}
			}
		}

		layer := bl
		m.OnTileChange(func(layerIdx, col, row int, oldCell, newCell tilemap.TileCell) {
			s.onSceneTileChange(layer, layerIdx, col, row, oldCell, newCell)
		})
	}
	return nil
}

func (s *BuiltScene) instantiateSceneTile(bl *BuiltLayer, tileLayerIndex, col, row int, gid uint32) error {
	if s == nil || bl == nil || bl.Map == nil {
		return nil
	}
	st, ok := bl.Map.SceneTile(gid)
	if !ok {
		return nil
	}
	tileDoc, err := s.loadSceneTileDoc(st.Scene)
	if err != nil {
		return err
	}
	orig := bl.Map.TileOrigin(col, row)
	var offX, offY float32
	visible := true
	if tileLayerIndex >= 0 && tileLayerIndex < len(bl.Map.Layers) {
		tl := &bl.Map.Layers[tileLayerIndex]
		offX, offY = tl.OffsetX, tl.OffsetY
		visible = tl.Visible
	}
	tx := float32(orig.X) + offX
	ty := float32(orig.Y) + offY
	id := sceneTileObjectID(bl, tileLayerIndex, col, row)

	world, sig, compReg := s.activeSceneTileRuntime()
	inst, err := s.Instantiate(tileDoc, wrapSceneTileResolver(s.sceneTileResolver), InstanceOptions{
		Layer:      bl.Name,
		X:          tx,
		Y:          ty,
		Prefix:     id,
		Source:     st.Scene,
		World:      world,
		Signals:    sig,
		Components: compReg,
	})
	if err != nil {
		return fmt.Errorf("sceneformat: scene tile %q at %s: %w", st.Scene, id, err)
	}

	flags := gid & tilemap.FlipMask
	needSync := false
	if flags != 0 && inst.Root != nil && inst.Root.Doc != nil {
		applySceneTileFlip(inst.Root.Doc, tx, ty, bl.Map.TileWidth, bl.Map.TileHeight, flags)
		needSync = true
	}
	if !visible && inst.Root != nil && inst.Root.Doc != nil {
		inst.Root.Doc.Visible = Bool(false)
		needSync = true
	}
	if needSync {
		inst.Root.Sync()
	}

	if s.sceneTileInstances == nil {
		s.sceneTileInstances = make(map[sceneTileKey]string)
	}
	s.sceneTileInstances[sceneTileKey{
		layerName:      bl.Name,
		tileLayerIndex: tileLayerIndex,
		col:            col,
		row:            row,
	}] = id
	return nil
}

func applySceneTileFlip(root *ObjectDoc, tx, ty, tw, th float32, flags uint32) {
	cx, cy := tx+tw/2, ty+th/2
	var rot float32
	sx, sy := float32(1), float32(1)
	if flags&tilemap.FlipDiagonal != 0 {
		// Transpose (x, y) -> (y, x) is rotate +90deg then flip local Y: R(pi/2)*S(1,-1)*(x,y) = (y, x).
		rot = float32(math.Pi / 2)
		sy = -1
	}
	if flags&tilemap.FlipHorizontal != 0 {
		if flags&tilemap.FlipDiagonal != 0 {
			sy = -sy
		} else {
			sx = -sx
		}
	}
	if flags&tilemap.FlipVertical != 0 {
		if flags&tilemap.FlipDiagonal != 0 {
			sx = -sx
		} else {
			sy = -sy
		}
	}
	// Map cell center (tw/2, th/2) in local space back to (cx, cy) in world space.
	cos, sin := float32(math.Cos(float64(rot))), float32(math.Sin(float64(rot)))
	lx, ly := tw/2*sx, th/2*sy
	root.X = cx - (cos*lx - sin*ly)
	root.Y = cy - (sin*lx + cos*ly)
	root.Rotation = rot
	if sx != 1 {
		root.ScaleX = Float32(sx)
	}
	if sy != 1 {
		root.ScaleY = Float32(sy)
	}
}

func (s *BuiltScene) onSceneTileChange(bl *BuiltLayer, tileLayerIndex, col, row int, oldCell, newCell tilemap.TileCell) {
	if s == nil || bl == nil || bl.Map == nil {
		return
	}
	key := sceneTileKey{
		layerName:      bl.Name,
		tileLayerIndex: tileLayerIndex,
		col:            col,
		row:            row,
	}
	if existingID, ok := s.sceneTileInstances[key]; ok {
		delete(s.sceneTileInstances, key)
		s.Free(existingID)
	}
	if newCell.GID&tilemap.TileIDMask == 0 {
		return
	}
	if _, ok := bl.Map.SceneTile(newCell.GID); !ok {
		return
	}
	if s.stepping > 0 {
		s.pendingSceneTiles = append(s.pendingSceneTiles, pendingSceneTile{
			layer:          bl,
			tileLayerIndex: tileLayerIndex,
			col:            col,
			row:            row,
			gid:            newCell.GID,
		})
		return
	}
	if err := s.instantiateSceneTile(bl, tileLayerIndex, col, row, newCell.GID); err != nil {
		s.lastSceneTileErr = err
	}
}

func (s *BuiltScene) flushPendingSceneTiles() {
	if s == nil || len(s.pendingSceneTiles) == 0 {
		return
	}
	pending := s.pendingSceneTiles
	s.pendingSceneTiles = nil
	// Keep only the latest queued entry per cell so multiple SetTile calls during one Step never instantiate the same cell twice.
	handled := make(map[sceneTileKey]bool, len(pending))
	for i := len(pending) - 1; i >= 0; i-- {
		pt := pending[i]
		if pt.layer == nil || pt.layer.Map == nil {
			continue
		}
		key := sceneTileKey{
			layerName:      pt.layer.Name,
			tileLayerIndex: pt.tileLayerIndex,
			col:            pt.col,
			row:            pt.row,
		}
		if handled[key] {
			continue
		}
		handled[key] = true
		// Only instantiate if the cell still holds the queued scene tile GID.
		if cur := pt.layer.Map.TileAt(pt.tileLayerIndex, pt.col, pt.row); cur != pt.gid {
			continue
		}
		if err := s.instantiateSceneTile(pt.layer, pt.tileLayerIndex, pt.col, pt.row, pt.gid); err != nil {
			s.lastSceneTileErr = err
		}
	}
}
