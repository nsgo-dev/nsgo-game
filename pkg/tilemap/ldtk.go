package tilemap

import (
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// maxLDtkLayerTiles caps a single LDtk layer grid at 16,777,216 cells (64 MiB of uint32 GIDs), matching Tiled's maxTiledLayerTiles.
	maxLDtkLayerTiles = maxTiledLayerTiles
	// maxLDtkTotalTiles caps the total dense cells allocated across one LoadLDtk or LoadLDtkAll call, counting tile layers (uint32 GIDs) and IntGrid value grids (int32 values) alike (64 Mi cells, 256 MiB).
	maxLDtkTotalTiles = 64 << 20
)

// ErrLevelNotFound is the error, matched with errors.Is, that LoadLDtk and LoadLDtkWith return when the project has levels but none whose identifier is the one asked for. It sits under the *loaderr.Error that locates the problem, whose message is unchanged: level "<identifier>" not found.
var ErrLevelNotFound = errors.New("tilemap: level not found")

// LevelNeighbour describes one adjacent or overlapping level in a multi-level world (such as an LDtk project).
type LevelNeighbour struct {
	// Identifier is the neighbour level's identifier, resolved from the world's level list when available.
	Identifier string
	// IID is the neighbour level's LDtk instance ID (levelIid), when present.
	IID string
	// UID is the neighbour level's numeric LDtk UID (levelUid), when present.
	UID int
	// Dir is the direction from this level to the neighbour:
	// "n", "s", "e", "w", "ne", "nw", "se", "sw", "o" (overlapping), "<" (lower depth), or ">" (higher depth).
	Dir string
}

// LDtkOptions configures LoadLDtkWith, LoadLDtkAllWith, and LoadLDtkWorldWith.
type LDtkOptions struct {
	// ResolveImage maps an LDtk tileset or level background relative path into an ImageSource.
	// When nil, core.ImageSource{URI: relPath} is used.
	ResolveImage func(relPath string) core.ImageSource
	// LoadExternalLevel reads an external LDtk level file (.ldtkl) given the level's externalRelPath
	// relative to the .ldtk project file. Required when the project saves levels as separate files.
	LoadExternalLevel func(relPath string) ([]byte, error)
	// IntGridFlags maps LDtk IntGrid value identifiers or IntGrid value group identifiers
	// (case-insensitive) to TileFlags, overriding the built-in heuristic.
	// Mapping a name to 0 explicitly marks matching IntGrid cells non-colliding.
	IntGridFlags map[string]TileFlags
	// IntGridValueFlags maps positive numeric LDtk IntGrid values (1, 2, ...) directly to TileFlags,
	// taking precedence over IntGridFlags and the built-in heuristic.
	// Mapping a value to 0 explicitly marks matching IntGrid cells non-colliding.
	IntGridValueFlags map[int]TileFlags
}

// LoadLDtk parses an LDtk JSON project and builds a Tilemap for the level matching levelIdentifier (or the first level when levelIdentifier is empty).
//
// Tiles (gridTiles), AutoLayer (autoLayerTiles), IntGrid (intGridCsv kept as an IntGridLayer in Tilemap.IntGrids and mapped to TileSolid/TileFlags, plus optional autoLayerTiles), Entities (entityInstances mapped to ObjectLayer with IID and fieldInstances properties including typed EntityRef values), level backgrounds (bgRelPath, __bgPos, bgColor), layer parallax factors (defs.layers parallaxFactorX/Y), and per-tile alpha (a) are supported, including LDtk flip bits (bit 0 = FlipHorizontal, bit 1 = FlipVertical).
// Projects that store levels in separate .ldtkl files (externalLevels: true) require LoadLDtkWith and LDtkOptions.LoadExternalLevel.
// Layer parallax is measured from the level center, as in LDtk, through Tilemap.ParallaxOrigin; a layer's parallaxScaling is kept in its Properties and not applied.
// When multiple tiles occupy the same cell in a Tiles, AutoLayer, or IntGrid auto-layer, additional TileLayers named "<layer>#2", "<layer>#3", ... are emitted in LDtk's draw order so earlier tiles are preserved beneath later ones.
// Entity positions convert LDtk's pivot-relative px to top-left (X, Y) using __pivot (falling back to defs.entities pivotX/pivotY, or (0, 0) when omitted) and store the normalized anchor in Object.PivotX and Object.PivotY.
// Each tileset's enum tags (enumTags) fill Tileset.TileTags and its custom data (customData) fills Tileset.TileRawData, read per tile with Tilemap.TileTags and Tilemap.TileRawData.
// For Free and GridVania layouts, the returned Tilemap's Origin is set from the level's (worldX, worldY); LinearHorizontal and LinearVertical levels keep Origin (0, 0), as only LoadLDtkWorld places them contiguously. Neighbours are populated from __neighbours.
// Layers may have different __gridSize values. The map's cell size is the finest grid among layers that draw tiles, counting an IntGrid layer whose definition has an auto-layer tileset (or, in a level with none, the finest IntGrid grid), and its dimensions follow the level's pixel size. A coarser tile layer's tiles go in the bottom-left map cell of their footprint, where the renderer anchors a tile taller than one cell, and each IntGrid cell, shifted by __pxTotalOffsetX and __pxTotalOffsetY (rounded to whole map cells for a layer at least as coarse as the map), sets the flags of every map cell it overlaps, so a finer collision layer merges its sub-cells into map cells. A grid layer whose grid size is neither a multiple nor a divisor of the map's is a load error.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile.
func LoadLDtk(data []byte, levelIdentifier string, resolveImage func(relPath string) core.ImageSource) (*Tilemap, error) {
	return LoadLDtkWith(data, levelIdentifier, LDtkOptions{ResolveImage: resolveImage})
}

// LoadLDtkWith parses an LDtk JSON project with opts (including custom IntGrid-to-TileFlags mappings, such as those produced by project.File.LDtkOptions)
// and builds a Tilemap for the level matching levelIdentifier (or the first level when levelIdentifier is empty).
func LoadLDtkWith(data []byte, levelIdentifier string, opts LDtkOptions) (*Tilemap, error) {
	m, err := loadLDtk(data, levelIdentifier, opts)
	return m, loaderr.LocateJSON(err, "", data, fixLDtk)
}

// fixLDtk is the fix for an LDtk project error that has no more specific one.
const fixLDtk = "correct the project in LDtk and save it again"

func loadLDtk(data []byte, levelIdentifier string, opts LDtkOptions) (*Tilemap, error) {
	var proj ldtkProject
	if err := json.Unmarshal(data, &proj); err != nil {
		return nil, err
	}
	if len(proj.Levels) > 0 {
		index := 0
		if levelIdentifier != "" {
			index = -1
			for i := range proj.Levels {
				if proj.Levels[i].Identifier == levelIdentifier {
					index = i
					break
				}
			}
			if index < 0 {
				return nil, levelNotFound("levels", levelIdentifier)
			}
		}
		var totalTiles int
		return buildLDtkLevel(&proj, proj.Levels, ldtkTilemapOrigin(&proj.Levels[index], proj.WorldLayout), "levels", index, opts, &totalTiles)
	}
	if len(proj.Worlds) > 0 {
		for wi := range proj.Worlds {
			w := &proj.Worlds[wi]
			for li := range w.Levels {
				if levelIdentifier == "" || w.Levels[li].Identifier == levelIdentifier {
					var totalTiles int
					return buildLDtkLevel(&proj, w.Levels, ldtkTilemapOrigin(&w.Levels[li], w.WorldLayout), loaderr.Path("worlds", wi, "levels"), li, opts, &totalTiles)
				}
			}
		}
		if levelIdentifier != "" {
			return nil, levelNotFound("worlds", levelIdentifier)
		}
	}
	return nil, loaderr.Errorf("levels", "add a level to the project in LDtk", "project contains no levels")
}

// levelNotFound is the error for a level identifier that the project at field does not hold, wrapping ErrLevelNotFound.
func levelNotFound(field, identifier string) *loaderr.Error {
	return &loaderr.Error{Field: field, Problem: fmt.Sprintf("level %q not found", identifier), Fix: "pass the identifier of a level in the project, or an empty one for the first level", Err: ErrLevelNotFound}
}

// LoadLDtkAll parses an LDtk JSON project and builds a Tilemap for every level, keyed by level identifier.
// For Free and GridVania layouts, each Tilemap carries its world Origin (worldX, worldY); for LinearHorizontal and LinearVertical layouts, levels are placed contiguously from (0, 0); Neighbours are populated from __neighbours.
// Its errors are *loaderr.Error values, as LoadLDtk's are.
func LoadLDtkAll(data []byte, resolveImage func(relPath string) core.ImageSource) (map[string]*Tilemap, error) {
	return LoadLDtkAllWith(data, LDtkOptions{ResolveImage: resolveImage})
}

// LoadLDtkAllWith parses an LDtk JSON project with opts and builds a Tilemap for every level, keyed by level identifier.
func LoadLDtkAllWith(data []byte, opts LDtkOptions) (map[string]*Tilemap, error) {
	out, err := loadLDtkAll(data, opts)
	return out, loaderr.LocateJSON(err, "", data, fixLDtk)
}

