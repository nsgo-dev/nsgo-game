package cutscene_test

import (
	"errors"
	"fmt"
	"image"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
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

// pistonRigDoc is the repro of #3256: rod_pivot at the origin with a unit box rod offset +0.5 along +Y (so its drawn far end is at pivot local +Y*1), and crank_pin at (0, 1, 0).
func pistonRigDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "rod_pivot", Mesh: "sphere", Children: []sceneformat.ObjectDoc{
				{ID: "rod", Y: 0.5, Mesh: "box"},
			}},
			{ID: "crank_pin", Y: 1, Mesh: "sphere"},
		}}},
	}
}

func buildPistonRig(t *testing.T) *scenemodel.Built {
	t.Helper()
	built, err := scenemodel.Build(pistonRigDoc(), scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

func newStretchPlayer(t *testing.T, doc string, built *scenemodel.Built) *cutscene.TimelinePlayer {
	t.Helper()
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built}})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	return tl
}

const pistonReproCutscene = `version: 2
kind: timeline
length: 2s
tracks:
  - id: pin
    kind: actor
    target: crank_pin
    clips:
      - id: swing
        start: 0s
        duration: 2s
        action: move3d
        fromPos: [0, 1, 0]
        toPos: [1, 2, 0]
  - id: piston
    kind: stretch
    object: rod_pivot
    clips:
      - id: follow
        start: 0s
        duration: 2s
        target: crank_pin
`

func TestTimelineStretchReproLandsOnTargetAndPreservesVolume(t *testing.T) {
	if !cutscene.IsBuiltinTrackKind(cutscene.TrackStretch) || !slices.Contains(cutscene.TrackKinds(), cutscene.TrackStretch) {
		t.Fatalf("stretch is not listed as a built-in track kind: %v", cutscene.TrackKinds())
	}
	built := buildPistonRig(t)
	tl := newStretchPlayer(t, pistonReproCutscene, built)
	pivot := built.Objects["rod_pivot"]
	pin := built.Objects["crank_pin"]

	for _, at := range []time.Duration{0, 250 * time.Millisecond, 500 * time.Millisecond, time.Second, 1500 * time.Millisecond, 2 * time.Second} {
		tl.Seek(at)
		goalW := pin.WorldMatrix().TransformPoint(math3d.Vec3Zero())
		farEndW := pivot.WorldMatrix().TransformPoint(math3d.Vec3{Y: 1})
		assertVec3Near(t, "far end at "+at.String(), farEndW, goalW, 1e-4)

		ratio := float64(goalW.Len())
		wantSide := float32(math.Pow(1.0/ratio, 0.5))
		wantScale := math3d.Vec3{X: wantSide, Y: float32(ratio), Z: wantSide}
		assertVec3Near(t, "scale at "+at.String(), pivot.Local.Scale, wantScale, 1e-4)
	}
	// At 2s crank_pin is at (1, 2, 0), length sqrt(5) ~= 2.23607, side ~= 0.66874.
	tl.Seek(2 * time.Second)
	wantLen := float32(math.Sqrt(5))
	wantSide := float32(1.0 / math.Sqrt(math.Sqrt(5)))
	assertVec3Near(t, "scale at 2s", pivot.Local.Scale, math3d.Vec3{X: wantSide, Y: wantLen, Z: wantSide}, 1e-4)
}

