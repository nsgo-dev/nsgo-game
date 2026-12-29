package main

import (
	"cmp"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/online/netplay"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/ui"
)

// firstFrameBackground is the color behind the game's first frame, which nsgo.yaml's launch screen matches so a cold start does not flash a different color.
const firstFrameBackground = 0x0f172a

// The colors of the room screens.
const (
	colorText      = 0xe2e8f0
	colorMuted     = 0x94a3b8
	colorAlert     = 0xf87171
	colorArena     = 0x1e293b
	colorObjective = 0xa78bfa
)

// playerColors tell the players in the arena apart, in the order the view lists them.
var playerColors = [...]uint32{0x38bdf8, 0xfbbf24, 0x34d399, 0xf472b6}

// playerRadius is the size a player is drawn at, in arena units.
const playerRadius = 6

// The names of the actions game.yaml's input map binds, which move the player and open menus.
const (
	actionLeft     = "left"
	actionRight    = "right"
	actionUp       = "up"
	actionDown     = "down"
	actionConfirm  = "confirm"
	actionPause    = "pause"
	actionSettings = "settings"
)

// moveActions pairs each movement action with the direction it holds.
var moveActions = [...]struct {
	action string
	dir    Input
}{{actionLeft, MoveLeft}, {actionRight, MoveRight}, {actionUp, MoveUp}, {actionDown, MoveDown}}

// Root is the game's root NSGo component: the lobby, then the room the player is in, with the arena every player moves in. It joins the room an invite link names on start, as the page's address on the web, otherwise the room -room names, and otherwise the room of the session it saved for the same server, as after a reload or a restart. Replace the arena's drawing with the game's own, which draws each player from the View the server sends.
func Root(cx *core.Scope) core.Node {
	return roomScreen(cx, launch.withLink(cx.AppURL()))
}

// roomClient is the state of the room screens. Its fields are only touched on the UI goroutine.
type roomClient struct {
	cx      *core.Scope
	env     *core.Env
	launch  Launch
	loop    *gameloop.Loop
	session *Session
	actions *input.Actions
	touch   *input.TouchControls
	// frame changes on every step, so the screens read the session again.
	frame       *core.Signal[uint64]
	joined      *core.Signal[bool]
	paused      *core.Signal[bool]
	status      *core.Signal[string]
	code        *core.Signal[string]
	creditsView *core.Signal[gameui.CreditsOverlayView]
	pending     bool
	cleared     bool

	settingsStore   *save.DefaultSettingsStore
	settingsMenu    *gameui.SettingsMenu
	firstLaunch     *gameui.FirstLaunchSettings
	assist          *a11y.Assist
	captions        *a11y.CaptionTrack
	video           *screen.Video
	firstLaunchOpen *core.Signal[bool]
	settingsOpen    *core.Signal[bool]
	settingsTick    *core.Signal[uint64]

	// openMu guards the hand-over of a session opened off the UI goroutine, so one that arrives after the screens are gone is detached.
	openMu   sync.Mutex
	opened   *Session
	disposed bool
}

func roomScreen(cx *core.Scope, l Launch) core.Node {
	return roomScreenWithHook(cx, l, nil)
}

