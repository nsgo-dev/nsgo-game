package gamecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/game/pkg/gltf"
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