func loadLDtkAll(data []byte, opts LDtkOptions) (map[string]*Tilemap, error) {
	var proj ldtkProject
	if err := json.Unmarshal(data, &proj); err != nil {
		return nil, err
	}
	var totalTiles int
	if len(proj.Levels) > 0 {
		out := make(map[string]*Tilemap, len(proj.Levels))
		for i := range proj.Levels {
			m, err := buildLDtkLevel(&proj, proj.Levels, ldtkTilemapOrigin(&proj.Levels[i], proj.WorldLayout), "levels", i, opts, &totalTiles)
			if err != nil {
				return nil, err
			}
			out[proj.Levels[i].Identifier] = m
		}
		return out, nil
	}
	out := make(map[string]*Tilemap)
	for wi := range proj.Worlds {
		w := &proj.Worlds[wi]
		levelsPath := loaderr.Path("worlds", wi, "levels")
		for li := range w.Levels {
			m, err := buildLDtkLevel(&proj, w.Levels, ldtkTilemapOrigin(&w.Levels[li], w.WorldLayout), levelsPath, li, opts, &totalTiles)
			if err != nil {
				return nil, err
			}
			out[w.Levels[li].Identifier] = m
		}
	}
	return out, nil
}

// LoadLDtkWorld parses an LDtk JSON project (.ldtk) into a LevelWorld whose levels carry their world Origin, pixel Bounds, WorldDepth, and Neighbours list, and load lazily into *Tilemap values on demand.
//
// An empty worldIdentifier selects the project's top-level levels (or the sole world when multi-worlds has one entry); a multi-world project with multiple worlds names the world by its identifier.
// Free and GridVania (or omitted, defaulting to Free) place levels at (worldX, worldY); LinearHorizontal and LinearVertical place levels contiguously along X or Y starting at (0, 0).
//
// Its errors are *loaderr.Error values, as LoadLDtk's are.
func LoadLDtkWorld(data []byte, worldIdentifier string, resolveImage func(relPath string) core.ImageSource) (*LevelWorld, error) {
	return LoadLDtkWorldWith(data, worldIdentifier, LDtkOptions{ResolveImage: resolveImage})
}

// LoadLDtkWorldWith parses an LDtk JSON project (.ldtk) into a LevelWorld using opts (including custom IntGrid-to-TileFlags mappings).
func LoadLDtkWorldWith(data []byte, worldIdentifier string, opts LDtkOptions) (*LevelWorld, error) {
	w, err := loadLDtkWorld(data, worldIdentifier, opts)
	return w, loaderr.LocateJSON(err, "", data, fixLDtk)
}

func loadLDtkWorld(data []byte, worldIdentifier string, opts LDtkOptions) (*LevelWorld, error) {
	var proj ldtkProject
	if err := json.Unmarshal(data, &proj); err != nil {
		return nil, err
	}

	var (
		worldName   string
		layout      *string
		levels      []ldtkLevel
		levelsPath  string
		layoutField string
	)

	if worldIdentifier == "" && len(proj.Levels) > 0 {
		layout = proj.WorldLayout
		levels = proj.Levels
		levelsPath = "levels"
		layoutField = "worldLayout"
	} else if len(proj.Worlds) > 0 {
		wi := -1
		if worldIdentifier == "" {
			if len(proj.Worlds) == 1 {
				wi = 0
			} else {
				return nil, loaderr.Errorf("worlds", "pass the identifier of one of the project's worlds to LoadLDtkWorld", "LDtk project has %d worlds; name one", len(proj.Worlds))
			}
		} else {
			for i := range proj.Worlds {
				if proj.Worlds[i].Identifier == worldIdentifier {
					wi = i
					break
				}
			}
			if wi < 0 {
				return nil, loaderr.Errorf("worlds", "pass the identifier of a world defined in the LDtk project", "world %q not found", worldIdentifier)
			}
		}
		worldName = proj.Worlds[wi].Identifier
		layout = proj.Worlds[wi].WorldLayout
		levels = proj.Worlds[wi].Levels
		levelsPath = loaderr.Path("worlds", wi, "levels")
		layoutField = loaderr.Path("worlds", wi, "worldLayout")
	} else if worldIdentifier != "" {
		return nil, loaderr.Errorf("worlds", "pass an empty world identifier for a single-world LDtk project, or enable multi-worlds in LDtk", "world %q not found", worldIdentifier)
	} else {
		return nil, loaderr.Errorf("levels", "add a level to the project in LDtk", "project contains no levels")
	}

	if !isSupportedLDtkWorldLayout(layout) {
		return nil, &loaderr.Error{
			Field:    layoutField,
			Problem:  fmt.Sprintf("unsupported LDtk world layout %q", *layout),
			Expected: `"Free", "GridVania", "LinearHorizontal", or "LinearVertical"`,
			Fix:      "set the world layout to Free, GridVania, LinearHorizontal, or LinearVertical in LDtk",
		}
	}
	if len(levels) == 0 {
		return nil, loaderr.Errorf(levelsPath, "add a level to the world in LDtk", "world contains no levels")
	}

	layoutName := "Free"
	if layout != nil && *layout != "" {
		layoutName = *layout
	}

	rawCopy := append([]byte(nil), data...)
	world := &LevelWorld{
		Name:   worldName,
		Layout: layoutName,
		Levels: make([]WorldLevel, len(levels)),
	}
	var linearCursor int64
	for i := range levels {
		lvl := &levels[i]
		if lvl.PxWid < 0 {
			return nil, loaderr.Errorf(loaderr.Join(levelsPath, i, "pxWid"), "set the level's pixel width to 0 or more in LDtk", "level %q pixel width %d must be non-negative", lvl.Identifier, lvl.PxWid)
		}
		if lvl.PxHei < 0 {
			return nil, loaderr.Errorf(loaderr.Join(levelsPath, i, "pxHei"), "set the level's pixel height to 0 or more in LDtk", "level %q pixel height %d must be non-negative", lvl.Identifier, lvl.PxHei)
		}
		var origin core.Point
		switch layoutName {
		case "LinearHorizontal":
			origin = core.Point{X: core.Points(linearCursor), Y: 0}
			if int64(lvl.PxWid) <= math.MaxInt64-linearCursor {
				linearCursor += int64(lvl.PxWid)
			} else {
				linearCursor = math.MaxInt64
			}
		case "LinearVertical":
			origin = core.Point{X: 0, Y: core.Points(linearCursor)}
			if int64(lvl.PxHei) <= math.MaxInt64-linearCursor {
				linearCursor += int64(lvl.PxHei)
			} else {
				linearCursor = math.MaxInt64
			}
		default:
			origin = core.Point{X: core.Points(lvl.WorldX), Y: core.Points(lvl.WorldY)}
		}
		neighbours := resolveLDtkNeighbours(levels, lvl)
		idx := i
		world.Levels[i] = WorldLevel{
			ID:         lvl.Identifier,
			IID:        lvl.IID,
			UID:        lvl.UID,
			Origin:     origin,
			Bounds:     core.Bounds{Origin: origin, Size: core.Size{Width: core.Points(lvl.PxWid), Height: core.Points(lvl.PxHei)}},
			WorldDepth: lvl.WorldDepth,
			Neighbours: neighbours,
			Load: func() (*Tilemap, error) {
				var totalTiles int
				m, err := buildLDtkLevel(&proj, levels, origin, levelsPath, idx, opts, &totalTiles)
				return m, loaderr.LocateJSON(err, "", rawCopy, fixLDtk)
			},
		}
	}
	return world, nil
}

func isSupportedLDtkWorldLayout(layout *string) bool {
	if layout == nil || *layout == "" {
		return true
	}
	switch *layout {
	case "Free", "GridVania", "LinearHorizontal", "LinearVertical":
		return true
	default:
		return false
	}
}

// ldtkTilemapOrigin is the Origin LoadLDtk and LoadLDtkAll give lvl: its (worldX, worldY) for Free and GridVania (or omitted) layouts, and (0, 0) for linear layouts, which only LoadLDtkWorld places contiguously.
func ldtkTilemapOrigin(lvl *ldtkLevel, layout *string) core.Point {
	if layout == nil || *layout == "" || *layout == "Free" || *layout == "GridVania" {
		return core.Point{X: core.Points(lvl.WorldX), Y: core.Points(lvl.WorldY)}
	}
	return core.Point{}
}

