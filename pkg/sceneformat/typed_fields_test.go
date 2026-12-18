package sceneformat_test

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func typedFieldRegistry(t testing.TB) *sceneformat.ComponentRegistry {
	t.Helper()
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Doc:  "A door linked to a switch object, opening curve, spawner scene, and tint.",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject, Doc: "Switch object that triggers this door."},
			{Name: "openCurve", Kind: sceneformat.FieldResource, ResourceKind: "curve", Doc: "Animation curve for opening."},
			{Name: "spawnScene", Kind: sceneformat.FieldScene, Doc: "Optional scene spawned when opened."},
			{Name: "tint", Kind: sceneformat.FieldColor, Default: "#ffcc00", Doc: "Door tint color."},
			{Name: "glow", Kind: sceneformat.FieldColor, Doc: "Optional glow color."},
		},
	})
	reg.MustRegister(sceneformat.ComponentType{
		Name: "switch",
		Doc:  "A floor switch.",
	})
	return reg
}

func TestTypedFieldKindStringsAndRegistration(t *testing.T) {
	wantStrings := map[sceneformat.FieldKind]string{
		sceneformat.FieldObject:   "object",
		sceneformat.FieldScene:    "scene",
		sceneformat.FieldResource: "resource",
		sceneformat.FieldColor:    "color",
	}
	for k, want := range wantStrings {
		if got := k.String(); got != want {
			t.Errorf("%v.String() = %q, want %q", int(k), got, want)
		}
	}

	// A FieldColor default stays the CSS color string it was registered with.
	reg := sceneformat.NewComponentRegistry()
	if err := reg.Register(sceneformat.ComponentType{
		Name: "painted",
		Fields: []sceneformat.Field{
			{Name: "rgb", Kind: sceneformat.FieldColor, Default: "#ffcc00"},
			{Name: "rgba", Kind: sceneformat.FieldColor, Default: "rgba(17, 34, 51, 0.5)"},
			{Name: "empty", Kind: sceneformat.FieldColor},
			{Name: "ref", Kind: sceneformat.FieldObject, Default: sceneformat.ObjectRef{ID: "hero"}},
		},
	}); err != nil {
		t.Fatalf("Register painted: %v", err)
	}
	ct, ok := reg.Lookup("painted")
	if !ok {
		t.Fatal("Lookup painted failed")
	}
	if f, _ := ct.Field("rgb"); f.Default != "#ffcc00" {
		t.Errorf("rgb default = %#v, want #ffcc00", f.Default)
	}
	if f, _ := ct.Field("rgba"); f.Default != "rgba(17, 34, 51, 0.5)" {
		t.Errorf("rgba default = %#v, want rgba(17, 34, 51, 0.5)", f.Default)
	}
	if f, _ := ct.Field("empty"); f.Default != "" {
		t.Errorf("empty default = %#v, want empty string", f.Default)
	}
	if f, _ := ct.Field("ref"); f.Default != "hero" {
		t.Errorf("ref default = %#v, want hero", f.Default)
	}

	badCases := []struct {
		name  string
		field sceneformat.Field
		want  string
	}{
		{"resourceKind on string", sceneformat.Field{Name: "a", Kind: sceneformat.FieldString, ResourceKind: "curve"}, "cannot have a resource kind"},
		{"resourceKind with space", sceneformat.Field{Name: "a", Kind: sceneformat.FieldResource, ResourceKind: "bad kind"}, "must have no spaces"},
		{"bad color default", sceneformat.Field{Name: "a", Kind: sceneformat.FieldColor, Default: "notacolor"}, "invalid color"},
		{"bad color default type", sceneformat.Field{Name: "a", Kind: sceneformat.FieldColor, Default: 123}, "want color string"},
		{"bad scene default extension", sceneformat.Field{Name: "a", Kind: sceneformat.FieldScene, Default: "scenes/enemy.yaml"}, ".scene.yaml"},
		{"bad scene default traversal", sceneformat.Field{Name: "a", Kind: sceneformat.FieldScene, Default: "../enemy.scene.yaml"}, "relative to the project root"},
		{"bad resource default abs", sceneformat.Field{Name: "a", Kind: sceneformat.FieldResource, Default: "/curves/a.curve.yaml"}, "relative to the project root"},
		{"bad resource default backslash", sceneformat.Field{Name: "a", Kind: sceneformat.FieldResource, Default: `curves\a.curve.yaml`}, "relative to the project root"},
		{"bad scene drive prefix slash", sceneformat.Field{Name: "a", Kind: sceneformat.FieldScene, Default: "C:/scenes/enemy.scene.yaml"}, "relative to the project root"},
		{"bad resource drive prefix rel", sceneformat.Field{Name: "a", Kind: sceneformat.FieldResource, Default: "C:curves/a.curve.yaml"}, "relative to the project root"},
		{"bad scene URI scheme", sceneformat.Field{Name: "a", Kind: sceneformat.FieldScene, Default: "file:scenes/enemy.scene.yaml"}, "relative to the project root"},
		{"bad resource URI scheme", sceneformat.Field{Name: "a", Kind: sceneformat.FieldResource, Default: "asset:curves/a.curve.yaml"}, "relative to the project root"},
		{"bad resource control char", sceneformat.Field{Name: "a", Kind: sceneformat.FieldResource, Default: "curves/a\x00.curve.yaml"}, "relative to the project root"},
		{"bad scene newline char", sceneformat.Field{Name: "a", Kind: sceneformat.FieldScene, Default: "scenes/a\n.scene.yaml"}, "relative to the project root"},
		{"enum on object", sceneformat.Field{Name: "a", Kind: sceneformat.FieldObject, Enum: []string{"x"}}, "cannot have an enum"},
		{"range on color", sceneformat.Field{Name: "a", Kind: sceneformat.FieldColor, Min: sceneformat.Float64(0)}, "cannot have a range"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			r := sceneformat.NewComponentRegistry()
			err := r.Register(sceneformat.ComponentType{Name: "bad", Fields: []sceneformat.Field{tc.field}})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Register(%s) = %v, want error containing %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestTypedFieldsParseRoundTripAndResolve(t *testing.T) {
	reg := typedFieldRegistry(t)
	const src = `version: 1
name: Vault
layers:
  - name: actors
    objects:
      - id: door_1
        components:
          door:
            glow: '#11223380'
            openCurve: curves/door.curve.yaml
            spawnScene: scenes/enemy.scene.yaml
            target: switch_2
            tint: '#FFCC00'
      - id: switch_2
        components:
          switch: {}
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{File: "scenes/vault.scene.yaml", Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	out, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if want := sceneformat.SchemaComment + "\n" + src; string(out) != want {
		t.Fatalf("round trip changed file:\n--- got ---\n%s\n--- want ---\n%s", out, want)
	}

	resolved, err := reg.Resolve("door", doc.Layers[0].Objects[0].Components["door"].(map[string]any))
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	want := map[string]any{
		"target":     sceneformat.ObjectRef{ID: "switch_2"},
		"openCurve":  "curves/door.curve.yaml",
		"spawnScene": "scenes/enemy.scene.yaml",
		"tint":       "#FFCC00",
		"glow":       "#11223380",
	}
	if !reflect.DeepEqual(resolved, want) {
		t.Fatalf("Resolve = %#v, want %#v", resolved, want)
	}

	// Empty map uses defaults: target -> ObjectRef{}, tint -> #ffcc00, glow -> "".
	defResolved, err := reg.Resolve("door", map[string]any{})
	if err != nil {
		t.Fatalf("Resolve empty: %v", err)
	}
	wantDef := map[string]any{
		"target":     sceneformat.ObjectRef{},
		"openCurve":  "",
		"spawnScene": "",
		"tint":       "#ffcc00",
		"glow":       "",
	}
	if !reflect.DeepEqual(defResolved, wantDef) {
		t.Fatalf("Resolve(empty) = %#v, want %#v", defResolved, wantDef)
	}
}

func TestTypedFieldsParseWithValidationErrors(t *testing.T) {
	reg := typedFieldRegistry(t)
	base := `version: 1
layers:
  - name: actors
    objects:
      - id: door_1
        components:
          door:
            target: switch_2
            openCurve: curves/door.curve.yaml
            spawnScene: scenes/enemy.scene.yaml
            tint: "#ffcc00"
      - id: switch_2
        components:
          switch: {}
`
	cases := []struct {
		name     string
		old, new string
		line     int
		field    string
		contains string
	}{
		{"missing object", "target: switch_2", "target: switch_99", 8, "target", `unknown object "switch_99" in scene`},
		{"bad scene extension", "spawnScene: scenes/enemy.scene.yaml", "spawnScene: scenes/enemy.yaml", 10, "spawnScene", ".scene.yaml"},
		{"bad scene traversal", "spawnScene: scenes/enemy.scene.yaml", "spawnScene: ../enemy.scene.yaml", 10, "spawnScene", "relative to the project root"},
		{"bad resource traversal", "openCurve: curves/door.curve.yaml", "openCurve: ../door.curve.yaml", 9, "openCurve", "relative to the project root"},
		{"bad resource backslash", "openCurve: curves/door.curve.yaml", `openCurve: 'curves\door.curve.yaml'`, 9, "openCurve", "relative to the project root"},
		{"bad color name", `tint: "#ffcc00"`, `tint: "notacolor"`, 11, "tint", "invalid color"},
		{"bad color non-hex", `tint: "#ffcc00"`, `tint: "#zzzzzz"`, 11, "tint", "invalid color"},
		{"bad color wrong type", `tint: "#ffcc00"`, `tint: 123`, 11, "tint", "want color string"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := strings.Replace(base, tc.old, tc.new, 1)
			_, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{File: "scenes/vault.scene.yaml", Components: reg})
			var ce *sceneformat.ComponentError
			if !errors.As(err, &ce) {
				t.Fatalf("err = %v (%T), want *ComponentError", err, err)
			}
			if ce.File != "scenes/vault.scene.yaml" || ce.Line != tc.line || ce.Object != "door_1" || ce.Component != "door" || ce.Field != tc.field {
				t.Fatalf("ComponentError = %+v, want file=scenes/vault.scene.yaml line=%d object=door_1 component=door field=%s", ce, tc.line, tc.field)
			}
			if !strings.Contains(ce.Msg, tc.contains) {
				t.Fatalf("msg = %q, want containing %q", ce.Msg, tc.contains)
			}
		})
	}
}

func TestResolveWithRewritesInstancedAndInheritedFieldObjects(t *testing.T) {
	reg := typedFieldRegistry(t)

	// Sub-kit instanced by door_kit to test nested instancing.
	subKitYAML := `version: 2
layers:
  - name: actors
    objects:
      - id: inner_door
        components:
          door:
            target: inner_switch
      - id: inner_switch
        components:
          switch: {}
`
	doorKitYAML := `version: 2
layers:
  - name: actors
    objects:
      - id: door
        components:
          door:
            target: switch_2
            tint: "#ffcc00"
      - id: switch_2
        components:
          switch: {}
      - id: nested
        scene: scenes/sub_kit.scene.yaml
`
	// Outer scene instances door_kit twice: airlock keeps internal target, override_lock retargets to outer lever.
	levelYAML := `version: 2
layers:
  - name: actors
    objects:
      - id: main_lever
        components:
          switch: {}
      - id: airlock
        scene: scenes/door_kit.scene.yaml
      - id: override_lock
        scene: scenes/door_kit.scene.yaml
        overrides:
          door:
            components:
              door:
                target: main_lever
                tint: "#00ff88"
`
	// Inherited scene keeps base target and adds a new door pointing at the base switch.
	derivedYAML := `version: 2
inherits: scenes/door_kit.scene.yaml
layers:
  - name: actors
    objects:
      - id: extra_door
        components:
          door:
            target: switch_2
`
	scenes := mapScenes{
		"scenes/sub_kit.scene.yaml":  subKitYAML,
		"scenes/door_kit.scene.yaml": doorKitYAML,
	}

	levelDoc, err := sceneformat.ParseWith([]byte(levelYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith level: %v", err)
	}
	resolvedLevel, err := sceneformat.ResolveWith(levelDoc, scenes, sceneformat.ResolveOptions{Components: reg})
	if err != nil {
		t.Fatalf("ResolveWith level: %v", err)
	}

	byID := make(map[string]*sceneformat.ObjectDoc)
	for li := range resolvedLevel.Layers {
		sceneformat.WalkObjects(resolvedLevel.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			byID[o.ID] = o
			return true
		})
	}
	checkTarget := func(objID, want string) {
		t.Helper()
		o := byID[objID]
		if o == nil {
			t.Fatalf("resolved level missing object %q", objID)
		}
		m := o.Components["door"].(map[string]any)
		if got := m["target"]; got != want {
			t.Errorf("%s door.target = %#v, want %q", objID, got, want)
		}
	}
	checkTarget("airlock/door", "airlock/switch_2")
	checkTarget("airlock/nested/inner_door", "airlock/nested/inner_switch")
	checkTarget("override_lock/door", "main_lever")
	checkTarget("override_lock/nested/inner_door", "override_lock/nested/inner_switch")

	// Inherited scene resolves cleanly and preserves base target while validating new object's target.
	derivedDoc, err := sceneformat.ParseWith([]byte(derivedYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith derived: %v", err)
	}
	resolvedDerived, err := sceneformat.ResolveWith(derivedDoc, scenes, sceneformat.ResolveOptions{Components: reg})
	if err != nil {
		t.Fatalf("ResolveWith derived: %v", err)
	}
	derivedByID := make(map[string]*sceneformat.ObjectDoc)
	for li := range resolvedDerived.Layers {
		sceneformat.WalkObjects(resolvedDerived.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			derivedByID[o.ID] = o
			return true
		})
	}
	if got := derivedByID["door"].Components["door"].(map[string]any)["target"]; got != "switch_2" {
		t.Errorf("derived door.target = %#v, want switch_2", got)
	}
	if got := derivedByID["extra_door"].Components["door"].(map[string]any)["target"]; got != "switch_2" {
		t.Errorf("derived extra_door.target = %#v, want switch_2", got)
	}
	if got := derivedByID["nested/inner_door"].Components["door"].(map[string]any)["target"]; got != "nested/inner_switch" {
		t.Errorf("derived nested/inner_door.target = %#v, want nested/inner_switch", got)
	}

	// Bad override target in inherited scene is caught by ResolveWith.
	badDerivedYAML := `version: 2
inherits: scenes/door_kit.scene.yaml
overrides:
  door:
    components:
      door:
        target: no_such_switch
`
	badDerived, err := sceneformat.ParseWith([]byte(badDerivedYAML), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith badDerived: %v", err)
	}
	_, err = sceneformat.ResolveWith(badDerived, scenes, sceneformat.ResolveOptions{Components: reg})
	var ce *sceneformat.ComponentError
	if !errors.As(err, &ce) || ce.Object != "door" || ce.Field != "target" || !strings.Contains(ce.Msg, "no_such_switch") {
		t.Fatalf("ResolveWith badDerived = %v, want *ComponentError for door.target naming no_such_switch", err)
	}
}

func TestSpawnEntitiesWithResolvesFieldObjectForwardReferencesAndColor(t *testing.T) {
	type doorComp struct {
		Target     entities.Entity
		TargetID   string
		TargetLay  string
		OpenCurve  string
		SpawnScene string
		Tint       string
	}

	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
			{Name: "openCurve", Kind: sceneformat.FieldResource, ResourceKind: "curve"},
			{Name: "spawnScene", Kind: sceneformat.FieldScene},
			{Name: "tint", Kind: sceneformat.FieldColor, Default: "#ffcc00"},
		},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			ref := fields["target"].(sceneformat.ObjectRef)
			entities.Set(w, e, doorComp{
				Target:     ref.Entity,
				TargetID:   ref.ID,
				TargetLay:  ref.Layer,
				OpenCurve:  fields["openCurve"].(string),
				SpawnScene: fields["spawnScene"].(string),
				Tint:       fields["tint"].(string),
			})
			return nil
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})

	// door_1 is declared BEFORE switch_2 (and on a different layer!) to verify forward reference resolution.
	doc, err := sceneformat.ParseWith([]byte(`version: 1
layers:
  - name: doors
    objects:
      - id: door_1
        components:
          door:
            target: switch_2
            openCurve: curves/door.curve.yaml
            spawnScene: scenes/enemy.scene.yaml
            tint: "#ff8800aa"
  - name: controls
    objects:
      - id: switch_2
        components:
          switch: {}
`), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}

	w := entities.NewWorld()
	spawned, err := sceneformat.SpawnEntitiesWith(doc, w, sceneformat.SpawnOptions{Components: reg})
	if err != nil {
		t.Fatalf("SpawnEntitiesWith: %v", err)
	}
	dc, ok := entities.Get[doorComp](w, spawned["door_1"])
	if !ok {
		t.Fatal("door_1 missing doorComp")
	}
	const wantTint = "#ff8800aa"
	if dc.Target != spawned["switch_2"] || dc.Target == entities.Zero {
		t.Fatalf("door_1 Target entity = %v, want %v", dc.Target, spawned["switch_2"])
	}
	if dc.TargetID != "switch_2" || dc.TargetLay != "controls" {
		t.Fatalf("door_1 target ref = (%q, %q), want (switch_2, controls)", dc.TargetID, dc.TargetLay)
	}
	if dc.OpenCurve != "curves/door.curve.yaml" || dc.SpawnScene != "scenes/enemy.scene.yaml" || dc.Tint != wantTint {
		t.Fatalf("door_1 fields = %+v", dc)
	}

	// Missing FieldObject target refuses before spawning any entities.
	badDoc := &sceneformat.SceneDoc{
		Version: 1,
		Layers: []sceneformat.LayerDoc{{
			Name: "doors",
			Objects: []sceneformat.ObjectDoc{{
				ID:         "door_1",
				Components: map[string]any{"door": map[string]any{"target": "ghost"}},
			}},
		}},
	}
	w2 := entities.NewWorld()
	if _, err := sceneformat.SpawnEntitiesWith(badDoc, w2, sceneformat.SpawnOptions{Components: reg}); err == nil || !strings.Contains(err.Error(), `unknown object "ghost"`) {
		t.Fatalf("SpawnEntitiesWith missing target = %v, want unknown object error", err)
	}
	if w2.Count() != 0 {
		t.Fatalf("w2 count = %d, want 0 after validation failure", w2.Count())
	}
}

func TestBuiltSceneInstantiateResolvesPrefixedFieldObject(t *testing.T) {
	type doorLink struct {
		TargetID string
		Target   entities.Entity
		Tint     string
	}

	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
			{Name: "tint", Kind: sceneformat.FieldColor, Default: "#ffcc00"},
		},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			ref := fields["target"].(sceneformat.ObjectRef)
			entities.Set(w, e, doorLink{
				TargetID: ref.ID,
				Target:   ref.Entity,
				Tint:     fields["tint"].(string),
			})
			return nil
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})

	mainDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: global_switch
        components:
          switch: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(mainDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := entities.NewWorld()
	mainEntities, err := sceneformat.SpawnEntitiesWith(built.Doc, w, sceneformat.SpawnOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}

	// Instanced scene has a forward internal reference (door -> switch) AND an outer reference (outer_door -> global_switch).
	kitDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: door
        components:
          door:
            target: switch
            tint: "#00aaff"
      - id: outer_door
        components:
          door:
            target: global_switch
      - id: switch
        components:
          switch: {}
`))
	if err != nil {
		t.Fatal(err)
	}

	inst, err := built.Instantiate(kitDoc, nil, sceneformat.InstanceOptions{
		Layer:      "world",
		Prefix:     "kit1",
		World:      w,
		Components: reg,
	})
	if err != nil {
		t.Fatalf("Instantiate: %v", err)
	}

	dl, ok := entities.Get[doorLink](w, inst.Entities["kit1/door"])
	if !ok {
		t.Fatal("kit1/door missing doorLink")
	}
	if dl.TargetID != "kit1/switch" || dl.Target != inst.Entities["kit1/switch"] {
		t.Fatalf("kit1/door link = (%q, %v), want (kit1/switch, %v)", dl.TargetID, dl.Target, inst.Entities["kit1/switch"])
	}
	const wantTint = "#00aaff"
	if dl.Tint != wantTint {
		t.Fatalf("kit1/door tint = %v, want %v", dl.Tint, wantTint)
	}

	odl, ok := entities.Get[doorLink](w, inst.Entities["kit1/outer_door"])
	if !ok {
		t.Fatal("kit1/outer_door missing doorLink")
	}
	if odl.TargetID != "global_switch" || odl.Target != mainEntities["global_switch"] {
		t.Fatalf("kit1/outer_door link = (%q, %v), want (global_switch, %v)", odl.TargetID, odl.Target, mainEntities["global_switch"])
	}
}

func TestInstancePoolValidatesAndResolvesFieldObject(t *testing.T) {
	type doorLink struct {
		TargetID string
		Target   entities.Entity
	}

	failSpawn := false
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
		},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			if failSpawn {
				return errors.New("boom")
			}
			ref := fields["target"].(sceneformat.ObjectRef)
			entities.Set(w, e, doorLink{TargetID: ref.ID, Target: ref.Entity})
			return nil
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})

	mainDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: global_switch
        components:
          switch: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := sceneformat.Build(mainDoc, nil)
	if err != nil {
		t.Fatal(err)
	}
	w := entities.NewWorld()
	mainEntities, err := sceneformat.SpawnEntitiesWith(built.Doc, w, sceneformat.SpawnOptions{Components: reg})
	if err != nil {
		t.Fatal(err)
	}

	// Pool creation must refuse missing FieldObject targets.
	badKit, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: door
        components:
          door:
            target: nonexistent
