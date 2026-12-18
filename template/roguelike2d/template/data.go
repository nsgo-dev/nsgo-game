package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io/fs"
	"math"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/ability"
	"github.com/nsgo-dev/nsgo-game/pkg/loot"
	"github.com/nsgo-dev/nsgo-game/pkg/procgen"
	"github.com/nsgo-dev/nsgo-game/pkg/rpgdata"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/stats"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

// sceneFS holds the hand-authored floor scenes and the dungeon tileset they and the renderer share, by their paths from the project root.
//
//go:embed scenes tilesets
var sceneFS embed.FS

// dungeonTilesetPath is the YAML tileset whose tiles draw every dungeon floor and populate the editor's tile palette.
const dungeonTilesetPath = "tilesets/dungeon.tileset.yaml"

// The game's data files, embedded so the game runs the same on every target without reading files at run time. Edit them and rebuild; the tests check that each one is valid and canonical and that they agree with each other.
var (
	// dungeonYAML is the dungeon: the player's starting gear and stat growth, the floors, the monster spawn rules and the items, in the format Dungeon describes.
	//
	//go:embed data/dungeon.yaml
	dungeonYAML []byte
	// rpgYAML holds the player class's experience curve and every monster's combat stats and XP, in package rpgdata's format.
	//
	//go:embed data/rpg.yaml
	rpgYAML []byte
	// statsYAML defines the player's stats and the effects items apply to them, in package stats' format.
	//
	//go:embed data/stats.yaml
	statsYAML []byte
	// lootYAML holds the weighted drop tables floors and monsters roll, in package loot's format.
	//
	//go:embed data/loot.yaml
	lootYAML []byte
	// abilitiesYAML holds the player's abilities, in package ability's format. The game runs its Caster at one step a second, so every duration in the file is a number of turns: a cooldown of 8s lasts eight turns.
	//
	//go:embed data/abilities.yaml
	abilitiesYAML []byte
)

// The abilities the game gives an effect to in run.abilityEvent; data/abilities.yaml must define both.
const (
	abilityQuaff  = "quaff"
	abilityCleave = "cleave"
)

// The resource the quaff ability spends and the conditions the abilities test, as data/abilities.yaml names them. These are the only ones run.condition and draughtPool answer, so the data check refuses any other name.
const (
	resourceDraughts = "draughts"
	conditionHurt    = "hurt"
	conditionFoes    = "foes-adjacent"
)

// The stats the game reads, which data/stats.yaml must define.
const (
	statMaxHealth = "maxHealth"
	statAttack    = "attack"
	statDefense   = "defense"
)

// The player class ID in data/rpg.yaml that supplies levelXP and maxLevel.
const classDelver = "delver"

// placedMonster is a monster placed on a scene floor in the editor.
type placedMonster struct {
	id string
	at cell
}

// placedItem is an item placed on a scene floor in the editor.
type placedItem struct {
	id    string
	count int
	at    cell
}

// sceneFloor is one hand-authored dungeon floor read from a scene file.
type sceneFloor struct {
	grid     *procgen.Grid
	start    cell
	exit     cell
	guardian string
	monsters []placedMonster
	items    []placedItem
}

// gameData is the parsed contents of the data files, tileset and any hand-authored floor scenes.
type gameData struct {
	dungeon     *Dungeon
	rpg         *rpgdata.Database
	stats       *stats.File
	lootDoc     *loot.Document
	loot        *loot.Library
	abilities   *ability.Set
	tiles       core.ImageSource
	floorScenes map[string]*sceneFloor
}

// playerClass returns the player's class from data/rpg.yaml, which check guarantees exists.
func (g *gameData) playerClass() *rpgdata.Class { return g.rpg.Class(classDelver) }

// enemy returns the monster's combat record from data/rpg.yaml, or nil if absent.
func (g *gameData) enemy(id string) *rpgdata.Enemy { return g.rpg.Enemy(id) }

