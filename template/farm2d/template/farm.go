package main

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/farming"
	"github.com/nsgo-dev/nsgo-game/pkg/gametime"
	"github.com/nsgo-dev/nsgo-game/pkg/inventory"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
)

// Tuning of the game's pace and its new game.
const (
	bagSize    = 8
	startCoins = 100
	// stepTime is how long the player takes to walk one tile; villagerStep is a villager's.
	stepTime     = 160 * time.Millisecond
	villagerStep = 260 * time.Millisecond
	// turnTime is how long a direction must be held after turning to face it before the player walks.
	turnTime    = 90 * time.Millisecond
	messageTime = 2500 * time.Millisecond
)

// Friendship a gift adds.
const (
	giftLoved = 80
	giftLiked = 45
	giftOther = 20
)

// startItems is what a new game's bag holds, in hotbar order.
var startItems = []inventory.Stack{
	{Item: itemHoe, Count: 1},
	{Item: itemWateringCan, Count: 1},
	{Item: itemSickle, Count: 1},
	{Item: "turnip-seeds", Count: 6},
}

// dir is a direction of movement or facing.
type dir uint8

const (
	dirNone dir = iota
	dirUp
	dirDown
	dirLeft
	dirRight
)

// delta returns the change in column and row of one step in d.
func (d dir) delta() (dx, dy int) {
	switch d {
	case dirUp:
		return 0, -1
	case dirDown:
		return 0, 1
	case dirLeft:
		return -1, 0
	case dirRight:
		return 1, 0
	}
	return 0, 0
}

// step returns the cell one step from c in d.
func (c Cell) step(d dir) Cell {
	dx, dy := d.delta()
	return Cell{c.X() + dx, c.Y() + dy}
}

// dirTo returns the direction from c to the neighboring cell n, dirNone when n is not next to c.
func (c Cell) dirTo(n Cell) dir {
	for _, d := range []dir{dirUp, dirDown, dirLeft, dirRight} {
		if c.step(d) == n {
			return d
		}
	}
	return dirNone
}

// mode is what the game is doing, which decides what input does and what is drawn.
type mode uint8

const (
	// modeField lets the player walk the farm while the clock runs.
	modeField mode = iota
	// modeMenu shows a menu, the shop, the workbench or the day's earnings, with the clock stopped.
	modeMenu
)

// intent is what the player asked for during one fixed step, read from keyboard, gamepad and touch alike (input.go).
type intent struct {
	// dir is the direction held, dirNone for none.
	dir dir
	// turned reports that dir was pressed this step, for moving through menus one entry per press.
	turned bool
	// use, cancel, next and prev report that the button was pressed this step.
	use, cancel, next, prev bool
	// tap, when set, is the tile a tap or click on the stage landed on.
	tap *Cell
}

// plot is the state of one tile of soil that has been tilled.
type plot struct {
	// watered is set from watering until the night.
	watered bool
	// crop is what grows there, nil for bare tilled soil.
	crop *farming.Crop
	// dead is set when the crop withered at the end of a season it does not grow in.
	dead bool
}

// villager is a person walking the farm and the town on their schedule.
type villager struct {
	def      *PersonDef
	at, from Cell
	// walk is how much of a step is left, 0 standing.
	walk time.Duration
}

// Game is the whole game's state and rules, with no drawing or input devices, so tests drive it directly as well as through the app.
type Game struct {
	c     *content
	store *save.Store
	// saveBlocked keeps a save this build could not read from being replaced.
	saveBlocked bool

	clock gametime.Clock
	// season and day are the date the player woke on, which stays the date until they sleep, even past midnight.
	season, day int
	// awake is how many in-game minutes have passed since waking.
	awake int

	pos, from Cell
	facing    dir
	// walk is how much of the current step is left, 0 standing; turn is how long the player has held the direction they face, which they walk in once it reaches turnTime, so a tap turns on the spot.
	walk, turn time.Duration

	bag      *inventory.Container
	selected int
	coins    int
	water    int
	plots    map[Cell]*plot
	// shipped holds what is in the shipping bin, paid out at night.
	shipped    []inventory.Stack
	people     []*villager
	friendship map[string]int
	gifted     map[string]bool

	mode    mode
	menu    *menu
	message string
	// messageLeft is how long the message stays up.
	messageLeft time.Duration
	// rev changes whenever what the menus or hotbar show changes, for the UI to rebuild them.
	rev       uint64
	onCaption func(string)
}

