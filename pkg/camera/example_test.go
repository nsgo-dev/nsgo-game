package camera_test

import (
	"fmt"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func ExampleDirector_threeD() {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	director := camera.NewDirector3D(cam)
	director.DefaultBlend = camera.BlendDef{Duration: 200 * time.Millisecond, Style: camera.BlendLinear}

	follow := camera.NewFixed3D("follow", math3d.Vec3{X: 0, Y: 2, Z: 6}, math3d.QuatIdentity())
	aim := camera.NewFixed3D("aim", math3d.Vec3{X: 2, Y: 2, Z: 2}, math3d.QuatIdentity())

	director.Add(follow, 10)
	director.Add(aim, 5)
	director.Snap()

	director.SetPriority(aim, 20)
	director.Step(100 * time.Millisecond)
	fmt.Printf("active=%s pos=(%.1f, %.1f, %.1f)\n", director.Active().Name, cam.Pos.X, cam.Pos.Y, cam.Pos.Z)
	// Output:
	// active=aim pos=(1.0, 2.0, 4.0)
}

func ExampleDirector_twoD() {
	cam := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	director := camera.NewDirector2D(cam)
	director.DefaultBlend = camera.BlendDef{Style: camera.BlendCut}

	rig := &tilemap.CameraRig{PositionSpeed: 0}
	follow := camera.NewRig2D("follow", rig)
	follow.Rig2DPosFn = func() core.Point { return core.Point{X: 160, Y: 90} }

	director.Add(follow, 10)
	director.Step(16 * time.Millisecond)
	fmt.Printf("pos=(%.0f, %.0f)\n", cam.X, cam.Y)
	// Output:
	// pos=(160, 90)
}
