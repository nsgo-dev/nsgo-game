package cutscene_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const ragdollReproSceneYAML = `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        components:
          body3d: { kind: static }
          collider3d: { shape: box }
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d: { swingLimit: 0.8, twistLimit: 0.4 }
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            children:
              - id: head
                y: 0.4
                mesh: sphere
          - id: thigh_l
            x: -0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_l
                y: -0.45
                mesh: capsule
          - id: thigh_r
            x: 0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_r
                y: -0.45
                mesh: capsule
      - id: cam
        y: 1.5
        posZ: 5
        camera: { current: true }
`

const ragdollReproCutsceneYAML = `version: 2
kind: timeline
scene: scenes/fall.scene.yaml
length: 4s
tracks:
  - id: collapse
    kind: ragdoll
    target: hips
    clips:
      - start: 1s
        duration: 3s
        easeIn: 150ms
        velocity: [0, 0, -1.5]
        hold: true
`

var reproBoneIDs = []string{"hips", "spine", "head", "thigh_l", "shin_l", "thigh_r", "shin_r"}

func buildReproScene(t *testing.T, sceneYAML string) (*sceneformat.SceneDoc, *scenemodel.Built) {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return doc, built
}

func newRagdollPlayer(t *testing.T, sceneYAML, cutYAML string, phys *sceneformat.PhysicsSettings) (*cutscene.TimelinePlayer, *scenemodel.Built, *sceneformat.SceneDoc) {
	t.Helper()
	doc, built := buildReproScene(t, sceneYAML)
	c, err := cutscene.Parse([]byte(cutYAML))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built:           built,
			Doc:             doc,
			PhysicsSettings: phys,
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	return tl, built, doc
}

type boneTransformBits struct {
	pos [3]uint32
	rot [4]uint32
}

func snapshotBoneBits(built *scenemodel.Built, ids []string) []boneTransformBits {
	out := make([]boneTransformBits, len(ids))
	for i, id := range ids {
		n := built.Objects[id]
		out[i] = boneTransformBits{
			pos: [3]uint32{math.Float32bits(n.Local.Pos.X), math.Float32bits(n.Local.Pos.Y), math.Float32bits(n.Local.Pos.Z)},
			rot: [4]uint32{math.Float32bits(n.Local.Rot.X), math.Float32bits(n.Local.Rot.Y), math.Float32bits(n.Local.Rot.Z), math.Float32bits(n.Local.Rot.W)},
		}
	}
	return out
}

func assertBoneBitsEqual(t *testing.T, label string, ids []string, got, want []boneTransformBits) {
	t.Helper()
	for i, id := range ids {
		if got[i] != want[i] {
			t.Fatalf("%s: bone %q transform bits differ:\n  got:  pos=%x rot=%x\n  want: pos=%x rot=%x", label, id, got[i].pos, got[i].rot, want[i].pos, want[i].rot)
		}
	}
}

// decomposeSwingTwist extracts swing angle and twist angle (in radians) of localRot about boneAxis (unit vector).
func decomposeSwingTwist(localRot math3d.Quat, boneAxis math3d.Vec3) (swing, twist float64) {
	q := localRot.Norm()
	if q.W < 0 {
		q = math3d.Quat{X: -q.X, Y: -q.Y, Z: -q.Z, W: -q.W}
	}
	axis := boneAxis.Norm()
	v := math3d.Vec3{X: q.X, Y: q.Y, Z: q.Z}
	proj := axis.Scale(v.Dot(axis))
	qTwist := math3d.Quat{X: proj.X, Y: proj.Y, Z: proj.Z, W: q.W}
	if qTwist.LenSq() > 1e-12 {
		qTwist = qTwist.Norm()
	} else {
		qTwist = math3d.QuatIdentity()
	}
	qSwing := q.Mul(qTwist.Conj()).Norm()
	twW := math.Min(1, math.Max(-1, math.Abs(float64(qTwist.W))))
	swW := math.Min(1, math.Max(-1, math.Abs(float64(qSwing.W))))
	return 2 * math.Acos(swW), 2 * math.Acos(twW)
}

