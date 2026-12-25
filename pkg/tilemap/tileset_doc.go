package tilemap

import (
	"bytes"
	"cmp"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/physics"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// TilesetFormatVersion is the original schema version (1) of the YAML tileset format (*.tileset.yaml).
// ParseTileset and EncodeTileset read and write versions TilesetFormatVersion through TilesetCurrentVersion.
const TilesetFormatVersion = 1

// TilesetCurrentVersion is the newest schema version (2) of the YAML tileset format (*.tileset.yaml), adding physicsLayers, navigationLayers, customData, scenes, per-tile physics layers, per-tile navigation polygons, typed custom data, Y-sort origin, and tile alternatives.
const TilesetCurrentVersion = 2

// TilesetSchemaURL is where the JSON Schema of version 1 tileset documents is published. EncodeTileset names it in TilesetSchemaComment on the first line of version 1 files.
const TilesetSchemaURL = "https://nsgo.games/schemas/tileset.v1.json"

// TilesetSchemaURLV2 is where the JSON Schema of version 2 tileset documents is published. EncodeTileset names it in TilesetSchemaCommentV2 on the first line of version 2 files.
const TilesetSchemaURLV2 = "https://nsgo.games/schemas/tileset.v2.json"

// TilesetSchemaComment is the first line EncodeTileset writes for version 1 tileset documents: a YAML comment that points a YAML language server at TilesetSchemaURL. ParseTileset ignores it like any other comment.
const TilesetSchemaComment = "# yaml-language-server: $schema=" + TilesetSchemaURL

// TilesetSchemaCommentV2 is the first line EncodeTileset writes for version 2 tileset documents, pointing a YAML language server at TilesetSchemaURLV2.
const TilesetSchemaCommentV2 = "# yaml-language-server: $schema=" + TilesetSchemaURLV2

// TilesetSchemaCommentFor returns the YAML language server schema comment EncodeTileset writes for version: TilesetSchemaComment for version 1 and TilesetSchemaCommentV2 for version 2.
func TilesetSchemaCommentFor(version int) string {
	if version == TilesetCurrentVersion {
		return TilesetSchemaCommentV2
	}
	return TilesetSchemaComment
}

// MaxTilesetTiles is the most tiles one YAML tileset may define, its TileCount or the length of its Frames.
const MaxTilesetTiles = 1 << 24

// AnimationModeDefault plays all grid cells using an animated tile in lockstep.
const AnimationModeDefault = "default"

// AnimationModeRandomStart staggers each grid cell's animation phase deterministically from its (col, row) coordinates.
const AnimationModeRandomStart = "random_start"

// fixTilesetDoc is the fix for a tileset document error that has no more specific one.
const fixTilesetDoc = "correct the tileset to match its schema in https://nsgo.games/docs/tilemap/"

// TilesetDoc is a versioned YAML tileset (*.tileset.yaml): what each tile of one image or sprite atlas is, its custom properties, collision flags and shapes, physics layers, navigation layers, animation and terrain, defined once so that maps only place tiles. Tilemap.AddTilesetDoc builds it into a Tileset.
//
// A tileset draws its tiles either from a grid image (Image, Columns and TileCount, with optional Spacing and Margin) or from frames of a sprite atlas (Atlas and Frames); exactly one of Image and Atlas is set. A tile's local ID is its index in the grid, row by row from the top left, or in Frames, starting at 0.
type TilesetDoc struct {
	// Version is the schema version, from TilesetFormatVersion (1) to TilesetCurrentVersion (2).
	Version int `yaml:"version" schema:"required"`
	// Name is the tileset's human-readable name.
	Name string `yaml:"name,omitempty"`
	// TileWidth and TileHeight are each tile's size in points; both must be positive.
	TileWidth  int `yaml:"tileWidth" schema:"required,exclusiveMinimum=0"`
	TileHeight int `yaml:"tileHeight" schema:"required,exclusiveMinimum=0"`
	// Image is the grid image the tiles are cut from, a slash-separated path from the project root such as "tiles/cave.png". It requires Columns and TileCount.
	Image string `yaml:"image,omitempty"`
	// Columns is how many tiles one row of Image holds.
	Columns int `yaml:"columns,omitempty" schema:"minimum=0"`
	// TileCount is how many tiles Image holds, at most MaxTilesetTiles.
	TileCount int `yaml:"tileCount,omitempty" schema:"minimum=0"`
	// Spacing is the gap in points between neighbouring tiles of Image, and Margin the gap around its edge.
	Spacing int `yaml:"spacing,omitempty" schema:"minimum=0"`
	Margin  int `yaml:"margin,omitempty" schema:"minimum=0"`
	// Atlas names the sprite atlas the tiles are frames of, as a scene's sprites name atlases. It requires Frames.
	Atlas string `yaml:"atlas,omitempty"`
	// Frames are the names of Atlas's frames that are the tiles, in local ID order, at most MaxTilesetTiles and each named once.
	Frames []string `yaml:"frames,omitempty"`
	// Properties are custom properties of the whole tileset, each a bool, an integer, a number or a string. EncodeTileset writes a whole-number float with a decimal point (2.0), so that it reads back as a float.
	Properties map[string]any `yaml:"properties,omitempty"`
	// PhysicsLayers declares named physics layers for version 2 tilesets, each with collision layer/mask names and an optional default physics material file.
	PhysicsLayers []TilesetPhysicsLayerDoc `yaml:"physicsLayers,omitempty"`
	// NavigationLayers declares named navigation layers for version 2 tilesets.
	NavigationLayers []TilesetNavigationLayerDoc `yaml:"navigationLayers,omitempty"`
	// CustomData declares named, typed custom data layers for version 2 tilesets, validated on load for every tile's Data map.
	CustomData []CustomDataLayerDoc `yaml:"customData,omitempty"`
	// Scenes declares scene tiles for version 2 tilesets, each mapping a local tile ID to a scene file instanced when placed on a tile layer.
	Scenes []SceneTileDoc `yaml:"scenes,omitempty"`
	// Terrains are the terrain sets the tiles' Terrain fields name, each with a unique name.
	Terrains []TerrainDoc `yaml:"terrains,omitempty"`
	// Tiles describe the tiles that carry anything beyond their picture, in ascending ID order with each ID at most once. A tile left out has no properties, flags, shapes, physics, navigation, custom data, alternatives, animation or terrain.
	Tiles []TileDoc `yaml:"tiles,omitempty"`
}

// CustomDataLayerDoc declares one named, typed custom data layer in a version 2 TilesetDoc.
type CustomDataLayerDoc struct {
	// Name uniquely identifies the custom data layer within the tileset; tiles reference it under TileDoc.Data.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Type is the declared value kind: "int", "float", "bool", or "string".
	Type string `yaml:"type" schema:"required,enum=int|float|bool|string"`
	// Enum optionally restricts "string" values (and Default) to this list of allowed non-empty strings.
	Enum []string `yaml:"enum,omitempty,flow"`
	// Default optionally sets the fallback value returned when a tile omits this custom data layer.
	Default *any `yaml:"default,omitempty"`
}

// SceneTileDoc declares one scene tile in a version 2 TilesetDoc: a local tile ID that places an instance of a scene file when placed on a tile layer.
type SceneTileDoc struct {
	// ID is the scene tile's local tile ID (>= 0, unique, in ascending order, and not colliding with the tileset's image or atlas tiles).
	ID int `yaml:"id" schema:"required,minimum=0"`
	// Scene is the slash-separated path from the project root of the scene file (*.scene.yaml) to instance at each cell holding this tile.
	Scene string `yaml:"scene" schema:"required,minLength=1"`
	// DisplayFrame optionally names an atlas or icon frame shown in tile palettes for this scene tile.
	DisplayFrame string `yaml:"displayFrame,omitempty"`
	// Align optionally chooses how the instanced scene's origin aligns inside the tile cell: "topLeft" (default when omitted), "center", or "bottomCenter".
	Align string `yaml:"align,omitempty" schema:"enum=topLeft|center|bottomCenter"`
	// OffsetX and OffsetY add an optional placement offset in points after Align.
	OffsetX float32 `yaml:"offsetX,omitempty"`
	OffsetY float32 `yaml:"offsetY,omitempty"`
	// Overrides optionally overrides fields, properties, or components on objects of Scene, keyed by each target object's ID inside Scene.
	Overrides map[string]map[string]any `yaml:"overrides,omitempty"`
}

// TileAlternativeDoc describes one alternative variant of a tile in a version 2 TilesetDoc:
// sharing the base tile's image/atlas cell while applying its own flip/transpose, color tint,
// draw Z offset, Y-sort origin offset, texture origin offset, optional collision shapes, and optional typed custom data overrides.
type TileAlternativeDoc struct {
	// Alt is the positive alternative ID (>= 1, unique and in ascending order per tile), addressed in cell text as "<id>a<alt>" (such as "12a1").
	Alt int `yaml:"alt" schema:"required,minimum=1"`
	// FlipH mirrors the tile horizontally.
	FlipH bool `yaml:"flipH,omitempty"`
	// FlipV mirrors the tile vertically.
	FlipV bool `yaml:"flipV,omitempty"`
	// FlipD transposes the tile across its diagonal (swapping X and Y axes before FlipH and FlipV, matching tilemap.FlipDiagonal).
	FlipD bool `yaml:"flipD,omitempty"`
	// Tint is an optional hex color ("#rrggbb" or "#rrggbbaa") multiplying the tile's color (and composing multiplicatively with layer and scene modulate).
	Tint string `yaml:"tint,omitempty"`
	// Z is the tile's draw order offset relative to the layer (0 draws with the layer, negative beneath, positive above).
	Z int `yaml:"z,omitempty"`
	// YSortOriginY overrides the tile's vertical Y-sort origin offset in points relative to the cell's bottom edge when Y-sorting is enabled.
	YSortOriginY *float32 `yaml:"ySortOriginY,omitempty"`
	// TextureOriginX and TextureOriginY shift where the tile's texture draws in points relative to its cell placement.
	TextureOriginX float32 `yaml:"textureOriginX,omitempty"`
	TextureOriginY float32 `yaml:"textureOriginY,omitempty"`
	// Weight is the alternative's optional relative selection weight for weighted alternative picking (>= 0; omitted defaults to 1, 0 excludes it from weighted picks).
	Weight *float64 `yaml:"weight,omitempty" schema:"minimum=0"`
	// Data optionally overrides declared customData layer values for this alternative; omitted keys inherit from the base tile and then the layer's Default.
	Data map[string]any `yaml:"data,omitempty"`
	// Shapes optionally overrides the base tile's collision shapes for this alternative.
	Shapes []TileShapeDoc `yaml:"shapes,omitempty"`
}

// TilesetPhysicsLayerDoc declares one named physics collision layer in a version 2 TilesetDoc.
type TilesetPhysicsLayerDoc struct {
	// Name uniquely identifies the physics layer within the tileset; tiles reference it under TileDoc.Physics.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Layer names the collision layers this layer belongs to (matching game.yaml physics.layers). Empty defaults to all layers.
	Layer []string `yaml:"layer,omitempty,flow"`
	// Mask names the collision layers this layer collides with (matching game.yaml physics.layers). Empty defaults to all layers.
	Mask []string `yaml:"mask,omitempty,flow"`
	// Material optionally names a shared physics material file (such as "materials/stone.physics.yaml") by its slash-separated path from the project root.
	Material string `yaml:"material,omitempty"`
}

// TilesetNavigationLayerDoc declares one named navigation layer in a version 2 TilesetDoc.
type TilesetNavigationLayerDoc struct {
	// Name uniquely identifies the navigation layer within the tileset; tiles reference it under TileDoc.Navigation.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Flags holds optional navigation layer traversal bits (matching pathfind.NavFlags; 0 defaults to walk).
	Flags uint32 `yaml:"flags,omitempty"`
}

// TilePhysicsDoc describes one tile's collision shapes, one-way mode, constant surface velocity and material override on one physics layer in a version 2 TilesetDoc.
type TilePhysicsDoc struct {
	// Shapes are the tile's collision shapes on this physics layer, in tile coordinates. When omitted, the tile occupies its whole cell on this layer.
	Shapes []TileShapeDoc `yaml:"shapes,omitempty"`
	// OneWay makes this tile's shapes on this physics layer block only from above.
	OneWay bool `yaml:"oneWay,omitempty"`
	// VelocityX and VelocityY set the constant linear surface velocity in world units per second (for example a conveyor belt).
	VelocityX float32 `yaml:"velocityX,omitempty"`
	VelocityY float32 `yaml:"velocityY,omitempty"`
	// AngularVelocity sets the constant angular surface velocity in radians per second about the tile center.
	AngularVelocity float32 `yaml:"angularVelocity,omitempty"`
	// Material optionally overrides the physics layer's material with a slash-separated path from the project root (such as "materials/ice.physics.yaml").
	Material string `yaml:"material,omitempty"`
}

// TileNavigationDoc describes one tile's walkable navigation polygons, area ID and optional flags on one navigation layer in a version 2 TilesetDoc. Exactly one of Polygon and Polygons is set.
type TileNavigationDoc struct {
	// Polygon is the walkable polygon in the tile's coordinates, as [x, y] pairs (at least 3 points): shorthand for Polygons with one polygon.
	Polygon [][]float32 `yaml:"polygon,omitempty,flow"`
	// Polygons are the tile's separate walkable polygons in its coordinates, each as [x, y] pairs (at least 3 points), such as the two walkways of a bridge tile with rails or the floor around a pillar.
	Polygons [][][]float32 `yaml:"polygons,omitempty,flow"`
	// Area is the navigation area ID (0 for default, matching pathfind.NavArea).
	Area uint8 `yaml:"area,omitempty"`
	// Flags holds optional per-tile navigation flags overriding the navigation layer's Flags when non-zero.
	Flags uint32 `yaml:"flags,omitempty"`
}

// TerrainDoc is one terrain set of a TilesetDoc: a family of tiles, such as the edges and corners of grass, from which autotiling picks a tile by which neighbouring cells hold the same terrain (Tilemap.ApplyAutotile).
type TerrainDoc struct {
	// Name identifies the terrain within the tileset; tiles name it in TileDoc.Terrain.
	Name string `yaml:"name" schema:"required,minLength=1"`
	// Mode is "cardinal", which matches the four edge neighbours (Autotile4, 16 tiles), "blob", which also matches a corner neighbour when both edges beside it match (Autotile8, 47 tiles), or "corner" (version 2), which matches the four corners of the cell as Tiled's corner Wang set and Godot's match-corners mode do (AutotileCorner, 16 tiles).
	Mode string `yaml:"mode" schema:"required,enum=cardinal|blob|corner"`
	// Edge (version 2) is "empty" (the default), which treats cells beyond the map's edge as holding no terrain, or "extend", which treats them as the same terrain, so terrain running to the edge keeps its interior tiles there (AutotileSet.Edge).
	Edge string `yaml:"edge,omitempty" schema:"enum=empty|extend"`
	// Default is the optional local tile ID used when a cell's neighbour mask has no tile mapped to it. When omitted, the tile of the terrain that lists no neighbours (mask 0) is the default.
	Default *int `yaml:"default,omitempty" schema:"minimum=0"`
}

// TileDoc describes one tile of a TilesetDoc.
type TileDoc struct {
	// ID is the tile's local ID, from 0 to the tileset's tile count less 1.
	ID int `yaml:"id" schema:"required,minimum=0"`
	// Name is an optional human-readable name for the tile, such as "stone" or "moss".
	Name string `yaml:"name,omitempty"`
	// Solid sets TileSolid on the tile, so collision queries and tileshape treat its cells as blocked.
	Solid bool `yaml:"solid,omitempty"`
	// OneWay sets TileOneWay on the tile, a platform that blocks only from above.
	OneWay bool `yaml:"oneWay,omitempty"`
	// Flags are further TileFlags bits the game defines, such as a water or ladder bit, set on the tile beside Solid and OneWay.
	Flags TileFlags `yaml:"flags,omitempty"`
	// Weight is the tile's optional relative selection weight for random and variant brushes (>= 0; omitted defaults to 1).
	Weight *float64 `yaml:"weight,omitempty" schema:"minimum=0"`
	// Properties are the tile's custom properties, each a bool, an integer, a number or a string, as Tilemap.TileProperties returns them.
	Properties map[string]any `yaml:"properties,omitempty"`
	// Data holds typed custom data values keyed by names declared in TilesetDoc.CustomData (version 2).
	Data map[string]any `yaml:"data,omitempty"`
	// YSortOriginY optionally sets the tile's vertical Y-sort origin offset in points relative to the cell's bottom edge (version 2).
	YSortOriginY *float32 `yaml:"ySortOriginY,omitempty"`
	// Alternatives lists alternative variants of this tile in ascending Alt order (version 2).
	Alternatives []TileAlternativeDoc `yaml:"alternatives,omitempty"`
	// Shapes are the tile's collision shapes in its own coordinates, (0, 0) at its top left, as Tileset.Shapes holds them.
	Shapes []TileShapeDoc `yaml:"shapes,omitempty"`
	// Physics maps declared physics layer names (from TilesetDoc.PhysicsLayers) to this tile's collision shapes, one-way mode, surface velocity and material override (version 2).
	Physics map[string]TilePhysicsDoc `yaml:"physics,omitempty"`
	// Navigation maps declared navigation layer names (from TilesetDoc.NavigationLayers) to this tile's walkable navigation polygon and area (version 2).
	Navigation map[string]TileNavigationDoc `yaml:"navigation,omitempty"`
	// Animation, when set, makes the tile cycle through these frames in a loop as Tilemap.Update advances time.
	Animation []TileFrameDoc `yaml:"animation,omitempty"`
	// AnimationSpeed optionally scales the tile's animation playback speed (version 2; >= 0, omitted defaults to 1.0, 0 starts paused). Requires Animation.
	AnimationSpeed *float64 `yaml:"animationSpeed,omitempty" schema:"minimum=0"`
	// AnimationMode optionally selects how grid cells phase this tile's animation (version 2; "default" or "random_start"). Requires Animation.
	AnimationMode string `yaml:"animationMode,omitempty" schema:"enum=default|random_start"`
	// Terrain names the entry of TilesetDoc.Terrains the tile belongs to.
	Terrain string `yaml:"terrain,omitempty"`
	// Neighbors lists the directions in which a cell of the same terrain lies next to a cell this tile fills: north, east, south and west, and for a blob terrain also northeast, southeast, southwest and northwest, each only with both edges beside it (northeast with north and east), since a corner matches only when they do. A corner terrain lists only the corners northeast, southeast, southwest and northwest that lie inside the terrain. No two tiles of one terrain list the same set, and the tile that lists none is the terrain's default. It requires Terrain.
	Neighbors []string `yaml:"neighbors,omitempty,flow"`
}

// TileShapeDoc is one collision shape of a tile, in the tile's coordinates.
type TileShapeDoc struct {
	// Kind is "rect" or "ellipse", given by X, Y, Width and Height, or "polygon" or "polyline", given by Points. An ellipse becomes a polygon of EllipseShapeSegments edges.
	Kind string `yaml:"kind" schema:"required,enum=rect|ellipse|polygon|polyline"`
	// Name and Type label the shape for game code, as a Tiled object's name and type do.
	Name string `yaml:"name,omitempty"`
	Type string `yaml:"type,omitempty"`
	// X and Y are the top left of a rect or ellipse's box, and Width and Height its positive size.
	X      float32 `yaml:"x,omitempty"`
	Y      float32 `yaml:"y,omitempty"`
	Width  float32 `yaml:"width,omitempty" schema:"minimum=0"`
	Height float32 `yaml:"height,omitempty" schema:"minimum=0"`
	// Points are the [x, y] vertices of a polygon (at least 3) or polyline (at least 2).
	Points [][]float32 `yaml:"points,omitempty,flow"`
	// Properties are the shape's custom properties, each a bool, an integer, a number or a string.
	Properties map[string]any `yaml:"properties,omitempty"`
}

// TileFrameDoc is one frame of a tile's animation.
type TileFrameDoc struct {
	// Tile is the local ID of the tile the frame shows. It is required, so a frame never shows tile 0 by omission.
	Tile int `yaml:"tile" schema:"required,minimum=0"`
	// Duration is how long the frame shows, positive, written as a Go duration such as 150ms.
	Duration time.Duration `yaml:"duration" schema:"required"`
}

// TilesetAssets resolves the image, atlas, collision layer names and physics materials a TilesetDoc names, for Tilemap.AddTilesetDoc.
type TilesetAssets struct {
	// Image returns the image at a tileset's Image path. When nil the image is core.ImageSource{URI: path}.
	Image func(path string) (core.ImageSource, error)
	// Atlas returns the atlas a tileset's Atlas names. It is required for an atlas tileset.
	Atlas func(name string) (*sprite.Atlas, error)
	// LayerMask optionally resolves collision layer names from PhysicsLayers[*].Layer / Mask into a physics.LayerMask (for example using project.Physics.LayerMask2D). When nil, Layer and Mask remain 0 (physics.LayerAll) while LayerNames and MaskNames are preserved.
	LayerMask func(names []string) (physics.LayerMask, error)
	// PhysicsMaterial optionally resolves a physics material file path (such as "materials/stone.physics.yaml") into a TileMaterial. When nil, MaterialPath is preserved and Material stays zero.
	PhysicsMaterial func(path string) (TileMaterial, error)
}

// Terrain is one terrain set of a tileset, from a TilesetDoc's Terrains: the autotile set that maps the neighbour mask of a cell to the terrain's tile, in global tile IDs, ready for Tilemap.ApplyAutotile and Tilemap.SetAutotile with Contains as their terrainID.
type Terrain struct {
	// Name is the terrain's name in its tileset.
	Name string
	// Autotile maps neighbour masks to the terrain's GIDs; its Default is the tile that lists no neighbours, or 0 when none does.
	Autotile AutotileSet
}

// Contains reports whether gid, flip bits ignored, is one of the terrain's tiles.
func (t *Terrain) Contains(gid uint32) bool {
	id := gid & TileIDMask
	if t == nil || id == 0 {
		return false
	}
	if t.Autotile.Default&TileIDMask == id {
		return true
	}
	for _, g := range t.Autotile.Tiles {
		if g&TileIDMask == id {
			return true
		}
	}
	return false
}

// Terrain returns the terrain set named name of the first of m's tilesets that defines one, or nil.
func (m *Tilemap) Terrain(name string) *Terrain {
	for _, ts := range m.Tilesets {
		if ts == nil {
			continue
		}
		for _, t := range ts.Terrains {
			if t != nil && t.Name == name {
				return t
			}
		}
	}
	return nil
}

// ApplyTerrain updates every cell belonging to the named terrain in layerIndex using its autotile rules, returning false when the terrain is not defined on any tileset of m or layerIndex is out of range.
func (m *Tilemap) ApplyTerrain(layerIndex int, terrainName string) bool {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return false
	}
	t := m.Terrain(terrainName)
	if t == nil {
		return false
	}
	m.ApplyAutotile(layerIndex, t.Autotile, t.Contains)
	return true
}