`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := built.NewInstancePool(badKit, nil, sceneformat.InstanceOptions{
		Layer:      "world",
		Prefix:     "bad",
		World:      w,
		Components: reg,
	}); err == nil || !strings.Contains(err.Error(), `unknown object "nonexistent"`) {
		t.Fatalf("NewInstancePool(bad target) = %v, want unknown object error", err)
	}

	// Valid pool with forward internal ref and outer scene ref.
	kitDoc, err := sceneformat.Parse([]byte(`version: 1
layers:
  - name: world
    objects:
      - id: door
        components:
          door:
            target: switch
      - id: outer_door
        components:
          door:
            target: global_switch
      - id: switch
        components:
          switch: {}
`))
	if err != nil {
		t.Fatal(err)
	}
	pool, err := built.NewInstancePool(kitDoc, nil, sceneformat.InstanceOptions{
		Layer:      "world",
		Prefix:     "pooled",
		World:      w,
		Components: reg,
	})
	if err != nil {
		t.Fatalf("NewInstancePool: %v", err)
	}

	inst, err := pool.Spawn(10, 20)
	if err != nil {
		t.Fatalf("pool.Spawn: %v", err)
	}
	doorID := inst.Root.ID + "/door"
	switchID := inst.Root.ID + "/switch"
	outerDoorID := inst.Root.ID + "/outer_door"
	dl, ok := entities.Get[doorLink](w, inst.Entities[doorID])
	if !ok || dl.TargetID != switchID || dl.Target != inst.Entities[switchID] {
		t.Fatalf("pooled door link = (%+v, ok=%v), want (%q, %v)", dl, ok, switchID, inst.Entities[switchID])
	}
	odl, ok := entities.Get[doorLink](w, inst.Entities[outerDoorID])
	if !ok || odl.TargetID != "global_switch" || odl.Target != mainEntities["global_switch"] {
		t.Fatalf("pooled outer_door link = (%+v, ok=%v), want (global_switch, %v)", odl, ok, mainEntities["global_switch"])
	}

	// Spawn error rolls back all entities created for the failed slot.
	countBefore := w.Count()
	failSpawn = true
	if _, err := pool.Spawn(30, 40); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("pool.Spawn(fail) = %v, want boom", err)
	}
	if w.Count() != countBefore {
		t.Fatalf("world count after failed pool.Spawn = %d, want %d", w.Count(), countBefore)
	}
}

func TestComponentTypeSchemaForTypedRefAndColorFields(t *testing.T) {
	reg := typedFieldRegistry(t)
	s, err := sceneformat.SceneSchema(reg)
	if err != nil {
		t.Fatalf("SceneSchema: %v", err)
	}
	comps := s.Definitions["Components"]
	door := comps.Property("door")
	if door == nil {
		t.Fatal("Components schema missing door")
	}
	tint := door.Property("tint")
	if tint == nil || !strings.Contains(tint.Description, "CSS color") {
		t.Fatalf("door.tint schema = %+v, want CSS color format note", tint)
	}
	if tint.Default != "#ffcc00" {
		t.Fatalf("door.tint default = %#v, want #ffcc00", tint.Default)
	}
	if glow := door.Property("glow"); glow == nil || glow.Default != "" {
		t.Fatalf("door.glow schema = %+v, want empty default", glow)
	}
	if target := door.Property("target"); target == nil || !strings.Contains(target.Description, "Object ID") {
		t.Fatalf("door.target schema = %+v, want object ID format note", target)
	}
	if sc := door.Property("spawnScene"); sc == nil || !strings.Contains(sc.Description, ".scene.yaml") {
		t.Fatalf("door.spawnScene schema = %+v, want .scene.yaml format note", sc)
	}
	if res := door.Property("openCurve"); res == nil || !strings.Contains(res.Description, "curve resource") {
		t.Fatalf("door.openCurve schema = %+v, want curve resource format note", res)
	}

	validYAML := []byte(`version: 1