func TestTimelineStretchVolumeBulgeAxisAndExplicitRestLength(t *testing.T) {
	// Target sits at distance 4 along +Y from origin (ratio = 4 when restLength = 1).
	t.Run("volume modes", func(t *testing.T) {
		for _, tc := range []struct {
			volume string
			want   math3d.Vec3
		}{
			{"xz", math3d.Vec3{X: 0.5, Y: 4, Z: 0.5}},
			{"x", math3d.Vec3{X: 0.25, Y: 4, Z: 1}},
			{"z", math3d.Vec3{X: 1, Y: 4, Z: 0.25}},
			{"none", math3d.Vec3{X: 1, Y: 4, Z: 1}},
		} {
			t.Run(tc.volume, func(t *testing.T) {
				built := buildPistonRig(t)
				doc := fmt.Sprintf(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: stretch
    object: rod_pivot
    volume: %s
    restLength: 1
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 4, 0]}
`, tc.volume)
				tl := newStretchPlayer(t, doc, built)
				tl.Seek(500 * time.Millisecond)
				pivot := built.Objects["rod_pivot"]
				assertVec3Near(t, "scale", pivot.Local.Scale, tc.want, 1e-4)
				assertVec3Near(t, "far end", pivot.WorldMatrix().TransformPoint(math3d.Vec3{Y: 1}), math3d.Vec3{Y: 4}, 1e-4)
			})
		}
	})

	t.Run("bulge exponents", func(t *testing.T) {
		// ratio = 4:
		// bulge = 0 -> (1/4)^0 = 1
		// bulge = 1 -> (1/4)^0.5 = 0.5
		// bulge = 2 -> (1/4)^1 = 0.25
		for _, tc := range []struct {
			bulge float32
			side  float32
		}{
			{0, 1},
			{1, 0.5},
			{2, 0.25},
		} {
			t.Run(fmt.Sprintf("bulge_%g", tc.bulge), func(t *testing.T) {
				built := buildPistonRig(t)
				doc := fmt.Sprintf(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: stretch
    object: rod_pivot
    restLength: 1
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 4, 0], bulge: %g}
`, tc.bulge)
				tl := newStretchPlayer(t, doc, built)
				tl.Seek(500 * time.Millisecond)
				assertVec3Near(t, "scale", built.Objects["rod_pivot"].Local.Scale, math3d.Vec3{X: tc.side, Y: 4, Z: tc.side}, 1e-4)
			})
		}
	})

	t.Run("six axes", func(t *testing.T) {
		goal := math3d.Vec3{X: 1, Y: 2, Z: 2} // length = 3
		ratio := float32(3)
		side := float32(1.0 / math.Sqrt(3))
		for _, tc := range []struct {
			axis      string
			localEnd  math3d.Vec3
			wantScale math3d.Vec3
		}{
			{"x", math3d.Vec3{X: 1}, math3d.Vec3{X: ratio, Y: side, Z: side}},
			{"-x", math3d.Vec3{X: -1}, math3d.Vec3{X: ratio, Y: side, Z: side}},
			{"y", math3d.Vec3{Y: 1}, math3d.Vec3{X: side, Y: ratio, Z: side}},
			{"-y", math3d.Vec3{Y: -1}, math3d.Vec3{X: side, Y: ratio, Z: side}},
			{"z", math3d.Vec3{Z: 1}, math3d.Vec3{X: side, Y: side, Z: ratio}},
			{"-z", math3d.Vec3{Z: -1}, math3d.Vec3{X: side, Y: side, Z: ratio}},
		} {
			t.Run(tc.axis, func(t *testing.T) {
				built := buildPistonRig(t)
				doc := fmt.Sprintf(`version: 2
kind: timeline
length: 1s
tracks:
  - kind: stretch
    object: rod_pivot
    axis: %s
    restLength: 1
    clips:
      - {start: 0s, duration: 1s, targetPos: [1, 2, 2]}
`, tc.axis)
				tl := newStretchPlayer(t, doc, built)
				tl.Seek(500 * time.Millisecond)
				pivot := built.Objects["rod_pivot"]
				assertVec3Near(t, "far end", pivot.WorldMatrix().TransformPoint(tc.localEnd), goal, 1e-4)
				assertVec3Near(t, "scale", pivot.Local.Scale, tc.wantScale, 1e-4)
			})
		}
	})

	t.Run("explicit restLength and non-unit initial scale", func(t *testing.T) {
		doc := pistonRigDoc()
		sx, sy, sz := float32(2), float32(3), float32(4)
		doc.Layers[0].Objects[0].ScaleX = &sx
		doc.Layers[0].Objects[0].ScaleY = &sy
		doc.Layers[0].Objects[0].ScaleZ = &sz
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		// Distance 8 with explicit restLength 2 -> ratio = 4; Y = 3*4 = 12, X = 2*0.5 = 1, Z = 4*0.5 = 2.
		cut := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: stretch
    object: rod_pivot
    restLength: 2
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 8, 0]}
`
		tl := newStretchPlayer(t, cut, built)
		tl.Seek(500 * time.Millisecond)
		assertVec3Near(t, "scale", built.Objects["rod_pivot"].Local.Scale, math3d.Vec3{X: 1, Y: 12, Z: 2}, 1e-4)
	})
}

func TestTimelineStretchPreservesTwistAndHandlesZeroDistance(t *testing.T) {
	t.Run("twist about stretch axis is kept", func(t *testing.T) {
		doc := pistonRigDoc()
		doc.Layers[0].Objects[0].RotY = float32(math.Pi / 3) // 60 deg twist about +Y
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		cut := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: stretch
    object: rod_pivot
    restLength: 1
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 2, 0]}
`
		tl := newStretchPlayer(t, cut, built)
		tl.Seek(500 * time.Millisecond)
		wantRot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), float32(math.Pi/3))
		assertQuatNear(t, "twist kept", built.Objects["rod_pivot"].Local.Rot, wantRot, 1e-5)
	})

	t.Run("zero distance leaves earlier pose untouched", func(t *testing.T) {
		built := buildPistonRig(t)
		cut := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: rod_pivot
    clips:
      - {start: 0s, duration: 1s, action: move3d, fromRot: [0, 0, 30], toRot: [0, 0, 30], fromScale: [2, 2, 2], toScale: [2, 2, 2]}
  - kind: stretch
    object: rod_pivot
    restLength: 1
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 0, 0]}
`
		tl := newStretchPlayer(t, cut, built)
		tl.Seek(500 * time.Millisecond)
		pivot := built.Objects["rod_pivot"]
		assertVec3Near(t, "scale kept", pivot.Local.Scale, math3d.Vec3{X: 2, Y: 2, Z: 2}, 1e-4)
		wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math3d.DegToRad(30))
		assertQuatNear(t, "rot kept", pivot.Local.Rot, wantRot, 1e-4)
	})

	t.Run("opposite 180 degree direction lands on target cleanly", func(t *testing.T) {
		built := buildPistonRig(t)
		cut := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: stretch
    object: rod_pivot
    restLength: 1
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, -2, 0]}
`
		tl := newStretchPlayer(t, cut, built)
		tl.Seek(500 * time.Millisecond)
		pivot := built.Objects["rod_pivot"]
		assertVec3Near(t, "far end opposite", pivot.WorldMatrix().TransformPoint(math3d.Vec3{Y: 1}), math3d.Vec3{Y: -2}, 1e-4)
		side := float32(1.0 / math.Sqrt(2))
		assertVec3Near(t, "scale opposite", pivot.Local.Scale, math3d.Vec3{X: side, Y: 2, Z: side}, 1e-4)
	})

	t.Run("float32 volume overflow leaves earlier pose finite and untouched", func(t *testing.T) {
		built := buildPistonRig(t)
		cut := `version: 2
kind: timeline
length: 1s
tracks:
  - kind: actor
    target: rod_pivot
    clips:
      - {start: 0s, duration: 1s, action: move3d, fromScale: [2, 2, 2], toScale: [2, 2, 2]}
  - kind: stretch
    object: rod_pivot
    restLength: 100
    clips:
      - {start: 0s, duration: 1s, targetPos: [0, 0.0001, 0], bulge: 20}
`
		tl := newStretchPlayer(t, cut, built)
		tl.Seek(500 * time.Millisecond)
		pivot := built.Objects["rod_pivot"]
		assertVec3Near(t, "scale kept on float32 overflow", pivot.Local.Scale, math3d.Vec3{X: 2, Y: 2, Z: 2}, 1e-4)
	})
}

