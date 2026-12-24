package cutscene_test

import (
	"bytes"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// shakeReproYAML is the repro from issue #3252: a shot held for 2s with an 800ms shake clip on a second camera track.
const shakeReproYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - id: camera
    kind: camera
    clips:
      - id: wide
        start: 0s
        duration: 2s
        action: shot
        target: hero
        pos: [0, 3, 10]
        offset: [0, 1, 0]
        fov: 50
  - id: impact
    kind: camera
    clips:
      - id: hit
        start: 600ms
        duration: 800ms
        action: shake
        posAmplitude: [0.3, 0.3, 0.1]
        rotAmplitude: [1.5, 1.5, 2]
        frequency: 18
        decay: 1.25
        seed: 7
`

func newShakePlayer(t *testing.T, c cutscene.Cutscene, dir *camera.Director) *cutscene.TimelinePlayer {
	t.Helper()
	built, err := scenemodel.Build(make3DTestSceneDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	gameplayCam := *scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	gameplayCam.LookAt(math3d.Vec3{X: 4, Y: 1, Z: 0}, math3d.Vec3Up())
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built:          built,
			Aspect:         16.0 / 9.0,
			GameplayCamera: func() scene3d.Camera { return gameplayCam },
		},
		Director: dir,
	})
	if err != nil {
		t.Fatal(err)
	}
	return tl
}

func camAt(t *testing.T, tl *cutscene.TimelinePlayer, at time.Duration) scene3d.Camera {
	t.Helper()
	tl.Seek(at)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatalf("Camera3D at %v: no pose", at)
	}
	if !isFiniteVec3(cam.Pos) || !isFiniteQuat(cam.Rot) {
		t.Fatalf("Camera3D at %v = %+v, want a finite pose", at, cam)
	}
	return cam
}

// withoutTrack returns c without the track whose ID is id.
func withoutTrack(c cutscene.Cutscene, id string) cutscene.Cutscene {
	var tracks []cutscene.Track
	for _, tr := range c.Tracks {
		if tr.ID != id {
			tracks = append(tracks, tr)
		}
	}
	c.Tracks = tracks
	return c
}

func TestParseRefusesCameraShakeMisuse(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"
	shake := func(extra string) string {
		return head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shake\n" + extra
	}
	for _, tc := range []struct {
		name, text, field string
	}{
		{"pose pos on shake", shake("        pos: [0, 1, 2]\n"), "tracks[0].clips[0]"},
		{"target on shake", shake("        target: hero\n"), "tracks[0].clips[0]"},
		{"fov on shake", shake("        fov: 50\n"), "tracks[0].clips[0]"},
		{"zero frequency", shake("        frequency: 0\n"), "tracks[0].clips[0].frequency"},
		{"negative frequency", shake("        frequency: -3\n"), "tracks[0].clips[0].frequency"},
		{"negative decay", shake("        decay: -1\n"), "tracks[0].clips[0].decay"},
		{"negative strength", shake("        strength: -0.5\n"), "tracks[0].clips[0].strength"},
		{"negative posAmplitude", shake("        posAmplitude: [0.1, -0.1, 0]\n"), "tracks[0].clips[0].posAmplitude"},
		{"negative rotAmplitude", shake("        rotAmplitude: [0, 0, -2]\n"), "tracks[0].clips[0].rotAmplitude"},
		{"nan posAmplitude", shake("        posAmplitude: [.nan, 0, 0]\n"), "tracks[0].clips[0].posAmplitude"},
		{"inf rotAmplitude", shake("        rotAmplitude: [0, .inf, 0]\n"), "tracks[0].clips[0].rotAmplitude"},
		{"nan frequency", shake("        frequency: .nan\n"), "tracks[0].clips[0].frequency"},
		{"seed on shot", head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 1, 5]\n        lookAt: [0, 0, 0]\n        seed: 3\n", "tracks[0].clips[0]"},
		{"frequency on move", head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move\n        toPos: [1, 2, 3]\n        frequency: 10\n", "tracks[0].clips[0]"},
		{"posAmplitude on orbit", head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: orbit\n        lookAt: [0, 0, 0]\n        radius: 5\n        endAngle: 90\n        posAmplitude: [1, 1, 1]\n", "tracks[0].clips[0]"},
		{"decay on dolly", head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: dolly\n        path: cam_path\n        decay: 1\n", "tracks[0].clips[0]"},
		{"strength on useCamera", head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: useCamera\n        target: boss_cam\n        strength: 1\n", "tracks[0].clips[0]"},
		{"rotAmplitude on 2D hold", head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: hold\n        target: hero\n        rotAmplitude: [1, 1, 1]\n", "tracks[0].clips[0]"},
		{"seed on actor", head + "  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move3d\n        toPos: [1, 0, 0]\n        seed: 3\n", "tracks[0].clips[0]"},
		{"frequency on sound", head + "  - kind: sound\n    clips:\n      - start: 0s\n        duration: 1s\n        source: sfx/hit.ogg\n        frequency: 10\n", "tracks[0].clips[0]"},
		{"seed on copy", head + "  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: xyz, seed: 3}\n", "tracks[0].clips[0]"},
		{"frequency on aim", head + "  - kind: aim\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, frequency: 10}\n", "tracks[0].clips[0]"},
		{"decay on splineik", head + "  - kind: splineik\n    chain: [a, b]\n    clips:\n      - {start: 0s, duration: 1s, path: curve, decay: 1}\n", "tracks[0].clips[0]"},
		{"strength on ragdoll", head + "  - kind: ragdoll\n    target: cart\n    clips:\n      - {start: 0s, duration: 1s, strength: 1}\n", "tracks[0].clips[0]"},
		{"posAmplitude on driver", head + "  - kind: driver\n    target: lamp\n    property: rotZ\n    expr: \"1\"\n    clips:\n      - {start: 0s, duration: 1s, posAmplitude: [1, 1, 1]}\n", "tracks[0].clips[0]"},
		{"shake in 2D cutscene", head + "  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: hold\n        target: hero\n      - start: 1s\n        duration: 1s\n        action: shake\n", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse([]byte(tc.text))
			if err == nil {
				t.Fatal("Parse accepted misuse")
			}
			if !strings.Contains(err.Error(), "fix: ") {
				t.Fatalf("error %q lacks fix guidance", err)
			}
			if tc.field != "" && !strings.Contains(err.Error(), tc.field) {
				t.Fatalf("error %q does not name %s", err, tc.field)
			}
		})
	}
}

func TestParseCameraShakeDefaultsAndRoundTrip(t *testing.T) {
	text := "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shake\n        decay: 0\n        seed: 7\n"
	c := parseCutscene(t, text)
	cl := c.Tracks[0].Clips[0]
	if cl.Action != cutscene.ActionShake || cl.ShakeSeed != 7 || cl.ShakeDecay == nil || *cl.ShakeDecay != 0 || cl.ShakeFrequency != nil || cl.ShakePosAmplitude != nil {
		t.Fatalf("shake clip = %+v", cl)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatal(err)
	}
	again := parseCutscene(t, string(out))
	out2, err := cutscene.Encode(again)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != string(out2) {
		t.Fatalf("round trip changed the file:\n%s\nvs\n%s", out, out2)
	}
}

func TestTimeline3DShakeReproHoldsShotOutsideClipAndShakesInside(t *testing.T) {
	c := parseCutscene(t, shakeReproYAML)
	shaken := newShakePlayer(t, c, nil)
	base := newShakePlayer(t, withoutTrack(c, "impact"), nil)
	for _, at := range []time.Duration{0, 300 * time.Millisecond, 599 * time.Millisecond, 1400 * time.Millisecond, 1700 * time.Millisecond, 2 * time.Second} {
		if got, want := camAt(t, shaken, at), camAt(t, base, at); got != want {
			t.Fatalf("at %v: shaken camera %+v, want the shot pose %+v", at, got, want)
		}
	}
	for _, at := range []time.Duration{600 * time.Millisecond, 650 * time.Millisecond, 900 * time.Millisecond, 1200 * time.Millisecond} {
		got, want := camAt(t, shaken, at), camAt(t, base, at)
		if got.Pos == want.Pos || got.Rot == want.Rot {
			t.Fatalf("at %v: camera %+v does not shake (shot %+v)", at, got, want)
		}
		if got.Projection != want.Projection {
			t.Fatalf("at %v: shake changed the projection to %+v", at, got.Projection)
		}
		if d := got.Pos.Sub(want.Pos); !(math.Abs(float64(d.X)) <= 0.3) || !(math.Abs(float64(d.Y)) <= 0.3) || !(math.Abs(float64(d.Z)) <= 0.1) {
			t.Fatalf("at %v: position offset %v exceeds the amplitude", at, d)
		}
	}
}

func TestTimeline3DShakeIsDeterministic(t *testing.T) {
	c := parseCutscene(t, shakeReproYAML)
	times := []time.Duration{600 * time.Millisecond, 700 * time.Millisecond, 800 * time.Millisecond, 900 * time.Millisecond, 1000 * time.Millisecond, 1300 * time.Millisecond}
	forward := newShakePlayer(t, c, nil)
	want := make([]scene3d.Camera, len(times))
	for i, at := range times {
		want[i] = camAt(t, forward, at)
	}
	backward := newShakePlayer(t, c, nil)
	for i := len(times) - 1; i >= 0; i-- {
		if got := camAt(t, backward, times[i]); got != want[i] {
			t.Fatalf("backward seek to %v = %+v, want %+v", times[i], got, want[i])
		}
	}
	for _, i := range []int{3, 0, 5, 1, 4, 2, 3} {
		if got := camAt(t, forward, times[i]); got != want[i] {
			t.Fatalf("out-of-order seek to %v = %+v, want %+v", times[i], got, want[i])
		}
	}

	stepped := newShakePlayer(t, c, nil)
	stepped.Play()
	var now time.Duration
	for _, i := range []int{0, 1, 2, 3, 4, 5} {
		stepped.Update(times[i] - now)
		now = times[i]
		if got, _ := stepped.Camera3D(); got != want[i] {
			t.Fatalf("Update to %v = %+v, want the seeked pose %+v", now, got, want[i])
		}
	}

	reseeded := c
	reseeded.Tracks = append([]cutscene.Track(nil), c.Tracks...)
	reseeded.Tracks[1].Clips = append([]cutscene.Clip(nil), c.Tracks[1].Clips...)
	reseeded.Tracks[1].Clips[0].ShakeSeed = 8
	if got := camAt(t, newShakePlayer(t, reseeded, nil), times[2]); got.Pos == want[2].Pos {
		t.Fatalf("seed 8 gives the same offset as seed 7: %v", got.Pos)
	}
}

func TestTimeline3DShakeLayersOverEveryPoseAction(t *testing.T) {
	const shakeTrack = `  - id: shake
    kind: camera
    clips:
      - start: 0s
        duration: 2s
        action: shake
        posAmplitude: [0.4, 0.4, 0.4]
        rotAmplitude: [2, 2, 2]
        decay: 0
        seed: 11
`
	for name, pose := range map[string]string{
		"shot":      "action: shot\n        pos: [0, 2, 8]\n        lookAt: [0, 0, 0]",
		"move":      "action: move\n        fromPos: [0, 2, 8]\n        toPos: [4, 2, 8]\n        toLookAt: [0, 0, 0]",
		"orbit":     "action: orbit\n        target: hero\n        radius: 5\n        endAngle: 90",
		"dolly":     "action: dolly\n        path: cam_path\n        target: hero",
		"useCamera": "action: useCamera\n        target: boss_cam",
	} {
		t.Run(name, func(t *testing.T) {
			poseTrack := "  - id: pose\n    kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        " + pose + "\n"
			// The shake track is listed first, so a pose pass that overwrote it would erase the shake.
			c := parseCutscene(t, "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"+shakeTrack+poseTrack)
			shaken := newShakePlayer(t, c, nil)
			base := newShakePlayer(t, withoutTrack(c, "shake"), nil)
			at := 700 * time.Millisecond
			got, want := camAt(t, shaken, at), camAt(t, base, at)
			if got.Pos == want.Pos || got.Rot == want.Rot {
				t.Fatalf("shake did not layer over %s: %+v vs %+v", name, got, want)
			}
		})
	}
}

func TestTimeline3DOverlappingShakesAdd(t *testing.T) {
	track := func(id string, seed int) string {
		return "  - id: " + id + "\n    kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shake\n        rotAmplitude: [0, 0, 0]\n        posAmplitude: [0.5, 0.5, 0.5]\n        decay: 0\n        seed: " + string(rune('0'+seed)) + "\n"
	}
	poseTrack := "  - id: pose\n    kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 2, 8]\n        lookAt: [0, 0, 0]\n"
	both := parseCutscene(t, "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"+poseTrack+track("a", 3)+track("b", 5))
	at := 400 * time.Millisecond
	base := camAt(t, newShakePlayer(t, withoutTrack(withoutTrack(both, "a"), "b"), nil), at)
	onlyA := camAt(t, newShakePlayer(t, withoutTrack(both, "b"), nil), at)
	onlyB := camAt(t, newShakePlayer(t, withoutTrack(both, "a"), nil), at)
	sum := camAt(t, newShakePlayer(t, both, nil), at)
	want := base.Pos.Add(onlyA.Pos.Sub(base.Pos)).Add(onlyB.Pos.Sub(base.Pos))
	assertVec3Near(t, "two shakes", sum.Pos, want, 1e-5)
	if onlyA.Pos == onlyB.Pos {
		t.Fatalf("different seeds gave the same offset %v", onlyA.Pos)
	}
}

func TestTimeline3DShakeOnlyShakesSceneCameraAndBlendsOutFromShakenPose(t *testing.T) {
	only := parseCutscene(t, "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 500ms\n        duration: 500ms\n        action: shake\n        decay: 0\n")
	tl := newShakePlayer(t, only, nil)
	rest := camAt(t, tl, 0)
	if after := camAt(t, tl, 1500*time.Millisecond); after != rest {
		t.Fatalf("after the shake the camera is %+v, want the scene camera %+v", after, rest)
	}
	if during := camAt(t, tl, 700*time.Millisecond); during.Pos == rest.Pos {
		t.Fatalf("a shake-only timeline does not shake the scene camera")
	}

	shakeTrack := "  - id: shake\n    kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shake\n        decay: 0\n        easing: hold\n        seed: 4\n"
	poseTrack := "  - id: pose\n    kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 2, 8]\n        lookAt: [0, 0, 0]\n"
	noBlend := parseCutscene(t, "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"+poseTrack+shakeTrack)
	blended := noBlend
	blended.BlendOut = cutscene.Duration(500 * time.Millisecond)
	at := 750 * time.Millisecond
	shakenPose := camAt(t, newShakePlayer(t, noBlend, nil), at)
	gameplay := *scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 3, Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	gameplay.LookAt(math3d.Vec3{X: 4, Y: 1, Z: 0}, math3d.Vec3Up())
	want := shakenPose.Lerp(&gameplay, 0.5)
	want.Rot = want.Rot.Norm()
	assertCamNear(t, "blendOut from the shaken pose", camAt(t, newShakePlayer(t, blended, nil), at), want, 1e-5)
}

func TestTimeline3DShakeHonorsDirectorReducedMotion(t *testing.T) {
	c := parseCutscene(t, shakeReproYAML)
	at := 800 * time.Millisecond
	base := camAt(t, newShakePlayer(t, withoutTrack(c, "impact"), nil), at)
	full := camAt(t, newShakePlayer(t, c, nil), at)

	newDirector := func(scale float32) *camera.Director {
		d := camera.NewDirector3D(scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200))
		d.ReduceMotion = true
		d.ReducedMotionImpulseScale = scale
		return d
	}
	if got := camAt(t, newShakePlayer(t, c, newDirector(0)), at); got != base {
		t.Fatalf("reduced motion with scale 0: camera %+v, want the unshaken %+v", got, base)
	}
	half := camAt(t, newShakePlayer(t, c, newDirector(0.5)), at)
	assertVec3Near(t, "half-scale offset", half.Pos.Sub(base.Pos), full.Pos.Sub(base.Pos).Scale(0.5), 1e-5)

	plain := camera.NewDirector3D(scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200))
	if got := camAt(t, newShakePlayer(t, c, plain), at); got != full {
		t.Fatalf("director without reduced motion: camera %+v, want %+v", got, full)
	}
}

// TestTimeline3DShakeGolden renders #3252's repro through scenemodel.Renderer on the software GPU before (300ms), during (900ms) and after (1.7s) the shake clip, and compares the frames against testdata/golden/shake_before.png, shake_during.png and shake_after.png. The frames before and after the clip must match each other exactly, and the frame during it must differ. UPDATE_GOLDEN=1 rewrites the references.
func TestTimeline3DShakeGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	built, err := scenemodel.Build(make3DTestSceneDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	tl, err := cutscene.NewTimelinePlayer(parseCutscene(t, shakeReproYAML), cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)}})
	if err != nil {
		t.Fatal(err)
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}
	frames := map[string]*image.RGBA{}
	for _, shot := range []struct {
		name string
		at   time.Duration
	}{{"shake_before", 300 * time.Millisecond}, {"shake_during", 900 * time.Millisecond}, {"shake_after", 1700 * time.Millisecond}} {
		tl.Seek(shot.at)
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		if _, err := r.Prepare(&cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "shake.golden",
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
		img := image.NewRGBA(src.Bounds())
		copy(img.Pix, src.Pix)
		frames[shot.name] = img
		assertGolden3D(t, gametest.GoldenPath("", shot.name), img)
	}
	if !bytes.Equal(frames["shake_before"].Pix, frames["shake_after"].Pix) {
		t.Fatal("the frames before and after the shake clip differ, want the same shot")
	}
	if bytes.Equal(frames["shake_before"].Pix, frames["shake_during"].Pix) {
		t.Fatal("the frame during the shake clip matches the unshaken shot")
	}
}
