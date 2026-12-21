package save

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sound"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	// settingsKey is the dedicated key/filename stem used to persist player settings
	// outside the save-slot namespace.
	settingsKey = "settings"

	// MinCaptionScale is the minimum allowed AccessibilitySettings.CaptionScale multiplier.
	MinCaptionScale = 0.5
	// MaxCaptionScale is the maximum allowed AccessibilitySettings.CaptionScale multiplier.
	MaxCaptionScale = 3.0
	// MinGameSpeed is the slowest allowed AccessibilitySettings.GameSpeed multiplier.
	MinGameSpeed = 0.25
	// MaxGameSpeed is the fastest allowed AccessibilitySettings.GameSpeed multiplier.
	MaxGameSpeed = 2.0
	// MaxMinPressMs is the maximum allowed InputAssistSettings.MinPressMs in milliseconds.
	MaxMinPressMs = 2000
	// MaxAcceptDelayMs is the maximum allowed InputAssistSettings.AcceptDelayMs in milliseconds.
	MaxAcceptDelayMs = 2000

	// DefaultCaptionBackgroundOpacity is the default caption pill backdrop opacity (90%).
	DefaultCaptionBackgroundOpacity = 0.9

	// Canonical caption background color presets accepted by NormalizeCaptionBackground.
	CaptionBackgroundBlack = "black"
	CaptionBackgroundGray  = "gray"
	CaptionBackgroundBlue  = "blue"
	CaptionBackgroundWhite = "white"

	// Canonical caption text color presets accepted by NormalizeCaptionTextColor.
	CaptionTextWhite  = "white"
	CaptionTextYellow = "yellow"
	CaptionTextCyan   = "cyan"
	CaptionTextGreen  = "green"
	CaptionTextBlack  = "black"

	// Canonical caption size presets accepted by NormalizeCaptionSize.
	CaptionSizeSmall  = "small"
	CaptionSizeMedium = "medium"
	CaptionSizeLarge  = "large"
	CaptionSizeXLarge = "xlarge"
)

// AudioSettings holds player audio preferences stored independently of save slots.
type AudioSettings struct {
	// Master is the overall volume in [0, 1] (1.0 by default).
	Master float64 `json:"master"`
	// Groups maps audio group names (such as "music", "sfx", "ui") to volumes in [0, 1].
	Groups map[string]float64 `json:"groups,omitempty"`
	// Muted silences all audio without discarding the stored Master level.
	Muted bool `json:"muted"`
	// Mono forces positional voices to play centered at pan 0. Nil (the default) follows the
	// platform's mono audio switch (nsgo-dev/nsgo#2677); a non-nil pointer overrides it explicitly.
	Mono *bool `json:"mono,omitempty"`
	// Balance shifts stereo voice panning in [-1, 1] (-1 full left, 0 centered, +1 full right)
	// when mono audio is off.
	Balance float64 `json:"balance,omitempty"`
	// HeadphoneMode enables binaural HRTF 3D spatialization on sound.Mixer for headphone playback.
	// Mono audio mode always takes precedence and cleanly bypasses HRTF.
	HeadphoneMode bool `json:"headphone_mode,omitempty"`
}

// ResolveMono returns the effective mono setting given the platform's mono audio switch:
// *a.Mono when explicitly set, and systemMono when a.Mono is nil.
func (a AudioSettings) ResolveMono(systemMono bool) bool {
	if a.Mono != nil {
		return *a.Mono
	}
	return systemMono
}

// UnmarshalJSON decodes AudioSettings while preserving defaults for omitted fields
// and replacing Groups cleanly when "groups" is explicitly present in JSON.
func (a *AudioSettings) UnmarshalJSON(data []byte) error {
	type rawAudio struct {
		Master        *float64        `json:"master"`
		Groups        json.RawMessage `json:"groups"`
		Muted         *bool           `json:"muted"`
		Mono          json.RawMessage `json:"mono"`
		Balance       *float64        `json:"balance"`
		HeadphoneMode *bool           `json:"headphone_mode"`
	}
	var raw rawAudio
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Master != nil {
		a.Master = *raw.Master
	}
	if raw.Muted != nil {
		a.Muted = *raw.Muted
	}
	if len(raw.Mono) > 0 {
		trimmed := bytes.TrimSpace(raw.Mono)
		if bytes.Equal(trimmed, []byte("null")) {
			a.Mono = nil
		} else {
			var v bool
			if err := json.Unmarshal(trimmed, &v); err != nil {
				return err
			}
			a.Mono = &v
		}
	}
	if raw.Balance != nil {
		a.Balance = *raw.Balance
	}
	if raw.HeadphoneMode != nil {
		a.HeadphoneMode = *raw.HeadphoneMode
	}
	if len(raw.Groups) > 0 {
		trimmed := bytes.TrimSpace(raw.Groups)
		if bytes.Equal(trimmed, []byte("null")) {
			a.Groups = nil
		} else {
			var g map[string]float64
			if err := json.Unmarshal(trimmed, &g); err != nil {
				return err
			}
			a.Groups = g
		}
	}
	return nil
}

// DisplaySettings holds player display and presentation preferences.
type DisplaySettings struct {
	// Fullscreen puts the window in full screen on the chosen display, as the platform provides it (on macOS, native full screen in its own Space; on the web, the browser's full screen, granted only during a user gesture); false keeps it windowed.
	Fullscreen bool `json:"fullscreen"`
	// DisplayID is the ID, from core.Env.Displays, of the display full screen uses. It names a display the same way across launches and display changes, so a UI that offers displays sets it; when it is empty or the display is not connected, DisplayIndex chooses instead.
	DisplayID string `json:"display_id,omitempty"`
	// DisplayIndex is the position in core.Env.Displays of the display full screen uses when DisplayID is empty or not connected; out of range keeps the window's current display.
	DisplayIndex int    `json:"display_index"`
	ScaleMode    string `json:"scale_mode,omitempty"`
	IntegerScale bool   `json:"integer_scale"`
	// FrameCap is the most frames drawn a second, uncapped when 0.
	FrameCap int `json:"frame_cap"`
	// VSync requests vertical sync. NSGo v0.3.4 does not yet expose swap-interval control, so screen.Video does not apply this field and gameui.SettingsMenu hides the toggle by default.
	VSync bool `json:"vsync"`
	// AutoDropLowPower lowers the frame cap while the system is in low-power mode or under serious thermal pressure, and restores it once the condition clears.
	AutoDropLowPower bool `json:"auto_drop_low_power"`
	// Quality is the player's quality setting as quality.NormalizeSetting writes it: "auto" (the default) lets quality.Selector choose from the device and its frame times, and "low", "medium" or "high" holds that preset.
	Quality string `json:"quality,omitempty"`
}

// ControlSettings holds player preferences that affect camera look input and controller feedback. Sensitivity values are multipliers in [MinLookSensitivity, MaxLookSensitivity] on the game's declared binding sensitivity, where 1 keeps it (0 reads as 1). StickDeadZone is in [0, MaxStickDeadZone], where 0 turns the dead zone off. TriggerThreshold and Vibration are in [0, 1]; TriggerThreshold is stored for games that read analog triggers themselves.
type ControlSettings struct {
	MouseSensitivity float64 `json:"mouse_sensitivity"`
	StickSensitivity float64 `json:"stick_sensitivity"`
	TouchSensitivity float64 `json:"touch_sensitivity"`
	GyroSensitivity  float64 `json:"gyro_sensitivity"`
	InvertX          bool    `json:"invert_x"`
	InvertY          bool    `json:"invert_y"`
	StickDeadZone    float64 `json:"stick_dead_zone"`
	TriggerThreshold float64 `json:"trigger_threshold"`
	Vibration        float64 `json:"vibration"`
}