func resolveLDtkNeighbours(levels []ldtkLevel, lvl *ldtkLevel) []LevelNeighbour {
	if len(lvl.Neighbours) == 0 {
		return nil
	}
	byIID := make(map[string]*ldtkLevel, len(levels))
	byUID := make(map[int]*ldtkLevel, len(levels))
	for i := range levels {
		l := &levels[i]
		if l.IID != "" {
			byIID[l.IID] = l
		}
		byUID[l.UID] = l
	}
	out := make([]LevelNeighbour, len(lvl.Neighbours))
	for i, n := range lvl.Neighbours {
		ln := LevelNeighbour{
			IID: n.LevelIID,
			Dir: n.Dir,
		}
		if n.LevelUID != nil {
			ln.UID = *n.LevelUID
		}
		var target *ldtkLevel
		if n.LevelIID != "" {
			target = byIID[n.LevelIID]
		}
		if target == nil && n.LevelUID != nil {
			target = byUID[*n.LevelUID]
		}
		if target != nil {
			ln.Identifier = target.Identifier
			if ln.IID == "" {
				ln.IID = target.IID
			}
			if n.LevelUID == nil {
				ln.UID = target.UID
			}
		}
		out[i] = ln
	}
	return out
}

func isLDtkGridLayer(typ string) bool {
	return typ == "Tiles" || typ == "AutoLayer" || typ == "IntGrid"
}

