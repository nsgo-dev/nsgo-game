package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestCameraFollowAndShakeRoundTripAndBuild(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version:       sceneformat.CurrentVersion,
		Name:          "Platformer Stage",
		VirtualWidth:  320,
		VirtualHeight: 180,
		Camera: &sceneformat.CameraDoc{
			X:        160,
			Y:        90,
			Zoom:     sceneformat.Float32(1.5),
			Rotation: 0.1,
			Bounds:   &sceneformat.BoundsDoc{X: 0, Y: 0, Width: 1280, Height: 360},
			Follow: &sceneformat.CameraFollowDoc{
				OffsetX:        12,
				OffsetY:        -24,
				DeadZone:       &sceneformat.CameraDeadZoneDoc{Left: 0.1, Right: 0.15, Top: 0.1, Bottom: 0.2},
				LookAheadX:     0.25,
				LookAheadY:     0.1,
				MaxLookAhead:   48,
				PositionSpeed:  8,
				RotationSpeed:  5,
				ZoomSpeed:      4,
				LimitSpeed:     6,
				FollowRotation: true,
			},
			Shake: &sceneformat.CameraShakeDoc{
				MaxOffset: 18,
				MaxRoll:   0.06,
				Frequency: 14,
				Decay:     1.8,
				Seed:      42,
			},
		},
	}

	raw1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	parsed, err := sceneformat.Parse(raw1)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	raw2, err := sceneformat.Encode(parsed)
	if err != nil {
		t.Fatalf("Encode round-trip: %v", err)
	}
	if !bytes.Equal(raw1, raw2) {
		t.Fatalf("round-trip mismatch:\n--- first ---\n%s\n--- second ---\n%s", raw1, raw2)
	}

	// Build produces deep-cloned camera and wires NewCamera / NewCameraRig cleanly.
	built, err := sceneformat.Build(parsed, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	built.Camera.Follow.DeadZone.Left = 0.2
	if parsed.Camera.Follow.DeadZone.Left != 0.1 {
		t.Fatal("mutating BuiltScene.Camera.Follow.DeadZone mutated parsed SceneDoc")
	}
	built.Camera.Follow.DeadZone.Left = 0.1

	cam := built.NewCamera()
	if cam.X != 160 || cam.Y != 90 || cam.Zoom != 1.5 || cam.Rotation != 0.1 || cam.Width != 320 || cam.Height != 180 {
		t.Fatalf("NewCamera = %+v", cam)
	}
	if cam.Bounds == nil || cam.Bounds.Size.Width != 1280 || cam.Bounds.Size.Height != 360 {
		t.Fatalf("NewCamera Bounds = %+v", cam.Bounds)
	}
	if cam.ShakeSeed != 42 || cam.ShakeProfile.MaxOffset != 18 || cam.ShakeProfile.MaxRoll != 0.06 || cam.ShakeProfile.Frequency != 14 || cam.ShakeProfile.Decay != 1.8 {
		t.Fatalf("NewCamera Shake = seed:%d profile:%+v", cam.ShakeSeed, cam.ShakeProfile)
	}

	rig := built.NewCameraRig(cam)
	if rig.Camera != cam || rig.Offset != (core.Point{X: 12, Y: -24}) ||
		rig.LookAhead != (core.Point{X: 0.25, Y: 0.1}) || rig.MaxLookAhead != 48 ||
		rig.PositionSpeed != 8 || rig.RotationSpeed != 5 || rig.ZoomSpeed != 4 ||
		rig.LimitSpeed != 6 || !rig.FollowRotation {
		t.Fatalf("NewCameraRig = %+v", rig)
	}
	rig.Step(core.Point{X: 400, Y: 200}, core.Point{X: 100, Y: 0}, 0.2, time.Second/60)
	if cam.X == 160 {
		t.Fatal("NewCameraRig.Step did not move camera toward distant target")
	}
}

func TestCameraDocOmittedFollowAndShakeStayClean(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: 1,
		Camera:  &sceneformat.CameraDoc{X: 100, Y: 50},
	}
	raw, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if strings.Contains(string(raw), "follow:") || strings.Contains(string(raw), "shake:") {
		t.Fatalf("zero Follow/Shake should be omitted from YAML:\n%s", raw)
	}
}

