package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"io"
	"io/fs"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// dataFS holds the game's data files, which a designer edits without touching the code.
//
//go:embed data/*.yaml
var dataFS embed.FS

// sceneFS holds the farm scene and the tileset it names, by their paths from the project root.
//
//go:embed scenes tilesets
var sceneFS embed.FS

// The data files under data/.
const (
	calendarFile  = "data/calendar.yaml"
	cropsFile     = "data/crops.yaml"
	itemsFile     = "data/items.yaml"
	recipesFile   = "data/recipes.yaml"
	schedulesFile = "data/schedules.yaml"
)

// dataVersion is the version of every data file this game defines (all but items.yaml, which is the inventory package's format).
const dataVersion = 1

// Items of items.yaml the game itself knows about.
const (
	itemHoe          = "hoe"
	itemWateringCan  = "watering-can"
	itemSickle       = "sickle"
	statPrice        = "price"
	statSell         = "sell"
	statCanCapacity  = "capacity"
	tagTool          = "tool"
	minutesPerDay    = 24 * 60
	timeOfDayPattern = "HH:MM"
)

// Cell is a tile's column and row on the farm map, written [column, row].
type Cell [2]int

// X returns the cell's column.
func (c Cell) X() int { return c[0] }

// Y returns the cell's row.
func (c Cell) Y() int { return c[1] }

// TimeOfDay is a time on the in-game clock in minutes after midnight, written "HH:MM".
type TimeOfDay int

// String returns t as "HH:MM".
func (t TimeOfDay) String() string { return fmt.Sprintf("%02d:%02d", int(t)/60, int(t)%60) }

// UnmarshalYAML reads "HH:MM" with HH in [0, 23] and MM in [0, 59].
func (t *TimeOfDay) UnmarshalYAML(n *yaml.Node) error {
	var s string
	if err := n.Decode(&s); err != nil {
		return err
	}
	digit := func(i int) int { return int(s[i]) - '0' }
	valid := len(s) == len(timeOfDayPattern) && s[2] == ':'
	for _, i := range []int{0, 1, 3, 4} {
		valid = valid && s[i] >= '0' && s[i] <= '9'
	}
	if !valid || digit(0)*10+digit(1) > 23 || digit(3)*10+digit(4) > 59 {
		return fmt.Errorf("line %d: time %q is not %s", n.Line, s, timeOfDayPattern)
	}
	h, m := digit(0)*10+digit(1), digit(3)*10+digit(4)
	*t = TimeOfDay(h*60 + m)
	return nil
}

// MarshalYAML writes t as a quoted "HH:MM".
func (t TimeOfDay) MarshalYAML() (any, error) {
	return &yaml.Node{Kind: yaml.ScalarNode, Style: yaml.DoubleQuotedStyle, Value: t.String()}, nil
}

// Calendar is data/calendar.yaml: how fast the in-game clock runs, when the player wakes and when they pass out, and the seasons.
type Calendar struct {
	// Version is the schema version; it must be 1.
	Version int `yaml:"version"`
	// SecondsPerHour is how many real seconds one in-game hour lasts.
	SecondsPerHour int `yaml:"secondsPerHour"`
	// WakeHour is the hour every day starts at, after sleeping.
	WakeHour int `yaml:"wakeHour"`
	// PassOutHour is the hour, after midnight when it is earlier than WakeHour, at which a player still up collapses and the day ends.
	PassOutHour int `yaml:"passOutHour"`
	// DaysPerSeason is how many days each season lasts.
	DaysPerSeason int `yaml:"daysPerSeason"`
	// Seasons are the seasons in order; the last is followed by the first.
	Seasons []SeasonDef `yaml:"seasons"`
}

// SeasonDef is one season of the calendar.
type SeasonDef struct {
	// ID is what crops.yaml names the season by.
	ID string `yaml:"id"`
	// Name is what the HUD shows.
	Name string `yaml:"name"`
}

// dayLength is the real time one in-game day of 24 hours lasts.
func (c *Calendar) dayLength() time.Duration {
	return time.Duration(c.SecondsPerHour) * 24 * time.Second
}

// awakeMinutes is how many in-game minutes the player can stay up after waking before passing out.
func (c *Calendar) awakeMinutes() int { return (c.PassOutHour - c.WakeHour + 24) % 24 * 60 }

