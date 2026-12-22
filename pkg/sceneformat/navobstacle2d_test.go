package sceneformat_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
)

func TestNavRegion2DAreaFlagsTileSizeRoundTripMergeAndBuild(t *testing.T) {
	raw := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Area Nav
virtualWidth: 320
virtualHeight: 160
layers:
  - name: world
    space: world
    objects:
      - id: floor_base
        components:
          navregion2d:
            area: 0
            flags: 1
            mode: walkable
            points: [[0, 0], [320, 0], [320, 160], [0, 160]]
            tileSize: 64
            version: 1
      - id: hazard_strip
        components:
          navregion2d:
            area: 6
            flags: 5
            mode: walkable
            points: [[100, 0], [220, 0], [220, 80], [100, 80]]
            version: 1
`)
	reg := sceneformat.NavRegion2DComponentRegistry()
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(raw, encoded) {
		t.Fatalf("round-trip YAML mismatch:\n--- want ---\n%s\n--- got ---\n%s", raw, encoded)
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.NavBake2D == nil || built.NavMesh2D == nil || built.TiledNavMesh2D == nil {
		t.Fatalf("expected NavBake2D, NavMesh2D, and TiledNavMesh2D to be non-nil")
	}
	if built.TiledNavMesh2D.TileSize() != 64 {
		t.Fatalf("TiledNavMesh2D.TileSize() = %v, want 64", built.TiledNavMesh2D.TileSize())
	}
	if len(built.NavBake2D.PolygonAreas) != len(built.NavBake2D.Polygons) || len(built.NavBake2D.PolygonFlags) != len(built.NavBake2D.Polygons) {
		t.Fatalf("expected PolygonAreas and PolygonFlags populated for %d polygons, got areas=%d flags=%d",
			len(built.NavBake2D.Polygons), len(built.NavBake2D.PolygonAreas), len(built.NavBake2D.PolygonFlags))
	}

	// Verify point inside hazard_strip has NavAreaHazard (6) and flags 5 on BOTH NavMesh2D and TiledNavMesh2D.
	hazPt := core.Point{X: 160, Y: 40}
	pIdx := built.NavMesh2D.FindPolygon(hazPt)
	if pIdx < 0 {
		t.Fatal("hazard point not found in NavMesh2D")
	}
	if built.NavMesh2D.PolygonArea(pIdx) != pathfind.NavAreaHazard || built.NavMesh2D.PolygonFlags(pIdx) != pathfind.NavFlags(5) {
		t.Fatalf("NavMesh2D hazard poly = (area=%d, flags=%d), want (6, 5)",
			built.NavMesh2D.PolygonArea(pIdx), built.NavMesh2D.PolygonFlags(pIdx))
	}
	ref, ok := built.TiledNavMesh2D.FindPolygon(hazPt)
	if !ok {
		t.Fatal("hazard point not found in TiledNavMesh2D")
	}
	if built.TiledNavMesh2D.PolygonArea(ref) != pathfind.NavAreaHazard || built.TiledNavMesh2D.PolygonFlags(ref) != pathfind.NavFlags(5) {
		t.Fatalf("TiledNavMesh2D hazard poly = (area=%d, flags=%d), want (6, 5)",
			built.TiledNavMesh2D.PolygonArea(ref), built.TiledNavMesh2D.PolygonFlags(ref))
	}

	// Additive EnterCost on NavAreaHazard routes around the strip on both NavMesh2D and TiledNavMesh2D!
	start := core.Point{X: 40, Y: 40}
	goal := core.Point{X: 280, Y: 40}
	filter := pathfind.DefaultNavFilter()
	filter.SetAreaEnterCost(pathfind.NavAreaHazard, 200)
	for _, tc := range []struct {
		name string
		path []core.Point
		ok   bool
	}{
		func() struct {
			name string
			path []core.Point
			ok   bool
		} {
			p, ok := built.NavMesh2D.FindPathWithFilter(start, goal, filter)
			return struct {
				name string
				path []core.Point
				ok   bool
			}{"NavMesh2D", p, ok}
		}(),
		func() struct {
			name string
			path []core.Point
			ok   bool
		} {
			p, ok := built.TiledNavMesh2D.FindPathWithFilter(start, goal, filter)
			return struct {
				name string
				path []core.Point
				ok   bool
			}{"TiledNavMesh2D", p, ok}
		}(),
	} {
		if !tc.ok {
			t.Fatalf("%s FindPathWithFilter failed", tc.name)
		}
		detoured := false
		for _, pt := range tc.path {
			if pt.Y >= 79.5 {
				detoured = true
				break
			}
		}
		if !detoured {
			t.Fatalf("%s path %v did not detour around high-EnterCost hazard strip", tc.name, tc.path)
		}
	}

	// Clone, 3-way Merge, and ObjectOverride parity.
	baseDoc := doc.Clone()
	ours := doc.Clone()
	theirs := doc.Clone()
	ours.Layers[0].Objects[0].Components[sceneformat.NavRegion2DComponentName].(map[string]any)["tileSize"] = 32.0
	theirs.Layers[0].Objects[1].Components[sceneformat.NavRegion2DComponentName].(map[string]any)["area"] = 3
	mr, err := sceneformat.Merge(baseDoc, ours, theirs)
	if err != nil || mr.HasConflicts() {
		t.Fatalf("Merge failed: err=%v conflicts=%+v", err, mr.Conflicts)
	}
	if got := mr.Doc.Layers[0].Objects[0].Components[sceneformat.NavRegion2DComponentName].(map[string]any)["tileSize"]; got != 32.0 {
		t.Fatalf("merged tileSize = %v, want 32", got)
	}
	if got := mr.Doc.Layers[0].Objects[1].Components[sceneformat.NavRegion2DComponentName].(map[string]any)["area"]; got != 3 {
		t.Fatalf("merged area = %v, want 3", got)
	}

	// ObjectOverride parity on an instanced scene overriding navregion2d area/flags/tileSize.
	fsys := fstest.MapFS{
		"prefabs/zone.scene.yaml": {Data: []byte(`version: 2
layers:
  - name: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            area: 0
            flags: 1
            tileSize: 64
            points: [[0, 0], [100, 0], [100, 100], [0, 100]]
`)},
	}
	parentDoc := &sceneformat.SceneDoc{
		Version: 2,
		Layers: []sceneformat.LayerDoc{{
			Name:  "world",
			Space: sceneformat.SpaceWorld,
			Objects: []sceneformat.ObjectDoc{{
				ID:    "z1",
				Scene: "prefabs/zone.scene.yaml",
				Overrides: map[string]sceneformat.ObjectOverride{
					"floor": {
						Components: map[string]any{
							sceneformat.NavRegion2DComponentName: map[string]any{
								"version":  1,
								"area":     int(pathfind.NavAreaRoad),
								"flags":    int(pathfind.NavFlagWalk),
								"tileSize": 32.0,
								"points":   [][2]float64{{0, 0}, {100, 0}, {100, 100}, {0, 100}},
							},
						},
					},
				},
			}},
		}},
	}
	resolved, err := sceneformat.Resolve(parentDoc, sceneformat.FSScenes{FS: fsys})
	if err != nil {
		t.Fatalf("Resolve with navregion2d ObjectOverride: %v", err)
	}
	ovBuilt, err := sceneformat.Build(resolved, nil)
	if err != nil {
		t.Fatalf("Build(resolved override): %v", err)
	}
	if ovBuilt.TiledNavMesh2D == nil || ovBuilt.TiledNavMesh2D.TileSize() != 32 {
		t.Fatalf("override TiledNavMesh2D = %v, want TileSize=32", ovBuilt.TiledNavMesh2D)
	}
	if ref, ok := ovBuilt.TiledNavMesh2D.FindPolygon(core.Point{X: 50, Y: 50}); !ok || ovBuilt.TiledNavMesh2D.PolygonArea(ref) != pathfind.NavAreaRoad {
		t.Fatalf("override polygon area = (ok=%v, area=%d), want NavAreaRoad", ok, ovBuilt.TiledNavMesh2D.PolygonArea(ref))
	}

	// Strict YAML validation rejects invalid area, negative/non-finite tileSize, and unknown fields.
	for _, tc := range []struct {
		name, fieldLine string
	}{
		{"negative area", "area: -1"},
		{"area above 255", "area: 256"},
		{"negative tileSize", "tileSize: -16"},
		{"NaN tileSize", "tileSize: .nan"},
		{"Inf tileSize", "tileSize: .inf"},
		{"unknown field", "bogusField: 1"},
	} {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			bad := "version: 2\nlayers:\n  - name: w\n    objects:\n      - id: r\n        components:\n          navregion2d:\n            version: 1\n            points: [[0, 0], [10, 0], [10, 10]]\n            " + tc.fieldLine + "\n"
			if _, err := sceneformat.Parse([]byte(bad)); err == nil {
				t.Fatalf("Parse accepted invalid navregion2d (%s)", tc.name)
			}
			if _, err := sceneformat.ParseWith([]byte(bad), sceneformat.ParseOptions{Components: reg}); err == nil {
				t.Fatalf("ParseWith accepted invalid navregion2d (%s)", tc.name)
			}
		})
	}
}

func TestNavLinkEnterCostSceneRoundTripAndRouting(t *testing.T) {
	reg := sceneformat.NavRegion2DComponentRegistry()
	if err := sceneformat.RegisterNavLink(reg); err != nil {
		t.Fatalf("RegisterNavLink: %v", err)
	}
	raw := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Link EnterCost
layers:
  - name: world
    space: world
    objects:
      - id: left
        components:
          navregion2d:
            points: [[0, 0], [30, 0], [30, 100], [0, 100]]
            tileSize: 32
            version: 1
      - id: bridge_walk
        components:
          navregion2d:
            points: [[30, 80], [90, 80], [90, 100], [30, 100]]
            version: 1
      - id: right
        components:
          navregion2d:
            points: [[90, 0], [120, 0], [120, 100], [90, 100]]
            version: 1
      - id: shortcut
        x: 25
        "y": 10
        components:
          nav_link:
            bidirectional: true
            cost: 10
            endX: 70
            endY: 0
            enterCost: 250
`)
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(raw, encoded) {
		t.Fatalf("nav_link round-trip mismatch:\n--- want ---\n%s\n--- got ---\n%s", raw, encoded)
	}
	links, err := sceneformat.ExtractNavLinks2D(doc)
	if err != nil || len(links) != 1 || links[0].EnterCost != 250 {
		t.Fatalf("ExtractNavLinks2D = (%+v, %v), want EnterCost=250", links, err)
	}

	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	start, goal := core.Point{X: 10, Y: 10}, core.Point{X: 110, Y: 10}
	// With enterCost=250, link total (260+) > walking over top bridge (~220), so both NavMesh2D and TiledNavMesh2D walk!
	if res := built.NavMesh2D.FindPathWithOptions(start, goal, pathfind.PathOptions{}); !res.Found || res.HasLinks() {
		t.Fatalf("NavMesh2D should walk over bridge due to enterCost=250, got %+v", res)
	}
	if res := built.TiledNavMesh2D.FindPathWithOptions(start, goal, pathfind.PathOptions{}); !res.Found || res.HasLinks() {
		t.Fatalf("TiledNavMesh2D should walk over bridge due to enterCost=250, got %+v", res)
	}

	// Reject negative/NaN enterCost.
	for _, bad := range []string{"enterCost: -5", "enterCost: .nan", "enterCost: .inf"} {
		src := "version: 2\nlayers:\n  - name: w\n    objects:\n      - id: l\n        components:\n          nav_link:\n            endX: 10\n            " + bad + "\n"
		if _, err := sceneformat.Parse([]byte(src)); err == nil {
			t.Fatalf("Parse accepted invalid nav_link (%s)", bad)
		}
	}
}

