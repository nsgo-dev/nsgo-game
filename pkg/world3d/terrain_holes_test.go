package world3d_test

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/world3d"
)

func TestHeightmapHolesHeightAtRaycastBuildMeshAndFoliage(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 2.0, 10.0)
	for r := range hm.Rows {
		for c := range hm.Cols {
			hm.Heights[r*hm.Cols+c] = 0.5 // world Y = 5.0
		}
	}
	// Raise a ridge at col >= 6 so angled rays passing through the hole hit it.
	for r := range hm.Rows {
		for c := 6; c < hm.Cols; c++ {
			hm.Heights[r*hm.Cols+c] = 0.9 // world Y = 9.0
		}
	}

	// Carve 2x2 hole at cells (3,3)-(4,4) -> world X,Z in [6, 10].
	for r := 3; r <= 4; r++ {
		for c := 3; c <= 4; c++ {
			hm.SetHole(c, r, true)
		}
	}
	if !hm.HasHoles() {
		t.Fatal("expected HasHoles() == true")
	}
	hm.SetHole(-1, 0, true)
	hm.SetHole(8, 0, true)
	if hm.IsHole(-1, 0) || hm.IsHole(8, 0) {
		t.Fatal("out-of-bounds IsHole returned true")
	}

	// HeightAt returns (0, false) inside holes, on NaN inputs, and exact height on solid neighbors.
	if _, ok := hm.HeightAt(7.5, 7.5); ok {
		t.Fatal("HeightAt inside carved hole returned ok=true, want false")
	}
	if _, ok := hm.HeightAt(float32(math.NaN()), 7.5); ok {
		t.Fatal("HeightAt(NaN, 7.5) returned ok=true, want false")
	}
	if _, ok := hm.HeightAt(7.5, float32(math.NaN())); ok {
		t.Fatal("HeightAt(7.5, NaN) returned ok=true, want false")
	}
	if y, ok := hm.HeightAt(5.0, 7.5); !ok || !math3d.ApproxEqual(y, 5.0, 1e-4) {
		t.Fatalf("HeightAt on solid neighbor = (%v, %v), want (5.0, true)", y, ok)
	}
	if n := hm.NormalAt(7.5, 7.5); !math3d.ApproxEqual(n.Y, 1.0, 1e-5) {
		t.Fatalf("NormalAt inside hole = %v, want Vec3Up", n)
	}

	// Vertical ray through hole misses; angled ray passes through hole and hits raised ridge.
	if hit, ok := hm.Raycast(math3d.Ray{
		Origin: math3d.Vec3{X: 7.5, Y: 20, Z: 7.5},
		Dir:    math3d.Vec3{Y: -1},
	}, 40); ok {
		t.Fatalf("vertical ray through hole hit unexpectedly: %+v", hit)
	}
	hit, ok := hm.Raycast(math3d.Ray{
		Origin: math3d.Vec3{X: 7.0, Y: 7.0, Z: 7.5},
		Dir:    math3d.Vec3{X: 6.0, Y: -1.0, Z: 0.0},
	}, 30)
	if !ok || hit.Col < 5 {
		t.Fatalf("angled ray through hole = (%+v, %v), want hit on ridge col >= 5", hit, ok)
	}

	// BuildMesh omits the 4 carved hole cells and emits only referenced vertices.
	mesh := hm.BuildMesh(0, 0, 0, 0)
	wantTris := (8*8 - 4) * 2
	if len(mesh.Indices)/3 != wantTris {
		t.Fatalf("BuildMesh triangles = %d, want %d", len(mesh.Indices)/3, wantTris)
	}
	used := make([]bool, len(mesh.Positions))
	for _, idx := range mesh.Indices {
		used[idx] = true
	}
	for i, u := range used {
		if !u {
			t.Fatalf("BuildMesh emitted unreferenced vertex %d", i)
		}
	}

	// Foliage Scatter must not place instances inside carved hole cells.
	field := world3d.Scatter(hm, world3d.FoliageLayer{
		Name:            "grass",
		Density:         4.0,
		BaseMaxDistance: 200.0,
		Seed:            7,
	}, hm.Bounds())
	if field.TotalCount() == 0 {
		t.Fatal("expected scattered foliage instances on solid terrain")
	}
	frustum := math3d.FrustumFromMat4(math3d.Ortho(-100, 100, -100, 100, -100, 100))
	vis := field.CollectVisible(math3d.Vec3{X: 8, Y: 5, Z: 8}, frustum, world3d.DefaultQualityProfile(world3d.QualityHigh), nil)
	if len(vis) == 0 {
		t.Fatal("expected visible foliage instances")
	}
	for _, inst := range vis {
		x, z := inst.Transform[12], inst.Transform[14]
		if !(x < 6.0) && !(x >= 10.0) && !(z < 6.0) && !(z >= 10.0) {
			t.Fatalf("foliage instance scattered inside carved hole at (%v, %v)", x, z)
		}
	}

	// All-hole chunk returns empty mesh.
	allHoles := make([]bool, 64)
	for i := range allHoles {
		allHoles[i] = true
	}
	hm.SetHoleMask(allHoles)
	empty := hm.BuildMesh(0, 0, 4, 4)
	if len(empty.Positions) != 0 || len(empty.Indices) != 0 {
		t.Fatalf("all-hole BuildMesh returned verts=%d indices=%d, want 0", len(empty.Positions), len(empty.Indices))
	}
	if len(hm.HoleMask()) != 64 {
		t.Fatalf("HoleMask length = %d, want 64", len(hm.HoleMask()))
	}
	hm.ClearHoles()
	if hm.HasHoles() {
		t.Fatal("expected HasHoles() == false after ClearHoles")
	}
}

