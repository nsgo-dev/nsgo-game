// Package farming is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package farming contains deterministic crop rules shared by farming and life-sim games. Crop records are independent of devices, rendering, and storage, so a game drives them once per in-game day; use [github.com/nsgo-dev/nsgo-game/pkg/gametime] for the day clock, seasons, and calendar format.
//
// Crop kinds are declared in Go or in a versioned crops YAML document ([ParseCrops], [LoadCropsFS], [EncodeCrops]) that refuses unknown fields and saves the same bytes for the same value; docs/public/en/formats.md describes it.
package farming

import (
	"errors"
	"fmt"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// ErrInvalidCrop reports a crop kind or crops document that breaks its rules: an empty or untrimmed ID, a non-positive stage count or stage length, a frame list whose length is not the stage count, a blank or repeated season, or a negative regrow time or yield.
var ErrInvalidCrop = errors.New("farming: invalid crop kind")

// Crop is the persistent state of one planted crop.
type Crop struct {
	Kind  string
	Stage int
	Days  int
}

// CropKind describes growth stages and how a game draws and harvests them. A crop advances once for each watered day, and is ripe at the final stage.
type CropKind struct {
	// ID is the crop kind's non-empty identifier without surrounding spaces, which Crop.Kind names.
	ID string `yaml:"id" json:"id" schema:"required,minLength=1"`
	// Stages is how many growth stages the crop has, from the planted seed (stage 0) to ripe (the last stage); at least 1.
	Stages int `yaml:"stages" json:"stages" schema:"required,minimum=1"`
	// DaysPerStage is how many watered days the crop takes to reach its next stage; at least 1.
	DaysPerStage int `yaml:"daysPerStage" json:"daysPerStage" schema:"required,minimum=1"`
	// Frames optionally names one sprite frame per stage, in stage order, so frames[i] draws stage i; when present it has exactly Stages entries, each non-empty without surrounding spaces. Crop.Frame looks a crop's frame up.
	Frames []string `yaml:"frames,omitempty,flow" json:"frames,omitempty"`
	// WitheredFrame optionally names the sprite frame a game draws for a crop that withered, such as one left in the ground when its season ends; non-empty without surrounding spaces when present.
	WitheredFrame string `yaml:"witheredFrame,omitempty" json:"witheredFrame,omitempty"`
	// Seasons optionally lists the names of the gametime calendar seasons the crop grows in, each non-empty, without surrounding spaces and listed once; empty means every season. GrowsIn reads it.
	Seasons []string `yaml:"seasons,omitempty,flow" json:"seasons,omitempty"`
	// Regrows is how many watered days a harvested crop takes to ripen again; 0 means harvesting removes it. The game's harvest rule reads it; WateredDay does not.
	Regrows int `yaml:"regrows,omitempty" json:"regrows,omitempty" schema:"minimum=0"`
	// Yield is how many produce items one harvest gives; 0 leaves the amount to the game.
	Yield int `yaml:"yield,omitempty" json:"yield,omitempty" schema:"minimum=0"`
}

// Validate reports whether the crop kind has a usable ID, positive growth values and well-formed optional fields: Frames, when given, must have exactly Stages entries. Errors are *loaderr.Error values wrapping [ErrInvalidCrop] whose Field names the field at fault.
func (k CropKind) Validate() error {
	return k.validate("")
}

// validate is Validate with each error's field path under base, the path of k within its document.
func (k CropKind) validate(base string) error {
	if !validName(k.ID) {
		return loaderr.Errorf(loaderr.Join(base, "id"), "write a non-empty id without surrounding spaces", "%w: id %q must be non-empty and trimmed", ErrInvalidCrop, k.ID)
	}
	if k.Stages < 1 {
		return loaderr.Errorf(loaderr.Join(base, "stages"), "set stages to 1 or more", "%w: crop %q has %d stages, want at least 1", ErrInvalidCrop, k.ID, k.Stages)
	}
	if k.DaysPerStage < 1 {
		return loaderr.Errorf(loaderr.Join(base, "daysPerStage"), "set daysPerStage to 1 or more", "%w: crop %q has %d days per stage, want at least 1", ErrInvalidCrop, k.ID, k.DaysPerStage)
	}
	if len(k.Frames) > 0 && len(k.Frames) != k.Stages {
		return loaderr.Errorf(loaderr.Join(base, "frames"), "list one frame per stage, or remove frames", "%w: crop %q has %d frames for %d stages", ErrInvalidCrop, k.ID, len(k.Frames), k.Stages)
	}
	for i, f := range k.Frames {
		if !validName(f) {
			return loaderr.Errorf(loaderr.Join(base, "frames", i), "write a non-empty frame name without surrounding spaces", "%w: crop %q frame %d %q must be non-empty and trimmed", ErrInvalidCrop, k.ID, i, f)
		}
	}
	if k.WitheredFrame != "" && !validName(k.WitheredFrame) {
		return loaderr.Errorf(loaderr.Join(base, "witheredFrame"), "remove the spaces around witheredFrame", "%w: crop %q withered frame %q must be trimmed", ErrInvalidCrop, k.ID, k.WitheredFrame)
	}
	for i, s := range k.Seasons {
		if !validName(s) {
			return loaderr.Errorf(loaderr.Join(base, "seasons", i), "write a non-empty season name without surrounding spaces", "%w: crop %q season %d %q must be non-empty and trimmed", ErrInvalidCrop, k.ID, i, s)
		}
		for _, prev := range k.Seasons[:i] {
			if prev == s {
				return loaderr.Errorf(loaderr.Join(base, "seasons", i), "list each season once", "%w: crop %q lists season %q twice", ErrInvalidCrop, k.ID, s)
			}
		}
	}
	if k.Regrows < 0 {
		return loaderr.Errorf(loaderr.Join(base, "regrows"), "set regrows to 0 or more", "%w: crop %q has negative regrows %d", ErrInvalidCrop, k.ID, k.Regrows)
	}
	if k.Yield < 0 {
		return loaderr.Errorf(loaderr.Join(base, "yield"), "set yield to 0 or more", "%w: crop %q has negative yield %d", ErrInvalidCrop, k.ID, k.Yield)
	}
	return nil
}

// GrowsIn reports whether the crop grows in the named season: true when Seasons is empty or lists season.
func (k CropKind) GrowsIn(season string) bool {
	if len(k.Seasons) == 0 {
		return true
	}
	for _, s := range k.Seasons {
		if s == season {
			return true
		}
	}
	return false
}

// validName reports whether s is non-empty and has no surrounding spaces.
func validName(s string) bool { return s != "" && strings.TrimSpace(s) == s }

// WateredDay records one day's watering. It returns true when the crop became
// ripe on this day.
func (c *Crop) WateredDay(k CropKind) (bool, error) {
	if c == nil {
		return false, errors.New("farming: nil crop")
	}
	if err := k.Validate(); err != nil {
		return false, err
	}
	if c.Kind != k.ID {
		return false, fmt.Errorf("farming: crop kind %q does not match %q", c.Kind, k.ID)
	}
	if c.Stage < 0 || c.Stage >= k.Stages {
		return false, fmt.Errorf("farming: crop stage %d is out of range", c.Stage)
	}
	if c.Days < 0 || c.Days >= k.DaysPerStage {
		return false, fmt.Errorf("farming: crop days %d is out of range", c.Days)
	}
	if c.Stage >= k.Stages-1 {
		return true, nil
	}
	c.Days++
	if c.Days >= k.DaysPerStage {
		c.Days = 0
		c.Stage++
	}
	return c.Stage >= k.Stages-1, nil
}

// Frame returns the sprite frame that draws the crop's current stage, k.Frames[c.Stage]. It reports false when c is nil, k is not the crop's kind, k declares no frames or one per stage, or the stage is out of range.
func (c *Crop) Frame(k CropKind) (string, bool) {
	if c == nil || c.Kind != k.ID || len(k.Frames) != k.Stages || c.Stage < 0 || c.Stage >= len(k.Frames) {
		return "", false
	}
	return k.Frames[c.Stage], true
}
