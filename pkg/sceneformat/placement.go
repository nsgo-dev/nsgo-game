package sceneformat

import (
	"fmt"
	"image/png"
	"io/fs"
	"math"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

// PlacementGeneratedGroup is the group tag added to generated placement container objects and their spawned children so editors, tools and runtime queries can distinguish procedural props from hand-placed objects.
const PlacementGeneratedGroup = "placement_generated"

// PlacementSceneOptions configures how ExtractPlacementInput, ApplyPlacement and RunPlacementForCell bridge a procgen.Placement with a SceneDoc.
type PlacementSceneOptions struct {
	// FS optionally resolves external tilemaps (.tmj/.tmx/.ldtk), YAML tilesets and terrain definitions (*.terrain.yaml) referenced by the scene, and the density map PNGs the placement's density steps name (see ResolvePlacementDensityMaps).
	FS fs.FS
	// Layer names the scene layer where ApplyPlacement writes its generated group; empty defaults to the first world-space layer (creating "placement" when the scene has no layers).
	Layer string
	// GroupID overrides the generated container ObjectDoc.ID; empty derives "placement_<stem>" from Source or defaults to PlacementGeneratedGroup.
	GroupID string
	// Source optionally records the slash-separated project path of the *.placement.yaml file in the generated group's properties.placement; density map names resolve relative to its directory.
	Source string
	// Width and Height optionally override the area passed to procgen.Placement.Points; when 0, ExtractPlacementInput infers them from the scene's tilemap or virtual size.
	Width, Height int
	// Tilemap optionally supplies a pre-loaded tilemap instead of extracting one from the scene.
	Tilemap *tilemap.Tilemap
	// Heightmap optionally supplies a pre-loaded terrain heightmap instead of loading ObjectDoc.Terrain from FS.
	Heightmap *world3d.Heightmap
	// DensityMaps optionally supplies named grayscale density maps for density filters; a name found here is not loaded from FS.
	DensityMaps map[string]*world3d.DensityMap
	// Paths optionally supplies additional named Bezier paths merged ahead of scene path2d objects.
	Paths map[string]*tween.BezierPath
	// TileLayer optionally names the inline TilemapDoc tile layer painted when placement steps spawn Tile GIDs; empty defaults to the first inline tile layer on the target layer.
	TileLayer string
	// CellScaleX and CellScaleY optionally multiply 2D point coordinates when converting placement points to ObjectDoc positions; 0 defaults to 1.
	CellScaleX, CellScaleY float32
	// Is3D optionally forces 2D (false) or 3D (true) ObjectDoc transform generation; nil auto-detects 3D when a heightmap is present or the scene contains 3D objects.
	Is3D *bool
}

// PlacementApplyResult summarizes what ApplyPlacement generated and wrote into a SceneDoc.
type PlacementApplyResult struct {
	// GroupID is the ID of the generated container object written into the scene.
	GroupID string
	// Layer is the name of the scene layer that holds the generated group.
	Layer string
	// Points are all placement points returned by Placement.Points.
	Points []procgen.PlacementPoint
	// ObjectsPlaced is the number of spawned child ObjectDocs written into the generated group.
	ObjectsPlaced int
	// TilesPainted is the number of tile cells painted onto an inline tilemap layer.
	TilesPainted int
}

// IsGeneratedPlacementGroup reports whether o is a generated placement container object produced by ApplyPlacement.
func IsGeneratedPlacementGroup(o *ObjectDoc) bool {
	if o == nil {
		return false
	}
	if !slices.Contains(o.Groups, PlacementGeneratedGroup) {
		return false
	}
	if o.Properties != nil {
		if gen, ok := o.Properties["generated"].(bool); ok && gen {
			return true
		}
	}
	return false
}

// DefaultPlacementGroupID derives a deterministic, valid ObjectDoc ID for a placement file path.
func DefaultPlacementGroupID(source string) string {
	if source == "" {
		return PlacementGeneratedGroup
	}
	base := path.Base(strings.ReplaceAll(source, "\\", "/"))
	for _, suf := range []string{".placement.yaml", ".placement.yml", ".yaml", ".yml"} {
		if strings.HasSuffix(strings.ToLower(base), suf) {
			base = base[:len(base)-len(suf)]
			break
		}
	}
	stem := sanitizePlacementIdent(base)
	if stem == "" {
		return PlacementGeneratedGroup
	}
	return "placement_" + stem
}

func sanitizePlacementIdent(s string) string {
	var b strings.Builder
	for i := range len(s) {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-' {
			b.WriteByte(c)
		} else {
			b.WriteByte('_')
		}
	}
	return strings.Trim(b.String(), "_")
}