// season returns the index of the season with id, or -1.
func (c *Calendar) season(id string) int {
	return slices.IndexFunc(c.Seasons, func(s SeasonDef) bool { return s.ID == id })
}

func (c *Calendar) validate() error {
	if c.Version != dataVersion {
		return fmt.Errorf("unsupported version %d, want %d", c.Version, dataVersion)
	}
	if c.SecondsPerHour < 1 {
		return errors.New("secondsPerHour must be at least 1")
	}
	if c.WakeHour < 0 || c.WakeHour > 23 || c.PassOutHour < 0 || c.PassOutHour > 23 {
		return errors.New("wakeHour and passOutHour must be in [0, 23]")
	}
	if c.PassOutHour == c.WakeHour {
		return errors.New("passOutHour must differ from wakeHour")
	}
	if c.DaysPerSeason < 1 {
		return errors.New("daysPerSeason must be at least 1")
	}
	if len(c.Seasons) == 0 {
		return errors.New("needs a season")
	}
	for i, s := range c.Seasons {
		if s.ID == "" || s.Name == "" {
			return fmt.Errorf("season %d needs an id and a name", i)
		}
		if c.season(s.ID) != i {
			return fmt.Errorf("season %q is listed twice", s.ID)
		}
	}
	return nil
}

// CropsFile is data/crops.yaml.
type CropsFile struct {
	// Version is the schema version; it must be 1.
	Version int `yaml:"version"`
	// Crops are the crops the player can plant.
	Crops []CropDef `yaml:"crops"`
}

// CropDef is one crop: the seed that plants it, what it yields, how it grows and the seasons it grows in.
type CropDef struct {
	// ID names the crop in saves.
	ID string `yaml:"id"`
	// Name is what messages call it.
	Name string `yaml:"name"`
	// Seed is the item of items.yaml that plants it.
	Seed string `yaml:"seed"`
	// Produce is the item of items.yaml a harvest yields.
	Produce string `yaml:"produce"`
	// Stages is how many growth stages it has, the first the planted seed and the last ripe; at least 2.
	Stages int `yaml:"stages"`
	// DaysPerStage is how many watered days it takes to reach the next stage.
	DaysPerStage int `yaml:"daysPerStage"`
	// Seasons are the IDs of the seasons of calendar.yaml it grows in; a crop still in the ground when a season it does not grow in starts withers.
	Seasons []string `yaml:"seasons,flow"`
}

// kind returns the crop's growth rules for the farming package.
func (c *CropDef) kind() farming.CropKind {
	return farming.CropKind{ID: c.ID, Stages: c.Stages, DaysPerStage: c.DaysPerStage}
}

// growsIn reports whether the crop grows in the season with id.
func (c *CropDef) growsIn(season string) bool { return slices.Contains(c.Seasons, season) }

// RecipesFile is data/recipes.yaml: what the workbench makes.
type RecipesFile struct {
	// Version is the schema version; it must be 1.
	Version int `yaml:"version"`
	// Recipes are made at the workbench, in this order.
	Recipes []RecipeDef `yaml:"recipes"`
}

// RecipeDef is one recipe: what it takes from the bag and what it puts back.
type RecipeDef struct {
	// ID names the recipe.
	ID string `yaml:"id"`
	// Inputs are the items it uses up.
	Inputs []Ingredient `yaml:"inputs,flow"`
	// Outputs are the items it makes.
	Outputs []Ingredient `yaml:"outputs,flow"`
}

// Ingredient is a count of one item.
type Ingredient struct {
	// Item is the item's ID in items.yaml.
	Item string `yaml:"item"`
	// Count is how many; at least 1.
	Count int `yaml:"count"`
}

// recipe returns r as the inventory package's recipe.
func (r *RecipeDef) recipe() inventory.Recipe {
	stacks := func(in []Ingredient) []inventory.Stack {
		out := make([]inventory.Stack, len(in))
		for i, it := range in {
			out[i] = inventory.Stack{Item: it.Item, Count: it.Count}
		}
		return out
	}
	return inventory.Recipe{ID: r.ID, Inputs: stacks(r.Inputs), Outputs: stacks(r.Outputs)}
}

