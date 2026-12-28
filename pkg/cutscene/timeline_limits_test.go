package cutscene_test

import (
	"bytes"
	"image"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func renderBuiltSoftware(t *testing.T, built *scenemodel.Built, cam *scene3d.Camera, width, height int) *image.RGBA {
	t.Helper()
	sr := gpu.NewSoftwareRendererFromConfig(width, height, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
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
	r.SetViewport(float32(width), float32(height))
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
		t.Fatalf("software renderer error: %v", err)
	}
	src := sr.Image()
	out := image.NewRGBA(src.Bounds())
	copy(out.Pix, src.Pix)
	return out
}

func assertFloatNear(t *testing.T, label string, got, want, tol float32) {
	t.Helper()
	if !(math.Abs(float64(got-want)) <= float64(tol)) {
		t.Fatalf("%s = %v, want %v (tol %v)", label, got, want, tol)
	}
}

func TestTimeline3DLimitsReproAndGoldenRender(t *testing.T) {
	sceneYAML := `version: 4
name: Limits
layers:
  - name: level
    objects:
      - id: cam
        posZ: 8
        "y": 2
        camera:
          current: true
      - id: sun
        rotX: -0.8
        light:
          kind: directional
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: crate
        "y": 0.5
        mesh: box
        limits:
          x: {min: -2, max: 2}
          rotY: {max: 0.8}
`
	animYAML := `type: animation
version: 1
name: Slide
length: 2
tracks:
  - property: x
    keys:
      - time: 0
        value: 0
      - time: 2
        value: 5
  - property: rotY
    keys:
      - time: 0
        value: 0
      - time: 2
        value: 3
`
	cutsceneYAML := `version: 2
kind: timeline
scene: scenes/limits.scene.yaml
length: 2s
tracks:
  - id: slide
    kind: animation
    target: crate
    clips:
      - start: 0s
        duration: 2s
        animation: anims/slide.animation.yaml
        hold: true
`
	fsys := fstest.MapFS{
		"anims/slide.animation.yaml": {Data: []byte(animYAML)},
	}
	cs, err := cutscene.Parse([]byte(cutsceneYAML))
	if err != nil {
		t.Fatalf("cutscene.Parse: %v", err)
	}

	// Path A: Seek directly to t=2s.
	docSeek, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse: %v", err)
	}
	builtSeek, err := scenemodel.Build(docSeek, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	pSeek, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		FS:      fsys,
		Scene3D: &cutscene.Scene3DTarget{Built: builtSeek, Doc: docSeek},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer seek: %v", err)
	}
	pSeek.Seek(2 * time.Second)

	// Path B: Stepped Update to t=2s.
	docStep, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse step: %v", err)
	}
	builtStep, err := scenemodel.Build(docStep, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build step: %v", err)
	}
	pStep, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		FS:      fsys,
		Scene3D: &cutscene.Scene3DTarget{Built: builtStep, Doc: docStep},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer step: %v", err)
	}
	pStep.Play()
	for range 20 {
		pStep.Update(100 * time.Millisecond)
	}

	wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.8)
	for name, pair := range map[string]struct {
		doc   *sceneformat.SceneDoc
		built *scenemodel.Built
	}{
		"Seek":   {docSeek, builtSeek},
		"Update": {docStep, builtStep},
	} {
		crateDoc := &pair.doc.Layers[0].Objects[3]
		crateNode := pair.built.Objects["crate"]
		assertFloatNear(t, name+" doc.X", crateDoc.X, 2, 1e-5)
		assertFloatNear(t, name+" doc.RotY", crateDoc.RotY, 0.8, 1e-5)
		assertFloatNear(t, name+" node.Pos.X", crateNode.Local.Pos.X, 2, 1e-5)
		assertFloatNear(t, name+" node.Pos.Y", crateNode.Local.Pos.Y, 0.5, 1e-5)
		assertQuatNear(t, name+" node.Rot", crateNode.Local.Rot, wantRot, 1e-4)
	}

	// Golden render: repro at t=2s matches a static scene with crate at x: 2, rotY: 0.8.
	staticYAML := `version: 4
name: LimitsStatic
layers:
  - name: level
    objects:
      - id: cam
        posZ: 8
        "y": 2
        camera:
          current: true
      - id: sun
        rotX: -0.8
        light:
          kind: directional
      - id: floor
        scaleX: 8
        scaleZ: 8
        mesh: plane
      - id: crate
        x: 2
        "y": 0.5
        rotY: 0.8
        mesh: box
`
	staticDoc, err := sceneformat.Parse([]byte(staticYAML))
	if err != nil {
		t.Fatalf("sceneformat.Parse static: %v", err)
	}
	const w, h = 96, 64
	staticBuilt, err := scenemodel.Build(staticDoc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("scenemodel.Build static: %v", err)
	}
	aspect := float32(w) / float32(h)
	staticCam, ok := staticBuilt.ActiveCamera(aspect)
	if !ok {
		t.Fatal("static ActiveCamera missing")
	}
	wantImg := renderBuiltSoftware(t, staticBuilt, staticCam, w, h)

	seekCam, _ := builtSeek.ActiveCamera(aspect)
	gotSeekImg := renderBuiltSoftware(t, builtSeek, seekCam, w, h)
	if !bytes.Equal(gotSeekImg.Pix, wantImg.Pix) {
		t.Fatal("golden render mismatch between Seek(2s) limited repro and static crate at (x=2, rotY=0.8)")
	}

	stepCam, _ := builtStep.ActiveCamera(aspect)
	gotStepImg := renderBuiltSoftware(t, builtStep, stepCam, w, h)
	if !bytes.Equal(gotStepImg.Pix, wantImg.Pix) {
		t.Fatal("golden render mismatch between stepped Update(2s) limited repro and static crate at (x=2, rotY=0.8)")
	}
}