func TestRagdollParseValidateEncodeRoundTrip(t *testing.T) {
	c, err := cutscene.Parse([]byte(ragdollReproCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	enc1, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode 1: %v", err)
	}
	c2, err := cutscene.Parse(enc1)
	if err != nil {
		t.Fatalf("Parse round-trip: %v", err)
	}
	enc2, err := cutscene.Encode(c2)
	if err != nil {
		t.Fatalf("Encode 2: %v", err)
	}
	if !bytes.Equal(enc1, enc2) {
		t.Fatalf("round-trip mismatch:\n--- enc1 ---\n%s\n--- enc2 ---\n%s", enc1, enc2)
	}
}

func TestRagdollParseRejectsInvalidCasesWithFieldPaths(t *testing.T) {
	cases := []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			name: "missing target",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: ragdoll
    clips:
      - { start: 0s, duration: 2s }
`,
			wantField: "tracks[0].target",
		},
		{
			name: "duplicate ragdoll track on same target",
			yaml: `version: 2
kind: timeline
length: 4s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - { start: 0s, duration: 1s }
  - kind: ragdoll
    target: hips
    clips:
      - { start: 2s, duration: 1s }
`,
			wantField: "tracks[1].target",
		},
		{
			name: "overlapping clips",
			yaml: `version: 2
kind: timeline
length: 4s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - { start: 0s, duration: 2s }
      - { start: 1s, duration: 2s }
`,
			wantField: "tracks[0].clips[1].start",
		},
		{
			name: "velocity on actor clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: actor
    target: hips
    clips:
      - { start: 0s, duration: 2s, action: move3d, toPos: [1, 0, 0], velocity: [0, 0, -1] }
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "velocity on camera clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: camera
    clips:
      - { start: 0s, duration: 2s, action: shot, pos: [0, 2, 5], lookAt: [0, 1, 0], velocity: [1, 0, 0] }
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "velocity on ik clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - { start: 0s, duration: 2s, targetPos: [0, 0, 0], pole: [0, 0, 1], velocity: [1, 0, 0] }
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "velocity on animation clip",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: animation
    target: hips
    clips:
      - { start: 0s, duration: 2s, animation: anims/idle.anim.yaml, velocity: [1, 0, 0] }
`,
			wantField: "tracks[0].clips[0]",
		},
		{
			name: "non-finite velocity",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - { start: 0s, duration: 2s, velocity: [0, .nan, 0] }
`,
			wantField: "tracks[0].clips[0].velocity[1]",
		},
		{
			name: "mixes ragdoll with 2D action",
			yaml: `version: 2
kind: timeline
length: 3s
tracks:
  - kind: camera
    clips:
      - { start: 0s, duration: 1s, action: hold, toX: 0, toY: 0 }
  - kind: ragdoll
    target: hips
    clips:
      - { start: 1s, duration: 2s }
`,
			wantField: "tracks[1].kind",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(tc.yaml)
			_, err := cutscene.Parse(data)
			if err == nil {
				t.Fatalf("Parse succeeded, want error at %q", tc.wantField)
			}
			loaderrtest.ExpectField(t, err, "", data, tc.wantField)
		})
	}
}

func TestRagdollNewTimelinePlayerRejectsBadSceneTargetsWithFieldPaths(t *testing.T) {
	assertField := func(t *testing.T, err error, wantField, wantSub string) {
		t.Helper()
		if err == nil {
			t.Fatalf("expected error at %q", wantField)
		}
		if !strings.Contains(err.Error(), wantSub) {
			t.Fatalf("err = %v, want substring %q", err, wantSub)
		}
		fe := innermostTimelineFieldError(err)
		if fe == nil || fe.Field != wantField {
			t.Fatalf("TimelineFieldError = %+v, want Field %q", fe, wantField)
		}
	}

	t.Run("missing target in scene", func(t *testing.T) {
		doc, built := buildReproScene(t, ragdollReproSceneYAML)
		cut := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: ragdoll
    target: nonexistent
    clips:
      - { start: 0s, duration: 2s }
`
		c, err := cutscene.Parse([]byte(cut))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc}})
		assertField(t, err, "tracks[0].target", "no target object")
	})

	t.Run("non-ragdoll target in scene", func(t *testing.T) {
		doc, built := buildReproScene(t, ragdollReproSceneYAML)
		cut := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: ragdoll
    target: floor
    clips:
      - { start: 0s, duration: 2s }
`
		c, err := cutscene.Parse([]byte(cut))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc}})
		assertField(t, err, "tracks[0].target", "no ragdoll3d component")
	})

	t.Run("non-uniform bone scale", func(t *testing.T) {
		skewScene := strings.Replace(ragdollReproSceneYAML, "- id: spine\n            y: 0.35", "- id: spine\n            y: 0.35\n            scaleX: 2.0", 1)
		doc, built := buildReproScene(t, skewScene)
		c, err := cutscene.Parse([]byte(ragdollReproCutsceneYAML))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc}})
		assertField(t, err, "tracks[0].target", "non-uniform scale")
	})
}

func TestRagdollReproSimulationFloorContactsAndJointLimits(t *testing.T) {
	tl, built, _ := newRagdollPlayer(t, ragdollReproSceneYAML, ragdollReproCutsceneYAML, nil)
	initBits := snapshotBoneBits(built, reproBoneIDs)
	initHipsY := built.Objects["hips"].WorldTransform().Pos.Y
	initHeadY := built.Objects["head"].WorldTransform().Pos.Y

	// 1. Before clip start (0.5s): every bone matches its scene-file transform exactly.
	tl.Seek(500 * time.Millisecond)
	assertBoneBitsEqual(t, "before clip start (0.5s)", reproBoneIDs, snapshotBoneBits(built, reproBoneIDs), initBits)

	// 2. Inside the clip (1.5s and 4s): bones move under gravity.
	tl.Seek(1500 * time.Millisecond)
	midHipsY := built.Objects["hips"].WorldTransform().Pos.Y
	if !(midHipsY < initHipsY-0.05) {
		t.Fatalf("hips did not fall under gravity at 1.5s: initY=%v midY=%v", initHipsY, midHipsY)
	}

	tl.Seek(4 * time.Second)
	endHips := built.Objects["hips"].WorldTransform().Pos
	endHead := built.Objects["head"].WorldTransform().Pos
	if !(endHips.Y < initHipsY-0.3) || !(endHead.Y < initHeadY-0.5) {
		t.Fatalf("ragdoll did not collapse by 4s: hipsY=%v (init %v), headY=%v (init %v)", endHips.Y, initHipsY, endHead.Y, initHeadY)
	}

	// 3. At 4s, no bone body penetrates the floor (y = 0) by more than solver slop.
	// Allow generous solver slop margin (0.02m) for resting capsules/box on floor top y=0.
	const floorY = float32(0.0)
	const maxSlop = float32(0.02)
	const boneRadius = float32(0.08)
	// Check each bone's joint pivot and body extent against floor y = 0.
	boneLengths := map[string]struct {
		dir    math3d.Vec3
		length float32
		isRoot bool
	}{
		"hips":    {dir: math3d.Vec3{Y: 1}, length: 0.35, isRoot: true},
		"spine":   {dir: math3d.Vec3{Y: 1}, length: 0.4},
		"head":    {dir: math3d.Vec3{Y: 1}, length: 0.25},
		"thigh_l": {dir: math3d.Vec3{Y: -1}, length: 0.45},
		"shin_l":  {dir: math3d.Vec3{Y: -1}, length: 0.25},
		"thigh_r": {dir: math3d.Vec3{Y: -1}, length: 0.45},
		"shin_r":  {dir: math3d.Vec3{Y: -1}, length: 0.25},
	}
	for _, id := range reproBoneIDs {
		wt := built.Objects[id].WorldTransform()
		spec := boneLengths[id]
		var minY float32
		if spec.isRoot {
			// Multi-branch root box centered at pivot with half-extents (r, length*0.5, r).
			hy := max(boneRadius, spec.length*0.5)
			hx, hz := boneRadius, boneRadius
			minY = wt.Pos.Y
			for _, sx := range []float32{-hx, hx} {
				for _, sy := range []float32{-hy, hy} {
					for _, sz := range []float32{-hz, hz} {
						corner := wt.Pos.Add(wt.Rot.Norm().RotateVec3(math3d.Vec3{X: sx, Y: sy, Z: sz}))
						minY = min(minY, corner.Y)
					}
				}
			}
		} else {
			// Capsule from pivot + dir*r to pivot + dir*(length - r), radius r.
			center := wt.Pos.Add(wt.Rot.Norm().RotateVec3(spec.dir.Scale(spec.length * 0.5)))
			halfSeg := max(float32(0), spec.length*0.5-boneRadius)
			endA := center.Add(wt.Rot.Norm().RotateVec3(spec.dir.Scale(-halfSeg)))
			endB := center.Add(wt.Rot.Norm().RotateVec3(spec.dir.Scale(halfSeg)))
			minY = min(endA.Y, endB.Y) - boneRadius
		}
		if !(minY >= floorY-maxSlop) {
			t.Fatalf("bone %q penetrated floor at 4s: lowestY=%.5f m (floor=%.3f, slop=%.3f)", id, minY, floorY, maxSlop)
		}
	}

	// 4. Every child joint's swing and twist angle is within the authored 0.8 rad swing and 0.4 rad twist limits (+ solver tolerance).
	const limitTol = 0.05
	childAxes := map[string]math3d.Vec3{
		"spine":   {Y: 1},
		"head":    {Y: 1},
		"thigh_l": {Y: -1},
		"shin_l":  {Y: -1},
		"thigh_r": {Y: -1},
		"shin_r":  {Y: -1},
	}
	for id, axis := range childAxes {
		swing, twist := decomposeSwingTwist(built.Objects[id].Local.Rot, axis)
		if !(swing <= 0.8+limitTol) {
			t.Fatalf("joint %q swing = %.4f rad, want <= %.4f rad", id, swing, 0.8+limitTol)
		}
		if !(twist <= 0.4+limitTol) {
			t.Fatalf("joint %q twist = %.4f rad, want <= %.4f rad", id, twist, 0.4+limitTol)
		}
	}
}

func TestRagdollSeekDeterminismMatchesUpdate(t *testing.T) {
	// Reference: fresh player stepped forward with Update at 1/60s.
	tlStep, builtStep, _ := newRagdollPlayer(t, ragdollReproSceneYAML, ragdollReproCutsceneYAML, nil)
	tlStep.Play()
	var stepAt1500, stepAt2500, stepAt4000 []boneTransformBits
	const dt = time.Second / 60
	for range 240 {
		tlStep.Update(dt)
		cur := tlStep.Time()
		if cur >= 1500*time.Millisecond && stepAt1500 == nil {
			stepAt1500 = snapshotBoneBits(builtStep, reproBoneIDs)
		}
		if cur >= 2500*time.Millisecond && stepAt2500 == nil {
			stepAt2500 = snapshotBoneBits(builtStep, reproBoneIDs)
		}
	}
	tlStep.Update(time.Second) // clamp to 4s exact
	stepAt4000 = snapshotBoneBits(builtStep, reproBoneIDs)

	// Seek player with scrambled forward/backward/repeated seek sequence.
	tlSeek, builtSeek, _ := newRagdollPlayer(t, ragdollReproSceneYAML, ragdollReproCutsceneYAML, nil)
	tlSeek.Seek(4 * time.Second)
	seekFirst4000 := snapshotBoneBits(builtSeek, reproBoneIDs)
	assertBoneBitsEqual(t, "Seek(4s) vs Update(4s)", reproBoneIDs, seekFirst4000, stepAt4000)

	// Seek backward to 1.5s, forward to 2.5s, back to 0.5s, forward to 4s, back to 1.5s, repeat 1.5s.
	tlSeek.Seek(1500 * time.Millisecond)
	seek1500A := snapshotBoneBits(builtSeek, reproBoneIDs)
	assertBoneBitsEqual(t, "Seek(1.5s) after 4s vs Update", reproBoneIDs, seek1500A, stepAt1500)

	tlSeek.Seek(2500 * time.Millisecond)
	seek2500A := snapshotBoneBits(builtSeek, reproBoneIDs)
	assertBoneBitsEqual(t, "Seek(2.5s) vs Update", reproBoneIDs, seek2500A, stepAt2500)

	tlSeek.Seek(500 * time.Millisecond)
	tlSeek.Seek(4 * time.Second)
	assertBoneBitsEqual(t, "Seek(4s) second time", reproBoneIDs, snapshotBoneBits(builtSeek, reproBoneIDs), seekFirst4000)

	tlSeek.Seek(1500 * time.Millisecond)
	assertBoneBitsEqual(t, "Seek(1.5s) second time", reproBoneIDs, snapshotBoneBits(builtSeek, reproBoneIDs), seek1500A)

	tlSeek.Seek(1500 * time.Millisecond)
	assertBoneBitsEqual(t, "Seek(1.5s) repeated", reproBoneIDs, snapshotBoneBits(builtSeek, reproBoneIDs), seek1500A)

	// Also verify Update with non-60Hz dt (10ms) lands bit-identically at 4s.
	tlTen, builtTen, _ := newRagdollPlayer(t, ragdollReproSceneYAML, ragdollReproCutsceneYAML, nil)
	tlTen.Play()
	for range 400 {
		tlTen.Update(10 * time.Millisecond)
	}
	assertBoneBitsEqual(t, "Update(10ms) to 4s vs Seek(4s)", reproBoneIDs, snapshotBoneBits(builtTen, reproBoneIDs), seekFirst4000)
}

func TestRagdollVelocityControlsFallDirection(t *testing.T) {
	negCut := ragdollReproCutsceneYAML
	posCut := strings.Replace(ragdollReproCutsceneYAML, "velocity: [0, 0, -1.5]", "velocity: [0, 0, 1.5]", 1)

	tlNeg, builtNeg, _ := newRagdollPlayer(t, ragdollReproSceneYAML, negCut, nil)
	tlNeg.Seek(4 * time.Second)
	hipsNeg := builtNeg.Objects["hips"].WorldTransform().Pos
	headNeg := builtNeg.Objects["head"].WorldTransform().Pos
	if !(headNeg.Z < hipsNeg.Z) {
		t.Fatalf("velocity [0,0,-1.5]: head.Z=%.4f >= hips.Z=%.4f, want head on -Z side of hips", headNeg.Z, hipsNeg.Z)
	}

	tlPos, builtPos, _ := newRagdollPlayer(t, ragdollReproSceneYAML, posCut, nil)
	tlPos.Seek(4 * time.Second)
	hipsPos := builtPos.Objects["hips"].WorldTransform().Pos
	headPos := builtPos.Objects["head"].WorldTransform().Pos
	if !(headPos.Z > hipsPos.Z) {
		t.Fatalf("velocity [0,0,1.5]: head.Z=%.4f <= hips.Z=%.4f, want head on +Z side of hips", headPos.Z, hipsPos.Z)
	}
}

func TestRagdollBlendingHoldAndReset(t *testing.T) {
	// 1. easeIn has zero pop at clip start and blends smoothly.
	t.Run("easeIn no pop", func(t *testing.T) {
		cut := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: hips
    clips:
      - { start: 0s, duration: 1s, action: move3d, toPos: [1.5, 1.0, 0] }
  - kind: ragdoll
    target: hips
    clips:
      - { start: 1s, duration: 2s, easeIn: 200ms, velocity: [0, 0, -1.5] }
`
		tl, built, _ := newRagdollPlayer(t, ragdollReproSceneYAML, cut, nil)
		tl.Seek(999 * time.Millisecond)
		before := built.Objects["hips"].WorldTransform().Pos
		tl.Seek(1000 * time.Millisecond)
		atStart := built.Objects["hips"].WorldTransform().Pos
		if !(atStart.Sub(before).Len() <= 0.02) {
			t.Fatalf("pop at clip start with easeIn: before=%v atStart=%v", before, atStart)
		}
		if !(math.Abs(float64(atStart.X-1.5)) <= 1e-4) {
			t.Fatalf("atStart.X = %v, want 1.5 (from actor track)", atStart.X)
		}
	})

	// 2. easeOut blends back to the pose other tracks give.
	t.Run("easeOut blends back", func(t *testing.T) {
		cut := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: hips
    clips:
      - { start: 0s, duration: 4s, action: move3d, fromPos: [0, 1.0, 0], toPos: [2.0, 1.0, 0] }
  - kind: ragdoll
    target: hips
    clips:
      - { start: 0.5s, duration: 2.5s, easeOut: 500ms, velocity: [0, 0, -1.5] }
`
		tl, built, _ := newRagdollPlayer(t, ragdollReproSceneYAML, cut, nil)
		tl.Seek(2200 * time.Millisecond) // full ragdoll (before easeOut at 2.5s)
		simY := built.Objects["hips"].WorldTransform().Pos.Y
		tl.Seek(2750 * time.Millisecond) // mid easeOut
		midY := built.Objects["hips"].WorldTransform().Pos.Y
		tl.Seek(3000 * time.Millisecond) // end of clip => exact actor pose (1.5, 1.0, 0)
		endPos := built.Objects["hips"].WorldTransform().Pos
		if !(midY > simY && midY < 1.0) {
			t.Fatalf("easeOut did not blend vertically between simY=%v and animated Y=1.0 (got midY=%v)", simY, midY)
		}
		assertVec3Near(t, "at end of easeOut", endPos, math3d.Vec3{X: 1.5, Y: 1.0, Z: 0}, 1e-4)
	})

	// 3. hold: true keeps final simulated pose after clip ends; without hold, returns to other tracks' pose; Reset restores scene file.
	t.Run("hold vs no hold and Reset", func(t *testing.T) {
		holdCut := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - { start: 0.5s, duration: 2s, velocity: [0, 0, -1.5], hold: true }
`
		noHoldCut := strings.Replace(holdCut, ", hold: true", "", 1)

		tlHold, builtHold, _ := newRagdollPlayer(t, ragdollReproSceneYAML, holdCut, nil)
		initBits := snapshotBoneBits(builtHold, reproBoneIDs)
		tlHold.Seek(2500 * time.Millisecond)
		// Wait: at 2.5s, clip [0.5s, 2.5s] just ended so hold applies dur=2s.
		atEndBits := snapshotBoneBits(builtHold, reproBoneIDs)
		tlHold.Seek(3500 * time.Millisecond)
		afterHoldBits := snapshotBoneBits(builtHold, reproBoneIDs)
		assertBoneBitsEqual(t, "hold: true keeps final pose", reproBoneIDs, afterHoldBits, atEndBits)
		if !(builtHold.Objects["hips"].WorldTransform().Pos.Y <= 0.7) {
			t.Fatalf("held hips should remain fallen, got Y=%v", builtHold.Objects["hips"].WorldTransform().Pos.Y)
		}

		// Reset restores exact scene-file transforms.
		tlHold.Reset()
		assertBoneBitsEqual(t, "Reset restores scene file", reproBoneIDs, snapshotBoneBits(builtHold, reproBoneIDs), initBits)

		// Without hold, after clip ends bones return to initial/other-track pose.
		tlNoHold, builtNoHold, _ := newRagdollPlayer(t, ragdollReproSceneYAML, noHoldCut, nil)
		initNoHold := snapshotBoneBits(builtNoHold, reproBoneIDs)
		tlNoHold.Seek(2 * time.Second)
		if !(builtNoHold.Objects["hips"].WorldTransform().Pos.Y <= 0.7) {
			t.Fatalf("ragdoll should have fallen at 2s, got Y=%v", builtNoHold.Objects["hips"].WorldTransform().Pos.Y)
		}
		tlNoHold.Seek(3500 * time.Millisecond)
		assertBoneBitsEqual(t, "without hold returns to scene/other tracks", reproBoneIDs, snapshotBoneBits(builtNoHold, reproBoneIDs), initNoHold)
	})
}

