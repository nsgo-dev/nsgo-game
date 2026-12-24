package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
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
			if !(math.Abs(float64(lods[1].Triangles)-want1)/want1 <= 0.03) {
				t.Errorf("LOD 1 triangles = %d, want ~%.0f", lods[1].Triangles, want1)
			}
			want2 := float64(srcTris) * 0.05
			if !(math.Abs(float64(lods[2].Triangles)-want2)/want2 <= 0.03) {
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

// coloredSphereGLB encodes a single-node GLB holding m with float32 VEC4 COLOR_0 linear vertex colors (and optional normals).
func coloredSphereGLB(t *testing.T, m render3d.Mesh, colors []math3d.Vec4, includeNormals bool) []byte {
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
	packVec4 := func(vs []math3d.Vec4) []byte {
		out := make([]byte, len(vs)*16)
		for i, v := range vs {
			binary.LittleEndian.PutUint32(out[i*16+0:], math.Float32bits(v.X))
			binary.LittleEndian.PutUint32(out[i*16+4:], math.Float32bits(v.Y))
			binary.LittleEndian.PutUint32(out[i*16+8:], math.Float32bits(v.Z))
			binary.LittleEndian.PutUint32(out[i*16+12:], math.Float32bits(v.W))
		}
		return out
	}

	posBytes, minP, maxP := packVec3(m.Positions)
	colBytes := packVec4(colors)
	idxBytes := make([]byte, len(m.Indices)*4)
	for i, idx := range m.Indices {
		binary.LittleEndian.PutUint32(idxBytes[i*4:], idx)
	}

	posView := addView(posBytes, 34962)
	colView := addView(colBytes, 34962)
	idxView := addView(idxBytes, 34963)
	attrs := map[string]int{"POSITION": 0, "COLOR_0": 1}
	accessors := []any{
		map[string]any{"bufferView": posView, "componentType": 5126, "count": len(m.Positions), "type": "VEC3", "min": minP[:], "max": maxP[:]},
		map[string]any{"bufferView": colView, "componentType": 5126, "count": len(colors), "type": "VEC4"},
		map[string]any{"bufferView": idxView, "componentType": 5125, "count": len(m.Indices), "type": "SCALAR"},
	}
	if includeNormals {
		nrmBytes, _, _ := packVec3(m.Normals)
		nrmView := addView(nrmBytes, 34962)
		attrs["NORMAL"] = len(accessors)
		accessors = append(accessors, map[string]any{"bufferView": nrmView, "componentType": 5126, "count": len(m.Normals), "type": "VEC3"})
	}
	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
		"nodes":       []any{map[string]any{"name": "Colored", "mesh": 0}},
		"meshes":      []any{map[string]any{"name": "ColoredMesh", "primitives": []any{map[string]any{"attributes": attrs, "indices": 2, "material": 0}}}},
		"materials":   []any{map[string]any{"name": "White", "pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}, "metallicFactor": 0, "roughnessFactor": 1}}},
		"buffers":     []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": views,
		"accessors":   accessors,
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

// TestGLBLinearVertexColorsThroughSubdivideSimplifyAndLODs verifies that a GLB part with high-precision
// linear COLOR_0 keeps its vertex colors without 8-bit quantization across Mesh.Subdivide, SimplifyMesh,
// generated sidecar ratio LODs (both smooth and flat-shaded without authored normals), Assets caching,
// and software GPU rendering (#3604).
func TestGLBLinearVertexColorsThroughSubdivideSimplifyAndLODs(t *testing.T) {
	sphere := makeSubdividedUVSphere(24, 16)
	// Sub-8-bit linear red/blue and distinctive green so 8-bit quantization would destroy X/Z and rendering is unmistakably green.
	wantColor := math3d.Vec4{X: 0.001234, Y: 0.812345, Z: 0.000567, W: 0.987654}
	colors := make([]math3d.Vec4, len(sphere.Positions))
	for i := range colors {
		colors[i] = wantColor
	}

	sidecar := []byte(`version: 2
model:
  lods:
    - minScreenRatio: 0.9
    - ratio: 0.25
      minScreenRatio: 0.2
    - ratio: 0.1
`)
	fsys := fstest.MapFS{
		"models/smooth.glb":             {Data: coloredSphereGLB(t, sphere, colors, true)},
		"models/smooth.glb.import.yaml": {Data: sidecar},
		"models/flat.glb":               {Data: coloredSphereGLB(t, sphere, colors, false)},
		"models/flat.glb.import.yaml":   {Data: sidecar},
	}
	assets := scenemodel.NewAssets(fsys)

	checkColorsExact := func(t *testing.T, label string, got []math3d.Vec4, wantLen int) {
		t.Helper()
		if len(got) != wantLen {
			t.Fatalf("%s: color len = %d, want %d", label, len(got), wantLen)
		}
		for i, c := range got {
			if c != wantColor {
				t.Fatalf("%s: vertex %d color = %v, want exact %v", label, i, c, wantColor)
			}
		}
	}

	for _, tc := range []struct {
		name      string
		modelPath string
	}{
		{name: "authored normals", modelPath: "models/smooth.glb"},
		{name: "flat without normals", modelPath: "models/flat.glb"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			doc := &sceneformat.SceneDoc{
				Version: sceneformat.CurrentVersion,
				Layers: []sceneformat.LayerDoc{{
					Name:    "world",
					Objects: []sceneformat.ObjectDoc{{ID: "orb", Model: tc.modelPath}},
				}},
			}
			// Build twice against the same Assets to verify both cache miss and cache hit preserve VertexColors on generated LODs.
			for pass := range 2 {
				built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
				if err != nil {
					t.Fatalf("pass %d Build: %v", pass, err)
				}
				if len(built.Drawables) != 1 || len(built.Drawables[0].Parts) != 1 {
					t.Fatalf("pass %d: unexpected drawables/parts", pass)
				}
				part := built.Drawables[0].Parts[0]
				checkColorsExact(t, "LOD0 Part.VertexColors", part.VertexColors, len(part.Mesh.Positions))
				checkColorsExact(t, "LOD0 Part.Mesh.LinearColors", part.Mesh.LinearColors, len(part.Mesh.Positions))

				if len(part.LODs) != 3 {
					t.Fatalf("pass %d: len(part.LODs) = %d, want 3", pass, len(part.LODs))
				}
				for li, lv := range part.LODs {
					checkColorsExact(t, "LOD VertexColors", lv.VertexColors, len(lv.Mesh.Positions))
					checkColorsExact(t, "LOD Mesh.LinearColors", lv.Mesh.LinearColors, len(lv.Mesh.Positions))
					if li > 0 && lv.Triangles >= part.LODs[0].Triangles/2 {
						t.Fatalf("pass %d LOD %d did not simplify: %d tris from %d", pass, li, lv.Triangles, part.LODs[0].Triangles)
					}
				}

				if pass == 0 {
					// Direct Mesh.Subdivide on loaded GLB part keeps linear colors without precision loss.
					sub, err := part.Mesh.Subdivide(1)
					if err != nil {
						t.Fatalf("part.Mesh.Subdivide: %v", err)
					}
					checkColorsExact(t, "Subdivide(1)", sub.LinearColors, len(sub.Positions))

					// Direct SimplifyMesh on loaded GLB part keeps linear colors without precision loss.
					simp, err := render3d.SimplifyMesh(part.Mesh, render3d.SimplifyOptions{Ratio: 0.4})
					if err != nil {
						t.Fatalf("SimplifyMesh: %v", err)
					}
					checkColorsExact(t, "SimplifyMesh(0.4)", simp.LinearColors, len(simp.Positions))
				}
			}
		})
	}

	// Verify Renderer draws generated colored LOD 1 with its linear green vertex color (not white fallback).
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "orb", Model: "models/smooth.glb"}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build for render: %v", err)
	}
	const w, h = 64, 64
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()
	r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{Label: "colored_lod"})
	if err != nil {
		t.Fatalf("NewRenderer: %v", err)
	}
	t.Cleanup(func() { _ = r.Close() })

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.6}, math3d.DegToRad(45), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{}, math3d.Vec3Up())
	if _, err := r.Prepare(cam, levelLights); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	plan := r.Plan()
	if len(plan.Opaque) != 1 || plan.Opaque[0].LODIndex != 1 {
		t.Fatalf("expected LOD 1 to be active, got plan=%+v", plan.Opaque)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "colored_lod1",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	r.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	center := sr.Image().RGBAAt(w/2, h/2)
	if center.G <= 80 || center.R > 30 || center.B > 30 {
		t.Fatalf("LOD 1 center pixel = %v, want green linear vertex color (not white/uncolored)", center)
	}
}