func sanitizePlacementGroupName(stepID string) string {
	s := sanitizePlacementIdent(stepID)
	if s == "" {
		return PlacementGeneratedGroup
	}
	name := "placement_" + s
	if ValidGroupName(name) {
		return name
	}
	return PlacementGeneratedGroup
}

// ExtractPlacementInput inspects doc (and optionally loads referenced tilemaps and terrains from opts.FS) to build the procgen.PlacementInput for running a placement pipeline against doc.
func ExtractPlacementInput(doc *SceneDoc, opts PlacementSceneOptions) (procgen.PlacementInput, error) {
	in := procgen.PlacementInput{
		Width:       opts.Width,
		Height:      opts.Height,
		Tilemap:     opts.Tilemap,
		Heightmap:   opts.Heightmap,
		DensityMaps: opts.DensityMaps,
	}
	if doc == nil {
		in.Paths = opts.Paths
		return in, nil
	}

	paths := make(map[string]*tween.BezierPath)
	for k, v := range opts.Paths {
		paths[k] = v
	}

	var firstTerrain string
	var walkObjects func(objs []ObjectDoc, parentWorld math2d.Affine) error
	walkObjects = func(objs []ObjectDoc, parentWorld math2d.Affine) error {
		for i := range objs {
			o := &objs[i]
			// Skip previously generated placement containers so reruns never feed on their own output.
			if IsGeneratedPlacementGroup(o) {
				continue
			}
			local := objectLocalAffine2D(o)
			world := local
			if !o.TopLevel {
				world = parentWorld.Mul(local)
			}
			if bp, ok, err := ExtractPath2DWorld(o, world); err != nil {
				return err
			} else if ok {
				if _, exists := paths[o.ID]; !exists {
					paths[o.ID] = bp
				}
				if o.Name != "" {
					if _, exists := paths[o.Name]; !exists {
						paths[o.Name] = bp
					}
				}
			}
			if firstTerrain == "" && o.Terrain != "" {
				firstTerrain = o.Terrain
			}
			if len(o.Children) > 0 {
				if err := walkObjects(o.Children, world); err != nil {
					return err
				}
			}
		}
		return nil
	}

	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := walkObjects(l.Objects, math2d.Identity()); err != nil {
			return procgen.PlacementInput{}, err
		}
		if in.Tilemap == nil && l.Tilemap != nil {
			tm, err := extractTilemapForPlacement(doc, l.Tilemap, opts.FS)
			if err != nil {
				return procgen.PlacementInput{}, err
			}
			if tm != nil {
				in.Tilemap = tm
			}
		}
	}

	if in.Heightmap == nil && firstTerrain != "" && opts.FS != nil {
		hm, _, err := world3d.LoadTerrainFS(opts.FS, firstTerrain)
		if err != nil {
			return procgen.PlacementInput{}, fmt.Errorf("sceneformat: load terrain %q for placement: %w", firstTerrain, err)
		}
		in.Heightmap = hm
	}

	if len(paths) > 0 {
		in.Paths = paths
	}

	if in.Width <= 0 {
		switch {
		case in.Tilemap != nil && in.Tilemap.Width > 0:
			in.Width = in.Tilemap.Width
		case doc.VirtualWidth > 0:
			in.Width = int(math.Ceil(float64(doc.VirtualWidth)))
		}
	}
	if in.Height <= 0 {
		switch {
		case in.Tilemap != nil && in.Tilemap.Height > 0:
			in.Height = in.Tilemap.Height
		case doc.VirtualHeight > 0:
			in.Height = int(math.Ceil(float64(doc.VirtualHeight)))
		}
	}
	return in, nil
}

