package cutscene_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/gltf"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

type activationEvent struct {
	id string
	on bool
}

func newLinearAnim(length float32, tracks ...resource.Track) *resource.Animation {
	a := &resource.Animation{Length: length, Tracks: tracks}
	a.Type, a.Version = "animation", 1
	return a
}

func linearTrack(target, property string, length, from, to float32) resource.Track {
	return resource.Track{Target: target, Property: property, Keys: []resource.Key{{Time: 0, Value: from}, {Time: length, Value: to}}}
}

func TestTimelineGLTFClipSeekDrivesModelNodes(t *testing.T) {
	node := scene3d.NewNode("door")
	doc := &gltf.Document{Nodes: []gltf.Node{{Name: "door", Parent: -1, Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}, Rotation: math3d.QuatIdentity()}}, Animations: []gltf.Animation{{Name: "Open", Duration: 2, Channels: []gltf.AnimationChannel{{TargetNode: 0, Path: gltf.PathTranslation, Interpolation: gltf.InterpolationLinear, Times: []float32{0, 2}, Values: []float32{0, 0, 0, 2, 0, 0}, Stride: 3}}}}}
	built := &scenemodel.Built{Nodes3D: sceneformat.Nodes3D{Objects: map[string]*scene3d.Node{"hero": node}}, Models: map[string]*scenemodel.Model{"hero": {Doc: doc, Nodes: []*scene3d.Node{node}}}}
	c, err := cutscene.Parse([]byte("version: 2\nkind: timeline\nlength: 3s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - start: 0s\n        duration: 2s\n        gltfClip: Open\n"))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(time.Second)
	if got := node.Local.Pos.X; math.Abs(float64(got-1)) > 1e-5 {
		t.Fatalf("node x at 1s = %v, want 1", got)
	}
	tl.Seek(3 * time.Second)
	if got := node.Local.Pos.X; math.Abs(float64(got)) > 1e-5 {
		t.Fatalf("node x after end = %v, want rest 0", got)
	}
}

// The repro from the issue: a 3D timeline's animation track on rotZ turns the target node and its activation track shows and hides the target node, after Seek and during Update.
func TestTimeline3DAnimationAndActivationTracksDriveNodes(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 4s
tracks:
  - id: spin
    name: spin
    kind: animation
    target: crank
    clips:
      - {id: c1, start: 0s, duration: 4s, animation: anims/spin.anim.yaml, hold: true}
  - id: show
    name: show
    kind: activation
    target: lamp
    clips:
      - {id: c2, start: 1s, duration: 1s}
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	nodes := map[string]*scene3d.Node{"crank": scene3d.NewNode("crank"), "lamp": scene3d.NewNode("lamp")}
	anim := newLinearAnim(4, linearTrack("", "rotZ", 4, 0, math.Pi))
	var events []activationEvent
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Node: func(id string) *scene3d.Node { return nodes[id] },
			Doc: &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world",
				Objects: []sceneformat.ObjectDoc{{ID: "crank", Mesh: "box"}, {ID: "lamp", Mesh: "box"}}}}},
		},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
		OnActivation:  func(id string, on bool) { events = append(events, activationEvent{id, on}) },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	if active, ok := tl.ObjectActive("lamp"); !ok || !active {
		t.Fatalf("initial ObjectActive(lamp) = %v, %v, want true, true", active, ok)
	}

	zAxis := math3d.Vec3{Z: 1}
	tl.Seek(1500 * time.Millisecond)
	assertQuatNear(t, "crank rot at 1.5s", nodes["crank"].WorldTransform().Rot, math3d.QuatFromAxisAngle(zAxis, math.Pi*1.5/4), 1e-4)

	for _, step := range []struct {
		at   time.Duration
		want bool
	}{{500 * time.Millisecond, false}, {1500 * time.Millisecond, true}, {3 * time.Second, false}} {
		tl.Seek(step.at)
		if active, ok := tl.ObjectActive("lamp"); !ok || active != step.want {
			t.Fatalf("ObjectActive(lamp) at %v = %v, %v, want %v, true", step.at, active, ok, step.want)
		}
		if got := nodes["lamp"].Visible; got != step.want {
			t.Fatalf("lamp.Visible at %v = %v, want %v", step.at, got, step.want)
		}
	}
	want := []activationEvent{{"lamp", false}, {"lamp", true}, {"lamp", false}}
	if len(events) != len(want) {
		t.Fatalf("OnActivation events after Seek = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("OnActivation events after Seek = %v, want %v", events, want)
		}
	}

	// Reset restores the initial transform and visibility, then Update drives the same tracks.
	tl.Reset()
	assertQuatNear(t, "crank rot after Reset", nodes["crank"].Local.Rot, math3d.QuatIdentity(), 1e-6)
	if !nodes["lamp"].Visible {
		t.Fatal("lamp hidden after Reset, want the initial visibility")
	}
	events = nil
	tl.Play()
	if nodes["lamp"].Visible {
		t.Fatal("lamp visible at 0s after Play, want hidden outside its clip")
	}
	for range 3 {
		tl.Update(500 * time.Millisecond)
	}
	assertQuatNear(t, "crank rot at 1.5s via Update", nodes["crank"].Local.Rot, math3d.QuatFromAxisAngle(zAxis, math.Pi*1.5/4), 1e-4)
	if !nodes["lamp"].Visible {
		t.Fatal("lamp hidden at 1.5s via Update, want visible inside its clip")
	}
	for tl.Playing() {
		tl.Update(500 * time.Millisecond)
	}
	assertQuatNear(t, "crank rot at end with hold", nodes["crank"].Local.Rot, math3d.QuatFromAxisAngle(zAxis, math.Pi), 1e-4)
	if nodes["lamp"].Visible {
		t.Fatal("lamp visible at end, want hidden after its clip")
	}
	want = []activationEvent{{"lamp", false}, {"lamp", true}, {"lamp", false}}
	if len(events) != len(want) {
		t.Fatalf("OnActivation events during Update = %v, want %v", events, want)
	}
	for i := range want {
		if events[i] != want[i] {
			t.Fatalf("OnActivation events during Update = %v, want %v", events, want)
		}
	}
}

