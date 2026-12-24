package cutscene_test

import (
	"errors"
	"image"
	"math"
	"slices"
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

func cartLampSceneDoc(lampRotX, lampRotZ float32) *sceneformat.SceneDoc {
	s := float32(0.4)
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cart", Mesh: "box", Y: 0.5},
				{ID: "lamp", Mesh: "sphere", X: 3, Y: 2, RotX: lampRotX, RotZ: lampRotZ, ScaleX: &s, ScaleY: &s, ScaleZ: &s},
			},
		}},
	}
}

const cartLampCutsceneYAML = `version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 4s
tracks:
  - id: camera
    kind: camera
    clips:
      - id: wide
        start: 0s
        duration: 4s
        action: shot
        pos: [0, 6, 12]
        lookAt: [0, 0, 0]
        fov: 50
  - id: cart
    kind: actor
    target: cart
    clips:
      - id: drive
        start: 0s
        duration: 4s
        action: move3d
        fromPos: [-4, 0.5, 0]
        toPos: [4, 0.5, 0]
        toRot: [0, 180, 0]
  - id: lamp_rides_cart
    kind: copy
    target: lamp
    clips:
      - id: ride
        start: 1s
        duration: 3s
        target: cart
        location: xyz
        rotation: y
        offset: [0, 1.5, 0]
        easeIn: 500ms
`

func nearVec3(a, b math3d.Vec3, tol float32) bool {
	return a.Sub(b).Len() <= tol
}

func nearQuat(a, b math3d.Quat, tol float32) bool {
	d := math.Abs(float64(a.Norm().Dot(b.Norm())))
	return 1-d <= float64(tol)
}

func nearAngleRad(a, b, tol float32) bool {
	return math.Abs(math.Remainder(float64(a-b), 2*math.Pi)) <= float64(tol)
}

func sceneEulerFromQuatTest(q math3d.Quat) (x, y, z float32) {
	nx, ny, nz := q.Norm().Conj().ToEulerXYZ()
	ax1 := math.Remainder(float64(-nx), 2*math.Pi)
	ay1 := math.Remainder(float64(-ny), 2*math.Pi)
	az1 := math.Remainder(float64(-nz), 2*math.Pi)
	ax2 := math.Remainder(ax1+math.Pi, 2*math.Pi)
	ay2 := math.Remainder(math.Pi-ay1, 2*math.Pi)
	az2 := math.Remainder(az1+math.Pi, 2*math.Pi)
	if ax2*ax2+ay2*ay2+az2*az2 < ax1*ax1+ay1*ay1+az1*az1 {
		return float32(ax2), float32(ay2), float32(az2)
	}
	return float32(ax1), float32(ay1), float32(az1)
}

func TestTimelineCopyRepro(t *testing.T) {
	// Give the lamp non-zero scene-file pitch and roll so we also prove pitch and roll stay unchanged while yaw tracks the cart all the way through 180 degrees.
	const (
		initPitch = float32(0.35)
		initRoll  = float32(-0.2)
	)
	doc := cartLampSceneDoc(initPitch, initRoll)
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	c, err := cutscene.Parse([]byte(cartLampCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// Before clip starts (0.5s): lamp stays at its scene-file position and orientation.
	tl.Seek(500 * time.Millisecond)
	lampPos, lampRot, lampScale, ok := built.Objects["lamp"].WorldMatrix().Decompose()
	if !ok {
		t.Fatal("lamp world matrix did not decompose")
	}
	if !nearVec3(lampPos, math3d.Vec3{X: 3, Y: 2, Z: 0}, 1e-4) {
		t.Fatalf("at 0.5s lamp pos = %v, want (3, 2, 0)", lampPos)
	}
	if lx, ly, lz := sceneEulerFromQuatTest(lampRot); !nearAngleRad(lx, initPitch, 1e-3) || !nearAngleRad(ly, 0, 1e-3) || !nearAngleRad(lz, initRoll, 1e-3) {
		t.Fatalf("at 0.5s lamp euler = (%v, %v, %v), want (%v, 0, %v)", lx, ly, lz, initPitch, initRoll)
	}

	// Mid easeIn (1.25s, weight = 0.5): lamp sits halfway between (3, 2, 0) and cart(1.25s)+(0, 1.5, 0).
	tl.Seek(1250 * time.Millisecond)
	cartPos := built.Objects["cart"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	lampPos = built.Objects["lamp"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	wantBlend := math3d.Vec3{X: 3, Y: 2, Z: 0}.Lerp(cartPos.Add(math3d.Vec3{Y: 1.5}), 0.5)
	if !nearVec3(lampPos, wantBlend, 1e-3) {
		t.Fatalf("at 1.25s lamp pos = %v, want %v", lampPos, wantBlend)
	}

	// Across [1.5s, 4s] (including crossing 90 deg at 2s and reaching 180 deg at 4s):
	for _, at := range []time.Duration{
		1500 * time.Millisecond,
		2000 * time.Millisecond,
		2500 * time.Millisecond,
		3000 * time.Millisecond,
		3500 * time.Millisecond,
		4000 * time.Millisecond,
	} {
		tl.Seek(at)
		cPos, cRot, _, cOK := built.Objects["cart"].WorldMatrix().Decompose()
		lPos, lRot, lScale, lOK := built.Objects["lamp"].WorldMatrix().Decompose()
		if !cOK || !lOK {
			t.Fatalf("at %v: decompose failed", at)
		}
		wantPos := cPos.Add(math3d.Vec3{Y: 1.5})
		if !nearVec3(lPos, wantPos, 1e-4) {
			t.Fatalf("at %v: lamp pos = %v, want %v", at, lPos, wantPos)
		}
		_, cYaw, _ := sceneEulerFromQuatTest(cRot)
		wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, initRoll).
			Mul(math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, cYaw)).
			Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, initPitch)).Norm()
		if !nearQuat(lRot, wantRot, 1e-4) {
			t.Fatalf("at %v: lamp rot = %v, want %v (cart yaw %v rad)", at, lRot, wantRot, cYaw)
		}
		if math.IsNaN(float64(cYaw)) {
			t.Fatalf("at %v: cart yaw is NaN", at)
		}
		if math.Abs(math.Cos(float64(cYaw))) > 1e-2 {
			lPitch, lYaw, lRoll := sceneEulerFromQuatTest(lRot)
			if !nearAngleRad(lYaw, cYaw, 1e-3) {
				t.Fatalf("at %v: lamp yaw = %v rad, want cart yaw %v rad", at, lYaw, cYaw)
			}
			if !nearAngleRad(lPitch, initPitch, 1e-3) || !nearAngleRad(lRoll, initRoll, 1e-3) {
				t.Fatalf("at %v: lamp pitch/roll = (%v, %v), want (%v, %v)", at, lPitch, lRoll, initPitch, initRoll)
			}
		}
		if !nearVec3(lScale, math3d.Vec3{X: 0.4, Y: 0.4, Z: 0.4}, 1e-4) {
			t.Fatalf("at %v: lamp scale = %v, want (0.4, 0.4, 0.4)", at, lScale)
		}
		_ = lampScale
	}
}

