package scenemodel_test

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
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
		if !(math.Abs(float64(sum-1)) <= 1e-4) {
			t.Fatalf("vertex %d weights sum = %g, want 1 (%v)", i, sum, w)
		}
		if !(w.X > 0) && !(w.Y > 0) && !(w.Z > 0) && !(w.W > 0) {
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
		if math.IsNaN(float64(pos.Y)) {
			t.Fatalf("vertex %d has a NaN height", i)
		}
		switch {
		case pos.Y > 0.90:
			hipHits++
			if !(weightFor(0) >= 0.9) {
				t.Errorf("vertex %d near hip (y=%.3f): hip weight = %.3f, want >= 0.9 (joints=%v weights=%v)", i, pos.Y, weightFor(0), j, w)
			}
		case math.Abs(float64(pos.Y-0.62)) < 0.03:
			kneeHits++
			if !(weightFor(0) > 0.1) || !(weightFor(1) > 0.1) {
				t.Errorf("vertex %d near knee (y=%.3f): hip=%.3f knee=%.3f, want both > 0.1", i, pos.Y, weightFor(0), weightFor(1))
			}
		case pos.Y > 0.36 && pos.Y < 0.48:
			shinHits++
			if !(weightFor(1) >= 0.8) {
				t.Errorf("vertex %d on shin (y=%.3f): knee weight = %.3f, want >= 0.8", i, pos.Y, weightFor(1))
			}
		case pos.Y < 0.25:
			ankleHits++
			if !(weightFor(2) >= 0.4) {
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
		if !(math.Abs(float64(sum-1)) <= 1e-4) {
			t.Fatalf("vertex %d fallback weight sum = %g, want 1", i, sum)
		}
		if !(sm.Positions[i].X >= 0) && sm.Joints[i][0] != 0 {
			t.Errorf("left vertex %d dominant joint = %d, want 0", i, sm.Joints[i][0])
		}
		if !(sm.Positions[i].X <= 0) && sm.Joints[i][0] != 1 {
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
	if !(math.Abs(float64(afterJointMove.Center().X-(before.Center().X+3))) <= 1e-3) {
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
			if !ok || !(wb.Max.X >= 0.7) {
				t.Fatalf("Built.WorldBounds = %v (ok=%v), want Max.X >= 0.7", wb, ok)
			}
			items := built.AppendDrawItems(nil)
			if len(items) != 1 || !(items[0].WorldBounds.Max.X >= 0.7) {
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
			if math.IsNaN(float64(sum)) || !(math.Abs(float64(sum-1)) <= 1e-4) {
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
				if math.IsNaN(float64(sum)) || !(math.Abs(float64(sum-1)) <= 1e-5) {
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
		if !(math.Abs(float64(ws[0].X-0.84375)) <= 1e-5) || !(math.Abs(float64(ws[0].Y-0.15625)) <= 1e-5) || ws[0].Z != 0 || ws[0].W != 0 {
			t.Fatalf("midpoint weights = %v, want (0.84375, 0.15625, 0, 0)", ws[0])
		}
		if js[1] != ([4]uint16{0, 0, 0, 0}) || !(math.Abs(float64(ws[1].X-1)) <= 1e-6) {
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
		if sum := w.X + w.Y + w.Z + w.W; !(math.Abs(float64(sum-1)) <= 1e-5) {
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

// buildSubdividedStripPrim builds a front-facing (+Z) vertical strip primitive spanning X in [-hx, +hx] and Y in [yMin, yMax] with rows horizontal bands and optional per-vertex COLOR_0 callback.
func buildSubdividedStripPrim(hx, yMin, yMax float32, rows, matIdx int, colorFn func(p math3d.Vec3) math3d.Vec4) gltf.Primitive {
	cols := 2
	verts := (rows + 1) * (cols + 1)
	pos := make([]math3d.Vec3, 0, verts)
	nrm := make([]math3d.Vec3, 0, verts)
	uv := make([]math3d.Vec2, 0, verts)
	var col []math3d.Vec4
	if colorFn != nil {
		col = make([]math3d.Vec4, 0, verts)
	}
	for r := 0; r <= rows; r++ {
		v := float32(r) / float32(rows)
		y := yMin + (yMax-yMin)*v
		for c := 0; c <= cols; c++ {
			u := float32(c) / float32(cols)
			x := -hx + 2*hx*u
			p := math3d.Vec3{X: x, Y: y, Z: 0}
			pos = append(pos, p)
			nrm = append(nrm, math3d.Vec3{Z: 1})
			uv = append(uv, math3d.Vec2{X: u, Y: 1 - v})
			if colorFn != nil {
				col = append(col, colorFn(p))
			}
		}
	}
	stride := cols + 1
	idx := make([]uint32, 0, rows*cols*6)
	for r := 0; r < rows; r++ {
		for c := 0; c < cols; c++ {
			i0 := uint32(r*stride + c)
			i1 := i0 + 1
			i2 := i0 + uint32(stride)
			i3 := i2 + 1
			idx = append(idx, i0, i1, i3, i0, i3, i2)
		}
	}
	return gltf.Primitive{
		Mode:       gltf.ModeTriangles,
		Material:   matIdx,
		Positions:  pos,
		Normals:    nrm,
		TexCoords0: uv,
		Colors0:    col,
		Indices:    idx,
	}
}

func solidPNGBytes(t testing.TB, r, g, b, a uint8) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i], img.Pix[i+1], img.Pix[i+2], img.Pix[i+3] = r, g, b, a
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

func TestSkinModelMultiMaterialAndVertexColors(t *testing.T) {
	// Multi-material GLB:
	//  - Primitive 0 (upper half, Y in [0.5, 1.0]): textured green material (metallic 0.2, roughness 0.4).
	//  - Primitive 1 (lower half, Y in [0.0, 0.5]): white base material (roughness 0.8) with linear COLOR_0 red on -X and blue on +X.
	greenPNG := solidPNGBytes(t, 40, 220, 60, 255)
	upperPrim := buildSubdividedStripPrim(0.25, 0.5, 1.0, 4, 0, nil)
	lowerPrim := buildSubdividedStripPrim(0.25, 0.0, 0.5, 4, 1, func(p math3d.Vec3) math3d.Vec4 {
		if p.X < 0 {
			return math3d.Vec4{X: 1, Y: 0.05, Z: 0.05, W: 1}
		}
		return math3d.Vec4{X: 0.05, Y: 0.15, Z: 1, W: 1}
	})
	blobDoc := &gltf.Document{
		Scene:       0,
		Scenes:      []gltf.Scene{{Roots: []int{0}}},
		Buffers:     []gltf.Buffer{{ByteLength: len(greenPNG), Data: greenPNG}},
		BufferViews: []gltf.BufferView{{Buffer: 0, ByteOffset: 0, ByteLength: len(greenPNG)}},
		Images:      []gltf.Image{{MimeType: "image/png", BufferView: 0}},
		Textures:    []gltf.Texture{{Source: 0, Sampler: -1, BasisSource: -1, WebPSource: -1}},
		Materials: []gltf.Material{
			{
				Name:             "UpperTexMat",
				BaseColorFactor:  math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				BaseColorTexture: &gltf.TextureRef{TextureIndex: 0},
				MetallicFactor:   0.2,
				RoughnessFactor:  0.4,
				DoubleSided:      true,
			},
			{
				Name:            "LowerVCMat",
				BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
				MetallicFactor:  0,
				RoughnessFactor: 0.8,
				DoubleSided:     true,
			},
		},
		Nodes: []gltf.Node{{
			Name:     "BlobNode",
			Mesh:     0,
			Skin:     -1,
			Camera:   -1,
			Light:    -1,
			Parent:   -1,
			Scale:    math3d.Vec3One(),
			Rotation: math3d.QuatIdentity(),
		}},
		Meshes: []gltf.Mesh{{
			Name:       "BlobMesh",
			Primitives: []gltf.Primitive{upperPrim, lowerPrim},
		}},
	}
	models := mapModels{"models/blob.glb": blobDoc}

	baseYAML := `version: 4
name: SkinnedModelBlob
layers:
  - name: main
    objects:
      - id: cam
        "y": 0.5
        posZ: 2.0
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 2
        posZ: 2
        rotX: -0.4
        light:
          kind: directional
          intensity: 2
      - id: hip
        "y": 0.95
        children:
          - id: knee
            "y": -0.45
            children:
              - id: ankle
                "y": -0.45
      - id: blob
        model: models/blob.glb
`
	skinnedYAML := baseYAML + `        skin:
          joints: [hip, knee, ankle]
`

	unskinnedDoc, err := sceneformat.Parse([]byte(baseYAML))
	if err != nil {
		t.Fatalf("Parse unskinned: %v", err)
	}
	skinnedDoc, err := sceneformat.Parse([]byte(skinnedYAML))
	if err != nil {
		t.Fatalf("Parse skinned: %v", err)
	}

	built, err := scenemodel.Build(skinnedDoc, scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("Build skinned model: %v", err)
	}
	if len(built.Skins) != 1 {
		t.Fatalf("len(Built.Skins) = %d, want 1", len(built.Skins))
	}
	if len(built.Drawables) != 1 {
		t.Fatalf("len(Built.Drawables) = %d, want 1 (no duplicate unskinned drawable)", len(built.Drawables))
	}
	skin := built.Skins[0]
	if skin.Object != "blob" || skin.Node != built.Objects["blob"] || !skin.WorldSpace || skin.Drawable != built.Drawables[0] {
		t.Fatalf("unexpected Skin metadata: object=%q nodeMatch=%v worldSpace=%v", skin.Object, skin.Node == built.Objects["blob"], skin.WorldSpace)
	}
	if len(skin.Drawable.Parts) != 2 {
		t.Fatalf("len(skin.Drawable.Parts) = %d, want 2", len(skin.Drawable.Parts))
	}
	p0 := &skin.Drawable.Parts[0]
	p1 := &skin.Drawable.Parts[1]
	if p0.Skin == nil || p1.Skin == nil {
		t.Fatal("expected Part.Skin populated on every primitive part")
	}
	if p0.Material.BaseColorTexture == nil || !(math.Abs(float64(p0.Material.Metallic-0.2)) <= 1e-5) || !(math.Abs(float64(p0.Material.Roughness-0.4)) <= 1e-5) {
		t.Fatalf("part 0 lost material properties: tex=%v metallic=%v roughness=%v", p0.Material.BaseColorTexture != nil, p0.Material.Metallic, p0.Material.Roughness)
	}
	if !(math.Abs(float64(p1.Material.Roughness-0.8)) <= 1e-5) {
		t.Fatalf("part 1 roughness = %v, want 0.8", p1.Material.Roughness)
	}
	if len(p1.VertexColors) != len(p1.Mesh.Positions) {
		t.Fatalf("part 1 VertexColors len = %d, want %d", len(p1.VertexColors), len(p1.Mesh.Positions))
	}
	for i, pos := range p1.Mesh.Positions {
		c := p1.VertexColors[i]
		if !(pos.X >= 0) && !(c.X > 0.9 && c.Z < 0.2) {
			t.Fatalf("part 1 left vertex %d color = %v, want red", i, c)
		}
		if !(pos.X < 0) && !(c.Z > 0.9 && c.X < 0.2) {
			t.Fatalf("part 1 right vertex %d color = %v, want blue", i, c)
		}
	}

	// Rest pose must match unskinned model pixel-for-pixel and render green top + red/blue COLOR_0 bottom.
	const w, h = 120, 120
	imgPlain, err := scenemodel.RenderImage(unskinnedDoc, models, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: scenemodel.ShadingUnlit})
	if err != nil {
		t.Fatalf("RenderImage unskinned: %v", err)
	}
	imgSkinned, err := scenemodel.RenderImage(skinnedDoc, models, scenemodel.RenderImageOptions{Width: w, Height: h, Shading: scenemodel.ShadingUnlit})
	if err != nil {
		t.Fatalf("RenderImage skinned: %v", err)
	}
	if !bytes.Equal(imgPlain.Pix, imgSkinned.Pix) {
		t.Fatalf("rest-pose skinned model differs from unskinned by %d pixels", countDifferentPixels(imgPlain, imgSkinned))
	}

	// Verify actual rendered pixels carry the green textured material on top and red/blue COLOR_0 on bottom.
	topPx := imgSkinned.RGBAAt(w/2, h/2-18)
	botLeftPx := imgSkinned.RGBAAt(w/2-10, h/2+18)
	botRightPx := imgSkinned.RGBAAt(w/2+10, h/2+18)
	if topPx.G <= topPx.R+80 || topPx.G <= topPx.B+80 {
		t.Fatalf("top textured part pixel = %v, want green", topPx)
	}
	if botLeftPx.R <= botLeftPx.B+80 {
		t.Fatalf("bottom-left COLOR_0 pixel = %v, want red", botLeftPx)
	}
	if botRightPx.B <= botRightPx.R+80 {
		t.Fatalf("bottom-right COLOR_0 pixel = %v, want blue", botRightPx)
	}

	// Rotate knee joint and verify live deformation in Renderer while preserving colors and determinism.
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	r.SetShading(scenemodel.ShadingUnlit)

	restFrame := renderBuiltFrame(t, built, r, sr, w, h)
	beforeBounds := skin.WorldBounds(nil)
	built.Objects["knee"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2))
	afterBounds := skin.WorldBounds(nil)
	if !(afterBounds.Max.X > beforeBounds.Max.X+0.15) {
		t.Fatalf("knee rotation did not swing lower bounds along +X: before=%v after=%v", beforeBounds, afterBounds)
	}
	bentFrame := renderBuiltFrame(t, built, r, sr, w, h)
	if diff := countDifferentPixels(restFrame, bentFrame); diff < 80 {
		t.Fatalf("rotating knee changed only %d pixels on skinned model, want visible deformation", diff)
	}
	// Confirm red/blue COLOR_0 pixels still exist in the bent frame (deformed into +X).
	var foundBentBlue int
	for y := 0; y < h; y++ {
		for x := w/2 + 20; x < w; x++ {
			c := bentFrame.RGBAAt(x, y)
			if c.B > 150 && c.R < 100 && c.G < 120 {
				foundBentBlue++
			}
		}
	}
	if foundBentBlue < 10 {
		t.Fatalf("bent frame had only %d blue COLOR_0 pixels on right half, want deformed vertex-colored geometry", foundBentBlue)
	}

	// Verify ShadingLit + directional shadow casting updates both sm.colored and sm.gpu cleanly when joints move.
	litYAML := `version: 4
name: SkinnedModelBlobLitShadow
layers:
  - name: main
    objects:
      - id: cam
        x: 0.4
        "y": 0.6
        posZ: 2.2
        rotY: 0.2
        rotX: -0.15
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 3
        posZ: 1.5
        rotX: -0.9
        rotY: 0.3
        light:
          kind: directional
          intensity: 2
          shadows: true
      - id: ground
        scaleX: 4
        scaleZ: 4
        mesh: plane
      - id: hip
        "y": 0.95
        children:
          - id: knee
            "y": -0.45
            children:
              - id: ankle
                "y": -0.45
      - id: blob
        model: models/blob.glb
        skin:
          joints: [hip, knee, ankle]
`
	litDoc, err := sceneformat.Parse([]byte(litYAML))
	if err != nil {
		t.Fatalf("Parse lit shadow scene: %v", err)
	}
	litBuilt, err := scenemodel.Build(litDoc, scene3d.NewNode("rootLit"), models)
	if err != nil {
		t.Fatalf("Build lit shadow scene: %v", err)
	}
	srLit := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(srLit.Close)
	rLit, err := scenemodel.NewRenderer(nil, srLit.Device(), litBuilt, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatalf("NewRenderer lit: %v", err)
	}
	t.Cleanup(func() { _ = rLit.Close() })
	litRest := renderBuiltFrame(t, litBuilt, rLit, srLit, w, h)
	litBuilt.Objects["knee"].SetRotation(math3d.QuatFromAxisAngle(math3d.Vec3{Z: 1}, 1.2))
	litBent := renderBuiltFrame(t, litBuilt, rLit, srLit, w, h)
	if diff := countDifferentPixels(litRest, litBent); diff < 80 {
		t.Fatalf("lit+shadow knee rotation changed only %d pixels, want visible lit deformation and shadow shift", diff)
	}
	// Turning shadows off on the skinned blob must visibly change the bent frame's floor shadow.
	litBuilt.Drawables[1].Shadow = render3d.ShadowOff
	litBentNoShadow := renderBuiltFrame(t, litBuilt, rLit, srLit, w, h)
	if shadowDiff := countDifferentPixels(litBent, litBentNoShadow); shadowDiff < 15 {
		t.Fatalf("bent skinned vertex-colored model cast no visible shadow on floor (diff=%d)", shadowDiff)
	}
}

func TestSkinModelMeshSelectsOnlyNamedMesh(t *testing.T) {
	bodyMat0 := buildSubdividedStripPrim(0.2, 0.0, 0.5, 2, 0, nil)
	bodyMat1 := buildSubdividedStripPrim(0.2, 0.5, 1.0, 2, 1, func(math3d.Vec3) math3d.Vec4 {
		return math3d.Vec4{X: 1, Y: 0.4, Z: 0.1, W: 1}
	})
	decoyPrim := buildSubdividedStripPrim(0.2, 0.0, 1.0, 2, 2, nil)
	for i := range decoyPrim.Positions {
		decoyPrim.Positions[i].X += 5
	}
	packDoc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1}}},
		Materials: []gltf.Material{
			{Name: "MatA", BaseColorFactor: math3d.Vec4{X: 0.2, Y: 0.8, Z: 0.3, W: 1}, RoughnessFactor: 0.3},
			{Name: "MatB", BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, RoughnessFactor: 0.7},
			{Name: "MatDecoy", BaseColorFactor: math3d.Vec4{X: 0.9, Y: 0.1, Z: 0.9, W: 1}, RoughnessFactor: 1},
		},
		Nodes: []gltf.Node{
			{Name: "BodyNode", Mesh: 0, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "DecoyNode", Mesh: 1, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
		Meshes: []gltf.Mesh{
			{Name: "Body", Primitives: []gltf.Primitive{bodyMat0, bodyMat1}},
			{Name: "Decoy", Primitives: []gltf.Primitive{decoyPrim}},
		},
	}
	models := mapModels{"models/pack.glb": packDoc}

	raw := `version: 4
layers:
  - name: main
    objects:
      - id: root_j
        "y": 0.9
        children:
          - id: tip_j
            "y": -0.8
      - id: hero
        model: models/pack.glb
        modelMesh: Body
        skin:
          joints: [root_j, tip_j]
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), models)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if len(built.Skins) != 1 || len(built.Drawables) != 1 {
		t.Fatalf("got %d skins, %d drawables; want 1, 1", len(built.Skins), len(built.Drawables))
	}
	skin := built.Skins[0]
	if len(skin.Drawable.Parts) != 2 {
		t.Fatalf("len(Parts) = %d, want 2 (only Body mesh)", len(skin.Drawable.Parts))
	}
	if !(math.Abs(float64(skin.Drawable.Parts[0].Material.Roughness-0.3)) <= 1e-5) {
		t.Fatalf("part 0 roughness = %v, want 0.3", skin.Drawable.Parts[0].Material.Roughness)
	}
	if len(skin.Drawable.Parts[1].VertexColors) != len(skin.Drawable.Parts[1].Mesh.Positions) {
		t.Fatalf("part 1 VertexColors len = %d, want %d", len(skin.Drawable.Parts[1].VertexColors), len(skin.Drawable.Parts[1].Mesh.Positions))
	}
	wb := skin.WorldBounds(nil)
	if !(wb.Max.X <= 1.0) {
		t.Fatalf("WorldBounds included Decoy mesh: %v", wb)
	}
	built.Objects["root_j"].SetPosition(math3d.Vec3{X: 2, Y: 0.9, Z: 0})
	moved := skin.WorldBounds(nil)
	if !(math.Abs(float64(moved.Center().X-(wb.Center().X+2))) <= 1e-3) {
		t.Fatalf("moving root_j by +2 X gave center %v, want x=%.3f", moved.Center(), wb.Center().X+2)
	}
}

func TestSkinModelHierarchyTransformsAndMirroredNode(t *testing.T) {
	// Multi-node GLB with hierarchical transforms including a negative-determinant mirrored child node.
	leftPrim := buildSubdividedStripPrim(0.2, -0.3, 0.3, 3, 0, func(math3d.Vec3) math3d.Vec4 {
		return math3d.Vec4{X: 1, Y: 0.1, Z: 0.1, W: 1}
	})
	rightPrim := buildSubdividedStripPrim(0.2, -0.3, 0.3, 3, 0, func(math3d.Vec3) math3d.Vec4 {
		return math3d.Vec4{X: 0.1, Y: 0.2, Z: 1, W: 1}
	})
	creatureDoc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Materials: []gltf.Material{{
			Name:            "WingMat",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			RoughnessFactor: 0.7,
			// Back-face culling enabled on purpose so mirrored winding errors show up immediately!
			DoubleSided: false,
		}},
		Nodes: []gltf.Node{
			{
				Name:        "Rig",
				Mesh:        -1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Parent:      -1,
				Translation: math3d.Vec3{X: 0.05, Y: 0.5, Z: 0},
				Rotation:    math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.25),
				Scale:       math3d.Vec3One(),
				Children:    []int{1, 2},
			},
			{
				Name:        "LeftWing",
				Mesh:        0,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Parent:      0,
				Translation: math3d.Vec3{X: -0.3, Y: 0, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3{X: -1, Y: 1, Z: 1}, // negative determinant
			},
			{
				Name:        "RightWing",
				Mesh:        1,
				Skin:        -1,
				Camera:      -1,
				Light:       -1,
				Parent:      0,
				Translation: math3d.Vec3{X: 0.3, Y: 0, Z: 0},
				Rotation:    math3d.QuatIdentity(),
				Scale:       math3d.Vec3{X: 1, Y: 1.1, Z: 1},
			},
		},
		Meshes: []gltf.Mesh{
			{Name: "LeftWingMesh", Primitives: []gltf.Primitive{leftPrim}},
			{Name: "RightWingMesh", Primitives: []gltf.Primitive{rightPrim}},
		},
	}
	models := mapModels{"models/creature.glb": creatureDoc}

	for _, extra := range []struct {
		name string
		line string
	}{
		{"whole_model", ""},
		{"modelNode", "        modelNode: Rig\n"},
	} {
		t.Run(extra.name, func(t *testing.T) {
			baseYAML := `version: 4
layers:
  - name: main
    objects:
      - id: cam
        "y": 0.5
        posZ: 2.2
        camera:
          fov: 40
          current: true
      - id: sun
        "y": 2
        posZ: 2
        rotX: -0.4
        light:
          kind: directional
          intensity: 2
      - id: spine
        "y": 0.5
        children:
          - id: wing_l
            x: -0.3
          - id: wing_r
            x: 0.3
      - id: creature
        x: -0.05
        model: models/creature.glb
` + extra.line
			skinnedYAML := baseYAML + `        skin:
          joints: [spine, wing_l, wing_r]
`
			unskinnedDoc, err := sceneformat.Parse([]byte(baseYAML))
			if err != nil {
				t.Fatalf("Parse unskinned: %v", err)
			}
			skinnedDoc, err := sceneformat.Parse([]byte(skinnedYAML))
			if err != nil {
				t.Fatalf("Parse skinned: %v", err)
			}

			built, err := scenemodel.Build(skinnedDoc, scene3d.NewNode("root"), models)
			if err != nil {
				t.Fatalf("Build skinned: %v", err)
			}
			if len(built.Skins) != 1 || len(built.Drawables) != 1 {
				t.Fatalf("got %d skins, %d drawables; want 1, 1", len(built.Skins), len(built.Drawables))
			}
			if len(built.Drawables[0].Parts) != 2 {
				t.Fatalf("consolidated parts = %d, want 2", len(built.Drawables[0].Parts))
			}
			// Child glTF nodes must not retain stale Drawable attachments.
			for _, ch := range built.Objects["creature"].Children() {
				if _, ok := ch.Attachment(scenemodel.AttachmentKey); ok {
					t.Fatalf("glTF child node %q still has Drawable attachment after consolidation", ch.Name)
				}
			}

			const w, h = 120, 90
			imgPlain, err := scenemodel.RenderImage(unskinnedDoc, models, scenemodel.RenderImageOptions{Width: w, Height: h})
			if err != nil {
				t.Fatalf("RenderImage unskinned: %v", err)
			}
			imgSkinned, err := scenemodel.RenderImage(skinnedDoc, models, scenemodel.RenderImageOptions{Width: w, Height: h})
			if err != nil {
				t.Fatalf("RenderImage skinned: %v", err)
			}
			if !bytes.Equal(imgPlain.Pix, imgSkinned.Pix) {
				t.Fatalf("rest-pose hierarchical/mirrored skinned model differs from unskinned by %d pixels", countDifferentPixels(imgPlain, imgSkinned))
			}
		})
	}
}

func TestSkinRefusesGLTFSkinnedModel(t *testing.T) {
	riggedPrim := buildSubdividedStripPrim(0.2, 0.0, 0.5, 1, 0, nil)
	riggedPrim.Joints0 = make([][4]uint16, len(riggedPrim.Positions))
	riggedPrim.Weights0 = make([]math3d.Vec4, len(riggedPrim.Positions))
	for i := range riggedPrim.Weights0 {
		riggedPrim.Weights0[i] = math3d.Vec4{X: 1}
	}
	propPrim := buildSubdividedStripPrim(0.15, 0.0, 0.3, 1, 0, nil)

	mixedDoc := &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0, 1, 2}}},
		Materials: []gltf.Material{{
			Name:            "Mat",
			BaseColorFactor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			RoughnessFactor: 1,
		}},
		Nodes: []gltf.Node{
			{Name: "Joint0", Mesh: -1, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "RiggedNode", Mesh: 0, Skin: 0, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
			{Name: "PropNode", Mesh: 1, Skin: -1, Camera: -1, Light: -1, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()},
		},
		Skins: []gltf.Skin{{
			Name:                "GLTFCharSkin",
			Joints:              []int{0},
			Skeleton:            -1,
			InverseBindMatrices: []math3d.Mat4{math3d.Mat4Identity()},
		}},
		Meshes: []gltf.Mesh{
			{Name: "Rigged", Primitives: []gltf.Primitive{riggedPrim}},
			{Name: "StaticProp", Primitives: []gltf.Primitive{propPrim}},
		},
	}
	models := mapModels{"models/mixed.glb": mixedDoc}

	for _, tc := range []struct {
		name      string
		modelMesh string
		modelNode string
		wantErr   bool
	}{
		{name: "whole model refused", wantErr: true},
		{name: "skinned modelMesh refused", modelMesh: "Rigged", wantErr: true},
		{name: "skinned modelNode refused", modelNode: "RiggedNode", wantErr: true},
		{name: "unskinned modelMesh allowed", modelMesh: "StaticProp", wantErr: false},
		{name: "unskinned modelNode allowed", modelNode: "PropNode", wantErr: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: 4,
				Layers: []sceneformat.LayerDoc{{
					Name: "main",
					Objects: []sceneformat.ObjectDoc{
						{ID: "j0"},
						{
							ID:        "subject",
							Model:     "models/mixed.glb",
							ModelMesh: tc.modelMesh,
							ModelNode: tc.modelNode,
							Skin:      &sceneformat.SkinDoc{Joints: []string{"j0"}},
						},
					},
				}},
			}
			parent := scene3d.NewNode("root")
			built, err := scenemodel.Build(doc, parent, models)
			if tc.wantErr {
				if err == nil {
					t.Fatal("expected Build to refuse glTF-skinned model with skin:")
				}
				if !strings.Contains(err.Error(), "glTF skin") || !strings.Contains(err.Error(), "models/mixed.glb") {
					t.Fatalf("unexpected error message: %v", err)
				}
				var fe *sceneformat.FieldError
				if !errors.As(err, &fe) || !slices.Equal(fe.Path, []string{"layers", "0", "objects", "1", "skin"}) {
					t.Fatalf("expected FieldError at layers.0.objects.1.skin, got %v", err)
				}
				if len(parent.Children()) != 0 {
					t.Fatalf("parent modified on Build error: %d children", len(parent.Children()))
				}
				return
			}
			if err != nil {
				t.Fatalf("expected Build to succeed, got: %v", err)
			}
			if len(built.Skins) != 1 || built.Skins[0].Object != "subject" {
				t.Fatalf("expected 1 envelope skin for subject, got %d", len(built.Skins))
			}
		})
	}
}

// TestEnvelopeSkinnedPrimitiveTakesOneMeshID checks that each copy of an envelope-skinned primitive takes exactly one MeshID, the fresh one its baked geometry gets, so a plain sphere built after it keeps the next ID and Built.Meshes counts only the IDs parts hold.
func TestEnvelopeSkinnedPrimitiveTakesOneMeshID(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: j_left
        x: -1
      - id: j_right
        x: 1
      - id: skinned
        mesh: box
        array: {count: 2, offset: [3, 0, 0]}
        skin:
          joints: [j_left, j_right]
      - id: ball
        mesh: sphere
        "y": 2
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[uint32]string)
	skinned := 0
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			if prev, ok := ids[p.MeshID]; ok {
				t.Fatalf("MeshID %d names parts of %q and %q", p.MeshID, prev, d.Object)
			}
			ids[p.MeshID] = d.Object
			if p.Skin != nil {
				skinned++
			}
		}
	}
	if skinned != 2 || len(ids) != 3 {
		t.Fatalf("%d skinned parts and %d MeshIDs, want 2 skinned copies and 3 IDs", skinned, len(ids))
	}
	if built.Meshes != 3 {
		t.Fatalf("Meshes = %d, want 3: one for the sphere and one for each skinned copy", built.Meshes)
	}
}

// TestDeformedEnvelopeSkinTakesOneMeshID checks that each copy of a deformed, envelope-skinned box takes one MeshID across the deform and the skin bake, while a deformed box without a skin still trades the shared box ID for one of its own and an undeformed box keeps the shared one.
func TestDeformedEnvelopeSkinTakesOneMeshID(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: main
    objects:
      - id: j_left
        x: -1
      - id: j_right
        x: 1
      - id: bent_skin
        mesh: box
        array: {count: 2, offset: [3, 0, 0]}
        deform: [{kind: bend, angle: 90}]
        skin:
          joints: [j_left, j_right]
      - id: bent
        mesh: box
        x: -3
        deform: [{kind: bend, angle: 90}]
      - id: ball
        mesh: sphere
        "y": 2
      - id: crate
        mesh: box
        "y": -2
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[uint32]string)
	byObject := make(map[string]uint32)
	skinned := 0
	for _, d := range built.Drawables {
		for _, p := range d.Parts {
			if prev, ok := ids[p.MeshID]; ok {
				t.Fatalf("MeshID %d names parts of %q and %q", p.MeshID, prev, d.Object)
			}
			ids[p.MeshID] = d.Object
			byObject[d.Object] = p.MeshID
			if p.Skin != nil {
				skinned++
			}
		}
	}
	if skinned != 2 || len(ids) != 5 {
		t.Fatalf("%d skinned parts and %d MeshIDs, want 2 skinned copies and 5 IDs", skinned, len(ids))
	}
	// The deformed box still reserves the shared box ID that crate draws with, so there is no gap: one ID per skinned copy, the box, the deformed box and the sphere.
	if built.Meshes != 5 {
		t.Fatalf("Meshes = %d, want 5: one for each skinned copy, the shared box, the deformed box and the sphere", built.Meshes)
	}
	if byObject["bent"] == byObject["crate"] {
		t.Fatalf("the deformed box draws with the shared box MeshID %d", byObject["crate"])
	}
}
