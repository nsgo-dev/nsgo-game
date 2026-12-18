package main

import (
	"fmt"
	"math"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gameloop"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp/mcp3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
	"github.com/nsgo-dev/nsgo/gpu"
)

// The input actions and axes. The keyboard and the on-screen sticks share move_x, move_y, look_x and look_y; a game controller's sticks are pad_* and added to them.
const (
	actSprint    = "sprint"
	actEarlier   = "earlier"
	actLater     = "later"
	actAttract   = "attract"
	actHUD       = "hud"
	actReset     = "reset"
	axisMoveX    = "move_x"
	axisMoveY    = "move_y"
	axisLookX    = "look_x"
	axisLookY    = "look_y"
	axisPadMoveX = "pad_move_x"
	axisPadMoveY = "pad_move_y"
	axisPadLookX = "pad_look_x"
	axisPadLookY = "pad_look_y"
)

const (
	// hoursPerSecond is how fast holding Q or E moves the clock.
	hoursPerSecond = 1.5
	// dragLook is how far dragging the view with the mouse turns the camera, in radians per point.
	dragLook = 0.008
)

// Root is Showcase 3D's root NSGo component.
func Root(cx *core.Scope) core.Node {
	_, node := newPlay(cx, startInAttract())
	return node
}

// play is the running game on screen: the town, the fixed-step loop that drives it, the input it reads and the renderer that draws it.
type play struct {
	env     *core.Env
	town    *town
	fx      effects
	actions *input.Actions
	touch   *input.TouchControls
	render  renderer
	loop    *gameloop.Loop
	alpha   float32

	attract *attract
	// recording is set when the game was started in attract mode for a recording: input then leaves the take running.
	recording bool
	idle      time.Duration

	attractOn *core.Signal[bool]
	hudOn     *core.Signal[bool]
	clock     *core.Signal[string]
	padTick   *core.Signal[int]
	gpuStatus *core.Signal[string]

	dragging   bool
	lastMouse  core.Point
	dragYaw    float32
	dragPitch  float32
	wasVisible bool
}

// newPlay loads the square and builds its view, returning the play so tests can watch it.
func newPlay(cx *core.Scope, attractMode bool) (*play, core.Node) {
	cx.SetTitle(gameProject.Title())
	t, err := loadTown(projectFiles)
	if err != nil {
		return nil, errorView(err)
	}
	fx, err := loadEffects(projectFiles)
	if err != nil {
		return nil, errorView(err)
	}
	touch, err := input.NewTouchControls(cx, touchLayout)
	if err != nil {
		return nil, errorView(err)
	}
	p := &play{
		env:       cx.Env(),
		town:      t,
		fx:        fx,
		actions:   newActions(cx),
		touch:     touch,
		recording: attractMode,
		attractOn: core.NewSignal(cx, false),
		hudOn:     core.NewSignal(cx, !attractMode),
		clock:     core.NewSignal(cx, formatClock(t.Hour)),
		padTick:   core.NewSignal(cx, 0),
		gpuStatus: core.NewSignal(cx, ""),
	}
	p.touch.BindActions(p.actions)
	p.touch.Haptics = input.NewHaptics(cx)
	if attractMode {
		p.setAttract(true)
		for range attractStartStep() {
			p.town.stepAttract(p.attract, time.Second/stepRate)
		}
	}
	p.loop = &gameloop.Loop{
		Rate:   stepRate,
		Update: p.update,
		Draw: func(alpha float64) {
			p.alpha = float32(alpha)
			if visible := p.touch.Visible(); visible || p.wasVisible {
				p.wasVisible = visible
				p.padTick.Update(func(n int) int { return n + 1 })
			}
		},
	}
	p.loop.Run(cx)
	if bridge, err := mcp.Attach(cx, mcp.Config{Actions: p.actions, Loop: p.loop, Scene3D: t.World}); err == nil {
		_ = mcp3d.Attach(bridge, mcp3d.Config{Scene: t.World, Built: t.Level})
	}
	return p, p.view(cx)
}

