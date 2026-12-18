// Package qualitylevel is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package qualitylevel defines the low, medium and high quality tier enum and
// player setting normalization without depending on NSGo, so headless packages
// such as pkg/world3d can accept quality levels without linking nsgo/core or
// nsgo/gpu. Package github.com/nsgo-dev/nsgo-game/pkg/quality re-exports every
// identifier here as type aliases and wrappers.
package qualitylevel

import (
	"fmt"
	"strings"
)

// Level is a quality tier, from Low to High.
type Level uint8

const (
	// Low is the tier for low-end phones and anything that cannot hold its frame rate higher.
	Low Level = iota
	// Medium is the tier for mid-range devices and for hardware the Selector cannot place.
	Medium
	// High is the tier for capable desktops, recent phones and tablets.
	High
)

// Levels returns every level from Low to High.
func Levels() []Level { return []Level{Low, Medium, High} }

// String returns the level's name: "low", "medium" or "high".
func (l Level) String() string {
	switch l {
	case Low:
		return "low"
	case Medium:
		return "medium"
	case High:
		return "high"
	default:
		return fmt.Sprintf("Level(%d)", uint8(l))
	}
}

// Valid reports whether l is Low, Medium or High.
func (l Level) Valid() bool { return l <= High }

// ParseLevel returns the level named s ("low", "medium" or "high"), ignoring case and surrounding space.
func ParseLevel(s string) (Level, error) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "low":
		return Low, nil
	case "medium":
		return Medium, nil
	case "high":
		return High, nil
	default:
		return 0, fmt.Errorf("quality: unknown level %q (want low, medium or high)", s)
	}
}

// MarshalText returns the level's name, so YAML and JSON write it as "low", "medium" or "high".
func (l Level) MarshalText() ([]byte, error) {
	if !l.Valid() {
		return nil, fmt.Errorf("quality: invalid level %d", uint8(l))
	}
	return []byte(l.String()), nil
}

// UnmarshalText reads a level's name as ParseLevel does.
func (l *Level) UnmarshalText(text []byte) error {
	v, err := ParseLevel(string(text))
	if err != nil {
		return err
	}
	*l = v
	return nil
}

// SettingAuto is the setting that lets a quality.Selector choose the level from the device and its frame times.
const SettingAuto = "auto"

// NormalizeSetting returns the canonical form of a player's quality setting: "auto" for s empty or "auto", or the name of the level s names, ignoring case and surrounding space. It returns an error for anything else.
func NormalizeSetting(s string) (string, error) {
	t := strings.ToLower(strings.TrimSpace(s))
	if t == "" || t == SettingAuto {
		return SettingAuto, nil
	}
	l, err := ParseLevel(t)
	if err != nil {
		return "", fmt.Errorf("quality: unknown setting %q (want auto, low, medium or high)", s)
	}
	return l.String(), nil
}
