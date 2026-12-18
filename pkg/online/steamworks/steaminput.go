package steamworks

import (
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
)

// AllControllers is STEAM_INPUT_HANDLE_ALL_CONTROLLERS, the controller handle ISteamInput::ActivateActionSet takes to switch every controller at once.
const AllControllers = math.MaxUint64

// SteamInputType matches Steamworks' ESteamInputType, the kind of controller behind a Steam Input handle.
type SteamInputType int32

const (
	SteamInputUnknown            SteamInputType = 0
	SteamInputSteamController    SteamInputType = 1
	SteamInputXbox360            SteamInputType = 2
	SteamInputXboxOne            SteamInputType = 3
	SteamInputGenericGamepad     SteamInputType = 4
	SteamInputPS4                SteamInputType = 5
	SteamInputAppleMFi           SteamInputType = 6
	SteamInputAndroid            SteamInputType = 7
	SteamInputSwitchJoyConPair   SteamInputType = 8
	SteamInputSwitchJoyConSingle SteamInputType = 9
	SteamInputSwitchPro          SteamInputType = 10
	SteamInputMobileTouch        SteamInputType = 11
	SteamInputPS3                SteamInputType = 12
	SteamInputPS5                SteamInputType = 13
	SteamInputSteamDeck          SteamInputType = 14
)

// DeviceKind returns the input.DeviceKind whose prompts match t: the Deck's own for its built-in controls, PlayStation, Nintendo or Xbox for those pads, and generic for the rest, the Steam Controller included.
func (t SteamInputType) DeviceKind() input.DeviceKind {
	switch t {
	case SteamInputSteamDeck:
		return input.DeviceGamepadSteamDeck
	case SteamInputPS3, SteamInputPS4, SteamInputPS5:
		return input.DeviceGamepadPlayStation
	case SteamInputSwitchJoyConPair, SteamInputSwitchJoyConSingle, SteamInputSwitchPro:
		return input.DeviceGamepadNintendo
	case SteamInputXbox360, SteamInputXboxOne:
		return input.DeviceGamepadXbox
	default:
		return input.DeviceGamepadGeneric
	}
}

// GlyphSize matches Steamworks' ESteamInputGlyphSize, the size of the PNG ISteamInput::GetGlyphPNGForActionOrigin returns.
type GlyphSize int32

const (
	// GlyphSmall is 32x32 pixels.
	GlyphSmall GlyphSize = 0
	// GlyphMedium is 128x128 pixels.
	GlyphMedium GlyphSize = 1
	// GlyphLarge is 256x256 pixels.
	GlyphLarge GlyphSize = 2
)

// ActionOrigin is one control a player bound an action to in Steam Input, for drawing its prompt.
type ActionOrigin struct {
	// ID is the EInputActionOrigin value.
	ID int32
	// Name is Steam's localized name for the control (ISteamInput::GetStringForActionOrigin).
	Name string
	// Glyph is the path of Steam's PNG for the control at the size asked for (ISteamInput::GetGlyphPNGForActionOrigin); empty when Steam has none.
	Glyph string
}

// InputDriver is an optional interface implemented by Steamworks drivers (the purego desktop driver and [FakeDriver]) to provide ISteamInput: action sets, digital and analog action reads, origins and the binding panel. Handles are Steam's: 0 means unknown or not yet loaded.
type InputDriver interface {
	// InputInit calls ISteamInput::Init(true), so InputRunFrame must be called each frame.
	InputInit() bool
	InputShutdown()
	InputRunFrame()
	// InputControllers returns the handles of the connected controllers (ISteamInput::GetConnectedControllers).
	InputControllers() []uint64
	InputType(controller uint64) SteamInputType
	InputActionSetHandle(name string) uint64
	InputActivateActionSet(controller, set uint64)
	InputDigitalActionHandle(name string) uint64
	// InputDigitalAction returns InputDigitalActionData_t: whether the action is held, and whether it is bound and available in the active set.
	InputDigitalAction(controller, action uint64) (state, active bool)
	InputAnalogActionHandle(name string) uint64
	// InputAnalogAction returns InputAnalogActionData_t's x and y, y positive up as Steam reports it, and whether the action is available.
	InputAnalogAction(controller, action uint64) (x, y float32, active bool)
	InputDigitalActionOrigins(controller, set, action uint64) []int32
	InputAnalogActionOrigins(controller, set, action uint64) []int32
	InputOriginName(origin int32) string
	InputOriginGlyph(origin int32, size GlyphSize) string
	InputShowBindingPanel(controller uint64) bool
}

// InputBridge feeds Steam Input's actions into an input.Actions. While Steam Input has a controller, [InputBridge.Poll] activates the action set of the highest enabled input context that has one, or DefaultInputActionSet, presses and releases the digital actions of the same names, and sets the axes and vectors the analog actions drive. With no controller it releases what it pressed and clears what it set, so the game's own gamepad bindings apply.
//
// Create it with [Client.OpenInput]; it is used from the game's goroutine.
type InputBridge struct {
	client  *Client
	actions *input.Actions
	m       InputActions

	setHandles     map[string]uint64
	digitalHandles []uint64
	digitalNames   []string
	analogHandles  []uint64

	controllers []uint64
	kind        SteamInputType
	set         string
	held        []bool
	analogSet   []bool
	closed      bool
}

