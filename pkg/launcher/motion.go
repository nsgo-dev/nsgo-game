package launcher

import (
	"time"

	"github.com/nsgo-dev/nsgo/core"
)

// Shared motion curves and durations calibrated for snappy desktop responsiveness
// while respecting system ReduceMotion settings automatically via NSGo.
var (
	curveSmooth = core.Curve{X1: 0.22, Y1: 1, X2: 0.36, Y2: 1}
	curveSnappy = core.Curve{X1: 0.16, Y1: 1, X2: 0.3, Y2: 1}
	curveExit   = core.Curve{X1: 0.4, Y1: 0, X2: 1, Y2: 1}

	easingSnappy = core.BezierEasing(curveSnappy)
	easingSmooth = core.BezierEasing(curveSmooth)
	easingExit   = core.BezierEasing(curveExit)

	// trFast animates micro-interactions on buttons, tabs, nav items, and pills.
	trFast = core.Transition{
		Duration:   130 * time.Millisecond,
		Easing:     curveSnappy,
		Properties: core.TransitionBackground | core.TransitionBorder | core.TransitionOpacity | core.TransitionTransform,
	}

	// trCard animates card hover elevation, border highlight, and press feedback.
	trCard = core.Transition{
		Duration:   180 * time.Millisecond,
		Easing:     curveSmooth,
		Properties: core.TransitionBackground | core.TransitionBorder | core.TransitionTransform | core.TransitionOpacity,
	}

	// trRow animates table and list row hover backgrounds and borders.
	trRow = core.Transition{
		Duration:   130 * time.Millisecond,
		Easing:     core.EaseOut,
		Properties: core.TransitionBackground | core.TransitionBorder | core.TransitionOpacity,
	}

	// trTheme crossfades surfaces and borders smoothly on Light/Dark theme switches.
	trTheme = core.Transition{
		Duration:   220 * time.Millisecond,
		Easing:     core.EaseOut,
		Properties: core.TransitionBackground | core.TransitionBorder,
	}

	// layoutSpring drives structural layout transitions (sidebar hide/show, drawers, accordions).
	layoutSpring = core.LayoutAnimation{
		Create: &core.LayoutTransition{Curve: core.LayoutEaseOut, Duration: 180 * time.Millisecond},
		Update: &core.LayoutTransition{Curve: core.LayoutSpring, Response: 260 * time.Millisecond, DampingRatio: 0.88},
		Delete: &core.LayoutTransition{Curve: core.LayoutEaseIn, Duration: 130 * time.Millisecond},
	}
)

func pageEnterSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 170 * time.Millisecond,
			Easing:   easingSnappy,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(8, 0)},
		},
	}
}

func modalBackdropEnterSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 150 * time.Millisecond,
			Easing:   easingSmooth,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
		},
	}
}

func modalBackdropExitSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 110 * time.Millisecond,
			Easing:   easingExit,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
		},
	}
}

func modalDialogEnterSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 190 * time.Millisecond,
			Easing:   easingSnappy,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionScale, Stops: core.Stops(0.96, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(10, 0)},
		},
	}
}

func modalDialogExitSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 110 * time.Millisecond,
			Easing:   easingExit,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionScale, Stops: core.Stops(1, 0.97)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, 6)},
		},
	}
}

func popoverDownEnterSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 150 * time.Millisecond,
			Easing:   easingSnappy,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(-6, 0)},
			{Channel: core.MotionScale, Stops: core.Stops(0.97, 1)},
		},
	}
}

func popoverDownExitSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 100 * time.Millisecond,
			Easing:   easingExit,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, -4)},
			{Channel: core.MotionScale, Stops: core.Stops(1, 0.98)},
		},
	}
}

func popoverUpEnterSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 160 * time.Millisecond,
			Easing:   easingSnappy,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(8, 0)},
			{Channel: core.MotionScale, Stops: core.Stops(0.97, 1)},
		},
	}
}

func popoverUpExitSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 100 * time.Millisecond,
			Easing:   easingExit,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, 6)},
			{Channel: core.MotionScale, Stops: core.Stops(1, 0.98)},
		},
	}
}

func toastEnterSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 200 * time.Millisecond,
			Easing:   easingSnappy,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(14, 0)},
			{Channel: core.MotionScale, Stops: core.Stops(0.96, 1)},
		},
	}
}

func toastExitSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 130 * time.Millisecond,
			Easing:   easingExit,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, 8)},
		},
	}
}

func drawerEnterSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 170 * time.Millisecond,
			Easing:   easingSnappy,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(0, 1)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(10, 0)},
		},
	}
}

func drawerExitSpec() core.MotionSpec {
	return core.MotionSpec{
		Timing: core.KeyframeTiming{
			Duration: 110 * time.Millisecond,
			Easing:   easingExit,
		},
		Tracks: []core.MotionTrack{
			{Channel: core.MotionOpacity, Stops: core.Stops(1, 0)},
			{Channel: core.MotionTranslateY, Stops: core.Stops(0, 6)},
		},
	}
}

// pulsingStatusDot renders a live indicator dot with a subtle GPU-clock pulse loop.
func pulsingStatusDot(c core.Color, size core.Points) core.Node {
	return core.View{
		Style: core.Style{
			Width:        core.Pt(size),
			Height:       core.Pt(size),
			CornerRadius: size / 2,
			Background:   c,
			FlexShrink:   core.Shrink(0),
			Animation: core.KeyframeAnimation{
				Keyframes: core.KeyframesPulse,
				Duration:  1800 * time.Millisecond,
			},
		},
	}
}

// cardInteractiveStyle returns hover and active styles for elevated cards.
func cardHoverStyle(lift core.Points) *core.Style {
	return &core.Style{
		BorderColor: colHoverCardRim,
		Transform:   core.Transform{TranslateY: -lift},
	}
}

func cardPressStyle() *core.Style {
	return &core.Style{
		Transform: core.Transform{Scale: 0.99},
		Opacity:   core.Alpha(0.94),
	}
}

func rowHoverStyle() *core.Style {
	return &core.Style{
		Background: colRowHover,
	}
}

func rowPressStyle() *core.Style {
	return &core.Style{
		Opacity: core.Alpha(0.88),
	}
}

func linkInteractiveStyle() core.Style {
	return core.Style{
		Cursor:     core.CursorPointer,
		Opacity:    core.Alpha(1),
		Transition: trFast,
		Hover:      &core.Style{Opacity: core.Alpha(0.75)},
		Active:     &core.Style{Opacity: core.Alpha(0.55)},
	}
}

// hoverFillFor picks a cohesive hover fill color matching a button's resting background.
func hoverFillFor(bg core.Color) core.Color {
	switch bg {
	case colAccent:
		return colAccentHover
	case colDangerFill:
		return colDangerHover
	case colBtn:
		return colBtnHover
	case colField:
		return colFieldHover
	case colClear:
		return colNavHover
	case colTabActive:
		return colTabActive
	default:
		return bg
	}
}
