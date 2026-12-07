package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"math"
	"slices"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

const skinLegSceneYAML = `version: 4
name: Leg
layers:
  - name: main
    objects:
      - id: cam
        x: 1.2
        "y": 0.7
        posZ: 1.6
        rotY: 0.6
        rotX: -0.15
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          shadows: true
      - id: ground
        scaleX: 2
        scaleZ: 2
        mesh: plane
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
            children:
              - id: ankle
                "y": -0.38
      - id: leg
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin:
          joints: [hip, knee, ankle]
`

func TestSkinMaxJointsMatchesRender3D(t *testing.T) {
	if sceneformat.MaxSkinJoints != render3d.MaxSkinJoints {
		t.Fatalf("sceneformat.MaxSkinJoints (%d) != render3d.MaxSkinJoints (%d)", sceneformat.MaxSkinJoints, render3d.MaxSkinJoints)
	}
}

func TestSkinEnvelopeWeightsAndDeterminism(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(skinLegSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built1, err := scenemodel.Build(doc, scene3d.NewNode("root1"), nil)
	if err != nil {
		t.Fatalf("Build 1: %v", err)
	}
	built2, err := scenemodel.Build(doc, scene3d.NewNode("root2"), nil)
	if err != nil {
		t.Fatalf("Build 2: %v", err)
	}

	if len(built1.Skins) != 1 {
		t.Fatalf("len(Built.Skins) = %d, want 1", len(built1.Skins))
	}
	skin := built1.Skins[0]
	if skin.Object != "leg" || len(skin.Joints) != 3 || len(skin.InverseBind) != 3 || skin.Drawable == nil || len(skin.Drawable.Parts) != 1 || !skin.WorldSpace {
		t.Fatalf("unexpected Skin metadata: object=%q joints=%d ibm=%d drawable=%v worldSpace=%v", skin.Object, len(skin.Joints), len(skin.InverseBind), skin.Drawable != nil, skin.WorldSpace)
	}
	sm := skin.PartSkinnedMesh(0)
	// Subdivided capsule has more vertices than the unsubdivided 1-span capsule.
	plainCaps, _ := scenemodel.PrimitiveMesh(sceneformat.MeshCapsule)
	if len(sm.Positions) <= len(plainCaps.Positions) {
		t.Fatalf("skinned capsule vertex count = %d, want > %d (subdivided)", len(sm.Positions), len(plainCaps.Positions))
	}

	// Verify weights sum to 1, every vertex has >= 1 positive weight, and vertices near hip, knee and ankle map to the expected joints.
	var hipHits, kneeHits, shinHits, ankleHits int
	for i, pos := range sm.Positions {
		w := sm.Weights[i]
		j := sm.Joints[i]
		sum := w.X + w.Y + w.Z + w.W
		if math.Abs(float64(sum-1)) > 1e-4 {
			t.Fatalf("vertex %d weights sum = %g, want 1 (%v)", i, sum, w)
		}
		if w.X <= 0 && w.Y <= 0 && w.Z <= 0 && w.W <= 0 {
			t.Fatalf("vertex %d has no positive weight", i)
		}
		weightFor := func(joint uint16) float32 {
			var acc float32
			ws := [4]float32{w.X, w.Y, w.Z, w.W}
			for k := range 4 {
				if j[k] == joint {
					acc += ws[k]
				}
			}
			return acc
		}
		switch {
		case pos.Y > 0.90:
			hipHits++
			if weightFor(0) < 0.9 {
				t.Errorf("vertex %d near hip (y=%.3f): hip weight = %.3f, want >= 0.9 (joints=%v weights=%v)", i, pos.Y, weightFor(0), j, w)
			}
		case math.Abs(float64(pos.Y-0.62)) < 0.03:
			kneeHits++
			if weightFor(0) <= 0.1 || weightFor(1) <= 0.1 {
				t.Errorf("vertex %d near knee (y=%.3f): hip=%.3f knee=%.3f, want both > 0.1", i, pos.Y, weightFor(0), weightFor(1))
			}
		case pos.Y > 0.36 && pos.Y < 0.48:
			shinHits++
			if weightFor(1) < 0.8 {
				t.Errorf("vertex %d on shin (y=%.3f): knee weight = %.3f, want >= 0.8", i, pos.Y, weightFor(1))
			}
		case pos.Y < 0.25:
			ankleHits++
			if weightFor(2) < 0.4 {
				t.Errorf("vertex %d near ankle (y=%.3f): ankle weight = %.3f, want >= 0.4 (joints=%v weights=%v)", i, pos.Y, weightFor(2), j, w)
			}
		}
	}
	if hipHits == 0 || kneeHits == 0 || shinHits == 0 || ankleHits == 0 {
		t.Fatalf("expected vertices in every region: hip=%d knee=%d shin=%d ankle=%d", hipHits, kneeHits, shinHits, ankleHits)
	}

	// Two builds of the same document must produce byte-identical vertex data.
	b1 := sm.AppendVertexData(nil)
	b2 := built2.Skins[0].PartSkinnedMesh(0).AppendVertexData(nil)
	if !bytes.Equal(b1, b2) {
		t.Fatal("two builds of the same skinned document produced different vertex data")
	}
}

func TestSkinFallbackWeightsAndTieBreaking(t *testing.T) {
	// Explicit tiny radius forces every vertex outside the smooth envelope into the inverse-square fallback; symmetric joints test deterministic list-order tie-breaking.
	raw := `version: 4
layers:
  - name: main
    objects:
      - id: j_left
        x: -2
      - id: j_right
        x: 2
      - id: box
        mesh: box
        skin:
          joints: [j_left, j_right]
          radius: 0.01
          subdivisions: 2
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sm := built.Skins[0].PartSkinnedMesh(0)
	for i, w := range sm.Weights {
		sum := w.X + w.Y + w.Z + w.W
		if math.Abs(float64(sum-1)) > 1e-4 {
			t.Fatalf("vertex %d fallback weight sum = %g, want 1", i, sum)
		}
		if sm.Positions[i].X < 0 && sm.Joints[i][0] != 0 {
			t.Errorf("left vertex %d dominant joint = %d, want 0", i, sm.Joints[i][0])
		}
		if sm.Positions[i].X > 0 && sm.Joints[i][0] != 1 {
			t.Errorf("right vertex %d dominant joint = %d, want 1", i, sm.Joints[i][0])
		}
	}
}

func TestSkinCSGCombinerAndRestTransformBaked(t *testing.T) {
	raw := `version: 4
layers:
  - name: main
    objects:
      - id: root_j
        "y": 0.5
        children:
          - id: tip_j
            "y": -1
      - id: solid
        csg: {}
        skin:
          joints: [root_j, tip_j]
        children:
          - id: a
            "y": 0.25
            csg:
              shape: box
              size: [0.3, 0.5, 0.3]
          - id: b
            "y": -0.25
            csg:
              shape: cylinder
              radius: 0.15
              height: 0.5
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Skins) != 1 || built.Skins[0].Drawable == nil || len(built.Skins[0].Drawable.Parts) == 0 {
		t.Fatalf("expected skinned CSG drawable, got %d skins", len(built.Skins))
	}
	skin := built.Skins[0]
	before := skin.WorldBounds(nil)

	// Moving the skinned object's own node afterwards must not move its vertices (baked rest transform).
	built.Objects["solid"].SetPosition(math3d.Vec3{X: 10, Y: 5, Z: 0})
	afterObjMove := skin.WorldBounds(nil)
	if before != afterObjMove {
		t.Fatalf("moving skinned object changed skin WorldBounds from %v to %v", before, afterObjMove)
	}

	// Moving the joint moves the skinned bounds.
	built.Objects["root_j"].SetPosition(math3d.Vec3{X: 3, Y: 0.5, Z: 0})
	afterJointMove := skin.WorldBounds(nil)
	if math.Abs(float64(afterJointMove.Center().X-(before.Center().X+3))) > 1e-3 {
		t.Fatalf("after moving joint by +3 X, skin center = %v, want x=%.3f", afterJointMove.Center(), before.Center().X+3)
	}
}

