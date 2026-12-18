//go:build release

package mcp_test

import (
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/mcp"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func TestPickingAndCameraOverrideCompiledOutInRelease(t *testing.T) {
	cam2D := &tilemap.Camera{X: 10, Y: 20, Zoom: 1, Width: 320, Height: 180}
	cam3D := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 5}, math3d.DegToRad(60), 16.0/9.0, 0.1, 100)
	b := mcp.New(mcp.Config{
		CameraFunc:   func() *tilemap.Camera { return cam2D },
		Camera3DFunc: func() *scene3d.Camera { return cam3D },
	})

	for _, tool := range b.Tools() {
		if tool.Name == mcp.ToolEntityAt || tool.Name == mcp.ToolCameraOverride {
			t.Fatalf("release build registered debug tool %q", tool.Name)
		}
	}
	if b.CameraOverrideActive() {
		t.Fatal("CameraOverrideActive() = true in release build")
	}
	if b.Camera() != cam2D {
		t.Fatalf("Camera() = %p, want %p", b.Camera(), cam2D)
	}
	if b.Camera3D() != cam3D {
		t.Fatalf("Camera3D() = %p, want %p", b.Camera3D(), cam3D)
	}
	ran := false
	b.WithDrawCamera(func() { ran = true })
	if !ran {
		t.Fatal("WithDrawCamera did not invoke callback in release build")
	}
}
