package sceneformat_test

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/expr"
	"github.com/nsgo-dev/nsgo-game/pkg/flow"
	"github.com/nsgo-dev/nsgo-game/pkg/save"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

type fakeAnimatorCtrl struct {
	states   []string
	triggers []string
}

func (f *fakeAnimatorCtrl) SetState(name string) bool {
	f.states = append(f.states, name)
	return true
}

func (f *fakeAnimatorCtrl) Trigger(name string) {
	f.triggers = append(f.triggers, name)
}

func testVarsDoc(t *testing.T, src string) (*flow.VarsDoc, *flow.Vars) {
	t.Helper()
	doc, err := flow.ParseVars([]byte(src))
	if err != nil {
		t.Fatalf("ParseVars: %v", err)
	}
	v, err := flow.NewVars(doc)
	if err != nil {
		t.Fatalf("NewVars: %v", err)
	}
	return doc, v
}

type rulesSceneResolver struct {
	sceneformat.AtlasMap
	files map[string][]byte
}

func (m rulesSceneResolver) Scene(p string) (*sceneformat.SceneDoc, error) {
	data, ok := m.files[p]
	if !ok {
		return nil, os.ErrNotExist
	}
	return sceneformat.Parse(data)
}

func (m rulesSceneResolver) ReadFile(p string) ([]byte, error) {
	data, ok := m.files[p]
	if !ok {
		return nil, os.ErrNotExist
	}
	return data, nil
}

func TestSceneRulesAllBuiltinSceneHandlers(t *testing.T) {
	const mainScene = `version: 1
name: BuiltinSceneHandlers
virtualWidth: 320
virtualHeight: 180
layers:
  - name: world
    objects:
      - id: lever
        x: 10
        "y": 20
        components:
          lever: {}
      - id: target
        x: 50
        "y": 60
        alpha: 0.75
        sprite:
          atlas: ui
          frame: idle
        components:
          door:
            open: false
            speed: 1
        children:
          - id: target_badge
            x: 4
            "y": 4
            sprite:
              atlas: ui
              frame: idle
      - id: doomed
        x: 100
        "y": 40
      - id: emitter_target
        x: 10
        "y": 10
        components:
          lever: {}
connections:
  - from: lever
    event: lever.pulled
    to: target
    handler: scene.set
    args:
      property: x
      value: 120
  - from: lever
    event: lever.pulled
    to: target
    handler: scene.set
    args:
      property: flipX
      value: true
  - from: lever
    event: lever.pulled
    to: target
    handler: scene.set
    args:
      property: sprite.frame
      value: open
  - from: lever
    event: lever.pulled
    to: target
    handler: scene.set
    args:
      property: door.open
      value: true
  - from: lever
    event: lever.pulled
    to: target
    handler: scene.hide
  - from: lever
    event: lever.pulled
    to: doomed
    handler: scene.spawn
    args:
      layer: world
      offsetX: 5
      offsetY: -10
      path: prefabs/puff.scene.yaml
  - from: lever
    event: lever.pulled
    to: doomed
    handler: scene.destroy
  - from: lever
    event: lever.pulled
    to: emitter_target
    handler: scene.emit
    args:
      event: custom_done
  - from: emitter_target
    event: scene.custom_done
    to: target
    handler: scene.set
    args:
      property: z
      value: 9
  - from: lever
    event: lever.reset
    to: target
    handler: scene.show
`
	const puffPrefab = `version: 1
name: Puff
layers:
  - name: fx
    objects:
      - id: puff_body
        x: 0
        "y": 0
`

	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "lever",
		Events: []sceneformat.Event{
			{Name: "pulled"},
			{Name: "reset"},
		},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "open", Kind: sceneformat.FieldBool},
			{Name: "speed", Kind: sceneformat.FieldFloat, Default: 1.0},
		},
	})

	atlas := &sprite.Atlas{
		Image: core.ImageSource{URI: "ui.png"},
		Frames: map[string]sprite.Frame{
			"idle": {Name: "idle", X: 0, Y: 0, Width: 16, Height: 16},
			"open": {Name: "open", X: 16, Y: 0, Width: 16, Height: 16},
		},
	}
	res := rulesSceneResolver{
		AtlasMap: sceneformat.AtlasMap{"ui": atlas},
		files:    map[string][]byte{"prefabs/puff.scene.yaml": []byte(puffPrefab)},
	}

	doc, err := sceneformat.ParseWith([]byte(mainScene), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sig, err := sceneformat.Connect(built.Doc, reg, built)
	if err != nil {
		t.Fatalf("Connect: %v", err)
	}
	built.Signals = sig

	if err := sig.Emit("lever", "pulled", nil); err != nil {
		t.Fatalf("Emit pulled: %v", err)
	}

	target := built.Object("target")
	badge := built.Object("target_badge")
	if target.Doc.X != 120 || !target.Doc.FlipX || target.Doc.Z != 9 {
		t.Fatalf("target doc = x:%v flipX:%v z:%d, want x:120 flipX:true z:9", target.Doc.X, target.Doc.FlipX, target.Doc.Z)
	}
	if target.Doc.Sprite.Frame != "open" || target.Sprite.Frame.Name != "open" {
		t.Fatalf("target sprite frame = %q / %q, want open", target.Doc.Sprite.Frame, target.Sprite.Frame.Name)
	}
	if openVal := target.Doc.Components["door"].(map[string]any)["open"]; openVal != true {
		t.Fatalf("door.open = %#v, want true", openVal)
	}
	// Hidden suppresses rendering on target and its child while preserving Doc.Alpha (0.75).
	if !target.Hidden || !sig.IsHidden("target") || target.WorldAlpha != 0 || target.Sprite.Alpha != 0 || badge.WorldAlpha != 0 {
		t.Fatalf("hidden state = hidden:%v worldAlpha:%v spriteAlpha:%v childAlpha:%v", target.Hidden, target.WorldAlpha, target.Sprite.Alpha, badge.WorldAlpha)
	}
	if target.Doc.EffectiveAlpha() != 0.75 {
		t.Fatalf("Doc.Alpha mutated by hide: %v, want 0.75", target.Doc.EffectiveAlpha())
	}
	// doomed was destroyed, and puff was spawned at (100+5, 40-10) = (105, 30).
	if built.Object("doomed") != nil {
		t.Fatal("doomed still exists after scene.destroy")
	}
	spawned := built.Object("puff#1")
	if spawned == nil || spawned.Doc.X != 105 || spawned.Doc.Y != 30 {
		t.Fatalf("spawned puff#1 = %+v, want at (105, 30)", spawned)
	}

	// scene.show restores visibility and exact original alpha (0.75) to target and child.
	if err := sig.Emit("lever", "reset", nil); err != nil {
		t.Fatalf("Emit reset: %v", err)
	}
	if target.Hidden || sig.IsHidden("target") || target.WorldAlpha != 0.75 || target.Sprite.Alpha != 0.75 || badge.WorldAlpha != 0.75 {
		t.Fatalf("after show = hidden:%v worldAlpha:%v spriteAlpha:%v childAlpha:%v", target.Hidden, target.WorldAlpha, target.Sprite.Alpha, badge.WorldAlpha)
	}
}