func TestTimelineCopyAxisMasks(t *testing.T) {
	sx, sy, sz := float32(2), float32(3), float32(4)
	ox, oy, oz := float32(0.5), float32(0.6), float32(0.7)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "src", Mesh: "box",
					X: 10, Y: 20, PosZ: 30,
					RotX: 0.6, RotY: 0.9, RotZ: -0.4,
					ScaleX: &sx, ScaleY: &sy, ScaleZ: &sz,
				},
				{
					ID: "loc_y", Mesh: "box",
					X: 1, Y: 2, PosZ: 3,
					RotX: 0.1, RotY: 0.2, RotZ: 0.3,
					ScaleX: &ox, ScaleY: &oy, ScaleZ: &oz,
				},
				{
					ID: "rot_x", Mesh: "box",
					X: 1, Y: 2, PosZ: 3,
					RotX: 0.1, RotY: 0.2, RotZ: 0.3,
					ScaleX: &ox, ScaleY: &oy, ScaleZ: &oz,
				},
				{
					ID: "rot_xyz", Mesh: "box",
					X: 1, Y: 2, PosZ: 3,
					RotX: 0.1, RotY: 0.2, RotZ: 0.3,
				},
				{
					ID: "scale_xyz", Mesh: "box",
					X: 1, Y: 2, PosZ: 3,
					ScaleX: &ox, ScaleY: &oy, ScaleZ: &oz,
				},
				{
					ID: "scale_y", Mesh: "box",
					X: 1, Y: 2, PosZ: 3,
					ScaleX: &ox, ScaleY: &oy, ScaleZ: &oz,
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const cut = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: copy
    target: loc_y
    clips:
      - {start: 0s, duration: 1s, target: src, location: y, offset: [99, 5, -77]}
  - kind: copy
    target: rot_x
    clips:
      - {start: 0s, duration: 1s, target: src, rotation: x}
  - kind: copy
    target: rot_xyz
    clips:
      - {start: 0s, duration: 1s, target: src, rotation: xyz}
  - kind: copy
    target: scale_xyz
    clips:
      - {start: 0s, duration: 1s, target: src, scale: xyz}
  - kind: copy
    target: scale_y
    clips:
      - {start: 0s, duration: 1s, target: src, scale: y}
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)

	// location: y only — X and Z stay (1, 3), offset X=99 and Z=-77 have no effect, Y = 20 + 5 = 25.
	p, r, sc, ok := built.Objects["loc_y"].WorldMatrix().Decompose()
	if !ok {
		t.Fatal("loc_y decompose failed")
	}
	if !nearVec3(p, math3d.Vec3{X: 1, Y: 25, Z: 3}, 1e-4) {
		t.Fatalf("loc_y pos = %v, want (1, 25, 3)", p)
	}
	if rx, ry, rz := sceneEulerFromQuatTest(r); !nearAngleRad(rx, 0.1, 1e-3) || !nearAngleRad(ry, 0.2, 1e-3) || !nearAngleRad(rz, 0.3, 1e-3) {
		t.Fatalf("loc_y rot changed: (%v, %v, %v)", rx, ry, rz)
	}
	if !nearVec3(sc, math3d.Vec3{X: 0.5, Y: 0.6, Z: 0.7}, 1e-4) {
		t.Fatalf("loc_y scale changed: %v", sc)
	}

	// rotation: x only — pitch = 0.6, yaw = 0.2, roll = 0.3; pos and scale untouched.
	p, r, sc, _ = built.Objects["rot_x"].WorldMatrix().Decompose()
	if !nearVec3(p, math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-4) {
		t.Fatalf("rot_x pos changed: %v", p)
	}
	if rx, ry, rz := sceneEulerFromQuatTest(r); !nearAngleRad(rx, 0.6, 1e-3) || !nearAngleRad(ry, 0.2, 1e-3) || !nearAngleRad(rz, 0.3, 1e-3) {
		t.Fatalf("rot_x euler = (%v, %v, %v), want (0.6, 0.2, 0.3)", rx, ry, rz)
	}
	if !nearVec3(sc, math3d.Vec3{X: 0.5, Y: 0.6, Z: 0.7}, 1e-4) {
		t.Fatalf("rot_x scale changed: %v", sc)
	}

	// rotation: xyz — matches source world quaternion exactly.
	_, srcRot, _, _ := built.Objects["src"].WorldMatrix().Decompose()
	_, gotRot, _, _ := built.Objects["rot_xyz"].WorldMatrix().Decompose()
	if !nearQuat(gotRot, srcRot, 1e-4) {
		t.Fatalf("rot_xyz = %v, want %v", gotRot, srcRot)
	}

	// scale: xyz — matches (2, 3, 4), pos stays (1, 2, 3).
	p, _, sc, _ = built.Objects["scale_xyz"].WorldMatrix().Decompose()
	if !nearVec3(p, math3d.Vec3{X: 1, Y: 2, Z: 3}, 1e-4) || !nearVec3(sc, math3d.Vec3{X: 2, Y: 3, Z: 4}, 1e-4) {
		t.Fatalf("scale_xyz pos=%v scale=%v, want (1,2,3) / (2,3,4)", p, sc)
	}

	// scale: y — only Y changes to 3, X and Z stay 0.5 and 0.7.
	_, _, sc, _ = built.Objects["scale_y"].WorldMatrix().Decompose()
	if !nearVec3(sc, math3d.Vec3{X: 0.5, Y: 3, Z: 0.7}, 1e-4) {
		t.Fatalf("scale_y scale = %v, want (0.5, 3, 0.7)", sc)
	}
}

