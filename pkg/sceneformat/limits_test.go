package sceneformat_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/entities"
	"github.com/nsgo-dev/game/pkg/math2d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
)

func parseLimitsScene(t *testing.T, src string) *sceneformat.SceneDoc {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v\n%s", err, src)
	}
	return doc
}

func TestTransformLimitsRoundTrip(t *testing.T) {
	for _, src := range []string{
		`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
name: Limits
layers:
  - name: level
    objects:
      - id: crate
        x: 5
        "y": 0.5
        scaleX: 3
        limits:
          rotY:
            max: 0.8
          scaleX:
            min: 0.5
            max: 2
          x:
            min: -2
            max: 2
`,
		`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v4.json
version: 4
inherits: base.scene.yaml
name: Derived
overrides:
  crate:
    limits:
      posZ:
        min: 0
  door:
    limits: {}
`,
	} {
		doc := parseLimitsScene(t, src)
		out, err := sceneformat.Encode(doc)
		if err != nil {
			t.Fatalf("Encode: %v", err)
		}
		if string(out) != src {
			t.Errorf("round trip changed the file:\n--- want\n%s--- got\n%s", src, out)
		}
	}
}

func TestTransformLimitsValidation(t *testing.T) {
	cases := []struct {
		name   string
		limits string
		path   []string
		msg    string
	}{
		{"unknown key", "z: {max: 1}", []string{"layers", "0", "objects", "0", "limits", "z"}, `limit "z" names no transform field`},
		{"NaN min", "x: {min: .nan}", []string{"layers", "0", "objects", "0", "limits", "x", "min"}, "non-finite min"},
		{"infinite max", "rotY: {max: .inf}", []string{"layers", "0", "objects", "0", "limits", "rotY", "max"}, "non-finite max"},
		{"min above max", "scaleX: {min: 2, max: 1}", []string{"layers", "0", "objects", "0", "limits", "scaleX"}, "min 2 above max 1"},
		{"first bad key in sorted order", "y: {min: 1, max: 0}\nbogus: {}\nx: {min: .nan}", []string{"layers", "0", "objects", "0", "limits", "bogus"}, `"bogus"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := "version: 4\nlayers:\n  - name: level\n    objects:\n      - id: o\n        limits: {" + strings.ReplaceAll(tc.limits, "\n", ", ") + "}\n"
			// Map iteration order is random, so parse several times to show the reported limit does not change between runs.
			for range 8 {
				_, err := sceneformat.Parse([]byte(src))
				var fe *sceneformat.FieldError
				if !errors.As(err, &fe) {
					t.Fatalf("Parse = %v, want a *FieldError", err)
				}
				if !slices.Equal(fe.Path, tc.path) || !strings.Contains(err.Error(), tc.msg) {
					t.Fatalf("Parse = %v at %q, want %q at %q", err, fe.Path, tc.msg, tc.path)
				}
			}
		})
	}

	_, err := sceneformat.Parse([]byte("version: 4\ninherits: base.scene.yaml\noverrides:\n  crate:\n    limits: {x: {min: 3, max: 1}}\n"))
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !slices.Equal(fe.Path, []string{"overrides", "crate", "limits", "x"}) {
		t.Fatalf("Parse with a bad override limit = %v, want a *FieldError at overrides/crate/limits/x", err)
	}
}

func TestTransformLimitsClamp2D(t *testing.T) {
	doc := parseLimitsScene(t, `version: 4
layers:
  - name: level
    objects:
      - id: ship
        x: 10
        "y": -4
        rotation: 2
        scaleX: 4
        scaleY: 0.25
        limits:
          rotation: {max: 1}
          scaleX: {min: 0.5, max: 2}
          scaleY: {min: 0.5, max: 2}
          x: {min: -2, max: 3}
        children:
          - id: flag
            x: 1
            limits:
              scaleX: {min: 3}
`)
	ship := &doc.Layers[0].Objects[0]
	x, y, rotation, sx, sy := ship.ClampedTransform2D()
	if x != 3 || y != -4 || rotation != 1 || sx != 2 || sy != 0.5 {
		t.Fatalf("ClampedTransform2D = (%v, %v, %v, %v, %v), want (3, -4, 1, 2, 0.5)", x, y, rotation, sx, sy)
	}
	if want := math2d.TRS(math2d.Vec2{X: 3, Y: -4}, 1, math2d.Vec2{X: 2, Y: 0.5}); ship.LocalTransform() != want {
		t.Errorf("LocalTransform = %v, want %v", ship.LocalTransform(), want)
	}
	if ship.X != 10 || *ship.ScaleX != 4 {
		t.Errorf("clamping changed the authored fields: x %v scaleX %v", ship.X, *ship.ScaleX)
	}

	w := entities.NewWorld()
	spawned, err := sceneformat.SpawnEntities(doc, w)
	if err != nil {
		t.Fatalf("SpawnEntities: %v", err)
	}
	h := w.Hierarchy2D()
	h.Sync()
	local, _ := h.Local(spawned["ship"])
	if local.X != 3 || local.Y != -4 || local.Rotation != 1 || local.ScaleX != 2 || local.ScaleY != 0.5 {
		t.Errorf("ship local = %+v, want the clamped transform", local)
	}
	// An unset scale counts as 1, so the flag's scaleX min of 3 raises it to 3.
	flag, _ := h.Local(spawned["flag"])
	if flag.X != 1 || flag.ScaleX != 3 || flag.ScaleY != 1 {
		t.Errorf("flag local = %+v, want x 1 scale (3, 1)", flag)
	}
	wt, _ := h.WorldTransform(spawned["flag"])
	want := ship.LocalTransform().Mul(doc.Layers[0].Objects[0].Children[0].LocalTransform())
	got := math2d.TRS(math2d.Vec2{X: wt.X, Y: wt.Y}, wt.Rotation, math2d.Vec2{X: wt.ScaleX, Y: wt.ScaleY})
	if !got.ApproxEqual(want, 1e-4) {
		t.Errorf("flag world = %v, want the clamped parent times the clamped child %v", got, want)
	}
}

func TestObjectLocalTransform3DClampsLimits(t *testing.T) {
	doc := parseLimitsScene(t, `version: 4
layers:
  - name: level
    objects:
      - id: crate
        x: 5
        "y": 0.5
        posZ: -9
        rotY: 3
        scaleX: 4
        limits:
          posZ: {min: -1}
          rotY: {max: 0.8}
          scaleX: {max: 2}
          scaleZ: {min: 1.5}
          x: {min: -2, max: 2}
      - id: free
        x: 5
`)
	o := &doc.Layers[0].Objects[0]
	tr := sceneformat.ObjectLocalTransform3D(o)
	if tr.Pos.X != 2 || tr.Pos.Y != 0.5 || tr.Pos.Z != -1 {
		t.Errorf("Pos = %v, want (2, 0.5, -1)", tr.Pos)
	}
	if tr.Scale.X != 2 || tr.Scale.Y != 1 || tr.Scale.Z != 1.5 {
		t.Errorf("Scale = %v, want (2, 1, 1.5)", tr.Scale)
	}
	clamped := *o
	clamped.Limits = nil
	clamped.X, clamped.PosZ, clamped.RotY = 2, -1, 0.8
	if want := sceneformat.ObjectLocalTransform3D(&clamped).Rot; !tr.Rot.ApproxEqual(want, 1e-6) {
		t.Errorf("Rot = %v, want rotY 0.8 (%v)", tr.Rot, want)
	}
	if free := sceneformat.ObjectLocalTransform3D(&doc.Layers[0].Objects[1]); free.Pos.X != 5 {
		t.Errorf("an object without limits moved: x %v, want 5", free.Pos.X)
	}
}

func TestResolveAppliesOverrideLimits(t *testing.T) {
	scenes := newMemScenes(map[string]string{"base.scene.yaml": `version: 4
layers:
  - name: level
    objects:
      - id: crate
        x: 5
        limits:
          x: {max: 2}
      - id: door
        rotY: 3
        limits:
          rotY: {max: 1.9}
      - id: lamp
        limits:
          posZ: {min: 0}
`})
	doc := parseLimitsScene(t, `version: 4
inherits: base.scene.yaml
overrides:
  crate:
    limits:
      "y": {min: 1}
  door:
    limits: {}
`)
	resolved, err := sceneformat.Resolve(doc, scenes)
	if err != nil {
		t.Fatalf("Resolve: %v", err)
	}
	byID := map[string]*sceneformat.ObjectDoc{}
	for i := range resolved.Layers[0].Objects {
		o := &resolved.Layers[0].Objects[i]
		byID[o.ID] = o
	}
	// An override replaces the whole map: the crate's x limit goes and its new y limit applies.
	if crate := byID["crate"]; len(crate.Limits) != 1 || *crate.Limits["y"].Min != 1 {
		t.Errorf("crate limits = %v, want only y min 1", crate.Limits)
	} else if x, y, _, _, _ := crate.ClampedTransform2D(); x != 5 || y != 1 {
		t.Errorf("crate clamped to (%v, %v), want (5, 1)", x, y)
	}
	if door := byID["door"]; door.Limits != nil {
		t.Errorf("door limits = %v, want an empty override to clear them", door.Limits)
	}
	if lamp := byID["lamp"]; *lamp.Limits["posZ"].Min != 0 {
		t.Errorf("lamp limits = %v, want the inherited posZ min 0", lamp.Limits)
	}

	// Clone copies the bounds, so editing the clone's limits leaves the original alone.
	c := byID["lamp"].Clone()
	*c.Limits["posZ"].Min = 7
	c.Limits["x"] = sceneformat.TransformLimit{}
	if *byID["lamp"].Limits["posZ"].Min != 0 || len(byID["lamp"].Limits) != 1 {
		t.Errorf("editing a clone changed the original's limits: %v", byID["lamp"].Limits)
	}
	cd := doc.Clone()
	(*cd.Overrides["crate"].Limits)["x"] = sceneformat.TransformLimit{}
	*(*cd.Overrides["crate"].Limits)["y"].Min = 9
	if lim := *doc.Overrides["crate"].Limits; len(lim) != 1 || *lim["y"].Min != 1 {
		t.Errorf("editing a cloned override changed the original's limits: %v", lim)
	}
}

func TestMergeTransformLimits(t *testing.T) {
	scene := func(limits, override string) *sceneformat.SceneDoc {
		return parseLimitsScene(t, "version: 4\ninherits: base.scene.yaml\noverrides:\n  door:\n    limits: "+override+"\nlayers:\n  - name: level\n    objects:\n      - id: crate\n        limits: "+limits+"\n")
	}
	base := scene("{x: {max: 2}}", "{rotY: {max: 1}}")
	ours := scene("{x: {max: 2}, rotY: {max: 0.8}}", "{rotY: {max: 1}, rotX: {min: 0}}")
	theirs := scene("{x: {min: -2, max: 3}}", "{rotY: {max: 1.5}}")
	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v, want a clean merge", res.Conflicts)
	}
	want := scene("{x: {min: -2, max: 3}, rotY: {max: 0.8}}", "{rotY: {max: 1.5}, rotX: {min: 0}}")
	gotYAML, err := sceneformat.Encode(res.Doc)
	if err != nil {
		t.Fatal(err)
	}
	wantYAML, err := sceneformat.Encode(want)
	if err != nil {
		t.Fatal(err)
	}
	if string(gotYAML) != string(wantYAML) {
		t.Errorf("merged:\n%s\nwant:\n%s", gotYAML, wantYAML)
	}

	// Both sides changing the same limit differently conflict on that limit, and the merge keeps ours.
	res, err = sceneformat.Merge(base, scene("{x: {max: 4}}", "{rotY: {max: 1}}"), scene("{x: {max: 5}}", "{}"))
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	var fields []string
	for _, c := range res.Conflicts {
		fields = append(fields, c.Field)
	}
	if !slices.Equal(fields, []string{"limits.x"}) {
		t.Fatalf("conflict fields = %q, want [limits.x]", fields)
	}
	if got := res.Doc.Layers[0].Objects[0].Limits["x"]; *got.Max != 4 {
		t.Errorf("conflicted limit = %v, want ours (max 4)", *got.Max)
	}
	if got := *res.Doc.Overrides["door"].Limits; len(got) != 0 {
		t.Errorf("override limits = %v, want theirs' clearing of the unchanged-on-ours map", got)
	}
}
