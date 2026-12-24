package cutscene_test

import (
	"bytes"
	"errors"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const simReproSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: box
            width: 10
            height: 0.2
            depth: 10
      - id: crate
        mesh: box
        y: 4
        rotZ: 0.4
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 2
            restitution: 0.3
          collider3d:
            version: 1
            shape: box
`

const simReproCutsceneYAML = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/drop.scene.yaml
length: 3s
tracks:
  - id: sim
    name: Simulation
    kind: simulation
    clips:
      - id: fall
        start: 500ms
        duration: 2.5s
`

type simDropRig struct {
	doc   *sceneformat.SceneDoc
	built *scenemodel.Built
	world *physics3d.World
	floor *physics3d.Body
	crate *physics3d.Body
}

func newSimDropRig(t *testing.T) *simDropRig {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(simReproSceneYAML))
	if err != nil {
		t.Fatalf("parse repro scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	w := physics3d.NewWorld()
	floor := w.AddBody(physics3d.NewStaticBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 5, Y: 0.1, Z: 5}}),
		physics3d.Vec3{X: 0, Y: 0, Z: 0},
	))
	crateDef := physics3d.NewDynamicBody(
		physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
		physics3d.Vec3{X: 0, Y: 4, Z: 0},
		2,
	)
	crateDef.Rot = physics3d.QuatFromAxisAngle(physics3d.Vec3{Z: 1}, 0.4)
	crateDef.Restitution = 0.3
	crate := w.AddBody(crateDef)
	return &simDropRig{
		doc:   doc,
		built: built,
		world: w,
		floor: floor,
		crate: crate,
	}
}

func (r *simDropRig) target() cutscene.TimelineTarget {
	return cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built:   r.built,
			Doc:     r.doc,
			Physics: r.world,
			PhysicsBodies: map[string]*physics3d.Body{
				"floor": r.floor,
				"crate": r.crate,
			},
		},
	}
}

func stepPlayerTo(tl *cutscene.TimelinePlayer, target time.Duration) {
	const dt = time.Second / 60
	for tl.Time() < target {
		step := min(dt, target-tl.Time())
		tl.Update(step)
	}
}

