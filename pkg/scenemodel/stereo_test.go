package scenemodel_test

import (
	"image"
	"math"
	"os"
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

type stereoAssetResolver struct {
	models map[string]*gltf.Document
	base   *scenemodel.Assets
}

func (s *stereoAssetResolver) Model(path string) (*gltf.Document, error) {
	if doc, ok := s.models[path]; ok {
		return doc, nil
	}
	return s.base.Model(path)
}

func stereoMorphCubeModel() *gltf.Document {
	v3 := func(x, y, z float32) math3d.Vec3 { return math3d.Vec3{X: x, Y: y, Z: z} }
	// Front-facing double-triangle quad at Z = 0.4 with an inflate morph target.
	pos := []math3d.Vec3{
		v3(-0.5, -0.5, 0.4),
		v3(0.5, -0.5, 0.4),
		v3(0.5, 0.5, 0.4),
		v3(-0.5, 0.5, 0.4),
	}
	nrm := []math3d.Vec3{v3(0, 0, 1), v3(0, 0, 1), v3(0, 0, 1), v3(0, 0, 1)}
	deltas := []math3d.Vec3{
		v3(-0.25, -0.25, 0.1),
		v3(0.25, -0.25, 0.1),
		v3(0.25, 0.25, 0.1),
		v3(-0.25, 0.25, 0.1),
	}
	prim := gltf.Primitive{
		Mode:      gltf.ModeTriangles,
		Material:  -1,
		Positions: pos,
		Normals:   nrm,
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
		Targets:   []gltf.MorphTarget{{Positions: deltas}},
	}
	return &gltf.Document{
		Scene:  0,
		Scenes: []gltf.Scene{{Roots: []int{0}}},
		Nodes:  []gltf.Node{{Name: "MorphBox", Mesh: 0, Parent: -1, Scale: math3d.Vec3One(), Rotation: math3d.QuatIdentity()}},
		Meshes: []gltf.Mesh{{
			Name:       "MorphBox",
			Primitives: []gltf.Primitive{prim},
			Weights:    []float32{0},
			Extras:     []byte(`{"targetNames":["inflate"]}`),
		}},
	}
}

func readBackTextureRGBA(t *testing.T, dev *gpu.Device, tex *gpu.Texture) *image.RGBA {
	t.Helper()
	td := tex.Desc()
	var pix []byte
	var readErr error
	dev.ReadTexture(tex, gpu.TextureRegion{Width: td.Width, Height: td.Height}, func(rgba []byte, err error) {
		pix = append([]byte(nil), rgba...)
		readErr = err
	})
	dev.WaitIdle()
	if readErr != nil {
		t.Fatalf("ReadTexture: %v", readErr)
	}
	img := image.NewRGBA(image.Rect(0, 0, int(td.Width), int(td.Height)))
	copy(img.Pix, pix)
	return img
}

func nonBackgroundCenterX(img *image.RGBA, bgR, bgG, bgB uint8) (float64, int) {
	b := img.Bounds()
	var sumX float64
	count := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			c := img.RGBAAt(x, y)
			dr := int(c.R) - int(bgR)
			dg := int(c.G) - int(bgG)
			db := int(c.B) - int(bgB)
			if dr < 0 {
				dr = -dr
			}
			if dg < 0 {
				dg = -dg
			}
			if db < 0 {
				db = -db
			}
			if dr+dg+db > 18 {
				sumX += float64(x)
				count++
			}
		}
	}
	if count == 0 {
		return 0, 0
	}
	return sumX / float64(count), count
}

