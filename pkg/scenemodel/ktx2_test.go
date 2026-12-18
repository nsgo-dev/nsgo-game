package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"math"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/gametest"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/ktx2"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func ktx2CheckerImage(size int, a, b color.NRGBA) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	half := max(size/2, 1)
	for y := range size {
		for x := range size {
			c := a
			if ((x/half)+(y/half))%2 == 1 {
				c = b
			}
			img.SetNRGBA(x, y, c)
		}
	}
	return img
}

func encodeTestKTX2(t *testing.T, img image.Image, format ktx2.Format, srgb, mipmaps bool, filter string) []byte {
	t.Helper()
	opts := ktx2.Options{
		Format:           format,
		SRGB:             srgb,
		Mipmaps:          mipmaps,
		Supercompression: ktx2.SupercompressionZLIB,
	}
	if filter != "" {
		opts.KVD = map[string]string{render3d.KTX2FilterKey: filter}
	}
	data, err := ktx2.Encode(img, opts)
	if err != nil {
		t.Fatalf("ktx2.Encode(%s): %v", format, err)
	}
	return data
}

func encodeTestPNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	return buf.Bytes()
}

// buildBoxGLBWithBasisU builds a minimal 1x1x1 cube GLB whose single material
// uses KHR_texture_basisu with an embedded KTX2 image and no core texture.source.
func buildBoxGLBWithBasisU(t *testing.T, ktx2Data []byte) []byte {
	t.Helper()
	m, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	var bin bytes.Buffer
	pad4 := func() {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
	}
	addVec3 := func(vs []math3d.Vec3) (off, length int, minV, maxV [3]float32) {
		pad4()
		off = bin.Len()
		minV = [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
		maxV = [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, v.X)
			_ = binary.Write(&bin, binary.LittleEndian, v.Y)
			_ = binary.Write(&bin, binary.LittleEndian, v.Z)
			if v.X < minV[0] {
				minV[0] = v.X
			}
			if v.Y < minV[1] {
				minV[1] = v.Y
			}
			if v.Z < minV[2] {
				minV[2] = v.Z
			}
			if v.X > maxV[0] {
				maxV[0] = v.X
			}
			if v.Y > maxV[1] {
				maxV[1] = v.Y
			}
			if v.Z > maxV[2] {
				maxV[2] = v.Z
			}
		}
		return off, bin.Len() - off, minV, maxV
	}
	posOff, posLen, posMin, posMax := addVec3(m.Positions)
	normOff, normLen, _, _ := addVec3(m.Normals)
	pad4()
	uvOff := bin.Len()
	for _, uv := range m.UVs {
		_ = binary.Write(&bin, binary.LittleEndian, uv.X)
		_ = binary.Write(&bin, binary.LittleEndian, uv.Y)
	}
	uvLen := bin.Len() - uvOff
	pad4()
	idxOff := bin.Len()
	for _, ix := range m.Indices {
		_ = binary.Write(&bin, binary.LittleEndian, uint16(ix))
	}
	idxLen := bin.Len() - idxOff
	pad4()
	imgOff := bin.Len()
	bin.Write(ktx2Data)
	imgLen := len(ktx2Data)
	pad4()

	doc := map[string]any{
		"asset":              map[string]any{"version": "2.0"},
		"extensionsUsed":     []string{"KHR_texture_basisu"},
		"extensionsRequired": []string{"KHR_texture_basisu"},
		"scene":              0,
		"scenes":             []any{map[string]any{"nodes": []int{0}}},
		"nodes":              []any{map[string]any{"name": "BasisCube", "mesh": 0}},
		"meshes": []any{map[string]any{
			"name": "BasisCubeMesh",
			"primitives": []any{map[string]any{
				"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
				"indices":    3,
				"material":   0,
			}},
		}},
		"materials": []any{map[string]any{
			"name": "BasisMat",
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor":  []float32{1, 1, 1, 1},
				"baseColorTexture": map[string]any{"index": 0},
				"metallicFactor":   0.0,
				"roughnessFactor":  0.6,
			},
		}},
		"textures": []any{map[string]any{
			"sampler": 0,
			"extensions": map[string]any{
				"KHR_texture_basisu": map[string]any{"source": 0},
			},
		}},
		"samplers": []any{map[string]any{
			"magFilter": 9729,
			"minFilter": 9987,
			"wrapS":     10497,
			"wrapT":     10497,
		}},
		"images": []any{map[string]any{
			"name":       "basis_albedo",
			"bufferView": 4,
			"mimeType":   "image/ktx2",
		}},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": len(m.Positions), "type": "VEC3", "min": posMin[:], "max": posMax[:]},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": len(m.Normals), "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": len(m.UVs), "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5123, "count": len(m.Indices), "type": "SCALAR"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": posOff, "byteLength": posLen, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": normOff, "byteLength": normLen, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": uvOff, "byteLength": uvLen, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": idxOff, "byteLength": idxLen, "target": 34963},
			map[string]any{"buffer": 0, "byteOffset": imgOff, "byteLength": imgLen},
		},
		"buffers": []any{map[string]any{"byteLength": bin.Len()}},
	}
	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	for len(js)%4 != 0 {
		js = append(js, ' ')
	}
	total := 12 + 8 + len(js) + 8 + bin.Len()
	out := make([]byte, 0, total)
	out = binary.LittleEndian.AppendUint32(out, 0x46546C67)
	out = binary.LittleEndian.AppendUint32(out, 2)
	out = binary.LittleEndian.AppendUint32(out, uint32(total))
	out = binary.LittleEndian.AppendUint32(out, uint32(len(js)))
	out = binary.LittleEndian.AppendUint32(out, 0x4E4F534A)
	out = append(out, js...)
	out = binary.LittleEndian.AppendUint32(out, uint32(bin.Len()))
	out = binary.LittleEndian.AppendUint32(out, 0x004E4942)
	out = append(out, bin.Bytes()...)
	return out
}

