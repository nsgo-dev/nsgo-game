package cutscene_test

import (
	"errors"
	"image"
	"image/draw"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// springTailScene is the repro of issue #3261: a body with a four-object tail running back along -Z.
const springTailScene = `version: 4
layers:
  - name: world
    objects:
      - id: body
        y: 1
        mesh: box
        children:
          - id: tail0
            posZ: -0.6
            mesh: sphere
            children:
              - id: tail1
                posZ: -0.5
                mesh: sphere
                children:
                  - id: tail2
                    posZ: -0.5
                    mesh: sphere
                    children:
                      - id: tail3
                        posZ: -0.5
                        mesh: sphere
`

// springTailRun moves body 3 units along +X in the first second while the tail's spring runs for the whole cutscene.
const springTailRun = `version: 2
kind: timeline
length: 4s
tracks:
  - id: run
    kind: actor
    target: body
    clips:
      - {start: 0s, duration: 1s, action: move3d, fromPos: [0, 1, 0], toPos: [3, 1, 0], toRot: [0, 0, 0]}
  - id: tail
    kind: spring
    root: tail0
    tip: tail3
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {id: sway, start: 0s, duration: 4s}
`

var springTailJoints = []string{"tail0", "tail1", "tail2", "tail3"}

func buildSpringScene(t testing.TB, scene string) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(scene))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

func newSpringPlayer(t testing.TB, scene, cut string) (*cutscene.TimelinePlayer, *scenemodel.Built) {
	t.Helper()
	built := buildSpringScene(t, scene)
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	return p, built
}

func springRotations(built *scenemodel.Built) []math3d.Quat {
	out := make([]math3d.Quat, len(springTailJoints))
	for i, id := range springTailJoints {
		out[i] = built.Objects[id].Local.Rot
	}
	return out
}

func assertSameRotations(t *testing.T, label string, got, want []math3d.Quat) {
	t.Helper()
	for i := range want {
		// q and -q are the same rotation.
		d := math.Abs(float64(got[i].Dot(want[i])))
		if !(1-d <= 1e-5) && !(math.Abs(float64(got[i].X-want[i].X))+math.Abs(float64(got[i].Y-want[i].Y))+math.Abs(float64(got[i].Z-want[i].Z))+math.Abs(float64(got[i].W-want[i].W)) <= 1e-5) {
			t.Fatalf("%s: joint %s rotation %+v, want %+v", label, springTailJoints[i], got[i], want[i])
		}
	}
}

func tipWorld(built *scenemodel.Built) math3d.Vec3 {
	return built.Objects["tail3"].WorldMatrix().TransformPoint(math3d.Vec3{})
}

func TestTimelineSpringStaysAtRestWhenAlignedWithGravity(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: post
        y: 3
        mesh: box
        children:
          - id: a
            mesh: sphere
            children:
              - id: b
                y: -0.5
                mesh: sphere
                children:
                  - id: c
                    y: -0.5
                    mesh: sphere
`
	const cut = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: spring
    root: a
    tip: c
    spring: {stiffness: 1, drag: 0.3, gravity: [0, -9.8, 0]}
    clips:
      - {start: 0s, duration: 2s}
`
	p, built := newSpringPlayer(t, scene, cut)
	for _, at := range []time.Duration{0, 100 * time.Millisecond, time.Second, 2 * time.Second} {
		p.Seek(at)
		for _, id := range []string{"a", "b"} {
			if q := built.Objects[id].Local.Rot; !(1-math.Abs(float64(q.Dot(math3d.QuatIdentity()))) <= 1e-6) {
				t.Fatalf("Seek(%v): %s rotated to %+v, want it at rest", at, id, q)
			}
		}
	}
}

