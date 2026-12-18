package a11y

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// DefaultCaptionMinInterval is how long NewCaptionEmitter suppresses a repeat of the same label.
const DefaultCaptionMinInterval = 250 * time.Millisecond

// CaptionEmitter turns gameplay audio events, such as sound.Mixer.SetCaptionHandler or
// sound.Effect.SetCaption reports, into CaptionTrack entries. It suppresses a label or key
// repeated within MinInterval so automatic sound hooks do not flood the caption area.
// Time is the track's own clock, which CaptionTrack.Update advances on the fixed loop step,
// so the debounce is deterministic and pauses with the track.
type CaptionEmitter struct {
	// Track receives the captions; Emit and EmitSound do nothing while it is nil.
	Track *CaptionTrack
	// MinInterval is the shortest time between two captions with the same label or key;
	// 0 or less shows every one (unless a sound.CaptionEvent sets a positive per-sound MinInterval).
	MinInterval time.Duration
	// Duration is the lifetime for captions created by EmitSound (0 uses DefaultCaptionDuration).
	Duration time.Duration
	// Localizer, when non-nil, resolves sound.Caption.Key values to localized strings using
	// the active locale before falling back to the literal key. Takes precedence over Catalog.
	Localizer *l10n.Localizer
	// Catalog and Locale, when Catalog is non-nil and Localizer is nil, resolve sound.Caption.Key
	// values to localized strings before falling back to the literal key.
	Catalog *l10n.Catalog
	Locale  string
	// last is the track clock at which each label or key was last shown.
	last map[string]time.Duration
}

// NewCaptionEmitter returns an emitter for track with MinInterval DefaultCaptionMinInterval.
func NewCaptionEmitter(track *CaptionTrack) *CaptionEmitter {
	return &CaptionEmitter{Track: track, MinInterval: DefaultCaptionMinInterval}
}

// SoundCaptionOptions configures BindSoundCaptions.
type SoundCaptionOptions struct {
	// Localizer resolves sound.Caption.Key values using the active locale (takes precedence over Catalog).
	Localizer *l10n.Localizer
	// Catalog and Locale resolve sound.Caption.Key values when Localizer is nil.
	Catalog *l10n.Catalog
	Locale  string
	// Duration sets the lifetime for emitted sound captions (0 uses DefaultCaptionDuration).
	Duration time.Duration
	// MinInterval overrides the default repeat debounce interval when positive;
	// 0 uses DefaultCaptionMinInterval, negative disables the default debounce
	// (a sound's own positive Caption.MinInterval still applies).
	MinInterval time.Duration
}

// BindSoundCaptions attaches a CaptionEmitter to mixer via Mixer.SetCaptionHandler so every
// captioned Effect or Cue played through mixer automatically feeds track with listener direction,
// 3D front/behind cues, bearing angle, loudness, and repeat debouncing.
// It returns the emitter and an unbind function that removes the handler from mixer.
func BindSoundCaptions(mixer *sound.Mixer, track *CaptionTrack, opts SoundCaptionOptions) (*CaptionEmitter, func()) {
	minInterval := opts.MinInterval
	if minInterval == 0 {
		minInterval = DefaultCaptionMinInterval
	} else if minInterval < 0 {
		minInterval = 0
	}
	e := &CaptionEmitter{
		Track:       track,
		MinInterval: minInterval,
		Duration:    opts.Duration,
		Localizer:   opts.Localizer,
		Catalog:     opts.Catalog,
		Locale:      opts.Locale,
	}
	if mixer == nil {
		return e, func() {}
	}
	mixer.SetCaptionHandler(func(ev sound.CaptionEvent) {
		e.EmitSound(ev)
	})
	return e, func() {
		mixer.SetCaptionHandler(nil)
	}
}

// Emit shows a caption of kind for label in direction, the same [-1, 1] pan audio uses,
// lasting duration (0 for DefaultCaptionDuration), and returns its ID. It returns 0,
// showing nothing, for a blank label or a label shown less than MinInterval ago on the track's clock.
func (e *CaptionEmitter) Emit(label string, kind CaptionKind, direction float32, duration time.Duration) uint64 {
	if e == nil || e.Track == nil || strings.TrimSpace(label) == "" {
		return 0
	}
	if !e.allow(label, e.MinInterval) {
		return 0
	}
	return e.Track.Show(Caption{Text: label, Kind: kind, Direction: direction, Duration: duration})
}

// EmitSound converts a sound.CaptionEvent into a CaptionTrack entry, resolving Caption.Key
// through Localizer or Catalog when configured, applying per-sound MinInterval (falling back to
// e.MinInterval), and preserving stereo pan, 3D front/behind, bearing angle, and loudness.
// It returns 0 if the event has a blank key or is suppressed by the repeat interval.
func (e *CaptionEmitter) EmitSound(ev sound.CaptionEvent) uint64 {
	if e == nil || e.Track == nil {
		return 0
	}
	key := strings.TrimSpace(ev.Caption.Key)
	if key == "" {
		return 0
	}
	text := e.resolveKey(key)
	if strings.TrimSpace(text) == "" {
		return 0
	}
	interval := e.MinInterval
	if ev.Caption.MinInterval > 0 {
		interval = ev.Caption.MinInterval
	}
	if !e.allow(key, interval) {
		return 0
	}
	return e.Track.Show(Caption{
		Text:      text,
		Kind:      captionKindFromSound(ev.Caption.Kind),
		Direction: ev.Pan,
		Front:     ev.Front,
		Has3D:     ev.Has3D,
		Angle:     ev.Angle,
		HasAngle:  ev.HasAngle,
		Loudness:  ev.Loudness,
		Duration:  e.Duration,
	})
}

func (e *CaptionEmitter) allow(key string, interval time.Duration) bool {
	now := e.Track.clock
	if last, ok := e.last[key]; ok && interval > 0 && now-last < interval {
		return false
	}
	if e.last == nil {
		e.last = make(map[string]time.Duration)
	}
	e.last[key] = now
	return true
}

func (e *CaptionEmitter) resolveKey(key string) string {
	if e.Localizer != nil {
		if cat := e.Localizer.Catalog(); cat != nil {
			loc := e.Localizer.Locale()
			if cat.Has(loc, key) {
				return cat.T(loc, key)
			}
		}
		return key
	}
	if e.Catalog != nil {
		loc := l10n.NormalizeLocale(e.Locale)
		if loc == "" {
			loc = e.Catalog.FallbackLocale()
		}
		if e.Catalog.Has(loc, key) {
			return e.Catalog.T(loc, key)
		}
	}
	return key
}

func captionKindFromSound(k sound.CaptionKind) CaptionKind {
	switch k {
	case sound.CaptionImportant:
		return CaptionImportant
	case sound.CaptionMusic:
		return CaptionMusic
	case sound.CaptionChatter:
		return CaptionChatter
	default:
		return CaptionSFX
	}
}
