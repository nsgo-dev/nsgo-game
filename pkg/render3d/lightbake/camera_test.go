package lightbake

import "testing"

func TestCameraOptionsNormalize(t *testing.T) {
	c, e := (CameraOptions{Perspective: true, FOV: 60}).Normalize()
	if e != nil || c.Near != .01 || c.Far != 1000 || c.Aspect != 1 {
		t.Fatalf("%+v %v", c, e)
	}
	if _, e = (CameraOptions{Perspective: true, FOV: 180}).Normalize(); e == nil {
		t.Fatal("fov")
	}
	if _, e = (CameraOptions{OrthoHeight: -1}).Normalize(); e == nil {
		t.Fatal("ortho")
	}
}