func objectLocalAffine2D(o *ObjectDoc) math2d.Affine {
	return o.LocalTransform()
}

func extractTilemapForPlacement(doc *SceneDoc, tm *TilemapDoc, fsys fs.FS) (*tilemap.Tilemap, error) {
	if tm == nil {
		return nil, nil
	}
	if tm.Ref != "" && doc != nil && doc.Tilemaps != nil {
		if ref, ok := doc.Tilemaps[tm.Ref]; ok && ref != nil {
			tm = ref
		}
	}
	switch {
	case tm.Source != "":
		if fsys == nil {
			return nil, nil
		}
		ext := strings.ToLower(path.Ext(tm.Source))
		data, err := fs.ReadFile(fsys, tm.Source)
		if err != nil {
			return nil, fmt.Errorf("sceneformat: read tilemap %q: %w", tm.Source, err)
		}
		dir := path.Dir(tm.Source)
		switch ext {
		case ".tmj", ".tmx":
			return tilemap.LoadTiled(data, tilemap.TilesetLoader{
				LoadTileset: func(src string) ([]byte, error) {
					p, perr := joinProjectRelPath(dir, src)
					if perr != nil {
						return nil, perr
					}
					return fs.ReadFile(fsys, p)
				},
				LoadTemplate: func(src string) ([]byte, error) {
					p, perr := joinProjectRelPath(dir, src)
					if perr != nil {
						return nil, perr
					}
					return fs.ReadFile(fsys, p)
				},
			})
		case ".ldtk":
			return tilemap.LoadLDtkWith(data, tm.Level, tilemap.LDtkOptions{
				LoadExternalLevel: func(rel string) ([]byte, error) {
					p, perr := joinProjectRelPath(dir, rel)
					if perr != nil {
						return nil, perr
					}
					return fs.ReadFile(fsys, p)
				},
			})
		default:
			return nil, nil
		}
	case len(tm.TileLayers) > 0:
		m := tilemap.New(tm.Width, tm.Height, float32(tm.TileWidth), float32(tm.TileHeight))
		applyTilemapProjection(m, tm)
		if tm.TilesetFile != "" && fsys != nil {
			tsData, err := fs.ReadFile(fsys, tm.TilesetFile)
			if err != nil {
				return nil, fmt.Errorf("sceneformat: read tileset %q: %w", tm.TilesetFile, err)
			}
			tsDoc, err := tilemap.ParseTileset(tsData)
			if err != nil {
				return nil, err
			}
			if _, err := m.AddTilesetDoc(tsDoc, 1, tilemap.TilesetAssets{}); err != nil {
				return nil, err
			}
		}
		for i := range tm.TileLayers {
			l := &tm.TileLayers[i]
			cells, err := l.TileCells()
			if err != nil {
				return nil, err
			}
			gids := make([]uint32, len(cells))
			for j, c := range cells {
				gids[j] = c.GID
			}
			tl := tilemap.NewTileLayer(l.Name, tm.Width, tm.Height, gids)
			m.Layers = append(m.Layers, tl)
			for j, c := range cells {
				if c.Alt > 0 && c.GID&tilemap.TileIDMask != 0 {
					m.SetTileAlt(i, j%tm.Width, j/tm.Width, c.GID, c.Alt)
				}
			}
		}
		return m, nil
	case len(tm.Data) > 0 && tm.Width > 0 && tm.Height > 0:
		m := tilemap.New(tm.Width, tm.Height, float32(tm.TileWidth), float32(tm.TileHeight))
		applyTilemapProjection(m, tm)
		gids := make([]uint32, len(tm.Data))
		for i, v := range tm.Data {
			if v > 0 {
				gids[i] = uint32(v)
			}
		}
		m.Layers = append(m.Layers, tilemap.NewTileLayer("tiles", tm.Width, tm.Height, gids))
		return m, nil
	default:
		return nil, nil
	}
}

