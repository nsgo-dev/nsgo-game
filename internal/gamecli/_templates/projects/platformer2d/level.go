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

// The glyphs of a level's rules grid, one character per tile.
const (
	glyphEmpty      = '.'
	glyphGround     = '#'
	glyphLedge      = '='
	glyphSpikes     = '^'
	glyphSpark      = 'o'
	glyphCheckpoint = 'C'
	glyphGoal       = 'G'
	glyphStart      = 'P'
)

// The kind property of the level scene's objects, and the glyph each places on the rules grid.
var objectKinds = map[string]byte{
	"player":     glyphStart,
	"checkpoint": glyphCheckpoint,
	"spark":      glyphSpark,
	"goal":       glyphGoal,
}

// Level is the level as a run plays it: a grid of what each tile does, one character per tile and one line per row, with the tile size, the lives a run starts with and the tiles to draw. levelFromScene reads it from the level scene; the tests also write small ones as text.
//
//	.  empty           #  ground (solid)    =  ledge (one-way, jump up through it)
//	^  spikes (hurt)   o  spark (collect)   C  checkpoint lamp
//	G  goal beacon     P  where the player starts
//
// Every row has the same width, a level has exactly one P and one G, and every P and C stands on ground or a ledge.
type Level struct {
	// Name is the level's display name, shown when a run ends.
	Name string
	// TileSize is the width and height of a tile in world points, from 4 to 64.
	TileSize int
	// Lives is how many times the player can be hurt before the run is lost, from 1 to 9.
	Lives int
	// Tiles holds the rows of the grid, top first, each ending in a newline.
	Tiles string

	// startX, when set, is the left edge of the player's box at the start, the player object's x in the scene; without it the player starts centered on the P tile.
	startX *float32
	// terrain is the scene's tilemap with its tileset, which the painter draws; nil for a level written as text.
	terrain *tilemap.Tilemap
}

