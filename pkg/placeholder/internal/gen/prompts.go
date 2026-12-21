package gen

import (
	"encoding/json"
	"image"
	"image/color"
	"maps"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/importsettings"
	"github.com/nsgo-dev/nsgo-game/pkg/input"
)

type promptArt struct {
	mark  string
	fill  color.NRGBA
	round bool
}

func addPrompts(files map[string][]byte) error {
	set := &input.GlyphSet{Version: input.GlyphSetVersion, Devices: make(map[string]map[string]input.Prompt)}
	art := make(map[string]promptArt)
	add := func(device, token, icon, text, mark string, fill color.NRGBA, round bool) {
		if set.Devices[device] == nil {
			set.Devices[device] = make(map[string]input.Prompt)
		}
		set.Devices[device][token] = input.Prompt{Label: "[" + text + "]", Icon: icon, Glyph: text}
		art[icon] = promptArt{mark: mark, fill: fill, round: round}
	}
	key := func(name, code, text, mark string) {
		add("keyboard", name, "key_"+name, text, mark, grey2, false)
		set.Devices["keyboard"][code] = set.Devices["keyboard"][name]
	}
	for _, r := range "ABCDEFGHIJKLMNOPQRSTUVWXYZ" {
		key(strings.ToLower(string(r)), "Key"+string(r), string(r), string(r))
	}
	for _, r := range "0123456789" {
		key(string(r), "Digit"+string(r), string(r), string(r))
	}
	for _, k := range []struct{ name, code, text, mark string }{
		{"space", "Space", "Space", "_"},
		{"enter", "Enter", "Enter", "↵"},
		{"escape", "Escape", "Esc", "E"},
		{"tab", "Tab", "Tab", "⇥"},
		{"shift", "ShiftLeft", "Shift", "↑"},
		{"ctrl", "ControlLeft", "Ctrl", "C"},
		{"alt", "AltLeft", "Alt", "A"},
		{"meta", "MetaLeft", "Meta", "M"},
		{"up", "ArrowUp", "Up", "↑"},
		{"down", "ArrowDown", "Down", "↓"},
		{"left", "ArrowLeft", "Left", "←"},
		{"right", "ArrowRight", "Right", "→"},
	} {
		key(k.name, k.code, k.text, k.mark)
	}
	for right, left := range map[string]string{
		"ShiftRight": "ShiftLeft", "ControlRight": "ControlLeft", "AltRight": "AltLeft", "MetaRight": "MetaLeft",
	} {
		set.Devices["keyboard"][right] = set.Devices["keyboard"][left]
	}
	for _, m := range []struct{ token, text, mark string }{
		{"left", "LMB", "L"}, {"right", "RMB", "R"}, {"middle", "MMB", "M"},
		{"back", "Mouse Back", "←"}, {"forward", "Mouse Forward", "→"},
	} {
		add("mouse", m.token, "mouse_"+m.token, m.text, m.mark, blue2, true)
	}
	add("touch", "tap", "touch_tap", "Tap", "+", green1, true)
	// input.DefaultPromptTable names these touch icons for gestures that no binding token produces, so they are drawn without glyph-set entries.
	for _, t := range []struct{ icon, mark string }{
		{"touch_back", "←"}, {"touch_attack", "!"}, {"touch_double_tap", "2x"}, {"touch_pause", "||"},
	} {
		art[t.icon] = promptArt{mark: t.mark, fill: green1, round: true}
	}

	// Tokens are the gamepad button names bindings resolve to (input's gamepadButtonNames); icons follow input.DefaultPromptTable's naming.
	for _, b := range []struct{ token, icon, text, mark string }{
		{"south", "south", "South", "↓"}, {"east", "east", "East", "→"}, {"west", "west", "West", "←"}, {"north", "north", "North", "↑"},
		{"left_shoulder", "l1", "L1", "L1"}, {"right_shoulder", "r1", "R1", "R1"},
		{"left_trigger", "l2", "L2", "L2"}, {"right_trigger", "r2", "R2", "R2"},
		{"left_stick", "l3", "L3", "L3"}, {"right_stick", "r3", "R3", "R3"},
		{"dpad_up", "dpad_up", "D-pad Up", "↑"}, {"dpad_down", "dpad_down", "D-pad Down", "↓"},
		{"dpad_left", "dpad_left", "D-pad Left", "←"}, {"dpad_right", "dpad_right", "D-pad Right", "→"},
		{"back", "back", "Back", "-"}, {"start", "start", "Start", "+"}, {"home", "home", "Home", "^"},
	} {
		add("gamepad", b.token, "gamepad_"+b.icon, b.text, b.mark, grey2, true)
	}
	faceButtons := []string{"south", "east", "west", "north"}
	shoulderButtons := []string{"left_shoulder", "right_shoulder", "left_trigger", "right_trigger"}
	for _, family := range []struct {
		device, prefix       string
		icons, labels, marks [4]string
		colors               [4]color.NRGBA
		shoulders            [4]string
	}{
		{"xbox", "xbox", [4]string{"a", "b", "x", "y"}, [4]string{"A", "B", "X", "Y"}, [4]string{"A", "B", "X", "Y"}, [4]color.NRGBA{green1, red, blue2, brown2}, [4]string{"LB", "RB", "LT", "RT"}},
		{"playstation", "ps", [4]string{"cross", "circle", "square", "triangle"}, [4]string{"Cross", "Circle", "Square", "Triangle"}, [4]string{"×", "○", "□", "△"}, [4]color.NRGBA{blue2, red, purple, green1}, [4]string{"L1", "R1", "L2", "R2"}},
		{"nintendo", "nintendo", [4]string{"b", "a", "y", "x"}, [4]string{"B", "A", "Y", "X"}, [4]string{"B", "A", "Y", "X"}, [4]color.NRGBA{purple, purple, purple, purple}, [4]string{"L", "R", "ZL", "ZR"}},
	} {
		for i, token := range faceButtons {
			add(family.device, token, "gamepad_"+family.prefix+"_"+family.icons[i], family.labels[i], family.marks[i], family.colors[i], true)
		}
		for i, token := range shoulderButtons {
			name := family.shoulders[i]
			add(family.device, token, "gamepad_"+family.prefix+"_"+strings.ToLower(name), name, name, grey2, true)
		}
	}
	add("xbox", "start", "gamepad_xbox_menu", "Menu", "≡", green1, true)
	add("playstation", "start", "gamepad_ps_options", "Options", "≡", blue2, true)
	add("nintendo", "start", "gamepad_nintendo_plus", "+", "+", purple, true)

	data, err := input.EncodeGlyphSet(set)
	if err != nil {
		return err
	}
	files["prompts/glyphs.yaml"] = data
	return writePromptAtlas(files, art)
}

