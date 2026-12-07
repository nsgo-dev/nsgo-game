package render3d_test

import (
	"errors"
	"math"
	"testing"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSplitMeshSpatialXZ(t *testing.T) {
	// Small mesh below minTris stays intact in a single pass-through chunk.
	small := csmTestBoxMesh(math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 2, Z: 1})
	smallChunks := render3d.SplitMeshSpatialXZ(small, math3d.Vec3{X: -1, Y: 0, Z: -1}, math3d.Vec3{X: 1, Y: 2, Z: 1}, 64, 1000)
	if len(smallChunks) != 1 || len(smallChunks[0].Mesh.Indices) != len(small.Indices) {
		t.Fatalf("expected 1 unchanged chunk for small mesh, got %d chunks", len(smallChunks))
	}

	// Build 4000 triangles with all optional vertex attributes spread across [-150, 150] in X and Z.
	const n = 4000
	pos := make([]math3d.Vec3, 0, n*3)
	nrm := make([]math3d.Vec3, 0, n*3)
	uvs := make([]math3d.Vec2, 0, n*3)
	cols := make([]core.Color, 0, n*3)
	linCols := make([]math3d.Vec4, 0, n*3)
	tans := make([]math3d.Vec4, 0, n*3)
	uv2s := make([]math3d.Vec2, 0, n*3)
	idx := make([]uint32, 0, n*3)
	up := math3d.Vec3Up()
	for i := range n {
		x := float32((i%40)-20) * 7.5
		z := float32((i/40)-50) * 3.0
		base := uint32(len(pos))
		pos = append(pos,
			math3d.Vec3{X: x, Y: 0, Z: z},
			math3d.Vec3{X: x + 1, Y: 0, Z: z},
			math3d.Vec3{X: x, Y: 1, Z: z + 1},
		)
		nrm = append(nrm, up, up, up)
		uvs = append(uvs, math3d.Vec2{X: 0, Y: 0}, math3d.Vec2{X: 1, Y: 0}, math3d.Vec2{X: 0, Y: 1})
		c := core.RGB(uint32(i) & 0xffffff)
		cols = append(cols, c, c, c)
		lc := math3d.Vec4{X: float32(i) * 1e-4, Y: 0.001234, Z: 1.5, W: 0.75}
		linCols = append(linCols, lc, lc, lc)
		tan := math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
		tans = append(tans, tan, tan, tan)
		uv2s = append(uv2s, math3d.Vec2{X: 0.5, Y: 0.5}, math3d.Vec2{X: 1, Y: 0.5}, math3d.Vec2{X: 0.5, Y: 1})
		idx = append(idx, base, base+1, base+2)
	}
	fullMesh := render3d.Mesh{
		Positions:    pos,
		Normals:      nrm,
		UVs:          uvs,
		Colors:       cols,
		LinearColors: linCols,
		Tangents:     tans,
		UV2s:         uv2s,
		Indices:      idx,
	}
	chunks := render3d.SplitMeshSpatialXZ(
		fullMesh,
		math3d.Vec3{X: -150, Y: 0, Z: -150},
		math3d.Vec3{X: 150, Y: 1, Z: 150},
		64.0,
		1000,
	)
	if len(chunks) <= 4 {
		t.Fatalf("expected mesh to split into multiple spatial chunks, got %d", len(chunks))
	}
	totalTris := 0
	for _, c := range chunks {
		totalTris += len(c.Mesh.Indices) / 3
		if c.LocalMax.X-c.LocalMin.X > 70 {
			t.Fatalf("chunk X span too large: %v", c.LocalMax.X-c.LocalMin.X)
		}
		if len(c.Mesh.Normals) != len(c.Mesh.Positions) ||
			len(c.Mesh.UVs) != len(c.Mesh.Positions) ||
			len(c.Mesh.Colors) != len(c.Mesh.Positions) ||
			len(c.Mesh.LinearColors) != len(c.Mesh.Positions) ||
			len(c.Mesh.Tangents) != len(c.Mesh.Positions) ||
			len(c.Mesh.UV2s) != len(c.Mesh.Positions) {
			t.Fatalf("chunk vertex attribute counts mismatched: pos=%d nrm=%d uv=%d col=%d linCol=%d tan=%d uv2=%d",
				len(c.Mesh.Positions), len(c.Mesh.Normals), len(c.Mesh.UVs),
				len(c.Mesh.Colors), len(c.Mesh.LinearColors), len(c.Mesh.Tangents), len(c.Mesh.UV2s))
		}
	}
	if totalTris != n {
		t.Fatalf("triangle count mismatch: got %d, want %d", totalTris, n)
	}

	// Deterministic chunk ordering across repeated splits.
	chunks2 := render3d.SplitMeshSpatialXZ(
		fullMesh,
		math3d.Vec3{X: -150, Y: 0, Z: -150},
		math3d.Vec3{X: 150, Y: 1, Z: 150},
		64.0,
		1000,
	)
	if len(chunks2) != len(chunks) {
		t.Fatalf("repeat split chunk count = %d, want %d", len(chunks2), len(chunks))
	}
	for i := range chunks {
		if chunks[i].LocalMin != chunks2[i].LocalMin || chunks[i].LocalMax != chunks2[i].LocalMax || len(chunks[i].Mesh.Indices) != len(chunks2[i].Mesh.Indices) {
			t.Fatalf("chunk %d order is not deterministic", i)
		}
	}

	// Non-finite cellSize falls back to single pass-through chunk.
	for _, badCell := range []float32{float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		got := render3d.SplitMeshSpatialXZ(fullMesh, math3d.Vec3{X: -150, Y: 0, Z: -150}, math3d.Vec3{X: 150, Y: 1, Z: 150}, badCell, 1000)
		if len(got) != 1 || len(got[0].Mesh.Indices) != len(fullMesh.Indices) {
			t.Fatalf("SplitMeshSpatialXZ(cellSize=%v) returned %d chunks, want 1", badCell, len(got))
		}
	}
}