func TestTimeline3DLimitsAnimationHoldAndEaseBlend(t *testing.T) {
	animYAML := `type: animation
version: 1
name: Slide
length: 1
tracks:
  - property: x
    keys:
      - time: 0
        value: 4
      - time: 1
        value: 4
`
	fsys := fstest.MapFS{"anims/push.animation.yaml": {Data: []byte(animYAML)}}
	makeScene := func() (*sceneformat.SceneDoc, *scenemodel.Built) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{{
					ID:     "piston",
					X:      0,
					Mesh:   sceneformat.MeshBox,
					Limits: map[string]sceneformat.TransformLimit{"x": {Min: sceneformat.Float32(0), Max: sceneformat.Float32(2)}},
				}},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return doc, built
	}
	checkClip := func(clip cutscene.Clip, at time.Duration, wantX float32) {
		cs := cutscene.Cutscene{
			Version: cutscene.CurrentVersion,
			Kind:    cutscene.KindTimeline,
			Length:  cutscene.Duration(2 * time.Second),
			Tracks: []cutscene.Track{{
				ID:     "anim",
				Kind:   cutscene.TrackAnimation,
				Target: "piston",
				Clips:  []cutscene.Clip{clip},
			}},
		}
		docSeek, builtSeek := makeScene()
		pSeek, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
			FS:      fsys,
			Scene3D: &cutscene.Scene3DTarget{Built: builtSeek, Doc: docSeek},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer seek: %v", err)
		}
		pSeek.Seek(at)

		docStep, builtStep := makeScene()
		pStep, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
			FS:      fsys,
			Scene3D: &cutscene.Scene3DTarget{Built: builtStep, Doc: docStep},
		})
		if err != nil {
			t.Fatalf("NewTimelinePlayer step: %v", err)
		}
		pStep.Play()
		for elapsed := time.Duration(0); elapsed < at; elapsed += 50 * time.Millisecond {
			step := min(50*time.Millisecond, at-elapsed)
			pStep.Update(step)
		}

		assertFloatNear(t, "seek doc.X", docSeek.Layers[0].Objects[0].X, wantX, 1e-4)
		assertFloatNear(t, "seek node.Pos.X", builtSeek.Objects["piston"].Local.Pos.X, wantX, 1e-4)
		assertFloatNear(t, "step doc.X", docStep.Layers[0].Objects[0].X, wantX, 1e-4)
		assertFloatNear(t, "step node.Pos.X", builtStep.Objects["piston"].Local.Pos.X, wantX, 1e-4)
	}

	blendClip := cutscene.Clip{
		Start:     0,
		Duration:  cutscene.Duration(time.Second),
		Animation: "anims/push.animation.yaml",
		EaseIn:    cutscene.Duration(400 * time.Millisecond),
		EaseOut:   cutscene.Duration(400 * time.Millisecond),
	}
	// At 100ms: easeIn weight = 0.25 -> unclamped blend = 1.0 (inside [0, 2]).
	checkClip(blendClip, 100*time.Millisecond, 1.0)
	// At 300ms: easeIn weight = 0.75 -> unclamped blend = 3.0 -> clamped to 2.0.
	checkClip(blendClip, 300*time.Millisecond, 2.0)
	// At 700ms: easeOut weight = 0.75 -> unclamped blend = 3.0 -> clamped to 2.0.
	checkClip(blendClip, 700*time.Millisecond, 2.0)
	// At 900ms: easeOut weight = 0.25 -> unclamped blend = 1.0 (inside [0, 2]).
	checkClip(blendClip, 900*time.Millisecond, 1.0)

	holdClip := cutscene.Clip{
		Start:     0,
		Duration:  cutscene.Duration(time.Second),
		Animation: "anims/push.animation.yaml",
		EaseIn:    cutscene.Duration(400 * time.Millisecond),
		Hold:      new(true),
	}
	// At 1500ms (past end, hold: true): value = 4.0 -> clamped to 2.0.
	checkClip(holdClip, 1500*time.Millisecond, 2.0)
}