func TestSkinSingularJointLeavesParentUntouched(t *testing.T) {
	zero := float32(0)
	doc := &sceneformat.SceneDoc{
		Version: 4,
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "bad_joint", ScaleX: &zero},
				{ID: "leg", Mesh: "capsule", Skin: &sceneformat.SkinDoc{Joints: []string{"bad_joint"}}},
			},
		}},
	}
	parent := scene3d.NewNode("root")
	_, err := scenemodel.Build(doc, parent, nil)
	if err == nil {
		t.Fatal("expected Build to fail for singular joint transform")
	}
	var fe *sceneformat.FieldError
	if !errors.As(err, &fe) || !slices.Equal(fe.Path, []string{"layers", "0", "objects", "1", "skin", "joints", "0"}) {
		t.Fatalf("expected located FieldError at skin.joints.0, got %v", err)
	}
	if len(parent.Children()) != 0 {
		t.Fatalf("parent modified on Build error: %d children", len(parent.Children()))
	}
}

func renderBuiltFrame(t *testing.T, built *scenemodel.Built, r *scenemodel.Renderer, sr *gpu.SoftwareRenderer, w, h int) *image.RGBA {
	t.Helper()
	cam, ok := built.ActiveCamera(float32(w) / float32(h))
	if !ok {
		t.Fatal("no active camera")
	}
	r.SetViewport(float32(w), float32(h))
	if _, err := r.PrepareScene(cam); err != nil {
		t.Fatalf("PrepareScene: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	r.RecordShadows(enc)
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: r.ClearColor(core.RGB(0x000000))}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	if pass == nil {
		t.Fatal("BeginRenderPass returned nil")
	}
	r.DrawSky(pass)
	r.Draw(pass)
	pass.End()
	sr.Device().Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func TestSkinRestPosePixelIdenticalToUnskinned(t *testing.T) {
	// Compare skinned vs unskinned at rest pose (including non-identity joint rest rotations and translations, which inverse bind matrices must cancel).
	for _, tc := range []struct {
		name string
		body string
	}{
		{
			name: "sphere_with_rotated_joints",
			body: `      - id: subject
        x: 0.1
        "y": 0.6
        scaleX: 0.4
        scaleY: 0.4
        scaleZ: 0.4
        mesh: sphere`,
		},
		{
			name: "box",
			body: `      - id: subject
        "y": 0.6
        rotY: 0.35
        scaleX: 0.3
        scaleY: 0.6
        scaleZ: 0.3
        mesh: box`,
		},
		{
			name: "csg_box",
			body: `      - id: subject
        "y": 0.6
        csg:
          shape: box
          size: [0.3, 0.6, 0.3]`,
		},
		{
			name: "capsule",
			body: `      - id: subject
        "y": 0.6
        scaleX: 0.2
        scaleY: 0.2
        scaleZ: 0.2
        mesh: capsule`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := `version: 4
layers:
  - name: main
    objects:
      - id: cam
        x: 1.1
        "y": 0.8
        posZ: 1.8
        rotY: 0.55
        rotX: -0.15
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
          shadows: true
      - id: ground
        scaleX: 2
        scaleZ: 2
        mesh: plane
      - id: hip
        "y": 1
        rotZ: 0.25
        children:
          - id: knee
            "y": -0.4
            rotX: -0.2
            children:
              - id: ankle
                "y": -0.4
` + tc.body + "\n"
			skinnedYAML := base + "        skin:\n          joints: [hip, knee, ankle]\n"

			unskinnedDoc, err := sceneformat.Parse([]byte(base))
			if err != nil {
				t.Fatalf("Parse unskinned: %v", err)
			}
			skinnedDoc, err := sceneformat.Parse([]byte(skinnedYAML))
			if err != nil {
				t.Fatalf("Parse skinned: %v", err)
			}
			imgPlain, err := scenemodel.RenderImage(unskinnedDoc, nil, scenemodel.RenderImageOptions{Width: 120, Height: 90})
			if err != nil {
				t.Fatalf("RenderImage unskinned: %v", err)
			}
			imgSkinned, err := scenemodel.RenderImage(skinnedDoc, nil, scenemodel.RenderImageOptions{Width: 120, Height: 90})
			if err != nil {
				t.Fatalf("RenderImage skinned: %v", err)
			}
			if !bytes.Equal(imgPlain.Pix, imgSkinned.Pix) {
				diff := countDifferentPixels(imgPlain, imgSkinned)
				t.Fatalf("%s: rest-pose skinned render differs from unskinned by %d pixels", tc.name, diff)
			}
		})
	}
}

func TestSkinKneeRotationDeformsMeshAndShadow(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(skinLegSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 160, 120
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	restImg := renderBuiltFrame(t, built, r, sr, w, h)

	// Rotate the knee joint by 75 degrees around Z so the lower leg swings forward/sideways.
	built.Objects["knee"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.3))
	bentImg := renderBuiltFrame(t, built, r, sr, w, h)

	diff := countDifferentPixels(restImg, bentImg)
	if diff < 50 {
		t.Fatalf("rotating knee changed only %d pixels, want visible deformation and shadow shift", diff)
	}

	// Render again without shadow casting on leg to confirm the bent leg casts a shadow on the ground that differs from rest.
	built.Drawables[1].Shadow = render3d.ShadowOff // ground is drawable 0, leg is drawable 1
	noShadowBent := renderBuiltFrame(t, built, r, sr, w, h)
	shadowDiff := countDifferentPixels(bentImg, noShadowBent)
	if shadowDiff < 15 {
		t.Fatalf("bent leg shadow changed only %d pixels, want visible bent shadow on ground", shadowDiff)
	}
}

func TestSkinCullingAndPickingBoundsFollowPose(t *testing.T) {
	// Camera looks strictly at X in [0.4, 1.4], Y in [0.4, 1.2], Z around 0; the rest leg at X in [-0.04, 0.04] is outside the frustum, and rotating hip by +80 deg around Z swings the leg into view.
	raw := `version: 4
layers:
  - name: main
    objects:
      - id: cam
        x: 0.85
        "y": 0.9
        posZ: 1.5
        camera:
          fov: 25
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        light:
          kind: directional
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
            children:
              - id: ankle
                "y": -0.38
      - id: leg
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin:
          joints: [hip, knee, ankle]
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	for _, pickColliders := range []bool{false, true} {
		name := "localBounds"
		if pickColliders {
			name = "meshCollider"
		}
		t.Run(name, func(t *testing.T) {
			scene := scene3d.NewScene()
			built, err := scenemodel.BuildWith(doc, scene.Root(), nil, scenemodel.BuildOptions{PickColliders: pickColliders})
			if err != nil {
				t.Fatalf("BuildWith: %v", err)
			}
			const w, h = 120, 90
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			t.Cleanup(sr.Close)
			r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
			if err != nil {
				t.Fatalf("NewRenderer: %v", err)
			}
			t.Cleanup(func() { _ = r.Close() })

			cam, _ := built.ActiveCamera(float32(w) / float32(h))
			r.SetViewport(float32(w), float32(h))

			// At rest pose, leg is outside the camera frustum and must be culled.
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene rest: %v", err)
			}
			if got := len(r.Plan().Opaque); got != 0 {
				t.Fatalf("rest pose opaque draws = %d, want 0 (outside frustum)", got)
			}

			// Swing hip +90 deg around Z so leg extends horizontally along +X from (0,1,0) to (0.76,1,0) into the frustum.
			built.Objects["hip"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, math.Pi/2))
			if _, err := r.PrepareScene(cam); err != nil {
				t.Fatalf("PrepareScene posed: %v", err)
			}
			if got := len(r.Plan().Opaque); got != 1 {
				t.Fatalf("posed opaque draws = %d, want 1 (bent into frustum, must not be culled)", got)
			}

			// Raycast at (0.6, 1.0, 0) — well outside rest X [-0.04, 0.04] — must hit leg!
			ray := math3d.Ray{Origin: math3d.Vec3{X: 0.6, Y: 1.0, Z: 2.0}, Dir: math3d.Vec3{Z: -1}}
			hit, ok := scene.RaycastFirst(ray, scene3d.LayerAll)
			if !ok || hit.Node != built.Objects["leg"] {
				t.Fatalf("RaycastFirst at posed leg = (%+v, %v), want hit on leg", hit, ok)
			}

			// Built.WorldBounds and Built.AppendDrawItems must also reflect the posed bounds.
			wb, ok := built.WorldBounds()
			if !ok || wb.Max.X < 0.7 {
				t.Fatalf("Built.WorldBounds = %v (ok=%v), want Max.X >= 0.7", wb, ok)
			}
			items := built.AppendDrawItems(nil)
			if len(items) != 1 || items[0].WorldBounds.Max.X < 0.7 {
				t.Fatalf("AppendDrawItems WorldBounds = %+v, want Max.X >= 0.7", items)
			}
		})
	}
}

func TestSkinDrawsInsideFogVolume(t *testing.T) {
	raw := `version: 4
layers:
  - name: main
    objects:
      - id: cam
        x: 1.2
        "y": 0.7
        posZ: 1.6
        rotY: 0.6
        rotX: -0.15
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        rotY: 0.4
        light:
          kind: directional
      - id: mist
        "y": 0.6
        scaleX: 2.5
        scaleY: 2.5
        scaleZ: 2.5
        fogVolume:
          shape: box
          density: 0.6
          color: "#90b0d0"
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
            children:
              - id: ankle
                "y": -0.38
      - id: leg
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin:
          joints: [hip, knee, ankle]
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	const w, h = 120, 90
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	restImg := renderBuiltFrame(t, built, r, sr, w, h)
	built.Objects["knee"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2))
	bentImg := renderBuiltFrame(t, built, r, sr, w, h)
	if diff := countDifferentPixels(restImg, bentImg); diff < 40 {
		t.Fatalf("skinned object inside fog volume changed only %d pixels when bent, want visible draw", diff)
	}
}