func TestVisibleByScreenRatio(t *testing.T) {
	eye := math3d.Vec3{X: 0, Y: 0, Z: 0}
	if !render3d.VisibleByScreenRatio(math3d.Vec3{X: 0, Y: 0, Z: 50}, 1.0, eye, 0.008, 75) {
		t.Fatalf("object within minDist should be visible")
	}
	if !render3d.VisibleByScreenRatio(math3d.Vec3{X: 0, Y: 0, Z: 0}, 0.1, eye, 0.5, 0) {
		t.Fatalf("object at camera position should be visible")
	}
	if !render3d.VisibleByScreenRatio(math3d.Vec3{X: 0, Y: 0, Z: 5000}, 0.1, eye, 0, 0) {
		t.Fatalf("minRatio <= 0 should never cull")
	}
	if render3d.VisibleByScreenRatio(math3d.Vec3{X: 0, Y: 0, Z: 400}, 1.0, eye, 0.008, 75) {
		t.Fatalf("tiny distant object should be culled")
	}
	if render3d.VisibleByScreenRatio(math3d.Vec3{X: 0, Y: 0, Z: 100}, 0, eye, 0.01, 50) {
		t.Fatalf("zero-radius object outside minDist should be culled")
	}
	if render3d.VisibleByScreenRatio(math3d.Vec3{X: 0, Y: 0, Z: 10}, -5.0, eye, 0.01, -1.0) {
		t.Fatalf("negative radius and minDist must not invert maxDist*maxDist to visible")
	}
	if render3d.VisibleByScreenRatio(math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: 0}, 1.0, eye, 0.01, 50) {
		t.Fatalf("non-finite center should be culled")
	}
	if render3d.VisibleByScreenRatio(math3d.Vec3{X: 0, Y: 0, Z: 10}, 1.0, eye, float32(math.NaN()), 50) {
		t.Fatalf("non-finite minRatio should be culled")
	}
}