// sceneLooks3D reports whether doc uses 3D features (terrain, environment, meshes, models, lights, 3D cameras, or posZ).
func sceneLooks3D(doc *SceneDoc, hasHM bool) bool {
	if hasHM {
		return true
	}
	if doc == nil {
		return false
	}
	if doc.Environment != nil || (doc.Partition != nil && doc.Partition.EffectivePlane() == PartitionPlaneXZ) {
		return true
	}
	var walk func([]ObjectDoc) bool
	walk = func(objs []ObjectDoc) bool {
		for i := range objs {
			o := &objs[i]
			if o.Terrain != "" || o.Mesh != "" || o.Model != "" || o.GridMap != "" || o.Light != nil || o.Camera != nil || o.PosZ != 0 {
				return true
			}
			if walk(o.Children) {
				return true
			}
		}
		return false
	}
	for i := range doc.Layers {
		if walk(doc.Layers[i].Objects) {
			return true
		}
	}
	return false
}

// PlacementPointToObject converts one procgen.PlacementPoint (with Prefab or Mesh set) into a deterministic ObjectDoc with idPrefix prepended to its ID. A 3D object stands at the point's terrain height plus its height offset, turned by the point's full orientation (PlacementPoint.Euler3D); a 2D object takes only the point's position, rotation and scale. Tile-only points have no ObjectDoc representation (ok == false).
func PlacementPointToObject(pt procgen.PlacementPoint, idPrefix string, is3D bool, scaleX, scaleY float32) (ObjectDoc, bool) {
	if pt.Prefab == "" && pt.Mesh == "" {
		return ObjectDoc{}, false
	}
	if scaleX == 0 {
		scaleX = 1
	}
	if scaleY == 0 {
		scaleY = 1
	}
	id := sanitizePlacementIdent(pt.ID)
	if idPrefix != "" {
		id = idPrefix + "_" + id
	}
	groups := []string{PlacementGeneratedGroup}
	stepGroup := sanitizePlacementGroupName(pt.Step)
	if stepGroup != PlacementGeneratedGroup {
		groups = append(groups, stepGroup)
	}
	slices.Sort(groups)

	obj := ObjectDoc{
		ID:     id,
		Groups: groups,
	}
	if is3D {
		obj.X = pt.X
		obj.Y = pt.Height + pt.HeightOffset
		obj.PosZ = pt.Y
		rx, ry, rz := pt.Euler3D()
		obj.RotX = cleanZero32(rx)
		obj.RotY = cleanZero32(ry)
		obj.RotZ = cleanZero32(rz)
		if pt.Scale != 0 && pt.Scale != 1 {
			s := pt.Scale
			obj.ScaleX = Float32(s)
			obj.ScaleY = Float32(s)
			obj.ScaleZ = Float32(s)
		}
	} else {
		obj.X = pt.X * scaleX
		obj.Y = pt.Y * scaleY
		if pt.Rotation != 0 {
			obj.Rotation = cleanZero32(float32(float64(pt.Rotation) * (math.Pi / 180.0)))
		}
		if pt.Scale != 0 && pt.Scale != 1 {
			s := pt.Scale
			obj.ScaleX = Float32(s)
			obj.ScaleY = Float32(s)
		}
	}

	switch {
	case pt.Prefab != "":
		lower := strings.ToLower(pt.Prefab)
		if strings.HasSuffix(lower, ".scene.yaml") || strings.HasSuffix(lower, ".scene.yml") {
			obj.Scene = pt.Prefab
		} else {
			obj.Prefab = pt.Prefab
		}
	case pt.Mesh != "":
		if slices.Contains(MeshPrimitives(), pt.Mesh) {
			obj.Mesh = pt.Mesh
		} else {
			obj.Model = pt.Mesh
		}
	}
	return obj, true
}

func cleanZero32(v float32) float32 {
	if v == 0 {
		return 0
	}
	return v
}