// buildOptionalBasisUGLTFFiles returns a .gltf JSON and its companion .bin buffer
// with two meshes: one whose texture uses optional KHR_texture_basisu (external
// .ktx2 overriding a PNG fallback) and one whose texture uses only PNG.
func buildOptionalBasisUGLTFFiles(t *testing.T, ktx2URI, pngURI string) (gltfJSON, binData []byte) {
	t.Helper()
	m, err := scenemodel.PrimitiveMesh(sceneformat.MeshBox)
	if err != nil {
		t.Fatal(err)
	}
	var bin bytes.Buffer
	pad4 := func() {
		for bin.Len()%4 != 0 {
			bin.WriteByte(0)
		}
	}
	addVec3 := func(vs []math3d.Vec3) (off, length int, minV, maxV [3]float32) {
		pad4()
		off = bin.Len()
		minV = [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
		maxV = [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
		for _, v := range vs {
			_ = binary.Write(&bin, binary.LittleEndian, v.X)
			_ = binary.Write(&bin, binary.LittleEndian, v.Y)
			_ = binary.Write(&bin, binary.LittleEndian, v.Z)
			if v.X < minV[0] {
				minV[0] = v.X
			}
			if v.Y < minV[1] {
				minV[1] = v.Y
			}
			if v.Z < minV[2] {
				minV[2] = v.Z
			}
			if v.X > maxV[0] {
				maxV[0] = v.X
			}
			if v.Y > maxV[1] {
				maxV[1] = v.Y
			}
			if v.Z > maxV[2] {
				maxV[2] = v.Z
			}
		}
		return off, bin.Len() - off, minV, maxV
	}
	posOff, posLen, posMin, posMax := addVec3(m.Positions)
	normOff, normLen, _, _ := addVec3(m.Normals)
	pad4()
	uvOff := bin.Len()
	for _, uv := range m.UVs {
		_ = binary.Write(&bin, binary.LittleEndian, uv.X)
		_ = binary.Write(&bin, binary.LittleEndian, uv.Y)
	}
	uvLen := bin.Len() - uvOff
	pad4()
	idxOff := bin.Len()
	for _, ix := range m.Indices {
		_ = binary.Write(&bin, binary.LittleEndian, uint16(ix))
	}
	idxLen := bin.Len() - idxOff
	pad4()

	doc := map[string]any{
		"asset":          map[string]any{"version": "2.0"},
		"extensionsUsed": []string{"KHR_texture_basisu"},
		"scene":          0,
		"scenes":         []any{map[string]any{"nodes": []int{0, 1}}},
		"nodes": []any{
			map[string]any{"name": "OptionalBasisNode", "mesh": 0, "translation": []float32{-0.75, 0, 0}},
			map[string]any{"name": "PNGFallbackNode", "mesh": 1, "translation": []float32{0.75, 0, 0}},
		},
		"meshes": []any{
			map[string]any{
				"name": "OptionalBasisMesh",
				"primitives": []any{map[string]any{
					"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
					"indices":    3,
					"material":   0,
				}},
			},
			map[string]any{
				"name": "PNGFallbackMesh",
				"primitives": []any{map[string]any{
					"attributes": map[string]any{"POSITION": 0, "NORMAL": 1, "TEXCOORD_0": 2},
					"indices":    3,
					"material":   1,
				}},
			},
		},
		"materials": []any{
			map[string]any{
				"name": "OptionalBasisMat",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor":  []float32{1, 1, 1, 1},
					"baseColorTexture": map[string]any{"index": 0},
					"metallicFactor":   0.0,
					"roughnessFactor":  0.6,
				},
			},
			map[string]any{
				"name": "PNGOnlyMat",
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor":  []float32{1, 1, 1, 1},
					"baseColorTexture": map[string]any{"index": 1},
					"metallicFactor":   0.0,
					"roughnessFactor":  0.6,
				},
			},
		},
		"textures": []any{
			map[string]any{
				"source": 1, // PNG fallback; KHR_texture_basisu source 0 must win.
				"extensions": map[string]any{
					"KHR_texture_basisu": map[string]any{"source": 0},
				},
			},
			map[string]any{
				"source": 1, // No extension; uses PNG source 1.
			},
		},
		"images": []any{
			map[string]any{"name": "ext_ktx2", "uri": ktx2URI, "mimeType": "image/ktx2"},
			map[string]any{"name": "ext_png", "uri": pngURI, "mimeType": "image/png"},
		},
		"accessors": []any{
			map[string]any{"bufferView": 0, "componentType": 5126, "count": len(m.Positions), "type": "VEC3", "min": posMin[:], "max": posMax[:]},
			map[string]any{"bufferView": 1, "componentType": 5126, "count": len(m.Normals), "type": "VEC3"},
			map[string]any{"bufferView": 2, "componentType": 5126, "count": len(m.UVs), "type": "VEC2"},
			map[string]any{"bufferView": 3, "componentType": 5123, "count": len(m.Indices), "type": "SCALAR"},
		},
		"bufferViews": []any{
			map[string]any{"buffer": 0, "byteOffset": posOff, "byteLength": posLen, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": normOff, "byteLength": normLen, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": uvOff, "byteLength": uvLen, "target": 34962},
			map[string]any{"buffer": 0, "byteOffset": idxOff, "byteLength": idxLen, "target": 34963},
		},
		"buffers": []any{map[string]any{"uri": "geom.bin", "byteLength": bin.Len()}},
	}
	js, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return js, bin.Bytes()
}