// SchedulesFile is data/schedules.yaml: the people of the valley, where they are through the day, what they sell and what they like as gifts.
type SchedulesFile struct {
	// Version is the schema version; it must be 1.
	Version int `yaml:"version"`
	// People are the villagers.
	People []PersonDef `yaml:"people"`
}

// PersonDef is one villager.
type PersonDef struct {
	// ID names the villager in saves.
	ID string `yaml:"id"`
	// Name is what messages call them.
	Name string `yaml:"name"`
	// Shop, when set, makes them keep the shop behind the counter.
	Shop *ShopDef `yaml:"shop,omitempty"`
	// Gifts, when set, lets the player give them items once a day.
	Gifts *GiftsDef `yaml:"gifts,omitempty"`
	// Schedule is where they go through the day, in order of time: from each stop's time they walk to its cell and stay there until the next stop's. Before the first stop of a day they stay at the last stop of the day before.
	Schedule []Stop `yaml:"schedule"`
}

// ShopDef is a shop's opening hours and goods.
type ShopDef struct {
	// Opens and Closes are the opening hours: the shop is open from Opens until just before Closes.
	Opens  TimeOfDay `yaml:"opens"`
	Closes TimeOfDay `yaml:"closes"`
	// Sells are the items of items.yaml it sells, each at its price stat.
	Sells []string `yaml:"sells,flow"`
}

// open reports whether the shop is open at minute of the day.
func (s *ShopDef) open(minute int) bool {
	return minute >= int(s.Opens) && minute < int(s.Closes)
}

// GiftsDef is what a villager thinks of gifts.
type GiftsDef struct {
	// Loved items raise friendship the most.
	Loved []string `yaml:"loved,flow"`
	// Liked items raise it less; anything else that is not a tool raises it a little.
	Liked []string `yaml:"liked,omitempty,flow"`
}

// Stop is one entry of a schedule.
type Stop struct {
	// At is when they set off.
	At TimeOfDay `yaml:"at"`
	// Cell is where they go.
	Cell Cell `yaml:"cell,flow"`
}

// target returns where the schedule puts the villager at minute of the day: the cell of the last stop at or before it, or the day's last stop before the first.
func (p *PersonDef) target(minute int) Cell {
	at := p.Schedule[len(p.Schedule)-1].Cell
	for _, s := range p.Schedule {
		if int(s.At) > minute {
			break
		}
		at = s.Cell
	}
	return at
}

// FarmMap is the farm and town square read from the main scene (scenes/farm.scene.yaml): where the player wakes, the rule tile rows and the tilemap the renderer draws.
type FarmMap struct {
	// Start is where the player wakes every morning.
	Start Cell
	// Rows are the map's rule tiles from the top, all the same length.
	Rows []string
	// terrain is the scene's tilemap with its tileset, drawn by draw.go.
	terrain *tilemap.Tilemap
}

// The tiles of the farm map.
const (
	tileGrass   = '.'
	tilePath    = '='
	tileSoil    = ','
	tileFloor   = '_'
	tileFence   = '#'
	tileWall    = 'H'
	tileWater   = '~'
	tileTree    = 'T'
	tileBed     = 'B'
	tileBin     = 'S'
	tileBench   = 'W'
	tileCounter = 'C'
)

// fixtures are the tiles that must appear exactly once on the map.
var fixtures = []byte{tileBed, tileBin, tileBench, tileCounter}

// width returns the map's width in tiles.
func (m *FarmMap) width() int { return len(m.Rows[0]) }

// height returns the map's height in tiles.
func (m *FarmMap) height() int { return len(m.Rows) }

// at returns the tile at c, a fence outside the map.
func (m *FarmMap) at(c Cell) byte {
	if c.Y() < 0 || c.Y() >= len(m.Rows) || c.X() < 0 || c.X() >= len(m.Rows[c.Y()]) {
		return tileFence
	}
	return m.Rows[c.Y()][c.X()]
}

// walkable reports whether a person can stand on c.
func (m *FarmMap) walkable(c Cell) bool {
	switch m.at(c) {
	case tileGrass, tilePath, tileSoil, tileFloor:
		return true
	}
	return false
}

