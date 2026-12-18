package cutscene_test

import (
	"bytes"
	"fmt"
	"io"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const spinSceneYAML = `
version: 4
name: Spin
layers:
  - name: main
    objects:
      - id: cam
        "y": 2
        posZ: 6
        camera:
          fov: 50
          current: true
      - id: cube
        mesh: box
      - id: ball
        x: 2
        mesh: sphere
`

const spinCutsceneYAML = `
version: 2
kind: timeline
scene: scenes/spin.scene.yaml
length: 2s
tracks:
  - id: cube
    kind: actor
    target: cube
    clips:
      - id: spin
        start: 0s
        duration: 2s
        easing: easeInOut
        action: move3d
        fromPos: [0, 0, 0]
        toPos: [0, 1, 0]
        toRot: [0, 90, 0]
        toScale: [2, 2, 2]
`

func TestSampleGLTFAnimationSpinRepro(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(spinSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}

	// Snapshot every node transform before sampling.
	origTransforms := make(map[string]math3d.Transform, len(built.Objects))
	for id, n := range built.Objects {
		origTransforms[id] = n.Local
	}

	cs, err := cutscene.Parse([]byte(spinCutsceneYAML))
	if err != nil {
		t.Fatalf("parse cutscene: %v", err)
	}
	player, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D:      &cutscene.Scene3DTarget{Built: built, Doc: doc},
		CutscenePath: "cutscenes/spin.cutscene.yaml",
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	anim, err := cutscene.SampleGLTFAnimation(player, built, 30)
	if err != nil {
		t.Fatalf("SampleGLTFAnimation: %v", err)
	}

	// Verify Built node transforms equal pre-sampling values and player is reset.
	if player.Time() != 0 {
		t.Errorf("player.Time() = %v after sampling, want 0", player.Time())
	}
	for id, orig := range origTransforms {
		got := built.Objects[id].Local
		if got != orig {
			t.Errorf("Built node %q transform mutated after sampling: got %+v, want %+v", id, got, orig)
		}
	}

	// Encode and check determinism.
	glb1, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
	if err != nil {
		t.Fatalf("EncodeGLB(1): %v", err)
	}
	glb2, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
	if err != nil {
		t.Fatalf("EncodeGLB(2): %v", err)
	}
	if !bytes.Equal(glb1, glb2) {
		t.Fatal("animated EncodeGLB output is not deterministic")
	}

	reloaded, err := gltf.Load(glb1, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}

	nodeIdxByName := make(map[string]int, len(reloaded.Nodes))
	for i := range reloaded.Nodes {
		nodeIdxByName[reloaded.Nodes[i].Name] = i
	}
	for _, want := range []string{"cam", "cube", "ball"} {
		if _, ok := nodeIdxByName[want]; !ok {
			t.Fatalf("missing node %q in reloaded GLB", want)
		}
	}
	cubeIdx := nodeIdxByName["cube"]

	if len(reloaded.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(reloaded.Animations))
	}
	ga := &reloaded.Animations[0]
	if ga.Name != "spin" {
		t.Errorf("animation name = %q, want %q", ga.Name, "spin")
	}
	if len(ga.Channels) != 3 {
		t.Fatalf("channels = %d, want 3 (translation, rotation, scale on cube only)", len(ga.Channels))
	}

	gotPaths := make(map[gltf.TargetPath]bool, 3)
	for _, ch := range ga.Channels {
		if ch.TargetNode != cubeIdx {
			t.Errorf("channel targets node %d (%q), want cube (%d)", ch.TargetNode, reloaded.Nodes[ch.TargetNode].Name, cubeIdx)
		}
		if ch.Interpolation != gltf.InterpolationLinear {
			t.Errorf("channel %s interpolation = %q, want LINEAR", ch.Path, ch.Interpolation)
		}
		if len(ch.Times) != 61 {
			t.Errorf("channel %s keyframe count = %d, want 61", ch.Path, len(ch.Times))
		}
		if ch.Times[0] != 0 || math.Abs(float64(ch.Times[len(ch.Times)-1]-2.0)) > 1e-6 {
			t.Errorf("channel %s time range = [%v, %v], want [0, 2.0]", ch.Path, ch.Times[0], ch.Times[len(ch.Times)-1])
		}
		gotPaths[ch.Path] = true
	}
	for _, p := range []gltf.TargetPath{gltf.PathTranslation, gltf.PathRotation, gltf.PathScale} {
		if !gotPaths[p] {
			t.Errorf("missing channel path %q on cube", p)
		}
	}

	// Verify Sample(t) matches cube.Local after TimelinePlayer.Seek(t) within 1e-4 at every sample time.
	for k := 0; k <= 60; k++ {
		tSec := float32(float64(k) / 30.0)
		dur := time.Duration(math.Round(float64(k) * float64(time.Second) / 30.0))
		player.Seek(dur)
		want := built.Objects["cube"].Local

		samples := ga.Sample(tSec)
		got := applyChannelSamples(cubeIdx, samples)
		assertVec3NearExport(t, "sample pos", got.Pos, want.Pos, 1e-4)
		assertQuatNearExport(t, "sample rot", got.Rot, want.Rot, 1e-4)
		assertVec3NearExport(t, "sample scale", got.Scale, want.Scale, 1e-4)
	}

	// Verify mid-frame time within easing linear interpolation tolerance.
	midSec := float32(1.0 + 1.0/60.0)
	player.Seek(time.Duration(math.Round(float64(midSec) * float64(time.Second))))
	wantMid := built.Objects["cube"].Local
	gotMid := applyChannelSamples(cubeIdx, ga.Sample(midSec))
	assertVec3NearExport(t, "mid-frame pos", gotMid.Pos, wantMid.Pos, 5e-3)
	assertQuatNearExport(t, "mid-frame rot", gotMid.Rot, wantMid.Rot, 5e-3)
	assertVec3NearExport(t, "mid-frame scale", gotMid.Scale, wantMid.Scale, 5e-3)
}