func TestTimelineSpringTailLagsSwingsAndSettles(t *testing.T) {
	p, built := newSpringPlayer(t, springTailScene, springTailRun)
	rest := make([]float32, len(springTailJoints)-1)
	for i := range rest {
		rest[i] = built.Objects[springTailJoints[i+1]].Local.Pos.Len()
	}
	checkLengths := func(at time.Duration) {
		t.Helper()
		for i := range rest {
			a := built.Objects[springTailJoints[i]].WorldMatrix().TransformPoint(math3d.Vec3{})
			b := built.Objects[springTailJoints[i+1]].WorldMatrix().TransformPoint(math3d.Vec3{})
			if d := b.Sub(a).Len(); !(math.Abs(float64(d-rest[i])) <= 1e-4) {
				t.Fatalf("at %v: segment %s-%s has length %v, want %v", at, springTailJoints[i], springTailJoints[i+1], d, rest[i])
			}
		}
	}

	p.Seek(500 * time.Millisecond)
	checkLengths(500 * time.Millisecond)
	body := built.Objects["body"].WorldTransform().Pos
	if tip := tipWorld(built); !(tip.X <= body.X-0.5) {
		t.Fatalf("at 0.5s the tail tip is at x=%v with the body at x=%v; want it trailing well behind (the rest offset is 0)", tip.X, body.X)
	}

	p.Seek(time.Second)
	stopX := tipWorld(built).X
	p.Seek(1300 * time.Millisecond)
	checkLengths(1300 * time.Millisecond)
	if swing := tipWorld(built).X; !(swing >= stopX+0.5) {
		t.Fatalf("after the stop the tip only moved from x=%v to x=%v; want it to swing on towards the body", stopX, swing)
	}

	// A body that never moved gives the settled pose under the same gravity.
	still, stillBuilt := newSpringPlayer(t, springTailScene, strings.Replace(springTailRun, "fromPos: [0, 1, 0]", "fromPos: [3, 1, 0]", 1))
	still.Seek(4 * time.Second)
	p.Seek(4 * time.Second)
	checkLengths(4 * time.Second)
	got := tipWorld(built)
	want := tipWorld(stillBuilt)
	if d := got.Sub(want).Len(); !(d <= 0.01) {
		t.Fatalf("at 4s the tip is at %+v, want it settled near %+v (distance %v)", got, want, d)
	}
}

func TestTimelineSpringSeekMatchesSteppingAndFreshPlayers(t *testing.T) {
	times := []time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 1500 * time.Millisecond, 3 * time.Second, 4 * time.Second}
	want := make(map[time.Duration][]math3d.Quat)
	for _, at := range times {
		p, built := newSpringPlayer(t, springTailScene, springTailRun)
		p.Seek(at)
		want[at] = springRotations(built)
	}

	p, built := newSpringPlayer(t, springTailScene, springTailRun)
	for _, at := range times {
		p.Seek(4 * time.Second)
		p.Seek(at)
		assertSameRotations(t, "Seek after Seek(4s) at "+at.String(), springRotations(built), want[at])
	}

	// A player seeking back from the end recomputes every frame from the clip's start, as a fresh player does.
	ref, refBuilt := newSpringPlayer(t, springTailScene, springTailRun)
	for _, fps := range []int{60, 24} {
		p, built := newSpringPlayer(t, springTailScene, springTailRun)
		p.Play()
		dt := time.Second / time.Duration(fps)
		for elapsed := dt; elapsed <= 4*time.Second; elapsed += dt {
			p.Update(dt)
			ref.Seek(4 * time.Second)
			ref.Seek(elapsed)
			assertSameRotations(t, "Update at "+elapsed.String(), springRotations(built), springRotations(refBuilt))
			if w, ok := want[elapsed]; ok {
				assertSameRotations(t, "Update to "+elapsed.String(), springRotations(built), w)
			}
		}
	}
}