// CameraSettings holds player preferences used by first- and third-person cameras. FieldOfView is the vertical field of view in degrees, in [MinFieldOfView, MaxFieldOfView] (0 reads as 90). CameraBob and CameraSway are strengths in [0, 1].
type CameraSettings struct {
	FieldOfView float64 `json:"field_of_view"`
	CameraBob   float64 `json:"camera_bob"`
	CameraSway  float64 `json:"camera_sway"`
	MotionBlur  bool    `json:"motion_blur"`
}

// Ranges of ControlSettings and CameraSettings values, which Validate clamps to and gameui.SettingsMenu's sliders span.
const (
	MinLookSensitivity = 0.1
	MaxLookSensitivity = 5
	MaxStickDeadZone   = 0.95
	MinFieldOfView     = 40
	MaxFieldOfView     = 120
)

// Validate clamps every value to its documented range, replacing NaN and zero sensitivities with the defaults.
func (c *ControlSettings) Validate() {
	c.MouseSensitivity = clampPositiveRange(c.MouseSensitivity, MinLookSensitivity, MaxLookSensitivity, 1)
	c.StickSensitivity = clampPositiveRange(c.StickSensitivity, MinLookSensitivity, MaxLookSensitivity, 1)
	c.TouchSensitivity = clampPositiveRange(c.TouchSensitivity, MinLookSensitivity, MaxLookSensitivity, 1)
	c.GyroSensitivity = clampPositiveRange(c.GyroSensitivity, MinLookSensitivity, MaxLookSensitivity, 1)
	c.StickDeadZone = clampUnit(c.StickDeadZone, 0.15)
	if c.StickDeadZone > MaxStickDeadZone {
		c.StickDeadZone = MaxStickDeadZone
	}
	c.TriggerThreshold = clampUnit(c.TriggerThreshold, 0.5)
	c.Vibration = clampUnit(c.Vibration, 1)
}

// Validate clamps every value to its documented range, replacing NaN and a zero field of view with the defaults.
func (c *CameraSettings) Validate() {
	c.FieldOfView = clampPositiveRange(c.FieldOfView, MinFieldOfView, MaxFieldOfView, 90)
	c.CameraBob = clampUnit(c.CameraBob, 1)
	c.CameraSway = clampUnit(c.CameraSway, 1)
}

// CaptionSettings holds player-customizable presentation and per-kind filtering
// preferences for live captions.
type CaptionSettings struct {
	// Background is a canonical backdrop color name ("black", "gray", "blue", "white")
	// or a 6-digit hex color ("#rrggbb"). Empty defaults to "black".
	Background string `json:"background,omitempty"`
	// BackgroundOpacity is the backdrop opacity in [0, 1] (0.9 by default; 0 is transparent).
	// Use SetBackgroundOpacity(0) to distinguish an explicit transparent backdrop from a zero-value struct.
	BackgroundOpacity float64 `json:"background_opacity"`
	// BackgroundOpacitySet reports whether BackgroundOpacity was set explicitly (including 0).
	BackgroundOpacitySet bool `json:"background_opacity_set,omitempty"`
	// TextColor is a canonical text color name ("white", "yellow", "cyan", "green", "black")
	// or a 6-digit hex color ("#rrggbb"). Empty defaults to "white".
	TextColor string `json:"text_color,omitempty"`
	// SpeakerColors tints speaker names with distinct per-speaker colors (true by default).
	// Use SetSpeakerColors(false) to distinguish an explicit off choice from a zero-value struct.
	SpeakerColors bool `json:"speaker_colors"`
	// SpeakerColorsSet reports whether SpeakerColors was set explicitly (including false).
	SpeakerColorsSet bool `json:"speaker_colors_set,omitempty"`
	// Dialogue enables main spoken dialogue captions when Captions is enabled (true by default).
	// Use SetDialogue(false) to distinguish an explicit off choice from a zero-value struct.
	Dialogue bool `json:"dialogue"`
	// DialogueSet reports whether Dialogue was set explicitly (including false).
	DialogueSet bool `json:"dialogue_set,omitempty"`
	// Chatter enables ambient / background NPC chatter captions when Captions is enabled.
	Chatter bool `json:"chatter,omitempty"`
	// Sounds enables non-speech sound-effect and music captions (paired with AccessibilitySettings.SFXCaptions).
	Sounds bool `json:"sounds,omitempty"`
	// SoundsSet reports whether Sounds was set explicitly (including false).
	SoundsSet bool `json:"sounds_set,omitempty"`
	// Size selects a caption text size preset ("small", "medium", "large", "xlarge"; default "medium").
	Size string `json:"size,omitempty"`
}

// DefaultCaptionSettings returns a CaptionSettings populated with readable defaults.
func DefaultCaptionSettings() CaptionSettings {
	return CaptionSettings{
		Background:        CaptionBackgroundBlack,
		BackgroundOpacity: DefaultCaptionBackgroundOpacity,
		TextColor:         CaptionTextWhite,
		SpeakerColors:     true,
		Dialogue:          true,
		Chatter:           false,
		Sounds:            false,
		Size:              CaptionSizeMedium,
	}
}

// UnmarshalJSON decodes CaptionSettings while preserving defaults for omitted
// fields and recording explicit false/0 overrides when present in JSON.
func (c *CaptionSettings) UnmarshalJSON(data []byte) error {
	type rawCaption struct {
		Background           *string  `json:"background"`
		BackgroundOpacity    *float64 `json:"background_opacity"`
		BackgroundOpacitySet *bool    `json:"background_opacity_set"`
		TextColor            *string  `json:"text_color"`
		SpeakerColors        *bool    `json:"speaker_colors"`
		SpeakerColorsSet     *bool    `json:"speaker_colors_set"`
		Dialogue             *bool    `json:"dialogue"`
		DialogueSet          *bool    `json:"dialogue_set"`
		Chatter              *bool    `json:"chatter"`
		Sounds               *bool    `json:"sounds"`
		SoundsSet            *bool    `json:"sounds_set"`
		Size                 *string  `json:"size"`
	}
	var raw rawCaption
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if raw.Background != nil {
		c.Background = *raw.Background
	}
	if raw.BackgroundOpacity != nil {
		c.BackgroundOpacity = *raw.BackgroundOpacity
		if *raw.BackgroundOpacity == 0 {
			c.BackgroundOpacitySet = true
		}
	}
	if raw.BackgroundOpacitySet != nil {
		c.BackgroundOpacitySet = *raw.BackgroundOpacitySet
	}
	if raw.TextColor != nil {
		c.TextColor = *raw.TextColor
	}
	if raw.SpeakerColors != nil {
		c.SpeakerColors = *raw.SpeakerColors
		if !*raw.SpeakerColors {
			c.SpeakerColorsSet = true
		}
	}
	if raw.SpeakerColorsSet != nil {
		c.SpeakerColorsSet = *raw.SpeakerColorsSet
	}
	if raw.Dialogue != nil {
		c.Dialogue = *raw.Dialogue
		if !*raw.Dialogue {
			c.DialogueSet = true
		}
	}
	if raw.DialogueSet != nil {
		c.DialogueSet = *raw.DialogueSet
	}
	if raw.Chatter != nil {
		c.Chatter = *raw.Chatter
	}
	if raw.Sounds != nil {
		c.Sounds = *raw.Sounds
		if !*raw.Sounds {
			c.SoundsSet = true
		}
	}
	if raw.SoundsSet != nil {
		c.SoundsSet = *raw.SoundsSet
	}
	if raw.Size != nil {
		c.Size = *raw.Size
	}
	return nil
}