func TestTimeline3DLimitsMove3DActorAndCameraTarget(t *testing.T) {
	makeScene := func() (*sceneformat.SceneDoc, *scenemodel.Built) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "hero",
						Mesh: sceneformat.MeshBox,
						Limits: map[string]sceneformat.TransformLimit{
							"x":      {Min: sceneformat.Float32(-1), Max: sceneformat.Float32(2)},
							"y":      {Min: sceneformat.Float32(0)},
							"rotY":   {Max: sceneformat.Float32(0.5)},
							"scaleX": {Min: sceneformat.Float32(0.5), Max: sceneformat.Float32(1.5)},
						},
					},
				},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return doc, built
	}
	toPos := [3]float32{6, -2, 0}
	toRot := [3]float32{0, 75, 0} // 75 deg = 1.309 rad > 0.5 rad (inside Euler principal branch)
	toScale := [3]float32{3, 1, 1}
	camPos := [3]float32{2, 2, 10}
	cs := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{
			{
				ID:     "actor",
				Kind:   cutscene.TrackActor,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(time.Second),
					Action:   cutscene.ActionMove3D,
					ToPos:    &toPos,
					ToRot:    &toRot,
					ToScale:  &toScale,
				}},
			},
			{
				ID:   "cam",
				Kind: cutscene.TrackCamera,
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(time.Second),
					Action:   cutscene.ActionShot,
					Pos:      &camPos,
					Target:   "hero",
				}},
			},
		},
	}

	var seekCbPos math3d.Vec3
	docSeek, builtSeek := makeScene()
	pSeek, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{
			Built: builtSeek,
			Doc:   docSeek,
			OnActorPose3D: func(id string, pos math3d.Vec3, yaw float32) {
				if id == "hero" {
					seekCbPos = pos
				}
			},
		},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer seek: %v", err)
	}
	pSeek.Seek(time.Second)

	docStep, builtStep := makeScene()
	pStep, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtStep, Doc: docStep},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer step: %v", err)
	}
	pStep.Play()
	for range 10 {
		pStep.Update(100 * time.Millisecond)
	}

	wantRot := math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.5)
	for name, p := range map[string]struct {
		pl    *cutscene.TimelinePlayer
		doc   *sceneformat.SceneDoc
		built *scenemodel.Built
	}{
		"Seek":   {pSeek, docSeek, builtSeek},
		"Update": {pStep, docStep, builtStep},
	} {
		o := &p.doc.Layers[0].Objects[0]
		n := p.built.Objects["hero"]
		assertFloatNear(t, name+" doc.X", o.X, 2, 1e-4)
		assertFloatNear(t, name+" doc.Y", o.Y, 0, 1e-4)
		assertFloatNear(t, name+" doc.RotY", o.RotY, 0.5, 1e-4)
		assertFloatNear(t, name+" doc.ScaleX", o.EffectiveScaleX(), 1.5, 1e-4)
		assertFloatNear(t, name+" node.Pos.X", n.Local.Pos.X, 2, 1e-4)
		assertFloatNear(t, name+" node.Pos.Y", n.Local.Pos.Y, 0, 1e-4)
		assertFloatNear(t, name+" node.Scale.X", n.Local.Scale.X, 1.5, 1e-4)
		assertQuatNear(t, name+" node.Rot", n.Local.Rot, wantRot, 1e-4)

		pos, _, ok := p.pl.ActorPose3D("hero")
		if !ok {
			t.Fatalf("%s: ActorPose3D not tracked", name)
		}
		assertFloatNear(t, name+" ActorPose3D.X", pos.X, 2, 1e-4)
		assertFloatNear(t, name+" ActorPose3D.Y", pos.Y, 0, 1e-4)

		// Camera at (2, 2, 10) targeting hero must look at clamped (2, 0, 0), not (6, -2, 0).
		cam, ok := p.pl.Camera3D()
		if !ok {
			t.Fatalf("%s: Camera3D false", name)
		}
		wantCam := cam
		wantCam.LookAt(math3d.Vec3{X: 2, Y: 0, Z: 0}, math3d.Vec3Up())
		assertQuatNear(t, name+" camera LookAt clamped hero", cam.Rot, wantCam.Rot, 1e-4)
	}
	assertFloatNear(t, "OnActorPose3D.X", seekCbPos.X, 2, 1e-4)
	assertFloatNear(t, "OnActorPose3D.Y", seekCbPos.Y, 0, 1e-4)

	// Also verify toYaw (without toRot) clamps rotY directly and rebuilds node rotation.
	toYaw := float32(120)
	yawCS := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			ID:     "actor",
			Kind:   cutscene.TrackActor,
			Target: "hero",
			Clips: []cutscene.Clip{{
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionMove3D,
				ToYaw:    &toYaw,
			}},
		}},
	}
	docYaw, builtYaw := makeScene()
	pYaw, err := cutscene.NewTimelinePlayer(yawCS, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtYaw, Doc: docYaw},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer toYaw: %v", err)
	}
	pYaw.Seek(time.Second)
	assertFloatNear(t, "toYaw doc.RotY", docYaw.Layers[0].Objects[0].RotY, 0.5, 1e-4)
	assertQuatNear(t, "toYaw node.Rot", builtYaw.Objects["hero"].Local.Rot, wantRot, 1e-4)
}

