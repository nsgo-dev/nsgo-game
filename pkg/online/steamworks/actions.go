package steamworks

import (
	"bytes"
	"fmt"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/project"
)

// DefaultInputActionSet is the Steam Input action set that holds game.yaml's top-level input actions, the one an [InputBridge] activates while no enabled input context has an action set of its own.
const DefaultInputActionSet = "default"

// InputActionSet is one Steam Input action set: the digital actions ("Button") and the analog stick actions ("StickPadGyro" with input_mode joystick_move) a player binds while it is active.
type InputActionSet struct {
	// Name is the set's name, which ISteamInput::GetActionSetHandle takes: DefaultInputActionSet or an input context's name.
	Name string
	// Buttons are the digital actions in declaration order.
	Buttons []string
	// Sticks are the analog actions in declaration order.
	Sticks []string
}

// AnalogTarget says what an analog Steam Input action drives in an input.Actions.
type AnalogTarget uint8

const (
	// AnalogAxisX sets the axis named after the action to the stick's horizontal component.
	AnalogAxisX AnalogTarget = iota
	// AnalogAxisY sets the axis named after the action to the stick's vertical component, positive down.
	AnalogAxisY
	// AnalogVector adds both components, Y positive down, to the vector named after the action.
	AnalogVector
)

// AnalogAction is one analog Steam Input action and what it drives.
type AnalogAction struct {
	// Name is the action's name in the actions file and the name of the axis or vector it drives.
	Name string
	// Target is the axis component or vector the action drives.
	Target AnalogTarget
	// InvertX and InvertY negate the horizontal and vertical components, as game.yaml's gamepadAxes invert (on the component the axis reads) and a vector's invertX and invertY do.
	InvertX, InvertY bool
}

// InputActions is a game's Steam Input action manifest: the action sets written to the in-game actions file (game_actions_<appid>.vdf) and the analog actions an [InputBridge] reads into an input.Actions. [InputActionsFor] derives it from game.yaml's input map.
type InputActions struct {
	// Sets are the action sets, DefaultInputActionSet first and then one per input context in declaration order.
	Sets []InputActionSet
	// Analog are the analog actions every set holds, gamepad axes first and then stick vectors.
	Analog []AnalogAction
}

// InputActionsFor derives the Steam Input action manifest from game.yaml's input map in.
//
// Every action becomes a digital action. DefaultInputActionSet holds the top-level actions, and each input context becomes a set of its own holding the top-level actions and then its own, because Steam activates one set at a time while game.yaml's top-level actions stay bound under every context. Every gamepad axis and every vector with a stick becomes an analog stick action in every set, read on the axis or vector of the same name; axes over two actions, motion axes and vectors without a stick read their actions and need no analog action.
//
// It refuses a name Steam's actions file cannot hold (one with a double quote, backslash or brace), a context named DefaultInputActionSet, and a digital and an analog action of the same name, which would share their title in the actions file. Steam matches set and action names regardless of case, so names that differ only in case count as the same name.
func InputActionsFor(in *project.Input) (InputActions, error) {
	if in == nil {
		return InputActions{Sets: []InputActionSet{{Name: DefaultInputActionSet}}}, nil
	}
	var m InputActions
	// digital maps each digital action's lowercased name to its name, as Steam's KeyValues and action handles ignore case.
	digital := make(map[string]string)
	addDigital := func(name string) error {
		if err := checkSteamActionName("input action", name); err != nil {
			return err
		}
		if prev, ok := digital[strings.ToLower(name)]; ok && prev != name {
			return fmt.Errorf("steamworks: input action %q differs from input action %q only in case, which Steam Input reads as one action; rename one", name, prev)
		}
		digital[strings.ToLower(name)] = name
		return nil
	}
	base := InputActionSet{Name: DefaultInputActionSet}
	for _, a := range in.Actions {
		if err := addDigital(a.Name); err != nil {
			return InputActions{}, err
		}
		base.Buttons = append(base.Buttons, a.Name)
	}
	sets := map[string]string{strings.ToLower(DefaultInputActionSet): DefaultInputActionSet}
	m.Sets = append(m.Sets, base)
	for _, c := range in.Contexts {
		if err := checkSteamActionName("input context", c.Name); err != nil {
			return InputActions{}, err
		}
		if strings.EqualFold(c.Name, DefaultInputActionSet) {
			return InputActions{}, fmt.Errorf("steamworks: input context %q has the name of the action set that holds the top-level actions; rename the context", c.Name)
		}
		if prev, ok := sets[strings.ToLower(c.Name)]; ok {
			return InputActions{}, fmt.Errorf("steamworks: input context %q has the name of input context %q, regardless of case, and Steam Input needs one action set per name; rename one", c.Name, prev)
		}
		sets[strings.ToLower(c.Name)] = c.Name
		set := InputActionSet{Name: c.Name, Buttons: slices.Clone(base.Buttons)}
		for _, a := range c.Actions {
			if err := addDigital(a.Name); err != nil {
				return InputActions{}, err
			}
			if !slices.Contains(set.Buttons, a.Name) {
				set.Buttons = append(set.Buttons, a.Name)
			}
		}
		m.Sets = append(m.Sets, set)
	}
	analog := make(map[string]struct{})
	addAnalog := func(kind string, a AnalogAction) error {
		if err := checkSteamActionName(kind, a.Name); err != nil {
			return err
		}
		key := strings.ToLower(a.Name)
		if _, ok := digital[key]; ok {
			return fmt.Errorf("steamworks: %s %q has the name of an input action; Steam Input needs distinct names for digital and analog actions", kind, a.Name)
		}
		if _, ok := analog[key]; ok {
			return fmt.Errorf("steamworks: %s %q has the name of another gamepad axis or vector; Steam Input needs one analog action per name", kind, a.Name)
		}
		analog[key] = struct{}{}
		m.Analog = append(m.Analog, a)
		return nil
	}
	for _, ax := range in.GamepadAxes {
		a := AnalogAction{Name: ax.Name, Target: AnalogAxisX, InvertX: ax.Invert}
		if ax.Axis == "leftY" || ax.Axis == "rightY" {
			a = AnalogAction{Name: ax.Name, Target: AnalogAxisY, InvertY: ax.Invert}
		}
		if err := addAnalog("gamepad axis", a); err != nil {
			return InputActions{}, err
		}
	}
	for _, v := range in.Vectors {
		if v.Stick == "" {
			continue
		}
		if err := addAnalog("input vector", AnalogAction{Name: v.Name, Target: AnalogVector, InvertX: v.InvertX, InvertY: v.InvertY}); err != nil {
			return InputActions{}, err
		}
	}
	for i := range m.Sets {
		for _, a := range m.Analog {
			m.Sets[i].Sticks = append(m.Sets[i].Sticks, a.Name)
		}
	}
	return m, nil
}