func TestTimelineStretchUnderRotatedNonUniformlyScaledParent(t *testing.T) {
	sx, sy, sz := float32(2), float32(0.5), float32(3)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{
				ID: "chassis", X: 1, Y: -2, PosZ: 0.5,
				RotX: 0.4, RotY: 0.7, RotZ: -0.3,
				ScaleX: &sx, ScaleY: &sy, ScaleZ: &sz,
				Mesh: "box",
				Children: []sceneformat.ObjectDoc{
					{ID: "rod_pivot", X: 0.2, Y: -0.3, PosZ: 0.4, Mesh: "sphere", Children: []sceneformat.ObjectDoc{
						{ID: "rod", Y: 0.5, Mesh: "box"},
					}},
				},
			},
			{ID: "crank_pin", X: 2, Y: 1, PosZ: -1, Mesh: "sphere"},
		}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Place crank_pin initially at rod's drawn far end so omitted restLength captures 1.0 in parent space.
	initEnd := built.Objects["rod_pivot"].WorldMatrix().TransformPoint(math3d.Vec3{Y: 1})
	built.Objects["crank_pin"].Local.Pos = initEnd
	doc.Layers[0].Objects[1].X = initEnd.X
	doc.Layers[0].Objects[1].Y = initEnd.Y
	doc.Layers[0].Objects[1].PosZ = initEnd.Z

	cut := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: crank_pin
    clips:
      - {start: 0s, duration: 2s, action: move3d, toPos: [-1.5, 3.2, 2.4]}
  - kind: stretch
    object: rod_pivot
    clips:
      - {start: 0s, duration: 2s, target: crank_pin}