func roomScreenWithHook(cx *core.Scope, l Launch, hook func(*roomClient)) core.Node {
	desktop.SetTitle(cx, Project.Title())
	cx.RequestOrientation(core.OrientationLandscape)
	touch, err := input.NewTouchControls(cx, TouchLayout)
	if err != nil {
		// controls.touch.yaml is embedded and checked by the tests, so this only happens after an invalid edit.
		panic(err)
	}
	c := &roomClient{
		cx:          cx,
		env:         cx.Env(),
		launch:      l,
		touch:       touch,
		frame:       core.NewSignal(cx, uint64(0)),
		joined:      core.NewSignal(cx, false),
		paused:      core.NewSignal(cx, false),
		status:      core.NewSignal(cx, ""),
		code:        core.NewSignal(cx, ""),
		creditsView: core.NewSignal(cx, gameui.CreditsOverlayNone),
	}
	c.actions = input.NewActions()
	Project.BindInput(c.actions)
	c.touch.BindActions(c.actions)
	c.touch.Haptics = input.NewHaptics(cx)
	// Keys count wherever the keyboard focus is, and every connected controller plays.
	c.actions.WatchKeys(cx)
	c.actions.WatchGamepads(cx)
	room := l.Room
	if saved, ok := LoadResume(cx.Storage()); room == "" && ok && saved.Server == l.Server {
		room = saved.Room
	}
	if room != "" {
		c.open(room)
	}
	c.loop = &gameloop.Loop{Rate: Coop.TickRate, Update: c.step}
	c.initSettings(cx)
	c.loop.Run(cx)
	cx.Cleanup(c.dispose)
	if hook != nil {
		hook(c)
	}
	return core.View{
		Style: core.Style{FlexGrow: 1, Background: core.RGB(firstFrameBackground), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter},
		Children: []core.Node{
			core.Show{When: c.joined.Get, Then: c.room, Else: c.lobby},
			core.Show{
				When: func() bool { return c.status.Get() != "" },
				Then: func(*core.Scope) core.Node {
					return core.Text{TestID: "status", ContentFunc: c.status.Get, Style: core.Style{Position: core.Absolute, Bottom: core.Pt(16), Color: core.RGB(colorAlert)}}
				},
			},
			core.Show{When: c.paused.Get, Then: c.pauseOverlay},
			c.captionsView(cx),
			c.settingsView(),
			gameui.CreditsOverlay(cx, gameui.CreditsOverlayConfig{
				View:     c.creditsView.Get,
				OnChange: c.creditsView.Set,
				Credits:  c.appCredits(),
			}),
			core.Show{When: c.firstLaunchOpen.Get, Then: c.firstLaunch.View},
		},
	}
}

func (c *roomClient) appCredits() gameui.Credits {
	app := core.App()
	return gameui.Credits{
		Title:   cmp.Or(app.Name, Project.Name),
		Version: cmp.Or(app.Version, Project.AppVersion),
		Build:   app.Build,
	}
}

// lobby creates a room or joins one by its code.
func (c *roomClient) lobby(*core.Scope) core.Node {
	return core.View{
		Style: core.Style{AlignItems: core.AlignCenter, Gap: 12, Padding: core.All(24)},
		Children: []core.Node{
			core.Text{Content: fmt.Sprintf("Co-op for up to %d players", Coop.MaxPlayers), Style: core.Style{Color: core.RGB(colorText), FontSize: 20}},
			ui.Button{TestID: "create", Text: "Create room", Disabled: c.busy, OnPress: func() { c.open("") }},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 8},
				Children: []core.Node{
					core.Input{
						TestID:         "code",
						Label:          "Room code",
						Placeholder:    "Room code",
						Value:          c.code.Get,
						OnChange:       func(s string) { c.code.Set(strings.ToUpper(strings.TrimSpace(s))) },
						OnSubmit:       func(string) { c.join() },
						MaxLength:      maxCodeLen,
						AutoCapitalize: core.AutoCapitalizeCharacters,
						NoAutoCorrect:  true,
						Style:          core.Style{Width: core.Pt(140)},
					},
					ui.Button{TestID: "join", Text: "Join", Disabled: func() bool { return c.busy() || c.code.Get() == "" }, OnPress: c.join},
				},
			},
			core.View{
				Style: core.Style{Direction: core.Row, Gap: 8},
				Children: []core.Node{
					ui.Button{TestID: "title-settings", Text: "Settings", Variant: ui.ButtonSecondary, OnPress: c.openSettings},
					ui.Button{TestID: "open-about", Text: "About", Variant: ui.ButtonSecondary, OnPress: func() { c.creditsView.Set(gameui.CreditsOverlayAbout) }},
				},
			},
		},
	}
}