// newGame returns a game on the first morning, or on the morning store's save was made.
func newGame(c *content, store *save.Store) *Game {
	g := &Game{c: c, store: store}
	g.reset()
	if store != nil {
		g.load()
	}
	return g
}

// reset starts a new farm: the first morning of the first season with the starting coins, tools and seeds.
func (g *Game) reset() {
	c := g.c
	g.clock = gametime.Clock{DayLength: c.calendar.dayLength(), DaysPerSeason: c.calendar.DaysPerSeason, Day: 1, Minute: c.calendar.WakeHour * 60}
	g.bag = must(inventory.NewContainer(c.items, bagSize))
	for _, s := range startItems {
		check(g.bag.AddAll(s.Item, s.Count))
	}
	g.selected, g.coins, g.water = 0, startCoins, c.canCapacity()
	g.plots = map[Cell]*plot{}
	g.friendship = map[string]int{}
	g.people = nil
	for i := range c.people {
		g.people = append(g.people, &villager{def: &c.people[i]})
	}
	g.wake()
}

// wake starts the day the clock is on, which the caller has set to the wake hour: the player gets up beside the bed, the villagers are where their schedules have them, and the date is the clock's. It never moves the clock itself, because gametime.Clock.SkipTo moves to the next day when the clock is already at the hour, which with a wakeHour of 0 would skip a day on a new game or a load.
func (g *Game) wake() {
	cal := g.c.calendar
	g.season, g.day, g.awake = g.clock.Season%len(cal.Seasons), g.clock.Day, 0
	g.pos, g.from, g.facing, g.walk, g.turn = g.c.farm.Start, g.c.farm.Start, dirDown, 0, turnTime
	g.shipped, g.gifted = nil, map[string]bool{}
	for _, v := range g.people {
		v.at = v.def.target(g.clock.Minute)
		v.from, v.walk = v.at, 0
	}
	g.mode, g.menu = modeField, nil
	g.rev++
}

// seasonDef returns the season the player woke in.
func (g *Game) seasonDef() SeasonDef { return g.c.calendar.Seasons[g.season] }

// update moves the game on by one fixed step dt with what the player asked for.
func (g *Game) update(dt time.Duration, in intent) {
	if g.messageLeft > 0 {
		g.messageLeft -= dt
		if g.messageLeft <= 0 {
			g.message = ""
		}
	}
	switch g.mode {
	case modeField:
		g.updateField(dt, in)
	case modeMenu:
		g.updateMenu(in)
	}
}

// updateField runs the clock, walks the villagers and the player, and uses the held item.
func (g *Game) updateField(dt time.Duration, in intent) {
	if g.advanceClock(dt) {
		return
	}
	for _, v := range g.people {
		g.updateVillager(v, dt)
	}
	switch {
	case in.next:
		g.cycle(1)
	case in.prev:
		g.cycle(-1)
	}
	if g.walk > 0 {
		g.walk -= dt
		if g.walk > 0 {
			return
		}
		g.walk = 0
	}
	switch {
	case in.tap != nil:
		if d := g.pos.dirTo(*in.tap); d != dirNone {
			g.facing = d
			g.use()
		}
	case in.use:
		g.use()
	case in.dir == dirNone:
		g.turn = turnTime
	case in.dir != g.facing:
		g.facing, g.turn = in.dir, 0
	default:
		if g.turn < turnTime {
			g.turn += dt
			return
		}
		next := g.pos.step(in.dir)
		if g.walkable(next) {
			g.from, g.pos, g.walk = g.pos, next, stepTime
		}
	}
}