// loadData parses the embedded data files, tileset and floor scenes and checks the names each one uses from the others.
func loadData() (*gameData, error) {
	return parseDataWithScenes(dungeonYAML, rpgYAML, statsYAML, lootYAML, abilitiesYAML, sceneFS)
}

// parseData parses the five data files and checks the references between them, using the embedded scenes and tileset.
func parseData(dungeonFile, rpgFile, statsFile, lootFile, abilitiesFile []byte) (*gameData, error) {
	return parseDataWithScenes(dungeonFile, rpgFile, statsFile, lootFile, abilitiesFile, sceneFS)
}

// parseDataWithScenes parses the five data files, loads the dungeon tileset and any floor scenes from files, and checks cross-references.
func parseDataWithScenes(dungeonFile, rpgFile, statsFile, lootFile, abilitiesFile []byte, files fs.FS) (*gameData, error) {
	d, err := parseDungeon(dungeonFile)
	if err != nil {
		return nil, fmt.Errorf("data/dungeon.yaml: %w", err)
	}
	rdb, err := rpgdata.Parse(rpgFile)
	if err != nil {
		return nil, fmt.Errorf("data/rpg.yaml: %w", err)
	}
	sf, err := stats.Parse(statsFile)
	if err != nil {
		return nil, fmt.Errorf("data/stats.yaml: %w", err)
	}
	doc, err := loot.Parse(lootFile)
	if err != nil {
		return nil, fmt.Errorf("data/loot.yaml: %w", err)
	}
	lib, err := loot.New(doc)
	if err != nil {
		return nil, fmt.Errorf("data/loot.yaml: %w", err)
	}
	set, err := ability.Parse(abilitiesFile)
	if err != nil {
		return nil, fmt.Errorf("data/abilities.yaml: %w", err)
	}
	tiles, err := loadDungeonTiles(files)
	if err != nil {
		return nil, err
	}
	scenes := map[string]*sceneFloor{}
	for i, f := range d.Floors {
		if f.Scene == "" {
			continue
		}
		src, err := fs.ReadFile(files, f.Scene)
		if err != nil {
			return nil, fmt.Errorf("data/dungeon.yaml: floors[%d]: %w", i, err)
		}
		scDoc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: f.Scene})
		if err != nil {
			return nil, fmt.Errorf("data/dungeon.yaml: floors[%d]: %w", i, err)
		}
		fl, err := floorFromScene(scDoc, files, d)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", f.Scene, err)
		}
		if f.Guardian != "" && fl.guardian != "" && f.Guardian != fl.guardian {
			return nil, fmt.Errorf("%s: guardian %q does not match data/dungeon.yaml guardian %q", f.Scene, fl.guardian, f.Guardian)
		}
		scenes[f.Scene] = fl
	}
	g := &gameData{dungeon: d, rpg: rdb, stats: sf, lootDoc: doc, loot: lib, abilities: set, tiles: tiles, floorScenes: scenes}
	if err := g.check(); err != nil {
		return nil, err
	}
	return g, nil
}

// loadDungeonTiles reads tilesets/dungeon.tileset.yaml and decodes its image.
func loadDungeonTiles(files fs.FS) (core.ImageSource, error) {
	ts, err := tilemap.LoadTilesetFS(files, dungeonTilesetPath)
	if err != nil {
		return core.ImageSource{}, fmt.Errorf("%s: %w", dungeonTilesetPath, err)
	}
	if ts.TileWidth != tileSize || ts.TileHeight != tileSize || ts.Count() < 4 {
		return core.ImageSource{}, fmt.Errorf("%s: want at least 4 tiles of %dx%d pixels", dungeonTilesetPath, tileSize, tileSize)
	}
	return loadImage(files, ts.Image)
}