`
	tl := newStretchPlayer(t, cut, built)
	pivot := built.Objects["rod_pivot"]
	pin := built.Objects["crank_pin"]
	for _, at := range []time.Duration{0, 500 * time.Millisecond, time.Second, 2 * time.Second} {
		tl.Seek(at)
		farEndW := pivot.WorldMatrix().TransformPoint(math3d.Vec3{Y: 1})
		goalW := pin.WorldMatrix().TransformPoint(math3d.Vec3Zero())
		assertVec3Near(t, "drawn far end at "+at.String(), farEndW, goalW, 1e-4)
	}
}

func TestTimelineStretchBlendOutsideClipsAndReset(t *testing.T) {
	doc := pistonRigDoc()
	initSX, initSY, initSZ := float32(1.2), float32(1.5), float32(0.8)
	doc.Layers[0].Objects[0].RotZ = 0.25
	doc.Layers[0].Objects[0].ScaleX = &initSX
	doc.Layers[0].Objects[0].ScaleY = &initSY
	doc.Layers[0].Objects[0].ScaleZ = &initSZ

	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	initRot := built.Objects["rod_pivot"].Local.Rot
	initScale := built.Objects["rod_pivot"].Local.Scale

	cut := `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: rod_pivot
    clips:
      - {start: 0s, duration: 4s, action: move3d, fromRot: [0, 0, 0], toRot: [0, 0, 0], fromScale: [2, 2, 2], toScale: [2, 2, 2]}
  - kind: stretch
    object: rod_pivot
    restLength: 1
    clips:
      - {start: 1s, duration: 2s, targetPos: [0, 4, 0], easeIn: 500ms, easeOut: 500ms}