func TestHeightmapAndColliderDiagonalParitySteepSaddle(t *testing.T) {
	// Steep alternating checkerboard saddle: every quad cell has h00=h11=0, h10=h01=1
	// (or vice versa), maximizing the difference between anti-diagonal and main-diagonal splits.
	const (
		cols        = 9
		rows        = 9
		cellSize    = float32(1.5)
		heightScale = float32(12.0)
	)
	hm := world3d.NewHeightmap(cols, rows, cellSize, heightScale)
	hm.Origin = math3d.Vec3{X: -4.25, Y: 1.75, Z: -3.5}
	for r := range rows {
		for c := range cols {
			if (c+r)%2 == 0 {
				hm.Heights[r*cols+c] = 0.0
			} else {
				hm.Heights[r*cols+c] = 1.0
			}
		}
	}
	// Include a carved hole cell to verify parity on holes too.
	hm.SetHole(3, 4, true)
	hm.SetHole(4, 4, true)

	hf := hm.Collider()
	if hf.Diagonal != physics3d.HeightfieldDiagonalAnti {
		t.Fatalf("Heightmap.Collider().Diagonal = %v, want HeightfieldDiagonalAnti", hf.Diagonal)
	}

	spanX := float32(cols-1) * cellSize
	spanZ := float32(rows-1) * cellSize
	const gridN = 40
	for iz := 0; iz <= gridN; iz++ {
		z := hm.Origin.Z + (float32(iz)+0.37)/float32(gridN+1)*spanZ
		for ix := 0; ix <= gridN; ix++ {
			x := hm.Origin.X + (float32(ix)+0.61)/float32(gridN+1)*spanX
			vy, vok := hm.HeightAt(x, z)
			py, pok := hf.HeightAt(x, z)
			if vok != pok {
				t.Fatalf("HeightAt(%v,%v) ok mismatch: visual=%v physics=%v", x, z, vok, pok)
			}
			if vok && !(math.Abs(float64(vy-py)) <= 1e-5) {
				t.Fatalf("HeightAt(%v,%v) diagonal mismatch: visual=%v physics=%v (diff=%v)", x, z, vy, py, vy-py)
			}

			vh, vHit := hm.Raycast(math3d.Ray{
				Origin: math3d.Vec3{X: x, Y: 50, Z: z},
				Dir:    math3d.Vec3{Y: -1},
			}, 100)
			ph, pHit := hf.Raycast(physics3d.Ray{
				Origin:  physics3d.Vec3{X: x, Y: 50, Z: z},
				Dir:     physics3d.Vec3{Y: -1},
				MaxDist: 100,
			})
			if vHit != pHit {
				t.Fatalf("Raycast(%v,%v) hit mismatch: visual=%v physics=%v", x, z, vHit, pHit)
			}
			if vHit && !(math.Abs(float64(vh.Point.Y-ph.Point.Y)) <= 1e-4) {
				t.Fatalf("Raycast(%v,%v) Y mismatch: visual=%v physics=%v", x, z, vh.Point.Y, ph.Point.Y)
			}
		}
	}
}

