package project

import (
	"errors"
	"fmt"
	"io/fs"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/online/eos"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/screen"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// SteamDeckWidth and SteamDeckHeight are the Steam Deck's native 16:10 display dimensions in points.
const (
	SteamDeckWidth  core.Points = 1280
	SteamDeckHeight core.Points = 800
)

// Title returns the window's title: Window.Title, or Name when it is empty.
func (f *File) Title() string {
	if f == nil {
		return ""
	}
	if f.Window.Title != "" {
		return f.Window.Title
	}
	return f.Name
}

// WindowSize returns the main window's starting content size, as nsgo.WindowSize takes it: nsgo.WindowSize(f.WindowSize()).
func (f *File) WindowSize() (width, height core.Points) {
	if f == nil {
		return 0, 0
	}
	return core.Points(f.Window.Width), core.Points(f.Window.Height)
}

// WindowSizeFor returns the starting content size for the runtime environment: 1280x800 (SteamDeckWidth by SteamDeckHeight) when steamDeck is true, or WindowSize otherwise.
func (f *File) WindowSizeFor(steamDeck bool) (width, height core.Points) {
	if steamDeck {
		return SteamDeckWidth, SteamDeckHeight
	}
	return f.WindowSize()
}

// WindowConstraints returns the main window's size limits and whether the user may resize it, as nsgo.WindowConstraints takes them.
func (f *File) WindowConstraints() core.WindowConstraints {
	if f == nil {
		return core.WindowConstraints{}
	}
	w := f.Window
	return core.WindowConstraints{
		MinWidth:  core.Points(w.MinWidth),
		MinHeight: core.Points(w.MinHeight),
		MaxWidth:  core.Points(w.MaxWidth),
		MaxHeight: core.Points(w.MaxHeight),
		NoResize:  w.Resizable != nil && !*w.Resizable,
	}
}

// WindowConstraintsFor returns the window constraints for the runtime environment. When steamDeck is true, NoResize is cleared and min/max bounds are relaxed as needed so the window can fill 1280x800 fullscreen on a Steam Deck.
func (f *File) WindowConstraintsFor(steamDeck bool) core.WindowConstraints {
	c := f.WindowConstraints()
	if !steamDeck {
		return c
	}
	c.NoResize = false
	if c.MinWidth > SteamDeckWidth {
		c.MinWidth = SteamDeckWidth
	}
	if c.MinHeight > SteamDeckHeight {
		c.MinHeight = SteamDeckHeight
	}
	if c.MaxWidth > 0 && c.MaxWidth < SteamDeckWidth {
		c.MaxWidth = SteamDeckWidth
	}
	if c.MaxHeight > 0 && c.MaxHeight < SteamDeckHeight {
		c.MaxHeight = SteamDeckHeight
	}
	return c
}

// Fullscreen reports the requested startup fullscreen state, or false when the project leaves it at the platform default.
func (f *File) Fullscreen() bool {
	return f != nil && f.Window.Fullscreen != nil && *f.Window.Fullscreen
}

// FullscreenFor reports whether the window should start in fullscreen for the runtime environment: the explicit window.fullscreen setting when set in game.yaml, or steamDeck when omitted (defaulting to fullscreen on a Steam Deck and windowed elsewhere).
func (f *File) FullscreenFor(steamDeck bool) bool {
	if f != nil && f.Window.Fullscreen != nil {
		return *f.Window.Fullscreen
	}
	return steamDeck
}

// ApplyWindow applies the project's startup window policy to cx for the runtime environment. When steamDeck is true, it relaxes conflicting window constraints if needed and sets the window content size to 1280x800. Whenever FullscreenFor(steamDeck) is true, it requests fullscreen via cx.SetFullScreen(true).
func (f *File) ApplyWindow(cx *core.Scope, steamDeck bool) {
	if cx == nil {
		return
	}
	if steamDeck {
		base := f.WindowConstraints()
		deck := f.WindowConstraintsFor(true)
		if deck != base {
			cx.SetWindowConstraints(deck)
		}
		w, h := f.WindowSizeFor(true)
		cx.SetWindowFrame(core.WindowFrame{Width: w, Height: h})
	}
	if f.FullscreenFor(steamDeck) {
		cx.SetFullScreen(true)
	}
}

// Appearance returns the appearance the app starts in, as nsgo.Appearance takes it: core.AppearanceSystem when Window.Appearance is empty.
func (f *File) Appearance() core.Appearance {
	switch f.Window.Appearance {
	case "light":
		return core.AppearanceLight
	case "dark":
		return core.AppearanceDark
	default:
		return core.AppearanceSystem
	}
}

// TitleBar returns the desktop title bar style for nsgo.WindowTitleBar. Game projects hide the system title bar by default; "system" restores it.
func (f *File) TitleBar() core.TitleBarStyle {
	if f != nil && f.Window.TitleBar == "system" {
		return core.TitleBarDefault
	}
	return core.TitleBarHidden
}

// Viewport returns the screen.Viewport of the virtual resolution, and false without a Display.
func (f *File) Viewport() (screen.Viewport, bool) {
	d := f.Display
	if d == nil {
		return screen.Viewport{}, false
	}
	v := screen.Viewport{Width: d.Width, Height: d.Height, IntegerScale: d.IntegerScale, PixelSnap: d.PixelSnap}
	switch d.Mode {
	case "fill":
		v.Mode = screen.ModeFill
	case "stretch":
		v.Mode = screen.ModeStretch
	case "expand":
		v.Mode = screen.ModeExpand
	default:
		v.Mode = screen.ModeFit
	}
	if d.BarColor != "" {
		// Validate accepted the color, so it parses.
		v.BarColor, _ = csscolor.Parse(d.BarColor)
	}
	return v, true
}

// BindInput binds every action with bindings, mapping context, axis, motion axis, gamepad axis and 2D vector of the input map into a, replacing a's bindings of the same names and leaving others, such as ones the game binds in code, as they are.
// When any action declares an Assist block, BindInput also registers each declared action's input.ActionAssist on a so undeclared actions (such as menu controls) are never latched by player assists.
func (f *File) BindInput(a *input.Actions) {
	if f.Input == nil {
		return
	}
	hasAssistDecls := false
	for _, act := range f.Input.Actions {
		if act.Assist != nil {
			hasAssistDecls = true
		}
		if len(act.Bindings) == 0 {
			continue
		}
		if actionHasBindingMeta(act.Bindings) {
			a.BindAction(act.Name, actionBindingsFromProject(act.Bindings)...)
		} else {
			inputs := make([]input.Input, len(act.Bindings))
			for i, b := range act.Bindings {
				inputs[i] = b.Input()
			}
			a.Bind(act.Name, inputs...)
		}
	}
	for _, ctx := range f.Input.Contexts {
		ic := input.InputContext{
			Name:     ctx.Name,
			Priority: ctx.Priority,
		}
		for _, act := range ctx.Actions {
			if act.Assist != nil {
				hasAssistDecls = true
			}
			if len(act.Bindings) == 0 {
				continue
			}
			if actionHasBindingMeta(act.Bindings) {
				if ic.ActionBindings == nil {
					ic.ActionBindings = make(map[string][]input.ActionBinding)
				}
				ic.ActionBindings[act.Name] = actionBindingsFromProject(act.Bindings)
			} else {
				if ic.Bindings == nil {
					ic.Bindings = make(map[string][]input.Input)
				}
				inputs := make([]input.Input, len(act.Bindings))
				for i, b := range act.Bindings {
					inputs[i] = b.Input()
				}
				ic.Bindings[act.Name] = inputs
			}
		}
		a.PushContext(ic)
		if ctx.Enabled != nil && !*ctx.Enabled {
			a.SetContextEnabled(ctx.Name, false)
		}
	}
	if hasAssistDecls {
		hasExplicitAssist := make(map[string]bool)
		applyAssist := func(act Action) {
			if act.Assist == nil && hasExplicitAssist[act.Name] {
				return
			}
			var spec input.ActionAssist
			if act.Assist != nil {
				hasExplicitAssist[act.Name] = true
				spec = input.ActionAssist{
					Toggle:   act.Assist.Toggle,
					Mash:     act.Assist.Mash,
					MashRate: act.Assist.MashRate,
				}
			}
			a.SetActionAssist(act.Name, spec)
		}
		for _, act := range f.Input.Actions {
			applyAssist(act)
		}
		for _, ctx := range f.Input.Contexts {
			for _, act := range ctx.Actions {
				applyAssist(act)
			}
		}
	}
	for _, ax := range f.Input.Axes {
		a.BindAxis(ax.Name, ax.Negative, ax.Positive)
	}
	for _, m := range f.Input.MotionAxes {
		a.BindMotionAxis(m.Name, motionAxis(m.Axis), input.MotionAxisOptions{
			DeadZone:    m.DeadZone,
			Sensitivity: m.Sensitivity,
			MaxRange:    m.MaxRange,
			Smoothing:   m.Smoothing,
			Invert:      m.Invert,
		})
	}
	for _, g := range f.Input.GamepadAxes {
		a.BindGamepadAxis(g.Name, gamepadAxis(g.Axis), input.GamepadAxisOptions{
			DeadZone:    g.DeadZone,
			Axial:       g.Axial,
			Sensitivity: g.Sensitivity,
			Invert:      g.Invert,
		})
	}
	for _, v := range f.Input.Vectors {
		raw := v.Normalize != nil && !*v.Normalize
		if v.Left == "" && v.Right == "" && v.Up == "" && v.Down == "" && v.Stick == "" && len(v.Modifiers) == 0 {
			a.BindVector(v.Name, input.VectorBinding{X: v.X, Y: v.Y, Raw: raw})
		} else {
			a.BindVectorSpec(v.Name, v.Spec())
		}
	}
}

func actionHasBindingMeta(list []Binding) bool {
	for _, b := range list {
		if b.Trigger != nil || len(b.Modifiers) > 0 {
			return true
		}
	}
	return false
}

func actionBindingsFromProject(list []Binding) []input.ActionBinding {
	out := make([]input.ActionBinding, len(list))
	for i, b := range list {
		out[i] = b.ActionBinding()
	}
	return out
}

// ActionBinding returns b as an input.ActionBinding including any Trigger and Modifiers.
func (b Binding) ActionBinding() input.ActionBinding {
	ab := input.ActionBinding{Input: b.Input()}
	if b.Trigger != nil {
		t := b.Trigger.Spec()
		ab.Trigger = &t
	}
	if len(b.Modifiers) > 0 {
		ab.Modifiers = modifiersToInput(b.Modifiers)
	}
	return ab
}

// Spec returns t as an input.TriggerSpec.
func (t Trigger) Spec() input.TriggerSpec {
	return input.TriggerSpec{
		Kind:           input.TriggerKind(t.Kind),
		TimeMillis:     t.Time,
		IntervalMillis: t.Interval,
		With:           t.With,
	}
}

// InputModifier returns m as an input.Modifier.
func (m Modifier) InputModifier() input.Modifier {
	return input.Modifier{
		Kind:  input.ModifierKind(m.Kind),
		Scale: m.Scale,
		X:     m.X,
		Y:     m.Y,
	}
}

func modifiersToInput(list []Modifier) []input.Modifier {
	if len(list) == 0 {
		return nil
	}
	out := make([]input.Modifier, len(list))
	for i, m := range list {
		out[i] = m.InputModifier()
	}
	return out
}

// Spec returns v as an input.VectorSpec.
func (v Vector) Spec() input.VectorSpec {
	var stick input.GamepadStick
	switch v.Stick {
	case "left":
		stick = input.GamepadStickLeft
	case "right":
		stick = input.GamepadStickRight
	}
	return input.VectorSpec{
		X:     v.X,
		Y:     v.Y,
		Left:  v.Left,
		Right: v.Right,
		Up:    v.Up,
		Down:  v.Down,
		Stick: stick,
		StickOptions: input.GamepadAxisOptions{
			DeadZone:    v.DeadZone,
			Axial:       v.Axial,
			Sensitivity: v.Sensitivity,
		},
		InvertX:   v.InvertX,
		InvertY:   v.InvertY,
		Raw:       v.Normalize != nil && !*v.Normalize,
		Modifiers: modifiersToInput(v.Modifiers),
	}
}

// Input returns b as an input.Input; a Binding Validate refused returns the zero Input, which is never active.
func (b Binding) Input() input.Input {
	var region core.Bounds
	if b.Region != nil {
		region = b.Region.Bounds()
	}
	switch b.Kind {
	case KindTouchRegion:
		return input.TouchRegion(region)
	case KindMouseButton:
		return input.MouseButton(mouseButton(b.Button))
	case KindMouseRegion:
		return input.MouseRegion(region, mouseButton(b.Button))
	case KindKey:
		if b.Key == "" {
			return input.Input{}
		}
		return input.Key(b.Key)
	case KindKeyCode:
		if b.Code == "" {
			return input.Input{}
		}
		return input.KeyCode(b.Code)
	case KindGamepadButton:
		btn, ok := gamepadButton(b.Button)
		if !ok {
			return input.Input{}
		}
		return input.GamepadButton(btn)
	default:
		return input.Input{}
	}
}

// Region returns the first region bound to action, as a game draws its on-screen control there, and false when the action has no region binding.
func (f *File) Region(action string) (core.Bounds, bool) {
	if f.Input == nil {
		return core.Bounds{}, false
	}
	for _, act := range f.Input.Actions {
		if act.Name != action {
			continue
		}
		for _, b := range act.Bindings {
			if b.Region != nil {
				return b.Region.Bounds(), true
			}
		}
	}
	for _, ctx := range f.Input.Contexts {
		for _, act := range ctx.Actions {
			if act.Name != action {
				continue
			}
			for _, b := range act.Bindings {
				if b.Region != nil {
					return b.Region.Bounds(), true
				}
			}
		}
	}
	return core.Bounds{}, false
}

func mouseButton(s string) core.MouseButton {
	switch s {
	case "left":
		return core.MouseButtonLeft
	case "right":
		return core.MouseButtonRight
	case "middle":
		return core.MouseButtonMiddle
	case "back":
		return core.MouseButtonBack
	case "forward":
		return core.MouseButtonForward
	default:
		return core.MouseButtonNone
	}
}

func motionAxis(s string) input.MotionAxis {
	switch s {
	case "tiltX":
		return input.TiltX
	case "tiltY":
		return input.TiltY
	case "tiltZ":
		return input.TiltZ
	case "gyroX":
		return input.GyroX
	case "gyroY":
		return input.GyroY
	case "gyroZ":
		return input.GyroZ
	default:
		return input.MotionAxisNone
	}
}

func gamepadButton(s string) (gamepad.Button, bool) {
	switch s {
	case "south":
		return gamepad.ButtonSouth, true
	case "east":
		return gamepad.ButtonEast, true
	case "west":
		return gamepad.ButtonWest, true
	case "north":
		return gamepad.ButtonNorth, true
	case "leftShoulder":
		return gamepad.ButtonLB, true
	case "rightShoulder":
		return gamepad.ButtonRB, true
	case "leftTrigger":
		return gamepad.ButtonLT, true
	case "rightTrigger":
		return gamepad.ButtonRT, true
	case "back":
		return gamepad.ButtonBack, true
	case "start":
		return gamepad.ButtonStart, true
	case "leftStick":
		return gamepad.ButtonLeftStick, true
	case "rightStick":
		return gamepad.ButtonRightStick, true
	case "dpadUp":
		return gamepad.ButtonDPadUp, true
	case "dpadDown":
		return gamepad.ButtonDPadDown, true
	case "dpadLeft":
		return gamepad.ButtonDPadLeft, true
	case "dpadRight":
		return gamepad.ButtonDPadRight, true
	case "home":
		return gamepad.ButtonHome, true
	default:
		return 0, false
	}
}

func gamepadAxis(s string) gamepad.Axis {
	switch s {
	case "leftX":
		return gamepad.AxisLeftX
	case "leftY":
		return gamepad.AxisLeftY
	case "rightX":
		return gamepad.AxisRightX
	case "rightY":
		return gamepad.AxisRightY
	default:
		return gamepad.Axis(gamepad.AxisCount)
	}
}

// ConfigureMixer gives m the default master volume, global voice budget, each bus's default volume and DSP chain, shared concurrency groups, and bus ducking rules. Volumes the player kept in storage win over the defaults. A bus without effects leaves the chain the game set in code, as BindInput leaves the bindings of an action without any.
func (f *File) ConfigureMixer(m *sound.Mixer) {
	if f.Audio == nil {
		return
	}
	if f.Audio.Master != nil {
		m.SetDefaultMaster(*f.Audio.Master)
	}
	if f.Audio.MaxVoices > 0 {
		m.SetMaxVoices(f.Audio.MaxVoices)
	}
	for _, b := range f.Audio.Buses {
		if b.Volume != nil {
			m.SetDefaultVolume(b.Name, *b.Volume)
		}
		if len(b.Effects) > 0 {
			m.SetGroupEffects(b.Name, b.Chain()...)
		}
	}
	for _, c := range f.Audio.Concurrency {
		m.SetConcurrencyGroup(c.Name, c.SoundGroup())
	}
	if len(f.Audio.Duck) > 0 {
		rules := make([]sound.BusDuckRule, len(f.Audio.Duck))
		for i, d := range f.Audio.Duck {
			rules[i] = d.Rule()
		}
		m.SetBusDucking(rules...)
	}
}

// LoadImpulseResponses reads the impulse response file of every convolution effect in audio.buses from fsys, the project's file system, so ConfigureMixer and ConfigureSoftwareMixer can install those effects; Check calls it. It stops at the first file that is missing or unreadable and returns a *loaderr.Error whose Field is that effect's convolution.ir.
func (f *File) LoadImpulseResponses(fsys fs.FS) error {
	if f == nil || f.Audio == nil {
		return nil
	}
	for i := range f.Audio.Buses {
		b := &f.Audio.Buses[i]
		for j := range b.Effects {
			c := b.Effects[j].Convolution
			if c == nil {
				continue
			}
			ir, err := sound.LoadImpulseResponse(fsys, c.IR)
			if err != nil {
				fix := "export the impulse response as a mono or stereo PCM or float WAV of at most 10 seconds"
				if errors.Is(err, fs.ErrNotExist) {
					fix = fmt.Sprintf("add the impulse response at %s or set convolution.ir to an existing WAV file", c.IR)
				}
				return loaderr.Errorf(fmt.Sprintf("audio.buses[%d].effects[%d].convolution.ir", i, j), fix, "project: audio bus %q effect %d: %w", b.Name, j, err)
			}
			c.ir = ir
		}
	}
	return nil
}

// ConfigureSoftwareMixer installs each declared audio bus's stateful effect chain (including sidechain compressors and lookahead limiters) on m.
func (f *File) ConfigureSoftwareMixer(m *sound.SoftwareMixer) {
	if f == nil || f.Audio == nil || m == nil {
		return
	}
	for _, b := range f.Audio.Buses {
		m.SetBusEffects(b.Name, b.Chain())
	}
}

// SoundGroup converts c into a sound.ConcurrencyGroup.
func (c ConcurrencyGroup) SoundGroup() sound.ConcurrencyGroup {
	g := sound.ConcurrencyGroup{
		Max:       c.Max,
		Resolve:   concurrencyResolve(c.Resolve),
		Scope:     concurrencyScope(c.Scope),
		Retrigger: c.Retrigger,
		StealFade: c.StealFade,
	}
	if c.Duck != nil {
		g.Duck = sound.DuckEnvelope{
			Amount:  c.Duck.Amount,
			Attack:  c.Duck.Attack,
			Release: c.Duck.Release,
		}
	}
	return g
}

// Rule converts d into a sound.BusDuckRule.
func (d BusDuck) Rule() sound.BusDuckRule {
	return sound.BusDuckRule{
		Bus:     d.Bus,
		By:      d.By,
		Amount:  d.Amount,
		Attack:  d.Attack,
		Release: d.Release,
	}
}

func concurrencyResolve(s string) sound.ConcurrencyResolve {
	switch s {
	case "oldest":
		return sound.ResolveOldest
	case "farthest":
		return sound.ResolveFarthest
	case "quietest":
		return sound.ResolveQuietest
	case "lowestPriority":
		return sound.ResolveLowestPriority
	default:
		return sound.ResolveRefuse
	}
}

func concurrencyScope(s string) sound.ConcurrencyScope {
	switch s {
	case "owner":
		return sound.ScopeOwner
	default:
		return sound.ScopeGlobal
	}
}

// Chain returns the bus's effects as a sound.EffectChain, nil without any.
func (b Bus) Chain() sound.EffectChain {
	if len(b.Effects) == 0 {
		return nil
	}
	chain := make(sound.EffectChain, 0, len(b.Effects))
	for _, e := range b.Effects {
		if fx := e.BusEffect(); fx != nil {
			chain = append(chain, fx)
		}
	}
	return chain
}

// distortionShapeByName maps the distortion shapes game.yaml may name onto sound's.
var distortionShapeByName = map[string]sound.DistortionShape{
	"clip": sound.DistortionClip,
	"tanh": sound.DistortionTanh,
	"fold": sound.DistortionFold,
}

// eqBandKindByName maps the EQ band kinds game.yaml may name onto sound's.
var eqBandKindByName = map[string]sound.EQBandKind{
	"":          sound.EQBandPeaking,
	"peaking":   sound.EQBandPeaking,
	"lowShelf":  sound.EQBandLowShelf,
	"highShelf": sound.EQBandHighShelf,
}

// BusEffect returns e as a sound.BusEffect, nil when no field is set or e is a convolution whose impulse response File.LoadImpulseResponses has not read.
func (e Effect) BusEffect() sound.BusEffect {
	switch {
	case e.LowPass != nil:
		return sound.LowPass(e.LowPass.CutoffHz, e.LowPass.Q)
	case e.HighPass != nil:
		return sound.HighPass(e.HighPass.CutoffHz, e.HighPass.Q)
	case e.Delay != nil:
		return sound.Delay(e.Delay.Time, e.Delay.Feedback, e.Delay.Wet)
	case e.Reverb != nil:
		return sound.Reverb(e.Reverb.RoomSize, e.Reverb.Damping, e.Reverb.Wet)
	case e.Convolution != nil:
		if e.Convolution.ir == nil {
			return nil
		}
		return sound.Convolution(e.Convolution.ir, e.Convolution.Wet)
	case e.Gain != nil:
		return sound.Gain(e.Gain.Factor)
	case e.Bitcrush != nil:
		return sound.Bitcrush(e.Bitcrush.Bits, e.Bitcrush.Downsample)
	case e.BandPass != nil:
		return sound.BandPass(e.BandPass.Hz, e.BandPass.Q)
	case e.Notch != nil:
		return sound.Notch(e.Notch.Hz, e.Notch.Q)
	case e.PeakingEQ != nil:
		return sound.PeakingEQ(e.PeakingEQ.Hz, e.PeakingEQ.GainDB, e.PeakingEQ.Q)
	case e.LowShelf != nil:
		return sound.LowShelf(e.LowShelf.Hz, e.LowShelf.GainDB, e.LowShelf.Q)
	case e.HighShelf != nil:
		return sound.HighShelf(e.HighShelf.Hz, e.HighShelf.GainDB, e.HighShelf.Q)
	case e.EQ != nil:
		bands := make([]sound.EQBand, len(e.EQ.Bands))
		for i, b := range e.EQ.Bands {
			bands[i] = sound.EQBand{Hz: b.Hz, GainDB: b.GainDB, Q: b.Q, Kind: eqBandKindByName[b.Kind]}
		}
		return sound.EQ(bands...)
	case e.Compressor != nil:
		if e.Compressor.Sidechain != "" {
			return sound.SidechainCompressor(e.Compressor.ThresholdDB, e.Compressor.Ratio, e.Compressor.AttackMs, e.Compressor.ReleaseMs, e.Compressor.Sidechain)
		}
		return sound.Compressor(e.Compressor.ThresholdDB, e.Compressor.Ratio, e.Compressor.AttackMs, e.Compressor.ReleaseMs)
	case e.Limiter != nil:
		if e.Limiter.ReleaseMs > 0 {
			return sound.LookaheadLimiter(e.Limiter.CeilingDB, e.Limiter.ReleaseMs)
		}
		return sound.Limiter(e.Limiter.CeilingDB)
	case e.Distortion != nil:
		return sound.Distortion(distortionShapeByName[e.Distortion.Shape], e.Distortion.DriveDB, e.Distortion.Mix)
	case e.Chorus != nil:
		return sound.Chorus(e.Chorus.RateHz, e.Chorus.DepthMs, e.Chorus.Mix)
	case e.Phaser != nil:
		return sound.Phaser(e.Phaser.RateHz, e.Phaser.Mix, e.Phaser.Feedback)
	case e.PitchShift != nil:
		return sound.PitchShift(e.PitchShift.Semitones)
	case e.Panner != nil:
		return sound.Panner(e.Panner.Pan)
	case e.StereoWidth != nil:
		return sound.StereoWidth(e.StereoWidth.Width)
	case e.Custom != nil:
		fx, err := sound.BuildEffect(e.Custom.Type, e.Custom.Params)
		if err != nil {
			return nil
		}
		return fx
	default:
		return nil
	}
}

// Loaded holds the autoloaded scenes and resources of a project.
type Loaded struct {
	// MainScene is the name of the scene the game starts in, empty when the project names none.
	MainScene string
	// Scenes are the parsed and validated autoloaded scenes by name.
	Scenes map[string]*sceneformat.SceneDoc
	// Resources are the autoloaded resources' bytes by name.
	Resources map[string][]byte
}

// Main returns the main scene, nil when the project names none.
func (l *Loaded) Main() *sceneformat.SceneDoc {
	if l == nil || l.MainScene == "" {
		return nil
	}
	return l.Scenes[l.MainScene]
}

// LoadAutoloads reads every autoloaded scene and resource from fsys, the project root, parsing and validating the scenes. It fails on the first file that is missing or, for a scene, invalid.
func (f *File) LoadAutoloads(fsys fs.FS) (*Loaded, error) {
	l := &Loaded{Scenes: map[string]*sceneformat.SceneDoc{}, Resources: map[string][]byte{}}
	if f.Autoload == nil {
		return l, nil
	}
	l.MainScene = f.Autoload.MainScene
	for _, s := range f.Autoload.Scenes {
		data, err := fs.ReadFile(fsys, s.Path)
		if err != nil {
			return nil, fmt.Errorf("project: autoload scene %q: %w", s.Name, err)
		}
		doc, err := sceneformat.ParseWith(data, sceneformat.ParseOptions{
			File:             s.Path,
			PhysicsLayers:    f.PhysicsLayerTable(),
			VisibilityLayers: f.VisibilityLayerTable(),
		})
		if err != nil {
			return nil, fmt.Errorf("project: autoload scene %q (%s): %w", s.Name, s.Path, err)
		}
		l.Scenes[s.Name] = doc
	}
	for _, r := range f.Autoload.Resources {
		data, err := fs.ReadFile(fsys, r.Path)
		if err != nil {
			return nil, fmt.Errorf("project: autoload resource %q: %w", r.Name, err)
		}
		l.Resources[r.Name] = data
	}
	return l, nil
}

// EOSConfig returns the Epic Online Services configuration declared under eos in game.yaml, or zero and false when the project declares no eos section. ProductName and ProductVersion default to File.Name and File.AppVersion when omitted.
func (f *File) EOSConfig() (eos.Config, bool) {
	if f == nil || f.EOS == nil {
		return eos.Config{}, false
	}
	e := f.EOS
	productName := e.ProductName
	if productName == "" {
		productName = f.Name
	}
	productVersion := e.ProductVersion
	if productVersion == "" {
		productVersion = f.AppVersion
	}
	return eos.Config{
		ProductID:      e.ProductID,
		SandboxID:      e.SandboxID,
		DeploymentID:   e.DeploymentID,
		ClientID:       e.ClientID,
		ClientSecret:   e.ClientSecret,
		ProductName:    productName,
		ProductVersion: productVersion,
		EncryptionKey:  e.EncryptionKey,
		DisableOverlay: e.DisableOverlay,
	}, true
}