func TestNavObstacle2DValidationRoundTripAndSchema(t *testing.T) {
	reg := sceneformat.NavObstacle2DComponentRegistry()
	raw := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/scene.v2.json
version: 2
name: Obstacles
layers:
  - name: world
    space: world
    objects:
      - id: box_obs
        x: 64
        "y": 64
        components:
          nav_obstacle2d:
            avoidanceEnabled: true
            enabled: true
            height: 24
            margin: 2
            mode: carve
            shape: box
            width: 32
      - id: circle_obs
        x: 160
        "y": 64
        components:
          nav_obstacle2d:
            area: 3
            flags: 1
            mode: mark
            radius: 18
            shape: circle
      - id: poly_obs
        x: 240
        "y": 64
        components:
          nav_obstacle2d:
            mode: carve
            points: [[-10, -10], [20, -10], [20, 5], [0, 5], [0, 20], [-10, 20]]
            shape: polygon
`)
	doc, err := sceneformat.ParseWith(raw, sceneformat.ParseOptions{Components: reg})
	if err != nil {
		t.Fatalf("ParseWith: %v", err)
	}
	encoded, err := sceneformat.Encode(doc)
	if err != nil {
		t.Fatalf("Encode: %v", err)
	}
	if !bytes.Equal(raw, encoded) {
		t.Fatalf("nav_obstacle2d round-trip YAML mismatch:\n--- want ---\n%s\n--- got ---\n%s", raw, encoded)
	}

	// SceneSchema(nil) must validate valid nav_obstacle2d and reject invalid fields.
	schema, err := sceneformat.SceneSchema(nil)
	if err != nil {
		t.Fatalf("SceneSchema(nil): %v", err)
	}
	if err := schema.ValidateYAML(raw); err != nil {
		t.Fatalf("SceneSchema(nil) rejected valid nav_obstacle2d YAML: %v", err)
	}

	// Reject invalid shapes, non-positive dims, <3 polygon points, negative/NaN/Inf margin, invalid area/mode, unknown fields.
	badCases := []struct {
		name string
		body string
		want string
	}{
		{"missing shape", "width: 10\n            height: 10", "shape"},
		{"invalid shape", "shape: capsule\n            radius: 10", "shape"},
		{"box zero width", "shape: box\n            width: 0\n            height: 10", "width"},
		{"box negative height", "shape: box\n            width: 10\n            height: -4", "height"},
		{"circle zero radius", "shape: circle\n            radius: 0", "radius"},
		{"circle NaN radius", "shape: circle\n            radius: .nan", "radius"},
		{"polygon too few points", "shape: polygon\n            points: [[0, 0], [10, 0]]", "points"},
		{"negative margin", "shape: box\n            width: 10\n            height: 10\n            margin: -1", "margin"},
		{"Inf margin", "shape: box\n            width: 10\n            height: 10\n            margin: .inf", "margin"},
		{"invalid mode", "shape: box\n            width: 10\n            height: 10\n            mode: explode", "mode"},
		{"area above 255", "shape: box\n            width: 10\n            height: 10\n            area: 300", "area"},
		{"unknown field", "shape: box\n            width: 10\n            height: 10\n            extraKey: 1", "extraKey"},
	}
	for _, tc := range badCases {
		t.Run(tc.name, func(t *testing.T) {
			src := "version: 2\nlayers:\n  - name: w\n    objects:\n      - id: o\n        components:\n          nav_obstacle2d:\n            " + tc.body + "\n"
			if _, err := sceneformat.Parse([]byte(src)); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse(%s): err=%v, want mentioning %q", tc.name, err, tc.want)
			}
			if _, err := sceneformat.ParseWith([]byte(src), sceneformat.ParseOptions{Components: reg}); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ParseWith(%s): err=%v, want mentioning %q", tc.name, err, tc.want)
			}
		})
	}
}

func TestNavObstacle2DIncrementalTiledUpdatesAndRouting(t *testing.T) {
	// 512x512 arena with tileSize=64 => 8x8 = 64 tiles.
	// Dynamic obstacles sit in the middle of the arena and must only rebuild touched tiles (< 64)
	// without re-running navbake.Bake!
	raw := []byte(`version: 2
name: Dynamic Arena
virtualWidth: 512
virtualHeight: 512
layers:
  - name: world
    space: world
    objects:
      - id: arena
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [512, 0], [512, 512], [0, 512]]
            tileSize: 64
      - id: gate
        x: 256
        "y": 100
        components:
          nav_obstacle2d:
            shape: box
            width: 40
            height: 40
            margin: 2
            mode: carve
            avoidanceEnabled: true
            enabled: true
      - id: mud_patch
        x: 100
        "y": 360
        components:
          nav_obstacle2d:
            shape: circle
            radius: 20
            mode: mark
            area: 3
            flags: 1
            enabled: true
