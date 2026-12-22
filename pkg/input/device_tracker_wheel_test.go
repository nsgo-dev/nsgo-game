package input_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// Attach observes the wheel: the view uses a scroll exactly when the handler it chains says so, and declines it when there is none.
func TestDeviceTrackerAttachKeepsTheWheelHandlersAnswer(t *testing.T) {
	for _, tc := range []struct {
		name    string
		prev    func(core.WheelEvent) bool
		want    bool
		wantPrv int
	}{
		{name: "no handler", want: false},
		{name: "handler uses it", prev: func(core.WheelEvent) bool { return true }, want: true, wantPrv: 1},
		{name: "handler declines it", prev: func(core.WheelEvent) bool { return false }, want: false, wantPrv: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tracker := input.NewDeviceTracker(nil, input.DeviceKeyboard)
			calls := 0
			var v core.View
			if tc.prev != nil {
				prev := tc.prev
				v.OnWheel = func(ev core.WheelEvent) bool { calls++; return prev(ev) }
			}
			tracker.Attach(&v)
			if got := v.OnWheel(core.WheelEvent{}); got != tc.want {
				t.Fatalf("OnWheel = %v, want %v", got, tc.want)
			}
			if calls != tc.wantPrv {
				t.Fatalf("previous OnWheel ran %d times, want %d", calls, tc.wantPrv)
			}
			if got := tracker.LastDeviceUntracked(); got != input.DeviceMouse {
				t.Fatalf("LastDevice = %v, want DeviceMouse", got)
			}
		})
	}
}

// A game view inside a scrolling page still lets the page scroll under the wheel once a tracker is attached, unless the game's own handler uses the scroll.
func TestDeviceTrackerAttachLetsTheScrollAroundTakeADeclinedWheel(t *testing.T) {
	if nsgotest.Target() != "" {
		t.Skip("models discrete wheel notches")
	}
	for _, tc := range []struct {
		name       string
		prev       func(core.WheelEvent) bool
		wantScroll bool
	}{
		{name: "no handler", wantScroll: true},
		{name: "handler declines it", prev: func(core.WheelEvent) bool { return false }, wantScroll: true},
		{name: "handler uses it", prev: func(core.WheelEvent) bool { return true }, wantScroll: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var tracker *input.DeviceTracker
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				tracker = input.NewDeviceTracker(cx, input.DeviceKeyboard)
				game := core.View{
					TestID:  "game",
					OnWheel: tc.prev,
					Style:   core.Style{Width: core.Pt(400), Height: core.Pt(200)},
				}
				tracker.Attach(&game)
				return core.Scroll{
					TestID: "page",
					Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
					Children: []core.Node{
						core.View{
							Style:    core.Style{Width: core.Pt(400), Height: core.Pt(1200)},
							Children: []core.Node{game},
						},
					},
				}
			}, nsgotest.Size(400, 300), nsgotest.Environment(core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop}))
			app.Wheel("game", core.Point{Y: -120}, core.Modifiers{})
			app.Settle()
			scrolled := app.Find("page").Offset.Y != 0
			if scrolled != tc.wantScroll {
				t.Fatalf("page scrolled = %v (offset %v), want %v", scrolled, app.Find("page").Offset, tc.wantScroll)
			}
			if got := tracker.LastDeviceUntracked(); got != input.DeviceMouse {
				t.Fatalf("LastDevice = %v, want DeviceMouse", got)
			}
		})
	}
}