// OpenInput starts Steam Input on c and returns a bridge that feeds the actions of m, which [InputActionsFor] derives from game.yaml, into actions. It returns [ErrUnavailable] when c's driver has no Steam Input or ISteamInput::Init fails, and [ErrClosed] after c closed.
//
// Call [InputBridge.Poll] once per step before actions.Step, and [InputBridge.Close] when done.
func (c *Client) OpenInput(actions *input.Actions, m InputActions) (*InputBridge, error) {
	if c == nil || actions == nil {
		return nil, ErrUnavailable
	}
	c.drvMu.Lock()
	defer c.drvMu.Unlock()
	if c.Closed() {
		return nil, ErrClosed
	}
	d, ok := c.drv.(InputDriver)
	if !ok || d == nil {
		return nil, ErrUnavailable
	}
	if !d.InputInit() {
		return nil, fmt.Errorf("%w: ISteamInput::Init failed", ErrUnavailable)
	}
	b := &InputBridge{
		client:     c,
		actions:    actions,
		m:          m,
		setHandles: make(map[string]uint64, len(m.Sets)),
		set:        DefaultInputActionSet,
	}
	seen := make(map[string]struct{})
	for _, set := range m.Sets {
		for _, name := range set.Buttons {
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			b.digitalNames = append(b.digitalNames, name)
		}
	}
	b.digitalHandles = make([]uint64, len(b.digitalNames))
	b.held = make([]bool, len(b.digitalNames))
	b.analogHandles = make([]uint64, len(m.Analog))
	b.analogSet = make([]bool, len(m.Analog))
	return b, nil
}

// inputDriverLocked returns c's Steam Input driver while c.drvMu is held, or nil once c closed.
func (b *InputBridge) inputDriverLocked() InputDriver {
	if b.closed || b.client.Closed() {
		return nil
	}
	d, _ := b.client.drv.(InputDriver)
	return d
}

// resolveLocked asks Steam for the handles still unknown; Steam returns 0 until the actions file is loaded, so it is asked again on each Poll.
func (b *InputBridge) resolveLocked(d InputDriver) {
	for _, set := range b.m.Sets {
		if b.setHandles[set.Name] == 0 {
			b.setHandles[set.Name] = d.InputActionSetHandle(set.Name)
		}
	}
	for i, name := range b.digitalNames {
		if b.digitalHandles[i] == 0 {
			b.digitalHandles[i] = d.InputDigitalActionHandle(name)
		}
	}
	for i, a := range b.m.Analog {
		if b.analogHandles[i] == 0 {
			b.analogHandles[i] = d.InputAnalogActionHandle(a.Name)
		}
	}
}

// wantedSet returns the set of the highest enabled input context that has one, else DefaultInputActionSet.
func (b *InputBridge) wantedSet() string {
	for _, name := range b.actions.Contexts() {
		if _, ok := b.setHandles[name]; ok {
			return name
		}
	}
	return DefaultInputActionSet
}

// Poll reads Steam Input into the bridge's input.Actions. Call it once per step before the Actions' Step.
func (b *InputBridge) Poll() {
	if b == nil {
		return
	}
	c := b.client
	c.drvMu.Lock()
	d := b.inputDriverLocked()
	if d == nil {
		c.drvMu.Unlock()
		b.releaseAll()
		b.controllers = nil
		b.kind = SteamInputUnknown
		return
	}
	d.InputRunFrame()
	ctrls := d.InputControllers()
	if len(ctrls) == 0 {
		c.drvMu.Unlock()
		b.releaseAll()
		b.controllers = nil
		b.kind = SteamInputUnknown
		return
	}
	b.resolveLocked(d)
	b.set = b.wantedSet()
	if h := b.setHandles[b.set]; h != 0 {
		d.InputActivateActionSet(AllControllers, h)
	}
	b.controllers = append(b.controllers[:0], ctrls...)
	b.kind = d.InputType(ctrls[0])
	pressed := make([]bool, len(b.digitalHandles))
	for i, h := range b.digitalHandles {
		if h == 0 {
			continue
		}
		for _, ctrl := range ctrls {
			if state, active := d.InputDigitalAction(ctrl, h); state && active {
				pressed[i] = true
				break
			}
		}
	}
	type reading struct {
		x, y   float64
		active bool
	}
	analog := make([]reading, len(b.analogHandles))
	for i, h := range b.analogHandles {
		if h == 0 {
			continue
		}
		for _, ctrl := range ctrls {
			x, y, active := d.InputAnalogAction(ctrl, h)
			if !active {
				continue
			}
			r := reading{x: finiteAxis(x), y: -finiteAxis(y), active: true}
			if !analog[i].active || math.Hypot(r.x, r.y) > math.Hypot(analog[i].x, analog[i].y) {
				analog[i] = r
			}
		}
	}
	c.drvMu.Unlock()

	for i, name := range b.digitalNames {
		switch {
		case pressed[i] && !b.held[i]:
			b.actions.Press(name)
			b.held[i] = true
		case !pressed[i] && b.held[i]:
			b.actions.Release(name)
			b.held[i] = false
		}
	}
	for i, a := range b.m.Analog {
		r := analog[i]
		if !r.active {
			b.clearAnalog(i)
			continue
		}
		if a.InvertX {
			r.x = -r.x
		}
		if a.InvertY {
			r.y = -r.y
		}
		switch a.Target {
		case AnalogAxisX:
			b.actions.SetAxis(a.Name, r.x)
		case AnalogAxisY:
			b.actions.SetAxis(a.Name, r.y)
		case AnalogVector:
			b.actions.SetVector(a.Name, r.x, r.y)
		}
		b.analogSet[i] = true
	}
}

