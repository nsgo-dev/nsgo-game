package input

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

const (
	defaultRumblePulseInterval = 50 * time.Millisecond
	hapticsStorageVersion      = 1
)

// RumbleStep is one segment of a rumble or haptic pattern.
// LowFreq and HighFreq are motor strengths in [0, 1]; setting both to 0 inserts a silent pause for Duration.
type RumbleStep struct {
	LowFreq  float32
	HighFreq float32
	Duration time.Duration
}

// RumblePreset identifies a built-in tactile feedback pattern.
type RumblePreset string

const (
	// PresetHit is a short, medium-strength pulse for a light hit.
	PresetHit RumblePreset = "hit"
	// PresetHeavyHit is a longer, strong pulse for a heavy hit.
	PresetHeavyHit RumblePreset = "heavy_hit"
	// PresetExplosion is a strong burst, a short pause and a weaker rumble that fades out.
	PresetExplosion RumblePreset = "explosion"
	// PresetEngine is a short, weak segment that a game starts again each update while an engine runs.
	PresetEngine RumblePreset = "engine"
)

// Steps returns a fresh slice of RumbleSteps for preset p, or nil for an unknown preset.
func (p RumblePreset) Steps() []RumbleStep {
	switch p {
	case PresetHit:
		return []RumbleStep{
			{LowFreq: 0.45, HighFreq: 0.3, Duration: 45 * time.Millisecond},
		}
	case PresetHeavyHit:
		return []RumbleStep{
			{LowFreq: 0.9, HighFreq: 0.65, Duration: 90 * time.Millisecond},
		}
	case PresetExplosion:
		return []RumbleStep{
			{LowFreq: 1, HighFreq: 0.8, Duration: 100 * time.Millisecond},
			{Duration: 70 * time.Millisecond},
			{LowFreq: 0.45, HighFreq: 0.3, Duration: 140 * time.Millisecond},
		}
	case PresetEngine:
		return []RumbleStep{
			{LowFreq: 0.22, HighFreq: 0.14, Duration: 120 * time.Millisecond},
		}
	default:
		return nil
	}
}

// Haptics plays tactile feedback through NSGo's gamepad.Rumble/StopRumble for an assigned
// controller and through core.Scope.PlayHaptic on iOS and Android when no controller is
// assigned, runs timed rumble and multi-step patterns on Update(dt), and forwards motor
// updates to an optional GamepadRumble override sink.
//
// In local multiplayer, call For(player) (or Player.Haptics) to route feedback to each
// player's assigned controller, falling back to phone haptics for players without one.
//
// All output is silenced while Enabled is false, while paused with SetPaused(true), when
// VibrationScale is 0, or while the scope's window is in core.LifecycleBackground. Any active
// rumble stops automatically when disabled, paused, muted, backgrounded, or when the owning
// scope is disposed.
//
// Haptics' methods are called on the engine's goroutine, as core.Scope and gameloop.Loop.Update are.
type Haptics struct {
	// Enabled controls whether any haptic or rumble feedback is emitted (true by default).
	// Set to false for accessibility or player preferences.
	Enabled bool

	// PulseInterval is how frequently mobile haptic pulses repeat during a continuous Rumble
	// (50 ms when <= 0).
	PulseInterval time.Duration

	// GamepadRumble, when set, receives motor strength updates instead of NSGo's
	// gamepad.Rumble/StopRumble (override seam for custom backends or tests). Called with
	// (lowFreq, highFreq, duration) in [0, 1] when a rumble segment begins, and with (0, 0, 0)
	// when rumble finishes, stops, is disabled, paused, or enters background.
	GamepadRumble func(lowFreq, highFreq float32, duration time.Duration)

	// OnHaptic, when set, is called each time a haptic is dispatched to core.Scope.PlayHaptic.
	// Useful for visual accessibility cues, telemetry, or tests.
	OnHaptic func(core.Haptic)

	cx         *core.Scope
	scopeGen   uint64
	stopEffect func()
	background bool
	paused     bool

	// scaleSet distinguishes an unset zero-value Haptics (full strength, 1) from an explicit
	// SetVibrationScale(0) (muted).
	scaleSet bool
	scale    float32

	parent   *Haptics
	player   *Player
	byPlayer map[*Player]*Haptics
	children []*Haptics

	hasGamepad   bool
	gamepadID    int
	activePadOn  bool
	activePadID  int
	usedOverride bool
	stepPhone    bool

	steps     []RumbleStep
	stepIdx   int
	remaining time.Duration
	pulseAcc  time.Duration
	rumbling  bool
	motorOn   bool
}