// verifyHoleChunkInvariants checks CCW +Y winding, zero unreferenced vertices,
// exact projected solid area, and zero interior cracks (only outer borders and
// carved hole boundaries may have unmatched half-edges).
func verifyHoleChunkInvariants(t *testing.T, label string, hm *world3d.Heightmap, mesh world3d.TerrainMesh, c0, r0, nx, nz int) {
	t.Helper()
	solidCells := 0
	for r := r0; r < r0+nz; r++ {
		for c := c0; c < c0+nx; c++ {
			if !hm.IsHole(c, r) {
				solidCells++
			}
		}
	}
	if solidCells == 0 {
		if len(mesh.Positions) != 0 || len(mesh.Indices) != 0 {
			t.Fatalf("%s: all-hole chunk expected empty mesh, got verts=%d indices=%d", label, len(mesh.Positions), len(mesh.Indices))
		}
		return
	}
	if len(mesh.Positions) == 0 || len(mesh.Indices) == 0 || len(mesh.Indices)%3 != 0 {
		t.Fatalf("%s: invalid mesh counts verts=%d indices=%d", label, len(mesh.Positions), len(mesh.Indices))
	}
	if len(mesh.Normals) != len(mesh.Positions) || len(mesh.UVs) != len(mesh.Positions) {
		t.Fatalf("%s: attribute length mismatch", label)
	}

	minX := hm.Origin.X + float32(c0)*hm.CellSize
	maxX := hm.Origin.X + float32(c0+nx)*hm.CellSize
	minZ := hm.Origin.Z + float32(r0)*hm.CellSize
	maxZ := hm.Origin.Z + float32(r0+nz)*hm.CellSize

	used := make([]bool, len(mesh.Positions))
	directedCounts := make(map[directedEdge]int, len(mesh.Indices))
	var totalAreaXZ float64

	for i := 0; i < len(mesh.Indices); i += 3 {
		i0, i1, i2 := mesh.Indices[i], mesh.Indices[i+1], mesh.Indices[i+2]
		used[i0], used[i1], used[i2] = true, true, true
		v0, v1, v2 := mesh.Positions[i0], mesh.Positions[i1], mesh.Positions[i2]
		cross := v1.Sub(v0).Cross(v2.Sub(v0))
		if !(cross.Y > 0) {
			t.Fatalf("%s: triangle %d has non-upward winding cross=%v", label, i/3, cross)
		}
		totalAreaXZ += 0.5 * float64(cross.Y)
		q0, q1, q2 := quantizeVec3(v0), quantizeVec3(v1), quantizeVec3(v2)
		directedCounts[directedEdge{q0, q1}]++
		directedCounts[directedEdge{q1, q2}]++
		directedCounts[directedEdge{q2, q0}]++
	}

	for i, u := range used {
		if !u {
			t.Fatalf("%s: unreferenced vertex %d at %v", label, i, mesh.Positions[i])
		}
	}

	wantArea := float64(solidCells) * float64(hm.CellSize) * float64(hm.CellSize)
	if !(math.Abs(totalAreaXZ-wantArea) <= 1e-2) {
		t.Fatalf("%s: solid XZ area = %v, want %v (solidCells=%d)", label, totalAreaXZ, wantArea, solidCells)
	}

	onOuterBorder := func(q quantVec3) bool {
		x := float32(q.x) / 1e4
		z := float32(q.z) / 1e4
		return math.Abs(float64(x-minX)) < 1e-3 ||
			math.Abs(float64(x-maxX)) < 1e-3 ||
			math.Abs(float64(z-minZ)) < 1e-3 ||
			math.Abs(float64(z-maxZ)) < 1e-3
	}

	onHoleEdge := func(a, b quantVec3) bool {
		// An interior hole boundary edge is a single unit-grid horizontal or vertical
		// segment separating a solid cell from a hole cell.
		mx := (float32(a.x)+float32(b.x))*0.5/1e4 - hm.Origin.X
		mz := (float32(a.z)+float32(b.z))*0.5/1e4 - hm.Origin.Z
		gx := mx / hm.CellSize
		gz := mz / hm.CellSize
		eps := float32(1e-3)
		// Horizontal edge: gz is integer, gx is half-integer.
		if math.Abs(float64(gz-float32(math.Round(float64(gz))))) < float64(eps) {
			r := int(math.Round(float64(gz)))
			c := int(math.Floor(float64(gx)))
			return hm.IsHole(c, r) != hm.IsHole(c, r-1)
		}
		// Vertical edge: gx is integer, gz is half-integer.
		if math.Abs(float64(gx-float32(math.Round(float64(gx))))) < float64(eps) {
			c := int(math.Round(float64(gx)))
			r := int(math.Floor(float64(gz)))
			return hm.IsHole(c, r) != hm.IsHole(c-1, r)
		}
		return false
	}

	for e, cnt := range directedCounts {
		if cnt != 1 {
			t.Fatalf("%s: duplicate directed edge %+v count=%d", label, e, cnt)
		}
		rev := directedEdge{a: e.b, b: e.a}
		if directedCounts[rev] == 0 {
			if !(onOuterBorder(e.a) && onOuterBorder(e.b)) && !onHoleEdge(e.a, e.b) {
				t.Fatalf("%s: unmatched non-hole interior edge %+v (crack or T-junction)", label, e)
			}
		}
	}
}