// SetTerrainTile places (placed=true) or removes (placed=false) a tile of the named terrain at (col, row) in layerIndex and updates that cell and its neighbors using SetAutotile, returning false when the terrain is not defined on any tileset of m or layerIndex is out of range.
func (m *Tilemap) SetTerrainTile(layerIndex, col, row int, terrainName string, placed bool) bool {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return false
	}
	t := m.Terrain(terrainName)
	if t == nil {
		return false
	}
	m.SetAutotile(layerIndex, col, row, placed, t.Autotile, t.Contains)
	return true
}

// ApplyTerrainRect updates every cell belonging to the named terrain inside [col, col+w) × [row, row+h) in layerIndex using ApplyAutotileRect, returning false when the terrain is not defined on any tileset of m or layerIndex is out of range.
func (m *Tilemap) ApplyTerrainRect(layerIndex, col, row, w, h int, terrainName string) bool {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return false
	}
	t := m.Terrain(terrainName)
	if t == nil {
		return false
	}
	m.ApplyAutotileRect(layerIndex, col, row, w, h, t.Autotile, t.Contains)
	return true
}

// ApplyTerrainCorners paints the cells of [col, col+w) × [row, row+h) in layerIndex with the named corner-mode terrain from the corners that hold it, using ApplyCornerAutotile, returning false when no tileset of m defines the terrain, its mode is not AutotileCorner, corner is nil or layerIndex is out of range.
//
// To change some corners of a painted map, pass a corner function that returns their new state and TerrainCorner for the others, with a rectangle holding every cell that touches them.
func (m *Tilemap) ApplyTerrainCorners(layerIndex, col, row, w, h int, terrainName string, corner func(col, row int) bool) bool {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) || corner == nil {
		return false
	}
	t := m.Terrain(terrainName)
	if t == nil || t.Autotile.Mode != AutotileCorner {
		return false
	}
	m.ApplyCornerAutotile(layerIndex, col, row, w, h, t.Autotile, corner, t.Contains)
	return true
}

