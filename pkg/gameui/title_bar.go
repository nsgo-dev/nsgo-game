package gameui

import (
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
)

// TitleBarDragRegion returns a reactive transparent desktop drag strip spanning the hidden title bar between the platform's window controls. It renders nothing when the system title bar is shown, in full screen, or off desktop, so game input outside the top strip is unaffected.
func TitleBarDragRegion(cx *core.Scope) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		tb := desktop.TitleBar(cx)
		if tb.Top <= 0 {
			return nil
		}
		return core.View{
			TestID: "gameui-title-bar-drag",
			Style: core.Style{
				Position: core.Absolute,
				Top:      core.Pt(0),
				Left:     core.Pt(tb.Left),
				Right:    core.Pt(tb.Right),
				Height:   core.Pt(tb.Top),
			},
			Desktop: core.DesktopViewProps{
				WindowDrag: core.WindowDragOn,
			},
		}
	})
}