func TestTimelineCopyMixAdd(t *testing.T) {
	sx, sy, sz := float32(0.5), float32(1.0), float32(1.5)
	ox, oy, oz := float32(1.0), float32(2.0), float32(3.0)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "src", Mesh: "box",
					X: 2, Y: 3, PosZ: 4,
					RotX: 0.2, RotY: 0.5, RotZ: 0.1,
					ScaleX: &sx, ScaleY: &sy, ScaleZ: &sz,
				},
				{
					ID: "dst", Mesh: "box",
					X: 10, Y: 20, PosZ: 30,
					RotX: 0.3, RotY: 0.4, RotZ: -0.2,
					ScaleX: &ox, ScaleY: &oy, ScaleZ: &oz,
				},
				{
					ID: "dst_full_rot", Mesh: "box",
					RotY: 0.4,
				},
				{
					ID: "dst_half_scale", Mesh: "box",
					ScaleX: &ox, ScaleY: &oy, ScaleZ: &oz,
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const cut = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: copy
    target: dst
    clips:
      - start: 0s
        duration: 1s
        target: src
        location: xz
        rotation: "y"
        scale: xyz
        mix: add
        offset: [1, 100, -1]
  - kind: copy
    target: dst_full_rot
    clips:
      - start: 0s
        duration: 1s
        target: src
        rotation: xyz
        mix: add
  - kind: copy
    target: dst_half_scale
    clips:
      - start: 0s
        duration: 1s
        target: src
        scale: xyz
        mix: add
        influence: 0.5
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(500 * time.Millisecond)

	p, r, sc, ok := built.Objects["dst"].WorldMatrix().Decompose()
	if !ok {
		t.Fatal("dst decompose failed")
	}
	// X = 10 + 2 + 1 = 13; Y unchanged = 20 (offset 100 ignored); Z = 30 + 4 - 1 = 33.
	if !nearVec3(p, math3d.Vec3{X: 13, Y: 20, Z: 33}, 1e-4) {
		t.Fatalf("dst pos = %v, want (13, 20, 33)", p)
	}
	// rotY = 0.4 + 0.5 = 0.9; rotX = 0.3, rotZ = -0.2 unchanged.
	if rx, ry, rz := sceneEulerFromQuatTest(r); !nearAngleRad(rx, 0.3, 1e-3) || !nearAngleRad(ry, 0.9, 1e-3) || !nearAngleRad(rz, -0.2, 1e-3) {
		t.Fatalf("dst euler = (%v, %v, %v), want (0.3, 0.9, -0.2)", rx, ry, rz)
	}
	// Multiplicative scale add (1 is identity): (1*0.5, 2*1, 3*1.5) = (0.5, 2.0, 4.5).
	if !nearVec3(sc, math3d.Vec3{X: 0.5, Y: 2.0, Z: 4.5}, 1e-4) {
		t.Fatalf("dst scale = %v, want (0.5, 2, 4.5)", sc)
	}

	// Blended multiplicative scale add with influence 0.5: own * (1 + 0.5*(src - 1)) = (0.75, 2.0, 3.75).
	_, _, halfSc, ok := built.Objects["dst_half_scale"].WorldMatrix().Decompose()
	if !ok {
		t.Fatal("dst_half_scale decompose failed")
	}
	if !nearVec3(halfSc, math3d.Vec3{X: 0.75, Y: 2.0, Z: 3.75}, 1e-4) {
		t.Fatalf("dst_half_scale = %v, want (0.75, 2, 3.75)", halfSc)
	}

	// Full quaternion add: srcRot * curRot.
	_, srcRot, _, _ := built.Objects["src"].WorldMatrix().Decompose()
	wantFull := srcRot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.4)).Norm()
	_, gotFull, _, _ := built.Objects["dst_full_rot"].WorldMatrix().Decompose()
	if !nearQuat(gotFull, wantFull, 1e-4) {
		t.Fatalf("dst_full_rot = %v, want %v", gotFull, wantFull)
	}
}