// newActions binds the keyboard and a game controller.
func newActions(cx *core.Scope) *input.Actions {
	a := input.NewActions()
	a.Bind("left", input.Key("a"), input.Key("left"))
	a.Bind("right", input.Key("d"), input.Key("right"))
	a.Bind("forward", input.Key("w"), input.Key("up"))
	a.Bind("back", input.Key("s"), input.Key("down"))
	a.BindAxis(axisMoveX, "left", "right")
	a.BindAxis(axisMoveY, "back", "forward")
	a.Bind("look_left", input.Key("j"))
	a.Bind("look_right", input.Key("l"))
	a.Bind("look_down", input.Key("k"))
	a.Bind("look_up", input.Key("i"))
	a.BindAxis(axisLookX, "look_left", "look_right")
	a.BindAxis(axisLookY, "look_down", "look_up")
	a.BindGamepadAxis(axisPadMoveX, gamepad.AxisLeftX, input.GamepadAxisOptions{})
	a.BindGamepadAxis(axisPadMoveY, gamepad.AxisLeftY, input.GamepadAxisOptions{Invert: true})
	a.BindGamepadAxis(axisPadLookX, gamepad.AxisRightX, input.GamepadAxisOptions{})
	a.BindGamepadAxis(axisPadLookY, gamepad.AxisRightY, input.GamepadAxisOptions{Invert: true})
	a.Bind(actSprint, input.Key("shift"), input.GamepadButton(gamepad.ButtonSouth), input.GamepadButton(gamepad.ButtonLeftStick))
	a.Bind(actEarlier, input.Key("q"), input.GamepadButton(gamepad.ButtonLB))
	a.Bind(actLater, input.Key("e"), input.GamepadButton(gamepad.ButtonRB))
	a.Bind(actAttract, input.Key("v"), input.GamepadButton(gamepad.ButtonStart))
	a.Bind(actHUD, input.Key("h"), input.GamepadButton(gamepad.ButtonSelect))
	a.Bind(actReset, input.Key("r"), input.GamepadButton(gamepad.ButtonNorth))
	a.WatchKeys(cx)
	a.WatchGamepads(cx)
	return a
}

// readControls turns this step's input into the town's controls.
func (p *play) readControls() controls {
	a := p.actions
	c := controls{
		moveX:  float32(clamp1(a.Axis(axisMoveX) + a.Axis(axisPadMoveX))),
		moveY:  float32(clamp1(a.Axis(axisMoveY) + a.Axis(axisPadMoveY))),
		lookX:  float32(clamp1(a.Axis(axisLookX) + a.Axis(axisPadLookX))),
		lookY:  float32(clamp1(a.Axis(axisLookY) + a.Axis(axisPadLookY))),
		sprint: a.Pressed(actSprint),
	}
	if a.Pressed(actLater) {
		c.timeScale += hoursPerSecond
	}
	if a.Pressed(actEarlier) {
		c.timeScale -= hoursPerSecond
	}
	return c
}

// update runs one fixed step.
func (p *play) update(dt time.Duration) {
	a := p.actions
	a.Step()
	p.touch.Update(dt)
	if a.JustPressed(actHUD) {
		p.hudOn.Set(!p.hudOn.GetUntracked())
	}
	if a.JustPressed(actAttract) {
		p.setAttract(p.attract == nil)
	}
	c := p.readControls()
	c.lookX += p.dragYaw
	c.lookY += p.dragPitch
	p.dragYaw, p.dragPitch = 0, 0
	active := c.moveX != 0 || c.moveY != 0 || c.lookX != 0 || c.lookY != 0 || c.timeScale != 0
	if p.attract != nil {
		if active && !p.recording {
			p.setAttract(false)
		} else {
			p.town.stepAttract(p.attract, dt)
			p.render.stepEffects(p.town, dt)
			p.syncClock()
			return
		}
	}
	if a.JustPressed(actReset) {
		p.town.reset()
	}
	if active {
		p.idle = 0
	} else if p.idle += dt; p.idle >= idleAttract {
		p.setAttract(true)
		return
	}
	p.town.step(c, dt)
	p.render.stepEffects(p.town, dt)
	p.syncClock()
}

