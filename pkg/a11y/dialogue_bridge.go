package a11y

import (
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/dialogue"
)

// dialogueCaptionHold is how long a bridged dialogue caption stays on the track;
// the bridge dismisses it when the next line arrives or the conversation ends.
const dialogueCaptionHold = time.Hour

// DialogueCaptionBridge mirrors dialogue.Runner steps into a CaptionTrack so branching
// dialogue lines get the player's caption settings (size, contrast, speaker colors, toggles)
// in CaptionsView. Pass each dialogue.Step returned by Runner.Start, Runner.Continue, or
// Runner.Choose to ShowStep, or a single dialogue.Line to ShowLine, and call Clear when
// closing the dialogue UI.
type DialogueCaptionBridge struct {
	Track     *CaptionTrack
	captionID uint64
}

// NewDialogueCaptionBridge creates a bridge feeding track.
func NewDialogueCaptionBridge(track *CaptionTrack) *DialogueCaptionBridge {
	return &DialogueCaptionBridge{Track: track}
}

// ShowStep mirrors step onto Track: StepLine replaces the previous bridged caption with the
// new line and its speaker, StepChoices keeps the current line visible while choices wait,
// and StepEnded dismisses the active bridged caption. It returns the active caption's ID
// (0 when dismissed or not shown).
func (b *DialogueCaptionBridge) ShowStep(step dialogue.Step) uint64 {
	if b == nil || b.Track == nil {
		return 0
	}
	switch step.Kind {
	case dialogue.StepLine:
		return b.ShowLine(step.Line)
	case dialogue.StepChoices:
		return b.captionID
	default: // StepEnded
		b.Clear()
		return 0
	}
}

// ShowLine replaces any previously bridged caption with line and returns its caption ID
// (0 for a blank line).
func (b *DialogueCaptionBridge) ShowLine(line dialogue.Line) uint64 {
	if b == nil || b.Track == nil {
		return 0
	}
	b.Clear()
	if strings.TrimSpace(line.Text) == "" {
		return 0
	}
	b.captionID = b.Track.ShowDialogue(line.Speaker, line.Text, dialogueCaptionHold)
	return b.captionID
}

// Clear dismisses the currently bridged dialogue caption, if any.
func (b *DialogueCaptionBridge) Clear() {
	if b == nil || b.Track == nil || b.captionID == 0 {
		return
	}
	b.Track.Dismiss(b.captionID)
	b.captionID = 0
}
