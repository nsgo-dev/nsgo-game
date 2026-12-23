package editor

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// These tests walk ObjectOverride and LayerOverride by reflection, so a field added to either struct fails them until every editor helper that copies, lists, reverts or empty-checks overrides handles it.

// fillValue sets v and everything below it to non-zero values; depth bounds recursive types.
func fillValue(v reflect.Value, depth int) {
	if depth > 6 {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		fillValue(p.Elem(), depth+1)
		v.Set(p)
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			if !f.IsExported() || f.Tag.Get("yaml") == "-" {
				continue
			}
			fillValue(v.Field(i), depth+1)
		}
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		fillValue(s.Index(0), depth+1)
		v.Set(s)
	case reflect.Array:
		for i := range v.Len() {
			fillValue(v.Index(i), depth+1)
		}
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		k := reflect.New(v.Type().Key()).Elem()
		fillValue(k, depth+1)
		e := reflect.New(v.Type().Elem()).Elem()
		fillValue(e, depth+1)
		m.SetMapIndex(k, e)
		v.Set(m)
	case reflect.Interface:
		if s := reflect.ValueOf("v"); s.Type().AssignableTo(v.Type()) {
			v.Set(s)
		}
	case reflect.String:
		v.SetString("v")
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(1)
	}
}

// yamlName returns the YAML field name of f.
func yamlName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("yaml"), ",")
	return name
}

// eachOverrideField calls fn with a T that sets only one field, once per field of T.
func eachOverrideField[T any](t *testing.T, fn func(f reflect.StructField, one T)) {
	t.Helper()
	typ := reflect.TypeFor[T]()
	for i := range typ.NumField() {
		var one T
		fillValue(reflect.ValueOf(&one).Elem().Field(i), 0)
		fn(typ.Field(i), one)
	}
}

func filledOverride[T any]() T {
	var v T
	fillValue(reflect.ValueOf(&v).Elem(), 0)
	return v
}

// Every field of a layer override, set alone, makes the override non-empty, so setLayerOverrideOnDoc never deletes it.
func TestIsEmptyLayerOverrideSeesEveryField(t *testing.T) {
	if !isEmptyLayerOverride(sceneformat.LayerOverride{}) {
		t.Fatal("zero layer override is not empty")
	}
	eachOverrideField(t, func(f reflect.StructField, lo sceneformat.LayerOverride) {
		if isEmptyLayerOverride(lo) {
			t.Errorf("layer override setting only %s is reported empty", f.Name)
		}
	})
}

// Applying an override that sets one field into a source object sets the object's field of the same name, to the override's value where the types allow comparing them.
func TestApplyObjectOverrideToDocSetsEveryField(t *testing.T) {
	docType := reflect.TypeFor[sceneformat.ObjectDoc]()
	docFields := make(map[string]int, docType.NumField())
	for i := range docType.NumField() {
		docFields[yamlName(docType.Field(i))] = i
	}
	eachOverrideField(t, func(f reflect.StructField, ov sceneformat.ObjectOverride) {
		j, ok := docFields[yamlName(f)]
		if !ok {
			t.Fatalf("ObjectDoc has no field named %q for override field %s", yamlName(f), f.Name)
		}
		var o sceneformat.ObjectDoc
		applyObjectOverrideToDoc(&o, ov)
		got := reflect.ValueOf(o).Field(j)
		want := reflect.ValueOf(ov).FieldByIndex(f.Index)
		switch {
		case got.IsZero():
			t.Errorf("applying an override of %s leaves the object's %s unset", f.Name, docType.Field(j).Name)
		case got.Type() == want.Type() && !reflect.DeepEqual(got.Interface(), want.Interface()),
			want.Kind() == reflect.Pointer && got.Type() == want.Type().Elem() && !reflect.DeepEqual(got.Interface(), want.Elem().Interface()):
			t.Errorf("applying an override of %s sets %v, want %v", f.Name, got.Interface(), want.Interface())
		}
	})
}

// Applying an override shares no memory with it.
func TestApplyObjectOverrideToDocCopies(t *testing.T) {
	ov := sceneformat.ObjectOverride{MorphWeights: &map[string]float32{"smile": 1}, Deform: &[]sceneformat.DeformDoc{{}}}
	var o sceneformat.ObjectDoc
	applyObjectOverrideToDoc(&o, ov)
	(*ov.MorphWeights)["smile"] = 0
	if o.MorphWeights["smile"] != 1 {
		t.Error("the applied morphWeights share the override's map")
	}
	if &o.Deform[0] == &(*ov.Deform)[0] {
		t.Error("the applied deforms share the override's slice")
	}
}

