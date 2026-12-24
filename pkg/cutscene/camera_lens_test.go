package cutscene_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestTimeline3DCameraFromDocResolvesFocalLength(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "lens", PosZ: 8, Camera: &sceneformat.Camera3DDoc{Current: true, FocalLength: sceneformat.Float32(50), ShiftX: sceneformat.Float32(-0.1)}},
				{ID: "other", PosZ: 4, Camera: &sceneformat.Camera3DDoc{FOV: sceneformat.Float32(30)}},
			},
		}},
	}
	c := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(3 * time.Second),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{
				{ID: "other", Start: cutscene.Duration(time.Second), Duration: cutscene.Duration(time.Second), Action: cutscene.ActionUseCamera, Target: "other"},
				{ID: "lens", Start: cutscene.Duration(2 * time.Second), Duration: cutscene.Duration(time.Second), Action: cutscene.ActionUseCamera, Target: "lens"},
			},
		}},
	}
	for _, tc := range []struct {
		aspect  float32
		wantDeg float64
	}{{16.0 / 9, 22.895}, {9.0 / 16, 39.598}} {
		tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: doc, Aspect: tc.aspect}})
		if err != nil {
			t.Fatal(err)
		}
		for _, at := range []time.Duration{0, 2500 * time.Millisecond} {
			tl.Seek(at)
			cam, ok := tl.Camera3D()
			if !ok {
				t.Fatalf("aspect %v at %v: no camera", tc.aspect, at)
			}
			if got := float64(cam.Projection.FOVY) * 180 / math.Pi; !(math.Abs(got-tc.wantDeg) <= 0.01) {
				t.Fatalf("aspect %v at %v: FOVY = %v degrees, want about %v", tc.aspect, at, got, tc.wantDeg)
			}
			if cam.Projection.ShiftX != -0.1 {
				t.Fatalf("aspect %v at %v: ShiftX = %v, want -0.1", tc.aspect, at, cam.Projection.ShiftX)
			}
		}
	}
}

func TestTimeline3DCameraMoveFocalLengthZoom(t *testing.T) {
	const aspect = float32(16.0 / 9.0)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cam", PosZ: 8, Camera: &sceneformat.Camera3DDoc{Current: true, FocalLength: sceneformat.Float32(50)}},
				{ID: "box"},
			},
		}},
	}
	text := `version: 2
kind: timeline
length: 2s
tracks:
  - id: camera
    kind: camera
    clips:
      - id: push
        start: 0s
        duration: 2s
        easing: linear
        action: move
        target: box
        fromPos: [0, 1, 8]
        toPos: [0, 1, 6]
        fromFocalLength: 35
        focalLength: 85
`
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: doc, Aspect: aspect}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	fov35 := scene3d.FOVYFromFocalLength(35, 36, 24, scene3d.SensorFitAuto, aspect)
	fov85 := scene3d.FOVYFromFocalLength(85, 36, 24, scene3d.SensorFitAuto, aspect)
	for _, tc := range []struct {
		at   time.Duration
		want float32
	}{
		{0, fov35},
		{time.Second, (fov35 + fov85) * 0.5},
		{2 * time.Second, fov85},
	} {
		tl.Seek(tc.at)
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatalf("at %v: no camera", tc.at)
		}
		if !(math.Abs(float64(cam.Projection.FOVY-tc.want)) <= 1e-4) {
			t.Fatalf("at %v: FOVY = %v rad (%v deg), want %v rad (%v deg)",
				tc.at, cam.Projection.FOVY, math3d.RadToDeg(cam.Projection.FOVY), tc.want, math3d.RadToDeg(tc.want))
		}
	}
}

func TestParseAndEvalCameraMoveWithFocalLengthOnly(t *testing.T) {
	const aspect = float32(16.0 / 9.0)
	text := "version: 2\nkind: timeline\nlength: 2s\ntracks:\n  - kind: camera\n    clips:\n      - start: 0s\n        duration: 2s\n        easing: linear\n        action: move\n        focalLength: 50\n"
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse focal-length-only camera move: %v", err)
	}
	if len(c.Tracks) != 1 || len(c.Tracks[0].Clips) != 1 || c.Tracks[0].Clips[0].FocalLength == nil || *c.Tracks[0].Clips[0].FocalLength != 50 {
		t.Fatalf("parsed focal-length camera move = %+v", c)
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "cam", PosZ: 8, Camera: &sceneformat.Camera3DDoc{Current: true, FOV: sceneformat.Float32(60)}}},
		}},
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: doc, Aspect: aspect}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(2 * time.Second)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("no camera")
	}
	want := scene3d.FOVYFromFocalLength(50, 36, 24, scene3d.SensorFitAuto, aspect)
	if !(math.Abs(float64(cam.Projection.FOVY-want)) <= 1e-4) {
		t.Fatalf("end FOVY = %v, want %v", cam.Projection.FOVY, want)
	}
}

