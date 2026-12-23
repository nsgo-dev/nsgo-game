package anim3d_test

import (
	"errors"
	"math"
	"os"
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
)

// retargetFixture loads one of pkg/cutscene's retarget fixtures: walker.glb, a Mixamo-named T-pose rig with a "walk", or mannequin.glb, a differently named A-pose rig with no animation, each with its bone map.
func retargetFixture(t *testing.T, name string) (*gltf.Document, *anim3d.Rig, *anim3d.BoneMap) {
	t.Helper()
	fsys := os.DirFS("../cutscene/testdata/retarget")
	doc, err := gltf.LoadModelFS(fsys, name+".glb")
	if err != nil {
		t.Fatal(err)
	}
	rig, err := anim3d.NewRig(doc, 0)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile("../cutscene/testdata/retarget/" + name + ".bonemap.yaml")
	if err != nil {
		t.Fatal(err)
	}
	m, err := anim3d.DecodeBoneMap(data)
	if err != nil {
		t.Fatal(err)
	}
	return doc, rig, &m
}

func TestLibraryAddsNamedClipsOnce(t *testing.T) {
	walker, _, _ := retargetFixture(t, "walker")
	var lib anim3d.Library
	if err := lib.AddGLTF(walker); err != nil {
		t.Fatal(err)
	}
	if got := lib.Names(); !slices.Equal(got, []string{"walk"}) {
		t.Fatalf("Names = %v, want [walk]", got)
	}
	if c, ok := lib.Clip("walk"); !ok || c.Duration != time.Second {
		t.Fatalf("Clip(walk) = %v, %v", c, ok)
	}
	if _, ok := lib.Clip("run"); ok {
		t.Fatal("Clip(run) found a clip")
	}
	for name, err := range map[string]error{
		"same file twice": lib.AddGLTF(walker),
		"same name":       lib.Add(&anim3d.Clip{Name: "walk"}),
		"no name":         lib.Add(&anim3d.Clip{}),
		"nil":             lib.Add(nil),
	} {
		if !errors.Is(err, anim3d.ErrLibrary) {
			t.Errorf("%s: error %v, want ErrLibrary", name, err)
		}
	}
	if got := lib.Names(); !slices.Equal(got, []string{"walk"}) {
		t.Fatalf("Names after refused adds = %v, want [walk]", got)
	}
	var none *anim3d.Library
	if _, ok := none.Clip("walk"); ok || none.Names() != nil {
		t.Fatal("a nil library holds clips")
	}
}

// TestGraphPlaysLibraryClipRetargetedOntoItsModel builds an animgraph for the mannequin, whose file has no animations, from a library holding walker.glb's walk retargeted onto the mannequin, and checks that the graph samples the retargeted clip.
func TestGraphPlaysLibraryClipRetargetedOntoItsModel(t *testing.T) {
	walker, walkerRig, walkerMap := retargetFixture(t, "walker")
	mannequin, mannequinRig, mannequinMap := retargetFixture(t, "mannequin")
	var pack anim3d.Library
	if err := pack.AddGLTF(walker); err != nil {
		t.Fatal(err)
	}
	lib, err := pack.Retarget(walkerRig, mannequinRig, walkerMap, mannequinMap, anim3d.RetargetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ag, err := resource.ParseAs[*resource.AnimGraph]([]byte("type: animgraph\nversion: 1\nmodel: mannequin.glb\nroot:\n  layers:\n    - name: base\n      machine:\n        entry: walk\n        states:\n          - name: walk\n            clip: walk\n            loop: true\n"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := anim3d.BuildGraph(ag, mannequin); err == nil {
		t.Fatal("BuildGraph without the library found the walk")
	}
	var wide anim3d.Library
	if err := wide.Add(&anim3d.Clip{Name: "walk", Duration: time.Second, JointCount: len(mannequin.Nodes) + 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := anim3d.BuildGraphWithLibrary(ag, mannequin, &wide); err == nil {
		t.Fatal("BuildGraphWithLibrary took a clip with more joints than the model has nodes")
	}
	g, err := anim3d.BuildGraphWithLibrary(ag, mannequin, lib)
	if err != nil {
		t.Fatal(err)
	}
	walk, _ := lib.Clip("walk")
	pose := g.Update(300 * time.Millisecond)
	thigh, _ := mannequinRig.BoneIndex("thigh_l")
	want := walk.SampleJoint(thigh, 300*time.Millisecond)
	if got := pose.Joints[thigh]; !(1-math.Abs(float64(got.Rot.Dot(want.Rot))) <= 1e-6) {
		t.Fatalf("thigh_l at 300ms = %v, want the retargeted walk's %v", got.Rot, want.Rot)
	}
}