func TestSkinRenderImageAndFrameReuseDeterminism(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(skinLegSceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	const w, h = 120, 90

	// 1. RenderImage repeated calls produce identical pixels.
	ri1, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage 1: %v", err)
	}
	ri2, err := scenemodel.RenderImage(doc, nil, scenemodel.RenderImageOptions{Width: w, Height: h})
	if err != nil {
		t.Fatalf("RenderImage 2: %v", err)
	}
	if !bytes.Equal(ri1.Pix, ri2.Pix) {
		t.Fatal("two RenderImage calls produced different pixels")
	}

	// 2. Renderer frame-to-frame reuse produces exact same pixels for a pose whether rendered alone or after other poses.
	targetRot := math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 0.9)

	// Fresh renderer rendering target pose alone.
	builtAlone, err := scenemodel.Build(doc, scene3d.NewNode("rootAlone"), nil)
	if err != nil {
		t.Fatalf("Build alone: %v", err)
	}
	builtAlone.Objects["knee"].SetRotation(targetRot)
	srAlone := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(srAlone.Close)
	rAlone, err := scenemodel.NewRenderer(nil, srAlone.Device(), builtAlone, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer alone: %v", err)
	}
	t.Cleanup(func() { _ = rAlone.Close() })
	imgAlone := renderBuiltFrame(t, builtAlone, rAlone, srAlone, w, h)

	// Reused renderer rendering rest, another bend, then returning to target pose.
	builtReuse, err := scenemodel.Build(doc, scene3d.NewNode("rootReuse"), nil)
	if err != nil {
		t.Fatalf("Build reuse: %v", err)
	}
	srReuse := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(srReuse.Close)
	rReuse, err := scenemodel.NewRenderer(nil, srReuse.Device(), builtReuse, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer reuse: %v", err)
	}
	t.Cleanup(func() { _ = rReuse.Close() })

	_ = renderBuiltFrame(t, builtReuse, rReuse, srReuse, w, h)
	builtReuse.Objects["hip"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, -0.7))
	builtReuse.Objects["knee"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, -1.1))
	_ = renderBuiltFrame(t, builtReuse, rReuse, srReuse, w, h)
	builtReuse.Objects["hip"].SetRotation(math3d.QuatIdentity())
	builtReuse.Objects["knee"].SetRotation(targetRot)
	imgAfter := renderBuiltFrame(t, builtReuse, rReuse, srReuse, w, h)

	if !bytes.Equal(imgAlone.Pix, imgAfter.Pix) {
		diff := countDifferentPixels(imgAlone, imgAfter)
		t.Fatalf("reused renderer frame differs from fresh render by %d pixels", diff)
	}

	// Returning reused renderer to rest pose matches RenderImage bit-for-bit.
	builtReuse.Objects["knee"].SetRotation(math3d.QuatIdentity())
	imgRestReuse := renderBuiltFrame(t, builtReuse, rReuse, srReuse, w, h)
	if !bytes.Equal(ri1.Pix, imgRestReuse.Pix) {
		diff := countDifferentPixels(ri1, imgRestReuse)
		t.Fatalf("reused renderer at rest differs from RenderImage by %d pixels", diff)
	}
}