func ktx2TestProjectFS(t *testing.T) fstest.MapFS {
	t.Helper()
	floorKTX2 := encodeTestKTX2(t, ktx2CheckerImage(16, color.NRGBA{R: 215, G: 195, B: 165, A: 255}, color.NRGBA{R: 75, G: 95, B: 115, A: 255}), ktx2.FormatUASTC, true, true, "nearest")
	normalKTX2 := encodeTestKTX2(t, ktx2CheckerImage(8, color.NRGBA{R: 128, G: 128, B: 255, A: 255}, color.NRGBA{R: 128, G: 128, B: 255, A: 255}), ktx2.FormatUASTC, false, false, "")
	ormKTX2 := encodeTestKTX2(t, ktx2CheckerImage(8, color.NRGBA{R: 255, G: 180, B: 20, A: 255}, color.NRGBA{R: 255, G: 180, B: 20, A: 255}), ktx2.FormatUASTC, false, false, "")
	reqBasisKTX2 := encodeTestKTX2(t, ktx2CheckerImage(16, color.NRGBA{R: 235, G: 105, B: 55, A: 255}, color.NRGBA{R: 245, G: 215, B: 90, A: 255}), ktx2.FormatUASTC, true, true, "linear")
	optBasisKTX2 := encodeTestKTX2(t, ktx2CheckerImage(16, color.NRGBA{R: 50, G: 195, B: 155, A: 255}, color.NRGBA{R: 25, G: 95, B: 135, A: 255}), ktx2.FormatUASTC, true, true, "nearest")
	fallbackPNG := encodeTestPNG(t, ktx2CheckerImage(8, color.NRGBA{R: 185, G: 75, B: 215, A: 255}, color.NRGBA{R: 240, G: 200, B: 250, A: 255}))

	reqGLB := buildBoxGLBWithBasisU(t, reqBasisKTX2)
	optGLTF, optBin := buildOptionalBasisUGLTFFiles(t, "opt_albedo.ktx2", "fallback.png")

	return fstest.MapFS{
		"textures/floor.ktx2":    {Data: floorKTX2},
		"textures/floor_magic":   {Data: floorKTX2},
		"textures/normal.ktx2":   {Data: normalKTX2},
		"textures/orm.ktx2":      {Data: ormKTX2},
		"models/required.glb":    {Data: reqGLB},
		"models/optional.gltf":   {Data: optGLTF},
		"models/geom.bin":        {Data: optBin},
		"models/opt_albedo.ktx2": {Data: optBasisKTX2},
		"models/fallback.png":    {Data: fallbackPNG},
		"materials/floor.material.yaml": {Data: []byte(
			"type: material\nversion: 1\ntexture: textures/floor.ktx2\nnormalMap:\n  texture: textures/normal.ktx2\n  scale: 0.75\normMap: textures/orm.ktx2\nroughness: 0.85\n",
		)},
		"materials/magic.material.yaml": {Data: []byte(
			"type: material\nversion: 1\ntexture: textures/floor_magic\n",
		)},
	}
}