`
	tl := newStretchPlayer(t, cut, built)
	pivot := built.Objects["rod_pivot"]
	earlierRot := math3d.QuatIdentity()
	earlierScale := math3d.Vec3{X: 2, Y: 2, Z: 2}
	// Full stretched scale from restScale=(1.2, 1.5, 0.8), ratio=4, side factor=(1/4)^0.5=0.5:
	fullScale := math3d.Vec3{X: 0.6, Y: 6.0, Z: 0.4}

	// Before clip (0.5s): keeps earlier track's rotation and scale.
	tl.Seek(500 * time.Millisecond)
	assertQuatNear(t, "before clip rot", pivot.Local.Rot, earlierRot, 1e-5)
	assertVec3Near(t, "before clip scale", pivot.Local.Scale, earlierScale, 1e-4)

	// Halfway through easeIn (1.25s, weight = 0.5): blends halfway.
	tl.Seek(1250 * time.Millisecond)
	assertVec3Near(t, "easeIn mid scale", pivot.Local.Scale, earlierScale.Lerp(fullScale, 0.5), 1e-4)

	// Full weight (2s): fully stretched.
	tl.Seek(2 * time.Second)
	assertVec3Near(t, "full scale", pivot.Local.Scale, fullScale, 1e-4)

	// Halfway through easeOut (2.75s, weight = 0.5): blends halfway back.
	tl.Seek(2750 * time.Millisecond)
	assertVec3Near(t, "easeOut mid scale", pivot.Local.Scale, earlierScale.Lerp(fullScale, 0.5), 1e-4)

	// After clip (3.5s): back to earlier track's pose.
	tl.Seek(3500 * time.Millisecond)
	assertQuatNear(t, "after clip rot", pivot.Local.Rot, earlierRot, 1e-5)
	assertVec3Near(t, "after clip scale", pivot.Local.Scale, earlierScale, 1e-4)

	// Reset restores scene-file rotation and scale on both node and ObjectDoc.
	tl.Seek(2 * time.Second)
	tl.Reset()
	assertQuatNear(t, "reset rot", pivot.Local.Rot, initRot, 1e-5)
	assertVec3Near(t, "reset scale", pivot.Local.Scale, initScale, 1e-5)
	obj := doc.Layers[0].Objects[0]
	if !(math.Abs(float64(obj.RotZ-0.25)) <= 1e-5) || obj.EffectiveScaleX() != initSX || obj.EffectiveScaleY() != initSY || obj.EffectiveScaleZ() != initSZ {
		t.Fatalf("Reset did not restore ObjectDoc: rotZ=%v scale=[%v,%v,%v]", obj.RotZ, obj.EffectiveScaleX(), obj.EffectiveScaleY(), obj.EffectiveScaleZ())
	}
}

func TestTimelineStretchSeekMatchesSteppingInAnyOrder(t *testing.T) {
	builtStep := buildPistonRig(t)
	builtSeek := buildPistonRig(t)
	tlStep := newStretchPlayer(t, pistonReproCutscene, builtStep)
	tlSeek := newStretchPlayer(t, pistonReproCutscene, builtSeek)

	type snap struct {
		rot   math3d.Quat
		scale math3d.Vec3
		end   math3d.Vec3
	}
	sample := func(b *scenemodel.Built) snap {
		p := b.Objects["rod_pivot"]
		return snap{rot: p.Local.Rot, scale: p.Local.Scale, end: p.WorldMatrix().TransformPoint(math3d.Vec3{Y: 1})}
	}

	times := []time.Duration{0, 500 * time.Millisecond, time.Second, 1500 * time.Millisecond, 2 * time.Second}
	stepped := make(map[time.Duration]snap, len(times))
	tlStep.Play()
	stepped[0] = sample(builtStep)
	const dt = 50 * time.Millisecond
	for cur := dt; cur <= 2*time.Second; cur += dt {
		tlStep.Update(dt)
		if slices.Contains(times, cur) {
			stepped[cur] = sample(builtStep)
		}
	}

	for _, at := range []time.Duration{2 * time.Second, 500 * time.Millisecond, 1500 * time.Millisecond, 0, time.Second, 2 * time.Second, 0} {
		tlSeek.Seek(at)
		got := sample(builtSeek)
		want := stepped[at]
		assertQuatNear(t, "rot at "+at.String(), got.rot, want.rot, 1e-5)
		assertVec3Near(t, "scale at "+at.String(), got.scale, want.scale, 1e-5)
		assertVec3Near(t, "end at "+at.String(), got.end, want.end, 1e-5)
	}
}

func TestTimelineStretchVisibleToCameraAndIKInSameFrame(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "rod_pivot", Mesh: "sphere", Children: []sceneformat.ObjectDoc{
				{ID: "rod_tip", Y: 1, Mesh: "sphere"},
			}},
			{ID: "crank_pin", Y: 1, Mesh: "sphere"},
			{ID: "hip", X: 1, Y: 1, Mesh: "box", Children: []sceneformat.ObjectDoc{
				{ID: "knee", Y: -0.6, Mesh: "box", Children: []sceneformat.ObjectDoc{
					{ID: "ankle", Y: -0.6, Mesh: "box"},
				}},
			}},
		}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	cut := `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: crank_pin
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 1, 0], toPos: [0.5, 1.5, 0]}
  - kind: stretch
    object: rod_pivot
    clips:
      - {start: 0s, duration: 2s, target: crank_pin}
  - kind: ik
    upper: hip
    lower: knee
    end: ankle
    clips:
      - {start: 0s, duration: 2s, target: rod_tip, pole: [1, 1, 2]}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: shot, pos: [0, 1, 5], target: rod_tip}