// advanceClock moves the clock on by dt and ends the day when the player has stayed up until the pass-out hour, reporting whether it did.
func (g *Game) advanceClock(dt time.Duration) bool {
	before := g.minutes()
	g.clock.Step(dt)
	g.awake += g.minutes() - before
	if g.awake >= g.c.calendar.awakeMinutes() {
		g.endDay(true)
		return true
	}
	return false
}

// minutes returns the in-game minutes since the clock started.
func (g *Game) minutes() int {
	return ((g.clock.Season*g.clock.DaysPerSeason)+g.clock.Day-1)*minutesPerDay + g.clock.Minute
}

// walkable reports whether the player can step onto c: a walkable tile no villager stands on or walks to.
func (g *Game) walkable(c Cell) bool {
	return g.c.farm.walkable(c) && g.villagerAt(c) == nil
}

// villagerAt returns the villager standing on or walking onto c.
func (g *Game) villagerAt(c Cell) *villager {
	for _, v := range g.people {
		if v.at == c {
			return v
		}
	}
	return nil
}

// facingCell returns the tile in front of the player.
func (g *Game) facingCell() Cell { return g.pos.step(g.facing) }

// held returns the stack in the selected hotbar slot.
func (g *Game) held() inventory.Stack { return g.bag.Slot(g.selected) }

// selectSlot selects hotbar slot i.
func (g *Game) selectSlot(i int) {
	if i >= 0 && i < g.bag.Len() && i != g.selected {
		g.selected = i
		g.rev++
	}
}

// cycle selects the next (step 1) or previous (step -1) slot that holds something.
func (g *Game) cycle(step int) {
	n := g.bag.Len()
	for i := 1; i <= n; i++ {
		j := ((g.selected+step*i)%n + n) % n
		if !g.bag.Slot(j).Empty() {
			g.selectSlot(j)
			return
		}
	}
}

// use acts on the tile the player faces: it uses the bed, the shipping bin, the workbench, the shop counter or a villager there, or else the held item on the tile.
func (g *Game) use() {
	at := g.facingCell()
	if v := g.villagerAt(at); v != nil {
		g.meet(v)
		return
	}
	switch g.c.farm.at(at) {
	case tileBed:
		g.endDay(false)
		return
	case tileBin:
		g.ship()
		return
	case tileBench:
		g.openWorkbench()
		return
	case tileCounter:
		g.openShop()
		return
	}
	held := g.held()
	switch {
	case held.Item == itemHoe:
		g.till(at)
	case held.Item == itemWateringCan:
		g.waterAt(at)
	case held.Item == itemSickle:
		g.harvest(at)
	case g.c.cropFromSeed(held.Item) != nil:
		g.plant(at, g.c.cropFromSeed(held.Item))
	}
}

// till breaks the soil at c.
func (g *Game) till(c Cell) {
	if g.c.farm.at(c) != tileSoil {
		g.say("The hoe only breaks the soil of the field.")
		return
	}
	if g.plots[c] == nil {
		g.plots[c] = &plot{}
	}
}

// waterAt waters the tilled soil at c, or fills the can from the pond.
func (g *Game) waterAt(c Cell) {
	if g.c.farm.at(c) == tileWater {
		g.water = g.c.canCapacity()
		g.say("The watering can is full.")
		return
	}
	p := g.plots[c]
	if p == nil {
		return
	}
	if g.water == 0 {
		g.say("The watering can is empty. Fill it at the pond.")
		return
	}
	if !p.watered {
		p.watered = true
		g.water--
	}
}

// plant sows one of the held seeds of crop in the tilled, empty soil at c.
func (g *Game) plant(c Cell, crop *CropDef) {
	p := g.plots[c]
	if p == nil || p.crop != nil || p.dead {
		return
	}
	if season := g.seasonDef(); !crop.growsIn(season.ID) {
		g.say(fmt.Sprintf("%s does not grow in %s.", crop.Name, season.Name))
		return
	}
	check(g.bag.Remove(crop.Seed, 1))
	p.crop = &farming.Crop{Kind: crop.ID}
	g.rev++
}

