package sceneformat_test

import (
	"bytes"
	"math"
	"strings"
	"testing"
	"testing/fstest"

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