// levelFromScene reads the level from doc, the level scene, and the files it names from files, the project's files by their paths from the project root.
//
// The scene has one layer with an inline tilemap at the scene's origin whose tileset is a YAML tileset (tilemap.TilesetDoc). A tile marked solid is ground, a tile marked oneWay is a ledge and a tile whose hurt property is true is spikes; any other tile is only drawn. Every object of the scene has a kind property, player, checkpoint, spark or goal, and stands in the tile its x and y fall in, which must hold no solid, one-way or hurting tile. The player object also holds the run's lives in its lives property.
func levelFromScene(doc *sceneformat.SceneDoc, files fs.FS) (*Level, error) {
	var layer *sceneformat.LayerDoc
	for i := range doc.Layers {
		if doc.Layers[i].Tilemap == nil {
			continue
		}
		if layer != nil {
			return nil, fmt.Errorf("level: layers %q and %q both have a tilemap, want one", layer.Name, doc.Layers[i].Name)
		}
		layer = &doc.Layers[i]
	}
	if layer == nil {
		return nil, errors.New("level: no layer has a tilemap")
	}
	tm := layer.Tilemap
	if tm.Ref != "" || tm.Source != "" || tm.TilesetFile == "" {
		return nil, fmt.Errorf("level: layer %q: the tilemap must be a grid of tile layers in the scene with a tilesetFile", layer.Name)
	}
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		return nil, fmt.Errorf("level: layer %q: the tilemap is offset by (%g, %g), want it at the scene's origin, where the objects' positions count from", layer.Name, tm.OffsetX, tm.OffsetY)
	}
	if tm.TileWidth != tm.TileHeight {
		return nil, fmt.Errorf("level: layer %q: tiles are %d by %d points, want square tiles", layer.Name, tm.TileWidth, tm.TileHeight)
	}
	if tm.TileWidth < 4 || tm.TileWidth > 64 {
		return nil, fmt.Errorf("level: tiles are %d points, outside 4 to 64", tm.TileWidth)
	}
	set, err := tilemap.LoadTilesetFS(files, tm.TilesetFile)
	if err != nil {
		return nil, fmt.Errorf("level: %s: %w", tm.TilesetFile, err)
	}
	size := float32(tm.TileWidth)
	terrain := tilemap.New(tm.Width, tm.Height, size, size)
	if _, err := terrain.AddTilesetDoc(set, 1, tilemap.TilesetAssets{Image: func(path string) (core.ImageSource, error) { return loadImage(files, path) }}); err != nil {
		return nil, fmt.Errorf("level: %s: %w", tm.TilesetFile, err)
	}
	tiles := make(map[int]*tilemap.TileDoc, len(set.Tiles))
	for i := range set.Tiles {
		tiles[set.Tiles[i].ID] = &set.Tiles[i]
	}

	grid := make([][]byte, tm.Height)
	for r := range grid {
		grid[r] = bytes.Repeat([]byte{glyphEmpty}, tm.Width)
	}
	for _, tl := range tm.TileLayers {
		cells, err := tl.Cells()
		if err != nil {
			return nil, fmt.Errorf("level: %w", err)
		}
		if len(cells) != tm.Width*tm.Height {
			return nil, fmt.Errorf("level: tile layer %q has %d tiles, want %d by %d", tl.Name, len(cells), tm.Width, tm.Height)
		}
		for i, gid := range cells {
			if gid&tilemap.TileIDMask == 0 {
				continue
			}
			id := int(gid&tilemap.TileIDMask) - 1
			if id >= set.Count() {
				return nil, fmt.Errorf("level: tile layer %q places tile %d in column %d, row %d, which %s does not have", tl.Name, id, i%tm.Width, i/tm.Width, tm.TilesetFile)
			}
			t := tiles[id]
			if t == nil {
				continue
			}
			g := &grid[i/tm.Width][i%tm.Width]
			switch {
			case t.Solid:
				*g = glyphGround
			case t.OneWay && *g != glyphGround:
				*g = glyphLedge
			case t.Properties["hurt"] == true && *g == glyphEmpty:
				*g = glyphSpikes
			}
		}
		l := tilemap.NewTileLayer(tl.Name, tm.Width, tm.Height, cells)
		l.Visible = tl.IsVisible()
		l.Opacity = tl.EffectiveOpacity()
		terrain.Layers = append(terrain.Layers, l)
	}

	lvl := &Level{Name: doc.Name, TileSize: tm.TileWidth, terrain: terrain}
	for _, dl := range doc.Layers {
		for _, o := range dl.Objects {
			kind, _ := o.Properties["kind"].(string)
			g, ok := objectKinds[kind]
			if !ok {
				return nil, fmt.Errorf("level: object %q: kind %q is not player, checkpoint, spark or goal", o.ID, kind)
			}
			c, r := int(math.Floor(float64(o.X/size))), int(math.Floor(float64(o.Y/size)))
			if c < 0 || r < 0 || c >= tm.Width || r >= tm.Height {
				return nil, fmt.Errorf("level: object %q at (%g, %g) is outside the %d by %d tile level", o.ID, o.X, o.Y, tm.Width, tm.Height)
			}
			if grid[r][c] != glyphEmpty {
				return nil, fmt.Errorf("level: object %q is in column %d, row %d, which already holds %s", o.ID, c, r, glyphName(grid[r][c]))
			}
			grid[r][c] = g
			if g == glyphStart {
				lives, ok := wholeNumber(o.Properties["lives"])
				if !ok {
					return nil, fmt.Errorf("level: object %q: lives %v is not a whole number", o.ID, o.Properties["lives"])
				}
				x := o.X
				lvl.startX = &x
				lvl.Lives = lives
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
	case glyphSpark:
		return "a spark"
	case glyphCheckpoint:
		return "a checkpoint"
	case glyphGoal:
		return "the goal"
	case glyphStart:
		return "the player"
	default:
		return fmt.Sprintf("%q", g)
	}
}

// validate reports the first way l breaks the rules a level keeps.
func (l *Level) validate() error {
	if strings.TrimSpace(l.Name) == "" {
		return errors.New("level: the scene's name is empty")
	}
	if l.TileSize < 4 || l.TileSize > 64 {
		return fmt.Errorf("level: tiles are %d points, outside 4 to 64", l.TileSize)
	}
	if !strings.HasSuffix(l.Tiles, "\n") {
		return errors.New("level: tiles must end with a newline")
	}
	rows := l.rows()
	if len(rows) < 2 {
		return fmt.Errorf("level: %d rows of tiles, want at least 2", len(rows))
	}
	width := len(rows[0])
	if width < 2 {
		return fmt.Errorf("level: tiles are %d wide, want at least 2", width)
	}
	for r, row := range rows {
		if len(row) != width {
			return fmt.Errorf("level: row %d is %d tiles wide, want %d like row 0", r, len(row), width)
		}
	}
	starts, goals := 0, 0
	for r, row := range rows {
		for c := 0; c < len(row); c++ {
			switch row[c] {
			case glyphEmpty, glyphGround, glyphLedge, glyphSpikes, glyphSpark:
			case glyphCheckpoint, glyphStart:
				// The player starts, and comes back after being hurt, standing here, so there has to be something to stand on.
				if r+1 >= len(rows) || (rows[r+1][c] != glyphGround && rows[r+1][c] != glyphLedge) {
					return fmt.Errorf("level: %s in column %d, row %d has no solid or one-way tile under it", glyphName(row[c]), c, r)
				}
				if row[c] == glyphStart {
					starts++
				}
			case glyphGoal:
				goals++
			default:
				return fmt.Errorf("level: column %d, row %d: unknown tile %q", c, r, row[c])
			}
		}
	}
	if starts != 1 {
		return fmt.Errorf("level: %d player objects, want 1", starts)
	}
	if goals != 1 {
		return fmt.Errorf("level: %d goal objects, want 1", goals)
	}
	if l.Lives < 1 || l.Lives > 9 {
		return fmt.Errorf("level: the player's lives %d are outside 1 to 9", l.Lives)
	}
	return nil
}

// rows returns the tile rows, top first.
func (l *Level) rows() []string {
	return strings.Split(strings.TrimSuffix(l.Tiles, "\n"), "\n")
}
