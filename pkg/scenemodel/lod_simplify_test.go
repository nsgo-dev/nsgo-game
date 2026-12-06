package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/game/pkg/gametest"
	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// makeSubdividedUVSphere builds a UV sphere of radius 0.5 with a split longitude UV seam (u=0/u=1).
func makeSubdividedUVSphere(segs, rings int) render3d.Mesh {
	var m render3d.Mesh
	stride := segs + 1
	radii := make([]float32, rings+1)
	for row := 0; row <= rings; row++ {
		phi := math.Pi * float64(row) / float64(rings)
		s, c := float32(math.Sin(phi)), float32(math.Cos(phi))
		rad := 0.5 * s
		if rad < 1e-6 {
			rad, s = 0, 0
		}
		radii[row] = rad
		y := 0.5 * c
		v := float32(row) / float32(rings)
		for i := 0; i <= segs; i++ {
			a := 2 * math.Pi * float64(i) / float64(segs)
			sinA, cosA := float32(math.Sin(a)), float32(math.Cos(a))
			if i == segs {
				sinA, cosA = 0, 1
			}
			m.Positions = append(m.Positions, math3d.Vec3{X: rad * sinA, Y: y, Z: rad * cosA})
			m.Normals = append(m.Normals, math3d.Vec3{X: s * sinA, Y: c, Z: s * cosA}.Norm())
			m.UVs = append(m.UVs, math3d.Vec2{X: float32(i) / float32(segs), Y: v})
		}
	}
	for row := 0; row < rings; row++ {
		for i := 0; i < segs; i++ {
			a := uint32(row*stride + i)
			d := uint32(row*stride + i + 1)
			c := uint32((row+1)*stride + i + 1)
			bl := uint32((row+1)*stride + i)
			if radii[row] != 0 {
				m.Indices = append(m.Indices, a, bl, d)
			}
			if radii[row+1] != 0 {
				m.Indices = append(m.Indices, d, bl, c)
			}
		}
	}
	return m
}

// lodCheckerTexturePNG builds a crisp 32x32 sRGB texture with distinct left/right seam bands and bold checkerboard tiles so seam tearing or silhouette collapse is immediately visible.
func lodCheckerTexturePNG(t *testing.T) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	for y := range 32 {
		for x := range 32 {
			cell := (x/4 + y/4) % 2
			var c color.NRGBA
			if x < 16 {
				if cell == 0 {
					c = color.NRGBA{R: 235, G: 165, B: 55, A: 255}
				} else {
					c = color.NRGBA{R: 50, G: 85, B: 145, A: 255}
				}
			} else {
				if cell == 0 {
					c = color.NRGBA{R: 225, G: 95, B: 70, A: 255}
				} else {
					c = color.NRGBA{R: 45, G: 130, B: 95, A: 255}
				}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// texturedSphereGLB encodes a deterministic single-node textured GLB holding m with baseColorTexture pngData.
func texturedSphereGLB(t *testing.T, m render3d.Mesh, pngData []byte) []byte {
	t.Helper()
	var bin bytes.Buffer
	type bv struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
		Target     int `json:"target,omitempty"`
	}
	var views []bv
	addView := func(data []byte, target int) int {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
		views = append(views, bv{ByteOffset: bin.Len(), ByteLength: len(data), Target: target})
		bin.Write(data)
		return len(views) - 1
	}
	packVec3 := func(vs []math3d.Vec3) ([]byte, [3]float32, [3]float32) {
		minP := [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
		maxP := [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
		out := make([]byte, len(vs)*12)
		for i, v := range vs {
			for k, c := range [3]float32{v.X, v.Y, v.Z} {
				minP[k], maxP[k] = min(minP[k], c), max(maxP[k], c)
			}
			binary.LittleEndian.PutUint32(out[i*12+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(out[i*12+4:], math.Float32bits(v.Y))
			binary.LittleEndian.PutUint32(out[i*12+8:], math.Float32bits(v.Z))
		}
		return out, minP, maxP
	}
	packVec2 := func(vs []math3d.Vec2) []byte {
		out := make([]byte, len(vs)*8)
		for i, v := range vs {
			binary.LittleEndian.PutUint32(out[i*8+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(out[i*8+4:], math.Float32bits(v.Y))
		}
		return out
	}
	posBytes, minP, maxP := packVec3(m.Positions)
	nrmBytes, _, _ := packVec3(m.Normals)
	uvBytes := packVec2(m.UVs)
	idxBytes := make([]byte, len(m.Indices)*4)
	for i, idx := range m.Indices {
		binary.LittleEndian.PutUint32(idxBytes[i*4:], idx)
	}
	posView := addView(posBytes, 34962)
	nrmView := addView(nrmBytes, 34962)
	uvView := addView(uvBytes, 34962)
	idxView := addView(idxBytes, 34963)
	imgView := addView(pngData, 0)
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"name": "Statue", "mesh": 0}},
		"meshes":      []any{map[string]any{"name": "StatueMesh", "primitives": []any{map[string]any{"attributes": map[string]int{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2}, "indices": 3, "material": 0}}}},
		"materials":   []any{map[string]any{"name": "Globe", "pbrMetallicRoughness": map[string]any{"baseColorTexture": map[string]int{"index": 0}, "metallicFactor": 0, "roughnessFactor": 0.85}}},
		"textures":    []any{map[string]any{"source": 0, "sampler": 0}},
		"samplers":    []any{map[string]any{"magFilter": 9728, "minFilter": 9728}},
		"images":      []any{map[string]any{"bufferView": imgView, "mimeType": "image/png"}},
		"buffers":     []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": views,
		"accessors": []any{
			map[string]any{"bufferView": posView, "componentType": 5126, "count": len(m.Positions), "type": "VEC3", "min": minP[:], "max": maxP[:]},
			map[string]any{"bufferView": nrmView, "componentType": 5126, "count": len(m.Normals), "type": "VEC3"},
			map[string]any{"bufferView": uvView, "componentType": 5126, "count": len(m.UVs), "type": "VEC2"},
			map[string]any{"bufferView": idxView, "componentType": 5125, "count": len(m.Indices), "type": "SCALAR"},
		},
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	var glb bytes.Buffer
	totalLen := 12 + 8 + len(jsonBytes) + 8 + bin.Len()
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x46546C67))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(2))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(totalLen))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(len(jsonBytes)))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x4E4F534A))
	glb.Write(jsonBytes)
	_ = binary.Write(&glb, binary.LittleEndian, uint32(bin.Len()))
	_ = binary.Write(&glb, binary.LittleEndian, uint32(0x004E4942))
	glb.Write(bin.Bytes())
	return glb.Bytes()
}

