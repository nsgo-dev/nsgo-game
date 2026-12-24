package editor_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestCameraFOVHandleKeepsFocalLength(t *testing.T) {
	ed := newLighting3DTestEditor(t)
	if err := ed.SetObjectCamera3D("cam_main", &sceneformat.Camera3DDoc{
		FocalLength: sceneformat.Float32(50),
		ShiftY:      sceneformat.Float32(0.1),
		Near:        sceneformat.Float32(0.1),
		Far:         sceneformat.Float32(25),
		Current:     true,
	}); err != nil {
		t.Fatal(err)
	}
	ed.SelectObject("cam_main")
	// HandlePosition3D assumes a 16:9 frame, so drive the drag through a 16:9 viewport.
	const w, h float32 = 1600, 900
	hp, ok := ed.HandlePosition3D(editor.Handle3DCameraFOV)
	if !ok {
		t.Fatal("no FOV handle on a focal-length camera")
	}
	sx, sy, _, vis := ed.Camera3D.Project(hp, w, h)
	if !vis {
		t.Fatalf("FOV handle at %v is not visible", hp)
	}
	if picked := ed.PickHandle3D(sx, sy, w, h); picked != editor.Handle3DCameraFOV {
		t.Fatalf("PickHandle3D = %v, want the FOV handle", picked)
	}
	ed.BeginViewport3DDrag(sx, sy, w, h, false)
	ed.UpdateViewport3DDrag(sx, sy-40)
	ed.EndViewport3DDrag()

	cam, _, _ := ed.FindObject("cam_main")
	if cam.Camera.FOV != nil {
		t.Fatalf("FOV handle wrote fov %v on a focal-length camera", *cam.Camera.FOV)
	}
	if cam.Camera.FocalLength == nil || !(*cam.Camera.FocalLength < 50) {
		t.Fatalf("focal length after widening drag = %v, want below 50", cam.Camera.FocalLength)
	}
	if err := sceneformat.CheckObjectCamera3D(cam); err != nil {
		t.Fatalf("dragged camera is invalid: %v", err)
	}
	var d core.Drawing
	ed.DrawViewport3D(&d, core.Size{Width: core.Points(w), Height: core.Points(h)})
}
