package main

import (
	"cmp"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/fighting"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/gamedebug"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
)

// firstFrameBackground is the color behind the game's first frame, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = 0x0f172a

// The colors of the menus.
const (
	colorText  = 0xe2e8f0
	colorMuted = 0x94a3b8
	colorAlert = 0xf87171
)

// screenKind is what the game shows.
type screenKind int

const (
	screenTitle screenKind = iota
	screenRoom
	screenFight
	screenResult
)

// hudState is what the native HUD shows, kept in one signal that changes only when something on it does.
type hudState struct {
	seconds int
	banner  string
	wins    [2]int32
}

// versusGame is the game: the title screen, a local match on one device or an online room through the relay, driven by a fixed-step gameloop.Loop and drawn into a Canvas under native menus.
type versusGame struct {
	cx       *core.Scope
	launch   Launch
	loop     *gameloop.Loop
	viewport screen.Viewport
	players  *input.Players
	touch    [2]*input.TouchControls
	// sampler reads a player's direction and buttons the way the simulation's recognizers expect them.
	sampler  *fighting.Recognizer
	monitors *gamedebug.Monitors

	// local is the match of a local versus, and online the room of an online duel; at most one is set.
	local  *Match
	online *Online
	scr    screenKind

	screen      *core.Signal[screenKind]
	hud         *core.Signal[hudState]
	status      *core.Signal[string]
	code        *core.Signal[string]
	result      *core.Signal[string]
	showNet     *core.Signal[bool]
	frame       *core.Signal[uint64]
	pending     *core.Signal[bool]
	paused      *core.Signal[bool]
	creditsView *core.Signal[gameui.CreditsOverlayView]

	lastSparkTick int32

	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	firstLaunch     *gameui.FirstLaunchSettings
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	firstLaunchOpen *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]

	// openMu guards the hand-over of a room opened off the UI goroutine: pendingTx holds a joined room until the UI goroutine takes it, and dispose closes one it never took, so a room joined as the screens go away does not keep a seat.
	openMu    sync.Mutex
	disposed  bool
	pendingTx *RelayConn
}

// Root is the game's root NSGo component. It joins the room an invite link names on start, as the page's address on the web, otherwise the room -room names, and otherwise shows the title screen.
func Root(cx *core.Scope) core.Node { return rootWithHook(cx, launch.withLink(cx.AppURL()), nil) }

// rootWithHook is Root for the launch l, handing the game to hook first, for tests.
func rootWithHook(cx *core.Scope, l Launch, hook func(*versusGame)) core.Node {
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationLandscape)
	g := newVersusGame(cx, l)
	if hook != nil {
		hook(g)
	}
	if l.Room != "" {
		g.open(l.Room)
	}
	return g.render()
}