// TerrainCorner reports whether the top-left corner of cell (col, row) holds the named corner-mode terrain, as ApplyCornerAutotile numbers corners, read from the tiles painted in the cells that share it, flipped tiles included; when those disagree, one that holds the terrain there is enough. It is false when no tileset of m defines the terrain or its mode is not AutotileCorner.
func (m *Tilemap) TerrainCorner(layerIndex, col, row int, terrainName string) bool {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return false
	}
	t := m.Terrain(terrainName)
	if t == nil || t.Autotile.Mode != AutotileCorner {
		return false
	}
	near := m.AutotileNeighbors(col, row)
	for _, c := range [4]struct {
		cell [2]int
		bit  uint8
	}{{[2]int{col, row}, MaskNorthWest}, {near[0], MaskSouthWest}, {near[6], MaskNorthEast}, {near[7], MaskSouthEast}} {
		if t.cornersOf(m.TileAt(layerIndex, c.cell[0], c.cell[1]))&c.bit != 0 {
			return true
		}
	}
	return false
}

// cornersOf returns the corner mask of the terrain that a cell holding gid shows, or 0 when gid is not one of the tiles mapped to a mask. A tile flipped otherwise than its entry in Tiles shows its corners flipped, as WangSet brushes read it.
func (t *Terrain) cornersOf(gid uint32) uint8 {
	if gid&TileIDMask == 0 {
		return 0
	}
	corners := [4]struct {
		bit  uint8
		slot int
	}{{MaskNorthEast, WangTopRight}, {MaskSouthEast, WangBottomRight}, {MaskSouthWest, WangBottomLeft}, {MaskNorthWest, WangTopLeft}}
	var out uint8
	for mask, g := range t.Autotile.Tiles {
		if g&TileIDMask != gid&TileIDMask {
			continue
		}
		var wid WangID
		for _, c := range corners {
			if mask&c.bit != 0 {
				wid[c.slot] = 1
			}
		}
		// Undo the flips of the entry in reverse order, then apply those of the cell.
		wid = transformWangID(wid, g&(FlipHorizontal|FlipVertical))
		wid = transformWangID(wid, g&FlipDiagonal)
		wid = transformWangID(wid, gid&FlipMask)
		for _, c := range corners {
			if wid[c.slot] != 0 {
				out |= c.bit
			}
		}
	}
	return out
}

// ReconcileChunkTerrain stitches autotile seams around coord for the named terrain in layerIndex using ReconcileChunkAutotile, returning false when the terrain is not defined on any tileset of m or layerIndex is out of range.
func (m *Tilemap) ReconcileChunkTerrain(layerIndex int, coord ChunkCoord, terrainName string) bool {
	if m == nil || layerIndex < 0 || layerIndex >= len(m.Layers) {
		return false
	}
	t := m.Terrain(terrainName)
	if t == nil {
		return false
	}
	m.ReconcileChunkAutotile(layerIndex, coord, t.Autotile, t.Contains)
	return true
}

// Clone returns a deep copy of doc, or nil when doc is nil.
func (doc *TilesetDoc) Clone() *TilesetDoc {
	if doc == nil {
		return nil
	}
	cp := *doc
	if doc.Frames != nil {
		cp.Frames = slices.Clone(doc.Frames)
	}
	if doc.Properties != nil {
		cp.Properties = maps.Clone(doc.Properties)
	}
	if doc.PhysicsLayers != nil {
		cp.PhysicsLayers = make([]TilesetPhysicsLayerDoc, len(doc.PhysicsLayers))
		for i, pl := range doc.PhysicsLayers {
			if pl.Layer != nil {
				pl.Layer = slices.Clone(pl.Layer)
			}
			if pl.Mask != nil {
				pl.Mask = slices.Clone(pl.Mask)
			}
			cp.PhysicsLayers[i] = pl
		}
	}
	if doc.NavigationLayers != nil {
		cp.NavigationLayers = slices.Clone(doc.NavigationLayers)
	}
	if doc.CustomData != nil {
		cp.CustomData = make([]CustomDataLayerDoc, len(doc.CustomData))
		for i, cd := range doc.CustomData {
			if cd.Enum != nil {
				cd.Enum = slices.Clone(cd.Enum)
			}
			if cd.Default != nil {
				v := *cd.Default
				cd.Default = &v
			}
			cp.CustomData[i] = cd
		}
	}
	if doc.Scenes != nil {
		cp.Scenes = make([]SceneTileDoc, len(doc.Scenes))
		for i, st := range doc.Scenes {
			if st.Overrides != nil {
				st.Overrides = cloneSceneTileOverrides(st.Overrides)
			}
			cp.Scenes[i] = st
		}
	}
	if doc.Terrains != nil {
		cp.Terrains = make([]TerrainDoc, len(doc.Terrains))
		for i, td := range doc.Terrains {
			if td.Default != nil {
				v := *td.Default
				td.Default = &v
			}
			cp.Terrains[i] = td
		}
	}
	if doc.Tiles != nil {
		cp.Tiles = make([]TileDoc, len(doc.Tiles))
		for i, tile := range doc.Tiles {
			if tile.Weight != nil {
				w := *tile.Weight
				tile.Weight = &w
			}
			if tile.Properties != nil {
				tile.Properties = maps.Clone(tile.Properties)
			}
			if tile.Data != nil {
				tile.Data = maps.Clone(tile.Data)
			}
			if tile.YSortOriginY != nil {
				v := *tile.YSortOriginY
				tile.YSortOriginY = &v
			}
			if tile.Alternatives != nil {
				alts := make([]TileAlternativeDoc, len(tile.Alternatives))
				for j, a := range tile.Alternatives {
					if a.YSortOriginY != nil {
						v := *a.YSortOriginY
						a.YSortOriginY = &v
					}
					if a.Weight != nil {
						w := *a.Weight
						a.Weight = &w
					}
					if a.Data != nil {
						a.Data = maps.Clone(a.Data)
					}
					if a.Shapes != nil {
						a.Shapes = cloneTileShapeDocs(a.Shapes)
					}
					alts[j] = a
				}
				tile.Alternatives = alts
			}
			if tile.Shapes != nil {
				tile.Shapes = cloneTileShapeDocs(tile.Shapes)
			}
			if tile.Physics != nil {
				phys := make(map[string]TilePhysicsDoc, len(tile.Physics))
				for k, tp := range tile.Physics {
					if tp.Shapes != nil {
						tp.Shapes = cloneTileShapeDocs(tp.Shapes)
					}
					phys[k] = tp
				}
				tile.Physics = phys
			}
			if tile.Navigation != nil {
				nav := make(map[string]TileNavigationDoc, len(tile.Navigation))
				for k, tn := range tile.Navigation {
					if tn.Polygon != nil {
						tn.Polygon = clonePointDocs(tn.Polygon)
					}
					if tn.Polygons != nil {
						polys := make([][][]float32, len(tn.Polygons))
						for j, poly := range tn.Polygons {
							if poly != nil {
								polys[j] = clonePointDocs(poly)
							}
						}
						tn.Polygons = polys
					}
					nav[k] = tn
				}
				tile.Navigation = nav
			}
			if tile.Animation != nil {
				tile.Animation = slices.Clone(tile.Animation)
			}
			if tile.AnimationSpeed != nil {
				s := *tile.AnimationSpeed
				tile.AnimationSpeed = &s
			}
			if tile.Neighbors != nil {
				tile.Neighbors = slices.Clone(tile.Neighbors)
			}
			cp.Tiles[i] = tile
		}
	}
	return &cp
}

// clonePointDocs returns a deep copy of a list of [x, y] points.
func clonePointDocs(pts [][]float32) [][]float32 {
	out := make([][]float32, len(pts))
	for i, pt := range pts {
		out[i] = slices.Clone(pt)
	}
	return out
}

// navDocPolygons returns every walkable polygon of n: Polygons, or Polygon alone when Polygons is empty.
func navDocPolygons(n TileNavigationDoc) [][][]float32 {
	if len(n.Polygons) > 0 {
		return n.Polygons
	}
	if n.Polygon != nil {
		return [][][]float32{n.Polygon}
	}
	return nil
}

// buildDocTerrains constructs runtime Terrain values from doc using firstGID (defaulting to 1 when 0).
func buildDocTerrains(doc *TilesetDoc, firstGID uint32) []*Terrain {
	if doc == nil || len(doc.Terrains) == 0 {
		return nil
	}
	if firstGID == 0 {
		firstGID = 1
	}
	terrains := make(map[string]*Terrain, len(doc.Terrains))
	hasExplicitDefault := make(map[string]bool, len(doc.Terrains))
	out := make([]*Terrain, 0, len(doc.Terrains))
	for _, td := range doc.Terrains {
		t := &Terrain{Name: td.Name, Autotile: AutotileSet{Mode: TerrainDocMode(td.Mode), Tiles: make(map[uint8]uint32)}}
		if td.Edge == "extend" {
			t.Autotile.Edge = AutotileEdgeExtend
		}
		if td.Default != nil && *td.Default >= 0 && uint64(*td.Default) <= uint64(TileIDMask) {
			t.Autotile.Default = firstGID + uint32(*td.Default)
			hasExplicitDefault[td.Name] = true
		}
		terrains[td.Name] = t
		out = append(out, t)
	}
	for _, tile := range doc.Tiles {
		t := terrains[tile.Terrain]
		if t == nil || tile.ID < 0 || uint64(tile.ID) > uint64(TileIDMask) {
			continue
		}
		gid := firstGID + uint32(tile.ID)
		var mask uint8
		for _, n := range tile.Neighbors {
			bit, ok := terrainNeighborBit(n)
			if ok {
				mask |= bit
			}
		}
		t.Autotile.Tiles[mask] = gid
		if mask == 0 && !hasExplicitDefault[tile.Terrain] {
			t.Autotile.Default = gid
		}
	}
	return out
}

// TerrainDocMode maps a TerrainDoc's Mode to its AutotileMode: Autotile8 for "blob", AutotileCorner for "corner" and Autotile4 for "cardinal" or anything else.
func TerrainDocMode(mode string) AutotileMode {
	switch mode {
	case "blob":
		return Autotile8
	case "corner":
		return AutotileCorner
	}
	return Autotile4
}

// Terrain builds and returns the named terrain set from doc with global tile IDs starting at firstGID (1 when 0), or nil if doc defines no terrain with that name.
func (doc *TilesetDoc) Terrain(name string, firstGID uint32) *Terrain {
	for _, t := range buildDocTerrains(doc, firstGID) {
		if t.Name == name {
			return t
		}
	}
	return nil
}

// terrainNeighborBit maps a TileDoc neighbour name to its autotile mask bit.
func terrainNeighborBit(name string) (uint8, bool) {
	switch name {
	case "north":
		return MaskNorth, true
	case "east":
		return MaskEast, true
	case "south":
		return MaskSouth, true
	case "west":
		return MaskWest, true
	case "northeast":
		return MaskNorthEast, true
	case "southeast":
		return MaskSouthEast, true
	case "southwest":
		return MaskSouthWest, true
	case "northwest":
		return MaskNorthWest, true
	}
	return 0, false
}

// Count returns how many image or atlas tiles doc defines: its TileCount for a grid image, or the length of its Frames for an atlas.
func (doc *TilesetDoc) Count() int {
	if doc == nil {
		return 0
	}
	if doc.Atlas != "" {
		return len(doc.Frames)
	}
	return doc.TileCount
}

// SceneTile returns a pointer to the SceneTileDoc with local ID id in doc, or nil when none matches.
func (doc *TilesetDoc) SceneTile(id int) *SceneTileDoc {
	if doc == nil || id < 0 {
		return nil
	}
	for i := range doc.Scenes {
		if doc.Scenes[i].ID == id {
			return &doc.Scenes[i]
		}
	}
	return nil
}

// HasTile reports whether id is a valid local tile ID in doc: either an image/atlas tile (0 <= id < doc.Count()) or a declared scene tile (doc.SceneTile(id) != nil).
func (doc *TilesetDoc) HasTile(id int) bool {
	if doc == nil || id < 0 {
		return false
	}
	if id < doc.Count() {
		return true
	}
	return doc.SceneTile(id) != nil
}

// HasAlternative reports whether tileID declares an alternative with ID alt (always true when alt == 0 and doc.HasTile(tileID)).
func (doc *TilesetDoc) HasAlternative(tileID, alt int) bool {
	if doc == nil || alt < 0 || !doc.HasTile(tileID) {
		return false
	}
	if alt == 0 {
		return true
	}
	for i := range doc.Tiles {
		if doc.Tiles[i].ID == tileID {
			for j := range doc.Tiles[i].Alternatives {
				if doc.Tiles[i].Alternatives[j].Alt == alt {
					return true
				}
			}
			return false
		}
	}
	return false
}

func (doc *TilesetDoc) tileSpan() uint32 {
	span := uint32(doc.Count())
	for _, st := range doc.Scenes {
		if st.ID >= 0 && uint32(st.ID)+1 > span {
			span = uint32(st.ID) + 1
		}
	}
	if span == 0 {
		return 1
	}
	return span
}

// ParseTileset decodes and validates a YAML tileset document (ValidateTileset), refusing unknown fields, a key given twice and a trailing document.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile.
func ParseTileset(data []byte) (*TilesetDoc, error) {
	doc, err := parseTileset(data)
	if err != nil {
		return nil, loaderr.Locate(err, "", data, fixTilesetDoc)
	}
	yamlzero.Normalize(doc)
	return doc, nil
}