// buildLDtkLevel builds levels[index].
func buildLDtkLevel(proj *ldtkProject, levels []ldtkLevel, origin core.Point, levelsPath string, index int, opts LDtkOptions, totalTiles *int) (*Tilemap, error) {
	resolveImage := opts.ResolveImage
	resolvedLvl := levels[index]
	lvl := &resolvedLvl
	projAt := loaderr.Join(levelsPath, index)
	at := projAt

	var extFile string
	var extData []byte
	if lvl.ExternalRelPath != "" && len(lvl.LayerInstances) == 0 {
		if err := validateLDtkExternalRelPath(lvl.ExternalRelPath); err != nil {
			return nil, loaderr.Errorf(
				loaderr.Join(projAt, "externalRelPath"),
				"use a relative slash-separated path inside the project directory for externalRelPath",
				"invalid external level path %q: %w",
				lvl.ExternalRelPath,
				err,
			)
		}
		if opts.LoadExternalLevel == nil {
			return nil, loaderr.Errorf(
				loaderr.Join(projAt, "externalRelPath"),
				"pass LDtkOptions.LoadExternalLevel to LoadLDtkWith, LoadLDtkAllWith, or LoadLDtkWorldWith, or disable external levels in LDtk",
				"level %q stores its layers in external file %q, which requires LDtkOptions.LoadExternalLevel",
				lvl.Identifier,
				lvl.ExternalRelPath,
			)
		}
		rawExt, err := opts.LoadExternalLevel(lvl.ExternalRelPath)
		if err != nil {
			return nil, loaderr.Errorf(
				loaderr.Join(projAt, "externalRelPath"),
				"ensure the external .ldtkl file exists at the path relative to the .ldtk project",
				"read external level %q: %w",
				lvl.ExternalRelPath,
				err,
			)
		}
		var extLvl ldtkLevel
		if err := json.Unmarshal(rawExt, &extLvl); err != nil {
			return nil, loaderr.LocateJSON(err, lvl.ExternalRelPath, rawExt, fixLDtk)
		}
		mergeExternalLDtkLevel(lvl, &extLvl)
		extFile = lvl.ExternalRelPath
		extData = rawExt
		at = ""
	} else if proj.ExternalLevels && lvl.LayerInstances == nil && lvl.ExternalRelPath == "" {
		return nil, loaderr.Errorf(
			loaderr.Join(projAt, "externalRelPath"),
			"re-save the project in LDtk so every external level has an externalRelPath",
			"level %q has no externalRelPath while externalLevels is true",
			lvl.Identifier,
		)
	}

	locateLevelErr := func(err error) error {
		if err == nil || extFile == "" {
			return err
		}
		return loaderr.LocateJSON(err, extFile, extData, fixLDtk)
	}

	defaultGrid := proj.DefaultGridSize
	if defaultGrid <= 0 {
		for _, li := range lvl.LayerInstances {
			if li.GridSize > 0 {
				defaultGrid = li.GridSize
				break
			}
		}
	}
	if defaultGrid <= 0 {
		return nil, locateLevelErr(loaderr.Errorf(at, "set the project's default grid size, or a layer's grid size, above 0 in LDtk", "level %q has no positive grid size", lvl.Identifier))
	}
	if lvl.PxWid < 0 {
		return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(at, "pxWid"), "set the level's pixel width to 0 or more in LDtk", "level %q pixel width %d must be non-negative", lvl.Identifier, lvl.PxWid))
	}
	if lvl.PxHei < 0 {
		return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(at, "pxHei"), "set the level's pixel height to 0 or more in LDtk", "level %q pixel height %d must be non-negative", lvl.Identifier, lvl.PxHei))
	}

	// gridSize is the map's cell size: every layer is converted onto it, so a layer with a different __gridSize keeps its pixel extent instead of its cell count.
	gridSize := ldtkMapGridSize(lvl.LayerInstances, proj.Defs.Layers, defaultGrid)
	mapW := lvl.PxWid / gridSize
	mapH := lvl.PxHei / gridSize
	if mapW > 0 && mapH > 0 && mapW > math.MaxInt/mapH {
		return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(at, "pxWid"), "reduce the level dimensions or increase the grid size in LDtk", "level %q grid size %dx%d overflows", lvl.Identifier, mapW, mapH))
	}

	// Validate explicit layer dimensions and grid sizes before merging them into the level grid size.
	for i, li := range lvl.LayerInstances {
		layerAt := loaderr.Join(at, "layerInstances", i)
		if li.CWid < 0 {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "set the layer's grid width to 0 or more in LDtk", "layer %q width %d must be non-negative", li.Identifier, li.CWid))
		}
		if li.CHei < 0 {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cHei"), "set the layer's grid height to 0 or more in LDtk", "layer %q height %d must be non-negative", li.Identifier, li.CHei))
		}
		lg := ldtkLayerGridSize(li, defaultGrid)
		if isLDtkGridLayer(li.Type) {
			if li.CWid > 0 && li.CHei > 0 {
				if li.CWid > math.MaxInt/li.CHei {
					return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce the layer dimensions in LDtk", "layer %q size %dx%d overflows", li.Identifier, li.CWid, li.CHei))
				}
				if cells := li.CWid * li.CHei; cells > maxLDtkLayerTiles {
					return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce the layer dimensions in LDtk", "layer %q size %dx%d (%d cells) exceeds maximum allowed layer size (%d cells)", li.Identifier, li.CWid, li.CHei, cells, maxLDtkLayerTiles))
				}
			}
			if lg%gridSize != 0 && gridSize%lg != 0 {
				return nil, locateLevelErr(&loaderr.Error{
					Field:    loaderr.Join(layerAt, "__gridSize"),
					Problem:  fmt.Sprintf("layer %q grid size %d px does not divide evenly into the level's %d px map grid", li.Identifier, lg, gridSize),
					Expected: fmt.Sprintf("a multiple or a divisor of %d", gridSize),
					Fix:      fmt.Sprintf("set the layer's grid size in LDtk to a multiple or a divisor of %d px", gridSize),
				})
			}
		}
		cw, okW := ldtkCellsOnGrid(li.CWid, lg, gridSize)
		ch, okH := ldtkCellsOnGrid(li.CHei, lg, gridSize)
		if !okW || !okH {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce the layer dimensions in LDtk", "layer %q size %dx%d at %d px overflows", li.Identifier, li.CWid, li.CHei, lg))
		}
		if cw > mapW {
			mapW = cw
		}
		if ch > mapH {
			mapH = ch
		}
	}

	// Validate each grid layer's effective dimensions, both in its own cells and on the map grid, and its intGridCsv length before allocating any tile buffers.
	layerGrids := make([]ldtkLayerGrid, len(lvl.LayerInstances))
	for i, li := range lvl.LayerInstances {
		if !isLDtkGridLayer(li.Type) {
			continue
		}
		layerAt := loaderr.Join(at, "layerInstances", i)
		lg := ldtkLayerGridSize(li, defaultGrid)
		lw, lh := li.CWid, li.CHei
		okW, okH := true, true
		if lw == 0 {
			lw, okW = ldtkCellsOnGrid(mapW, gridSize, lg)
		}
		if lh == 0 {
			lh, okH = ldtkCellsOnGrid(mapH, gridSize, lg)
		}
		if !okW || !okH {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce the layer or level dimensions in LDtk", "layer %q size at %d px overflows", li.Identifier, lg))
		}
		if lw <= 0 {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "give the layer or level a positive grid width in LDtk", "layer %q effective width %d must be positive", li.Identifier, lw))
		}
		if lh <= 0 {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cHei"), "give the layer or level a positive grid height in LDtk", "layer %q effective height %d must be positive", li.Identifier, lh))
		}
		if lw > math.MaxInt/lh {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce the layer or level dimensions in LDtk", "layer %q size %dx%d overflows", li.Identifier, lw, lh))
		}
		cells := lw * lh
		if cells > maxLDtkLayerTiles {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce the layer or level dimensions in LDtk", "layer %q size %dx%d (%d cells) exceeds maximum allowed layer size (%d cells)", li.Identifier, lw, lh, cells, maxLDtkLayerTiles))
		}
		if li.Type == "IntGrid" && len(li.IntGridCSV) > cells {
			return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "intGridCsv"), "re-save the project in LDtk so intGridCsv has at most __cWid * __cHei cells", "layer %q intGridCsv has %d cells, more than %dx%d (%d)", li.Identifier, len(li.IntGridCSV), lw, lh, cells))
		}
		// A layer coarser than the map covers scale x scale map cells per layer cell; one at least as fine covers part of one, so it is not scaled.
		scale := 1
		if lg > gridSize {
			scale = lg / gridSize
		}
		if scale > 1 {
			if lw > math.MaxInt/scale || lh > math.MaxInt/scale || lw*scale > math.MaxInt/(lh*scale) || lw*scale*lh*scale > maxLDtkLayerTiles {
				return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce the layer dimensions in LDtk", "layer %q size %dx%d at %d px covers more than the maximum allowed layer size (%d cells) on the level's %d px map grid", li.Identifier, lw, lh, lg, maxLDtkLayerTiles, gridSize))
			}
		}
		layerGrids[i] = ldtkLayerGrid{grid: lg, w: lw, h: lh, scale: scale}
	}
	if mapW > 0 && mapH > 0 && mapW > math.MaxInt/mapH {
		return nil, locateLevelErr(loaderr.Errorf(at, "reduce the level or layer dimensions in LDtk", "level %q size %dx%d overflows", lvl.Identifier, mapW, mapH))
	}

	props, err := parseLDtkFields(lvl.FieldInstances, loaderr.Join(at, "fieldInstances"))
	if err != nil {
		return nil, locateLevelErr(err)
	}

	bgColorHex := lvl.BgColor
	if bgColorHex == "" {
		bgColorHex = lvl.EffectiveBgColor
	}
	if bgColorHex == "" {
		bgColorHex = proj.DefaultLevelBgColor
	}
	var bgColor core.Color
	if bgColorHex != "" {
		if parsed, ok := parseTiledColor(bgColorHex); ok {
			bgColor = parsed
		}
	}

	m := &Tilemap{
		Width:           mapW,
		Height:          mapH,
		TileWidth:       float32(gridSize),
		TileHeight:      float32(gridSize),
		Origin:          origin,
		Properties:      props,
		BackgroundColor: bgColor,
		Neighbours:      resolveLDtkNeighbours(levels, lvl),
		// LDtk measures parallax from the level center: a layer sits unshifted when the camera centers on its level.
		ParallaxOrigin: &core.Point{X: core.Points(lvl.PxWid) / 2, Y: core.Points(lvl.PxHei) / 2},
	}

	if lvl.BgRelPath != "" {
		m.addImageLayer(buildLDtkBackgroundLayer(lvl, bgColorHex, resolveImage))
	}

	// Build tilesets from defs.tilesets with sequential non-overlapping FirstGIDs.
	tilesetsByUID := make(map[int]*Tileset, len(proj.Defs.Tilesets))
	tilesetDefsByUID := make(map[int]ldtkTilesetDef, len(proj.Defs.Tilesets))
	var nextGID uint64 = 1
	for ti, def := range proj.Defs.Tilesets {
		tw := def.TileGridSize
		if tw <= 0 {
			tw = defaultGrid
		}
		cols := def.CWid
		rows := def.CHei
		if cols < 0 {
			cols = 0
		}
		if rows < 0 {
			rows = 0
		}
		step := int64(tw) + int64(def.Spacing)
		if cols == 0 && def.PxWid > 0 && step > 0 {
			if n := (int64(def.PxWid) - 2*int64(def.Padding) + int64(def.Spacing)) / step; n > 0 && n <= math.MaxInt {
				cols = int(n)
			}
		}
		if rows == 0 && def.PxHei > 0 && step > 0 {
			if n := (int64(def.PxHei) - 2*int64(def.Padding) + int64(def.Spacing)) / step; n > 0 && n <= math.MaxInt {
				rows = int(n)
			}
		}
		tileCount := 1
		if cols > 0 && rows > 0 {
			if cols > int(TileIDMask)/rows {
				return nil, loaderr.Errorf(loaderr.Path("defs", "tilesets", ti, "__cWid"), "reduce the tileset grid dimensions in LDtk", "tileset %q size %dx%d exceeds maximum tile ID range", def.Identifier, cols, rows)
			}
			tileCount = cols * rows
		}
		if nextGID > uint64(TileIDMask) || uint64(tileCount) > uint64(TileIDMask)-nextGID+1 {
			return nil, loaderr.Errorf(loaderr.Path("defs", "tilesets", ti), "reduce tileset tile counts in LDtk", "tileset %q firstgid overflows tile ID range", def.Identifier)
		}

		var img core.ImageSource
		if def.RelPath != "" {
			if resolveImage != nil {
				img = resolveImage(def.RelPath)
			} else {
				img = core.ImageSource{URI: def.RelPath}
			}
		}

		ts := &Tileset{
			Name:       def.Identifier,
			FirstGID:   uint32(nextGID),
			Image:      img,
			TileWidth:  float32(tw),
			TileHeight: float32(tw),
			Columns:    cols,
			TileCount:  tileCount,
			Spacing:    float32(def.Spacing),
			Margin:     float32(def.Padding),
		}
		if err := applyLDtkTileMetadata(ts, def, loaderr.Path("defs", "tilesets", ti)); err != nil {
			return nil, err
		}
		m.Tilesets = append(m.Tilesets, ts)
		tilesetsByUID[def.UID] = ts
		tilesetDefsByUID[def.UID] = def
		nextGID += uint64(tileCount)
	}

	// Count stacked tile depths and enforce the cumulative dense buffer budget (tile layers plus IntGrid value grids) before allocating any layer buffers.
	layerDepths := make([]int, len(lvl.LayerInstances))
	for i, li := range lvl.LayerInstances {
		allocatesTiles := ldtkLayerAllocatesTiles(li)
		if !allocatesTiles && li.Type != "IntGrid" {
			continue
		}
		lg := layerGrids[i]
		lw, lh := lg.mapWidth(), lg.mapHeight()
		depth := 0
		if allocatesTiles {
			ts, def := resolveLDtkLayerTileset(li, tilesetsByUID, tilesetDefsByUID)
			depth = countLDtkTileStackDepth(ldtkLayerTiles(li), lg, ts, def)
			layerDepths[i] = depth
		}
		// An IntGrid layer also keeps one dense value grid (IntGridLayer.Values) on its own grid, while tile buffers are on the map grid.
		valueCells := 0
		if li.Type == "IntGrid" {
			valueCells = lg.w * lg.h
		}
		if totalTiles != nil {
			cells := lw * lh
			remaining := maxLDtkTotalTiles - *totalTiles
			if valueCells > remaining || (depth > 0 && cells > (remaining-valueCells)/depth) {
				layerAt := loaderr.Join(at, "layerInstances", i)
				if depth > 1 {
					return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce layer dimensions, tile stack depth, or load levels lazily with LoadLDtkWorld", "layer %q size %dx%d with stack depth %d exceeds maximum total tile allocation (%d cells)", li.Identifier, lw, lh, depth, maxLDtkTotalTiles))
				}
				return nil, locateLevelErr(loaderr.Errorf(loaderr.Join(layerAt, "__cWid"), "reduce layer dimensions or load levels lazily with LoadLDtkWorld", "layer %q size %dx%d exceeds maximum total tile allocation (%d cells)", li.Identifier, lw, lh, maxLDtkTotalTiles))
			}
			*totalTiles += cells*depth + valueCells
		}
	}

	entityDefsByUID := make(map[int]ldtkEntityDef, len(proj.Defs.Entities))
	for _, edef := range proj.Defs.Entities {
		entityDefsByUID[edef.UID] = edef
	}

	// Index layer definitions (for parallax and IntGrid value definitions) by UID and identifier.
	layerDefsByUID := make(map[int]ldtkLayerDef, len(proj.Defs.Layers))
	layerDefsByName := make(map[string]ldtkLayerDef, len(proj.Defs.Layers))
	intGridDefsByUID := make(map[int]map[int32]IntGridValueDef, len(proj.Defs.Layers))
	intGridDefsByName := make(map[string]map[int32]IntGridValueDef, len(proj.Defs.Layers))
	for di, ldef := range proj.Defs.Layers {
		layerDefsByUID[ldef.UID] = ldef
		layerDefsByName[ldef.Identifier] = ldef
		if len(ldef.IntGridValues) == 0 {
			continue
		}
		groups := make(map[int]string, len(ldef.IntGridValuesGroups))
		for _, g := range ldef.IntGridValuesGroups {
			groups[g.UID] = g.Identifier
		}
		vals := make(map[int32]IntGridValueDef, len(ldef.IntGridValues))
		for vi, v := range ldef.IntGridValues {
			var color core.Color
			if v.Color != "" {
				c, ok := parseLDtkColor(v.Color)
				if !ok {
					return nil, &loaderr.Error{
						Field:    loaderr.Path("defs", "layers", di, "intGridValues", vi, "color"),
						Problem:  fmt.Sprintf("IntGrid value %d color %q is not a hex color", v.Value, v.Color),
						Expected: `"#RRGGBB"`,
						Fix:      "pick the value's color again in LDtk",
					}
				}
				color = c
			}
			vals[v.Value] = IntGridValueDef{
				Identifier: v.Identifier,
				Group:      groups[v.GroupUID],
				Color:      color,
			}
		}
		intGridDefsByUID[ldef.UID] = vals
		intGridDefsByName[ldef.Identifier] = vals
	}
	var customNameFlags map[string]TileFlags
	if len(opts.IntGridFlags) > 0 {
		customNameFlags = make(map[string]TileFlags, len(opts.IntGridFlags))
		for k, f := range opts.IntGridFlags {
			customNameFlags[strings.ToLower(strings.TrimSpace(k))] = f
		}
	}

	// LDtk lists layerInstances top-to-bottom (foreground first); iterate bottom-to-top for painter's draw order.
	for i := len(lvl.LayerInstances) - 1; i >= 0; i-- {
		li := lvl.LayerInstances[i]
		visible := true
		if li.Visible != nil {
			visible = *li.Visible
		}
		opacity := float32(1)
		if li.Opacity != nil {
			opacity = *li.Opacity
		}
		ox := float32(li.PxTotalOffsetX)
		oy := float32(li.PxTotalOffsetY)

		var ldef ldtkLayerDef
		var hasLDef bool
		if li.LayerDefUID != nil {
			ldef, hasLDef = layerDefsByUID[*li.LayerDefUID]
		}
		if !hasLDef {
			ldef, hasLDef = layerDefsByName[li.Identifier]
		}
		parallaxX, parallaxY := float32(1), float32(1)
		var layerProps Properties
		if hasLDef {
			parallaxX, parallaxY = ldtkLayerParallax(ldef)
			if ldef.ParallaxScaling != nil {
				layerProps = Properties{
					"parallaxScaling": {Name: "parallaxScaling", Type: "bool", Value: *ldef.ParallaxScaling},
				}
			}
		}

		lg := layerGrids[i]

		addLDtkTileLayers := func(tiles []ldtkTileInstance) {
			ts, def := resolveLDtkLayerTileset(li, tilesetsByUID, tilesetDefsByUID)
			layers, alphas := buildLDtkTileLayers(tiles, lg, layerDepths[i], ts, def)
			lw, lh := lg.mapWidth(), lg.mapHeight()
			for d, data := range layers {
				name := li.Identifier
				if d > 0 {
					name = fmt.Sprintf("%s#%d", li.Identifier, d+1)
				}
				var propsCopy Properties
				if len(layerProps) > 0 {
					propsCopy = make(Properties, len(layerProps))
					for k, v := range layerProps {
						propsCopy[k] = v
					}
				}
				m.addTileLayer(TileLayer{
					Name:        name,
					Width:       lw,
					Height:      lh,
					Data:        data,
					TileAlphas:  alphas[d],
					OffsetX:     ox,
					OffsetY:     oy,
					ParallaxX:   parallaxX,
					ParallaxY:   parallaxY,
					HasParallax: true,
					Opacity:     opacity,
					Visible:     visible,
					Properties:  propsCopy,
				})
			}
		}

		switch li.Type {
		case "Tiles":
			addLDtkTileLayers(li.GridTiles)

		case "AutoLayer":
			addLDtkTileLayers(li.AutoLayerTiles)

		case "IntGrid":
			var valDefs map[int32]IntGridValueDef
			if li.LayerDefUID != nil {
				valDefs = intGridDefsByUID[*li.LayerDefUID]
			}
			if valDefs == nil {
				valDefs = intGridDefsByName[li.Identifier]
			}
			// A layer at least as coarse as the map rounds its offset to the nearest map cell, so its cells keep their shape instead of each spreading over two map cells; a finer layer's sub-cells merge by their exact pixels.
			offX, offY := int64(li.PxTotalOffsetX), int64(li.PxTotalOffsetY)
			if lg.grid >= gridSize {
				offX, offY = ldtkNearestMultiple(offX, gridSize), ldtkNearestMultiple(offY, gridSize)
			}
			for idx, v := range li.IntGridCSV {
				if v == 0 {
					continue
				}
				entry := valDefs[v]
				flag := resolveLDtkIntGridFlag(int(v), entry.Identifier, entry.Group, opts.IntGridValueFlags, customNameFlags)
				if flag == 0 {
					continue
				}
				// The IntGrid cell's pixel rectangle sets every map cell it overlaps: a coarser cell covers several, and finer sub-cells merge into the one they fall in.
				c0, c1 := ldtkCellSpan(offX+int64(idx%lg.w)*int64(lg.grid), lg.grid, gridSize, m.Width)
				r0, r1 := ldtkCellSpan(offY+int64(idx/lg.w)*int64(lg.grid), lg.grid, gridSize, m.Height)
				for row := r0; row < r1; row++ {
					for col := c0; col < c1; col++ {
						m.SetCellFlags(col, row, m.FlagsAt(col, row)|flag)
					}
				}
			}
			values := make([]int32, lg.w*lg.h)
			copy(values, li.IntGridCSV)
			var defs map[int32]IntGridValueDef
			if valDefs != nil {
				// Copy per layer so editing one map's definitions never reaches another layer or level.
				defs = maps.Clone(valDefs)
			}
			m.IntGrids = append(m.IntGrids, IntGridLayer{
				Name:     li.Identifier,
				Width:    lg.w,
				Height:   lg.h,
				GridSize: lg.grid,
				OffsetX:  ox,
				OffsetY:  oy,
				Values:   values,
				Defs:     defs,
			})
			if len(li.AutoLayerTiles) > 0 {
				addLDtkTileLayers(li.AutoLayerTiles)
			}

		case "Entities":
			objs := make([]Object, len(li.EntityInstances))
			for j, ent := range li.EntityInstances {
				ep, err := parseLDtkFields(ent.FieldInstances, loaderr.Join(at, "layerInstances", i, "entityInstances", j, "fieldInstances"))
				if err != nil {
					return nil, locateLevelErr(err)
				}
				shape := ObjectRect
				if ent.Width == 0 && ent.Height == 0 {
					shape = ObjectPoint
				}
				pivotX, pivotY := resolveLDtkEntityPivot(ent, entityDefsByUID)
				var ex, ey float32
				if len(ent.Px) >= 2 {
					ex = float32(float64(ent.Px[0]) - pivotX*float64(ent.Width))
					ey = float32(float64(ent.Px[1]) - pivotY*float64(ent.Height))
				}
				objs[j] = Object{
					ID:         j + 1,
					IID:        ent.IID,
					Name:       ent.Identifier,
					Type:       ent.Identifier,
					Shape:      shape,
					X:          ex,
					Y:          ey,
					Width:      float32(ent.Width),
					Height:     float32(ent.Height),
					PivotX:     float32(pivotX),
					PivotY:     float32(pivotY),
					Visible:    true,
					Properties: ep,
				}
			}
			m.addObjectLayer(ObjectLayer{
				Name:        li.Identifier,
				OffsetX:     ox,
				OffsetY:     oy,
				ParallaxX:   parallaxX,
				ParallaxY:   parallaxY,
				HasParallax: true,
				Opacity:     opacity,
				Visible:     visible,
				Objects:     objs,
				Properties:  layerProps,
			})
		}
	}

	return m, nil
}

