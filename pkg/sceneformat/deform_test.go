package sceneformat

import (
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

func deformScene(version int, objs ...ObjectDoc) *SceneDoc {
	return &SceneDoc{Version: version, Layers: []LayerDoc{{Name: "l", Objects: objs}}}
}

func TestDeformValidation(t *testing.T) {
	twist := []DeformDoc{{Kind: DeformTwist, Axis: "y", Angle: 90, Slices: 4}}
	nan := float32(math.NaN())
	for _, tc := range []struct {
		name  string
		doc   *SceneDoc
		field string // empty when the scene is valid
	}{
		{"mesh", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: twist}), ""},
		{"model mesh", deformScene(4, ObjectDoc{ID: "o", Model: "m.glb", ModelMesh: "Body", Deform: twist}), ""},
		{"csg primitive root", deformScene(4, ObjectDoc{ID: "o", CSG: &CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}}, Deform: twist}), ""},
		{"csg combiner root", deformScene(4, ObjectDoc{ID: "o", CSG: &CSGDoc{}, Deform: twist, Children: []ObjectDoc{{ID: "a", CSG: &CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}}}}}), ""},
		{"all fields", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTaper, Axis: "x", Factor: -1, Limits: &[2]float32{0, 1}, Slices: 256}, {Kind: DeformBend, Axis: "z", Angle: -30}}}), ""},
		{"version 3", deformScene(3, ObjectDoc{ID: "o", Mesh: "box", Deform: twist}), "layers.0.objects.0.deform"},
		{"kind", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: "wave"}}}), "layers.0.objects.0.deform.0.kind"},
		{"axis", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTwist, Axis: "w"}}}), "layers.0.objects.0.deform.0.axis"},
		{"angle", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTwist, Angle: nan}}}), "layers.0.objects.0.deform.0.angle"},
		{"factor", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTaper, Factor: -1.5}}}), "layers.0.objects.0.deform.0.factor"},
		{"slices", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTwist, Slices: 257}}}), "layers.0.objects.0.deform.0.slices"},
		{"limits order", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTwist, Limits: &[2]float32{0.8, 0.2}}}}), "layers.0.objects.0.deform.0.limits"},
		{"limits range", deformScene(4, ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTwist, Limits: &[2]float32{0, 1.5}}}}), "layers.0.objects.0.deform.0.limits"},
		{"no geometry", deformScene(4, ObjectDoc{ID: "o", Deform: twist}), "layers.0.objects.0.deform"},
		{"grid map", deformScene(4, ObjectDoc{ID: "o", GridMap: "g.gridmap.yaml", Deform: twist}), "layers.0.objects.0.deform"},
		{"terrain", deformScene(4, ObjectDoc{ID: "o", Terrain: "t.terrain.yaml", Deform: twist}), "layers.0.objects.0.deform"},
		{"model node", deformScene(4, ObjectDoc{ID: "o", Model: "m.glb", ModelNode: "Root", Deform: twist}), "layers.0.objects.0.deform"},
		{"whole model", deformScene(4, ObjectDoc{ID: "o", Model: "m.glb", Deform: twist}), "layers.0.objects.0.deform"},
		{"csg operand", deformScene(4, ObjectDoc{ID: "o", CSG: &CSGDoc{}, Children: []ObjectDoc{{ID: "a", CSG: &CSGDoc{Shape: "box", Size: [3]float32{1, 1, 1}}, Deform: twist}}}), "layers.0.objects.0.children.0.deform"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := Validate(tc.doc)
			if tc.field == "" {
				if err != nil {
					t.Fatalf("Validate: %v", err)
				}
				return
			}
			var fe *FieldError
			if !errors.As(err, &fe) {
				t.Fatalf("Validate = %v, want a *FieldError at %s", err, tc.field)
			}
			if got := strings.Join(fe.Path, "."); got != tc.field {
				t.Fatalf("error path %s, want %s (%v)", got, tc.field, err)
			}
		})
	}
}

func TestDeformRoundTrip(t *testing.T) {
	src := `version: 4
layers:
  - name: l
    objects:
      - id: o
        mesh: box
        deform:
          - kind: twist
            axis: "y"
            angle: 90
            slices: 32
          - kind: taper
            factor: -0.5
            limits: [0.25, 1]
`
	doc, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := doc.Layers[0].Objects[0].Deform
	if len(got) != 2 || got[0].Angle != 90 || got[1].Limits == nil || *got[1].Limits != [2]float32{0.25, 1} {
		t.Fatalf("parsed deform %+v", got)
	}
	out, err := Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	again, err := Parse(out)
	if err != nil {
		t.Fatalf("Parse(Encode): %v", err)
	}
	out2, err := Encode(again)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != string(out2) {
		t.Fatalf("round trip changed the file:\n%s\n---\n%s", out, out2)
	}
	if _, err := Parse([]byte(strings.Replace(src, "slices: 32", "slices: 32\n            wobble: 1", 1))); err == nil {
		t.Fatal("unknown deform field accepted")
	}
}

