package render3d_test

import (
	"encoding/binary"
	"math"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSelectLODCrossFadeDistanceAndScreenRatio(t *testing.T) {
	// Empty and single-level slices.
	if s := render3d.SelectLODCrossFade(nil, 10, 0.5, 0, 0.2, -1); s.PrimaryIndex != -1 || s.SecondaryIndex != -1 || s.CrossFading() {
		t.Fatalf("empty levels = %+v, want PrimaryIndex=-1 SecondaryIndex=-1", s)
	}
	one := []render3d.LODLevel{{MeshID: 7, MaxDistance: 20}}
	if s := render3d.SelectLODCrossFade(one, 10, 0.5, 0, 0.2, -1); s.PrimaryIndex != 0 || s.PrimaryFade != 1 || s.SecondaryIndex != -1 || s.CrossFading() {
		t.Fatalf("single level = %+v, want single draw LOD0 fade=1", s)
	}

	levels := []render3d.LODLevel{
		{MeshID: 10, MaxDistance: 20},
		{MeshID: 11, MaxDistance: 50},
		{MeshID: 12},
	}

	// CrossFade == 0 matches SelectLOD identically (including hysteresis).
	for _, dist := range []float32{5, 18, 20, 21, 35, 45, 50, 80} {
		for _, prev := range []int{-1, 0, 1, 2} {
			got := render3d.SelectLODCrossFade(levels, dist, -1, 0.1, 0, prev)
			want := render3d.SelectLOD(levels, dist, -1, 0.1, prev)
			if got.PrimaryIndex != want || got.PrimaryFade != 1 || got.SecondaryIndex != -1 || got.SecondaryFade != 0 || got.CrossFading() {
				t.Fatalf("crossFade=0 dist=%v prev=%d: got %+v, want single LOD %d", dist, prev, got, want)
			}
		}
	}

	// Distance-based cross-fade with w = 0.2:
	// Band 0->1 is [16, 20], Band 1->2 is [40, 50].
	s0 := render3d.SelectLODCrossFade(levels, 10, -1, 0, 0.2, -1)
	if s0.PrimaryIndex != 0 || s0.PrimaryFade != 1 || s0.CrossFading() {
		t.Fatalf("dist=10 (before band) = %+v, want pure LOD0", s0)
	}
	s0Edge := render3d.SelectLODCrossFade(levels, 16, -1, 0, 0.2, -1)
	if s0Edge.PrimaryIndex != 0 || s0Edge.PrimaryFade != 1 || s0Edge.CrossFading() {
		t.Fatalf("dist=16 (band start) = %+v, want pure LOD0", s0Edge)
	}
	s0Mid := render3d.SelectLODCrossFade(levels, 18, -1, 0, 0.2, -1)
	if s0Mid.PrimaryIndex != 0 || s0Mid.SecondaryIndex != 1 || !s0Mid.CrossFading() {
		t.Fatalf("dist=18 (band 0->1 mid) = %+v, want cross-fade 0->1", s0Mid)
	}
	if !(math.Abs(float64(s0Mid.PrimaryFade-0.5)) <= 1e-5) || !(math.Abs(float64(s0Mid.SecondaryFade-0.5)) <= 1e-5) {
		t.Fatalf("dist=18 weights = (%v, %v), want (0.5, 0.5)", s0Mid.PrimaryFade, s0Mid.SecondaryFade)
	}
	if !(math.Abs(float64(s0Mid.PrimaryFade+s0Mid.SecondaryFade-1)) <= 1e-6) {
		t.Fatalf("dist=18 weight sum = %v, want 1", s0Mid.PrimaryFade+s0Mid.SecondaryFade)
	}
	s0End := render3d.SelectLODCrossFade(levels, 20, -1, 0, 0.2, -1)
	if s0End.PrimaryIndex != 1 || s0End.PrimaryFade != 1 || s0End.CrossFading() {
		t.Fatalf("dist=20 (band end) = %+v, want pure LOD1", s0End)
	}
	s1Mid := render3d.SelectLODCrossFade(levels, 42.5, -1, 0, 0.2, -1)
	if s1Mid.PrimaryIndex != 1 || s1Mid.SecondaryIndex != 2 || !(math.Abs(float64(s1Mid.PrimaryFade-0.75)) <= 1e-5) || !(math.Abs(float64(s1Mid.SecondaryFade-0.25)) <= 1e-5) {
		t.Fatalf("dist=42.5 (band 1->2 25%%) = %+v, want (1:0.75, 2:0.25)", s1Mid)
	}
	sLast := render3d.SelectLODCrossFade(levels, 90, -1, 0, 0.2, -1)
	if sLast.PrimaryIndex != 2 || sLast.PrimaryFade != 1 || sLast.CrossFading() {
		t.Fatalf("dist=90 (coarsest) = %+v, want pure LOD2", sLast)
	}

	// Screen-ratio-based cross-fade with w = 0.2:
	// Band 0->1 is [0.5, 0.6], Band 1->2 is [0.2, 0.24].
	ratioLevels := []render3d.LODLevel{
		{MeshID: 1, MinScreenRatio: 0.5},
		{MeshID: 2, MinScreenRatio: 0.2},
		{MeshID: 3},
	}
	srHigh := render3d.SelectLODCrossFade(ratioLevels, -1, 0.8, 0, 0.2, -1)
	if srHigh.PrimaryIndex != 0 || srHigh.PrimaryFade != 1 || srHigh.CrossFading() {
		t.Fatalf("ratio=0.8 = %+v, want pure LOD0", srHigh)
	}
	srMid := render3d.SelectLODCrossFade(ratioLevels, -1, 0.55, 0, 0.2, -1)
	if srMid.PrimaryIndex != 0 || srMid.SecondaryIndex != 1 || !(math.Abs(float64(srMid.PrimaryFade-0.5)) <= 1e-5) || !(math.Abs(float64(srMid.SecondaryFade-0.5)) <= 1e-5) {
		t.Fatalf("ratio=0.55 = %+v, want 0->1 50/50", srMid)
	}
	srLow := render3d.SelectLODCrossFade(ratioLevels, -1, 0.21, 0, 0.2, -1)
	if srLow.PrimaryIndex != 1 || srLow.SecondaryIndex != 2 || !(math.Abs(float64(srLow.PrimaryFade-0.25)) <= 1e-5) || !(math.Abs(float64(srLow.SecondaryFade-0.75)) <= 1e-5) {
		t.Fatalf("ratio=0.21 = %+v, want 1->2 25/75", srLow)
	}

	// Combined distance + screen-ratio on same level: tighter metric drives progress.
	both := []render3d.LODLevel{
		{MeshID: 1, MaxDistance: 20, MinScreenRatio: 0.5},
		{MeshID: 2},
	}
	// Distance at 17 (tDist = 0.25 in [16,20]), screenRatio at 0.525 (tRatio = 0.75 in [0.5,0.6]) -> t = 0.75.
	sb := render3d.SelectLODCrossFade(both, 17, 0.525, 0, 0.2, -1)
	if sb.PrimaryIndex != 0 || sb.SecondaryIndex != 1 || !(math.Abs(float64(sb.PrimaryFade-0.25)) <= 1e-5) || !(math.Abs(float64(sb.SecondaryFade-0.75)) <= 1e-5) {
		t.Fatalf("combined thresholds = %+v, want (0:0.25, 1:0.75)", sb)
	}

	// Degenerate / out-of-range CrossFade values: NaN, Inf, negative disable; > 0.5 clamps to 0.5.
	for _, bad := range []float32{-0.5, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		got := render3d.SelectLODCrossFade(levels, 18, -1, 0, bad, -1)
		if got.PrimaryIndex != 0 || got.PrimaryFade != 1 || got.CrossFading() {
			t.Fatalf("crossFade=%v should disable cross-fade, got %+v", bad, got)
		}
	}
	// crossFade=2.0 clamps to 0.5 -> band 0->1 is [10, 20], dist=15 -> 0.5/0.5.
	sClamped := render3d.SelectLODCrossFade(levels, 15, -1, 0, 2.0, -1)
	if sClamped.PrimaryIndex != 0 || sClamped.SecondaryIndex != 1 || !(math.Abs(float64(sClamped.PrimaryFade-0.5)) <= 1e-5) {
		t.Fatalf("crossFade=2.0 should clamp to 0.5 (dist=15 -> 0.5/0.5), got %+v", sClamped)
	}

	// Closely spaced / overlapping narrow LOD bands must clamp against prior threshold with no 3-way overlap.
	narrow := []render3d.LODLevel{
		{MeshID: 1, MaxDistance: 10},
		{MeshID: 2, MaxDistance: 12},
		{MeshID: 3},
	}
	// With w=0.5: band 0->1 is [5, 10], band 1->2 is clamped from [6, 12] to [10, 12].
	snBefore := render3d.SelectLODCrossFade(narrow, 9.5, -1, 0, 0.5, -1)
	if snBefore.PrimaryIndex != 0 || snBefore.SecondaryIndex != 1 || !(math.Abs(float64(snBefore.PrimaryFade-0.1)) <= 1e-5) {
		t.Fatalf("narrow dist=9.5 = %+v, want 0->1 (0.1/0.9)", snBefore)
	}
	snBoundary := render3d.SelectLODCrossFade(narrow, 10, -1, 0, 0.5, -1)
	if snBoundary.PrimaryIndex != 1 || snBoundary.PrimaryFade != 1 || snBoundary.CrossFading() {
		t.Fatalf("narrow dist=10 = %+v, want pure LOD1", snBoundary)
	}
	snAfter := render3d.SelectLODCrossFade(narrow, 11, -1, 0, 0.5, -1)
	if snAfter.PrimaryIndex != 1 || snAfter.SecondaryIndex != 2 || !(math.Abs(float64(snAfter.PrimaryFade-0.5)) <= 1e-5) {
		t.Fatalf("narrow dist=11 = %+v, want 1->2 (0.5/0.5)", snAfter)
	}

	// Per-level CrossFade override when default crossFade == 0.
	perLevel := []render3d.LODLevel{
		{MeshID: 1, MaxDistance: 20, CrossFade: 0.25}, // band [15, 20]
		{MeshID: 2, MaxDistance: 50},                  // discrete (hysteresis still applies)
		{MeshID: 3},
	}
	sp0 := render3d.SelectLODCrossFade(perLevel, 17.5, -1, 0.1, 0, 0)
	if sp0.PrimaryIndex != 0 || sp0.SecondaryIndex != 1 || !(math.Abs(float64(sp0.PrimaryFade-0.5)) <= 1e-5) {
		t.Fatalf("per-level crossFade dist=17.5 = %+v, want 0->1 50/50", sp0)
	}
	sp1 := render3d.SelectLODCrossFade(perLevel, 52, -1, 0.1, 0, 1)
	if sp1.PrimaryIndex != 1 || sp1.PrimaryFade != 1 || sp1.CrossFading() {
		t.Fatalf("per-level discrete boundary with hysteresis dist=52 prev=1 = %+v, want held LOD1", sp1)
	}
}

func TestSelectLODCrossFadeMixedHysteresisAndNonMonotonic(t *testing.T) {
	// Multi-level jumps with mixed per-level CrossFade + hysteresis must match SelectLOD's
	// intermediate-level hysteresis behavior on discrete boundaries (#4290).
	mixed := []render3d.LODLevel{
		{MeshID: 1, MaxDistance: 10},                  // discrete
		{MeshID: 2, MaxDistance: 20},                  // discrete
		{MeshID: 3, MaxDistance: 50, CrossFade: 0.2},  // cross-fade band [40, 50]
		{MeshID: 4},
	}
	// Degrading jump prevIndex=0 -> dist=21 (raw=2): intermediate LOD1 has Max=20*(1+0.1)=22 -> holds LOD1.
	sDeg := render3d.SelectLODCrossFade(mixed, 21, -1, 0.1, 0, 0)
	wantDeg := render3d.SelectLOD(mixed, 21, -1, 0.1, 0)
	if sDeg.PrimaryIndex != wantDeg || sDeg.PrimaryFade != 1 || sDeg.CrossFading() {
		t.Fatalf("multi-level degrade prev=0 dist=21 = %+v, want single LOD %d", sDeg, wantDeg)
	}
	// Upgrading jump prevIndex=2 -> dist=9.5 (raw=0): LOD0 needs <= 9, intermediate LOD1 needs <= 18 -> upgrades to LOD1.
	sUpg := render3d.SelectLODCrossFade(mixed, 9.5, -1, 0.1, 0, 2)
	wantUpg := render3d.SelectLOD(mixed, 9.5, -1, 0.1, 2)
	if sUpg.PrimaryIndex != wantUpg || sUpg.PrimaryFade != 1 || sUpg.CrossFading() {
		t.Fatalf("multi-level upgrade prev=2 dist=9.5 = %+v, want single LOD %d", sUpg, wantUpg)
	}
	// Entering cross-fade level from coarser prevIndex=3 -> dist=45 enters LOD2->LOD3 cross-fade smoothly.
	sXF := render3d.SelectLODCrossFade(mixed, 45, -1, 0.1, 0, 3)
	if sXF.PrimaryIndex != 2 || sXF.SecondaryIndex != 3 || !(math.Abs(float64(sXF.PrimaryFade-0.5)) <= 1e-5) {
		t.Fatalf("upgrade into cross-fade band prev=3 dist=45 = %+v, want 2->3 50/50", sXF)
	}

	// Non-monotonic thresholds: levels[1] (MaxDistance=10) is ineligible at dist in [16, 20],
	// so both in-band and t>=1 must target eligible levels[2] instead of ineligible levels[1].
	nonMono := []render3d.LODLevel{
		{MeshID: 1, MaxDistance: 20},
		{MeshID: 2, MaxDistance: 10},
		{MeshID: 3, MaxDistance: 50},
	}
	sNM := render3d.SelectLODCrossFade(nonMono, 18, -1, 0, 0.2, -1)
	if sNM.PrimaryIndex != 0 || sNM.SecondaryIndex != 2 || !(math.Abs(float64(sNM.PrimaryFade-0.5)) <= 1e-5) {
		t.Fatalf("non-monotonic in-band dist=18 = %+v, want 0->2 50/50", sNM)
	}
	sNMEnd := render3d.SelectLODCrossFade(nonMono, 20, -1, 0, 0.2, -1)
	if sNMEnd.PrimaryIndex != 2 || sNMEnd.PrimaryFade != 1 || sNMEnd.CrossFading() {
		t.Fatalf("non-monotonic end dist=20 = %+v, want single eligible LOD2", sNMEnd)
	}

	// Sub-quantization t (< 0.5/65535 or > 1 - 0.5/65535) must not emit zero-pixel secondary draws.
	simple := []render3d.LODLevel{
		{MeshID: 1, MaxDistance: 20},
		{MeshID: 2},
	}
	// Band [16, 20] (width 4): dist = 16 + 4*1e-7 -> t = 1e-7 -> single LOD0 draw.
	if s := render3d.SelectLODCrossFade(simple, 16+4e-7, -1, 0, 0.2, -1); s.PrimaryIndex != 0 || s.PrimaryFade != 1 || s.CrossFading() {
		t.Fatalf("sub-quantization near-0 t = %+v, want single LOD0", s)
	}
	// dist = 20 - 4*1e-7 -> 1-t = 1e-7 -> single LOD1 draw.
	if s := render3d.SelectLODCrossFade(simple, 20-4e-7, -1, 0, 0.2, -1); s.PrimaryIndex != 1 || s.PrimaryFade != 1 || s.CrossFading() {
		t.Fatalf("sub-quantization near-1 t = %+v, want single LOD1", s)
	}
}

func TestQueueBuildLODCrossFadeAndVisibilityComposition(t *testing.T) {
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 18}, math3d.DegToRad(60), 1, 0.1, 200)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	vp := cam.ViewProj()

	bounds := math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: -0.5}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}}
	item := render3d.DrawItem{
		ID:          42,
		MeshID:      1,
		MaterialID:  5,
		PipelineID:  1,
		Blend:       render3d.BlendOpaque,
		WorldBounds: bounds,
		Transform:   math3d.Mat4Identity(),
		Triangles:   100,
		Vertices:    200,
		LODs: []render3d.LODLevel{
			{MeshID: 100, MaxDistance: 20, Triangles: 1000, Vertices: 600},
			{MeshID: 200, MaxDistance: 50, Triangles: 300, Vertices: 200},
			{MeshID: 300, Triangles: 80, Vertices: 60},
		},
	}

	// Default Queue (LODCrossFade == 0): discrete single draw.
	var qDiscrete render3d.Queue
	planDisc := qDiscrete.Build(vp, cam.Pos, []render3d.DrawItem{item})
	if len(planDisc.Opaque) != 1 || planDisc.Opaque[0].MeshID != 100 || planDisc.Opaque[0].Fade != 1 || planDisc.Opaque[0].InvertDither {
		t.Fatalf("discrete Queue.Build = %+v, want 1 draw LOD0 fade=1 invert=false", planDisc.Opaque)
	}

	// Cross-fading Queue (LODCrossFade == 0.2): dist=18 is midpoint of [16, 20] -> 2 draws.
	// Include one culled item behind camera to verify VisibleItems + CulledItems == TotalItems.
	culledBehind := item
	culledBehind.ID = 99
	culledBehind.WorldBounds = math3d.AABB{Min: math3d.Vec3{X: -0.5, Y: -0.5, Z: 50}, Max: math3d.Vec3{X: 0.5, Y: 0.5, Z: 51}}
	q := render3d.Queue{LODCrossFade: 0.2}
	plan := q.Build(vp, cam.Pos, []render3d.DrawItem{item, culledBehind})
	if len(plan.Opaque) != 2 {
		t.Fatalf("cross-fade Queue.Build opaque count = %d, want 2", len(plan.Opaque))
	}
	if plan.Stats.TotalItems != 2 || plan.Stats.VisibleItems != 1 || plan.Stats.CulledItems != 1 || plan.Stats.VisibleItems+plan.Stats.CulledItems != plan.Stats.TotalItems {
		t.Fatalf("cross-fade stats invariant violated: total=%d visible=%d culled=%d", plan.Stats.TotalItems, plan.Stats.VisibleItems, plan.Stats.CulledItems)
	}
	if plan.Stats.OpaqueDraws != 2 {
		t.Fatalf("cross-fade stats OpaqueDraws = %d, want 2", plan.Stats.OpaqueDraws)
	}
	d0, d1 := plan.Opaque[0], plan.Opaque[1]
	if d0.MeshID != 100 || d0.LODIndex != 0 || d0.InvertDither || !(math.Abs(float64(d0.Fade-0.5)) <= 1e-5) {
		t.Fatalf("primary cross-fade draw = %+v, want MeshID=100 LOD=0 Fade=0.5 Invert=false", d0)
	}
	if d1.MeshID != 200 || d1.LODIndex != 1 || !d1.InvertDither || !(math.Abs(float64(d1.Fade-0.5)) <= 1e-5) {
		t.Fatalf("secondary cross-fade draw = %+v, want MeshID=200 LOD=1 Fade=0.5 Invert=true", d1)
	}
	if plan.Stats.Triangles != 1300 || plan.Stats.Vertices != 800 {
		t.Fatalf("cross-fade stats tris=%d verts=%d, want 1300/800", plan.Stats.Triangles, plan.Stats.Vertices)
	}
	if !q.Visible(42) {
		t.Fatal("Queue.Visible(42) = false, want true")
	}

	// Outside band (dist=10): single draw.
	camNear := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 10}, math3d.DegToRad(60), 1, 0.1, 200)
	camNear.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	planNear := q.Build(camNear.ViewProj(), camNear.Pos, []render3d.DrawItem{item})
	if len(planNear.Opaque) != 1 || planNear.Opaque[0].MeshID != 100 || planNear.Opaque[0].Fade != 1 || planNear.Opaque[0].InvertDither {
		t.Fatalf("outside band plan = %+v, want 1 draw LOD0 fade=1", planNear.Opaque)
	}

	// Instancing must NOT batch InvertDither=false with InvertDither=true even if MeshID/Fade match.
	sameMeshItem := item
	sameMeshItem.LODs = []render3d.LODLevel{
		{MeshID: 100, MaxDistance: 20},
		{MeshID: 100, MaxDistance: 50},
	}
	planSame := q.Build(vp, cam.Pos, []render3d.DrawItem{sameMeshItem})
	if len(planSame.Opaque) != 2 || len(planSame.Batches) != 2 {
		t.Fatalf("same-mesh opposite InvertDither draws=%d batches=%d, want 2/2 (must not merge batches)", len(planSame.Opaque), len(planSame.Batches))
	}

	// Composition with VisibilityRange fade: dist=18 has VisibilityRange fade=0.6 in [15, 20] (End=23, EndMargin=5? Let's use End=20.5, EndMargin=5 -> (20.5-18)/5 = 0.5).
	visItem := item
	visItem.Visibility = render3d.VisibilityRange{
		End:       20.5,
		EndMargin: 5,
		Fade:      render3d.VisibilityFadeSelf,
	}
	planVis := q.Build(vp, cam.Pos, []render3d.DrawItem{visItem})
	if len(planVis.Opaque) != 2 {
		t.Fatalf("vis+crossfade opaque count = %d, want 2", len(planVis.Opaque))
	}
	// visFade = 0.5, LOD split = 0.5/0.5 -> draws get 0.25 (!invert) and 0.25 (invert).
	if !(math.Abs(float64(planVis.Opaque[0].Fade-0.25)) <= 1e-5) || planVis.Opaque[0].InvertDither {
		t.Fatalf("vis+crossfade draw0 = %+v, want Fade=0.25 Invert=false", planVis.Opaque[0])
	}
	if !(math.Abs(float64(planVis.Opaque[1].Fade-0.25)) <= 1e-5) || !planVis.Opaque[1].InvertDither {
		t.Fatalf("vis+crossfade draw1 = %+v, want Fade=0.25 Invert=true", planVis.Opaque[1])
	}

	// BuildWithLODViewProj uses lodViewProj for screen-ratio cross-fade.
	screenItem := item
	screenItem.LODs = []render3d.LODLevel{
		{MeshID: 100, MinScreenRatio: 0.2},
		{MeshID: 200},
	}
	// Camera zoomed in tightly (fov=15) vs full frame (fov=60):
	camFull := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 7}, math3d.DegToRad(60), 1, 0.1, 200)
	camFull.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camZoom := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 7}, math3d.DegToRad(15), 1, 0.1, 200)
	camZoom.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	fullRatio := render3d.ProjectScreenRatio(bounds, camFull.ViewProj())
	if fullRatio <= 0.2 || fullRatio >= 0.24 {
		// Pick a distance whose full-frame ratio sits right inside [0.2, 0.24].
		for z := float32(3); z < 30; z += 0.2 {
			camFull.Pos = math3d.Vec3{Z: z}
			camFull.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			camZoom.Pos = math3d.Vec3{Z: z}
			camZoom.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
			if r := render3d.ProjectScreenRatio(bounds, camFull.ViewProj()); r > 0.205 && r < 0.235 {
				break
			}
		}
	}
	planRegion := q.BuildWithLODViewProj(camZoom.ViewProj(), camFull.ViewProj(), camFull.Pos, []render3d.DrawItem{screenItem}, nil)
	if len(planRegion.Opaque) != 2 {
		t.Fatalf("BuildWithLODViewProj inside full-frame band got %d draws, want 2", len(planRegion.Opaque))
	}

	// Underflow guard: if VisibilityRange fade * PrimaryFade underflows to 0 in float32,
	// primary draw must not be emitted with Fade == 0 (which would encode as opaque 0).
	underflowItem := item
	underflowItem.Visibility = render3d.VisibilityRange{
		End:       18 + 1e-6,
		EndMargin: 1e38,
		Fade:      render3d.VisibilityFadeSelf,
	}
	planUF := q.Build(vp, cam.Pos, []render3d.DrawItem{underflowItem})
	for _, rd := range planUF.Opaque {
		if !(rd.Fade > 0) {
			t.Fatalf("underflow emitted draw with non-positive Fade=%v: %+v", rd.Fade, rd)
		}
	}

	// Steady-state zero allocations when cross-fading.
	items := []render3d.DrawItem{item}
	q.Build(vp, cam.Pos, items)
	q.Build(vp, cam.Pos, items)
	if allocs := testing.AllocsPerRun(50, func() { q.Build(vp, cam.Pos, items) }); allocs != 0 {
		t.Fatalf("steady-state Queue.Build cross-fade allocs = %v, want 0", allocs)
	}
}