func newVersusGame(cx *core.Scope, l Launch) *versusGame {
	sampler, err := fighting.NewRecognizer(Rules.moves)
	if err != nil {
		panic(fmt.Errorf("versus2d: %w", err))
	}
	g := &versusGame{
		cx: cx, launch: l, sampler: sampler,
		players:     input.NewPlayers(2),
		monitors:    gamedebug.NewMonitors(240),
		screen:      core.NewSignal(cx, screenTitle),
		hud:         core.NewSignal(cx, hudState{}),
		status:      core.NewSignal(cx, ""),
		code:        core.NewSignal(cx, ""),
		result:      core.NewSignal(cx, ""),
		showNet:     core.NewSignal(cx, false),
		frame:       core.NewSignal(cx, uint64(0)),
		pending:     core.NewSignal(cx, false),
		paused:      core.NewSignal(cx, false),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	g.viewport, _ = Project.Viewport()
	for i := range 2 {
		Project.BindInput(g.players.Player(i).Actions())
		g.players.AssignKeyboard(i)
	}
	g.players.AssignPointer(0)
	for i := range 2 {
		layout := touchLayout
		if i == 1 {
			layout = mirrorLayout(touchLayout)
		}
		tc, err := input.NewTouchControls(cx, layout)
		if err != nil {
			panic(fmt.Errorf("versus2d: controls.touch.yaml: %w", err))
		}
		g.touch[i] = tc
	}
	g.touch[0].BindActions(g.players.Player(0).Actions())
	g.players.WatchKeys(cx)
	g.players.WatchGamepads(cx)
	g.monitorRollback()
	g.loop = &gameloop.Loop{
		Rate:   Rules.cfg.TickRate,
		Update: g.update,
		Draw:   func(float64) { g.frame.Update(func(n uint64) uint64 { return n + 1 }) },
	}
	g.lastSparkTick = -1
	g.initSettings(cx)
	g.loop.Run(cx)
	cx.Cleanup(g.dispose)
	return g
}

// monitorRollback registers the rollback counters on the profiler's Monitors tab, under the names gamedebug exports for them.
func (g *versusGame) monitorRollback() {
	stats := func() netplay.RollbackStats {
		if g.online == nil {
			return netplay.RollbackStats{}
		}
		return g.online.Stats()
	}
	g.monitors.Add(gamedebug.MonitorNameNetRollbacks, "count", func() float64 { return float64(stats().Rollbacks) })
	g.monitors.Add(gamedebug.MonitorNameNetRollbackDepth, "frames", func() float64 { return float64(stats().MaxRollbackDepth) })
	g.monitors.Add(gamedebug.MonitorNameNetMispredictions, "count", func() float64 { return float64(stats().Mispredictions) })
	g.monitors.Add(gamedebug.MonitorNameNetDesyncs, "count", func() float64 { return float64(stats().Desyncs) })
}

// mirrorLayout turns player 1's layout on the left half into player 2's on the right half, bound to p2_'s actions and axes.
func mirrorLayout(l input.TouchLayout) input.TouchLayout {
	out := l
	out.Mirrored = true
	out.Controls = make([]input.TouchControlSpec, len(l.Controls))
	for i, c := range l.Controls {
		c.ID = strings.Replace(c.ID, "p1-", "p2-", 1)
		c.Label = strings.Replace(c.Label, "P1", "P2", 1)
		c.Action = strings.Replace(c.Action, "p1_", "p2_", 1)
		c.AxisX = strings.Replace(c.AxisX, "p1_", "p2_", 1)
		c.AxisY = strings.Replace(c.AxisY, "p1_", "p2_", 1)
		out.Controls[i] = c
	}
	return out
}

// prefixed reads one player's actions from an input.Actions whose action names start with the player's prefix, such as "p1_", so the move set names "light" and "left" for whichever player it plays.
type prefixed struct {
	a      *input.Actions
	prefix string
}

func (s prefixed) Pressed(name string) bool { return s.a.Pressed(s.prefix + name) }
func (s prefixed) Axis(name string) float64 { return s.a.Axis(s.prefix + name) }

// either reads two sources as one, for a player alone online, who may use either side of the keyboard.
type either [2]fighting.Source

func (e either) Pressed(name string) bool { return e[0].Pressed(name) || e[1].Pressed(name) }
func (e either) Axis(name string) float64 {
	if a, b := e[0].Axis(name), e[1].Axis(name); b*b > a*a {
		return b
	}
	return e[0].Axis(name)
}

// inputBits samples player i's input as the simulation's bits; alone reads both sides of the keyboard.
func (g *versusGame) inputBits(i int, alone bool) uint64 {
	a := g.players.Player(i).Actions()
	var src fighting.Source = prefixed{a, playerPrefix(i)}
	if alone {
		src = either{src, prefixed{a, playerPrefix(1)}}
	}
	return EncodeInput(g.sampler.Direction(src), g.sampler.Held(src))
}

func playerPrefix(i int) string {
	if i == 0 {
		return "p1_"
	}
	return "p2_"
}

// setScreen switches what the game shows and releases the input held into it.
func (g *versusGame) setScreen(s screenKind) {
	if g.scr == s {
		return
	}
	g.scr = s
	g.screen.Set(s)
	g.players.Reset()
	g.touch[0].Wake()
}

// startLocal starts a match for two players on this device.
func (g *versusGame) startLocal() {
	g.local = NewMatch(Rules)
	g.lastSparkTick = -1
	g.paused.Set(false)
	g.assignPads()
	g.players.AssignPointer(1)
	g.touch[1].BindActions(g.players.Player(1).Actions())
	g.result.Set("")
	g.setScreen(screenFight)
	g.syncHUD()
}

// assignPads gives each connected controller to the first player without one.
func (g *versusGame) assignPads() {
	g.players.PollGamepads()
	for _, pad := range g.players.UnassignedGamepads() {
		for i := range 2 {
			if _, ok := g.players.Player(i).GamepadID(); !ok {
				g.players.AssignGamepad(i, pad.ID)
				break
			}
		}
	}
}

// toTitle leaves the match or room and shows the title screen.
func (g *versusGame) toTitle() {
	g.paused.Set(false)
	g.local = nil
	if g.online != nil {
		_ = g.online.Close()
		g.online = nil
	}
	g.touch[1].BindActions(nil)
	g.touch[1].Reset()
	g.players.UnassignPointer(1)
	g.loop.SetTimeScale(1)
	g.setScreen(screenTitle)
}

// open connects to the relay off the UI goroutine and joins the room code, or a new room when code is empty.
func (g *versusGame) open(code string) {
	if code == "" {
		code = NewRoomCode()
	}
	g.pending.Set(true)
	g.status.Set("Connecting…")
	server := g.launch.Server
	go func() {
		tx, err := DialRelay(server, code)
		g.openMu.Lock()
		if g.disposed {
			g.openMu.Unlock()
			if tx != nil {
				_ = tx.Close()
			}
			return
		}
		g.pendingTx = tx
		g.openMu.Unlock()
		g.cx.Post(func() {
			g.openMu.Lock()
			conn := g.pendingTx
			g.pendingTx = nil
			g.openMu.Unlock()
			g.pending.Set(false)
			if err != nil {
				g.status.Set("Could not join room " + code + ": " + err.Error())
				return
			}
			g.status.Set("")
			g.local = nil
			g.online = NewOnline(conn, Rules, code)
			g.setScreen(screenRoom)
		})
	}()
}

func (g *versusGame) dispose() {
	g.openMu.Lock()
	g.disposed = true
	if g.pendingTx != nil {
		_ = g.pendingTx.Close()
		g.pendingTx = nil
	}
	g.openMu.Unlock()
	if g.online != nil {
		_ = g.online.Close()
	}
}

// update steps the game once a tick.
func (g *versusGame) update(dt time.Duration) {
	if g.scr == screenTitle || g.firstLaunchOpen.GetUntracked() || g.settingsOpen.GetUntracked() || g.paused.GetUntracked() {
		g.assignPads()
	}
	g.players.Step()
	if g.settingsOpen.GetUntracked() {
		if g.settingsMenu.StepGamepad(g.allGamepads()) {
			g.bumpSettings()
		}
		if g.online != nil {
			g.stepOnline(dt)
		}
		return
	}
	if g.firstLaunchOpen.GetUntracked() {
		switch {
		case g.anyJustPressed(actionSettings):
			if g.completeFirstLaunch() {
				g.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		case g.anyJustPressed("p1_light"), g.anyJustPressed("p2_light"), g.anyJustPressed(actionPause):
			g.completeFirstLaunch()
		}
		return
	}
	g.captions.Update(dt)
	g.touch[0].Update(dt)
	g.touch[1].Update(dt)
	if g.scr == screenFight && g.local != nil && g.anyJustPressed(actionPause) {
		g.paused.Set(!g.paused.GetUntracked())
		g.players.Reset()
		return
	}
	if g.paused.GetUntracked() {
		if g.anyJustPressed(actionSettings) {
			g.openSettings()
		}
		return
	}
	if g.scr == screenFight {
		if g.players.Player(0).JustPressed("netcode") {
			g.toggleNet()
		} else if g.anyJustPressed(actionSettings) {
			g.openSettings()
			return
		}
	} else if g.anyJustPressed(actionSettings) {
		g.openSettings()
		return
	}
	switch {
	case g.local != nil:
		if g.scr == screenFight {
			g.local.Step([]netplay.InputFrame{{Peer: 1, Bits: g.inputBits(0, false)}, {Peer: 2, Bits: g.inputBits(1, false)}})
			if g.local.SparkTick >= 0 && g.local.SparkTick != g.lastSparkTick {
				g.lastSparkTick = g.local.SparkTick
				g.captions.ShowSFX("Strike landed", captionTime)
			}
			if g.local.Over() {
				g.result.Set(winnerText(g.local.Winner, -1))
				g.captions.ShowSFX("Match over", captionTime)
				g.setScreen(screenResult)
			}
		}
	case g.online != nil:
		g.stepOnline(dt)
	}
	g.syncHUD()
}

// stepOnline steps the room, slows the loop while this player runs ahead of the opponent, and follows the duel between the room, the fight and the result.
func (g *versusGame) stepOnline(dt time.Duration) {
	o := g.online
	if err := o.Step(g.inputBits(0, true), dt); err != nil {
		g.toTitle()
		g.status.Set("Lost the connection: " + err.Error())
		return
	}
	if o.SuggestedWait() > 0 {
		g.loop.SetTimeScale(0.9)
	} else {
		g.loop.SetTimeScale(1)
	}
	switch o.State() {
	case StatePlaying:
		g.setScreen(screenFight)
	case StateResult:
		switch {
		case o.Forfeit && o.Forfeited():
			g.result.Set("No contest")
		case o.Forfeit:
			g.result.Set("You win by forfeit")
		case o.Forfeited():
			g.result.Set("You lose by forfeit")
		case o.Desync != nil:
			g.result.Set(fmt.Sprintf("Desync at tick %d", o.Desync.Tick))
		default:
			g.result.Set(winnerText(o.Sim.Winner, o.Side()))
		}
		g.setScreen(screenResult)
	default:
		g.setScreen(screenRoom)
	}
}

// toggleNet shows or hides the netcode panel.
func (g *versusGame) toggleNet() { g.showNet.Set(!g.showNet.GetUntracked()) }

// winnerText says who won: "Player 1 wins" on one device, "You win" or "You lose" online, where side is the local player's.
func winnerText(winner int32, side int) string {
	switch {
	case winner == draw:
		return "Draw"
	case side < 0:
		return fmt.Sprintf("%s wins", Rules.kits[winner].spec.Name)
	case int(winner) == side:
		return "You win"
	}
	return "You lose"
}

// match returns the match on screen, local or online, or nil.
func (g *versusGame) match() *Match {
	if g.local != nil {
		return g.local
	}
	if g.online != nil {
		return g.online.Sim
	}
	return nil
}

// syncHUD updates the HUD signal when what it shows changes.
func (g *versusGame) syncHUD() {
	m := g.match()
	if m == nil {
		return
	}
	h := hudState{seconds: int((m.Timer + int32(Rules.cfg.TickRate) - 1) / int32(Rules.cfg.TickRate)), wins: [2]int32{m.P[0].Wins, m.P[1].Wins}}
	switch m.Phase {
	case PhaseIntro:
		h.banner = fmt.Sprintf("Round %d", m.Round)
	case PhaseFight:
		if m.PhaseTicks < 40 {
			h.banner = "Fight"
		}
	case PhaseRoundOver:
		switch {
		case m.RoundWinner == draw:
			h.banner = "Draw"
		case m.P[1-m.RoundWinner].Health == 0:
			h.banner = "KO"
		default:
			h.banner = "Time"
		}
	}
	if o := g.online; o != nil && o.Waiting() {
		h.banner = fmt.Sprintf("Waiting for Player %d…", o.Opponent())
	}
	if h != g.hud.GetUntracked() {
		g.hud.Set(h)
	}
}

// netLines are the netcode panel's lines.
func (g *versusGame) netLines() []string {
	o := g.online
	if o == nil {
		return []string{"Local match: no netcode"}
	}
	s := o.Stats()
	rtt := "—"
	if d, ok := o.RTT(); ok {
		rtt = fmt.Sprintf("%d ms", d.Milliseconds())
	}
	desyncs := 0
	if o.Session != nil {
		desyncs = len(o.Session.Desyncs())
	}
	return []string{
		"RTT " + rtt,
		fmt.Sprintf("Input delay %d", Rules.cfg.InputDelay),
		fmt.Sprintf("Rollbacks %d", s.Rollbacks),
		fmt.Sprintf("Max depth %d", s.MaxRollbackDepth),
		fmt.Sprintf("Mispredictions %d", s.Mispredictions),
		fmt.Sprintf("Desyncs %d", desyncs),
	}
}

// render lays the menus over the arena.
func (g *versusGame) render() core.Node {
	arena := core.View{
		TestID:    "arena",
		Focusable: func() bool { return true },
		Style:     core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
		OnLayout: func(b core.Bounds) {
			safe := core.Untracked(g.cx, g.cx.Env().SafeArea)
			g.touch[0].Resize(b.Size, safe)
			g.touch[1].Resize(b.Size, safe)
		},
		Children: []core.Node{core.Canvas{
			TestID: "game-canvas",
			Label:  "Versus arena",
			Style:  core.Style{Width: core.Pct(100), Height: core.Pct(100)},
			Draw: func(d *core.Drawing, size core.Size) {
				_ = g.frame.Get()
				g.draw(d, size)
			},
		}},
	}
	g.players.Attach(&arena)
	g.touch[0].Attach(&arena)
	g.touch[1].Attach(&arena)
	is := func(kinds ...screenKind) func() bool {
		return func() bool {
			s := g.screen.Get()
			for _, k := range kinds {
				if s == k {
					return true
				}
			}
			return false
		}
	}
	return core.View{
		Style: core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(firstFrameBackground)},
		Children: []core.Node{
			arena,
			core.Show{When: is(screenFight, screenResult), Then: func(*core.Scope) core.Node { return g.fightHUD() }},
			core.Show{When: is(screenTitle), Then: func(*core.Scope) core.Node { return g.title() }},
			core.Show{When: is(screenRoom), Then: func(*core.Scope) core.Node { return g.room() }},
			core.Show{When: is(screenResult), Then: func(*core.Scope) core.Node { return g.resultMenu() }},
			core.Show{When: g.paused.Get, Then: func(*core.Scope) core.Node { return g.pauseMenu() }},
			g.captionsView(g.cx),
			g.settingsView(),
			gameui.CreditsOverlay(g.cx, gameui.CreditsOverlayConfig{
				View:     g.creditsView.Get,
				OnChange: g.creditsView.Set,
				Credits:  g.appCredits(),
			}),
			core.Show{When: g.firstLaunchOpen.Get, Then: g.firstLaunch.View},
		},
	}
}

func (g *versusGame) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// overlay fills the screen above the arena, padded inside the safe area, and lets presses outside its children through to the arena.
func overlay(testID string, justify core.Justify, children ...core.Node) core.View {
	return core.View{
		TestID:        testID,
		PointerEvents: core.PointerEventsBoxNone,
		Style: core.Style{
			Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0),
			AlignItems: core.AlignCenter, JustifyContent: justify, Gap: 12, Padding: core.All(24),
		},
		Children: children,
	}
}

