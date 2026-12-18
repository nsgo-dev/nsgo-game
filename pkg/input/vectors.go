package input

import (
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo/gamepad"
)

// ModifierKind names a value transformation applied to a binding or vector action.
type ModifierKind string

const (
	// ModifierNegate negates the evaluated value (x -> -x, y -> -y).
	ModifierNegate ModifierKind = "negate"
	// ModifierSwizzle swaps the X and Y components ((x, y) -> (y, x)).
	ModifierSwizzle ModifierKind = "swizzle"
	// ModifierScale multiplies the evaluated value by Scale, or by X and Y separately.
	ModifierScale ModifierKind = "scale"
)

// Modifier transforms an evaluated binding or vector value.
type Modifier struct {
	// Kind is ModifierNegate, ModifierSwizzle or ModifierScale.
	Kind ModifierKind `yaml:"kind"`
	// Scale uniformly multiplies both components when Kind is ModifierScale and X/Y are zero. Must be finite and non-negative.
	Scale float64 `yaml:"scale,omitempty"`
	// X multiplies the X component when Kind is ModifierScale. Must be finite and non-negative.
	X float64 `yaml:"x,omitempty"`
	// Y multiplies the Y component when Kind is ModifierScale. Must be finite and non-negative.
	Y float64 `yaml:"y,omitempty"`
}

// Validate checks that m names a known modifier kind and uses valid finite, non-negative parameters.
func (m Modifier) Validate() error {
	switch m.Kind {
	case ModifierNegate, ModifierSwizzle:
		if m.Scale != 0 || m.X != 0 || m.Y != 0 || math.IsNaN(m.Scale) || math.IsNaN(m.X) || math.IsNaN(m.Y) {
			return fmt.Errorf("input: modifier %q takes no scale parameters", m.Kind)
		}
		return nil
	case ModifierScale:
		if !isFiniteNonNegative(m.Scale) || !isFiniteNonNegative(m.X) || !isFiniteNonNegative(m.Y) {
			return fmt.Errorf("input: scale modifier factors must be finite and non-negative")
		}
		if m.Scale > 0 && (m.X > 0 || m.Y > 0) {
			return fmt.Errorf("input: scale modifier cannot combine scale with x or y")
		}
		if m.Scale == 0 && m.X == 0 && m.Y == 0 {
			return fmt.Errorf("input: scale modifier requires a positive scale, x or y")
		}
		return nil
	default:
		return fmt.Errorf("input: unknown modifier %q", m.Kind)
	}
}

func isFiniteNonNegative(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0
}

func sanitizeFloat32(v float64) float32 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v > math.MaxFloat32 {
		return math.MaxFloat32
	}
	if v < -math.MaxFloat32 {
		return -math.MaxFloat32
	}
	if v == 0 {
		return 0
	}
	return float32(v)
}

// ApplyModifiers transforms v through mods in order. Non-finite inputs are treated as 0, non-finite or negative scale parameters are ignored as identity, and results are clamped to finite float32 range.
func ApplyModifiers(v math2d.Vec2, mods []Modifier) math2d.Vec2 {
	x, y := float64(v.X), float64(v.Y)
	if math.IsNaN(x) || math.IsInf(x, 0) {
		x = 0
	}
	if math.IsNaN(y) || math.IsInf(y, 0) {
		y = 0
	}
	if len(mods) == 0 {
		return math2d.Vec2{X: sanitizeFloat32(x), Y: sanitizeFloat32(y)}
	}
	for _, m := range mods {
		switch m.Kind {
		case ModifierNegate:
			x = -x
			y = -y
		case ModifierSwizzle:
			x, y = y, x
		case ModifierScale:
			if isFiniteNonNegative(m.Scale) && m.Scale > 0 && m.X == 0 && m.Y == 0 {
				x *= m.Scale
				y *= m.Scale
			} else {
				if isFiniteNonNegative(m.X) && m.X > 0 {
					x *= m.X
				}
				if isFiniteNonNegative(m.Y) && m.Y > 0 {
					y *= m.Y
				}
			}
		}
	}
	return math2d.Vec2{X: sanitizeFloat32(x), Y: sanitizeFloat32(y)}
}