func TestSceneRulesAllBuiltinGameHandlersAndAnimator(t *testing.T) {
	const varsYAML = `version: 1
vars:
  - name: score
    kind: int
    default: 5
    min: 0
  - name: rank
    kind: string
    default: bronze
  - name: key_held
    kind: bool
    default: false
`
	const sceneYAML = `version: 1
name: GameHandlers
layers:
  - name: world
    objects:
      - id: door
        components:
          trigger2d:
            height: 16
            shape: box
            version: 1
            width: 16
          animator:
            states: anim/door.states.yaml
connections:
  - from: door
    event: trigger2d.enter
    to: game
    handler: vars.add
    args:
      name: score
      value: 10
  - from: door
    event: trigger2d.enter
    to: game
    handler: vars.set
    args:
      name: score
      value: "score * 2"
  - from: door
    event: trigger2d.enter
    to: game
    handler: vars.set
    args:
      name: rank
      value: gold
  - from: door
    event: trigger2d.enter
    to: game
    handler: sound.play
    args:
      path: sfx/door.wav
  - from: door
    event: trigger2d.enter
    to: game
    handler: save.slot
    args:
      name: slot1
  - from: door
    event: trigger2d.enter
    to: door
    handler: animator.setState
    args:
      state: open
    when: has_item("key")
  - from: door
    event: trigger2d.enter
    to: door
    handler: animator.trigger
    args:
      name: unlock
    when: has_item("key")
  - from: door
    event: trigger2d.enter
    to: game
    handler: scene.change
    args:
      path: scenes/next.scene.yaml
      transition: wipe_left
    when: score >= 30 && has_item("key")
`
	varsDoc, vars := testVarsDoc(t, varsYAML)
	reg := sceneformat.PhysicsComponentRegistry()
	if err := sceneformat.RegisterAnimatorComponent(reg); err != nil {
		t.Fatalf("RegisterAnimatorComponent: %v", err)
	}

	hasKey := false
	funcs := map[string]expr.Func{
		"has_item": {
			Params: []expr.Kind{expr.KindString},
			Result: expr.KindBool,
			Call: func(args []expr.Value) (expr.Value, error) {
				item, _ := args[0].AsString()
				return expr.Bool(item == "key" && hasKey), nil
			},
		},
	}

	doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{
		Components: reg,
		Vars:       varsDoc,
		Funcs:      funcs,
	})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	store := save.NewFileStore(t.TempDir())
	var played []string
	var switchedTo []string
	var mgr *scene.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.Push(&scene.Controller{})
		return core.View{}
	})

	sig, err := sceneformat.ConnectWith(doc, reg, nil, sceneformat.ConnectOptions{
		Vars:  vars,
		Funcs: funcs,
		Game: sceneformat.GameActions{
			PlaySound: func(p string) error {
				played = append(played, p)
				return nil
			},
			ChangeScene: sceneformat.SceneManagerChanger(mgr, func(p string) (*scene.Controller, error) {
				switchedTo = append(switchedTo, p)
				return &scene.Controller{}, nil
			}, 250*time.Millisecond),
			SaveSlot: sceneformat.SaveVarsSlot(store, vars),
		},
	})
	if err != nil {
		t.Fatalf("ConnectWith: %v", err)
	}
	anim := &fakeAnimatorCtrl{}
	if err := sig.BindAnimator("door", anim); err != nil {
		t.Fatalf("BindAnimator: %v", err)
	}

	// First fire: hasKey == false -> vars.add (+10 -> 15), vars.set (*2 -> 30), rank=gold, sound.play, save.slot run;
	// animator & scene.change skipped because has_item("key") is false.
	var emitErr error
	app.Post(func() { emitErr = sig.Emit("door", "trigger2d.enter", nil) })
	app.Settle()
	if emitErr != nil {
		t.Fatalf("first Emit: %v", emitErr)
	}
	if sc, _ := vars.Int("score"); sc != 30 {
		t.Fatalf("score = %d, want 30", sc)
	}
	if rk, _ := vars.String("rank"); rk != "gold" {
		t.Fatalf("rank = %q, want gold", rk)
	}
	if !reflect.DeepEqual(played, []string{"sfx/door.wav"}) {
		t.Fatalf("played = %v, want [sfx/door.wav]", played)
	}
	if len(anim.states) != 0 || len(anim.triggers) != 0 || len(switchedTo) != 0 {
		t.Fatalf("when=false did not gate handlers: states=%v triggers=%v switched=%v", anim.states, anim.triggers, switchedTo)
	}
	// Verify SaveVarsSlot persisted snapshot into slot1.
	var snap flow.VarsSnapshot
	if err := store.Load("slot1", &snap); err != nil {
		t.Fatalf("store.Load(slot1): %v", err)
	}
	restored, err := flow.NewVars(varsDoc)
	if err != nil {
		t.Fatal(err)
	}
	if err := restored.Restore(snap); err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if sc, _ := restored.Int("score"); sc != 30 {
		t.Fatalf("restored score = %d, want 30", sc)
	}

	// Second fire: hasKey == true -> animator.setState, animator.trigger, and scene.change all fire.
	hasKey = true
	app.Post(func() { emitErr = sig.Emit("door", "trigger2d.enter", nil) })
	app.Settle()
	if emitErr != nil {
		t.Fatalf("second Emit: %v", emitErr)
	}
	if !reflect.DeepEqual(anim.states, []string{"open"}) || !reflect.DeepEqual(anim.triggers, []string{"unlock"}) {
		t.Fatalf("animator states=%v triggers=%v, want [open] [unlock]", anim.states, anim.triggers)
	}
	if !reflect.DeepEqual(switchedTo, []string{"scenes/next.scene.yaml"}) {
		t.Fatalf("switchedTo = %v, want [scenes/next.scene.yaml]", switchedTo)
	}
	transitioning := false
	app.Post(func() { transitioning = mgr.Transitioning() })
	app.Settle()
	if !transitioning {
		t.Fatal("expected scene.Manager to be running wipe_left transition")
	}

	// Check every named transition supported by SceneTransition.
	for _, name := range []string{"", "none", "fade", "crossfade", "fade_black", "fade_white", "wipe_left", "wipe_right", "wipe_up", "wipe_down"} {
		tr, err := sceneformat.SceneTransition(name, 200*time.Millisecond)
		if err != nil {
			t.Errorf("SceneTransition(%q): %v", name, err)
		}
		if (name == "" || name == "none") != (tr == nil) {
			t.Errorf("SceneTransition(%q) = %v, unexpected nilness", name, tr)
		}
	}
	if _, err := sceneformat.SceneTransition("warp", 0); err == nil {
		t.Fatal("SceneTransition accepted unknown transition")
	}
}