// setAttract starts or stops the attract mode.
func (p *play) setAttract(on bool) {
	p.idle = 0
	if on {
		p.attract = &attract{}
		p.town.startAttract(p.attract)
		p.attractOn.Set(true)
		p.touch.Reset()
		return
	}
	p.attract = nil
	p.recording = false
	p.attractOn.Set(false)
	p.town.reset()
}

// syncClock shows the town's hour on the HUD.
func (p *play) syncClock() {
	if s := formatClock(p.town.Hour); s != p.clock.GetUntracked() {
		p.clock.Set(s)
	}
}

// camera is the shot for a frame of aspect width over height.
func (p *play) camera(aspect float32) scene3d.Camera {
	if p.attract != nil {
		// The take is drawn at its fixed steps rather than between them, so a recording of it never depends on the display's timing.
		return attractCamera(p.attract.progress(), aspect)
	}
	return p.town.camera(p.alpha, aspect)
}

func (p *play) onMouseDown(ev core.MouseButtonEvent) {
	if ev.Button == core.MouseButtonLeft {
		p.dragging, p.lastMouse = true, ev.Position
	}
}

func (p *play) onMouseMove(ev core.MouseEvent) {
	if p.dragging && ev.PressedButton != core.MouseButtonLeft {
		p.dragging = false
	}
	if !p.dragging {
		return
	}
	// The drag is spread over the next step as if it were a stick held for one step.
	p.dragYaw += float32(ev.Position.X-p.lastMouse.X) * dragLook * stepRate / cameraTurnRate
	p.dragPitch += float32(ev.Position.Y-p.lastMouse.Y) * dragLook * stepRate / cameraTurnRate / 0.6
	p.lastMouse = ev.Position
}

func (p *play) onMouseUp(ev core.MouseButtonEvent) {
	if ev.Button == core.MouseButtonLeft {
		p.dragging = false
	}
}

func (p *play) view(cx *core.Scope) core.Node {
	root := core.View{
		TestID:      "showcase-view",
		Style:       core.Style{FlexGrow: 1, FlexShrink: core.Shrink(1), Background: core.RGB(0x101828), Overflow: core.Hidden},
		OnMouseDown: p.onMouseDown,
		OnMouseMove: p.onMouseMove,
		OnMouseUp:   p.onMouseUp,
		OnLayout:    func(b core.Bounds) { p.touch.Resize(b.Size, core.Untracked(cx, p.env.SafeArea)) },
		Children: []core.Node{
			gpu.View(cx, gpu.ViewProps{
				TestID:          "showcase-gpu",
				DepthFormat:     gpu.FormatDepth24Plus,
				RetainResources: true,
				Style:           fill(),
				OnReady: func(dev *gpu.Device) {
					w, h := dev.SurfaceSize()
					if err := p.render.setup(cx, dev, p.town, p.fx, w, h); err != nil {
						p.gpuStatus.Set(fmt.Sprintf("The 3D view could not start: %v", err))
						return
					}
					p.gpuStatus.Set("")
				},
				OnFrame: func(frame *gpu.Frame) {
					w, h := frame.Size()
					if w <= 0 || h <= 0 {
						return
					}
					if err := p.render.draw(frame, p.town, p.camera(float32(w)/float32(h))); err != nil {
						p.gpuStatus.Set(fmt.Sprintf("The 3D view stopped drawing: %v", err))
					}
				},
				OnError: func(err gpu.Error) {
					if err.Code == gpu.ErrUnsupported {
						p.gpuStatus.Set("This device has no GPU the 3D view can draw with.")
						return
					}
					p.gpuStatus.Set(fmt.Sprintf("GPU error: %v", err))
				},
			}),
			core.View{PointerEvents: core.PointerEventsNone, Style: fill(), Children: []core.Node{core.Canvas{
				TestID: "touch-controls",
				Label:  "Touch controls",
				Style:  fill(),
				Draw: func(d *core.Drawing, size core.Size) {
					_ = p.padTick.Get()
					p.touch.Resize(size, p.env.SafeArea())
					if !p.attractOn.Get() {
						p.touch.Draw(d)
					}
				},
			}}},
			p.hudView(),
		},
	}
	p.actions.Attach(&root)
	p.touch.Attach(&root)
	return root
}