// GamepadStick identifies a pair of stick axes on a standard game controller.
type GamepadStick uint8

const (
	// GamepadStickNone means no gamepad stick is bound.
	GamepadStickNone GamepadStick = iota
	// GamepadStickLeft reads gamepad.AxisLeftX and gamepad.AxisLeftY.
	GamepadStickLeft
	// GamepadStickRight reads gamepad.AxisRightX and gamepad.AxisRightY.
	GamepadStickRight
)

// VectorBinding reads a two-dimensional action from two axes, such as axes bound with BindAxis over four movement actions or with BindGamepadAxis over one stick.
type VectorBinding struct {
	// X and Y name the axes, read with Axis, for the vector's components.
	X, Y string
	// Raw, when true, returns the two axis values as read. By default a vector longer than 1, such as two digital axes held at once, is scaled back to length 1, so a diagonal is no faster than a straight line; a shorter vector, such as a partly tilted stick, is returned as read.
	Raw bool
}

// VectorSpec defines a 2D vector action from axes, four directional actions, and/or a gamepad stick, with optional modifiers and normalization.
type VectorSpec struct {
	// X and Y name axes (read with Axis) contributing to the horizontal and vertical components.
	X, Y string
	// Left, Right, Up and Down name actions contributing -1/+1 to X and -1/+1 to Y.
	Left, Right, Up, Down string
	// Stick selects a gamepad stick (GamepadStickLeft or GamepadStickRight) contributing to X and Y.
	Stick GamepadStick
	// StickOptions configures the stick's dead zone, axial mode and sensitivity.
	StickOptions GamepadAxisOptions
	// InvertX and InvertY negate the stick's X and Y components respectively.
	InvertX, InvertY bool
	// Raw, when true, returns the vector without scaling vectors longer than 1 back to length 1.
	Raw bool
	// Modifiers transform the vector value in order (negate, swizzle, scale).
	Modifiers []Modifier
}

func (s VectorSpec) empty() bool {
	return s.X == "" && s.Y == "" &&
		s.Left == "" && s.Right == "" && s.Up == "" && s.Down == "" &&
		s.Stick == GamepadStickNone
}

func cloneVectorSpec(s VectorSpec) VectorSpec {
	out := s
	if len(s.Modifiers) > 0 {
		out.Modifiers = slices.Clone(s.Modifiers)
	} else {
		out.Modifiers = nil
	}
	return out
}

// BindVector binds vector name to b, replacing any previous binding for name. Calling BindVector with empty X and Y unbinds name.
func (a *Actions) BindVector(name string, b VectorBinding) {
	if a == nil || name == "" {
		return
	}
	if b.X == "" && b.Y == "" {
		a.UnbindVector(name)
		return
	}
	if a.vectors == nil {
		a.vectors = make(map[string]VectorBinding)
	}
	a.vectors[name] = b
	delete(a.vectorSpecs, name)
	delete(a.vectorMods, name)
	delete(a.vectorStickSnap, name)
	delete(a.unboundVectors, name)
}

// BindVectorSpec binds vector name to spec (from axes, four directional actions, and/or a gamepad stick, with optional modifiers), replacing any previous vector binding for name. Calling BindVectorSpec with no sources unbinds name.
func (a *Actions) BindVectorSpec(name string, spec VectorSpec) {
	if a == nil || name == "" {
		return
	}
	if spec.empty() {
		a.UnbindVector(name)
		return
	}
	if a.vectorSpecs == nil {
		a.vectorSpecs = make(map[string]VectorSpec)
	}
	cp := cloneVectorSpec(spec)
	a.vectorSpecs[name] = cp
	if spec.X != "" || spec.Y != "" {
		if a.vectors == nil {
			a.vectors = make(map[string]VectorBinding)
		}
		a.vectors[name] = VectorBinding{X: spec.X, Y: spec.Y, Raw: spec.Raw}
	} else {
		delete(a.vectors, name)
	}
	delete(a.vectorMods, name)
	delete(a.vectorStickSnap, name)
	delete(a.unboundVectors, name)
}