// NormalizeCaptionBackground returns the canonical background color name or
// lowercase "#rrggbb" hex string, defaulting unrecognized/empty inputs to "black".
func NormalizeCaptionBackground(s string) string {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	switch trimmed {
	case "", CaptionBackgroundBlack:
		return CaptionBackgroundBlack
	case CaptionBackgroundGray, "grey", "dark", "charcoal":
		return CaptionBackgroundGray
	case CaptionBackgroundBlue, "navy":
		return CaptionBackgroundBlue
	case CaptionBackgroundWhite, "light":
		return CaptionBackgroundWhite
	default:
		if isHexRGB(trimmed) {
			return trimmed
		}
		return CaptionBackgroundBlack
	}
}

// NormalizeCaptionTextColor returns the canonical text color name or lowercase
// "#rrggbb" hex string, defaulting unrecognized/empty inputs to "white".
func NormalizeCaptionTextColor(s string) string {
	trimmed := strings.ToLower(strings.TrimSpace(s))
	switch trimmed {
	case "", CaptionTextWhite:
		return CaptionTextWhite
	case CaptionTextYellow, CaptionTextCyan, CaptionTextGreen, CaptionTextBlack:
		return trimmed
	default:
		if isHexRGB(trimmed) {
			return trimmed
		}
		return CaptionTextWhite
	}
}

// NormalizeCaptionSize returns the canonical caption size preset ("small",
// "medium", "large", or "xlarge"), defaulting unrecognized/empty inputs to "medium".
func NormalizeCaptionSize(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case CaptionSizeSmall, "sm":
		return CaptionSizeSmall
	case "", CaptionSizeMedium, "normal", "default":
		return CaptionSizeMedium
	case CaptionSizeLarge, "lg":
		return CaptionSizeLarge
	case CaptionSizeXLarge, "extra-large", "extra_large", "xl":
		return CaptionSizeXLarge
	default:
		return CaptionSizeMedium
	}
}

// CaptionSizeScale returns the text size multiplier for a caption size preset
// ("small" = 0.75, "medium" = 1.0, "large" = 1.25, "xlarge" = 1.5).
func CaptionSizeScale(size string) float64 {
	switch NormalizeCaptionSize(size) {
	case CaptionSizeSmall:
		return 0.75
	case CaptionSizeLarge:
		return 1.25
	case CaptionSizeXLarge:
		return 1.5
	default:
		return 1.0
	}
}

func isHexRGB(s string) bool {
	if len(s) != 7 || s[0] != '#' {
		return false
	}
	for i := 1; i < 7; i++ {
		ch := s[i]
		if !((ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'f')) {
			return false
		}
	}
	return true
}

// Validate normalizes preset names and clamps BackgroundOpacity into [0, 1] in place.
func (c *CaptionSettings) Validate() {
	c.Background = NormalizeCaptionBackground(c.Background)
	c.TextColor = NormalizeCaptionTextColor(c.TextColor)
	c.Size = NormalizeCaptionSize(c.Size)
	if !c.BackgroundOpacitySet && c.BackgroundOpacity == 0 {
		c.BackgroundOpacity = DefaultCaptionBackgroundOpacity
	} else {
		if math.IsNaN(c.BackgroundOpacity) {
			c.BackgroundOpacity = DefaultCaptionBackgroundOpacity
		} else {
			if c.BackgroundOpacity < 0 {
				c.BackgroundOpacity = 0
				c.BackgroundOpacitySet = true
			} else if c.BackgroundOpacity > 1 {
				c.BackgroundOpacity = 1
			}
		}
	}
	if !c.SpeakerColorsSet && !c.SpeakerColors {
		c.SpeakerColors = true
	}
	if !c.DialogueSet && !c.Dialogue {
		c.Dialogue = true
	}
}

// SetBackgroundOpacity clamps v into [0, 1] and marks BackgroundOpacitySet so an
// explicit 0 (transparent background) is preserved across Validate and JSON saves.
func (c *CaptionSettings) SetBackgroundOpacity(v float64) {
	if math.IsNaN(v) {
		v = DefaultCaptionBackgroundOpacity
	}
	c.BackgroundOpacity = clampUnit(v, DefaultCaptionBackgroundOpacity)
	c.BackgroundOpacitySet = true
}

// EffectiveBackgroundOpacity returns the active caption backdrop opacity in [0, 1].
func (c CaptionSettings) EffectiveBackgroundOpacity() float64 {
	if !c.BackgroundOpacitySet && c.BackgroundOpacity == 0 {
		return DefaultCaptionBackgroundOpacity
	}
	return clampUnit(c.BackgroundOpacity, DefaultCaptionBackgroundOpacity)
}

// SetSpeakerColors records an explicit speaker-color preference (including false).
func (c *CaptionSettings) SetSpeakerColors(v bool) {
	c.SpeakerColors = v
	c.SpeakerColorsSet = true
}

// EffectiveSpeakerColors reports whether distinct per-speaker colors are enabled.
func (c CaptionSettings) EffectiveSpeakerColors() bool {
	if c.SpeakerColorsSet || c.SpeakerColors {
		return c.SpeakerColors
	}
	return true
}

// SetDialogue records an explicit main-dialogue caption toggle (including false).
func (c *CaptionSettings) SetDialogue(v bool) {
	c.Dialogue = v
	c.DialogueSet = true
}

// EffectiveDialogue reports whether main spoken dialogue captions are enabled.
func (c CaptionSettings) EffectiveDialogue() bool {
	if c.DialogueSet || c.Dialogue {
		return c.Dialogue
	}
	return true
}

// SetSounds records an explicit sound-effects/music caption toggle (including false).
func (c *CaptionSettings) SetSounds(v bool) {
	c.Sounds = v
	c.SoundsSet = true
}