// hudView is the title and clock at the top left and the controls along the bottom, hidden with H and during a recording.
func (p *play) hudView() core.Node {
	panel := core.Style{Background: core.RGBA(0x0b1020, 0.62), CornerRadius: 10, Padding: core.Symmetric(8, 12), Gap: 2}
	text := func(id string, content func() string, size core.Points, color core.Color, weight core.FontWeight) core.Node {
		return core.Text{TestID: id, ContentFunc: content, Style: core.Style{Color: color, FontSize: size, FontWeight: weight, FontVariant: core.FontTabularNums}}
	}
	return core.Show{When: p.hudOn.Get, Then: func(*core.Scope) core.Node {
		return core.View{
			PointerEvents: core.PointerEventsNone,
			Style:         core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0), Padding: core.All(14), PaddingEnv: core.EnvAll(core.EnvSafeArea), JustifyContent: core.JustifySpaceBetween},
			Children: []core.Node{
				core.View{Style: core.Style{Direction: core.Row, JustifyContent: core.JustifySpaceBetween, AlignItems: core.AlignStart}, Children: []core.Node{
					core.View{Style: panel, Children: []core.Node{
						text("hud-title", func() string { return "Lantern Square" }, 15, core.RGB(0xfde68a), core.FontWeightBold),
						text("hud-clock", p.clock.Get, 22, core.RGB(0xf8fafc), core.FontWeightSemibold),
					}},
					core.Show{When: p.attractOn.Get, Then: func(*core.Scope) core.Node {
						return core.View{Style: panel, Children: []core.Node{text("hud-attract", func() string { return "Attract mode" }, 13, core.RGB(0xcbd5e1), core.FontWeightSemibold)}}
					}},
				}},
				core.Dynamic(func(*core.Scope) core.Node {
					if msg := p.gpuStatus.Get(); msg != "" {
						return core.View{Style: panel, Children: []core.Node{text("gpu-status", func() string { return msg }, 13, core.RGB(0xfca5a5), core.FontWeightNormal)}}
					}
					return core.View{Style: core.Style{AlignSelf: core.AlignStart, Background: panel.Background, CornerRadius: 8, Padding: core.Symmetric(5, 10)}, Children: []core.Node{
						text("hud-hint", func() string {
							return "WASD / left stick: walk · Shift / A: run · drag, IJKL / right stick: camera · Q E / LB RB: time · V / Start: attract · H: HUD"
						}, 11, core.RGB(0xcbd5e1), core.FontWeightNormal),
					}}
				}),
			},
		}
	}}
}

// errorView reports content that failed to load, which the tests keep from happening in a shipped game.
func errorView(err error) core.Node {
	return core.View{
		Style: core.Style{FlexGrow: 1, Background: core.RGB(0x101828), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter, Padding: core.All(24)},
		Children: []core.Node{core.Text{
			TestID:  "load-error",
			Content: err.Error(),
			Style:   core.Style{Color: core.RGB(0xfca5a5), FontSize: 14},
		}},
	}
}

func fill() core.Style {
	return core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(0), Bottom: core.Pt(0), Left: core.Pt(0)}
}

func clamp1(v float64) float64 { return math.Max(-1, math.Min(1, v)) }
