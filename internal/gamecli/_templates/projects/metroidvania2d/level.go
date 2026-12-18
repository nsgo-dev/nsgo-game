package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io/fs"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// The glyphs of the world's rules grid, one character per tile.
const (
	glyphEmpty  = '.'
	glyphGround = '#'
	glyphLedge  = '='
	glyphSpikes = '^'
)

// The kinds of scene object, from their kind property.
const (
	kindPlayer  = "player"
	kindSave    = "save"
	kindSpark   = "spark"
	kindAbility = "ability"
	kindMap     = "map"
	kindGate    = "gate"
	kindCrack   = "crack"
	kindGoal    = "goal"
)

// objectKinds lists every kind of scene object, for errors.
var objectKinds = []string{kindPlayer, kindSave, kindSpark, kindAbility, kindMap, kindGate, kindCrack, kindGoal}

// object is one thing a scene places in the world, in the tile its position falls in.
type object struct {
	// ID is the object's id, unique across the scenes; saves name pickups and cracks by it.
	ID string
	// Kind is the object's kind property.
	Kind string
	// Col and Row are the tile the object stands in; a gate or a crack fills Height tiles from it upward.
	Col, Row int
	// X is the object's x in world points, where the player's box starts.
	X float32
	// Health is the player's starting and greatest health, from the player object.
	Health int
	// Area is the worldmap area a map object reveals.
	Area string
	// Requires is the ability a gate opens for.
	Requires string
	// Height is how many tiles a gate or crack is tall.
	Height int
}

// Level is the world as a run plays it, assembled from one scene per area: a grid of what each tile does, one character per tile and one line per row, the tile size, the objects and the tiles to draw.
//
//	.  empty           #  ground (solid)    =  ledge (one-way, jump up through it)
//	^  spikes (hurt)
//
// Every row has the same width, the scenes place exactly one player and one goal, and the player and every save point stand on ground or a ledge.
type Level struct {
	// TileSize is the width and height of a tile in world points, from 4 to 64.
	TileSize int
	// Tiles holds the rows of the grid, top first, each ending in a newline.
	Tiles string
	// Objects are the scenes' objects, in scene order.
	Objects []object

	// terrain is the scenes' tilemaps placed in one world-sized map with their tileset, which the painter draws; nil for a level written as text.
	terrain *tilemap.Tilemap
}

