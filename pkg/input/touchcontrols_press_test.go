package input_test

import (
	"fmt"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// stickPage is a game view with a stick over its bottom left, on a page that scrolls.
type stickPage struct {
	app      *nsgotest.App
	controls *input.TouchControls
	// game counts presses of the game: of its view, or of a canvas filling it. inside and beside count presses of a button inside the game view and of one laid over it.
	game, inside, beside int
}

var (
	inStick   = core.Point{X: 60, Y: 220}
	offStick  = core.Point{X: 300, Y: 200}
	phoneEnv  = core.Environment{OS: core.OSIOS, Idiom: core.IdiomPhone, Pointer: core.PointerCoarse}
	laptopEnv = core.Environment{OS: core.OSMacOS, Idiom: core.IdiomDesktop, Pointer: core.PointerFine}
)

func startStickPage(t *testing.T, env core.Environment, bind, canvas, unclaimed bool) *stickPage {
	t.Helper()
	p := &stickPage{controls: newTestControls(t, `version: 1
reference: {width: 400, height: 300}
controls:
  - {id: move, kind: stick, anchor: bottomLeft, size: {width: 200, height: 200}, axisX: x, axisY: y}
`)}
	p.controls.Resize(core.Size{Width: 400, Height: 300}, core.Edges{})
	fill := core.Style{Position: core.Absolute, Width: core.Pct(100), Height: core.Pct(100)}
	button := func(id string, right core.Points, n *int) core.Node {
		return core.View{TestID: id, OnPress: func(core.PressEvent) { *n++ }, Style: core.Style{Position: core.Absolute, Top: core.Pt(0), Right: core.Pt(right), Width: core.Pt(50), Height: core.Pt(50)}}
	}
	p.app = nsgotest.Start(t, func(*core.Scope) core.Node {
		press := func(core.PressEvent) { p.game++ }
		v := core.View{TestID: "game", Style: fill}
		if canvas {
			v.Children = append(v.Children, core.Canvas{TestID: "world", Style: fill, OnPress: press})
		} else {
			v.OnPress = press
		}
		v.Children = append(v.Children, button("inside", 0, &p.inside))
		if bind {
			a := input.NewActions()
			p.controls.BindActions(a)
			a.Attach(&v)
		} else {
			p.controls.Pad().Attach(&v)
		}
		p.controls.Attach(&v)
		if unclaimed {
			v.Responder = nil
		}
		return core.Scroll{TestID: "page", Style: core.Style{Width: core.Pt(400), Height: core.Pt(300)}, Children: []core.Node{
			core.View{Style: core.Style{Width: core.Pt(400), Height: core.Pt(300), FlexShrink: core.NoShrink}, Children: []core.Node{v, button("beside", 60, &p.beside)}},
			core.View{Style: core.Style{Height: core.Pt(900), FlexShrink: core.NoShrink}},
		}}
	}, nsgotest.Size(400, 300), nsgotest.Environment(env))
	return p
}

// TestTouchControlsAttachAndPresses checks what the doc of TouchControls.Attach says of presses: its claim keeps the page still while the stick is dragged, at the cost of the presses of the view and the views inside it, but not of a view beside it, and a view without the claim has its presses and lets the page scroll.
//
// Since v0.8.0 NSGo cancels the press under every claim. Should it let a claim keep the press, Attach should ask for that, and the presses the claim costs here arrive.
func TestTouchControlsAttachAndPresses(t *testing.T) {
	for _, bind := range []bool{true, false} {
		for _, canvas := range []bool{false, true} {
			for _, unclaimed := range []bool{false, true} {
				t.Run(fmt.Sprintf("bind=%v/canvas=%v/unclaimed=%v", bind, canvas, unclaimed), func(t *testing.T) {
					target, kept := "id:game", 0
					if canvas {
						target = "id:world"
					}
					if unclaimed {
						kept = 1
					}
					want := func(what string, got *int, n int) {
						t.Helper()
						if *got != n {
							t.Errorf("%s pressed %d times, want %d", what, *got, n)
						}
						*got = 0
					}

					p := startStickPage(t, phoneEnv, bind, canvas, unclaimed)
					p.app.Touch(target, offStick).Lift()
					want("a tap off the stick", &p.game, 1)
					p.app.Touch(target, inStick).Lift()
					want("a tap on the stick", &p.game, kept)

					finger := p.app.Touch(target, inStick)
					if !p.controls.Stick("move").Active() {
						t.Fatal("the finger does not hold the stick")
					}
					corner := core.Point{X: 25, Y: 25}
					p.app.Touch("id:inside", corner).Lift()
					want("a button inside the view, with the stick held,", &p.inside, kept)
					p.app.Touch("id:beside", corner).Lift()
					want("a button beside the view, with the stick held,", &p.beside, 1)
					finger.Move(core.Point{X: inStick.X, Y: inStick.Y - 50})
					finger.Move(core.Point{X: inStick.X, Y: inStick.Y - 100})
					if scrolled := p.app.Find("id:page").Offset.Y > 0; scrolled != unclaimed {
						t.Errorf("dragging the stick scrolled the page: %v, want %v", scrolled, unclaimed)
					}
					finger.Lift()

					p = startStickPage(t, laptopEnv, bind, canvas, unclaimed)
					p.app.PressAt(target, inStick)
					want("a click on the hidden stick", &p.game, kept)
				})
			}
		}
	}
}