// AccessibilitySettings holds player accessibility and gameplay-assist preferences.
type AccessibilitySettings struct {
	Captions bool `json:"captions"`
	// CaptionsSet reports whether Captions was chosen explicitly (including false) rather than following a platform caption preference.
	CaptionsSet bool `json:"captions_set,omitempty"`
	// SFXCaptions enables captions for non-speech sound effects (footsteps, explosions, directional cues).
	SFXCaptions bool `json:"sfx_captions,omitempty"`
	// Caption holds player-chosen caption presentation (background, opacity, text color, speaker colors, size) and per-kind toggles (dialogue, chatter, sounds).
	Caption CaptionSettings `json:"caption"`
	// CaptionScale is the subtitle/UI text scale factor in [MinCaptionScale, MaxCaptionScale] (1.0 by default).
	// When CaptionScaleSet is false and CaptionScale is 0 or 1.0, EffectiveCaptionScale follows core.Env.FontScale.
	CaptionScale float64 `json:"caption_scale"`
	// CaptionScaleSet reports whether CaptionScale was chosen explicitly (including 1.0) rather than following core.Env.FontScale.
	CaptionScaleSet bool `json:"caption_scale_set,omitempty"`
	// ColorBlindMode is the canonical color-vision mode ("none", "protanopia", "deuteranopia", "tritanopia", "high-contrast", or "achromatopsia").
	// "normal" is accepted on load and normalized to "none".
	ColorBlindMode string `json:"color_blind_mode,omitempty"`
	// ColorBlindSeverity scales the color-vision frame filter intensity in [0, 1] (1.0 by default).
	// When ColorBlindSeveritySet is false and ColorBlindSeverity is 0, EffectiveColorBlindSeverity returns 1.0.
	ColorBlindSeverity float64 `json:"color_blind_severity"`
	// ColorBlindSeveritySet reports whether ColorBlindSeverity was set explicitly (including 0.0).
	ColorBlindSeveritySet bool `json:"color_blind_severity_set,omitempty"`
	ReduceMotion          bool `json:"reduce_motion"`
	// ReduceMotionSet reports whether ReduceMotion was chosen explicitly (including false) rather than following core.Env.ReduceMotion.
	ReduceMotionSet bool `json:"reduce_motion_set,omitempty"`
	HighContrast    bool `json:"high_contrast"`
	// HighContrastSet reports whether HighContrast was chosen explicitly (including false) rather than following core.Env.IncreaseContrast.
	HighContrastSet bool `json:"high_contrast_set,omitempty"`
	// ReduceFlashes disables full-screen flash effects independently of ReduceMotion.
	ReduceFlashes bool `json:"reduce_flashes,omitempty"`
	// ScreenShake is the camera shake intensity in [0, 1] (1.0 by default, 0 disables shake).
	ScreenShake float64 `json:"screen_shake"`
	// GameSpeed is the gameplay speed multiplier in [MinGameSpeed, MaxGameSpeed] (1.0 by default).
	GameSpeed float64 `json:"game_speed"`
	// Invincibility disables player damage when supported by the game.
	Invincibility bool `json:"invincibility,omitempty"`
	// AutoAim enables aim assistance when supported by the game.
	AutoAim bool `json:"auto_aim,omitempty"`
	// HoldToToggle turns held inputs into toggles when supported by the game.
	HoldToToggle bool `json:"hold_to_toggle,omitempty"`
}

// NormalizeColorBlindMode returns the canonical color-vision mode name for mode,
// accepting both "none" and "normal" (and empty string) as "none", and normalizing
// "high-contrast", "highcontrast", and "high_contrast" to "high-contrast".
// Known names are lowercased; unknown non-empty names are trimmed and preserved.
func NormalizeColorBlindMode(mode string) string {
	trimmed := strings.TrimSpace(mode)
	switch strings.ToLower(trimmed) {
	case "", "none", "normal":
		return "none"
	case "protanopia":
		return "protanopia"
	case "deuteranopia":
		return "deuteranopia"
	case "tritanopia":
		return "tritanopia"
	case "high-contrast", "highcontrast", "high_contrast":
		return "high-contrast"
	case "achromatopsia":
		return "achromatopsia"
	default:
		return trimmed
	}
}

// Validate clamps out-of-range numeric fields and normalizes ColorBlindMode and Caption in place.
func (a *AccessibilitySettings) Validate() {
	a.Caption.Validate()
	a.CaptionScale = clampPositiveRange(a.CaptionScale, MinCaptionScale, MaxCaptionScale, 1.0)
	a.ColorBlindMode = NormalizeColorBlindMode(a.ColorBlindMode)
	if a.ColorBlindSeveritySet || a.ColorBlindSeverity != 0 {
		a.ColorBlindSeverity = clampUnit(a.ColorBlindSeverity, 1.0)
	}
	a.ScreenShake = clampUnit(a.ScreenShake, 1.0)
	a.GameSpeed = clampPositiveRange(a.GameSpeed, MinGameSpeed, MaxGameSpeed, 1.0)
}

// SetColorBlindSeverity clamps v into [0, 1] (defaulting NaN to 1.0) and marks
// ColorBlindSeveritySet so explicit 0.0 is preserved instead of defaulting to 1.0.
func (a *AccessibilitySettings) SetColorBlindSeverity(v float64) {
	a.ColorBlindSeverity = clampUnit(v, 1.0)
	a.ColorBlindSeveritySet = true
}

// ClearColorBlindSeverity clears the explicit severity flag and restores the default 1.0.
func (a *AccessibilitySettings) ClearColorBlindSeverity() {
	a.ColorBlindSeverity = 1.0
	a.ColorBlindSeveritySet = false
}

// EffectiveColorBlindSeverity returns the color-vision filter strength in [0, 1].
// When ColorBlindSeveritySet is false and ColorBlindSeverity is 0, it defaults to 1.0
// so structs that set only ColorBlindMode get a full-strength filter.
func (a AccessibilitySettings) EffectiveColorBlindSeverity() float64 {
	if a.ColorBlindSeveritySet || a.ColorBlindSeverity != 0 {
		return clampUnit(a.ColorBlindSeverity, 1.0)
	}
	return 1.0
}

// SetCaptions records an explicit captions preference so it overrides any
// platform caption preference even when v is false.
func (a *AccessibilitySettings) SetCaptions(v bool) {
	a.Captions = v
	a.CaptionsSet = true
}

// ClearCaptions clears the explicit captions override so EffectiveCaptions
// follows the platform caption preference when supported.
func (a *AccessibilitySettings) ClearCaptions() {
	a.Captions = false
	a.CaptionsSet = false
}

// EffectiveCaptions reports whether captions are enabled, using the player's
// explicit choice when Captions or CaptionsSet is true and otherwise checking
// the platform caption preference when exposed by env (nsgo-dev/nsgo#2677).
func (a AccessibilitySettings) EffectiveCaptions(env *core.Env) bool {
	if a.Captions || a.CaptionsSet {
		return a.Captions
	}
	if env != nil {
		if p, ok := any(env).(interface{ ClosedCaptions() bool }); ok {
			return p.ClosedCaptions()
		}
		if p, ok := any(env).(interface{ Captions() bool }); ok {
			return p.Captions()
		}
	}
	return false
}

// SetSoundCaptions updates both SFXCaptions and Caption.Sounds together so
// legacy and structured sound-caption toggles stay synchronized.
func (a *AccessibilitySettings) SetSoundCaptions(v bool) {
	a.SFXCaptions = v
	a.Caption.SetSounds(v)
}

// EffectiveSoundCaptions reports whether non-speech sound and music captions
// are enabled, respecting an explicit Caption.SetSounds call and otherwise
// honoring either SFXCaptions or Caption.Sounds.
func (a AccessibilitySettings) EffectiveSoundCaptions() bool {
	if a.Caption.SoundsSet {
		return a.Caption.Sounds
	}
	return a.SFXCaptions || a.Caption.Sounds
}

// SetReduceMotion records an explicit reduced-motion preference so it overrides
// the platform setting even when v is false.
func (a *AccessibilitySettings) SetReduceMotion(v bool) {
	a.ReduceMotion = v
	a.ReduceMotionSet = true
}

// ClearReduceMotion clears the explicit reduced-motion override so
// EffectiveReduceMotion follows the platform setting again.
func (a *AccessibilitySettings) ClearReduceMotion() {
	a.ReduceMotion = false
	a.ReduceMotionSet = false
}

// EffectiveReduceMotion reports whether reduced motion is active, using the
// player's explicit choice when ReduceMotion or ReduceMotionSet is true and
// otherwise falling back to env.ReduceMotion when env is non-nil.
func (a AccessibilitySettings) EffectiveReduceMotion(env *core.Env) bool {
	if a.ReduceMotion || a.ReduceMotionSet {
		return a.ReduceMotion
	}
	if env != nil {
		return env.ReduceMotion()
	}
	return false
}

// SetHighContrast records an explicit high-contrast preference so it overrides
// the platform setting even when v is false.
func (a *AccessibilitySettings) SetHighContrast(v bool) {
	a.HighContrast = v
	a.HighContrastSet = true
}