// levelFromScenes assembles the world from docs, one scene per area, and the files they name from files, the project's files by their paths from the project root.
//
// Each scene has one layer with an inline tilemap whose tileset is a YAML tileset (tilemap.TilesetDoc), the same tileset and tile size in every scene. A tilemap's offsetX and offsetY place it in the world, in whole tiles, and the scenes' tilemaps may not overlap; an object's x and y are world points, as the editor shows them. A tile marked solid is ground, a tile marked oneWay is a ledge and a tile whose hurt property is true is spikes; any other tile is only drawn. Every object has a kind property, one of objectKinds, and stands in the tile its x and y fall in, which must hold no solid, one-way or hurting tile.
func levelFromScenes(docs []*sceneformat.SceneDoc, files fs.FS) (*Level, error) {
	if len(docs) == 0 {
		return nil, errors.New("level: no scenes")
	}
	type placed struct {
		doc  *sceneformat.SceneDoc
		tm   *sceneformat.TilemapDoc
		col  int
		row  int
		name string
	}
	var maps []placed
	var tilesetFile string
	size, cols, rows := 0, 0, 0
	for _, doc := range docs {
		var layer *sceneformat.LayerDoc
		for i := range doc.Layers {
			if doc.Layers[i].Tilemap == nil {
				continue
			}
			if layer != nil {
				return nil, fmt.Errorf("level: %s: layers %q and %q both have a tilemap, want one", doc.Name, layer.Name, doc.Layers[i].Name)
			}
			layer = &doc.Layers[i]
		}
		if layer == nil {
			return nil, fmt.Errorf("level: %s: no layer has a tilemap", doc.Name)
		}
		tm := layer.Tilemap
		if tm.Ref != "" || tm.Source != "" || tm.TilesetFile == "" {
			return nil, fmt.Errorf("level: %s: layer %q: the tilemap must be a grid of tile layers in the scene with a tilesetFile", doc.Name, layer.Name)
		}
		if tm.TileWidth != tm.TileHeight {
			return nil, fmt.Errorf("level: %s: tiles are %d by %d points, want square tiles", doc.Name, tm.TileWidth, tm.TileHeight)
		}
		if tm.TileWidth < 4 || tm.TileWidth > 64 {
			return nil, fmt.Errorf("level: %s: tiles are %d points, outside 4 to 64", doc.Name, tm.TileWidth)
		}
		if size == 0 {
			size, tilesetFile = tm.TileWidth, tm.TilesetFile
		} else if tm.TileWidth != size || tm.TilesetFile != tilesetFile {
			return nil, fmt.Errorf("level: %s: tiles of %d points from %s, want %d points from %s like the first scene", doc.Name, tm.TileWidth, tm.TilesetFile, size, tilesetFile)
		}
		col, row := tm.OffsetX/float32(size), tm.OffsetY/float32(size)
		if col < 0 || row < 0 || col != float32(math.Trunc(float64(col))) || row != float32(math.Trunc(float64(row))) {
			return nil, fmt.Errorf("level: %s: the tilemap's offset (%g, %g) is not a whole number of tiles right of and below the world's origin", doc.Name, tm.OffsetX, tm.OffsetY)
		}
		p := placed{doc: doc, tm: tm, col: int(col), row: int(row), name: doc.Name}
		maps = append(maps, p)
		cols, rows = max(cols, p.col+tm.Width), max(rows, p.row+tm.Height)
	}

	set, err := tilemap.LoadTilesetFS(files, tilesetFile)
	if err != nil {
		return nil, fmt.Errorf("level: %s: %w", tilesetFile, err)
	}
	tile := float32(size)
	terrain := tilemap.New(cols, rows, tile, tile)
	if _, err := terrain.AddTilesetDoc(set, 1, tilemap.TilesetAssets{Image: func(path string) (core.ImageSource, error) { return loadImage(files, path) }}); err != nil {
		return nil, fmt.Errorf("level: %s: %w", tilesetFile, err)
	}
	tiles := make(map[int]*tilemap.TileDoc, len(set.Tiles))
	for i := range set.Tiles {
		tiles[set.Tiles[i].ID] = &set.Tiles[i]
	}

	grid := make([][]byte, rows)
	owner := make([][]int, rows)
	for r := range grid {
		grid[r] = bytes.Repeat([]byte{glyphEmpty}, cols)
		owner[r] = make([]int, cols)
	}
	for mi, p := range maps {
		tm := p.tm
		for r := p.row; r < p.row+tm.Height; r++ {
			for c := p.col; c < p.col+tm.Width; c++ {
				if o := owner[r][c]; o != 0 {
					return nil, fmt.Errorf("level: the tilemaps of %s and %s overlap in column %d, row %d", maps[o-1].name, p.name, c, r)
				}
				owner[r][c] = mi + 1
			}
		}
		for _, tl := range tm.TileLayers {
			cells, err := tl.Cells()
			if err != nil {
				return nil, fmt.Errorf("level: %s: %w", p.name, err)
			}
			if len(cells) != tm.Width*tm.Height {
				return nil, fmt.Errorf("level: %s: tile layer %q has %d tiles, want %d by %d", p.name, tl.Name, len(cells), tm.Width, tm.Height)
			}
			world := make([]uint32, cols*rows)
			for i, gid := range cells {
				c, r := p.col+i%tm.Width, p.row+i/tm.Width
				world[r*cols+c] = gid
				if gid&tilemap.TileIDMask == 0 {
					continue
				}
				id := int(gid&tilemap.TileIDMask) - 1
				if id >= set.Count() {
					return nil, fmt.Errorf("level: %s: tile layer %q places tile %d in column %d, row %d, which %s does not have", p.name, tl.Name, id, c, r, tilesetFile)
				}
				t := tiles[id]
				if t == nil {
					continue
				}
				g := &grid[r][c]
				switch {
				case t.Solid:
					*g = glyphGround
				case t.OneWay && *g != glyphGround:
					*g = glyphLedge
				case t.Properties["hurt"] == true && *g == glyphEmpty:
					*g = glyphSpikes
				}
			}
			l := tilemap.NewTileLayer(p.name+"/"+tl.Name, cols, rows, world)
			l.Visible = tl.IsVisible()
			l.Opacity = tl.EffectiveOpacity()
			terrain.Layers = append(terrain.Layers, l)
		}
	}

	lvl := &Level{TileSize: size, terrain: terrain}
	ids := map[string]bool{}
	taken := map[[2]int]string{}
	for _, p := range maps {
		for _, dl := range p.doc.Layers {
			for _, o := range dl.Objects {
				obj, err := readObject(o, tile)
				if err != nil {
					return nil, fmt.Errorf("level: %s: %w", p.name, err)
				}
				if ids[obj.ID] {
					return nil, fmt.Errorf("level: %s: object id %q is used twice", p.name, obj.ID)
				}
				ids[obj.ID] = true
				for r := obj.Row - obj.Height + 1; r <= obj.Row; r++ {
					if obj.Col < 0 || r < 0 || obj.Col >= cols || r >= rows {
						return nil, fmt.Errorf("level: %s: object %q at (%g, %g) is outside the %d by %d tile world", p.name, obj.ID, o.X, o.Y, cols, rows)
					}
					if grid[r][obj.Col] != glyphEmpty {
						return nil, fmt.Errorf("level: %s: object %q fills column %d, row %d, which holds %s", p.name, obj.ID, obj.Col, r, glyphName(grid[r][obj.Col]))
					}
					at := [2]int{obj.Col, r}
					if other, ok := taken[at]; ok {
						return nil, fmt.Errorf("level: %s: objects %q and %q are both in column %d, row %d", p.name, other, obj.ID, obj.Col, r)
					}
					taken[at] = obj.ID
				}
				lvl.Objects = append(lvl.Objects, obj)
			}
		}
	}
	var b strings.Builder
	for _, row := range grid {
		b.Write(row)
		b.WriteByte('\n')
	}
	lvl.Tiles = b.String()
	if err := lvl.validate(); err != nil {
		return nil, err
	}
	return lvl, nil
}