func TestTimelineCopyParentedWorldSpace(t *testing.T) {
	parentScale := float32(2)
	srcParentScale := float32(1.5)
	srcLocalScale := float32(2)
	buildScene := func() *sceneformat.SceneDoc {
		return &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "src_parent", Mesh: "box",
						X: 5, Y: 1, PosZ: -3,
						RotY:   float32(math.Pi / 3),
						ScaleX: &srcParentScale, ScaleY: &srcParentScale, ScaleZ: &srcParentScale,
						Children: []sceneformat.ObjectDoc{
							{
								ID: "src", Mesh: "sphere",
								X: 2, Y: 0.5, PosZ: 1,
								RotX: 0.25, RotY: 0.7, RotZ: -0.15,
								ScaleX: &srcLocalScale, ScaleY: &srcLocalScale, ScaleZ: &srcLocalScale,
							},
						},
					},
					{
						ID: "dst_parent", Mesh: "box",
						X: -4, Y: 2, PosZ: 6,
						RotX: 0.3, RotY: float32(-math.Pi / 2), RotZ: 0.1,
						ScaleX: &parentScale, ScaleY: &parentScale, ScaleZ: &parentScale,
						Children: []sceneformat.ObjectDoc{
							{
								ID: "dst", Mesh: "sphere",
								X: 1, Y: -1, PosZ: 2,
							},
						},
					},
				},
			}},
		}
	}
	const cut = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: copy
    target: dst
    clips:
      - start: 0s
        duration: 1s
        target: src
        location: xyz
        rotation: xyz
        scale: xyz
        offset: [0.5, -0.25, 1]
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// Test 1: Built scene3d node hierarchy.
	docBuilt := buildScene()
	built, err := scenemodel.Build(docBuilt, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: docBuilt},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer (Built): %v", err)
	}
	tl.Seek(500 * time.Millisecond)

	srcPos, srcRot, srcScale, srcOK := built.Objects["src"].WorldMatrix().Decompose()
	dstPos, dstRot, dstScale, dstOK := built.Objects["dst"].WorldMatrix().Decompose()
	if !srcOK || !dstOK {
		t.Fatal("decompose failed")
	}
	wantPos := srcPos.Add(math3d.Vec3{X: 0.5, Y: -0.25, Z: 1})
	if !nearVec3(dstPos, wantPos, 1e-4) {
		t.Fatalf("parented dst world pos = %v, want %v", dstPos, wantPos)
	}
	if !nearQuat(dstRot, srcRot, 1e-4) {
		t.Fatalf("parented dst world rot = %v, want %v", dstRot, srcRot)
	}
	if !nearVec3(dstScale, srcScale, 1e-4) {
		t.Fatalf("parented dst world scale = %v, want %v", dstScale, srcScale)
	}

	// Test 2: SceneDoc-only path (without scenemodel.Build).
	docOnly := buildScene()
	tlDoc, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: docOnly})
	if err != nil {
		t.Fatalf("NewTimelinePlayer (Doc): %v", err)
	}
	tlDoc.Seek(500 * time.Millisecond)

	srcParentDoc := &docOnly.Layers[0].Objects[0]
	srcDoc := &srcParentDoc.Children[0]
	dstParentDoc := &docOnly.Layers[0].Objects[1]
	dstDoc := &dstParentDoc.Children[0]
	srcMat := sceneformat.ObjectLocalTransform3D(srcParentDoc).ToMat4().Mul(sceneformat.ObjectLocalTransform3D(srcDoc).ToMat4())
	dstMat := sceneformat.ObjectLocalTransform3D(dstParentDoc).ToMat4().Mul(sceneformat.ObjectLocalTransform3D(dstDoc).ToMat4())
	sPos, sRot, sScale, _ := srcMat.Decompose()
	dPos, dRot, dScale, _ := dstMat.Decompose()
	if !nearVec3(dPos, sPos.Add(math3d.Vec3{X: 0.5, Y: -0.25, Z: 1}), 1e-4) {
		t.Fatalf("doc-only dst world pos = %v, want %v", dPos, sPos.Add(math3d.Vec3{X: 0.5, Y: -0.25, Z: 1}))
	}
	if !nearQuat(dRot, sRot, 1e-4) {
		t.Fatalf("doc-only dst world rot = %v, want %v", dRot, sRot)
	}
	if !nearVec3(dScale, sScale, 1e-4) {
		t.Fatalf("doc-only dst world scale = %v, want %v", dScale, sScale)
	}
}

