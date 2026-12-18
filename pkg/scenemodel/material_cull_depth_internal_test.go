package scenemodel

import (
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestPipelineStateDecodesCullAndDepth(t *testing.T) {
	for _, tc := range []struct {
		id      int
		cull    gpu.CullMode
		write   bool
		compare gpu.CompareFunc
	}{
		{0, gpu.CullBack, true, gpu.CompareLess},
		{1, gpu.CullNone, true, gpu.CompareLess},
		{2, gpu.CullBack, false, gpu.CompareLess},
		{3, gpu.CullNone, false, gpu.CompareLess},
		{unlitPipeline, gpu.CullBack, true, gpu.CompareLess},
		{mirroredPipeline, gpu.CullBack, true, gpu.CompareLess},
		{cullFrontPipeline | 1, gpu.CullFront, true, gpu.CompareLess},
		{cullFrontPipeline | mirroredPipeline | 1, gpu.CullFront, true, gpu.CompareLess},
		{depthWriteFlippedPipeline, gpu.CullBack, false, gpu.CompareLess},
		{depthWriteFlippedPipeline | 2, gpu.CullBack, true, gpu.CompareLess},
		{noDepthTestPipeline, gpu.CullBack, true, gpu.CompareAlways},
		{noDepthTestPipeline | 2, gpu.CullBack, false, gpu.CompareAlways},
	} {
		cull, depth := pipelineState(tc.id, gpu.FormatDepth24Plus)
		if cull != tc.cull || depth.DepthWrite != tc.write || depth.DepthCompare != tc.compare || depth.Format != gpu.FormatDepth24Plus {
			t.Errorf("pipelineState(%d) = %v, %+v; want cull %v, write %v, compare %v", tc.id, cull, *depth, tc.cull, tc.write, tc.compare)
		}
	}
}

func TestLitAndSSRPipeIndexing(t *testing.T) {
	// Every lit PipelineID (0..pipelineIDs-1 with unlitPipeline==0) maps uniquely into [0, litPipelineIDs) with or without normalMapPipelineBit.
	seen := make(map[int]uint32)
	for id := uint32(0); id < pipelineIDs; id++ {
		if id&unlitPipeline != 0 {
			continue
		}
		idx := litPipeIndex(id)
		if idx < 0 || idx >= litPipelineIDs {
			t.Fatalf("litPipeIndex(%d) = %d out of [0, %d)", id, idx, litPipelineIDs)
		}
		if prev, dup := seen[idx]; dup {
			t.Fatalf("litPipeIndex(%d) collides with litPipeIndex(%d) at %d", id, prev, idx)
		}
		seen[idx] = id
		if withNM := litPipeIndex(id | normalMapPipelineBit); withNM != idx {
			t.Errorf("litPipeIndex(%d|normalMap) = %d, want %d", id, withNM, idx)
		}
		if withFeat := litPipeIndex(id | featurePipelineBit); withFeat != idx {
			t.Errorf("litPipeIndex(%d|feature) = %d, want %d", id, withFeat, idx)
		}
		if withAll := litPipeIndex(id | normalMapPipelineBit | coloredPipelineBit | toonPipelineBit | featurePipelineBit); withAll != idx {
			t.Errorf("litPipeIndex(%d|all) = %d, want %d", id, withAll, idx)
		}
		if g1, g2 := pipelineGroup(id), pipelineGroup(id|normalMapPipelineBit|coloredPipelineBit|toonPipelineBit|featurePipelineBit); g1 != g2 || g1 < 0 || g1 >= 16 {
			t.Errorf("pipelineGroup(%d) = %d / with flags %d, want equal in [0, 16)", id, g1, g2)
		}
	}
	if len(seen) != litPipelineIDs {
		t.Fatalf("litPipeIndex covered %d slots, want %d", len(seen), litPipelineIDs)
	}
	for _, tc := range []struct {
		id   uint32
		want int
	}{
		{0, 0},
		{1, 1},
		{cullFrontPipeline | 1, 2},
		{mirroredPipeline, 3},
		{mirroredPipeline | 1, 4},
		{mirroredPipeline | cullFrontPipeline | 1, 5},
		{mirroredPipeline | cullFrontPipeline | normalMapPipelineBit | 1, 5},
	} {
		if got := ssrNormalPipeIndex(tc.id); got != tc.want {
			t.Errorf("ssrNormalPipeIndex(%d) = %d, want %d", tc.id, got, tc.want)
		}
	}
}

// TestCullDepthPipelinesAreMadeOnFirstUse checks that NewRenderer makes only pipeline group 0, that a part whose material turns depth testing off gets its group's pipelines (and normal-mapped variants) on the first Prepare, that SetShading makes that group for unlit and auxiliary shadings too, and that Close releases every pipeline without leaks.
func TestCullDepthPipelinesAreMadeOnFirstUse(t *testing.T) {
	fsys := fstest.MapFS{
		"materials/xray.material.yaml": {Data: []byte("type: material\nversion: 1\nname: XRay\ndepth: {test: false}\n")},
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: level
    objects:
      - id: cam
        posZ: 6
        camera:
          current: true
      - id: plain
        mesh: box
      - id: xray
        x: 1
        mesh: box
        material: materials/xray.material.yaml
`))
	if err != nil {
		t.Fatal(err)
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(64, 48, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })
	for id := 8; id < pipelineIDs; id++ {
		if r.pipes[ShadingLit][id] != nil {
			t.Fatalf("NewRenderer made pipeline %d before any part used it", id)
		}
	}
	for idx := 4; idx < litPipelineIDs; idx++ {
		if r.normalPipes[idx] != nil {
			t.Fatalf("NewRenderer made normal pipeline %d before any part used it", idx)
		}
	}

	ids := preparedPipelines(t, r, built)
	if ids["plain"] != 0 || ids["xray"] != noDepthTestPipeline {
		t.Fatalf("pipelines = %v, want plain on 0 and xray on %d", ids, noDepthTestPipeline)
	}
	wantGroup := pipelineGroup(noDepthTestPipeline)
	for id := uint32(0); id < pipelineIDs; id++ {
		made := r.pipes[ShadingLit][id] != nil
		if want := (id&unlitPipeline == 0) && (pipelineGroup(id) == 0 || pipelineGroup(id) == wantGroup); made != want {
			t.Errorf("lit pipeline %d made = %v, want %v", id, made, want)
		}
	}
	if r.normalPipes[litPipeIndex(noDepthTestPipeline)] != nil {
		t.Fatal("Prepare created the normal-mapped pipeline eagerly when no normal-mapped part was prepared")
	}
	for _, s := range []Shading{ShadingUnlit, ShadingDepth, ShadingNormal, ShadingObjectID} {
		if err := r.SetShading(s); err != nil {
			t.Fatalf("SetShading(%s): %v", s, err)
		}
		if r.pipes[s][noDepthTestPipeline] == nil {
			t.Fatalf("SetShading(%s) left the last plan's depth-test-off part without a pipeline", s)
		}
	}
	// Snapshot lazily allocated pipelines and confirm Close releases all of them.
	var live []*gpu.Pipeline
	for _, set := range r.pipes {
		for _, p := range set {
			if p != nil {
				live = append(live, p)
			}
		}
	}
	for _, p := range r.normalPipes {
		if p != nil {
			live = append(live, p)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for i, p := range live {
		if p.Valid() {
			t.Errorf("pipeline %d still valid after Renderer.Close", i)
		}
	}
}