// NewHaptics returns a Haptics bound to cx with Enabled set to true.
// It watches cx's lifecycle so feedback pauses cleanly in core.LifecycleBackground,
// and stops any active rumble when cx is disposed.
func NewHaptics(cx *core.Scope) *Haptics {
	h := &Haptics{
		Enabled: true,
	}
	h.bindScope(cx)
	return h
}

func (h *Haptics) bindScope(cx *core.Scope) {
	if h == nil || h.parent != nil {
		return
	}
	if h.cx == cx {
		return
	}
	h.StopRumble()
	h.scopeGen++
	gen := h.scopeGen
	if h.stopEffect != nil {
		stop := h.stopEffect
		h.stopEffect = nil
		stop()
	}
	h.cx = cx
	h.background = false
	if cx == nil || cx.Disposed() {
		return
	}
	h.stopEffect = cx.Effect(func() {
		if h.scopeGen != gen {
			return
		}
		bg := cx.Env().Lifecycle() == core.LifecycleBackground
		h.background = bg
		if bg {
			h.StopRumble()
		}
	})
	cx.Cleanup(func() {
		if h.scopeGen != gen {
			return
		}
		h.StopRumble()
	})
}

// SelectGamepad routes rumble, patterns, and presets on h to controller id via NSGo's
// gamepad.Rumble and gamepad.StopRumble (unless GamepadRumble is set as an override),
// suppressing mobile PlayHaptic pulses while a controller is assigned.
//
// Calling SelectGamepad on a player-bound Haptics returned by For or Player.Haptics has no
// effect; use Players.AssignGamepad instead.
func (h *Haptics) SelectGamepad(id int) {
	if h == nil || h.player != nil {
		return
	}
	if h.hasGamepad && h.gamepadID == id {
		return
	}
	h.stopOwnRumble()
	h.hasGamepad = true
	h.gamepadID = id
}

// ClearGamepad removes an explicit controller assignment set with SelectGamepad, stopping any
// active rumble so subsequent patterns emit mobile PlayHaptic pulses again.
//
// Calling ClearGamepad on a player-bound Haptics returned by For or Player.Haptics has no
// effect; use Players.UnassignGamepad instead.
func (h *Haptics) ClearGamepad() {
	if h == nil || h.player != nil {
		return
	}
	if !h.hasGamepad {
		return
	}
	h.stopOwnRumble()
	h.hasGamepad = false
	h.gamepadID = 0
}

// GamepadID returns the controller ID currently targeted by h and true, or (0, false) when h
// has no assigned controller (or its bound player is currently in keyboard/touch fallback).
func (h *Haptics) GamepadID() (id int, ok bool) {
	return h.targetGamepad()
}

// For returns a cached Haptics routed to player p. When p has an assigned controller (and is
// not in keyboard/touch fallback), Rumble, PlayPattern, and PlayPreset drive that controller
// via gamepad.Rumble/StopRumble (keeping GamepadRumble as an override); when p has no
// assigned controller, they emit mobile PlayHaptic pulses instead.
//
// The returned Haptics inherits h's scope, lifecycle, Enabled, Paused, VibrationScale,
// PulseInterval, OnHaptic, and GamepadRumble, advances with h.Update(dt), and stops when h is
// paused, disabled, muted, stopped, backgrounded, or disposed. Returns nil if h or p is nil.
func (h *Haptics) For(p *Player) *Haptics {
	if h == nil || p == nil {
		return nil
	}
	root := h.root()
	if child, ok := root.byPlayer[p]; ok {
		return child
	}
	if root.byPlayer == nil {
		root.byPlayer = make(map[*Player]*Haptics)
	}
	child := &Haptics{
		Enabled: true,
		parent:  root,
		player:  p,
	}
	root.byPlayer[p] = child
	root.children = append(root.children, child)
	return child
}

func (h *Haptics) root() *Haptics {
	for h.parent != nil {
		h = h.parent
	}
	return h
}

func (h *Haptics) stopPlayerRumble(p *Player) {
	if h == nil || p == nil {
		return
	}
	root := h.root()
	if child, ok := root.byPlayer[p]; ok {
		child.stopOwnRumble()
	}
}