// TestSidecarRatioLODsAndOccluder verifies that scenemodel.Build generates simplified LODs from
// *.import.yaml ratio entries for whole models, modelNode, and modelMesh, populates DrawItem.LODs
// with matching triangle counts, and builds model occluder geometry from the coarsest generated LOD.
func TestSidecarRatioLODsAndOccluder(t *testing.T) {
	sphere := makeSubdividedUVSphere(48, 32)
	srcTris := uint32(len(sphere.Indices) / 3)
	glb := texturedSphereGLB(t, sphere, lodCheckerTexturePNG(t))
	sidecar := []byte(`version: 2
model:
  lods:
    - minScreenRatio: 0.3
    - ratio: 0.25
      minScreenRatio: 0.08
    - ratio: 0.05
`)
	fsys := fstest.MapFS{
		"models/statue.glb":             {Data: glb},
		"models/statue.glb.import.yaml": {Data: sidecar},
	}
	assets := scenemodel.NewAssets(fsys)

	for _, tc := range []struct {
		name string
		obj  sceneformat.ObjectDoc
	}{
		{
			name: "whole model",
			obj:  sceneformat.ObjectDoc{ID: "statue", Model: "models/statue.glb", Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel}},
		},
		{
			name: "modelNode",
			obj:  sceneformat.ObjectDoc{ID: "statue_node", Model: "models/statue.glb", ModelNode: "Statue", Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel}},
		},
		{
			name: "modelMesh",
			obj:  sceneformat.ObjectDoc{ID: "statue_mesh", Model: "models/statue.glb", ModelMesh: "StatueMesh", Occluder: &sceneformat.OccluderDoc{Mode: sceneformat.OccluderModel}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{tc.obj},
				}},
			}
			built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			items := built.AppendDrawItems(nil)
			if len(items) != 1 {
				t.Fatalf("len(DrawItems) = %d, want 1", len(items))
			}
			lods := items[0].LODs
			if len(lods) != 3 {
				t.Fatalf("len(DrawItem.LODs) = %d, want 3", len(lods))
			}
			if lods[0].Triangles != srcTris {
				t.Errorf("LOD 0 triangles = %d, want %d", lods[0].Triangles, srcTris)
			}
			want1 := float64(srcTris) * 0.25
			if math.Abs(float64(lods[1].Triangles)-want1)/want1 > 0.03 {
				t.Errorf("LOD 1 triangles = %d, want ~%.0f", lods[1].Triangles, want1)
			}
			want2 := float64(srcTris) * 0.05
			if math.Abs(float64(lods[2].Triangles)-want2)/want2 > 0.03 {
				t.Errorf("LOD 2 triangles = %d, want ~%.0f", lods[2].Triangles, want2)
			}
			if lods[0].MinScreenRatio != 0.3 || lods[1].MinScreenRatio != 0.08 || lods[2].MinScreenRatio != 0 {
				t.Errorf("LOD thresholds = (%v, %v, %v), want (0.3, 0.08, 0)", lods[0].MinScreenRatio, lods[1].MinScreenRatio, lods[2].MinScreenRatio)
			}
			if lods[0].MeshID == lods[1].MeshID || lods[1].MeshID == lods[2].MeshID || lods[0].MeshID == lods[2].MeshID {
				t.Errorf("LOD MeshIDs must be distinct, got (%d, %d, %d)", lods[0].MeshID, lods[1].MeshID, lods[2].MeshID)
			}
			// Occluder geometry must use the coarsest generated LOD level.
			occs := built.AppendOccluders(nil)
			if len(occs) != 1 {
				t.Fatalf("len(Occluders) = %d, want 1", len(occs))
			}
			occTris := uint32(len(occs[0].Indices) / 3)
			if occTris != lods[2].Triangles {
				t.Errorf("occluder triangles = %d, want coarsest generated LOD %d", occTris, lods[2].Triangles)
			}
		})
	}
}