// finiteAxis returns v as a float64, with NaN and infinities read as 0.
func finiteAxis(v float32) float64 {
	f := float64(v)
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return f
}

func (b *InputBridge) clearAnalog(i int) {
	if !b.analogSet[i] {
		return
	}
	a := b.m.Analog[i]
	if a.Target == AnalogVector {
		b.actions.ClearVector(a.Name)
	} else {
		b.actions.ClearAxis(a.Name)
	}
	b.analogSet[i] = false
}

// releaseAll releases the digital actions the bridge pressed and clears the axes and vectors it set.
func (b *InputBridge) releaseAll() {
	for i, name := range b.digitalNames {
		if b.held[i] {
			b.actions.Release(name)
			b.held[i] = false
		}
	}
	for i := range b.m.Analog {
		b.clearAnalog(i)
	}
}

// Active reports whether the last Poll found a controller under Steam Input.
func (b *InputBridge) Active() bool {
	return b != nil && len(b.controllers) > 0
}

// ActionSet returns the name of the action set the last Poll activated.
func (b *InputBridge) ActionSet() string {
	if b == nil {
		return ""
	}
	return b.set
}

// ControllerType returns the kind of the first controller the last Poll found, or SteamInputUnknown with none. Its DeviceKind tells a Deck's built-in controls from an external pad, for input.DeviceTracker.SetGamepadOverride.
func (b *InputBridge) ControllerType() SteamInputType {
	if b == nil {
		return SteamInputUnknown
	}
	return b.kind
}

// Origins returns the controls the player bound action to in the active set on the first controller, with Steam's name and glyph of each at size, in Steam's order. It returns nil while Steam Input has no controller or action is not in the manifest.
func (b *InputBridge) Origins(action string, size GlyphSize) []ActionOrigin {
	if b == nil || len(b.controllers) == 0 {
		return nil
	}
	c := b.client
	c.drvMu.Lock()
	defer c.drvMu.Unlock()
	d := b.inputDriverLocked()
	if d == nil {
		return nil
	}
	ctrl, set := b.controllers[0], b.setHandles[b.set]
	var ids []int32
	if i := slices.Index(b.digitalNames, action); i >= 0 && b.digitalHandles[i] != 0 {
		ids = d.InputDigitalActionOrigins(ctrl, set, b.digitalHandles[i])
	} else if i := analogIndex(b.m.Analog, action); i >= 0 && b.analogHandles[i] != 0 {
		ids = d.InputAnalogActionOrigins(ctrl, set, b.analogHandles[i])
	}
	if len(ids) == 0 {
		return nil
	}
	out := make([]ActionOrigin, len(ids))
	for i, id := range ids {
		out[i] = ActionOrigin{ID: id, Name: d.InputOriginName(id), Glyph: d.InputOriginGlyph(id, size)}
	}
	return out
}

// ShowBindingPanel opens Steam's binding panel for the first controller, where the player rebinds the game's actions, and reports whether Steam showed it (it does only in Big Picture, on a Deck, or with the overlay enabled).
func (b *InputBridge) ShowBindingPanel() bool {
	if b == nil || len(b.controllers) == 0 {
		return false
	}
	c := b.client
	c.drvMu.Lock()
	defer c.drvMu.Unlock()
	d := b.inputDriverLocked()
	if d == nil {
		return false
	}
	return d.InputShowBindingPanel(b.controllers[0])
}

// Close releases what the bridge pressed and set and shuts Steam Input down. Calling it again does nothing.
func (b *InputBridge) Close() {
	if b == nil || b.closed {
		return
	}
	c := b.client
	c.drvMu.Lock()
	if d := b.inputDriverLocked(); d != nil {
		d.InputShutdown()
	}
	b.closed = true
	c.drvMu.Unlock()
	b.releaseAll()
	b.controllers = nil
	b.kind = SteamInputUnknown
}

func analogIndex(list []AnalogAction, name string) int {
	for i, a := range list {
		if a.Name == name {
			return i
		}
	}
	return -1
}