// LoadTilesetFS reads the tileset file at path from fsys and parses it with ParseTileset, naming the file in its errors.
func LoadTilesetFS(fsys fs.FS, path string) (*TilesetDoc, error) {
	data, err := fs.ReadFile(fsys, path)
	if err != nil {
		return nil, err
	}
	doc, err := ParseTileset(data)
	return doc, loaderr.WithFile(err, path)
}

func parseTileset(data []byte) (*TilesetDoc, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, &loaderr.Error{Problem: "tilemap: tileset: empty document", Fix: fixTilesetDoc}
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var doc TilesetDoc
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("tilemap: tileset: decode yaml: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, &loaderr.Error{Line: trailingYAMLDocumentLine(data), Problem: "tilemap: tileset: unexpected trailing YAML document", Fix: "keep one tileset per file; remove the --- and anything after it"}
		}
		return nil, fmt.Errorf("tilemap: tileset: decode yaml: %w", err)
	}
	if err := requireFrameTiles(data); err != nil {
		return nil, err
	}
	if err := ValidateTileset(&doc); err != nil {
		return nil, err
	}
	return &doc, nil
}

// requireFrameTiles refuses an animation frame of the tileset in data, which has already decoded, that leaves out its tile: decoding would make it tile 0 unnoticed, and saving would then add the field.
func requireFrameTiles(data []byte) error {
	var frames struct {
		Tiles []struct {
			ID        int              `yaml:"id"`
			Animation []map[string]any `yaml:"animation"`
		} `yaml:"tiles"`
	}
	if err := yaml.Unmarshal(data, &frames); err != nil {
		return fmt.Errorf("tilemap: tileset: decode yaml: %w", err)
	}
	for i, tile := range frames.Tiles {
		for j, f := range tile.Animation {
			if v, ok := f["tile"]; !ok || v == nil {
				return loaderr.Errorf(loaderr.Join(loaderr.Path("tiles", i), "animation", j, "tile"), "name the tile the frame shows, such as tile: 0", "tilemap: tileset: tile %d animation frame %d has no tile", tile.ID, j)
			}
		}
	}
	return nil
}

