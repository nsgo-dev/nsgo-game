package cutscene_test

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

// easingClipYAML returns a one-clip cutscene for each built-in clip kind that takes an easing, with easing set to name. Custom clips share the same check in checkClip, which runs before the per-kind checks.
func easingClipYAML(name string) map[string]string {
	head := "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"
	return map[string]string{
		"camera":    head + "  - kind: camera\n    clips:\n      - {start: 0s, duration: 1s, easing: " + name + ", action: move, fromPos: [0, 4, 14], toPos: [0, 2, 6], target: hero}\n",
		"actor":     head + "  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, easing: " + name + ", action: move3d, fromPos: [0, 5, 0], toPos: [0, 0, 0]}\n",
		"animation": head + "  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, easing: " + name + ", easeIn: 200ms, animation: anims/a.anim.yaml}\n",
		"ik":        head + "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, easing: " + name + ", easeIn: 200ms, targetPos: [0, 1, 0], pole: [0, 0.5, 2]}\n",
	}
}

func TestParseAcceptsNamedInterpEasings(t *testing.T) {
	for _, mode := range resource.Interps() {
		if !mode.Eases() {
			continue
		}
		for kind, text := range easingClipYAML(string(mode)) {
			c, err := cutscene.Parse([]byte(text))
			if err != nil {
				t.Fatalf("%s clip with easing %q: %v", kind, mode, err)
			}
			if got := c.Tracks[0].Clips[0].Easing; got != cutscene.Easing(mode) {
				t.Fatalf("%s clip easing = %q, want %q", kind, got, mode)
			}
		}
	}
}

func TestParseRejectsBezierAndUnknownEasings(t *testing.T) {
	for _, name := range []string{"bezier", "nope", "bounce"} {
		for kind, text := range easingClipYAML(name) {
			_, err := cutscene.Parse([]byte(text))
			var le *loaderr.Error
			if !errors.As(err, &le) {
				t.Fatalf("%s clip with easing %q: err = %v, want a loaderr.Error", kind, name, err)
			}
			if le.Field != "tracks[0].clips[0].easing" {
				t.Fatalf("%s clip with easing %q: field = %q, want tracks[0].clips[0].easing", kind, name, le.Field)
			}
			if !strings.Contains(err.Error(), fmt.Sprintf("unknown easing %q", name)) {
				t.Fatalf("%s clip with easing %q: err = %v", kind, name, err)
			}
		}
	}
}

func seekTimes(length time.Duration) []time.Duration {
	var out []time.Duration
	for at := time.Duration(0); at <= length; at += 20 * time.Millisecond {
		out = append(out, at)
	}
	return out
}

func TestTimeline3DBackOutCameraMoveOvershootsThenLands(t *testing.T) {
	c := parseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, easing: back_out, action: move, fromPos: [0, 4, 14], toPos: [0, 2, 6], fromEuler: [0, 0, 0], toEuler: [0, 0, 0]}
`)
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: make3DTestSceneDoc()}})
	if err != nil {
		t.Fatal(err)
	}
	minZ := float32(math.Inf(1))
	for _, at := range seekTimes(2 * time.Second) {
		tl.Seek(at)
		cam, _ := tl.Camera3D()
		minZ = min(minZ, cam.Pos.Z)
	}
	if !(minZ < 6) {
		t.Fatalf("back_out never overshot toPos: min z = %v, want < 6", minZ)
	}
	tl.Seek(2 * time.Second)
	cam, _ := tl.Camera3D()
	assertVec3Near(t, "camera at clip end", cam.Pos, math3d.Vec3{Y: 2, Z: 6}, 0)
}

func closedLoopSceneDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hero", Mesh: "capsule"},
				{
					ID: "loop",
					Path3D: &sceneformat.Path3DDoc{
						Closed: true,
						Points: []sceneformat.Path3DPoint{
							{P: [3]float32{0, 0, 0}},
							{P: [3]float32{4, 0, 0}},
							{P: [3]float32{4, 0, 4}},
							{P: [3]float32{0, 0, 4}},
						},
					},
				},
			},
		}},
	}
}

// An overshooting easing on a closed path holds at the path's start instead of wrapping around to its last segment.
func TestTimeline3DPathClipsClampOvershootOnClosedPath(t *testing.T) {
	c := parseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, easing: back_in, action: dolly, path: loop, lookAt: [2, 0, 2]}
  - kind: actor
    target: hero
    clips:
      - {start: 0s, duration: 2s, easing: elastic_in, action: move3d, path: loop}
`)
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: closedLoopSceneDoc()}})
	if err != nil {
		t.Fatal(err)
	}
	sawUndershoot := false
	for _, at := range seekTimes(2 * time.Second) {
		tl.Seek(at)
		u := float64(at) / float64(2*time.Second)
		cam, _ := tl.Camera3D()
		if cutscene.Easing("back_in").At(u) < 0 {
			sawUndershoot = true
			assertVec3Near(t, "dolly at "+at.String(), cam.Pos, math3d.Vec3{}, 1e-5)
		}
		pos, _, _ := tl.ActorPose3D("hero")
		if cutscene.Easing("elastic_in").At(u) < 0 {
			assertVec3Near(t, "move3d at "+at.String(), pos, math3d.Vec3{}, 1e-5)
		}
		for label, p := range map[string]math3d.Vec3{"dolly": cam.Pos, "move3d": pos} {
			if !(p.X >= -1e-4) || !(p.X <= 4+1e-4) || !(p.Z >= -1e-4) || !(p.Z <= 4+1e-4) || !(math.Abs(float64(p.Y)) <= 1e-4) {
				t.Fatalf("%s at %v = %v, left the loop", label, at, p)
			}
		}
	}
	if !sawUndershoot {
		t.Fatal("back_in never went below zero at the sampled times")
	}
}

func TestTimeline3DOvershootFloorsFOVAndScale(t *testing.T) {
	cam := parseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, easing: elastic_in, action: move, fromPos: [0, 4, 14], toPos: [0, 2, 6], fromEuler: [0, 0, 0], toEuler: [0, 0, 0], fromFov: 2, fov: 60}
`)
	tl, err := cutscene.NewTimelinePlayer(cam, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: make3DTestSceneDoc()}})
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range seekTimes(2 * time.Second) {
		tl.Seek(at)
		c, _ := tl.Camera3D()
		if !(c.Projection.FOVY >= math3d.DegToRad(1)-1e-6) || !(c.Projection.FOVY < math.Pi) {
			t.Fatalf("FOVY at %v = %v deg, want within [1, 180)", at, math3d.RadToDeg(c.Projection.FOVY))
		}
	}

	grow := parseCutscene(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: crate
    clips:
      - {start: 0s, duration: 2s, easing: back_in, action: move3d, fromScale: [0, 0, 0], toScale: [1, 2, 3]}
`)
	player, crate, _ := buildCratePlayer(t, grow)
	for _, at := range seekTimes(2 * time.Second) {
		player.Seek(at)
		s := crate.Local.Scale
		if !(s.X >= 0) || !(s.Y >= 0) || !(s.Z >= 0) {
			t.Fatalf("scale at %v = %v, want no negative component", at, s)
		}
	}
	player.Seek(2 * time.Second)
	assertVec3Near(t, "scale at clip end", crate.Local.Scale, math3d.Vec3{X: 1, Y: 2, Z: 3}, 0)
}