// SetPaused suppresses feedback while a game pause menu is open. Pausing stops
// an active pattern (including any per-player patterns created with For) immediately.
// Starting a pattern while paused has no effect.
func (h *Haptics) SetPaused(paused bool) {
	if h == nil {
		return
	}
	h.paused = paused
	if paused {
		h.StopRumble()
	}
}

// Paused reports whether feedback is suppressed by SetPaused on h or its parent.
func (h *Haptics) Paused() bool {
	if h == nil {
		return false
	}
	return h.paused || (h.parent != nil && h.parent.paused)
}

// PlayPreset starts one of the built-in feedback patterns. Unknown presets are
// ignored. The engine pattern is a short loop segment and can be started again
// from each game update while an engine remains active.
func (h *Haptics) PlayPreset(preset RumblePreset) {
	if h == nil {
		return
	}
	steps := preset.Steps()
	if len(steps) == 0 {
		return
	}
	h.PlayPattern(steps...)
}

// SetVibrationScale sets the player's vibration strength, clamped to [0, 1] (NaN reads as 0).
// Rumble, PlayPattern, and PlayPreset multiply their motor strengths by it, Play maps impact
// haptics down a level at reduced strength, and at 0 no haptic or rumble is emitted and any
// active rumble stops. A Haptics starts at full strength (1).
func (h *Haptics) SetVibrationScale(scale float32) {
	if h == nil {
		return
	}
	scale = clampFloat32Unit(scale)
	h.scale = scale
	h.scaleSet = true
	if scale == 0 {
		h.StopRumble()
	}
}

// VibrationScale reports the player's vibration strength set with SetVibrationScale, 1 by default.
// For a per-player Haptics returned by For, it multiplies the player's scale by its parent's scale.
func (h *Haptics) VibrationScale() float32 {
	if h == nil {
		return 0
	}
	s := h.ownScale()
	if h.parent != nil {
		s *= h.parent.VibrationScale()
	}
	return s
}

func (h *Haptics) ownScale() float32 {
	if !h.scaleSet {
		return 1
	}
	return h.scale
}

// SetEnabled sets h.Enabled and immediately stops any active rumble when disabling.
func (h *Haptics) SetEnabled(enabled bool) {
	if h == nil {
		return
	}
	h.Enabled = enabled
	if !enabled {
		h.StopRumble()
	}
}

type savedHaptics struct {
	Version int     `json:"version"`
	Enabled bool    `json:"enabled"`
	Scale   float32 `json:"scale"`
}

// Save writes h.Enabled and h.VibrationScale() as versioned JSON into store under key.
// It fails with *core.StorageFullError when storage is full.
func (h *Haptics) Save(store core.Storage, key string) error {
	if h == nil {
		return nil
	}
	doc := savedHaptics{
		Version: hapticsStorageVersion,
		Enabled: h.Enabled,
		Scale:   h.VibrationScale(),
	}
	data, err := json.Marshal(doc)
	if err != nil {
		return fmt.Errorf("input: save haptics %q: %w", key, err)
	}
	return store.SetItem(key, string(data))
}

// Load restores h.Enabled and h.VibrationScale() from store under key and reports whether key
// was present. It reads both the current versioned JSON format and legacy boolean ("true"/"false")
// values written by earlier versions.
//
// When key is absent or invalid, h is left untouched. An invalid value's error is a
// *loaderr.Error that names key as its file.
func (h *Haptics) Load(store core.Storage, key string) (bool, error) {
	if h == nil {
		return false, nil
	}
	raw, ok := store.GetItem(key)
	if !ok {
		return false, nil
	}
	trimmed := strings.TrimSpace(raw)
	if strings.HasPrefix(trimmed, "{") {
		enabled, scale, hasScale, err := decodeHapticsJSON(raw)
		if err != nil {
			return false, loaderr.LocateJSON(err, key, []byte(raw), "save the setting again with Haptics.Save, or remove the key")
		}
		h.SetEnabled(enabled)
		if hasScale {
			h.SetVibrationScale(scale)
		} else {
			h.SetVibrationScale(1)
		}
		return true, nil
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		return false, &loaderr.Error{
			File:     key,
			Line:     1,
			Problem:  fmt.Sprintf("haptics setting %q is not a boolean or JSON object", raw),
			Expected: `a JSON object {"version":1,"enabled":true,"scale":1} or a boolean (true or false)`,
			Fix:      "save the setting again with Haptics.Save, or remove the key",
			Err:      err,
		}
	}
	h.SetEnabled(v)
	return true, nil
}

