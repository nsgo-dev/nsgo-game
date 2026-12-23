package editor

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// Every field of an object override, set alone, makes the override non-empty, so setOverrideOnDoc never deletes an override that only sets a field isEmptyObjectOverride forgot.
func TestIsEmptyObjectOverrideSeesEveryField(t *testing.T) {
	if !isEmptyObjectOverride(sceneformat.ObjectOverride{}) {
		t.Fatal("zero override is not empty")
	}
	typ := reflect.TypeFor[sceneformat.ObjectOverride]()
	for i := range typ.NumField() {
		f := typ.Field(i)
		var ov sceneformat.ObjectOverride
		v := reflect.ValueOf(&ov).Elem().Field(i)
		switch f.Type.Kind() {
		case reflect.Pointer:
			v.Set(reflect.New(f.Type.Elem()))
		case reflect.Map:
			m := reflect.MakeMap(f.Type)
			m.SetMapIndex(reflect.New(f.Type.Key()).Elem(), reflect.New(f.Type.Elem()).Elem())
			v.Set(m)
		case reflect.Slice:
			v.Set(reflect.MakeSlice(f.Type, 1, 1))
		default:
			t.Fatalf("field %s has unhandled kind %s", f.Name, f.Type.Kind())
		}
		if isEmptyObjectOverride(ov) {
			t.Errorf("override setting only %s is reported empty", f.Name)
		}
	}
}

// An override that only sets nodeMasks survives setOverrideOnDoc.
func TestSetOverrideOnDocKeepsNodeMasksOnlyOverride(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Inherits: "base.scene.yaml"}
	info := ObjectOverrideInfo{ID: "lamp", Origin: ObjectInherited, Key: "lamp"}
	masks := map[string]sceneformat.NodeMasksDoc{"bulb": {LightMask: sceneformat.Uint32(2)}}
	setOverrideOnDoc(doc, info, sceneformat.ObjectOverride{NodeMasks: &masks}, true, true)
	got, ok := doc.Overrides["lamp"]
	if !ok || got.NodeMasks == nil || !reflect.DeepEqual(*got.NodeMasks, masks) {
		t.Fatalf("override is %+v (present %v)", got, ok)
	}
}

// Editing an inherited object's nodeMasks records them in its override, a removed map as an empty one, since an empty map is how an override clears them.
func TestNodeMasksEditsReachOverride(t *testing.T) {
	before := sceneformat.ObjectDoc{ID: "lamp", Model: "lamp.gltf"}
	after := before.Clone()
	after.NodeMasks = map[string]sceneformat.NodeMasksDoc{"bulb": {ShadowMask: sceneformat.Uint32(4)}}
	var ov sceneformat.ObjectOverride
	applyObjectDocDiffToOverride(&ov, &before, &after)
	if ov.NodeMasks == nil || !reflect.DeepEqual(*ov.NodeMasks, after.NodeMasks) {
		t.Fatalf("nodeMasks override is %+v", ov.NodeMasks)
	}
	if (*ov.NodeMasks)["bulb"].ShadowMask == after.NodeMasks["bulb"].ShadowMask {
		t.Error("nodeMasks override shares the edited object's mask pointer")
	}
	ov = sceneformat.ObjectOverride{}
	applyObjectDocDiffToOverride(&ov, &after, &before)
	if ov.NodeMasks == nil || len(*ov.NodeMasks) != 0 {
		t.Errorf("clearing nodeMasks gives override %+v", ov.NodeMasks)
	}
}

// Changing an object's nodeMasks changes lookKey3D, so the viewport rebuilds the model with the new masks.
func TestLookKey3DTracksNodeMasks(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "lamp", Model: "lamp.gltf"}}}},
	}
	key, comparable := lookKey3D(doc)
	if !comparable {
		t.Fatal("key is not comparable")
	}
	doc.Layers[0].Objects[0].NodeMasks = map[string]sceneformat.NodeMasksDoc{"bulb": {LightMask: sceneformat.Uint32(2)}}
	masked, _ := lookKey3D(doc)
	if masked == key {
		t.Fatal("adding nodeMasks leaves lookKey3D unchanged")
	}
	doc.Layers[0].Objects[0].NodeMasks["bulb"] = sceneformat.NodeMasksDoc{LightMask: sceneformat.Uint32(4)}
	if changed, _ := lookKey3D(doc); changed == masked {
		t.Error("changing a node's lightMask leaves lookKey3D unchanged")
	}
}

// An object that sets nodeMasks uses a version 4 feature, so editing it upgrades an older scene.
func TestUsesScene3DFeaturesSeesNodeMasks(t *testing.T) {
	o := sceneformat.ObjectDoc{ID: "lamp", Model: "lamp.gltf", NodeMasks: map[string]sceneformat.NodeMasksDoc{"bulb": {LightMask: sceneformat.Uint32(2)}}}
	if !usesScene3DFeatures(&o) {
		t.Error("nodeMasks is not seen as a version 4 feature")
	}
}
