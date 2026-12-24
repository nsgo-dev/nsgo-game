package sceneformat_test

import (
	"math"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo/core"
)

func findObject(t *testing.T, doc *sceneformat.SceneDoc, id string) *sceneformat.ObjectDoc {
	t.Helper()
	var found *sceneformat.ObjectDoc
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if o.ID == id {
				found = o
				return false
			}
			return true
		})
	}
	if found == nil {
		t.Fatalf("object %q not found", id)
	}
	return found
}

// Two rooms side by side, each with a follow2d vcam confined to the room's trigger box: as the hero walks from one room into the next, the view stays inside the active room and blends across the door when the hero enters the second room's trigger.
func TestBuildVCamDirector2DRoomConfinersBlendAtTrigger(t *testing.T) {
	src := `version: 3
name: Rooms
virtualWidth: 320
virtualHeight: 180
camera:
  zoom: 1
  bounds: {x: 0, y: 0, width: 1280, height: 360}
  follow:
    positionSpeed: 0
layers:
  - name: world
    space: world
    objects:
      - id: hero
        x: 100
        y: 180
      - id: room_a
        x: 320
        y: 180
        components:
          trigger2d:
            shape: box
            width: 640
            height: 360
      - id: room_b
        x: 960
        y: 180
        components:
          trigger2d:
            shape: box
            width: 640
            height: 360
          vcam_trigger:
            version: 1
            vcam: cam_b
            priority: 50
      - id: cam_a
        components:
          vcam:
            version: 1
            kind: follow2d
            priority: 10
            target: hero
            confiner: room_a
      - id: cam_b
        components:
          vcam:
            version: 1
            kind: follow2d
            priority: 5
            target: hero
            confiner: room_b
            blendDuration: 0.5
            blendCurve: linear
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cam2d := &tilemap.Camera{Width: 320, Height: 180, Zoom: 1}
	sys, err := sceneformat.BuildVCamDirector(sceneformat.VCamBuildOptions{Doc: doc, Camera2D: cam2d})
	if err != nil {
		t.Fatalf("BuildVCamDirector: %v", err)
	}
	wantA := core.Bounds{Origin: core.Point{X: 0, Y: 0}, Size: core.Size{Width: 640, Height: 360}}
	if c := sys.VCams["cam_a"].Confiner2D; c == nil || c.Bounds == nil || *c.Bounds != wantA || len(c.Polygon) != 0 {
		t.Fatalf("cam_a Confiner2D = %+v, want Bounds %+v", c, wantA)
	}

	hero := findObject(t, doc, "hero")
	sys.Director.Snap()
	if cam2d.X != 160 {
		t.Fatalf("snapped X = %v, want 160 (view left edge on room_a's wall)", cam2d.X)
	}
	entered := false
	prev := cam2d.X
	for x := float32(100); x <= 1200; x += 8 {
		hero.X = x
		if !entered && x >= 640 {
			sys.NotifyEnter("room_b", "hero")
			entered = true
		}
		sys.Step(16 * time.Millisecond)
		if !entered && (!(cam2d.X >= 160) || !(cam2d.X <= 480)) {
			t.Fatalf("hero at %v in room_a: view center X = %v leaves room_a [160, 480]", x, cam2d.X)
		}
		if !(math.Abs(float64(cam2d.X-prev)) <= 24) {
			t.Fatalf("hero at %v: view jumped from X %v to %v", x, prev, cam2d.X)
		}
		if cam2d.Y != 180 {
			t.Fatalf("hero at %v: view center Y = %v, want 180", x, cam2d.Y)
		}
		prev = cam2d.X
	}
	if got := sys.Director.Active(); got != sys.VCams["cam_b"] {
		t.Fatalf("active vcam = %v, want cam_b", got.Name)
	}
	if cam2d.X != 1120 {
		t.Fatalf("hero at 1200 in room_b: view center X = %v, want 1120 (view right edge on room_b's wall)", cam2d.X)
	}
}

func TestBuildVCamDirector2DPolygonAndRotatedBoxConfiners(t *testing.T) {
	src := `version: 3
name: Polygons
virtualWidth: 160
virtualHeight: 90
camera:
  bounds: {x: -1000, y: -1000, width: 3000, height: 3000}
layers:
  - name: world
    space: world
    objects:
      - id: cave
        x: 100
        y: 50
        visible: false
        components:
          polygon2d:
            points: [[0, 0], [800, 0], [400, 600]]
      - id: tilted
        x: 400
        y: 400
        rotation: 0.5
        components:
          collider2d:
            shape: box
            width: 400
            height: 200
            isTrigger: true
      - id: cave_cam
        x: 2000
        y: 2000
        components:
          vcam:
            version: 1
            kind: fixed
            priority: 10
            confiner: cave
      - id: tilted_cam
        x: -900
        y: 400
        components:
          vcam:
            version: 1
            kind: fixed
            priority: 5
            confiner: tilted
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cam2d := &tilemap.Camera{Width: 160, Height: 90, Zoom: 1}
	sys, err := sceneformat.BuildVCamDirector(sceneformat.VCamBuildOptions{Doc: doc, Camera2D: cam2d})
	if err != nil {
		t.Fatalf("BuildVCamDirector: %v", err)
	}
	check := func(name string, poly []core.Point) {
		t.Helper()
		c := sys.VCams[name].Confiner2D
		if c == nil || len(c.Polygon) < 3 || c.Bounds == nil {
			t.Fatalf("%s Confiner2D = %+v, want a polygon with the scene bounds", name, c)
		}
		sys.Director.Snap()
		pose := camera.Pose2D{X: cam2d.X, Y: cam2d.Y, Zoom: cam2d.Zoom}
		for _, corner := range viewCornersOf(pose, 160, 90) {
			if !insideConvexPolygon(poly, corner, 1e-2) {
				t.Fatalf("%s: view at (%v, %v) has corner %v outside %v", name, cam2d.X, cam2d.Y, corner, poly)
			}
		}
	}
	check("cave_cam", []core.Point{{X: 100, Y: 50}, {X: 900, Y: 50}, {X: 500, Y: 650}})

	sin, cos := math.Sincos(0.5)
	rot := func(lx, ly float64) core.Point {
		return core.Point{X: core.Points(400 + lx*cos - ly*sin), Y: core.Points(400 + lx*sin + ly*cos)}
	}
	sys.Director.SetPriority(sys.VCams["tilted_cam"], 20)
	check("tilted_cam", []core.Point{rot(-200, -100), rot(200, -100), rot(200, 100), rot(-200, 100)})
}