func decodeHapticsJSON(raw string) (enabled bool, scale float32, hasScale bool, err error) {
	type decodedHaptics struct {
		Version int      `json:"version"`
		Enabled *bool    `json:"enabled"`
		Scale   *float32 `json:"scale"`
	}
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.DisallowUnknownFields()
	var doc decodedHaptics
	if err := dec.Decode(&doc); err != nil {
		return false, 0, false, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return false, 0, false, &loaderr.Error{
				Problem:  "unexpected trailing data after haptics JSON object",
				Expected: "a single JSON object",
			}
		}
		return false, 0, false, err
	}
	if doc.Version != hapticsStorageVersion {
		return false, 0, false, &loaderr.Error{
			Field:    "version",
			Problem:  fmt.Sprintf("unsupported haptics settings version %d", doc.Version),
			Expected: fmt.Sprintf("version %d", hapticsStorageVersion),
		}
	}
	if doc.Enabled == nil {
		return false, 0, false, &loaderr.Error{
			Field:    "enabled",
			Problem:  "missing enabled field",
			Expected: "true or false",
		}
	}
	if doc.Scale != nil {
		s := *doc.Scale
		if math.IsNaN(float64(s)) || math.IsInf(float64(s), 0) || s < 0 || s > 1 {
			return false, 0, false, &loaderr.Error{
				Field:    "scale",
				Problem:  fmt.Sprintf("haptics scale %v is out of range", s),
				Expected: "a number between 0 and 1",
			}
		}
		return *doc.Enabled, s, true, nil
	}
	return *doc.Enabled, 1, false, nil
}

// Play emits kind through core.Scope.PlayHaptic when h is enabled, unpaused, in foreground,
// and has a positive vibration scale. Impact haptics step down a weight level when
// VibrationScale is reduced. Invalid haptic values are ignored.
func (h *Haptics) Play(kind core.Haptic) {
	if kind < core.HapticSelection || kind > core.HapticError {
		return
	}
	if !h.canEmit() {
		return
	}
	h.dispatchHaptic(scaleHaptic(kind, h.VibrationScale()))
}

// Selection plays a subtle selection-change tick (core.HapticSelection).
func (h *Haptics) Selection() { h.Play(core.HapticSelection) }

// Light plays a light impact haptic (core.HapticLight).
func (h *Haptics) Light() { h.Play(core.HapticLight) }

// Medium plays a medium impact haptic (core.HapticMedium).
func (h *Haptics) Medium() { h.Play(core.HapticMedium) }

// Heavy plays a heavy impact haptic (core.HapticHeavy).
func (h *Haptics) Heavy() { h.Play(core.HapticHeavy) }

// Soft plays a soft impact haptic (core.HapticSoft).
func (h *Haptics) Soft() { h.Play(core.HapticSoft) }

// Rigid plays a rigid impact haptic (core.HapticRigid).
func (h *Haptics) Rigid() { h.Play(core.HapticRigid) }

// Success plays a positive outcome haptic (core.HapticSuccess).
func (h *Haptics) Success() { h.Play(core.HapticSuccess) }

// Warning plays a warning outcome haptic (core.HapticWarning).
func (h *Haptics) Warning() { h.Play(core.HapticWarning) }

// Error plays an error/failure outcome haptic (core.HapticError).
func (h *Haptics) Error() { h.Play(core.HapticError) }

// Rumble starts a timed rumble with lowFreq and highFreq motor strengths in [0, 1] for duration.
// Calling Rumble with duration <= 0 or both strengths <= 0 stops any active rumble.
// Step the rumble scheduler by calling Update(dt) from gameloop.Loop.Update.
func (h *Haptics) Rumble(lowFreq, highFreq float32, duration time.Duration) {
	if h == nil {
		return
	}
	low := clampFloat32Unit(lowFreq)
	high := clampFloat32Unit(highFreq)
	if duration <= 0 || (low == 0 && high == 0) {
		h.stopOwnRumble()
		return
	}
	h.PlayPattern(RumbleStep{LowFreq: low, HighFreq: high, Duration: duration})
}