// ClearHighContrast clears the explicit high-contrast override so
// EffectiveHighContrast follows the platform setting again.
func (a *AccessibilitySettings) ClearHighContrast() {
	a.HighContrast = false
	a.HighContrastSet = false
}

// EffectiveHighContrast reports whether high contrast is active, using the
// player's explicit choice when HighContrast or HighContrastSet is true and
// otherwise falling back to env.IncreaseContrast when env is non-nil.
func (a AccessibilitySettings) EffectiveHighContrast(env *core.Env) bool {
	if a.HighContrast || a.HighContrastSet {
		return a.HighContrast
	}
	if env != nil {
		return env.IncreaseContrast()
	}
	return false
}

// SetCaptionScale clamps v into [MinCaptionScale, MaxCaptionScale] (defaulting
// NaN/Inf/0 to 1.0) and marks CaptionScaleSet so it overrides core.Env.FontScale
// even when set to 1.0.
func (a *AccessibilitySettings) SetCaptionScale(v float64) {
	if math.IsInf(v, 0) {
		v = 1.0
	}
	a.CaptionScale = clampPositiveRange(v, MinCaptionScale, MaxCaptionScale, 1.0)
	a.CaptionScaleSet = true
}

// ClearCaptionScale clears the explicit scale override so EffectiveCaptionScale
// follows core.Env.FontScale again.
func (a *AccessibilitySettings) ClearCaptionScale() {
	a.CaptionScale = 1.0
	a.CaptionScaleSet = false
}

// EffectiveCaptionScale returns the active text/caption scale factor in
// [MinCaptionScale, MaxCaptionScale]. When CaptionScaleSet is false and
// CaptionScale is 0 or 1.0, it adopts env.FontScale (clamped to the valid
// range) when env is non-nil and reports a positive scale.
func (a AccessibilitySettings) EffectiveCaptionScale(env *core.Env) float64 {
	if a.CaptionScaleSet || (a.CaptionScale != 0 && a.CaptionScale != 1.0) {
		return clampPositiveRange(a.CaptionScale, MinCaptionScale, MaxCaptionScale, 1.0)
	}
	if env != nil {
		if fs := float64(env.FontScale()); fs > 0 && !math.IsNaN(fs) && !math.IsInf(fs, 0) {
			return clampPositiveRange(fs, MinCaptionScale, MaxCaptionScale, 1.0)
		}
	}
	return 1.0
}

// InputAssistSettings holds player-chosen motor accessibility assists persisted alongside Bindings.
type InputAssistSettings struct {
	// Toggle lists action names that latch on the first accepted press and release on the next.
	Toggle []string `json:"toggle,omitempty"`
	// MashToHold lists action names whose rapid-press mechanics count a single hold as repeated presses.
	MashToHold []string `json:"mash_to_hold,omitempty"`
	// MinPressMs is the minimum hold duration in milliseconds before a press counts (slow keys); 0 disables it.
	MinPressMs int `json:"min_press_ms,omitempty"`
	// AcceptDelayMs is the post-acceptance cooldown in milliseconds during which further presses of the same action are ignored (bounce keys); 0 disables it.
	AcceptDelayMs int `json:"accept_delay_ms,omitempty"`
}

// IsZero reports whether a enables no input motor assists.
func (a InputAssistSettings) IsZero() bool {
	return len(a.Toggle) == 0 && len(a.MashToHold) == 0 && a.MinPressMs == 0 && a.AcceptDelayMs == 0
}

// MinPress returns MinPressMs as a time.Duration (0 when non-positive).
func (a InputAssistSettings) MinPress() time.Duration {
	if a.MinPressMs <= 0 {
		return 0
	}
	return time.Duration(a.MinPressMs) * time.Millisecond
}

// SetMinPress stores d in MinPressMs, clamped to [0, MaxMinPressMs].
func (a *InputAssistSettings) SetMinPress(d time.Duration) {
	a.MinPressMs = clampAssistMillis(d, MaxMinPressMs)
}

// AcceptDelay returns AcceptDelayMs as a time.Duration (0 when non-positive).
func (a InputAssistSettings) AcceptDelay() time.Duration {
	if a.AcceptDelayMs <= 0 {
		return 0
	}
	return time.Duration(a.AcceptDelayMs) * time.Millisecond
}

// SetAcceptDelay stores d in AcceptDelayMs, clamped to [0, MaxAcceptDelayMs].
func (a *InputAssistSettings) SetAcceptDelay(d time.Duration) {
	a.AcceptDelayMs = clampAssistMillis(d, MaxAcceptDelayMs)
}

// Validate normalizes action name lists (trimmed, unique, sorted) and clamps millisecond timings in place.
func (a *InputAssistSettings) Validate() {
	a.Toggle = normalizeAssistActionNames(a.Toggle)
	a.MashToHold = normalizeAssistActionNames(a.MashToHold)
	if a.MinPressMs < 0 {
		a.MinPressMs = 0
	} else if a.MinPressMs > MaxMinPressMs {
		a.MinPressMs = MaxMinPressMs
	}
	if a.AcceptDelayMs < 0 {
		a.AcceptDelayMs = 0
	} else if a.AcceptDelayMs > MaxAcceptDelayMs {
		a.AcceptDelayMs = MaxAcceptDelayMs
	}
}

func clampAssistMillis(d time.Duration, maxMs int) int {
	if d <= 0 {
		return 0
	}
	ms := int(math.Round(float64(d) / float64(time.Millisecond)))
	if ms < 0 {
		return 0
	}
	if ms > maxMs {
		return maxMs
	}
	return ms
}

func normalizeAssistActionNames(names []string) []string {
	if len(names) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(names))
	out := make([]string, 0, len(names))
	for _, raw := range names {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		if _, dup := seen[name]; dup {
			continue
		}
		seen[name] = struct{}{}
		out = append(out, name)
	}
	if len(out) == 0 {
		return nil
	}
	slices.Sort(out)
	return out
}

// Settings holds typed, versioned player preferences kept completely separate from save slots.
type Settings struct {
	Audio         AudioSettings              `json:"audio"`
	Bindings      map[string][]string        `json:"bindings,omitempty"`
	InputAssists  InputAssistSettings        `json:"input_assists,omitzero"`
	Display       DisplaySettings            `json:"display"`
	Controls      ControlSettings            `json:"controls"`
	Camera        CameraSettings             `json:"camera"`
	Locale        string                     `json:"locale,omitempty"`
	Accessibility AccessibilitySettings      `json:"accessibility"`
	Custom        map[string]json.RawMessage `json:"custom,omitempty"`
}

// DefaultSettings returns a Settings populated with sane defaults.
func DefaultSettings() Settings {
	return Settings{
		Audio: AudioSettings{
			Master: 1.0,
			Groups: map[string]float64{
				"music": 1.0,
				"sfx":   1.0,
				"ui":    1.0,
			},
			Muted: false,
		},
		Bindings: map[string][]string{},
		Display: DisplaySettings{
			Fullscreen:       false,
			DisplayIndex:     0,
			ScaleMode:        "fit",
			IntegerScale:     false,
			FrameCap:         0,
			VSync:            true,
			AutoDropLowPower: true,
			Quality:          qualityAuto,
		},
		Controls: ControlSettings{
			MouseSensitivity: 1,
			StickSensitivity: 1,
			TouchSensitivity: 1,
			GyroSensitivity:  1,
			StickDeadZone:    0.15,
			TriggerThreshold: 0.5,
			Vibration:        1,
		},
		Camera: CameraSettings{FieldOfView: 90, CameraBob: 1, CameraSway: 1},
		Locale: "",
		Accessibility: AccessibilitySettings{
			Captions:           false,
			Caption:            DefaultCaptionSettings(),
			CaptionScale:       1.0,
			ColorBlindMode:     "none",
			ColorBlindSeverity: 1.0,
			ReduceMotion:       false,
			HighContrast:       false,
			ScreenShake:        1.0,
			GameSpeed:          1.0,
		},
	}
}