func TestRendererDualEyePrepareOnceAndDistinctViews(t *testing.T) {
	const (
		eyeW = 96
		eyeH = 96
	)
	resolver := &stereoAssetResolver{
		models: map[string]*gltf.Document{
			"morph_box.glb": stereoMorphCubeModel(),
		},
		base: scenemodel.NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")),
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "stereo_dual_eye",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "sun", RotX: -0.7, RotY: 0.4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(3), Shadows: true}},
				{ID: "fill", X: 2, Y: 2, PosZ: 4, Light: &sceneformat.LightDoc{Kind: sceneformat.LightPoint, Intensity: sceneformat.Float32(8), Range: 15}},
				// Center skinned cylinder + morph box in front of Focus so parallax is clearly visible.
				{ID: "rig_center", X: -0.5, Y: -0.5, PosZ: 0, Model: "RiggedSimple.gltf"},
				{ID: "morph_box", X: 0.7, Y: 0.2, PosZ: 1.0, Model: "morph_box.glb"},
				// Far-off skinned cylinder outside both eyes' frustums and downstream of the sun (must be culled by skinCuller).
				{ID: "rig_far", X: -400, Y: 0, PosZ: 400, Model: "RiggedSimple.gltf"},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), resolver)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	sr := gpu.NewSoftwareRendererFromConfig(eyeW*2, eyeH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(eyeW, eyeH)

	leftTarget, err := render3d.NewMSAATarget(nil, dev, render3d.MSAATargetDesc{
		Label: "stereo.left", Width: eyeW, Height: eyeH,
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: 1,
	})
	if err != nil {
		t.Fatalf("NewMSAATarget left: %v", err)
	}
	defer func() { _ = leftTarget.Close() }()

	rightTarget, err := render3d.NewMSAATarget(nil, dev, render3d.MSAATargetDesc{
		Label: "stereo.right", Width: eyeW, Height: eyeH,
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: 1,
	})
	if err != nil {
		t.Fatalf("NewMSAATarget right: %v", err)
	}
	defer func() { _ = rightTarget.Close() }()

	// Center camera looking down -Z with wide eye separation so horizontal parallax is unmistakable at 96x96.
	center := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.5, Z: 5.5}, math3d.DegToRad(55), 1, 0.1, 100)
	stereo := scene3d.NewStereoCamera()
	stereo.EyeSeparation = 0.8
	stereo.Focus = 20.0
	stereo.Update(center)

	// Animate both the skinned bone and morph target weights before the dual-eye frame.
	if bone := built.Objects["rig_center"].FindByName("Bone.001"); bone != nil {
		local := bone.Local
		local.Rot = local.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.5))
		bone.SetLocal(local)
	}
	for _, d := range built.Drawables {
		if d.Object == "morph_box" {
			d.SetMorphWeights([]float32{0.85})
		}
	}

	clearColor := core.RGB(0x0c1018)
	shadowCalls := 0
	eyeTargets := [2]*render3d.MSAATarget{leftTarget, rightTarget}

	stats, err := r.PrepareStereo(stereo,
		func() error {
			shadowCalls++
			enc := dev.BeginEncoder()
			r.RecordShadows(enc)
			dev.Submit(enc.Finish())
			return nil
		},
		func(eye scenemodel.StereoEye, _ *scene3d.Camera, _ render3d.RenderStats) error {
			passDesc, err := eyeTargets[eye].RenderPassDesc(clearColor, 1.0)
			if err != nil {
				return err
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, passDesc)
			dev.Submit(enc.Finish())
			return nil
		},
	)
	if err != nil {
		t.Fatalf("PrepareStereo: %v", err)
	}
	dev.WaitIdle()

	// Skinning, morph evaluation, and shadows must execute ONCE per frame across both eyes.
	if shadowCalls != 1 {
		t.Fatalf("shadowCalls = %d, want 1", shadowCalls)
	}
	if stats.Frame.SkinPasses != 1 {
		t.Fatalf("SkinPasses = %d, want 1 (skinning must run once per dual-eye frame)", stats.Frame.SkinPasses)
	}
	if stats.Frame.MorphPasses != 1 {
		t.Fatalf("MorphPasses = %d, want 1 (morph sync must run once per dual-eye frame)", stats.Frame.MorphPasses)
	}
	if stats.Frame.SkinnedParts < 1 {
		t.Fatalf("SkinnedParts = %d, want >= 1", stats.Frame.SkinnedParts)
	}
	if stats.Frame.SkinCulledParts < 1 {
		t.Fatalf("SkinCulledParts = %d, want >= 1 for far rig", stats.Frame.SkinCulledParts)
	}
	if stats.Frame.MorphedParts < 1 {
		t.Fatalf("MorphedParts = %d, want >= 1 after SetMorphWeights", stats.Frame.MorphedParts)
	}
	if stats.Left.SkinnedParts < 1 || stats.Right.SkinnedParts != 0 {
		t.Fatalf("per-eye SkinnedParts: left=%d right=%d, want left>=1 right==0", stats.Left.SkinnedParts, stats.Right.SkinnedParts)
	}

	// Verify rendered left and right eye images are distinct and exhibit expected negative (crossed) parallax
	// since the objects at Z=0..1 are in front of Focus=20 (right eye sees them shifted LEFT of left eye).
	leftImg := readBackTextureRGBA(t, dev, leftTarget.OutputTexture())
	rightImg := readBackTextureRGBA(t, dev, rightTarget.OutputTexture())

	lx, lCount := nonBackgroundCenterX(leftImg, 0x0c, 0x10, 0x18)
	rx, rCount := nonBackgroundCenterX(rightImg, 0x0c, 0x10, 0x18)
	if lCount < 20 || rCount < 20 {
		t.Fatalf("expected rendered scene pixels in both eyes (left=%d, right=%d)", lCount, rCount)
	}
	if !(lx > rx+1.5) {
		t.Fatalf("expected crossed parallax (left centroid X > right centroid X for near scene), got leftX=%.2f rightX=%.2f", lx, rx)
	}

	// Composite both rendered eye textures with StereoCompositePass (SideBySide).
	compDst, err := dev.CreateTexture(nil, gpu.TextureDesc{
		Label: "stereo.comp", Width: eyeW * 2, Height: eyeH,
		Format: gpu.FormatRGBA8Unorm, Usage: gpu.TextureRenderAttachment | gpu.TextureCopySrc,
	})
	if err != nil {
		t.Fatalf("CreateTexture compDst: %v", err)
	}
	defer func() { _ = compDst.Close() }()

	compPass, err := render3d.NewStereoCompositePass(nil, dev, render3d.StereoCompositePassDesc{
		TargetFormat: gpu.FormatRGBA8Unorm,
		Mode:         render3d.StereoSideBySide,
	})
	if err != nil {
		t.Fatalf("NewStereoCompositePass: %v", err)
	}
	defer func() { _ = compPass.Close() }()

	enc := dev.BeginEncoder()
	if err := compPass.Encode(enc, leftTarget.OutputTexture(), rightTarget.OutputTexture(), compDst); err != nil {
		t.Fatalf("StereoCompositePass.Encode: %v", err)
	}
	dev.Submit(enc.Finish())
	dev.WaitIdle()

	compImg := readBackTextureRGBA(t, dev, compDst)
	if compImg.Bounds() != image.Rect(0, 0, eyeW*2, eyeH) {
		t.Fatalf("composited bounds = %v, want %v", compImg.Bounds(), image.Rect(0, 0, eyeW*2, eyeH))
	}

	// Second dual-eye frame with manual PrepareFrame + PrepareEye also increments SkinPasses/MorphPasses by exactly 1.
	if bone := built.Objects["rig_center"].FindByName("Bone.001"); bone != nil {
		local := bone.Local
		local.Rot = local.Rot.Mul(math3d.QuatFromAxisAngle(math3d.Vec3{X: 1}, 0.25))
		bone.SetLocal(local)
	}
	for _, d := range built.Drawables {
		if d.Object == "morph_box" {
			d.SetMorphWeights([]float32{0.35})
		}
	}
	rig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: 2}},
	}
	if err := r.PrepareFrame(rig, stereo.Left, stereo.Right); err != nil {
		t.Fatalf("PrepareFrame: %v", err)
	}
	if _, err := r.PrepareEye(stereo.Left); err != nil {
		t.Fatalf("PrepareEye(left): %v", err)
	}
	if _, err := r.PrepareEye(stereo.Right); err != nil {
		t.Fatalf("PrepareEye(right): %v", err)
	}
	fps := r.FramePrepStats()
	if fps.SkinPasses != 2 || fps.MorphPasses != 2 || fps.FrameSeq != 2 {
		t.Fatalf("after 2 dual-eye frames: FramePrepStats = %+v, want SkinPasses=2 MorphPasses=2 FrameSeq=2", fps)
	}
}