func TestSceneRulesExpressionArgsAndDeterministicOrder(t *testing.T) {
	const varsYAML = `version: 1
vars:
  - name: score
    kind: int
    default: 10
  - name: multiplier
    kind: int
    default: 3
  - name: log_step
    kind: int
    default: 0
`
	const sceneYAML = `version: 1
name: OrderAndExprArgs
layers:
  - name: world
    objects:
      - id: btn
        components:
          btn: {}
      - id: mover
        x: 0
        "y": 0
        components:
          mover: {}
connections:
  - from: btn
    event: pressed
    to: game
    handler: vars.add
    args:
      name: score
      value: "multiplier * 5"
  - from: btn
    event: pressed
    to: mover
    handler: scene.set
    args:
      property: x
      value: "score * 2"
  - from: btn
    event: pressed
    to: mover
    handler: boost
    args:
      amount: "score + 1"
  - from: btn
    event: pressed
    to: game
    handler: vars.set
    args:
      name: log_step
      value: "score"
    when: score >= 25
`
	varsDoc, vars := testVarsDoc(t, varsYAML)
	var order []string
	var boosted float64
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "btn",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "mover",
		Handlers: []sceneformat.Handler{{
			Name:   "boost",
			Params: []sceneformat.Field{{Name: "amount", Kind: sceneformat.FieldFloat}},
			Func: func(c sceneformat.Call) {
				boosted = c.Args["amount"].(float64)
				order = append(order, "boost")
			},
		}},
	})
	vars.OnChange("", func(ch flow.VarChange) {
		order = append(order, "var:"+ch.Name)
	})

	doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{Components: reg, Vars: varsDoc})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	sig, err := sceneformat.ConnectWith(doc, reg, nil, sceneformat.ConnectOptions{Vars: vars})
	if err != nil {
		t.Fatalf("ConnectWith: %v", err)
	}

	if err := sig.Emit("btn", "pressed", nil); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	// Deterministic sequence:
	// 1. vars.add score += 3*5 -> score becomes 25 ("var:score")
	// 2. scene.set mover.x = 25*2 -> 50
	// 3. mover.boost(amount: 25+1) -> 26 ("boost")
	// 4. vars.set log_step = 25 (when score >= 25 is true!) -> ("var:log_step")
	if sc, _ := vars.Int("score"); sc != 25 {
		t.Fatalf("score = %d, want 25", sc)
	}
	if doc.Layers[0].Objects[1].X != 50 {
		t.Fatalf("mover.X = %v, want 50", doc.Layers[0].Objects[1].X)
	}
	if boosted != 26 {
		t.Fatalf("boosted = %v, want 26", boosted)
	}
	if ls, _ := vars.Int("log_step"); ls != 25 {
		t.Fatalf("log_step = %d, want 25", ls)
	}
	wantOrder := []string{"var:score", "boost", "var:log_step"}
	if !reflect.DeepEqual(order, wantOrder) {
		t.Fatalf("order = %v, want %v", order, wantOrder)
	}
}