// A polygon confiner reaching past the scene camera bounds is cut to them: the Director clamps every pose to the scene bounds afterwards, which would otherwise push a view the polygon placed past the left edge back across the slanted right wall.
func TestBuildVCamDirector2DPolygonConfinerCutToSceneBounds(t *testing.T) {
	src := `version: 3
name: Edge
virtualWidth: 160
virtualHeight: 90
camera:
  bounds: {x: 0, y: 0, width: 1000, height: 1000}
layers:
  - name: world
    space: world
    objects:
      - id: slope
        visible: false
        components:
          polygon2d:
            points: [[-400, 0], [200, 0], [-200, 1000], [-400, 1000]]
      - id: cam
        x: 500
        y: 500
        components:
          vcam:
            version: 1
            kind: fixed
            priority: 10
            confiner: slope
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cam2d := &tilemap.Camera{Width: 160, Height: 90, Zoom: 1}
	sys, err := sceneformat.BuildVCamDirector(sceneformat.VCamBuildOptions{Doc: doc, Camera2D: cam2d})
	if err != nil {
		t.Fatalf("BuildVCamDirector: %v", err)
	}
	for _, p := range sys.VCams["cam"].Confiner2D.Polygon {
		if !(p.X >= -1e-3) || !(p.X <= 1000+1e-3) || !(p.Y >= -1e-3) || !(p.Y <= 1000+1e-3) {
			t.Fatalf("Confiner2D.Polygon vertex %v lies outside the scene bounds", p)
		}
	}
	sys.Director.Snap()
	slope := []core.Point{{X: -400, Y: 0}, {X: 200, Y: 0}, {X: -200, Y: 1000}, {X: -400, Y: 1000}}
	bounds := []core.Point{{X: 0, Y: 0}, {X: 1000, Y: 0}, {X: 1000, Y: 1000}, {X: 0, Y: 1000}}
	pose := camera.Pose2D{X: cam2d.X, Y: cam2d.Y, Zoom: cam2d.Zoom}
	for _, corner := range viewCornersOf(pose, 160, 90) {
		if !insideConvexPolygon(slope, corner, 1e-2) || !insideConvexPolygon(bounds, corner, 1e-2) {
			t.Fatalf("view at (%v, %v) has corner %v outside the slope polygon or the scene bounds", cam2d.X, cam2d.Y, corner)
		}
	}
}

func viewCornersOf(pose camera.Pose2D, viewW, viewH float32) []core.Point {
	cam := tilemap.Camera{X: pose.X, Y: pose.Y, Zoom: pose.Zoom, Rotation: pose.Rotation, Width: viewW, Height: viewH}
	return []core.Point{
		cam.ViewToWorld(core.Point{}),
		cam.ViewToWorld(core.Point{X: core.Points(viewW)}),
		cam.ViewToWorld(core.Point{X: core.Points(viewW), Y: core.Points(viewH)}),
		cam.ViewToWorld(core.Point{Y: core.Points(viewH)}),
	}
}

func insideConvexPolygon(poly []core.Point, p core.Point, tol float64) bool {
	var area float64
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		area += float64(a.X)*float64(b.Y) - float64(a.Y)*float64(b.X)
	}
	for i := range poly {
		a, b := poly[i], poly[(i+1)%len(poly)]
		ex, ey := float64(b.X-a.X), float64(b.Y-a.Y)
		cross := (ex*float64(p.Y-a.Y) - ey*float64(p.X-a.X)) / math.Hypot(ex, ey)
		if area < 0 {
			cross = -cross
		}
		if cross < -tol {
			return false
		}
	}
	return true
}

func TestBuildVCamDirector3DConvexConfiners(t *testing.T) {
	src := `version: 4
name: Hulls
layers:
  - name: world
    objects:
      - id: wedge
        path3d:
          points:
            - {p: [0, 0, 0]}
            - {p: [10, 0, 0]}
            - {p: [0, 0, 10]}
            - {p: [0, 5, 0]}
            - {p: [10, 5, 0]}
            - {p: [0, 5, 10]}
      - id: silo
        mesh: cylinder
        visible: false
        scaleX: 10
        scaleY: 4
        scaleZ: 10
        components:
          trigger3d:
            shape: convex
      - id: silo_parts
        mesh: cylinder
        visible: false
        scaleX: 10
        scaleY: 4
        scaleZ: 10
        components:
          collider3d:
            shape: convex
            decompose: true
      - id: wedge_cam
        x: 8
        y: 2
        posZ: 8
        components:
          vcam:
            version: 1
            kind: fixed
            priority: 10
            confiner: wedge
      - id: silo_cam
        x: 5
        y: 0
        posZ: 5
        components:
          vcam:
            version: 1
            kind: fixed
            priority: 5
            confiner: silo
      - id: silo_parts_cam
        x: 5
        y: 0
        posZ: 5
        components:
          vcam:
            version: 1
            kind: fixed
            priority: 1
            confiner: silo_parts
`
	doc, err := sceneformat.Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sys, err := sceneformat.BuildVCamDirector(sceneformat.VCamBuildOptions{Doc: doc})
	if err != nil {
		t.Fatalf("BuildVCamDirector: %v", err)
	}
	for _, id := range []string{"wedge_cam", "silo_cam", "silo_parts_cam"} {
		if c := sys.VCams[id].Confiner; c == nil || c.Kind != camera.ConfinerConvex {
			t.Fatalf("%s Confiner = %+v, want a convex hull", id, c)
		}
	}

	// The wedge is x + z <= 10 for y in [0, 5]: (8, 2, 8) clamps to the nearest point of its slanted face, (5, 2, 5).
	sys.Director.Snap()
	if pos := sys.Director.Pose3D().Pos; !(pos.Sub(math3d.Vec3{X: 5, Y: 2, Z: 5}).Len() <= 1e-3) {
		t.Fatalf("wedge_cam position = %v, want (5, 2, 5)", pos)
	}

	// The silo is a cylinder of radius 5: the box its scale spans would keep (5, 0, 5), the hull pulls it in to the wall.
	sys.Director.SetPriority(sys.VCams["silo_cam"], 20)
	sys.Director.Snap()
	pos := sys.Director.Pose3D().Pos
	if r := math.Hypot(float64(pos.X), float64(pos.Z)); !(r <= 5+1e-3) || !(r >= 4.8) {
		t.Fatalf("silo_cam position = %v at radius %v, want on the silo wall (radius in [4.8, 5])", pos, r)
	}
}

func TestBuildVCamDirectorConfinerErrors(t *testing.T) {
	for name, tc := range map[string]struct{ src, want string }{
		"2D circle collider": {
			src: `version: 3
name: Bad
layers:
  - name: world
    objects:
      - id: zone
        components:
          collider2d:
            shape: circle
            radius: 50
      - id: cam
        components:
          vcam:
            version: 1
            kind: fixed
            confiner: zone
`,
			want: `"circle"`,
		},
		"2D missing object": {
			src: `version: 3
name: Bad
layers:
  - name: world
    objects:
      - id: cam
        components:
          vcam:
            version: 1
            kind: follow2d
            confiner: nowhere
`,
			want: `confiner object "nowhere" not found`,
		},
		"2D outside scene bounds": {
			src: `version: 3
name: Bad
camera:
  bounds: {x: 0, y: 0, width: 100, height: 100}
layers:
  - name: world
    objects:
      - id: zone
        x: 500
        y: 500
        scaleX: 50
        scaleY: 50
      - id: cam
        components:
          vcam:
            version: 1
            kind: fixed
            confiner: zone
`,
			want: "outside the scene camera bounds",
		},
		"2D polygon outside scene bounds": {
			src: `version: 3
name: Bad
camera:
  bounds: {x: 0, y: 0, width: 100, height: 100}
layers:
  - name: world
    objects:
      - id: zone
        visible: false
        components:
          polygon2d:
            points: [[200, 0], [300, 0], [250, 80]]
      - id: cam
        components:
          vcam:
            version: 1
            kind: fixed
            confiner: zone
`,
			want: "outside the scene camera bounds",
		},
		"3D flat path3d": {
			src: `version: 4
name: Bad
layers:
  - name: world
    objects:
      - id: flat
        path3d:
          points:
            - {p: [0, 0, 0]}
            - {p: [10, 0, 0]}
            - {p: [0, 0, 10]}
            - {p: [10, 0, 10]}
      - id: cam
        posZ: 1
        components:
          vcam:
            version: 1
            kind: fixed
            dimension: 3d
            confiner: flat
`,
			want: `confiner object "flat" points`,
		},
	} {
		doc, err := sceneformat.Parse([]byte(tc.src))
		if err != nil {
			t.Fatalf("%s: Parse: %v", name, err)
		}
		_, err = sceneformat.BuildVCamDirector(sceneformat.VCamBuildOptions{Doc: doc, ViewWidth: 320, ViewHeight: 180})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: BuildVCamDirector error = %v, want one containing %q", name, err, tc.want)
		}
	}
}
