package vn_test

import (
	"image"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/vn"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func testAtlas(c *vn.Cast) *sprite.Atlas {
	atlas := &sprite.Atlas{
		Image:  core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 20, 40)), Version: 1},
		Frames: map[string]sprite.Frame{},
	}
	for _, ch := range c.Characters {
		for _, e := range ch.Expressions {
			atlas.Frames[e.Frame] = sprite.Frame{Name: e.Frame, W: 20, H: 40, Width: 20, Height: 40}
		}
	}
	return atlas
}

func TestDrawTurnsRotatedPortraitsBack(t *testing.T) {
	cast := mustCast(t)
	p := newPresenter(t, sceneYarn, vn.Options{CharsPerSecond: -1})
	// Every portrait frame is stored turned a quarter turn: its 20x40 picture is a 40x20 part of the image.
	atlas := testAtlas(cast)
	atlas.Image = core.ImageSource{Pixels: image.NewRGBA(image.Rect(0, 0, 40, 40)), Version: 1}
	for name, f := range atlas.Frames {
		f.Rotated = true
		atlas.Frames[name] = f
	}
	st := vn.Style{Atlas: atlas, PortraitHeight: 80}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "stage",
			Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
			Draw:   func(d *core.Drawing, size core.Size) { p.Draw(d, size, st) },
		}
	})
	images := 0
	stage := app.Find("stage").Drawing
	for _, op := range stage.Ops {
		if op.Kind != core.DrawImage {
			continue
		}
		images++
		if op.X2 != 40 || op.Y2 != 20 {
			t.Fatalf("portrait drew a %vx%v part of the image, want its stored 40x20 part", op.X2, op.Y2)
		}
	}
	if images != 2 {
		t.Fatalf("drew %d portraits, want 2", images)
	}
}

func TestLayoutAndChoiceAt(t *testing.T) {
	size := core.Size{Width: 400, Height: 300}
	st := vn.Style{BoxHeight: 80, Margin: 10, Padding: 10, ChoiceWidth: 200, ChoiceHeight: 40, ChoiceGap: 10}
	l := st.Layout(size, 2)
	if l.Box.Origin.Y != 210 || l.Box.Size.Width != 380 || l.Text.Origin.X != 20 || l.Text.Size.Height != 60 {
		t.Fatalf("box = %+v, text = %+v", l.Box, l.Text)
	}
	if len(l.Choices) != 2 || l.Choices[0].Origin.X != 100 || l.Choices[0].Origin.Y != 60 || l.Choices[1].Origin.Y != 110 {
		t.Fatalf("choices = %+v", l.Choices)
	}

	p := newPresenter(t, sceneYarn, vn.Options{})
	for len(p.Choices()) == 0 {
		next(t, p)
	}
	if i, ok := p.ChoiceAt(size, st, core.Point{X: 150, Y: 120}); !ok || i != 1 {
		t.Fatalf("ChoiceAt(second) = %d, %v", i, ok)
	}
	if _, ok := p.ChoiceAt(size, st, core.Point{X: 10, Y: 10}); ok {
		t.Fatal("ChoiceAt found a choice off every button")
	}
}

func TestDrawShowsChoicesOfANodeOpeningWithThem(t *testing.T) {
	p := newPresenter(t, "title: Start\n---\n-> Stay #line:c1\n    Aiko: Good. #line:a\n-> Leave #line:c2\n    Ren: Bye. #line:b\n===\n", vn.Options{})
	if _, ok := p.Line(); ok || len(p.Choices()) != 2 {
		t.Fatalf("want two choices and no line, got %v", p.Choices())
	}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "stage",
			Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
			Draw:   func(d *core.Drawing, size core.Size) { p.Draw(d, size, vn.Style{}) },
		}
	})
	texts := map[string]bool{}
	stage := app.Find("stage").Drawing
	for _, op := range stage.Ops {
		if op.Kind == core.DrawFillText {
			texts[stage.OpText(&op)] = true
		}
	}
	if !texts["Stay"] || !texts["Leave"] {
		t.Fatalf("choice buttons not drawn; texts = %v", texts)
	}
}

func TestDrawBacklogShowsAnEntryTallerThanTheStage(t *testing.T) {
	p := newPresenter(t, "title: Start\n---\nAiko: A long line that cannot fit on a short stage at all, however it wraps. #line:a\n===\n", vn.Options{})
	drawn := -1
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "log",
			Style:  core.Style{Width: core.Pt(120), Height: core.Pt(40)},
			Draw:   func(d *core.Drawing, size core.Size) { drawn = p.DrawBacklog(d, size, vn.Style{}, 0) },
		}
	})
	if drawn != 1 {
		t.Fatalf("DrawBacklog drew %d entries, want the one", drawn)
	}
	named := false
	log := app.Find("log").Drawing
	for _, op := range log.Ops {
		named = named || (op.Kind == core.DrawFillText && log.OpText(&op) == "Aiko")
	}
	if !named {
		t.Fatal("the entry's name was not drawn")
	}
}

func TestDrawRecordsStage(t *testing.T) {
	cast := mustCast(t)
	p := newPresenter(t, sceneYarn, vn.Options{CharsPerSecond: -1})
	st := vn.Style{Atlas: testAtlas(cast), PortraitHeight: 80, InactiveAlpha: 0.5}
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.View{Children: []core.Node{
			core.Canvas{
				TestID: "stage",
				Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
				Draw:   func(d *core.Drawing, size core.Size) { p.Draw(d, size, st) },
			},
			core.Canvas{
				TestID: "log",
				Style:  core.Style{Width: core.Pt(400), Height: core.Pt(300)},
				Draw:   func(d *core.Drawing, size core.Size) { p.DrawBacklog(d, size, st, 0) },
			},
		}}
	})
	stage := app.Find("stage").Drawing
	images, texts, dimmed := 0, map[string]bool{}, false
	for _, op := range stage.Ops {
		switch op.Kind {
		case core.DrawImage:
			images++
		case core.DrawFillText:
			texts[stage.OpText(&op)] = true
		case core.DrawAlpha:
			dimmed = dimmed || op.A() == 0.5
		}
	}
	if images != 2 {
		t.Fatalf("drew %d portraits, want 2", images)
	}
	if !dimmed {
		t.Fatal("the portrait not speaking was not dimmed")
	}
	if !texts["Aiko"] {
		t.Fatalf("no name plate among %v", texts)
	}
	if !texts["Welcome to the observatory."] && len(texts) < 2 {
		t.Fatalf("no line text among %v", texts)
	}
	logged := false
	log := app.Find("log").Drawing
	for _, op := range log.Ops {
		logged = logged || (op.Kind == core.DrawFillText && log.OpText(&op) == "Aiko")
	}
	if !logged {
		t.Fatal("the backlog drew no entry")
	}
}