func TestTimeline3DCameraUseCameraFocalLengthOverride(t *testing.T) {
	const aspect = float32(16.0 / 9.0)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "cam", PosZ: 8, Camera: &sceneformat.Camera3DDoc{Current: true, FOV: sceneformat.Float32(60)}}},
		}},
	}
	text := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: camera
    clips:
      - start: 0s
        duration: 1s
        action: useCamera
        target: cam
        focalLength: 85
        sensorWidth: 36
        sensorFit: horizontal
`
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: doc, Aspect: aspect}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("no camera")
	}
	want := scene3d.FOVYFromFocalLength(85, 36, 24, scene3d.SensorFitHorizontal, aspect)
	if !(math.Abs(float64(cam.Projection.FOVY-want)) <= 1e-4) {
		t.Fatalf("useCamera override FOVY = %v, want %v", cam.Projection.FOVY, want)
	}
}

func TestParseCameraLensValidation(t *testing.T) {
	base := func(track string) []byte {
		return []byte("version: 2\nkind: timeline\nlength: 2s\ntracks:\n" + track)
	}
	cases := []struct {
		name, track, want string
	}{
		{
			"fov_and_focal",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 0, 5]\n        lookAt: [0, 0, 0]\n        fov: 50\n        focalLength: 50\n",
			"fov and focalLength are mutually exclusive",
		},
		{
			"fromFov_and_fromFocal",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move\n        fromFov: 50\n        fromFocalLength: 35\n        focalLength: 85\n",
			"fromFov and fromFocalLength are mutually exclusive",
		},
		{
			"fromFocal_without_focal",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move\n        toPos: [0, 0, 4]\n        fromFocalLength: 35\n",
			"fromFocalLength requires focalLength",
		},
		{
			"fromFov_with_focal_only",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move\n        fromFov: 50\n        focalLength: 85\n",
			"fromFov requires fov",
		},
		{
			"sensor_without_focal",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 0, 5]\n        lookAt: [0, 0, 0]\n        sensorWidth: 36\n",
			"sensor fields require focalLength",
		},
		{
			"bad_sensor_fit",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 0, 5]\n        lookAt: [0, 0, 0]\n        focalLength: 50\n        sensorFit: diagonal\n",
			"unknown sensorFit",
		},
		{
			"zero_focal",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move\n        focalLength: 0\n",
			"focalLength must be positive",
		},
		{
			"neg_sensor_height",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move\n        focalLength: 50\n        sensorHeight: -24\n",
			"sensorHeight must be positive",
		},
		{
			"nan_focal",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move\n        focalLength: .nan\n",
			"must be finite",
		},
		{
			"fromFocal_on_shot",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shot\n        pos: [0, 0, 5]\n        lookAt: [0, 0, 0]\n        fromFocalLength: 35\n        focalLength: 50\n",
			"belonging to another camera action",
		},
		{
			"fromFocal_on_orbit",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: orbit\n        lookAt: [0, 0, 0]\n        radius: 5\n        endAngle: 90\n        fromFocalLength: 35\n        focalLength: 50\n",
			"belonging to another camera action",
		},
		{
			"fromFocal_on_dolly",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: dolly\n        path: cam_path\n        fromFocalLength: 35\n        focalLength: 50\n",
			"belonging to another camera action",
		},
		{
			"fromFocal_on_useCamera",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: useCamera\n        target: cam\n        fromFocalLength: 35\n        focalLength: 50\n",
			"belonging to another camera action",
		},
		{
			"focal_on_shake",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: shake\n        focalLength: 50\n",
			"pose fields are not valid on shake",
		},
		{
			"focal_on_2d_hold",
			"  - kind: camera\n    clips:\n      - start: 0s\n        duration: 1s\n        action: hold\n        target: hero\n        focalLength: 50\n",
			"3D fields are not valid on 2D hold",
		},
		{
			"focal_on_actor",
			"  - kind: actor\n    target: hero\n    clips:\n      - start: 0s\n        duration: 1s\n        action: move3d\n        toPos: [1, 0, 0]\n        focalLength: 50\n",
			"belonging to another track kind",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse(base(tc.track))
			if err == nil {
				t.Fatalf("Parse succeeded, want error containing %q", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}
}