`)
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.TiledNavMesh2D == nil {
		t.Fatal("expected BuiltScene.TiledNavMesh2D to be built")
	}
	totalTiles := built.TiledNavMesh2D.TileCount()
	if totalTiles != 64 {
		t.Fatalf("TileCount() = %d, want 64 (8x8)", totalTiles)
	}
	origBake := built.NavBake2D
	origNav := built.NavMesh2D

	// ExtractBuiltNavObstacles2D exposes avoidanceEnabled and resolved obstacles.
	extracted, err := sceneformat.ExtractBuiltNavObstacles2D(built)
	if err != nil || len(extracted) != 2 {
		t.Fatalf("ExtractBuiltNavObstacles2D = (%d, %v), want 2", len(extracted), err)
	}
	if !extracted[0].AvoidanceEnabled {
		t.Fatal("expected gate AvoidanceEnabled == true")
	}

	// Gate at (256, 100) carves its center; mark-mode mud_patch at (100, 360) marks NavAreaMud.
	if built.TiledNavMesh2D.Contains(core.Point{X: 256, Y: 100}) {
		t.Fatal("expected carved gate center (256, 100) to be unwalkable")
	}
	if ref, ok := built.TiledNavMesh2D.FindPolygon(core.Point{X: 100, Y: 360}); !ok || built.TiledNavMesh2D.PolygonArea(ref) != pathfind.NavAreaMud {
		t.Fatalf("expected mud_patch center to be marked NavAreaMud, got (ok=%v, area=%d)", ok, built.TiledNavMesh2D.PolygonArea(ref))
	}

	// Count tile rebuild events from this point on.
	rebuilt := make(map[pathfind.NavTileCoord]int)
	listenerID := built.TiledNavMesh2D.AddTileListener(func(ev pathfind.NavTileChange) {
		rebuilt[ev.Coord]++
	})
	defer built.TiledNavMesh2D.RemoveTileListener(listenerID)
	resetRebuilt := func() {
		clear(rebuilt)
	}
	assertIncremental := func(t *testing.T, op string) {
		t.Helper()
		if len(rebuilt) == 0 {
			t.Fatalf("%s rebuilt 0 tiles, want > 0 touched tiles", op)
		}
		if len(rebuilt) >= totalTiles/2 {
			t.Fatalf("%s rebuilt %d/%d tiles, expected only touched tiles", op, len(rebuilt), totalTiles)
		}
		if built.NavBake2D != origBake || built.NavMesh2D != origNav {
			t.Fatalf("%s unexpectedly ran a full navbake.Bake (NavBake2D/NavMesh2D replaced)", op)
		}
	}

	gateBO := built.Object("gate")
	if gateBO == nil {
		t.Fatal("missing gate object")
	}

	// 1. Move gate to (256, 256) and call Sync(): only touched tiles rebuild; old center walkable, new center carved!
	resetRebuilt()
	gateBO.Doc.Y = 256
	gateBO.Sync()
	assertIncremental(t, "move gate")
	if !built.TiledNavMesh2D.Contains(core.Point{X: 256, Y: 100}) {
		t.Fatal("old gate center (256, 100) should be walkable after moving gate")
	}
	if built.TiledNavMesh2D.Contains(core.Point{X: 256, Y: 256}) {
		t.Fatal("new gate center (256, 256) should be carved after moving gate")
	}
	// Path straight across (256, 256) must detour!
	detour, ok := built.TiledNavMesh2D.FindPath(core.Point{X: 160, Y: 256}, core.Point{X: 352, Y: 256})
	if !ok || len(detour) < 3 {
		t.Fatalf("expected detour around moved gate, got (%v, %v)", detour, ok)
	}

	// 2. No-op Sync() (nothing moved): 0 tiles rebuilt!
	resetRebuilt()
	gateBO.Sync()
	if len(rebuilt) != 0 {
		t.Fatalf("no-op Sync() rebuilt %d tiles, want 0", len(rebuilt))
	}

	// 3. Rotate gate by 45 degrees and scale non-uniformly (ScaleX=2.5, ScaleY=1):
	// half-width grows from 20 to 50, so point (295, 256) becomes carved when unrotated and
	// rotated diagonal extends to (256 + 35, 256 + 35) = (291, 291).
	resetRebuilt()
	sx25 := float32(2.5)
	gateBO.Doc.ScaleX = &sx25
	gateBO.Doc.Rotation = float32(math.Pi / 4)
	gateBO.Sync()
	assertIncremental(t, "rotate+scale gate")
	if built.TiledNavMesh2D.Contains(core.Point{X: 285, Y: 285}) {
		t.Fatal("expected rotated+scaled gate to carve (285, 285)")
	}

	// 4. Toggle enabled = false -> only touched tiles rebuild, center becomes walkable and path becomes straight 2-point!
	resetRebuilt()
	gateBO.Doc.Components[sceneformat.NavObstacle2DComponentName].(map[string]any)["enabled"] = false
	gateBO.Sync()
	assertIncremental(t, "disable gate")
	if !built.TiledNavMesh2D.Contains(core.Point{X: 256, Y: 256}) {
		t.Fatal("disabling gate should restore walkability at (256, 256)")
	}
	straight, ok := built.TiledNavMesh2D.FindPath(core.Point{X: 160, Y: 256}, core.Point{X: 352, Y: 256})
	if !ok || len(straight) != 2 {
		t.Fatalf("expected straight 2-point path with gate disabled, got (%v, %v)", straight, ok)
	}

	// 5. Re-enable gate via BuiltScene.SyncNavObstacles2D()!
	resetRebuilt()
	gateBO.Doc.Components[sceneformat.NavObstacle2DComponentName].(map[string]any)["enabled"] = true
	if err := built.SyncNavObstacles2D(); err != nil {
		t.Fatalf("SyncNavObstacles2D: %v", err)
	}
	assertIncremental(t, "re-enable gate via SyncNavObstacles2D")
	if built.TiledNavMesh2D.Contains(core.Point{X: 256, Y: 256}) {
		t.Fatal("re-enabling gate should carve (256, 256) again")
	}

	// 6. Instantiate a prefab containing a concave polygon nav_obstacle2d at (400, 100):
	// updates ONLY touched tiles without running navbake.Bake!
	barricadeDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: wall
        components:
          nav_obstacle2d:
            shape: polygon
            points: [[-20, -20], [20, -20], [20, -5], [-5, -5], [-5, 20], [-20, 20]]
            mode: carve
`))
	if err != nil {
		t.Fatalf("Parse barricade prefab: %v", err)
	}
	resetRebuilt()
	inst, err := built.Instantiate(barricadeDoc, nil, sceneformat.InstanceOptions{
		Layer:  "world",
		X:      400,
		Y:      100,
		Prefix: "bar1",
	})
	if err != nil {
		t.Fatalf("Instantiate barricade: %v", err)
	}
	assertIncremental(t, "instantiate barricade prefab")
	if built.TiledNavMesh2D.Contains(core.Point{X: 388, Y: 88}) {
		t.Fatal("expected instanced L-shaped barricade to carve (388, 88)")
	}
	// Concave notch interior (410, 110) must remain walkable!
	if !built.TiledNavMesh2D.Contains(core.Point{X: 410, Y: 110}) {
		t.Fatal("expected concave notch (410, 110) outside L-shaped barricade to stay walkable")
	}

	// 7. Free the instanced prefab: removes the obstacle incrementally, rebuilding ONLY touched tiles!
	resetRebuilt()
	if !built.Free(inst.Root.ID) {
		t.Fatalf("Free(%q) returned false", inst.Root.ID)
	}
	assertIncremental(t, "free barricade prefab")
	if !built.TiledNavMesh2D.Contains(core.Point{X: 388, Y: 88}) {
		t.Fatal("expected freeing barricade to restore walkability at (388, 88)")
	}
	if _, active := built.NavObstacleID2D("bar1/wall"); active {
		t.Fatal("expected freed obstacle ID to be untracked")
	}

	// 8. Verify non-uniformly scaled circle obstacle carves ellipse cleanly.
	mudBO := built.Object("mud_patch")
	resetRebuilt()
	sx2 := float32(2.0)
	syHalf := float32(0.5)
	mudBO.Doc.ScaleX = &sx2
	mudBO.Doc.ScaleY = &syHalf
	mudBO.Sync()
	assertIncremental(t, "non-uniform scale circle")
	if ref, ok := built.TiledNavMesh2D.FindPolygon(core.Point{X: 132, Y: 360}); !ok || built.TiledNavMesh2D.PolygonArea(ref) != pathfind.NavAreaMud {
		t.Fatalf("expected horizontally stretched circle to mark (132, 360) as NavAreaMud, got (ok=%v, area=%d)", ok, built.TiledNavMesh2D.PolygonArea(ref))
	}
}