// EncodeTileset validates doc and writes it as deterministic 2-space YAML, starting with TilesetSchemaCommentFor(doc.Version). Keys come in a fixed order and maps in sorted key order, so the same tileset always gives the same bytes, and a file in that form parses and encodes back unchanged.
func EncodeTileset(doc *TilesetDoc) ([]byte, error) {
	if err := ValidateTileset(doc); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString(TilesetSchemaCommentFor(doc.Version) + "\n")
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(tilesetFloatKinds(yamlzero.Clean(doc))); err != nil {
		_ = enc.Close()
		return nil, fmt.Errorf("tilemap: tileset: encode yaml: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("tilemap: tileset: encode yaml: %w", err)
	}
	return buf.Bytes(), nil
}

// ValidateTileset checks doc against its schema version (TilesetFormatVersion=1 or TilesetCurrentVersion=2): a positive tile size, exactly one of a grid image (with its columns and tile count) or an atlas (with its frames), tiles in ascending ID order within the tile count, scalar properties, well-formed shapes, animations of positive durations over existing tiles, terrains whose tiles list valid distinct neighbour sets, and (in version 2) valid physicsLayers, navigationLayers, per-tile physics and per-tile navigation. Its errors are *loaderr.Error values naming the field at fault.
func ValidateTileset(doc *TilesetDoc) error {
	if doc == nil {
		return &loaderr.Error{Problem: "tilemap: tileset: nil document", Fix: fixTilesetDoc}
	}
	if doc.Version < TilesetFormatVersion || doc.Version > TilesetCurrentVersion {
		return &loaderr.Error{
			Field:    "version",
			Problem:  fmt.Sprintf("tilemap: tileset: unsupported version %d", doc.Version),
			Expected: fmt.Sprintf("%d or %d", TilesetFormatVersion, TilesetCurrentVersion),
			Fix:      fmt.Sprintf("set version: %d (or %d for physicsLayers and navigationLayers)", TilesetFormatVersion, TilesetCurrentVersion),
		}
	}
	if doc.Version == TilesetFormatVersion {
		if doc.PhysicsLayers != nil {
			return loaderr.Errorf("physicsLayers", "set version: 2 to declare physicsLayers, or remove physicsLayers", "tilemap: tileset: physicsLayers require version 2")
		}
		if doc.NavigationLayers != nil {
			return loaderr.Errorf("navigationLayers", "set version: 2 to declare navigationLayers, or remove navigationLayers", "tilemap: tileset: navigationLayers require version 2")
		}
		if doc.CustomData != nil {
			return loaderr.Errorf("customData", "set version: 2 to declare customData, or remove customData", "tilemap: tileset: customData requires version 2")
		}
		if doc.Scenes != nil {
			return loaderr.Errorf("scenes", "set version: 2 to declare scenes, or remove scenes", "tilemap: tileset: scenes require version 2")
		}
	}
	if doc.TileWidth <= 0 {
		return loaderr.Errorf("tileWidth", "give the tiles a width above 0", "tilemap: tileset: tileWidth %d must be positive", doc.TileWidth)
	}
	if doc.TileHeight <= 0 {
		return loaderr.Errorf("tileHeight", "give the tiles a height above 0", "tilemap: tileset: tileHeight %d must be positive", doc.TileHeight)
	}
	switch {
	case doc.Image != "" && doc.Atlas != "":
		return loaderr.Errorf("atlas", "keep either image or atlas", "tilemap: tileset: image and atlas cannot both be set")
	case doc.Image == "" && doc.Atlas == "":
		if doc.Version < TilesetCurrentVersion || len(doc.Scenes) == 0 {
			return loaderr.Errorf("image", "set image (a grid image with columns and tileCount) or atlas (with frames)", "tilemap: tileset: needs an image or an atlas")
		}
		for _, f := range []struct {
			name string
			v    int
		}{{"columns", doc.Columns}, {"tileCount", doc.TileCount}, {"spacing", doc.Spacing}, {"margin", doc.Margin}} {
			if f.v != 0 {
				return loaderr.Errorf(f.name, "remove it or set image", "tilemap: tileset: %s needs image", f.name)
			}
		}
		if len(doc.Frames) > 0 {
			return loaderr.Errorf("frames", "remove frames or set atlas", "tilemap: tileset: frames need atlas")
		}
	case doc.Image != "":
		if !fs.ValidPath(doc.Image) || doc.Image == "." {
			return loaderr.Errorf("image", "write the image's path from the project root with slashes, such as tiles/cave.png", "tilemap: tileset: image %q must be a slash-separated path relative to the project root", doc.Image)
		}
		if len(doc.Frames) > 0 {
			return loaderr.Errorf("frames", "remove frames, which only an atlas tileset has", "tilemap: tileset: frames need atlas, not image")
		}
		if doc.Columns <= 0 {
			return loaderr.Errorf("columns", "set columns to how many tiles one row of the image holds", "tilemap: tileset: columns %d must be positive for an image tileset", doc.Columns)
		}
		if doc.TileCount <= 0 || doc.TileCount > MaxTilesetTiles {
			return loaderr.Errorf("tileCount", "set tileCount to how many tiles the image holds", "tilemap: tileset: tileCount %d must be from 1 to %d", doc.TileCount, MaxTilesetTiles)
		}
		if doc.Spacing < 0 {
			return loaderr.Errorf("spacing", "set spacing to 0 or more", "tilemap: tileset: spacing %d must not be negative", doc.Spacing)
		}
		if doc.Margin < 0 {
			return loaderr.Errorf("margin", "set margin to 0 or more", "tilemap: tileset: margin %d must not be negative", doc.Margin)
		}
	default:
		for _, f := range []struct {
			name string
			v    int
		}{{"columns", doc.Columns}, {"tileCount", doc.TileCount}, {"spacing", doc.Spacing}, {"margin", doc.Margin}} {
			if f.v != 0 {
				return loaderr.Errorf(f.name, "remove it: an atlas tileset's tiles are its frames", "tilemap: tileset: %s needs image, not atlas", f.name)
			}
		}
		if len(doc.Frames) == 0 || len(doc.Frames) > MaxTilesetTiles {
			return loaderr.Errorf("frames", "list the atlas frames that are the tiles, in tile ID order", "tilemap: tileset: an atlas tileset needs from 1 to %d frames, not %d", MaxTilesetTiles, len(doc.Frames))
		}
		seen := make(map[string]int, len(doc.Frames))
		for i, name := range doc.Frames {
			if name == "" {
				return loaderr.Errorf(loaderr.Path("frames", i), "name the atlas frame", "tilemap: tileset: frame %d has an empty name", i)
			}
			if j, dup := seen[name]; dup {
				return loaderr.Errorf(loaderr.Path("frames", i), "list each frame once", "tilemap: tileset: frame %q is tile %d and tile %d", name, j, i)
			}
			seen[name] = i
		}
	}
	if err := validateProps("properties", doc.Properties); err != nil {
		return err
	}
	physicsLayers := make(map[string]struct{}, len(doc.PhysicsLayers))
	for i, pl := range doc.PhysicsLayers {
		pp := loaderr.Path("physicsLayers", i)
		if pl.Name == "" {
			return loaderr.Errorf(loaderr.Join(pp, "name"), "name the physics layer", "tilemap: tileset: physics layer %d has an empty name", i)
		}
		if _, dup := physicsLayers[pl.Name]; dup {
			return loaderr.Errorf(loaderr.Join(pp, "name"), "give each physics layer its own name", "tilemap: tileset: duplicate physics layer %q", pl.Name)
		}
		if err := validateLayerNameList(loaderr.Join(pp, "layer"), pl.Layer); err != nil {
			return err
		}
		if err := validateLayerNameList(loaderr.Join(pp, "mask"), pl.Mask); err != nil {
			return err
		}
		if pl.Material != "" && (!fs.ValidPath(pl.Material) || pl.Material == ".") {
			return loaderr.Errorf(loaderr.Join(pp, "material"), "write the physics material's path from the project root with slashes, such as materials/stone.physics.yaml", "tilemap: tileset: physics layer %q material %q must be a slash-separated path relative to the project root", pl.Name, pl.Material)
		}
		physicsLayers[pl.Name] = struct{}{}
	}
	navLayers := make(map[string]struct{}, len(doc.NavigationLayers))
	for i, nl := range doc.NavigationLayers {
		np := loaderr.Path("navigationLayers", i)
		if nl.Name == "" {
			return loaderr.Errorf(loaderr.Join(np, "name"), "name the navigation layer", "tilemap: tileset: navigation layer %d has an empty name", i)
		}
		if _, dup := navLayers[nl.Name]; dup {
			return loaderr.Errorf(loaderr.Join(np, "name"), "give each navigation layer its own name", "tilemap: tileset: duplicate navigation layer %q", nl.Name)
		}
		navLayers[nl.Name] = struct{}{}
	}
	customData := make(map[string]CustomDataLayerDoc, len(doc.CustomData))
	for i, cd := range doc.CustomData {
		cp := loaderr.Path("customData", i)
		if cd.Name == "" {
			return loaderr.Errorf(loaderr.Join(cp, "name"), "name the custom data layer", "tilemap: tileset: customData %d has an empty name", i)
		}
		if _, dup := customData[cd.Name]; dup {
			return loaderr.Errorf(loaderr.Join(cp, "name"), "give each custom data layer its own name", "tilemap: tileset: duplicate customData layer %q", cd.Name)
		}
		switch cd.Type {
		case "int", "float", "bool", "string":
		default:
			return &loaderr.Error{
				Field:    loaderr.Join(cp, "type"),
				Problem:  fmt.Sprintf("tilemap: tileset: customData %q has unknown type %q", cd.Name, cd.Type),
				Expected: `"int", "float", "bool", or "string"`,
				Fix:      "set type to int, float, bool, or string",
			}
		}
		if len(cd.Enum) > 0 {
			if cd.Type != "string" {
				return loaderr.Errorf(loaderr.Join(cp, "enum"), "remove enum or set type: string", "tilemap: tileset: customData %q enum is only valid for string layers, not %q", cd.Name, cd.Type)
			}
			seenEnum := make(map[string]struct{}, len(cd.Enum))
			for j, ev := range cd.Enum {
				if ev == "" {
					return loaderr.Errorf(loaderr.Join(cp, "enum", j), "use non-empty enum values", "tilemap: tileset: customData %q enum[%d] is empty", cd.Name, j)
				}
				if _, dup := seenEnum[ev]; dup {
					return loaderr.Errorf(loaderr.Join(cp, "enum", j), "list each enum value once", "tilemap: tileset: customData %q lists duplicate enum value %q", cd.Name, ev)
				}
				seenEnum[ev] = struct{}{}
			}
		}
		if cd.Default != nil {
			if err := validateCustomDataValue(loaderr.Join(cp, "default"), cd, *cd.Default); err != nil {
				return err
			}
		}
		customData[cd.Name] = cd
	}
	count := doc.Count()
	sceneIDs := make(map[int]struct{}, len(doc.Scenes))
	prevScene := -1
	for i, st := range doc.Scenes {
		sp := loaderr.Path("scenes", i)
		if st.ID < 0 || st.ID >= MaxTilesetTiles {
			return loaderr.Errorf(loaderr.Join(sp, "id"), "use a non-negative tile ID below MaxTilesetTiles", "tilemap: tileset: scene tile id %d must be from 0 to %d", st.ID, MaxTilesetTiles-1)
		}
		if count > 0 && st.ID < count {
			return loaderr.Errorf(loaderr.Join(sp, "id"), fmt.Sprintf("use a scene tile ID >= %d so it does not collide with image or atlas tiles", count), "tilemap: tileset: scene tile id %d collides with tileset's %d tiles", st.ID, count)
		}
		if st.ID <= prevScene {
			return loaderr.Errorf(loaderr.Join(sp, "id"), "list scene tiles in ascending ID order, each once", "tilemap: tileset: scene tile %d comes after scene tile %d", st.ID, prevScene)
		}
		if st.Scene == "" || !fs.ValidPath(st.Scene) || st.Scene == "." {
			return loaderr.Errorf(loaderr.Join(sp, "scene"), "write the scene's path from the project root with slashes, such as scenes/torch.scene.yaml", "tilemap: tileset: scene tile %d scene %q must be a slash-separated path relative to the project root", st.ID, st.Scene)
		}
		if st.Align != "" && st.Align != SceneTileAlignTopLeft && st.Align != SceneTileAlignCenter && st.Align != SceneTileAlignBottomCenter {
			return &loaderr.Error{
				Field:    loaderr.Join(sp, "align"),
				Problem:  fmt.Sprintf("tilemap: tileset: scene tile %d has unknown align %q", st.ID, st.Align),
				Expected: `"topLeft", "center", or "bottomCenter"`,
				Fix:      `set align to "topLeft", "center", or "bottomCenter"`,
			}
		}
		if !finite32(st.OffsetX) {
			return loaderr.Errorf(loaderr.Join(sp, "offsetX"), "use a finite number", "tilemap: tileset: scene tile %d offsetX is not finite", st.ID)
		}
		if !finite32(st.OffsetY) {
			return loaderr.Errorf(loaderr.Join(sp, "offsetY"), "use a finite number", "tilemap: tileset: scene tile %d offsetY is not finite", st.ID)
		}
		if err := validateSceneTileOverrides(loaderr.Join(sp, "overrides"), st.ID, st.Overrides); err != nil {
			return err
		}
		prevScene = st.ID
		sceneIDs[st.ID] = struct{}{}
	}
	terrains := make(map[string]string, len(doc.Terrains))
	for i, t := range doc.Terrains {
		if t.Name == "" {
			return loaderr.Errorf(loaderr.Path("terrains", i, "name"), "name the terrain", "tilemap: tileset: terrain %d has an empty name", i)
		}
		if _, dup := terrains[t.Name]; dup {
			return loaderr.Errorf(loaderr.Path("terrains", i, "name"), "give each terrain its own name", "tilemap: tileset: duplicate terrain %q", t.Name)
		}
		if t.Mode != "cardinal" && t.Mode != "blob" && t.Mode != "corner" {
			return &loaderr.Error{Field: loaderr.Path("terrains", i, "mode"), Problem: fmt.Sprintf("tilemap: tileset: terrain %q has mode %q", t.Name, t.Mode), Expected: `"cardinal", "blob" or "corner"`, Fix: "set mode to cardinal (16 tiles), blob (47 tiles) or corner (16 tiles)"}
		}
		if t.Mode == "corner" && doc.Version == TilesetFormatVersion {
			return loaderr.Errorf(loaderr.Path("terrains", i, "mode"), "set version: 2 to use corner terrains, or use cardinal or blob", "tilemap: tileset: terrain %q mode corner requires version 2", t.Name)
		}
		switch t.Edge {
		case "":
		case "empty", "extend":
			if doc.Version == TilesetFormatVersion {
				return loaderr.Errorf(loaderr.Path("terrains", i, "edge"), "set version: 2 to choose how terrains treat the map's edge, or remove edge", "tilemap: tileset: terrain %q edge %s requires version 2", t.Name, t.Edge)
			}
		default:
			return &loaderr.Error{Field: loaderr.Path("terrains", i, "edge"), Problem: fmt.Sprintf("tilemap: tileset: terrain %q has edge %q", t.Name, t.Edge), Expected: `"empty" or "extend"`, Fix: "set edge to extend to count cells beyond the map's edge as the terrain, or remove it"}
		}
		if t.Default != nil && (*t.Default < 0 || *t.Default >= count) {
			return loaderr.Errorf(loaderr.Path("terrains", i, "default"), "use a tile ID from 0 to the tile count less 1", "tilemap: tileset: terrain %q default tile %d is outside the tileset's %d tiles", t.Name, *t.Default, count)
		}
		terrains[t.Name] = t.Mode
	}
	masks := make(map[string]map[uint8]int)
	prev := -1
	for i := range doc.Tiles {
		tile := &doc.Tiles[i]
		tp := loaderr.Path("tiles", i)
		_, isSceneTile := sceneIDs[tile.ID]
		if tile.ID < 0 || (tile.ID >= count && !isSceneTile) {
			return loaderr.Errorf(loaderr.Join(tp, "id"), "use a tile ID from 0 to the tile count less 1", "tilemap: tileset: tile id %d is outside the tileset's %d tiles", tile.ID, count)
		}
		if tile.ID <= prev {
			return loaderr.Errorf(loaderr.Join(tp, "id"), "list tiles in ascending ID order, each once", "tilemap: tileset: tile %d comes after tile %d", tile.ID, prev)
		}
		prev = tile.ID
		if tile.Weight != nil {
			if math.IsNaN(*tile.Weight) || math.IsInf(*tile.Weight, 0) || *tile.Weight < 0 {
				return loaderr.Errorf(loaderr.Join(tp, "weight"), "set weight to a finite number 0 or greater", "tilemap: tileset: tile %d weight %v must be finite and non-negative", tile.ID, *tile.Weight)
			}
		}
		if err := validateProps(loaderr.Join(tp, "properties"), tile.Properties); err != nil {
			return err
		}
		for j := range tile.Shapes {
			if err := validateShapeDoc(loaderr.Join(tp, "shapes", j), &tile.Shapes[j]); err != nil {
				return err
			}
		}
		if doc.Version == TilesetFormatVersion {
			if tile.Physics != nil {
				return loaderr.Errorf(loaderr.Join(tp, "physics"), "set version: 2 to use per-tile physics layers, or remove physics", "tilemap: tileset: tile %d physics requires version 2", tile.ID)
			}
			if tile.Navigation != nil {
				return loaderr.Errorf(loaderr.Join(tp, "navigation"), "set version: 2 to use per-tile navigation layers, or remove navigation", "tilemap: tileset: tile %d navigation requires version 2", tile.ID)
			}
			if tile.Data != nil {
				return loaderr.Errorf(loaderr.Join(tp, "data"), "set version: 2 to use typed custom data, or remove data", "tilemap: tileset: tile %d data requires version 2", tile.ID)
			}
			if tile.YSortOriginY != nil {
				return loaderr.Errorf(loaderr.Join(tp, "ySortOriginY"), "set version: 2 to set ySortOriginY, or remove ySortOriginY", "tilemap: tileset: tile %d ySortOriginY requires version 2", tile.ID)
			}
			if tile.Alternatives != nil {
				return loaderr.Errorf(loaderr.Join(tp, "alternatives"), "set version: 2 to declare tile alternatives, or remove alternatives", "tilemap: tileset: tile %d alternatives require version 2", tile.ID)
			}
			if tile.AnimationSpeed != nil {
				return loaderr.Errorf(loaderr.Join(tp, "animationSpeed"), "set version: 2 to set animationSpeed, or remove animationSpeed", "tilemap: tileset: tile %d animationSpeed requires version 2", tile.ID)
			}
			if tile.AnimationMode != "" {
				return loaderr.Errorf(loaderr.Join(tp, "animationMode"), "set version: 2 to set animationMode, or remove animationMode", "tilemap: tileset: tile %d animationMode requires version 2", tile.ID)
			}
		}
		if err := validateTileCustomData(loaderr.Join(tp, "data"), tile.ID, tile.Data, customData); err != nil {
			return err
		}
		if tile.YSortOriginY != nil && !finite32(*tile.YSortOriginY) {
			return loaderr.Errorf(loaderr.Join(tp, "ySortOriginY"), "use a finite number", "tilemap: tileset: tile %d ySortOriginY is not finite", tile.ID)
		}
		prevAlt := 0
		for j := range tile.Alternatives {
			a := &tile.Alternatives[j]
			ap := loaderr.Join(tp, "alternatives", j)
			if a.Alt <= 0 {
				return loaderr.Errorf(loaderr.Join(ap, "alt"), "set alt to a positive integer (1, 2, ...)", "tilemap: tileset: tile %d alternative %d has non-positive alt %d", tile.ID, j, a.Alt)
			}
			if a.Alt <= prevAlt {
				return loaderr.Errorf(loaderr.Join(ap, "alt"), "list alternatives in ascending alt order, each once", "tilemap: tileset: tile %d alternative %d comes after alt %d", tile.ID, a.Alt, prevAlt)
			}
			prevAlt = a.Alt
			if a.Tint != "" {
				if _, err := parseHexColor(a.Tint); err != nil {
					return loaderr.Errorf(loaderr.Join(ap, "tint"), "write tint as #rrggbb or #rrggbbaa", "tilemap: tileset: tile %d alternative %d tint %w", tile.ID, a.Alt, err)
				}
			}
			if a.YSortOriginY != nil && !finite32(*a.YSortOriginY) {
				return loaderr.Errorf(loaderr.Join(ap, "ySortOriginY"), "use a finite number", "tilemap: tileset: tile %d alternative %d ySortOriginY is not finite", tile.ID, a.Alt)
			}
			if !finite32(a.TextureOriginX) {
				return loaderr.Errorf(loaderr.Join(ap, "textureOriginX"), "use a finite number", "tilemap: tileset: tile %d alternative %d textureOriginX is not finite", tile.ID, a.Alt)
			}
			if !finite32(a.TextureOriginY) {
				return loaderr.Errorf(loaderr.Join(ap, "textureOriginY"), "use a finite number", "tilemap: tileset: tile %d alternative %d textureOriginY is not finite", tile.ID, a.Alt)
			}
			if a.Weight != nil {
				if math.IsNaN(*a.Weight) || math.IsInf(*a.Weight, 0) || *a.Weight < 0 {
					return loaderr.Errorf(loaderr.Join(ap, "weight"), "set weight to a finite number 0 or greater", "tilemap: tileset: tile %d alternative %d weight %v must be finite and non-negative", tile.ID, a.Alt, *a.Weight)
				}
			}
			if err := validateTileCustomData(loaderr.Join(ap, "data"), tile.ID, a.Data, customData); err != nil {
				return err
			}
			for k := range a.Shapes {
				if err := validateShapeDoc(loaderr.Join(ap, "shapes", k), &a.Shapes[k]); err != nil {
					return err
				}
			}
		}
		for _, layerName := range slices.Sorted(maps.Keys(tile.Physics)) {
			pp := loaderr.Join(tp, "physics", layerName)
			if _, ok := physicsLayers[layerName]; !ok {
				return loaderr.Errorf(pp, "name an entry declared in physicsLayers", "tilemap: tileset: tile %d references unknown physics layer %q", tile.ID, layerName)
			}
			phys := tile.Physics[layerName]
			for _, f := range []struct {
				name string
				v    float32
			}{{"velocityX", phys.VelocityX}, {"velocityY", phys.VelocityY}, {"angularVelocity", phys.AngularVelocity}} {
				if !finite32(f.v) {
					return loaderr.Errorf(loaderr.Join(pp, f.name), "use a finite number", "tilemap: tileset: tile %d physics layer %q %s is not finite", tile.ID, layerName, f.name)
				}
			}
			if phys.Material != "" && (!fs.ValidPath(phys.Material) || phys.Material == ".") {
				return loaderr.Errorf(loaderr.Join(pp, "material"), "write the physics material's path from the project root with slashes, such as materials/ice.physics.yaml", "tilemap: tileset: tile %d physics layer %q material %q must be a slash-separated path relative to the project root", tile.ID, layerName, phys.Material)
			}
			for j := range phys.Shapes {
				if err := validateShapeDoc(loaderr.Join(pp, "shapes", j), &phys.Shapes[j]); err != nil {
					return err
				}
			}
		}
		for _, layerName := range slices.Sorted(maps.Keys(tile.Navigation)) {
			np := loaderr.Join(tp, "navigation", layerName)
			if _, ok := navLayers[layerName]; !ok {
				return loaderr.Errorf(np, "name an entry declared in navigationLayers", "tilemap: tileset: tile %d references unknown navigation layer %q", tile.ID, layerName)
			}
			nav := tile.Navigation[layerName]
			if nav.Polygon != nil && nav.Polygons != nil {
				return loaderr.Errorf(loaderr.Join(np, "polygons"), "give either polygon or polygons, not both", "tilemap: tileset: tile %d navigation layer %q sets both polygon and polygons", tile.ID, layerName)
			}
			if nav.Polygons != nil {
				if len(nav.Polygons) == 0 {
					return loaderr.Errorf(loaderr.Join(np, "polygons"), "list at least one polygon, or use polygon", "tilemap: tileset: tile %d navigation layer %q polygons is empty", tile.ID, layerName)
				}
				for k, poly := range nav.Polygons {
					if err := validateNavPolygon(loaderr.Join(np, "polygons", k), tile.ID, layerName, poly); err != nil {
						return err
					}
				}
			} else if err := validateNavPolygon(loaderr.Join(np, "polygon"), tile.ID, layerName, nav.Polygon); err != nil {
				return err
			}
		}
		for j, f := range tile.Animation {
			fp := loaderr.Join(tp, "animation", j)
			if f.Tile < 0 || f.Tile >= count {
				return loaderr.Errorf(loaderr.Join(fp, "tile"), "show a tile of this tileset", "tilemap: tileset: tile %d animation frame %d shows tile %d, outside the tileset's %d tiles", tile.ID, j, f.Tile, count)
			}
			if f.Duration <= 0 {
				return loaderr.Errorf(loaderr.Join(fp, "duration"), "give the frame a positive duration such as 150ms", "tilemap: tileset: tile %d animation frame %d has duration %v", tile.ID, j, f.Duration)
			}
		}
		if tile.AnimationSpeed != nil {
			if len(tile.Animation) == 0 {
				return loaderr.Errorf(loaderr.Join(tp, "animationSpeed"), "add animation frames or remove animationSpeed", "tilemap: tileset: tile %d sets animationSpeed without animation frames", tile.ID)
			}
			if math.IsNaN(*tile.AnimationSpeed) || math.IsInf(*tile.AnimationSpeed, 0) || *tile.AnimationSpeed < 0 {
				return loaderr.Errorf(loaderr.Join(tp, "animationSpeed"), "set animationSpeed to a finite number 0 or greater", "tilemap: tileset: tile %d animationSpeed %v must be finite and non-negative", tile.ID, *tile.AnimationSpeed)
			}
		}
		if tile.AnimationMode != "" {
			if len(tile.Animation) == 0 {
				return loaderr.Errorf(loaderr.Join(tp, "animationMode"), "add animation frames or remove animationMode", "tilemap: tileset: tile %d sets animationMode without animation frames", tile.ID)
			}
			if tile.AnimationMode != AnimationModeDefault && tile.AnimationMode != AnimationModeRandomStart {
				return &loaderr.Error{
					Field:    loaderr.Join(tp, "animationMode"),
					Problem:  fmt.Sprintf("tilemap: tileset: tile %d has unknown animationMode %q", tile.ID, tile.AnimationMode),
					Expected: `"default" or "random_start"`,
					Fix:      `set animationMode to "default" or "random_start"`,
				}
			}
		}
		if tile.Terrain == "" {
			if len(tile.Neighbors) > 0 {
				return loaderr.Errorf(loaderr.Join(tp, "neighbors"), "set terrain, or remove neighbors", "tilemap: tileset: tile %d lists neighbors without a terrain", tile.ID)
			}
			continue
		}
		mode, ok := terrains[tile.Terrain]
		if !ok {
			return loaderr.Errorf(loaderr.Join(tp, "terrain"), "name an entry of terrains", "tilemap: tileset: tile %d names unknown terrain %q", tile.ID, tile.Terrain)
		}
		var mask uint8
		for j, n := range tile.Neighbors {
			bit, ok := terrainNeighborBit(n)
			np := loaderr.Join(tp, "neighbors", j)
			if !ok {
				return &loaderr.Error{Field: np, Problem: fmt.Sprintf("tilemap: tileset: tile %d has unknown neighbor %q", tile.ID, n), Expected: "north, east, south, west, northeast, southeast, southwest or northwest", Fix: "name a direction"}
			}
			if mode == "cardinal" && bit > MaskWest {
				return loaderr.Errorf(np, "use a blob or corner terrain to match corners, or remove the corner", "tilemap: tileset: tile %d lists corner %q in cardinal terrain %q", tile.ID, n, tile.Terrain)
			}
			if mode == "corner" && bit <= MaskWest {
				return loaderr.Errorf(np, "list only the corners northeast, southeast, southwest and northwest in a corner terrain, or use a cardinal or blob terrain to match edges", "tilemap: tileset: tile %d lists edge %q in corner terrain %q", tile.ID, n, tile.Terrain)
			}
			if mask&bit != 0 {
				return loaderr.Errorf(np, "list each direction once", "tilemap: tileset: tile %d lists neighbor %q twice", tile.ID, n)
			}
			mask |= bit
		}
		// ComputeMask8 sets a corner bit only when both edges beside it match, so a blob tile listing a corner without them could never be chosen.
		if mode == "blob" {
			for j, n := range tile.Neighbors {
				bit, _ := terrainNeighborBit(n)
				if edges := cornerEdgeMask(bit); edges != 0 && mask&edges != edges {
					return loaderr.Errorf(loaderr.Join(tp, "neighbors", j), "list both edges beside the corner as well, or remove the corner", "tilemap: tileset: tile %d lists corner %q without both edges beside it, so autotiling never chooses it", tile.ID, n)
				}
			}
		}
		byMask := masks[tile.Terrain]
		if byMask == nil {
			byMask = make(map[uint8]int)
			masks[tile.Terrain] = byMask
		}
		if other, dup := byMask[mask]; dup {
			return loaderr.Errorf(loaderr.Join(tp, "neighbors"), "give each tile of a terrain its own set of neighbors", "tilemap: tileset: tiles %d and %d of terrain %q list the same neighbors", other, tile.ID, tile.Terrain)
		}
		byMask[mask] = tile.ID
	}
	return nil
}

// validateNavPolygon checks one navigation polygon of tile id on navigation layer layerName, at field path.
func validateNavPolygon(path string, id int, layerName string, poly [][]float32) error {
	if len(poly) < 3 {
		return loaderr.Errorf(path, "give the navigation polygon at least 3 [x, y] points", "tilemap: tileset: tile %d navigation layer %q polygon has %d points", id, layerName, len(poly))
	}
	for j, pt := range poly {
		if len(pt) != 2 || !finite32(pt[0]) || !finite32(pt[1]) {
			return loaderr.Errorf(loaderr.Join(path, j), "write each point as [x, y] with finite numbers", "tilemap: tileset: tile %d navigation layer %q polygon point %d is not a finite [x, y] pair", id, layerName, j)
		}
	}
	return nil
}

// cornerEdgeMask maps each corner neighbour bit to the two edge bits that must match for ComputeMask8 to set it.
func cornerEdgeMask(bit uint8) uint8 {
	switch bit {
	case MaskNorthEast:
		return MaskNorth | MaskEast
	case MaskSouthEast:
		return MaskSouth | MaskEast
	case MaskSouthWest:
		return MaskSouth | MaskWest
	case MaskNorthWest:
		return MaskNorth | MaskWest
	}
	return 0
}

func validateShapeDoc(path string, s *TileShapeDoc) error {
	for _, f := range []struct {
		name string
		v    float32
	}{{"x", s.X}, {"y", s.Y}, {"width", s.Width}, {"height", s.Height}} {
		if !finite32(f.v) {
			return loaderr.Errorf(loaderr.Join(path, f.name), "use a finite number", "tilemap: tileset: shape %s is not finite", f.name)
		}
	}
	if err := validateProps(loaderr.Join(path, "properties"), s.Properties); err != nil {
		return err
	}
	switch s.Kind {
	case "rect", "ellipse":
		if len(s.Points) > 0 {
			return loaderr.Errorf(loaderr.Join(path, "points"), "give a rect or ellipse x, y, width and height, or make it a polygon", "tilemap: tileset: a %s shape has no points", s.Kind)
		}
		if s.Width <= 0 {
			return loaderr.Errorf(loaderr.Join(path, "width"), "give the shape a positive width", "tilemap: tileset: %s width %v must be positive", s.Kind, s.Width)
		}
		if s.Height <= 0 {
			return loaderr.Errorf(loaderr.Join(path, "height"), "give the shape a positive height", "tilemap: tileset: %s height %v must be positive", s.Kind, s.Height)
		}
	case "polygon", "polyline":
		for _, f := range []struct {
			name string
			v    float32
		}{{"x", s.X}, {"y", s.Y}, {"width", s.Width}, {"height", s.Height}} {
			if f.v != 0 {
				return loaderr.Errorf(loaderr.Join(path, f.name), "give a polygon or polyline its points only, in the tile's coordinates", "tilemap: tileset: a %s shape has no %s", s.Kind, f.name)
			}
		}
		least := 3
		if s.Kind == "polyline" {
			least = 2
		}
		if len(s.Points) < least {
			return loaderr.Errorf(loaderr.Join(path, "points"), fmt.Sprintf("give the %s at least %d points", s.Kind, least), "tilemap: tileset: %s has %d points", s.Kind, len(s.Points))
		}
		for i, p := range s.Points {
			if len(p) != 2 || !finite32(p[0]) || !finite32(p[1]) {
				return loaderr.Errorf(loaderr.Join(path, "points", i), "write each point as [x, y] with finite numbers", "tilemap: tileset: point %d is not a finite [x, y] pair", i)
			}
		}
	default:
		return &loaderr.Error{Field: loaderr.Join(path, "kind"), Problem: fmt.Sprintf("tilemap: tileset: unknown shape kind %q", s.Kind), Expected: "rect, ellipse, polygon or polyline", Fix: "set kind to one of those"}
	}
	return nil
}

// validateProps checks that every property in props, found at path, has a name and a bool, integer, finite number or string value.
func validateProps(path string, props map[string]any) error {
	for _, name := range slices.Sorted(maps.Keys(props)) {
		if name == "" {
			return loaderr.Errorf(path, "name every property", "tilemap: tileset: a property has an empty name")
		}
		switch v := props[name].(type) {
		case bool, int, string:
		case float64:
			if math.IsNaN(v) || math.IsInf(v, 0) {
				return loaderr.Errorf(loaderr.Join(path, name), "use a finite number", "tilemap: tileset: property %q is not finite", name)
			}
		default:
			return &loaderr.Error{Field: loaderr.Join(path, name), Problem: fmt.Sprintf("tilemap: tileset: property %q has a %T value", name, v), Expected: "a bool, an integer, a number or a string", Fix: "give the property a single scalar value"}
		}
	}
	return nil
}

func finite32(v float32) bool {
	f := float64(v)
	return !math.IsNaN(f) && !math.IsInf(f, 0)
}

func validateTileCustomData(path string, tileID int, data map[string]any, schema map[string]CustomDataLayerDoc) error {
	for _, key := range slices.Sorted(maps.Keys(data)) {
		kp := loaderr.Join(path, key)
		if key == "" {
			return loaderr.Errorf(path, "name every custom data entry", "tilemap: tileset: tile %d has an empty customData key", tileID)
		}
		decl, ok := schema[key]
		if !ok {
			var expected string
			if len(schema) > 0 {
				expected = "one of " + strings.Join(slices.Sorted(maps.Keys(schema)), ", ")
			} else {
				expected = "a name declared in customData"
			}
			return &loaderr.Error{
				Field:    kp,
				Problem:  fmt.Sprintf("tilemap: tileset: tile %d references unknown customData layer %q", tileID, key),
				Expected: expected,
				Fix:      "declare the key in customData or use properties for untyped extras",
			}
		}
		if err := validateCustomDataValue(kp, decl, data[key]); err != nil {
			return err
		}
	}
	return nil
}

func validateCustomDataValue(path string, decl CustomDataLayerDoc, val any) error {
	switch decl.Type {
	case "int":
		if _, ok := val.(int); !ok {
			return &loaderr.Error{
				Field:    path,
				Problem:  fmt.Sprintf("tilemap: tileset: customData %q expects int, got %T (%v)", decl.Name, val, val),
				Expected: "an integer",
				Fix:      fmt.Sprintf("set %s to an integer", decl.Name),
			}
		}
	case "float":
		switch f := val.(type) {
		case float64:
			if !isFinite64(f) {
				return loaderr.Errorf(path, "use a finite number", "tilemap: tileset: customData %q value is not finite", decl.Name)
			}
		case int:
		default:
			return &loaderr.Error{
				Field:    path,
				Problem:  fmt.Sprintf("tilemap: tileset: customData %q expects float, got %T (%v)", decl.Name, val, val),
				Expected: "a finite number",
				Fix:      fmt.Sprintf("set %s to a number", decl.Name),
			}
		}
	case "bool":
		if _, ok := val.(bool); !ok {
			return &loaderr.Error{
				Field:    path,
				Problem:  fmt.Sprintf("tilemap: tileset: customData %q expects bool, got %T (%v)", decl.Name, val, val),
				Expected: "true or false",
				Fix:      fmt.Sprintf("set %s to true or false", decl.Name),
			}
		}
	case "string":
		s, ok := val.(string)
		if !ok {
			return &loaderr.Error{
				Field:    path,
				Problem:  fmt.Sprintf("tilemap: tileset: customData %q expects string, got %T (%v)", decl.Name, val, val),
				Expected: "a string",
				Fix:      fmt.Sprintf("set %s to a string", decl.Name),
			}
		}
		if len(decl.Enum) > 0 && !slices.Contains(decl.Enum, s) {
			return &loaderr.Error{
				Field:    path,
				Problem:  fmt.Sprintf("tilemap: tileset: customData %q value %q is not in enum", decl.Name, s),
				Expected: "one of " + strings.Join(decl.Enum, ", "),
				Fix:      fmt.Sprintf("set %s to one of %s", decl.Name, strings.Join(decl.Enum, ", ")),
			}
		}
	}
	return nil
}

// AddTilesetDoc builds doc, which must validate, into a Tileset whose global tile IDs start at firstGID (1 when 0), resolving its image or atlas through assets, appends it to m.Tilesets in FirstGID order and sets the flags of its tiles on m (SetFlags). The new tileset carries doc's properties, per-tile properties, typed custom data, scene tiles, alternatives, collision shapes, physics layers, navigation layers, animations and terrain sets.
//
// It refuses a tileset whose IDs would run past TileIDMask or overlap a tileset m already has, an atlas tileset without assets.Atlas, and atlas frames the atlas lacks.
func (m *Tilemap) AddTilesetDoc(doc *TilesetDoc, firstGID uint32, assets TilesetAssets) (*Tileset, error) {
	if err := ValidateTileset(doc); err != nil {
		return nil, err
	}
	if firstGID == 0 {
		firstGID = 1
	}
	span := doc.tileSpan()
	if firstGID > TileIDMask || TileIDMask-firstGID < span-1 {
		return nil, fmt.Errorf("tilemap: tileset %q: %d tiles from first GID %d run past %d", doc.Name, span, firstGID, TileIDMask)
	}
	last := firstGID + span - 1
	for _, other := range m.Tilesets {
		if other == nil {
			continue
		}
		oc := other.tileSpan()
		if firstGID <= other.FirstGID+oc-1 && other.FirstGID <= last {
			return nil, fmt.Errorf("tilemap: tileset %q: GIDs %d to %d overlap tileset %q from GID %d", doc.Name, firstGID, last, other.Name, other.FirstGID)
		}
	}

	var ts *Tileset
	switch {
	case doc.Atlas != "":
		if assets.Atlas == nil {
			return nil, fmt.Errorf("tilemap: tileset %q: atlas %q needs TilesetAssets.Atlas", doc.Name, doc.Atlas)
		}
		atlas, err := assets.Atlas(doc.Atlas)
		if err != nil {
			return nil, fmt.Errorf("tilemap: tileset %q: atlas %q: %w", doc.Name, doc.Atlas, err)
		}
		if atlas == nil {
			return nil, fmt.Errorf("tilemap: tileset %q: atlas %q resolved to nil", doc.Name, doc.Atlas)
		}
		for _, name := range doc.Frames {
			if _, ok := atlas.Frames[name]; !ok {
				return nil, fmt.Errorf("tilemap: tileset %q: atlas %q has no frame %q", doc.Name, doc.Atlas, name)
			}
		}
		ts = NewAtlasTileset(firstGID, atlas, doc.Frames...)
	case doc.Image != "":
		img := core.ImageSource{URI: doc.Image}
		if assets.Image != nil {
			var err error
			if img, err = assets.Image(doc.Image); err != nil {
				return nil, fmt.Errorf("tilemap: tileset %q: image %q: %w", doc.Name, doc.Image, err)
			}
		}
		ts = NewGridTileset(firstGID, img, float32(doc.TileWidth), float32(doc.TileHeight), doc.Columns, doc.TileCount)
		ts.Spacing, ts.Margin = float32(doc.Spacing), float32(doc.Margin)
	default:
		ts = &Tileset{
			FirstGID:   firstGID,
			TileWidth:  float32(doc.TileWidth),
			TileHeight: float32(doc.TileHeight),
		}
	}
	ts.Name = doc.Name
	ts.TileWidth, ts.TileHeight = float32(doc.TileWidth), float32(doc.TileHeight)
	ts.Properties = docProperties(doc.Properties)

	if len(doc.PhysicsLayers) > 0 {
		ts.PhysicsLayers = make([]TilesetPhysicsLayer, len(doc.PhysicsLayers))
		for i, pl := range doc.PhysicsLayers {
			rt := TilesetPhysicsLayer{
				Name:         pl.Name,
				LayerNames:   slices.Clone(pl.Layer),
				MaskNames:    slices.Clone(pl.Mask),
				MaterialPath: pl.Material,
			}
			if assets.LayerMask != nil {
				if len(pl.Layer) > 0 {
					lm, err := assets.LayerMask(pl.Layer)
					if err != nil {
						return nil, fmt.Errorf("tilemap: tileset %q: physics layer %q layer: %w", doc.Name, pl.Name, err)
					}
					rt.Layer = lm
				}
				if len(pl.Mask) > 0 {
					mm, err := assets.LayerMask(pl.Mask)
					if err != nil {
						return nil, fmt.Errorf("tilemap: tileset %q: physics layer %q mask: %w", doc.Name, pl.Name, err)
					}
					rt.Mask = mm
				}
			}
			if pl.Material != "" && assets.PhysicsMaterial != nil {
				mat, err := assets.PhysicsMaterial(pl.Material)
				if err != nil {
					return nil, fmt.Errorf("tilemap: tileset %q: physics layer %q material %q: %w", doc.Name, pl.Name, pl.Material, err)
				}
				rt.Material = mat
			}
			ts.PhysicsLayers[i] = rt
		}
	}
	if len(doc.NavigationLayers) > 0 {
		ts.NavigationLayers = make([]TilesetNavigationLayer, len(doc.NavigationLayers))
		for i, nl := range doc.NavigationLayers {
			ts.NavigationLayers[i] = TilesetNavigationLayer(nl)
		}
	}
	customTypes := make(map[string]string, len(doc.CustomData))
	if len(doc.CustomData) > 0 {
		ts.CustomDataLayers = make([]CustomDataLayer, len(doc.CustomData))
		for i, cd := range doc.CustomData {
			customTypes[cd.Name] = cd.Type
			rt := CustomDataLayer{
				Name: cd.Name,
				Type: cd.Type,
				Enum: slices.Clone(cd.Enum),
			}
			if cd.Default != nil {
				rt.HasDefault = true
				rt.Default = normalizeCustomDataValue(cd.Type, *cd.Default)
			}
			ts.CustomDataLayers[i] = rt
		}
	}
	if len(doc.Scenes) > 0 {
		ts.SceneTiles = make(map[uint32]SceneTile, len(doc.Scenes))
		for _, st := range doc.Scenes {
			local := uint32(st.ID)
			ts.SceneTiles[local] = SceneTile{
				LocalID:      local,
				Scene:        st.Scene,
				DisplayFrame: st.DisplayFrame,
				Align:        st.Align,
				OffsetX:      st.OffsetX,
				OffsetY:      st.OffsetY,
				Overrides:    cloneSceneTileOverrides(st.Overrides),
			}
		}
	}

	ts.Terrains = buildDocTerrains(doc, firstGID)
	for _, tile := range doc.Tiles {
		local := uint32(tile.ID)
		if tile.Weight != nil {
			if ts.TileProbabilities == nil {
				ts.TileProbabilities = make(map[uint32]float64)
			}
			ts.TileProbabilities[local] = *tile.Weight
		}
		if len(tile.Properties) > 0 {
			if ts.TileProperties == nil {
				ts.TileProperties = make(map[uint32]Properties)
			}
			ts.TileProperties[local] = docProperties(tile.Properties)
		}
		if len(tile.Data) > 0 {
			if ts.TileCustomData == nil {
				ts.TileCustomData = make(map[uint32]map[string]any)
			}
			td := make(map[string]any, len(tile.Data))
			for k, v := range tile.Data {
				td[k] = normalizeCustomDataValue(customTypes[k], v)
			}
			ts.TileCustomData[local] = td
		}
		if tile.YSortOriginY != nil {
			if ts.TileSortOrigins == nil {
				ts.TileSortOrigins = make(map[uint32]float32)
			}
			ts.TileSortOrigins[local] = *tile.YSortOriginY
		}
		if len(tile.Alternatives) > 0 {
			if ts.TileAlternatives == nil {
				ts.TileAlternatives = make(map[uint32]map[int]TileAlternative)
			}
			byAlt := make(map[int]TileAlternative, len(tile.Alternatives))
			for _, a := range tile.Alternatives {
				rt := TileAlternative{
					Alt:            a.Alt,
					Z:              a.Z,
					TextureOriginX: a.TextureOriginX,
					TextureOriginY: a.TextureOriginY,
				}
				if a.FlipH {
					rt.FlipFlags |= FlipHorizontal
				}
				if a.FlipV {
					rt.FlipFlags |= FlipVertical
				}
				if a.FlipD {
					rt.FlipFlags |= FlipDiagonal
				}
				if a.Tint != "" {
					if c, err := parseHexColor(a.Tint); err == nil {
						rt.Tint = c
						rt.Tinted = true
					}
				}
				if a.YSortOriginY != nil {
					rt.YSortOriginY = *a.YSortOriginY
					rt.HasYSortOrigin = true
				}
				if a.Weight != nil {
					rt.Probability = *a.Weight
					rt.HasProbability = true
				}
				if len(a.Data) > 0 {
					ad := make(map[string]any, len(a.Data))
					for k, v := range a.Data {
						ad[k] = normalizeCustomDataValue(customTypes[k], v)
					}
					rt.Data = ad
				}
				if len(a.Shapes) > 0 {
					shapes := make([]TileShape, len(a.Shapes))
					for i := range a.Shapes {
						shapes[i] = docShape(&a.Shapes[i])
					}
					rt.Shapes = shapes
				}
				byAlt[a.Alt] = rt
			}
			ts.TileAlternatives[local] = byAlt
		}
		if len(tile.Shapes) > 0 {
			if ts.Shapes == nil {
				ts.Shapes = make(map[uint32][]TileShape)
			}
			shapes := make([]TileShape, len(tile.Shapes))
			for i := range tile.Shapes {
				shapes[i] = docShape(&tile.Shapes[i])
			}
			ts.Shapes[local] = shapes
		}
		if len(tile.Physics) > 0 {
			if ts.TilePhysics == nil {
				ts.TilePhysics = make(map[uint32]map[string]TilePhysics)
			}
			byLayer := make(map[string]TilePhysics, len(tile.Physics))
			for _, layerName := range slices.Sorted(maps.Keys(tile.Physics)) {
				p := tile.Physics[layerName]
				tp := TilePhysics{
					OneWay:          p.OneWay,
					VelocityX:       p.VelocityX,
					VelocityY:       p.VelocityY,
					AngularVelocity: p.AngularVelocity,
					MaterialPath:    p.Material,
				}
				if len(p.Shapes) > 0 {
					shapes := make([]TileShape, len(p.Shapes))
					for i := range p.Shapes {
						shapes[i] = docShape(&p.Shapes[i])
					}
					tp.Shapes = shapes
				}
				if p.Material != "" && assets.PhysicsMaterial != nil {
					mat, err := assets.PhysicsMaterial(p.Material)
					if err != nil {
						return nil, fmt.Errorf("tilemap: tileset %q: tile %d physics layer %q material %q: %w", doc.Name, tile.ID, layerName, p.Material, err)
					}
					tp.Material = mat
				}
				byLayer[layerName] = tp
			}
			ts.TilePhysics[local] = byLayer
		}
		if len(tile.Navigation) > 0 {
			if ts.TileNavigation == nil {
				ts.TileNavigation = make(map[uint32]map[string]TileNavigation)
			}
			byLayer := make(map[string]TileNavigation, len(tile.Navigation))
			for _, layerName := range slices.Sorted(maps.Keys(tile.Navigation)) {
				n := tile.Navigation[layerName]
				tn := TileNavigation{Area: n.Area, Flags: n.Flags}
				for k, poly := range navDocPolygons(n) {
					pts := make([]core.Point, len(poly))
					for i, pt := range poly {
						pts[i] = core.Point{X: core.Points(pt[0]), Y: core.Points(pt[1])}
					}
					if k == 0 {
						tn.Polygon = pts
					} else {
						tn.Extra = append(tn.Extra, pts)
					}
				}
				byLayer[layerName] = tn
			}
			ts.TileNavigation[local] = byLayer
		}
		if len(tile.Animation) > 0 {
			if ts.Animations == nil {
				ts.Animations = make(map[uint32]*TileAnimation)
			}
			frames := make([]TileAnimFrame, len(tile.Animation))
			for i, f := range tile.Animation {
				frames[i] = TileAnimFrame{TileID: uint32(f.Tile), Duration: f.Duration}
			}
			anim := &TileAnimation{
				Frames:      frames,
				RandomStart: tile.AnimationMode == AnimationModeRandomStart,
			}
			if tile.AnimationSpeed != nil {
				if *tile.AnimationSpeed == 0 {
					anim.Paused = true
				} else {
					anim.SpeedScale = *tile.AnimationSpeed
				}
			}
			ts.Animations[local] = anim
		}
	}

	m.Tilesets = append(m.Tilesets, ts)
	slices.SortStableFunc(m.Tilesets, func(a, b *Tileset) int {
		if a == nil || b == nil {
			return 0
		}
		return cmp.Compare(a.FirstGID, b.FirstGID)
	})
	for _, tile := range doc.Tiles {
		flags := tile.Flags
		if tile.Solid {
			flags |= TileSolid
		}
		if tile.OneWay {
			flags |= TileOneWay
		}
		if flags != 0 {
			m.SetFlags(firstGID+uint32(tile.ID), flags)
		}
	}
	return ts, nil
}

// docProperties converts validated YAML properties into Properties, typed as Tiled types them: "bool", "int", "float" or "string".
func docProperties(props map[string]any) Properties {
	if len(props) == 0 {
		return nil
	}
	out := make(Properties, len(props))
	for name, v := range props {
		typ := "string"
		switch v.(type) {
		case bool:
			typ = "bool"
		case int:
			typ = "int"
		case float64:
			typ = "float"
		}
		out[name] = Property{Name: name, Type: typ, Value: v}
	}
	return out
}

// docShape converts a validated shape into a TileShape in the tile's coordinates.
func docShape(s *TileShapeDoc) TileShape {
	out := TileShape{Name: s.Name, Type: s.Type, Properties: docProperties(s.Properties)}
	x, y, w, h := float64(s.X), float64(s.Y), float64(s.Width), float64(s.Height)
	switch s.Kind {
	case "rect":
		out.Shape = ObjectRect
		out.Points = []core.Point{
			{X: core.Points(x), Y: core.Points(y)},
			{X: core.Points(x + w), Y: core.Points(y)},
			{X: core.Points(x + w), Y: core.Points(y + h)},
			{X: core.Points(x), Y: core.Points(y + h)},
		}
	case "ellipse":
		out.Shape = ObjectEllipse
		rx, ry := w/2, h/2
		out.Points = make([]core.Point, EllipseShapeSegments)
		for k := range out.Points {
			a := 2 * math.Pi * float64(k) / EllipseShapeSegments
			out.Points[k] = core.Point{X: core.Points(x + rx + rx*math.Cos(a)), Y: core.Points(y + ry + ry*math.Sin(a))}
		}
	default:
		out.Shape = ObjectPolygon
		if s.Kind == "polyline" {
			out.Shape = ObjectPolyline
		}
		out.Points = make([]core.Point, len(s.Points))
		for i, p := range s.Points {
			out.Points[i] = core.Point{X: core.Points(p[0]), Y: core.Points(p[1])}
		}
	}
	return out
}

func cloneTileShapeDocs(in []TileShapeDoc) []TileShapeDoc {
	shapes := make([]TileShapeDoc, len(in))
	for j, s := range in {
		if s.Points != nil {
			pts := make([][]float32, len(s.Points))
			for k, pt := range s.Points {
				pts[k] = slices.Clone(pt)
			}
			s.Points = pts
		}
		if s.Properties != nil {
			s.Properties = maps.Clone(s.Properties)
		}
		shapes[j] = s
	}
	return shapes
}

func validateLayerNameList(path string, names []string) error {
	seen := make(map[string]struct{}, len(names))
	for i, name := range names {
		if name == "" {
			return loaderr.Errorf(loaderr.Join(path, i), "name the collision layer", "tilemap: tileset: empty collision layer name at index %d", i)
		}
		if _, dup := seen[name]; dup {
			return loaderr.Errorf(loaderr.Join(path, i), "list each collision layer name once", "tilemap: tileset: duplicate collision layer %q", name)
		}
		seen[name] = struct{}{}
	}
	return nil
}

// tilesetFloatKinds returns doc for encoding with every whole-number float property marked to be written with a decimal point, so that it reads back as a float and not an int. doc is not changed.
func tilesetFloatKinds(doc *TilesetDoc) *TilesetDoc {
	out := *doc
	out.Properties = floatProps(doc.Properties)
	if doc.CustomData != nil {
		out.CustomData = make([]CustomDataLayerDoc, len(doc.CustomData))
		for i, cd := range doc.CustomData {
			if cd.Default != nil {
				v := floatKindValue(*cd.Default)
				cd.Default = &v
			}
			out.CustomData[i] = cd
		}
	}
	if doc.Scenes != nil {
		out.Scenes = make([]SceneTileDoc, len(doc.Scenes))
		for i, st := range doc.Scenes {
			if st.Overrides != nil {
				ov := make(map[string]map[string]any, len(st.Overrides))
				for id, fields := range st.Overrides {
					ov[id] = floatAnyMap(fields)
				}
				st.Overrides = ov
			}
			out.Scenes[i] = st
		}
	}
	if doc.Tiles != nil {
		out.Tiles = make([]TileDoc, len(doc.Tiles))
		for i, t := range doc.Tiles {
			t.Properties = floatProps(t.Properties)
			t.Data = floatProps(t.Data)
			if t.Alternatives != nil {
				alts := make([]TileAlternativeDoc, len(t.Alternatives))
				for j, a := range t.Alternatives {
					a.Data = floatProps(a.Data)
					if a.Shapes != nil {
						shapes := make([]TileShapeDoc, len(a.Shapes))
						for k, s := range a.Shapes {
							s.Properties = floatProps(s.Properties)
							shapes[k] = s
						}
						a.Shapes = shapes
					}
					alts[j] = a
				}
				t.Alternatives = alts
			}
			if t.Shapes != nil {
				shapes := make([]TileShapeDoc, len(t.Shapes))
				for j, s := range t.Shapes {
					s.Properties = floatProps(s.Properties)
					shapes[j] = s
				}
				t.Shapes = shapes
			}
			if t.Physics != nil {
				phys := make(map[string]TilePhysicsDoc, len(t.Physics))
				for k, p := range t.Physics {
					if p.Shapes != nil {
						shapes := make([]TileShapeDoc, len(p.Shapes))
						for j, s := range p.Shapes {
							s.Properties = floatProps(s.Properties)
							shapes[j] = s
						}
						p.Shapes = shapes
					}
					phys[k] = p
				}
				t.Physics = phys
			}
			out.Tiles[i] = t
		}
	}
	return &out
}

func normalizeCustomDataValue(typ string, val any) any {
	if typ == "float" {
		if i, ok := val.(int); ok {
			return float64(i)
		}
	}
	return val
}

func floatKindValue(v any) any {
	if f, ok := v.(float64); ok {
		if f == 0 {
			f = 0
			v = f
		}
		if s := strconv.FormatFloat(f, 'g', -1, 64); strings.TrimLeft(strings.TrimPrefix(s, "-"), "0123456789") == "" {
			v = wholeFloat(s)
		}
	}
	return v
}

func floatProps(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = floatKindValue(v)
	}
	return out
}

