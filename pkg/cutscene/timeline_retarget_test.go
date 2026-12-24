package cutscene_test

import (
	"errors"
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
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

// The fixtures in testdata/retarget were exported from Blender 5.2: walker.glb is a T-posed rig with Mixamo bone names and a one-second "walk"; mannequin.glb is a rig with game-engine mannequin names, an extra root, clavicles and toes, an A-pose, shorter legs, rolled bones and another bone order, and no animation.
const retargetSceneYAML = `version: 4
layers:
  - name: main
    objects:
      - {id: walker, model: walker.glb, x: -0.7}
      - {id: mannequin, model: mannequin.glb, x: 0.7}
`

const retargetCutscene = `version: 2
kind: timeline
length: 2s
tracks:
  - kind: animation
    target: walker
    clips:
      - {start: 0s, duration: 2s, gltfClip: walk, loop: true}
  - kind: animation
    target: mannequin
    clips:
      - {start: 0s, duration: 2s, gltfClip: walk, loop: true, gltfSource: walker.glb, sourceBoneMap: walker.bonemap.yaml, boneMap: mannequin.bonemap.yaml}
`

func buildRetargetScene(t *testing.T) *scenemodel.Built {
	t.Helper()
	doc, err := sceneformat.Parse([]byte(retargetSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode("root"), scenemodel.NewAssets(os.DirFS("testdata/retarget")))
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	return built
}

func newRetargetPlayer(t *testing.T, text string, built *scenemodel.Built, r *scenemodel.Renderer, aspect float32) (*cutscene.TimelinePlayer, error) {
	t.Helper()
	c, err := cutscene.Parse([]byte(text))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{FS: os.DirFS("testdata/retarget"), Scene3D: &cutscene.Scene3DTarget{Built: built, Renderer: r, Aspect: aspect}})
}

// modelBone returns the scene node of the glTF node named name in object id's model.
func modelBone(t *testing.T, built *scenemodel.Built, id, name string) *scene3d.Node {
	t.Helper()
	m := built.Models[id]
	for i, n := range m.Doc.Nodes {
		if n.Name == name && m.Nodes[i] != nil {
			return m.Nodes[i]
		}
	}
	t.Fatalf("%s has no node %q", id, name)
	return nil
}

// TestGLTFClipRetargetsAClipFromAnotherModel plays walker.glb's walk on the mannequin through two bone maps and checks that every mapped bone points the way the walker's does, in world space, at each sampled time, although the rigs differ in names, order, rest pose and proportions; and that Seek lands on the pose stepping reaches.
func TestGLTFClipRetargetsAClipFromAnotherModel(t *testing.T) {
	built := buildRetargetScene(t)
	tl, err := newRetargetPlayer(t, retargetCutscene, built, nil, 0)
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	bones := [][4]string{
		{"mixamorig:LeftUpLeg", "mixamorig:LeftLeg", "thigh_l", "calf_l"},
		{"mixamorig:RightLeg", "mixamorig:RightFoot", "calf_r", "foot_r"},
		{"mixamorig:LeftArm", "mixamorig:LeftForeArm", "upperarm_l", "lowerarm_l"},
		{"mixamorig:RightForeArm", "mixamorig:RightHand", "lowerarm_r", "hand_r"},
		{"mixamorig:Spine", "mixamorig:Spine1", "spine_01", "spine_02"},
	}
	dir := func(id, from, to string) math3d.Vec3 {
		return modelBone(t, built, id, to).WorldTransform().Pos.Sub(modelBone(t, built, id, from).WorldTransform().Pos).Norm()
	}
	moved := false
	rest := dir("mannequin", "thigh_l", "calf_l")
	for ms := 0; ms <= 1000; ms += 125 {
		tl.Seek(time.Duration(ms) * time.Millisecond)
		for _, b := range bones {
			src, dst := dir("walker", b[0], b[1]), dir("mannequin", b[2], b[3])
			if d := src.Sub(dst).Len(); !(d <= 2e-3) {
				t.Errorf("%dms: %s points %v, the walker's %s %v (off by %v)", ms, b[2], dst, b[0], src, d)
			}
		}
		if dir("mannequin", "thigh_l", "calf_l").Sub(rest).Len() > 0.2 {
			moved = true
		}
	}
	if !moved {
		t.Fatal("the mannequin's left thigh never swung; the walk did not reach it")
	}

	stepped := buildRetargetScene(t)
	tl2, err := newRetargetPlayer(t, retargetCutscene, stepped, nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	tl2.Play()
	for range 15 {
		tl2.Update(50 * time.Millisecond)
	}
	tl.Seek(2 * time.Second)
	tl.Seek(750 * time.Millisecond)
	for _, name := range []string{"pelvis", "thigh_l", "calf_r", "upperarm_l", "spine_01"} {
		a, b := modelBone(t, built, "mannequin", name).Local, modelBone(t, stepped, "mannequin", name).Local
		if a != b {
			t.Fatalf("%s after Seek(750ms) = %v, stepped %v", name, a, b)
		}
	}
}

func TestParseRefusesBadGLTFSources(t *testing.T) {
	const head = "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: animation\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, "
	for _, tc := range []struct{ name, clip, field string }{
		{"no source bone map", "gltfClip: walk, gltfSource: w.glb, boneMap: b.yaml}", "tracks[0].clips[0].sourceBoneMap"},
		{"no bone map", "gltfClip: walk, gltfSource: w.glb, sourceBoneMap: a.yaml}", "tracks[0].clips[0].boneMap"},
		{"bone maps without source", "gltfClip: walk, sourceBoneMap: a.yaml, boneMap: b.yaml}", "tracks[0].clips[0].sourceBoneMap"},
		{"source without gltfClip", "animation: a.anim.yaml, gltfSource: w.glb, sourceBoneMap: a.yaml, boneMap: b.yaml}", "tracks[0].clips[0].gltfClip"},
		{"blank source", "gltfClip: walk, gltfSource: \" \", sourceBoneMap: a.yaml, boneMap: b.yaml}", "tracks[0].clips[0].gltfSource"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte(head + tc.clip + "\n")
			_, err := cutscene.Parse(data)
			loaderrtest.ExpectField(t, err, "", data, tc.field)
		})
	}
	data := []byte("version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: actor\n    target: hero\n    clips:\n      - {start: 0s, duration: 1s, action: state, state: idle, boneMap: b.yaml}\n")
	_, err := cutscene.Parse(data)
	loaderrtest.ExpectField(t, err, "", data, "tracks[0].clips[0].boneMap")
}

func TestNewTimelinePlayerRefusesBadGLTFSources(t *testing.T) {
	clip := func(fields string) string {
		return "version: 2\nkind: timeline\nlength: 1s\ntracks:\n  - kind: animation\n    target: mannequin\n    clips:\n      - {start: 0s, duration: 1s, " + fields + "}\n"
	}
	const ok = "gltfSource: walker.glb, sourceBoneMap: walker.bonemap.yaml, boneMap: mannequin.bonemap.yaml"
	for _, tc := range []struct{ name, fields, field, want string }{
		{"missing source", "gltfClip: walk, gltfSource: gone.glb, sourceBoneMap: walker.bonemap.yaml, boneMap: mannequin.bonemap.yaml", "tracks[0].clips[0].gltfSource", "gone.glb"},
		{"missing clip", "gltfClip: run, " + ok, "tracks[0].clips[0].gltfClip", `gltfClip "run" not found in gltfSource "walker.glb" (available: "walk")`},
		{"missing bone map", "gltfClip: walk, gltfSource: walker.glb, sourceBoneMap: walker.bonemap.yaml, boneMap: gone.yaml", "tracks[0].clips[0].boneMap", "gone.yaml"},
		{"swapped bone maps", "gltfClip: walk, gltfSource: walker.glb, sourceBoneMap: mannequin.bonemap.yaml, boneMap: walker.bonemap.yaml", "tracks[0].clips[0].sourceBoneMap", "which the source rig does not have"},
		{"offset past the end", "gltfClip: walk, clipOffset: 5s, " + ok, "tracks[0].clips[0].clipOffset", "exceeds"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := newRetargetPlayer(t, clip(tc.fields), buildRetargetScene(t), nil, 0)
			assertTimelineField(t, err, tc.field)
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
	t.Run("swapped bone maps wrap ErrRetarget", func(t *testing.T) {
		_, err := newRetargetPlayer(t, clip("gltfClip: walk, gltfSource: walker.glb, sourceBoneMap: mannequin.bonemap.yaml, boneMap: walker.bonemap.yaml"), buildRetargetScene(t), nil, 0)
		if !errors.Is(err, anim3d.ErrRetarget) {
			t.Fatalf("error = %v, want anim3d.ErrRetarget", err)
		}
	})
	t.Run("no FS", func(t *testing.T) {
		c := mustParseCutscene(t, clip("gltfClip: walk, "+ok))
		_, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Built: buildRetargetScene(t)}})
		assertTimelineField(t, err, "tracks[0].clips[0].gltfSource")
	})
}