func ldtkLayerAllocatesTiles(li ldtkLayerInstance) bool {
	return li.Type == "Tiles" || li.Type == "AutoLayer" || (li.Type == "IntGrid" && len(li.AutoLayerTiles) > 0)
}

func ldtkLayerTiles(li ldtkLayerInstance) []ldtkTileInstance {
	switch li.Type {
	case "Tiles":
		return li.GridTiles
	case "AutoLayer", "IntGrid":
		return li.AutoLayerTiles
	default:
		return nil
	}
}

// applyLDtkTileMetadata copies a tileset definition's enum tags into ts.TileTags and its custom data into ts.TileRawData.
func applyLDtkTileMetadata(ts *Tileset, def ldtkTilesetDef, at string) error {
	for i, tag := range def.EnumTags {
		tagAt := loaderr.Join(at, "enumTags", i)
		if len(tag.TileIDs) == 0 {
			continue
		}
		if tag.EnumValueID == "" {
			return loaderr.Errorf(loaderr.Join(tagAt, "enumValueId"), "re-save the project in LDtk so every tile tag names an enum value", "tileset %q tags tiles with an empty enum value", def.Identifier)
		}
		for j, id := range tag.TileIDs {
			if id < 0 || id > int(TileIDMask) {
				return loaderr.Errorf(loaderr.Join(tagAt, "tileIds", j), "re-save the project in LDtk so tile tags name tiles of the tileset", "tileset %q tags tile ID %d, outside 0..%d", def.Identifier, id, TileIDMask)
			}
			if ts.TileTags == nil {
				ts.TileTags = make(map[uint32][]string)
			}
			ts.TileTags[uint32(id)] = append(ts.TileTags[uint32(id)], tag.EnumValueID)
		}
	}
	for id, tags := range ts.TileTags {
		slices.Sort(tags)
		ts.TileTags[id] = slices.Compact(tags)
	}
	for i, cd := range def.CustomData {
		cdAt := loaderr.Join(at, "customData", i)
		if cd.TileID < 0 || cd.TileID > int(TileIDMask) {
			return loaderr.Errorf(loaderr.Join(cdAt, "tileId"), "re-save the project in LDtk so custom data names tiles of the tileset", "tileset %q has custom data for tile ID %d, outside 0..%d", def.Identifier, cd.TileID, TileIDMask)
		}
		id := uint32(cd.TileID)
		if _, dup := ts.TileRawData[id]; dup {
			return loaderr.Errorf(loaderr.Join(cdAt, "tileId"), "re-save the project in LDtk so each tile has one custom data entry", "tileset %q has more than one custom data entry for tile ID %d", def.Identifier, id)
		}
		if ts.TileRawData == nil {
			ts.TileRawData = make(map[uint32]string)
		}
		ts.TileRawData[id] = cd.Data
	}
	return nil
}

