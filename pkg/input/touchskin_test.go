package input_test

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// skinLayoutYAML skins a d-pad, a stick and a button with the regions of a Kiln touchkit atlas, as EncodeTouchLayout writes it.
const skinLayoutYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/touchlayout.v1.json
version: 1
reference: {width: 400, height: 200}
atlas: ui/touchkit.json
controls:
  - id: move
    kind: dpad
    anchor: left
    size: {width: 120, height: 120}
    label: Move
    left: left
    right: right
    axisX: move
    skin:
      idle: dpad
      pressed: dpad-pressed
      left: dpad-left
      right: dpad-right
  - id: look
    kind: stick
    anchor: right
    size: {width: 120, height: 120}
    label: Look
    axisX: look_x
    axisY: look_y
    skin:
      idle: stick-base
      pressed: stick-base-pressed
      knobIdle: stick-knob
      knobPressed: stick-knob-pressed
  - id: jump
    kind: button
    anchor: bottom
    size: {width: 80, height: 80}
    label: Jump
    action: jump
    skin:
      idle: button-a
      pressed: button-a-pressed
`

var touchkitImage = core.ImageSource{URI: "ui/touchkit.png"}

// touchkitRegions is the atlas behind skinLayoutYAML: every region is a 64-point square at its own X, so a drawn op's source names its region, and button-a is packed trimmed to its middle 32 points.
var touchkitRegions = func() map[string]input.TouchSkinRegion {
	names := []string{"dpad", "dpad-pressed", "dpad-up", "dpad-down", "dpad-left", "dpad-right", "stick-base", "stick-base-pressed", "stick-knob", "stick-knob-pressed", "button-a", "button-a-pressed", "ring", "ring-pressed", "dpad-up-right"}
	m := make(map[string]input.TouchSkinRegion, len(names))
	for i, n := range names {
		m[n] = input.TouchSkinRegion{Image: touchkitImage, X: float32(i) * 64, W: 64, H: 64}
	}
	a := m["button-a"]
	a.X, a.W, a.H, a.OffsetX, a.OffsetY, a.Width, a.Height = a.X+16, 32, 32, 16, 16, 64, 64
	m["button-a"] = a
	return m
}()

func touchkit(name string) (input.TouchSkinRegion, bool) {
	r, ok := touchkitRegions[name]
	return r, ok
}

// drawnRegion is a region a drawing drew and where.
type drawnRegion struct {
	name string
	dest core.Bounds
}

// drawnRegions returns the regions of touchkitRegions d drew, in order, and fails t when d also drew a vector shape or text.
func drawnRegions(t *testing.T, d *core.Drawing) []drawnRegion {
	t.Helper()
	var out []drawnRegion
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawImage:
			img := d.Images[op.ImageIndex-1]
			name := ""
			for n, r := range touchkitRegions {
				if img.URI == touchkitImage.URI && r.X == op.X1 && r.Y == op.Y1 && r.W == op.X2 && r.H == op.Y2 {
					name = n
				}
			}
			if name == "" {
				t.Fatalf("drew an image part no region holds: %+v", op)
			}
			out = append(out, drawnRegion{name, core.Bounds{Origin: core.Point{X: core.Points(op.X), Y: core.Points(op.Y)}, Size: core.Size{Width: core.Points(op.W), Height: core.Points(op.H)}}})
		case core.DrawArc, core.DrawRect, core.DrawRoundRect, core.DrawMoveTo, core.DrawLineTo, core.DrawFill, core.DrawStroke, core.DrawFillText:
			t.Fatalf("a skinned layer drew a vector op %+v", op)
		}
	}
	return out
}

func bounds(x, y, w, h core.Points) core.Bounds {
	return core.Bounds{Origin: core.Point{X: x, Y: y}, Size: core.Size{Width: w, Height: h}}
}

func TestTouchLayoutSkinsRoundTrip(t *testing.T) {
	l, err := input.ParseTouchLayout([]byte(skinLayoutYAML))
	if err != nil {
		t.Fatal(err)
	}
	if l.Atlas != "ui/touchkit.json" || l.Controls[1].Skin == nil || l.Controls[1].Skin.KnobPressed != "stick-knob-pressed" || l.Controls[0].Skin.Left != "dpad-left" {
		t.Fatalf("parsed layout = %+v", l)
	}
	if err := input.ValidateTouchLayout(l); err != nil {
		t.Fatal(err)
	}
	out, err := input.EncodeTouchLayout(l)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != skinLayoutYAML {
		t.Fatalf("encode changed the document:\n%s", out)
	}
}

func TestTouchLayoutRefusesBadSkins(t *testing.T) {
	head := "version: 1\nreference: {width: 400, height: 200}\ncontrols:\n"
	button := "  - {id: a, kind: button, anchor: top, size: {width: 50, height: 50}, action: jump, skin: "
	stick := "  - {id: a, kind: stick, anchor: top, size: {width: 50, height: 50}, axisX: x, skin: "
	dpad := "  - {id: a, kind: dpad, anchor: top, size: {width: 50, height: 50}, up: jump, skin: "
	cases := []struct {
		name, doc, field string
	}{
		{"unknown skin field", head + button + "{idle: a, hover: b}}\n", ""},
		{"empty skin", head + button + "{}}\n", "controls[0].skin.idle"},
		{"button with a knob", head + button + "{idle: a, knobIdle: b}}\n", "controls[0].skin.knobIdle"},
		{"button with a direction", head + button + "{idle: a, up: b}}\n", "controls[0].skin.up"},
		{"stick without a knob", head + stick + "{idle: a}}\n", "controls[0].skin.knobIdle"},
		{"stick with a direction", head + stick + "{idle: a, knobIdle: b, left: c}}\n", "controls[0].skin.left"},
		{"4-way dpad with a diagonal", head + dpad + "{idle: a, upRight: b}}\n", "controls[0].skin.upRight"},
		{"button with a diagonal", head + "  - {id: a, kind: button, anchor: top, size: {width: 50, height: 50}, action: jump, skin: {idle: a, upLeft: b}}\n", "controls[0].skin.upLeft"},
		{"dpad with a knob", head + dpad + "{idle: a, knobPressed: b}}\n", "controls[0].skin.knobPressed"},
		{"absolute atlas", "version: 1\nreference: {width: 1, height: 1}\natlas: /ui/touchkit.json\n", "atlas"},
		{"backslash atlas", "version: 1\nreference: {width: 1, height: 1}\natlas: 'ui\\touchkit.json'\n", "atlas"},
		{"dot atlas", "version: 1\nreference: {width: 1, height: 1}\natlas: ./\n", "atlas"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := input.ParseTouchLayout([]byte(tc.doc))
			e, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("err = %v, want a *loaderr.Error", err)
			}
			if tc.field != "" && e.Field != tc.field {
				t.Fatalf("field = %q, want %q (%v)", e.Field, tc.field, err)
			}
		})
	}

	// A plugin's kind reads the regions it documents, so any of them parses.
	if _, err := input.ParseTouchLayout([]byte(head + "  - {id: a, kind: acme.wheel, anchor: top, size: {width: 50, height: 50}, skin: {idle: a, knobIdle: b, up: c}}\n")); err != nil {
		t.Fatalf("a plugin kind's skin: %v", err)
	}
	if _, err := input.ParseTouchLayout([]byte("version: 1\nreference: {width: 1, height: 1}\natlas: ../art/touchkit.json\n")); err != nil {
		t.Fatalf("an atlas beside the layout's directory: %v", err)
	}
}

func TestTouchControlsDrawSkinRegions(t *testing.T) {
	tc := newTestControls(t, skinLayoutYAML)
	tc.SetVisible(true)

	// Until the game hands over the atlas's regions, the controls draw their vector shapes.
	var vector core.Drawing
	tc.Draw(&vector)
	arcs := 0
	for _, op := range vector.Ops {
		if op.Kind == core.DrawArc {
			arcs++
		}
	}
	if arcs == 0 || len(vector.Nodes) != 3 {
		t.Fatalf("without regions: %d arcs, %d nodes", arcs, len(vector.Nodes))
	}

	if err := tc.SetSkinRegions(touchkit); err != nil {
		t.Fatal(err)
	}
	move, look, jump := frameOf(t, tc, "move"), frameOf(t, tc, "look"), frameOf(t, tc, "jump")
	knob := func(c core.Point) core.Bounds {
		// The default style's knob is 0.45 of the stick's 60-point radius.
		r := core.Points(60 * input.DefaultVirtualStyle().KnobRadiusRatio)
		return bounds(c.X-r, c.Y-r, 2*r, 2*r)
	}
	lookCenter := core.Point{X: look.Origin.X + 60, Y: look.Origin.Y + 60}

	var idle core.Drawing
	tc.Draw(&idle)
	want := []drawnRegion{
		{"dpad", move},
		{"stick-base", look},
		{"stick-knob", knob(lookCenter)},
		// button-a is trimmed to its middle: the 80-point frame shows its 32 points at 1.25 times, 20 points in.
		{"button-a", bounds(jump.Origin.X+20, jump.Origin.Y+20, 40, 40)},
	}
	if got := drawnRegions(t, &idle); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("idle regions:\n got %v\nwant %v", got, want)
	}
	if len(idle.Nodes) != 3 || idle.Nodes[2].TestID != "touch-jump" || idle.Nodes[2].Role != core.RoleButton || idle.Nodes[2].Selected {
		t.Fatalf("skinned nodes = %+v", idle.Nodes)
	}

	// A finger on each: the d-pad rocks left, the stick's knob moves up, the button is held.
	tc.DPad("move").OnTouch(touchAt(core.TouchStart, 1, move.Origin.X+60, move.Origin.Y+60))
	tc.DPad("move").OnTouch(touchAt(core.TouchMove, 1, move.Origin.X+5, move.Origin.Y+60))
	tc.Stick("look").OnTouch(touchAt(core.TouchStart, 2, lookCenter.X, lookCenter.Y))
	tc.Stick("look").OnTouch(touchAt(core.TouchMove, 2, lookCenter.X, lookCenter.Y-30))
	tc.Button("jump").OnTouch(touchAt(core.TouchStart, 3, jump.Origin.X+40, jump.Origin.Y+40))

	var pressed core.Drawing
	tc.Draw(&pressed)
	want = []drawnRegion{
		{"dpad-pressed", move},
		{"dpad-left", move},
		{"stick-base-pressed", look},
		{"stick-knob-pressed", knob(tc.Stick("look").KnobPosition())},
		{"button-a-pressed", jump},
	}
	if got := drawnRegions(t, &pressed); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("pressed regions:\n got %v\nwant %v", got, want)
	}
	if k := tc.Stick("look").KnobPosition(); !(k.Y < lookCenter.Y) {
		t.Fatalf("knob at %v did not move up", k)
	}
	if !pressed.Nodes[2].Selected {
		t.Fatalf("held skinned button node = %+v", pressed.Nodes[2])
	}

	// Clearing the regions brings the vector shapes back.
	if err := tc.SetSkinRegions(nil); err != nil {
		t.Fatal(err)
	}
	var cleared core.Drawing
	tc.Draw(&cleared)
	if len(cleared.Images) != 0 {
		t.Fatalf("cleared regions still drew %d images", len(cleared.Images))
	}
}

func TestTouchControlsSkinAPluginKind(t *testing.T) {
	tc := newTestControls(t, "version: 1\nreference: {width: 400, height: 400}\ncontrols:\n  - id: dial\n    kind: test.ring\n    anchor: center\n    size: {width: 200, height: 200}\n    action: spin\n    skin: {idle: ring, pressed: ring-pressed}\n    options: {axis: turn}\n")
	tc.SetVisible(true)
	if err := tc.SetSkinRegions(touchkit); err != nil {
		t.Fatal(err)
	}
	a := input.NewActions()
	tc.BindActions(a)
	dial := frameOf(t, tc, "dial")
	var idle core.Drawing
	tc.Draw(&idle)
	if got := fmt.Sprint(drawnRegions(t, &idle)); got != fmt.Sprint([]drawnRegion{{"ring", dial}}) {
		t.Fatalf("idle plugin control drew %s", got)
	}
	a.OnTouch(touchAt(core.TouchStart, 1, 200, 200))
	a.Step()
	var pressed core.Drawing
	tc.Draw(&pressed)
	if got := fmt.Sprint(drawnRegions(t, &pressed)); got != fmt.Sprint([]drawnRegion{{"ring-pressed", dial}}) {
		t.Fatalf("pressed plugin control drew %s", got)
	}
}

func TestTouchControlsSetSkinRegionsRefusesMissingRegions(t *testing.T) {
	tc := newTestControls(t, skinLayoutYAML)
	tc.SetVisible(true)
	partial := func(name string) (input.TouchSkinRegion, bool) {
		if name == "stick-knob-pressed" {
			return input.TouchSkinRegion{}, false
		}
		return touchkit(name)
	}
	err := tc.SetSkinRegions(partial)
	if e, ok := loaderr.As(err); !ok || e.Field != "controls[1].skin.knobPressed" || !strings.Contains(e.Problem, "stick-knob-pressed") {
		t.Fatalf("SetSkinRegions with a missing region = %v", err)
	}
	// The layer keeps drawing as before.
	var d core.Drawing
	tc.Draw(&d)
	if len(d.Images) != 0 {
		t.Fatal("a refused SetSkinRegions took effect")
	}

	// Once set, a layout naming a region the atlas lacks is refused, and the old one kept.
	if err := tc.SetSkinRegions(touchkit); err != nil {
		t.Fatal(err)
	}
	l := tc.Layout()
	l.Controls[2].Skin.Pressed = "button-b-pressed"
	err = tc.SetLayout(l)
	if e, ok := loaderr.As(err); !ok || e.Field != "controls[2].skin.pressed" {
		t.Fatalf("SetLayout naming a missing region = %v", err)
	}
	if got := tc.Layout().Controls[2].Skin.Pressed; got != "button-a-pressed" {
		t.Fatalf("after a refused SetLayout the skin is %q", got)
	}
}

func TestTouchControlsDrawNodesDrawsNothing(t *testing.T) {
	for _, doc := range []string{testLayoutYAML, skinLayoutYAML} {
		tc := newTestControls(t, doc)
		var hidden core.Drawing
		tc.DrawNodes(&hidden)
		if len(hidden.Nodes) != 0 {
			t.Fatal("hidden controls named nodes")
		}
		tc.SetVisible(true)
		if err := tc.SetSkinRegions(touchkit); err != nil {
			t.Fatal(err)
		}
		var d core.Drawing
		tc.DrawNodes(&d)
		if len(d.Ops) != 0 || len(d.Images) != 0 {
			t.Fatalf("DrawNodes drew %d ops", len(d.Ops))
		}
		var full core.Drawing
		tc.Draw(&full)
		if fmt.Sprint(d.Nodes) != fmt.Sprint(full.Nodes) || len(d.Nodes) != len(tc.Controls()) {
			t.Fatalf("DrawNodes named %+v, Draw %+v", d.Nodes, full.Nodes)
		}
	}
}

func TestTouchControlsUnknownIconFallsBack(t *testing.T) {
	tc := newTestControls(t, `version: 1
