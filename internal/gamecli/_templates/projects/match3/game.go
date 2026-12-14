package main

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nsgo-dev/game/pkg/a11y"
	"github.com/nsgo-dev/game/pkg/gameloop"
	"github.com/nsgo-dev/game/pkg/gameui"
	"github.com/nsgo-dev/game/pkg/input"
	"github.com/nsgo-dev/game/pkg/match3"
	"github.com/nsgo-dev/game/pkg/mcp"
	"github.com/nsgo-dev/game/pkg/progression"
	"github.com/nsgo-dev/game/pkg/quality"
	"github.com/nsgo-dev/game/pkg/quality/qualityview"
	"github.com/nsgo-dev/game/pkg/save"
	"github.com/nsgo-dev/game/pkg/screen"
	"github.com/nsgo-dev/game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// The actions game.yaml binds to keys and controller buttons; swipes on the board press the four directions too.
const (
	actionLeft     = "left"
	actionRight    = "right"
	actionUp       = "up"
	actionDown     = "down"
	actionConfirm  = "confirm"
	actionBack     = "back"
	actionHint     = "hint"
	actionPrevPack = "prevPack"
	actionNextPack = "nextPack"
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
	// goalSeparator separates the goals the HUD lists.
	goalSeparator = ", "
	// hintDelay is how long the board waits without input before it shows a move.
	hintDelay = 5 * time.Second
)

// gemScreen is which of the game's two screens shows.
type gemScreen uint8

const (
	screenMap gemScreen = iota
	screenPlay
)

// dialog is the card shown over a screen, which takes the input while it shows.
type dialog uint8

const (
	dialogNone dialog = iota
	// dialogStart is the level's goals, the boosters to buy and the button that spends a life to play.
	dialogStart
	// dialogPause offers to resume or give up the level.
	dialogPause
	// dialogOffer is the out-of-moves offer: more moves for coins.
	dialogOffer
	// dialogWon shows the stars and score of a win.
	dialogWon
	// dialogLost shows a loss, with a retry.
	dialogLost
)

// Dir is a direction on the board or the map.
type Dir uint8

const (
	DirNone Dir = iota
	DirLeft
	DirRight
	DirUp
	DirDown
)

// delta returns the cell offset of d.
func (d Dir) delta() (int, int) {
	switch d {
	case DirLeft:
		return -1, 0
	case DirRight:
		return 1, 0
	case DirUp:
		return 0, -1
	case DirDown:
		return 0, 1
	}
	return 0, 0
}

// hudState is what the native controls show about the level being played.
type hudState struct {
	Moves, Score int
	// Goals lists each goal's progress, such as "Ruby 12/18", joined by goalSeparator.
	Goals string
}

// metaState is what the map and the dialogs show about the player.
type metaState struct {
	Lives, MaxLives int
	// NextLife is how long until the next life comes back, 0 when lives are full.
	NextLife time.Duration
	Coins    int
}

// result is the outcome a won or lost dialog shows.
type result struct {
	Stars, Score, Coins int
	Best                bool
}