`
	tl := newStretchPlayer(t, cut, built)
	tl.Seek(2 * time.Second)

	tipW := built.Objects["rod_tip"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	pinW := built.Objects["crank_pin"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	ankleW := built.Objects["ankle"].WorldMatrix().TransformPoint(math3d.Vec3Zero())

	assertVec3Near(t, "rod_tip matches crank_pin", tipW, pinW, 1e-4)
	assertVec3Near(t, "ik ankle reaches stretched rod_tip", ankleW, tipW, 1e-3)

	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	wantDir := tipW.Sub(cam.Pos).Norm()
	gotDir := cam.Rot.Norm().RotateVec3(math3d.Vec3Forward()).Norm()
	assertVec3Near(t, "camera aims at stretched rod_tip", gotDir, wantDir, 1e-4)
}

func TestTimelineStretchSceneDocWithoutNodes(t *testing.T) {
	doc := pistonRigDoc()
	c, err := cutscene.Parse([]byte(pistonReproCutscene))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(2 * time.Second)
	pivot := doc.Layers[0].Objects[0]
	wantLen := float32(math.Sqrt(5))
	wantSide := float32(1.0 / math.Sqrt(math.Sqrt(5)))
	gotScale := math3d.Vec3{X: pivot.EffectiveScaleX(), Y: pivot.EffectiveScaleY(), Z: pivot.EffectiveScaleZ()}
	assertVec3Near(t, "doc scale at 2s", gotScale, math3d.Vec3{X: wantSide, Y: wantLen, Z: wantSide}, 1e-4)
	farEnd := sceneformat.ObjectLocalTransform3D(&pivot).ToMat4().TransformPoint(math3d.Vec3{Y: 1})
	assertVec3Near(t, "doc far end at 2s", farEnd, math3d.Vec3{X: 1, Y: 2, Z: 0}, 1e-4)
}

func TestParseRefusesBadStretchTracksWithPositions(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n"
	const baseTrack = "  - kind: stretch\n    object: rod_pivot\n    clips:\n"
	for _, tc := range []struct {
		name, body, field string
	}{
		{"missing object", "  - kind: stretch\n", "tracks[0].object"},
		{"blank object", "  - kind: stretch\n    object: \"   \"\n", "tracks[0].object"},
		{"track target", "  - kind: stretch\n    target: rod_pivot\n    object: rod_pivot\n", "tracks[0].target"},
		{"unknown axis", "  - kind: stretch\n    object: rod_pivot\n    axis: xy\n", "tracks[0].axis"},
		{"unknown volume", "  - kind: stretch\n    object: rod_pivot\n    volume: y\n", "tracks[0].volume"},
		{"zero restLength", "  - kind: stretch\n    object: rod_pivot\n    restLength: 0\n", "tracks[0].restLength"},
		{"negative restLength", "  - kind: stretch\n    object: rod_pivot\n    restLength: -1\n", "tracks[0].restLength"},
		{"nan restLength", "  - kind: stretch\n    object: rod_pivot\n    restLength: .nan\n", "tracks[0].restLength"},
		{"inf restLength", "  - kind: stretch\n    object: rod_pivot\n    restLength: .inf\n", "tracks[0].restLength"},
		{"object on another kind", "  - kind: activation\n    target: rod_pivot\n    object: rod_pivot\n", "tracks[0].object"},
		{"axis on another kind", "  - kind: activation\n    target: rod_pivot\n    axis: y\n", "tracks[0].axis"},
		{"volume on another kind", "  - kind: activation\n    target: rod_pivot\n    volume: xz\n", "tracks[0].volume"},
		{"restLength on another kind", "  - kind: activation\n    target: rod_pivot\n    restLength: 1\n", "tracks[0].restLength"},
		{"no goal", baseTrack + "      - {start: 0s, duration: 1s}\n", "tracks[0].clips[0]"},
		{"target and targetPos", baseTrack + "      - {start: 0s, duration: 1s, target: pin, targetPos: [0, 1, 0]}\n", "tracks[0].clips[0]"},
		{"non-finite targetPos", baseTrack + "      - {start: 0s, duration: 1s, targetPos: [0, .nan, 0]}\n", "tracks[0].clips[0].targetPos[1]"},
		{"non-finite bulge", baseTrack + "      - {start: 0s, duration: 1s, target: pin, bulge: .inf}\n", "tracks[0].clips[0].bulge"},
		{"bulge on another kind", "  - kind: activation\n    target: rod_pivot\n    clips:\n      - {start: 0s, duration: 1s, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on ik clip", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n    clips:\n      - {start: 0s, duration: 1s, target: pin, pole: [0, 0, 1], bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on aim clip", "  - kind: aim\n    target: turret\n    clips:\n      - {start: 0s, duration: 1s, target: pin, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on splineik clip", "  - kind: splineik\n    chain: [a, b]\n    clips:\n      - {start: 0s, duration: 1s, path: curve, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on copy clip", "  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: xyz, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on parent clip", "  - kind: parent\n    target: cup\n    clips:\n      - {start: 0s, duration: 1s, parent: hand, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on spring clip", "  - kind: spring\n    root: a\n    tip: b\n    spring: {stiffness: 1}\n    clips:\n      - {start: 0s, duration: 1s, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on driver clip", "  - kind: driver\n    target: wheel\n    property: rotZ\n    expr: \"1\"\n    clips:\n      - {start: 0s, duration: 1s, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on ragdoll clip", "  - kind: ragdoll\n    target: hips\n    clips:\n      - {start: 0s, duration: 1s, bulge: 1}\n", "tracks[0].clips[0]"},
		{"bulge on simulation clip", "  - kind: simulation\n    clips:\n      - {start: 0s, duration: 1s, bulge: 1}\n", "tracks[0].clips[0]"},
		{"hold true on clip", baseTrack + "      - {start: 0s, duration: 1s, target: pin, hold: true}\n", "tracks[0].clips[0].hold"},
		{"hold false on clip", baseTrack + "      - {start: 0s, duration: 1s, target: pin, hold: false}\n", "tracks[0].clips[0].hold"},
		{"blend on clip", baseTrack + "      - {start: 0s, duration: 1s, target: pin, blend: add}\n", "tracks[0].clips[0].blend"},
		{"foreign field gltfClip", baseTrack + "      - {start: 0s, duration: 1s, target: pin, gltfClip: Walk}\n", "tracks[0].clips[0]"},
		{"foreign field clipOffset", baseTrack + "      - {start: 0s, duration: 1s, target: pin, clipOffset: 100ms}\n", "tracks[0].clips[0]"},
		{"foreign field particles3d", baseTrack + "      - {start: 0s, duration: 1s, target: pin, particles3d: p.particles3d.yaml}\n", "tracks[0].clips[0]"},
		{"foreign field velocity", baseTrack + "      - {start: 0s, duration: 1s, target: pin, velocity: [0, 1, 0]}\n", "tracks[0].clips[0]"},
		{"foreign field location", baseTrack + "      - {start: 0s, duration: 1s, target: pin, location: xyz}\n", "tracks[0].clips[0]"},
		{"foreign field parent", baseTrack + "      - {start: 0s, duration: 1s, target: pin, parent: hand}\n", "tracks[0].clips[0]"},
		{"foreign field pole", baseTrack + "      - {start: 0s, duration: 1s, target: pin, pole: [0, 0, 1]}\n", "tracks[0].clips[0]"},
		{"foreign field offset", baseTrack + "      - {start: 0s, duration: 1s, target: pin, offset: [0, 1, 0]}\n", "tracks[0].clips[0]"},
		{"blend too long", baseTrack + "      - {start: 0s, duration: 1s, target: pin, easeIn: 700ms, easeOut: 700ms}\n", "tracks[0].clips[0].easeOut"},
		{"mixed with 2D", "  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 1}\n  - kind: stretch\n    object: rod_pivot\n", "tracks[1].kind"},
		{"stretch object is ik upper (after)", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n  - kind: stretch\n    object: hip\n", "tracks[1].object"},
		{"stretch object is ik upper (before)", "  - kind: stretch\n    object: hip\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n", "tracks[0].object"},
		{"stretch object is ik lower (after)", "  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n  - kind: stretch\n    object: knee\n", "tracks[1].object"},
		{"stretch object is ik lower (before)", "  - kind: stretch\n    object: knee\n  - kind: ik\n    upper: hip\n    lower: knee\n    end: ankle\n", "tracks[0].object"},
		{"stretch object is ik chain joint", "  - kind: ik\n    chain: [j0, j1, j2, tip]\n  - kind: stretch\n    object: j1\n", "tracks[1].object"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.body)
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
}

func TestTimelineStretchNewPlayerRefusesBadScene(t *testing.T) {
	for _, tc := range []struct {
		name, cut, field string
		doc              *sceneformat.SceneDoc
	}{
		{
			name:  "unknown object",
			cut:   "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: stretch\n    object: missing\n    clips:\n      - {start: 0s, duration: 1s, target: crank_pin}\n",
			field: "tracks[0].object",
		},
		{
			name:  "unknown target",
			cut:   "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: stretch\n    object: rod_pivot\n    clips:\n      - {start: 0s, duration: 1s, target: missing}\n",
			field: "tracks[0].clips[0].target",
		},
		{
			name:  "target is object itself",
			cut:   "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: stretch\n    object: rod_pivot\n    clips:\n      - {start: 0s, duration: 1s, target: rod_pivot}\n",
			field: "tracks[0].clips[0].target",
		},
		{
			name:  "target is descendant of object",
			cut:   "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: stretch\n    object: rod_pivot\n    clips:\n      - {start: 0s, duration: 1s, target: rod}\n",
			field: "tracks[0].clips[0].target",
		},
		{
			name:  "2D scene",
			cut:   "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: stretch\n    object: rod_pivot\n",
			field: "tracks[0].kind",
			doc:   &sceneformat.SceneDoc{Version: sceneformat.CurrentVersion, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "rod_pivot"}}}}},
		},
		{
			name:  "pre-v4 scene",
			cut:   "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: stretch\n    object: rod_pivot\n",
			field: "tracks[0].kind",
			doc:   &sceneformat.SceneDoc{Version: 3, Layers: []sceneformat.LayerDoc{{Name: "main", Objects: []sceneformat.ObjectDoc{{ID: "rod_pivot"}}}}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(tc.cut))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			var target cutscene.TimelineTarget
			if tc.doc != nil {
				target = cutscene.TimelineTarget{Doc: tc.doc}
			} else {
				target = cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildPistonRig(t)}}
			}
			_, err = cutscene.NewTimelinePlayer(c, target)
			if err == nil {
				t.Fatal("NewTimelinePlayer succeeded, want error")
			}
			var fe *cutscene.TimelineFieldError
			if !errors.As(err, &fe) {
				t.Fatalf("error = %T (%v), want *TimelineFieldError", err, err)
			}
			if fe.Field != tc.field {
				t.Fatalf("Field = %q, want %q (err: %v)", fe.Field, tc.field, err)
			}
		})
	}
}

func TestStretchTrackRoundTrips(t *testing.T) {
	const doc = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
length: 4s
tracks:
  - id: piston
    kind: stretch
    object: rod_pivot
    axis: -z
    volume: x
    restLength: 1.5
    clips:
      - id: follow
        start: 0s
        duration: 2s
        target: crank_pin
        easeIn: 200ms
        easeOut: 200ms
        bulge: 1.5
      - id: fixed
        start: 2s
        duration: 2s
        targetPos: [1, 2, 0]
        bulge: 0
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tr := c.Tracks[0]
	if tr.Kind != cutscene.TrackStretch || tr.Object != "rod_pivot" || tr.Axis != "-z" || tr.Volume != "x" || tr.RestLength == nil || *tr.RestLength != 1.5 {
		t.Fatalf("parsed track = %+v", tr)
	}
	if cl := tr.Clips[0]; cl.Target != "crank_pin" || cl.Bulge == nil || *cl.Bulge != 1.5 {
		t.Fatalf("parsed clip 0 = %+v", cl)
	}
	if cl := tr.Clips[1]; cl.TargetPos == nil || *cl.TargetPos != [3]float32{1, 2, 0} || cl.Bulge == nil || *cl.Bulge != 0 {
		t.Fatalf("parsed clip 1 = %+v", cl)
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != doc {
		t.Fatalf("round trip changed the file:\n%s\nwant:\n%s", out, doc)
	}
	if !strings.Contains(string(out), "kind: stretch\n") {
		t.Fatalf("encoded output missing kind: stretch:\n%s", out)
	}
}

// TestTimelineStretchGolden renders #3256's piston repro through scenemodel.Renderer on the software GPU at 0s, 1s and 2s and compares the frames against testdata/golden/stretch_0s.png, stretch_1s.png and stretch_2s.png. UPDATE_GOLDEN=1 rewrites the references.
func TestTimelineStretchGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	doc := pistonRigDoc()
	// Make the pivot and pin spheres smaller than the rod box so the rod's thickness change under volume preservation reads clearly against both end caps.
	capScale := float32(0.28)
	doc.Layers[0].Objects[0].Mesh = ""
	doc.Layers[0].Objects[0].Children = append(doc.Layers[0].Objects[0].Children,
		sceneformat.ObjectDoc{ID: "rod_base_cap", Mesh: "sphere", ScaleX: &capScale, ScaleY: &capScale, ScaleZ: &capScale},
	)
	rodWidth := float32(0.32)
	doc.Layers[0].Objects[0].Children[0].ScaleX = &rodWidth
	doc.Layers[0].Objects[0].Children[0].ScaleZ = &rodWidth
	doc.Layers[0].Objects[1].ScaleX = &capScale
	doc.Layers[0].Objects[1].ScaleY = &capScale
	doc.Layers[0].Objects[1].ScaleZ = &capScale

	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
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
	c, err := cutscene.Parse([]byte(pistonReproCutscene + `  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: shot, pos: [0.5, 1.0, 4.0], lookAt: [0.5, 1.0, 0], fov: 50}
`))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: float32(width) / float32(height)}})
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
	for _, shot := range []struct {
		name string
		at   time.Duration
	}{
		{"stretch_0s", 0},
		{"stretch_1s", time.Second},
		{"stretch_2s", 2 * time.Second},
	} {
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
			Label:            "stretch.golden",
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
		assertGolden3D(t, gametest.GoldenPath("", shot.name), img)
	}
}