func TestNavObstacle2DLazyTiledBuildOnInstantiate(t *testing.T) {
	// Scene has navregion2d WITHOUT tileSize and WITHOUT initial nav_obstacle2d -> TiledNavMesh2D starts nil.
	raw := []byte(`version: 2
name: Lazy Tiled
layers:
  - name: world
    space: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            points: [[0, 0], [256, 0], [256, 256], [0, 256]]
`)
	doc, err := sceneformat.Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	built, err := sceneformat.Build(doc, nil)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	if built.NavMesh2D == nil || built.TiledNavMesh2D != nil {
		t.Fatalf("expected NavMesh2D != nil and TiledNavMesh2D == nil initially, got nav=%v tiled=%v", built.NavMesh2D, built.TiledNavMesh2D)
	}
	origBake := built.NavBake2D

	// Instancing a prefab with nav_obstacle2d lazily initializes TiledNavMesh2D from existing NavBake2D
	// without re-running navbake.Bake, and carves the obstacle!
	crateDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: crate
        components:
          nav_obstacle2d:
            shape: box
            width: 32
            height: 32
`))
	if err != nil {
		t.Fatalf("Parse crate prefab: %v", err)
	}
	if _, err := built.Instantiate(crateDoc, nil, sceneformat.InstanceOptions{
		Layer:  "world",
		X:      128,
		Y:      128,
		Prefix: "c1",
	}); err != nil {
		t.Fatalf("Instantiate crate: %v", err)
	}
	if built.NavBake2D != origBake {
		t.Fatal("expected lazy TiledNavMesh2D init to reuse existing NavBake2D without rebaking")
	}
	if built.TiledNavMesh2D == nil {
		t.Fatal("expected TiledNavMesh2D to be initialized after instancing nav_obstacle2d")
	}
	if built.TiledNavMesh2D.Contains(core.Point{X: 128, Y: 128}) {
		t.Fatal("expected instanced crate to carve (128, 128)")
	}
}

func TestNavObstacle2DReviewRegressions(t *testing.T) {
	t.Run("published scene schema includes nav_obstacle2d and nav_link", func(t *testing.T) {
		schemaPath := filepath.Join("..", "..", "docs", "public", "schemas", "scene.v2.json")
		rawSchema, err := os.ReadFile(schemaPath)
		if err != nil {
			t.Fatalf("read %s: %v", schemaPath, err)
		}
		var doc struct {
			Definitions map[string]map[string]any `json:"definitions"`
		}
		if err := json.Unmarshal(rawSchema, &doc); err != nil {
			t.Fatalf("json.Unmarshal: %v", err)
		}
		if doc.Definitions["NavObstacle2DComponent"] == nil {
			t.Fatal("scene.v2.json missing NavObstacle2DComponent definition")
		}
		if doc.Definitions["NavLinkComponent"] == nil {
			t.Fatal("scene.v2.json missing NavLinkComponent definition")
		}
		obj := doc.Definitions["ObjectDoc"]
		props, _ := obj["properties"].(map[string]any)
		comps, _ := props["components"].(map[string]any)
		compProps, _ := comps["properties"].(map[string]any)
		if compProps[sceneformat.NavObstacle2DComponentName] == nil {
			t.Fatal("ObjectDoc.components missing nav_obstacle2d property")
		}
		if compProps[sceneformat.NavLinkComponentName] == nil {
			t.Fatal("ObjectDoc.components missing nav_link property")
		}
	})

	t.Run("mirrored parent and CW polygon normalize obstacle winding", func(t *testing.T) {
		// CW polygon under mirrored ScaleX=-1 parent.
		negOne := float32(-1)
		doc := &sceneformat.SceneDoc{
			Version: 2,
			Layers: []sceneformat.LayerDoc{{
				Name:  "world",
				Space: sceneformat.SpaceWorld,
				Objects: []sceneformat.ObjectDoc{
					{
						ID: "floor",
						Components: map[string]any{
							sceneformat.NavRegion2DComponentName: map[string]any{
								"version":  1,
								"tileSize": 64.0,
								"points":   [][2]float64{{0, 0}, {256, 0}, {256, 256}, {0, 256}},
							},
						},
					},
					{
						ID:     "mirror_parent",
						X:      128,
						Y:      128,
						ScaleX: &negOne,
						Children: []sceneformat.ObjectDoc{{
							ID: "cw_poly",
							Components: map[string]any{
								sceneformat.NavObstacle2DComponentName: map[string]any{
									"shape":  "polygon",
									"points": [][2]float64{{-20, -20}, {-20, 20}, {20, 20}, {20, -20}},
									"mode":   "carve",
								},
							},
						}},
					},
				},
			}},
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		obsBO := built.Object("cw_poly")
		dbg, ok, err := sceneformat.ExtractNavObstacle2D(obsBO.Doc, &obsBO.World)
		if err != nil || !ok || !dbg.ValidObstacle {
			t.Fatalf("ExtractNavObstacle2D = (%+v, %v, %v)", dbg, ok, err)
		}
		// Signed area of dbg.Obstacle.Vertices must be strictly positive (CCW normalized).
		var area2 float64
		vs := dbg.Obstacle.Vertices
		for i := range vs {
			a, b := vs[i], vs[(i+1)%len(vs)]
			area2 += float64(a.X)*float64(b.Y) - float64(b.X)*float64(a.Y)
		}
		if !(area2 > 0) {
			t.Fatalf("expected normalized positive CCW signed area, got %v (verts=%v)", area2, vs)
		}
		if built.TiledNavMesh2D.Contains(core.Point{X: 128, Y: 128}) {
			t.Fatal("expected mirrored CW polygon obstacle to carve (128, 128)")
		}
	})

	t.Run("degenerate polygon and offsetY overflow report FieldError paths", func(t *testing.T) {
		degen := []byte(`version: 2
layers:
  - name: world
    objects:
      - id: bad_poly
        components:
          nav_obstacle2d:
            shape: polygon
            points: [[0, 0], [10, 0], [20, 0]]
`)
		_, err := sceneformat.Parse(degen)
		if err == nil {
			t.Fatal("expected Parse to reject zero-area collinear polygon obstacle")
		}
		var fe *sceneformat.FieldError
		if !errors.As(err, &fe) || len(fe.Path) == 0 {
			t.Fatalf("expected *FieldError with YAML path, got %T: %v", err, err)
		}

		// offsetY overflow reports Field == "offsetY".
		ovObj := &sceneformat.ObjectDoc{
			ID: "ov_y",
			Components: map[string]any{
				sceneformat.NavObstacle2DComponentName: map[string]any{
					"shape":   "box",
					"width":   10.0,
					"height":  10.0,
					"offsetY": 1e40,
				},
			},
		}
		_, _, err = sceneformat.ExtractNavObstacle2D(ovObj, &math2d.Affine{A: 1, D: 1})
		if err == nil || !strings.Contains(err.Error(), "offsetY") {
			t.Fatalf("expected offsetY error, got %v", err)
		}
	})

	t.Run("tiny tileSize and conflicting walkable tileSize rejected cleanly", func(t *testing.T) {
		tinyDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    space: world
    objects:
      - id: huge_tiny_tiles
        components:
          navregion2d:
            version: 1
            tileSize: 0.01
            points: [[0, 0], [512, 0], [512, 512], [0, 512]]
`))
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		if _, err := sceneformat.Build(tinyDoc, nil); err == nil || !strings.Contains(err.Error(), "too many tiles") {
			t.Fatalf("expected Build to reject tiny tileSize spanning too many tiles, got %v", err)
		}

		conflictDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    space: world
    objects:
      - id: r1
        components:
          navregion2d:
            version: 1
            tileSize: 32
            points: [[0, 0], [100, 0], [100, 100], [0, 100]]
      - id: r2
        components:
          navregion2d:
            version: 1
            tileSize: 64
            points: [[100, 0], [200, 0], [200, 100], [100, 100]]
