package editor

import (
	"reflect"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// TestRayFlagEditsReachOverride checks that editing the path-tracer fields of an inherited object records them in its override, removing its rayVisibility as an empty mapping, since an override cannot take a mapping away.
func TestRayFlagEditsReachOverride(t *testing.T) {
	before := sceneformat.ObjectDoc{ID: "a", RayVisibility: &sceneformat.RayVisibilityDoc{Camera: sceneformat.Bool(false)}, Holdout: true}
	after := sceneformat.ObjectDoc{ID: "a", ShadowCatcher: true}
	var ov sceneformat.ObjectOverride
	applyObjectDocDiffToOverride(&ov, &before, &after)
	want := sceneformat.ObjectOverride{RayVisibility: &sceneformat.RayVisibilityDoc{}, Holdout: sceneformat.Bool(false), ShadowCatcher: sceneformat.Bool(true)}
	if !reflect.DeepEqual(ov, want) {
		t.Errorf("override is %+v", ov)
	}
	ov = sceneformat.ObjectOverride{}
	applyObjectDocDiffToOverride(&ov, &after, &before)
	if !reflect.DeepEqual(ov.RayVisibility, before.RayVisibility) || ov.RayVisibility == before.RayVisibility {
		t.Errorf("rayVisibility override is %+v", ov.RayVisibility)
	}
}