// TestGLTFClipRetargetGolden renders the walker playing its own walk beside the mannequin playing the same walk retargeted from walker.glb, mid-stride, and compares the frame with testdata/golden/retarget_walk.png. UPDATE_GOLDEN=1 rewrites the reference.
func TestGLTFClipRetargetGolden(t *testing.T) {
	const width, height = 192, 128
	built := buildRetargetScene(t)
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{DepthFormat: gpu.FormatDepth24Plus})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	text := strings.Replace(retargetCutscene, "tracks:\n", "tracks:\n  - kind: camera\n    clips:\n      - {start: 0s, duration: 2s, action: shot, pos: [1.6, 1.5, 3.4], lookAt: [0, 0.85, 0], fov: 40}\n", 1)
	tl, err := newRetargetPlayer(t, text, built, r, float32(width)/height)
	if err != nil {
		t.Fatalf("NewTimelinePlayer: %v", err)
	}
	tl.Seek(250 * time.Millisecond)
	cam, ok := tl.Camera3D()
	if !ok {
		t.Fatal("Camera3D returned false")
	}
	lights := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.45, Y: 0.55, Z: 0.72}, Intensity: 0.4},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.6}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.96, Z: 0.9},
			Intensity: 2.2,
		}},
	}
	if _, err := r.Prepare(&cam, lights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := sr.Device().BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "cutscene.retarget.golden",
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
	assertGolden3D(t, gametest.GoldenPath("", "retarget_walk"), img)
}