// Validate clamps out-of-range numeric fields and normalizes empty/whitespace strings in place.
func (s *Settings) Validate() {
	s.Audio.Master = clampUnit(s.Audio.Master, 1.0)
	for group, vol := range s.Audio.Groups {
		s.Audio.Groups[group] = clampUnit(vol, 1.0)
	}
	s.Audio.Balance = clampSignedUnit(s.Audio.Balance)

	if s.Display.DisplayIndex < 0 {
		s.Display.DisplayIndex = 0
	}
	s.Display.DisplayID = strings.TrimSpace(s.Display.DisplayID)
	if s.Display.FrameCap < 0 {
		s.Display.FrameCap = 0
	}
	s.Display.ScaleMode = strings.TrimSpace(s.Display.ScaleMode)
	if s.Display.ScaleMode == "" {
		s.Display.ScaleMode = "fit"
	}
	s.Display.Quality = normalizeQuality(s.Display.Quality)
	s.Controls.Validate()
	s.Camera.Validate()

	s.Locale = strings.TrimSpace(s.Locale)

	// Migrate legacy Custom["reduce_flashes"] (used before ReduceFlashes became a typed field).
	if raw, ok := s.Custom["reduce_flashes"]; ok {
		if !s.Accessibility.ReduceFlashes {
			var v bool
			if err := json.Unmarshal(raw, &v); err == nil {
				s.Accessibility.ReduceFlashes = v
			}
		}
		delete(s.Custom, "reduce_flashes")
		if len(s.Custom) == 0 {
			s.Custom = nil
		}
	}

	s.Accessibility.Validate()
	s.InputAssists.Validate()
}

// qualityAuto is quality.SettingAuto. save is stable and quality is experimental, so save keeps its own copy of the setting's names rather than importing quality; quality's tests check that the two agree.
const qualityAuto = "auto"

// normalizeQuality returns the canonical form of a quality setting as quality.NormalizeSetting does, ignoring case and surrounding space, and "auto" for anything it does not name.
func normalizeQuality(q string) string {
	switch t := strings.ToLower(strings.TrimSpace(q)); t {
	case "low", "medium", "high":
		return t
	default:
		return qualityAuto
	}
}