func TestTimelineCopyInfluenceEaseAndReset(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "src", Mesh: "box", X: 10, Y: 0, PosZ: 0},
				{ID: "dst", Mesh: "sphere", X: 2, Y: 1, PosZ: 0},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const cut = `version: 2
kind: timeline
length: 4s
tracks:
  - kind: actor
    target: dst
    clips:
      - start: 0s
        duration: 4s
        action: move3d
        fromPos: [0, 1, 0]
        toPos: [4, 1, 0]
  - kind: copy
    target: dst
    clips:
      - start: 1s
        duration: 2s
        target: src
        location: x
        influence: 0.5
        easeIn: 500ms
        easeOut: 500ms
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	// Before clip (0.5s): actor track puts dst at X=0.5.
	tl.Seek(500 * time.Millisecond)
	if got := built.Objects["dst"].Local.Pos.X; !(math.Abs(float64(got-0.5)) <= 1e-4) {
		t.Fatalf("at 0.5s dst.X = %v, want 0.5", got)
	}

	// Mid easeIn (1.25s): actor puts dst at X=1.25; easeWeight=0.5 * influence=0.5 => weight=0.25 toward 10.
	tl.Seek(1250 * time.Millisecond)
	want := float32(1.25 + (10-1.25)*0.25)
	if got := built.Objects["dst"].Local.Pos.X; !(math.Abs(float64(got-want)) <= 1e-4) {
		t.Fatalf("at 1.25s dst.X = %v, want %v", got, want)
	}

	// Plateau (2.0s): actor puts dst at X=2.0; weight=0.5 toward 10 => X=6.0.
	tl.Seek(2 * time.Second)
	if got := built.Objects["dst"].Local.Pos.X; !(math.Abs(float64(got-6.0)) <= 1e-4) {
		t.Fatalf("at 2.0s dst.X = %v, want 6.0", got)
	}

	// Mid easeOut (2.75s): actor puts dst at X=2.75; easeWeight=0.5 * influence=0.5 => weight=0.25 toward 10.
	tl.Seek(2750 * time.Millisecond)
	want = float32(2.75 + (10-2.75)*0.25)
	if got := built.Objects["dst"].Local.Pos.X; !(math.Abs(float64(got-want)) <= 1e-4) {
		t.Fatalf("at 2.75s dst.X = %v, want %v", got, want)
	}

	// After clip (3.5s): outside clip, dst keeps what actor track gives (X=3.5).
	tl.Seek(3500 * time.Millisecond)
	if got := built.Objects["dst"].Local.Pos.X; !(math.Abs(float64(got-3.5)) <= 1e-4) {
		t.Fatalf("at 3.5s dst.X = %v, want 3.5", got)
	}

	// Reset restores the scene-file transform (X=2, Y=1, Z=0).
	tl.Reset()
	if !nearVec3(built.Objects["dst"].Local.Pos, math3d.Vec3{X: 2, Y: 1, Z: 0}, 1e-4) {
		t.Fatalf("after Reset dst.Pos = %v, want (2, 1, 0)", built.Objects["dst"].Local.Pos)
	}
	if doc.Layers[0].Objects[1].X != 2 || doc.Layers[0].Objects[1].Y != 1 {
		t.Fatalf("after Reset doc dst = (%v, %v), want (2, 1)", doc.Layers[0].Objects[1].X, doc.Layers[0].Objects[1].Y)
	}
}

func TestTimelineCopySeekEqualsStepping(t *testing.T) {
	c, err := cutscene.Parse([]byte(cartLampCutsceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}

	// Step forward at 20ms increments and capture poses at sample timestamps.
	stepDoc := cartLampSceneDoc(0.2, -0.1)
	stepBuilt, err := scenemodel.Build(stepDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	stepTL, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: stepBuilt, Doc: stepDoc},
	})
	if err != nil {
		t.Fatal(err)
	}

	samples := []time.Duration{
		0,
		500 * time.Millisecond,
		1000 * time.Millisecond,
		1250 * time.Millisecond,
		1500 * time.Millisecond,
		2250 * time.Millisecond,
		3000 * time.Millisecond,
		3750 * time.Millisecond,
		4000 * time.Millisecond,
	}
	type pose struct {
		pos   math3d.Vec3
		rot   math3d.Quat
		scale math3d.Vec3
	}
	recorded := make(map[time.Duration]pose, len(samples))
	stepTL.Play()
	capture := func(at time.Duration) {
		p, r, s, _ := stepBuilt.Objects["lamp"].WorldMatrix().Decompose()
		recorded[at] = pose{pos: p, rot: r, scale: s}
	}
	capture(0)
	const dt = 50 * time.Millisecond
	for elapsed := dt; elapsed <= 4*time.Second; elapsed += dt {
		stepTL.Update(dt)
		if slices.Contains(samples, elapsed) {
			capture(elapsed)
		}
	}

	// Seek in scrambled order on a fresh player and verify exact agreement.
	seekDoc := cartLampSceneDoc(0.2, -0.1)
	seekBuilt, err := scenemodel.Build(seekDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	seekTL, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: seekBuilt, Doc: seekDoc},
	})
	if err != nil {
		t.Fatal(err)
	}
	order := []time.Duration{
		4000 * time.Millisecond,
		500 * time.Millisecond,
		3000 * time.Millisecond,
		1250 * time.Millisecond,
		2250 * time.Millisecond,
		0,
		3750 * time.Millisecond,
		1500 * time.Millisecond,
		1000 * time.Millisecond,
	}
	for _, at := range order {
		seekTL.Seek(at)
		p, r, s, ok := seekBuilt.Objects["lamp"].WorldMatrix().Decompose()
		if !ok {
			t.Fatalf("at %v: decompose failed", at)
		}
		want := recorded[at]
		if !nearVec3(p, want.pos, 1e-4) || !nearQuat(r, want.rot, 1e-4) || !nearVec3(s, want.scale, 1e-4) {
			t.Fatalf("Seek(%v) = (%v, %v, %v), stepped = (%v, %v, %v)", at, p, r, s, want.pos, want.rot, want.scale)
		}
	}
}

func TestTimelineCopyOrderingWithIKCameraAimAndChain(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "driver", Mesh: "box", X: 0, Y: 0, PosZ: 0},
				{ID: "mid", Mesh: "box", X: 0, Y: 5, PosZ: 0},
				{ID: "follower", Mesh: "sphere", X: 0, Y: 5, PosZ: 0},
				{ID: "turret", Mesh: "box", X: 0, Y: 0, PosZ: 5},
				{ID: "hat", Mesh: "box", X: -3, Y: 0, PosZ: 0},
				{
					ID: "upper", Mesh: "box", X: 0, Y: 0, PosZ: 0,
					Children: []sceneformat.ObjectDoc{
						{
							ID: "lower", Mesh: "box", Y: 1,
							Children: []sceneformat.ObjectDoc{
								{ID: "end", Mesh: "sphere", Y: 1},
							},
						},
					},
				},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	// Driver moves to (1, 1, 0). Track order:
	// 1. actor drives driver -> (1, 1, 0), and actor also drives follower (proving camera sees copy over actor!)
	// 2. copy: mid copies driver with offset (0, 0.2, 0) -> (1, 1.2, 0)
	// 3. copy: follower copies mid with offset (0, -0.2, 0) -> (1, 1, 0) (chained copy in file order)
	// 4. aim: turret aims at follower (sees follower's copied pose in same pass!)
	// 5. copy: hat copies turret's rotation (sees turret's aimed rotation in same pass!)
	// 6. ik: upper/lower/end reaches follower (sees follower's copied pose!)
	// 7. camera: shot at (0, 1, 6) targeting follower (sees follower's copied pose!)
	const cut = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: driver
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 0, 0], toPos: [1, 1, 0]}
  - kind: actor
    target: follower
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 5, 0], toPos: [-5, 5, 0]}
  - kind: copy
    target: mid
    clips:
      - {start: 0s, duration: 2s, target: driver, location: xyz, offset: [0, 0.2, 0]}
  - kind: copy
    target: follower
    clips:
      - {start: 0s, duration: 2s, target: mid, location: xyz, offset: [0, -0.2, 0]}
  - kind: aim
    target: turret
    clips:
      - {start: 0s, duration: 2s, target: follower}
  - kind: copy
    target: hat
    clips:
      - {start: 0s, duration: 2s, target: turret, rotation: xyz}
  - kind: ik
    upper: upper
    lower: lower
    end: end
    clips:
      - {start: 0s, duration: 2s, target: follower, pole: [0, 1, 2]}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: shot, pos: [0, 1, 6], target: follower}
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(2 * time.Second)

	// Chained copy: mid = (1, 1.2, 0), follower = (1, 1, 0).
	midPos := built.Objects["mid"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	followerPos := built.Objects["follower"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	if !nearVec3(midPos, math3d.Vec3{X: 1, Y: 1.2, Z: 0}, 1e-4) {
		t.Fatalf("mid pos = %v, want (1, 1.2, 0)", midPos)
	}
	if !nearVec3(followerPos, math3d.Vec3{X: 1, Y: 1, Z: 0}, 1e-4) {
		t.Fatalf("follower pos = %v, want (1, 1, 0)", followerPos)
	}

	// Aim saw follower at (1, 1, 0) and hat copied turret's aimed rotation in the same pass.
	_, turretRot, _, _ := built.Objects["turret"].WorldMatrix().Decompose()
	_, hatRot, _, _ := built.Objects["hat"].WorldMatrix().Decompose()
	wantTurretRot := math3d.LookRotation(followerPos.Sub(math3d.Vec3{Z: 5}), math3d.Vec3Up())
	if !nearQuat(turretRot, wantTurretRot, 1e-4) {
		t.Fatalf("turret rot = %v, want %v", turretRot, wantTurretRot)
	}
	if !nearQuat(hatRot, turretRot, 1e-4) {
		t.Fatalf("hat rot = %v, want turret rot %v", hatRot, turretRot)
	}

	// IK reached follower at (1, 1, 0) (distance sqrt(2) <= bone length 2).
	endPos := built.Objects["end"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	if !nearVec3(endPos, followerPos, 1e-3) {
		t.Fatalf("IK end pos = %v, want follower pos %v", endPos, followerPos)
	}

	// Camera at (0, 1, 6) looks toward follower at (1, 1, 0), not actor's (-5, 5, 0).
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	camFwd := cam.Rot.Norm().RotateVec3(math3d.Vec3Forward()).Norm()
	wantFwd := followerPos.Sub(math3d.Vec3{X: 0, Y: 1, Z: 6}).Norm()
	if !nearVec3(camFwd, wantFwd, 1e-3) {
		t.Fatalf("camera forward = %v, want %v", camFwd, wantFwd)
	}
}

func TestTimelineCopyParseRoundTripAndRefusals(t *testing.T) {
	if !cutscene.IsBuiltinTrackKind(cutscene.TrackCopy) || !slices.Contains(cutscene.TrackKinds(), cutscene.TrackCopy) {
		t.Fatalf("TrackCopy missing from built-in track kinds: %v", cutscene.TrackKinds())
	}

	const doc = `# yaml-language-server: $schema=https://nsgo.games/schemas/cutscene.v2.json