// Animation tracks drive a node with no scene object, keep the axes they do not animate, blend with easeIn, and restore the node after a clip without hold.
func TestTimeline3DAnimationTrackChannelsHoldAndEase(t *testing.T) {
	const doc = `version: 2
kind: timeline
length: 4s
tracks:
  - id: lift
    name: lift
    kind: animation
    target: door
    clips:
      - {id: c1, start: 1s, duration: 2s, animation: anims/lift.anim.yaml, easeIn: 1s}
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	door := scene3d.NewNode("door")
	tilt := math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.5)
	door.Local = math3d.Transform{Pos: math3d.Vec3{X: 1, Y: 2, Z: 3}, Rot: tilt, Scale: math3d.Vec3{X: 1, Y: 1, Z: 1}}
	initial := door.Local
	anim := newLinearAnim(2,
		linearTrack("", "posZ", 2, 3, 7),
		linearTrack("", "rotZ", 2, 0, 1),
		linearTrack("", "scaleY", 2, 1, 3),
	)
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Node: func(id string) *scene3d.Node {
				if id == "door" {
					return door
				}
				return nil
			},
		},
		LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil },
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// At 2s the clip is at local 1s, past its 1s easeIn, so the animation applies at full weight: posZ 5, rotZ 0.5, scaleY 2, with x, y, the X tilt and the other scales kept.
	tl.Seek(2 * time.Second)
	assertVec3Near(t, "door pos at 2s", door.Local.Pos, math3d.Vec3{X: 1, Y: 2, Z: 5}, 1e-4)
	assertQuatNear(t, "door rot at 2s", door.Local.Rot, math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.5).Mul(tilt), 1e-4)
	assertVec3Near(t, "door scale at 2s", door.Local.Scale, math3d.Vec3{X: 1, Y: 2, Z: 1}, 1e-4)

	// At 1.5s the clip is at local 0.5s, half way through its linear easeIn, so posZ blends half way from 3 to the sampled 4.
	tl.Seek(1500 * time.Millisecond)
	assertVec3Near(t, "door pos at 1.5s", door.Local.Pos, math3d.Vec3{X: 1, Y: 2, Z: 3.5}, 1e-4)

	// Without hold the node returns to its initial transform after the clip, and Seek back gives the same pose again.
	tl.Seek(3500 * time.Millisecond)
	if !door.Local.ApproxEqual(initial, 1e-5) {
		t.Fatalf("door after the clip = %+v, want initial %+v", door.Local, initial)
	}
	tl.Seek(2 * time.Second)
	assertVec3Near(t, "door pos at 2s again", door.Local.Pos, math3d.Vec3{X: 1, Y: 2, Z: 5}, 1e-4)
	tl.Reset()
	if !door.Local.ApproxEqual(initial, 1e-5) {
		t.Fatalf("door after Reset = %+v, want initial %+v", door.Local, initial)
	}
}