// room shows the room's code, its invite link and every player as this player's view has them.
func (c *roomClient) room(*core.Scope) core.Node {
	c.touch.Wake()
	rows := []core.Node{
		core.Text{TestID: "room-code", ContentFunc: func() string { _ = c.frame.Get(); return "Room " + c.client().Code() }, Style: core.Style{Color: core.RGB(colorText), FontSize: 24}},
	}
	if invite := c.invite(); invite != "" {
		rows = append(rows, core.Text{TestID: "invite", ContentFunc: func() string {
			_ = c.frame.Get()
			link, err := InviteLink(invite, c.client().Code())
			if err != nil {
				return ""
			}
			return link
		}, Style: core.Style{Color: core.RGB(colorMuted)}})
	}
	rows = append(rows,
		core.Canvas{
			TestID: "arena",
			Label:  "Arena",
			Style:  core.Style{Width: core.Pt(core.Points(Coop.Arena.Width)), Height: core.Pt(core.Points(Coop.Arena.Height)), Background: core.RGB(colorArena), CornerRadius: 4},
			Draw:   c.drawArena,
		},
		core.Text{TestID: "objective", ContentFunc: func() string { _ = c.frame.Get(); return c.objectiveLine() }, Style: core.Style{Color: core.RGB(colorMuted)}},
	)
	for i := range Coop.MaxPlayers {
		rows = append(rows, core.Text{TestID: fmt.Sprintf("player-%d", i), ContentFunc: func() string { _ = c.frame.Get(); return c.playerLine(i) }, Style: core.Style{Color: core.RGB(colorText)}})
	}
	buttons := core.View{
		Style: core.Style{Direction: core.Row, Gap: 8},
		Children: []core.Node{
			ui.Button{TestID: "pause-button", Text: "Menu", Variant: ui.ButtonSecondary, OnPress: func() { c.paused.Set(true) }},
			ui.Button{TestID: "leave", Text: "Leave", Variant: ui.ButtonSecondary, OnPress: c.leave},
		},
	}
	roomView := core.View{
		TestID:   "room-view",
		Style:    core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
		OnLayout: func(b core.Bounds) { c.touch.Resize(b.Size, c.env.SafeArea()) },
		Children: []core.Node{
			core.Canvas{
				TestID: "touch-overlay",
				Label:  "Touch controls",
				Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)},
				Draw: func(d *core.Drawing, size core.Size) {
					_ = c.frame.Get()
					c.touch.Resize(size, c.env.SafeArea())
					c.touch.Draw(d)
				},
			},
		},
	}
	c.actions.Attach(&roomView)
	// After Actions.Attach so a touch shows the on-screen controls before they hear it.
	c.touch.Attach(&roomView)
	return core.Group{
		roomView,
		// Beside roomView rather than in it, as a finger on roomView's touch controls cancels the press of a button inside it.
		core.View{
			PointerEvents: core.PointerEventsBoxNone,
			Style:         core.Style{AlignItems: core.AlignCenter, Gap: 8, Padding: core.All(24)},
			Children: []core.Node{
				core.View{PointerEvents: core.PointerEventsNone, Style: core.Style{AlignItems: core.AlignCenter, Gap: 8}, Children: rows},
				buttons,
			},
		},
	}
}

func (c *roomClient) pauseOverlay(*core.Scope) core.Node {
	return core.View{
		TestID: "pause-menu",
		Style:  core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Background: core.RGBA(firstFrameBackground, 0.85), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Gap: 12},
		Children: []core.Node{
			core.Text{TestID: "pause-title", Content: "Menu", Style: core.Style{Color: core.RGB(colorText), FontSize: 22}},
			ui.Button{TestID: "resume", Text: "Resume", OnPress: func() { c.paused.Set(false) }},
			ui.Button{TestID: "pause-settings", Text: "Settings", Variant: ui.ButtonSecondary, OnPress: c.openSettings},
		},
	}
}

// playerLine describes seat i of the room: empty, or a player and how they are.
func (c *roomClient) playerLine(i int) string {
	v, ok := c.client().View()
	if !ok || i >= len(v.Players) {
		return "—"
	}
	p := v.Players[i]
	name := fmt.Sprintf("Player %d", p.ID)
	if p.ID == v.You {
		name += " (you)"
	}
	switch {
	case !p.Connected:
		return name + ": reconnecting"
	case p.Downed && p.ReviveProgress > 0:
		return fmt.Sprintf("%s: downed, reviving %d/%d", name, p.ReviveProgress, Coop.ReviveTicks)
	case p.Downed && p.RespawnProgress == 0 && teammateStanding(v, p.ID):
		return name + ": downed, waiting for a teammate"
	case p.Downed:
		return fmt.Sprintf("%s: downed, respawning %d/%d", name, p.RespawnProgress, Coop.RespawnTicks)
	}
	return name + ": standing"
}