func TestSceneRulesRefusesUnknownNamesAndBadTypesAtLoad(t *testing.T) {
	const varsYAML = `version: 1
vars:
  - name: score
    kind: int
    default: 0
  - name: has_key
    kind: bool
    default: false
  - name: title
    kind: string
    default: start
`
	varsDoc, _ := testVarsDoc(t, varsYAML)
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "btn",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "open", Kind: sceneformat.FieldBool},
		},
		Handlers: []sceneformat.Handler{{
			Name:   "slide",
			Params: []sceneformat.Field{{Name: "speed", Kind: sceneformat.FieldFloat}},
			Func:   func(sceneformat.Call) {},
		}},
	})

	head := `version: 1
name: RefusalCases
layers:
  - name: world
    objects:
      - id: btn
        components:
          btn: {}
      - id: door
        components:
          door:
            open: false
connections:
`
	cases := []struct {
		name string
		conn string
		want string
	}{
		{"unknown game handler", `  - {from: btn, event: pressed, to: game, handler: vars.typo, args: {name: score, value: 1}}`, `built-in target "game" declares no handler "vars.typo"`},
		{"unknown scene handler", `  - {from: btn, event: pressed, to: door, handler: scene.teleport}`, `built-in "scene" handler set declares no handler "teleport"`},
		{"unknown target object", `  - {from: btn, event: pressed, to: ghost, handler: scene.destroy}`, `to "ghost" names no object`},
		{"unknown object property", `  - {from: btn, event: pressed, to: door, handler: scene.set, args: {property: bogus, value: 1}}`, `unknown object property "bogus"`},
		{"unknown component on set", `  - {from: btn, event: pressed, to: door, handler: scene.set, args: {property: missing.x, value: 1}}`, `object "door" has no component "missing"`},
		{"unknown component field on set", `  - {from: btn, event: pressed, to: door, handler: scene.set, args: {property: door.bogus, value: true}}`, `component type "door" has no field "bogus"`},
		{"wrong type on set", `  - {from: btn, event: pressed, to: door, handler: scene.set, args: {property: flipX, value: 42}}`, `want bool`},
		{"unknown layer on spawn", `  - {from: btn, event: pressed, to: door, handler: scene.spawn, args: {path: p.scene.yaml, layer: missing}}`, `scene has no layer "missing"`},
		{"unknown variable in vars.set", `  - {from: btn, event: pressed, to: game, handler: vars.set, args: {name: scroe, value: 1}}`, `unknown variable "scroe"`},
		{"unknown variable in vars.add", `  - {from: btn, event: pressed, to: game, handler: vars.add, args: {name: scroe, value: 1}}`, `unknown variable "scroe"`},
		{"vars.add on bool variable", `  - {from: btn, event: pressed, to: game, handler: vars.add, args: {name: has_key, value: 1}}`, `vars.add requires an int or float variable`},
		{"unknown variable in when", `  - {from: btn, event: pressed, to: door, handler: scene.hide, when: "scroe >= 10"}`, `unknown variable`},
		{"non-bool when", `  - {from: btn, event: pressed, to: door, handler: scene.hide, when: "score"}`, `want bool`},
		{"typo in expression arg", `  - {from: btn, event: pressed, to: game, handler: vars.add, args: {name: score, value: "scroe * 2"}}`, `unknown variable`},
		{"wrong kind expression arg", `  - {from: btn, event: pressed, to: door, handler: slide, args: {speed: "has_key"}}`, `want float`},
		{"unknown scene.change transition", `  - {from: btn, event: pressed, to: game, handler: scene.change, args: {path: scenes/win.scene.yaml, transition: warp}}`, `must be one of`},
		{"malformed when syntax", `  - {from: btn, event: pressed, to: door, handler: scene.hide, when: "score =="}`, `when`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := sceneformat.ParseWith([]byte(head+tc.conn+"\n"), sceneformat.ParseOptions{
				File:       "scenes/bad.scene.yaml",
				Components: reg,
				Vars:       varsDoc,
			})
			if err == nil {
				t.Fatalf("ParseWith succeeded, want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWith error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}
}

func TestSceneRulesPrefabInstancingPreservesGameTarget(t *testing.T) {
	const coinPrefab = `version: 1
name: CoinPrefab
layers:
  - name: world
    objects:
      - id: coin
        components:
          trigger2d:
            height: 16
            shape: box
            version: 1
            width: 16
connections:
  - from: coin
    event: trigger2d.enter
    to: game
    handler: vars.add
    args:
      name: score
      value: 10
  - from: coin
    event: trigger2d.enter
    to: coin
    handler: scene.destroy
`
	const levelYAML = `version: 2
name: LevelWithPrefabCoins
layers:
  - name: world
    objects:
      - id: coin_a
        scene: prefabs/coin.scene.yaml
        x: 20
        "y": 20
`
	varsDoc, vars := testVarsDoc(t, "version: 1\nvars:\n  - {name: score, kind: int, default: 0}\n")
	reg := sceneformat.PhysicsComponentRegistry()
	res := rulesSceneResolver{files: map[string][]byte{"prefabs/coin.scene.yaml": []byte(coinPrefab)}}

	doc, err := sceneformat.Parse([]byte(levelYAML))
	if err != nil {
		t.Fatalf("Parse level: %v", err)
	}
	built, err := sceneformat.Build(doc, res)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Doc.Connections) != 2 || built.Doc.Connections[0].From != "coin_a/coin" || built.Doc.Connections[0].To != "game" {
		t.Fatalf("resolved connections = %+v, want coin_a/coin -> game", built.Doc.Connections)
	}
	sig, err := sceneformat.ConnectWith(built.Doc, reg, built, sceneformat.ConnectOptions{Vars: vars, VarsDoc: varsDoc})
	if err != nil {
		t.Fatalf("ConnectWith: %v", err)
	}
	built.Signals = sig

	// Also instantiate a second coin at runtime via BuiltScene.Instantiate.
	coinDoc, err := sceneformat.Parse([]byte(coinPrefab))
	if err != nil {
		t.Fatal(err)
	}
	inst, err := built.Instantiate(coinDoc, res, sceneformat.InstanceOptions{
		Layer:      "world",
		Prefix:     "coin_b",
		X:          60,
		Y:          20,
		Signals:    sig,
		Components: reg,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}
	if err := sig.Emit("coin_a/coin", "trigger2d.enter", nil); err != nil {
		t.Fatalf("Emit coin_a/coin: %v", err)
	}
	if err := sig.Emit(inst.Prefix+"/coin", "trigger2d.enter", nil); err != nil {
		t.Fatalf("Emit coin_b/coin: %v", err)
	}
	if sc, _ := vars.Int("score"); sc != 20 {
		t.Fatalf("score = %d, want 20", sc)
	}
	if built.Object("coin_a/coin") != nil || built.Object("coin_b/coin") != nil {
		t.Fatal("coins were not destroyed after trigger2d.enter")
	}
}

// TestCollectTheCoinsExampleNoGameGo runs the complete collect-the-coins example scene under
// testdata/collect_coins using only built-in sceneformat physics/behavior components and scene rules
// (zero game-specific component types or Go handlers).
func TestCollectTheCoinsExampleNoGameGo(t *testing.T) {
	root := filepath.Join("testdata", "collect_coins")
	read := func(rel string) []byte {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatalf("read %s: %v", rel, err)
		}
		return b
	}

	// Verify deterministic lossless YAML round-trip for every scene file in the example.
	for _, rel := range []string{"scenes/level.scene.yaml", "scenes/win.scene.yaml", "prefabs/spark.scene.yaml"} {
		raw := read(rel)
		parsed, err := sceneformat.Parse(raw)
		if err != nil {
			t.Fatalf("Parse %s: %v", rel, err)
		}
		encoded, err := sceneformat.Encode(parsed)
		if err != nil {
			t.Fatalf("Encode %s: %v", rel, err)
		}
		if !bytes.Equal(encoded, raw) {
			t.Fatalf("%s round-trip mismatch:\n%s\n--- want ---\n%s", rel, encoded, raw)
		}
	}

	varsDoc, vars := testVarsDoc(t, string(read("vars.yaml")))

	// Register ONLY built-in physics and behavior components — zero game-specific Go!
	reg := sceneformat.PhysicsComponentRegistry()
	if err := sceneformat.RegisterBehaviorComponents(reg); err != nil {
		t.Fatalf("RegisterBehaviorComponents: %v", err)
	}

	levelDoc, err := sceneformat.ParseWith(read("scenes/level.scene.yaml"), sceneformat.ParseOptions{
		File:       "scenes/level.scene.yaml",
		Components: reg,
		Vars:       varsDoc,
	})
	if err != nil {
		t.Fatalf("ParseWith level: %v", err)
	}

	assets := sceneformat.FSAssets{FS: os.DirFS(root)}
	built, err := sceneformat.Build(levelDoc, assets)
	if err != nil {
		t.Fatalf("Build level: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, assets)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}

	store := save.NewFileStore(t.TempDir())
	var sounds []string
	var loadedScenes []string

	var mgr *scene.Manager
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		mgr = scene.NewManager(cx)
		mgr.Push(&scene.Controller{})
		return core.View{}
	})

	sig, err := sceneformat.ConnectWith(built.Doc, reg, built, sceneformat.ConnectOptions{
		Vars: vars,
		Game: sceneformat.GameActions{
			PlaySound: func(p string) error {
				sounds = append(sounds, p)
				return nil
			},
			ChangeScene: sceneformat.SceneManagerChanger(mgr, func(p string) (*scene.Controller, error) {
				data, err := assets.ReadFile(p)
				if err != nil {
					return nil, err
				}
				nextDoc, err := sceneformat.Parse(data)
				if err != nil {
					return nil, err
				}
				if _, err := sceneformat.Build(nextDoc, assets); err != nil {
					return nil, err
				}
				loadedScenes = append(loadedScenes, p)
				return &scene.Controller{}, nil
			}, 300*time.Millisecond),
			SaveSlot: sceneformat.SaveVarsSlot(store, vars),
		},
	})
	if err != nil {
		t.Fatalf("ConnectWith: %v", err)
	}
	built.Signals = sig
	ps.Signals = sig

	// Step fixed 60Hz ticks for 2 seconds while the kinematic player crosses coin_1, coin_2, and coin_3.
	dt := time.Second / 60
	var stepErr error
	app.Post(func() {
		for range 120 {
			ps.Step(dt)
			built.Step(dt)
			if err := sig.Update(dt); err != nil {
				stepErr = err
				return
			}
			if err := sig.Flush(); err != nil {
				stepErr = err
				return
			}
		}
	})
	app.Settle()
	if stepErr != nil {
		t.Fatalf("step loop: %v", stepErr)
	}

	// Coin 1 gave 10 (bonus_active was false), then enabled bonus_active; coins 2 and 3 gave 20 each => 50 total!
	if sc, _ := vars.Int("score"); sc != 50 {
		t.Fatalf("final score = %d, want 50", sc)
	}
	if left, _ := vars.Int("coins_left"); left != 0 {
		t.Fatalf("coins_left = %d, want 0", left)
	}
	if bonus, _ := vars.Bool("bonus_active"); !bonus {
		t.Fatal("bonus_active = false, want true")
	}
	for _, id := range []string{"coin_1", "coin_2", "coin_3"} {
		if built.Object(id) != nil {
			t.Errorf("%s was not destroyed after collection", id)
		}
	}
	if !built.Object("gate").Hidden {
		t.Fatal("gate was not hidden after collecting all coins")
	}
	wantSounds := []string{"sfx/coin.wav", "sfx/coin.wav", "sfx/coin.wav", "sfx/win.wav"}
	if !reflect.DeepEqual(sounds, wantSounds) {
		t.Fatalf("sounds = %v, want %v", sounds, wantSounds)
	}
	if !reflect.DeepEqual(loadedScenes, []string{"scenes/win.scene.yaml"}) {
		t.Fatalf("loadedScenes = %v, want [scenes/win.scene.yaml]", loadedScenes)
	}
	transitioning := false
	app.Post(func() { transitioning = mgr.Transitioning() })
	app.Settle()
	if !transitioning {
		t.Fatal("expected scene.Manager to transition to scenes/win.scene.yaml")
	}
	// Checkpoint autosave was written when coins_left reached 1 (score == 30).
	var snap flow.VarsSnapshot
	if err := store.Load("autosave", &snap); err != nil {
		t.Fatalf("store.Load(autosave): %v", err)
	}
	checkVars, _ := flow.NewVars(varsDoc)
	if err := checkVars.Restore(snap); err != nil {
		t.Fatalf("Restore autosave: %v", err)
	}
	if sc, _ := checkVars.Int("score"); sc != 30 {
		t.Fatalf("autosave score = %d, want 30", sc)
	}
}

func TestSceneRulesRuntimeErrorsReportedByEmit(t *testing.T) {
	const sceneYAML = `version: 1
name: RuntimeErrors
layers:
  - name: world
    objects:
      - id: btn
        components:
          btn: {}
connections:
  - from: btn
    event: pressed
    to: game
    handler: sound.play
    args:
      path: sfx/ping.wav
`
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{Name: "btn", Events: []sceneformat.Event{{Name: "pressed"}}})
	doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}
	sig, err := sceneformat.Connect(doc, reg, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Calling sound.play without PlaySound configured returns a clear error.
	if err := sig.Emit("btn", "pressed", nil); err == nil || !strings.Contains(err.Error(), "no PlaySound callback") {
		t.Fatalf("Emit without PlaySound = %v, want missing callback error", err)
	}
	// Returning an error from PlaySound propagates cleanly from Emit.
	wantErr := errors.New("audio device unavailable")
	sig.SetGameActions(sceneformat.GameActions{
		PlaySound: func(string) error { return wantErr },
	})
	if err := sig.Emit("btn", "pressed", nil); !errors.Is(err, wantErr) {
		t.Fatalf("Emit with failing PlaySound = %v, want %v", err, wantErr)
	}
}

func TestSceneRulesEmitRecursionGuardAndOnceWithWhenFalse(t *testing.T) {
	const varsYAML = `version: 1
vars:
  - name: ready
    kind: bool
    default: false
  - name: hits
    kind: int
    default: 0
`
	const sceneYAML = `version: 1
name: RecursionAndOnce
layers:
  - name: world
    objects:
      - id: a
        components:
          btn: {}
      - id: b
connections:
  - from: a
    event: pressed
    to: game
    handler: vars.add
    args:
      name: hits
      value: 1
    once: true
    when: ready
  - from: a
    event: scene.ping
    to: b
    handler: scene.emit
    args:
      event: pong
  - from: b
    event: scene.pong
    to: a
    handler: scene.emit
    args:
      event: ping
`
	varsDoc, vars := testVarsDoc(t, varsYAML)
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{Name: "btn", Events: []sceneformat.Event{{Name: "pressed"}}})

	doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{Components: reg, Vars: varsDoc})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	sig, err := sceneformat.ConnectWith(doc, reg, nil, sceneformat.ConnectOptions{Vars: vars})
	if err != nil {
		t.Fatalf("ConnectWith: %v", err)
	}

	// 1. once: true with when == false MUST NOT consume once.
	if err := sig.Emit("a", "pressed", nil); err != nil {
		t.Fatalf("Emit 1 (when=false): %v", err)
	}
	if h, _ := vars.Int("hits"); h != 0 {
		t.Fatalf("hits after when=false = %d, want 0", h)
	}
	// Flip ready=true -> fires once!
	if err := vars.SetBool("ready", true); err != nil {
		t.Fatal(err)
	}
	if err := sig.Emit("a", "pressed", nil); err != nil {
		t.Fatalf("Emit 2 (when=true): %v", err)
	}
	if h, _ := vars.Int("hits"); h != 1 {
		t.Fatalf("hits after when=true = %d, want 1", h)
	}
	// Third emit -> once already consumed, stays 1.
	if err := sig.Emit("a", "pressed", nil); err != nil {
		t.Fatalf("Emit 3 (spent): %v", err)
	}
	if h, _ := vars.Int("hits"); h != 1 {
		t.Fatalf("hits after spent once = %d, want 1", h)
	}

	// 2. Mutual scene.emit loop A -> B -> A is stopped cleanly at MaxEmitDepth (no stack overflow).
	err = sig.Emit("a", "scene.ping", nil)
	if err == nil || !strings.Contains(err.Error(), "nest deeper than") {
		t.Fatalf("mutual scene.emit error = %v, want MaxEmitDepth error", err)
	}
}