func TestTimeline3DLimitsAfterIKAndAim(t *testing.T) {
	// IK chain: upper -> lower -> end along +X (lengths 1 and 1); goal at (0, 1.5, 0) requires upper rotZ > 0.3.
	makeIKScene := func() (*sceneformat.SceneDoc, *scenemodel.Built) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "rig",
				Objects: []sceneformat.ObjectDoc{{
					ID: "upper",
					Limits: map[string]sceneformat.TransformLimit{
						"rotZ": {Min: sceneformat.Float32(-0.3), Max: sceneformat.Float32(0.3)},
					},
					Children: []sceneformat.ObjectDoc{{
						ID: "lower",
						X:  1,
						Children: []sceneformat.ObjectDoc{{
							ID: "end",
							X:  1,
						}},
					}},
				}},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build IK: %v", err)
		}
		return doc, built
	}
	goal := [3]float32{0, 1.5, 0}
	pole := [3]float32{0, 0, 1}
	ikCS := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			ID:    "arm",
			Kind:  cutscene.TrackIK,
			Upper: "upper",
			Lower: "lower",
			End:   "end",
			Clips: []cutscene.Clip{{
				Start:     0,
				Duration:  cutscene.Duration(time.Second),
				TargetPos: &goal,
				Pole:      &pole,
			}},
		}},
	}

	docSeek, builtSeek := makeIKScene()
	pSeek, err := cutscene.NewTimelinePlayer(ikCS, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtSeek, Doc: docSeek},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer IK seek: %v", err)
	}
	pSeek.Seek(500 * time.Millisecond)

	docStep, builtStep := makeIKScene()
	pStep, err := cutscene.NewTimelinePlayer(ikCS, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtStep, Doc: docStep},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer IK step: %v", err)
	}
	pStep.Play()
	for range 5 {
		pStep.Update(100 * time.Millisecond)
	}

	uSeek := &docSeek.Layers[0].Objects[0]
	uStep := &docStep.Layers[0].Objects[0]
	assertFloatNear(t, "IK upper seek rotZ", uSeek.RotZ, 0.3, 1e-4)
	assertFloatNear(t, "IK upper step rotZ", uStep.RotZ, 0.3, 1e-4)
	assertQuatNear(t, "IK upper node seek vs step", builtSeek.Objects["upper"].Local.Rot, builtStep.Objects["upper"].Local.Rot, 1e-4)
	wantUpperRot := sceneformat.ObjectLocalTransform3D(uSeek).Rot
	assertQuatNear(t, "IK upper node matches clamped doc", builtSeek.Objects["upper"].Local.Rot, wantUpperRot, 1e-4)

	// Aim track clamped by object rotY limit.
	docAim := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "level",
			Objects: []sceneformat.ObjectDoc{{
				ID: "turret",
				Limits: map[string]sceneformat.TransformLimit{
					"rotY": {Min: sceneformat.Float32(-0.4), Max: sceneformat.Float32(0.4)},
				},
			}},
		}},
	}
	builtAim, err := scenemodel.Build(docAim, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build aim: %v", err)
	}
	aimTarget := [3]float32{-10, 0, 0} // yaw = +pi/2 > 0.4
	aimCS := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			ID:     "aim",
			Kind:   cutscene.TrackAim,
			Target: "turret",
			Clips: []cutscene.Clip{{
				Start:     0,
				Duration:  cutscene.Duration(time.Second),
				TargetPos: &aimTarget,
				Axis:      "yaw",
			}},
		}},
	}
	pAim, err := cutscene.NewTimelinePlayer(aimCS, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtAim, Doc: docAim},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer aim: %v", err)
	}
	pAim.Seek(500 * time.Millisecond)
	turret := &docAim.Layers[0].Objects[0]
	assertFloatNear(t, "aim turret rotY", turret.RotY, 0.4, 1e-4)
	assertQuatNear(t, "aim turret node Rot", builtAim.Objects["turret"].Local.Rot, math3d.QuatFromAxisAngle(math3d.Vec3{Y: 1}, 0.4), 1e-4)
}

