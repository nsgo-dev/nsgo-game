// Package farming is experimental: its API and documented formats may change in a minor release; see https://nsgo.games/docs/stability/.
//
// Package farming contains deterministic crop rules shared by farming and life-sim games. Crop records are independent of devices, rendering, and storage, so a game drives them once per in-game day; use [github.com/nsgo-dev/nsgo-game/pkg/gametime] for the day clock, seasons, and calendar format.
package farming

import (
	"errors"
	"fmt"
)

// Crop is the persistent state of one planted crop.
type Crop struct {
	Kind  string
	Stage int
	Days  int
}

// CropKind describes growth stages. A crop advances once for each watered
// day, and is ripe at the final stage.
type CropKind struct {
	ID           string
	Stages       int
	DaysPerStage int
}

// Validate reports whether the crop kind has usable IDs and positive growth values.
func (k CropKind) Validate() error {
	if k.ID == "" || k.Stages < 1 || k.DaysPerStage < 1 {
		return errors.New("farming: invalid crop kind")
	}
	return nil
}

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