func TestSceneRulesDestroyDeferredDuringActiveDispatch(t *testing.T) {
	const varsYAML = `version: 1
vars:
  - name: score
    kind: int
    default: 0
`
	const sceneYAML = `version: 1
name: DeferredDestroy
layers:
  - name: world
    objects:
      - id: coin
        x: 10
        "y": 20
        components:
          spy: {}
          trigger2d:
            height: 16
            shape: box
            version: 1
            width: 16
        children:
          - id: coin_glow
            x: 2
            "y": 2
            components:
              spy: {}
      - id: other
        x: 0
        "y": 0
connections:
  - from: coin
    event: trigger2d.enter
    to: coin
    handler: scene.destroy
  - from: coin
    event: trigger2d.enter
    to: coin
    handler: spy.hit
  - from: coin
    event: trigger2d.enter
    to: coin_glow
    handler: spy.hit
  - from: coin
    event: trigger2d.enter
    to: game
    handler: vars.add
    args:
      name: score
      value: 10
  - from: coin
    event: trigger2d.enter
    to: other
    handler: scene.set
    args:
      property: x
      value: 42
`
	varsDoc, vars := testVarsDoc(t, varsYAML)
	var spyHits []string
	reg := sceneformat.PhysicsComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "spy",
		Handlers: []sceneformat.Handler{{
			Name: "hit",
			Func: func(c sceneformat.Call) {
				spyHits = append(spyHits, c.Target.ID)
			},
		}},
	})

	doc, err := sceneformat.ParseWith([]byte(sceneYAML), sceneformat.ParseOptions{Components: reg, Vars: varsDoc})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	// Deliberately omit `built.Signals = sig` to also verify cleanup when only passed as Connect context.
	sig, err := sceneformat.ConnectWith(built.Doc, reg, built, sceneformat.ConnectOptions{Vars: vars})
	if err != nil {
		t.Fatalf("ConnectWith: %v", err)
	}

	if err := sig.Emit("coin", "trigger2d.enter", nil); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	// Connections targeting the destroyed coin and its child were skipped.
	if len(spyHits) != 0 {
		t.Fatalf("handlers ran on destroyed targets: %v, want none", spyHits)
	}
	// Remaining connections of the firing event to game and other live objects still ran!
	if sc, _ := vars.Int("score"); sc != 10 {
		t.Fatalf("score = %d, want 10", sc)
	}
	if built.Object("other").Doc.X != 42 {
		t.Fatalf("other.X = %v, want 42", built.Object("other").Doc.X)
	}
	// After Emit unwinds, coin and its child are torn down in BuiltScene and unwired in Signals.
	if built.Object("coin") != nil || built.Object("coin_glow") != nil {
		t.Fatal("coin or coin_glow still live in BuiltScene after Emit")
	}
	if err := sig.Emit("coin", "trigger2d.enter", nil); err == nil {
		t.Fatal("expected error emitting from destroyed coin after Emit")
	}
}