func resolveLDtkLayerTileset(li ldtkLayerInstance, byUID map[int]*Tileset, defsByUID map[int]ldtkTilesetDef) (*Tileset, ldtkTilesetDef) {
	if li.OverrideTilesetUID != nil {
		if ts, ok := byUID[*li.OverrideTilesetUID]; ok {
			return ts, defsByUID[*li.OverrideTilesetUID]
		}
	}
	if li.TilesetDefUID != nil {
		if ts, ok := byUID[*li.TilesetDefUID]; ok {
			return ts, defsByUID[*li.TilesetDefUID]
		}
	}
	return nil, ldtkTilesetDef{}
}

func resolveLDtkEntityPivot(ent ldtkEntityInstance, defsByUID map[int]ldtkEntityDef) (px, py float64) {
	if len(ent.Pivot) >= 2 {
		px, py = ent.Pivot[0], ent.Pivot[1]
	} else if ent.DefUID != nil {
		if def, ok := defsByUID[*ent.DefUID]; ok {
			px, py = def.PivotX, def.PivotY
		}
	}
	if math.IsNaN(px) || math.IsInf(px, 0) || px == 0 {
		px = 0
	}
	if math.IsNaN(py) || math.IsInf(py, 0) || py == 0 {
		py = 0
	}
	return px, py
}

func ldtkTileStep(ts *Tileset, gridSize int) int {
	tileStep := int(ts.TileWidth + ts.Spacing)
	if tileStep <= 0 {
		tileStep = gridSize
	}
	return tileStep
}

// ldtkLayerGrid is a grid layer's own cell size in px, its size in its own cells, and how many map cells each of its cells spans along each axis.
type ldtkLayerGrid struct {
	grid  int
	w, h  int
	scale int
}

// mapWidth is the layer's width in map cells. It is exact for a layer at least as coarse as the map, which every tile-drawing layer is.
func (g ldtkLayerGrid) mapWidth() int { return g.w * g.scale }

// mapHeight is the layer's height in map cells, under the same condition as mapWidth.
func (g ldtkLayerGrid) mapHeight() int { return g.h * g.scale }

// ldtkLayerGridSize is li's __gridSize, or defaultGrid when the layer omits it.
func ldtkLayerGridSize(li ldtkLayerInstance, defaultGrid int) int {
	if li.GridSize > 0 {
		return li.GridSize
	}
	return defaultGrid
}

// ldtkMapGridSize picks a level's map cell size: the finest grid among layers that draw tiles, so each of them lands on whole map cells; else the finest IntGrid grid, so no collision detail is merged away; else defaultGrid.
// Whether a layer draws tiles comes from its definition, not from the tiles this level holds, so every level of a project gets the same cell size and a WorldStream samples them all at one resolution.
func ldtkMapGridSize(layers []ldtkLayerInstance, defs []ldtkLayerDef, defaultGrid int) int {
	drawsTiles := func(li ldtkLayerInstance) bool {
		if li.Type != "IntGrid" {
			return ldtkLayerAllocatesTiles(li)
		}
		// An IntGrid layer draws tiles when its definition has an auto-layer tileset, which LDtk also writes on every instance as __tilesetDefUid. Auto-layer tiles without one only appear in hand-written files; counting them keeps every layer that allocates tiles at least as coarse as the map.
		if li.TilesetDefUID != nil || len(li.AutoLayerTiles) > 0 {
			return true
		}
		// Match the definition as the layer loop does: by layerDefUid, else by identifier.
		if li.LayerDefUID != nil {
			for _, def := range defs {
				if def.UID == *li.LayerDefUID {
					return def.AutoTilesetDefUID != nil
				}
			}
		}
		for _, def := range defs {
			if def.Identifier == li.Identifier {
				return def.AutoTilesetDefUID != nil
			}
		}
		return false
	}
	finest := func(match func(ldtkLayerInstance) bool) int {
		grid := 0
		for _, li := range layers {
			if !match(li) {
				continue
			}
			if g := ldtkLayerGridSize(li, defaultGrid); grid == 0 || g < grid {
				grid = g
			}
		}
		return grid
	}
	if g := finest(drawsTiles); g > 0 {
		return g
	}
	if g := finest(func(li ldtkLayerInstance) bool { return li.Type == "IntGrid" }); g > 0 {
		return g
	}
	return defaultGrid
}

// ldtkCellsOnGrid converts n cells of from px into cells of to px, rounding a partial cell up, and reports false on overflow.
func ldtkCellsOnGrid(n, from, to int) (int, bool) {
	if n <= 0 || from == to {
		return n, true
	}
	if n > math.MaxInt/from {
		return 0, false
	}
	px := n * from
	cells := px / to
	if px%to != 0 {
		cells++
	}
	return cells, true
}

// ldtkCellSpan returns the half-open range of cells of g px, clipped to [0, n), that the pixel span [start, start+size) overlaps.
func ldtkCellSpan(start int64, size, g, n int) (lo, hi int) {
	first := floorDivInt64(start, int64(g))
	last := floorDivInt64(start+int64(size)-1, int64(g))
	if last < 0 || first >= int64(n) || last < first {
		return 0, 0
	}
	return int(max(first, 0)), int(min(last+1, int64(n)))
}

// ldtkNearestMultiple rounds v to the nearest multiple of g, rounding a tie up.
func ldtkNearestMultiple(v int64, g int) int64 {
	return floorDivInt64(v+int64(g)/2, int64(g)) * int64(g)
}

func floorDivInt64(a, b int64) int64 {
	q := a / b
	if a%b != 0 && a < 0 {
		q--
	}
	return q
}

// resolveLDtkTile places tile on its layer's map-grid buffer. A tile of a layer coarser than the map goes in the bottom-left map cell of its footprint, where the renderer anchors a tile taller than one cell.
func resolveLDtkTile(tile ldtkTileInstance, lg ldtkLayerGrid, ts *Tileset, def ldtkTilesetDef, tileStep int) (idx int, gid uint32, ok bool) {
	if len(tile.Px) < 2 || tile.Px[0] < 0 || tile.Px[1] < 0 {
		return 0, 0, false
	}
	col := tile.Px[0] / lg.grid
	row := tile.Px[1] / lg.grid
	if col < 0 || row < 0 || col >= lg.w || row >= lg.h {
		return 0, 0, false
	}
	var localID uint32
	if tile.T != nil && *tile.T >= 0 {
		localID = uint32(*tile.T)
	} else if len(tile.Src) >= 2 && ts.Columns > 0 {
		tc := (int64(tile.Src[0]) - int64(def.Padding)) / int64(tileStep)
		tr := (int64(tile.Src[1]) - int64(def.Padding)) / int64(tileStep)
		if tc < 0 || tr < 0 {
			return 0, 0, false
		}
		localID = uint32(tr*int64(ts.Columns) + tc)
	}
	gid = (ts.FirstGID + localID) & TileIDMask
	if gid == 0 {
		return 0, 0, false
	}
	if tile.F&1 != 0 {
		gid |= FlipHorizontal
	}
	if tile.F&2 != 0 {
		gid |= FlipVertical
	}
	return (row*lg.scale+lg.scale-1)*lg.mapWidth() + col*lg.scale, gid, true
}

func countLDtkTileStackDepth(tiles []ldtkTileInstance, lg ldtkLayerGrid, ts *Tileset, def ldtkTilesetDef) int {
	if ts == nil || lg.grid <= 0 || lg.w <= 0 || lg.h <= 0 || len(tiles) <= 1 {
		return 1
	}
	tileStep := ldtkTileStep(ts, lg.grid)
	counts := make(map[int]int, len(tiles))
	maxDepth := 1
	for _, tile := range tiles {
		idx, _, ok := resolveLDtkTile(tile, lg, ts, def, tileStep)
		if !ok {
			continue
		}
		counts[idx]++
		if counts[idx] > maxDepth {
			maxDepth = counts[idx]
		}
	}
	return maxDepth
}