// TestSidecarRatioLODGoldenRenders renders a textured subdivided UV sphere through scenemodel.Renderer
// on NSGo's software GPU at three camera distances forcing LOD 0, ratio: 0.25, and ratio: 0.05,
// verifying active LOD switching, triangle stats, intact texture seams, silhouette, and golden PNGs.
// UPDATE_GOLDEN=1 rewrites the references.
func TestSidecarRatioLODGoldenRenders(t *testing.T) {
	sphere := makeSubdividedUVSphere(48, 32)
	glb := texturedSphereGLB(t, sphere, lodCheckerTexturePNG(t))
	// Thresholds keep all three LODs large enough in the 160x120 viewport to inspect seams and silhouette clearly.
	sidecar := []byte(`version: 2
model:
  lods:
    - minScreenRatio: 0.92
    - ratio: 0.25
      minScreenRatio: 0.72
    - ratio: 0.05
`)
	fsys := fstest.MapFS{
		"models/globe.glb":             {Data: glb},
		"models/globe.glb.import.yaml": {Data: sidecar},
	}
	assets := scenemodel.NewAssets(fsys)
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				// Rotate slightly so the longitude UV seam (at +Z) faces the camera directly.
				{ID: "globe", Model: "models/globe.glb", RotY: 0.2},
			},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	items := built.AppendDrawItems(nil)
	if len(items) != 1 || len(items[0].LODs) != 3 {
		t.Fatalf("expected 1 draw item with 3 LODs, got %+v", items)
	}
	lods := items[0].LODs

	const w, h = 160, 120
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "lod_simplify"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Errorf("Close: %v", err)
		}
	})

	cases := []struct {
		name     string
		golden   string
		camZ     float32
		wantLOD  int
		wantTris uint32
	}{
		{name: "lod0", golden: "lod_simplify_lod0", camZ: 2.0, wantLOD: 0, wantTris: lods[0].Triangles},
		{name: "lod1_ratio_025", golden: "lod_simplify_lod1", camZ: 2.8, wantLOD: 1, wantTris: lods[1].Triangles},
		{name: "lod2_ratio_005", golden: "lod_simplify_lod2", camZ: 3.6, wantLOD: 2, wantTris: lods[2].Triangles},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Y: 0.35, Z: tc.camZ}, math3d.DegToRad(45), float32(w)/float32(h), 0.1, 100)
			cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
			stats, err := r.Prepare(cam, levelLights)
			if err != nil {
				t.Fatalf("Prepare: %v", err)
			}
			plan := r.Plan()
			if len(plan.Opaque) != 1 {
				t.Fatalf("len(plan.Opaque) = %d, want 1", len(plan.Opaque))
			}
			if plan.Opaque[0].LODIndex != tc.wantLOD {
				ratio := render3d.ProjectScreenRatio(items[0].WorldBounds, cam.ViewProj())
				t.Fatalf("LODIndex = %d, want %d (projected screenRatio = %.4f)", plan.Opaque[0].LODIndex, tc.wantLOD, ratio)
			}
			if stats.Triangles != uint64(tc.wantTris) {
				t.Fatalf("stats.Triangles = %d, want %d", stats.Triangles, tc.wantTris)
			}

			enc := dev.BeginEncoder()
			pass := enc.BeginRenderPass(gpu.RenderPassDesc{
				Label:            tc.name,
				ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
				DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
			})
			r.Draw(pass)
			pass.End()
			dev.Submit(enc.Finish())
			sr.WaitIdle()
			if err := sr.LastError(); err != nil {
				t.Fatalf("software renderer: %v", err)
			}
			src := sr.Image()
			img := image.NewRGBA(src.Bounds())
			copy(img.Pix, src.Pix)

			// Verify silhouette is drawn near viewport center with distinct warm and cool texture pixels.
			bg := img.RGBAAt(0, 0)
			fgPixels, warmPixels, coolPixels := 0, 0, 0
			for y := range h {
				for x := range w {
					c := img.RGBAAt(x, y)
					if c != bg {
						fgPixels++
						if int(c.R)-int(c.B) > 25 {
							warmPixels++
						}
						if int(c.B)-int(c.R) > 15 || int(c.G)-int(c.R) > 15 {
							coolPixels++
						}
					}
				}
			}
			if fgPixels < 300 {
				t.Fatalf("too few foreground pixels (%d); silhouette missing", fgPixels)
			}
			if warmPixels == 0 || coolPixels == 0 {
				t.Fatalf("expected both warm and cool checkerboard pixels on textured globe, got warm=%d cool=%d", warmPixels, coolPixels)
			}

			assertReference(t, gametest.GoldenPath("", tc.golden), img)
		})
	}
}