// TestGeneratedLODsGetMikkTSpaceTangents checks that the simplified levels of a normal-mapped glTF part without TANGENT carry MikkTSpace tangents with the handedness of the full-detail part, so the normal map does not flip when a level switches in (#4047).
func TestGeneratedLODsGetMikkTSpaceTangents(t *testing.T) {
	fsys := normalMapFS(t, bricksNormalMap(), "")
	fsys["models/statue.glb"] = &fstest.MapFile{Data: texturedSphereGLB(t, makeSubdividedUVSphere(48, 32), lodCheckerTexturePNG(t))}
	fsys["models/statue.glb.import.yaml"] = &fstest.MapFile{Data: []byte("version: 2\nmodel:\n  lods:\n    - minScreenRatio: 0.3\n    - ratio: 0.25\n      minScreenRatio: 0.08\n    - ratio: 0.05\n")}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "statue", Model: "models/statue.glb", Material: "materials/bricks.material.yaml"}},
		}},
	}
	built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	part := built.Drawables[0].Parts[0]
	if len(part.LODs) != 3 {
		t.Fatalf("len(part.LODs) = %d, want 3", len(part.LODs))
	}
	for li, lv := range part.LODs {
		name := fmt.Sprintf("LOD %d", li)
		// A simplified level keeps one tangent per vertex where corners of its long, thin triangles disagree, so only LOD 0 must follow U and V at every corner.
		if li == 0 {
			checkTangentFrame(t, name, lv.Mesh)
		}
		// The sphere's UVs nowhere mirror, so every level has W = +1 on every vertex, like LOD 0.
		for v, tg := range lv.Mesh.Tangents {
			if tg.W != 1 {
				t.Fatalf("%s vertex %d has W = %v, want 1", name, v, tg.W)
			}
		}
		want := lv.Mesh
		if err := want.GenerateMikkTSpaceTangents(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(lv.Mesh.Tangents, want.Tangents) {
			t.Errorf("%s tangents are not the MikkTSpace tangents of its mesh", name)
		}
	}
}