func ktx2TestSceneDoc() *sceneformat.SceneDoc {
	return &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Name:    "KTX2 Scene",
		Layers: []sceneformat.LayerDoc{{
			Name: "world",
			Objects: []sceneformat.ObjectDoc{
				{
					ID:       "floor",
					Mesh:     sceneformat.MeshPlane,
					Material: "materials/floor.material.yaml",
					ScaleX:   sceneformat.Float32(6),
					ScaleZ:   sceneformat.Float32(6),
				},
				{
					ID:    "required_cube",
					Model: "models/required.glb",
					X:     -1.25,
					Y:     0.55,
					PosZ:  0.35,
				},
				{
					ID:    "optional_pair",
					Model: "models/optional.gltf",
					X:     1.0,
					Y:     0.55,
					PosZ:  -0.35,
				},
			},
		}},
	}
}

func TestBuildKTX2MaterialAndGLTFBasisU(t *testing.T) {
	fsys := ktx2TestProjectFS(t)
	assets := scenemodel.NewAssets(fsys)

	// Assets.Image refuses a KTX2 file with a clear error; Assets.KTX2 caches and is concurrency-safe.
	if _, err := assets.Image("textures/floor.ktx2"); err == nil || !strings.Contains(err.Error(), "KTX2") {
		t.Fatalf("Assets.Image on .ktx2 = %v, want error mentioning KTX2", err)
	}
	var wg sync.WaitGroup
	results := make([][]byte, 8)
	errs := make([]error, 8)
	for i := range results {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			results[idx], errs[idx] = assets.KTX2("textures/floor.ktx2")
		}(i)
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("goroutine %d Assets.KTX2: %v", i, err)
		}
		if &results[i][0] != &results[0][0] {
			t.Fatalf("goroutine %d did not share cached KTX2 bytes", i)
		}
	}

	built, err := scenemodel.Build(ktx2TestSceneDoc(), scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}

	byNode := map[string]*scenemodel.Part{}
	for _, d := range built.Drawables {
		byNode[d.Object+"/"+d.Node.Name] = &d.Parts[0]
	}

	floorMat := byNode["floor/floor"].Material
	if floorMat.BaseColorTexture == nil || floorMat.BaseColorTexture.KTX2 == nil || len(floorMat.BaseColorTexture.KTX2.Bytes) == 0 || floorMat.BaseColorTexture.Image != nil {
		t.Fatalf("floor BaseColorTexture = %+v, want KTX2 set and Image nil", floorMat.BaseColorTexture)
	}
	if floorMat.BaseColorTexture.Sampler.MagFilter != gpu.FilterNearest || floorMat.BaseColorTexture.Sampler.MinFilter != gpu.FilterNearest {
		t.Fatalf("floor sampler = %+v, want nearest from KTX2 game.filter", floorMat.BaseColorTexture.Sampler)
	}
	if !floorMat.BaseColorTexture.Mipmaps {
		t.Fatal("floor KTX2 texture Mipmaps = false, want true")
	}
	if floorMat.NormalTexture == nil || floorMat.NormalTexture.KTX2 == nil || len(floorMat.NormalTexture.KTX2.Bytes) == 0 || floorMat.NormalScale != 0.75 {
		t.Fatalf("floor NormalTexture = %+v scale=%v, want KTX2 normal map at scale 0.75", floorMat.NormalTexture, floorMat.NormalScale)
	}
	if floorMat.MetallicRoughnessTexture == nil || floorMat.OcclusionTexture != floorMat.MetallicRoughnessTexture || floorMat.MetallicRoughnessTexture.KTX2 == nil || len(floorMat.MetallicRoughnessTexture.KTX2.Bytes) == 0 {
		t.Fatalf("floor ORM map not wired as shared KTX2 texture: mr=%p occ=%p", floorMat.MetallicRoughnessTexture, floorMat.OcclusionTexture)
	}

	reqTex := byNode["required_cube/BasisCube"].Material.BaseColorTexture
	if reqTex == nil || reqTex.KTX2 == nil || len(reqTex.KTX2.Bytes) == 0 || reqTex.Image != nil {
		t.Fatalf("required BasisU texture = %+v, want KTX2 set and Image nil", reqTex)
	}
	if reqTex.Sampler.MagFilter != gpu.FilterLinear {
		t.Fatalf("required BasisU sampler = %+v, want linear", reqTex.Sampler)
	}

	optTex := byNode["optional_pair/OptionalBasisNode"].Material.BaseColorTexture
	if optTex == nil || optTex.KTX2 == nil || len(optTex.KTX2.Bytes) == 0 || optTex.Image != nil {
		t.Fatalf("optional BasisU texture = %+v, want KTX2 winning over PNG fallback", optTex)
	}
	if optTex.Sampler.MagFilter != gpu.FilterNearest {
		t.Fatalf("optional BasisU sampler = %+v, want nearest from KTX2 game.filter", optTex.Sampler)
	}

	pngTex := byNode["optional_pair/PNGFallbackNode"].Material.BaseColorTexture
	if pngTex == nil || pngTex.Image == nil || pngTex.KTX2 != nil {
		t.Fatalf("PNG fallback node texture = %+v, want decoded PNG Image", pngTex)
	}

	// Magic-byte recognition works even when the material texture has no .ktx2 extension.
	magicDoc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{
			Name:    "world",
			Objects: []sceneformat.ObjectDoc{{ID: "m", Mesh: sceneformat.MeshBox, Material: "materials/magic.material.yaml"}},
		}},
	}
	magicBuilt, err := scenemodel.Build(magicDoc, scene3d.NewScene().Root(), assets)
	if err != nil {
		t.Fatalf("Build magic-byte KTX2: %v", err)
	}
	if tex := magicBuilt.Drawables[0].Parts[0].Material.BaseColorTexture; tex == nil || tex.KTX2 == nil || len(tex.KTX2.Bytes) == 0 {
		t.Fatalf("magic-byte KTX2 texture = %+v, want KTX2 bytes", tex)
	}
}

