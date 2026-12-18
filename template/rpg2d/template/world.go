package main

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"io/fs"
	"math"
	"path"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// WorldVersion is the version of data/world.yaml this game reads and writes.
const WorldVersion = 2

// WorldFile is data/world.yaml: the foes the player can fight and the maps, each a scene file the editor opens.
type WorldFile struct {
	// Version is the schema version; it must be WorldVersion.
	Version int `yaml:"version"`
	// Foes are the kinds of enemy a map can place.
	Foes []FoeDef `yaml:"foes,omitempty"`
	// Maps are the places the player walks.
	Maps []MapRef `yaml:"maps"`
}

// MapRef names a map and the scene file that holds it.
type MapRef struct {
	// ID names the map in exits and saves.
	ID string `yaml:"id"`
	// Scene is the map's scene file (*.scene.yaml), by its slash-separated path from the project root.
	Scene string `yaml:"scene"`
}

// FoeDef is a kind of enemy placed in the world; its battle stats live in data/rpg.yaml under the same ID.
type FoeDef struct {
	// ID names the kind in data/rpg.yaml, in foe objects' foe property and in quests' defeat objectives.
	ID string `yaml:"id"`
	// Art is the name of its picture in the game's atlas.
	Art string `yaml:"art"`
	// Boss foes cannot be fled from.
	Boss bool `yaml:"boss,omitempty"`
}

