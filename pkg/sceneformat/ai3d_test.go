package sceneformat_test

import (
	"math"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/smart3d"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/tactical3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

func near3(a, b math3d.Vec3, eps float64) bool {
	return math.Abs(float64(a.X-b.X)) <= eps && math.Abs(float64(a.Y-b.Y)) <= eps && math.Abs(float64(a.Z-b.Z)) <= eps
}

// A Y-up 3D scene: wall_cover stands at (4, 0, -2) behind a wall whose face looks down -Z (the cover's facing points +Z, into the wall), open_cover faces the other way, and a balcony turned 90 degrees about +Y lifts ledge_cover to Y = 3.
const cover3DSceneYAML = `version: 4
name: Cover3D
layers:
  - name: level
    objects:
      - id: wall_cover
        x: 4
        posZ: -2
        components:
          cover_point:
            facingY: 1
            height: full
            tags: wall
      - id: open_cover
        x: -4
        posZ: -2
        components:
          cover_point:
            height: half
      - id: balcony
        "y": 3
        rotY: 1.5707964
        children:
          - id: ledge_cover
            x: 1
            components:
              cover_point:
                facingX: 1
                facingY: 0
                height: half
`

func TestExtractCoverPoints3DUsesYUpTransforms(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(cover3DSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	pts, err := sceneformat.ExtractCoverPoints3D(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 3 {
		t.Fatalf("got %d cover points, want 3", len(pts))
	}
	type want struct {
		pos       [2]float32
		elevation float32
		facing    [2]float32
		height    ai.CoverHeight
	}
	wants := []want{
		{pos: [2]float32{4, -2}, elevation: 0, facing: [2]float32{0, 1}, height: ai.CoverFull},
		{pos: [2]float32{-4, -2}, elevation: 0, facing: [2]float32{0, -1}, height: ai.CoverHalf},
		// rotY +90 degrees turns local +X onto world -Z.
		{pos: [2]float32{0, -1}, elevation: 3, facing: [2]float32{0, -1}, height: ai.CoverHalf},
	}
	for i, w := range wants {
		p := pts[i]
		if p.ID != uint64(i+1) {
			t.Errorf("point %d ID = %d, want %d", i, p.ID, i+1)
		}
		if !(math.Abs(float64(p.Pos.X-w.pos[0])) <= 1e-5) || !(math.Abs(float64(p.Pos.Y-w.pos[1])) <= 1e-5) || !(math.Abs(float64(p.Elevation-w.elevation)) <= 1e-5) {
			t.Errorf("point %d at XZ (%v, %v) elevation %v, want XZ %v elevation %v", i, p.Pos.X, p.Pos.Y, p.Elevation, w.pos, w.elevation)
		}
		if !(math.Abs(float64(p.Facing.X-w.facing[0])) <= 1e-5) || !(math.Abs(float64(p.Facing.Y-w.facing[1])) <= 1e-5) {
			t.Errorf("point %d facing %v, want %v", i, p.Facing, w.facing)
		}
		if p.Height != w.height {
			t.Errorf("point %d height %v, want %v", i, p.Height, w.height)
		}
	}
	if len(pts[0].Tags) != 1 || pts[0].Tags[0] != "wall" {
		t.Errorf("wall_cover tags = %v, want [wall]", pts[0].Tags)
	}

	// A threat on +Z is shielded only by the cover whose wall faces -Z, found at its 3D position.
	q := tactical3d.NewQuery(
		[]tactical3d.Generator{&tactical3d.CoverPointGenerator{Points: tactical3d.CoverPointsFrom2D(pts)}},
		&tactical3d.DotTest{Mode: tactical3d.DotCoverToTarget, HorizontalOnly: true, Filter: ai.AtLeast(0.5), Weight: 1},
	)
	got := q.Run(tactical3d.Context{QuerierPos: math3d.Vec3{X: 0, Y: 0, Z: -6}, TargetPos: math3d.Vec3{X: 4, Y: 0, Z: 10}})
	if len(got) != 1 {
		t.Fatalf("query returned %d candidates, want 1: %+v", len(got), got)
	}
	if got[0].CoverID != 1 || !near3(got[0].Pos, math3d.Vec3{X: 4, Y: 0, Z: -2}, 1e-5) {
		t.Fatalf("query returned cover %d at %v, want cover 1 at (4, 0, -2)", got[0].CoverID, got[0].Pos)
	}

	// The 2D extractor reads the same objects in the ground plane, so it puts wall_cover's posZ into Elevation: the 3D path is what places it correctly.
	flat, err := sceneformat.ExtractCoverPoints(doc)
	if err != nil {
		t.Fatal(err)
	}
	if flat[0].Elevation != -2 {
		t.Fatalf("2D extraction elevation = %v, want -2 (posZ read as height)", flat[0].Elevation)
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	fromBuilt, err := sceneformat.ExtractBuiltCoverPoints3D(built)
	if err != nil {
		t.Fatal(err)
	}
	if len(fromBuilt) != len(pts) || fromBuilt[2].Pos != pts[2].Pos || fromBuilt[2].Elevation != pts[2].Elevation {
		t.Fatalf("ExtractBuiltCoverPoints3D = %+v, want %+v", fromBuilt, pts)
	}
}

func TestExtractCoverPoints3DRejectsVerticalFacing(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
name: Tilted
layers:
  - name: level
    objects:
      - id: tilted
        rotX: 1.5707964
        components:
          cover_point: {facingY: 1}
`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = sceneformat.ExtractCoverPoints3D(doc)
	if err == nil || !strings.Contains(err.Error(), "horizontal") {
		t.Fatalf("ExtractCoverPoints3D error = %v, want a facing that is not horizontal refused", err)
	}
}

// A bench turned 90 degrees about +Y with a sit slot 0.45 m up, and a stool scaled 2x vertically whose slot height doubles.
const smart3DSceneYAML = `version: 4
name: Smart3D
layers:
  - name: level
    objects:
      - id: bench
        x: 2
        posZ: 5
        rotY: 1.5707964
        components:
          smart_object:
            version: 1
            tags: [furniture]
            slots:
              - id: sit
                offset: [0.3, 0.45]
                offsetZ: 0.2
                tags: [sit]
                behavior: sit
                params: {duration: 4}
      - id: stool
        x: -3
        scaleY: 2
        components:
          smart_object:
            version: 1
            slots:
              - id: perch
                offset: [0, 0.45]
                facing: 1.5707964
                tags: [sit]
      - id: broken_chair
        x: 1
        components:
          smart_object:
            version: 1
            enabled: false
            slots:
              - id: sit
                offset: [0, 0.45]
                tags: [sit]
`

func TestExtractSmartObjects3DKeepsSlotHeight(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(smart3DSceneYAML))
	if err != nil {
		t.Fatal(err)
	}
	objs, err := sceneformat.ExtractSmartObjects3D(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 3 {
		t.Fatalf("got %d smart objects, want 3", len(objs))
	}
	bench := objs[0]
	if bench.ID != "bench" || !near3(bench.Pos, math3d.Vec3{X: 2, Y: 0, Z: 5}, 1e-6) || !bench.Enabled {
		t.Fatalf("bench = %+v, want enabled at (2, 0, 5)", bench)
	}
	wantRot := math3d.QuatFromAxisAngle(math3d.Vec3UnitY(), 1.5707964)
	if !(math.Abs(float64(bench.Rotation.Dot(wantRot))) >= 1-1e-6) {
		t.Fatalf("bench rotation = %v, want %v", bench.Rotation, wantRot)
	}
	sit := bench.Slots[0]
	if sit.ID != "sit" || !near3(sit.Offset, math3d.Vec3{X: 0.3, Y: 0.45, Z: 0.2}, 1e-6) {
		t.Fatalf("sit slot offset = %v, want (0.3, 0.45, 0.2): Y is the height above the bench", sit.Offset)
	}
	if !near3(sit.Facing, math3d.Vec3{X: 1}, 1e-6) || sit.Behavior != "sit" || sit.Params["duration"] != 4 {
		t.Fatalf("sit slot = %+v, want facing +X, behavior sit, duration 4", sit)
	}
	if perch := objs[1].Slots[0]; !near3(perch.Offset, math3d.Vec3{Y: 0.9}, 1e-6) || !near3(perch.Facing, math3d.Vec3{Z: 1}, 1e-6) {
		t.Fatalf("stool perch = %+v, want offset (0, 0.9, 0) under scaleY 2 and facing +Z", perch)
	}
	if objs[2].Enabled {
		t.Fatal("broken_chair extracted enabled, want disabled")
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatal(err)
	}
	reg := smart3d.New()
	if err := sceneformat.PopulateSmartObjects3D(built, reg); err != nil {
		t.Fatal(err)
	}
	pos, facing, ok := reg.SlotWorldPose("bench", "sit")
	if !ok {
		t.Fatal("bench sit slot not registered")
	}
	// rotY +90 degrees maps local (x, y, z) to (z, y, -x).
	if !near3(pos, math3d.Vec3{X: 2.2, Y: 0.45, Z: 4.7}, 1e-5) || !near3(facing, math3d.Vec3{Z: -1}, 1e-5) {
		t.Fatalf("bench sit world pose = %v facing %v, want (2.2, 0.45, 4.7) facing -Z", pos, facing)
	}
	claims := reg.FindInRadius(math3d.Vec3{}, 10, smart3d.Query{Tags: []string{"sit"}})
	if len(claims) != 2 || claims[0].ObjectID != "bench" || claims[1].ObjectID != "stool" {
		t.Fatalf("FindInRadius sit = %+v, want bench and stool (broken_chair disabled)", claims)
	}
}

func TestExtractAI3DKeepsTopLevelChildLocal(t *testing.T) {
	doc, err := sceneformat.Parse([]byte(`version: 4
name: TopLevel3D
layers:
  - name: level
    objects:
      - id: tower
        "y": 5
        posZ: 2
        children:
          - id: detached_cover
            x: 1
            topLevel: true
            components:
              cover_point: {}
          - id: detached_bench
            x: -1
            topLevel: true
            components:
              smart_object:
                version: 1
                slots:
                  - id: sit
                    offset: [0, 0.45]
`))
	if err != nil {
		t.Fatal(err)
	}
	pts, err := sceneformat.ExtractCoverPoints3D(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(pts) != 1 || pts[0].Pos.X != 1 || pts[0].Pos.Y != 0 || pts[0].Elevation != 0 {
		t.Fatalf("cover points = %+v, want one at XZ (1, 0) elevation 0: a topLevel child ignores its parent's transform", pts)
	}
	objs, err := sceneformat.ExtractSmartObjects3D(doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(objs) != 1 || !near3(objs[0].Pos, math3d.Vec3{X: -1}, 1e-6) {
		t.Fatalf("smart objects = %+v, want one at (-1, 0, 0): a topLevel child ignores its parent's transform", objs)
	}
}