func floatAnyValue(v any) any {
	switch x := v.(type) {
	case float64:
		return floatKindValue(x)
	case float32:
		return floatKindValue(float64(x))
	case map[string]any:
		return floatAnyMap(x)
	case []any:
		cp := make([]any, len(x))
		for i, e := range x {
			cp[i] = floatAnyValue(e)
		}
		return cp
	default:
		return v
	}
}

func floatAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = floatAnyValue(v)
	}
	return out
}

func cloneSceneTileOverrides(in map[string]map[string]any) map[string]map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]map[string]any, len(in))
	for id, fields := range in {
		out[id] = cloneAnyMap(fields)
	}
	return out
}

func cloneAnyMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneAnyValue(v)
	}
	return out
}

func cloneAnyValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneAnyMap(x)
	case []any:
		cp := make([]any, len(x))
		for i, e := range x {
			cp[i] = cloneAnyValue(e)
		}
		return cp
	case []string:
		return slices.Clone(x)
	default:
		return v
	}
}

func validateSceneTileOverrides(path string, tileID int, overrides map[string]map[string]any) error {
	for _, objID := range slices.Sorted(maps.Keys(overrides)) {
		if objID == "" {
			return loaderr.Errorf(path, "name the target object ID inside the scene", "tilemap: tileset: scene tile %d overrides has an empty object ID", tileID)
		}
		fields := overrides[objID]
		op := loaderr.Join(path, objID)
		if fields == nil {
			return loaderr.Errorf(op, "provide a mapping of overridden fields for this object", "tilemap: tileset: scene tile %d override %q must be a mapping", tileID, objID)
		}
		if err := validateOverrideMap(op, tileID, fields); err != nil {
			return err
		}
	}
	return nil
}