// ParseWorld decodes and validates a world file. Unknown fields and trailing documents are refused.
func ParseWorld(data []byte) (*WorldFile, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("world: empty document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var w WorldFile
	if err := dec.Decode(&w); err != nil {
		return nil, fmt.Errorf("world: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("world: unexpected second YAML document")
		}
		return nil, fmt.Errorf("world: %w", err)
	}
	if err := w.Validate(); err != nil {
		return nil, err
	}
	if len(w.Foes) == 0 {
		// EncodeWorld leaves an empty list out, so an explicit `foes: []` and no foes load the same.
		w.Foes = nil
	}
	return &w, nil
}

// EncodeWorld validates w and writes it as 2-space YAML with fields in schema order, which ParseWorld reads back to the same WorldFile.
func EncodeWorld(w *WorldFile) ([]byte, error) {
	if err := w.Validate(); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(w); err != nil {
		return nil, fmt.Errorf("world: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("world: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate checks w: the version, foe kinds with an ID and art defined once, and at least one map, each with an ID used once and its own scene file, a clean relative path ending in .scene.yaml.
func (w *WorldFile) Validate() error {
	if w == nil {
		return errors.New("world: nil world")
	}
	if w.Version != WorldVersion {
		return fmt.Errorf("world: version %d, want %d", w.Version, WorldVersion)
	}
	foes := map[string]bool{}
	for i, f := range w.Foes {
		if f.ID == "" || f.Art == "" {
			return fmt.Errorf("world: foe %d needs an id and art", i)
		}
		if foes[f.ID] {
			return fmt.Errorf("world: foe kind %q is defined twice", f.ID)
		}
		foes[f.ID] = true
	}
	if len(w.Maps) == 0 {
		return errors.New("world: no maps")
	}
	ids, scenes := map[string]bool{}, map[string]string{}
	for i, m := range w.Maps {
		if m.ID == "" {
			return fmt.Errorf("world: map %d has no id", i)
		}
		if ids[m.ID] {
			return fmt.Errorf("world: map %q is defined twice", m.ID)
		}
		ids[m.ID] = true
		if !strings.HasSuffix(m.Scene, ".scene.yaml") || !fs.ValidPath(m.Scene) || path.Clean(m.Scene) != m.Scene {
			return fmt.Errorf("world: map %q: scene %q must be a .scene.yaml file by its path from the project root", m.ID, m.Scene)
		}
		if other, ok := scenes[m.Scene]; ok {
			return fmt.Errorf("world: maps %q and %q both use %s", other, m.ID, m.Scene)
		}
		scenes[m.Scene] = m.ID
	}
	return nil
}

// World is the world a game plays, read from data/world.yaml and the map scenes it names (loadWorld): the foes, where a new game starts, and every map with its tiles, exits, people, foes and items.
type World struct {
	// TileSize is the width and height of a tile in game points, the same on every map.
	TileSize int
	// Start is where a new game puts the player, the start object.
	Start Place
	// Foes are the kinds of enemy a map can place.
	Foes []FoeDef
	// Maps are the places the player walks, in data/world.yaml's order.
	Maps []MapDef
}

// Place is a tile on a map.
type Place struct {
	// Map is the ID of the map.
	Map string `yaml:"map"`
	// At is the tile's column and row.
	At Cell `yaml:"at,flow"`
}

// Cell is a tile's column and row, written [column, row].
type Cell [2]int

// X returns the cell's column.
func (c Cell) X() int { return c[0] }

// Y returns the cell's row.
func (c Cell) Y() int { return c[1] }

// MapDef is one map, read from its scene: its tiles and what stands on them.
type MapDef struct {
	// ID names the map in exits and saves.
	ID string
	// Name is what the HUD shows, the scene's name.
	Name string
	// Scene is the path of the scene file the map was read from.
	Scene string
	// Exits are the tiles that take the player to another map.
	Exits []Exit
	// People are the characters the player can talk to.
	People []Person
	// Foes are the enemies that wander the map.
	Foes []Foe
	// Items are the things lying on the map, picked up by walking onto them.
	Items []Item
	// Benches are the seats on the map, which the hero and the townsfolk rest on.
	Benches []Bench

	// width and height are the map's size in tiles.
	width, height int
	// terrain is the scene's tilemap with its tileset, which the game draws and whose solid tiles block movement.
	terrain *tilemap.Tilemap
}

// Exit is a tile that moves the player to another map.
type Exit struct {
	// ID is the exit object's ID.
	ID string
	// At is the exit's tile.
	At Cell
	// To is where the player arrives: the tile of the entry object the exit names.
	To Place
}

// Person is a character the player talks to by facing them and pressing confirm.
type Person struct {
	// ID names the character in the cast (data/cast.yaml) and in quests' talk objectives.
	ID string
	// Art is the name of the character's picture in the game's atlas.
	Art string
	// At is where the character stands.
	At Cell
	// Node is the node of data/dialogue.yarn that talking to the character starts.
	Node string
}

// Foe is an enemy placed on a map.
type Foe struct {
	// ID names this enemy in saves, unique in the world.
	ID string
	// Kind is the FoeDef it is.
	Kind string
	// At is where it starts.
	At Cell
	// Patrol is the tiles it walks to in turn, one step at a time, after which it walks back to At; none keeps it still.
	Patrol []Cell
}

// Item is an item lying on a map.
type Item struct {
	// ID names this pickup in saves, unique in the world.
	ID string
	// Item is the item's ID in data/items.yaml.
	Item string
	// Count is how many are picked up; 0 means 1.
	Count int
	// At is where it lies.
	At Cell
}

// Bench is a seat on a map, at a point rather than a tile.
type Bench struct {
	// ID is the bench object's ID.
	ID string
	// X and Y are the bench's position in game points.
	X, Y float32
}

// Quantity returns Count, or 1 when Count is 0.
func (it Item) Quantity() int {
	if it.Count <= 0 {
		return 1
	}
	return it.Count
}

// The kind property of a map scene's objects.
const (
	kindStart    = "start"
	kindEntry    = "entry"
	kindExit     = "exit"
	kindPerson   = "person"
	kindFoe      = "foe"
	kindWaypoint = "waypoint"
	kindItem     = "item"
	kindBench    = "bench"
)

// sceneMap is a map as its scene holds it, before the world links its exits, entries and patrols.
type sceneMap struct {
	def MapDef
	// starts are the start objects' tiles.
	starts []Cell
	// entries are where the entry objects stand, by ID.
	entries map[string]Cell
	// exits are the exit objects, with the map and entry each names.
	exits []sceneExit
	// waypoints are the waypoint objects in the scene's order, with the foe each belongs to.
	waypoints []sceneWaypoint
}

type sceneExit struct {
	id             string
	at             Cell
	toMap, toEntry string
}

type sceneWaypoint struct {
	id, foe string
	at      Cell
}

// loadWorld reads the world from file, data/world.yaml, and the map scenes it names from files, the project's files by their paths from the project root.
//
// Each map scene has one layer with an inline tilemap at the scene's origin whose tileset is a YAML tileset (tilemap.TilesetDoc); a tile marked solid blocks the player and foes. Every map has square tiles of the same size. A map scene holds its own tiles and objects: it inherits no base scene, and its objects instance no scene and have no children. Every object of a scene stands in the tile its x and y fall in and has a kind property:
//
//   - start: where a new game puts the player; the world has exactly one.
//   - entry: where an exit from another map puts the player.
//   - exit: takes the player to the entry object named by its entry property on the map named by its map property.
//   - person: someone to talk to, the object's ID naming them in data/cast.yaml, with the picture named by art and the data/dialogue.yarn node named by node.
//   - foe: an enemy of the kind named by its foe property, one of data/world.yaml's foes.
//   - waypoint: a stop on the patrol of the foe object named by its patrol property; a foe walks to its waypoints in the order the scene lists them, then back to where it started.
//   - item: an item of data/items.yaml named by its item property, with an optional whole count of at least 1.
//   - bench: a seat to rest on, at its exact point.
func loadWorld(file *WorldFile, files fs.FS) (*World, error) {
	w := &World{Foes: file.Foes}
	var scenes []*sceneMap
	for _, ref := range file.Maps {
		src, err := fs.ReadFile(files, ref.Scene)
		if err != nil {
			return nil, fmt.Errorf("world: map %q: %w", ref.ID, err)
		}
		doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: ref.Scene})
		if err != nil {
			return nil, fmt.Errorf("world: map %q: %w", ref.ID, err)
		}
		sm, size, err := mapFromScene(ref, doc, files)
		if err != nil {
			return nil, err
		}
		if w.TileSize == 0 {
			w.TileSize = size
		} else if size != w.TileSize {
			return nil, fmt.Errorf("world: map %q has %d-point tiles, but map %q has %d-point tiles", ref.ID, size, file.Maps[0].ID, w.TileSize)
		}
		scenes = append(scenes, sm)
	}
	byID := map[string]*sceneMap{}
	for _, sm := range scenes {
		byID[sm.def.ID] = sm
	}
	starts := 0
	for _, sm := range scenes {
		for _, c := range sm.starts {
			w.Start = Place{Map: sm.def.ID, At: c}
			starts++
		}
		for _, e := range sm.exits {
			to := byID[e.toMap]
			if to == nil {
				return nil, fmt.Errorf("world: map %q: exit %q leads to map %q, which data/world.yaml does not list", sm.def.ID, e.id, e.toMap)
			}
			at, ok := to.entries[e.toEntry]
			if !ok {
				return nil, fmt.Errorf("world: map %q: exit %q leads to entry %q, which map %q does not have", sm.def.ID, e.id, e.toEntry, e.toMap)
			}
			sm.def.Exits = append(sm.def.Exits, Exit{ID: e.id, At: e.at, To: Place{Map: e.toMap, At: at}})
		}
		for _, wp := range sm.waypoints {
			i := slices.IndexFunc(sm.def.Foes, func(f Foe) bool { return f.ID == wp.foe })
			if i < 0 {
				return nil, fmt.Errorf("world: map %q: waypoint %q is on the patrol of %q, which is not a foe of the map", sm.def.ID, wp.id, wp.foe)
			}
			sm.def.Foes[i].Patrol = append(sm.def.Foes[i].Patrol, wp.at)
		}
		w.Maps = append(w.Maps, sm.def)
	}
	if starts != 1 {
		return nil, fmt.Errorf("world: %d start objects, want 1", starts)
	}
	if err := w.validate(); err != nil {
		return nil, err
	}
	return w, nil
}

// mapFromScene reads the map ref from doc, its scene, with the tileset it names from files, and returns it with its tile size.
func mapFromScene(ref MapRef, doc *sceneformat.SceneDoc, files fs.FS) (*sceneMap, int, error) {
	where := fmt.Sprintf("world: map %q", ref.ID)
	if doc.Inherits != "" {
		// The map is read from this file alone, so an inherited base's tiles and objects would not reach the game.
		return nil, 0, fmt.Errorf("%s: the scene inherits %s, want a map scene that holds its own tiles and objects", where, doc.Inherits)
	}
	var layer *sceneformat.LayerDoc
	for i := range doc.Layers {
		if doc.Layers[i].Tilemap == nil {
			continue
		}
		if layer != nil {
			return nil, 0, fmt.Errorf("%s: layers %q and %q both have a tilemap, want one", where, layer.Name, doc.Layers[i].Name)
		}
		layer = &doc.Layers[i]
	}
	if layer == nil {
		return nil, 0, fmt.Errorf("%s: no layer has a tilemap", where)
	}
	tm := layer.Tilemap
	if tm.Ref != "" || tm.Source != "" || tm.TilesetFile == "" || len(tm.TileLayers) == 0 {
		return nil, 0, fmt.Errorf("%s: layer %q: the tilemap must be tile layers in the scene with a tilesetFile", where, layer.Name)
	}
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		return nil, 0, fmt.Errorf("%s: layer %q: the tilemap is offset by (%g, %g), want it at the scene's origin, where the objects' positions count from", where, layer.Name, tm.OffsetX, tm.OffsetY)
	}
	if tm.TileWidth != tm.TileHeight || tm.TileWidth <= 0 {
		return nil, 0, fmt.Errorf("%s: layer %q: tiles are %d by %d points, want square tiles", where, layer.Name, tm.TileWidth, tm.TileHeight)
	}
	set, err := tilemap.LoadTilesetFS(files, tm.TilesetFile)
	if err != nil {
		return nil, 0, fmt.Errorf("%s: %s: %w", where, tm.TilesetFile, err)
	}
	size := float32(tm.TileWidth)
	terrain := tilemap.New(tm.Width, tm.Height, size, size)
	if _, err := terrain.AddTilesetDoc(set, 1, tilemap.TilesetAssets{Image: func(p string) (core.ImageSource, error) { return loadImage(files, p) }}); err != nil {
		return nil, 0, fmt.Errorf("%s: %s: %w", where, tm.TilesetFile, err)
	}
	for _, tl := range tm.TileLayers {
		cells, err := tl.Cells()
		if err != nil {
			return nil, 0, fmt.Errorf("%s: %w", where, err)
		}
		if len(cells) != tm.Width*tm.Height {
			return nil, 0, fmt.Errorf("%s: tile layer %q has %d tiles, want %d by %d", where, tl.Name, len(cells), tm.Width, tm.Height)
		}
		for i, gid := range cells {
			if id := int(gid & tilemap.TileIDMask); id > set.Count() {
				return nil, 0, fmt.Errorf("%s: tile layer %q places tile %d in column %d, row %d, which %s does not have", where, tl.Name, id-1, i%tm.Width, i/tm.Width, tm.TilesetFile)
			}
		}
		l := tilemap.NewTileLayer(tl.Name, tm.Width, tm.Height, cells)
		l.Visible = tl.IsVisible()
		l.Opacity = tl.EffectiveOpacity()
		terrain.Layers = append(terrain.Layers, l)
	}

	sm := &sceneMap{def: MapDef{ID: ref.ID, Name: doc.Name, Scene: ref.Scene, width: tm.Width, height: tm.Height, terrain: terrain}, entries: map[string]Cell{}}
	for _, dl := range doc.Layers {
		for _, o := range dl.Objects {
			if o.Scene != "" || len(o.Children) > 0 {
				// Only a layer's top-level objects are read, at their own positions, so an instanced scene's or a child's objects would not reach the game.
				return nil, 0, fmt.Errorf("%s: object %q instances a scene or has children, want each map object at the top of its layer", where, o.ID)
			}
			at := Cell{int(math.Floor(float64(o.X / size))), int(math.Floor(float64(o.Y / size)))}
			kind, _ := o.Properties["kind"].(string)
			var missing error
			need := func(key string) string {
				s, _ := o.Properties[key].(string)
				if s == "" && missing == nil {
					missing = fmt.Errorf("%s: %s %q needs a %s property", where, kind, o.ID, key)
				}
				return s
			}
			switch kind {
			case kindStart:
				sm.starts = append(sm.starts, at)
			case kindEntry:
				sm.entries[o.ID] = at
			case kindExit:
				sm.exits = append(sm.exits, sceneExit{id: o.ID, at: at, toMap: need("map"), toEntry: need("entry")})
			case kindPerson:
				sm.def.People = append(sm.def.People, Person{ID: o.ID, Art: need("art"), At: at, Node: need("node")})
			case kindFoe:
				sm.def.Foes = append(sm.def.Foes, Foe{ID: o.ID, Kind: need("foe"), At: at})
			case kindWaypoint:
				sm.waypoints = append(sm.waypoints, sceneWaypoint{id: o.ID, foe: need("patrol"), at: at})
			case kindItem:
				it := Item{ID: o.ID, Item: need("item"), At: at}
				if v, ok := o.Properties["count"]; ok {
					n, whole := wholeNumber(v)
					if !whole || n < 1 {
						return nil, 0, fmt.Errorf("%s: item %q: count %v is not a whole number of at least 1", where, o.ID, v)
					}
					it.Count = n
				}
				sm.def.Items = append(sm.def.Items, it)
			case kindBench:
				sm.def.Benches = append(sm.def.Benches, Bench{ID: o.ID, X: o.X, Y: o.Y})
			default:
				return nil, 0, fmt.Errorf("%s: object %q: kind %q is not start, entry, exit, person, foe, waypoint, item or bench", where, o.ID, kind)
			}
			if missing != nil {
				return nil, 0, missing
			}
		}
	}
	return sm, tm.TileWidth, nil
}

// loadImage decodes the PNG image at path in files.
func loadImage(files fs.FS, name string) (core.ImageSource, error) {
	data, err := fs.ReadFile(files, name)
	if err != nil {
		return core.ImageSource{}, err
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return core.ImageSource{}, fmt.Errorf("%s: %w", name, err)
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

// validate checks w once its maps are linked: exits, entries, the start, people, foes, waypoints, items and benches on walkable tiles inside their map, with IDs unique across the world. No two people, foes, or a person and an item, foe, exit or arrival share a tile, and a foe's patrol, walked as the game walks it (columns first, then rows, back to its start at the end), never crosses a solid tile, a person or a foe that stands still.
func (w *World) validate() error {
	foes := map[string]bool{}
	for _, f := range w.Foes {
		foes[f.ID] = true
	}
	ids := map[string]bool{}
	unique := func(id string) error {
		if ids[id] {
			return fmt.Errorf("world: id %q is used twice", id)
		}
		ids[id] = true
		return nil
	}
	walkable := func(m *MapDef, c Cell, what string) error {
		if !w.inside(m, c) {
			return fmt.Errorf("world: map %q: %s at %v is outside the map", m.ID, what, c)
		}
		if w.solidAt(m, c) {
			return fmt.Errorf("world: map %q: %s at %v is on a solid tile", m.ID, what, c)
		}
		return nil
	}
	// people and still are where each map's people and its foes without a patrol stand, which nothing else may share and patrols may not cross.
	people := map[string]map[Cell]string{}
	still := map[string]map[Cell]string{}
	for i := range w.Maps {
		m := &w.Maps[i]
		people[m.ID], still[m.ID] = map[Cell]string{}, map[Cell]string{}
		for _, p := range m.People {
			if other, ok := people[m.ID][p.At]; ok {
				return fmt.Errorf("world: map %q: person %q stands on %v with %q", m.ID, p.ID, p.At, other)
			}
			people[m.ID][p.At] = p.ID
		}
		for _, f := range m.Foes {
			if len(f.Patrol) == 0 {
				still[m.ID][f.At] = f.ID
			}
		}
	}
	free := func(m *MapDef, c Cell, what string) error {
		if p, ok := people[m.ID][c]; ok {
			return fmt.Errorf("world: map %q: %s at %v is where person %q stands", m.ID, what, c, p)
		}
		return nil
	}
	start := w.Map(w.Start.Map)
	if err := walkable(start, w.Start.At, "the start"); err != nil {
		return err
	}
	if err := free(start, w.Start.At, "the start"); err != nil {
		return err
	}
	for i := range w.Maps {
		m := &w.Maps[i]
		for _, e := range m.Exits {
			if err := walkable(m, e.At, "exit "+e.ID); err != nil {
				return err
			}
			if err := free(m, e.At, "exit "+e.ID); err != nil {
				return err
			}
			to := w.Map(e.To.Map)
			if err := walkable(to, e.To.At, "the arrival of exit "+e.ID+" from "+m.ID); err != nil {
				return err
			}
			if err := free(to, e.To.At, "the arrival of exit "+e.ID+" from "+m.ID); err != nil {
				return err
			}
		}
		for _, p := range m.People {
			if err := unique(p.ID); err != nil {
				return err
			}
			if err := walkable(m, p.At, "person "+p.ID); err != nil {
				return err
			}
		}
		foeAt := map[Cell]string{}
		for _, f := range m.Foes {
			if err := unique(f.ID); err != nil {
				return err
			}
			if !foes[f.Kind] {
				return fmt.Errorf("world: foe %q is of kind %q, which is not in data/world.yaml's foes", f.ID, f.Kind)
			}
			if err := walkable(m, f.At, "foe "+f.ID); err != nil {
				return err
			}
			if err := free(m, f.At, "foe "+f.ID); err != nil {
				return err
			}
			if other, ok := foeAt[f.At]; ok {
				return fmt.Errorf("world: map %q: foe %q starts on %v with foe %q", m.ID, f.ID, f.At, other)
			}
			foeAt[f.At] = f.ID
			for _, c := range f.Patrol {
				if err := walkable(m, c, "a waypoint of foe "+f.ID); err != nil {
					return err
				}
			}
			if err := walkPatrol(f, func(c Cell) error {
				if err := walkable(m, c, "the patrol of foe "+f.ID); err != nil {
					return err
				}
				if err := free(m, c, "the patrol of foe "+f.ID); err != nil {
					return err
				}
				if other, ok := still[m.ID][c]; ok {
					return fmt.Errorf("world: map %q: the patrol of foe %q crosses %v, where foe %q stands still", m.ID, f.ID, c, other)
				}
				return nil
			}); err != nil {
				return err
			}
		}
		for _, it := range m.Items {
			if err := unique(it.ID); err != nil {
				return err
			}
			if err := walkable(m, it.At, "item "+it.ID); err != nil {
				return err
			}
			if err := free(m, it.At, "item "+it.ID); err != nil {
				return err
			}
		}
		for _, b := range m.Benches {
			c := Cell{int(math.Floor(float64(b.X) / float64(w.TileSize))), int(math.Floor(float64(b.Y) / float64(w.TileSize)))}
			if err := walkable(m, c, "bench "+b.ID); err != nil {
				return err
			}
		}
	}
	return nil
}

// walkPatrol calls visit with every tile f steps onto in one round of its patrol, walked as the game walks it: from At to each stop in turn and back to At, along columns first and then rows, the way updateFoe moves it.
func walkPatrol(f Foe, visit func(Cell) error) error {
	if len(f.Patrol) == 0 {
		return nil
	}
	at := f.At
	for _, goal := range append(slices.Clone(f.Patrol), f.At) {
		for at != goal {
			switch {
			case goal.X() < at.X():
				at[0]--
			case goal.X() > at.X():
				at[0]++
			case goal.Y() < at.Y():
				at[1]--
			default:
				at[1]++
			}
			if err := visit(at); err != nil {
				return err
			}
		}
	}
	return nil
}

// Map returns the map called id, or nil.
func (w *World) Map(id string) *MapDef {
	for i := range w.Maps {
		if w.Maps[i].ID == id {
			return &w.Maps[i]
		}
	}
	return nil
}

// Foe returns the foe kind called id.
func (w *World) Foe(id string) (FoeDef, bool) {
	for _, f := range w.Foes {
		if f.ID == id {
			return f, true
		}
	}
	return FoeDef{}, false
}

// Size returns m's width and height in tiles.
func (m *MapDef) Size() (width, height int) {
	return m.width, m.height
}

// inside reports whether c is a tile of m.
func (w *World) inside(m *MapDef, c Cell) bool {
	width, height := m.Size()
	return c.X() >= 0 && c.Y() >= 0 && c.X() < width && c.Y() < height
}

// solidAt reports whether the tile at c, inside m, blocks movement: a tile on any of its tile layers is marked solid in the tileset.
func (w *World) solidAt(m *MapDef, c Cell) bool {
	return m.terrain.FlagsAt(c.X(), c.Y())&tilemap.TileSolid != 0
}