func TestMaterialExplicitFilterOverridesKTX2Filter(t *testing.T) {
	// KTX2 declares game.filter=linear; material explicitly asks for filter: nearest.
	checker := ktx2CheckerImage(4, color.NRGBA{R: 255, G: 0, B: 0, A: 255}, color.NRGBA{R: 0, G: 0, B: 255, A: 255})
	linearKTX2 := encodeTestKTX2(t, checker, ktx2.FormatRGBA8, true, false, "linear")
	nearestKTX2 := encodeTestKTX2(t, checker, ktx2.FormatRGBA8, true, false, "nearest")

	fsys := fstest.MapFS{
		"textures/linear.ktx2":          {Data: linearKTX2},
		"textures/nearest.ktx2":         {Data: nearestKTX2},
		"materials/explicit_near.yaml":  {Data: []byte("type: material\nversion: 1\ntexture: textures/linear.ktx2\nfilter: nearest\n")},
		"materials/explicit_lin.yaml":   {Data: []byte("type: material\nversion: 1\ntexture: textures/nearest.ktx2\nfilter: linear\n")},
		"materials/inherit_linear.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/linear.ktx2\n")},
	}
	assets := scenemodel.NewAssets(fsys)
	buildMat := func(matPath string) *scenemodel.Built {
		t.Helper()
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers: []sceneformat.LayerDoc{{
				Name:    "l",
				Objects: []sceneformat.ObjectDoc{{ID: "o", Mesh: sceneformat.MeshPlane, Material: matPath, ScaleX: sceneformat.Float32(4), ScaleZ: sceneformat.Float32(4)}},
			}},
		}
		b, err := scenemodel.Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			t.Fatalf("Build(%s): %v", matPath, err)
		}
		return b
	}

	builtNear := buildMat("materials/explicit_near.yaml")
	nearTex := builtNear.Drawables[0].Parts[0].Material.BaseColorTexture
	if nearTex.Sampler.MagFilter != gpu.FilterNearest || nearTex.Sampler.MinFilter != gpu.FilterNearest {
		t.Fatalf("explicit filter: nearest over game.filter=linear got %+v, want FilterNearest", nearTex.Sampler)
	}

	builtLin := buildMat("materials/explicit_lin.yaml")
	linTex := builtLin.Drawables[0].Parts[0].Material.BaseColorTexture
	if linTex.Sampler.MagFilter != gpu.FilterLinear || linTex.Sampler.MinFilter != gpu.FilterLinear {
		t.Fatalf("explicit filter: linear over game.filter=nearest got %+v, want FilterLinear", linTex.Sampler)
	}

	builtInherit := buildMat("materials/inherit_linear.yaml")
	renderPixels := func(built *scenemodel.Built) []byte {
		t.Helper()
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()
		r, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "filter-override",
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer r.Close()
		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 2.2, Z: 0.01}, math3d.DegToRad(45), 1, 0.1, 20)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
		r.SetViewport(32, 32)
		if _, err := r.Prepare(cam, levelLights); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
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
		return append([]byte(nil), sr.Image().Pix...)
	}

	// Renderer must preserve explicit nearest filtering (distinct from inherited linear filtering).
	pxNear := renderPixels(builtNear)
	pxInherit := renderPixels(builtInherit)
	if bytes.Equal(pxNear, pxInherit) {
		t.Fatal("Renderer rendered identical pixels for explicit filter: nearest and inherited game.filter=linear; explicit material filter was overwritten")
	}
}