layers:
  - name: actors
    objects:
      - id: door_1
        components:
          door:
            target: switch_2
            openCurve: curves/door.curve.yaml
            spawnScene: scenes/enemy.scene.yaml
            tint: "#ffcc0080"
`)
	if err := s.ValidateYAML(validYAML); err != nil {
		t.Fatalf("ValidateYAML(valid) = %v", err)
	}
	badColorYAML := []byte(`version: 1
layers:
  - name: actors
    objects:
      - id: door_1
        components:
          door:
            tint: 7
`)
	if err := s.ValidateYAML(badColorYAML); err == nil {
		t.Fatal("ValidateYAML(non-string color) = nil, want a type error")
	}
}

func TestResolveWithTypedNilComponentMapAndInstancedInheritedScene(t *testing.T) {
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject, Default: "switch_1"},
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})

	// Typed nil map inside Components must not panic when prefixing a non-empty FieldObject default.
	var nilMap map[string]any
	baseDoc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "door", Components: map[string]any{"door": nilMap}},
				{ID: "switch_1", Components: map[string]any{"switch": map[string]any{}}},
			},
		}},
	}
	derivedDoc := &sceneformat.SceneDoc{
		Version:  2,
		Inherits: "scenes/base.scene.yaml",
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "extra_door", Components: map[string]any{"door": map[string]any{"target": "switch_1"}}},
			},
		}},
	}
	levelDoc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name: "actors",
			Objects: []sceneformat.ObjectDoc{
				{ID: "wing", Scene: "scenes/derived.scene.yaml"},
			},
		}},
	}

	resolver := docSceneResolver{
		"scenes/base.scene.yaml":    baseDoc,
		"scenes/derived.scene.yaml": derivedDoc,
	}
	resolved, err := sceneformat.ResolveWith(levelDoc, resolver, sceneformat.ResolveOptions{Components: reg})
	if err != nil {
		t.Fatalf("ResolveWith: %v", err)
	}
	byID := make(map[string]*sceneformat.ObjectDoc)
	for li := range resolved.Layers {
		sceneformat.WalkObjects(resolved.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			byID[o.ID] = o
			return true
		})
	}
	for _, id := range []string{"wing/door", "wing/extra_door"} {
		o := byID[id]
		if o == nil {
			t.Fatalf("missing resolved object %q", id)
		}
		m, _ := o.Components["door"].(map[string]any)
		if got := m["target"]; got != "wing/switch_1" {
			t.Errorf("%s door.target = %#v, want wing/switch_1", id, got)
		}
	}
}

type docSceneResolver map[string]*sceneformat.SceneDoc

func (r docSceneResolver) Scene(path string) (*sceneformat.SceneDoc, error) {
	if doc, ok := r[path]; ok {
		return doc, nil
	}
	return nil, os.ErrNotExist
}

func TestStreamerResolvesForwardFieldObjectAcrossCellBatch(t *testing.T) {
	type doorLink struct {
		TargetID string
		Target   entities.Entity
		Layer    string
	}
	reg := sceneformat.NewComponentRegistry()
	reg.MustRegister(sceneformat.ComponentType{
		Name: "door",
		Fields: []sceneformat.Field{
			{Name: "target", Kind: sceneformat.FieldObject},
		},
		Spawn: func(w *entities.World, e entities.Entity, fields map[string]any) error {
			ref := fields["target"].(sceneformat.ObjectRef)
			entities.Set(w, e, doorLink{TargetID: ref.ID, Target: ref.Entity, Layer: ref.Layer})
			return nil
		},
	})
	reg.MustRegister(sceneformat.ComponentType{Name: "switch"})

	// door_1 is declared BEFORE sibling switch_2 in the same streamed cell to verify two-pass batch spawning.
	doc := &sceneformat.SceneDoc{
		Version:   4,
		Partition: &sceneformat.Partition{CellSize: 100, LoadRadius: 1, UnloadRadius: 2},
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "door_1", X: 20, Y: 20,
					Components: map[string]any{"door": map[string]any{"target": "switch_2"}},
				},
				{
					ID: "switch_2", X: 30, Y: 20,
					Components: map[string]any{"switch": map[string]any{}},
				},
			},
		}},
	}
	part, err := sceneformat.PartitionScene(doc, sceneformat.PartitionOptions{})
	if err != nil {
		t.Fatalf("PartitionScene: %v", err)
	}
	dir := t.TempDir()
	if _, err := sceneformat.WritePartition(part, dir); err != nil {
		t.Fatalf("WritePartition: %v", err)
	}
	w := entities.NewWorld()
	st, err := sceneformat.NewStreamer(sceneformat.StreamerConfig{
		FS:         os.DirFS(dir),
		World:      w,
		Components: reg,
	})
	if err != nil {
		t.Fatalf("NewStreamer: %v", err)
	}
	defer st.Close()

	st.Update([]sceneformat.StreamingSource{{X: 25, Y: 20, Wait: true}})

	var doorEnt, switchEnt entities.Entity
	entities.Component[sceneformat.ObjectRef](w).Each(func(e entities.Entity, ref *sceneformat.ObjectRef) bool {
		switch ref.ID {
		case "door_1":
			doorEnt = e
		case "switch_2":
			switchEnt = e
		}
		return true
	})
	if doorEnt == entities.Zero || switchEnt == entities.Zero {
		t.Fatalf("expected both door_1 and switch_2 entities spawned; got door=%v switch=%v", doorEnt, switchEnt)
	}
	dl, ok := entities.Get[doorLink](w, doorEnt)
	if !ok {
		t.Fatal("door_1 missing doorLink component")
	}
	if dl.TargetID != "switch_2" || dl.Target != switchEnt || dl.Layer != "world" {
		t.Fatalf("streamed door_1 link = %+v, want {TargetID:switch_2 Target:%v Layer:world}", dl, switchEnt)
	}
}
