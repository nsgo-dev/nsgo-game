package sceneformat

import (
	"bytes"
	"cmp"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

type sceneTileKey struct {
	layerName      string
	tileLayerIndex int
	col            int
	row            int
}

type sceneTileInstance struct {
	id           string
	origByID     map[string]*ObjectDoc
	expectedLive map[string]struct{}
}

type pendingSceneTile struct {
	layer          *BuiltLayer
	tileLayerIndex int
	col            int
	row            int
	cell           tilemap.TileCell
}

// LastSceneTileError returns the most recent error produced while instancing a scene tile at run time via Tilemap.SetTile, or nil.
func (s *BuiltScene) LastSceneTileError() error {
	if s == nil {
		return nil
	}
	return s.lastSceneTileErr
}

func (s *BuiltScene) persistenceScenePath() string {
	if s == nil {
		return ""
	}
	if s.PersistenceScenePath != "" {
		return s.PersistenceScenePath
	}
	if s.Doc != nil && s.Doc.Name != "" {
		return s.Doc.Name
	}
	return "scene"
}

// CaptureSceneTileState captures runtime changes (destroyed objects, moved transforms, and modified component fields)
// from all currently live scene-tile instances into s.Persistence under s.PersistenceScenePath.
// It is a no-op when s or s.Persistence is nil.
func (s *BuiltScene) CaptureSceneTileState() {
	if s == nil || s.Persistence == nil || len(s.sceneTileInstances) == 0 {
		return
	}
	recs := make([]*sceneTileInstance, 0, len(s.sceneTileInstances))
	for _, rec := range s.sceneTileInstances {
		if rec != nil {
			recs = append(recs, rec)
		}
	}
	slices.SortFunc(recs, func(a, b *sceneTileInstance) int {
		return cmp.Compare(a.id, b.id)
	})
	for _, rec := range recs {
		s.captureSceneTileState(rec)
	}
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
								cell := tilemap.TileCell{GID: gid, Alt: ch.AltAt(lc, lr)}
								if err := s.instantiateSceneTile(bl, li, baseCol+lc, row, cell); err != nil {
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
						cell := tilemap.TileCell{GID: gid, Alt: tl.AltAt(col, row)}
						if err := s.instantiateSceneTile(bl, li, col, row, cell); err != nil {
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

func (s *BuiltScene) instantiateSceneTile(bl *BuiltLayer, tileLayerIndex, col, row int, cell tilemap.TileCell) error {
	if s == nil || bl == nil || bl.Map == nil {
		return nil
	}
	st, ok := bl.Map.SceneTile(cell.GID)
	if !ok {
		return nil
	}
	id := sceneTileObjectID(bl, tileLayerIndex, col, row)

	var states map[string]save.ObjectState
	if s.Persistence != nil {
		if sp := s.persistenceScenePath(); sp != "" {
			states = s.Persistence.Scene(sp)
		}
	}
	if rootSt, ok := states[id]; ok && rootSt.Destroyed {
		return nil
	}

	tileDoc, err := s.loadSceneTileDoc(st.Scene)
	if err != nil {
		return err
	}
	resolver := wrapSceneTileResolver(s.sceneTileResolver)
	world, sig, compReg := s.activeSceneTileRuntime()

	// Prepare a working copy with overrides and alternative Z applied before instancing.
	workingDoc := tileDoc.Clone()
	if workingDoc.RefersToScenes() {
		resolved, err := resolveInstancedDoc(workingDoc, resolver, st.Scene, compReg)
		if err != nil {
			return fmt.Errorf("sceneformat: scene tile %q at %s: %w", st.Scene, id, err)
		}
		workingDoc = resolved
	}
	if len(st.Overrides) > 0 {
		if err := applySceneTileOverrides(workingDoc, st.Scene, st.Overrides); err != nil {
			return fmt.Errorf("sceneformat: scene tile %q at %s: %w", st.Scene, id, err)
		}
	}
	alt, hasAlt := bl.Map.TileAlternative(cell.GID, cell.Alt)
	if hasAlt && alt.Z != 0 {
		shiftSceneDocZ(workingDoc, alt.Z)
	}

	// Snapshot pre-persistence baseline object docs so unload/capture diffs against authored defaults.
	origByID := make(map[string]*ObjectDoc)
	for li := range workingDoc.Layers {
		WalkObjects(workingDoc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			cp := o.Clone()
			cp.ID = id + "/" + o.ID
			origByID[cp.ID] = &cp
			return true
		})
	}

	if len(states) > 0 {
		applySceneTilePersistence(workingDoc, id, states)
	}

	orig := bl.Map.TileOrigin(col, row)
	var layerOffX, layerOffY float32
	visible := true
	if tileLayerIndex >= 0 && tileLayerIndex < len(bl.Map.Layers) {
		tl := &bl.Map.Layers[tileLayerIndex]
		layerOffX, layerOffY = tl.OffsetX, tl.OffsetY
		visible = tl.Visible
	}
	cellX := float32(orig.X) + layerOffX
	cellY := float32(orig.Y) + layerOffY
	tw, th := bl.Map.TileWidth, bl.Map.TileHeight
	ax, ay := sceneTileAlignAnchor(st.Align, tw, th)
	extraX, extraY := st.OffsetX, st.OffsetY
	if hasAlt {
		extraX += alt.TextureOriginX
		extraY += alt.TextureOriginY
	}
	tx := cellX + ax + extraX
	ty := cellY + ay + extraY

	inst, err := s.Instantiate(workingDoc, resolver, InstanceOptions{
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

	var altFlags uint32
	if hasAlt {
		altFlags = alt.FlipFlags
	}
	flags := composeSceneTileFlipFlags(altFlags, cell.GID&tilemap.FlipMask)
	needSync := false
	if inst.Root != nil && inst.Root.Doc != nil {
		if flags != 0 {
			applySceneTileFlipAligned(inst.Root.Doc, cellX, cellY, tw, th, ax, ay, extraX, extraY, flags)
			needSync = true
		}
		if hasAlt && alt.Tinted {
			inst.Root.Doc.Modulate = formatHexColor(alt.Tint)
			needSync = true
		}
		if hasAlt && alt.Z != 0 {
			inst.Root.Doc.Z += alt.Z
		}
		if !visible {
			inst.Root.Doc.Visible = Bool(false)
			needSync = true
		}
		baselineRoot := inst.Root.Doc.Clone()
		origByID[id] = &baselineRoot

		if rootSt, ok := states[id]; ok {
			applyObjectStateToDoc(inst.Root.Doc, rootSt)
			needSync = true
		}
		if needSync {
			inst.Root.Sync()
			if world != nil && inst.Root.entity != entities.Zero && world.Alive(inst.Root.entity) {
				h := world.Hierarchy2D()
				var next entities.Transform2D
				if tr, ok := entities.Get[entities.Transform2D](world, inst.Root.entity); ok && tr != nil {
					next = *tr
				}
				next.X = inst.Root.Doc.X
				next.Y = inst.Root.Doc.Y
				next.Rotation = inst.Root.Doc.Rotation
				h.SetLocal(inst.Root.entity, next)
			}
		}
	}

	expectedLive := make(map[string]struct{})
	if inst.Root != nil {
		var collectLive func(bo *BuiltObject)
		collectLive = func(bo *BuiltObject) {
			if bo == nil {
				return
			}
			expectedLive[bo.ID] = struct{}{}
			for _, c := range bo.Children {
				collectLive(c)
			}
		}
		collectLive(inst.Root)
	}

	if s.sceneTileInstances == nil {
		s.sceneTileInstances = make(map[sceneTileKey]*sceneTileInstance)
	}
	s.sceneTileInstances[sceneTileKey{
		layerName:      bl.Name,
		tileLayerIndex: tileLayerIndex,
		col:            col,
		row:            row,
	}] = &sceneTileInstance{
		id:           id,
		origByID:     origByID,
		expectedLive: expectedLive,
	}
	return nil
}

func sceneTileAlignAnchor(align string, tw, th float32) (ax, ay float32) {
	switch align {
	case tilemap.SceneTileAlignCenter:
		return tw / 2, th / 2
	case tilemap.SceneTileAlignBottomCenter:
		return tw / 2, th
	default:
		return 0, 0
	}
}

func formatHexColor(c core.Color) string {
	r := uint8(c >> 24)
	g := uint8(c >> 16)
	b := uint8(c >> 8)
	a := uint8(c)
	if a == 0xff {
		return fmt.Sprintf("#%02x%02x%02x", r, g, b)
	}
	return fmt.Sprintf("#%02x%02x%02x%02x", r, g, b, a)
}

// composeSceneTileFlipFlags composes an alternative's flip flags (applied first) with a cell's flip flags (applied second) in D4.
func composeSceneTileFlipFlags(altFlags, cellFlags uint32) uint32 {
	altFlags &= tilemap.FlipMask
	cellFlags &= tilemap.FlipMask
	if altFlags == 0 {
		return cellFlags
	}
	if cellFlags == 0 {
		return altFlags
	}
	altD := altFlags&tilemap.FlipDiagonal != 0
	altH := altFlags&tilemap.FlipHorizontal != 0
	altV := altFlags&tilemap.FlipVertical != 0
	cellD := cellFlags&tilemap.FlipDiagonal != 0
	cellH := cellFlags&tilemap.FlipHorizontal != 0
	cellV := cellFlags&tilemap.FlipVertical != 0

	var outD, outH, outV bool
	if !cellD {
		outD = altD
		outH = altH != cellH
		outV = altV != cellV
	} else {
		outD = !altD
		outH = altV != cellH
		outV = altH != cellV
	}
	var out uint32
	if outH {
		out |= tilemap.FlipHorizontal
	}
	if outV {
		out |= tilemap.FlipVertical
	}
	if outD {
		out |= tilemap.FlipDiagonal
	}
	return out
}

func shiftSceneDocZ(doc *SceneDoc, dz int) {
	if doc == nil || dz == 0 {
		return
	}
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			o.Z += dz
			return true
		})
	}
}

func applySceneTileOverrides(doc *SceneDoc, scenePath string, overrides map[string]map[string]any) error {
	if doc == nil || len(overrides) == 0 {
		return nil
	}
	byID := make(map[string]*ObjectDoc)
	for li := range doc.Layers {
		indexObjects(doc.Layers[li].Objects, byID)
	}
	parsed := make(map[string]ObjectOverride, len(overrides))
	for _, targetID := range slices.Sorted(maps.Keys(overrides)) {
		if _, ok := byID[targetID]; !ok {
			return fmt.Errorf("scene tile %q overrides unknown object %q", scenePath, targetID)
		}
		rawBytes, err := yaml.Marshal(floatMap(overrides[targetID]))
		if err != nil {
			return fmt.Errorf("scene tile %q override %q: %w", scenePath, targetID, err)
		}
		dec := yaml.NewDecoder(bytes.NewReader(rawBytes))
		dec.KnownFields(true)
		var ov ObjectOverride
		if err := dec.Decode(&ov); err != nil {
			return fmt.Errorf("scene tile %q override %q: %w", scenePath, targetID, err)
		}
		parsed[targetID] = ov
	}
	ver := doc.Version
	if ver == 0 {
		ver = CurrentVersion
	}
	if err := validateOverrides(ver, []string{"overrides"}, fmt.Sprintf("scene tile %q overrides", scenePath), parsed); err != nil {
		return err
	}
	for _, targetID := range slices.Sorted(maps.Keys(parsed)) {
		ov := parsed[targetID]
		target := byID[targetID]
		savedComps := ov.Components
		ov.Components = nil
		ov.applyTo(target)
		if len(savedComps) > 0 {
			if target.Components == nil {
				target.Components = make(map[string]any, len(savedComps))
			}
			for compName, raw := range savedComps {
				if ovMap, ok := raw.(map[string]any); ok {
					if exMap, ok2 := target.Components[compName].(map[string]any); ok2 {
						merged := make(map[string]any, len(exMap)+len(ovMap))
						for k, v := range exMap {
							merged[k] = cloneAny(v)
						}
						for k, v := range ovMap {
							merged[k] = cloneAny(v)
						}
						target.Components[compName] = merged
						continue
					}
				}
				target.Components[compName] = cloneAny(raw)
			}
		}
	}
	return nil
}

func applySceneTilePersistence(doc *SceneDoc, prefix string, states map[string]save.ObjectState) {
	if doc == nil || len(states) == 0 {
		return
	}
	destroyed := make(map[string]struct{})
	for li := range doc.Layers {
		doc.Layers[li].Objects = applySceneTilePersistenceObjects(doc.Layers[li].Objects, prefix, states, destroyed)
	}
	if len(destroyed) > 0 && len(doc.Connections) > 0 {
		doc.Connections = slices.DeleteFunc(doc.Connections, func(c ConnectionDoc) bool {
			_, fromDead := destroyed[c.From]
			_, toDead := destroyed[c.To]
			return fromDead || toDead
		})
	}
}

func applySceneTilePersistenceObjects(objs []ObjectDoc, prefix string, states map[string]save.ObjectState, destroyed map[string]struct{}) []ObjectDoc {
	if len(objs) == 0 {
		return objs
	}
	kept := make([]ObjectDoc, 0, len(objs))
	for _, o := range objs {
		fullID := prefix + "/" + o.ID
		st, ok := states[fullID]
		if ok && st.Destroyed {
			markSubtreeDestroyed(&o, destroyed)
			continue
		}
		if ok {
			applyObjectStateToDoc(&o, st)
		}
		if len(o.Children) > 0 {
			o.Children = applySceneTilePersistenceObjects(o.Children, prefix, states, destroyed)
		}
		kept = append(kept, o)
	}
	return kept
}

func (s *BuiltScene) captureSceneTileState(rec *sceneTileInstance) {
	if s == nil || s.Persistence == nil || rec == nil {
		return
	}
	sp := s.persistenceScenePath()
	if sp == "" {
		return
	}
	world, _, _ := s.activeSceneTileRuntime()

	// If the root instance itself was freed/destroyed before unload, mark the root destroyed and skip child diffs.
	rootBO := s.Objects[rec.id]
	if rootBO.isDead() || (world != nil && rootBO.entity != entities.Zero && !world.Alive(rootBO.entity)) {
		s.Persistence.MarkDestroyed(sp, rec.id)
		return
	}

	for objID := range rec.expectedLive {
		orig := rec.origByID[objID]
		if orig == nil {
			continue
		}
		bo := s.Objects[objID]
		if bo.isDead() || (world != nil && bo.entity != entities.Zero && !world.Alive(bo.entity)) {
			s.Persistence.MarkDestroyed(sp, objID)
			continue
		}
		existing, _ := s.Persistence.Object(sp, objID)
		liveDoc := bo.Doc.Clone()
		if world != nil && bo.entity != entities.Zero && world.Alive(bo.entity) {
			if tr, ok := entities.Get[entities.Transform2D](world, bo.entity); ok && tr != nil {
				if tr.X != orig.X || tr.Y != orig.Y {
					liveDoc.X = tr.X
					liveDoc.Y = tr.Y
				}
				if tr.Rotation != orig.Rotation {
					liveDoc.Rotation = tr.Rotation
				}
			}
		}
		st, changed := diffObjectDocState(orig, &liveDoc, existing)
		if changed {
			s.Persistence.SetObject(sp, objID, st)
		}
	}
}

func applySceneTileFlipAligned(root *ObjectDoc, cellX, cellY, tw, th, ax, ay, extraX, extraY float32, flags uint32) {
	cx, cy := cellX+tw/2, cellY+th/2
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
	// Map local cell center (tw/2-ax, th/2-ay) back to world cell center (cx, cy), then add placement offset.
	cos, sin := float32(math.Cos(float64(rot))), float32(math.Sin(float64(rot)))
	lx, ly := (tw/2-ax)*sx, (th/2-ay)*sy
	root.X = cx - (cos*lx - sin*ly) + extraX
	root.Y = cy - (sin*lx + cos*ly) + extraY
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
	if rec, ok := s.sceneTileInstances[key]; ok {
		s.captureSceneTileState(rec)
		delete(s.sceneTileInstances, key)
		s.Free(rec.id)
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
			cell:           newCell,
		})
		return
	}
	if err := s.instantiateSceneTile(bl, tileLayerIndex, col, row, newCell); err != nil {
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
		// Only instantiate if the cell still holds the queued scene tile GID and Alt.
		if cur := pt.layer.Map.TileCellAt(pt.tileLayerIndex, pt.col, pt.row); cur != pt.cell {
			continue
		}
		if err := s.instantiateSceneTile(pt.layer, pt.tileLayerIndex, pt.col, pt.row, pt.cell); err != nil {
			s.lastSceneTileErr = err
		}
	}
}