// verifySharedSeamWithHoles verifies that every border edge on meshA along planeVal
// either has an exact reversed twin on meshB (when both sides of that segment are
// solid) or sits opposite a carved hole cell on B's side (never a crack or T-junction).
func verifySharedSeamWithHoles(t *testing.T, label string, hm *world3d.Heightmap, meshA, meshB world3d.TerrainMesh, isX bool, planeVal float32) {
	t.Helper()
	edgesA, _ := collectSharedBorderEdges(meshA, isX, planeVal)
	edgesB, _ := collectSharedBorderEdges(meshB, isX, planeVal)

	setB := make(map[directedEdge]bool, len(edgesB))
	for _, e := range edgesB {
		setB[e] = true
	}
	setA := make(map[directedEdge]bool, len(edgesA))
	for _, e := range edgesA {
		setA[e] = true
	}

	oppositeSideIsHole := func(e directedEdge, checkPositiveSide bool) bool {
		mx := (float32(e.a.x)+float32(e.b.x))*0.5/1e4 - hm.Origin.X
		mz := (float32(e.a.z)+float32(e.b.z))*0.5/1e4 - hm.Origin.Z
		// Must be unit length when opposite a hole!
		dx := math.Abs(float64(e.b.x-e.a.x)) / 1e4
		dz := math.Abs(float64(e.b.z-e.a.z)) / 1e4
		segLen := math.Hypot(dx, dz)
		if math.Abs(segLen-float64(hm.CellSize)) > 1e-2 {
			return false
		}
		if isX {
			c := int(math.Round(float64(mx / hm.CellSize)))
			r := int(math.Floor(float64(mz / hm.CellSize)))
			if !checkPositiveSide {
				c--
			}
			return hm.IsHole(c, r)
		}
		c := int(math.Floor(float64(mx / hm.CellSize)))
		r := int(math.Round(float64(mz / hm.CellSize)))
		if !checkPositiveSide {
			r--
		}
		return hm.IsHole(c, r)
	}

	for _, e := range edgesA {
		if !setB[directedEdge{a: e.b, b: e.a}] {
			if !oppositeSideIsHole(e, true) {
				t.Fatalf("%s: seam edge on A %+v has no matching twin on B and B is not a hole (crack/T-junction)", label, e)
			}
		}
	}
	for _, e := range edgesB {
		if !setA[directedEdge{a: e.b, b: e.a}] {
			if !oppositeSideIsHole(e, false) {
				t.Fatalf("%s: seam edge on B %+v has no matching twin on A and A is not a hole (crack/T-junction)", label, e)
			}
		}
	}
}