func TestTimeline2DLimitsActorsAnimationsAndCamera(t *testing.T) {
	atlas := &sprite.Atlas{
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", W: 16, H: 16, Width: 16, Height: 16},
		},
	}
	animYAML := `type: animation
version: 1
name: SpinScale
length: 1
tracks:
  - property: rotation
    keys:
      - time: 0
        value: 0
      - time: 1
        value: 3
  - property: scaleX
    keys:
      - time: 0
        value: 1
      - time: 1
        value: 0.1
`
	fsys := fstest.MapFS{"anims/spin.animation.yaml": {Data: []byte(animYAML)}}
	makeBuilt2D := func() *sceneformat.BuiltScene {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Camera:  &sceneformat.CameraDoc{X: 0, Y: 0},
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{{
					ID:     "hero",
					X:      0,
					Y:      0,
					Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
					Limits: map[string]sceneformat.TransformLimit{
						"x":        {Min: sceneformat.Float32(-50), Max: sceneformat.Float32(100)},
						"y":        {Max: sceneformat.Float32(40)},
						"rotation": {Max: sceneformat.Float32(1.0)},
						"scaleX":   {Min: sceneformat.Float32(0.5)},
					},
				}},
			}},
		}
		built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"main": atlas})
		if err != nil {
			t.Fatalf("Build 2D: %v", err)
		}
		return built
	}
	toX, toY := float32(300), float32(120)
	cs := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{
			{
				ID:     "walk",
				Kind:   cutscene.TrackActor,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(time.Second),
					Action:   cutscene.ActionWalk,
					ToX:      &toX,
					ToY:      &toY,
				}},
			},
			{
				ID:     "spin",
				Kind:   cutscene.TrackAnimation,
				Target: "hero",
				Clips: []cutscene.Clip{{
					Start:     0,
					Duration:  cutscene.Duration(time.Second),
					Animation: "anims/spin.animation.yaml",
					Hold:      new(true),
				}},
			},
			{
				ID:   "cam",
				Kind: cutscene.TrackCamera,
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(time.Second),
					Action:   cutscene.ActionFollow,
					Target:   "hero",
				}},
			},
		},
	}

	builtSeek := makeBuilt2D()
	pSeek, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{Scene: builtSeek, FS: fsys})
	if err != nil {
		t.Fatalf("NewTimelinePlayer 2D seek: %v", err)
	}
	pSeek.Seek(time.Second)

	builtStep := makeBuilt2D()
	pStep, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{Scene: builtStep, FS: fsys})
	if err != nil {
		t.Fatalf("NewTimelinePlayer 2D step: %v", err)
	}
	pStep.Play()
	for range 10 {
		pStep.Update(100 * time.Millisecond)
	}

	for name, pair := range map[string]struct {
		pl    *cutscene.TimelinePlayer
		built *sceneformat.BuiltScene
	}{
		"Seek":   {pSeek, builtSeek},
		"Update": {pStep, builtStep},
	} {
		bo := pair.built.Object("hero")
		assertFloatNear(t, name+" doc.X", bo.Doc.X, 100, 1e-4)
		assertFloatNear(t, name+" doc.Y", bo.Doc.Y, 40, 1e-4)
		assertFloatNear(t, name+" doc.Rotation", bo.Doc.Rotation, 1.0, 1e-4)
		assertFloatNear(t, name+" doc.ScaleX", bo.Doc.EffectiveScaleX(), 0.5, 1e-4)
		assertFloatNear(t, name+" sprite.X", bo.Sprite.X, 100, 1e-4)
		assertFloatNear(t, name+" sprite.Y", bo.Sprite.Y, 40, 1e-4)
		assertFloatNear(t, name+" sprite.Rotation", bo.Sprite.Rotation, 1.0, 1e-4)
		assertFloatNear(t, name+" sprite.ScaleX", bo.Sprite.ScaleX, 0.5, 1e-4)
		ax, ay, ok := pair.pl.ActorPosition("hero")
		if !ok {
			t.Fatalf("%s: ActorPosition false", name)
		}
		assertFloatNear(t, name+" ActorPosition.X", ax, 100, 1e-4)
		assertFloatNear(t, name+" ActorPosition.Y", ay, 40, 1e-4)
		cx, cy, _, ok := pair.pl.CameraState()
		if !ok {
			t.Fatalf("%s: CameraState false", name)
		}
		assertFloatNear(t, name+" CameraState.X", cx, 100, 1e-4)
		assertFloatNear(t, name+" CameraState.Y", cy, 40, 1e-4)
	}
}