func TestRendererDualEyeUnionSkinCull(t *testing.T) {
	// Place two skinned rigs: one only visible to leftCam (x=-25), one only visible to rightCam (x=+25).
	// A dual-eye PrepareSceneFrame(leftCam, rightCam) must pose BOTH (neither culled), while a third rig at x=500 is culled.
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "union_skin_cull",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "left_only", X: -25, Y: 0, PosZ: 0, Model: "RiggedSimple.gltf"},
				{ID: "right_only", X: 25, Y: 0, PosZ: 0, Model: "RiggedSimple.gltf"},
				{ID: "far_out", X: 500, Y: 0, PosZ: 0, Model: "RiggedSimple.gltf"},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(os.DirFS("../gltf/testdata/khronos/RiggedSimple/glTF")))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	leftCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -25, Y: 1, Z: 10}, math3d.DegToRad(45), 1, 0.1, 100)
	rightCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 25, Y: 1, Z: 10}, math3d.DegToRad(45), 1, 0.1, 100)

	if err := r.PrepareSceneFrame(leftCam, rightCam); err != nil {
		t.Fatalf("PrepareSceneFrame: %v", err)
	}
	fps := r.FramePrepStats()
	if fps.SkinPasses != 1 {
		t.Fatalf("SkinPasses = %d, want 1", fps.SkinPasses)
	}
	if fps.SkinnedParts != 2 || fps.SkinCulledParts != 1 {
		t.Fatalf("union skin cull: SkinnedParts=%d SkinCulledParts=%d, want 2 and 1", fps.SkinnedParts, fps.SkinCulledParts)
	}

	lStats, err := r.PrepareEye(leftCam)
	if err != nil {
		t.Fatalf("PrepareEye(leftCam): %v", err)
	}
	rStats, err := r.PrepareEye(rightCam)
	if err != nil {
		t.Fatalf("PrepareEye(rightCam): %v", err)
	}
	if lStats.TotalDrawCalls == 0 || rStats.TotalDrawCalls == 0 {
		t.Fatalf("expected visible draws in both eyes: left=%d right=%d", lStats.TotalDrawCalls, rStats.TotalDrawCalls)
	}
	if r.FramePrepStats().SkinPasses != 1 {
		t.Fatalf("PrepareEye must not re-run skinning: SkinPasses = %d, want 1", r.FramePrepStats().SkinPasses)
	}
}