func TestBayerDitherComplementaryPartitionExhaustive(t *testing.T) {
	// Boundary values: fade=0 discards all 16 cells, fade=1 keeps all 16 cells for both normal & inverted.
	for _, invert := range []bool{false, true} {
		kept0, kept1 := 0, 0
		for y := range 4 {
			for x := range 4 {
				if render3d.VisibilityDitherKeepInverted(0, invert, x, y) {
					kept0++
				}
				if render3d.VisibilityDitherKeepInverted(1, invert, x, y) {
					kept1++
				}
			}
		}
		if kept0 != 0 || kept1 != 16 {
			t.Fatalf("invert=%v: kept(0)=%d kept(1)=%d, want 0/16", invert, kept0, kept1)
		}
	}

	// Build an exhaustive sweep of t in (0, 1): multiples of 1/16, exact Bayer thresholds (2k+1)/32,
	// exact half-integer u16 quantization points, and extreme near-0 / near-1 values.
	var ts []float32
	for k := 1; k < 16; k++ {
		ts = append(ts, float32(k)/16.0)
	}
	for k := 0; k < 16; k++ {
		ts = append(ts, (float32(k)+0.5)/16.0)
	}
	for k := 1; k < 64; k++ {
		ts = append(ts, float32(k)/64.0)
	}
	ts = append(ts,
		math.Nextafter32(0, 1),
		1e-7, 1e-5, 1.0/65535.0,
		float32(0.031242817640304565), // upper Bayer cell 15 regression case
		float32(0.4687494933605194),   // upper Bayer cell 8 regression case
		float32(2047.5/65535.0),
		float32(30719.5/65535.0),
		float32(32767.5/65535.0),
		float32(34815.5/65535.0),
		float32(63487.5/65535.0),
		1.0-1.0/65535.0, 1.0-1e-5, 1.0-1e-7,
		math.Nextafter32(1, 0),
	)
	// Sweep +/-32 ULPs around every single 4x4 Bayer threshold (2k+1)/32 to catch
	// any float32 rounding gap between primary (1-t) and secondary (t) encoding.
	for k := 0; k < 16; k++ {
		center := (float32(k) + 0.5) / 16.0
		lo, hi := center, center
		for step := 0; step < 32; step++ {
			lo = math.Nextafter32(lo, 0)
			hi = math.Nextafter32(hi, 1)
			ts = append(ts, lo, hi)
		}
	}

	// Simulate exact WGSL visibility_dither_discard evaluation from PBRDrawUniform.Encode bits.
	wgslKept := func(fade float32, invert bool, x, y int) bool {
		u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3One()})
		u.Fade = fade
		u.InvertDither = invert
		var buf [render3d.PBRDrawUniformSize]byte
		u.Encode(buf[:])
		visY := binary.LittleEndian.Uint32(buf[180:184])
		visDissolve := visY & 65535
		if visDissolve == 0 {
			return true
		}
		thresh := render3d.VisibilityDitherThreshold(x, y)
		if (visY & 0x80000000) != 0 {
			cutoff := float32(1.0) - float32(65535-visDissolve)/65535.0
			return !(thresh < cutoff)
		}
		visFade := float32(1.0) - float32(visDissolve)/65535.0
		return !(visFade <= thresh)
	}

	for _, tv := range ts {
		fadeA := float32(1) - tv
		fadeB := tv
		var cpuA, cpuB, gpuA, gpuB int
		for y := range 4 {
			for x := range 4 {
				// CPU helper exact partition.
				ka := render3d.VisibilityDitherKeepInverted(fadeA, false, x, y)
				kb := render3d.VisibilityDitherKeepInverted(fadeB, true, x, y)
				if ka == kb {
					t.Fatalf("CPU Bayer partition violated at t=%v (%d,%d): keepA=%v keepB=%v", tv, x, y, ka, kb)
				}
				if ka {
					cpuA++
				} else {
					cpuB++
				}

				// Quantized WGSL uniform exact partition.
				ga := wgslKept(fadeA, false, x, y)
				gb := wgslKept(fadeB, true, x, y)
				if ga == gb {
					t.Fatalf("WGSL quantized Bayer partition violated at t=%v (%d,%d): keepA=%v keepB=%v", tv, x, y, ga, gb)
				}
				if ga {
					gpuA++
				} else {
					gpuB++
				}
			}
		}
		if cpuA+cpuB != 16 || gpuA+gpuB != 16 {
			t.Fatalf("t=%v total pixels cpu=%d+%d gpu=%d+%d, want 16", tv, cpuA, cpuB, gpuA, gpuB)
		}
	}

	// VisibilityRange composition: v * (1-t) (!invert) and v * t (invert) must NEVER overlap for any v in (0, 1) and t in (0, 1).
	for _, v := range []float32{0.05, 0.25, 0.5, 0.75, 0.99} {
		for _, tv := range []float32{float32(0.031242817640304565), 0.25, float32(0.4687494933605194), 0.5, 0.75} {
			keptA, keptB := 0, 0
			for y := range 4 {
				for x := range 4 {
					ka := wgslKept(v*(1-tv), false, x, y)
					kb := wgslKept(v*tv, true, x, y)
					if ka && kb {
						t.Fatalf("VisibilityRange composition overlap at v=%v t=%v (%d,%d)", v, tv, x, y)
					}
					if ka {
						keptA++
					}
					if kb {
						keptB++
					}
				}
			}
			if v == 0.25 || v == 0.5 || v == 0.75 {
				if tv == 0.25 || tv == 0.5 || tv == 0.75 {
					wantTotal := int(math.Round(16 * float64(v)))
					if keptA+keptB != wantTotal {
						t.Fatalf("VisibilityRange composition v=%v t=%v: kept=%d+%d=%d, want %d", v, tv, keptA, keptB, keptA+keptB, wantTotal)
					}
				}
			}
		}
	}
}