func validateOverrideMap(path string, tileID int, m map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(m)) {
		if key == "" {
			return loaderr.Errorf(path, "name every override field", "tilemap: tileset: scene tile %d override has an empty field name", tileID)
		}
		if err := validateOverrideValue(loaderr.Join(path, key), tileID, m[key]); err != nil {
			return err
		}
	}
	return nil
}

func validateOverrideValue(path string, tileID int, v any) error {
	switch x := v.(type) {
	case nil, bool, int, int32, int64, uint, uint32, uint64, string:
		return nil
	case float64:
		if !isFinite64(x) {
			return loaderr.Errorf(path, "use a finite number", "tilemap: tileset: scene tile %d override value is not finite", tileID)
		}
		return nil
	case float32:
		if !finite32(x) {
			return loaderr.Errorf(path, "use a finite number", "tilemap: tileset: scene tile %d override value is not finite", tileID)
		}
		return nil
	case map[string]any:
		return validateOverrideMap(path, tileID, x)
	case []any:
		for i, elem := range x {
			if err := validateOverrideValue(loaderr.Join(path, i), tileID, elem); err != nil {
				return err
			}
		}
		return nil
	case []string:
		return nil
	default:
		return &loaderr.Error{
			Field:    path,
			Problem:  fmt.Sprintf("tilemap: tileset: scene tile %d override has unsupported value type %T", tileID, v),
			Expected: "a scalar, list, or mapping",
			Fix:      "use YAML scalars, lists, or mappings in overrides",
		}
	}
}