func TestRendererDualEyeErrorsAndClose(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "stereo_errors",
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{{ID: "box", Mesh: sceneformat.MeshBox}}}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(50), 1, 0.1, 100)

	// PrepareEye before PrepareFrame fails.
	if _, err := r.PrepareEye(cam); err == nil {
		t.Fatal("PrepareEye before PrepareFrame should return an error")
	}

	// PrepareStereoFrame with nil stereo or nil eye fails.
	if err := r.PrepareStereoFrame(nil); err == nil {
		t.Fatal("PrepareStereoFrame(nil) should return an error")
	}
	if err := r.PrepareStereoFrame(&scene3d.StereoCamera{}); err == nil {
		t.Fatal("PrepareStereoFrame with nil eyes should return an error")
	}

	// PrepareFrame with invalid LightRig (NaN intensity) fails and clears any prior prepared frame state.
	if err := r.PrepareSceneFrame(cam); err != nil {
		t.Fatalf("PrepareSceneFrame before failure: %v", err)
	}
	badRig := render3d.LightRig{
		Directional: []render3d.DirectionalLight{{Direction: math3d.Vec3{Y: -1}, Color: math3d.Vec3One(), Intensity: float32(math.NaN())}},
	}
	if err := r.PrepareFrame(badRig, cam); err == nil {
		t.Fatal("PrepareFrame with NaN light intensity should return an error")
	}
	if _, err := r.PrepareEye(cam); err == nil {
		t.Fatal("PrepareEye after failed PrepareFrame must return an error, not reuse stale frame state")
	}

	// Close is idempotent and rejects subsequent PrepareFrame/PrepareEye.
	if err := r.Close(); err != nil {
		t.Fatalf("first Close: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if err := r.PrepareSceneFrame(cam); err == nil {
		t.Fatal("PrepareSceneFrame after Close should return an error")
	}
	if _, err := r.PrepareEye(cam); err == nil {
		t.Fatal("PrepareEye after Close should return an error")
	}

	// Nil renderer FramePrepStats returns zero value.
	var nilR *scenemodel.Renderer
	if got := nilR.FramePrepStats(); got != (scenemodel.FramePrepStats{}) {
		t.Fatalf("nil FramePrepStats = %+v, want zero", got)
	}
}