// ApplyPlacement runs p against doc and writes its spawned prefabs and meshes into a clearly marked generated group ObjectDoc on the target layer, replacing any previous generated group for the same GroupID/Source while leaving hand-placed objects untouched. Any tile spawns are painted onto the target layer's inline tilemap when present.
func ApplyPlacement(doc *SceneDoc, p *procgen.Placement, opts PlacementSceneOptions) (*PlacementApplyResult, error) {
	if doc == nil {
		return nil, fmt.Errorf("sceneformat: nil scene document")
	}
	if p == nil {
		return nil, fmt.Errorf("sceneformat: nil placement")
	}
	in, err := ExtractPlacementInput(doc, opts)
	if err != nil {
		return nil, err
	}
	in, err = ResolvePlacementDensityMaps(p, in, opts)
	if err != nil {
		return nil, err
	}
	points, err := p.Points(in)
	if err != nil {
		return nil, err
	}

	groupID := opts.GroupID
	if groupID == "" {
		groupID = DefaultPlacementGroupID(opts.Source)
	}
	is3D := sceneLooks3D(doc, in.Heightmap != nil)
	if opts.Is3D != nil {
		is3D = *opts.Is3D
	}

	// Ensure scene version supports Scene/Model if generated objects use them.
	children := make([]ObjectDoc, 0, len(points))
	var tilePts []procgen.PlacementPoint
	needsV2 := false
	for _, pt := range points {
		if pt.Tile != 0 {
			tilePts = append(tilePts, pt)
			continue
		}
		if obj, ok := PlacementPointToObject(pt, groupID, is3D, opts.CellScaleX, opts.CellScaleY); ok {
			if obj.Scene != "" || obj.Model != "" {
				needsV2 = true
			}
			children = append(children, obj)
		}
	}
	if needsV2 && doc.Version < 2 {
		doc.Version = 2
	}

	layerIdx := selectPlacementLayer(doc, opts.Layer)
	props := map[string]any{
		"generated": true,
	}
	if opts.Source != "" {
		props["placement"] = opts.Source
	}
	if p.Seed <= math.MaxInt64 {
		props["seed"] = int(p.Seed)
	} else {
		props["seed"] = strconv.FormatUint(p.Seed, 10)
	}

	group := ObjectDoc{
		ID:         groupID,
		Name:       "Generated: " + groupID,
		Groups:     []string{PlacementGeneratedGroup},
		Properties: props,
		Children:   children,
	}

	// Refuse to overwrite a hand-placed object that happens to share groupID.
	for li := range doc.Layers {
		for oi := range doc.Layers[li].Objects {
			existing := &doc.Layers[li].Objects[oi]
			if existing.ID == groupID && !IsGeneratedPlacementGroup(existing) {
				return nil, fmt.Errorf("sceneformat: object %q already exists and is not a generated placement group", groupID)
			}
		}
	}

	// Replace existing generated group with the same ID (or same placement source) in place, remove it when empty, or append to the target layer.
	replaced := false
	for li := range doc.Layers {
		objs := doc.Layers[li].Objects
		for oi := range objs {
			existing := &objs[oi]
			sameID := existing.ID == groupID
			sameSrc := opts.Source != "" && IsGeneratedPlacementGroup(existing) && existing.Properties["placement"] == opts.Source
			if sameID || sameSrc {
				if li == layerIdx && len(children) > 0 {
					doc.Layers[li].Objects[oi] = group
					replaced = true
				} else {
					doc.Layers[li].Objects = slices.Delete(doc.Layers[li].Objects, oi, oi+1)
				}
				break
			}
		}
	}
	if !replaced && len(children) > 0 {
		doc.Layers[layerIdx].Objects = append(doc.Layers[layerIdx].Objects, group)
	}

	tilesPainted := paintPlacementTiles(doc, layerIdx, opts.TileLayer, tilePts)

	return &PlacementApplyResult{
		GroupID:       groupID,
		Layer:         doc.Layers[layerIdx].Name,
		Points:        points,
		ObjectsPlaced: len(children),
		TilesPainted:  tilesPainted,
	}, nil
}

