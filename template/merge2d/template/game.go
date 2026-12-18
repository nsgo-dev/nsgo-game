package main

import (
	"cmp"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/mergegame"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// The actions game.yaml binds to keys and controller buttons.
const (
	actionLeft     = "left"
	actionRight    = "right"
	actionUp       = "up"
	actionDown     = "down"
	actionConfirm  = "confirm"
	actionGrab     = "grab"
	actionBack     = "back"
	actionSell     = "sell"
	actionUndo     = "undo"
	actionDeliver  = "deliver"
	actionHold     = "hold"
	actionPause    = "pause"
	actionSettings = "settings"
	captionTime    = 2 * time.Second
	// axisMoveX and axisMoveY are the left stick, which game.yaml gives a dead zone of half its travel so a push reads as one direction.
	axisMoveX = "moveX"
	axisMoveY = "moveY"
)

const (
	// stepRate is the game loop's fixed rate in steps per second.
	stepRate = 60
	// dragSlop is how far a finger or the mouse moves, in points, before a press on an item becomes a drag rather than a tap.
	dragSlop = 8
	// popTime is how long a cell that changed, by a merge, a drop or an undo, swells for.
	popTime = 250 * time.Millisecond
	// noticeTime is how long a notice about a refused action shows.
	noticeTime = 3 * time.Second
)

// hudState is what the native controls show, updated when it changes.
type hudState struct {
	Level, XP, LevelXP, NextXP int
	Energy, MaxEnergy          int
	// NextEnergy is how long until the next unit of energy, 0 when the meter is full.
	NextEnergy time.Duration
	Coins      int
	Orders     [orderSlots]string
	Ready      [orderSlots]bool
	// Selected is the item on the selected cell, and SelectedGenerator whether it is a generator.
	Selected          mergegame.Item
	SelectedGenerator bool
	CanUndo           bool
	Hold              [maxHoldSlots]mergegame.Item
	HoldCharge        [maxHoldSlots]int
	HoldMax           [maxHoldSlots]int
	HoldFree          bool
}

// drag is an item a finger or the mouse holds on the board.
type drag struct {
	// id is the finger's Touch.ID; the desktops report the mouse's primary button as finger 0.
	id    int
	from  mergegame.Cell
	start core.Point
	at    core.Point
	moved bool
}

// marketGame is the whole game: the garden being played, the input and what the board draws between steps.
type marketGame struct {
	cx      *core.Scope
	data    *gameData
	actions *input.Actions
	// store saves the garden; nil when the save could not be read, so it is not overwritten.
	store  *gardenStore
	garden *garden

	// cursor is the selected cell: the one the keyboard and controller act on, and the last one touched or clicked.
	cursor mergegame.Cell
	// held is the cell whose item the keyboard or controller picked up, if any.
	held *mergegame.Cell
	// drag is the item a finger or the mouse holds, if any.
	drag *drag
	// stickDir is the direction the left stick was last pushed in, so holding it moves the cursor once.
	stickDir mergegame.Cell
	// pops are the cells swelling after a change, with the time left.
	pops map[mergegame.Cell]time.Duration
	// noticeLeft is how long the notice shows; 0 keeps it, as for a save problem.
	noticeLeft time.Duration
	viewSize   core.Size

	hud         *core.Signal[hudState]
	notice      *core.Signal[string]
	frame       *core.Signal[uint64]
	paused      *core.Signal[bool]
	creditsView *core.Signal[gameui.CreditsOverlayView]

	loop            *gameloop.Loop
	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	firstLaunch     *gameui.FirstLaunchSettings
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	firstLaunchOpen *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]
}

func (g *marketGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// Root is the game's root NSGo component: the counters, the order bar and the board on a Canvas driven by a fixed-step gameloop.Loop.
func Root(cx *core.Scope) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	return newMarketGame(cx).view()
}