func text(testID string, content func() string, color uint32, size core.Points) core.Text {
	return core.Text{TestID: testID, ContentFunc: content, Style: core.Style{Color: core.RGB(color), FontSize: size}}
}

func (g *versusGame) statusLine() core.Node {
	return core.Show{
		When: func() bool { return g.status.Get() != "" },
		Then: func(*core.Scope) core.Node { return text("status", g.status.Get, colorAlert, 14) },
	}
}

// title offers a local match, a new room or joining a room by its code.
func (g *versusGame) title() core.Node {
	busy := g.pending.Get
	return overlay("title-menu", core.JustifyCenter,
		core.Text{Content: Project.Title(), Style: core.Style{Color: core.RGB(colorText), FontSize: 28}},
		ui.Button{TestID: "local", Text: "Local versus", OnPress: g.startLocal},
		ui.Button{TestID: "create", Text: "Create room", Disabled: busy, OnPress: func() { g.open("") }},
		core.View{
			Style: core.Style{Direction: core.Row, Gap: 8},
			Children: []core.Node{
				core.Input{
					TestID: "code", Label: "Room code", Placeholder: "Room code",
					Value:          g.code.Get,
					OnChange:       func(s string) { g.code.Set(NormalizeCode(s)) },
					OnSubmit:       func(string) { g.join() },
					MaxLength:      12,
					AutoCapitalize: core.AutoCapitalizeCharacters,
					NoAutoCorrect:  true,
					Style:          core.Style{Width: core.Pt(140)},
				},
				ui.Button{TestID: "join", Text: "Join", Variant: ui.ButtonSecondary, Disabled: func() bool { return busy() || g.code.Get() == "" }, OnPress: g.join},
			},
		},
		core.View{
			Style: core.Style{Direction: core.Row, Gap: 8},
			Children: []core.Node{
				ui.Button{TestID: "title-settings", Text: "Settings", Variant: ui.ButtonSecondary, OnPress: g.openSettings},
				ui.Button{TestID: "open-about", Text: "About", Variant: ui.ButtonSecondary, OnPress: func() { g.creditsView.Set(gameui.CreditsOverlayAbout) }},
			},
		},
		g.statusLine(),
	)
}