reference: {width: 300, height: 100}
controls:
  - {id: attack, kind: button, anchor: left, size: {width: 60, height: 60}, label: Attack, action: attack, text: ATK, icon: acme.sword}
  - {id: block, kind: button, anchor: right, size: {width: 60, height: 60}, label: Block, action: block, icon: acme.shield}
  - {id: up, kind: button, anchor: top, size: {width: 60, height: 60}, label: Up, action: up, icon: arrowUp}
`)
	warnings := tc.Warnings()
	if len(warnings) != 2 || warnings[0].Field != "controls[0].icon" || warnings[1].Field != "controls[1].icon" || !strings.Contains(warnings[0].Problem, `"acme.sword"`) || !strings.Contains(warnings[1].Problem, `"Block"`) {
		t.Fatalf("warnings = %v", warnings)
	}
	if b := tc.Button("attack"); b.Icon != nil || b.Label != "ATK" {
		t.Fatalf("attack falls back to icon=%v label=%q, want its text", b.Icon != nil, b.Label)
	}
	if b := tc.Button("block"); b.Icon != nil || b.Label != "Block" {
		t.Fatalf("block falls back to icon=%v label=%q, want its label", b.Icon != nil, b.Label)
	}
	if tc.Button("up").Icon == nil {
		t.Fatal("a registered icon was dropped")
	}
	tc.SetVisible(true)
	var d core.Drawing
	tc.Draw(&d)
	var texts []string
	for _, op := range d.Ops {
		if op.Kind == core.DrawFillText {
			texts = append(texts, op.Text)
		}
	}
	if fmt.Sprint(texts) != "[ATK Block]" {
		t.Fatalf("drew texts %v", texts)
	}

	// A layout without unknown icons clears the warnings.
	if err := tc.SetLayout(input.TouchLayout{Version: 1, Reference: input.TouchSize{Width: 300, Height: 100}}); err != nil {
		t.Fatal(err)
	}
	if w := tc.Warnings(); w != nil {
		t.Fatalf("warnings after a clean layout = %v", w)
	}
}

func TestTouchControlsSkinFlippedRegion(t *testing.T) {
	tc := newTestControls(t, "version: 1\nreference: {width: 300, height: 100}\ncontrols:\n  - {id: left, kind: button, anchor: left, size: {width: 80, height: 80}, action: left, skin: {idle: arrow-left}}\n")
	tc.SetVisible(true)
	// arrow-left reuses the pixels of a right-pointing arrow packed trimmed to the left half of its 64-point picture, mirrored left to right.
	arrow := input.TouchSkinRegion{Image: touchkitImage, X: 640, W: 32, H: 64, Width: 64, Height: 64, FlipX: true}
	if err := tc.SetSkinRegions(func(name string) (input.TouchSkinRegion, bool) { return arrow, name == "arrow-left" }); err != nil {
		t.Fatal(err)
	}
	frame := frameOf(t, tc, "left")
	var d core.Drawing
	tc.Draw(&d)

	// Follow the translations and scales the layer set to find where the image landed on screen.
	type affine struct{ sx, sy, tx, ty float32 }
	m := affine{1, 1, 0, 0}
	var stack []affine
	var got []core.Bounds
	for _, op := range d.Ops {
		switch op.Kind {
		case core.DrawSave:
			stack = append(stack, m)
		case core.DrawRestore:
			m, stack = stack[len(stack)-1], stack[:len(stack)-1]
		case core.DrawTranslate:
			m.tx, m.ty = m.tx+m.sx*op.X, m.ty+m.sy*op.Y
		case core.DrawScale:
			m.sx, m.sy = m.sx*op.X, m.sy*op.Y
		case core.DrawImage:
			x0, x1 := m.sx*op.X+m.tx, m.sx*(op.X+op.W)+m.tx
			y0, y1 := m.sy*op.Y+m.ty, m.sy*(op.Y+op.H)+m.ty
			got = append(got, bounds(core.Points(min(x0, x1)), core.Points(min(y0, y1)), core.Points(max(x0, x1)-min(x0, x1)), core.Points(max(y0, y1)-min(y0, y1))))
			if !(m.sx < 0) || !(m.sy > 0) {
				t.Fatalf("image drawn with scale (%v, %v), want mirrored left to right only", m.sx, m.sy)
			}
		case core.DrawArc, core.DrawRect, core.DrawRoundRect, core.DrawFill, core.DrawStroke:
			t.Fatalf("a skinned button drew a vector op %+v", op)
		}
	}
	// Mirrored, the stored left half lands on the frame's right half.
	want := []core.Bounds{bounds(frame.Origin.X+40, frame.Origin.Y, 40, 80)}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("flipped region drawn at %v, want %v", got, want)
	}
}

func TestTouchControlsKeepTheirOwnSkins(t *testing.T) {
	l, err := input.ParseTouchLayout([]byte(skinLayoutYAML))
	if err != nil {
		t.Fatal(err)
	}
	tc, err := input.NewTouchControls(nil, l)
	if err != nil {
		t.Fatal(err)
	}
	tc.SetVisible(true)
	if err := tc.SetSkinRegions(touchkit); err != nil {
		t.Fatal(err)
	}
	// The caller's layout shares nothing with the layer: renaming a region in it neither bypasses SetSkinRegions' check nor changes what Draw draws.
	l.Controls[2].Skin.Idle = "button-b"
	var d core.Drawing
	tc.Draw(&d)
	got := drawnRegions(t, &d)
	if len(got) == 0 || got[len(got)-1].name != "button-a" {
		t.Fatalf("after the caller renamed its skin's region, drew %v", got)
	}
}

func TestTouchControlsDrawDiagonalSkinRegions(t *testing.T) {
	draw := func(t *testing.T, diagonal string, dx, dy core.Points) []string {
		t.Helper()
		tc := newTestControls(t, "version: 1\nreference: {width: 400, height: 300}\ncontrols:\n  - {id: move, kind: dpad, ways: 8, anchor: topLeft, size: {width: 120, height: 120}, up: up, down: down, left: left, right: right, skin: {idle: dpad, up: dpad-up, down: dpad-down, left: dpad-left, right: dpad-right"+diagonal+"}}\n")
		if err := tc.SetSkinRegions(touchkit); err != nil {
			t.Fatal(err)
		}
		tc.SetVisible(true)
		c := frameOf(t, tc, "move").Origin
		tc.DPad("move").OnTouch(touchAt(core.TouchStart, 1, c.X+60, c.Y+60))
		tc.DPad("move").OnTouch(touchAt(core.TouchMove, 1, c.X+60+dx, c.Y+60+dy))
		rec := core.NewDrawing(nil)
		tc.Draw(rec)
		var names []string
		for _, r := range drawnRegions(t, rec) {
			names = append(names, r.name)
		}
		return names
	}
	const upRight = ", upRight: dpad-up-right"
	for _, c := range []struct {
		name, diagonal string
		dx, dy         core.Points
		want           []string
	}{
		{"the diagonal's region replaces both directions", upRight, 40, -40, []string{"dpad", "dpad-up-right"}},
		{"one direction keeps its own", upRight, 0, -50, []string{"dpad", "dpad-up"}},
		{"a diagonal without a region draws both", upRight, -40, -40, []string{"dpad", "dpad-up", "dpad-left"}},
		{"a skin without diagonals draws both", "", 40, -40, []string{"dpad", "dpad-up", "dpad-right"}},
	} {
		if got := draw(t, c.diagonal, c.dx, c.dy); !slices.Equal(got, c.want) {
			t.Errorf("%s: drew %v, want %v", c.name, got, c.want)
		}
	}
}