func TestRendererDualEyeVisibilityNoOscillation(t *testing.T) {
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "dual_eye_vis",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{ID: "left_only", X: -25, Y: 0, PosZ: 0, Mesh: sceneformat.MeshBox},
				{ID: "right_only", X: 25, Y: 0, PosZ: 0, Mesh: sceneformat.MeshBox},
				{ID: "right_late", X: 25, Y: 2, PosZ: 0, Mesh: sceneformat.MeshBox},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// Hide right_late initially so it enters on frame 3.
	built.Objects["right_late"].SetVisible(false)

	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()

	leftCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: -25, Y: 0, Z: 10}, math3d.DegToRad(45), 1, 0.1, 100)
	rightCam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 25, Y: 0, Z: 10}, math3d.DegToRad(45), 1, 0.1, 100)

	runDualFrame := func() (entered, exited []string) {
		if err := r.PrepareSceneFrame(leftCam, rightCam); err != nil {
			t.Fatalf("PrepareSceneFrame: %v", err)
		}
		if _, err := r.PrepareEye(leftCam); err != nil {
			t.Fatalf("PrepareEye(left): %v", err)
		}
		if _, err := r.PrepareEye(rightCam); err != nil {
			t.Fatalf("PrepareEye(right): %v", err)
		}
		return append([]string(nil), r.EnteredObjects()...), append([]string(nil), r.ExitedObjects()...)
	}

	// Frame 1: both left_only and right_only enter; nothing exits.
	ent1, ex1 := runDualFrame()
	if len(ent1) != 2 || len(ex1) != 0 {
		t.Fatalf("frame 1: entered=%v exited=%v, want 2 entered and 0 exited", ent1, ex1)
	}
	if !r.Visible("left_only") || !r.Visible("right_only") || r.Visible("right_late") {
		t.Fatalf("frame 1 Visible mismatch: left=%v right=%v late=%v", r.Visible("left_only"), r.Visible("right_only"), r.Visible("right_late"))
	}

	// Frame 2: identical views must report ZERO entered and ZERO exited (no per-eye oscillation).
	ent2, ex2 := runDualFrame()
	if len(ent2) != 0 || len(ex2) != 0 {
		t.Fatalf("frame 2: entered=%v exited=%v, want empty (no oscillation)", ent2, ex2)
	}

	// Frame 3: left_only hides (exits), right_only stays, right_late becomes visible (enters).
	built.Objects["left_only"].SetVisible(false)
	built.Objects["right_late"].SetVisible(true)
	ent3, ex3 := runDualFrame()
	if len(ent3) != 1 || ent3[0] != "right_late" {
		t.Fatalf("frame 3 entered=%v, want [right_late]", ent3)
	}
	if len(ex3) != 1 || ex3[0] != "left_only" {
		t.Fatalf("frame 3 exited=%v, want [left_only]", ex3)
	}
	if r.Visible("left_only") || !r.Visible("right_only") || !r.Visible("right_late") {
		t.Fatalf("frame 3 Visible mismatch: left=%v right=%v late=%v", r.Visible("left_only"), r.Visible("right_only"), r.Visible("right_late"))
	}
}