func (g *versusGame) pauseMenu() core.Node {
	return core.View{
		TestID: "pause-menu",
		Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Background: core.RGBA(firstFrameBackground, 0.8), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12},
		Children: []core.Node{
			core.Text{TestID: "pause-title", Content: "Paused", Style: core.Style{Color: core.RGB(colorText), FontSize: 26}},
			ui.Button{TestID: "resume", Text: "Resume", OnPress: func() { g.paused.Set(false); g.players.Reset() }},
			ui.Button{TestID: "pause-settings", Text: "Settings", Variant: ui.ButtonSecondary, OnPress: g.openSettings},
			ui.Button{TestID: "pause-leave", Text: "Leave", Variant: ui.ButtonSecondary, OnPress: g.toTitle},
		},
	}
}

func (g *versusGame) join() {
	if code := g.code.Get(); code != "" && !g.pending.Get() {
		g.open(code)
	}
}

// room shows the room's code and invite link, the opponent and the ready check.
func (g *versusGame) room() core.Node {
	o := g.online
	rows := []core.Node{
		text("room-code", func() string { return "Room " + o.Code() }, colorText, 24),
	}
	if link := g.invite(o.Code()); link != "" {
		rows = append(rows,
			text("invite", func() string { return link }, colorMuted, 13),
			ui.Button{TestID: "copy-invite", Text: "Copy invite link", Variant: ui.ButtonSecondary, OnPress: func() { g.cx.SetClipboard(link) }},
		)
	}
	rows = append(rows,
		text("room-state", func() string { _ = g.frame.Get(); return roomLine(o) }, colorMuted, 15),
		core.Show{
			When: func() bool { _ = g.frame.Get(); local, _ := o.IsReady(); return o.Opponent() != 0 && !local },
			Then: func(*core.Scope) core.Node { return ui.Button{TestID: "ready", Text: "Ready", OnPress: o.Ready} },
		},
		ui.Button{TestID: "leave", Text: "Leave", Variant: ui.ButtonSecondary, OnPress: g.toTitle},
		g.statusLine(),
	)
	return overlay("room", core.JustifyCenter, rows...)
}