func TestSimulationTrackParseValidateAndRoundTrip(t *testing.T) {
	if !cutscene.IsBuiltinTrackKind(cutscene.TrackSimulation) || !slices.Contains(cutscene.TrackKinds(), cutscene.TrackSimulation) {
		t.Fatalf("TrackSimulation missing from built-in track kinds: %v", cutscene.TrackKinds())
	}

	// Canonical round-trip with omitted hold, explicit hold: true, and hold: false.
	const doc = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/drop.scene.yaml
length: 1m5s
tracks:
  - id: sim
    name: Simulation
    kind: simulation
    clips:
      - id: fall
        start: 500ms
        duration: 2.5s
      - id: settle
        start: 3s
        duration: 1m0s
        hold: false
      - id: end_hold
        start: 1m3s
        duration: 2s
        hold: true
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse valid simulation cutscene: %v", err)
	}
	if len(c.Tracks) != 1 || c.Tracks[0].Kind != cutscene.TrackSimulation || len(c.Tracks[0].Clips) != 3 {
		t.Fatalf("unexpected parsed track: %+v", c.Tracks)
	}
	if c.Tracks[0].Clips[0].Hold != nil {
		t.Fatalf("clip 0 hold = %v, want nil", *c.Tracks[0].Clips[0].Hold)
	}
	if c.Tracks[0].Clips[1].Hold == nil || *c.Tracks[0].Clips[1].Hold {
		t.Fatalf("clip 1 hold = %v, want false", c.Tracks[0].Clips[1].Hold)
	}
	if c.Tracks[0].Clips[2].Hold == nil || !*c.Tracks[0].Clips[2].Hold {
		t.Fatalf("clip 2 hold = %v, want true", c.Tracks[0].Clips[2].Hold)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != doc {
		t.Fatalf("round trip changed the file:\n%s\nwant:\n%s", out, doc)
	}

	// Refusals with *loaderr.Error carrying line, column, and field path.
	cases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name: "target rejected on simulation track",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - id: sim
    kind: simulation
    target: crate
    clips:
      - start: 0s
        duration: 2s
`,
			wantField: "tracks[0].target",
		},
		{
			name: "overlapping clips rejected",
			yaml: `version: 2
kind: timeline
length: 4s
tracks:
  - id: sim
    kind: simulation
    clips:
      - start: 0s
        duration: 2s
      - start: 1.5s
        duration: 2s
`,
			wantField: "tracks[0].clips[1].start",
		},
		{
			name: "duration over 60s rejected",
			yaml: `version: 2
kind: timeline
length: 70s
tracks:
  - id: sim
    kind: simulation
    clips:
      - start: 0s
        duration: 60s1ms
`,
			wantField: "tracks[0].clips[0].duration",
		},
		{
			name: "easing rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        easing: easeIn
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "gltfClip rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        gltfClip: Walk
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "easeIn rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        easeIn: 200ms
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "target rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        target: crate
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "action rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        action: move3d
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "2D action mixed with simulation track rejected",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: actor
    target: hero
    clips:
      - start: 0s
        duration: 1s
        action: walk
        toX: 10
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
`,
			wantField: "tracks[1].kind",
		},
		{
			name: "clipOffset rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        clipOffset: 200ms
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "velocity rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        velocity: [1, 0, 0]
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "copy fields rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        location: xyz
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "parent fields rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        parent: hand
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "blend rejected on simulation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: simulation
    clips:
      - start: 0s
        duration: 1s
        blend: add
`,
			wantField: "tracks[0].clips[0].blend",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.Parse([]byte(tc.yaml))
			if err == nil {
				t.Fatalf("expected Parse to fail for %s", tc.name)
			}
			le, ok := loaderr.As(err)
			if !ok {
				t.Fatalf("expected *loaderr.Error, got %T: %v", err, err)
			}
			if le.Field != tc.wantField {
				t.Errorf("Field = %q, want %q (err: %v)", le.Field, tc.wantField, err)
			}
			if le.Line <= 0 || le.Column <= 0 {
				t.Errorf("expected positive line and column, got line=%d col=%d (err: %v)", le.Line, le.Column, err)
			}
		})
	}
}

func TestSimulationTrackRequiresPhysics(t *testing.T) {
	c, err := cutscene.Parse([]byte(simReproCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	doc, err := sceneformat.Parse([]byte(simReproSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	for _, tc := range []struct {
		name   string
		target cutscene.TimelineTarget
	}{
		{"nil Scene3D", cutscene.TimelineTarget{Doc: doc}},
		{"nil Physics on Scene3D", cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := cutscene.NewTimelinePlayer(c, tc.target)
			if err == nil {
				t.Fatal("expected NewTimelinePlayer to fail when Physics is nil")
			}
			if !strings.Contains(err.Error(), "sim") && !strings.Contains(err.Error(), "track 0") {
				t.Errorf("error should name the simulation track, got: %v", err)
			}
			var tfe *cutscene.TimelineFieldError
			if !errors.As(err, &tfe) || tfe.Field != "tracks[0].kind" {
				t.Errorf("TimelineFieldError = %+v, want field tracks[0].kind", tfe)
			}
			le, ok := loaderr.As(err)
			if !ok || le.Field != "tracks[0].kind" {
				t.Errorf("loaderr.As = %+v (ok=%v), want field tracks[0].kind", le, ok)
			}
		})
	}
}

func TestSimulationDeterminismSeekMatchesStepping(t *testing.T) {
	c, err := cutscene.Parse([]byte(simReproCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	times := []time.Duration{
		0,
		500 * time.Millisecond,
		1 * time.Second,
		2900 * time.Millisecond,
	}
	wantChecksums := make(map[time.Duration]uint64, len(times))

	for _, at := range times {
		stepRig := newSimDropRig(t)
		stepTL, err := cutscene.NewTimelinePlayer(c, stepRig.target())
		if err != nil {
			t.Fatalf("NewTimelinePlayer(step): %v", err)
		}
		stepTL.Play()
		stepPlayerTo(stepTL, at)
		stepSum := stepRig.world.Checksum()
		wantChecksums[at] = stepSum

		seekRig := newSimDropRig(t)
		seekTL, err := cutscene.NewTimelinePlayer(c, seekRig.target())
		if err != nil {
			t.Fatalf("NewTimelinePlayer(seek): %v", err)
		}
		seekTL.Seek(at)
		seekSum := seekRig.world.Checksum()
		if seekSum != stepSum {
			t.Fatalf("at %v: Seek checksum %#x != stepped Update checksum %#x", at, seekSum, stepSum)
		}
	}

	// Verify crate actually falls and settles during the simulation.
	if wantChecksums[0] != wantChecksums[500*time.Millisecond] {
		t.Fatalf("at 0s and clip start 0.5s, checksums should both be initial snapshot: %#x vs %#x", wantChecksums[0], wantChecksums[500*time.Millisecond])
	}
	if wantChecksums[1*time.Second] == wantChecksums[0] {
		t.Fatal("crate did not move by t=1s")
	}
	if wantChecksums[2900*time.Millisecond] == wantChecksums[1*time.Second] {
		t.Fatal("simulation did not advance between t=1s and t=2.9s")
	}

	// Verify out-of-order seeks 2.9s, 0.5s, 2.9s, 1s produce identical checksums.
	oooRig := newSimDropRig(t)
	oooTL, err := cutscene.NewTimelinePlayer(c, oooRig.target())
	if err != nil {
		t.Fatalf("NewTimelinePlayer(ooo): %v", err)
	}
	order := []time.Duration{
		2900 * time.Millisecond,
		500 * time.Millisecond,
		2900 * time.Millisecond,
		1 * time.Second,
	}
	for i, at := range order {
		oooTL.Seek(at)
		if got := oooRig.world.Checksum(); got != wantChecksums[at] {
			t.Fatalf("out-of-order seek #%d (%v): checksum %#x != want %#x", i, at, got, wantChecksums[at])
		}
	}
}

func TestSimulationTracksUseFurthestActiveState(t *testing.T) {
	const multiTrack = `version: 2
kind: timeline
scene: scenes/drop.scene.yaml
length: 3s
tracks:
  - id: long
    kind: simulation
    clips:
      - id: long
        start: 0s
        duration: 2.5s
  - id: short
    kind: simulation
    clips:
      - id: short
        start: 0s
        duration: 1s
`
	const singleTrack = `version: 2
kind: timeline
scene: scenes/drop.scene.yaml
length: 3s
tracks:
  - id: long
    kind: simulation
    clips:
      - id: long
        start: 0s
        duration: 2.5s
`
	multi, err := cutscene.Parse([]byte(multiTrack))
	if err != nil {
		t.Fatalf("Parse multi-track simulation: %v", err)
	}
	single, err := cutscene.Parse([]byte(singleTrack))
	if err != nil {
		t.Fatalf("Parse single-track simulation: %v", err)
	}
	if len(multi.Tracks) != 2 {
		t.Fatalf("parsed %d simulation tracks, want 2", len(multi.Tracks))
	}

	multiRig := newSimDropRig(t)
	multiPlayer, err := cutscene.NewTimelinePlayer(multi, multiRig.target())
	if err != nil {
		t.Fatalf("NewTimelinePlayer(multi): %v", err)
	}
	multiPlayer.Seek(1500 * time.Millisecond)

	singleRig := newSimDropRig(t)
	singlePlayer, err := cutscene.NewTimelinePlayer(single, singleRig.target())
	if err != nil {
		t.Fatalf("NewTimelinePlayer(single): %v", err)
	}
	singlePlayer.Seek(1500 * time.Millisecond)
	if got, want := multiRig.world.Checksum(), singleRig.world.Checksum(); got != want {
		t.Fatalf("multi-track checksum %#x != furthest active state %#x", got, want)
	}

	// Verify multi-track stepped Update matches Seek bit-for-bit as well.
	stepRig := newSimDropRig(t)
	stepPlayer, err := cutscene.NewTimelinePlayer(multi, stepRig.target())
	if err != nil {
		t.Fatalf("NewTimelinePlayer(step): %v", err)
	}
	stepPlayer.Play()
	stepPlayerTo(stepPlayer, 1500*time.Millisecond)
	if got, want := stepRig.world.Checksum(), singleRig.world.Checksum(); got != want {
		t.Fatalf("multi-track stepped checksum %#x != furthest active state %#x", got, want)
	}
}

func TestSimulationComposesWithBuildPhysicsJoint3DAndCutsceneTracks(t *testing.T) {
	// Scene with body3d + collider3d + joint3d (hinge) plus follower objects driven by copy, driver and parent tracks.
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: post
        mesh: box
        x: 0
        y: 2
        scaleX: 0.2
        scaleY: 0.2
        scaleZ: 0.2
        components:
          body3d:
            version: 1
            kind: static
          collider3d:
            version: 1
            shape: box
            width: 0.2
            height: 0.2
            depth: 0.2
      - id: door
        mesh: box
        x: 1
        y: 2
        components:
          body3d:
            version: 1
            kind: dynamic
            mass: 2
          collider3d:
            version: 1
            shape: box
      - id: door_hinge
        x: 0
        y: 2
        components:
          joint3d:
            version: 1
            kind: hinge
            bodyA: post
            bodyB: door
            axisZ: 1
      - id: shadow
        mesh: box
        y: 0
      - id: gauge
        mesh: box
        y: 0
      - id: badge
        mesh: box
        x: 1
        y: 2.5
`
	const cutYAML = `version: 2
kind: timeline
scene: scenes/hinge.scene.yaml
length: 2s
tracks:
  - id: sim
    kind: simulation
    clips:
      - id: swing
        start: 0s
        duration: 2s
  - id: copy_loc
    kind: copy
    target: shadow
    clips:
      - start: 0s
        duration: 2s
        target: door
        location: xz
  - id: drive_gauge
    kind: driver
    target: gauge
    property: y
    expr: "door.y * 0.5"
    clips:
      - start: 0s
        duration: 2s
  - id: carry_badge
    kind: parent
    target: badge
    clips:
      - start: 500ms
        duration: 1.5s
        parent: door
        keepWorld: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	phys, err := scenemodel.BuildPhysics(built, nil, nil)
	if err != nil {
		t.Fatalf("scenemodel.BuildPhysics: %v", err)
	}
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built:         built,
			Doc:           doc,
			Physics:       phys.World,
			PhysicsBodies: phys.Bodies,
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	tl.Seek(800 * time.Millisecond)
	doorPos := built.Objects["door"].Local.Pos
	if !(doorPos.Y < 1.95) {
		t.Fatalf("hinged door did not swing down under gravity, y = %v", doorPos.Y)
	}
	shadowPos := built.Objects["shadow"].Local.Pos
	if !(math.Abs(float64(shadowPos.X-doorPos.X)) <= 1e-4) || !(math.Abs(float64(shadowPos.Z-doorPos.Z)) <= 1e-4) {
		t.Fatalf("copy track shadow xz = (%v, %v), want door xz (%v, %v)", shadowPos.X, shadowPos.Z, doorPos.X, doorPos.Z)
	}
	gaugeY := built.Objects["gauge"].Local.Pos.Y
	if !(math.Abs(float64(gaugeY-doorPos.Y*0.5)) <= 1e-3) {
		t.Fatalf("driver track gauge.y = %v, want %v", gaugeY, doorPos.Y*0.5)
	}
	badgeYAt800 := built.Objects["badge"].Local.Pos.Y
	if !(math.Abs(float64(badgeYAt800-2.5)) >= 1e-3) {
		t.Fatalf("parent track badge did not follow swinging door, y = %v", badgeYAt800)
	}

	// Out-of-order seek matches deterministic checksum and node positions.
	sum800 := phys.World.Checksum()
	tl.Seek(200 * time.Millisecond)
	tl.Seek(800 * time.Millisecond)
	if got := phys.World.Checksum(); got != sum800 {
		t.Fatalf("out-of-order seek checksum %#x != %#x", got, sum800)
	}
	if built.Objects["badge"].Local.Pos.Y != badgeYAt800 {
		t.Fatalf("out-of-order seek badge.y = %v, want %v", built.Objects["badge"].Local.Pos.Y, badgeYAt800)
	}
}

func TestSimulationPoseWriteBackHoldResetAndSkip(t *testing.T) {
	// Clip [0.5s, 2.0s] inside a 3s cutscene so we can observe before-start, in-clip, and post-clip behavior.
	makeCutscene := func(holdLine string) cutscene.Cutscene {
		raw := `version: 2
kind: timeline
scene: scenes/drop.scene.yaml
length: 3s
skippable: true
tracks:
  - id: sim
    kind: simulation
    clips:
      - id: fall
        start: 500ms
        duration: 1.5s
` + holdLine
		c, err := cutscene.Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		return c
	}

	// 1. Default hold (omitted -> true) and explicit hold: true keep the final pose after the clip.
	for _, tc := range []struct {
		name     string
		holdLine string
	}{
		{"default hold", ""},
		{"explicit hold true", "        hold: true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newSimDropRig(t)
			initChecksum := rig.world.Checksum()
			tl, err := cutscene.NewTimelinePlayer(makeCutscene(tc.holdLine), rig.target())
			if err != nil {
				t.Fatalf("NewTimelinePlayer: %v", err)
			}

			// Before start: initial pose is shown.
			tl.Seek(250 * time.Millisecond)
			crateNode := rig.built.Objects["crate"]
			floorNode := rig.built.Objects["floor"]
			if !(math.Abs(float64(crateNode.Local.Pos.Y-4)) <= 1e-4) {
				t.Fatalf("before start: crate node y = %v, want 4", crateNode.Local.Pos.Y)
			}
			if rig.world.Checksum() != initChecksum {
				t.Fatalf("before start: checksum %#x != init %#x", rig.world.Checksum(), initChecksum)
			}

			// At end of clip (2.0s) and after clip (2.5s): held final pose matches.
			tl.Seek(2 * time.Second)
			endPos := crateNode.Local.Pos
			endRot := crateNode.Local.Rot
			endChecksum := rig.world.Checksum()
			if !(endPos.Y < 3.5) {
				t.Fatalf("at clip end: expected crate to have fallen, got y = %v", endPos.Y)
			}
			// Floor keeps its authored scale.
			if floorNode.Local.Scale != (math3d.Vec3{X: 10, Y: 0.2, Z: 10}) {
				t.Fatalf("floor scale changed to %+v", floorNode.Local.Scale)
			}

			tl.Seek(2500 * time.Millisecond)
			if crateNode.Local.Pos != endPos || crateNode.Local.Rot != endRot {
				t.Fatalf("after clip with hold=true: pos=%+v rot=%+v, want pos=%+v rot=%+v", crateNode.Local.Pos, crateNode.Local.Rot, endPos, endRot)
			}
			if rig.world.Checksum() != endChecksum {
				t.Fatalf("after clip with hold=true: checksum %#x != end %#x", rig.world.Checksum(), endChecksum)
			}
			// Scene doc was updated alongside the scene3d.Node.
			crateDoc := &rig.doc.Layers[0].Objects[1]
			if !(math.Abs(float64(crateDoc.Y-endPos.Y)) <= 1e-4) {
				t.Fatalf("crate ObjectDoc.Y = %v, want %v", crateDoc.Y, endPos.Y)
			}

			// Reset restores initial snapshot pose and checksum.
			tl.Reset()
			if rig.world.Checksum() != initChecksum {
				t.Fatalf("after Reset: checksum %#x != init %#x", rig.world.Checksum(), initChecksum)
			}
			if !(math.Abs(float64(crateNode.Local.Pos.Y-4)) <= 1e-4) {
				t.Fatalf("after Reset: crate node y = %v, want 4", crateNode.Local.Pos.Y)
			}
			if !(math.Abs(float64(crateDoc.Y-4)) <= 1e-4) {
				t.Fatalf("after Reset: crate doc y = %v, want 4", crateDoc.Y)
			}

			// Skip evaluates final pose at length (which holds endPos).
			tl.Play()
			if !tl.Skip() {
				t.Fatal("Skip returned false")
			}
			if crateNode.Local.Pos != endPos || rig.world.Checksum() != endChecksum {
				t.Fatalf("after Skip: pos=%+v checksum=%#x, want pos=%+v checksum=%#x", crateNode.Local.Pos, rig.world.Checksum(), endPos, endChecksum)
			}
		})
	}

	// 2. hold: false returns to the initial snapshot pose after the clip ends.
	t.Run("hold false restores initial pose", func(t *testing.T) {
		rig := newSimDropRig(t)
		initChecksum := rig.world.Checksum()
		tl, err := cutscene.NewTimelinePlayer(makeCutscene("        hold: false\n"), rig.target())
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		crateNode := rig.built.Objects["crate"]

		tl.Seek(1500 * time.Millisecond)
		if !(crateNode.Local.Pos.Y < 3.5) {
			t.Fatalf("mid-clip crate should have fallen, got y = %v", crateNode.Local.Pos.Y)
		}

		tl.Seek(2500 * time.Millisecond)
		if rig.world.Checksum() != initChecksum {
			t.Fatalf("after clip with hold=false: checksum %#x != init %#x", rig.world.Checksum(), initChecksum)
		}
		if !(math.Abs(float64(crateNode.Local.Pos.Y-4)) <= 1e-4) {
			t.Fatalf("after clip with hold=false: crate node y = %v, want 4", crateNode.Local.Pos.Y)
		}
		if !(math.Abs(float64(rig.doc.Layers[0].Objects[1].Y-4)) <= 1e-4) {
			t.Fatalf("after clip with hold=false: crate doc y = %v, want 4", rig.doc.Layers[0].Objects[1].Y)
		}
	})

	// 3. Custom Scene3DTarget.Node lookup works even when Built is nil.
	t.Run("custom Node callback without Built", func(t *testing.T) {
		rig := newSimDropRig(t)
		crateNode := scene3d.NewNode("crate")
		crateNode.Local.Pos = math3d.Vec3{Y: 4}
		tl, err := cutscene.NewTimelinePlayer(makeCutscene(""), cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Node: func(id string) *scene3d.Node {
					if id == "crate" {
						return crateNode
					}
					return nil
				},
				Physics: rig.world,
				PhysicsBodies: map[string]*physics3d.Body{
					"crate": rig.crate,
				},
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		tl.Seek(1500 * time.Millisecond)
		if !(crateNode.Local.Pos.Y < 3.5) {
			t.Fatalf("custom Node crate y = %v, want < 3.5", crateNode.Local.Pos.Y)
		}
		tl.Seek(250 * time.Millisecond)
		if !(math.Abs(float64(crateNode.Local.Pos.Y-4)) <= 1e-4) {
			t.Fatalf("custom Node before start y = %v, want 4", crateNode.Local.Pos.Y)
		}
	})
}

func TestSimulationEvaluationOrderAndKinematicBody(t *testing.T) {
	t.Run("actor and animation overwrite physics pose after simulation", func(t *testing.T) {
		rig := newSimDropRig(t)
		animYAML := `version: 1
type: animation
length: 1
tracks:
  - property: y
    keys:
      - {time: 0, value: 9}
      - {time: 1, value: 9}
`
		raw := `version: 2
kind: timeline
length: 3s
tracks:
  - id: sim
    kind: simulation
    clips:
      - start: 0s
        duration: 3s
  - id: override_anim
    kind: animation
    target: crate
    clips:
      - start: 1s
        duration: 1s
        animation: anims/pin.anim.yaml
`
		c, err := cutscene.Parse([]byte(raw))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		target := rig.target()
		target.FS = fstest.MapFS{"anims/pin.anim.yaml": {Data: []byte(animYAML)}}
		tl, err := cutscene.NewTimelinePlayer(c, target)
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		crateNode := rig.built.Objects["crate"]

		// Before animation clip (0.5s): physics pose wins.
		tl.Seek(500 * time.Millisecond)
		if !(crateNode.Local.Pos.Y < 3.8) {
			t.Fatalf("at 0.5s expected simulated fall, got y = %v", crateNode.Local.Pos.Y)
		}
		// During animation clip (1.5s): animation overwrites physics pose to y = 9.
		tl.Seek(1500 * time.Millisecond)
		if !(math.Abs(float64(crateNode.Local.Pos.Y-9)) <= 1e-3) {
			t.Fatalf("at 1.5s expected animation override y=9, got %v", crateNode.Local.Pos.Y)
		}
		// After animation clip (2.5s): physics pose is visible again (crate rested near floor).
		tl.Seek(2500 * time.Millisecond)
		if !(crateNode.Local.Pos.Y < 2.0) {
			t.Fatalf("at 2.5s expected simulated crate near floor, got y = %v", crateNode.Local.Pos.Y)
		}
	})

	t.Run("kinematic body driven by actor move3d pushes dynamic crate deterministically", func(t *testing.T) {
		sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.5
        scaleX: 20
        scaleY: 1
        scaleZ: 20
      - id: pusher
        mesh: box
        x: -1.5
        y: 0.5
      - id: crate
        mesh: box
        x: 0
        y: 0.5
`
		cutYAML := `version: 2
kind: timeline
length: 2s
tracks:
  - id: sim
    kind: simulation
    clips:
      - start: 0s
        duration: 2s
  - id: move_pusher
    kind: actor
    target: pusher
    clips:
      - start: 0s
        duration: 1s
        action: move3d
        fromPos: [-1.5, 0.5, 0]
        toPos: [1.5, 0.5, 0]
`
		c, err := cutscene.Parse([]byte(cutYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		buildRig := func() (*scenemodel.Built, *physics3d.World, *physics3d.Body, *physics3d.Body) {
			doc, err := sceneformat.Parse([]byte(sceneYAML))
			if err != nil {
				t.Fatalf("parse scene: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			w := physics3d.NewWorld()
			w.AddBody(physics3d.NewStaticBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 10, Y: 0.5, Z: 10}}),
				physics3d.Vec3{Y: -0.5},
			))
			pusher := w.AddBody(physics3d.Body{
				Shape:     physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
				Pos:       physics3d.Vec3{X: -1.5, Y: 0.5},
				Mass:      1,
				Kinematic: true,
			})
			crate := w.AddBody(physics3d.NewDynamicBody(
				physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}),
				physics3d.Vec3{X: 0, Y: 0.5},
				1,
			))
			return built, w, pusher, crate
		}

		// Stepped playback to 1s.
		b1, w1, p1, cr1 := buildRig()
		tl1, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Built:         b1,
				Physics:       w1,
				PhysicsBodies: map[string]*physics3d.Body{"pusher": p1, "crate": cr1},
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer(1): %v", err)
		}
		tl1.Play()
		stepPlayerTo(tl1, 1*time.Second)

		if !(cr1.Pos.X >= 1.5) {
			t.Fatalf("expected kinematic pusher to push crate to x >= 1.5, got x = %v", cr1.Pos.X)
		}
		if !(math.Abs(float64(b1.Objects["pusher"].Local.Pos.X-1.5)) <= 1e-3) {
			t.Fatalf("pusher node x = %v, want 1.5", b1.Objects["pusher"].Local.Pos.X)
		}

		// Direct Seek(1s) matches stepped playback bit-for-bit.
		b2, w2, p2, cr2 := buildRig()
		tl2, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Built:         b2,
				Physics:       w2,
				PhysicsBodies: map[string]*physics3d.Body{"pusher": p2, "crate": cr2},
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer(2): %v", err)
		}
		tl2.Seek(1 * time.Second)
		if w2.Checksum() != w1.Checksum() {
			t.Fatalf("kinematic simulation Seek checksum %#x != stepped Update checksum %#x", w2.Checksum(), w1.Checksum())
		}
	})
}

