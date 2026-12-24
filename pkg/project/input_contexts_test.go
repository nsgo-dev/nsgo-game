package project_test

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/input"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/project"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gamepad"
)

const fullContextsVectorsTriggersYAML = `version: 2
name: Contexts Demo
id: dev.nsgo.contexts
appVersion: 0.1.0
window:
  width: 640
  height: 360
input:
  actions:
    - name: shift
      bindings:
        - kind: key
          key: shift
    - name: left
      bindings:
        - kind: key
          key: a
    - name: right
      bindings:
        - kind: key
          key: d
    - name: up
      bindings:
        - kind: key
          key: w
    - name: down
      bindings:
        - kind: key
          key: s
    - name: heavyAttack
      bindings:
        - kind: mouseButton
          button: left
          trigger: {kind: chord, with: shift}
  contexts:
    - name: gameplay
      priority: 1
      actions:
        - name: dodge
          bindings:
            - kind: key
              key: space
              trigger: {kind: tap, time: 100}
        - name: charge
          bindings:
            - kind: key
              key: e
              trigger: {kind: hold, time: 100}
              modifiers:
                - kind: scale
                  scale: 0.5
        - name: dash
          bindings:
            - kind: key
              key: f
              trigger: {kind: doubleTap, time: 100, interval: 200}
        - name: repeatFire
          bindings:
            - kind: key
              key: r
              trigger: {kind: repeat, interval: 100}
    - name: menu
      priority: 10
      enabled: false
      actions:
        - name: confirm
          bindings:
            - kind: key
              key: space
  vectors:
    - name: move
      left: left
      right: right
      up: up
      down: down
      stick: left
      deadZone: 0.15
    - name: rawAim
      stick: right
      normalize: false
      modifiers:
        - kind: swizzle
        - kind: negate
`