func validateLDtkExternalRelPath(rel string) error {
	if strings.ContainsRune(rel, 0) {
		return errors.New("path contains NUL byte")
	}
	if strings.ContainsRune(rel, '\\') {
		return errors.New("path must use forward slashes")
	}
	if strings.HasPrefix(rel, "/") {
		return errors.New("path must be relative, not absolute")
	}
	if len(rel) >= 2 && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z')) && rel[1] == ':' {
		return errors.New("path must be relative, not a drive-qualified path")
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return errors.New("path must stay within the project directory")
	}
	return nil
}

func mergeExternalLDtkLevel(dst, src *ldtkLevel) {
	dst.LayerInstances = src.LayerInstances
	if len(src.FieldInstances) > 0 {
		dst.FieldInstances = src.FieldInstances
	}
	if src.BgRelPath != "" {
		dst.BgRelPath = src.BgRelPath
	}
	if src.BgPos != nil {
		dst.BgPos = src.BgPos
	}
	if src.BgColor != "" {
		dst.BgColor = src.BgColor
	}
	if src.EffectiveBgColor != "" {
		dst.EffectiveBgColor = src.EffectiveBgColor
	}
	if src.BgPivotX != nil {
		dst.BgPivotX = src.BgPivotX
	}
	if src.BgPivotY != nil {
		dst.BgPivotY = src.BgPivotY
	}
	if len(dst.Neighbours) == 0 && len(src.Neighbours) > 0 {
		dst.Neighbours = src.Neighbours
	}
	if dst.PxWid == 0 && src.PxWid != 0 {
		dst.PxWid = src.PxWid
	}
	if dst.PxHei == 0 && src.PxHei != 0 {
		dst.PxHei = src.PxHei
	}
}

func ldtkLayerParallax(ldef ldtkLayerDef) (px, py float32) {
	// LDtk parallaxFactorX/Y defaults to 0 (normal 1:1 world scroll), with positive values
	// scrolling slower toward 1 (fixed to screen) and negative values scrolling faster.
	// tilemap.TileLayer uses Tiled semantics (1 = normal, 0 = fixed), so parallax = 1 - factor.
	fx := ldef.ParallaxFactorX
	fy := ldef.ParallaxFactorY
	if math.IsNaN(fx) || math.IsInf(fx, 0) {
		fx = 0
	}
	if math.IsNaN(fy) || math.IsInf(fy, 0) {
		fy = 0
	}
	return float32(1 - fx), float32(1 - fy)
}

func buildLDtkBackgroundLayer(lvl *ldtkLevel, bgColorHex string, resolveImage func(relPath string) core.ImageSource) ImageLayer {
	var img core.ImageSource
	if resolveImage != nil {
		img = resolveImage(lvl.BgRelPath)
	} else {
		img = core.ImageSource{URI: lvl.BgRelPath}
	}
	il := ImageLayer{
		Name:        "Background",
		Image:       img,
		ParallaxX:   1,
		ParallaxY:   1,
		HasParallax: true,
		Opacity:     1,
		Visible:     true,
	}
	if bp := lvl.BgPos; bp != nil {
		if len(bp.TopLeftPx) >= 2 && isFiniteFloat64(bp.TopLeftPx[0]) && isFiniteFloat64(bp.TopLeftPx[1]) {
			il.OffsetX = float32(bp.TopLeftPx[0])
			il.OffsetY = float32(bp.TopLeftPx[1])
		}
		sx, sy := 1.0, 1.0
		if len(bp.Scale) >= 2 {
			if isFiniteFloat64(bp.Scale[0]) && bp.Scale[0] > 0 {
				sx = bp.Scale[0]
			}
			if isFiniteFloat64(bp.Scale[1]) && bp.Scale[1] > 0 {
				sy = bp.Scale[1]
			}
		}
		if len(bp.CropRect) >= 4 &&
			isFiniteFloat64(bp.CropRect[0]) && isFiniteFloat64(bp.CropRect[1]) &&
			isFiniteFloat64(bp.CropRect[2]) && isFiniteFloat64(bp.CropRect[3]) &&
			bp.CropRect[2] > 0 && bp.CropRect[3] > 0 {
			il.SourceX = float32(bp.CropRect[0])
			il.SourceY = float32(bp.CropRect[1])
			il.SourceWidth = float32(bp.CropRect[2])
			il.SourceHeight = float32(bp.CropRect[3])
			il.Width = float32(bp.CropRect[2] * sx)
			il.Height = float32(bp.CropRect[3] * sy)
		}
	}
	if bgColorHex != "" || lvl.BgPivotX != nil || lvl.BgPivotY != nil {
		props := make(Properties)
		if bgColorHex != "" {
			props["bgColor"] = Property{Name: "bgColor", Type: "color", Value: bgColorHex}
		}
		if lvl.BgPivotX != nil && isFiniteFloat64(*lvl.BgPivotX) {
			props["bgPivotX"] = Property{Name: "bgPivotX", Type: "float", Value: *lvl.BgPivotX}
		}
		if lvl.BgPivotY != nil && isFiniteFloat64(*lvl.BgPivotY) {
			props["bgPivotY"] = Property{Name: "bgPivotY", Type: "float", Value: *lvl.BgPivotY}
		}
		if len(props) > 0 {
			il.Properties = props
		}
	}
	return il
}

func isFiniteFloat64(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0)
}

func ldtkTileAlpha(tile ldtkTileInstance) float32 {
	if tile.A == nil {
		return 1
	}
	return clampTileAlpha(*tile.A)
}

func buildLDtkTileLayers(tiles []ldtkTileInstance, lg ldtkLayerGrid, depth int, ts *Tileset, def ldtkTilesetDef) ([][]uint32, [][]float32) {
	lw, lh := lg.mapWidth(), lg.mapHeight()
	if lw <= 0 || lh <= 0 || lw > math.MaxInt/lh || lw*lh > maxLDtkLayerTiles {
		return nil, nil
	}
	if depth < 1 {
		depth = 1
	}
	layers := make([][]uint32, depth)
	alphas := make([][]float32, depth)
	for d := range depth {
		layers[d] = make([]uint32, lw*lh)
	}
	if ts == nil || lg.grid <= 0 {
		return layers, alphas
	}
	setAlpha := func(slot, idx int, a float32) {
		if a < 1 && alphas[slot] == nil {
			buf := make([]float32, lw*lh)
			for k := range buf {
				buf[k] = 1
			}
			alphas[slot] = buf
		}
		if alphas[slot] != nil {
			alphas[slot][idx] = a
		}
	}
	tileStep := ldtkTileStep(ts, lg.grid)
	if depth == 1 {
		data := layers[0]
		for _, tile := range tiles {
			idx, gid, ok := resolveLDtkTile(tile, lg, ts, def, tileStep)
			if !ok {
				continue
			}
			data[idx] = gid
			setAlpha(0, idx, ldtkTileAlpha(tile))
		}
		return layers, alphas
	}
	nextSlot := make(map[int]int, len(tiles))
	for _, tile := range tiles {
		idx, gid, ok := resolveLDtkTile(tile, lg, ts, def, tileStep)
		if !ok {
			continue
		}
		slot := nextSlot[idx]
		if slot >= len(layers) {
			continue
		}
		layers[slot][idx] = gid
		setAlpha(slot, idx, ldtkTileAlpha(tile))
		nextSlot[idx] = slot + 1
	}
	return layers, alphas
}

func resolveLDtkIntGridFlag(value int, identifier, group string, valueFlags map[int]TileFlags, nameFlags map[string]TileFlags) TileFlags {
	if value <= 0 {
		return 0
	}
	if len(valueFlags) > 0 {
		if f, ok := valueFlags[value]; ok {
			return f
		}
	}
	if len(nameFlags) > 0 {
		if id := strings.ToLower(strings.TrimSpace(identifier)); id != "" {
			if f, ok := nameFlags[id]; ok {
				return f
			}
		}
		if g := strings.ToLower(strings.TrimSpace(group)); g != "" {
			if f, ok := nameFlags[g]; ok {
				return f
			}
		}
	}
	return ldtkIntGridFlag(value, identifier, group)
}

// parseLDtkColor parses an LDtk "#RRGGBB" color.
func parseLDtkColor(s string) (core.Color, bool) {
	hex, ok := strings.CutPrefix(s, "#")
	if !ok || len(hex) != 6 {
		return 0, false
	}
	return parseTiledColor(hex)
}

func ldtkIntGridFlag(value int, identifier, group string) TileFlags {
	if value <= 0 {
		return 0
	}
	if f, ok := ldtkIntGridNameFlag(identifier); ok {
		return f
	}
	if f, ok := ldtkIntGridNameFlag(group); ok {
		return f
	}
	if value == 1 {
		return TileSolid
	}
	if value <= 32 {
		return TileFlags(1 << uint(value-1))
	}
	return TileSolid
}

func ldtkIntGridNameFlag(name string) (TileFlags, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "solid", "wall", "walls", "ground", "collision", "collisions":
		return TileSolid, true
	case "oneway", "one_way", "one-way", "platform":
		return TileOneWay, true
	default:
		return 0, false
	}
}