func TestPBRDrawUniformAndMaterialUniformsInvertDitherEncoding(t *testing.T) {
	u := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3One()})
	u.Fade = 0.5
	u.AlphaHash = true
	u.Triplanar = true
	u.ObjectID = 0xabcdef
	u.DepthLayer = 2

	var bufNormal, bufInvert [render3d.PBRDrawUniformSize]byte
	u.Encode(bufNormal[:])
	visNormal := binary.LittleEndian.Uint32(bufNormal[180:184])
	if visNormal&(1<<31) != 0 {
		t.Fatalf("InvertDither=false set bit 31: 0x%x", visNormal)
	}

	u.InvertDither = true
	u.Encode(bufInvert[:])
	visInvert := binary.LittleEndian.Uint32(bufInvert[180:184])
	if visInvert&(1<<31) == 0 {
		t.Fatalf("InvertDither=true did not set bit 31: 0x%x", visInvert)
	}
	if visInvert&(1<<16) == 0 || visInvert&(1<<17) == 0 {
		t.Fatalf("InvertDither=true clobbered AlphaHash/Triplanar bits: 0x%x", visInvert)
	}
	if (visNormal&0xffff)+(visInvert&0xffff) != 65535 {
		t.Fatalf("complementary dissolve sum = %d + %d, want 65535", visNormal&0xffff, visInvert&0xffff)
	}
	if binary.LittleEndian.Uint32(bufInvert[184:188]) != 0xabcdef {
		t.Fatalf("InvertDither=true clobbered ObjectID")
	}

	// When Fade == 1 or Fade == 0 (no dissolve), bit 31 must NOT be set even if InvertDither is true.
	for _, f := range []float32{0, 1} {
		uSolid := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{BaseColor: math3d.Vec3One()})
		uSolid.Fade = f
		uSolid.InvertDither = true
		var b [render3d.PBRDrawUniformSize]byte
		uSolid.Encode(b[:])
		if got := binary.LittleEndian.Uint32(b[180:184]); got != 0 {
			t.Fatalf("PBRDrawUniform Fade=%v InvertDither=true visibility.y = 0x%x, want 0", f, got)
		}
	}

	// MaterialUniforms encoding preserves bit-identical output when InvertDither=false and sets bit 31 when true.
	mat := render3d.DefaultMaterial()
	mat.VisibilityFade = 0.25
	var mBufNorm, mBufInv [render3d.MaterialUniformSize]byte
	mu := mat.Uniforms()
	mu.Encode(mBufNorm[:])
	mVisNorm := binary.LittleEndian.Uint32(mBufNorm[68:72])
	if mVisNorm&(1<<31) != 0 || mVisNorm == 0 {
		t.Fatalf("MaterialUniforms InvertDither=false visibility.y = 0x%x", mVisNorm)
	}
	mat.InvertDither = true
	muInv := mat.Uniforms()
	if !muInv.InvertDither {
		t.Fatal("Material.Uniforms() did not propagate InvertDither")
	}
	muInv.Encode(mBufInv[:])
	mVisInv := binary.LittleEndian.Uint32(mBufInv[68:72])
	if mVisInv&(1<<31) == 0 || (mVisInv&0xffff) == 0 {
		t.Fatalf("MaterialUniforms InvertDither=true visibility.y = 0x%x", mVisInv)
	}

	// Compile-check all updated WGSL shaders (including IBL, shadow, CSM, local shadow, spot atlas, clustered).
	for _, tc := range []struct {
		name string
		src  string
	}{
		{"LitPBRWGSL", render3d.LitPBRWGSL},
		{"LitPBRColoredWGSL", render3d.LitPBRColoredWGSL},
		{"LitPBRShadowWGSL", render3d.LitPBRShadowWGSL},
		{"LitPBRCSMWGSL", render3d.LitPBRCSMWGSL},
		{"LitPBRSpotShadowWGSL", render3d.LitPBRSpotShadowWGSL},
		{"LitPBRPointShadowWGSL", render3d.LitPBRPointShadowWGSL},
		{"LitPBRSpotShadowAtlasWGSL", render3d.LitPBRSpotShadowAtlasWGSL},
		{"ClusteredLitWGSL", render3d.ClusteredLitWGSL},
		{"MaterialWGSL", render3d.MaterialWGSL},
		{"ExtendedMaterialWGSL", render3d.ExtendedMaterialWGSL},
		{"MaterialIBLWGSL", render3d.MaterialIBLWGSL},
		{"MaterialIBLLinearWGSL", render3d.MaterialIBLLinearWGSL},
		{"PBRLightmapWGSL", render3d.PBRLightmapWGSL()},
	} {
		if _, err := gpu.CompileWGSL(tc.src); err != nil {
			t.Fatalf("CompileWGSL(%s): %v", tc.name, err)
		}
	}
}