// TestSimulationKinematicBodyCarriesTrackVelocity checks that a kinematic body moved by timeline tracks gets Vel and AngVel from its per-step motion (#3560): the contact solver takes a kinematic body's motion from its velocity, so a body teleported at rest would only shove the crate out of overlap and leave it touching the pusher after the pusher stops. The pusher's scene pose is away from the clip's fromPos, so the first step must measure its motion from the pose at the clip start rather than from the initial pose.
func TestSimulationKinematicBodyCarriesTrackVelocity(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.5
        scaleX: 40
        scaleY: 1
        scaleZ: 40
      - id: pusher
        mesh: box
        x: -5
        y: 0.5
      - id: crate
        mesh: box
        x: 0
        y: 0.5
      - id: spinner
        mesh: box
        y: 0.5
        z: 10
`
	const cutYAML = `version: 2
kind: timeline
length: 2s
tracks:
  - id: sim
    kind: simulation
    clips:
      - start: 0s
        duration: 2s
  - id: move_pusher
    kind: actor
    target: pusher
    clips:
      - start: 0s
        duration: 1s
        action: move3d
        fromPos: [-2, 0.5, 0]
        toPos: [2, 0.5, 0]
        fromRot: [0, 0, 0]
        toRot: [0, 0, 0]
  - id: spin
    kind: actor
    target: spinner
    clips:
      - start: 0s
        duration: 1s
        action: move3d
        fromPos: [0, 0.5, 10]
        toPos: [0, 0.5, 10]
        fromRot: [0, 0, 0]
        toRot: [0, 90, 0]
`
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	type rig struct {
		tl                     *cutscene.TimelinePlayer
		world                  *physics3d.World
		pusher, crate, spinner *physics3d.Body
	}
	newRig := func() rig {
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatalf("parse scene: %v", err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		cube := physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}})
		w := physics3d.NewWorld()
		w.AddBody(physics3d.NewStaticBody(
			physics3d.BoxShape(physics3d.Box{HalfExtents: physics3d.Vec3{X: 20, Y: 0.5, Z: 20}}),
			physics3d.Vec3{Y: -0.5},
		))
		r := rig{world: w}
		r.pusher = w.AddBody(physics3d.Body{Shape: cube, Pos: physics3d.Vec3{X: -5, Y: 0.5}, Mass: 1, Kinematic: true})
		r.crate = w.AddBody(physics3d.NewDynamicBody(cube, physics3d.Vec3{Y: 0.5}, 1))
		r.spinner = w.AddBody(physics3d.Body{Shape: cube, Pos: physics3d.Vec3{Y: 0.5, Z: 10}, Mass: 1, Kinematic: true})
		r.tl, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{
				Built:         built,
				Physics:       w,
				PhysicsBodies: map[string]*physics3d.Body{"pusher": r.pusher, "crate": r.crate, "spinner": r.spinner},
			},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer: %v", err)
		}
		return r
	}
	near := func(got, want float32) bool { return math.Abs(float64(got-want)) <= 1e-2 }
	const quarterTurnPerSecond = float32(math.Pi / 2)

	// One fixed step: the pusher moved 4/60 m from its clip-start pose, not 3 m from its initial scene pose.
	first := newRig()
	first.tl.Seek(20 * time.Millisecond)
	if v := first.pusher.Vel; !near(v.X, 4) || !near(v.Y, 0) || !near(v.Z, 0) {
		t.Fatalf("pusher Vel after the first step = %+v, want {4 0 0}", v)
	}
	if w := first.spinner.AngVel; !near(w.X, 0) || !near(w.Y, quarterTurnPerSecond) || !near(w.Z, 0) {
		t.Fatalf("spinner AngVel after the first step = %+v, want {0 %v 0}", w, quarterTurnPerSecond)
	}

	stepped := newRig()
	stepped.tl.Play()
	stepPlayerTo(stepped.tl, 500*time.Millisecond)
	if v := stepped.pusher.Vel; !near(v.X, 4) || !near(v.Y, 0) || !near(v.Z, 0) {
		t.Fatalf("pusher Vel at 0.5s = %+v, want {4 0 0}", v)
	}
	if w := stepped.spinner.AngVel; !near(w.X, 0) || !near(w.Y, quarterTurnPerSecond) || !near(w.Z, 0) {
		t.Fatalf("spinner AngVel at 0.5s = %+v, want {0 %v 0}", w, quarterTurnPerSecond)
	}
	if stepped.spinner.Vel != (physics3d.Vec3{}) || stepped.pusher.AngVel != (physics3d.Vec3{}) {
		t.Fatalf("spinner Vel = %+v and pusher AngVel = %+v, want zero", stepped.spinner.Vel, stepped.pusher.AngVel)
	}

	stepPlayerTo(stepped.tl, 2*time.Second)
	if stepped.pusher.Vel != (physics3d.Vec3{}) || stepped.spinner.AngVel != (physics3d.Vec3{}) {
		t.Fatalf("after the movers stop, pusher Vel = %+v and spinner AngVel = %+v, want zero", stepped.pusher.Vel, stepped.spinner.AngVel)
	}
	// The pusher stops touching the crate at x = 3; a crate launched at 4 m/s slides on well past that.
	if !(stepped.crate.Pos.X >= 3.3) {
		t.Fatalf("crate x at 2s = %v, want the pusher to launch it beyond 3.3", stepped.crate.Pos.X)
	}

	seeked := newRig()
	seeked.tl.Seek(2 * time.Second)
	if seeked.world.Checksum() != stepped.world.Checksum() {
		t.Fatalf("Seek(2s) checksum %#x != stepped Update checksum %#x", seeked.world.Checksum(), stepped.world.Checksum())
	}
}

// TestSimulationGoldenRender renders the #3264 repro drop scene through scenemodel.Renderer on the software GPU at t = 0.25s (crate in the air), 1.2s (mid-fall/bouncing) and 2.9s (at rest), checks each frame against testdata/golden/sim_*.png, and verifies that Seek (including out-of-order) and stepped Update produce identical pixels. UPDATE_GOLDEN=1 rewrites the references.
func TestSimulationGoldenRender(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	c, err := cutscene.Parse([]byte(simReproCutsceneYAML + `  - id: cam
    kind: camera
    clips:
      - {start: 0s, duration: 3s, action: shot, pos: [0, 3.2, 10], lookAt: [0, 1.8, 0], fov: 45}
`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.35},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.5, Y: -0.9, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.0,
		}},
	}

	renderFrame := func(sr *gpu.SoftwareRenderer, r *scenemodel.Renderer, tl *cutscene.TimelinePlayer) *image.RGBA {
		cam, ok := tl.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		if _, err := r.Prepare(&cam, lights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "cutscene.simulation.golden",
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
		return img
	}

	shots := []struct {
		name string
		at   time.Duration
	}{
		{"sim_air", 250 * time.Millisecond},
		{"sim_fall", 1200 * time.Millisecond},
		{"sim_rest", 2900 * time.Millisecond},
	}

	// Render via Seek.
	seekRig := newSimDropRig(t)
	srSeek := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(srSeek.Close)
	rSeek, err := scenemodel.NewRenderer(nil, srSeek.Device(), seekRig.built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer(seek): %v", err)
	}
	t.Cleanup(func() { _ = rSeek.Close() })
	seekTarget := seekRig.target()
	seekTarget.Scene3D.Renderer = rSeek
	seekTarget.Scene3D.Aspect = float32(width) / float32(height)
	tlSeek, err := cutscene.NewTimelinePlayer(c, seekTarget)
	if err != nil {
		t.Fatalf("NewTimelinePlayer(seek): %v", err)
	}

	seekFrames := make(map[string]*image.RGBA, len(shots))
	for _, s := range shots {
		tlSeek.Seek(s.at)
		img := renderFrame(srSeek, rSeek, tlSeek)
		seekFrames[s.name] = img
		assertGolden3D(t, gametest.GoldenPath("", s.name), img)
	}

	// Seeking 2.9s -> 1.0s -> 2.9s again gives identical pixels.
	tlSeek.Seek(1 * time.Second)
	tlSeek.Seek(2900 * time.Millisecond)
	restAgain := renderFrame(srSeek, rSeek, tlSeek)
	if !bytes.Equal(restAgain.Pix, seekFrames["sim_rest"].Pix) {
		t.Fatal("out-of-order Seek(2.9s -> 1.0s -> 2.9s) produced different pixels")
	}

	// Render a fresh rig via stepped Update(1/60s) and verify identical pixels at every shot.
	updateRig := newSimDropRig(t)
	srUpd := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(srUpd.Close)
	rUpd, err := scenemodel.NewRenderer(nil, srUpd.Device(), updateRig.built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer(update): %v", err)
	}
	t.Cleanup(func() { _ = rUpd.Close() })
	updTarget := updateRig.target()
	updTarget.Scene3D.Renderer = rUpd
	updTarget.Scene3D.Aspect = float32(width) / float32(height)
	tlUpd, err := cutscene.NewTimelinePlayer(c, updTarget)
	if err != nil {
		t.Fatalf("NewTimelinePlayer(update): %v", err)
	}
	tlUpd.Play()
	for _, s := range shots {
		stepPlayerTo(tlUpd, s.at)
		updImg := renderFrame(srUpd, rUpd, tlUpd)
		if !bytes.Equal(updImg.Pix, seekFrames[s.name].Pix) {
			t.Fatalf("shot %s (%v): stepped Update pixels differ from Seek pixels", s.name, s.at)
		}
	}
}