version: 2
kind: timeline
scene: scenes/cart.scene.yaml
length: 4s
tracks:
  - id: lamp_rides_cart
    kind: copy
    target: lamp
    clips:
      - id: ride
        start: 1s
        duration: 3s
        target: cart
        location: xz
        rotation: "y"
        scale: xyz
        mix: add
        influence: 0.75
        offset: [0, 1.5, 0]
        easeIn: 500ms
        easeOut: 250ms
`
	c, err := cutscene.Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cl := c.Tracks[0].Clips[0]
	if c.Tracks[0].Kind != cutscene.TrackCopy || c.Tracks[0].Target != "lamp" || cl.Target != "cart" || cl.Location != "xz" || cl.Rotation != "y" || cl.Scale != "xyz" || cl.Mix != "add" || cl.Influence == nil || *cl.Influence != 0.75 {
		t.Fatalf("parsed track = %+v", c.Tracks[0])
	}
	out, err := cutscene.Encode(c)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if string(out) != doc {
		t.Fatalf("round trip changed the file:\n%s\nwant:\n%s", out, doc)
	}

	const head = "version: 2\nkind: timeline\nlength: 2s\ntracks:\n"
	for _, tc := range []struct {
		name      string
		tracks    string
		wantField string
	}{
		{
			"missing track target",
			"  - kind: copy\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: xyz}\n",
			"tracks[0].target",
		},
		{
			"missing clip target",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, location: xyz}\n",
			"tracks[0].clips[0].target",
		},
		{
			"self source",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: lamp, location: xyz}\n",
			"tracks[0].clips[0].target",
		},
		{
			"empty channels",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart}\n",
			"tracks[0].clips[0]",
		},
		{
			"explicit empty channels",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: \"\", rotation: \"\", scale: \"\"}\n",
			"tracks[0].clips[0]",
		},
		{
			"bad location axis letter",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: w}\n",
			"tracks[0].clips[0].location",
		},
		{
			"duplicate location axis",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: xx}\n",
			"tracks[0].clips[0].location",
		},
		{
			"uppercase rotation axis",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, rotation: Y}\n",
			"tracks[0].clips[0].rotation",
		},
		{
			"bad scale axis",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, scale: xyx}\n",
			"tracks[0].clips[0].scale",
		},
		{
			"unknown mix",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, mix: multiply}\n",
			"tracks[0].clips[0].mix",
		},
		{
			"zero influence",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, influence: 0}\n",
			"tracks[0].clips[0].influence",
		},
		{
			"negative influence",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, influence: -0.5}\n",
			"tracks[0].clips[0].influence",
		},
		{
			"influence above 1",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, influence: 1.5}\n",
			"tracks[0].clips[0].influence",
		},
		{
			"non-finite influence nan",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, influence: .nan}\n",
			"tracks[0].clips[0].influence",
		},
		{
			"non-finite influence inf",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, influence: .inf}\n",
			"tracks[0].clips[0].influence",
		},
		{
			"offset without location",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, rotation: y, offset: [0, 1, 0]}\n",
			"tracks[0].clips[0].offset",
		},
		{
			"hold refused",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, hold: true}\n",
			"tracks[0].clips[0].hold",
		},
		{
			"ease exceeds duration",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, easeIn: 700ms, easeOut: 700ms}\n",
			"tracks[0].clips[0].easeOut",
		},
		{
			"mixed with 2D action",
			"  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: walk, toX: 1}\n  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x}\n",
			"tracks[1].kind",
		},
		{
			"foreign field on copy clip",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, fov: 50}\n",
			"tracks[0].clips[0]",
		},
		{
			"copy field on actor clip",
			"  - kind: actor\n    target: cart\n    clips:\n      - {start: 0s, duration: 1s, action: move3d, toPos: [1, 0, 0], location: x}\n",
			"tracks[0].clips[0]",
		},
		{
			"copy field on ik clip",
			"  - kind: ik\n    upper: a\n    lower: b\n    end: c\n    clips:\n      - {start: 0s, duration: 1s, target: goal, pole: [0, 1, 0], mix: add}\n",
			"tracks[0].clips[0]",
		},
		{
			"copy field on aim clip",
			"  - kind: aim\n    target: turret\n    clips:\n      - {start: 0s, duration: 1s, target: goal, influence: 0.5}\n",
			"tracks[0].clips[0]",
		},
		{
			"parent field on copy clip",
			"  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x, parent: cart}\n",
			"tracks[0].clips[0]",
		},
		{
			"copy field on parent clip",
			"  - kind: parent\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, parent: cart, location: x}\n",
			"tracks[0].clips[0]",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.tracks)
			_, err := cutscene.Parse(data)
			if err == nil {
				t.Fatalf("Parse accepted %s", tc.name)
			}
			loaderrtest.ExpectField(t, err, "", data, tc.wantField)
		})
	}
}

func TestTimelineCopyPlayerRefusals(t *testing.T) {
	parentDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "lamp", Mesh: "sphere",
					Children: []sceneformat.ObjectDoc{
						{ID: "shade", Mesh: "box"},
					},
				},
				{ID: "cart", Mesh: "box"},
			},
		}},
	}
	built, err := scenemodel.Build(parentDoc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}

	assertFieldErr := func(t *testing.T, err error, wantField string) {
		t.Helper()
		if err == nil {
			t.Fatalf("expected error at %q, got nil", wantField)
		}
		var fe *cutscene.TimelineFieldError
		if !errors.As(err, &fe) {
			t.Fatalf("expected *TimelineFieldError, got %T (%v)", err, err)
		}
		if fe.Field != wantField {
			t.Fatalf("field = %q, want %q (err: %v)", fe.Field, wantField, err)
		}
	}

	for _, tc := range []struct {
		name      string
		yaml      string
		wantField string
	}{
		{
			"missing constrained object",
			"version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: copy\n    target: ghost\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x}\n",
			"tracks[0].target",
		},
		{
			"missing source object",
			"version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: ghost, location: x}\n",
			"tracks[0].clips[0].target",
		},
		{
			"descendant source",
			"version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: shade, location: x}\n",
			"tracks[0].clips[0].target",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, err := cutscene.Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			_, err = cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
				Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: parentDoc},
			})
			assertFieldErr(t, err, tc.wantField)
		})
	}

	// 2D scene refusal and pre-v4 scene refusal.
	validCopy, err := cutscene.Parse([]byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: copy\n    target: lamp\n    clips:\n      - {start: 0s, duration: 1s, target: cart, location: x}\n"))
	if err != nil {
		t.Fatal(err)
	}
	doc2D := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "lamp", X: 1}, {ID: "cart", X: 2}},
		}},
	}
	_, err = cutscene.NewTimelinePlayer(validCopy, cutscene.TimelineTarget{Doc: doc2D})
	assertFieldErr(t, err, "tracks[0].kind")

	docV3 := &sceneformat.SceneDoc{
		Version: 3,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "lamp"}, {ID: "cart"}},
		}},
	}
	_, err = cutscene.NewTimelinePlayer(validCopy, cutscene.TimelineTarget{Doc: docV3})
	assertFieldErr(t, err, "tracks[0].kind")
}

func TestTimelineCopyDocTarget(t *testing.T) {
	doc := cartLampSceneDoc(0, 0)
	c, err := cutscene.Parse([]byte(cartLampCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Doc: doc})
	if err != nil {
		t.Fatal(err)
	}
	findObj := func(id string) *sceneformat.ObjectDoc {
		for i := range doc.Layers[0].Objects {
			if doc.Layers[0].Objects[i].ID == id {
				return &doc.Layers[0].Objects[i]
			}
		}
		t.Fatalf("missing object %q", id)
		return nil
	}
	tl.Seek(3 * time.Second)
	cart := findObj("cart")
	lamp := findObj("lamp")
	wantPos := math3d.Vec3{X: cart.X, Y: cart.Y + 1.5, Z: cart.PosZ}
	gotPos := math3d.Vec3{X: lamp.X, Y: lamp.Y, Z: lamp.PosZ}
	if !nearVec3(gotPos, wantPos, 1e-4) {
		t.Fatalf("doc-only lamp pos at 3s = %v, want %v", gotPos, wantPos)
	}
	_, cartYaw, _ := sceneEulerFromQuatTest(sceneformat.ObjectLocalTransform3D(cart).Rot)
	lampPitch, lampYaw, lampRoll := sceneEulerFromQuatTest(sceneformat.ObjectLocalTransform3D(lamp).Rot)
	if !nearAngleRad(lampYaw, cartYaw, 1e-3) || !nearAngleRad(lampPitch, 0, 1e-3) || !nearAngleRad(lampRoll, 0, 1e-3) {
		t.Fatalf("doc-only lamp euler at 3s = (%v,%v,%v), want (0,%v,0)", lampPitch, lampYaw, lampRoll, cartYaw)
	}
	tl.Seek(0)
	if !nearVec3(math3d.Vec3{X: lamp.X, Y: lamp.Y, Z: lamp.PosZ}, math3d.Vec3{X: 3, Y: 2, Z: 0}, 1e-4) {
		t.Fatalf("doc-only lamp pos at 0s = (%v,%v,%v), want (3,2,0)", lamp.X, lamp.Y, lamp.PosZ)
	}
	tl.Reset()
	if !nearVec3(math3d.Vec3{X: lamp.X, Y: lamp.Y, Z: lamp.PosZ}, math3d.Vec3{X: 3, Y: 2, Z: 0}, 1e-4) {
		t.Fatalf("doc-only lamp pos after Reset = (%v,%v,%v), want (3,2,0)", lamp.X, lamp.Y, lamp.PosZ)
	}
}

func TestTimelineCopyWithParentTrack(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "hand", Mesh: "sphere", X: 0, Y: 1, PosZ: 0},
				{ID: "cup", Mesh: "cylinder", X: 1, Y: 1, PosZ: 0},
				{ID: "shadow", Mesh: "box", X: -5, Y: 0, PosZ: -5},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const cut = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: hand
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 1, 0], toPos: [4, 3, 2]}
  - kind: parent
    target: cup
    clips:
      - {start: 0s, duration: 2s, parent: hand, keepWorld: true}
  - kind: copy
    target: shadow
    clips:
      - {start: 0s, duration: 2s, target: cup, location: xz}
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatal(err)
	}
	// At t=1s, hand is at (2, 2, 1), so cup (keepWorld offset (+1,0,0)) is at (3, 2, 1), and shadow follows cup's X/Z keeping Y=0.
	tl.Seek(1 * time.Second)
	cupPos := built.Objects["cup"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	shadowPos := built.Objects["shadow"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	if !nearVec3(cupPos, math3d.Vec3{X: 3, Y: 2, Z: 1}, 1e-4) {
		t.Fatalf("cup pos at 1s = %v, want (3, 2, 1)", cupPos)
	}
	if !nearVec3(shadowPos, math3d.Vec3{X: 3, Y: 0, Z: 1}, 1e-4) {
		t.Fatalf("shadow pos at 1s = %v, want (3, 0, 1)", shadowPos)
	}
	// Seeking back and forth matches stepped pose.
	tl.Seek(2 * time.Second)
	tl.Seek(1 * time.Second)
	shadowPosAgain := built.Objects["shadow"].WorldMatrix().TransformPoint(math3d.Vec3Zero())
	if !nearVec3(shadowPosAgain, shadowPos, 1e-4) {
		t.Fatalf("shadow pos after backward Seek = %v, want %v", shadowPosAgain, shadowPos)
	}
}

func TestTimelineCopyCameraMoveTarget(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "cart", Mesh: "box", X: 0, Y: 0, PosZ: 0},
				{ID: "lamp", Mesh: "sphere", X: -10, Y: 0, PosZ: 0},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const cut = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: actor
    target: cart
    clips:
      - {start: 0s, duration: 2s, action: move3d, fromPos: [0, 0, 0], toPos: [10, 0, 0]}
  - kind: copy
    target: lamp
    clips:
      - {start: 0s, duration: 2s, target: cart, location: xyz, offset: [0, 2, 0]}
  - kind: camera
    clips:
      - {start: 0s, duration: 2s, action: move, fromPos: [0, 2, 10], toPos: [10, 2, 10], target: lamp}
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatal(err)
	}
	// At t=1s, startCam looks from (0,2,10) at lamp(0s)=(0,2,0) (forward -Z), and endCam looks from (10,2,10) at lamp(1s)=(5,2,0); both depend on lamp's copied pose at start=0s and now=1s.
	tl.Seek(1 * time.Second)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	var startCam, endCam scene3d.Camera
	startCam.Pos = math3d.Vec3{X: 0, Y: 2, Z: 10}
	startCam.LookAt(math3d.Vec3{X: 0, Y: 2, Z: 0}, math3d.Vec3Up())
	endCam.Pos = math3d.Vec3{X: 10, Y: 2, Z: 10}
	endCam.LookAt(math3d.Vec3{X: 5, Y: 2, Z: 0}, math3d.Vec3Up())
	wantCam := startCam.Lerp(&endCam, 0.5)
	if !nearQuat(cam.Rot, wantCam.Rot, 1e-4) {
		t.Fatalf("camera rot at 1s = %v, want %v", cam.Rot, wantCam.Rot)
	}
}

func TestTimelineCopyShearedParentSkipsRotScale(t *testing.T) {
	sx, sy, sz := float32(3), float32(1), float32(1)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID: "shear_root", Mesh: "box",
					ScaleX: &sx, ScaleY: &sy, ScaleZ: &sz,
					Children: []sceneformat.ObjectDoc{
						{
							ID: "src", Mesh: "box",
							X: 2, Y: 1, PosZ: 0,
							RotY: math.Pi / 4, // rotated under non-uniform scale -> sheared world matrix
						},
					},
				},
				{ID: "dst", Mesh: "box", X: -1, Y: 0, PosZ: 0, RotY: 0.3},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	const cut = `version: 2