func (m *FarmMap) validate() error {
	if len(m.Rows) == 0 || len(m.Rows[0]) == 0 {
		return errors.New("needs rows")
	}
	count := map[byte]int{}
	for y, row := range m.Rows {
		if len(row) != len(m.Rows[0]) {
			return fmt.Errorf("row %d is %d tiles wide, want %d", y, len(row), len(m.Rows[0]))
		}
		for x := 0; x < len(row); x++ {
			if !strings.ContainsRune(".=,_#H~TBSWC", rune(row[x])) {
				return fmt.Errorf("unknown tile %q at [%d, %d]", row[x], x, y)
			}
			count[row[x]]++
		}
	}
	for _, f := range fixtures {
		if count[f] != 1 {
			return fmt.Errorf("needs exactly one %q tile, has %d", f, count[f])
		}
	}
	if !m.walkable(m.Start) {
		return fmt.Errorf("start %v is not walkable", m.Start)
	}
	return nil
}

// farmScenePath returns the path of the main scene game.yaml autoloads.
func farmScenePath() (string, error) {
	if a := Project.Autoload; a != nil {
		for _, s := range a.Scenes {
			if s.Name == a.MainScene {
				return s.Path, nil
			}
		}
	}
	return "", errors.New("game.yaml: autoload names no main scene")
}