func writePromptAtlas(files map[string][]byte, art map[string]promptArt) error {
	const columns = 12
	w, h := columns*Cell, (len(art)+columns-1)/columns*Cell
	c := newCanvas(w, h)
	atlas := asepriteExport{Meta: asepriteMeta{
		App: "github.com/nsgo-dev/nsgo-game placeholder pack", Version: "1", Image: "glyphs.png", Format: "RGBA8888",
		Size: asepriteSize{W: w, H: h}, Scale: "1",
	}}
	for i, id := range slices.Sorted(maps.Keys(art)) {
		x, y := i%columns*Cell, i/columns*Cell
		drawPrompt(c, image.Rect(x, y, x+Cell, y+Cell), art[id])
		atlas.Frames = append(atlas.Frames, asepriteFrame{
			Filename:         id,
			Frame:            asepriteRect{X: x, Y: y, W: Cell, H: Cell},
			SpriteSourceSize: asepriteRect{W: Cell, H: Cell},
			SourceSize:       asepriteSize{W: Cell, H: Cell},
			Pivot:            asepritePoint{X: 0.5, Y: 0.5},
			Duration:         100,
		})
	}
	img, err := encodePNG(c.img)
	if err != nil {
		return err
	}
	data, err := json.MarshalIndent(atlas, "", " ")
	if err != nil {
		return err
	}
	files["prompts/glyphs.png"] = img
	files["prompts/glyphs.json"] = append(data, '\n')
	return addSidecar(files, "prompts/glyphs.png", &importsettings.File{Image: &importsettings.Image{Filter: "nearest"}})
}

func drawPrompt(c *canvas, r image.Rectangle, a promptArt) {
	x, y := r.Min.X, r.Min.Y
	if a.round {
		c.ellipse(r, float64(x+8), float64(y+8), 8, 8, ink)
		c.ellipse(r, float64(x+8), float64(y+8), 7, 7, a.fill)
	} else {
		c.rect(x, y+1, x+16, y+15, ink)
		c.rect(x+1, y+2, x+15, y+13, a.fill)
	}
	line := func(x0, y0, x1, y1 int) { c.line(x+x0, y+y0, x+x1, y+y1, white) }
	if a.mark == "△" {
		line(8, 4, 4, 11)
		line(4, 11, 12, 11)
		line(12, 11, 8, 4)
		return
	}
	marks := strings.NewReplacer("×", "X", "○", "O", "□", "□", "↑", "^", "↓", "v", "←", "<", "→", ">", "↵", "<", "⇥", ">", "≡", "=")
	if a.mark == "□" {
		c.outline(image.Rect(x+4, y+4, x+12, y+12), white)
		return
	}
	mark := marks.Replace(a.mark)
	for i, letter := range mark {
		for row, pixels := range strings.Fields(glyphs[letter]) {
			for col, pixel := range pixels {
				if pixel == '#' {
					c.set(x+(Cell-len(mark)*6+1)/2+i*6+col, y+4+row, white)
				}
			}
		}
	}
}
