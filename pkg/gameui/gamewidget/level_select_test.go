package gamewidget_test

import (
	"fmt"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gameui/gamewidget"
	"github.com/nsgo-dev/nsgo-game/pkg/progression"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func TestLevelSelectVirtualizationAndJumpToCurrent(t *testing.T) {
	items := make([]gamewidget.LevelSelectItem, 1200)
	for i := range items {
		state := gamewidget.LevelLocked
		stars := 0
		best := ""
		switch {
		case i < 240:
			state = gamewidget.LevelDone
			stars = (i % 3) + 1
			best = fmt.Sprintf("%d moves", 3+i%4)
		case i == 240:
			state = gamewidget.LevelCurrent
		}
		items[i] = gamewidget.LevelSelectItem{
			ID:       fmt.Sprintf("lvl-%d", i+1),
			Number:   fmt.Sprint(i + 1),
			Title:    fmt.Sprintf("Stage %d", i+1),
			State:    state,
			Stars:    stars,
			MaxStars: 3,
			BestText: best,
		}
	}

	ls := &gamewidget.LevelSelect{
		Items:      items,
		Columns:    3,
		ItemWidth:  140,
		ItemHeight: 96,
		Spacing:    12,
		Width:      460,
		Height:     340,
	}
	root := gamewidget.NewRoot(ls)
	root.Layout(core.Bounds{Size: core.Size{Width: core.Points(460), Height: core.Points(340)}})

	// Only visible rows plus overscan are materialized for 1,200 levels.
	if active := ls.ActiveCount(); active < 9 || active > 21 {
		t.Fatalf("ActiveCount = %d for 1,200 levels, expected bounded ~9..21", active)
	}

	if !ls.JumpToCurrent(gamewidget.ScrollCenter) {
		t.Fatal("JumpToCurrent returned false")
	}
	first, last := ls.VisibleRange()
	if 240 < first || 240 > last {
		t.Fatalf("JumpToCurrent left level 240 outside VisibleRange (%d, %d)", first, last)
	}
	b := ls.ItemBounds(240)
	centerY := float32(b.Origin.Y) + float32(b.Size.Height)/2
	if !(math.Abs(float64(centerY-170)) <= 2.0) {
		t.Fatalf("JumpToCurrent(ScrollCenter) placed current tile at Y center %.1f, want ~170", centerY)
	}
}

func TestLevelSelectStatesAndActivationGuards(t *testing.T) {
	m, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: meadow
    name:
      en: Meadow
    levels:
      - id: l1
        name:
          en: First Light
        stars:
          metric: moves
          direction: lower
          two: 5
          three: 3
      - id: l2
        name:
          en: Detour
        unlock:
          after: [l1]
      - id: l3
        name:
          en: Crossroads
        unlock:
          after: [l2]
`))
	if err != nil {
		t.Fatal(err)
	}
	p := progression.NewProgress(m)
	p.Record("l1", progression.Result{Value: progression.Metric(3)})

	var activated []string
	ls := &gamewidget.LevelSelect{
		Columns:    3,
		ItemWidth:  140,
		ItemHeight: 96,
		Width:      460,
		Height:     200,
		OnSelect: func(item gamewidget.LevelSelectItem, _ int) {
			activated = append(activated, item.ID)
		},
	}
	if !ls.SetPack(m, "meadow", p, progression.UnlockContext{}, "en") {
		t.Fatal("SetPack(meadow) returned false")
	}
	if ls.Items[0].State != gamewidget.LevelDone || ls.Items[0].Stars != 3 || ls.Items[0].BestText != "3 moves" {
		t.Fatalf("item 0 = %+v", ls.Items[0])
	}
	if ls.Items[1].State != gamewidget.LevelCurrent || ls.Items[1].Stars != 0 {
		t.Fatalf("item 1 = %+v", ls.Items[1])
	}
	if ls.Items[2].State != gamewidget.LevelLocked {
		t.Fatalf("item 2 = %+v", ls.Items[2])
	}

	root := gamewidget.NewRoot(ls)
	root.Layout(core.Bounds{Size: core.Size{Width: core.Points(460), Height: core.Points(200)}})

	// Direct Select on locked level is refused.
	if ls.Select(2) {
		t.Fatal("Select on locked item 2 should return false")
	}
	// Pointer tap on locked tile does not trigger OnSelect.
	bLocked := ls.ItemBounds(2)
	tapLocked := core.Point{
		X: bLocked.Origin.X + bLocked.Size.Width/2,
		Y: bLocked.Origin.Y + bLocked.Size.Height/2,
	}
	root.OnPointerDown(tapLocked)
	root.OnPointerUp(tapLocked)
	if len(activated) != 0 {
		t.Fatalf("tapping locked tile triggered OnSelect: %v", activated)
	}

	// Pointer tap on current tile triggers OnSelect.
	bCur := ls.ItemBounds(1)
	tapCur := core.Point{
		X: bCur.Origin.X + bCur.Size.Width/2,
		Y: bCur.Origin.Y + bCur.Size.Height/2,
	}
	root.OnPointerDown(tapCur)
	root.OnPointerUp(tapCur)
	if len(activated) != 1 || activated[0] != "l2" {
		t.Fatalf("tapping current tile activated = %v, want [l2]", activated)
	}

	// Pointer tap on done tile also triggers OnSelect for replay.
	bDone := ls.ItemBounds(0)
	tapDone := core.Point{
		X: bDone.Origin.X + bDone.Size.Width/2,
		Y: bDone.Origin.Y + bDone.Size.Height/2,
	}
	root.OnPointerDown(tapDone)
	root.OnPointerUp(tapDone)
	if len(activated) != 2 || activated[1] != "l1" {
		t.Fatalf("tapping done tile activated = %v, want [l2 l1]", activated)
	}

	// Pre-set Selected must not be clobbered when tapping/selecting a locked tile.
	ls.Selected = 1
	ls.Refresh()
	if ls.Select(2) {
		t.Fatal("Select on locked tile should return false")
	}
	root.OnPointerDown(tapLocked)
	root.OnPointerUp(tapLocked)
	if ls.Selected != 1 {
		t.Fatalf("tapping locked tile clobbered Selected = %d, want 1", ls.Selected)
	}

	// Keyboard focus + activation navigates to locked tiles without firing OnSelect, and fires on unlocked tiles.
	ls.JumpToCurrent()
	root.SetFocus(ls.ScrollList())
	root.OnKeyDown(core.KeyEvent{Key: "ArrowRight"})
	root.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if len(activated) != 2 {
		t.Fatalf("keyboard Enter on locked tile triggered OnSelect: %v", activated)
	}
	root.OnKeyDown(core.KeyEvent{Key: "ArrowLeft"})
	root.OnKeyDown(core.KeyEvent{Key: "Enter"})
	if len(activated) != 3 || activated[2] != "l2" {
		t.Fatalf("keyboard Enter on current tile activated = %v, want [l2 l1 l2]", activated)
	}

	// Empty pack / nil callback safety.
	if ls.SetPack(m, "missing-pack", p, progression.UnlockContext{}, "en") {
		t.Fatal("SetPack(missing-pack) should return false")
	}
	ls.OnSelect = nil
	ls.Select(0)
	ls.SetItems(nil)
	root.Layout(core.Bounds{Size: core.Size{Width: core.Points(460), Height: core.Points(200)}})
	if ls.JumpToCurrent() {
		t.Fatal("JumpToCurrent on empty LevelSelect should return false")
	}
	if ls.Selected != -1 {
		t.Fatalf("Selected after clearing Items = %d, want -1", ls.Selected)
	}
}

func TestLevelSelectScreenshot(t *testing.T) {
	m, err := progression.ParseManifest([]byte(`version: 1
packs:
  - id: meadow
    name:
      en: Meadow Pack
    levels:
      - id: m1
        name: {en: First Light}
        stars: {metric: moves, direction: lower, two: 5, three: 3}
      - id: m2
        name: {en: Mind the Void}
        stars: {metric: moves, direction: lower, two: 5, three: 3}
        unlock: {after: [m1]}
      - id: m3
        name: {en: Detour}
        stars: {metric: moves, direction: lower, two: 6, three: 4}
        unlock: {after: [m2]}
      - id: m4
        name: {en: Crossroads}
        stars: {metric: moves, direction: lower, two: 7, three: 5}
        unlock: {after: [m3]}
      - id: m5
        name: {en: Lantern Row}
        unlock: {after: [m4]}
      - id: m6
        name: {en: Night Garden}
        unlock: {after: [m5]}
      - id: m7
        name: {en: Frost Gate}
        unlock: {after: [m6]}
      - id: m8
        name: {en: Echo Well}
        unlock: {after: [m7]}
      - id: m9
        name: {en: Summit}
        unlock: {after: [m8]}
`))
	if err != nil {
		t.Fatal(err)
	}

	p := progression.NewProgress(m)
	p.Record("m1", progression.Result{Value: progression.Metric(3)})
	p.Record("m2", progression.Result{Value: progression.Metric(5)})
	p.Record("m3", progression.Result{Value: progression.Metric(9)})

	ls := &gamewidget.LevelSelect{
		Columns:    3,
		ItemWidth:  150,
		ItemHeight: 100,
		Spacing:    12,
		Width:      498,
		Height:     240,
		Padding:    core.Edges{Top: 10, Right: 10, Bottom: 10, Left: 10},
	}
	ls.SetPack(m, "meadow", p, progression.UnlockContext{}, "en")
	ls.JumpToCurrent(gamewidget.ScrollCenter)

	root := gamewidget.NewRoot(&gamewidget.Panel{
		Background: core.RGB(0x0f172a),
		Padding:    core.Edges{Top: 18, Right: 24, Bottom: 18, Left: 24},
		Child: &gamewidget.VBox{
			Spacing: 12,
			Children: []gamewidget.Widget{
				&gamewidget.Label{Text: "Meadow Pack — 6 / 27 Stars", Color: core.RGB(0xf8fafc), Font: core.Font{Size: 18, Weight: core.FontWeightBold}},
				ls,
			},
		},
	})

	const w, h = 560, 320
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return core.Canvas{
			TestID: "level-select-demo",
			Style:  core.Style{Width: core.Pt(w), Height: core.Pt(h)},
			Draw: func(d *core.Drawing, size core.Size) {
				root.Draw(d, core.Bounds{Size: size})
			},
		}
	}, nsgotest.Size(w, h))

	app.Settle()
	app.Screenshot("level-select/meadow")
}