func TestCameraFollowAndShakeValidation(t *testing.T) {
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	cases := []struct {
		name string
		cam  *sceneformat.CameraDoc
		want string
	}{
		{
			name: "nan offsetX",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{OffsetX: nan}},
			want: "offsetX",
		},
		{
			name: "inf lookAheadY",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{LookAheadY: inf}},
			want: "lookAheadY",
		},
		{
			name: "negative maxLookAhead",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{MaxLookAhead: -1}},
			want: "maxLookAhead",
		},
		{
			name: "negative positionSpeed",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{PositionSpeed: -2}},
			want: "positionSpeed",
		},
		{
			name: "negative rotationSpeed",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{RotationSpeed: -0.5}},
			want: "rotationSpeed",
		},
		{
			name: "negative zoomSpeed",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{ZoomSpeed: -1}},
			want: "zoomSpeed",
		},
		{
			name: "negative limitSpeed",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{LimitSpeed: -1}},
			want: "limitSpeed",
		},
		{
			name: "negative deadZone left",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{DeadZone: &sceneformat.CameraDeadZoneDoc{Left: -0.1}}},
			want: "left",
		},
		{
			name: "deadZone right > 1",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{DeadZone: &sceneformat.CameraDeadZoneDoc{Right: 1.1}}},
			want: "right",
		},
		{
			name: "deadZone left+right > 1",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{DeadZone: &sceneformat.CameraDeadZoneDoc{Left: 0.6, Right: 0.5}}},
			want: "left+right",
		},
		{
			name: "deadZone top+bottom > 1",
			cam:  &sceneformat.CameraDoc{Follow: &sceneformat.CameraFollowDoc{DeadZone: &sceneformat.CameraDeadZoneDoc{Top: 0.7, Bottom: 0.4}}},
			want: "top+bottom",
		},
		{
			name: "negative shake maxOffset",
			cam:  &sceneformat.CameraDoc{Shake: &sceneformat.CameraShakeDoc{MaxOffset: -4}},
			want: "maxOffset",
		},
		{
			name: "negative shake maxRoll",
			cam:  &sceneformat.CameraDoc{Shake: &sceneformat.CameraShakeDoc{MaxRoll: -0.1}},
			want: "maxRoll",
		},
		{
			name: "nan shake frequency",
			cam:  &sceneformat.CameraDoc{Shake: &sceneformat.CameraShakeDoc{Frequency: nan}},
			want: "frequency",
		},
		{
			name: "negative shake decay",
			cam:  &sceneformat.CameraDoc{Shake: &sceneformat.CameraShakeDoc{Decay: -1}},
			want: "decay",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := sceneformat.Validate(&sceneformat.SceneDoc{Version: 1, Camera: tc.cam})
			if err == nil {
				t.Fatalf("expected validation error containing %q, got nil", tc.want)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
		})
	}

	// Unknown keys under camera.follow and camera.shake are refused by Parse.
	for _, yml := range []string{
		"version: 1\ncamera:\n  follow:\n    bogus: 1\n",
		"version: 1\ncamera:\n  follow:\n    deadZone:\n      bogus: 0.1\n",
		"version: 1\ncamera:\n  shake:\n    bogus: 1\n",
	} {
		if _, err := sceneformat.Parse([]byte(yml)); err == nil {
			t.Fatalf("expected unknown field error for:\n%s", yml)
		}
	}
}

func TestMergeCameraFollowAndShake(t *testing.T) {
	base := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Camera: &sceneformat.CameraDoc{
			X: 100, Y: 50,
			Follow: &sceneformat.CameraFollowDoc{
				OffsetY:       -10,
				DeadZone:      &sceneformat.CameraDeadZoneDoc{Left: 0.1, Right: 0.1, Top: 0.1, Bottom: 0.1},
				PositionSpeed: 6,
			},
			Shake: &sceneformat.CameraShakeDoc{MaxOffset: 16, Decay: 1.5, Seed: 1},
		},
	}
	ours := base.Clone()
	ours.Camera.Follow.PositionSpeed = 10
	ours.Camera.Follow.DeadZone.Left = 0.15
	ours.Camera.Shake.MaxOffset = 20

	theirs := base.Clone()
	theirs.Camera.Follow.LimitSpeed = 8
	theirs.Camera.Follow.DeadZone.Bottom = 0.2
	theirs.Camera.Shake.Decay = 2.0

	res, err := sceneformat.Merge(base, ours, theirs)
	if err != nil {
		t.Fatalf("Merge: %v", err)
	}
	if len(res.Conflicts) != 0 {
		t.Fatalf("expected clean merge, got conflicts: %+v", res.Conflicts)
	}
	f := res.Doc.Camera.Follow
	if f.PositionSpeed != 10 || f.LimitSpeed != 8 || f.DeadZone.Left != 0.15 || f.DeadZone.Bottom != 0.2 {
		t.Fatalf("merged follow = %+v, dz = %+v", f, f.DeadZone)
	}
	if s := res.Doc.Camera.Shake; s.MaxOffset != 20 || s.Decay != 2.0 {
		t.Fatalf("merged shake = %+v", s)
	}
}
