package gamecli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
)

const exportSpinSceneYAML = `version: 4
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

const exportSpinCutsceneYAML = `version: 2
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

func writeExportFixtureProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "cutscenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "scenes", "spin.scene.yaml"), []byte(exportSpinSceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cutscenes", "spin.cutscene.yaml"), []byte(exportSpinCutsceneYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestExportGLBWithCutscene(t *testing.T) {
	dir := writeExportFixtureProject(t)
	outGLB := filepath.Join(dir, "spin.glb")

	a, stdout, stderr := newTestApp(t)
	code := run([]string{
		"export", "glb",
		filepath.Join(dir, "scenes", "spin.scene.yaml"),
		"--cutscene", filepath.Join(dir, "cutscenes", "spin.cutscene.yaml"),
		"--fps", "30",
		"-o", outGLB,
		"-in", dir,
	}, a)
	if code != 0 {
		t.Fatalf("export glb exit %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "spin.glb") {
		t.Errorf("unexpected stdout: %q", stdout.String())
	}

	glbBytes, err := os.ReadFile(outGLB)
	if err != nil {
		t.Fatalf("read exported GLB: %v", err)
	}
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}

	nodeIdx := make(map[string]int, len(doc.Nodes))
	for i := range doc.Nodes {
		nodeIdx[doc.Nodes[i].Name] = i
	}
	for _, want := range []string{"cam", "cube", "ball"} {
		if _, ok := nodeIdx[want]; !ok {
			t.Fatalf("missing node %q in exported GLB", want)
		}
	}
	if len(doc.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(doc.Animations))
	}
	anim := &doc.Animations[0]
	if anim.Name != "spin" {
		t.Errorf("animation name = %q, want %q", anim.Name, "spin")
	}
	if len(anim.Channels) != 3 {
		t.Fatalf("channels = %d, want 3", len(anim.Channels))
	}
	cubeIdx := nodeIdx["cube"]
	for _, ch := range anim.Channels {
		if ch.TargetNode != cubeIdx {
			t.Errorf("channel targets node %d (%q), want cube (%d)", ch.TargetNode, doc.Nodes[ch.TargetNode].Name, cubeIdx)
		}
		if len(ch.Times) != 61 {
			t.Errorf("channel %s has %d keyframes, want 61", ch.Path, len(ch.Times))
		}
	}
}

func TestExportGLBStaticScene(t *testing.T) {
	dir := writeExportFixtureProject(t)
	a, _, stderr := newTestApp(t)
	code := run([]string{"export", "-in", dir, "-out", "static.glb", "glb", "scenes/spin.scene.yaml"}, a)
	if code != 0 {
		t.Fatalf("static export glb exit %d (stderr: %s)", code, stderr.String())
	}
	glbBytes, err := os.ReadFile(filepath.Join(dir, "static.glb"))
	if err != nil {
		t.Fatalf("read static GLB: %v", err)
	}
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(doc.Animations) != 0 {
		t.Fatalf("static export has %d animations, want 0", len(doc.Animations))
	}
	if len(doc.Cameras) != 1 {
		t.Fatalf("static export has %d cameras, want 1", len(doc.Cameras))
	}
}

func TestExportGLBBadFPS(t *testing.T) {
	dir := writeExportFixtureProject(t)
	for _, fps := range []string{"0", "-5", "241", "1000"} {
		a, _, stderr := newTestApp(t)
		code := run([]string{
			"export", "glb", "scenes/spin.scene.yaml",
			"--cutscene", "cutscenes/spin.cutscene.yaml",
			"--fps", fps,
			"-o", "out.glb",
			"-in", dir,
		}, a)
		if code != 2 {
			t.Errorf("fps=%s: exit code = %d, want 2 (stderr: %s)", fps, code, stderr.String())
		}
		if !strings.Contains(stderr.String(), "fps") {
			t.Errorf("fps=%s: stderr = %q, want mention of fps", fps, stderr.String())
		}
	}
}