// harvest cuts the ripe crop at c into the bag, or clears a withered one.
func (g *Game) harvest(c Cell) {
	p := g.plots[c]
	if p == nil {
		return
	}
	if p.dead {
		p.dead = false
		return
	}
	if p.crop == nil {
		return
	}
	crop := g.c.crop(p.crop.Kind)
	if !ripe(p.crop, crop) {
		g.say(fmt.Sprintf("The %s is not ripe yet.", strings.ToLower(crop.Name)))
		return
	}
	if err := g.bag.AddAll(crop.Produce, 1); err != nil {
		g.say("The bag is full.")
		return
	}
	p.crop = nil
	g.rev++
}

// ripe reports whether c has reached the last stage of def.
func ripe(c *farming.Crop, def *CropDef) bool { return c.Stage >= def.Stages-1 }

// ship puts the held stack into the shipping bin, when it is something that sells.
func (g *Game) ship() {
	held := g.held()
	if held.Empty() || g.c.stat(held.Item, statSell) < 1 {
		g.say("Hold something to sell, then put it in the shipping bin.")
		return
	}
	check(g.bag.Remove(held.Item, held.Count))
	if i := slices.IndexFunc(g.shipped, func(s inventory.Stack) bool { return s.Item == held.Item }); i >= 0 {
		g.shipped[i].Count += held.Count
	} else {
		g.shipped = append(g.shipped, held)
	}
	g.say(fmt.Sprintf("Shipped %d %s. It is paid out tonight.", held.Count, g.c.itemName(held.Item)))
	g.rev++
}

// endDay ends the day, by sleeping or, with passedOut, by staying up until the pass-out hour: it pays out the shipping bin, grows the watered crops, withers those out of season, saves the farm at the next morning and shows the day's earnings.
func (g *Game) endDay(passedOut bool) {
	var lines []string
	total := 0
	for _, s := range g.shipped {
		earned := s.Count * g.c.stat(s.Item, statSell)
		total += earned
		lines = append(lines, fmt.Sprintf("%d × %s: %dg", s.Count, g.c.itemName(s.Item), earned))
	}
	g.coins += total
	for _, p := range g.plots {
		if p.crop != nil && p.watered {
			if _, err := p.crop.WateredDay(g.c.crop(p.crop.Kind).kind()); err != nil {
				panic(err)
			}
		}
		p.watered = false
	}
	season := g.season
	g.clock.SkipTo(g.c.calendar.WakeHour)
	g.wake()
	if g.season != season {
		for _, p := range g.plots {
			if p.crop != nil && !g.c.crop(p.crop.Kind).growsIn(g.seasonDef().ID) {
				p.crop, p.dead = nil, true
			}
		}
	}
	if len(lines) == 0 {
		lines = append(lines, "Nothing was shipped.")
	}
	lines = append(lines, fmt.Sprintf("Total: %dg", total))
	if passedOut {
		lines = append([]string{"You stayed up too late and collapsed. You wake up in bed."}, lines...)
	}
	if err := g.saveDay(); err != nil {
		lines = append(lines, "The farm could not be saved: "+err.Error())
	}
	g.showMenu(&menu{
		kind:  menuEarnings,
		title: "Earnings",
		lines: lines,
		items: []menuItem{{id: "continue", label: fmt.Sprintf("Start %s", g.dateLabel())}},
	})
}

// dateLabel returns the date the player woke on, such as "Spring 3".
func (g *Game) dateLabel() string { return fmt.Sprintf("%s %d", g.seasonDef().Name, g.day) }

// say shows a message for a while.
func (g *Game) say(msg string) {
	g.message, g.messageLeft = msg, messageTime
	if msg != "" && g.onCaption != nil {
		g.onCaption(msg)
	}
}

// must returns v, panicking on err: the data files are embedded and checked by the tests, so it only fails after an invalid edit.
func must[T any](v T, err error) T {
	check(err)
	return v
}

// check panics on err.
func check(err error) {
	if err != nil {
		panic(err)
	}
}