func TestStaticShadowGridSoftwareCSM(t *testing.T) {
	var nilGrid *render3d.StaticShadowGrid
	if nilGrid.CellCount() != 0 {
		t.Fatalf("nil grid CellCount = %d, want 0", nilGrid.CellCount())
	}
	if nilGrid.Valid() {
		t.Fatalf("nil grid Valid = true, want false")
	}
	if err := nilGrid.Close(); err != nil {
		t.Fatalf("nil grid Close = %v, want nil", err)
	}
	if draws, tris := nilGrid.DrawCascade(nil, nil, math3d.Mat4Identity()); draws != 0 || tris != 0 {
		t.Fatalf("nil grid DrawCascade = (%d, %d), want (0, 0)", draws, tris)
	}

	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth32Float)
	defer sr.Close()
	dev := sr.Device()

	nearBox := csmTestBoxMesh(math3d.Vec3{X: 2, Y: 0, Z: 2}, math3d.Vec3{X: 4, Y: 3, Z: 4})
	farBox := csmTestBoxMesh(math3d.Vec3{X: 199, Y: 0, Z: 199}, math3d.Vec3{X: 201, Y: 3, Z: 201})

	// Non-finite caster geometry must return an error instead of being silently dropped.
	badMesh := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: float32(math.NaN()), Y: 0, Z: 0},
			{X: 1, Y: 0, Z: 0},
			{X: 0, Y: 1, Z: 0},
		},
	}
	if _, err := render3d.BuildStaticShadowGrid(nil, dev, []render3d.StaticShadowSource{
		{Mesh: nearBox, World: math3d.Mat4Identity()},
		{Mesh: badMesh, World: math3d.Mat4Identity()},
	}, 32.0, false); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("BuildStaticShadowGrid(non-finite) err = %v, want ErrInvalidMesh", err)
	}

	grid, err := render3d.BuildStaticShadowGrid(nil, dev, []render3d.StaticShadowSource{
		{Mesh: nearBox, World: math3d.Mat4Identity()},
		{Mesh: farBox, World: math3d.Mat4Identity()},
	}, 32.0, false)
	if err != nil {
		t.Fatalf("BuildStaticShadowGrid: %v", err)
	}
	defer func() { _ = grid.Close() }()
	if !grid.Valid() {
		t.Fatalf("expected open grid to report Valid() == true")
	}
	if grid.CellCount() != 2 {
		t.Fatalf("expected 2 merged spatial shadow cells, got %d", grid.CellCount())
	}

	cfg := render3d.DefaultCSMConfig()
	cfg.CascadeCount = 2
	cfg.Resolution = 128
	cfg.MaxShadowDistance = 40
	csm, err := render3d.NewCascadedShadowMap(nil, dev, cfg)
	if err != nil {
		t.Fatalf("NewCascadedShadowMap: %v", err)
	}
	defer func() { _ = csm.Close() }()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 5, Z: 12}, math3d.DegToRad(50), 1.0, 0.2, 60)
	cam.LookAt(math3d.Vec3{X: 0, Y: 1, Z: 0}, math3d.Vec3Up())
	shadowFrame := render3d.FitCascadesFromCamera(cam, math3d.Vec3{X: -0.4, Y: -0.8, Z: -0.4}.Norm(), csm.Config())
	if err := csm.Update(dev, shadowFrame); err != nil {
		t.Fatalf("csm.Update: %v", err)
	}

	enc := dev.BeginEncoder()
	totalDraws, totalTris := 0, 0
	for i := range csm.CascadeCount() {
		pass := csm.BeginCascadePass(enc, i)
		if pass == nil {
			t.Fatalf("BeginCascadePass(%d) returned nil", i)
		}
		d, tr := grid.DrawCascade(csm, pass, shadowFrame.Cascades[i].LightViewProj)
		pass.End()
		totalDraws += d
		totalTris += tr
	}
	dev.Submit(enc.Finish())
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	if totalDraws == 0 || totalTris == 0 {
		t.Fatalf("expected near shadow cell to draw into cascades, got draws=%d tris=%d", totalDraws, totalTris)
	}
	if totalDraws >= grid.CellCount()*csm.CascadeCount() {
		t.Fatalf("expected far cell at (200,200) to be frustum-culled out of 40m cascades, got draws=%d", totalDraws)
	}

	if err := grid.Close(); err != nil {
		t.Fatalf("grid.Close: %v", err)
	}
	if err := grid.Close(); err != nil {
		t.Fatalf("second grid.Close: %v", err)
	}
	if grid.Valid() || grid.CellCount() != 0 {
		t.Fatalf("closed grid reported Valid=%v CellCount=%d, want false/0", grid.Valid(), grid.CellCount())
	}
}