var errMissingPhysicsMaterial = errors.New("physics material missing")

// failingPhysicsAssets resolves no physics material and counts how often the player asks for one.
type failingPhysicsAssets struct{ calls int }

func (*failingPhysicsAssets) Atlas(name string) (*sprite.Atlas, error) {
	return nil, fmt.Errorf("no atlas %q", name)
}

func (a *failingPhysicsAssets) PhysicsMaterial(string) (*resource.PhysicsMaterial, error) {
	a.calls++
	return nil, errMissingPhysicsMaterial
}

func TestRagdollBuildErrorGoesToOnRagdollErrorOncePerTrackUntilReset(t *testing.T) {
	sceneYAML := strings.Replace(ragdollReproSceneYAML, "body3d: { kind: static }", "body3d: { kind: static, physicsMaterial: materials/missing.physics.yaml }", 1)
	cut := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - { start: 1s, duration: 2s, velocity: [0, 0, -1.5], hold: true }
`
	doc, built := buildReproScene(t, sceneYAML)
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	assets := &failingPhysicsAssets{}
	var tracks []int
	var errs []error
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc, PhysicsAssets: assets},
		OnRagdollError: func(track int, err error) {
			tracks = append(tracks, track)
			errs = append(errs, err)
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	initBits := snapshotBoneBits(built, reproBoneIDs)

	tl.Seek(500 * time.Millisecond)
	if len(errs) != 0 {
		t.Fatalf("OnRagdollError before the clip = %v, want none", errs)
	}
	tl.Seek(2 * time.Second)
	if len(errs) != 1 {
		t.Fatalf("OnRagdollError calls = %d, want 1", len(errs))
	}
	if tracks[0] != 0 || !errors.Is(errs[0], errMissingPhysicsMaterial) || !strings.Contains(errs[0].Error(), "track 0 (ragdoll)") {
		t.Fatalf("OnRagdollError(%d, %v), want track 0 wrapping %v", tracks[0], errs[0], errMissingPhysicsMaterial)
	}
	assertBoneBitsEqual(t, "bones keep the earlier tracks' pose", reproBoneIDs, snapshotBoneBits(built, reproBoneIDs), initBits)

	// The failed clip is neither rebuilt nor reported again on later frames.
	calls := assets.calls
	tl.Seek(2500 * time.Millisecond)
	tl.Play()
	tl.Update(100 * time.Millisecond)
	tl.Seek(3500 * time.Millisecond)
	if len(errs) != 1 {
		t.Fatalf("OnRagdollError calls after more frames = %d, want 1", len(errs))
	}
	if assets.calls != calls {
		t.Fatalf("physics material lookups after the failure = %d, want %d (the failed clip must not rebuild every frame)", assets.calls, calls)
	}
	assertBoneBitsEqual(t, "held failed clip keeps the earlier tracks' pose", reproBoneIDs, snapshotBoneBits(built, reproBoneIDs), initBits)

	// Reset lets the track report again.
	tl.Reset()
	tl.Seek(2 * time.Second)
	if len(errs) != 2 {
		t.Fatalf("OnRagdollError calls after Reset = %d, want 2", len(errs))
	}
}

func TestRagdollStopsOnCSGCollisionAndHonorsProjectGravity(t *testing.T) {
	t.Run("CSG collision stops ragdoll", func(t *testing.T) {
		csgScene := `version: 4
layers:
  - name: world
    objects:
      - id: csg_floor
        y: -0.25
        csg:
          shape: box
          size: [10, 0.5, 10]
          collision: true
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d: { swingLimit: 0.8, twistLimit: 0.4 }
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            children:
              - id: head
                y: 0.4
                mesh: sphere
          - id: thigh_l
            x: -0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_l
                y: -0.45
                mesh: capsule
          - id: thigh_r
            x: 0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_r
                y: -0.45
                mesh: capsule
`
		tl, built, _ := newRagdollPlayer(t, csgScene, ragdollReproCutsceneYAML, nil)
		if len(built.CSGColliders) == 0 {
			t.Fatal("expected Built.CSGColliders to contain csg_floor")
		}
		tl.Seek(4 * time.Second)
		for _, id := range reproBoneIDs {
			y := built.Objects[id].WorldTransform().Pos.Y
			if !(y >= -0.05) {
				t.Fatalf("bone %q fell through CSG floor: y=%v", id, y)
			}
		}
		if !(built.Objects["hips"].WorldTransform().Pos.Y <= 0.7) {
			t.Fatalf("hips did not fall onto CSG floor: y=%v", built.Objects["hips"].WorldTransform().Pos.Y)
		}
	})

	t.Run("project gravity override", func(t *testing.T) {
		zeroGrav := &sceneformat.PhysicsSettings{
			HasGravity3D: true,
			Gravity3D:    physics3d.Vec3{Y: 0},
		}
		cut := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - { start: 0s, duration: 2s }
`
		tl, built, _ := newRagdollPlayer(t, ragdollReproSceneYAML, cut, zeroGrav)
		tl.Seek(2 * time.Second)
		hipsY := built.Objects["hips"].WorldTransform().Pos.Y
		if !(math.Abs(float64(hipsY-1.0)) <= 0.2) {
			t.Fatalf("with zero gravity hipsY=%v, want near 1.0", hipsY)
		}
	})
}