func TestSampleGLTFAnimationQuaternionDoubleCover(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(spinSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}

	// Sweep yaw from 0 to 270 degrees (crossing the 180-degree quaternion double cover).
	csYAML := `
version: 2
kind: timeline
scene: scenes/spin.scene.yaml
length: 1s
tracks:
  - id: cube
    kind: actor
    target: cube
    clips:
      - id: turn
        start: 0s
        duration: 1s
        action: move3d
        fromPos: [0, 0, 0]
        toPos: [0, 0, 0]
        fromYaw: 0
        toYaw: 270
`
	cs, err := cutscene.Parse([]byte(csYAML))
	if err != nil {
		t.Fatalf("parse cutscene: %v", err)
	}
	player, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	anim, err := cutscene.SampleGLTFAnimation(player, built, 30)
	if err != nil {
		t.Fatalf("SampleGLTFAnimation: %v", err)
	}
	glbBytes, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
	if err != nil {
		t.Fatalf("EncodeGLB: %v", err)
	}
	reloaded, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}

	var rotCh *gltf.AnimationChannel
	for i := range reloaded.Animations[0].Channels {
		ch := &reloaded.Animations[0].Channels[i]
		if ch.Path == gltf.PathRotation {
			rotCh = ch
			break
		}
	}
	if rotCh == nil {
		t.Fatal("missing rotation channel")
	}

	// Every consecutive pair of keyframe quaternions must have non-negative dot product.
	for k := 1; k < len(rotCh.Times); k++ {
		prev := math3d.Quat{
			X: rotCh.Values[(k-1)*4+0],
			Y: rotCh.Values[(k-1)*4+1],
			Z: rotCh.Values[(k-1)*4+2],
			W: rotCh.Values[(k-1)*4+3],
		}
		cur := math3d.Quat{
			X: rotCh.Values[k*4+0],
			Y: rotCh.Values[k*4+1],
			Z: rotCh.Values[k*4+2],
			W: rotCh.Values[k*4+3],
		}
		if dot := prev.Dot(cur); dot < 0 {
			t.Fatalf("keyframes %d -> %d have negative dot product %v (prev=%+v cur=%+v)", k-1, k, dot, prev, cur)
		}
	}

	// Verify mid-frame around the 180-degree crossing (t = 2/3 s) interpolates cleanly.
	midSec := float32(2.0/3.0 + 1.0/60.0)
	player.Seek(time.Duration(math.Round(float64(midSec) * float64(time.Second))))
	wantRot := built.Objects["cube"].Local.Rot
	gotRot := rotCh.Sample(midSec).Rotation
	assertQuatNearExport(t, "double-cover mid-frame rot", gotRot, wantRot, 1e-2)
}