func TestSkinDynamicAddAndRemove(t *testing.T) {
	baseDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: cam
        x: 1.2
        "y": 0.7
        posZ: 1.6
        rotY: 0.6
        rotX: -0.15
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        rotX: -0.9
        light:
          kind: directional
`))
	if err != nil {
		t.Fatalf("Parse base: %v", err)
	}
	legDoc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: hip
        "y": 1
        children:
          - id: knee
            "y": -0.38
            children:
              - id: ankle
                "y": -0.38
      - id: leg
        "y": 0.62
        scaleX: 0.08
        scaleY: 0.4
        scaleZ: 0.08
        mesh: capsule
        skin:
          joints: [hip, knee, ankle]
`))
	if err != nil {
		t.Fatalf("Parse leg: %v", err)
	}
	root := scene3d.NewNode("root")
	baseBuilt, err := scenemodel.Build(baseDoc, root, nil)
	if err != nil {
		t.Fatalf("Build base: %v", err)
	}
	const w, h = 80, 60
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), baseBuilt, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	emptyImg := renderBuiltFrame(t, baseBuilt, r, sr, w, h)

	legBuilt, err := scenemodel.Build(legDoc, root, nil)
	if err != nil {
		t.Fatalf("Build leg: %v", err)
	}
	handle, err := r.Add(legBuilt)
	if err != nil {
		t.Fatalf("Renderer.Add: %v", err)
	}
	legBuilt.Objects["knee"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.0))
	withLegImg := renderBuiltFrame(t, baseBuilt, r, sr, w, h)
	if countDifferentPixels(emptyImg, withLegImg) < 20 {
		t.Fatal("dynamically added skinned leg did not draw")
	}

	r.Remove(handle)
	afterRemoveImg := renderBuiltFrame(t, baseBuilt, r, sr, w, h)
	if !bytes.Equal(emptyImg.Pix, afterRemoveImg.Pix) {
		t.Fatal("after Renderer.Remove, frame did not match empty scene")
	}
}