// wholeFloat is a whole-number float, as strconv formats it, that encodes with ".0" appended so that it reads back as a float.
type wholeFloat string

// MarshalYAML writes the number as a plain !!float scalar, such as 2.0.
func (f wholeFloat) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!float", Value: string(f) + ".0"}, nil
}

// TilesetFrame returns where local tile id of doc lies in the image it is drawn from: a rectangle of the grid image for an image tileset, or the frame of atlas, the atlas doc names, for an atlas tileset. It reports false for an ID outside the tileset, an atlas tileset with a nil atlas and a frame the atlas lacks. An editor's tile palette uses it to show a tileset's tiles.
func TilesetFrame(doc *TilesetDoc, atlas *sprite.Atlas, id int) (sprite.Frame, bool) {
	if doc == nil || id < 0 || id >= doc.Count() {
		return sprite.Frame{}, false
	}
	if doc.Atlas != "" {
		if atlas == nil {
			return sprite.Frame{}, false
		}
		f, ok := atlas.Frames[doc.Frames[id]]
		return f, ok
	}
	if doc.Columns <= 0 {
		return sprite.Frame{}, false
	}
	col, row := id%doc.Columns, id/doc.Columns
	tw, th := float32(doc.TileWidth), float32(doc.TileHeight)
	return sprite.Frame{
		Name:   strconv.Itoa(id),
		X:      float32(doc.Margin) + float32(col)*(tw+float32(doc.Spacing)),
		Y:      float32(doc.Margin) + float32(row)*(th+float32(doc.Spacing)),
		W:      tw,
		H:      th,
		Width:  tw,
		Height: th,
	}, true
}