func TestGPUBayerLODCrossFadeStandardAndReversedZ(t *testing.T) {
	const w, h = 64, 64

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1.5, Y: -1.5, Z: 0},
			{X: 1.5, Y: -1.5, Z: 0},
			{X: 1.5, Y: 1.5, Z: 0},
			{X: -1.5, Y: 1.5, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}

	for _, revZ := range []bool{false, true} {
		name := "StandardZ"
		if revZ {
			name = "ReversedZ"
		}
		t.Run(name, func(t *testing.T) {
			sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
			defer sr.Close()
			dev := sr.Device()

			cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3, 1, 0.1, 20)
			cam.Projection.ReversedZ = revZ
			cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

			camBuf, err := render3d.NewCameraBuffer(nil, dev)
			if err != nil {
				t.Fatalf("NewCameraBuffer: %v", err)
			}
			defer camBuf.Close()
			camBuf.WriteCamera(cam)

			rig := render3d.LightRig{
				Ambient: render3d.AmbientLight{Color: math3d.Vec3One(), Intensity: 1},
			}
			lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
			if err != nil {
				t.Fatalf("NewLightBuffer: %v", err)
			}
			defer lightBuf.Close()

			gpuQuad, err := render3d.UploadMesh(nil, dev, quad, render3d.MeshUpload{Label: "xfade_quad"})
			if err != nil {
				t.Fatalf("UploadMesh: %v", err)
			}
			defer gpuQuad.Close()

			uRed := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
				BaseColor: math3d.Vec3{X: 1, Y: 0, Z: 0},
				Roughness: 1,
			})
			dRed, err := render3d.NewPBRDrawBuffer(nil, dev, nil, uRed, false)
			if err != nil {
				t.Fatalf("NewPBRDrawBuffer red: %v", err)
			}
			defer dRed.Close()

			uBlue := render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
				BaseColor: math3d.Vec3{X: 0, Y: 0, Z: 1},
				Roughness: 1,
			})
			dBlue, err := render3d.NewPBRDrawBuffer(nil, dev, dRed.Layout(), uBlue, false)
			if err != nil {
				t.Fatalf("NewPBRDrawBuffer blue: %v", err)
			}
			defer dBlue.Close()

			mod, err := gpu.CompileWGSL(render3d.LitPBRWGSL)
			if err != nil {
				t.Fatalf("CompileWGSL: %v", err)
			}
			depthCmp := gpu.CompareLess
			clearDepth := float32(1)
			if revZ {
				depthCmp = gpu.CompareGreater
				clearDepth = 0
			}
			pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
				Label:         "xfade_lit_" + name,
				Layouts:       []*gpu.BindGroupLayout{camBuf.Layout(), lightBuf.Layout(), dRed.Layout()},
				Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
				Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
				VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
				Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullBack},
				DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: depthCmp},
				Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
			})
			if err != nil {
				t.Fatalf("CreatePipeline: %v", err)
			}
			defer pipe.Close()

			for _, tv := range []float32{1.0 / 16.0, 0.25, 0.5, 0.75, 15.0 / 16.0} {
				uRed.Fade = 1 - tv
				uRed.InvertDither = false
				dRed.Write(dev, uRed)

				uBlue.Fade = tv
				uBlue.InvertDither = true
				dBlue.Write(dev, uBlue)

				enc := dev.BeginEncoder()
				pass := enc.BeginRenderPass(gpu.RenderPassDesc{
					// Bright green background so any hole shows up immediately!
					ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x00ff00)}},
					DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: clearDepth},
				})
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
				pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
				pass.SetBindGroup(render3d.PBRDrawGroup, dRed.BindGroup())
				gpuQuad.Draw(pass)
				pass.SetBindGroup(render3d.PBRDrawGroup, dBlue.BindGroup())
				gpuQuad.Draw(pass)
				pass.End()
				dev.Submit(enc.Finish())
				sr.WaitIdle()
				if err := sr.LastError(); err != nil {
					t.Fatalf("t=%v software renderer: %v", tv, err)
				}

				img := sr.Image()
				var redCount, blueCount, greenHoles int
				// Sample central 32x32 region (exact 8x8 grid of 4x4 Bayer cells = 1024 pixels).
				for y := 16; y < 48; y++ {
					for x := 16; x < 48; x++ {
						c := img.RGBAAt(x, y)
						if c.G > 100 {
							greenHoles++
							continue
						}
						isRed := c.R > 180 && c.B < 40
						isBlue := c.B > 180 && c.R < 40
						if isRed {
							redCount++
							if !render3d.VisibilityDitherKeepInverted(1-tv, false, x, y) {
								t.Errorf("%s t=%v (%d,%d): got red, want blue", name, tv, x, y)
							}
						} else if isBlue {
							blueCount++
							if !render3d.VisibilityDitherKeepInverted(tv, true, x, y) {
								t.Errorf("%s t=%v (%d,%d): got blue, want red", name, tv, x, y)
							}
						} else {
							t.Fatalf("%s t=%v (%d,%d): unexpected pixel %v", name, tv, x, y, c)
						}
					}
				}
				if greenHoles != 0 {
					t.Fatalf("%s t=%v: detected %d green background holes (red=%d blue=%d), want 0", name, tv, greenHoles, redCount, blueCount)
				}
				const total = 32 * 32
				wantBlue := int(math.Round(float64(total) * float64(tv)))
				wantRed := total - wantBlue
				if redCount != wantRed || blueCount != wantBlue {
					t.Fatalf("%s t=%v: red=%d blue=%d, want %d/%d", name, tv, redCount, blueCount, wantRed, wantBlue)
				}
			}
		})
	}
}