func newMarketGame(cx *core.Scope) *marketGame {
	desktop.SetTitle(cx, Project.Title())
	// The counters, orders, board and buttons stack vertically: a phone stays upright while the game runs.
	cx.RequestOrientation(core.OrientationPortrait)
	g := &marketGame{
		cx:          cx,
		data:        Game,
		actions:     input.NewActions(),
		store:       newGardenStore(cx.Storage()),
		pops:        map[mergegame.Cell]time.Duration{},
		hud:         core.NewSignal(cx, hudState{}),
		notice:      core.NewSignal(cx, ""),
		frame:       core.NewSignal(cx, uint64(0)),
		paused:      core.NewSignal(cx, false),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	var err error
	g.garden, err = g.store.Load(g.data, cx.WallTime())
	if err != nil {
		g.store = nil
		g.notice.Set(fmt.Sprintf("The save could not be read, so the garden is not saved: %v", err))
	}
	b := g.garden.board
	g.cursor = mergegame.Cell{X: b.Width() / 2, Y: b.Height() / 2}
	g.syncHUD()

	Project.BindInput(g.actions)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.actions.WatchLifecycle(cx)

	g.loop = &gameloop.Loop{
		Rate:    stepRate,
		OnLeave: func(bool) { g.leave() },
		Update:  g.update,
		Draw:    func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
	}
	g.initSettings(cx)
	g.loop.Run(cx)
	return g
}

// now is the wall clock the meters refill on.
func (g *marketGame) now() time.Time { return g.cx.WallTime() }

// save writes the garden, unless saving is off because the save could not be read. The game saves after every change, so closing it at any moment, a drag included, loses nothing.
func (g *marketGame) save() {
	if g.store == nil {
		return
	}
	if err := g.store.Save(g.garden); err != nil {
		g.showNotice(fmt.Sprintf("The garden could not be saved: %v", err), 0)
	}
}

// leave runs as the app leaves the foreground or quits: an item held by a finger, the mouse or the cursor goes back to its cell, as nothing moved yet, and the garden is saved.
func (g *marketGame) leave() {
	g.drag = nil
	g.held = nil
	g.save()
}

// showNotice shows text for d, or until another notice when d is 0.
func (g *marketGame) showNotice(text string, d time.Duration) {
	g.notice.Set(text)
	g.noticeLeft = d
}

// syncHUD updates what the native controls show, when it changed.
func (g *marketGame) syncHUD() {
	gd, now := g.garden, g.now()
	level := gd.level(g.data)
	from, to := g.data.Levels.span(level)
	h := hudState{
		Level:      level,
		XP:         gd.xp,
		LevelXP:    from,
		NextXP:     to,
		Energy:     gd.energy.Value(now),
		MaxEnergy:  gd.energy.Max,
		NextEnergy: ceilSecond(gd.energy.NextIn(now)),
		Coins:      gd.coins,
		Orders:     gd.orders,
		CanUndo:    gd.canUndoSell(),
		HoldFree:   gd.hasFreeHold(),
	}
	for i, hs := range gd.hold {
		h.Hold[i] = hs.item
		if hs.charges != nil {
			h.HoldCharge[i] = hs.charges.Value(now)
			h.HoldMax[i] = hs.charges.Max
		}
	}
	for slot, id := range gd.orders {
		if o, ok := g.data.order(id); ok {
			h.Ready[slot] = gd.board.CanFill(o)
		}
	}
	if gd.board.Contains(g.cursor) {
		h.Selected = gd.board.At(g.cursor)
		h.SelectedGenerator = g.data.isGenerator(h.Selected)
	}
	if h != g.hud.GetUntracked() {
		g.hud.Set(h)
	}
}

// update is one fixed step: read the input, act on it, and run the timers.
func (g *marketGame) update(dt time.Duration) {
	g.actions.Step()
	if g.settingsOpen.GetUntracked() {
		if g.settingsMenu.StepGamepad(g.actions.Gamepads()) {
			g.bumpSettings()
		}
		return
	}
	if g.firstLaunchOpen.GetUntracked() {
		switch {
		case g.actions.JustPressed(actionSettings):
			if g.completeFirstLaunch() {
				g.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case g.actions.JustPressed(actionConfirm), g.actions.JustPressed(actionPause):
			g.completeFirstLaunch()
		}
		return
	}
	if g.actions.JustPressed(actionPause) {
		g.setPaused(!g.paused.GetUntracked())
		return
	}
	if g.paused.GetUntracked() {
		switch {
		case g.actions.JustPressed(actionBack):
			g.setPaused(false)
		case g.actions.JustPressed(actionSettings):
			g.openSettings()
		}
		return
	}
	if g.actions.JustPressed(actionSettings) {
		g.openSettings()
		return
	}
	g.captions.Update(dt)
	g.boardInput()
	for c, left := range g.pops {
		if left -= dt; left <= 0 {
			delete(g.pops, c)
		} else {
			g.pops[c] = left
		}
	}
	if g.noticeLeft > 0 {
		if g.noticeLeft -= dt; g.noticeLeft <= 0 {
			g.noticeLeft = 0
			g.notice.Set("")
		}
	}
	g.syncHUD()
}

func (g *marketGame) setPaused(paused bool) {
	if g.paused.GetUntracked() == paused {
		return
	}
	g.actions.Reset()
	g.paused.Set(paused)
}

// direction returns the cursor step the step's input asks for: a direction action, else a fresh push of the left stick.
func (g *marketGame) direction() mergegame.Cell {
	a := g.actions
	var stick mergegame.Cell
	if x, y := a.Axis(axisMoveX), a.Axis(axisMoveY); x != 0 || y != 0 {
		switch {
		case abs(x) >= abs(y) && x < 0:
			stick.X = -1
		case abs(x) >= abs(y):
			stick.X = 1
		case y < 0:
			stick.Y = -1
		default:
			stick.Y = 1
		}
	}
	fresh := stick != g.stickDir
	g.stickDir = stick
	switch {
	case a.JustPressed(actionLeft):
		return mergegame.Cell{X: -1}
	case a.JustPressed(actionRight):
		return mergegame.Cell{X: 1}
	case a.JustPressed(actionUp):
		return mergegame.Cell{Y: -1}
	case a.JustPressed(actionDown):
		return mergegame.Cell{Y: 1}
	case fresh:
		return stick
	}
	return mergegame.Cell{}
}

// boardInput acts on the keys and controller buttons of the step: the directions move the cursor, confirm taps a generator, picks up an item or drops the one held, grab picks up any item, back puts it down where it was, and sell, undo and deliver do what their buttons do.
func (g *marketGame) boardInput() {
	a := g.actions
	if d := g.direction(); d != (mergegame.Cell{}) {
		next := mergegame.Cell{X: g.cursor.X + d.X, Y: g.cursor.Y + d.Y}
		if g.garden.board.Contains(next) {
			g.cursor = next
		}
	}
	switch {
	case a.JustPressed(actionConfirm):
		g.confirm(false)
	case a.JustPressed(actionGrab):
		g.confirm(true)
	case a.JustPressed(actionBack):
		g.held = nil
	case a.JustPressed(actionSell):
		g.sellSelected()
	case a.JustPressed(actionUndo):
		g.undoSell()
	case a.JustPressed(actionDeliver):
		for slot, ready := range g.hud.GetUntracked().Ready {
			if ready {
				g.deliver(slot)
				break
			}
		}
	case a.JustPressed(actionHold):
		g.toggleHold()
	}
}

// confirm is confirm or grab on the cursor: with an item held, it drops it there; otherwise confirm taps a generator and picks up any other item, and grab picks up any item, generators included.
func (g *marketGame) confirm(grab bool) {
	b := g.garden.board
	switch {
	case g.held != nil:
		from := *g.held
		g.held = nil
		if from != g.cursor {
			g.moveItem(from, g.cursor)
		}
	case b.At(g.cursor).IsZero() || b.IsLocked(g.cursor):
	case !grab && g.data.isGenerator(b.At(g.cursor)):
		g.tapGenerator(g.cursor)
	default:
		c := g.cursor
		g.held = &c
	}
}

// pointerDown is a finger or the mouse going down on the board view at p: it selects the cell under it and takes hold of its item.
func (g *marketGame) pointerDown(id int, p core.Point) {
	if g.drag != nil {
		return
	}
	b := g.garden.board
	c, ok := layoutFor(g.viewSize, b.Width(), b.Height()).cellAt(p, b.Width(), b.Height())
	if !ok {
		return
	}
	g.cursor = c
	g.held = nil
	if !b.At(c).IsZero() {
		g.drag = &drag{id: id, from: c, start: p, at: p}
	}
}

// pointerMove follows the held item.
func (g *marketGame) pointerMove(id int, p core.Point) {
	if g.drag == nil || g.drag.id != id {
		return
	}
	g.drag.at = p
	if dx, dy := p.X-g.drag.start.X, p.Y-g.drag.start.Y; dx*dx+dy*dy > dragSlop*dragSlop {
		g.drag.moved = true
	}
}

// pointerUp lets go of the held item: a tap on a generator taps it, and a drag drops the item on the cell under the pointer, or puts it back when that is off the board, locked or its own cell.
func (g *marketGame) pointerUp(id int, p core.Point) {
	dr := g.drag
	if dr == nil || dr.id != id {
		return
	}
	g.drag = nil
	if !dr.moved {
		if g.data.isGenerator(g.garden.board.At(dr.from)) {
			g.tapGenerator(dr.from)
		}
		return
	}
	b := g.garden.board
	if to, ok := layoutFor(g.viewSize, b.Width(), b.Height()).cellAt(p, b.Width(), b.Height()); ok && to != dr.from {
		g.moveItem(dr.from, to)
	}
}

// pointerCancel puts the held item back, as the system took the touch.
func (g *marketGame) pointerCancel(id int) {
	if g.drag != nil && g.drag.id == id {
		g.drag = nil
	}
}

// onTouch hears the fingers on the board view, and the mouse, which the desktops report as finger 0.
func (g *marketGame) onTouch(ev core.TouchEvent) {
	for _, t := range ev.Touches {
		if !t.Changed {
			continue
		}
		switch ev.Phase {
		case core.TouchStart:
			g.pointerDown(t.ID, t.Position)
		case core.TouchMove:
			g.pointerMove(t.ID, t.Position)
		case core.TouchEnd:
			g.pointerUp(t.ID, t.Position)
		case core.TouchCancel:
			g.pointerCancel(t.ID)
		}
	}
}

// moveItem drags the item on from onto to and saves; onto a locked cell it says which level opens it.
func (g *marketGame) moveItem(from, to mergegame.Cell) {
	if g.garden.board.IsLocked(to) {
		g.showNotice(fmt.Sprintf("That cell opens at level %d", g.data.Levels.lockedAt()[to]), noticeTime)
		return
	}
	mv, err := g.garden.move(g.data, from, to)
	if err != nil {
		return
	}
	g.cursor = to
	if mv.Kind == mergegame.Merged {
		if !g.assist.ReduceMotion() {
			g.pops[to] = popTime
		}
		g.captions.ShowSFX("Items merged", captionTime)
	}
	g.save()
	g.syncHUD()
}

// tapGenerator taps the generator on c, and says why when it cannot drop an item.
func (g *marketGame) tapGenerator(c mergegame.Cell) {
	now := g.now()
	at, _, err := g.garden.tap(g.data, c, now)
	switch {
	case errors.Is(err, mergegame.ErrNoEnergy):
		g.showNotice(fmt.Sprintf("Out of energy: +1 in %s", clock(ceilSecond(g.garden.energy.NextIn(now)))), noticeTime)
	case errors.Is(err, mergegame.ErrNoCharge):
		g.showNotice(fmt.Sprintf("The %s is recharging: ready in %s", strings.ToLower(itemName(g.garden.board.At(c))), clock(ceilSecond(g.garden.charges[c].NextIn(now)))), noticeTime)
	case errors.Is(err, mergegame.ErrBoardFull):
		g.showNotice("The board is full: merge, sell or deliver to make room", noticeTime)
	case err == nil:
		g.pops[at] = popTime
		g.save()
	}
	g.syncHUD()
}

// sellSelected sells the item on the selected cell.
func (g *marketGame) sellSelected() {
	if _, err := g.garden.sell(g.data, g.cursor); err != nil {
		if errors.Is(err, errGeneratorSale) {
			g.showNotice("Generators cannot be sold", noticeTime)
		}
		return
	}
	g.drag = nil
	g.held = nil
	g.save()
	g.syncHUD()
}

// undoSell takes back the last sale.
func (g *marketGame) undoSell() {
	s, err := g.garden.undoSell()
	if err != nil {
		return
	}
	g.drag = nil
	g.held = nil
	g.cursor = s.Cell
	g.pops[s.Cell] = popTime
	g.save()
	g.syncHUD()
}

// deliver fills the order in slot, when the board holds its items, and announces the levels it reaches.
func (g *marketGame) deliver(slot int) {
	_, ups, err := g.garden.deliver(g.data, slot, g.now())
	if err != nil {
		return
	}
	g.drag = nil
	g.held = nil
	g.captions.ShowSFX("Order delivered", captionTime)
	for _, up := range ups {
		for _, c := range up.Placed {
			g.pops[c] = popTime
		}
		g.showNotice(fmt.Sprintf("Level %d!", up.Level), noticeTime)
	}
	g.save()
	g.syncHUD()
}

// toggleHold stashes the item on the selected cell into the first free hold slot, or retrieves the first held item onto the selected cell when it is open and empty.
func (g *marketGame) toggleHold() {
	if len(g.garden.hold) == 0 {
		return
	}
	if !g.garden.board.At(g.cursor).IsZero() {
		g.stashSelected(-1)
		return
	}
	if slot := g.garden.firstHeld(); slot >= 0 {
		g.retrieveHold(slot)
	}
}

// stashSelected moves the selected board item into hold slot slot, or the first empty slot when slot is negative.
func (g *marketGame) stashSelected(slot int) {
	if _, err := g.garden.stash(g.data, g.cursor, slot); err != nil {
		if errors.Is(err, errHoldFull) {
			g.showNotice("Hold area is full", noticeTime)
		}
		return
	}
	g.drag = nil
	g.held = nil
	g.save()
	g.syncHUD()
}

// retrieveHold puts the item in hold slot back on the board, on the selected cell when it is open and empty and otherwise on the nearest free cell.
func (g *marketGame) retrieveHold(slot int) {
	dest, err := g.garden.retrieve(g.data, slot, g.cursor)
	if err != nil {
		if errors.Is(err, mergegame.ErrBoardFull) {
			g.showNotice("The board is full: merge, sell or deliver to make room", noticeTime)
		}
		return
	}
	g.drag = nil
	g.held = nil
	g.cursor = dest
	g.pops[dest] = popTime
	g.save()
	g.syncHUD()
}

// pressHold retrieves the item in hold slot when it is occupied, or stashes the selected board item into it when it is empty.
func (g *marketGame) pressHold(slot int) {
	if slot < 0 || slot >= len(g.garden.hold) {
		return
	}
	if !g.garden.hold[slot].item.IsZero() {
		g.retrieveHold(slot)
		return
	}
	if !g.garden.board.At(g.cursor).IsZero() {
		g.stashSelected(slot)
	}
}

func abs[T float32 | float64](v T) T {
	if v < 0 {
		return -v
	}
	return v
}

// ceilSecond rounds d up to a whole second, so a countdown shows 0:01 until the moment it ends.
func ceilSecond(d time.Duration) time.Duration {
	return (d + time.Second - 1).Truncate(time.Second)
}

// clock formats a wait as minutes and seconds, such as 1:05.
func clock(d time.Duration) string {
	s := int(d.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