func selectPlacementLayer(doc *SceneDoc, want string) int {
	if want != "" {
		for i := range doc.Layers {
			if doc.Layers[i].Name == want {
				return i
			}
		}
		doc.Layers = append(doc.Layers, LayerDoc{Name: want, Space: SpaceWorld})
		return len(doc.Layers) - 1
	}
	for i := range doc.Layers {
		if doc.Layers[i].EffectiveSpace() == SpaceWorld {
			return i
		}
	}
	if len(doc.Layers) > 0 {
		return 0
	}
	doc.Layers = append(doc.Layers, LayerDoc{Name: "placement", Space: SpaceWorld})
	return 0
}

func paintPlacementTiles(doc *SceneDoc, layerIdx int, tileLayer string, pts []procgen.PlacementPoint) int {
	if len(pts) == 0 || layerIdx < 0 || layerIdx >= len(doc.Layers) {
		return 0
	}
	tm := doc.Layers[layerIdx].Tilemap
	if tm == nil {
		for i := range doc.Layers {
			if doc.Layers[i].Tilemap != nil {
				tm = doc.Layers[i].Tilemap
				break
			}
		}
	}
	if tm == nil {
		return 0
	}
	if tm.Ref != "" && doc.Tilemaps != nil {
		if ref, ok := doc.Tilemaps[tm.Ref]; ok && ref != nil {
			tm = ref
		}
	}
	if tm.Width <= 0 || tm.Height <= 0 {
		return 0
	}
	painted := 0
	if len(tm.TileLayers) > 0 {
		tlIdx := 0
		if tileLayer != "" {
			tlIdx = -1
			for i := range tm.TileLayers {
				if tm.TileLayers[i].Name == tileLayer {
					tlIdx = i
					break
				}
			}
			if tlIdx < 0 {
				return 0
			}
		}
		tl := &tm.TileLayers[tlIdx]
		for _, pt := range pts {
			col := int(math.Floor(float64(pt.X)))
			row := int(math.Floor(float64(pt.Y)))
			if col < 0 || col >= tm.Width || row < 0 || row >= tm.Height {
				continue
			}
			if err := tl.SetCell(col, row, pt.Tile); err == nil {
				painted++
			}
		}
		return painted
	}
	if len(tm.Data) >= tm.Width*tm.Height {
		for _, pt := range pts {
			col := int(math.Floor(float64(pt.X)))
			row := int(math.Floor(float64(pt.Y)))
			if col < 0 || col >= tm.Width || row < 0 || row >= tm.Height {
				continue
			}
			tm.Data[row*tm.Width+col] = int(pt.Tile)
			painted++
		}
	}
	return painted
}

// PlacementCellForKey returns the procgen.PlacementCell world bounds corresponding to a partitioned scene's CellKey.
func PlacementCellForKey(part *Partition, key CellKey) (procgen.PlacementCell, error) {
	if part == nil {
		return procgen.PlacementCell{}, fmt.Errorf("sceneformat: nil partition")
	}
	cellSize := part.CellSize
	if key.Grid != "" {
		found := false
		for _, g := range part.Grids {
			if g.Name == key.Grid {
				cellSize = g.CellSize
				found = true
				break
			}
		}
		if !found {
			return procgen.PlacementCell{}, fmt.Errorf("sceneformat: partition has no grid %q", key.Grid)
		}
	}
	if math.IsNaN(cellSize) || math.IsInf(cellSize, 0) || cellSize <= 0 {
		return procgen.PlacementCell{}, fmt.Errorf("sceneformat: partition cellSize %v must be positive", cellSize)
	}
	minX := float64(key.Coord.X) * cellSize
	minY := float64(key.Coord.Y) * cellSize
	return procgen.PlacementCell{
		X:    key.Coord.X,
		Y:    key.Coord.Y,
		MinX: minX,
		MinY: minY,
		MaxX: minX + cellSize,
		MaxY: minY + cellSize,
	}, nil
}