func TestGPUMaterialPipelineBayerCrossFadeZeroHoles(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	defer defaults.Close()

	matRed := render3d.DefaultMaterial()
	matRed.BaseColorFactor = [4]float32{0, 0, 0, 1}
	matRed.EmissiveFactor = [3]float32{1, 0, 0}
	matRed.VisibilityFade = 0.75
	matRed.InvertDither = false
	gpuMatRed, err := render3d.NewGPUMaterial(nil, dev, defaults, matRed, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUMaterial red: %v", err)
	}
	defer gpuMatRed.Close()

	matBlue := render3d.DefaultMaterial()
	matBlue.BaseColorFactor = [4]float32{0, 0, 0, 1}
	matBlue.EmissiveFactor = [3]float32{0, 0, 1}
	matBlue.VisibilityFade = 0.25
	matBlue.InvertDither = true
	gpuMatBlue, err := render3d.NewGPUMaterial(nil, dev, defaults, matBlue, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUMaterial blue: %v", err)
	}
	defer gpuMatBlue.Close()

	pipe, err := render3d.NewMaterialPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), render3d.MaterialPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		AlphaMode:   render3d.AlphaOpaque,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewMaterialPipeline: %v", err)
	}
	defer pipe.Close()

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1.5, Y: -1.5, Z: 0}, {X: 1.5, Y: -1.5, Z: 0}, {X: 1.5, Y: 1.5, Z: 0}, {X: -1.5, Y: 1.5, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	gpuQuad, err := render3d.UploadMesh(nil, dev, quad, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer gpuQuad.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x00ff00)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	gpuMatRed.Bind(pass)
	gpuQuad.Draw(pass)
	gpuMatBlue.Bind(pass)
	gpuQuad.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	var redCount, blueCount, greenHoles int
	for y := 16; y < 48; y++ {
		for x := 16; x < 48; x++ {
			c := img.RGBAAt(x, y)
			if c.G > 100 {
				greenHoles++
			} else if c.R > 180 && c.B < 40 {
				redCount++
			} else if c.B > 180 && c.R < 40 {
				blueCount++
			}
		}
	}
	if greenHoles != 0 {
		t.Fatalf("MaterialPipeline cross-fade had %d green holes (red=%d blue=%d), want 0", greenHoles, redCount, blueCount)
	}
	if redCount != 768 || blueCount != 256 {
		t.Fatalf("MaterialPipeline 75/25 cross-fade got red=%d blue=%d, want 768/256", redCount, blueCount)
	}
}