kind: timeline
length: 1s
tracks:
  - kind: copy
    target: dst
    clips:
      - {start: 0s, duration: 1s, target: src, location: xyz, rotation: xyz, scale: xyz}
`
	c, err := cutscene.Parse([]byte(cut))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatal(err)
	}
	tl.Seek(500 * time.Millisecond)
	p, r, sc, ok := built.Objects["dst"].WorldMatrix().Decompose()
	if !ok {
		t.Fatal("dst decompose failed")
	}
	// Location still copies exact world translation (2*3, 1, 0) = (6, 1, 0), while rotation and scale stay untouched because src's world matrix is sheared.
	if !nearVec3(p, math3d.Vec3{X: 6, Y: 1, Z: 0}, 1e-4) {
		t.Fatalf("dst pos = %v, want (6, 1, 0)", p)
	}
	wantRot := math3d.QuatFromAxisAngle(math3d.Vec3Up(), 0.3)
	if !nearQuat(r, wantRot, 1e-4) {
		t.Fatalf("dst rot = %v, want unchanged %v", r, wantRot)
	}
	if !nearVec3(sc, math3d.Vec3{X: 1, Y: 1, Z: 1}, 1e-4) {
		t.Fatalf("dst scale = %v, want unchanged (1, 1, 1)", sc)
	}
}

// TestTimelineCopyGolden renders #3247's cart-and-lamp repro at mid-clip (t = 2.5s) through scenemodel.Renderer on the software GPU and compares the frame against testdata/golden/copy3d.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestTimelineCopyGolden(t *testing.T) {
	const (
		width  = 160
		height = 100
	)
	doc := cartLampSceneDoc(0, 0)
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
	c, err := cutscene.Parse([]byte(cartLampCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	tl, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Doc: doc, Aspect: float32(width) / float32(height)},
	})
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
	tl.Seek(2500 * time.Millisecond)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	if _, err := r.Prepare(&cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "copy3d.golden",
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
	assertGolden3D(t, gametest.GoldenPath("", "copy3d"), img)
}
