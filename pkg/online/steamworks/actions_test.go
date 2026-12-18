package steamworks

import (
	"bytes"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

func testInputMap() *project.Input {
	return &project.Input{
		Actions: []project.Action{
			{Name: "jump", Bindings: []project.Binding{{Kind: project.KindGamepadButton, Button: "south"}}},
			{Name: "fire"},
		},
		Contexts: []project.InputContext{
			{Name: "menu", Priority: 10, Actions: []project.Action{{Name: "confirm"}, {Name: "back"}}},
			{Name: "driving", Actions: []project.Action{{Name: "brake"}, {Name: "jump"}}},
		},
		Axes:        []project.Axis{{Name: "steer", Negative: "fire", Positive: "jump"}},
		GamepadAxes: []project.GamepadAxis{{Name: "lookX", Axis: "rightX"}, {Name: "lookY", Axis: "rightY", Invert: true}},
		Vectors:     []project.Vector{{Name: "move", Stick: "left"}, {Name: "dpad", Left: "fire", Right: "jump"}},
	}
}

func TestInputActionsForMapsTheInputMap(t *testing.T) {
	m, err := InputActionsFor(testInputMap())
	if err != nil {
		t.Fatal(err)
	}
	sticks := []string{"lookX", "lookY", "move"}
	want := InputActions{
		Sets: []InputActionSet{
			{Name: "default", Buttons: []string{"jump", "fire"}, Sticks: sticks},
			{Name: "menu", Buttons: []string{"jump", "fire", "confirm", "back"}, Sticks: sticks},
			{Name: "driving", Buttons: []string{"jump", "fire", "brake"}, Sticks: sticks},
		},
		Analog: []AnalogAction{
			{Name: "lookX", Target: AnalogAxisX},
			{Name: "lookY", Target: AnalogAxisY, InvertY: true},
			{Name: "move", Target: AnalogVector},
		},
	}
	if !reflect.DeepEqual(m, want) {
		t.Fatalf("InputActionsFor =\n%+v\nwant\n%+v", m, want)
	}

	empty, err := InputActionsFor(nil)
	if err != nil || len(empty.Sets) != 1 || empty.Sets[0].Name != DefaultInputActionSet {
		t.Fatalf("InputActionsFor(nil) = %+v, %v; want only the default set", empty, err)
	}
}

func TestInputActionsForRefusesWhatTheFileCannotHold(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   project.Input
		want string
	}{
		{"quote", project.Input{Actions: []project.Action{{Name: `say"hi`}}}, "cannot hold"},
		{"brace", project.Input{Contexts: []project.InputContext{{Name: "menu{"}}}, "cannot hold"},
		{"default context", project.Input{Contexts: []project.InputContext{{Name: "default"}}}, "rename the context"},
		{"digital and analog", project.Input{Actions: []project.Action{{Name: "look"}}, GamepadAxes: []project.GamepadAxis{{Name: "look", Axis: "rightX"}}}, "distinct names"},
		{"two analog", project.Input{GamepadAxes: []project.GamepadAxis{{Name: "move", Axis: "leftX"}}, Vectors: []project.Vector{{Name: "move", Stick: "left"}}}, "one analog action per name"},
		{"default context in another case", project.Input{Contexts: []project.InputContext{{Name: "Default"}}}, "rename the context"},
		{"contexts differing in case", project.Input{Contexts: []project.InputContext{{Name: "menu"}, {Name: "Menu"}}}, "one action set per name"},
		{"actions differing in case", project.Input{Actions: []project.Action{{Name: "jump"}}, Contexts: []project.InputContext{{Name: "menu", Actions: []project.Action{{Name: "Jump"}}}}}, "only in case"},
		{"digital and analog differing in case", project.Input{Actions: []project.Action{{Name: "look"}}, Vectors: []project.Vector{{Name: "Look", Stick: "right"}}}, "distinct names"},
		{"two analog differing in case", project.Input{GamepadAxes: []project.GamepadAxis{{Name: "aim", Axis: "rightX"}}, Vectors: []project.Vector{{Name: "Aim", Stick: "right"}}}, "one analog action per name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := InputActionsFor(&tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want one containing %q", err, tc.want)
			}
		})
	}
}

const wantActionsVDF = `"In Game Actions"
{
	"actions"
	{
		"default"
		{
			"title"	"#Set_default"
			"StickPadGyro"
			{
				"move"
				{
					"title"	"#Action_move"
					"input_mode"	"joystick_move"
				}
			}
			"AnalogTrigger"
			{
			}
			"Button"
			{
				"jump"	"#Action_jump"
			}
		}
		"menu"
		{
			"title"	"#Set_menu"
			"StickPadGyro"
			{
				"move"
				{
					"title"	"#Action_move"
					"input_mode"	"joystick_move"
				}
			}
			"AnalogTrigger"
			{
			}
			"Button"
			{
				"jump"	"#Action_jump"
				"confirm"	"#Action_confirm"
			}
		}
	}
	"localization"
	{
		"english"
		{
			"Set_default"	"default"
			"Set_menu"	"menu"
			"Action_move"	"move"
			"Action_jump"	"jump"
			"Action_confirm"	"confirm"
		}
	}
}
`