func TestTimeline3DLimitsAfterDriverParentCopyAndCameraMove(t *testing.T) {
	makeScene := func() (*sceneformat.SceneDoc, *scenemodel.Built) {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "level",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:   "driver_target",
						X:    0,
						Mesh: sceneformat.MeshBox,
						Limits: map[string]sceneformat.TransformLimit{
							"x": {Min: sceneformat.Float32(-1), Max: sceneformat.Float32(2)},
						},
					},
					{
						ID:   "src",
						X:    0,
						Mesh: sceneformat.MeshBox,
					},
					{
						ID:   "copied",
						X:    0,
						Mesh: sceneformat.MeshBox,
						Limits: map[string]sceneformat.TransformLimit{
							"x": {Max: sceneformat.Float32(1.5)},
						},
					},
					{
						ID:   "carried",
						X:    0,
						Mesh: sceneformat.MeshBox,
						Limits: map[string]sceneformat.TransformLimit{
							"x": {Max: sceneformat.Float32(3)},
						},
					},
				},
			}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return doc, built
	}

	toPos := [3]float32{8, 0, 0}
	camFrom := [3]float32{2, 2, 10}
	camTo := [3]float32{2, 2, 10}
	cs := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(2 * time.Second),
		Tracks: []cutscene.Track{
			{
				ID:       "drive_x",
				Kind:     cutscene.TrackDriver,
				Target:   "driver_target",
				Property: "x",
				Expr:     "4 + 4 * t", // 4 at t=0s, 12 at t=2s -> always clamped to 2
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(2 * time.Second),
					Hold:     new(true),
				}},
			},
			{
				ID:     "move_src",
				Kind:   cutscene.TrackActor,
				Target: "src",
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(2 * time.Second),
					Action:   cutscene.ActionMove3D,
					ToPos:    &toPos,
				}},
			},
			{
				ID:     "carry",
				Kind:   cutscene.TrackParent,
				Target: "carried",
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(2 * time.Second),
					Parent:   "src",
				}},
			},
			{
				ID:     "copy_x",
				Kind:   cutscene.TrackCopy,
				Target: "copied",
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(2 * time.Second),
					Target:   "src",
					Location: "x",
				}},
			},
			{
				ID:   "cam_move",
				Kind: cutscene.TrackCamera,
				Clips: []cutscene.Clip{{
					Start:    0,
					Duration: cutscene.Duration(2 * time.Second),
					Action:   cutscene.ActionMove,
					FromPos:  &camFrom,
					ToPos:    &camTo,
					Target:   "driver_target",
				}},
			},
		},
	}

	docSeek, builtSeek := makeScene()
	pSeek, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtSeek, Doc: docSeek},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer seek: %v", err)
	}
	pSeek.Seek(time.Second)

	docStep, builtStep := makeScene()
	pStep, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: builtStep, Doc: docStep},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer step: %v", err)
	}
	pStep.Play()
	for range 10 {
		pStep.Update(100 * time.Millisecond)
	}

	for name, pair := range map[string]struct {
		pl    *cutscene.TimelinePlayer
		doc   *sceneformat.SceneDoc
		built *scenemodel.Built
	}{
		"Seek":   {pSeek, docSeek, builtSeek},
		"Update": {pStep, docStep, builtStep},
	} {
		objs := pair.doc.Layers[0].Objects
		assertFloatNear(t, name+" driver_target doc.X", objs[0].X, 2, 1e-4)
		assertFloatNear(t, name+" driver_target node.Pos.X", pair.built.Objects["driver_target"].Local.Pos.X, 2, 1e-4)
		assertFloatNear(t, name+" copied doc.X", objs[2].X, 1.5, 1e-4)
		assertFloatNear(t, name+" copied node.Pos.X", pair.built.Objects["copied"].Local.Pos.X, 1.5, 1e-4)
		assertFloatNear(t, name+" carried doc.X", objs[3].X, 3, 1e-4)
		assertFloatNear(t, name+" carried node.Pos.X", pair.built.Objects["carried"].Local.Pos.X, 3, 1e-4)

		// ActionMove from (2,2,10) to (2,2,10) targeting driver_target queries worldPos3DAtTime at start (0s) and curAt (1s).
		// Both must clamp driver_target to (2,0,0), so camera looks straight at (2,0,0), not interpolated from (4,0,0).
		cam, ok := pair.pl.Camera3D()
		if !ok {
			t.Fatalf("%s: Camera3D false", name)
		}
		wantCam := cam
		wantCam.LookAt(math3d.Vec3{X: 2, Y: 0, Z: 0}, math3d.Vec3Up())
		assertQuatNear(t, name+" camera move LookAt clamped driven target", cam.Rot, wantCam.Rot, 1e-4)
	}
}