func TestSampleGLTFAnimationCameraClips(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(spinSceneYAML))
	if err != nil {
		t.Fatalf("parse scene: %v", err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatalf("build scene: %v", err)
	}

	csYAML := `
version: 2
kind: timeline
scene: scenes/spin.scene.yaml
length: 1s
tracks:
  - id: cam_track
    kind: camera
    clips:
      - id: orbit
        start: 0s
        duration: 1s
        action: move
        fromPos: [0, 2, 6]
        toPos: [4, 3, 4]
        fromLookAt: [0, 0, 0]
        toLookAt: [0, 0, 0]
        fromFov: 45
        fov: 45
`
	cs, err := cutscene.Parse([]byte(csYAML))
	if err != nil {
		t.Fatalf("parse cutscene: %v", err)
	}
	player, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc, Aspect: 16.0 / 9.0},
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}

	anim, err := cutscene.SampleGLTFAnimation(player, built, 20)
	if err != nil {
		t.Fatalf("SampleGLTFAnimation: %v", err)
	}
	if len(anim.Skipped) != 0 {
		t.Fatalf("Skipped = %+v for a camera clip with a constant FOV, want none", anim.Skipped)
	}
	zoom, err := cutscene.Parse([]byte(strings.Replace(csYAML, "        fov: 45\n", "        fov: 70\n", 1)))
	if err != nil {
		t.Fatal(err)
	}
	zoomPlayer, err := cutscene.NewTimelinePlayer(zoom, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc, Aspect: 16.0 / 9.0},
	})
	if err != nil {
		t.Fatal(err)
	}
	zoomAnim, err := cutscene.SampleGLTFAnimation(zoomPlayer, built, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(zoomAnim.Skipped) != 1 || zoomAnim.Skipped[0].Target != cutscene.CutsceneCameraNodeName {
		t.Fatalf("Skipped = %+v for a camera clip zooming from 45 to 70 degrees, want one entry on %s", zoomAnim.Skipped, cutscene.CutsceneCameraNodeName)
	}
	glbBytes, err := scenemodel.EncodeGLB(built, scenemodel.GLBExportOptions{Animations: []scenemodel.GLBAnimation{anim}})
	if err != nil {
		t.Fatalf("EncodeGLB: %v", err)
	}
	reloaded, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}

	camNodeIdx := -1
	for i := range reloaded.Nodes {
		if reloaded.Nodes[i].Name == cutscene.CutsceneCameraNodeName {
			camNodeIdx = i
			break
		}
	}
	if camNodeIdx < 0 {
		t.Fatalf("missing %q node in exported GLB", cutscene.CutsceneCameraNodeName)
	}
	camNode := &reloaded.Nodes[camNodeIdx]
	if camNode.Camera < 0 || camNode.Camera >= len(reloaded.Cameras) {
		t.Fatalf("%q node has no attached glTF camera", cutscene.CutsceneCameraNodeName)
	}
	gc := reloaded.Cameras[camNode.Camera]
	if gc.Type != gltf.CameraPerspective {
		t.Fatalf("cutscene_camera type = %q, want perspective", gc.Type)
	}
	if math.Abs(float64(gc.YFOV-math3d.DegToRad(45))) > 1e-4 {
		t.Errorf("cutscene_camera yfov = %v, want %v", gc.YFOV, math3d.DegToRad(45))
	}

	ga := &reloaded.Animations[0]
	hasPos, hasRot := false, false
	for _, ch := range ga.Channels {
		if ch.TargetNode == camNodeIdx {
			switch ch.Path {
			case gltf.PathTranslation:
				hasPos = true
			case gltf.PathRotation:
				hasRot = true
			}
		}
	}
	if !hasPos || !hasRot {
		t.Fatalf("cutscene_camera channels: translation=%v rotation=%v, want both true", hasPos, hasRot)
	}

	// Verify view matrix matches TimelinePlayer.Camera3D() at every sample time.
	for k := 0; k <= 20; k++ {
		tSec := float32(float64(k) / 20.0)
		dur := time.Duration(math.Round(float64(k) * float64(time.Second) / 20.0))
		player.Seek(dur)
		wantCam, ok := player.Camera3D()
		if !ok {
			t.Fatalf("k=%d: Camera3D() returned ok=false", k)
		}
		ga.Apply(reloaded, tSec)
		gotCam := scene3d.Camera{
			Pos:        reloaded.Nodes[camNodeIdx].Translation,
			Rot:        reloaded.Nodes[camNodeIdx].Rotation,
			Projection: wantCam.Projection,
		}
		wantV := wantCam.ViewMatrix()
		gotV := gotCam.ViewMatrix()
		for i := range 16 {
			if math.Abs(float64(gotV[i]-wantV[i])) > 1e-4 {
				t.Fatalf("k=%d view[%d] = %v, want %v", k, i, gotV[i], wantV[i])
			}
		}
	}
}