// parseLDtkFields reads the field instances found at the field path at.
func parseLDtkFields(fields []ldtkFieldInstance, at string) (Properties, error) {
	if len(fields) == 0 {
		return nil, nil
	}
	props := make(Properties, len(fields))
	for fi, f := range fields {
		bad := func(err error) error {
			return loaderr.Errorf(loaderr.Join(at, fi, "__value"), fmt.Sprintf("give the field a value of its type, %s, in LDtk", f.Type), "field %q (%s): %w", f.Identifier, f.Type, err)
		}
		if len(f.Value) == 0 || string(f.Value) == "null" {
			props[f.Identifier] = Property{Name: f.Identifier, Type: f.Type, Value: nil}
			continue
		}
		var typ string
		var val any
		switch {
		case f.Type == "Int":
			typ = "int"
			var n int
			if err := json.Unmarshal(f.Value, &n); err != nil {
				var fl float64
				if err2 := json.Unmarshal(f.Value, &fl); err2 != nil {
					return nil, bad(err)
				}
				n = int(fl)
			}
			val = n
		case f.Type == "Float":
			typ = "float"
			var fl float64
			if err := json.Unmarshal(f.Value, &fl); err != nil {
				return nil, bad(err)
			}
			val = fl
		case f.Type == "Bool":
			typ = "bool"
			var b bool
			if err := json.Unmarshal(f.Value, &b); err != nil {
				return nil, bad(err)
			}
			val = b
		case f.Type == "Color":
			typ = "color"
			var s string
			if err := json.Unmarshal(f.Value, &s); err != nil {
				return nil, bad(err)
			}
			val = s
		case f.Type == "EntityRef":
			typ = "entityref"
			var ref EntityRef
			if err := json.Unmarshal(f.Value, &ref); err != nil {
				return nil, bad(err)
			}
			val = ref
		case f.Type == "Array<EntityRef>":
			typ = "array<entityref>"
			var refs []EntityRef
			if err := json.Unmarshal(f.Value, &refs); err != nil {
				return nil, bad(err)
			}
			val = refs
		case f.Type == "String" || f.Type == "Multilines" || f.Type == "FilePath" || strings.HasPrefix(f.Type, "LocalEnum.") || strings.HasPrefix(f.Type, "ExternEnum."):
			typ = "string"
			var s string
			if err := json.Unmarshal(f.Value, &s); err != nil {
				return nil, bad(err)
			}
			val = s
		default:
			typ = strings.ToLower(f.Type)
			if err := json.Unmarshal(f.Value, &val); err != nil {
				return nil, bad(err)
			}
		}
		props[f.Identifier] = Property{Name: f.Identifier, Type: typ, Value: val}
	}
	return props, nil
}

type ldtkProject struct {
	DefaultGridSize     int         `json:"defaultGridSize"`
	ExternalLevels      bool        `json:"externalLevels"`
	DefaultLevelBgColor string      `json:"defaultLevelBgColor"`
	WorldLayout         *string     `json:"worldLayout"`
	Defs                ldtkDefs    `json:"defs"`
	Levels              []ldtkLevel `json:"levels"`
	Worlds              []ldtkWorld `json:"worlds"`
}

type ldtkWorld struct {
	Identifier  string      `json:"identifier"`
	IID         string      `json:"iid"`
	WorldLayout *string     `json:"worldLayout"`
	Levels      []ldtkLevel `json:"levels"`
}

type ldtkDefs struct {
	Tilesets []ldtkTilesetDef `json:"tilesets"`
	Layers   []ldtkLayerDef   `json:"layers"`
	Entities []ldtkEntityDef  `json:"entities"`
}

type ldtkEntityDef struct {
	UID        int     `json:"uid"`
	Identifier string  `json:"identifier"`
	PivotX     float64 `json:"pivotX"`
	PivotY     float64 `json:"pivotY"`
}

type ldtkTilesetDef struct {
	UID          int    `json:"uid"`
	Identifier   string `json:"identifier"`
	RelPath      string `json:"relPath"`
	PxWid        int    `json:"pxWid"`
	PxHei        int    `json:"pxHei"`
	TileGridSize int    `json:"tileGridSize"`
	Spacing      int    `json:"spacing"`
	Padding      int    `json:"padding"`
	CWid         int    `json:"__cWid"`
	CHei         int    `json:"__cHei"`
	// EnumTags lists, per value of the tileset's tag enum (tagsSourceEnumUid), the tiles tagged with it.
	EnumTags   []ldtkEnumTag        `json:"enumTags"`
	CustomData []ldtkTileCustomData `json:"customData"`
}

type ldtkEnumTag struct {
	EnumValueID string `json:"enumValueId"`
	TileIDs     []int  `json:"tileIds"`
}

type ldtkTileCustomData struct {
	TileID int    `json:"tileId"`
	Data   string `json:"data"`
}

type ldtkLayerDef struct {
	UID                 int                     `json:"uid"`
	Identifier          string                  `json:"identifier"`
	Type                string                  `json:"type"`
	GridSize            int                     `json:"gridSize"`
	AutoTilesetDefUID   *int                    `json:"autoTilesetDefUid"`
	ParallaxFactorX     float64                 `json:"parallaxFactorX"`
	ParallaxFactorY     float64                 `json:"parallaxFactorY"`
	ParallaxScaling     *bool                   `json:"parallaxScaling"`
	IntGridValues       []ldtkIntGridValue      `json:"intGridValues"`
	IntGridValuesGroups []ldtkIntGridValueGroup `json:"intGridValuesGroups"`
}

type ldtkIntGridValue struct {
	Value      int32  `json:"value"`
	Identifier string `json:"identifier"`
	Color      string `json:"color"`
	GroupUID   int    `json:"groupUid"`
}

type ldtkIntGridValueGroup struct {
	UID        int    `json:"uid"`
	Identifier string `json:"identifier"`
	Color      string `json:"color"`
}

type ldtkLevel struct {
	Identifier       string              `json:"identifier"`
	IID              string              `json:"iid"`
	UID              int                 `json:"uid"`
	WorldX           int                 `json:"worldX"`
	WorldY           int                 `json:"worldY"`
	WorldDepth       int                 `json:"worldDepth"`
	PxWid            int                 `json:"pxWid"`
	PxHei            int                 `json:"pxHei"`
	ExternalRelPath  string              `json:"externalRelPath"`
	BgRelPath        string              `json:"bgRelPath"`
	BgPos            *ldtkLevelBgPos     `json:"__bgPos"`
	BgColor          string              `json:"bgColor"`
	EffectiveBgColor string              `json:"__bgColor"`
	BgPivotX         *float64            `json:"bgPivotX"`
	BgPivotY         *float64            `json:"bgPivotY"`
	Neighbours       []ldtkNeighbour     `json:"__neighbours"`
	FieldInstances   []ldtkFieldInstance `json:"fieldInstances"`
	LayerInstances   []ldtkLayerInstance `json:"layerInstances"`
}

type ldtkLevelBgPos struct {
	TopLeftPx []float64 `json:"topLeftPx"`
	Scale     []float64 `json:"scale"`
	CropRect  []float64 `json:"cropRect"`
}

type ldtkNeighbour struct {
	LevelIID string `json:"levelIid"`
	LevelUID *int   `json:"levelUid"`
	Dir      string `json:"dir"`
}

type ldtkLayerInstance struct {
	Identifier         string               `json:"__identifier"`
	Type               string               `json:"__type"`
	CWid               int                  `json:"__cWid"`
	CHei               int                  `json:"__cHei"`
	GridSize           int                  `json:"__gridSize"`
	Opacity            *float32             `json:"__opacity"`
	PxTotalOffsetX     int                  `json:"__pxTotalOffsetX"`
	PxTotalOffsetY     int                  `json:"__pxTotalOffsetY"`
	TilesetDefUID      *int                 `json:"__tilesetDefUid"`
	OverrideTilesetUID *int                 `json:"overrideTilesetUid"`
	LayerDefUID        *int                 `json:"layerDefUid"`
	Visible            *bool                `json:"visible"`
	IntGridCSV         []int32              `json:"intGridCsv"`
	GridTiles          []ldtkTileInstance   `json:"gridTiles"`
	AutoLayerTiles     []ldtkTileInstance   `json:"autoLayerTiles"`
	EntityInstances    []ldtkEntityInstance `json:"entityInstances"`
}

type ldtkTileInstance struct {
	Px  []int    `json:"px"`
	Src []int    `json:"src"`
	F   int      `json:"f"`
	T   *int     `json:"t"`
	A   *float32 `json:"a"`
}

type ldtkEntityInstance struct {
	Identifier     string              `json:"__identifier"`
	Px             []int               `json:"px"`
	Pivot          []float64           `json:"__pivot"`
	DefUID         *int                `json:"defUid"`
	Width          int                 `json:"width"`
	Height         int                 `json:"height"`
	IID            string              `json:"iid"`
	FieldInstances []ldtkFieldInstance `json:"fieldInstances"`
}

type ldtkFieldInstance struct {
	Identifier string          `json:"__identifier"`
	Type       string          `json:"__type"`
	Value      json.RawMessage `json:"__value"`
}