func TestTerrainLODWithHolesCrackFreeAllSeams(t *testing.T) {
	// 33x33 heightmap (32x32 cells -> 2x2 grid of 16x16 chunks), plus partial chunks (remX=11).
	hm := makeRollingHeightmap(28, 28, 1.5, 10.0) // 27x27 cells: chunk0=16, chunk1=11
	const cs = 16
	rem := 27 - cs

	// Carve holes in every tricky configuration:
	// 1. Interior cave inside chunk (0,0)
	hm.SetHole(5, 5, true)
	hm.SetHole(6, 5, true)
	hm.SetHole(5, 6, true)
	// 2. Hole touching the shared East seam of chunk (0,0) (col 15)
	hm.SetHole(15, 3, true)
	// 3. Hole straddling the shared South seam (rows 15 and 16)
	hm.SetHole(7, 15, true)
	hm.SetHole(7, 16, true)
	// 4. Hole on the 4-chunk corner (15, 15) and (16, 16)
	hm.SetHole(15, 15, true)
	hm.SetHole(16, 16, true)
	// 5. Hole on outer heightmap edge
	hm.SetHole(0, 10, true)
	hm.SetHole(26, 26, true)

	for lodA := 0; lodA <= 3; lodA++ {
		for lodB := 0; lodB <= 3; lodB++ {
			// East-West pair: (0,0) vs (16,0)
			meshW := hm.BuildMeshLOD(0, 0, cs, cs, lodA, world3d.TerrainEdgeLODs{East: lodB})
			meshE := hm.BuildMeshLOD(cs, 0, rem, cs, lodB, world3d.TerrainEdgeLODs{West: lodA})
			verifyHoleChunkInvariants(t, "EW-W", hm, meshW, 0, 0, cs, cs)
			verifyHoleChunkInvariants(t, "EW-E", hm, meshE, cs, 0, rem, cs)
			verifySharedSeamWithHoles(t, "EW", hm, meshW, meshE, true, float32(cs)*hm.CellSize)

			// North-South pair: (0,0) vs (0,16)
			meshN := hm.BuildMeshLOD(0, 0, cs, cs, lodA, world3d.TerrainEdgeLODs{South: lodB})
			meshS := hm.BuildMeshLOD(0, cs, cs, rem, lodB, world3d.TerrainEdgeLODs{North: lodA})
			verifyHoleChunkInvariants(t, "NS-N", hm, meshN, 0, 0, cs, cs)
			verifyHoleChunkInvariants(t, "NS-S", hm, meshS, 0, cs, cs, rem)
			verifySharedSeamWithHoles(t, "NS", hm, meshN, meshS, false, float32(cs)*hm.CellSize)

			// South-East partial chunk pair: (0,16) vs (16,16)
			meshSW := hm.BuildMeshLOD(0, cs, cs, rem, lodA, world3d.TerrainEdgeLODs{East: lodB})
			meshSE := hm.BuildMeshLOD(cs, cs, rem, rem, lodB, world3d.TerrainEdgeLODs{West: lodA})
			verifyHoleChunkInvariants(t, "SE-SW", hm, meshSW, 0, cs, cs, rem)
			verifyHoleChunkInvariants(t, "SE-SE", hm, meshSE, cs, cs, rem, rem)
			verifySharedSeamWithHoles(t, "SE-EW", hm, meshSW, meshSE, true, float32(cs)*hm.CellSize)
		}
	}

	// Thin 1-cell border chunk with holes and coarse neighbor.
	thinHM := makeRollingHeightmap(10, 10, 1.0, 4.0) // 9x9 cells -> chunkCells=8 leaves 1-cell border strip!
	thinHM.SetHole(8, 3, true)
	thinHM.SetHole(3, 8, true)
	thinW := thinHM.BuildMeshLOD(0, 0, 8, 8, 2, world3d.TerrainEdgeLODs{East: 0, South: 0})
	thinE := thinHM.BuildMeshLOD(8, 0, 1, 8, 0, world3d.TerrainEdgeLODs{West: 2})
	thinS := thinHM.BuildMeshLOD(0, 8, 8, 1, 0, world3d.TerrainEdgeLODs{North: 2})
	verifyHoleChunkInvariants(t, "thin-main", thinHM, thinW, 0, 0, 8, 8)
	verifyHoleChunkInvariants(t, "thin-east", thinHM, thinE, 8, 0, 1, 8)
	verifyHoleChunkInvariants(t, "thin-south", thinHM, thinS, 0, 8, 8, 1)
	verifySharedSeamWithHoles(t, "thin-EW", thinHM, thinW, thinE, true, 8.0)
	verifySharedSeamWithHoles(t, "thin-NS", thinHM, thinW, thinS, false, 8.0)

	// Full TerrainLOD manager integration with dynamic hole carving and invalidation.
	tlod := world3d.NewTerrainLOD(hm, world3d.TerrainLODConfig{ChunkCells: cs})
	vis := tlod.Update(math3d.Vec3{X: 2, Y: 5, Z: 2}, nil)
	if len(vis) != 4 {
		t.Fatalf("expected 4 visible chunks, got %d", len(vis))
	}
	origTris := tlod.Stats().TotalTriangles
	hm.SetHole(2, 2, true)
	tlod.InvalidateChunk(world3d.ChunkCoord{X: 0, Z: 0})
	_ = tlod.Update(math3d.Vec3{X: 2, Y: 5, Z: 2}, nil)
	if tlod.Stats().TotalTriangles != origTris-2 {
		t.Fatalf("after carving 1 hole cell: TotalTriangles = %d, want %d", tlod.Stats().TotalTriangles, origTris-2)
	}
}