// ragdollMovedFloorScene is the repro skeleton over a floor that starts 50 m to the side; floorYAML is the floor object's shape lines.
func ragdollMovedFloorScene(floorYAML string) string {
	return `version: 4
layers:
  - name: world
    objects:
      - id: floor
        x: 50
        y: -0.25
` + floorYAML + `      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d: { swingLimit: 0.8, twistLimit: 0.4 }
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            children:
              - id: head
                y: 0.4
                mesh: sphere
          - id: thigh_l
            x: -0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_l
                y: -0.45
                mesh: capsule
          - id: thigh_r
            x: 0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_r
                y: -0.45
                mesh: capsule
`
}

func TestRagdollLandsOnCSGFloorMovedByEarlierTrack(t *testing.T) {
	// The floor slides under the skeleton during the first half second, and the ragdoll clip starts at 1 s.
	cut := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: floor
    clips:
      - {start: 0s, duration: 500ms, action: move3d, fromPos: [50, -0.25, 0], toPos: [0, -0.25, 0]}
  - kind: ragdoll
    target: hips
    clips:
      - {start: 1s, duration: 3s, easeIn: 150ms, hold: true}
`
	floors := map[string]string{
		"csg": `        csg:
          shape: box
          size: [10, 0.5, 10]
          collision: true
`,
		"collider3d": `        mesh: box
        scaleX: 10
        scaleY: 0.5
        scaleZ: 10
        components:
          body3d: { kind: static }
          collider3d: { shape: box }
`,
	}
	hipsY := map[string]float32{}
	for name, floor := range floors {
		tl, built, _ := newRagdollPlayer(t, ragdollMovedFloorScene(floor), cut, nil)
		tl.Seek(4 * time.Second)
		if x := built.Objects["floor"].WorldTransform().Pos.X; x != 0 {
			t.Fatalf("%s: floor x = %v at 4 s, want 0 after the actor track", name, x)
		}
		for _, id := range reproBoneIDs {
			if y := built.Objects[id].WorldTransform().Pos.Y; !(y >= -0.05) {
				t.Fatalf("%s: bone %q fell through the moved floor: y = %v", name, id, y)
			}
		}
		hipsY[name] = built.Objects["hips"].WorldTransform().Pos.Y
		if !(hipsY[name] <= 0.7) {
			t.Fatalf("%s: hips did not fall onto the floor: y = %v", name, hipsY[name])
		}
	}
	if d := math.Abs(float64(hipsY["csg"] - hipsY["collider3d"])); !(d <= 0.1) {
		t.Fatalf("hips rest at y = %v on the CSG floor and %v on the collider3d floor, want within 0.1", hipsY["csg"], hipsY["collider3d"])
	}
}

func TestRagdollCameraTargetAndIKSeeSimulatedPoseSameFrame(t *testing.T) {
	// Add a goal object for an IK chain attached to the ragdoll (hips -> thigh_l -> shin_l -> foot_l)
	// plus a camera clip targeting head.
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 10
        scaleY: 0.2
        scaleZ: 10
        components:
          body3d: { kind: static }
          collider3d: { shape: box }
      - id: hips
        y: 1.0
        mesh: sphere
        components:
          ragdoll3d: { swingLimit: 0.8, twistLimit: 0.4 }
        children:
          - id: spine
            y: 0.35
            mesh: capsule
            children:
              - id: head
                y: 0.4
                mesh: sphere
          - id: thigh_l
            x: -0.12
            y: -0.45
            mesh: capsule
            children:
              - id: shin_l
                y: -0.45
                mesh: capsule
                children:
                  - id: foot_l
                    y: -0.25
                    mesh: sphere
      - id: reach_goal
        x: -0.3
        y: 0.3
        posZ: -0.3
        mesh: sphere
      - id: cam
        y: 1.5
        posZ: 5
        camera: { current: true }
`
	cutYAML := `version: 2
kind: timeline
length: 4s
tracks:
  - id: collapse
    kind: ragdoll
    target: hips
    clips:
      - { start: 1s, duration: 3s, easeIn: 150ms, velocity: [0, 0, -1.5], hold: true }
  - id: leg_ik
    kind: ik
    upper: thigh_l
    lower: shin_l
    end: foot_l
    clips:
      - { start: 1s, duration: 3s, target: reach_goal, pole: [0, 0.5, 2] }
  - id: watch_head
    kind: camera
    clips:
      - { start: 0s, duration: 4s, action: shot, pos: [0, 2, 4], target: head }
`
	tl, built, _ := newRagdollPlayer(t, sceneYAML, cutYAML, nil)
	tl.Seek(4 * time.Second)

	// 1. Camera looks directly at the fallen head's live simulated world position in the same frame.
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned ok=false")
	}
	headPos := built.Objects["head"].WorldTransform().Pos
	if !(headPos.Y <= 1.2) {
		t.Fatalf("head did not fall: %v", headPos)
	}
	wantDir := headPos.Sub(cam.Pos).Norm()
	gotDir := cam.Rot.Norm().RotateVec3(math3d.Vec3Forward()).Norm()
	if dot := gotDir.Dot(wantDir); !(dot >= 0.999) {
		t.Fatalf("camera forward %v does not point at fallen head %v (want dir %v, dot=%v)", gotDir, headPos, wantDir, dot)
	}

	// 2. IK on ragdoll bones (thigh_l -> shin_l -> foot_l) solved from the ragdoll's fallen thigh_l world position!
	thighPos := built.Objects["thigh_l"].WorldTransform().Pos
	footPos := built.Objects["foot_l"].WorldTransform().Pos
	goalPos := built.Objects["reach_goal"].WorldTransform().Pos
	maxReach := float32(0.45 + 0.25)
	distToGoal := goalPos.Sub(thighPos).Len()
	footErr := footPos.Sub(goalPos).Len()
	if distToGoal <= maxReach {
		if !(footErr <= 0.02) {
			t.Fatalf("IK foot_l %v missed reachable goal %v from fallen thigh_l %v (err=%v)", footPos, goalPos, thighPos, footErr)
		}
	} else {
		// Unreachable: foot_l should still point along thigh_l -> goal.
		dirGoal := goalPos.Sub(thighPos).Norm()
		dirFoot := footPos.Sub(thighPos).Norm()
		if dot := dirGoal.Dot(dirFoot); !(dot >= 0.99) {
			t.Fatalf("IK foot_l did not aim at goal from fallen thigh_l: dot=%v", dot)
		}
	}
}