func TestTimeline2DLimitsAfterDriver(t *testing.T) {
	atlas := &sprite.Atlas{
		Frames: map[string]sprite.Frame{
			"box": {Name: "box", W: 16, H: 16, Width: 16, Height: 16},
		},
	}
	makeBuilt2D := func() *sceneformat.BuiltScene {
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name: "world",
				Objects: []sceneformat.ObjectDoc{{
					ID:     "slider",
					X:      0,
					Y:      0,
					Sprite: &sceneformat.SpriteRef{Atlas: "main", Frame: "box"},
					Limits: map[string]sceneformat.TransformLimit{
						"x": {Min: sceneformat.Float32(-10), Max: sceneformat.Float32(100)},
					},
				}},
			}},
		}
		built, err := sceneformat.Build(doc, sceneformat.AtlasMap{"main": atlas})
		if err != nil {
			t.Fatalf("Build 2D: %v", err)
		}
		return built
	}
	cs := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(time.Second),
		Tracks: []cutscene.Track{{
			ID:       "drive_slider",
			Kind:     cutscene.TrackDriver,
			Target:   "slider",
			Property: "x",
			Expr:     "250 * t",
			Clips: []cutscene.Clip{{
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Hold:     new(true),
			}},
		}},
	}

	builtSeek := makeBuilt2D()
	pSeek, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{Scene: builtSeek})
	if err != nil {
		t.Fatalf("NewTimelinePlayer 2D seek: %v", err)
	}
	pSeek.Seek(time.Second)

	builtStep := makeBuilt2D()
	pStep, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{Scene: builtStep})
	if err != nil {
		t.Fatalf("NewTimelinePlayer 2D step: %v", err)
	}
	pStep.Play()
	for range 10 {
		pStep.Update(100 * time.Millisecond)
	}

	for name, pair := range map[string]struct {
		pl    *cutscene.TimelinePlayer
		built *sceneformat.BuiltScene
	}{
		"Seek":   {pSeek, builtSeek},
		"Update": {pStep, builtStep},
	} {
		bo := pair.built.Object("slider")
		assertFloatNear(t, name+" doc.X", bo.Doc.X, 100, 1e-4)
		assertFloatNear(t, name+" sprite.X", bo.Sprite.X, 100, 1e-4)
		ax, _, ok := pair.pl.ActorPosition("slider")
		if !ok {
			t.Fatalf("%s: ActorPosition false", name)
		}
		assertFloatNear(t, name+" ActorPosition.X", ax, 100, 1e-4)
	}
}