// Empty values that clear a field in sceneformat's own override resolution clear it when an override is applied to a source object.
func TestApplyObjectOverrideToDocClearsFields(t *testing.T) {
	o := sceneformat.ObjectDoc{
		Groups:           []string{"a"},
		VisibilityLayers: []string{"a"},
		MorphWeights:     map[string]float32{"smile": 1},
		NodeMasks:        map[string]sceneformat.NodeMasksDoc{"bulb": {}},
		Subdivide:        &sceneformat.SubdivideDoc{Levels: 2},
		ShaderParams:     &sceneformat.ShaderParamsDoc{Float: map[string]float32{"k": 1}},
	}
	applyObjectOverrideToDoc(&o, sceneformat.ObjectOverride{
		Groups:           &[]string{},
		VisibilityLayers: &[]string{},
		MorphWeights:     &map[string]float32{},
		NodeMasks:        &map[string]sceneformat.NodeMasksDoc{},
		Subdivide:        &sceneformat.SubdivideOverride{},
		ShaderParams:     &sceneformat.ShaderParamsDoc{},
	})
	if o.Groups != nil || o.VisibilityLayers != nil || o.MorphWeights != nil || o.NodeMasks != nil || o.Subdivide != nil || o.ShaderParams != nil {
		t.Errorf("empty override values leave %+v", o)
	}
}

// Merging an override that sets one field into another keeps that field, whichever side sets it.
func TestMergeObjectOverrideKeepsEveryField(t *testing.T) {
	eachOverrideField(t, func(f reflect.StructField, ov sceneformat.ObjectOverride) {
		if got := mergeObjectOverride(sceneformat.ObjectOverride{}, ov); !reflect.DeepEqual(got, ov) {
			t.Errorf("merging an override of %s into an empty one gives %+v", f.Name, got)
		}
		if got := mergeObjectOverride(ov, sceneformat.ObjectOverride{}); !reflect.DeepEqual(got, ov) {
			t.Errorf("merging an empty override into one of %s gives %+v", f.Name, got)
		}
	})
}

// A later override replaces an earlier one's value, and maps merge key by key.
func TestMergeObjectOverrideLayersSource(t *testing.T) {
	dst := sceneformat.ObjectOverride{
		CastShadow: new(sceneformat.CastShadowOff),
		Parameters: map[string]any{"hp": 1, "speed": 2},
		Limits:     map[string]sceneformat.TransformLimit{"x": {Min: sceneformat.Float32(0)}},
	}
	src := sceneformat.ObjectOverride{
		CastShadow: new(sceneformat.CastShadowOnly),
		Parameters: map[string]any{"hp": 3},
		Limits:     map[string]sceneformat.TransformLimit{"y": {Max: sceneformat.Float32(1)}},
	}
	got := mergeObjectOverride(dst, src)
	if *got.CastShadow != sceneformat.CastShadowOnly {
		t.Errorf("castShadow = %q", *got.CastShadow)
	}
	if !reflect.DeepEqual(got.Parameters, map[string]any{"hp": 3, "speed": 2}) {
		t.Errorf("parameters = %v", got.Parameters)
	}
	if len(got.Limits) != 2 {
		t.Errorf("limits = %v", got.Limits)
	}
}

// The override clones merge resolution uses copy every field.
func TestMergeCloneOverridesCopyEveryField(t *testing.T) {
	ov := filledOverride[sceneformat.ObjectOverride]()
	if got := mergeCloneObjectOverride(ov); !reflect.DeepEqual(got, ov) {
		t.Errorf("mergeCloneObjectOverride drops fields: got %+v", got)
	}
	lo := filledOverride[sceneformat.LayerOverride]()
	if got := mergeCloneLayerOverride(lo); !reflect.DeepEqual(got, lo) {
		t.Errorf("mergeCloneLayerOverride drops fields: got %+v", got)
	}
	if got := cloneLayerOverride(lo); !reflect.DeepEqual(got, lo) {
		t.Errorf("cloneLayerOverride drops fields: got %+v", got)
	}
	c := cloneLayerOverride(lo)
	*c.YSortOrigin = 9
	if *lo.YSortOrigin == 9 {
		t.Error("cloneLayerOverride shares ySortOrigin")
	}
}