func TestBuildAndRendererRefuseCorruptOrTruncatedKTX2(t *testing.T) {
	good := encodeTestKTX2(t, ktx2CheckerImage(8, color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}), ktx2.FormatUASTC, true, true, "")

	t.Run("truncated header refused at Build", func(t *testing.T) {
		fsys := fstest.MapFS{
			"textures/bad.ktx2":           {Data: good[:24]},
			"materials/bad.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/bad.ktx2\n")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "l", Objects: []sceneformat.ObjectDoc{{ID: "o", Mesh: sceneformat.MeshBox, Material: "materials/bad.material.yaml"}}}},
		}
		if _, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys)); err == nil {
			t.Fatal("Build accepted truncated KTX2 header")
		}
	})

	t.Run("corrupt payload refused cleanly at NewRenderer", func(t *testing.T) {
		// Valid header/KVD, truncated level payload.
		truncated := append([]byte(nil), good[:len(good)-16]...)
		fsys := fstest.MapFS{
			"textures/trunc.ktx2":           {Data: truncated},
			"materials/trunc.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/trunc.ktx2\n")},
		}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "l", Objects: []sceneformat.ObjectDoc{{ID: "o", Mesh: sceneformat.MeshBox, Material: "materials/trunc.material.yaml"}}}},
		}
		built, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
		t.Cleanup(sr.Close)
		if _, err := scenemodel.NewRenderer(nil, sr.Device(), built, scenemodel.RendererOptions{Label: "bad-ktx2"}); !errors.Is(err, render3d.ErrInvalidTexture) {
			t.Fatalf("NewRenderer on truncated KTX2 payload = %v, want ErrInvalidTexture", err)
		}
	})
}