func TestSceneRulesPathConfinementSlotValidationAndNumericEdgeCases(t *testing.T) {
	const varsYAML = `version: 1
vars:
  - name: score
    kind: int
    default: 10
  - name: bonus
    kind: int
    default: 7
  - name: divisor
    kind: int
    default: 0
  - name: target_x
    kind: float
    default: 55
  - name: huge
    kind: float
    default: 1
`
	varsDoc, vars := testVarsDoc(t, varsYAML)
	if err := vars.SetFloat("huge", 1e308); err != nil {
		t.Fatal(err)
	}
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{Name: "btn", Events: []sceneformat.Event{{Name: "pressed"}}})

	head := `version: 1
name: SecurityAndEdges
layers:
  - name: world
    objects:
      - id: btn
        components:
          btn: {}
      - id: mover
        x: 0
        "y": 0
connections:
`
	badPaths := []struct {
		name string
		conn string
	}{
		{"spawn parent traversal", `  - {from: btn, event: pressed, to: mover, handler: scene.spawn, args: {path: "../evil.scene.yaml"}}`},
		{"spawn inner dotdot", `  - {from: btn, event: pressed, to: mover, handler: scene.spawn, args: {path: "prefabs/../evil.scene.yaml"}}`},
		{"spawn leading dot", `  - {from: btn, event: pressed, to: mover, handler: scene.spawn, args: {path: "./prefabs/a.scene.yaml"}}`},
		{"spawn backslash", `  - {from: btn, event: pressed, to: mover, handler: scene.spawn, args: {path: "prefabs\\a.scene.yaml"}}`},
		{"spawn windows drive", `  - {from: btn, event: pressed, to: mover, handler: scene.spawn, args: {path: "C:prefabs/a.scene.yaml"}}`},
		{"scene.change inner dotdot", `  - {from: btn, event: pressed, to: game, handler: scene.change, args: {path: "scenes/../secret.scene.yaml"}}`},
		{"sound.play traversal", `  - {from: btn, event: pressed, to: game, handler: sound.play, args: {path: "../../etc/passwd"}}`},
		{"sound.play absolute", `  - {from: btn, event: pressed, to: game, handler: sound.play, args: {path: "/etc/passwd"}}`},
		{"sound.play backslash", `  - {from: btn, event: pressed, to: game, handler: sound.play, args: {path: "sfx\\coin.wav"}}`},
		{"save.slot traversal", `  - {from: btn, event: pressed, to: game, handler: save.slot, args: {name: "../escape"}}`},
		{"save.slot slash", `  - {from: btn, event: pressed, to: game, handler: save.slot, args: {name: "a/b"}}`},
		{"save.slot reserved settings", `  - {from: btn, event: pressed, to: game, handler: save.slot, args: {name: "settings"}}`},
		{"save.slot windows reserved", `  - {from: btn, event: pressed, to: game, handler: save.slot, args: {name: "CON"}}`},
	}
	for _, tc := range badPaths {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := sceneformat.Parse([]byte(head + tc.conn + "\n")); err == nil {
				t.Fatalf("Parse accepted unsafe path/slot: %s", tc.conn)
			}
		})
	}

	// Bare variable identifiers in vars.add and scene.set survive Parse, Build, ParseWith, and ConnectWith.
	bareVarsYAML := head + `  - {from: btn, event: pressed, to: game, handler: vars.add, args: {name: score, value: "bonus"}}
  - {from: btn, event: pressed, to: mover, handler: scene.set, args: {property: x, value: "target_x"}}
`
	plainDoc, err := sceneformat.Parse([]byte(bareVarsYAML))
	if err != nil {
		t.Fatalf("Parse bare var expression args: %v", err)
	}
	if _, err := sceneformat.Build(plainDoc, nil); err != nil {
		t.Fatalf("Build bare var expression args: %v", err)
	}
	checkedDoc, err := sceneformat.ParseWith([]byte(bareVarsYAML), sceneformat.ParseOptions{Components: reg, Vars: varsDoc})
	if err != nil {
		t.Fatalf("ParseWith bare var expression args: %v", err)
	}
	sig, err := sceneformat.ConnectWith(checkedDoc, reg, nil, sceneformat.ConnectOptions{Vars: vars})
	if err != nil {
		t.Fatalf("ConnectWith bare var expression args: %v", err)
	}
	if err := sig.Emit("btn", "pressed", nil); err != nil {
		t.Fatalf("Emit bare var expression args: %v", err)
	}
	if sc, _ := vars.Int("score"); sc != 17 {
		t.Fatalf("score = %d, want 17", sc)
	}
	if checkedDoc.Layers[0].Objects[1].X != 55 {
		t.Fatalf("mover.X = %v, want 55", checkedDoc.Layers[0].Objects[1].X)
	}

	// Division by zero, float overflow (Inf), and 2^63 int overflow return errors cleanly without mutating vars.
	edgeYAML := head + `  - {from: btn, event: pressed, to: game, handler: vars.add, args: {name: score, value: "score / divisor"}}
  - {from: btn, event: pressed, to: mover, handler: scene.set, args: {property: x, value: "huge * 10"}}
  - {from: btn, event: pressed, to: game, handler: vars.set, args: {name: score, value: "9223372036854775808"}}
`
	edgeDoc, err := sceneformat.ParseWith([]byte(edgeYAML), sceneformat.ParseOptions{Components: reg, Vars: varsDoc})
	if err != nil {
		t.Fatalf("ParseWith numeric edges: %v", err)
	}
	edgeSig, err := sceneformat.ConnectWith(edgeDoc, reg, nil, sceneformat.ConnectOptions{Vars: vars})
	if err != nil {
		t.Fatalf("ConnectWith numeric edges: %v", err)
	}
	emitErr := edgeSig.Emit("btn", "pressed", nil)
	if emitErr == nil {
		t.Fatal("expected errors for division by zero, Inf, and int overflow")
	}
	for _, sub := range []string{"division by zero", "non-finite", "want whole int"} {
		if !strings.Contains(emitErr.Error(), sub) {
			t.Errorf("Emit error %q missing %q", emitErr.Error(), sub)
		}
	}
	if sc, _ := vars.Int("score"); sc != 17 {
		t.Fatalf("score mutated to %d after failed numeric edges, want 17", sc)
	}
}