// Resolving a merge conflict on any override field copies the chosen side's value, or removes the field when that side does not set it.
func TestOverrideConflictFieldsCopyEveryField(t *testing.T) {
	eachOverrideField(t, func(f reflect.StructField, src sceneformat.ObjectOverride) {
		var dst sceneformat.ObjectOverride
		applyObjectOverrideFieldFrom(&dst, &src, yamlName(f))
		if !reflect.DeepEqual(dst, src) {
			t.Errorf("resolving %s for the side that sets it gives %+v", yamlName(f), dst)
		}
		applyObjectOverrideFieldFrom(&dst, &sceneformat.ObjectOverride{}, yamlName(f))
		if !isEmptyObjectOverride(dst) {
			t.Errorf("resolving %s for the side that does not set it gives %+v", yamlName(f), dst)
		}
	})
	eachOverrideField(t, func(f reflect.StructField, src sceneformat.LayerOverride) {
		var dst sceneformat.LayerOverride
		applyLayerOverrideFieldFrom(&dst, &src, yamlName(f))
		if !reflect.DeepEqual(dst, src) {
			t.Errorf("resolving layer %s for the side that sets it gives %+v", yamlName(f), dst)
		}
		applyLayerOverrideFieldFrom(&dst, &sceneformat.LayerOverride{}, yamlName(f))
		if !isEmptyLayerOverride(dst) {
			t.Errorf("resolving layer %s for the side that does not set it gives %+v", yamlName(f), dst)
		}
	})
}

// A conflict below a field with no finer resolution copies the chosen side's whole field; one below limits copies just that property's limit.
func TestOverrideConflictNestedPaths(t *testing.T) {
	src := sceneformat.ObjectOverride{
		CanvasGroup: &sceneformat.CanvasGroupDoc{},
		Limits:      map[string]sceneformat.TransformLimit{"x": {Min: sceneformat.Float32(1)}},
	}
	dst := sceneformat.ObjectOverride{Limits: map[string]sceneformat.TransformLimit{"y": {Max: sceneformat.Float32(2)}}}
	applyObjectOverrideFieldFrom(&dst, &src, "canvasGroup.alpha")
	applyObjectOverrideFieldFrom(&dst, &src, "limits.x.min")
	if dst.CanvasGroup == nil || dst.CanvasGroup == src.CanvasGroup {
		t.Errorf("canvasGroup = %p, src %p", dst.CanvasGroup, src.CanvasGroup)
	}
	if len(dst.Limits) != 2 || *dst.Limits["x"].Min != 1 {
		t.Errorf("limits = %v", dst.Limits)
	}
}

// Every override field, set alone, is listed for the inspector, and reverting each listed key leaves the override empty.
func TestOverrideFieldKeysListEveryField(t *testing.T) {
	eachOverrideField(t, func(f reflect.StructField, ov sceneformat.ObjectOverride) {
		keys := objectOverrideFieldKeys(ov, nil)
		if len(keys) == 0 {
			t.Errorf("an override of %s lists no field", f.Name)
			return
		}
		for _, k := range keys {
			if err := revertObjectOverrideField(&ov, nil, k); err != nil {
				t.Errorf("revert %q: %v", k, err)
			}
		}
		if !isEmptyObjectOverride(ov) {
			t.Errorf("reverting %v leaves %+v", keys, ov)
		}
	})
	eachOverrideField(t, func(f reflect.StructField, lo sceneformat.LayerOverride) {
		keys := layerOverrideFieldKeys(lo)
		if len(keys) == 0 {
			t.Errorf("a layer override of %s lists no field", f.Name)
			return
		}
		for _, k := range keys {
			if err := revertLayerOverrideField(&lo, k); err != nil {
				t.Errorf("revert layer %q: %v", k, err)
			}
		}
		if !isEmptyLayerOverride(lo) {
			t.Errorf("reverting layer %v leaves %+v", keys, lo)
		}
	})
}

// An override that sets a version 4 field raises an older source scene to the current version when it is applied there.
func TestBumpVersionForOverrideSeesVersion4Fields(t *testing.T) {
	for _, ov := range []sceneformat.ObjectOverride{
		{MorphWeights: &map[string]float32{"smile": 1}},
		{CastShadow: new(sceneformat.CastShadowOff)},
		{Layers: sceneformat.Uint32(2)},
		{Terrain: new("terrain.yaml")},
	} {
		doc := &sceneformat.SceneDoc{Version: 3}
		bumpVersionForOverride(doc, ov)
		if doc.Version != sceneformat.CurrentVersion {
			t.Errorf("override %+v leaves version %d", ov, doc.Version)
		}
	}
	doc := &sceneformat.SceneDoc{Version: 3}
	bumpVersionForOverride(doc, sceneformat.ObjectOverride{X: sceneformat.Float32(1)})
	if doc.Version != 3 {
		t.Errorf("an x override raises the version to %d", doc.Version)
	}
}