// readObject reads a scene object's kind and its kind's properties, placing it in the tile its position falls in.
func readObject(o sceneformat.ObjectDoc, tile float32) (object, error) {
	kind, _ := o.Properties["kind"].(string)
	obj := object{ID: o.ID, Kind: kind, X: o.X, Height: 1,
		Col: int(math.Floor(float64(o.X / tile))), Row: int(math.Floor(float64(o.Y / tile)))}
	switch kind {
	case kindPlayer:
		health, ok := wholeNumber(o.Properties["health"])
		if !ok || health < 1 || health > 9 {
			return obj, fmt.Errorf("object %q: health %v is not a whole number from 1 to 9", o.ID, o.Properties["health"])
		}
		obj.Health = health
	case kindMap:
		obj.Area, _ = o.Properties["area"].(string)
		if obj.Area == "" {
			return obj, fmt.Errorf("object %q: a map needs the area it reveals", o.ID)
		}
	case kindGate, kindCrack:
		h, ok := wholeNumber(o.Properties["height"])
		if !ok || h < 1 || h > 8 {
			return obj, fmt.Errorf("object %q: height %v is not a whole number of tiles from 1 to 8", o.ID, o.Properties["height"])
		}
		obj.Height = h
		if kind == kindGate {
			obj.Requires, _ = o.Properties["requires"].(string)
			if obj.Requires == "" {
				return obj, fmt.Errorf("object %q: a gate needs the ability it requires", o.ID)
			}
		}
	case kindSave, kindSpark, kindAbility, kindGoal:
	default:
		return obj, fmt.Errorf("object %q: kind %q is not one of %s", o.ID, kind, strings.Join(objectKinds, ", "))
	}
	return obj, nil
}