func clampUnit(v, defaultVal float64) float64 {
	if math.IsNaN(v) {
		return defaultVal
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func clampSignedUnit(v float64) float64 {
	if math.IsNaN(v) {
		return 0
	}
	if v < -1 {
		return -1
	}
	if v > 1 {
		return 1
	}
	if v == 0 {
		return 0
	}
	return v
}

func clampPositiveRange(v, minVal, maxVal, defaultVal float64) float64 {
	if math.IsNaN(v) || v == 0 {
		return defaultVal
	}
	if v < minVal {
		return minVal
	}
	if v > maxVal {
		return maxVal
	}
	return v
}

func cloneSettings(s Settings) Settings {
	out := s
	if s.Audio.Groups != nil {
		out.Audio.Groups = maps.Clone(s.Audio.Groups)
	}
	if s.Audio.Mono != nil {
		v := *s.Audio.Mono
		out.Audio.Mono = &v
	}
	if s.Bindings != nil {
		out.Bindings = make(map[string][]string, len(s.Bindings))
		for action, inputs := range s.Bindings {
			out.Bindings[action] = slices.Clone(inputs)
		}
	}
	if s.InputAssists.Toggle != nil {
		out.InputAssists.Toggle = slices.Clone(s.InputAssists.Toggle)
	}
	if s.InputAssists.MashToHold != nil {
		out.InputAssists.MashToHold = slices.Clone(s.InputAssists.MashToHold)
	}
	if s.Custom != nil {
		out.Custom = make(map[string]json.RawMessage, len(s.Custom))
		for k, v := range s.Custom {
			out.Custom[k] = slices.Clone(v)
		}
	}
	return out
}

// SettingsSchema describes the version and step-by-step migrations for a SettingsStore.
type SettingsSchema struct {
	// Version is the current settings schema version written by Save and expected by Load; 1 when 0 or negative.
	Version int
	// Migrations maps a version v to the Migration that upgrades settings JSON data from v to v+1.
	Migrations map[int]Migration
}

type settingsConfig struct {
	version    int
	migrations map[int]Migration
}

// SettingsOption configures a SettingsStore or DefaultSettingsStore.
type SettingsOption func(*settingsConfig)

// WithSettingsVersion sets the settings store's current schema version. Versions below 1 are treated as 1.
func WithSettingsVersion(v int) SettingsOption {
	return func(c *settingsConfig) {
		c.version = v
	}
}

// WithSettingsMigration registers fn to migrate settings JSON data from version from to from+1.
func WithSettingsMigration(from int, fn Migration) SettingsOption {
	return func(c *settingsConfig) {
		if c.migrations == nil {
			c.migrations = make(map[int]Migration)
		}
		c.migrations[from] = fn
	}
}

// WithSettingsMigrations registers each migration in m, keyed by its starting version (from to from+1).
func WithSettingsMigrations(m map[int]Migration) SettingsOption {
	return func(c *settingsConfig) {
		if len(m) == 0 {
			return
		}
		if c.migrations == nil {
			c.migrations = make(map[int]Migration, len(m))
		}
		for from, fn := range m {
			c.migrations[from] = fn
		}
	}
}

// WithSettingsSchema applies schema's Version and Migrations to a settings store.
func WithSettingsSchema(schema SettingsSchema) SettingsOption {
	return func(c *settingsConfig) {
		if schema.Version > 0 {
			c.version = schema.Version
		}
		if len(schema.Migrations) > 0 {
			if c.migrations == nil {
				c.migrations = make(map[int]Migration, len(schema.Migrations))
			}
			for from, fn := range schema.Migrations {
				c.migrations[from] = fn
			}
		}
	}
}

// settingsBackend isolates settings persistence from save-slot keys while reusing the same underlying storage or directory.
type settingsBackend interface {
	read() ([]byte, error)
	readBackup() ([]byte, error)
	write(data []byte) error
	delete() error
	exists() bool
}

func adaptSettingsBackend(b Backend) settingsBackend {
	if b == nil {
		return nil
	}
	// Settings are not save slots: see through wrappers so they stay under the wrapped backend's own settings key.
	for {
		w, ok := b.(interface{ Unwrap() Backend })
		if !ok {
			break
		}
		inner := w.Unwrap()
		if inner == nil {
			break
		}
		b = inner
	}
	if sb, ok := b.(*storageBackend); ok {
		return &storageSettingsBackend{store: sb.store, prefix: sb.prefix}
	}
	return &slotSettingsBackend{backend: b}
}

type storageSettingsBackend struct {
	store  core.Storage
	prefix string
}

func (b *storageSettingsBackend) primaryKey() string {
	if b.prefix == "" {
		return settingsKey
	}
	return b.prefix + "." + settingsKey
}

func (b *storageSettingsBackend) backupKey() string {
	return b.primaryKey() + ".bak"
}

func (b *storageSettingsBackend) copyName(_ string, backup bool) string {
	if backup {
		return b.backupKey()
	}
	return b.primaryKey()
}

func (b *storageSettingsBackend) read() ([]byte, error) {
	v, ok := b.store.GetItem(b.primaryKey())
	if !ok {
		return nil, ErrNotFound
	}
	return []byte(v), nil
}

func (b *storageSettingsBackend) readBackup() ([]byte, error) {
	v, ok := b.store.GetItem(b.backupKey())
	if !ok {
		return nil, ErrNotFound
	}
	return []byte(v), nil
}

func (b *storageSettingsBackend) write(data []byte) error {
	primary := b.primaryKey()
	backup := b.backupKey()
	if prev, ok := b.store.GetItem(primary); ok && isValidEnvelope([]byte(prev)) {
		if err := b.store.SetItem(backup, prev); err != nil {
			return normalizeStorageFull(fmt.Errorf("save: write backup for %q: %w", settingsKey, err))
		}
	}
	if err := b.store.SetItem(primary, string(data)); err != nil {
		return normalizeStorageFull(fmt.Errorf("save: write %q: %w", settingsKey, err))
	}
	return nil
}

func (b *storageSettingsBackend) delete() error {
	b.store.RemoveItem(b.primaryKey())
	b.store.RemoveItem(b.backupKey())
	return nil
}

func (b *storageSettingsBackend) exists() bool {
	if _, ok := b.store.GetItem(b.primaryKey()); ok {
		return true
	}
	_, ok := b.store.GetItem(b.backupKey())
	return ok
}

type slotSettingsBackend struct {
	backend Backend
}

func (b *slotSettingsBackend) read() ([]byte, error)       { return b.backend.Read(settingsKey) }
func (b *slotSettingsBackend) readBackup() ([]byte, error) { return b.backend.ReadBackup(settingsKey) }
func (b *slotSettingsBackend) write(data []byte) error     { return b.backend.Write(settingsKey, data) }
func (b *slotSettingsBackend) delete() error               { return b.backend.Delete(settingsKey) }
func (b *slotSettingsBackend) exists() bool                { return b.backend.Exists(settingsKey) }

func (b *slotSettingsBackend) copyName(_ string, backup bool) string {
	return copyName(b.backend, settingsKey, backup)
}

// SettingsStore persists a versioned settings value of type T in a dedicated settings file or storage key,
// completely separate from save slots.
type SettingsStore[T any] struct {
	// Version is the current settings schema version written by Save and expected by Load; 1 when 0 or negative.
	Version int
	// Migrations maps a version v to the Migration that upgrades settings JSON data from v to v+1.
	Migrations map[int]Migration

	backend  settingsBackend
	defaults func() T

	subMu  sync.Mutex
	nextID uint64
	subs   map[uint64]func()
}

// Subscribe registers fn to run whenever Save, Reset, or Delete succeeds on s.
// Call the returned function to remove the subscription. A nil fn is a no-op.
func (s *SettingsStore[T]) Subscribe(fn func()) func() {
	if s == nil || fn == nil {
		return func() {}
	}
	s.subMu.Lock()
	if s.subs == nil {
		s.subs = make(map[uint64]func())
	}
	s.nextID++
	id := s.nextID
	s.subs[id] = fn
	s.subMu.Unlock()
	return func() {
		s.subMu.Lock()
		delete(s.subs, id)
		s.subMu.Unlock()
	}
}

func (s *SettingsStore[T]) notify() {
	s.subMu.Lock()
	if len(s.subs) == 0 {
		s.subMu.Unlock()
		return
	}
	ids := make([]uint64, 0, len(s.subs))
	for id := range s.subs {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	fns := make([]func(), 0, len(ids))
	for _, id := range ids {
		fns = append(fns, s.subs[id])
	}
	s.subMu.Unlock()
	for _, fn := range fns {
		fn()
	}
}

// NewSettingsStore returns a SettingsStore for T backed by backend.
//
// defaults supplies the baseline value returned when no settings exist yet, used as the base when unmarshaling
// partial JSON, and written on Reset. When defaults is nil, DefaultSettings() is used if T is Settings,
// otherwise the zero value of T.
func NewSettingsStore[T any](backend Backend, defaults func() T, opts ...SettingsOption) *SettingsStore[T] {
	cfg := settingsConfig{version: 1}
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	return &SettingsStore[T]{
		Version:    cfg.version,
		Migrations: cfg.migrations,
		backend:    adaptSettingsBackend(backend),
		defaults:   defaults,
	}
}

// RegisterMigration registers fn to upgrade settings JSON data from version from to from+1.
func (s *SettingsStore[T]) RegisterMigration(from int, fn Migration) {
	if s.Migrations == nil {
		s.Migrations = make(map[int]Migration)
	}
	s.Migrations[from] = fn
}

func (s *SettingsStore[T]) version() int {
	if s.Version <= 0 {
		return 1
	}
	return s.Version
}

func (s *SettingsStore[T]) defaultValue() T {
	if s.defaults != nil {
		return s.defaults()
	}
	var zero T
	if _, ok := any(zero).(Settings); ok {
		return any(DefaultSettings()).(T)
	}
	return zero
}

func validateValue[T any](v *T) {
	if val, ok := any(v).(interface{ Validate() }); ok {
		val.Validate()
	}
}

func cloneForSave[T any](v T) T {
	if st, ok := any(v).(Settings); ok {
		return any(cloneSettings(st)).(T)
	}
	return v
}

// Load reads settings, migrating older versions up to s.Version one step at a time and validating the result.
//
// If no settings have been saved yet, Load returns the store's default value and a nil error.
// If the primary copy is missing, unreadable or corrupted, Load recovers from the backup copy.
// Settings from a newer schema version return ErrFutureVersion without falling back to an older backup.
func (s *SettingsStore[T]) Load() (T, error) {
	var zero T
	if s.backend == nil {
		return zero, errors.New("save: settings store has no backend")
	}
	primary, primaryErr := s.backend.read()
	if primaryErr == nil {
		out := s.defaultValue()
		err := decodeEnvelope(copyName(s.backend, settingsKey, false), primary, s.version(), s.Migrations, &out, nil, SealOptions{}, nil)
		if err == nil {
			validateValue(&out)
			return out, nil
		}
		if errors.Is(err, ErrFutureVersion) || errors.Is(err, ErrMissingMigration) {
			return zero, err
		}
		if backup, bakErr := s.backend.readBackup(); bakErr == nil {
			rec := s.defaultValue()
			recErr := decodeEnvelope(copyName(s.backend, settingsKey, true), backup, s.version(), s.Migrations, &rec, nil, SealOptions{}, nil)
			if recErr == nil {
				validateValue(&rec)
				return rec, nil
			}
			if errors.Is(recErr, ErrFutureVersion) || errors.Is(recErr, ErrMissingMigration) {
				return zero, recErr
			}
		}
		return zero, err
	}

	backup, bakErr := s.backend.readBackup()
	if bakErr != nil {
		if errors.Is(primaryErr, ErrNotFound) && errors.Is(bakErr, ErrNotFound) {
			out := s.defaultValue()
			validateValue(&out)
			return out, nil
		}
		return zero, fmt.Errorf("save: load %q: %w", settingsKey, primaryErr)
	}
	rec := s.defaultValue()
	if err := decodeEnvelope(copyName(s.backend, settingsKey, true), backup, s.version(), s.Migrations, &rec, nil, SealOptions{}, nil); err != nil {
		return zero, err
	}
	validateValue(&rec)
	return rec, nil
}

// Save validates value (if T implements Validate()), encodes it into a versioned JSON envelope,
// and writes it atomically while keeping the previous valid copy as a backup.
func (s *SettingsStore[T]) Save(value T) error {
	if s.backend == nil {
		return errors.New("save: settings store has no backend")
	}
	v := cloneForSave(value)
	validateValue(&v)
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("save: marshal %q: %w", settingsKey, err)
	}
	payload, err := json.Marshal(envelope{
		Version: s.version(),
		Data:    json.RawMessage(raw),
	})
	if err != nil {
		return fmt.Errorf("save: encode %q: %w", settingsKey, err)
	}
	if err := s.backend.write(payload); err != nil {
		return normalizeStorageFull(err)
	}
	s.notify()
	return nil
}

// Reset restores and saves the store's default settings.
func (s *SettingsStore[T]) Reset() error {
	return s.Save(s.defaultValue())
}

// Delete removes the stored settings and its backup copy. Deleting absent settings returns nil.
func (s *SettingsStore[T]) Delete() error {
	if s.backend == nil {
		return errors.New("save: settings store has no backend")
	}
	if err := s.backend.delete(); err != nil {
		return err
	}
	s.notify()
	return nil
}

// Exists reports whether a primary or backup settings payload exists.
func (s *SettingsStore[T]) Exists() bool {
	if s.backend == nil {
		return false
	}
	return s.backend.exists()
}

// DefaultSettingsStore is a convenience SettingsStore for the standard Settings struct with startup Apply support.
type DefaultSettingsStore struct {
	*SettingsStore[Settings]
}

// NewDefaultSettingsStore returns a DefaultSettingsStore backed by backend.
func NewDefaultSettingsStore(backend Backend, opts ...SettingsOption) *DefaultSettingsStore {
	return &DefaultSettingsStore{
		SettingsStore: NewSettingsStore(backend, DefaultSettings, opts...),
	}
}

// NewFileSettingsStore returns a DefaultSettingsStore backed by settings.json (and settings.json.bak) inside dir.
func NewFileSettingsStore(dir string, opts ...SettingsOption) *DefaultSettingsStore {
	return NewDefaultSettingsStore(FileBackend(dir), opts...)
}

// NewStorageSettingsStore returns a DefaultSettingsStore backed by store under <prefix>.settings (outside the slot namespace).
func NewStorageSettingsStore(store core.Storage, prefix string, opts ...SettingsOption) *DefaultSettingsStore {
	return NewDefaultSettingsStore(StorageBackend(store, prefix), opts...)
}

// LoadAndApply loads settings (returning DefaultSettings when absent) and applies them to targets.
// If Load fails, targets are not called. If Apply fails, the loaded settings are still returned alongside the error.
func (s *DefaultSettingsStore) LoadAndApply(targets SettingsTargets) (Settings, error) {
	loaded, err := s.Load()
	if err != nil {
		return Settings{}, err
	}
	if err := Apply(loaded, targets); err != nil {
		return loaded, err
	}
	return loaded, nil
}

// SettingsTargets wires subsystems to receive loaded player settings at startup or when settings change.
// Every field is optional; nil targets are skipped.
type SettingsTargets struct {
	// Sound receives master volume, group volumes, mono mode, left/right balance, and headphone mode from Settings.Audio.
	// When Settings.Audio.Muted is true, the mixer's master volume is set to 0.
	Sound *sound.Mixer

	// SetMasterVolume receives the effective master volume (0 when Muted is true) in [0, 1].
	SetMasterVolume func(volume float64)

	// SetGroupVolume receives each audio group name and volume from Settings.Audio.Groups in sorted key order.
	SetGroupVolume func(group string, volume float64)

	// ApplyAudio receives the validated AudioSettings.
	ApplyAudio func(AudioSettings) error

	// ApplyBindings receives a cloned map of action bindings.
	ApplyBindings func(map[string][]string) error

	// ApplyInputAssists receives the validated InputAssistSettings.
	ApplyInputAssists func(InputAssistSettings) error

	// ApplyDisplay receives the validated DisplaySettings.
	ApplyDisplay func(DisplaySettings) error

	// ApplyControls receives validated look and controller feedback preferences.
	ApplyControls func(ControlSettings) error

	// ApplyCamera receives validated camera preferences.
	ApplyCamera func(CameraSettings) error

	// ApplyLocale receives the validated Locale string.
	ApplyLocale func(locale string) error

	// ApplyAccessibility receives the validated AccessibilitySettings.
	ApplyAccessibility func(AccessibilitySettings) error
}

// Apply validates a copy of s and dispatches its sections to every non-nil target in targets.
// All non-nil targets are invoked even if an earlier target returns an error; errors are combined with errors.Join.
func Apply(s Settings, targets SettingsTargets) error {
	s = cloneSettings(s)
	s.Validate()

	effectiveMaster := s.Audio.Master
	if s.Audio.Muted {
		effectiveMaster = 0
	}

	groupNames := make([]string, 0, len(s.Audio.Groups))
	for name := range s.Audio.Groups {
		groupNames = append(groupNames, name)
	}
	slices.Sort(groupNames)

	var errs []error

	if targets.Sound != nil {
		if err := targets.Sound.SetMaster(float32(effectiveMaster)); err != nil {
			errs = append(errs, fmt.Errorf("save: apply master volume: %w", err))
		}
		for _, name := range groupNames {
			if err := targets.Sound.SetVolume(name, float32(s.Audio.Groups[name])); err != nil {
				errs = append(errs, fmt.Errorf("save: apply audio group %q: %w", name, err))
			}
		}
		if s.Audio.Mono != nil {
			targets.Sound.SetMono(*s.Audio.Mono)
		} else {
			targets.Sound.FollowSystemMono()
		}
		targets.Sound.SetBalance(float32(s.Audio.Balance))
		targets.Sound.SetHeadphoneMode(s.Audio.HeadphoneMode)
	}
	if targets.SetMasterVolume != nil {
		targets.SetMasterVolume(effectiveMaster)
	}
	if targets.SetGroupVolume != nil {
		for _, name := range groupNames {
			targets.SetGroupVolume(name, s.Audio.Groups[name])
		}
	}
	if targets.ApplyAudio != nil {
		if err := targets.ApplyAudio(s.Audio); err != nil {
			errs = append(errs, fmt.Errorf("save: apply audio: %w", err))
		}
	}
	if targets.ApplyBindings != nil {
		if err := targets.ApplyBindings(s.Bindings); err != nil {
			errs = append(errs, fmt.Errorf("save: apply bindings: %w", err))
		}
	}
	if targets.ApplyInputAssists != nil {
		if err := targets.ApplyInputAssists(s.InputAssists); err != nil {
			errs = append(errs, fmt.Errorf("save: apply input assists: %w", err))
		}
	}
	if targets.ApplyDisplay != nil {
		if err := targets.ApplyDisplay(s.Display); err != nil {
			errs = append(errs, fmt.Errorf("save: apply display: %w", err))
		}
	}
	if targets.ApplyControls != nil {
		if err := targets.ApplyControls(s.Controls); err != nil {
			errs = append(errs, fmt.Errorf("save: apply controls: %w", err))
		}
	}
	if targets.ApplyCamera != nil {
		if err := targets.ApplyCamera(s.Camera); err != nil {
			errs = append(errs, fmt.Errorf("save: apply camera: %w", err))
		}
	}
	if targets.ApplyLocale != nil {
		if err := targets.ApplyLocale(s.Locale); err != nil {
			errs = append(errs, fmt.Errorf("save: apply locale: %w", err))
		}
	}
	if targets.ApplyAccessibility != nil {
		if err := targets.ApplyAccessibility(s.Accessibility); err != nil {
			errs = append(errs, fmt.Errorf("save: apply accessibility: %w", err))
		}
	}

	return errors.Join(errs...)
}