// floorFromScene reads a hand-authored dungeon floor from doc and the tileset it names in files.
func floorFromScene(doc *sceneformat.SceneDoc, files fs.FS, d *Dungeon) (*sceneFloor, error) {
	if doc == nil {
		return nil, errors.New("floor: nil scene")
	}
	if doc.Inherits != "" {
		return nil, fmt.Errorf("floor: scene inherits %q, which this template does not support", doc.Inherits)
	}
	var layer *sceneformat.LayerDoc
	for i := range doc.Layers {
		if doc.Layers[i].Tilemap == nil {
			continue
		}
		if layer != nil {
			return nil, fmt.Errorf("floor: layers %q and %q both have a tilemap, want one", layer.Name, doc.Layers[i].Name)
		}
		layer = &doc.Layers[i]
	}
	if layer == nil {
		return nil, errors.New("floor: no layer has a tilemap")
	}
	tm := layer.Tilemap
	if tm.Ref != "" || tm.Source != "" || tm.TilesetFile == "" {
		return nil, fmt.Errorf("floor: layer %q: the tilemap must be a grid of tile layers in the scene with a tilesetFile", layer.Name)
	}
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		return nil, fmt.Errorf("floor: layer %q: the tilemap is offset by (%g, %g), want it at the scene's origin", layer.Name, tm.OffsetX, tm.OffsetY)
	}
	if tm.TileWidth != tileSize || tm.TileHeight != tileSize {
		return nil, fmt.Errorf("floor: layer %q: tiles are %d by %d points, want %d by %d", layer.Name, tm.TileWidth, tm.TileHeight, tileSize, tileSize)
	}
	if tm.Width < minFloorSide || tm.Width > maxFloorSide || tm.Height < minFloorSide || tm.Height > maxFloorSide {
		return nil, fmt.Errorf("floor: size %dx%d is outside %d to %d a side", tm.Width, tm.Height, minFloorSide, maxFloorSide)
	}
	ts, err := tilemap.LoadTilesetFS(files, tm.TilesetFile)
	if err != nil {
		return nil, fmt.Errorf("floor: %s: %w", tm.TilesetFile, err)
	}
	if _, err := loadImage(files, ts.Image); err != nil {
		return nil, fmt.Errorf("floor: %s: %w", tm.TilesetFile, err)
	}
	tiles := make(map[int]*tilemap.TileDoc, len(ts.Tiles))
	for i := range ts.Tiles {
		tiles[ts.Tiles[i].ID] = &ts.Tiles[i]
	}

	grid := &procgen.Grid{Width: tm.Width, Height: tm.Height, Cells: make([]uint32, tm.Width*tm.Height)}
	for i := range grid.Cells {
		grid.Cells[i] = procgen.Wall
	}
	for _, tl := range tm.TileLayers {
		cells, err := tl.Cells()
		if err != nil {
			return nil, fmt.Errorf("floor: %w", err)
		}
		if len(cells) != tm.Width*tm.Height {
			return nil, fmt.Errorf("floor: tile layer %q has %d tiles, want %d by %d", tl.Name, len(cells), tm.Width, tm.Height)
		}
		for i, gid := range cells {
			if gid&tilemap.TileIDMask == 0 {
				continue
			}
			id := int(gid&tilemap.TileIDMask) - 1
			if id >= ts.Count() {
				return nil, fmt.Errorf("floor: tile layer %q places tile %d in column %d, row %d, which %s does not have", tl.Name, id, i%tm.Width, i/tm.Width, tm.TilesetFile)
			}
			if t := tiles[id]; t != nil && t.Solid {
				grid.Cells[i] = procgen.Wall
			} else {
				grid.Cells[i] = procgen.Floor
			}
		}
	}
	if !grid.Connected(procgen.IsFloor) {
		return nil, errors.New("floor: walkable tiles are not one connected region")
	}

	sf := &sceneFloor{grid: grid}
	var starts, exits, guardians int
	size := float32(tileSize)
	for _, dl := range doc.Layers {
		for _, o := range dl.Objects {
			if o.Scene != "" {
				return nil, fmt.Errorf("floor: object %q instances %q, which this template does not support", o.ID, o.Scene)
			}
			if len(o.Children) > 0 {
				return nil, fmt.Errorf("floor: object %q has children, which this template does not read", o.ID)
			}
			c := cell{X: int(math.Floor(float64(o.X / size))), Y: int(math.Floor(float64(o.Y / size)))}
			if !grid.In(c.X, c.Y) {
				return nil, fmt.Errorf("floor: object %q at (%g, %g) is outside the %dx%d floor", o.ID, o.X, o.Y, tm.Width, tm.Height)
			}
			if !procgen.IsFloor(grid.At(c.X, c.Y)) {
				return nil, fmt.Errorf("floor: object %q at (%d, %d) stands on a wall", o.ID, c.X, c.Y)
			}
			kind, _ := o.Properties["kind"].(string)
			switch kind {
			case "start":
				starts++
				sf.start = c
			case "exit":
				exits++
				sf.exit = c
			case "guardian":
				monster, _ := o.Properties["monster"].(string)
				if _, ok := d.monster(monster); !ok {
					return nil, fmt.Errorf("floor: object %q: unknown monster %q", o.ID, monster)
				}
				guardians++
				sf.guardian = monster
				if exits > 0 && c != sf.exit {
					return nil, fmt.Errorf("floor: object %q must stand on the exit tile", o.ID)
				}
				// Checked again below in case the guardian appears before the exit object.
				sf.monsters = append(sf.monsters, placedMonster{id: "guardian:" + o.ID, at: c})
			case "monster":
				monster, _ := o.Properties["monster"].(string)
				if _, ok := d.monster(monster); !ok {
					return nil, fmt.Errorf("floor: object %q: unknown monster %q", o.ID, monster)
				}
				sf.monsters = append(sf.monsters, placedMonster{id: monster, at: c})
			case "item":
				itemID, _ := o.Properties["item"].(string)
				if _, ok := d.item(itemID); !ok {
					return nil, fmt.Errorf("floor: object %q: unknown item %q", o.ID, itemID)
				}
				count := 1
				if raw, exists := o.Properties["count"]; exists {
					n, ok := wholeNumber(raw)
					if !ok || n < 1 {
						return nil, fmt.Errorf("floor: object %q: count %v must be a positive whole number", o.ID, raw)
					}
					count = n
				}
				sf.items = append(sf.items, placedItem{id: itemID, count: count, at: c})
			default:
				return nil, fmt.Errorf("floor: object %q: kind %q is not start, exit, guardian, monster or item", o.ID, kind)
			}
		}
	}
	if starts != 1 {
		return nil, fmt.Errorf("floor: %d start objects, want 1", starts)
	}
	if exits != 1 {
		return nil, fmt.Errorf("floor: %d exit objects, want 1", exits)
	}
	if guardians > 1 {
		return nil, fmt.Errorf("floor: %d guardian objects, want at most 1", guardians)
	}
	dist := distances(grid, sf.start)
	if dist[sf.exit.Y*grid.Width+sf.exit.X] < 10 {
		return nil, fmt.Errorf("floor: exit is %d steps from start, want at least 10", dist[sf.exit.Y*grid.Width+sf.exit.X])
	}
	var keptMonsters []placedMonster
	taken := map[cell]bool{sf.start: true}
	for _, m := range sf.monsters {
		if strings.HasPrefix(m.id, "guardian:") {
			if m.at != sf.exit {
				return nil, fmt.Errorf("floor: guardian %q must stand on the exit tile %v", strings.TrimPrefix(m.id, "guardian:"), sf.exit)
			}
			continue
		}
		if taken[m.at] || m.at == sf.exit {
			return nil, fmt.Errorf("floor: monster %q at %v shares a cell with another actor", m.id, m.at)
		}
		if dist[m.at.Y*grid.Width+m.at.X] < minMonsterDistance {
			return nil, fmt.Errorf("floor: monster %q at %v is fewer than %d steps from start", m.id, m.at, minMonsterDistance)
		}
		taken[m.at] = true
		keptMonsters = append(keptMonsters, m)
	}
	sf.monsters = keptMonsters
	for _, it := range sf.items {
		if taken[it.at] || it.at == sf.exit {
			return nil, fmt.Errorf("floor: item %q at %v shares a cell with the start, exit or another actor", it.id, it.at)
		}
		taken[it.at] = true
	}
	return sf, nil
}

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

