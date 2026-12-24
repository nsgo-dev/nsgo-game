package editor_test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestOpen3DSceneFramesActiveCameraAndGeometry(t *testing.T) {
	t.Run("active 3D camera", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
			t.Fatal(err)
		}
		gameYAML := "version: 2\nname: CameraFrame\nid: dev.example.camframe\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: hub\n  scenes:\n    - name: hub\n      path: scenes/hub.scene.yaml\n"
		sceneYAML := `version: 4
name: Hub
layers:
  - name: world
    objects:
      - id: main_camera
        y: 7.5
        posZ: 18.5
        rotX: -0.34
        camera:
          projection: perspective
          fov: 50
          near: 0.15
          far: 380
          current: true
      - id: pillar
        mesh: cylinder
        scaleX: 1.2
        scaleY: 4.5
        scaleZ: 1.2
`
		if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "scenes", "hub.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		ed, err := editor.New(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ed.WaitForProblems)
		if err := ed.OpenProject(dir); err != nil {
			t.Fatalf("OpenProject: %v", err)
		}
		if ed.ViewMode != editor.ViewMode3D {
			t.Fatalf("ViewMode = %v, want 3D", ed.ViewMode)
		}
		eye := ed.Camera3D.Eye()
		if !(math.Abs(float64(eye[0])) <= 0.05) || !(math.Abs(float64(eye[1]-7.5)) <= 0.05) || !(math.Abs(float64(eye[2]-18.5)) <= 0.05) {
			t.Fatalf("initial Camera3D eye = %v, want near [0, 7.5, 18.5]", eye)
		}
		if !(ed.Camera3D.Distance < 60) {
			t.Fatalf("initial Camera3D distance = %v, want framed near the scene (< 60)", ed.Camera3D.Distance)
		}
		if !(ed.Camera3D.Near <= 0.2) {
			t.Fatalf("initial Camera3D near = %v, want <= 0.2", ed.Camera3D.Near)
		}
		// Moving away and calling ResetView3D returns to the scene's hero view, not 240m away.
		ed.Camera3D.Target = [3]float32{200, 100, 200}
		ed.Camera3D.Distance = 400
		ed.ResetView3D()
		resetEye := ed.Camera3D.Eye()
		if !(math.Abs(float64(resetEye[1]-7.5)) <= 0.05) || !(math.Abs(float64(resetEye[2]-18.5)) <= 0.05) {
			t.Fatalf("ResetView3D eye = %v, want near [0, 7.5, 18.5]", resetEye)
		}
	})

	t.Run("geometry without 3D camera", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.MkdirAll(filepath.Join(dir, "scenes"), 0o755); err != nil {
			t.Fatal(err)
		}
		gameYAML := "version: 2\nname: GeomFrame\nid: dev.example.geomframe\nappVersion: 1.0.0\nwindow:\n  width: 640\n  height: 360\nautoload:\n  mainScene: arena\n  scenes:\n    - name: arena\n      path: scenes/arena.scene.yaml\n"
		sceneYAML := `version: 4
name: Arena
layers:
  - name: world
    objects:
      - id: crate
        x: 4
        y: 1
        posZ: -2
        mesh: box
        scaleX: 2
        scaleY: 2
        scaleZ: 2
`
		if err := os.WriteFile(filepath.Join(dir, "game.yaml"), []byte(gameYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "scenes", "arena.scene.yaml"), []byte(sceneYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		ed, err := editor.New(nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(ed.WaitForProblems)
		if err := ed.OpenProject(dir); err != nil {
			t.Fatalf("OpenProject: %v", err)
		}
		if !(ed.Camera3D.Distance < 20) {
			t.Fatalf("initial Camera3D distance = %v, want closely framed on 2m crate (< 20)", ed.Camera3D.Distance)
		}
		if !(math.Abs(float64(ed.Camera3D.Target[0]-4)) <= 0.1) || !(math.Abs(float64(ed.Camera3D.Target[2]+2)) <= 0.1) {
			t.Fatalf("initial Camera3D target = %v, want near [4, 1, -2]", ed.Camera3D.Target)
		}
	})
}

func TestFrameSelection3DMeterScaleObject(t *testing.T) {
	ed := newTest3DEditor(t, sceneformat.ObjectDoc{
		ID:     "hero",
		X:      -51,
		Y:      -2,
		PosZ:   26,
		Mesh:   "capsule",
		ScaleX: sceneformat.Float32(0.8),
		ScaleY: sceneformat.Float32(1.6),
		ScaleZ: sceneformat.Float32(0.8),
	})
	ed.SelectObject("hero")
	if !ed.FrameSelection() {
		t.Fatal("FrameSelection returned false")
	}
	if !(ed.Camera3D.Distance < 10) {
		t.Fatalf("FrameSelection distance for 1.6m hero = %v, want < 10 (not clamped to 60)", ed.Camera3D.Distance)
	}
	if !(ed.Camera3D.Near <= 0.15) {
		t.Fatalf("FrameSelection near = %v, want <= 0.15 so close framing does not near-clip", ed.Camera3D.Near)
	}
}

func TestDrawViewport3DSkipsUnselectedGroupContainerWireframe(t *testing.T) {
	ed := editor.OpenCourtyard(t)
	// Add a pure transform group parent with a child mesh.
	ed.Doc.Layers[0].Objects = append(ed.Doc.Layers[0].Objects, sceneformat.ObjectDoc{
		ID: "island_group",
		X:  0,
		Y:  1,
		Children: []sceneformat.ObjectDoc{{
			ID:   "island_rock",
			Mesh: "box",
		}},
	})
	ed.Rebuild()
	if _, err := ed.Scene3D(); err != nil {
		t.Fatalf("Scene3D: %v", err)
	}
	// Render once on GPU so overlay mode is active.
	app := start3DViewport(t, ed)
	_ = app
	cw, ch := ed.CanvasSize()
	dUnselected := &core.Drawing{}
	ed.DrawViewport3D(dUnselected, core.Size{Width: core.Points(cw), Height: core.Points(ch)})
	ed.SelectObject("island_group")
	dSelected := &core.Drawing{}
	ed.DrawViewport3D(dSelected, core.Size{Width: core.Points(cw), Height: core.Points(ch)})
	if len(dSelected.Ops) <= len(dUnselected.Ops) {
		t.Fatalf("selecting group container did not add selection wireframe/overlay ops (unselected=%d, selected=%d)", len(dUnselected.Ops), len(dSelected.Ops))
	}
}