// PlayPattern runs a sequence of timed RumbleSteps, replacing any active rumble.
// Call Update(dt) on each gameloop.Loop step to advance the pattern.
func (h *Haptics) PlayPattern(steps ...RumbleStep) {
	if h == nil {
		return
	}
	if !h.canEmit() {
		h.stopOwnRumble()
		return
	}
	scale := h.VibrationScale()
	filtered := make([]RumbleStep, 0, len(steps))
	for _, s := range steps {
		if s.Duration <= 0 {
			continue
		}
		filtered = append(filtered, RumbleStep{
			LowFreq:  clampFloat32Unit(s.LowFreq) * scale,
			HighFreq: clampFloat32Unit(s.HighFreq) * scale,
			Duration: s.Duration,
		})
	}
	if len(filtered) == 0 {
		h.stopOwnRumble()
		return
	}
	h.steps = filtered
	h.stepIdx = 0
	h.rumbling = true
	h.beginStep(0)
}

// StopRumble immediately stops any active rumble or pattern on h (and any per-player children
// created with For) and stops the targeted controller or GamepadRumble override sink.
func (h *Haptics) StopRumble() {
	if h == nil {
		return
	}
	h.stopOwnRumble()
	for _, child := range h.children {
		child.stopOwnRumble()
	}
}

func (h *Haptics) stopOwnRumble() {
	h.steps = nil
	h.stepIdx = 0
	h.remaining = 0
	h.pulseAcc = 0
	h.rumbling = false
	h.stepPhone = false
	h.stopMotors()
}

func (h *Haptics) stopMotors() {
	if !h.motorOn {
		return
	}
	h.motorOn = false
	h.stopOverride()
	h.stopActivePad()
}

func (h *Haptics) stopOverride() {
	if !h.usedOverride {
		return
	}
	h.usedOverride = false
	if override := h.gamepadOverride(); override != nil {
		override(0, 0, 0)
	}
}

func (h *Haptics) stopActivePad() {
	if !h.activePadOn {
		return
	}
	padID := h.activePadID
	h.activePadOn = false
	h.activePadID = 0
	if cx := h.effectiveScope(); cx != nil {
		gamepad.StopRumble(cx, padID)
	}
}

// Rumbling reports whether a rumble or pattern is currently playing on h (or any per-player
// child created with For).
func (h *Haptics) Rumbling() bool {
	if h == nil {
		return false
	}
	if h.rumbling {
		return true
	}
	for _, child := range h.children {
		if child.rumbling {
			return true
		}
	}
	return false
}

// Update advances any active rumble or pattern on h (and any per-player children created with
// For) by dt, emitting periodic mobile haptic pulses when playing on a phone and ending or
// advancing steps as their durations expire. Call it from gameloop.Loop.Update.
func (h *Haptics) Update(dt time.Duration) {
	if h == nil {
		return
	}
	h.updateOwn(dt)
	for _, child := range h.children {
		child.updateOwn(dt)
	}
}

func (h *Haptics) updateOwn(dt time.Duration) {
	if !h.rumbling {
		return
	}
	if !h.canEmit() {
		h.stopOwnRumble()
		return
	}
	if h.player != nil {
		padID, hasPad := h.targetGamepad()
		if (h.activePadOn && (!hasPad || padID != h.activePadID)) || (h.stepPhone && hasPad) {
			h.stopOwnRumble()
			return
		}
	}
	if dt <= 0 {
		return
	}
	interval := h.pulseInterval()
	remDT := dt
	for h.rumbling && remDT > 0 {
		if remDT >= h.remaining {
			remDT -= h.remaining
			h.stepIdx++
			if h.stepIdx >= len(h.steps) {
				h.stopOwnRumble()
				return
			}
			h.beginStep(h.stepIdx)
			continue
		}
		h.remaining -= remDT
		step := h.steps[h.stepIdx]
		if h.stepPhone && (step.LowFreq > 0 || step.HighFreq > 0) {
			h.pulseAcc += remDT
			if h.pulseAcc >= interval {
				h.pulseAcc %= interval
				h.dispatchHaptic(rumbleHaptic(step.LowFreq, step.HighFreq))
			}
		}
		remDT = 0
	}
}