func TestTerrainDocHoleMapPNGRoundTripAndSecurity(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 2.0, 10.0)
	for i := range hm.Heights {
		hm.Heights[i] = 0.4
	}
	hm.SetHole(2, 3, true)
	hm.SetHole(5, 6, true)

	hmPNG, err := world3d.EncodeHeightmapPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapPNG: %v", err)
	}
	holePNG, err := world3d.EncodeHeightmapHolesPNG(hm)
	if err != nil {
		t.Fatalf("EncodeHeightmapHolesPNG: %v", err)
	}

	// 1. YAML lossless round-trip with holeMap.
	rawYAML := []byte(`# yaml-language-server: $schema=https://nsgo.games/schemas/terrain.v1.json
version: 1
name: Cavern
heightmap: worlds/cavern_height.png
holeMap: worlds/cavern_holes.png
cellSize: 2
heightScale: 10
layers:
  - name: rock
`)
	doc, err := world3d.ParseTerrain(rawYAML)
	if err != nil {
		t.Fatalf("ParseTerrain: %v", err)
	}
	if doc.HoleMap != "worlds/cavern_holes.png" {
		t.Fatalf("doc.HoleMap = %q, want worlds/cavern_holes.png", doc.HoleMap)
	}
	enc, err := world3d.EncodeTerrain(doc)
	if err != nil {
		t.Fatalf("EncodeTerrain: %v", err)
	}
	doc2, err := world3d.ParseTerrain(enc)
	if err != nil {
		t.Fatalf("ParseTerrain(re-encoded): %v", err)
	}
	if doc2.HoleMap != doc.HoleMap {
		t.Fatalf("round-trip HoleMap = %q, want %q", doc2.HoleMap, doc.HoleMap)
	}

	// Unknown field typo must be refused.
	badUnknown := bytes.Replace(rawYAML, []byte("holeMap:"), []byte("holemap:"), 1)
	if _, err := world3d.ParseTerrain(badUnknown); err == nil {
		t.Fatal("expected ParseTerrain to refuse unknown field 'holemap'")
	}

	// 2. LoadTerrainFS loads both heightmap and (Cols-1)x(Rows-1) holeMap PNG.
	fsys := fstest.MapFS{
		"worlds/cavern.terrain.yaml": {Data: rawYAML},
		"worlds/cavern_height.png":   {Data: hmPNG},
		"worlds/cavern_holes.png":    {Data: holePNG},
	}
	loaded, _, err := world3d.LoadTerrainFS(fsys, "worlds/cavern.terrain.yaml")
	if err != nil {
		t.Fatalf("LoadTerrainFS: %v", err)
	}
	if !loaded.IsHole(2, 3) || !loaded.IsHole(5, 6) || loaded.IsHole(0, 0) || loaded.IsHole(3, 2) {
		t.Fatalf("loaded hole mask mismatch: (2,3)=%v (5,6)=%v (0,0)=%v", loaded.IsHole(2, 3), loaded.IsHole(5, 6), loaded.IsHole(0, 0))
	}

	// 3. Also accept Cols x Rows holeMap PNG and verify brightness > 127 threshold.
	fullSizeImg := image.NewGray(image.Rect(0, 0, 9, 9))
	fullSizeImg.SetGray(1, 1, color.Gray{Y: 127}) // threshold boundary -> solid
	fullSizeImg.SetGray(2, 1, color.Gray{Y: 128}) // > 127 -> hole
	var fullBuf bytes.Buffer
	if err := png.Encode(&fullBuf, fullSizeImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	fsys["worlds/cavern_holes.png"] = &fstest.MapFile{Data: fullBuf.Bytes()}
	loadedFull, _, err := world3d.LoadTerrainFS(fsys, "worlds/cavern.terrain.yaml")
	if err != nil {
		t.Fatalf("LoadTerrainFS (Cols x Rows holeMap): %v", err)
	}
	if loadedFull.IsHole(1, 1) || !loadedFull.IsHole(2, 1) {
		t.Fatalf("threshold check failed: (1,1@127)=%v (2,1@128)=%v", loadedFull.IsHole(1, 1), loadedFull.IsHole(2, 1))
	}

	// 4. Dimension mismatch returns *loaderr.Error on field "holeMap".
	badSizeImg := image.NewGray(image.Rect(0, 0, 3, 3))
	var badSizeBuf bytes.Buffer
	_ = png.Encode(&badSizeBuf, badSizeImg)
	fsys["worlds/cavern_holes.png"] = &fstest.MapFile{Data: badSizeBuf.Bytes()}
	if _, _, err := world3d.LoadTerrainFS(fsys, "worlds/cavern.terrain.yaml"); err == nil {
		t.Fatal("expected error for mismatched holeMap dimensions")
	} else {
		var le *loaderr.Error
		if !errors.As(err, &le) || le.Field != "holeMap" {
			t.Fatalf("expected *loaderr.Error on field 'holeMap', got %T: %v", err, err)
		}
	}

	// 5. Path traversal rejection.
	for _, badPath := range []string{"../escape.png", "/abs/holes.png", "worlds/../holes.png", `worlds\holes.png`, "."} {
		badDoc := *doc
		badDoc.HoleMap = badPath
		if err := world3d.ValidateTerrain(&badDoc); err == nil {
			t.Fatalf("ValidateTerrain accepted unsafe holeMap path %q", badPath)
		}
	}

	// 6. Dimension OOM cap via image.DecodeConfig: patch a valid 1x1 PNG's IHDR
	// width & height (bytes 16..23) to 10000x10000 without allocating 100M pixels.
	tiny := image.NewGray(image.Rect(0, 0, 1, 1))
	var bombBuf bytes.Buffer
	_ = png.Encode(&bombBuf, tiny)
	bomb := bombBuf.Bytes()
	binary.BigEndian.PutUint32(bomb[16:20], 10000)
	binary.BigEndian.PutUint32(bomb[20:24], 10000)
	binary.BigEndian.PutUint32(bomb[29:33], crc32.ChecksumIEEE(bomb[12:29]))
	fsys["worlds/cavern_holes.png"] = &fstest.MapFile{Data: bomb}
	if _, _, err := world3d.LoadTerrainFS(fsys, "worlds/cavern.terrain.yaml"); err == nil || !strings.Contains(err.Error(), "exceed maximum") {
		t.Fatalf("expected dimension cap error for 10000x10000 IHDR bomb, got: %v", err)
	}
}