// loadImage decodes the PNG image at path in files.
func loadImage(files fs.FS, path string) (core.ImageSource, error) {
	data, err := fs.ReadFile(files, path)
	if err != nil {
		return core.ImageSource{}, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return core.ImageSource{}, fmt.Errorf("%s: %w", path, err)
	}
	rgba := image.NewRGBA(img.Bounds())
	draw.Draw(rgba, rgba.Bounds(), img, img.Bounds().Min, draw.Src)
	return core.ImageSource{Pixels: rgba}, nil
}

// wholeNumber returns v as an int when it is a whole number, as YAML decodes 3 or 3.0.
func wholeNumber(v any) (int, bool) {
	switch n := v.(type) {
	case int:
		return n, true
	case float64:
		if n == math.Trunc(n) && math.Abs(n) <= math.MaxInt32 {
			return int(n), true
		}
	}
	return 0, false
}

// glyphName names what glyph g is, for errors.
func glyphName(g byte) string {
	switch g {
	case glyphGround:
		return "a solid tile"
	case glyphLedge:
		return "a one-way tile"
	case glyphSpikes:
		return "a hurting tile"
	default:
		return fmt.Sprintf("%q", g)
	}
}

// validate reports the first way l breaks the rules a level keeps.
func (l *Level) validate() error {
	if l.TileSize < 4 || l.TileSize > 64 {
		return fmt.Errorf("level: tiles are %d points, outside 4 to 64", l.TileSize)
	}
	if !strings.HasSuffix(l.Tiles, "\n") {
		return errors.New("level: tiles must end with a newline")
	}
	rows := l.rows()
	if len(rows) < 2 || len(rows[0]) < 2 {
		return errors.New("level: the world is smaller than 2 by 2 tiles")
	}
	for r, row := range rows {
		if len(row) != len(rows[0]) {
			return fmt.Errorf("level: row %d is %d tiles wide, want %d like row 0", r, len(row), len(rows[0]))
		}
		for c := 0; c < len(row); c++ {
			switch row[c] {
			case glyphEmpty, glyphGround, glyphLedge, glyphSpikes:
			default:
				return fmt.Errorf("level: column %d, row %d: unknown tile %q", c, r, row[c])
			}
		}
	}
	players, goals := 0, 0
	for _, o := range l.Objects {
		switch o.Kind {
		case kindPlayer, kindSave:
			// The player starts, and comes back after a rest or a death, standing here, so there has to be something to stand on.
			if o.Row+1 >= len(rows) || (rows[o.Row+1][o.Col] != glyphGround && rows[o.Row+1][o.Col] != glyphLedge) {
				return fmt.Errorf("level: %s %q in column %d, row %d has no solid or one-way tile under it", o.Kind, o.ID, o.Col, o.Row)
			}
			if o.Kind == kindPlayer {
				players++
			}
		case kindGoal:
			goals++
		}
	}
	if players != 1 {
		return fmt.Errorf("level: %d player objects, want 1", players)
	}
	if goals != 1 {
		return fmt.Errorf("level: %d goal objects, want 1", goals)
	}
	return nil
}

// rows returns the tile rows, top first.
func (l *Level) rows() []string {
	return strings.Split(strings.TrimSuffix(l.Tiles, "\n"), "\n")
}

// player returns the player object, which validate makes sure there is.
func (l *Level) player() object {
	for _, o := range l.Objects {
		if o.Kind == kindPlayer {
			return o
		}
	}
	return object{}
}