func renderReproFrame(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, w, h int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(w, h, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
		SampleCount: 1,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer r.Close()
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGBA(0x203040, 1),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreDiscard,
			ClearDepth:   1,
		},
	})
	if pass == nil {
		t.Fatal("BeginRenderPass returned nil")
	}
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("sr.LastError: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func TestRagdollReproGoldenRendersDeterministicAcrossRuns(t *testing.T) {
	// Add a directional light to the repro scene so shading highlights the figure cleanly.
	litScene := strings.Replace(ragdollReproSceneYAML, "    objects:\n", "    objects:\n      - id: sun\n        rotX: -0.8\n        rotY: 0.4\n        light: { kind: directional, intensity: 2.5 }\n", 1)
	const w, h = 96, 64
	times := []time.Duration{500 * time.Millisecond, 1500 * time.Millisecond, 4 * time.Second}

	runOnce := func() []*image.RGBA {
		tl, built, _ := newRagdollPlayer(t, litScene, ragdollReproCutsceneYAML, nil)
		cam, ok := built.ActiveCamera(float32(w) / float32(h))
		if !ok {
			t.Fatal("ActiveCamera returned ok=false")
		}
		frames := make([]*image.RGBA, len(times))
		for i, at := range times {
			tl.Seek(at)
			frames[i] = renderReproFrame(t, built, cam, w, h)
		}
		return frames
	}

	run1 := runOnce()
	run2 := runOnce()

	for i, at := range times {
		if !bytes.Equal(run1[i].Pix, run2[i].Pix) {
			t.Fatalf("render at %v differed across two runs", at)
		}
	}
	if bytes.Equal(run1[0].Pix, run1[1].Pix) {
		t.Fatal("render at 0.5s and 1.5s are identical; figure should visibly move")
	}
	if bytes.Equal(run1[1].Pix, run1[2].Pix) {
		t.Fatal("render at 1.5s and 4s are identical; figure should continue falling")
	}
}