func TestActionsVDFIsDeterministic(t *testing.T) {
	in := &project.Input{
		Actions:  []project.Action{{Name: "jump"}},
		Contexts: []project.InputContext{{Name: "menu", Actions: []project.Action{{Name: "confirm"}}}},
		Vectors:  []project.Vector{{Name: "move", Stick: "left"}},
	}
	m, err := InputActionsFor(in)
	if err != nil {
		t.Fatal(err)
	}
	got := m.VDF()
	if string(got) != wantActionsVDF {
		t.Fatalf("VDF =\n%s\nwant\n%s", got, wantActionsVDF)
	}
	again, _ := InputActionsFor(in)
	if !bytes.Equal(again.VDF(), got) {
		t.Fatal("VDF differs between two runs over the same input map")
	}
	if name := ActionsFileName(480); name != "game_actions_480.vdf" {
		t.Fatalf("ActionsFileName(480) = %q", name)
	}
}

// TestActionsVDFRoundTripsTheInputMap reads the written file back with a KeyValues reader and checks that it holds every set, digital action and analog action of the manifest, in order, with a title for each.
func TestActionsVDFRoundTripsTheInputMap(t *testing.T) {
	m, err := InputActionsFor(testInputMap())
	if err != nil {
		t.Fatal(err)
	}
	root, err := parseKeyValues(m.VDF())
	if err != nil {
		t.Fatal(err)
	}
	iga := root.child("In Game Actions")
	if iga == nil {
		t.Fatal(`no "In Game Actions" root`)
	}
	english := iga.child("localization").child("english")
	var sets []InputActionSet
	for _, setNode := range iga.child("actions").children {
		set := InputActionSet{Name: setNode.key}
		if title := setNode.value("title"); english.value(strings.TrimPrefix(title, "#")) != setNode.key {
			t.Fatalf("set %q title %q does not localize to its name", setNode.key, title)
		}
		for _, b := range setNode.child("Button").children {
			if english.value(strings.TrimPrefix(b.val, "#")) != b.key {
				t.Fatalf("button %q title %q does not localize to its name", b.key, b.val)
			}
			set.Buttons = append(set.Buttons, b.key)
		}
		for _, s := range setNode.child("StickPadGyro").children {
			if s.value("input_mode") != "joystick_move" {
				t.Fatalf("stick %q input_mode = %q", s.key, s.value("input_mode"))
			}
			set.Sticks = append(set.Sticks, s.key)
		}
		sets = append(sets, set)
	}
	if !reflect.DeepEqual(sets, m.Sets) {
		t.Fatalf("read back sets =\n%+v\nwant\n%+v", sets, m.Sets)
	}
}

// kvNode is one KeyValues entry: a key with a string value or with child entries.
type kvNode struct {
	key      string
	val      string
	children []*kvNode
}

func (n *kvNode) child(key string) *kvNode {
	if n == nil {
		return nil
	}
	for _, c := range n.children {
		if c.key == key {
			return c
		}
	}
	return nil
}

func (n *kvNode) value(key string) string {
	if c := n.child(key); c != nil {
		return c.val
	}
	return ""
}

// parseKeyValues reads quoted KeyValues text, the subset the actions file uses.
func parseKeyValues(data []byte) (*kvNode, error) {
	var tokens []string
	s := string(data)
	for i := 0; i < len(s); {
		switch c := s[i]; {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '{' || c == '}':
			tokens = append(tokens, string(c))
			i++
		case c == '"':
			end := strings.IndexByte(s[i+1:], '"')
			if end < 0 {
				return nil, fmt.Errorf("unterminated string at %d", i)
			}
			tokens = append(tokens, "\x00"+s[i+1:i+1+end])
			i += end + 2
		default:
			return nil, fmt.Errorf("unexpected %q at %d", c, i)
		}
	}
	root := &kvNode{}
	stack := []*kvNode{root}
	for i := 0; i < len(tokens); i++ {
		top := stack[len(stack)-1]
		switch tok := tokens[i]; {
		case tok == "}":
			if len(stack) == 1 {
				return nil, fmt.Errorf("unbalanced }")
			}
			stack = stack[:len(stack)-1]
		case tok == "{":
			return nil, fmt.Errorf("{ without a key")
		default:
			n := &kvNode{key: tok[1:]}
			top.children = append(top.children, n)
			if i+1 >= len(tokens) {
				return nil, fmt.Errorf("key %q without a value", n.key)
			}
			i++
			if tokens[i] == "{" {
				stack = append(stack, n)
			} else if tokens[i] == "}" {
				return nil, fmt.Errorf("key %q without a value", n.key)
			} else {
				n.val = tokens[i][1:]
			}
		}
	}
	if len(stack) != 1 {
		return nil, fmt.Errorf("unclosed {")
	}
	return root, nil
}