func TestRenderKTX2MaterialAndGLTFBasisUFullAndNoGPUCompute(t *testing.T) {
	fsys := ktx2TestProjectFS(t)
	const (
		viewW = 192
		viewH = 144
	)

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{name: "full"},
		{name: "no-gpu-compute", opts: []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0.2, Y: 2.7, Z: 4.5}, math3d.DegToRad(45), float32(viewW)/viewH, 0.1, 40)
	cam.LookAt(math3d.Vec3{Y: 0.4}, math3d.Vec3Up())

	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			built, err := scenemodel.Build(ktx2TestSceneDoc(), scene3d.NewScene().Root(), scenemodel.NewAssets(fsys))
			if err != nil {
				t.Fatalf("Build: %v", err)
			}
			var (
				r     *scenemodel.Renderer
				stats render3d.RenderStats
			)
			opts := append([]nsgotest.Option{nsgotest.Size(viewW, viewH), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "ktx2-scene-view",
					Style:       core.Style{Width: core.Pt(viewW), Height: core.Pt(viewH)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(dev *gpu.Device) {
						var err error
						r, err = scenemodel.NewRenderer(cx, dev, built, scenemodel.RendererOptions{
							Label:       "ktx2-scene-" + prof.name,
							DepthFormat: gpu.FormatDepth24Plus,
						})
						if err != nil {
							t.Errorf("NewRenderer: %v", err)
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						if r == nil {
							return
						}
						fw, fh := frame.Size()
						r.SetViewport(float32(fw), float32(fh))
						var err error
						stats, err = r.Prepare(cam, levelLights)
						if err != nil {
							t.Errorf("Prepare: %v", err)
							return
						}
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{
							Label:            "ktx2-scene",
							ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(clearHex)}},
							DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
						})
						r.Draw(pass)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)

			app.Advance(16 * time.Millisecond)
			if stats.VisibleItems != 4 {
				t.Fatalf("VisibleItems = %d, want 4 (floor + required cube + optional basisu cube + png fallback cube)", stats.VisibleItems)
			}
			if stats.TextureBytes == 0 {
				t.Fatal("RenderStats.TextureBytes = 0, want positive GPU texture accounting")
			}
			img, err := app.GPUReadPixels("id:ktx2-scene-view")
			if err != nil {
				t.Fatalf("GPUReadPixels: %v", err)
			}
			assertReference(t, gametest.GoldenPath("", "ktx2_scene"), img)
		})
	}
}