func TestInputContextsVectorsTriggersRoundTripAndBindInput(t *testing.T) {
	f, err := project.Parse([]byte(fullContextsVectorsTriggersYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	encoded, err := project.Encode(f)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(encoded, []byte(fullContextsVectorsTriggersYAML)) {
		t.Fatalf("canonical round-trip mismatch:\ngot:\n%s\nwant:\n%s", encoded, fullContextsVectorsTriggersYAML)
	}

	// Verify Clone deep-copies contexts, triggers, modifiers and vectors.
	cl := f.Clone()
	cl.Input.Contexts[0].Actions[1].Bindings[0].Trigger.Time = 999
	cl.Input.Contexts[0].Actions[1].Bindings[0].Modifiers[0].Scale = 9
	*cl.Input.Contexts[1].Enabled = true
	*cl.Input.Vectors[1].Normalize = true
	cl.Input.Vectors[1].Modifiers[0].Kind = "scale"
	if f.Input.Contexts[0].Actions[1].Bindings[0].Trigger.Time != 100 ||
		f.Input.Contexts[0].Actions[1].Bindings[0].Modifiers[0].Scale != 0.5 ||
		*f.Input.Contexts[1].Enabled != false ||
		*f.Input.Vectors[1].Normalize != false ||
		f.Input.Vectors[1].Modifiers[0].Kind != "swizzle" {
		t.Fatal("Clone shared mutable input context/trigger/modifier/vector state with original")
	}

	// BindInput applies contexts (respecting enabled: false), triggers, modifiers, and vectors.
	a := input.NewActions()
	a.SetStepRate(60)
	f.BindInput(a)

	if got := a.Contexts(); len(got) != 1 || got[0] != "gameplay" {
		t.Fatalf("enabled Contexts() = %v, want [gameplay]", got)
	}
	if got := a.AllContexts(); len(got) != 2 || got[0] != "menu" || got[1] != "gameplay" {
		t.Fatalf("AllContexts() = %v, want [menu gameplay]", got)
	}

	// 4-action diagonal movement normalizes to unit length.
	a.OnKeyDown(core.KeyEvent{Key: "d", Code: "KeyD"})
	a.OnKeyDown(core.KeyEvent{Key: "s", Code: "KeyS"})
	a.Step()
	v := a.Vector("move")
	u := float32(math.Sqrt2 / 2)
	if !(math.Abs(float64(v.X-u)) <= 1e-5) || !(math.Abs(float64(v.Y-u)) <= 1e-5) {
		t.Fatalf("Vector(move) = %+v, want unit diagonal {%v %v}", v, u, u)
	}

	// Right stick with swizzle + negate on rawAim.
	var pad gamepad.Pad
	pad.ID = 1
	pad.Axes[gamepad.AxisRightX] = 0.8
	pad.Axes[gamepad.AxisRightY] = 0.4
	a.OnGamepads([]gamepad.Pad{pad})
	a.Step()
	aim := a.Vector("rawAim")
	if !(aim.X < 0) || !(aim.Y < 0) || !(math.Abs(float64(aim.X)) < math.Abs(float64(aim.Y))) {
		t.Fatalf("Vector(rawAim) = %+v, want swizzled & negated (|X| < |Y|, both negative)", aim)
	}

	// Hold trigger on charge fires on step 6 with scale modifier 0.5 on Axis.
	a.OnKeyDown(core.KeyEvent{Key: "e", Code: "KeyE"})
	for range 5 {
		a.Step()
		if a.Pressed("charge") {
			t.Fatal("charge fired early")
		}
	}
	a.Step() // step 6
	if !a.Pressed("charge") || a.Phase("charge") != input.PhaseTriggered {
		t.Fatalf("charge step 6: pressed=%v phase=%v", a.Pressed("charge"), a.Phase("charge"))
	}
	if got := a.Axis("charge"); !(math.Abs(got-0.5) <= 1e-6) {
		t.Fatalf("Axis(charge) with scale 0.5 = %v, want 0.5", got)
	}

	// Enabling higher-priority menu context consumes space so confirm fires instead of dodge.
	a.SetContextEnabled("menu", true)
	a.OnKeyDown(core.KeyEvent{Key: "space", Code: "Space"})
	a.Step()
	if !a.Pressed("confirm") || a.Pressed("dodge") || a.Phase("dodge") != input.PhaseNone {
		t.Fatalf("menu enabled: confirm=%v dodge=%v phase=%v", a.Pressed("confirm"), a.Pressed("dodge"), a.Phase("dodge"))
	}
}

func TestInputContextsVectorsTriggersValidationRefused(t *testing.T) {
	base := `version: 2
name: Test
id: dev.nsgo.test
appVersion: 0.1.0
window: {width: 320, height: 180}
input:
`
	cases := []struct {
		name      string
		inputYAML string
		wantField string
	}{
		{
			name: "duplicate context name",
			inputYAML: `  contexts:
    - name: play
    - name: play
`,
			wantField: "input.contexts[1].name",
		},
		{
			name: "duplicate action inside context",
			inputYAML: `  contexts:
    - name: play
      actions:
        - name: jump
        - name: jump
`,
			wantField: "input.contexts[0].actions[1].name",
		},
		{
			name: "unknown trigger kind",
			inputYAML: `  actions:
    - name: jump
      bindings:
        - kind: key
          key: space
          trigger: {kind: tripleTap}
`,
			wantField: "input.actions[0].bindings[0].trigger.kind",
		},
		{
			name: "negative trigger time",
			inputYAML: `  actions:
    - name: jump
      bindings:
        - kind: key
          key: space
          trigger: {kind: hold, time: -10}
`,
			wantField: "input.actions[0].bindings[0].trigger.time",
		},
		{
			name: "repeat missing positive interval",
			inputYAML: `  actions:
    - name: fire
      bindings:
        - kind: key
          key: space
          trigger: {kind: repeat}
`,
			wantField: "input.actions[0].bindings[0].trigger.interval",
		},
		{
			name: "hold with interval refused",
			inputYAML: `  actions:
    - name: fire
      bindings:
        - kind: key
          key: space
          trigger: {kind: hold, time: 200, interval: 100}
`,
			wantField: "input.actions[0].bindings[0].trigger.interval",
		},
		{
			name: "chord self-reference refused",
			inputYAML: `  actions:
    - name: self
      bindings:
        - kind: key
          key: q
          trigger: {kind: chord, with: self}
`,
			wantField: "input.actions[0].bindings[0].trigger.with",
		},
		{
			name: "chord undeclared action refused",
			inputYAML: `  actions:
    - name: attack
      bindings:
        - kind: key
          key: q
          trigger: {kind: chord, with: missing}
`,
			wantField: "input.actions[0].bindings[0].trigger.with",
		},
		{
			name: "chord 2-node cycle refused",
			inputYAML: `  actions:
    - name: a
      bindings:
        - kind: key
          key: a
          trigger: {kind: chord, with: b}
    - name: b
      bindings:
        - kind: key
          key: b
          trigger: {kind: chord, with: a}
`,
			wantField: "input.actions[0].bindings[0].trigger.with",
		},
		{
			name: "modifier unknown kind",
			inputYAML: `  actions:
    - name: a
      bindings:
        - kind: key
          key: a
          modifiers:
            - kind: clamp
`,
			wantField: "input.actions[0].bindings[0].modifiers[0].kind",
		},
		{
			name: "modifier negate with scale refused",
			inputYAML: `  actions:
    - name: a
      bindings:
        - kind: key
          key: a
          modifiers:
            - kind: negate
              scale: 2
`,
			wantField: "input.actions[0].bindings[0].modifiers[0]",
		},
		{
			name: "modifier negative scale refused",
			inputYAML: `  actions:
    - name: a
      bindings:
        - kind: key
          key: a
          modifiers:
            - kind: scale
              scale: -1
`,
			wantField: "input.actions[0].bindings[0].modifiers[0].scale",
		},
		{
			name: "modifier NaN scale refused",
			inputYAML: `  actions:
    - name: a
      bindings:
        - kind: key
          key: a
          modifiers:
            - kind: scale
              scale: .nan
`,
			wantField: "input.actions[0].bindings[0].modifiers[0].scale",
		},
		{
			name: "modifier Inf scale refused",
			inputYAML: `  actions:
    - name: a
      bindings:
        - kind: key
          key: a
          modifiers:
            - kind: scale
              scale: .inf
`,
			wantField: "input.actions[0].bindings[0].modifiers[0].scale",
		},
		{
			name: "vector empty sources refused",
			inputYAML: `  vectors:
    - name: move
`,
			wantField: "input.vectors[0]",
		},
		{
			name: "vector undeclared action refused",
			inputYAML: `  vectors:
    - name: move
      left: ghost
`,
			wantField: "input.vectors[0].left",
		},
		{
			name: "vector stick options without stick refused",
			inputYAML: `  actions:
    - name: left
  vectors:
    - name: move
      left: left
      deadZone: 0.2
`,
			wantField: "input.vectors[0]",
		},
		{
			name: "vector invalid stick refused",
			inputYAML: `  vectors:
    - name: move
      stick: center
`,
			wantField: "input.vectors[0].stick",
		},
		{
			name: "unknown field in context refused",
			inputYAML: `  contexts:
    - name: play
      bogus: true
`,
			wantField: "",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := project.Parse([]byte(base + tc.inputYAML))
			if err == nil {
				t.Fatalf("Parse accepted invalid input:\n%s", tc.inputYAML)
			}
			if tc.wantField != "" {
				le, ok := loaderr.As(err)
				if !ok || le.Field != tc.wantField {
					t.Fatalf("error = %v (loaderr=%+v), want field %q", err, le, tc.wantField)
				}
			} else if !strings.Contains(err.Error(), "bogus") {
				t.Fatalf("unknown field error = %v, want mention of bogus", err)
			}
		})
	}
}

func TestBindInputPreservesActionAssistAcrossTopLevelAndContext(t *testing.T) {
	raw := `version: 2
name: Assist Context
id: dev.nsgo.assistctx
appVersion: 0.1.0
window: {width: 320, height: 180}
input:
  actions:
    - name: sprint
      bindings:
        - kind: key
          key: shift
      assist: {toggle: true}
  contexts:
    - name: driving
      priority: 1
      actions:
        - name: sprint
          bindings:
            - kind: key
              key: w
`
	f, err := project.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	a := input.NewActions()
	f.BindInput(a)
	if got := a.ActionAssist("sprint"); !got.Toggle {
		t.Fatalf("ActionAssist(sprint) = %+v, want Toggle: true preserved across context action", got)
	}
}
