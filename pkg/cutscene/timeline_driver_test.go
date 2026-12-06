package cutscene_test

import (
	"errors"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/expr"
	"github.com/nsgo-dev/game/pkg/loaderr"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
)

// cartRollCutscene is the issue's repro: an animation track rolls the cart's x from -3 to 3 over 4s, and two held drivers keep the wheel under the cart and spin it by -cart.x / 0.5.
const cartRollCutscene = `version: 2
kind: timeline
length: 4s
tracks:
  - id: roll
    kind: animation
    target: cart
    clips:
      - {start: 0s, duration: 4s, animation: roll.yaml, hold: true}
  - id: wheel_follow
    kind: driver
    target: wheel
    property: x
    expr: "cart.x"
    clips:
      - {start: 0s, duration: 4s, hold: true}
  - id: wheel_spin
    kind: driver
    target: wheel
    property: rotZ
    expr: "-cart.x / 0.5"
    clips:
      - {start: 0s, duration: 4s, hold: true}
`

func cartRollLoader() func(string) (*resource.Animation, error) {
	return additiveLoader(map[string]*resource.Animation{"roll.yaml": newLinearAnim(4, linearTrack("cart", "x", 4, -3, 3))})
}

func cartSceneDoc(mesh bool) *sceneformat.SceneDoc {
	sx, sy, sz := float32(1.6), float32(0.5), float32(0.2)
	objs := []sceneformat.ObjectDoc{
		{ID: "cart", Y: 0.75, ScaleX: &sx, ScaleY: &sy},
		{ID: "wheel", Y: 0.5, PosZ: 0.6, RotX: 1.5708, ScaleY: &sz},
	}
	if mesh {
		objs[0].Mesh, objs[1].Mesh = "box", "cylinder"
	}
	return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Name: "Cart", Layers: []sceneformat.LayerDoc{{Name: "level", Objects: objs}}}
}

func driverNear(a, b float32) bool { return math.Abs(float64(a-b)) <= 1e-5 }

func TestDriverTrackCartRepro2D(t *testing.T) {
	doc := cartSceneDoc(false)
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, cartRollCutscene), cutscene.TimelineTarget{Doc: doc, LoadAnimation: cartRollLoader()})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	cart, wheel := findObject(doc, "cart"), findObject(doc, "wheel")
	for _, at := range []time.Duration{0, time.Second, 2500 * time.Millisecond, 4 * time.Second} {
		tl.Seek(at)
		if !driverNear(wheel.X, cart.X) || !driverNear(wheel.RotZ, -cart.X/0.5) {
			t.Fatalf("at %v: wheel x %v rotZ %v, cart x %v", at, wheel.X, wheel.RotZ, cart.X)
		}
	}
	if !driverNear(cart.X, 3) {
		t.Fatalf("cart x at 4s = %v, want 3", cart.X)
	}
}

func TestDriverTrackCartRepro3D(t *testing.T) {
	built, err := scenemodel.Build(cartSceneDoc(true), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, cartRollCutscene), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}, LoadAnimation: cartRollLoader()})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	for _, at := range []time.Duration{0, time.Second, 2500 * time.Millisecond, 4 * time.Second} {
		tl.Seek(at)
		cartX := float32(-3 + 6*at.Seconds()/4)
		cartNode, wheelNode := built.Objects["cart"].Local, built.Objects["wheel"].Local
		if !driverNear(cartNode.Pos.X, cartX) {
			t.Fatalf("cart node x at %v = %v, want %v", at, cartNode.Pos.X, cartX)
		}
		sy := float32(0.2)
		want := sceneformat.ObjectLocalTransform3D(&sceneformat.ObjectDoc{X: cartX, Y: 0.5, PosZ: 0.6, RotX: 1.5708, RotZ: -cartX / 0.5, ScaleY: &sy})
		if !wheelNode.ApproxEqual(want, 1e-5) {
			t.Fatalf("wheel node at %v = %+v, want %+v", at, wheelNode, want)
		}
	}
}

func TestDriverTrackChainRunsInDependencyOrder(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "a", X: 1}, {ID: "b"}, {ID: "c"}}}}}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 1s
tracks:
  - {kind: driver, target: c, property: x, expr: "b.x * 2", clips: [{start: 0s, duration: 1s, hold: true}]}
  - {kind: driver, target: b, property: x, expr: "a.x + 1", clips: [{start: 0s, duration: 1s, hold: true}]}
`), cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)
	if b, c := findObject(doc, "b").X, findObject(doc, "c").X; b != 2 || c != 4 {
		t.Fatalf("b.x, c.x = %v, %v, want 2, 4", b, c)
	}
}

func TestDriverTrackSelfLayersOverAnimation(t *testing.T) {
	doc := cartSceneDoc(false)
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 4s
tracks:
  - {kind: animation, target: cart, clips: [{start: 0s, duration: 4s, animation: roll.yaml, hold: true}]}
  - {kind: driver, target: cart, property: x, expr: "self + 0.5 * sin(t * pi)", clips: [{start: 0s, duration: 4s, hold: true}]}
`), cutscene.TimelineTarget{Doc: doc, LoadAnimation: cartRollLoader()})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)
	if got, want := findObject(doc, "cart").X, float32(-3+0.75+0.5); !driverNear(got, want) {
		t.Fatalf("cart.x = %v, want %v", got, want)
	}
}

func TestDriverTrackEaseAndHold(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "box", X: 2}}}}}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 3s
tracks:
  - {kind: driver, target: box, property: x, expr: "10", clips: [{start: 0s, duration: 2s, easeIn: 1s, easeOut: 1s, easing: linear}]}
`), cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	box := findObject(doc, "box")
	for _, tc := range []struct {
		at   time.Duration
		want float32
	}{{250 * time.Millisecond, 4}, {time.Second, 10}, {1500 * time.Millisecond, 6}, {2500 * time.Millisecond, 2}} {
		tl.Seek(tc.at)
		if !driverNear(box.X, tc.want) {
			t.Fatalf("box.x at %v = %v, want %v", tc.at, box.X, tc.want)
		}
	}
}

func TestDriverTrackSeekMatchesSteppingAndResetRestores(t *testing.T) {
	text := `version: 2
kind: timeline
length: 2s
tracks:
  - {kind: driver, target: wheel, property: rotZ, expr: "self + t", clips: [{start: 0s, duration: 2s, easeIn: 500ms, hold: true}]}
`
	stepDoc, seekDoc := cartSceneDoc(false), cartSceneDoc(false)
	stepped, err := cutscene.NewTimelinePlayer(parseCutscene(t, text), cutscene.TimelineTarget{Doc: stepDoc})
	if err != nil {
		t.Fatal(err)
	}
	seeker, err := cutscene.NewTimelinePlayer(parseCutscene(t, text), cutscene.TimelineTarget{Doc: seekDoc})
	if err != nil {
		t.Fatal(err)
	}
	stepped.Play()
	const frame = 16 * time.Millisecond
	for at := frame; at <= 2*time.Second; at += frame {
		stepped.Update(frame)
		seeker.Seek(at)
		if got, want := findObject(stepDoc, "wheel").RotZ, findObject(seekDoc, "wheel").RotZ; got != want {
			t.Fatalf("at %v Update gives rotZ %v, Seek gives %v", at, got, want)
		}
	}
	seeker.Seek(1300 * time.Millisecond)
	seeker.Seek(300 * time.Millisecond)
	fresh := cartSceneDoc(false)
	freshTL, err := cutscene.NewTimelinePlayer(parseCutscene(t, text), cutscene.TimelineTarget{Doc: fresh})
	if err != nil {
		t.Fatal(err)
	}
	freshTL.Seek(300 * time.Millisecond)
	if got, want := findObject(seekDoc, "wheel").RotZ, findObject(fresh, "wheel").RotZ; got != want {
		t.Fatalf("Seek after scrubbing gives rotZ %v, fresh Seek gives %v", got, want)
	}
	seeker.Reset()
	if got := findObject(seekDoc, "wheel").RotZ; got != 0 {
		t.Fatalf("rotZ after Reset = %v, want 0", got)
	}
}

func TestDriverTrackRuntimeErrorLeavesChannelUndriven(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "box", X: 2}}}}}
	var errs []error
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 1s
tracks:
  - {kind: driver, target: box, property: x, expr: "1 / (t - t)", clips: [{start: 0s, duration: 1s}]}
`), cutscene.TimelineTarget{Doc: doc, OnDriverError: func(track int, err error) {
		if track != 0 {
			t.Errorf("track = %d, want 0", track)
		}
		errs = append(errs, err)
	}})
	if err != nil {
		t.Fatal(err)
	}
	tl.Play()
	for range 3 {
		tl.Update(100 * time.Millisecond)
	}
	if got := findObject(doc, "box").X; got != 2 {
		t.Fatalf("box.x = %v, want undriven 2", got)
	}
	if len(errs) != 1 || !errors.Is(errs[0], expr.ErrDivisionByZero) {
		t.Fatalf("errors = %v, want one division by zero", errs)
	}
	tl.Reset()
	tl.Seek(500 * time.Millisecond)
	if len(errs) != 2 {
		t.Fatalf("errors after Reset = %d, want the error reported again", len(errs))
	}
}