func TestSampleGLTFAnimationNonIntegerLengthAndSinglePath(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(spinSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}

	// 1.05s at 30 fps: ceil(31.5) = 32 -> 33 samples, last clamped to 1.05s.
	// Only translation changes, so only a translation channel should be emitted.
	csYAML := `
version: 2
kind: timeline
scene: scenes/spin.scene.yaml
length: 1050ms
tracks:
  - id: cube
    kind: actor
    target: cube
    clips:
      - id: slide
        start: 0s
        duration: 1050ms
        action: move3d
        fromPos: [0, 0, 0]
        toPos: [0, 3, 0]
`
	cs, err := cutscene.Parse([]byte(csYAML))
	if err != nil {
		t.Fatal(err)
	}
	player, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatal(err)
	}

	anim, err := cutscene.SampleGLTFAnimation(player, built, 30)
	if err != nil {
		t.Fatalf("SampleGLTFAnimation: %v", err)
	}
	if len(anim.Times) != 33 {
		t.Fatalf("len(Times) = %d, want 33", len(anim.Times))
	}
	if math.Abs(float64(anim.Times[len(anim.Times)-1]-1.05)) > 1e-5 {
		t.Fatalf("last time = %v, want 1.05", anim.Times[len(anim.Times)-1])
	}
	for i := 1; i < len(anim.Times); i++ {
		if anim.Times[i] <= anim.Times[i-1] {
			t.Fatalf("Times not strictly increasing at %d: %v <= %v", i, anim.Times[i], anim.Times[i-1])
		}
	}
	if len(anim.Channels) != 1 || anim.Channels[0].Path != scenemodel.GLBPathTranslation {
		t.Fatalf("got %d channels (%+v), want single translation channel", len(anim.Channels), anim.Channels)
	}
}