// RunPlacementForCell runs p deterministically for one streamed cell of a partitioned scene and converts the resulting points into ObjectDocs ready to instantiate while that cell is loaded. Seamless steps (see procgen.Placement.PointsForCell) give each cell the points a run over the whole world has there.
//
// Density maps that in does not hold are loaded from opts.FS by ResolvePlacementDensityMaps on every call; call it once and pass its result as in to load them once for all cells.
func RunPlacementForCell(p *procgen.Placement, in procgen.PlacementInput, part *Partition, key CellKey, opts PlacementSceneOptions) ([]procgen.PlacementPoint, []ObjectDoc, error) {
	if p == nil {
		return nil, nil, fmt.Errorf("sceneformat: nil placement")
	}
	cell, err := PlacementCellForKey(part, key)
	if err != nil {
		return nil, nil, err
	}
	in, err = ResolvePlacementDensityMaps(p, in, opts)
	if err != nil {
		return nil, nil, err
	}
	points, err := p.PointsForCell(in, cell)
	if err != nil {
		return nil, nil, err
	}
	is3D := part.EffectivePlane() == PartitionPlaneXZ || in.Heightmap != nil
	if opts.Is3D != nil {
		is3D = *opts.Is3D
	}
	prefix := opts.GroupID
	if prefix == "" {
		prefix = DefaultPlacementGroupID(opts.Source)
	}
	objs := make([]ObjectDoc, 0, len(points))
	for _, pt := range points {
		if obj, ok := PlacementPointToObject(pt, prefix, is3D, opts.CellScaleX, opts.CellScaleY); ok {
			objs = append(objs, obj)
		}
	}
	return points, objs, nil
}

// ResolvePlacementDensityMaps returns in with the density maps p's density steps name loaded into its DensityMaps. A name that in.DensityMaps or in.Heightmap.FoliageDensity already holds is left as it is; any other is read from opts.FS as a grayscale PNG at the name's path relative to the directory of opts.Source (the FS root when Source is empty), so a placement can name "trees.density.png" beside it. in.DensityMaps is copied, never modified, and in is returned unchanged when opts.FS is nil or nothing needs loading.
func ResolvePlacementDensityMaps(p *procgen.Placement, in procgen.PlacementInput, opts PlacementSceneOptions) (procgen.PlacementInput, error) {
	if p == nil || opts.FS == nil {
		return in, nil
	}
	dir := "."
	if opts.Source != "" {
		dir = path.Dir(opts.Source)
	}
	var loaded map[string]*world3d.DensityMap
	for i := range p.Steps {
		name := p.Steps[i].DensityMap
		if name == "" || in.DensityMaps[name] != nil || loaded[name] != nil {
			continue
		}
		if in.Heightmap != nil && in.Heightmap.FoliageDensity[name] != nil {
			continue
		}
		file, err := joinProjectRelPath(dir, name)
		if err != nil {
			return in, fmt.Errorf("sceneformat: placement step %q densityMap: %w", p.Steps[i].ID, err)
		}
		dm, err := readDensityMapPNG(opts.FS, file)
		if err != nil {
			return in, fmt.Errorf("sceneformat: placement step %q densityMap %q: %w", p.Steps[i].ID, name, err)
		}
		if loaded == nil {
			loaded = make(map[string]*world3d.DensityMap)
		}
		loaded[name] = dm
	}
	if len(loaded) == 0 {
		return in, nil
	}
	maps := make(map[string]*world3d.DensityMap, len(in.DensityMaps)+len(loaded))
	for k, v := range in.DensityMaps {
		maps[k] = v
	}
	for k, v := range loaded {
		maps[k] = v
	}
	in.DensityMaps = maps
	return in, nil
}

// readDensityMapPNG decodes the PNG at name in fsys into a density map.
func readDensityMapPNG(fsys fs.FS, name string) (*world3d.DensityMap, error) {
	f, err := fsys.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	img, err := png.Decode(f)
	if err != nil {
		return nil, fmt.Errorf("decode %s: %w", name, err)
	}
	dm := world3d.LoadDensityMapGray(img)
	if dm.Width <= 0 || dm.Height <= 0 {
		return nil, fmt.Errorf("%s has no pixels", name)
	}
	return dm, nil
}
