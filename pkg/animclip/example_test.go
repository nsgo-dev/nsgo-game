package animclip_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/animclip"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

func Example() {
	fmt.Println(animclip.PropertySpriteFrame)
	// Output: sprite.frame
}

func ExampleStateMachine() {
	doc, err := animclip.ParseStateMachine([]byte(`version: 1
entry: move
parameters:
  - name: speed
    type: float
  - name: flash
    type: bool
states:
  - name: move
    blend1d:
      param: speed
      mode: blend
      samples:
        - {value: 0, clip: walk}
        - {value: 1, clip: run}
layers:
  - name: hit_flash
    weight: 0.5
    mode: additive
    properties: [x]
    entry: clear
    states:
      - {name: clear, clip: zero}
      - {name: kick, clip: offset}
    transitions:
      - {from: clear, to: kick, when: flash}
`))
	if err != nil {
		panic(err)
	}
	mk := func(name string, v float32) *resource.Animation {
		return &resource.Animation{
			Version: 1, Type: "animation", Name: name, Length: 1, Loop: true,
			Tracks: []resource.Track{{
				Property: "x",
				Keys:     []resource.Key{{Time: 0, Value: v}, {Time: 1, Value: v}},
			}},
		}
	}
	clips := animclip.ClipMap{
		"walk":   mk("walk", 0),
		"run":    mk("run", 100),
		"zero":   mk("zero", 0),
		"offset": mk("offset", 10),
	}
	var x float64
	bind := func(_ string, _ animclip.Property) (func(float64), error) {
		return func(v float64) { x = v }, nil
	}
	sm, err := animclip.NewStateMachine(doc, clips, nil, bind)
	if err != nil {
		panic(err)
	}
	sm.SetFloat("speed", 0.5)
	sm.SetBool("flash", true)
	sm.Update(16 * time.Millisecond)
	fmt.Printf("state=%s layer=%s x=%.0f\n", sm.State(), sm.LayerState("hit_flash"), x)
	// Output: state=move layer=kick x=55
}

func ExampleNewStateMachineWithOptions() {
	sub, err := animclip.ParseStateMachine([]byte(`version: 1
entry: slash
states:
  - {name: slash, clip: slash}
`))
	if err != nil {
		panic(err)
	}
	root, err := animclip.ParseStateMachine([]byte(`version: 1
entry: combat
states:
  - {name: combat, states: anim/combat.states.yaml}
  - {name: idle, clip: idle}
transitions:
  - {from: combat, to: idle, switch: atEnd}
`))
	if err != nil {
		panic(err)
	}
	idleClip, _ := animclip.FromFrames("idle", []string{"i0"}, 10, true)
	slashClip, _ := animclip.FromFrames("slash", []string{"s0", "s1"}, 10, false)
	sm, err := animclip.NewStateMachineWithOptions(
		root,
		animclip.ClipMap{"idle": idleClip, "slash": slashClip},
		nil,
		animclip.NoopBinder,
		animclip.StateMachineOptions{
			States:   animclip.StatesMap{"anim/combat.states.yaml": sub},
			RootPath: "anim/root.states.yaml",
		},
	)
	if err != nil {
		panic(err)
	}
	fmt.Println(sm.ActiveStatePath())
	sm.Update(200 * time.Millisecond)
	fmt.Println(sm.ActiveStatePath())
	// Output:
	// combat/slash
	// idle
}
