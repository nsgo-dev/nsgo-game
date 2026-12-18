package vn

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/text"
)

// captionHold is how long a bridged visual novel line lasts on the track;
// the bridge dismisses it when the line changes or the script ends.
const captionHold = time.Hour

// CaptionBridge mirrors a Presenter's active dialogue line into an a11y.CaptionTrack,
// so visual novel lines get the player's caption settings (size, contrast, speaker colors,
// toggles) in CaptionsView. Call Update after Presenter.Start, Advance, Choose, or Update.
type CaptionBridge struct {
	Presenter *Presenter
	Track     *a11y.CaptionTrack
	// VoicedOnly, when true, captions only lines that have a voice line ID (#voice: or VoiceFromLineID).
	VoicedOnly bool
	lastSeq    uint64
	captionID  uint64
}

// NewCaptionBridge creates a bridge for presenter and track.
func NewCaptionBridge(presenter *Presenter, track *a11y.CaptionTrack) *CaptionBridge {
	return &CaptionBridge{Presenter: presenter, Track: track}
}

// Update mirrors presenter's active line onto Track once per shown line, stripping rich-text
// markup and using the cast member's display name as Speaker. It keeps the caption visible
// while choices wait, replaces it when the next line appears, and dismisses it when the
// script ends or no line is active.
func (b *CaptionBridge) Update() {
	if b == nil || b.Presenter == nil || b.Track == nil {
		return
	}
	if b.Presenter.Ended() || !b.Presenter.hasLine {
		b.Clear()
		return
	}
	seq := b.Presenter.lineSeq
	if seq == b.lastSeq {
		return
	}
	b.Clear()
	b.lastSeq = seq
	line := b.Presenter.line
	if b.VoicedOnly && strings.TrimSpace(line.Voice) == "" {
		return
	}
	plain := strings.TrimSpace(text.ParseRich(line.Text).PlainText())
	if plain == "" {
		return
	}
	b.captionID = b.Track.ShowDialogue(line.Name, plain, captionHold)
}

// Clear dismisses the active bridged caption, if any.
func (b *CaptionBridge) Clear() {
	if b == nil {
		return
	}
	if b.Track != nil && b.captionID != 0 {
		b.Track.Dismiss(b.captionID)
		b.captionID = 0
	}
	b.lastSeq = 0
}