func TestRendererKTX2CompressedTextureBytesAndDisposal(t *testing.T) {
	texImg := ktx2CheckerImage(64, color.NRGBA{R: 220, G: 110, B: 45, A: 255}, color.NRGBA{R: 40, G: 160, B: 210, A: 255})
	ktx2Bytes := encodeTestKTX2(t, texImg, ktx2.FormatUASTC, true, true, "linear")
	pngBytes := encodeTestPNG(t, texImg)

	buildOne := func(matYAML string, files fstest.MapFS) *scenemodel.Built {
		files["materials/m.material.yaml"] = &fstest.MapFile{Data: []byte(matYAML)}
		doc := &sceneformat.SceneDoc{
			Version: sceneformat.CurrentVersion,
			Layers:  []sceneformat.LayerDoc{{Name: "l", Objects: []sceneformat.ObjectDoc{{ID: "o", Mesh: sceneformat.MeshBox, Material: "materials/m.material.yaml"}}}},
		}
		b, err := scenemodel.Build(doc, scene3d.NewScene().Root(), scenemodel.NewAssets(files))
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		return b
	}

	builtKTX2 := buildOne("type: material\nversion: 1\ntexture: textures/a.ktx2\n", fstest.MapFS{"textures/a.ktx2": {Data: ktx2Bytes}})
	builtPNG := buildOne("type: material\nversion: 1\ntexture: textures/a.png\n", fstest.MapFS{"textures/a.png": {Data: pngBytes}})

	sr0 := gpu.NewSoftwareRenderer(1, 1, gpu.FormatUndefined)
	bcFeatures := sr0.Device().Features()
	sr0.Close()
	bcFeatures.TextureCompressionBC = true
	sr := gpu.NewSoftwareRendererWithFeatures(32, 32, gpu.FormatDepth24Plus, bcFeatures)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	cam := levelCamera()
	rKTX2, err := scenemodel.NewRenderer(nil, dev, builtKTX2, scenemodel.RendererOptions{Label: "ktx2-bc"})
	if err != nil {
		t.Fatalf("NewRenderer KTX2: %v", err)
	}
	statsKTX2, err := rKTX2.Prepare(cam, levelLights)
	if err != nil {
		t.Fatalf("Prepare KTX2: %v", err)
	}
	if err := rKTX2.Close(); err != nil {
		t.Fatalf("Close KTX2: %v", err)
	}

	rPNG, err := scenemodel.NewRenderer(nil, dev, builtPNG, scenemodel.RendererOptions{Label: "png-rgba"})
	if err != nil {
		t.Fatalf("NewRenderer PNG: %v", err)
	}
	statsPNG, err := rPNG.Prepare(cam, levelLights)
	if err != nil {
		t.Fatalf("Prepare PNG: %v", err)
	}
	if err := rPNG.Close(); err != nil {
		t.Fatalf("Close PNG: %v", err)
	}

	if statsKTX2.TextureBytes == 0 || statsKTX2.TextureBytes >= statsPNG.TextureBytes {
		t.Fatalf("BC-compressed KTX2 TextureBytes = %d, PNG RGBA8 TextureBytes = %d; want 0 < KTX2 < PNG", statsKTX2.TextureBytes, statsPNG.TextureBytes)
	}

	// Verify custom KTX2Resolver works without *Assets.
	var customCalls int
	res := &customKTX2Resolver{
		mat: func(string) (*gltf.Document, error) { return nil, errors.New("unused") },
		ktx: func(path string) ([]byte, error) {
			customCalls++
			return ktx2Bytes, nil
		},
		fsys: fstest.MapFS{
			"materials/m.material.yaml": {Data: []byte("type: material\nversion: 1\ntexture: textures/a.ktx2\n")},
		},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "l", Objects: []sceneformat.ObjectDoc{{ID: "o", Mesh: sceneformat.MeshBox, Material: "materials/m.material.yaml"}}}},
	}
	if _, err := scenemodel.Build(doc, scene3d.NewScene().Root(), res); err != nil {
		t.Fatalf("Build with custom KTX2Resolver: %v", err)
	}
	if customCalls != 1 {
		t.Fatalf("custom KTX2Resolver calls = %d, want 1", customCalls)
	}
}

type customKTX2Resolver struct {
	mat  func(string) (*gltf.Document, error)
	ktx  func(string) ([]byte, error)
	fsys fstest.MapFS
}

func (c *customKTX2Resolver) Model(p string) (*gltf.Document, error) { return c.mat(p) }
func (c *customKTX2Resolver) KTX2(p string) ([]byte, error)          { return c.ktx(p) }
func (c *customKTX2Resolver) Material(p string) (*resource.Material, error) {
	return scenemodel.NewAssets(c.fsys).Material(p)
}
