package sceneformat_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func TestVCamComponentValidationAndUnknownFields(t *testing.T) {
	reg := sceneformat.VCamComponentRegistry()

	yamlSrc := `version: 4
name: CamScene
layers:
  - name: world
    objects:
      - id: hero
        groups: [player]
        x: 0
        y: 1
        posZ: 0
      - id: main_cam
        components:
          vcam:
            version: 1
            kind: third_person
            priority: 10
            target: hero
            distance: 6
            height: 2.5
            damping: 8
            blendDuration: 0.4
            blendCurve: ease_in_out
      - id: boss_cam
        x: 12
        y: 6
        posZ: 12
        components:
          vcam:
            version: 1
            kind: look_at
            priority: 5
            target: hero
            confiner: cam_bounds
            confinerSmoothing: 6
      - id: cam_bounds
        x: 0
        y: 5
        posZ: 0
        scaleX: 20
        scaleY: 10
        scaleZ: 20
      - id: boss_zone
        components:
          vcam_trigger:
            version: 1
            vcam: boss_cam
            priority: 50
            tag: player
`
	doc, err := sceneformat.ParseWith([]byte(yamlSrc), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith valid vcam scene: %v", err)
	}
	// Deterministic round-trip.
	out1, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	doc2, err := sceneformat.ParseWith(out1, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith 2: %v", err)
	}
	out2, err := sceneformat.Encode(doc2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if string(out1) != string(out2) {
		t.Fatalf("non-deterministic round-trip:\n%s\n---\n%s", out1, out2)
	}

	// Unknown field on vcam is refused.
	badUnknown := strings.Replace(yamlSrc, "damping: 8", "bogusField: 123", 1)
	if _, err := sceneformat.ParseWith([]byte(badUnknown), sceneformat.ParseOptions{Components: reg}); err == nil {
		t.Fatal("expected unknown field on vcam to be refused")
	}

	// Out-of-range deadZoneLeft+deadZoneRight > 1 is refused by ExtractVCam.
	badDZ := &sceneformat.ObjectDoc{
		ID: "cam",
		Components: map[string]any{
			sceneformat.VCamComponentName: map[string]any{
				"deadZoneLeft":  0.6,
				"deadZoneRight": 0.5,
			},
		},
	}
	if _, _, err := sceneformat.ExtractVCam(badDZ); err == nil {
		t.Fatal("expected deadZoneLeft+deadZoneRight > 1 to fail ExtractVCam")
	}

	// vcam_trigger without vcam is refused.
	badTrig := &sceneformat.ObjectDoc{
		ID: "trig",
		Components: map[string]any{
			sceneformat.VCamTriggerComponentName: map[string]any{
				"priority": 20,
			},
		},
	}
	if _, _, err := sceneformat.ExtractVCamTrigger(badTrig); err == nil {
		t.Fatal("expected vcam_trigger without vcam to fail ExtractVCamTrigger")
	}
}

func TestBuildVCamDirector3DTriggerZoneAndPhysics(t *testing.T) {
	yamlSrc := `version: 4
name: Trigger3D
layers:
  - name: world
    objects:
      - id: player
        groups: [player]
        x: 0
        y: 1
        posZ: 0
        components:
          body3d:
            kind: kinematic
          collider3d:
            shape: sphere
            radius: 0.5
      - id: crate
        groups: [prop]
        x: 10
        y: 1
        posZ: 0
        components:
          body3d:
            kind: kinematic
          collider3d:
            shape: box
            width: 1
            height: 1
            depth: 1
      - id: main_cam
        x: 0
        y: 3
        posZ: 8
        components:
          vcam:
            version: 1
            kind: fixed
            priority: 10
            blendDuration: 0
      - id: zone_cam
        x: 10
        y: 6
        posZ: 10
        components:
          vcam:
            version: 1
            kind: look_at
            priority: 5
            target: player
            blendDuration: 0.4
            blendCurve: linear
            confiner: level_box
      - id: level_box
        x: 0
        y: 5
        posZ: 0
        scaleX: 16
        scaleY: 12
        scaleZ: 16
      - id: zone
        x: 10
        y: 1
        posZ: 0
        components:
          trigger3d:
            shape: box
            width: 4
            height: 4
            depth: 4
          vcam_trigger:
            version: 1
            vcam: zone_cam
            priority: 50
            tag: player
`
	reg := sceneformat.NewComponentRegistry()
	if err := sceneformat.RegisterPhysicsComponents(reg); err != nil {
		t.Fatal(err)
	}
	if err := sceneformat.RegisterVCamComponents(reg); err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.ParseWith([]byte(yamlSrc), sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	ps, err := sceneformat.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("BuildPhysics: %v", err)
	}
	sys, err := built.BuildVCamDirector(1280, 720, sceneformat.VCamBuildOptions{Physics: ps})
	if err != nil {
		t.Fatalf("BuildVCamDirector: %v", err)
	}

	sys.Director.Snap()
	if got := sys.Director.Active(); got != sys.VCams["main_cam"] {
		t.Fatalf("initial active = %v, want main_cam", got)
	}

	// Crate overlaps zone, but lacks tag "player" -> main_cam stays active.
	ps.Step(16 * time.Millisecond)
	sys.Step(16 * time.Millisecond)
	if got := sys.Director.Active(); got != sys.VCams["main_cam"] {
		t.Fatalf("crate without player tag should not activate zone_cam, got %v", got.Name)
	}

	// Move player into zone -> raises zone_cam priority to 50 and blends to zone_cam.
	ps.Bodies3D["player"].Pos = physics3d.Vec3{X: 10, Y: 1, Z: 0}
	ps.Step(16 * time.Millisecond)
	sys.Step(200 * time.Millisecond)
	if got := sys.Director.Active(); got != sys.VCams["zone_cam"] {
		t.Fatalf("player inside zone should activate zone_cam, got %v", got.Name)
	}
	if !sys.Triggers["zone"].Active() {
		t.Fatal("expected zone trigger binding to report Active() == true")
	}
	// Complete blend and verify confiner keeps zone_cam inside level_box (max X = 8, max Z = 8).
	sys.Step(250 * time.Millisecond)
	pose := sys.Director.Pose3D()
	if !(pose.Pos.X <= 8.01) || !(pose.Pos.Z <= 8.01) {
		t.Fatalf("confiner did not clamp zone_cam inside level_box [-8..8], got %v", pose.Pos)
	}

	// Move player out of zone -> restores priority 5 and returns to main_cam.
	ps.Bodies3D["player"].Pos = physics3d.Vec3{X: 0, Y: 1, Z: 0}
	ps.Step(16 * time.Millisecond)
	sys.Step(500 * time.Millisecond)
	if got := sys.Director.Active(); got != sys.VCams["main_cam"] {
		t.Fatalf("player exit should restore main_cam, got %v", got.Name)
	}

	// Verify VCamComponent handlers (enable, disable, solo) work cleanly with sceneformat.Connect.
	doc.Connections = []sceneformat.ConnectionDoc{
		{From: "zone", Event: "vcam_trigger.entered", To: "zone_cam", Handler: "vcam.solo"},
		{From: "zone", Event: "vcam_trigger.exited", To: "zone_cam", Handler: "vcam.disable"},
	}
	sig, err := sceneformat.Connect(doc, reg, sys)
	if err != nil {
		t.Fatalf("Connect with vcam handlers: %v", err)
	}
	if err := sig.Emit("zone", "vcam_trigger.entered", "player"); err != nil {
		t.Fatalf("Emit entered: %v", err)
	}
	if err := sig.Update(0); err != nil {
		t.Fatalf("Signals.Update solo: %v", err)
	}
	if sys.Director.Soloed() != sys.VCams["zone_cam"] {
		t.Fatalf("expected vcam.solo handler to solo zone_cam, got %v", sys.Director.Soloed())
	}
	sys.Director.Solo(nil)
	if err := sig.Emit("zone", "vcam_trigger.exited", "player"); err != nil {
		t.Fatalf("Emit exited: %v", err)
	}
	if err := sig.Update(0); err != nil {
		t.Fatalf("Signals.Update disable: %v", err)
	}
	if sys.VCams["zone_cam"].Enabled() {
		t.Fatal("expected vcam.disable handler to disable zone_cam")
	}
}

func TestBuildVCamDirector2DRigAndGroupAndDolly(t *testing.T) {
	yamlSrc := `version: 3
name: PlatformerCam
virtualWidth: 320
virtualHeight: 180
camera:
  x: 0
  y: 0
  zoom: 1
  follow:
    offsetY: -12
    positionSpeed: 0
layers:
  - name: world
    space: world
    objects:
      - id: p1
        groups: [player]
        x: 100
        y: 80
      - id: p2
        x: 220
        y: 80
      - id: follow_cam
        components:
          vcam:
            version: 1
            kind: follow2d
            priority: 10
            target: p1
            deadZoneLeft: 0.1
            deadZoneRight: 0.1
            blendDuration: 0
      - id: group_cam
        components:
          vcam:
            version: 1
            kind: group
            priority: 5
            targets: ["p1:1", "p2:1"]
            padding: 20
            minZoom: 0.5
            maxZoom: 2.0
            blendDuration: 0
      - id: rail
        components:
          path2d:
            points:
              - {x: 0, y: 0, inX: 0, inY: 0, outX: 30, outY: 0}
              - {x: 100, y: 0, inX: -30, inY: 0, outX: 0, outY: 0}
      - id: rail_cam
        components:
          vcam:
            version: 1
            kind: dolly
            priority: 1
            path: rail
            dollySpeed: 50
            blendDuration: 0
`
	doc, err := sceneformat.Parse([]byte(yamlSrc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	cam2d := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	sys, err := built.BuildVCamDirector(320, 180, sceneformat.VCamBuildOptions{Camera2D: cam2d})
	if err != nil {
		t.Fatalf("BuildVCamDirector: %v", err)
	}

	sys.Director.Snap()
	// follow2d inherits CameraDoc.Follow offsetY=-12 -> (100, 68).
	if !(math.Abs(float64(cam2d.X-100)) <= 0.1) || !(math.Abs(float64(cam2d.Y-68)) <= 0.1) {
		t.Fatalf("follow2d pose = (%v, %v), want (100, 68)", cam2d.X, cam2d.Y)
	}

	// Switch to group_cam -> centers between (100, 80) and (220, 80) at X=160.
	sys.Director.SetPriority(sys.VCams["group_cam"], 20)
	sys.Step(16 * time.Millisecond)
	if !(math.Abs(float64(cam2d.X-160)) <= 0.5) {
		t.Fatalf("group_cam X = %v, want 160", cam2d.X)
	}

	// Switch to rail_cam -> advances along path2d.
	sys.Director.SetPriority(sys.VCams["rail_cam"], 30)
	sys.Step(1 * time.Second)
	if !(math.Abs(float64(cam2d.X-50)) <= 2) {
		t.Fatalf("rail_cam X = %v, want ~50", cam2d.X)
	}
	_ = camera.Dim2D
}

// A vcam's blendCurve has no key handles, so "bezier" is not taken as an ease (which would quietly blend linearly) but as a curve file path, which needs a file to load.
func TestVCamBlendCurveRefusesBezierAsAnEase(t *testing.T) {
	src := `version: 4
name: CamScene
layers:
  - name: world
    objects:
      - id: main_cam
        components:
          vcam:
            version: 1
            kind: fixed
            blendDuration: 0.5
            blendCurve: bezier
`
	doc, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{Components: sceneformat.VCamComponentRegistry()})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if _, err := built.BuildVCamDirector(1280, 720, sceneformat.VCamBuildOptions{}); err == nil || !strings.Contains(err.Error(), "bezier") {
		t.Fatalf("BuildVCamDirector with blendCurve bezier = %v, want an error naming the curve", err)
	}
}