`))
		if err != nil {
			t.Fatalf("Parse(conflict): %v", err)
		}
		if _, err := sceneformat.Build(conflictDoc, nil); err == nil || !strings.Contains(err.Error(), "conflicts") {
			t.Fatalf("expected Build to reject conflicting walkable tileSize, got %v", err)
		}
	})

	t.Run("InstancePool Spawn and Free register and remove nav_obstacle2d", func(t *testing.T) {
		arenaDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    space: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            tileSize: 64
            points: [[0, 0], [512, 0], [512, 512], [0, 512]]
`))
		if err != nil {
			t.Fatalf("Parse arena: %v", err)
		}
		built, err := sceneformat.Build(arenaDoc, nil)
		if err != nil {
			t.Fatalf("Build arena: %v", err)
		}
		origBake := built.NavBake2D

		crateDoc, err := sceneformat.Parse([]byte(`version: 2
layers:
  - name: world
    objects:
      - id: crate
        components:
          nav_obstacle2d:
            shape: box
            width: 32
            height: 32
`))
		if err != nil {
			t.Fatalf("Parse crate: %v", err)
		}
		pool, err := built.NewInstancePool(crateDoc, nil, sceneformat.InstanceOptions{Layer: "world", Prefix: "crate"})
		if err != nil {
			t.Fatalf("NewInstancePool: %v", err)
		}
		rebuilt := make(map[pathfind.NavTileCoord]int)
		lid := built.TiledNavMesh2D.AddTileListener(func(ev pathfind.NavTileChange) {
			rebuilt[ev.Coord]++
		})
		defer built.TiledNavMesh2D.RemoveTileListener(lid)

		inst, err := pool.Spawn(200, 200)
		if err != nil {
			t.Fatalf("pool.Spawn: %v", err)
		}
		if len(rebuilt) == 0 || len(rebuilt) >= built.TiledNavMesh2D.TileCount()/2 {
			t.Fatalf("pool.Spawn rebuilt %d/%d tiles, want only touched tiles", len(rebuilt), built.TiledNavMesh2D.TileCount())
		}
		if built.NavBake2D != origBake {
			t.Fatal("pool.Spawn unexpectedly ran navbake.Bake")
		}
		if built.TiledNavMesh2D.Contains(core.Point{X: 200, Y: 200}) {
			t.Fatal("expected pooled crate to carve (200, 200)")
		}

		clear(rebuilt)
		pool.Free(inst)
		if len(rebuilt) == 0 || len(rebuilt) >= built.TiledNavMesh2D.TileCount()/2 {
			t.Fatalf("pool.Free rebuilt %d/%d tiles, want only touched tiles", len(rebuilt), built.TiledNavMesh2D.TileCount())
		}
		if !built.TiledNavMesh2D.Contains(core.Point{X: 200, Y: 200}) {
			t.Fatal("expected pool.Free to restore walkability at (200, 200)")
		}
	})

	t.Run("DataLayer toggle updates nav_obstacle2d incrementally", func(t *testing.T) {
		dlDoc, err := sceneformat.Parse([]byte(`version: 4
name: DataLayer Obs
dataLayers:
  - name: siege
    state: active
layers:
  - name: world
    space: world
    objects:
      - id: floor
        components:
          navregion2d:
            version: 1
            tileSize: 64
            points: [[0, 0], [256, 0], [256, 256], [0, 256]]
      - id: siege_gate
        x: 128
        "y": 128
        dataLayers: [siege]
        components:
          nav_obstacle2d:
            shape: box
            width: 40
            height: 40
`))
		if err != nil {
			t.Fatalf("Parse datalayer scene: %v", err)
		}
		built, err := sceneformat.Build(dlDoc, nil)
		if err != nil {
			t.Fatalf("Build datalayer scene: %v", err)
		}
		if built.TiledNavMesh2D.Contains(core.Point{X: 128, Y: 128}) {
			t.Fatal("active data layer obstacle should carve (128, 128)")
		}
		if err := built.SetDataLayer("siege", sceneformat.DataLayerLoaded); err != nil {
			t.Fatalf("SetDataLayer(loaded): %v", err)
		}
		if !built.TiledNavMesh2D.Contains(core.Point{X: 128, Y: 128}) {
			t.Fatal("deactivated data layer obstacle should restore walkability at (128, 128)")
		}
		if err := built.SetDataLayer("siege", sceneformat.DataLayerActive); err != nil {
			t.Fatalf("SetDataLayer(active): %v", err)
		}
		if built.TiledNavMesh2D.Contains(core.Point{X: 128, Y: 128}) {
			t.Fatal("reactivated data layer obstacle should carve (128, 128) again")
		}
	})

	t.Run("mark mode nav_obstacle2d combined with NavFilter SetAreaEnterCost", func(t *testing.T) {
		raw := []byte(`version: 2
layers:
  - name: world
    space: world
    objects:
      - id: arena
        components:
          navregion2d:
            version: 1
            tileSize: 64
            points: [[0, 0], [320, 0], [320, 200], [0, 200]]
      - id: fire_zone
        x: 160
        "y": 60
        components:
          nav_obstacle2d:
            shape: box
            width: 80
            height: 80
            mode: mark
            area: 6
            flags: 1
`)
		doc, err := sceneformat.Parse(raw)
		if err != nil {
			t.Fatalf("Parse: %v", err)
		}
		built, err := sceneformat.Build(doc, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		start, goal := core.Point{X: 40, Y: 60}, core.Point{X: 280, Y: 60}
		// With EnterCost == 0: straight 2-point path straight through fire_zone.
		fZero := pathfind.DefaultNavFilter()
		pStraight, ok := built.TiledNavMesh2D.FindPathWithFilter(start, goal, fZero)
		if !ok || len(pStraight) != 2 {
			t.Fatalf("expected straight path with EnterCost==0, got (%v, %v)", pStraight, ok)
		}
		// With high EnterCost on NavAreaHazard (6): path detours around fire_zone!
		fHigh := pathfind.DefaultNavFilter()
		fHigh.SetAreaEnterCost(pathfind.NavAreaHazard, 200)
		pDetour, ok := built.TiledNavMesh2D.FindPathWithFilter(start, goal, fHigh)
		if !ok || len(pDetour) < 3 {
			t.Fatalf("expected detour path around mark-mode fire_zone with EnterCost=200, got (%v, %v)", pDetour, ok)
		}
		for i := 0; i+1 < len(pDetour); i++ {
			mid := core.Point{X: (pDetour[i].X + pDetour[i+1].X) * 0.5, Y: (pDetour[i].Y + pDetour[i+1].Y) * 0.5}
			if ref, found := built.TiledNavMesh2D.FindPolygon(mid); found && built.TiledNavMesh2D.PolygonArea(ref) == pathfind.NavAreaHazard {
				t.Fatalf("detour crossed marked NavAreaHazard at %v (path=%v)", mid, pDetour)
			}
		}
	})
}