func TestRagdollErrorCallbackResetAbortsPose(t *testing.T) {
	sceneYAML := strings.Replace(ragdollReproSceneYAML, "body3d: { kind: static }", "body3d: { kind: static, physicsMaterial: materials/missing.physics.yaml }", 1)
	// The copy track runs after the ragdoll pass; a Reset inside OnRagdollError must keep it from posing floor on the abandoned frame.
	cut := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: ragdoll
    target: hips
    clips:
      - { start: 1s, duration: 2s, velocity: [0, 0, -1.5], hold: true }
  - kind: copy
    target: floor
    clips:
      - { start: 0s, duration: 4s, target: head, location: xyz, offset: [3, 4, 5] }
`
	doc, built := buildReproScene(t, sceneYAML)
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}
	ids := append([]string{"floor"}, reproBoneIDs...)
	initBits := snapshotBoneBits(built, ids)
	var tl *cutscene.TimelinePlayer
	resets := 0
	tl, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc, PhysicsAssets: &failingPhysicsAssets{}},
		OnRagdollError: func(int, error) {
			resets++
			tl.Reset()
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(2 * time.Second)
	if resets != 1 {
		t.Fatalf("OnRagdollError calls = %d, want 1", resets)
	}
	assertBoneBitsEqual(t, "Reset inside OnRagdollError leaves the scene-file pose", ids, snapshotBoneBits(built, ids), initBits)
}