func TestSampleGLTFAnimationErrors(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(spinSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
	if err != nil {
		t.Fatal(err)
	}
	cs, err := cutscene.Parse([]byte(spinCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	player, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
	})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := cutscene.SampleGLTFAnimation(nil, built, 30); err == nil {
		t.Error("nil player succeeded, want error")
	}
	if _, err := cutscene.SampleGLTFAnimation(player, nil, 30); err == nil {
		t.Error("nil built succeeded, want error")
	}
	for _, badFPS := range []int{-10, 0, 241, 1000} {
		if _, err := cutscene.SampleGLTFAnimation(player, built, badFPS); err == nil {
			t.Errorf("fps=%d succeeded, want error", badFPS)
		}
	}

	// 2D player rejected.
	cs2D, err := cutscene.Parse([]byte(`
version: 2
kind: timeline
length: 1s
tracks:
  - id: dlg
    kind: dialogue
    clips:
      - id: line1
        start: 0s
        duration: 1s
        line: hello
`))
	if err != nil {
		t.Fatal(err)
	}
	player2D, err := cutscene.NewTimelinePlayer(cs2D, cutscene.TimelineTarget{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cutscene.SampleGLTFAnimation(player2D, built, 30); err == nil {
		t.Error("2D player succeeded, want error")
	}
}

func applyChannelSamples(nodeIdx int, samples []gltf.ChannelSample) math3d.Transform {
	tr := math3d.TransformIdentity()
	for _, s := range samples {
		if s.Node != nodeIdx {
			continue
		}
		switch s.Path {
		case gltf.PathTranslation:
			tr.Pos = s.Translation
		case gltf.PathRotation:
			tr.Rot = s.Rotation
		case gltf.PathScale:
			tr.Scale = s.Scale
		}
	}
	return tr
}

func assertVec3NearExport(t *testing.T, label string, got, want math3d.Vec3, tol float64) {
	t.Helper()
	if math.Abs(float64(got.X-want.X)) > tol || math.Abs(float64(got.Y-want.Y)) > tol || math.Abs(float64(got.Z-want.Z)) > tol {
		t.Fatalf("%s = %+v, want %+v (tol %g)", label, got, want, tol)
	}
}

func assertQuatNearExport(t *testing.T, label string, got, want math3d.Quat, tol float64) {
	t.Helper()
	ga := got.Norm()
	wb := want.Norm()
	if ga.Dot(wb) < 0 {
		wb = math3d.Quat{X: -wb.X, Y: -wb.Y, Z: -wb.Z, W: -wb.W}
	}
	if math.Abs(float64(ga.X-wb.X)) > tol || math.Abs(float64(ga.Y-wb.Y)) > tol || math.Abs(float64(ga.Z-wb.Z)) > tol || math.Abs(float64(ga.W-wb.W)) > tol {
		t.Fatalf("%s = %+v, want %+v (tol %g)", label, ga, wb, tol)
	}
}

// TestSampleGLTFAnimationReportsDroppedTracks samples the #3765 repro, a box keyed on scaleY and material.baseColor and hidden by an activation track at 1 s, and requires GLBAnimation.Skipped and the ExportGLB report to name the material and activation tracks on the box and nothing for scaleY, while a TRS-only cutscene reports nothing and exports the same bytes as a clip without Skipped.
func TestSampleGLTFAnimationReportsDroppedTracks(t *testing.T) {
	const sceneYAML = `version: 4
layers:
  - name: main
    objects:
      - id: box
        mesh: box
`
	anims := map[string]string{
		"grow.animation.yaml": "type: animation\nversion: 1\nlength: 2\ntracks:\n  - property: scaleY\n    keys: [{time: 0, value: 1}, {time: 2, value: 2}]\n",
		"tint.animation.yaml": "type: animation\nversion: 1\nlength: 2\ntracks:\n  - property: material.baseColor\n    colors: [{time: 0, color: '#ff0000'}, {time: 2, color: '#0000ff'}]\n",
	}
	sample := func(t *testing.T, cutsceneYAML string) (*scenemodel.Built, scenemodel.GLBAnimation) {
		t.Helper()
		doc, err := sceneformat.Parse([]byte(sceneYAML))
		if err != nil {
			t.Fatal(err)
		}
		built, err := scenemodel.Build(doc, scene3d.NewNode("root"), nil)
		if err != nil {
			t.Fatal(err)
		}
		player, err := cutscene.NewTimelinePlayer(parseCutscene(t, cutsceneYAML), cutscene.TimelineTarget{
			Scene3D: &cutscene.Scene3DTarget{Built: built, Doc: doc},
			LoadAnimation: func(p string) (*resource.Animation, error) {
				src, ok := anims[p]
				if !ok {
					return nil, fmt.Errorf("no animation %q", p)
				}
				return parseAnimYAML(t, src), nil
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		anim, err := cutscene.SampleGLTFAnimation(player, built, 10)
		if err != nil {
			t.Fatal(err)
		}
		return built, anim
	}

	built, anim := sample(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, animation: grow.animation.yaml}
  - kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, animation: tint.animation.yaml}
  - kind: activation
    target: box
    clips:
      - {start: 0s, duration: 1s}
`)
	want := []scenemodel.ExportSkipped{
		{Kind: "animation_channel", Target: "box", Detail: "track 1 material.baseColor: material animation is not exported"},
		{Kind: "animation_channel", Target: "box", Detail: "track 2 activation: visibility changes are not exported"},
	}
	if !slices.Equal(anim.Skipped, want) {
		t.Fatalf("Skipped = %+v, want %+v", anim.Skipped, want)
	}
	if len(anim.Channels) != 1 || anim.Channels[0].Path != scenemodel.GLBPathScale {
		t.Fatalf("channels = %+v, want one scale channel", anim.Channels)
	}
	var report scenemodel.ExportReport
	if err := scenemodel.ExportGLB(built, io.Discard, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{anim}, Report: &report}); err != nil {
		t.Fatal(err)
	}
	var got []scenemodel.ExportSkipped
	for _, s := range report.Skipped {
		if s.Kind == "animation_channel" {
			got = append(got, s)
		}
	}
	if !slices.Equal(got, want) {
		t.Fatalf("report animation_channel entries = %+v, want %+v", got, want)
	}

	trsBuilt, trsAnim := sample(t, `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, animation: grow.animation.yaml}
`)
	if len(trsAnim.Skipped) != 0 {
		t.Fatalf("TRS-only Skipped = %+v, want none", trsAnim.Skipped)
	}
	export := func(a scenemodel.GLBAnimation) []byte {
		t.Helper()
		var buf bytes.Buffer
		if err := scenemodel.ExportGLB(trsBuilt, &buf, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{a}}); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}
	bare := trsAnim
	bare.Skipped = nil
	withSkips := trsAnim
	withSkips.Skipped = want
	if !bytes.Equal(export(trsAnim), export(bare)) || !bytes.Equal(export(bare), export(withSkips)) {
		t.Fatal("GLBAnimation.Skipped changes the exported bytes")
	}
}

// TestSampleGLTFAnimationMorphWeights samples a cutscene keying morph.thin on the AnimatedMorphCube and requires a weights channel on the cube's node whose values match TimelinePlayer.Seek at every key within 1e-6, restored weights after sampling, no skip entry for the morph track, and an ExportGLB round trip that plays the same weights from the exported mesh's targets (#3762).
func TestSampleGLTFAnimationMorphWeights(t *testing.T) {
	anim := newLinearAnim(2, linearTrack("cube", "morph.thin", 2, 0, 1))
	f, err := newMorphFixture(t, morphSceneYAML, morphCutsceneYAML, anim)
	if err != nil {
		t.Fatal(err)
	}
	cube := f.cubeDrawable(t)
	before := cube.MorphWeights()

	const fps = 10
	clip, err := cutscene.SampleGLTFAnimation(f.tl, f.built, fps)
	if err != nil {
		t.Fatal(err)
	}
	if got := cube.MorphWeights(); !slices.Equal(got, before) {
		t.Fatalf("weights after sampling = %v, want %v restored", got, before)
	}
	if len(clip.Skipped) != 0 {
		t.Fatalf("Skipped = %+v, want none for a morph track", clip.Skipped)
	}
	var weights *scenemodel.GLBChannel
	for i := range clip.Channels {
		if clip.Channels[i].Path == scenemodel.GLBPathWeights {
			if weights != nil {
				t.Fatal("more than one weights channel")
			}
			weights = &clip.Channels[i]
		}
	}
	if weights == nil || weights.Node != cube.Node {
		t.Fatalf("channels = %+v, want a weights channel on the cube's node", clip.Channels)
	}
	if len(weights.Weights) != len(clip.Times) {
		t.Fatalf("%d weight keys for %d times", len(weights.Weights), len(clip.Times))
	}
	for k, tm := range clip.Times {
		f.tl.Seek(time.Duration(math.Round(float64(tm) * float64(time.Second))))
		want := cube.MorphWeights()
		for wi := range want {
			if d := math.Abs(float64(weights.Weights[k][wi] - want[wi])); d > 1e-6 {
				t.Fatalf("key %d (%gs) weight %d = %v, Seek gives %v", k, tm, wi, weights.Weights[k][wi], want[wi])
			}
		}
	}
	f.tl.Reset()

	var buf bytes.Buffer
	var report scenemodel.ExportReport
	if err := scenemodel.ExportGLB(f.built, &buf, scenemodel.ExportOptions{Animations: []scenemodel.GLBAnimation{clip}, Report: &report}); err != nil {
		t.Fatal(err)
	}
	for _, s := range report.Skipped {
		if s.Kind == "animation_channel" || s.Kind == "morph_targets" {
			t.Fatalf("unexpected skip %+v", s)
		}
	}
	loaded, err := gltf.Load(buf.Bytes(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var ch *gltf.AnimationChannel
	for i := range loaded.Animations[0].Channels {
		if c := &loaded.Animations[0].Channels[i]; c.Path == gltf.PathWeights {
			ch = c
		}
	}
	if ch == nil {
		t.Fatal("exported animation has no weights channel")
	}
	m := loaded.Nodes[ch.TargetNode].Mesh
	if m < 0 || len(loaded.Meshes[m].Primitives[0].Targets) != 2 || !slices.Equal(loaded.Meshes[m].Weights, before) {
		t.Fatalf("weights channel node %d mesh %d does not carry the cube's two targets with weights %v", ch.TargetNode, m, before)
	}
	for k, tm := range clip.Times {
		got := ch.Sample(tm).Weights
		for wi := range got {
			if d := math.Abs(float64(got[wi] - weights.Weights[k][wi])); d > 1e-6 {
				t.Fatalf("exported key %d weight %d = %v, want %v", k, wi, got[wi], weights.Weights[k][wi])
			}
		}
	}
}