func TestGPUMaterialIBLBayerCrossFadeZeroHoles(t *testing.T) {
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	env, err := render3d.GradientSkyHDRCubemap([3]float32{0.5, 0.5, 0.5}, [3]float32{0.5, 0.5, 0.5}, [3]float32{0.5, 0.5, 0.5}, 8)
	if err != nil {
		t.Fatalf("GradientSkyHDRCubemap: %v", err)
	}
	sh, err := render3d.ComputeIrradianceSHHDR(env)
	if err != nil {
		t.Fatalf("ComputeIrradianceSHHDR: %v", err)
	}
	pref, err := render3d.PrefilterEnvironmentHDR(env, render3d.PrefilterOptions{BaseSize: 8, MipLevels: 2, SampleCount: 16})
	if err != nil {
		t.Fatalf("PrefilterEnvironmentHDR: %v", err)
	}
	prefGPU, err := render3d.UploadCubemapHDR(nil, dev, pref, render3d.CubemapUpload{Label: "xfade-ibl-pref"})
	if err != nil {
		t.Fatalf("UploadCubemapHDR: %v", err)
	}
	defer prefGPU.Close()
	iblBuf, err := render3d.NewGPUIBLBuffer(nil, dev, prefGPU, render3d.NewIBLUniform(sh, prefGPU, 1.0), render3d.IBLBufferOptions{Label: "xfade-ibl"})
	if err != nil {
		t.Fatalf("NewGPUIBLBuffer: %v", err)
	}
	defer iblBuf.Close()

	defaults, err := render3d.NewMaterialDefaults(nil, dev, render3d.MaterialDefaultsOptions{})
	if err != nil {
		t.Fatalf("NewMaterialDefaults: %v", err)
	}
	defer defaults.Close()

	matRed := render3d.DefaultMaterial()
	matRed.BaseColorFactor = [4]float32{0, 0, 0, 1}
	matRed.EmissiveFactor = [3]float32{4, 0, 0}
	matRed.VisibilityFade = 0.75
	matRed.InvertDither = false
	gpuMatRed, err := render3d.NewGPUMaterial(nil, dev, defaults, matRed, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUMaterial red: %v", err)
	}
	defer gpuMatRed.Close()

	matBlue := render3d.DefaultMaterial()
	matBlue.BaseColorFactor = [4]float32{0, 0, 0, 1}
	matBlue.EmissiveFactor = [3]float32{0, 0, 4}
	matBlue.VisibilityFade = 0.25
	matBlue.InvertDither = true
	gpuMatBlue, err := render3d.NewGPUMaterial(nil, dev, defaults, matBlue, render3d.MaterialUpload{})
	if err != nil {
		t.Fatalf("NewGPUMaterial blue: %v", err)
	}
	defer gpuMatBlue.Close()

	pipe, err := render3d.NewMaterialIBLPipeline(nil, dev, camBuf.Layout(), defaults.Layout(), iblBuf.Layout(), render3d.MaterialIBLPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		AlphaMode:   render3d.AlphaOpaque,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewMaterialIBLPipeline: %v", err)
	}
	defer pipe.Close()

	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1.5, Y: -1.5, Z: 0}, {X: 1.5, Y: -1.5, Z: 0}, {X: 1.5, Y: 1.5, Z: 0}, {X: -1.5, Y: 1.5, Z: 0}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	gpuQuad, err := render3d.UploadMesh(nil, dev, quad, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer gpuQuad.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x00ff00)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(render3d.MaterialIBLGroup, iblBuf.BindGroup())
	gpuMatRed.Bind(pass)
	gpuQuad.Draw(pass)
	gpuMatBlue.Bind(pass)
	gpuQuad.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}

	img := sr.Image()
	var redCount, blueCount, greenHoles int
	for y := 16; y < 48; y++ {
		for x := 16; x < 48; x++ {
			c := img.RGBAAt(x, y)
			if c.G > 100 {
				greenHoles++
			} else if c.R > 150 && c.B < 40 {
				redCount++
			} else if c.B > 150 && c.R < 40 {
				blueCount++
			}
		}
	}
	if greenHoles != 0 {
		t.Fatalf("MaterialIBLPipeline cross-fade had %d green holes (red=%d blue=%d), want 0", greenHoles, redCount, blueCount)
	}
	if redCount != 768 || blueCount != 256 {
		t.Fatalf("MaterialIBLPipeline 75/25 cross-fade got red=%d blue=%d, want 768/256", redCount, blueCount)
	}
}