// UnbindVector removes the vector binding for name. Save records the unbinding so a later Load keeps name unbound rather than restoring a default.
func (a *Actions) UnbindVector(name string) {
	if a == nil || name == "" {
		return
	}
	delete(a.vectors, name)
	delete(a.vectorSpecs, name)
	delete(a.vectorMods, name)
	delete(a.vectorStickSnap, name)
	if a.unboundVectors == nil {
		a.unboundVectors = make(map[string]bool)
	}
	a.unboundVectors[name] = true
}

// VectorBinding returns the axis-pair binding of vector name.
func (a *Actions) VectorBinding(name string) (VectorBinding, bool) {
	if a == nil {
		return VectorBinding{}, false
	}
	b, ok := a.vectors[name]
	return b, ok
}

// VectorSpec returns a copy of the full specification of vector name, including bindings created with BindVector.
func (a *Actions) VectorSpec(name string) (VectorSpec, bool) {
	if a == nil {
		return VectorSpec{}, false
	}
	if s, ok := a.vectorSpecs[name]; ok {
		return cloneVectorSpec(s), true
	}
	if b, ok := a.vectors[name]; ok {
		return VectorSpec{
			X:         b.X,
			Y:         b.Y,
			Raw:       b.Raw,
			Modifiers: slices.Clone(a.vectorMods[name]),
		}, true
	}
	return VectorSpec{}, false
}

// SetVectorModifiers sets the modifiers applied when reading vector name. Passing no modifiers clears them.
func (a *Actions) SetVectorModifiers(name string, mods ...Modifier) {
	if a == nil || name == "" {
		return
	}
	if spec, ok := a.vectorSpecs[name]; ok {
		if len(mods) == 0 {
			spec.Modifiers = nil
		} else {
			spec.Modifiers = slices.Clone(mods)
		}
		a.vectorSpecs[name] = spec
		return
	}
	if len(mods) == 0 {
		delete(a.vectorMods, name)
		return
	}
	if a.vectorMods == nil {
		a.vectorMods = make(map[string][]Modifier)
	}
	a.vectorMods[name] = slices.Clone(mods)
}

// VectorModifiers returns a copy of the modifiers configured for vector name, or nil if none.
func (a *Actions) VectorModifiers(name string) []Modifier {
	if a == nil {
		return nil
	}
	if spec, ok := a.vectorSpecs[name]; ok {
		if len(spec.Modifiers) == 0 {
			return nil
		}
		return slices.Clone(spec.Modifiers)
	}
	if mods := a.vectorMods[name]; len(mods) > 0 {
		return slices.Clone(mods)
	}
	return nil
}

// VectorNames returns the sorted names of all vectors bound on a.
func (a *Actions) VectorNames() []string {
	if a == nil || (len(a.vectors) == 0 && len(a.vectorSpecs) == 0) {
		return nil
	}
	seen := make(map[string]struct{}, len(a.vectors)+len(a.vectorSpecs))
	for name := range a.vectors {
		seen[name] = struct{}{}
	}
	for name := range a.vectorSpecs {
		seen[name] = struct{}{}
	}
	return slices.Sorted(maps.Keys(seen))
}

// SetVector sets an injected 2D contribution to vector name, added to its other sources on each subsequent Step until ClearVector or Reset is called, as SetAxis does for an axis. It only reaches a vector bound with BindVector or BindVectorSpec. Each component is clamped to [-1, 1]; a NaN component is ignored.
func (a *Actions) SetVector(name string, x, y float64) {
	if a == nil || name == "" || math.IsNaN(x) || math.IsNaN(y) {
		return
	}
	if a.injectedVectors == nil {
		a.injectedVectors = make(map[string][2]float64)
	}
	a.injectedVectors[name] = [2]float64{clampAxis(x), clampAxis(y)}
	a.wake()
}