// check reports the first name one data file uses that another does not define.
func (g *gameData) check() error {
	sheet, err := g.stats.NewSheet()
	if err != nil {
		return fmt.Errorf("data/stats.yaml: %w", err)
	}
	for _, s := range []string{statMaxHealth, statAttack, statDefense} {
		if !sheet.Has(s) {
			return fmt.Errorf("data/stats.yaml: no %s stat", s)
		}
	}
	for _, it := range g.dungeon.Items {
		if it.Effect == "" {
			continue
		}
		e, ok := g.stats.Effect(it.Effect)
		if !ok {
			return fmt.Errorf("data/dungeon.yaml: item %q: no effect %q in data/stats.yaml", it.ID, it.Effect)
		}
		if it.Kind == kindTonic && e.Steps == 0 {
			return fmt.Errorf("data/dungeon.yaml: item %q: the tonic's effect %q has no steps, so it would never wear off", it.ID, it.Effect)
		}
		if it.Kind != kindTonic && e.Steps != 0 {
			return fmt.Errorf("data/dungeon.yaml: item %q: the %s's effect %q has steps, so it would wear off while equipped", it.ID, it.Kind, it.Effect)
		}
	}
	for i, f := range g.dungeon.Floors {
		if f.Loot != "" && !g.loot.Has(f.Loot) {
			return fmt.Errorf("data/dungeon.yaml: floors[%d]: no loot table %q in data/loot.yaml", i, f.Loot)
		}
	}
	cls := g.rpg.Class(classDelver)
	if cls == nil {
		return fmt.Errorf("data/rpg.yaml: no %s class", classDelver)
	}
	if cls.LevelXP < 1 || cls.LevelXP > 9999 {
		return fmt.Errorf("data/rpg.yaml: class %q levelXP %d is outside 1 to 9999", classDelver, cls.LevelXP)
	}
	for _, m := range g.dungeon.Monsters {
		if g.rpg.Enemy(m.ID) == nil {
			return fmt.Errorf("data/dungeon.yaml: monster %q: no enemy %q in data/rpg.yaml", m.ID, m.ID)
		}
		if m.Drops != "" && !g.loot.Has(m.Drops) {
			return fmt.Errorf("data/dungeon.yaml: monster %q: no loot table %q in data/loot.yaml", m.ID, m.Drops)
		}
	}
	for _, t := range g.lootDoc.Tables {
		for _, e := range append(append([]loot.Entry(nil), t.Guaranteed...), t.Entries...) {
			if e.Item == "" {
				continue
			}
			if _, ok := g.dungeon.item(e.Item); !ok {
				return fmt.Errorf("data/loot.yaml: table %q drops %q, which data/dungeon.yaml has no item for", t.Name, e.Item)
			}
		}
	}
	for _, id := range []string{abilityQuaff, abilityCleave} {
		found := false
		for _, a := range g.abilities.Abilities {
			found = found || a.ID == id
		}
		if !found {
			return fmt.Errorf("data/abilities.yaml: no %s ability", id)
		}
	}
	for _, a := range g.abilities.Abilities {
		for _, c := range a.Conditions {
			if name := strings.TrimPrefix(c, "!"); name != conditionHurt && name != conditionFoes {
				return fmt.Errorf("data/abilities.yaml: ability %q: condition %q is not one the game answers (%s, %s)", a.ID, name, conditionHurt, conditionFoes)
			}
		}
		for _, c := range a.Costs {
			if c.Resource != resourceDraughts {
				return fmt.Errorf("data/abilities.yaml: ability %q: resource %q is not one the game keeps (%s)", a.ID, c.Resource, resourceDraughts)
			}
		}
	}
	return nil
}

// mustLoadData is loadData for data embedded in the binary, which the tests keep valid.
func mustLoadData() *gameData {
	d, err := loadData()
	if err != nil {
		panic(err)
	}
	return d
}