func TestHeightmapSyncColliderRegion(t *testing.T) {
	hm := world3d.NewHeightmap(9, 9, 2.0, 10.0)
	for i := range hm.Heights {
		hm.Heights[i] = 0.5 // world Y = 5.0
	}
	hf := hm.Collider()
	w := physics3d.NewWorld()
	w.AddHeightfield(hf)

	ball := w.AddBody(physics3d.NewDynamicBody(
		physics3d.SphereShape(physics3d.Sphere{Radius: 0.4}),
		physics3d.Vec3{X: 8.0, Y: 5.45, Z: 8.0},
		1.0,
	))
	dt := time.Second / 60
	for range 120 {
		w.Step(dt)
	}
	if !ball.Sleeping {
		t.Fatal("expected ball to settle and sleep on terrain")
	}

	// Carve hole on Heightmap and sync only the modified region into hf.
	for r := 3; r <= 4; r++ {
		for c := 3; c <= 4; c++ {
			hm.SetHole(c, r, true)
		}
	}
	hm.SyncColliderRegion(hf, 3, 3, 5, 5)
	if ball.Sleeping {
		t.Fatal("SyncColliderRegion did not wake sleeping ball over carved hole")
	}
	for range 120 {
		w.Step(dt)
	}
	if !(ball.Pos.Y <= 0.0) {
		t.Fatalf("ball did not fall through synced hole: Y=%v", ball.Pos.Y)
	}
}