// farmFromScene reads the farm map from doc and the tileset it names in files, refusing broken scenes and naming the tile or object at fault.
func farmFromScene(doc *sceneformat.SceneDoc, files fs.FS) (*FarmMap, error) {
	if doc == nil {
		return nil, errors.New("farm: nil scene")
	}
	if doc.Inherits != "" {
		return nil, fmt.Errorf("farm: scene inherits %q, which this template does not support", doc.Inherits)
	}
	var layer *sceneformat.LayerDoc
	for i := range doc.Layers {
		if doc.Layers[i].Tilemap == nil {
			continue
		}
		if layer != nil {
			return nil, fmt.Errorf("farm: layers %q and %q both have a tilemap, want one", layer.Name, doc.Layers[i].Name)
		}
		layer = &doc.Layers[i]
	}
	if layer == nil {
		return nil, errors.New("farm: no layer has a tilemap")
	}
	tm := layer.Tilemap
	if tm.Ref != "" || tm.Source != "" || tm.TilesetFile == "" {
		return nil, fmt.Errorf("farm: layer %q: the tilemap must be a grid of tile layers in the scene with a tilesetFile", layer.Name)
	}
	if tm.OffsetX != 0 || tm.OffsetY != 0 {
		return nil, fmt.Errorf("farm: layer %q: the tilemap is offset by (%g, %g), want it at the scene's origin", layer.Name, tm.OffsetX, tm.OffsetY)
	}
	if tm.TileWidth != tileSize || tm.TileHeight != tileSize {
		return nil, fmt.Errorf("farm: layer %q: tiles are %d by %d points, want %d by %d", layer.Name, tm.TileWidth, tm.TileHeight, tileSize, tileSize)
	}
	if tm.Width <= 0 || tm.Height <= 0 {
		return nil, fmt.Errorf("farm: size %d by %d must be positive", tm.Width, tm.Height)
	}
	set, err := tilemap.LoadTilesetFS(files, tm.TilesetFile)
	if err != nil {
		return nil, fmt.Errorf("farm: %s: %w", tm.TilesetFile, err)
	}
	size := float32(tm.TileWidth)
	terrain := tilemap.New(tm.Width, tm.Height, size, size)
	if _, err := terrain.AddTilesetDoc(set, 1, tilemap.TilesetAssets{Image: func(path string) (core.ImageSource, error) { return loadImage(files, path) }}); err != nil {
		return nil, fmt.Errorf("farm: %s: %w", tm.TilesetFile, err)
	}
	tiles := make(map[int]*tilemap.TileDoc, len(set.Tiles))
	for i := range set.Tiles {
		tiles[set.Tiles[i].ID] = &set.Tiles[i]
	}

	grid := make([][]byte, tm.Height)
	for r := range grid {
		grid[r] = bytes.Repeat([]byte{tileGrass}, tm.Width)
	}
	for _, tl := range tm.TileLayers {
		cells, err := tl.Cells()
		if err != nil {
			return nil, fmt.Errorf("farm: %w", err)
		}
		if len(cells) != tm.Width*tm.Height {
			return nil, fmt.Errorf("farm: tile layer %q has %d tiles, want %d by %d", tl.Name, len(cells), tm.Width, tm.Height)
		}
		for i, gid := range cells {
			if gid&tilemap.TileIDMask == 0 {
				continue
			}
			id := int(gid&tilemap.TileIDMask) - 1
			if id >= set.Count() {
				return nil, fmt.Errorf("farm: tile layer %q places tile %d in column %d, row %d, which %s does not have", tl.Name, id, i%tm.Width, i/tm.Width, tm.TilesetFile)
			}
			t := tiles[id]
			g := byte(tileGrass)
			if t != nil {
				switch {
				case t.Properties["tillable"] == true:
					g = tileSoil
				case t.Properties["water"] == true:
					g = tileWater
				case t.Name == "path":
					g = tilePath
				case t.Name == "floor":
					g = tileFloor
				case t.Name == "wall":
					g = tileWall
				case t.Name == "tree":
					g = tileTree
				case t.Name == "bed" || t.Name == "bin" || t.Name == "workbench" || t.Name == "counter":
					// Fixtures are placed by their actor objects below so dragging them in the editor moves them.
					g = tileFence
				case t.Solid:
					g = tileFence
				}
			}
			grid[i/tm.Width][i%tm.Width] = g
		}
		layerCopy := tilemap.NewTileLayer(tl.Name, tm.Width, tm.Height, cells)
		layerCopy.Visible = tl.IsVisible()
		layerCopy.Opacity = tl.EffectiveOpacity()
		terrain.Layers = append(terrain.Layers, layerCopy)
	}

	var (
		starts   int
		startAt  Cell
		fixCells = map[Cell]bool{}
	)
	for _, dl := range doc.Layers {
		for _, o := range dl.Objects {
			if o.Scene != "" {
				return nil, fmt.Errorf("farm: object %q instances %q, which this template does not support", o.ID, o.Scene)
			}
			if len(o.Children) > 0 {
				return nil, fmt.Errorf("farm: object %q has children, which this template does not read", o.ID)
			}
			c := Cell{int(math.Floor(float64(o.X / size))), int(math.Floor(float64(o.Y / size)))}
			if c.X() < 0 || c.Y() < 0 || c.X() >= tm.Width || c.Y() >= tm.Height {
				return nil, fmt.Errorf("farm: object %q at (%g, %g) is outside the %d by %d map", o.ID, o.X, o.Y, tm.Width, tm.Height)
			}
			kind, _ := o.Properties["kind"].(string)
			switch kind {
			case "start":
				starts++
				startAt = c
			case "bed":
				if fixCells[c] {
					return nil, fmt.Errorf("farm: object %q shares %v with another fixture", o.ID, c)
				}
				fixCells[c] = true
				grid[c.Y()][c.X()] = tileBed
			case "bin":
				if fixCells[c] {
					return nil, fmt.Errorf("farm: object %q shares %v with another fixture", o.ID, c)
				}
				fixCells[c] = true
				grid[c.Y()][c.X()] = tileBin
			case "workbench":
				if fixCells[c] {
					return nil, fmt.Errorf("farm: object %q shares %v with another fixture", o.ID, c)
				}
				fixCells[c] = true
				grid[c.Y()][c.X()] = tileBench
			case "counter":
				if fixCells[c] {
					return nil, fmt.Errorf("farm: object %q shares %v with another fixture", o.ID, c)
				}
				fixCells[c] = true
				grid[c.Y()][c.X()] = tileCounter
			default:
				return nil, fmt.Errorf("farm: object %q: kind %q is not start, bed, bin, workbench or counter", o.ID, kind)
			}
		}
	}
	if starts != 1 {
		return nil, fmt.Errorf("farm: %d start objects, want 1", starts)
	}
	rows := make([]string, tm.Height)
	for r, line := range grid {
		rows[r] = string(line)
	}
	m := &FarmMap{Start: startAt, Rows: rows, terrain: terrain}
	if err := m.validate(); err != nil {
		return nil, err
	}
	return m, nil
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

// find returns the cell of the only tile t on the map.
func (m *FarmMap) find(t byte) Cell {
	for y, row := range m.Rows {
		if x := strings.IndexByte(row, t); x >= 0 {
			return Cell{x, y}
		}
	}
	return Cell{-1, -1}
}

// content is everything the data files define, read once when the game starts and never changed.
type content struct {
	calendar *Calendar
	crops    []CropDef
	items    *inventory.Catalog
	recipes  []RecipeDef
	people   []PersonDef
	farm     *FarmMap
}

// crop returns the crop with id.
func (c *content) crop(id string) *CropDef {
	for i := range c.crops {
		if c.crops[i].ID == id {
			return &c.crops[i]
		}
	}
	return nil
}

// cropFromSeed returns the crop seed plants.
func (c *content) cropFromSeed(seed string) *CropDef {
	for i := range c.crops {
		if c.crops[i].Seed == seed {
			return &c.crops[i]
		}
	}
	return nil
}

// itemName returns the display name of item.
func (c *content) itemName(item string) string {
	if def, ok := c.items.Item(item); ok && def.Name != "" {
		return def.Name
	}
	return item
}

// stat returns item's stat name, 0 when it has none.
func (c *content) stat(item, name string) int {
	def, _ := c.items.Item(item)
	return int(def.Stats[name])
}

// canCapacity is how much water the watering can holds.
func (c *content) canCapacity() int { return c.stat(itemWateringCan, statCanCapacity) }

// loadContent reads and checks every data file and checks that they agree with each other and the map.
func loadContent() (*content, error) {
	c := &content{}
	read := func(name string, parse func([]byte) error) error {
		data, err := dataFS.ReadFile(name)
		if err == nil {
			err = parse(data)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	var crops CropsFile
	var recipes RecipesFile
	var people SchedulesFile
	loadFarm := func() error {
		path, err := farmScenePath()
		if err != nil {
			return err
		}
		src, err := fs.ReadFile(sceneFS, path)
		if err != nil {
			return err
		}
		doc, err := sceneformat.ParseWith(src, sceneformat.ParseOptions{File: path})
		if err != nil {
			return err
		}
		m, err := farmFromScene(doc, sceneFS)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		c.farm = m
		return nil
	}
	if err := errors.Join(
		read(calendarFile, func(b []byte) (err error) { c.calendar, err = parseCalendar(b); return }),
		read(cropsFile, func(b []byte) error { return decodeData(b, &crops) }),
		read(itemsFile, func(b []byte) (err error) { c.items, err = inventory.Parse(b); return }),
		read(recipesFile, func(b []byte) error { return decodeData(b, &recipes) }),
		read(schedulesFile, func(b []byte) error { return decodeData(b, &people) }),
		loadFarm(),
	); err != nil {
		return nil, err
	}
	c.crops, c.recipes, c.people = crops.Crops, recipes.Recipes, people.People
	if err := errors.Join(
		wrap(cropsFile, c.checkCrops(crops.Version)),
		wrap(recipesFile, c.checkRecipes(recipes.Version)),
		wrap(schedulesFile, c.checkPeople(people.Version)),
		wrap(itemsFile, c.checkItems()),
	); err != nil {
		return nil, err
	}
	return c, nil
}

// wrap prefixes a non-nil err with the file it is about.
func wrap(file string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", file, err)
}

func (c *content) needItem(item, what string) error {
	if !c.items.Has(item) {
		return fmt.Errorf("%s %q is not in %s", what, item, itemsFile)
	}
	return nil
}

func (c *content) checkItems() error {
	for _, tool := range []string{itemHoe, itemWateringCan, itemSickle} {
		if err := c.needItem(tool, "tool"); err != nil {
			return err
		}
	}
	if c.canCapacity() < 1 {
		return fmt.Errorf("%s needs a %s stat of at least 1", itemWateringCan, statCanCapacity)
	}
	return nil
}

func (c *content) checkCrops(version int) error {
	if version != dataVersion {
		return fmt.Errorf("unsupported version %d, want %d", version, dataVersion)
	}
	if len(c.crops) == 0 {
		return errors.New("needs a crop")
	}
	for i := range c.crops {
		cr := &c.crops[i]
		if cr.Name == "" || cr.Stages < 2 || cr.kind().Validate() != nil {
			return fmt.Errorf("crop %q needs a name, at least 2 stages and at least 1 day per stage", cr.ID)
		}
		if c.crop(cr.ID) != cr || c.cropFromSeed(cr.Seed) != cr {
			return fmt.Errorf("crop %q repeats an id or a seed", cr.ID)
		}
		if err := errors.Join(c.needItem(cr.Seed, "seed"), c.needItem(cr.Produce, "produce")); err != nil {
			return fmt.Errorf("crop %q: %w", cr.ID, err)
		}
		if c.stat(cr.Produce, statSell) < 1 {
			return fmt.Errorf("crop %q: produce %q needs a %s stat", cr.ID, cr.Produce, statSell)
		}
		if len(cr.Seasons) == 0 {
			return fmt.Errorf("crop %q needs a season", cr.ID)
		}
		for _, s := range cr.Seasons {
			if c.calendar.season(s) < 0 {
				return fmt.Errorf("crop %q: season %q is not in %s", cr.ID, s, calendarFile)
			}
		}
	}
	return nil
}

func (c *content) checkRecipes(version int) error {
	if version != dataVersion {
		return fmt.Errorf("unsupported version %d, want %d", version, dataVersion)
	}
	for i, r := range c.recipes {
		if r.ID == "" || len(r.Inputs) == 0 || len(r.Outputs) == 0 {
			return fmt.Errorf("recipe %d needs an id, inputs and outputs", i)
		}
		if slices.IndexFunc(c.recipes, func(o RecipeDef) bool { return o.ID == r.ID }) != i {
			return fmt.Errorf("recipe %q is listed twice", r.ID)
		}
		for _, in := range slices.Concat(r.Inputs, r.Outputs) {
			if err := c.needItem(in.Item, "ingredient"); err != nil {
				return fmt.Errorf("recipe %q: %w", r.ID, err)
			}
			if in.Count < 1 {
				return fmt.Errorf("recipe %q: %s needs a count of at least 1", r.ID, in.Item)
			}
		}
	}
	return nil
}

func (c *content) checkPeople(version int) error {
	if version != dataVersion {
		return fmt.Errorf("unsupported version %d, want %d", version, dataVersion)
	}
	shops := 0
	for i, p := range c.people {
		if p.ID == "" || p.Name == "" {
			return fmt.Errorf("person %d needs an id and a name", i)
		}
		if slices.IndexFunc(c.people, func(o PersonDef) bool { return o.ID == p.ID }) != i {
			return fmt.Errorf("person %q is listed twice", p.ID)
		}
		if len(p.Schedule) == 0 {
			return fmt.Errorf("%s needs a schedule", p.ID)
		}
		for j, s := range p.Schedule {
			if j > 0 && s.At <= p.Schedule[j-1].At {
				return fmt.Errorf("%s: schedule stop %s is not after %s", p.ID, s.At, p.Schedule[j-1].At)
			}
			if !c.farm.walkable(s.Cell) {
				return fmt.Errorf("%s: schedule stop %s at %v is not walkable on the farm map", p.ID, s.At, s.Cell)
			}
		}
		if s := p.Shop; s != nil {
			shops++
			if s.Closes <= s.Opens || len(s.Sells) == 0 {
				return fmt.Errorf("%s: the shop needs closes after opens and something to sell", p.ID)
			}
			for _, item := range s.Sells {
				if err := c.needItem(item, "shop item"); err != nil {
					return fmt.Errorf("%s: %w", p.ID, err)
				}
				if c.stat(item, statPrice) < 1 {
					return fmt.Errorf("%s: shop item %q needs a %s stat", p.ID, item, statPrice)
				}
			}
		}
		if g := p.Gifts; g != nil {
			for _, item := range slices.Concat(g.Loved, g.Liked) {
				if err := c.needItem(item, "gift"); err != nil {
					return fmt.Errorf("%s: %w", p.ID, err)
				}
			}
		}
	}
	if shops > 1 {
		return errors.New("only one person may keep the shop")
	}
	return nil
}

// decodeData decodes one YAML document into v, refusing unknown fields and a second document.
func decodeData(data []byte, v any) error {
	if len(bytes.TrimSpace(data)) == 0 {
		return errors.New("empty document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return errors.New("unexpected second YAML document")
		}
		return err
	}
	return nil
}

// encodeData writes v as 2-space YAML with its fields in the order of its type, the form decodeData reads back unchanged.
func encodeData(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// parseCalendar decodes and checks data/calendar.yaml.
func parseCalendar(data []byte) (*Calendar, error) {
	var c Calendar
	if err := decodeData(data, &c); err != nil {
		return nil, err
	}
	if err := c.validate(); err != nil {
		return nil, err
	}
	return &c, nil
}
