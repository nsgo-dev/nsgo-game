package cutscene_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/cutscene"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

func TestTimelinePlayerPlugsIntoDirector3DAnd2D(t *testing.T) {
	// 3D cutscene driving a camera.Director with BlendOut back to gameplay vcam.
	cam3d := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 16.0/9.0, 0.1, 200)
	dir3 := camera.NewDirector3D(cam3d)
	dir3.DefaultBlend = camera.BlendDef{Duration: 200 * time.Millisecond, Style: camera.BlendLinear}
	gameplay3 := camera.NewFixed3D("gameplay", math3d.Vec3{X: 0, Y: 2, Z: 10}, math3d.QuatIdentity())
	dir3.Add(gameplay3, 10)
	dir3.Snap()

	cs3 := cutscene.Cutscene{
		Version:  cutscene.CurrentVersion,
		Kind:     cutscene.KindTimeline,
		Length:   cutscene.Duration(time.Second),
		BlendOut: cutscene.Duration(200 * time.Millisecond),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				Start:    0,
				Duration: cutscene.Duration(time.Second),
				Action:   cutscene.ActionShot,
				Pos:      &[3]float32{20, 5, 0},
				LookAt:   &[3]float32{0, 0, 0},
			}},
		}},
	}
	tp3, err := cutscene.NewTimelinePlayer(cs3, cutscene.TimelineTarget{
		Director: dir3,
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer 3D: %v", err)
	}
	if dir3.Active() != gameplay3 {
		t.Fatalf("before Play, active should remain gameplay3, got %v", dir3.Active())
	}

	tp3.Play()
	dir3.Step(200 * time.Millisecond) // completes blend into cutscene shot at (20, 5, 0)
	if dir3.Active() != tp3.VirtualCamera() {
		t.Fatalf("while playing, active should be cutscene vcam, got %v", dir3.Active())
	}
	if !(math.Abs(float64(cam3d.Pos.X-20)) <= 0.2) {
		t.Fatalf("cutscene shot cam3d.Pos.X = %v, want ~20", cam3d.Pos.X)
	}

	// Advance timeline through completion -> cutscene vcam disables and Director blends back to gameplay3.
	for range 10 {
		tp3.Update(100 * time.Millisecond)
		dir3.Step(100 * time.Millisecond)
	}
	if !tp3.Done() || dir3.Active() != gameplay3 {
		t.Fatalf("after finish: Done=%v Active=%v, want true gameplay3", tp3.Done(), dir3.Active())
	}
	if !(math.Abs(float64(cam3d.Pos.Z-10)) <= 0.2) {
		t.Fatalf("after blend back cam3d.Pos.Z = %v, want ~10", cam3d.Pos.Z)
	}

	// 2D cutscene plugging into 2D Director.
	cam2d := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	dir2 := camera.NewDirector2D(cam2d)
	dir2.DefaultBlend = camera.BlendDef{}
	gameplay2 := camera.NewFixed2D("gameplay2d", 0, 0, 1)
	dir2.Add(gameplay2, 10)
	dir2.Snap()

	doc2 := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Camera:  &sceneformat.CameraDoc{X: 0, Y: 0},
	}
	cs2 := cutscene.Cutscene{
		Version: cutscene.CurrentVersion,
		Kind:    cutscene.KindTimeline,
		Length:  cutscene.Duration(500 * time.Millisecond),
		Tracks: []cutscene.Track{{
			Kind: cutscene.TrackCamera,
			Clips: []cutscene.Clip{{
				Start:    0,
				Duration: cutscene.Duration(500 * time.Millisecond),
				Action:   cutscene.ActionHold,
				ToX:      sceneformat.Float32(250),
				ToY:      sceneformat.Float32(120),
			}},
		}},
	}
	tp2, err := cutscene.NewTimelinePlayer(cs2, cutscene.TimelineTarget{
		Doc:      doc2,
		Director: dir2,
	})
	if err != nil {
		t.Fatalf("NewTimelinePlayer 2D: %v", err)
	}
	tp2.Play()
	dir2.Step(16 * time.Millisecond)
	if !(math.Abs(float64(cam2d.X-250)) <= 0.1) || !(math.Abs(float64(cam2d.Y-120)) <= 0.1) {
		t.Fatalf("2D cutscene via Director got (%v, %v), want (250, 120)", cam2d.X, cam2d.Y)
	}
	tp2.Update(600 * time.Millisecond)
	dir2.Step(16 * time.Millisecond)
	if dir2.Active() != gameplay2 || !(math.Abs(float64(cam2d.X)) <= 0.1) {
		t.Fatalf("after 2D cutscene end, active=%v cam2d=(%v,%v), want gameplay2d (0,0)", dir2.Active(), cam2d.X, cam2d.Y)
	}
}