// checkSteamActionName refuses a name the actions file cannot hold as a KeyValues key.
func checkSteamActionName(kind, name string) error {
	if i := strings.IndexAny(name, "\"\\{}"); i >= 0 {
		return fmt.Errorf("steamworks: %s %q has %q, which Steam Input's actions file cannot hold; rename it", kind, name, name[i])
	}
	return nil
}

// ActionsFileName returns the name Steam reads the in-game actions file under for appID: game_actions_<appid>.vdf.
func ActionsFileName(appID uint32) string {
	return fmt.Sprintf("game_actions_%d.vdf", appID)
}

// VDF returns m's in-game actions file, the KeyValues text Steam reads as game_actions_<appid>.vdf. Sets and actions keep their order, every title is a localization token with the name itself as its English text, and the same m always gives the same bytes.
func (m InputActions) VDF() []byte {
	var b bytes.Buffer
	w := vdfWriter{b: &b}
	w.open("In Game Actions")
	w.open("actions")
	for _, set := range m.Sets {
		w.open(set.Name)
		w.pair("title", "#Set_"+set.Name)
		w.open("StickPadGyro")
		for _, name := range set.Sticks {
			w.open(name)
			w.pair("title", "#Action_"+name)
			w.pair("input_mode", "joystick_move")
			w.close()
		}
		w.close()
		w.open("AnalogTrigger")
		w.close()
		w.open("Button")
		for _, name := range set.Buttons {
			w.pair(name, "#Action_"+name)
		}
		w.close()
		w.close()
	}
	w.close()
	w.open("localization")
	w.open("english")
	seen := make(map[string]struct{})
	for _, set := range m.Sets {
		w.pair("Set_"+set.Name, set.Name)
	}
	for _, set := range m.Sets {
		for _, name := range slices.Concat(set.Sticks, set.Buttons) {
			if _, ok := seen[name]; ok {
				continue
			}
			seen[name] = struct{}{}
			w.pair("Action_"+name, name)
		}
	}
	w.close()
	w.close()
	w.close()
	return b.Bytes()
}

// vdfWriter writes KeyValues text indented with tabs.
type vdfWriter struct {
	b     *bytes.Buffer
	depth int
}

func (w *vdfWriter) indent() {
	for range w.depth {
		w.b.WriteByte('\t')
	}
}

func (w *vdfWriter) open(key string) {
	w.indent()
	w.b.WriteString(`"` + key + `"` + "\n")
	w.indent()
	w.b.WriteString("{\n")
	w.depth++
}

func (w *vdfWriter) close() {
	w.depth--
	w.indent()
	w.b.WriteString("}\n")
}

func (w *vdfWriter) pair(key, value string) {
	w.indent()
	w.b.WriteString(`"` + key + `"` + "\t" + `"` + value + `"` + "\n")
}