func TestGenerateAutoSplatMapNoCliffSpikesAroundHoles(t *testing.T) {
	makeFlat := func() *world3d.Heightmap {
		hm := world3d.NewHeightmap(17, 17, 2.0, 20.0)
		for i := range hm.Heights {
			hm.Heights[i] = 1.0 // flat elevated plateau at world Y = 20.0
		}
		return hm
	}
	hmSolid := makeFlat()
	hmHoled := makeFlat()
	for r := 7; r <= 8; r++ {
		for c := 7; c <= 8; c++ {
			hmHoled.SetHole(c, r, true)
		}
	}

	// Rule 0: base grass; Rule 1: strong curvature/ridge cliff rule that would
	// fire if a neighbor hole cell returned Y = 0 instead of underlying elevation.
	rules := []world3d.AutoSplatRule{
		{LayerIndex: 0, Name: "grass", Weight: 1.0},
		{LayerIndex: 1, Name: "cliff", Weight: 10.0, UseCurvature: true, MinCurvature: 0.05, MaxCurvature: 10.0, CurvatureFalloff: 0.01},
	}

	splatSolid, err := world3d.GenerateAutoSplatMap(hmSolid, rules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(solid): %v", err)
	}
	splatHoled, err := world3d.GenerateAutoSplatMap(hmHoled, rules)
	if err != nil {
		t.Fatalf("GenerateAutoSplatMap(holed): %v", err)
	}

	// Every texel adjacent to the hole on the flat elevated plateau must remain
	// pure grass (zero spurious cliff/curvature splat weights).
	for py := range hmHoled.Rows {
		v := (float32(py) + 0.5) / float32(hmHoled.Rows)
		for px := range hmHoled.Cols {
			u := (float32(px) + 0.5) / float32(hmHoled.Cols)
			got := splatHoled.SampleUV(u, v)
			want := splatSolid.SampleUV(u, v)
			if !(math.Abs(float64(got.Weight(0)-want.Weight(0))) <= 1e-4) || !(math.Abs(float64(got.Weight(1)-want.Weight(1))) <= 1e-4) {
				t.Fatalf("texel (%d,%d) splat around hole = (grass=%v, cliff=%v), want (grass=%v, cliff=%v)",
					px, py, got.Weight(0), got.Weight(1), want.Weight(0), want.Weight(1))
			}
		}
	}
}