func TestSkinWithSubdivideDeformArrayAndZeroLengthBone(t *testing.T) {
	// Combine skin with Loop subdivision, simple deform, array copies, and a zero-length bone segment (coincident joints).
	raw := `version: 4
layers:
  - name: main
    objects:
      - id: j0
        "y": 0.5
        children:
          - id: j1
            "y": 0
          - id: j2
            "y": -0.5
      - id: tentacle
        mesh: cylinder
        subdivide:
          levels: 1
        deform:
          - kind: taper
            axis: y
            factor: -0.3
        array:
          count: 2
          offset: [0.5, 0, 0]
        skin:
          joints: [j0, j1, j2]
          subdivisions: 4
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Skins) != 2 {
		t.Fatalf("len(Built.Skins) = %d, want 2 (one per array copy)", len(built.Skins))
	}
	for si, skin := range built.Skins {
		sm := skin.PartSkinnedMesh(0)
		if len(sm.Positions) == 0 {
			t.Fatalf("skin %d has empty mesh", si)
		}
		for vi, w := range sm.Weights {
			sum := w.X + w.Y + w.Z + w.W
			if math.IsNaN(float64(sum)) || math.Abs(float64(sum-1)) > 1e-4 {
				t.Fatalf("skin %d vertex %d weight sum = %v, want 1", si, vi, sum)
			}
		}
	}
}

func TestEnvelopeWeightsMatchesSceneSkin(t *testing.T) {
	// Verify exported scenemodel.EnvelopeWeights returns bit-identical joints and weights to scene envelope skins.
	for _, tc := range []struct {
		name string
		yaml string
	}{
		{name: "auto_radius", yaml: skinLegSceneYAML},
		{
			name: "explicit_radius",
			yaml: skinLegSceneYAML[:len(skinLegSceneYAML)-1] + "\n          radius: 0.14\n",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc, err := sceneformat.Parse([]byte(tc.yaml))
			if err != nil {
				t.Fatalf("Parse: %v", err)
			}
			built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			skin := built.Skins[0]
			sm := skin.PartSkinnedMesh(0)

			// Reconstruct bone segments from the rest joint hierarchy: hip->knee, knee->ankle, ankle point bone.
			nJoints := len(skin.Joints)
			jointPos := make([][3]float64, nJoints)
			for i, jn := range skin.Joints {
				p := jn.WorldMatrix().TransformPoint(math3d.Vec3{})
				jointPos[i] = [3]float64{float64(p.X), float64(p.Y), float64(p.Z)}
			}
			segA := [][3]float64{jointPos[0], jointPos[1], jointPos[2]}
			segB := [][3]float64{jointPos[1], jointPos[2], jointPos[2]}

			gotJ, gotW := scenemodel.EnvelopeWeights(sm.Positions, segA, segB, float64(skin.Radius))
			if !slices.Equal(gotJ, sm.Joints) {
				t.Fatalf("EnvelopeWeights joints differ from scene skin")
			}
			if !slices.Equal(gotW, sm.Weights) {
				t.Fatalf("EnvelopeWeights weights differ from scene skin")
			}
		})
	}
}

func TestEnvelopeWeightsAPI(t *testing.T) {
	t.Run("empty_positions", func(t *testing.T) {
		segA := [][3]float64{{0, 0, 0}}
		segB := [][3]float64{{0, 1, 0}}
		for _, pos := range [][]math3d.Vec3{nil, {}} {
			js, ws := scenemodel.EnvelopeWeights(pos, segA, segB, 0.5)
			if len(js) != 0 || len(ws) != 0 {
				t.Fatalf("empty positions returned lens (%d, %d), want (0, 0)", len(js), len(ws))
			}
		}
	})

	t.Run("empty_bones", func(t *testing.T) {
		pos := []math3d.Vec3{{X: 1, Y: 2, Z: 3}, {X: -1, Y: 0, Z: 0}}
		cases := []struct {
			name       string
			segA, segB [][3]float64
		}{
			{name: "both_empty"},
			{name: "empty_segA", segB: [][3]float64{{0, 0, 0}}},
			{name: "empty_segB", segA: [][3]float64{{0, 0, 0}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				js, ws := scenemodel.EnvelopeWeights(pos, tc.segA, tc.segB, 1.0)
				if len(js) != len(pos) || len(ws) != len(pos) {
					t.Fatalf("empty bones returned lens (%d, %d), want (%d, %d)", len(js), len(ws), len(pos), len(pos))
				}
				for i := range pos {
					if js[i] != ([4]uint16{}) || ws[i] != (math3d.Vec4{}) {
						t.Fatalf("vertex %d = (%v, %v), want zero values", i, js[i], ws[i])
					}
				}
			})
		}
	})

	t.Run("mismatched_segment_lengths", func(t *testing.T) {
		pos := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 10, Y: 0, Z: 0}}
		baseA := [][3]float64{{0, 0, 0}, {1, 0, 0}}
		baseB := [][3]float64{{0, 1, 0}, {1, 1, 0}}
		wantJ, wantW := scenemodel.EnvelopeWeights(pos, baseA, baseB, 2.0)

		longerA := append(slices.Clone(baseA), [3]float64{10, 0, 0})
		gotJA, gotWA := scenemodel.EnvelopeWeights(pos, longerA, baseB, 2.0)
		if !slices.Equal(gotJA, wantJ) || !slices.Equal(gotWA, wantW) {
			t.Fatalf("len(segA) > len(segB) = (%v, %v), want (%v, %v)", gotJA, gotWA, wantJ, wantW)
		}

		longerB := append(slices.Clone(baseB), [3]float64{10, 1, 0})
		gotJB, gotWB := scenemodel.EnvelopeWeights(pos, baseA, longerB, 2.0)
		if !slices.Equal(gotJB, wantJ) || !slices.Equal(gotWB, wantW) {
			t.Fatalf("len(segB) > len(segA) = (%v, %v), want (%v, %v)", gotJB, gotWB, wantJ, wantW)
		}
	})

	t.Run("non_positive_and_non_finite_radius", func(t *testing.T) {
		pos := []math3d.Vec3{{X: 0.1, Y: 0.5, Z: 0}, {X: 1.8, Y: 0.5, Z: 0}}
		segA := [][3]float64{{0, 0, 0}, {2, 0, 0}}
		segB := [][3]float64{{0, 1, 0}, {2, 1, 0}}
		refJ, refW := scenemodel.EnvelopeWeights(pos, segA, segB, 0)
		if refJ[0][0] != 0 || refJ[1][0] != 1 {
			t.Fatalf("radius=0 dominant joints = [%d, %d], want [0, 1]", refJ[0][0], refJ[1][0])
		}
		for _, r := range []float64{-1.0, math.NaN(), math.Inf(1), math.Inf(-1)} {
			js, ws := scenemodel.EnvelopeWeights(pos, segA, segB, r)
			if !slices.Equal(js, refJ) || !slices.Equal(ws, refW) {
				t.Fatalf("radius=%v returned (%v, %v), want (%v, %v)", r, js, ws, refJ, refW)
			}
			for i, w := range ws {
				sum := w.X + w.Y + w.Z + w.W
				if math.IsNaN(float64(sum)) || math.Abs(float64(sum-1)) > 1e-5 {
					t.Fatalf("radius=%v vertex %d weight sum = %v, want 1", r, i, sum)
				}
			}
		}
	})

	t.Run("cubic_hermite_segment_falloff", func(t *testing.T) {
		// Bone 0 is segment (0,0,0)->(0,1,0); bone 1 is segment (1,0,0)->(1,1,0).
		// Vertex at (0.25, 0.5, 0) has d0=0.25, d1=0.75 with radius=1.0:
		// w0 = (1-0.25)^2*(1+0.5) = 0.84375, w1 = (1-0.75)^2*(1+1.5) = 0.15625, sum = 1.0.
		segA := [][3]float64{{0, 0, 0}, {1, 0, 0}}
		segB := [][3]float64{{0, 1, 0}, {1, 1, 0}}
		pos := []math3d.Vec3{
			{X: 0.25, Y: 0.5, Z: 0},
			{X: 0, Y: -0.25, Z: 0}, // before segA[0], clamped to endpoint (0,0,0) => d0=0.25, d1=sqrt(1.0625)>1
		}
		js, ws := scenemodel.EnvelopeWeights(pos, segA, segB, 1.0)
		if js[0] != ([4]uint16{0, 1, 0, 0}) {
			t.Fatalf("midpoint joints = %v, want [0 1 0 0]", js[0])
		}
		if math.Abs(float64(ws[0].X-0.84375)) > 1e-5 || math.Abs(float64(ws[0].Y-0.15625)) > 1e-5 || ws[0].Z != 0 || ws[0].W != 0 {
			t.Fatalf("midpoint weights = %v, want (0.84375, 0.15625, 0, 0)", ws[0])
		}
		if js[1] != ([4]uint16{0, 0, 0, 0}) || math.Abs(float64(ws[1].X-1)) > 1e-6 {
			t.Fatalf("endpoint-clamped vertex = (%v, %v), want joint 0 weight 1", js[1], ws[1])
		}
	})

	t.Run("more_than_four_bones_keeps_top_four", func(t *testing.T) {
		// 6 point bones at distinct distances from origin, all within radius=2.0.
		// Closest 4 in order are joints 4 (d=0.1), 2 (d=0.2), 5 (d=0.4), 1 (d=0.6); joints 0 (d=0.9) and 3 (d=1.2) drop.
		segA := [][3]float64{{0.9, 0, 0}, {0.6, 0, 0}, {0.2, 0, 0}, {1.2, 0, 0}, {0.1, 0, 0}, {0.4, 0, 0}}
		segB := segA
		js, ws := scenemodel.EnvelopeWeights([]math3d.Vec3{{}}, segA, segB, 2.0)
		wantJ := [4]uint16{4, 2, 5, 1}
		if js[0] != wantJ {
			t.Fatalf("top-4 joints = %v, want %v", js[0], wantJ)
		}
		w := ws[0]
		if !(w.X > w.Y && w.Y > w.Z && w.Z > w.W && w.W > 0) {
			t.Fatalf("top-4 weights not strictly descending positive: %v", w)
		}
		if sum := w.X + w.Y + w.Z + w.W; math.Abs(float64(sum-1)) > 1e-5 {
			t.Fatalf("top-4 weight sum = %v, want 1", sum)
		}
	})

	t.Run("degenerate_zero_length_bones", func(t *testing.T) {
		pos := []math3d.Vec3{{X: 0.2, Y: 0, Z: 0}, {X: 0.9, Y: 0, Z: 0}}
		segA := [][3]float64{{0, 0, 0}, {1, 0, 0}}
		segBExact := [][3]float64{{0, 0, 0}, {1, 0, 0}}
		segBTiny := [][3]float64{{1e-13, 0, 0}, {1, 1e-13, 0}}
		j1, w1 := scenemodel.EnvelopeWeights(pos, segA, segBExact, 1.0)
		j2, w2 := scenemodel.EnvelopeWeights(pos, segA, segBTiny, 1.0)
		if !slices.Equal(j1, j2) || !slices.Equal(w1, w2) {
			t.Fatalf("sub-epsilon bone differed from exact zero-length bone: (%v, %v) vs (%v, %v)", j2, w2, j1, w1)
		}
		if j1[0][0] != 0 || j1[1][0] != 1 {
			t.Fatalf("zero-length bone dominant joints = [%d, %d], want [0, 1]", j1[0][0], j1[1][0])
		}
	})

	t.Run("determinism", func(t *testing.T) {
		pos := []math3d.Vec3{
			{X: 0.1, Y: 0.2, Z: 0.3},
			{X: -0.4, Y: 0.7, Z: -0.1},
			{X: 5.0, Y: -3.0, Z: 2.0},
		}
		segA := [][3]float64{{0, 0, 0}, {0, 0.5, 0}, {0, 1, 0}, {0.5, 0.5, 0}, {-0.5, 0.5, 0}}
		segB := [][3]float64{{0, 0.5, 0}, {0, 1, 0}, {0, 1, 0}, {1, 0.5, 0}, {-1, 0.5, 0}}
		j1, w1 := scenemodel.EnvelopeWeights(pos, segA, segB, 0.8)
		j2, w2 := scenemodel.EnvelopeWeights(pos, segA, segB, 0.8)
		if !slices.Equal(j1, j2) || !slices.Equal(w1, w2) {
			t.Fatalf("repeated EnvelopeWeights calls differed")
		}
	})
}

func countDifferentPixels(a, b *image.RGBA) int {
	if a.Bounds() != b.Bounds() {
		return -1
	}
	n := 0
	for i := 0; i < len(a.Pix); i += 4 {
		if a.Pix[i] != b.Pix[i] || a.Pix[i+1] != b.Pix[i+1] || a.Pix[i+2] != b.Pix[i+2] || a.Pix[i+3] != b.Pix[i+3] {
			n++
		}
	}
	return n
}
