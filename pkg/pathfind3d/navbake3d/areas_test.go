package navbake3d_test

import (
	"bytes"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d"
	"github.com/nsgo-dev/nsgo-game/pkg/pathfind3d/navbake3d"
)

func TestPolygonAreaAndFlagsLoad(t *testing.T) {
	ramp := string(readRamp(t))
	data := strings.Replace(ramp, "      - vertices: [3, 2, 4, 5]\n", "      - vertices: [3, 2, 4, 5]\n        area: 3\n        flags: 2\n", 1)
	f, err := navbake3d.Parse([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	if p := f.Meshes[0].Polygons[1]; p.Area != 3 || p.Flags != uint32(pathfind3d.NavFlagSwim) {
		t.Fatalf("polygon 1 area %d flags %d, want 3 and %d", p.Area, p.Flags, pathfind3d.NavFlagSwim)
	}
	out, err := navbake3d.Encode(f)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != data {
		t.Fatalf("area and flags do not round-trip:\n%s", out)
	}

	nm := f.Meshes[0].NavMesh()
	if a, fl := nm.PolygonArea(0), nm.PolygonFlags(0); a != pathfind3d.NavAreaDefault || fl != pathfind3d.NavFlagWalk {
		t.Fatalf("polygon without area or flags loads as area %d flags %d", a, fl)
	}
	if a, fl := nm.PolygonArea(1), nm.PolygonFlags(1); a != 3 || fl != pathfind3d.NavFlagSwim {
		t.Fatalf("NavMesh polygon 1 area %d flags %d, want 3 and %d", a, fl, pathfind3d.NavFlagSwim)
	}

	tm := f.Meshes[0].TiledNavMesh(4)
	ref, ok := tm.FindPolygon(math3d.Vec3{X: 6, Y: 1, Z: 2})
	if !ok {
		t.Fatal("tiled mesh has no polygon on the flat half")
	}
	if a, fl := tm.PolygonArea(ref), tm.PolygonFlags(ref); a != 3 || fl != pathfind3d.NavFlagSwim {
		t.Fatalf("TiledNavMesh polygon area %d flags %d, want 3 and %d", a, fl, pathfind3d.NavFlagSwim)
	}

	plain, err := navbake3d.Parse([]byte(ramp))
	if err != nil {
		t.Fatal(err)
	}
	if again, _ := navbake3d.Encode(plain); !bytes.Equal(again, []byte(ramp)) {
		t.Fatalf("a file without areas changes on a round trip:\n%s", again)
	}
	if nm := plain.Meshes[0].NavMesh(); nm.PolygonArea(1) != pathfind3d.NavAreaDefault {
		t.Fatalf("a polygon without area loads in area %d", nm.PolygonArea(1))
	}
}

// roadLoopMesh is a navigation mesh with a straight grass shortcut between a start pad and a goal pad and a road loop round it more than twice as long.
func roadLoopMesh(areas string) string {
	type rect struct {
		x0, z0, x1, z1 float32
		area           int
	}
	rects := []rect{
		{0, 0, 4, 4, 0},     // start pad
		{4, 0, 26, 4, 2},    // grass shortcut
		{26, 0, 30, 4, 0},   // goal pad
		{0, 4, 4, 16, 1},    // road up from the start
		{0, 16, 4, 20, 1},   // road corner
		{4, 16, 26, 20, 1},  // road across
		{26, 16, 30, 20, 1}, // road corner
		{26, 4, 30, 16, 1},  // road down to the goal
	}
	var verts []navbake3d.Point
	index := map[navbake3d.Point]int{}
	vertex := func(x, z float32) int {
		p := navbake3d.Point{x, 0, z}
		if i, ok := index[p]; ok {
			return i
		}
		index[p] = len(verts)
		verts = append(verts, p)
		return len(verts) - 1
	}
	var polys strings.Builder
	for _, r := range rects {
		a, b, c, d := vertex(r.x0, r.z0), vertex(r.x0, r.z1), vertex(r.x1, r.z1), vertex(r.x1, r.z0)
		fmt.Fprintf(&polys, "      - vertices: [%d, %d, %d, %d]\n", a, b, c, d)
		if r.area != 0 {
			fmt.Fprintf(&polys, "        area: %d\n", r.area)
		}
		polys.WriteString("        triangles:\n          - [0, 1, 2]\n          - [0, 2, 3]\n")
	}
	var sb strings.Builder
	sb.WriteString("version: 1\nsettings:\n  cellSize: 0.3\n  cellHeight: 0.2\n  minRegionArea: 1\n  maxEdgeLength: 12\n  maxSimplificationError: 0.4\n  maxVertsPerPoly: 6\n  detailSampleDistance: 1.8\n  detailSampleMaxError: 0.2\n  layerMask: 4294967295\n")
	sb.WriteString(areas)
	sb.WriteString("meshes:\n  - agent:\n      name: walker\n      radius: 0\n      height: 2\n      maxSlope: 45\n      maxClimb: 0\n    vertices:\n")
	for _, v := range verts {
		fmt.Fprintf(&sb, "      - [%g, %g, %g]\n", v[0], v[1], v[2])
	}
	sb.WriteString("    polygons:\n")
	sb.WriteString(polys.String())
	return sb.String()
}

const roadAreas = "areas:\n  - id: 1\n    name: road\n    cost: 0.25\n  - id: 2\n    name: grass\n"

// walk drives an agent the set creates from start to goal and returns the farthest Z it reached.
func walk(t *testing.T, set *pathfind3d.NavMeshSet, start, goal math3d.Vec3) float32 {
	t.Helper()
	agent, ok := set.NewAgent(pathfind3d.AgentType{Name: "walker"}, start, pathfind3d.NavAgentConfig{MaxSpeed: 8})
	if !ok {
		t.Fatal("the set has no walker mesh")
	}
	agent.SetTarget(goal)
	var maxZ float32
	for range 2000 {
		agent.Step(time.Second / 30)
		maxZ = max(maxZ, agent.Pos().Z)
		if agent.State() == pathfind3d.NavAgentArrived {
			return maxZ
		}
	}
	t.Fatalf("the agent did not arrive: state %v at %v", agent.State(), agent.Pos())
	return 0
}

func TestAreaCostsMakeAgentsPreferRoads(t *testing.T) {
	start := math3d.Vec3{X: 2, Y: 0, Z: 2}
	goal := math3d.Vec3{X: 28, Y: 0, Z: 2}

	withRoads, err := navbake3d.Parse([]byte(roadLoopMesh(roadAreas)))
	if err != nil {
		t.Fatal(err)
	}
	if got := len(withRoads.Areas); got != 2 || withRoads.Areas[0].Name != "road" || withRoads.Areas[0].Cost != 0.25 {
		t.Fatalf("areas = %+v", withRoads.Areas)
	}
	out, err := navbake3d.Encode(withRoads)
	if err != nil {
		t.Fatal(err)
	}
	if string(out) != roadLoopMesh(roadAreas) {
		t.Fatalf("areas do not round-trip:\n%s", out)
	}

	set := withRoads.NavMeshSet()
	path, ok := set.FindPath(pathfind3d.AgentType{Name: "walker"}, start, goal)
	if !ok || !(maxPathZ(path) >= 16) {
		t.Fatalf("FindPath with a road at cost 0.25 = %v, %v; want the road loop", path, ok)
	}
	if z := walk(t, set, start, goal); !(z >= 16) {
		t.Fatalf("an agent with a road at cost 0.25 reached z %v, want the road loop at z >= 16", z)
	}
	if z := walk(t, withRoads.TiledNavMeshSet(8), start, goal); !(z >= 16) {
		t.Fatalf("a tiled-mesh agent with a road at cost 0.25 reached z %v, want the road loop", z)
	}

	// The same mesh without the areas table takes the shorter grass shortcut.
	plain, err := navbake3d.Parse([]byte(roadLoopMesh("")))
	if err != nil {
		t.Fatal(err)
	}
	if z := walk(t, plain.NavMeshSet(), start, goal); !(z <= 4) {
		t.Fatalf("an agent without area costs reached z %v, want the grass shortcut", z)
	}

	// An excluded area is never entered, whatever the detour.
	noGrass, err := navbake3d.Parse([]byte(roadLoopMesh("areas:\n  - id: 2\n    name: grass\n    excluded: true\n")))
	if err != nil {
		t.Fatal(err)
	}
	if z := walk(t, noGrass.NavMeshSet(), start, goal); !(z >= 16) {
		t.Fatalf("an agent with grass excluded reached z %v, want the road loop", z)
	}

	// A caller's own filter still wins over the file's.
	own := pathfind3d.DefaultNavFilter()
	agent, ok := set.NewAgent(pathfind3d.AgentType{Name: "walker"}, start, pathfind3d.NavAgentConfig{MaxSpeed: 8, Filter: &own})
	if !ok {
		t.Fatal("NewAgent failed")
	}
	agent.SetTarget(goal)
	if p := agent.Path(); len(p) == 0 || !(maxPathZ(p) <= 4) {
		t.Fatalf("an agent with its own default filter planned %v, want the grass shortcut", p)
	}
}

func maxPathZ(path []math3d.Vec3) float32 {
	var z float32
	for _, p := range path {
		z = max(z, p.Z)
	}
	return z
}

func TestNavFilterFromAreas(t *testing.T) {
	f := &navbake3d.File{Areas: []navbake3d.Area{
		{ID: 1, Name: "road", Cost: 0.25},
		{ID: 4, Name: "water", Cost: 4},
		{ID: 6, Name: "hazard", Excluded: true},
		{ID: 7, Name: "walk"},
	}}
	filter := f.NavFilter()
	for _, c := range []struct {
		area pathfind3d.NavArea
		cost float64
	}{{1, 0.25}, {4, 4}, {7, 1}, {9, 1}} {
		if got := filter.AreaCost(c.area); got != c.cost {
			t.Fatalf("AreaCost(%d) = %v, want %v", c.area, got, c.cost)
		}
	}
	if filter.Allows(6, pathfind3d.NavFlagWalk) {
		t.Fatal("the excluded hazard area is allowed")
	}
	if filter.Allows(1, pathfind3d.NavFlagDisabled) {
		t.Fatal("the filter allows disabled polygons, unlike DefaultNavFilter")
	}
	var nilFile *navbake3d.File
	if got := nilFile.NavFilter(); got.IncludeFlags != pathfind3d.DefaultNavFilter().IncludeFlags || len(got.AreaCosts) != 0 {
		t.Fatalf("a nil file's filter = %+v", got)
	}
}

func TestZeroRadiusAndClimbValidate(t *testing.T) {
	ramp := string(readRamp(t))
	data := strings.Replace(strings.Replace(ramp, "radius: 0.6", "radius: 0", 1), "maxClimb: 0.9", "maxClimb: 0", 1)
	f, err := navbake3d.Parse([]byte(data))
	if err != nil {
		t.Fatalf("a mesh baked without erosion or step-up: %v", err)
	}
	if a := f.Meshes[0].Agent; a.Radius != 0 || a.MaxClimb != 0 {
		t.Fatalf("agent = %+v", a)
	}
	if out, err := navbake3d.Encode(f); err != nil || string(out) != data {
		t.Fatalf("Encode = %v\n%s", err, out)
	}
	// The set matches the climb-less mesh for any agent by its dimensions, since every agent takes the steps it holds.
	set := f.NavMeshSet()
	if name, ok := set.Match(pathfind3d.AgentType{Height: 1.8, MaxSlope: 45, MaxClimb: 0.4}); !ok || name != "humanoid" {
		t.Fatalf("Match = %q, %v", name, ok)
	}
	if _, ok := set.FindPath(pathfind3d.AgentType{Name: "humanoid"}, math3d.Vec3{X: 0.5, Y: 0.1, Z: 2}, math3d.Vec3{X: 7.5, Y: 1, Z: 2}); !ok {
		t.Fatal("no path on a mesh with radius 0")
	}

	for _, c := range []struct{ name, from, to, field, want string }{
		{"negative radius", "radius: 0.6", "radius: -0.1", "meshes[0].agent.radius", "non-negative"},
		{"negative climb", "maxClimb: 0.9", "maxClimb: -1", "meshes[0].agent.maxClimb", "non-negative"},
		{"zero height", "height: 2", "height: 0", "meshes[0].agent.height", "positive"},
		{"zero slope", "maxSlope: 45", "maxSlope: 0", "meshes[0].agent.maxSlope", "positive"},
	} {
		_, err := navbake3d.Parse([]byte(strings.Replace(ramp, c.from, c.to, 1)))
		le, ok := loaderr.As(err)
		if !ok || le.Field != c.field || !strings.Contains(le.Problem, c.want) {
			t.Fatalf("%s: error %v, want field %s saying %q", c.name, err, c.field, c.want)
		}
	}
}

func TestParseRefusesInvalidAreas(t *testing.T) {
	ramp := string(readRamp(t))
	withAreas := func(areas string) string {
		return strings.Replace(ramp, "meshes:\n", "areas:\n"+areas+"meshes:\n", 1)
	}
	for _, c := range []struct{ name, data, field string }{
		{"duplicate id", withAreas("  - {id: 1, name: road}\n  - {id: 1, name: path}\n"), "areas[1].id"},
		{"duplicate name", withAreas("  - {id: 1, name: road}\n  - {id: 2, name: road}\n"), "areas[1].name"},
		{"empty name", withAreas("  - {id: 1, name: ''}\n"), "areas[0].name"},
		{"spaced name", withAreas("  - {id: 1, name: ' road'}\n"), "areas[0].name"},
		{"negative cost", withAreas("  - {id: 1, name: road, cost: -1}\n"), "areas[0].cost"},
		{"nan cost", withAreas("  - {id: 1, name: road, cost: .nan}\n"), "areas[0].cost"},
		{"id too large", withAreas("  - {id: 256, name: road}\n"), ""},
		{"unknown field", withAreas("  - {id: 1, name: road, speed: 2}\n"), ""},
		{"polygon area too large", strings.Replace(ramp, "      - vertices: [3, 2, 4, 5]\n", "      - vertices: [3, 2, 4, 5]\n        area: 300\n", 1), ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, err := navbake3d.Parse([]byte(c.data))
			if err == nil {
				t.Fatal("Parse accepted the file")
			}
			if c.field == "" {
				return
			}
			if le, ok := loaderr.As(err); !ok || le.Field != c.field {
				t.Fatalf("error %v, want field %s", err, c.field)
			}
		})
	}
}
