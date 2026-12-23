package scenemodel

import (
	"bytes"
	"fmt"
	"image/png"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestSceneLightmapWGSLBudgetAndCompile(t *testing.T) {
	const maxWGSLBytes = 65536
	for _, colored := range []bool{false, true} {
		for _, linear := range []bool{false, true} {
			for _, litDecals := range []bool{false, true} {
				name := fmt.Sprintf("colored=%v/linear=%v/decals=%v", colored, linear, litDecals)
				t.Run(name, func(t *testing.T) {
					src, err := sceneLightmapWGSL(colored, linear, litDecals)
					if err != nil {
						t.Fatalf("sceneLightmapWGSL: %v", err)
					}
					if len(src) >= maxWGSLBytes {
						t.Errorf("WGSL size = %d bytes, want < %d", len(src), maxWGSLBytes)
					}
					if _, err := gpu.CompileWGSL(src); err != nil {
						t.Errorf("CompileWGSL: %v", err)
					}
				})
			}
		}
	}
}

// TestLightmapDrawGroupsClosedWithRenderer checks that releaseHandle closes every lightmapped part's extended draw bind group (partDraw.lmDrawGroup), which it must do before it clears the handle's parts.
func TestLightmapDrawGroupsClosedWithRenderer(t *testing.T) {
	const lmSize = 4
	irr := make([]math3d.Vec3, lmSize*lmSize)
	for i := range irr {
		irr[i] = math3d.Vec3{X: 0.5, Y: 0.5, Z: 0.5}
	}
	rgbmImg, err := render3d.EncodeRGBMImage(irr, lmSize, lmSize, 8)
	if err != nil {
		t.Fatalf("EncodeRGBMImage: %v", err)
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, rgbmImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	planeMesh, err := PrimitiveMesh("plane")
	if err != nil {
		t.Fatalf("PrimitiveMesh(plane): %v", err)
	}
	uv2Bin, err := render3d.EncodeUV2Buffer(planeMesh.UVs)
	if err != nil {
		t.Fatalf("EncodeUV2Buffer: %v", err)
	}
	sceneYAML := `version: 4
layers:
  - name: world
    objects:
      - id: floor
        mesh: plane
        lightmap:
          static: true
`
	doc, err := sceneformat.Parse([]byte(sceneYAML))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	sidecarYAML, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases: []render3d.LightmapAtlasDoc{{
			ID: "atlas0", Path: "scenes/lm.lightmap_0.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8,
		}},
		Objects: []render3d.LightmapObjectDoc{{
			Object: "floor", Atlas: "atlas0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1,
			UV2: render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: "scenes/lm.uv2.bin", VertexCount: len(planeMesh.UVs)},
		}},
	})
	if err != nil {
		t.Fatalf("EncodeLightmapSidecar: %v", err)
	}
	fsys := fstest.MapFS{
		"scenes/lm.scene.yaml":     {Data: []byte(sceneYAML)},
		"scenes/lm.lightmaps.yaml": {Data: sidecarYAML},
		"scenes/lm.lightmap_0.png": {Data: pngBuf.Bytes()},
		"scenes/lm.uv2.bin":        {Data: uv2Bin},
	}
	built, err := BuildWith(doc, scene3d.NewNode("root"), NewAssets(fsys), BuildOptions{ScenePath: "scenes/lm.scene.yaml"})
	if err != nil {
		t.Fatalf("BuildWith: %v", err)
	}
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "lm-close"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	var groups []*gpu.BindGroup
	for slot := range r.handles {
		for i := range r.handles[slot].parts {
			if g := r.handles[slot].parts[i].draw.lmDrawGroup; g != nil {
				groups = append(groups, g)
			}
		}
	}
	if len(groups) == 0 {
		t.Fatal("no lightmapped part has a lightmap draw bind group")
	}
	if err := r.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	for i, g := range groups {
		if g.Valid() {
			t.Errorf("lightmap draw bind group %d still valid after Renderer.Close", i)
		}
	}
}