func TestRendererDualEyeAutoExposureConsistent(t *testing.T) {
	const (
		eyeW = 48
		eyeH = 48
	)
	raw := `version: 4
name: stereo_auto_exp
environment:
  tonemapping: aces
  autoExposure:
    enabled: true
    speed: 2.0
    minEV: -4
    maxEV: 4
layers:
  - name: world
    objects:
      - id: sun
        rotX: -0.9
        light:
          kind: directional
          intensity: 4
      - id: wall
        posZ: -4
        scaleX: 20
        scaleY: 20
        scaleZ: 0.2
        mesh: box
`
	doc, err := sceneformat.Parse([]byte(raw))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRendererFromConfig(eyeW, eyeH, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	dev := sr.Device()

	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(eyeW, eyeH)

	leftTarget, err := render3d.NewMSAATarget(nil, dev, render3d.MSAATargetDesc{
		Label: "ae.left", Width: eyeW, Height: eyeH,
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: 1,
	})
	if err != nil {
		t.Fatalf("NewMSAATarget left: %v", err)
	}
	defer func() { _ = leftTarget.Close() }()
	rightTarget, err := render3d.NewMSAATarget(nil, dev, render3d.MSAATargetDesc{
		Label: "ae.right", Width: eyeW, Height: eyeH,
		ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: 1,
	})
	if err != nil {
		t.Fatalf("NewMSAATarget right: %v", err)
	}
	defer func() { _ = rightTarget.Close() }()

	center := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 4}, math3d.DegToRad(50), 1, 0.1, 100)
	stereo := scene3d.NewStereoCamera()
	stereo.EyeSeparation = 0.064
	stereo.Focus = 8.0
	stereo.Update(center)

	// Run two dual-eye frames with finite dt adaptation; on frame 2 eye 1 must NOT snap/converge to a different brightness.
	eyeTargets := [2]*render3d.MSAATarget{leftTarget, rightTarget}
	for frameIdx := range 2 {
		if frameIdx == 1 {
			// Raise sun intensity sharply so a single dt=1/60 step adapts partway while ConvergeAutoExposure would snap far brighter/darker.
			built.Lights[0].Doc.Intensity = sceneformat.Float32(40)
			r.AdvanceAutoExposure(1.0 / 60.0)
		}
		_, err := r.PrepareStereo(stereo, nil, func(eye scenemodel.StereoEye, _ *scene3d.Camera, _ render3d.RenderStats) error {
			desc, err := eyeTargets[eye].RenderPassDesc(core.RGB(0x000000), 1.0)
			if err != nil {
				return err
			}
			enc := dev.BeginEncoder()
			r.RecordScene(enc, desc)
			dev.Submit(enc.Finish())
			return nil
		})
		if err != nil {
			t.Fatalf("frame %d PrepareStereo: %v", frameIdx, err)
		}
		dev.WaitIdle()
	}

	leftImg := readBackTextureRGBA(t, dev, leftTarget.OutputTexture())
	rightImg := readBackTextureRGBA(t, dev, rightTarget.OutputTexture())
	lc := leftImg.RGBAAt(eyeW/2, eyeH/2)
	rc := rightImg.RGBAAt(eyeW/2, eyeH/2)
	diff := absInt(int(lc.R)-int(rc.R)) + absInt(int(lc.G)-int(rc.G)) + absInt(int(lc.B)-int(rc.B))
	if diff > 4 {
		t.Fatalf("binocular auto-exposure mismatch: left=%v right=%v (total channel diff=%d)", lc, rc, diff)
	}
}