func TestDriverTrackBindingErrors(t *testing.T) {
	doc := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "a"}, {ID: "b"}, {ID: "c"}, {ID: "front-hub"}}}}}
	}
	clip := "clips: [{start: 0s, duration: 1s}]"
	for _, tc := range []struct {
		name, tracks, field, msg string
	}{
		{"unknown object", `{kind: driver, target: a, property: x, expr: "ghost.x", ` + clip + `}`, "tracks[0].expr", `no object "ghost"`},
		{"unknown channel", `{kind: driver, target: a, property: x, expr: "b.size", ` + clip + `}`, "tracks[0].expr", `unknown channel "size"`},
		{"bare name", `{kind: driver, target: a, property: x, expr: "speed", ` + clip + `}`, "tracks[0].expr", `unknown variable "speed"`},
		{"missing component", `{kind: driver, target: a, property: x, expr: "b.health.hp", ` + clip + `}`, "tracks[0].expr", `no numeric channel "health.hp"`},
		{"alias object", `{kind: driver, target: a, property: x, expr: "hub", vars: {hub: ghost.rotY}, ` + clip + `}`, "tracks[0].vars.hub", `no object "ghost"`},
		{"non-number", `{kind: driver, target: a, property: x, expr: "b.x > 1", ` + clip + `}`, "tracks[0].expr", "want number"},
		{"unknown function", `{kind: driver, target: a, property: x, expr: "cbrt(b.x)", ` + clip + `}`, "tracks[0].expr", `unknown function "cbrt"`},
		{"missing target", `{kind: driver, target: ghost, property: x, expr: "1", ` + clip + `}`, "tracks[0].target", `no driver target "ghost"`},
		{"light parameter", `{kind: driver, target: a, property: light.intensity, expr: "1", ` + clip + `}`, "tracks[0].property", "light or camera"},
		{"two-track cycle", `{id: ab, kind: driver, target: a, property: x, expr: "b.x", ` + clip + `}
  - {id: ba, kind: driver, target: b, property: x, expr: "a.x", ` + clip + `}`, "tracks[0].expr", "track 0 (ab) -> track 1 (ba) -> track 0 (ab)"},
		{"three-track cycle", `{id: ab, kind: driver, target: a, property: x, expr: "b.x", ` + clip + `}
  - {id: bc, kind: driver, target: b, property: x, expr: "c.x", ` + clip + `}
  - {id: ca, kind: driver, target: c, property: x, expr: "hub + a.x", vars: {hub: front-hub.rotY}, ` + clip + `}`, "tracks[0].expr", "track 0 (ab) -> track 1 (bc) -> track 2 (ca) -> track 0 (ab)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := parseCutscene(t, "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - "+tc.tracks+"\n")
			_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc()})
			if err == nil {
				t.Fatal("NewTimelinePlayer accepted the driver")
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != tc.field || !strings.Contains(err.Error(), tc.msg) {
				t.Fatalf("err = %v (field %+v), want %q at %s", err, le, tc.msg, tc.field)
			}
			if tc.name == "missing component" {
				return
			}
			objects := map[string]bool{"a": true, "b": true, "c": true, "front-hub": true}
			cerr := cutscene.CheckDriverTracks(c, func(id string) bool { return objects[id] })
			if cerr == nil || cerr.Error() != err.Error() {
				t.Fatalf("CheckDriverTracks = %v, want %v", cerr, err)
			}
		})
	}
}