func TestDeformOverrideAndCloneIsolation(t *testing.T) {
	limits := [2]float32{0, 0.5}
	ov := ObjectOverride{Deform: &[]DeformDoc{{Kind: DeformBend, Angle: 45, Limits: &limits}}}
	var o ObjectDoc
	ov.applyTo(&o)
	if len(o.Deform) != 1 || o.Deform[0].Angle != 45 {
		t.Fatalf("applyTo deform %+v", o.Deform)
	}
	o.Deform[0].Angle = 10
	o.Deform[0].Limits[1] = 0.9
	if (*ov.Deform)[0].Angle != 45 || limits[1] != 0.5 {
		t.Fatal("applyTo shares the override's deform data")
	}

	src := ObjectDoc{ID: "o", Mesh: "box", Deform: []DeformDoc{{Kind: DeformTwist, Limits: &[2]float32{0, 1}}}}
	c := src.Clone()
	c.Deform[0].Kind = DeformTaper
	c.Deform[0].Limits[0] = 0.5
	if src.Deform[0].Kind != DeformTwist || src.Deform[0].Limits[0] != 0 {
		t.Fatal("Clone shares deform data with the original")
	}

	ovs := cloneOverrides(map[string]ObjectOverride{"o": ov})
	(*ovs["o"].Deform)[0].Limits[0] = 0.3
	if limits[0] != 0 {
		t.Fatal("cloneOverrides shares deform limits")
	}

	empty := ObjectOverride{Deform: &[]DeformDoc{}}
	o = src.Clone()
	empty.applyTo(&o)
	if len(o.Deform) != 0 {
		t.Fatalf("an empty override list left %+v", o.Deform)
	}
}

func TestDeformOverrideVersion(t *testing.T) {
	ov := ObjectOverride{Deform: &[]DeformDoc{{Kind: DeformTwist, Angle: 10}}}
	for _, version := range []int{3, 4} {
		err := validateOverrides(version, nil, "scene", map[string]ObjectOverride{"o": ov})
		if (err == nil) != (version == 4) {
			t.Errorf("version %d: validateOverrides = %v", version, err)
		}
	}
	bad := ObjectOverride{Deform: &[]DeformDoc{{Kind: "wave"}}}
	if err := validateOverrides(4, nil, "scene", map[string]ObjectOverride{"o": bad}); err == nil {
		t.Error("an override with an unknown deform kind was accepted")
	}
	if !slices.Equal(*cloneDeformsPtr(&[]DeformDoc{}), []DeformDoc{}) || cloneDeformsPtr(nil) != nil {
		t.Error("cloneDeformsPtr does not keep nil and empty apart")
	}
}

func TestDeformMerge(t *testing.T) {
	scene := func(ds []DeformDoc, ov *[]DeformDoc) *SceneDoc {
		o := ObjectDoc{ID: "o", Mesh: "box", Deform: ds}
		inst := ObjectDoc{ID: "i", Scene: "scenes/p.scene.yaml"}
		if ov != nil {
			inst.Overrides = map[string]ObjectOverride{"c": {Deform: ov}}
		}
		return deformScene(4, o, inst)
	}
	twist := []DeformDoc{{Kind: DeformTwist, Angle: 10}}
	bend := []DeformDoc{{Kind: DeformBend, Angle: 20}}
	taper := []DeformDoc{{Kind: DeformTaper, Factor: -0.5}}

	res, err := Merge(scene(twist, &twist), scene(twist, &twist), scene(bend, &bend))
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("one-sided change conflicted: %+v", res.Conflicts)
	}
	objs := res.Doc.Layers[0].Objects
	if objs[0].Deform[0].Kind != DeformBend || (*objs[1].Overrides["c"].Deform)[0].Kind != DeformBend {
		t.Fatalf("theirs' change not taken: %+v / %+v", objs[0].Deform, objs[1].Overrides["c"].Deform)
	}

	res, err = Merge(scene(twist, &twist), scene(bend, &bend), scene(taper, &taper))
	if err != nil {
		t.Fatal(err)
	}
	var fields []string
	for _, c := range res.Conflicts {
		fields = append(fields, c.Field)
	}
	if len(res.Conflicts) != 2 || !slices.ContainsFunc(fields, func(f string) bool { return strings.HasSuffix(f, "deform") && f != "deform" }) || !slices.Contains(fields, "deform") {
		t.Fatalf("conflicts on fields %v, want one for the object's deform and one for the override's", fields)
	}
	if res.Doc.Layers[0].Objects[0].Deform[0].Kind != DeformBend {
		t.Fatal("a conflict did not keep ours")
	}
}
