package gamecli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d/physics3dgltf"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func TestBakeCSG(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "materials"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "materials", "plaster.material.yaml"), []byte("type: material\nversion: 1\nname: Plaster\nbaseColor: '#d9d2c5'\nroughness: 0.9\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "level.scene.yaml")
	sceneSrc := `version: 4
layers:
  - name: world
    objects:
      - id: room
        x: 2
        csg:
          op: union
          collision: true
          collisionLayer: 1
          collisionMask: 3
        children:
          - id: shell
            csg: {shape: box, size: [10, 4, 8]}
            material: materials/plaster.material.yaml
          - id: hollow
            csg: {shape: box, size: [9.6, 3.8, 7.6], op: subtract}
          - id: door
            csg: {shape: box, size: [1, 2.2, 1], op: subtract}
            x: 4.8
            y: -0.8
          - id: lamp
            light: {kind: point, range: 6}
`
	if err := os.WriteFile(scenePath, []byte(sceneSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	outGLB := filepath.Join(dir, "models", "room.glb")
	a, stdout, stderr := newTestApp(t)
	code := run([]string{"bake", "-in", dir, "-out", outGLB, "csg", scenePath, "room"}, a)
	if code != 0 {
		t.Fatalf("bake csg exit %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "triangles") {
		t.Errorf("unexpected stdout: %q", stdout.String())
	}

	// Verify GLB loads cleanly and carries collider metadata.
	glbBytes, err := os.ReadFile(outGLB)
	if err != nil {
		t.Fatalf("read baked GLB: %v", err)
	}
	modelDoc, err := gltf.Load(glbBytes, nil)
	if err != nil {
		t.Fatalf("gltf.Load baked GLB: %v", err)
	}
	if len(modelDoc.Meshes) != 1 || len(modelDoc.Meshes[0].Primitives) == 0 {
		t.Fatalf("baked GLB has %d meshes", len(modelDoc.Meshes))
	}
	cols, err := physics3dgltf.BuildColliders(modelDoc, physics3dgltf.ColliderOptions{})
	if err != nil {
		t.Fatalf("BuildColliders: %v", err)
	}
	if len(cols.TriMeshes) != 1 || cols.TriMeshes[0].Layer != 1 || cols.TriMeshes[0].Mask != 3 {
		t.Fatalf("baked GLB colliders = %+v", cols.TriMeshes)
	}

	// Verify scene was updated: CSG subtree replaced with model:, non-CSG child preserved, transform kept.
	updatedBytes, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	updatedDoc, err := sceneformat.Parse(updatedBytes)
	if err != nil {
		t.Fatalf("Parse updated scene: %v", err)
	}
	room := updatedDoc.Layers[0].Objects[0]
	if room.CSG != nil {
		t.Fatalf("room still has CSG after bake: %+v", room.CSG)
	}
	if room.Model != "models/room.glb" {
		t.Fatalf("room.Model = %q, want models/room.glb", room.Model)
	}
	if room.X != 2 {
		t.Fatalf("room.X = %v, want 2", room.X)
	}
	if len(room.Children) != 1 || room.Children[0].ID != "lamp" {
		t.Fatalf("room.Children = %+v, want only non-CSG child lamp", room.Children)
	}
}

func TestBakeCSGPathSafetyAndDefaultOut(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "level.scene.yaml")
	sceneSrc := `version: 4
layers:
  - name: world
    objects:
      - id: pillar
        csg: {op: union}
        children:
          - id: shaft
            csg: {shape: box, size: [1, 3, 1]}
`
	if err := os.WriteFile(scenePath, []byte(sceneSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// -out escaping project directory must be refused without touching files.
	escapeOut := filepath.Join(filepath.Dir(dir), "escape.glb")
	a, _, stderr := newTestApp(t)
	if code := run([]string{"bake", "-in", dir, "-out", escapeOut, "csg", scenePath, "pillar"}, a); code == 0 {
		t.Fatalf("expected failure for -out outside project dir")
	}
	if !strings.Contains(stderr.String(), "not inside the project directory") {
		t.Errorf("unexpected stderr for traversal -out: %q", stderr.String())
	}

	// Default -out writes <object>.glb beside the scene and sets model: scenes/pillar.glb.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"bake", "-in", dir, "csg", scenePath, "pillar"}, a); code != 0 {
		t.Fatalf("default -out bake exit %d (stderr: %s)", code, stderr.String())
	}
	defaultGLB := filepath.Join(dir, "scenes", "pillar.glb")
	if _, err := os.Stat(defaultGLB); err != nil {
		t.Fatalf("expected default GLB at %s: %v", defaultGLB, err)
	}
	updated, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(updated)
	if err != nil {
		t.Fatal(err)
	}
	if got := doc.Layers[0].Objects[0].Model; got != "scenes/pillar.glb" {
		t.Fatalf("default model path = %q, want scenes/pillar.glb", got)
	}
}

func TestBakeCSGClearsSubdivide(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "level.scene.yaml")
	sceneSrc := `version: 4
layers:
  - name: world
    objects:
      - id: bowl
        subdivide: {levels: 1}
        csg: {op: union}
        children:
          - id: outer
            csg: {shape: box, size: [1, 1, 1]}
          - id: inner
            csg: {shape: box, size: [0.8, 0.8, 0.8], op: subtract}
            y: 0.2
`
	if err := os.WriteFile(scenePath, []byte(sceneSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	a, _, stderr := newTestApp(t)
	if code := run([]string{"bake", "-in", dir, "csg", scenePath, "bowl"}, a); code != 0 {
		t.Fatalf("bake csg with subdivide exit %d (stderr: %s)", code, stderr.String())
	}
	updated, err := os.ReadFile(scenePath)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse(updated)
	if err != nil {
		t.Fatalf("Parse updated scene: %v", err)
	}
	bowl := doc.Layers[0].Objects[0]
	if bowl.Model != "scenes/bowl.glb" {
		t.Fatalf("bowl.Model = %q, want scenes/bowl.glb", bowl.Model)
	}
	if bowl.CSG != nil || bowl.Subdivide != nil {
		t.Fatalf("bowl still has csg=%+v subdivide=%+v after bake, want both cleared", bowl.CSG, bowl.Subdivide)
	}
}

func TestBakeLightmapsAndGameCheckStaleSidecar(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/test\n\ngo 1.24\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte("version: 2\nname: BakeLM\nid: dev.example.bakelm\nappVersion: 0.1.0\nwindow: {width: 640, height: 360}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	scenePath := filepath.Join(dir, "scenes", "level.scene.yaml")
	sceneSrc := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: box
        y: -0.1
        scaleX: 4
        scaleY: 0.2
        scaleZ: 4
        lightmap:
          static: true
          texelScale: 1
      - id: lamp
        y: 2.2
        light:
          kind: point
          color: "#fff0dd"
          intensity: 10
          range: 8
          bake: static
`
	if err := os.WriteFile(scenePath, []byte(sceneSrc), 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. Run `game bake -in <dir> -res 32 -samples 8 -bounces 1 lightmaps <scene>`.
	a, stdout, stderr := newTestApp(t)
	code := run([]string{"bake", "-in", dir, "-res", "32", "-samples", "8", "-bounces", "1", "-seed", "5", "lightmaps", scenePath}, a)
	if code != 0 {
		t.Fatalf("bake lightmaps exit %d (stderr: %s)", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "scenes/level.lightmaps.yaml") {
		t.Errorf("unexpected stdout: %q", stdout.String())
	}
	for _, wantFile := range []string{"scenes/level.lightmaps.yaml", "scenes/level.lightmap_0.png", "scenes/level.uv2.bin", "scenes/level.probes.yaml"} {
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(wantFile))); err != nil {
			t.Fatalf("expected baked file %s: %v", wantFile, err)
		}
	}

	// 2. `game check` must pass with a fresh baked sidecar.
	a, _, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code != 0 {
		t.Fatalf("game check after fresh bake exit %d (stderr: %s)", code, stderr.String())
	}

	// 3. Editing the scene invalidates the sceneHash -> `game check` must report a stale sidecar!
	edited := strings.Replace(sceneSrc, "intensity: 10", "intensity: 20", 1)
	if err := os.WriteFile(scenePath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	a, stdout, stderr = newTestApp(t)
	if code := run([]string{"check", dir}, a); code == 0 {
		t.Fatalf("expected game check to fail on stale lightmap sidecar (stdout: %s)", stdout.String())
	}
	combined := stdout.String() + stderr.String()
	if !strings.Contains(strings.ToLower(combined), "stale") {
		t.Errorf("expected stale lightmap sidecar message, got stdout=%q stderr=%q", stdout.String(), stderr.String())
	}
}