// roomLine says who the room waits for.
func roomLine(o *Online) string {
	local, remote := o.IsReady()
	switch {
	case o.Opponent() == 0:
		return "Waiting for an opponent…"
	case local && !remote:
		return fmt.Sprintf("Waiting for Player %d to be ready…", o.Opponent())
	case remote:
		return fmt.Sprintf("Player %d is ready", o.Opponent())
	}
	return fmt.Sprintf("Player %d joined", o.Opponent())
}

// invite is the room's invite link: the page's address on the web with the room in it, or "" where the game was not opened from a web link.
func (g *versusGame) invite(code string) string {
	base := g.cx.AppURL()
	if !strings.HasPrefix(base, "http://") && !strings.HasPrefix(base, "https://") {
		return ""
	}
	link, err := InviteLink(base, code)
	if err != nil {
		return ""
	}
	return link
}

// fightHUD shows the round wins, the timer, the banner and the netcode panel.
func (g *versusGame) fightHUD() core.Node {
	hud := func(f func(h hudState) string) func() string { return func() string { return f(g.hud.Get()) } }
	return overlay("hud", core.JustifyStart,
		core.View{
			Style: core.Style{Direction: core.Row, Gap: 24, AlignItems: core.AlignCenter},
			Children: []core.Node{
				text("wins-1", hud(func(h hudState) string {
					return fmt.Sprintf("%s %s", Rules.kits[0].spec.Name, strings.Repeat("●", int(h.wins[0])))
				}), colorText, 14),
				text("timer", hud(func(h hudState) string { return fmt.Sprint(h.seconds) }), colorText, 22),
				text("wins-2", hud(func(h hudState) string {
					return fmt.Sprintf("%s %s", strings.Repeat("●", int(h.wins[1])), Rules.kits[1].spec.Name)
				}), colorText, 14),
				ui.Button{TestID: "netcode-toggle", Text: "Netcode", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: g.toggleNet},
				ui.Button{TestID: "pause-button", Text: "Pause", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: func() {
					if g.local != nil {
						g.paused.Set(true)
					} else {
						g.openSettings()
					}
				}},
				ui.Button{TestID: "leave-match", Text: "Leave", Variant: ui.ButtonSecondary, Size: ui.SizeSmall, OnPress: g.toTitle},
			},
		},
		text("banner", hud(func(h hudState) string { return h.banner }), colorText, 26),
		core.Show{
			When: g.showNet.Get,
			Then: func(*core.Scope) core.Node {
				return text("netcode", func() string { _ = g.frame.Get(); return strings.Join(g.netLines(), "\n") }, colorMuted, 12)
			},
		},
	)
}

// resultMenu says who won and offers a rematch or the title screen.
func (g *versusGame) resultMenu() core.Node {
	rematch := func() {
		if g.online != nil {
			g.online.Ready()
			return
		}
		g.startLocal()
	}
	return overlay("result-menu", core.JustifyCenter,
		text("result", g.result.Get, colorText, 28),
		core.Show{
			When: func() bool { _ = g.frame.Get(); return g.online != nil },
			Then: func(*core.Scope) core.Node {
				return text("rematch-state", func() string { _ = g.frame.Get(); return rematchLine(g.online) }, colorMuted, 14)
			},
		},
		core.View{
			Style: core.Style{Direction: core.Row, Gap: 12},
			Children: []core.Node{
				ui.Button{TestID: "rematch", Text: "Rematch", OnPress: rematch},
				ui.Button{TestID: "lobby", Text: "Leave", Variant: ui.ButtonSecondary, OnPress: g.toTitle},
			},
		},
	)
}

// rematchLine says who has asked for a rematch.
func rematchLine(o *Online) string {
	if o == nil {
		return ""
	}
	switch local, remote := o.IsReady(); {
	case local && !remote:
		return "Waiting for the opponent…"
	case remote:
		return "The opponent wants a rematch"
	}
	return ""
}