// gemGame is the whole game: the player's lives, coins and progress, the map, and the attempt being played with what the board draws between moves.
type gemGame struct {
	cx       *core.Scope
	data     *gameData
	actions  *input.Actions
	gestures *input.GestureRecognizer
	tweens   tween.Group
	// store saves the player; nil when the save could not be read, so it is not overwritten.
	store  *playerStore
	player *player

	// tries counts the attempts at each level this run, which seed its boards: the first from the level's seed, each retry from the next.
	tries map[string]uint64
	// chosen are the boosters ticked on the start dialog.
	chosen []string
	play   *attempt
	anim   *boardAnim

	// cursor is the cell the keyboard and controller act on, and selected the gem picked to swap, if any.
	cursor   match3.Point
	selected *match3.Point
	// stickDir is the direction the left stick was last pushed in, so holding it makes one move.
	stickDir Dir
	// idle is how long the board has waited for input, which shows the hint after hintDelay.
	idle time.Duration
	hint *match3.Move
	// viewSize is the board view's size, which presses are mapped through.
	viewSize core.Size

	screen     *core.Signal[gemScreen]
	dialog     *core.Signal[dialog]
	mapCursor  *core.Signal[int]
	page       *core.Signal[int]
	menuCursor *core.Signal[int]
	hud        *core.Signal[hudState]
	meta       *core.Signal[metaState]
	outcome    *core.Signal[result]
	notice     *core.Signal[string]
	saved      *core.Signal[int]
	frame      *core.Signal[uint64]

	quality         *quality.Selector
	canvasScale     *core.Signal[float32]
	canvasSampling  *core.Signal[core.ImageSampling]
	creditsView     *core.Signal[gameui.CreditsOverlayView]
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

func (g *gemGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// Root is the game's root NSGo component: the level map, or a level on a full-screen Canvas driven by a fixed-step gameloop.Loop with native controls above it.
func Root(cx *core.Scope) core.Node {
	if _, err := mcp.Attach(cx, mcp.Config{}); err != nil {
		panic(err)
	}
	return newGemGame(cx).view()
}

func newGemGame(cx *core.Scope) *gemGame {
	desktop.SetTitle(cx, Project.Title())
	// The counters, board and buttons stack vertically: a phone stays upright while the game runs.
	cx.RequestOrientation(core.OrientationPortrait)
	qcfg := quality.DefaultConfig()
	qcfg.Adapt.ResolutionSteps = &quality.ResolutionSteps{0.85, 0.65}
	qual, err := quality.NewSelector(qcfg, qualityview.DeviceFromEnv(cx.Env()))
	if err != nil {
		panic(err)
	}
	g := &gemGame{
		cx:             cx,
		data:           Game,
		actions:        input.NewActions(),
		store:          newPlayerStore(cx.Storage()),
		tries:          map[string]uint64{},
		screen:         core.NewSignal(cx, screenMap),
		dialog:         core.NewSignal(cx, dialogNone),
		mapCursor:      core.NewSignal(cx, 0),
		page:           core.NewSignal(cx, 0),
		menuCursor:     core.NewSignal(cx, 0),
		hud:            core.NewSignal(cx, hudState{}),
		meta:           core.NewSignal(cx, metaState{}),
		outcome:        core.NewSignal(cx, result{}),
		notice:         core.NewSignal(cx, ""),
		saved:          core.NewSignal(cx, 0),
		frame:          core.NewSignal(cx, uint64(0)),
		quality:        qual,
		canvasScale:    core.NewSignal(cx, qual.CanvasScale()),
		canvasSampling: core.NewSignal(cx, qualityview.CanvasSampling(qual)),
		creditsView:    core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	qual.OnCanvasChange = func(scale float32, sampling quality.Sampling) {
		g.canvasScale.Set(scale)
		g.canvasSampling.Set(qualityview.ImageSampling(sampling))
	}
	g.player, err = g.store.Load(g.data, cx.WallTime())
	if err != nil {
		g.store = nil
		g.notice.Set(fmt.Sprintf("The save could not be read, so progress is not saved: %v", err))
	}
	g.mapCursor.Set(g.nextLevel())
	g.page.Set(g.data.packOf(g.data.Order[g.mapCursor.GetUntracked()]))
	g.syncMeta()

	Project.BindInput(g.actions)
	g.gestures = input.NewGestureRecognizer(g.actions)
	g.gestures.BindGesture(actionLeft, input.GestureSwipeLeft)
	g.gestures.BindGesture(actionRight, input.GestureSwipeRight)
	g.gestures.BindGesture(actionUp, input.GestureSwipeUp)
	g.gestures.BindGesture(actionDown, input.GestureSwipeDown)
	g.actions.WatchKeys(cx)
	g.actions.WatchGamepads(cx)
	g.actions.WatchLifecycle(cx)

	g.loop = &gameloop.Loop{
		Rate:    stepRate,
		OnLeave: func(bool) { g.save() },
		Update:  g.update,
		FrameTime: func(dt time.Duration) {
			if g.screen.GetUntracked() == screenPlay {
				g.quality.Observe(dt)
			}
		},
		Draw: func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
	}
	g.initSettings(cx)
	g.loop.Run(cx)
	return g
}

// unlock is the context unlock rules are checked in: the wall clock, and no purchases, as the template sells none.
func (g *gemGame) unlock() progression.UnlockContext {
	return progression.UnlockContext{Now: g.cx.WallTime()}
}

// unlocked reports whether the level at index i of the map order can be played.
func (g *gemGame) unlocked(i int) bool {
	return i >= 0 && i < len(g.data.Order) && g.player.progress.UnlockedWith(g.data.Manifest, g.data.Order[i], g.unlock())
}

// nextLevel returns the map index of the first unlocked level not yet won, or the last unlocked level when every one is.
func (g *gemGame) nextLevel() int {
	if spec, ok := g.player.progress.NextWith(g.data.Manifest, g.unlock()); ok {
		return g.data.index(spec.ID)
	}
	last := 0
	for i := range g.data.Order {
		if g.unlocked(i) {
			last = i
		}
	}
	return last
}

// save writes the player, unless saving is off because the save could not be read.
func (g *gemGame) save() {
	if g.store == nil {
		return
	}
	g.player.lives.Value(g.cx.WallTime())
	if err := g.store.Save(g.player); err != nil {
		g.notice.Set(fmt.Sprintf("The game could not be saved: %v", err))
	}
}

// syncMeta updates the lives, the time to the next life and the coins the controls show, when they changed.
func (g *gemGame) syncMeta() {
	now := g.cx.WallTime()
	m := metaState{
		Lives:    g.player.lives.Value(now),
		MaxLives: g.player.lives.Max,
		NextLife: ceilSecond(g.player.lives.NextIn(now)),
		Coins:    g.player.coins,
	}
	if m != g.meta.GetUntracked() {
		g.meta.Set(m)
	}
}

// update is one fixed step: read the input, act on it and advance the animations.
func (g *gemGame) update(dt time.Duration) {
	g.gestures.Update(dt)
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
	g.syncMeta()
	if g.actions.JustPressed(actionSettings) {
		if g.screen.Get() == screenMap || g.dialog.Get() == dialogPause {
			g.openSettings()
			return
		}
	}
	if g.screen.Get() == screenPlay && g.dialog.Get() == dialogNone && g.actions.JustPressed(actionPause) {
		g.openDialog(dialogPause)
		return
	}
	g.captions.Update(dt)
	switch {
	case g.dialog.Get() != dialogNone:
		g.menuInput()
	case g.screen.Get() == screenMap:
		g.mapInput()
	default:
		g.boardInput(dt)
	}
	g.tweens.Update(dt)
}

// direction returns the direction the step's input asks for: a direction action, else a fresh push of the left stick.
func (g *gemGame) direction() Dir {
	a := g.actions
	stick := DirNone
	if x, y := a.Axis(axisMoveX), a.Axis(axisMoveY); x != 0 || y != 0 {
		switch {
		case abs(x) >= abs(y) && x < 0:
			stick = DirLeft
		case abs(x) >= abs(y):
			stick = DirRight
		case y < 0:
			stick = DirUp
		default:
			stick = DirDown
		}
	}
	fresh := stick != g.stickDir
	g.stickDir = stick
	switch {
	case a.JustPressed(actionLeft):
		return DirLeft
	case a.JustPressed(actionRight):
		return DirRight
	case a.JustPressed(actionUp):
		return DirUp
	case a.JustPressed(actionDown):
		return DirDown
	case fresh:
		return stick
	}
	return DirNone
}

// mapInput moves the map's highlight through the levels, turns the pack page and opens the highlighted level's start dialog.
func (g *gemGame) mapInput() {
	cur := g.mapCursor.Get()
	switch g.direction() {
	case DirLeft, DirDown:
		cur--
	case DirRight, DirUp:
		cur++
	}
	if g.actions.JustPressed(actionPrevPack) {
		g.turnPage(-1)
		return
	}
	if g.actions.JustPressed(actionNextPack) {
		g.turnPage(1)
		return
	}
	g.highlight(min(max(cur, 0), len(g.data.Order)-1))
	if g.actions.JustPressed(actionConfirm) {
		g.openStart(g.mapCursor.Get())
	}
}

// highlight moves the map's highlight to level i, turning to its pack's page.
func (g *gemGame) highlight(i int) {
	g.mapCursor.Set(i)
	g.page.Set(g.data.packOf(g.data.Order[i]))
}

// turnPage shows the pack by step from the shown one and highlights its first level.
func (g *gemGame) turnPage(by int) {
	p := g.page.Get() + by
	if p < 0 || p >= len(g.data.Manifest.Packs) {
		return
	}
	g.highlight(g.data.index(g.data.Manifest.Packs[p].Levels[0].ID))
}

// openStart shows the start dialog of level i, if it is unlocked.
func (g *gemGame) openStart(i int) {
	if !g.unlocked(i) {
		return
	}
	g.highlight(i)
	g.chosen = nil
	g.screen.Set(screenMap)
	g.openDialog(dialogStart)
}

// openDialog shows d with its first enabled item highlighted.
func (g *gemGame) openDialog(d dialog) {
	g.dialog.Set(d)
	g.menuCursor.Set(0)
	items := g.menu()
	for i, it := range items {
		if it.enabled() {
			g.menuCursor.Set(i)
			break
		}
	}
	g.saved.Update(func(n int) int { return n + 1 })
}

// menuInput moves the dialog's highlight with the directions, presses the highlighted item with confirm, and takes back as the dialog's way out.
func (g *gemGame) menuInput() {
	items := g.menu()
	cur := g.menuCursor.Get()
	switch g.direction() {
	case DirUp, DirLeft:
		cur--
	case DirDown, DirRight:
		cur++
	}
	g.menuCursor.Set(min(max(cur, 0), len(items)-1))
	switch {
	case g.actions.JustPressed(actionConfirm):
		if it := items[g.menuCursor.Get()]; it.enabled() {
			it.press()
		}
	case g.actions.JustPressed(actionBack):
		g.menuBack()
	}
}

// menuBack closes the dialog the way its back button would.
func (g *gemGame) menuBack() {
	switch g.dialog.Get() {
	case dialogStart:
		g.dialog.Set(dialogNone)
	case dialogPause:
		g.dialog.Set(dialogNone)
	case dialogOffer:
		g.giveUp()
	case dialogWon, dialogLost:
		g.showMap()
	}
}

// toggleBooster ticks or unticks booster id on the start dialog, when the coins cover it.
func (g *gemGame) toggleBooster(id string) {
	if i := slices.Index(g.chosen, id); i >= 0 {
		g.chosen = slices.Delete(g.chosen, i, i+1)
	} else if g.boosterCost()+g.boosterPrice(id) <= g.player.coins {
		g.chosen = append(g.chosen, id)
	}
	g.saved.Update(func(n int) int { return n + 1 })
}

// boosterPrice returns the price of booster id.
func (g *gemGame) boosterPrice(id string) int {
	for _, b := range g.data.Economy.Boosters {
		if b.ID == id {
			return b.Price
		}
	}
	return 0
}

// boosterCost returns what the ticked boosters cost together.
func (g *gemGame) boosterCost() int {
	n := 0
	for _, id := range g.chosen {
		n += g.boosterPrice(id)
	}
	return n
}

// startLevel spends a life and the ticked boosters' coins and plays the highlighted level. It does nothing without a life.
func (g *gemGame) startLevel() {
	id := g.data.Order[g.mapCursor.Get()]
	now := g.cx.WallTime()
	if !g.player.lives.Spend(1, now) {
		return
	}
	a, err := newAttempt(g.data, id, g.data.Levels[id].Seed+g.tries[id], g.chosen)
	if err != nil {
		panic(err)
	}
	g.tries[id]++
	g.player.coins -= g.boosterCost()
	g.chosen = nil
	g.play = a
	g.cursor = match3.Point{X: a.board.Width() / 2, Y: a.board.Height() / 2}
	g.selected = nil
	g.gestures.Reset()
	g.dialog.Set(dialogNone)
	g.screen.Set(screenPlay)
	g.settle()
	g.save()
	g.syncMeta()
}

// showMap leaves the level for the map, highlighting the next level to play after a win.
func (g *gemGame) showMap() {
	g.tweens.Clear()
	g.anim = nil
	g.dialog.Set(dialogNone)
	g.screen.Set(screenMap)
	if g.play != nil && g.play.board.Won() {
		g.highlight(g.nextLevel())
	}
}

// boardInput acts on the step's input while a level is played: back pauses, the directions move the cursor or swap the selected gem, confirm selects, and a hint shows after a wait.
func (g *gemGame) boardInput(dt time.Duration) {
	a := g.actions
	if a.JustPressed(actionBack) {
		g.openDialog(dialogPause)
		return
	}
	if g.anim != nil {
		return
	}
	d := g.direction()
	switch {
	case d != DirNone:
		g.idleReset()
		dx, dy := d.delta()
		if g.selected != nil {
			from := *g.selected
			g.trySwap(from, match3.Point{X: from.X + dx, Y: from.Y + dy})
			return
		}
		next := match3.Point{X: g.cursor.X + dx, Y: g.cursor.Y + dy}
		if g.play.board.InBounds(next) {
			g.cursor = next
		}
	case a.JustPressed(actionConfirm):
		g.idleReset()
		g.pressCell(g.cursor)
	case a.JustPressed(actionHint):
		g.idle = hintDelay
	default:
		g.idle += dt
	}
	if g.idle >= hintDelay && g.hint == nil {
		if mv, ok := g.play.board.Hint(); ok {
			g.hint = &mv
		}
	}
}

// idleReset restarts the wait before the hint and hides it.
func (g *gemGame) idleReset() {
	g.idle = 0
	g.hint = nil
}

// pressCell is a press on cell c by touch, the mouse, or confirm on the cursor: it swaps c with the selected gem when they are neighbors, unselects a gem pressed again, and selects c otherwise.
func (g *gemGame) pressCell(c match3.Point) {
	if g.play == nil || g.anim != nil || g.dialog.Get() != dialogNone || !g.play.board.InBounds(c) {
		return
	}
	g.idleReset()
	g.cursor = c
	switch {
	case g.selected != nil && *g.selected == c:
		g.selected = nil
	case g.selected != nil && match3.Adjacent(*g.selected, c):
		g.trySwap(*g.selected, c)
	case g.play.board.CellAt(c).CanSwap():
		g.selected = &c
	default:
		g.selected = nil
	}
}

// trySwap swaps gems a and b and animates what follows: the swap and its cascades when it makes a match, the gems swapping back when it does not.
func (g *gemGame) trySwap(a, b match3.Point) {
	g.selected = nil
	board := g.play.board
	if !board.InBounds(b) || !board.CellAt(a).CanSwap() || !board.CellAt(b).CanSwap() {
		return
	}
	g.cursor = b
	before := board.Snapshot().Cells
	res := board.Swap(a, b)
	if res.Valid {
		g.captions.ShowSFX("Gem match chime", captionTime)
	}
	g.anim = newBoardAnim(board.Width(), before, res, &g.tweens, g.settle)
	g.syncHUD()
}

// settle ends the animation, draws the board as it is, reshuffles a board with no moves, and shows a win or the out-of-moves offer.
func (g *gemGame) settle() {
	g.tweens.Clear()
	g.anim = nil
	b := g.play.board
	if b.EnsurePlayable() {
		g.notice.Set("No moves left: the gems were shuffled")
	} else if g.notice.GetUntracked() == "No moves left: the gems were shuffled" {
		g.notice.Set("")
	}
	g.syncHUD()
	switch {
	case b.Won():
		g.win()
	case g.play.outOfMoves():
		g.openDialog(dialogOffer)
	}
}

// win records the result: the best stars and score, coins for stars earned for the first time and the life the level took back.
func (g *gemGame) win() {
	p := g.player
	id := g.play.id
	before := p.progress.Stars(id)
	bestBefore, hadBest := p.progress.Best(id)
	score := g.play.finalScore()
	// Record the stars the dialog shows, so the coins paid for new stars and the stars saved agree even when the manifest gives a level a one-star threshold.
	stars := g.play.stars()
	p.progress.RecordWith(g.data.Manifest, id, progression.Result{Value: progression.Metric(float64(score)), Stars: stars})
	earned := max(stars-before, 0) * g.data.Economy.Coins.PerStar
	p.coins += earned
	p.lives.Add(1, g.cx.WallTime())
	g.outcome.Set(result{Stars: stars, Score: score, Coins: earned, Best: !hadBest || bestBefore.Value == nil || float64(score) > *bestBefore.Value})
	g.save()
	g.syncMeta()
	g.captions.ShowSFX("Level clear chime", captionTime)
	g.openDialog(dialogWon)
}

// buyMoves takes the out-of-moves offer, when the coins cover it.
func (g *gemGame) buyMoves() {
	c := g.data.Economy.Continue
	if g.player.coins < c.Price || g.play.continueWith(c.Moves) != nil {
		return
	}
	g.player.coins -= c.Price
	g.dialog.Set(dialogNone)
	g.save()
	g.syncMeta()
	g.syncHUD()
}

// giveUp ends the attempt as lost; its life is already spent. It stops the board's animation, so a swap still cascading when the player gave up from the pause dialog never settles into a win or the out-of-moves offer.
func (g *gemGame) giveUp() {
	g.tweens.Clear()
	g.anim = nil
	g.outcome.Set(result{Score: g.play.board.Score()})
	g.openDialog(dialogLost)
}

// retry shows the start dialog of the level just played.
func (g *gemGame) retry() {
	g.openStart(g.data.index(g.play.id))
}

// syncHUD updates what the native controls show from the board.
func (g *gemGame) syncHUD() {
	b := g.play.board
	var goals []string
	for _, gp := range b.Goals() {
		gp.Current = min(gp.Current, gp.Target)
		goals = append(goals, goalText(gp))
	}
	g.hud.Set(hudState{Moves: b.MovesLeft(), Score: b.Score(), Goals: strings.Join(goals, goalSeparator)})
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
