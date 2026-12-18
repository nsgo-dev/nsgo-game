package gameui_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestTitleBarDragRegionReactsToDesktopTitleBar(t *testing.T) {
	macEnv := core.Environment{
		OS:       core.OSMacOS,
		Idiom:    core.IdiomDesktop,
		TitleBar: core.Edges{Top: 28, Left: 78},
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{
			Style: core.Style{FlexGrow: 1},
			Children: []core.Node{
				gameui.TitleBarDragRegion(cx),
			},
		}
	}, nsgotest.Size(640, 360), nsgotest.Environment(macEnv))

	if !app.Exists("id:gameui-title-bar-drag") {
		t.Fatal("expected drag strip while hidden title bar has Top > 0")
	}

	// Entering full screen zeroes TitleBar and unmounts the drag strip.
	fullEnv := macEnv
	fullEnv.TitleBar = core.Edges{}
	fullEnv.FullScreen = true
	app.SetEnvironment(fullEnv)
	app.Settle()
	if app.Exists("id:gameui-title-bar-drag") {
		t.Fatal("expected drag strip to unmount when TitleBar is zero in full screen")
	}
}