func (h *Haptics) beginStep(idx int) {
	step := h.steps[idx]
	h.remaining = step.Duration
	h.pulseAcc = 0
	if step.LowFreq <= 0 && step.HighFreq <= 0 {
		h.stepPhone = false
		h.stopMotors()
		return
	}

	padID, hasPad := h.targetGamepad()
	override := h.gamepadOverride()

	switch {
	case hasPad:
		h.stepPhone = false
		if override != nil {
			h.stopActivePad()
			h.motorOn = true
			h.usedOverride = true
			override(step.LowFreq, step.HighFreq, step.Duration)
			return
		}
		h.stopOverride()
		if h.activePadOn && h.activePadID != padID {
			h.stopActivePad()
		}
		h.motorOn = true
		h.activePadOn = true
		h.activePadID = padID
		if cx := h.effectiveScope(); cx != nil {
			gamepad.Rumble(cx, padID, step.LowFreq, step.HighFreq, step.Duration)
		}
	case h.player != nil:
		h.stopMotors()
		h.stepPhone = true
		h.dispatchHaptic(rumbleHaptic(step.LowFreq, step.HighFreq))
	default:
		h.stopActivePad()
		h.motorOn = true
		if override != nil {
			h.usedOverride = true
			override(step.LowFreq, step.HighFreq, step.Duration)
		}
		h.stepPhone = true
		h.dispatchHaptic(rumbleHaptic(step.LowFreq, step.HighFreq))
	}
}

func (h *Haptics) targetGamepad() (id int, ok bool) {
	if h == nil {
		return 0, false
	}
	if h.player != nil {
		if h.player.FallbackActive() {
			return 0, false
		}
		return h.player.GamepadID()
	}
	if h.hasGamepad {
		return h.gamepadID, true
	}
	return 0, false
}

func (h *Haptics) gamepadOverride() func(lowFreq, highFreq float32, duration time.Duration) {
	if h == nil {
		return nil
	}
	if h.GamepadRumble != nil {
		return h.GamepadRumble
	}
	if h.parent != nil {
		return h.parent.GamepadRumble
	}
	return nil
}

func (h *Haptics) effectiveScope() *core.Scope {
	if h == nil {
		return nil
	}
	if h.cx != nil {
		return h.cx
	}
	if h.parent != nil {
		return h.parent.cx
	}
	return nil
}

func (h *Haptics) canEmit() bool {
	if h == nil {
		return false
	}
	if !h.Enabled || h.paused || h.background || h.ownScale() <= 0 {
		return false
	}
	if h.parent != nil && (!h.parent.Enabled || h.parent.paused || h.parent.background || h.parent.ownScale() <= 0) {
		return false
	}
	if cx := h.effectiveScope(); cx != nil && cx.Disposed() {
		return false
	}
	return true
}

func (h *Haptics) dispatchHaptic(kind core.Haptic) {
	if cx := h.effectiveScope(); cx != nil {
		cx.PlayHaptic(kind)
	}
	if h.OnHaptic != nil {
		h.OnHaptic(kind)
	} else if h.parent != nil && h.parent.OnHaptic != nil {
		h.parent.OnHaptic(kind)
	}
}

func (h *Haptics) pulseInterval() time.Duration {
	if h.PulseInterval > 0 {
		return h.PulseInterval
	}
	if h.parent != nil {
		return h.parent.pulseInterval()
	}
	return defaultRumblePulseInterval
}

func scaleHaptic(kind core.Haptic, scale float32) core.Haptic {
	if scale >= 0.7 {
		return kind
	}
	switch kind {
	case core.HapticHeavy:
		if scale < 0.35 {
			return core.HapticLight
		}
		return core.HapticMedium
	case core.HapticRigid:
		if scale < 0.35 {
			return core.HapticSoft
		}
		return core.HapticMedium
	case core.HapticMedium:
		if scale <= 0.5 {
			return core.HapticLight
		}
		return core.HapticMedium
	default:
		return kind
	}
}

func rumbleHaptic(lowFreq, highFreq float32) core.Haptic {
	strength := max(lowFreq, highFreq)
	switch {
	case strength >= 0.7:
		return core.HapticHeavy
	case strength >= 0.35:
		return core.HapticMedium
	default:
		return core.HapticLight
	}
}

func clampFloat32Unit(v float32) float32 {
	if math.IsNaN(float64(v)) || v <= 0 {
		return 0
	}
	if v >= 1 {
		return 1
	}
	return v
}