func TestSceneRulesReviewRegressions(t *testing.T) {
	// 1. ParseWith with Vars and nil Components accepts string literals containing '-' or '/' on component fields.
	varsYAML := `version: 1
vars:
  - name: score
    kind: int
    default: 0
`
	varsDoc, _ := testVarsDoc(t, varsYAML)
	strSetYAML := `version: 1
layers:
  - name: world
    objects:
      - id: btn
        components:
          button: {}
      - id: banner
        visible: false
        components:
          label:
            text: ""
connections:
  - from: btn
    event: pressed
    to: banner
    handler: scene.set
    args:
      property: label.text
      value: "Hello-World / sfx/coin.wav"
  - from: btn
    event: pressed
    to: banner
    handler: scene.show
`
	if _, err := sceneformat.ParseWith([]byte(strSetYAML), sceneformat.ParseOptions{Vars: varsDoc}); err != nil {
		t.Fatalf("ParseWith without registry rejected string literal in scene.set: %v", err)
	}

	// 2. scene.show reveals an object that started with visible: false.
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "button",
		Events: []sceneformat.Event{{Name: "pressed"}},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name:   "label",
		Fields: []sceneformat.Field{{Name: "text", Kind: sceneformat.FieldString}},
	})
	doc, err := sceneformat.ParseWith([]byte(strSetYAML), sceneformat.ParseOptions{Components: reg, Vars: varsDoc})
	if err != nil {
		t.Fatalf("ParseWith with registry: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.Object("banner").WorldVisible {
		t.Fatal("banner should start hidden (visible: false)")
	}
	sig, err := sceneformat.ConnectWith(built.Doc, reg, built, sceneformat.ConnectOptions{})
	if err != nil {
		t.Fatalf("ConnectWith: %v", err)
	}
	if err := sig.Emit("btn", "pressed", nil); err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if !built.Object("banner").WorldVisible {
		t.Fatal("banner WorldVisible = false after scene.show, want true")
	}

	// 3. scene.destroy from an external Signals while BuiltScene is stepping still removes the object from that Signals.
	stepYAML := `version: 1
layers:
  - name: world
    objects:
      - id: btn
        components:
          flash:
            duration: 0.01
            version: 1
      - id: victim
connections:
  - from: btn
    event: flash.finished
    to: victim
    handler: scene.destroy
`
	stepReg := sceneformat.BehaviorComponentRegistry()
	stepDoc, err := sceneformat.ParseWith([]byte(stepYAML), sceneformat.ParseOptions{Components: stepReg})
	if err != nil {
		t.Fatalf("ParseWith stepYAML: %v", err)
	}
	stepBuilt, err := sceneformat.Build(stepDoc, nil)
	if err != nil {
		t.Fatalf("Build stepYAML: %v", err)
	}
	// External Signals connected to stepBuilt (distinct from stepBuilt.Signals).
	extSig, err := sceneformat.Connect(stepBuilt.Doc, stepReg, stepBuilt)
	if err != nil {
		t.Fatalf("Connect extSig: %v", err)
	}
	// Drive extSig from stepBuilt.Signals during Step using a connection-free doc on stepBuilt.Signals.
	hostDoc := stepBuilt.Doc.Clone()
	hostDoc.Connections = nil
	stepBuilt.Signals, err = sceneformat.Connect(hostDoc, stepReg, stepBuilt)
	if err != nil {
		t.Fatalf("Connect stepBuilt.Signals: %v", err)
	}
	stepBuilt.Signals.Listen("btn", "flash.finished", func(c sceneformat.Call) {
		if emitErr := extSig.Emit("btn", "flash.finished", nil); emitErr != nil {
			t.Errorf("extSig.Emit during Step: %v", emitErr)
		}
	}, sceneformat.ListenOptions{})
	stepBuilt.Step(20 * time.Millisecond)
	if stepBuilt.Object("victim") != nil {
		t.Fatal("victim still in stepBuilt after Step")
	}
	// extSig must also have unwired victim (attempting to emit on victim must fail as missing object).
	if err := extSig.Emit("victim", "scene.ping", nil); err == nil {
		t.Fatal("extSig still had victim after Step finished")
	}
}