// teammateStanding reports whether a connected player other than id stands in v, so a downed id waits for them to come near rather than getting up alone.
func teammateStanding(v View, id netplay.PeerID) bool {
	for _, p := range v.Players {
		if p.ID != id && p.Connected && !p.Downed {
			return true
		}
	}
	return false
}

// objectiveLine says how far the room has charged its shared objective.
func (c *roomClient) objectiveLine() string {
	v, ok := c.client().View()
	switch {
	case !ok:
		return ""
	case v.Cleared:
		return "Objective cleared"
	}
	return fmt.Sprintf("Objective %d/%d", v.Charge, Coop.Objective.HoldTicks)
}

// drawArena draws the arena scaled to the canvas: the objective with its charge, a reach ring around each downed player that a teammate stands in to revive them, and every player, the viewer ringed, a downed player hollow and a reconnecting one faded.
func (c *roomClient) drawArena(d *core.Drawing, size core.Size) {
	_ = c.frame.Get()
	sx, sy := float32(size.Width)/float32(Coop.Arena.Width), float32(size.Height)/float32(Coop.Arena.Height)
	scale := min(sx, sy)
	o := Coop.Objective
	ox, oy, rad := float32(o.At.X)*sx, float32(o.At.Y)*sy, float32(o.Radius)*scale
	d.SetFillColor(core.RGBA(colorObjective, 0.2)).BeginPath().Ellipse(ox, oy, rad, rad).Fill()
	v, ok := c.client().View()
	if !ok {
		return
	}
	if v.Charge > 0 {
		end := -math.Pi/2 + 2*math.Pi*float32(min(v.Charge, o.HoldTicks))/float32(o.HoldTicks)
		d.SetStrokeColor(core.RGB(colorObjective)).SetLineWidth(3).BeginPath().Arc(ox, oy, rad, -math.Pi/2, end, false).Stroke()
	}
	for _, p := range v.Players {
		if p.Downed && p.Connected {
			r := float32(Coop.ReviveRadius) * scale
			d.SetStrokeColor(core.RGBA(colorMuted, 0.5)).SetLineWidth(1).BeginPath().Ellipse(p.X*sx, p.Y*sy, r, r).Stroke()
		}
	}
	for i, p := range v.Players {
		x, y, r := p.X*sx, p.Y*sy, playerRadius*scale
		alpha := float32(1)
		if !p.Connected {
			alpha = 0.35
		}
		color := core.RGBA(playerColors[i%len(playerColors)], alpha)
		if p.Downed {
			d.SetStrokeColor(color).SetLineWidth(2).BeginPath().Ellipse(x, y, r-1, r-1).Stroke()
		} else {
			d.SetFillColor(color).BeginPath().Ellipse(x, y, r, r).Fill()
		}
		if p.ID == v.You {
			d.SetStrokeColor(core.RGB(colorText)).SetLineWidth(1.5).BeginPath().Ellipse(x, y, r+3, r+3).Stroke()
		}
	}
}

// heldInput is the directions the player holds on this step.
func (c *roomClient) heldInput() Input {
	var in Input
	for _, m := range moveActions {
		if c.actions.Pressed(m.action) {
			in |= m.dir
		}
	}
	return in
}

// invite is the base of the room's invite link: the page's address on the web, with no room in it yet, or "" where the game was not opened from a web link.
func (c *roomClient) invite() string {
	link := c.cx.AppURL()
	if !strings.HasPrefix(link, "http://") && !strings.HasPrefix(link, "https://") {
		return ""
	}
	return link
}

// client returns the session's room client, or an empty one between leaving the room and the lobby showing.
func (c *roomClient) client() *SessionClient {
	if c.session == nil {
		return noClient
	}
	return c.session.Client()
}

// noClient is a client with no room, seat or view.
var noClient = &SessionClient{}

// busy reports whether a connection is being opened.
func (c *roomClient) busy() bool { _ = c.frame.Get(); return c.pending }

func (c *roomClient) join() {
	if code := c.code.Get(); code != "" && !c.pending {
		c.open(code)
	}
}