// ClearVector removes an injected contribution previously set with SetVector for vector name.
func (a *Actions) ClearVector(name string) {
	if a == nil {
		return
	}
	if _, ok := a.injectedVectors[name]; ok {
		delete(a.injectedVectors, name)
		a.wake()
	}
}

// Vector returns the value of vector name for the current step, as VectorBinding or VectorSpec describes, or the zero vector if name is unbound.
func (a *Actions) Vector(name string) math2d.Vec2 {
	if a == nil || name == "" {
		return math2d.Vec2{}
	}
	if spec, ok := a.vectorSpecs[name]; ok {
		return a.evalVectorSpec(name, spec)
	}
	if b, ok := a.vectors[name]; ok {
		var x, y float64
		if b.X != "" {
			x = a.Axis(b.X)
		}
		if b.Y != "" {
			y = a.Axis(b.Y)
		}
		if iv, ok := a.injectedVectorSnap[name]; ok {
			x = clampUnit(x + iv[0])
			y = clampUnit(y + iv[1])
		}
		if !b.Raw {
			if l := math.Hypot(x, y); l > 1 {
				x /= l
				y /= l
			}
		}
		v := math2d.Vec2{X: float32(x), Y: float32(y)}
		if mods := a.vectorMods[name]; len(mods) > 0 {
			v = ApplyModifiers(v, mods)
		}
		return v
	}
	if a.hasModifiers {
		return a.actionModifierVector(name)
	}
	return math2d.Vec2{}
}

func (a *Actions) evalVectorSpec(name string, spec VectorSpec) math2d.Vec2 {
	var x, y float64
	if spec.X != "" {
		x += a.Axis(spec.X)
	}
	if spec.Y != "" {
		y += a.Axis(spec.Y)
	}
	if spec.Left != "" {
		x -= a.actionScalar(spec.Left)
	}
	if spec.Right != "" {
		x += a.actionScalar(spec.Right)
	}
	if spec.Up != "" {
		y -= a.actionScalar(spec.Up)
	}
	if spec.Down != "" {
		y += a.actionScalar(spec.Down)
	}
	if spec.Stick != GamepadStickNone {
		snap := a.vectorStickSnap[name]
		x += snap[0]
		y += snap[1]
	}
	if iv, ok := a.injectedVectorSnap[name]; ok {
		x += iv[0]
		y += iv[1]
	}
	x = clampUnit(x)
	y = clampUnit(y)
	if !spec.Raw {
		if l := math.Hypot(x, y); l > 1 {
			x /= l
			y /= l
		}
	}
	if x == 0 {
		x = 0
	}
	if y == 0 {
		y = 0
	}
	v := math2d.Vec2{X: float32(x), Y: float32(y)}
	if len(spec.Modifiers) > 0 {
		v = ApplyModifiers(v, spec.Modifiers)
	}
	return v
}

func (a *Actions) stickVector(stick GamepadStick, opts GamepadAxisOptions, invertX, invertY bool) (float64, float64) {
	var axX, axY gamepad.Axis
	switch stick {
	case GamepadStickLeft:
		axX, axY = gamepad.AxisLeftX, gamepad.AxisLeftY
	case GamepadStickRight:
		axX, axY = gamepad.AxisRightX, gamepad.AxisRightY
	default:
		return 0, 0
	}
	optX := opts
	optX.Invert = invertX
	optY := opts
	optY.Invert = invertY
	optX = a.look.gamepad(gamepadAxisBinding{axis: axX, opts: optX})
	optY = a.look.gamepad(gamepadAxisBinding{axis: axY, opts: optY})
	var vx, vy float64
	for i := range a.gpPads {
		p := &a.gpPads[i]
		if a.gpOne && p.ID != a.gpID {
			continue
		}
		if pv := gamepadAxisValue(p, axX, optX); math.Abs(pv) > math.Abs(vx) {
			vx = pv
		}
		if pv := gamepadAxisValue(p, axY, optY); math.Abs(pv) > math.Abs(vy) {
			vy = pv
		}
	}
	return vx, vy
}