func TestExportGLBMismatchedCutsceneScene(t *testing.T) {
	dir := writeExportFixtureProject(t)
	otherCS := strings.Replace(exportSpinCutsceneYAML, "scenes/spin.scene.yaml", "scenes/other.scene.yaml", 1)
	if err := os.WriteFile(filepath.Join(dir, "cutscenes", "other.cutscene.yaml"), []byte(otherCS), 0o644); err != nil {
		t.Fatal(err)
	}
	noSceneCS := strings.Replace(exportSpinCutsceneYAML, "scene: scenes/spin.scene.yaml\n", "", 1)
	if err := os.WriteFile(filepath.Join(dir, "cutscenes", "noscene.cutscene.yaml"), []byte(noSceneCS), 0o644); err != nil {
		t.Fatal(err)
	}
	videoCS := "version: 2\nkind: video\nsource: asset:intro.mp4\n"
	if err := os.WriteFile(filepath.Join(dir, "cutscenes", "video.cutscene.yaml"), []byte(videoCS), 0o644); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		cutscene string
		wantErr  string
	}{
		{"mismatched scene", "cutscenes/other.cutscene.yaml", "does not match"},
		{"missing scene", "cutscenes/noscene.cutscene.yaml", "no scene"},
		{"video cutscene", "cutscenes/video.cutscene.yaml", "timeline"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, _, stderr := newTestApp(t)
			code := run([]string{
				"export", "glb", "scenes/spin.scene.yaml",
				"--cutscene", tc.cutscene,
				"-o", "out.glb",
				"-in", dir,
			}, a)
			if code != 1 {
				t.Fatalf("exit code = %d, want 1 (stderr: %s)", code, stderr.String())
			}
			if !strings.Contains(stderr.String(), tc.wantErr) {
				t.Errorf("stderr = %q, want substring %q", stderr.String(), tc.wantErr)
			}
		})
	}
}

func TestExportGLBUsageErrors(t *testing.T) {
	dir := writeExportFixtureProject(t)

	// Missing -o.
	a, _, _ := newTestApp(t)
	if code := run([]string{"export", "glb", "scenes/spin.scene.yaml", "-in", dir}, a); code != 2 {
		t.Errorf("missing -o: exit code = %d, want 2", code)
	}
	// Non-.glb output.
	a, _, _ = newTestApp(t)
	if code := run([]string{"export", "glb", "scenes/spin.scene.yaml", "-o", "out.gltf", "-in", dir}, a); code != 2 {
		t.Errorf("non-.glb output: exit code = %d, want 2", code)
	}
	// Unknown verb.
	a, _, _ = newTestApp(t)
	if code := run([]string{"export", "obj", "scenes/spin.scene.yaml", "-o", "out.glb", "-in", dir}, a); code != 2 {
		t.Errorf("unknown verb: exit code = %d, want 2", code)
	}
}

const exportMorphSceneYAML = `version: 4
name: Morph
layers:
  - name: main
    objects:
      - id: cube
        model: models/AnimatedMorphCube.gltf
        morphWeights:
          thin: 0
          angle: 1
      - id: box
        mesh: box
        x: 3
`

const exportMorphCutsceneYAML = `version: 2
kind: timeline
scene: scenes/morph.scene.yaml
length: 2s
tracks:
  - id: cube_morph
    kind: animation
    target: cube
    clips:
      - {start: 0s, duration: 2s, animation: anims/thin.animation.yaml}
  - id: box_fade
    kind: animation
    target: box
    clips:
      - {start: 0s, duration: 2s, animation: anims/fade.animation.yaml}
`

const exportThinAnimationYAML = `type: animation
version: 1
name: thin
length: 2
tracks:
  - target: cube
    property: morph.thin
    keys:
      - {time: 0, value: 0}
      - {time: 2, value: 1}
`

const exportFadeAnimationYAML = `type: animation
version: 1
name: fade
length: 2
tracks:
  - target: box
    property: material.opacity
    keys:
      - {time: 0, value: 1}
      - {time: 2, value: 0.25}
`