func TestDriverTrackMovesIKGoalInTheSameFrame(t *testing.T) {
	built := buildIKRig(t)
	tl := newIKPlayer(t, `version: 2
kind: timeline
length: 2s
tracks:
  - {kind: ik, upper: hip, lower: knee, end: ankle, clips: [{start: 0s, duration: 2s, target: goal, pole: [0, 0.5, 2]}]}
  - {kind: driver, target: goal, property: x, expr: "0.3 - 0.3 * t", clips: [{start: 0s, duration: 2s, hold: true}]}
`, built)
	for _, at := range []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond} {
		tl.Seek(at)
		goal := worldPos(built.Objects["goal"])
		if want := float32(0.3 - 0.3*at.Seconds()); !driverNear(goal.X, want) {
			t.Fatalf("goal x at %v = %v, want %v", at, goal.X, want)
		}
		assertVec3Near(t, "ankle at "+at.String(), worldPos(built.Objects["ankle"]), goal, 1e-3)
	}
}

func TestDriverTrackCameraFramesDrivenObjectInTheSameFrame(t *testing.T) {
	built, err := scenemodel.Build(aimSceneDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - {kind: camera, clips: [{start: 0s, duration: 2s, action: shot, pos: [0, 2, 5], target: ship}]}
  - {kind: driver, target: ship, property: x, expr: "2 - 2 * t", clips: [{start: 0s, duration: 2s, hold: true}]}
`), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(1500 * time.Millisecond)
	got, ok := tl.Camera3D()
	if !ok {
		t.Fatal("no camera pose")
	}
	var want scene3d.Camera
	want.Pos = math3d.Vec3{Y: 2, Z: 5}
	want.LookAt(math3d.Vec3{X: -1, Y: 1, Z: -3}, math3d.Vec3Up())
	assertQuatNear(t, "camera rot", got.Rot, want.Rot, 1e-5)
}

func TestDriverTrackUpdatesActorPosition2D(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "box", X: 2, Y: 3}}}}}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 1s
tracks:
  - {kind: driver, target: box, property: x, expr: "10", clips: [{start: 0s, duration: 1s, hold: true}]}
`), cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(500 * time.Millisecond)
	if x, y, ok := tl.ActorPosition("box"); !ok || x != 10 || y != 3 {
		t.Fatalf("ActorPosition(box) = (%v, %v, %v), want (10, 3, true)", x, y, ok)
	}
}

// A 2D camera follow clip evaluates its target's actor track, not the scene object, so it does not see a driven position; the docs limit the same-frame camera guarantee to 3D.
func TestDriverTrackCameraFollow2DReadsActorTrack(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "ship", X: 1, Y: 2}}}}}
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 1s
tracks:
  - {kind: driver, target: ship, property: x, expr: "5 * t", clips: [{start: 0s, duration: 1s, hold: true}]}
  - {kind: camera, clips: [{start: 0s, duration: 1s, action: follow, target: ship}]}
`), cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(800 * time.Millisecond)
	if got := findObject(doc, "ship").X; !driverNear(got, 4) {
		t.Fatalf("ship.x = %v, want driven 4", got)
	}
	if x, y, _, ok := tl.CameraState(); !ok || x != 1 || y != 2 {
		t.Fatalf("camera = (%v, %v, %v), want the actor-track position (1, 2)", x, y, ok)
	}
}

func TestDriverTrackErrorCallbackResetAbortsPose(t *testing.T) {
	doc := &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "a"}, {ID: "b"}}}}}
	var tl *cutscene.TimelinePlayer
	resets := 0
	var err error
	tl, err = cutscene.NewTimelinePlayer(parseCutscene(t, `version: 2
kind: timeline
length: 1s
tracks:
  - {kind: driver, target: a, property: x, expr: "1 / (t - t)", clips: [{start: 0s, duration: 1s, hold: true}]}
  - {kind: driver, target: b, property: x, expr: "5", clips: [{start: 0s, duration: 1s, hold: true}]}
`), cutscene.TimelineTarget{Doc: doc, OnDriverError: func(int, error) {
		resets++
		tl.Reset()
	}})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(500 * time.Millisecond)
	if resets != 1 {
		t.Fatalf("OnDriverError calls = %d, want 1", resets)
	}
	if got := findObject(doc, "b").X; got != 0 {
		t.Fatalf("b.x after Reset inside OnDriverError = %v, want its initial 0", got)
	}
}
