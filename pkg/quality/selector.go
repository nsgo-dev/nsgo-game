package quality

import (
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// Frames the Selector skips after it starts or changes level, while the change's own work (rebuilt buffers, fewer or more particles) settles.
const warmupFrames = 30

// Frames longer than this are hitches, such as loading, a debugger or the first frame back from the background, and do not count.
const hitchLimit = 500 * time.Millisecond

// Selector chooses the quality level a game runs at: the level its Config gives the Device to start, moved by measured frame times while the setting is auto, or the level the player sets.
//
// Feed it each frame's length with Observe, for example from gameloop.Loop.FrameTime. While auto, it judges frames a window at a time. When more than a quarter run slower than the target it tries a configured intermediate canvas scale before stepping down a level. After Adapt.UpgradeWindows windows in a row with nine in ten frames inside 60% of the target frame time it can step up one level. It holds reduced canvas scales and avoids levels it stepped down from until the player resets auto.
//
// A Selector is not safe for concurrent use; use it from the scope that runs the loop.
type Selector struct {
	// OnChange, when set, is called with the new level and its preset whenever the level changes, from Observe or SetSetting.
	OnChange func(Level, Preset)
	// OnCanvasChange, when set, receives the active canvas scale and sampling when either changes.
	OnCanvasChange func(float32, core.ImageSampling)

	cfg    Config
	start  Level
	level  Level
	auto   bool
	failed [levelCount]bool
	scale  float32 // 0 uses the level's preset scale.
	steps  ResolutionSteps

	target, fast       time.Duration
	window, upgrades   int
	warm               int
	frames, slow, good int
	quick              int
}

// NewSelector returns a Selector for d that starts at cfg.StartLevel(d) with the setting auto. It returns an error when cfg is not valid.
func NewSelector(cfg Config, d Device) (*Selector, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	start := cfg.StartLevel(d)
	target := time.Second / time.Duration(cfg.Adapt.targetFPS())
	s := &Selector{
		cfg:      cfg,
		steps:    slices.Clone(cfg.Adapt.resolutionSteps()),
		start:    start,
		level:    start,
		auto:     true,
		target:   target,
		fast:     target * 6 / 10,
		window:   cfg.Adapt.windowFrames(),
		upgrades: cfg.Adapt.upgradeWindows(),
	}
	s.restart()
	return s, nil
}

// Level returns the current level.
func (s *Selector) Level() Level { return s.level }

// Preset returns the current level's preset.
func (s *Selector) Preset() Preset { return s.cfg.Presets.For(s.level) }

// CanvasScale returns the active linear resolution scale for core.Canvas.
func (s *Selector) CanvasScale() float32 {
	if s.scale > 0 {
		return s.scale
	}
	if scale := s.Preset().ResolutionScale; unitScale(scale) {
		return scale
	}
	return 1
}

// CanvasSampling returns the current preset's canvas upscale sampling.
func (s *Selector) CanvasSampling() core.ImageSampling {
	if s.Preset().Sampling == "nearest" {
		return core.ImageSamplingNearest
	}
	return core.ImageSamplingSmooth
}

// AtlasScale returns the current preset's sprite atlas scale in (0, 1], or 1 when unset or invalid.
func (s *Selector) AtlasScale() float32 {
	if scale := s.Preset().AtlasScale; unitScale(scale) {
		return scale
	}
	return 1
}

// StartLevel returns the level the device started at, the one auto returns to.
func (s *Selector) StartLevel() Level { return s.start }

// Auto reports whether the setting is auto, so frame times move the level.
func (s *Selector) Auto() bool { return s.auto }

// Setting returns the setting to store in the player's settings: "auto" or the fixed level's name.
func (s *Selector) Setting() string {
	if s.auto {
		return SettingAuto
	}
	return s.level.String()
}

// SetSetting applies a player's setting as NormalizeSetting reads it: "auto" (or empty) returns to the starting level and lets frame times move it again, and a level's name holds that level. It returns an error, changing nothing, for anything else.
func (s *Selector) SetSetting(setting string) error {
	norm, err := NormalizeSetting(setting)
	if err != nil {
		return err
	}
	next := s.start
	auto := norm == SettingAuto
	if !auto {
		next, _ = ParseLevel(norm)
	}
	s.auto = auto
	s.failed = [levelCount]bool{}
	s.restart()
	s.set(next, 0)
	return nil
}

// Observe records one frame's length and reports whether it changed the level. A canvas-only change is reported through OnCanvasChange. Observe does nothing while the setting holds a fixed level or Config.Adapt.Off is set, and ignores lengths that are not positive or longer than half a second.
func (s *Selector) Observe(dt time.Duration) bool {
	if !s.auto || s.cfg.Adapt.Off || dt <= 0 || dt > hitchLimit {
		return false
	}
	if s.warm > 0 {
		s.warm--
		return false
	}
	s.frames++
	// A twentieth of slack keeps a display paced exactly at the target, whose frames jitter around it, from counting as slow.
	if dt > s.target+s.target/20 {
		s.slow++
	}
	if dt <= s.fast {
		s.quick++
	}
	if s.frames < s.window {
		return false
	}
	frames, slow, quick := s.frames, s.slow, s.quick
	s.frames, s.slow, s.quick = 0, 0, 0
	switch {
	case slow*4 > frames:
		s.good = 0
		var floor float32
		if s.level > Low {
			floor = s.cfg.Presets.For(s.level - 1).ResolutionScale
		}
		current := s.CanvasScale()
		for _, scale := range s.steps {
			if scale < current && scale > floor {
				s.restart()
				return s.set(s.level, scale)
			}
		}
		if s.level > Low {
			s.failed[s.level] = true
			s.restart()
			return s.set(s.level-1, 0)
		}
	case quick*10 >= frames*9:
		s.good++
		if s.good >= s.upgrades && s.scale == 0 && s.level < High && !s.failed[s.level+1] {
			s.restart()
			return s.set(s.level+1, 0)
		}
	default:
		s.good = 0
	}
	return false
}

// restart clears the window and skips the next frames while a change settles.
func (s *Selector) restart() {
	s.frames, s.slow, s.quick, s.good = 0, 0, 0, 0
	s.warm = warmupFrames
}

// set updates the level and canvas override and reports whether the level changed.
func (s *Selector) set(l Level, scale float32) bool {
	beforeScale, beforeSampling := s.CanvasScale(), s.CanvasSampling()
	changed := l != s.level
	s.level, s.scale = l, scale
	if changed && s.OnChange != nil {
		s.OnChange(l, s.cfg.Presets.For(l))
	}
	afterScale, afterSampling := s.CanvasScale(), s.CanvasSampling()
	if s.OnCanvasChange != nil && (beforeScale != afterScale || beforeSampling != afterSampling) {
		s.OnCanvasChange(afterScale, afterSampling)
	}
	return changed
}