// writeExportMorphProject writes a project whose cutscene animates the morph weights of Khronos AnimatedMorphCube and the material opacity of a box.
func writeExportMorphProject(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	src := filepath.Join("..", "..", "pkg", "gltf", "testdata", "khronos", "AnimatedMorphCube", "glTF")
	files := map[string][]byte{
		"go.mod":                        []byte("module example.com/test\n\ngo 1.24\n"),
		"scenes/morph.scene.yaml":       []byte(exportMorphSceneYAML),
		"cutscenes/morph.cutscene.yaml": []byte(exportMorphCutsceneYAML),
		"anims/thin.animation.yaml":     []byte(exportThinAnimationYAML),
		"anims/fade.animation.yaml":     []byte(exportFadeAnimationYAML),
	}
	for _, name := range []string{"AnimatedMorphCube.gltf", "AnimatedMorphCube.bin"} {
		data, err := os.ReadFile(filepath.Join(src, name))
		if err != nil {
			t.Fatal(err)
		}
		files["models/"+name] = data
	}
	for name, data := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestExportGLBMorphWeightsAndSkippedTracks(t *testing.T) {
	dir := writeExportMorphProject(t)
	a, _, stderr := newTestApp(t)
	code := run([]string{"export", "glb", "scenes/morph.scene.yaml", "--cutscene", "cutscenes/morph.cutscene.yaml", "-o", "morph.glb", "-in", dir}, a)
	if code != 0 {
		t.Fatalf("export glb exit %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stderr.String(), "export glb: skipped animation_channel box: track 1 material.opacity: ") {
		t.Errorf("stderr = %q, want the box material.opacity track listed as skipped", stderr.String())
	}
	if strings.Contains(stderr.String(), "morph.thin") {
		t.Errorf("stderr = %q, want the exported morph.thin track not listed as skipped", stderr.String())
	}

	glbBytes, err := os.ReadFile(filepath.Join(dir, "morph.glb"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	if len(doc.Animations) != 1 {
		t.Fatalf("animations = %d, want 1", len(doc.Animations))
	}
	var weights *gltf.AnimationChannel
	for i := range doc.Animations[0].Channels {
		if ch := &doc.Animations[0].Channels[i]; ch.Path == gltf.PathWeights {
			weights = ch
		}
	}
	if weights == nil {
		t.Fatalf("exported animation has no weights channel: %+v", doc.Animations[0].Channels)
	}
	mesh := doc.Nodes[weights.TargetNode].Mesh
	if mesh < 0 || len(doc.Meshes[mesh].Primitives) == 0 || len(doc.Meshes[mesh].Primitives[0].Targets) != 2 {
		t.Fatalf("weights channel targets node %d without a two-target morph mesh", weights.TargetNode)
	}
	if weights.Stride != 2 || len(weights.Values) != 2*len(weights.Times) {
		t.Fatalf("weights channel stride %d with %d values for %d keys, want 2 per key", weights.Stride, len(weights.Values), len(weights.Times))
	}
	first, last := weights.Values[:2], weights.Values[len(weights.Values)-2:]
	if first[0] != 0 || first[1] != 1 || last[0] != 1 || last[1] != 1 {
		t.Errorf("sampled weights start %v and end %v, want [0 1] and [1 1]", first, last)
	}
}

func TestExportGLBMatchesExportGLB(t *testing.T) {
	dir := writeExportFixtureProject(t)
	a, _, stderr := newTestApp(t)
	code := run([]string{"export", "glb", "scenes/spin.scene.yaml", "--cutscene", "cutscenes/spin.cutscene.yaml", "--fps", "24", "-o", "spin.glb", "-in", dir}, a)
	if code != 0 {
		t.Fatalf("export glb exit %d (stderr: %s)", code, stderr.String())
	}
	got, err := os.ReadFile(filepath.Join(dir, "spin.glb"))
	if err != nil {
		t.Fatal(err)
	}

	fsys := os.DirFS(dir)
	doc, err := sceneformat.Parse([]byte(exportSpinSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	built, err := scenemodel.Build(doc, scene3d.NewNode(""), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatal(err)
	}
	cs, err := cutscene.Parse([]byte(exportSpinCutsceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	player, err := cutscene.NewTimelinePlayer(cs, cutscene.TimelineTarget{
		Scene3D:      &cutscene.Scene3DTarget{Built: built, Doc: doc},
		FS:           fsys,
		CutscenePath: "cutscenes/spin.cutscene.yaml",
	})
	if err != nil {
		t.Fatal(err)
	}
	anim, err := cutscene.SampleGLTFAnimation(player, built, 24)
	if err != nil {
		t.Fatal(err)
	}
	var want bytes.Buffer
	if err := scenemodel.ExportGLB(built, &want, scenemodel.ExportOptions{Cameras: true, Animations: []scenemodel.GLBAnimation{anim}}); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Fatalf("export glb wrote %d bytes that differ from scenemodel.ExportGLB's %d", len(got), want.Len())
	}
}
