package scenemodel

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

// TestDataLayerListsCoverBuilt checks that Built.lists, which SetDataLayer merges loaded entries into and prunes unloaded ones from, covers every exported list of Built whose entries are built on a scene node, so a list added to Built later cannot keep the entries of unloaded objects.
func TestDataLayerListsCoverBuilt(t *testing.T) {
	nodeType := reflect.TypeFor[*scene3d.Node]()
	n := scene3d.NewNode("unloaded")
	var b Built
	bv := reflect.ValueOf(&b).Elem()
	var nodeLists []string
	for i := range bv.NumField() {
		f := bv.Type().Field(i)
		if !f.IsExported() || f.Type.Kind() != reflect.Slice {
			continue
		}
		elemType := f.Type.Elem()
		structType := elemType
		if structType.Kind() == reflect.Pointer {
			structType = structType.Elem()
		}
		if structType.Kind() != reflect.Struct {
			continue
		}
		entry := reflect.New(structType).Elem()
		onNode := false
		for j := range structType.NumField() {
			if sf := structType.Field(j); sf.IsExported() && sf.Type == nodeType {
				entry.Field(j).Set(reflect.ValueOf(n))
				onNode = true
			}
		}
		if !onNode {
			continue
		}
		if elemType.Kind() == reflect.Pointer {
			entry = entry.Addr()
		}
		bv.Field(i).Set(reflect.Append(bv.Field(i), entry))
		nodeLists = append(nodeLists, f.Name)
	}
	if len(nodeLists) == 0 {
		t.Fatal("found no list of Built whose entries are built on a node")
	}
	for _, l := range b.lists() {
		l.removeNodes(map[*scene3d.Node]bool{n: true})
	}
	for _, name := range nodeLists {
		if got := bv.FieldByName(name).Len(); got != 0 {
			t.Errorf("Built.%s keeps an entry of an unloaded node: add it to Built.lists", name)
		}
	}
}
