package anim3d_test

import (
	"slices"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
)

// TestPlayerNodeVisibilityPointer checks that a KHR_node_visibility pointer plays as STEP even from a LINEAR sampler and rests at the node's loaded visibility, 1 for a visible node and 0 for a hidden one, rather than at 0, which would hide a visible node after Stop.
func TestPlayerNodeVisibilityPointer(t *testing.T) {
	node := func(name string, hidden bool) gltf.Node {
		return gltf.Node{Name: name, Parent: -1, Mesh: -1, Skin: -1, Camera: -1, Light: -1, Hidden: hidden, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}
	}
	const shown, hidden = "/nodes/0/extensions/KHR_node_visibility/visible", "/nodes/1/extensions/KHR_node_visibility/visible"
	doc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
		Nodes:  []gltf.Node{node("shown", false), node("hidden", true)},
		Animations: []gltf.Animation{{Name: "blink", Duration: 2, Pointers: []gltf.PointerChannel{
			{Pointer: shown, Interpolation: gltf.InterpolationLinear, Times: []float32{0, 1, 2}, Values: []float32{1, 0, 0}, Stride: 1},
			{Pointer: hidden, Interpolation: gltf.InterpolationLinear, Times: []float32{0, 1, 2}, Values: []float32{0, 1, 1}, Stride: 1},
		}}},
	}
	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	player.SetLoop(false)
	if err := player.PlayByName("blink"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	for _, at := range []struct {
		t             time.Duration
		shown, hidden float32
	}{{0, 1, 0}, {500 * time.Millisecond, 1, 0}, {1500 * time.Millisecond, 0, 1}} {
		player.Seek(at.t)
		if got, ok := player.PointerValue(shown); !ok || !slices.Equal(got, []float32{at.shown}) {
			t.Errorf("%s @%v = %v (%v), want [%v]", shown, at.t, got, ok, at.shown)
		}
		if got, ok := player.PointerValue(hidden); !ok || !slices.Equal(got, []float32{at.hidden}) {
			t.Errorf("%s @%v = %v (%v), want [%v]", hidden, at.t, got, ok, at.hidden)
		}
	}
	rest := map[string][]float32{}
	for _, s := range player.RestPointerPose() {
		rest[s.Pointer] = s.Values
	}
	if !slices.Equal(rest[shown], []float32{1}) || !slices.Equal(rest[hidden], []float32{0}) {
		t.Errorf("rest pointer pose = %v, want %s [1] and %s [0]", rest, shown, hidden)
	}
	player.Stop()
	if got, ok := player.PointerValue(shown); !ok || !slices.Equal(got, []float32{1}) {
		t.Errorf("%s after Stop = %v (%v), want rest [1]", shown, got, ok)
	}
	if got, ok := player.PointerValue(hidden); !ok || !slices.Equal(got, []float32{0}) {
		t.Errorf("%s after Stop = %v (%v), want rest [0]", hidden, got, ok)
	}
}

// TestPlayerNodeVisibilityPointerCubic checks that a KHR_node_visibility pointer keyed with CUBICSPLINE steps through its key values and never reads a tangent, whose 7 would show if it did.
func TestPlayerNodeVisibilityPointerCubic(t *testing.T) {
	const ptr = "/nodes/0/extensions/KHR_node_visibility/visible"
	doc := &gltf.Document{
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "n", Parent: -1, Mesh: -1, Skin: -1, Camera: -1, Light: -1, Rotation: math3d.QuatIdentity(), Scale: math3d.Vec3One()}},
		Animations: []gltf.Animation{{Name: "blink", Duration: 2, Pointers: []gltf.PointerChannel{
			{Pointer: ptr, Interpolation: gltf.InterpolationCubicSpline, Times: []float32{0, 1, 2}, Values: []float32{7, 1, 7, 7, 0, 7, 7, 1, 7}, Stride: 1},
		}}},
	}
	player, err := anim3d.NewPlayer(doc)
	if err != nil {
		t.Fatalf("NewPlayer: %v", err)
	}
	player.SetLoop(false)
	if err := player.PlayByName("blink"); err != nil {
		t.Fatalf("PlayByName: %v", err)
	}
	for _, at := range []struct {
		t    time.Duration
		want float32
	}{{0, 1}, {500 * time.Millisecond, 1}, {1500 * time.Millisecond, 0}, {2 * time.Second, 1}} {
		player.Seek(at.t)
		if got, ok := player.PointerValue(ptr); !ok || !slices.Equal(got, []float32{at.want}) {
			t.Errorf("%s @%v = %v (%v), want [%v]", ptr, at.t, got, ok, at.want)
		}
	}
}
