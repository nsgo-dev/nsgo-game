package cutscene_test

import (
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/game/pkg/cutscene"
	"github.com/nsgo-dev/game/pkg/resource"
	"github.com/nsgo-dev/game/pkg/sceneformat"
)

func TestTimeline3DCameraAnimationProjection(t *testing.T) {
	fov := float32(60)
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Objects: []sceneformat.ObjectDoc{{
		ID: "cam", Camera: &sceneformat.Camera3DDoc{FOV: &fov, Current: true},
	}}}}}
	anim := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 2, Tracks: []resource.Track{{Target: "cam", Property: "camera.fov", Keys: []resource.Key{{Time: 0, Value: 60}, {Time: 1, Value: 30}, {Time: 2, Value: 45}}}}}
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(2 * time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "cam", Clips: []cutscene.Clip{{Start: 0, Duration: cutscene.Duration(2 * time.Second), Animation: "lens", Hold: true}}}}}
	p, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: doc}, LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil }})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		at, want float32
	}{{0, 60}, {1, 30}, {2, 45}} {
		p.Seek(time.Duration(tc.at * float32(time.Second)))
		cam, ok := p.Camera3D()
		if !ok {
			t.Fatal("Camera3D returned false")
		}
		got := cam.Projection.FOVY * 180 / float32(math.Pi)
		if math.Abs(float64(got-tc.want)) > 1e-4 {
			t.Fatalf("at %v FOV = %v, want %v", tc.at, got, tc.want)
		}
	}
	p.Seek(1500 * time.Millisecond)
	want, _ := p.Camera3D()
	p.Seek(300 * time.Millisecond)
	p.Seek(1500 * time.Millisecond)
	got, _ := p.Camera3D()
	if math.Abs(float64(got.Projection.FOVY-want.Projection.FOVY)) > 1e-6 {
		t.Fatalf("backward seek changed FOV from %v to %v", want.Projection.FOVY, got.Projection.FOVY)
	}
}

func TestTimeline3DCameraAnimationRejectsProjectionMismatch(t *testing.T) {
	height := float32(6)
	doc := &sceneformat.SceneDoc{Version: 4, Layers: []sceneformat.LayerDoc{{Objects: []sceneformat.ObjectDoc{{
		ID: "cam", Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionOrthographic, OrthoHeight: &height, Current: true},
	}}}}}
	anim := &resource.Animation{Header: resource.NewHeader(resource.KindAnimation), Length: 1, Tracks: []resource.Track{{Property: "camera.fov", Keys: []resource.Key{{Time: 0, Value: 60}, {Time: 1, Value: 30}}}}}
	c := cutscene.Cutscene{Version: 2, Kind: cutscene.KindTimeline, Length: cutscene.Duration(time.Second), Tracks: []cutscene.Track{{Kind: cutscene.TrackAnimation, Target: "cam", Clips: []cutscene.Clip{{Duration: cutscene.Duration(time.Second), Animation: "lens"}}}}}
	if _, err := cutscene.NewTimelinePlayer(c, cutscene.TimelineTarget{Scene3D: &cutscene.Scene3DTarget{Doc: doc}, LoadAnimation: func(string) (*resource.Animation, error) { return anim, nil }}); err == nil {
		t.Fatal("camera.fov on orthographic camera was accepted")
	}
}
