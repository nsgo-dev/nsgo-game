package scenemodel

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"slices"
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

// TestSidecarUV2PartsSharingAMeshNeverReachSurfaceMapUV2 checks why the surface map UV2 buffers cached per GPU mesh (surfaceMapRendererState.uv2Bufs) cannot hand one part another's UV2: two boxes whose sidecar UV2 differ keep the shared box key and share one GPU mesh, and with a material reading UV set 1 they would read the cache, but as lightmapped parts they draw through the lightmap path, each with its own lightmap mesh, and never sync surface maps. Without the sidecar the same boxes do sync them.
func TestSidecarUV2PartsSharingAMeshNeverReachSurfaceMapUV2(t *testing.T) {
	const lmSize = 4
	var pngBuf bytes.Buffer
	rgbmImg, err := render3d.EncodeRGBMImage(make([]math3d.Vec3, lmSize*lmSize), lmSize, lmSize, 8)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(&pngBuf, rgbmImg); err != nil {
		t.Fatal(err)
	}
	box, err := PrimitiveMesh("box")
	if err != nil {
		t.Fatal(err)
	}
	halved := make([]math3d.Vec2, len(box.UVs))
	for i, uv := range box.UVs {
		halved[i] = uv.Scale(0.5)
	}
	leftUV2, err := render3d.EncodeUV2Buffer(box.UVs)
	if err != nil {
		t.Fatal(err)
	}
	rightUV2, err := render3d.EncodeUV2Buffer(halved)
	if err != nil {
		t.Fatal(err)
	}
	doc, err := sceneformat.Parse([]byte(`version: 4
layers:
  - name: world
    objects:
      - id: left
        mesh: box
        x: -1
        lightmap: {static: true}
      - id: right
        mesh: box
        x: 1
        lightmap: {static: true}
`))
	if err != nil {
		t.Fatal(err)
	}
	uv2Doc := func(buf string) render3d.LightmapUV2Doc {
		return render3d.LightmapUV2Doc{Source: render3d.LightmapUV2Bin, Buffer: buf, VertexCount: len(box.UVs)}
	}
	sidecar, err := render3d.EncodeLightmapSidecar(&render3d.LightmapSidecarDoc{
		Version:   render3d.LightmapSidecarVersion,
		SceneHash: sceneformat.LightmapSceneHash(doc),
		Atlases:   []render3d.LightmapAtlasDoc{{ID: "a0", Path: "scenes/boxes.lm.png", Width: lmSize, Height: lmSize, Encoding: "rgbm", RGBMMaxRange: 8}},
		Objects: []render3d.LightmapObjectDoc{
			{Object: "left", Atlas: "a0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1, UV2: uv2Doc("scenes/left.uv2.bin")},
			{Object: "right", Atlas: "a0", Scale: render3d.LightmapVec2{1, 1}, Intensity: 1, UV2: uv2Doc("scenes/right.uv2.bin")},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"scenes/boxes.lightmaps.yaml": {Data: sidecar},
		"scenes/boxes.lm.png":         {Data: pngBuf.Bytes()},
		"scenes/left.uv2.bin":         {Data: leftUV2},
		"scenes/right.uv2.bin":        {Data: rightUV2},
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 2, Z: 5}, math3d.DegToRad(60), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	// render builds the boxes, with the sidecar when scenePath names it, gives both a material whose maps read UV set 1 at two transforms, and prepares a frame; it returns the renderer and the boxes' part records.
	render := func(scenePath string) (*Renderer, []*partRecord) {
		t.Helper()
		built, err := BuildWith(doc, scene3d.NewNode("root"), NewAssets(fsys), BuildOptions{ScenePath: scenePath})
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range built.Drawables {
			// An alpha map keeps the material on the surface-map pipeline.
			d.Parts[0].Material.AlphaMap = &Texture{Image: image.NewNRGBA(image.Rect(0, 0, 1, 1))}
			d.Parts[0].Material.UVTexCoord = 1
			d.Parts[0].Material.SlotUVs.Normal.Transform.Offset[0] = 0.25
			d.Parts[0].Material.SlotUVs.Occlusion.Transform.Offset[0] = 0.5
			if !drawsSurfaceMaps(&d.Parts[0].Material) {
				t.Fatal("a material with an alpha map does not draw surface maps")
			}
		}
		sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{Label: "lm-uv2"})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		r.SetViewport(16, 16)
		if _, err := r.PrepareScene(cam); err != nil {
			t.Fatal(err)
		}
		var prs []*partRecord
		for slot := range r.handles {
			for i := range r.handles[slot].parts {
				prs = append(prs, &r.handles[slot].parts[i])
			}
		}
		if len(prs) != 2 {
			t.Fatalf("%d part records, want the two boxes'", len(prs))
		}
		return r, prs
	}

	r, prs := render("scenes/boxes.scene.yaml")
	a, b := prs[0], prs[1]
	if slices.Equal(a.part.Mesh.UV2s, b.part.Mesh.UV2s) || len(a.part.Mesh.UV2s) != len(box.UVs) {
		t.Fatal("the boxes do not carry their own sidecar UV2")
	}
	if a.meshSlot != b.meshSlot {
		t.Fatalf("the boxes draw from GPU meshes %d and %d, want the one shared box mesh", a.meshSlot, b.meshSlot)
	}
	if a.draw.lm == nil || b.draw.lm == nil || a.lmMesh == nil || a.lmMesh == b.lmMesh {
		t.Fatal("the boxes do not each draw through the lightmap path with a lightmap mesh of their own")
	}
	if st := r.surfaceMaps; st != nil && (len(st.uv2Bufs) != 0 || st.parts[a.part] != nil || st.parts[b.part] != nil) {
		t.Fatalf("lightmapped boxes synced surface maps: %d UV2 buffers", len(st.uv2Bufs))
	}

	r, prs = render("")
	if st := r.surfaceMaps; st == nil || st.parts[prs[0].part] == nil || st.parts[prs[1].part] == nil {
		t.Fatal("without the sidecar the boxes do not sync surface maps, so the check above shows nothing")
	}
}