func TestTimelineSpringCollidersKeepJointsOut(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: post
        y: 3
        mesh: box
        children:
          - id: a
            mesh: sphere
            children:
              - id: b
                posZ: 0.5
                mesh: sphere
                children:
                  - id: c
                    posZ: 0.5
                    mesh: sphere
                    children:
                      - id: d
                        posZ: 0.5
                        mesh: sphere
      - id: ball
        y: 2.4
        posZ: 1
        mesh: sphere
`
	const cut = `version: 2
kind: timeline
length: 3s
tracks:
  - kind: spring
    root: a
    tip: d
    spring:
      drag: 0.2
      gravity: [0, -9.8, 0]
      radius: 0.05
      colliders:
        - {object: ball, radius: 0.4}
    clips:
      - {start: 0s, duration: 3s}
`
	p, built := newSpringPlayer(t, scene, cut)
	center := built.Objects["ball"].WorldMatrix().TransformPoint(math3d.Vec3{})
	free, freeBuilt := newSpringPlayer(t, scene, strings.Replace(cut, "      colliders:\n        - {object: ball, radius: 0.4}\n", "", 1))
	p.Play()
	free.Play()
	hit := false
	for step := 0; step < 180; step++ {
		p.Update(time.Second / 60)
		free.Update(time.Second / 60)
		for _, id := range []string{"b", "c", "d"} {
			pos := built.Objects[id].WorldMatrix().TransformPoint(math3d.Vec3{})
			if d := pos.Sub(center).Len(); !(d >= 0.4-1e-3) {
				t.Fatalf("step %d: joint %s is %v from the collider's center, inside its radius 0.4", step, id, d)
			}
			if d := freeBuilt.Objects[id].WorldMatrix().TransformPoint(math3d.Vec3{}).Sub(center).Len(); d < 0.4 {
				hit = true
			}
		}
	}
	if !hit {
		t.Fatal("without the collider no joint ever passed through the ball; the test does not exercise the collider")
	}
}

func TestTimelineSpringBlendsOverClipsAndLeavesJointsOutside(t *testing.T) {
	const eased = `version: 2
kind: timeline
length: 4s
tracks:
  - id: run
    kind: actor
    target: body
    clips:
      - {start: 0s, duration: 1s, action: move3d, fromPos: [0, 1, 0], toPos: [3, 1, 0], toRot: [0, 0, 0]}
  - id: tail
    kind: spring
    root: tail0
    tip: tail3
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {start: 500ms, duration: 2s, easeIn: 500ms, easeOut: 500ms}
`
	full := strings.Replace(eased, ", easeIn: 500ms, easeOut: 500ms", "", 1)
	p, built := newSpringPlayer(t, springTailScene, eased)
	ref, refBuilt := newSpringPlayer(t, springTailScene, full)

	for _, at := range []time.Duration{0, 250 * time.Millisecond, 2500 * time.Millisecond, 3 * time.Second, 4 * time.Second} {
		p.Seek(at)
		for _, id := range springTailJoints {
			if q := built.Objects[id].Local.Rot; !(1-math.Abs(float64(q.Dot(math3d.QuatIdentity()))) <= 1e-6) {
				t.Fatalf("Seek(%v) outside the clip: %s rotated to %+v, want its unsimulated rotation", at, id, q)
			}
		}
	}

	for _, tc := range []struct {
		at     time.Duration
		weight float32
	}{{750 * time.Millisecond, 0.5}, {2250 * time.Millisecond, 0.5}, {1500 * time.Millisecond, 1}} {
		p.Seek(tc.at)
		ref.Seek(tc.at)
		got := springRotations(built)
		sim := springRotations(refBuilt)
		want := make([]math3d.Quat, len(sim))
		for i := range sim {
			want[i] = math3d.QuatIdentity().Slerp(sim[i], tc.weight).Norm()
		}
		want[len(want)-1] = math3d.QuatIdentity()
		assertSameRotations(t, "blend at "+tc.at.String(), got, want)
		if !(tc.weight >= 1) && !(1-math.Abs(float64(sim[0].Dot(math3d.QuatIdentity()))) >= 1e-4) {
			t.Fatalf("at %v the simulated root barely rotates (%+v); the blend check does not exercise the ease", tc.at, sim[0])
		}
	}
}

func TestNewTimelinePlayerRefusesBadSpringChains(t *testing.T) {
	const scene = `version: 4
layers:
  - name: world
    objects:
      - id: body
        mesh: box
        children:
          - id: a
            mesh: sphere
            children:
              - id: b
                posZ: 0.5
                scaleX: 2
                mesh: sphere
                children:
                  - id: c
                    posZ: 0.5
                    mesh: sphere
      - id: side
        mesh: box
`
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: spring\n"
	const clip = "    clips:\n      - {start: 0s, duration: 1s}\n"
	for _, tc := range []struct {
		name, track, field, want string
	}{
		{"missing root", "    root: nowhere\n    tip: c\n    spring: {stiffness: 1}\n", "tracks[0].root", `3D scene has no root object "nowhere"`},
		{"missing tip", "    root: a\n    tip: nowhere\n    spring: {stiffness: 1}\n", "tracks[0].tip", `3D scene has no tip object "nowhere"`},
		{"tip not below root", "    root: a\n    tip: side\n    spring: {stiffness: 1}\n", "tracks[0].tip", `tip "side" is not below root "a"`},
		{"tip above root", "    root: c\n    tip: a\n    spring: {stiffness: 1}\n", "tracks[0].tip", `tip "a" is not below root "c"`},
		{"non-uniform scale", "    root: a\n    tip: c\n    spring: {stiffness: 1}\n", "tracks[0].root", `joint "b" has non-uniform scale`},
		{"missing collider", "    root: a\n    tip: c\n    spring:\n      colliders:\n        - {object: nowhere, radius: 1}\n", "tracks[0].spring.colliders[0].object", `3D scene has no collider object "nowhere"`},
		{"collider in chain", "    root: a\n    tip: c\n    spring:\n      colliders:\n        - {object: side, radius: 1}\n        - {object: c, radius: 1}\n", "tracks[0].spring.colliders[1].object", `collider object "c" is part of the chain`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := scene
			if tc.name != "non-uniform scale" {
				doc = strings.Replace(scene, "                scaleX: 2\n", "", 1)
			}
			built := buildSpringScene(t, doc)
			c, err := cutscene.Parse([]byte(head + tc.track + clip))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
			var fe *cutscene.TimelineFieldError
			if !errors.As(err, &fe) || fe.Field != tc.field || !strings.Contains(fe.Message, tc.want) {
				t.Fatalf("NewTimelinePlayer error = %#v, want field %s and a message containing %q", err, tc.field, tc.want)
			}
		})
	}

	const track = head + "    root: a\n    tip: c\n    spring: {stiffness: 1}\n" + clip
	for _, tc := range []struct {
		name string
		doc  *sceneformat.SceneDoc
		want string
	}{
		{"pre-v4 scene", &sceneformat.SceneDoc{Version: 3, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "a"}}}}}, "spring tracks require a version 4+ 3D scene, got scene version 3"},
		{"2D scene", &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "a"}}}}}, "spring tracks are not valid in a 2D scene"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(track))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: tc.doc})
			var fe *cutscene.TimelineFieldError
			if !errors.As(err, &fe) || fe.Field != "tracks[0].kind" || !strings.Contains(fe.Message, tc.want) {
				t.Fatalf("NewTimelinePlayer error = %#v, want field tracks[0].kind and a message containing %q", err, tc.want)
			}
		})
	}
}

func TestTimelineSpringOnSceneDocumentWithoutNodes(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(springTailScene))
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse([]byte(springTailRun))
	if err != nil {
		t.Fatal(err)
	}
	p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	objects := make(map[string]*sceneformat.ObjectDoc)
	sceneformat.WalkObjects(doc.Layers[0].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
		objects[o.ID] = o
		return true
	})
	ref, refBuilt := newSpringPlayer(t, springTailScene, springTailRun)
	for _, at := range []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond} {
		p.Seek(at)
		ref.Seek(at)
		for _, id := range springTailJoints {
			got := sceneformat.ObjectLocalTransform3D(objects[id]).Rot
			want := refBuilt.Objects[id].Local.Rot
			if !(1-math.Abs(float64(got.Dot(want))) <= 1e-4) {
				t.Fatalf("Seek(%v) on a scene document: %s rotation %+v, want %+v as on the built scene", at, id, got, want)
			}
		}
	}
	if q := sceneformat.ObjectLocalTransform3D(objects["tail0"]).Rot; !(1-math.Abs(float64(q.Dot(math3d.QuatIdentity()))) >= 1e-4) {
		t.Fatalf("tail0 of a scene document stayed at rest (%+v); want the spring to turn it", q)
	}
}

// TestTimelineSpringGolden renders the repro before, during and after the run through scenemodel.Renderer on the software GPU, side by side, and compares the strip against testdata/golden/spring3d.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestTimelineSpringGolden(t *testing.T) {
	const (
		width  = 120
		height = 90
	)
	cut := strings.Replace(springTailRun, "tracks:\n", "tracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 4s, action: shot, pos: [1.5, 6, 0.5], lookAt: [1.5, 0, -1.2], fov: 60}\n", 1)
	strip := image.NewRGBA(image.Rect(0, 0, 3*width, height))
	for i, at := range []time.Duration{0, 600 * time.Millisecond, 4 * time.Second} {
		built := buildSpringScene(t, springTailScene)
		sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		c, err := cutscene.Parse([]byte(cut))
		if err != nil {
			t.Fatal(err)
		}
		p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)}})
		if err != nil {
			t.Fatal(err)
		}
		p.Seek(at)
		cam, ok := p.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		lights := render3d.LightRig{
			Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
			Directional: []render3d.DirectionalLight{{
				Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
				Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
				Intensity: 2.0,
			}},
		}
		if _, err := r.Prepare(&cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene.spring.golden",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x1e293b)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		src := sr.Image()
		draw.Draw(strip, image.Rect(i*width, 0, (i+1)*width, height), src, src.Bounds().Min, draw.Src)
	}
	assertGolden3D(t, gametest.GoldenPath("", "spring3d"), strip)
}

func BenchmarkTimelineSpring(b *testing.B) {
	const cut = `version: 2
kind: timeline
length: 10s
tracks:
  - kind: actor
    target: body
    clips:
      - {start: 0s, duration: 10s, action: move3d, fromPos: [0, 1, 0], toPos: [10, 1, 0], toRot: [0, 0, 0]}
  - kind: spring
    root: tail0
    tip: tail4
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {start: 0s, duration: 10s}
`
	scene := strings.Replace(springTailScene, "                        mesh: sphere\n", "                        mesh: sphere\n                        children:\n                          - id: tail4\n                            posZ: -0.5\n                            mesh: sphere\n", 1)
	b.Run("seek-to-end", func(b *testing.B) {
		p, _ := newSpringPlayer(b, scene, cut)
		b.ReportAllocs()
		for b.Loop() {
			p.Seek(0)
			p.Seek(10 * time.Second)
		}
	})
	b.Run("step-frame", func(b *testing.B) {
		p, _ := newSpringPlayer(b, scene, cut)
		p.Play()
		b.ReportAllocs()
		for b.Loop() {
			if p.Done() {
				p.Reset()
				p.Play()
			}
			p.Update(time.Second / 60)
		}
	})

	const multiScene = `version: 4
layers:
  - name: world
    objects:
      - id: body
        y: 1
        mesh: box
        children:
          - id: a0
            posZ: -0.6
            mesh: sphere
            children:
              - id: a1
                posZ: -0.5
                mesh: sphere
                children:
                  - id: a2
                    posZ: -0.5
                    mesh: sphere
          - id: b0
            posZ: -0.6
            mesh: sphere
            children:
              - id: b1
                posZ: -0.5
                mesh: sphere
                children:
                  - id: b2
                    posZ: -0.5
                    mesh: sphere
          - id: c0
            posZ: -0.6
            mesh: sphere
            children:
              - id: c1
                posZ: -0.5
                mesh: sphere
                children:
                  - id: c2
                    posZ: -0.5
                    mesh: sphere
          - id: d0
            posZ: -0.6
            mesh: sphere
            children:
              - id: d1
                posZ: -0.5
                mesh: sphere
                children:
                  - id: d2
                    posZ: -0.5
                    mesh: sphere
`
	const multiCut = `version: 2
kind: timeline
length: 10s
tracks:
  - kind: actor
    target: body
    clips:
      - {start: 0s, duration: 10s, action: move3d, fromPos: [0, 1, 0], toPos: [10, 1, 0], toRot: [0, 0, 0]}
  - kind: spring
    root: a0
    tip: a2
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {start: 0s, duration: 10s}
  - kind: spring
    root: b0
    tip: b2
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {start: 0s, duration: 10s}
  - kind: spring
    root: c0
    tip: c2
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {start: 0s, duration: 10s}
  - kind: spring
    root: d0
    tip: d2
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {start: 0s, duration: 10s}
`
	b.Run("seek-to-end-4tracks", func(b *testing.B) {
		p, _ := newSpringPlayer(b, multiScene, multiCut)
		b.ReportAllocs()
		for b.Loop() {
			p.Seek(0)
			p.Seek(10 * time.Second)
		}
	})
	b.Run("step-frame-4tracks", func(b *testing.B) {
		p, _ := newSpringPlayer(b, multiScene, multiCut)
		p.Play()
		b.ReportAllocs()
		for b.Loop() {
			if p.Done() {
				p.Reset()
				p.Play()
			}
			p.Update(time.Second / 60)
		}
	})
}

func TestTimelineSpringThroughACustomNodeLookup(t *testing.T) {
	ref, refBuilt := newSpringPlayer(t, springTailScene, springTailRun)
	built := buildSpringScene(t, springTailScene)
	c, err := cutscene.Parse([]byte(springTailRun))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	// The lookup names only what the cutscene asks for, so the player must find tail1 and tail2 itself.
	p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Node: func(id string) *scene3d.Node { return built.Objects[id] }}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	for _, at := range []time.Duration{500 * time.Millisecond, 1200 * time.Millisecond} {
		ref.Seek(at)
		p.Seek(at)
		got := springRotations(built)
		assertSameRotations(t, "node lookup at "+at.String(), got, springRotations(refBuilt))
		if got[1] == springRotations(buildSpringScene(t, springTailScene))[1] {
			t.Fatalf("at %v: tail1 kept its rest rotation, want it simulated", at)
		}
	}
}

func TestTimelineSpringNestedChainReadsTheUnsimulatedPose(t *testing.T) {
	const outer = `  - id: outer
    kind: spring
    root: tail0
    tip: tail2
    spring: {stiffness: 0.3, drag: 0.2, gravity: [0, -2, 0]}
    clips:
      - {start: 0s, duration: 4s}
`
	const inner = `  - id: inner
    kind: spring
    root: tail2
    tip: tail3
    spring: {stiffness: 1.5, drag: 0.4, gravity: [0, -1, 0]}
    clips:
      - {start: 0s, duration: 4s}
`
	const head = `version: 2
kind: timeline
length: 4s
tracks:
  - id: run
    kind: actor
    target: body
    clips:
      - {start: 0s, duration: 1s, action: move3d, fromPos: [0, 1, 0], toPos: [3, 1, 0], toRot: [0, 0, 0]}
`
	alone, aloneBuilt := newSpringPlayer(t, springTailScene, head+inner)
	both, bothBuilt := newSpringPlayer(t, springTailScene, head+outer+inner)
	for _, at := range []time.Duration{300 * time.Millisecond, 800 * time.Millisecond, 1500 * time.Millisecond} {
		alone.Seek(at)
		both.Seek(at)
		if bothBuilt.Objects["tail1"].Local.Rot == aloneBuilt.Objects["tail1"].Local.Rot {
			t.Fatalf("at %v: outer chain did not move tail1", at)
		}
		// inner's simulation steps never see outer's output, so its frame output must not either.
		got, want := bothBuilt.Objects["tail2"].Local.Rot, aloneBuilt.Objects["tail2"].Local.Rot
		if !(1-math.Abs(float64(got.Dot(want))) <= 1e-5) {
			t.Fatalf("at %v: inner tail2 rotation %+v with outer chain, want %+v as without it", at, got, want)
		}
	}
}