// open connects to the server off the UI goroutine and joins the room with code, or opens one when code is empty.
func (c *roomClient) open(code string) {
	c.pending = true
	c.status.Set("Connecting…")
	c.frame.Update(func(n uint64) uint64 { return n + 1 })
	// core.Storage may only be used on the UI goroutine, so the saved session is read here and OpenSession, which connects on the goroutine below, gets it rather than reading store itself.
	store := c.cx.Storage()
	saved, _ := LoadResume(store)
	server := c.launch.Server
	go func() {
		s, err := OpenSession(server, code, saved, store)
		if s != nil && !c.hand(s) {
			s.Detach()
			return
		}
		c.cx.Post(func() {
			c.pending = false
			c.frame.Update(func(n uint64) uint64 { return n + 1 })
			if err != nil {
				c.status.Set("Could not reach the server: " + err.Error())
				return
			}
			c.session = c.take()
		})
	}()
}

// hand passes a session opened off the UI goroutine to it, and reports false when the screens are gone and the session must be detached instead.
func (c *roomClient) hand(s *Session) bool {
	c.openMu.Lock()
	defer c.openMu.Unlock()
	if c.disposed {
		return false
	}
	c.opened = s
	return true
}

// take returns the session hand passed, on the UI goroutine.
func (c *roomClient) take() *Session {
	c.openMu.Lock()
	defer c.openMu.Unlock()
	s := c.opened
	c.opened = nil
	return s
}

// dispose detaches the sessions of screens that are gone, the current one and one still being handed over, without leaving their rooms: closing the game or reloading the page keeps the player's seat for the grace period, and only Leave frees it.
func (c *roomClient) dispose() {
	c.openMu.Lock()
	c.disposed = true
	if c.opened != nil {
		c.opened.Detach()
		c.opened = nil
	}
	c.openMu.Unlock()
	if c.session != nil {
		c.session.Detach()
	}
}

// step steps the session once a tick with the directions the player holds, and moves the screens between the lobby and the room.
func (c *roomClient) step(dt time.Duration) {
	c.actions.Step()
	c.touch.Update(dt)
	if c.settingsOpen.GetUntracked() {
		if c.settingsMenu.StepGamepad(c.actions.Gamepads()) {
			c.bumpSettings()
		}
		c.stepSession(0)
		return
	}
	if c.firstLaunchOpen.GetUntracked() {
		if c.actions.JustPressed(actionSettings) {
			if c.completeFirstLaunch() {
				c.openSettingsTab(gameui.SettingsTabAccessibility)
			}
		} else if c.actions.JustPressed(actionConfirm) || c.actions.JustPressed(actionPause) {
			c.completeFirstLaunch()
		}
		c.stepSession(0)
		return
	}
	c.captions.Update(dt)
	if c.joined.GetUntracked() && c.actions.JustPressed(actionPause) {
		c.paused.Set(!c.paused.GetUntracked())
		c.actions.Reset()
		c.stepSession(0)
		return
	}
	if c.actions.JustPressed(actionSettings) {
		c.openSettings()
		c.stepSession(0)
		return
	}
	var in Input
	if !c.paused.GetUntracked() {
		in = c.heldInput()
	}
	c.stepSession(in)
}

func (c *roomClient) stepSession(in Input) {
	if c.session == nil {
		return
	}
	c.client().SetInput(in)
	err := c.session.Step()
	c.frame.Update(func(n uint64) uint64 { return n + 1 })
	if refused := c.client().Refused(); refused != nil {
		c.status.Set("Could not join: " + refused.Error())
		c.drop()
		return
	}
	if err != nil {
		c.status.Set("Lost the connection: " + err.Error())
		c.drop()
		return
	}
	if v, ok := c.client().View(); ok && v.Cleared && !c.cleared {
		c.cleared = true
		c.captions.ShowSFX("Goal chime", captionTime)
	}
	_, seated := c.client().Seated()
	switch {
	case c.session.Reconnecting():
		c.status.Set("Reconnecting…")
	case seated:
		c.status.Set("")
	}
	c.joined.Set(seated || c.joined.Get() && c.session.Reconnecting())
}

// leave leaves the room for good and goes back to the lobby.
func (c *roomClient) leave() {
	c.paused.Set(false)
	c.cleared = false
	c.status.Set("")
	c.drop()
}

func (c *roomClient) drop() {
	if c.session != nil {
		_ = c.session.Close()
		c.session = nil
	}
	c.actions.Reset()
	c.joined.Set(false)
}
