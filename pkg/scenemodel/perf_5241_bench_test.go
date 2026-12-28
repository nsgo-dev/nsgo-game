package scenemodel

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

// makeBenchMultiPartSkinnedGLTF builds a valid glTF 2.0 model with numParts distinct
// skinned primitives (e.g. 7 body parts) sharing a single skeleton of jointCount joints.
func makeBenchMultiPartSkinnedGLTF(t testing.TB, seed, numParts, rows, cols, jointCount int) []byte {
	t.Helper()
	var buf bytes.Buffer
	var views, accessors []any
	add := func(data []byte, componentType, count int, typ string, minMax ...[]float32) int {
		for buf.Len()%4 != 0 {
			buf.WriteByte(0)
		}
		views = append(views, map[string]any{"buffer": 0, "byteOffset": buf.Len(), "byteLength": len(data)})
		buf.Write(data)
		acc := map[string]any{"bufferView": len(views) - 1, "componentType": componentType, "count": count, "type": typ}
		if len(minMax) == 2 {
			acc["min"], acc["max"] = minMax[0], minMax[1]
		}
		accessors = append(accessors, acc)
		return len(accessors) - 1
	}
	floats := func(vs []float32) []byte {
		b := make([]byte, len(vs)*4)
		for i, v := range vs {
			binary.LittleEndian.PutUint32(b[i*4:], math.Float32bits(v))
		}
		return b
	}

	nVerts := rows * cols
	var idx []uint16
	for r := range rows - 1 {
		for c := range cols - 1 {
			i0 := uint16(r*cols + c)
			i1 := i0 + 1
			i2 := i0 + uint16(cols)
			i3 := i2 + 1
			idx = append(idx, i0, i1, i2, i1, i3, i2)
		}
	}
	ib := make([]byte, len(idx)*2)
	for i, v := range idx {
		binary.LittleEndian.PutUint16(ib[i*2:], v)
	}
	idxAcc := add(ib, 5123, len(idx), "SCALAR")

	prims := make([]any, 0, numParts)
	materials := make([]any, 0, numParts)
	for p := range numParts {
		pos := make([]float32, 0, nVerts*3)
		nrm := make([]float32, 0, nVerts*3)
		uvs := make([]float32, 0, nVerts*2)
		tan := make([]float32, 0, nVerts*4)
		col := make([]float32, 0, nVerts*4)
		jnt := make([]byte, 0, nVerts*4)
		wgt := make([]float32, 0, nVerts*4)
		minV := []float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
		maxV := []float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
		yOff := float32(p) * 0.25
		zOff := float32(seed) * 0.01
		for r := range rows {
			for c := range cols {
				x := (float32(c)/float32(cols-1) - 0.5) * 0.8
				y := yOff + (float32(r)/float32(rows-1))*0.24
				z := zOff + 0.02*float32(math.Sin(float64(r+c+p+seed)))
				pos = append(pos, x, y, z)
				if x < minV[0] {
					minV[0] = x
				}
				if y < minV[1] {
					minV[1] = y
				}
				if z < minV[2] {
					minV[2] = z
				}
				if x > maxV[0] {
					maxV[0] = x
				}
				if y > maxV[1] {
					maxV[1] = y
				}
				if z > maxV[2] {
					maxV[2] = z
				}
				nrm = append(nrm, 0, 0, 1)
				uvs = append(uvs, float32(c)/float32(cols-1), float32(r)/float32(rows-1))
				tan = append(tan, 1, 0, 0, 1)
				col = append(col, 0.85, 0.75, 0.65, 1)
				j0 := byte((r + p + seed) % jointCount)
				j1 := byte((r + p + seed + 1) % jointCount)
				jnt = append(jnt, j0, j1, 0, 0)
				wgt = append(wgt, 0.7, 0.3, 0, 0)
			}
		}
		attrs := map[string]any{
			"POSITION":   add(floats(pos), 5126, nVerts, "VEC3", minV, maxV),
			"NORMAL":     add(floats(nrm), 5126, nVerts, "VEC3"),
			"TEXCOORD_0": add(floats(uvs), 5126, nVerts, "VEC2"),
			"TANGENT":    add(floats(tan), 5126, nVerts, "VEC4"),
			"COLOR_0":    add(floats(col), 5126, nVerts, "VEC4"),
			"JOINTS_0":   add(jnt, 5121, nVerts, "VEC4"),
			"WEIGHTS_0":  add(floats(wgt), 5126, nVerts, "VEC4"),
		}
		prims = append(prims, map[string]any{
			"attributes": attrs,
			"indices":    idxAcc,
			"material":   p,
		})
		materials = append(materials, map[string]any{
			"name": fmt.Sprintf("mat_%d", p),
			"pbrMetallicRoughness": map[string]any{
				"baseColorFactor": []float32{0.4 + 0.08*float32(p), 0.6, 0.8 - 0.06*float32(p), 1},
				"roughnessFactor": 0.6,
			},
		})
	}

	nodes := make([]any, 0, jointCount+1)
	jointNodes := make([]int, jointCount)
	sceneNodes := make([]int, 0, jointCount+1)
	for j := range jointCount {
		nodes = append(nodes, map[string]any{"name": fmt.Sprintf("J%d", j)})
		jointNodes[j] = j
		sceneNodes = append(sceneNodes, j)
	}
	meshNodeIdx := len(nodes)
	nodes = append(nodes, map[string]any{"name": "Character", "mesh": 0, "skin": 0})
	sceneNodes = append(sceneNodes, meshNodeIdx)

	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"materials":   materials,
		"meshes":      []any{map[string]any{"name": "Character", "primitives": prims}},
		"nodes":       nodes,
		"skins":       []any{map[string]any{"joints": jointNodes}},
		"scenes":      []any{map[string]any{"nodes": sceneNodes}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func makeBenchTexturedQuadGLB(t testing.TB, texSize, seed int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, texSize, texSize))
	for y := range texSize {
		rowOff := y * img.Stride
		for x := range texSize {
			off := rowOff + x*4
			img.Pix[off+0] = uint8((x*3 + seed*29) & 0xff)
			img.Pix[off+1] = uint8((y*5 + seed*41) & 0xff)
			img.Pix[off+2] = uint8(((x ^ y) + seed*17) & 0xff)
			img.Pix[off+3] = 255
		}
	}
	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, &jpeg.Options{Quality: 85}); err != nil {
		t.Fatal(err)
	}
	return perf5227MakeTexturedGridGLB(t, seed, 4, 4, perf5227GLBImage{
		bytes:    jpgBuf.Bytes(),
		mimeType: "image/jpeg",
		name:     fmt.Sprintf("albedo_%d", seed),
		sampler:  map[string]any{"magFilter": 9729, "minFilter": 9987, "wrapS": 10497, "wrapT": 10497},
	}, nil)
}

func countDistinctBoneTextures(r *Renderer) int {
	seen := make(map[*render3d.GPUBoneTexture]struct{})
	for s := range r.gpuSkin.states {
		if s != nil && s.boneTex != nil {
			seen[s.boneTex] = struct{}{}
		}
	}
	return len(seen)
}

func BenchmarkMultiPartSkinned40Chars5241(b *testing.B) {
	const (
		numModels  = 4
		perModel   = 10 // 40 skinned characters
		numParts   = 7  // 7 parts per character = 280 skinned parts
		jointCount = 64
	)
	files := fstest.MapFS{}
	for m := range numModels {
		files[fmt.Sprintf("models/char_%d.gltf", m)] = &fstest.MapFile{
			Data: makeBenchMultiPartSkinnedGLTF(b, m, numParts, 12, 12, jointCount),
		}
	}
	var objs []sceneformat.ObjectDoc
	for m := range numModels {
		for k := range perModel {
			idx := m*perModel + k
			objs = append(objs, sceneformat.ObjectDoc{
				ID:    fmt.Sprintf("char_%02d", idx),
				Model: fmt.Sprintf("models/char_%d.gltf", m),
				X:     float32(idx%8) * 1.5,
				PosZ:  float32(idx/8) * 1.5,
			})
		}
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "office", Objects: objs}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
	if err != nil {
		b.Fatal(err)
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 5, Y: 6, Z: 16}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 5, Y: 0.8, Z: 3}, math3d.Vec3Up())

	sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(32, 32)
	// Warm frame 1.
	if _, err := r.PrepareScene(cam); err != nil {
		b.Fatal(err)
	}
	boneTexCount := countDistinctBoneTextures(r)
	uploadsStart := r.SkinBoneUploadCount()

	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		angle := float32(i+1) * 0.05
		for _, d := range built.Drawables {
			if d.Skin != nil && len(d.Skin.Joints) > 0 {
				d.Skin.Joints[0].SetPosition(math3d.Vec3{X: 0.1 * float32(math.Sin(float64(angle)))})
			}
		}
		r.BeginFrame()
		if _, err := r.PrepareScene(cam); err != nil {
			b.Fatal(err)
		}
	}
	b.StopTimer()
	uploadsPerFrame := float64(r.SkinBoneUploadCount()-uploadsStart) / float64(b.N)
	b.ReportMetric(float64(boneTexCount), "bone-textures")
	b.ReportMetric(uploadsPerFrame, "bone-uploads/frame")
}

func BenchmarkStreamSkinnedScene5241(b *testing.B) {
	const (
		numModels = 4
		perModel  = 4 // 16 skinned characters
	)
	files := fstest.MapFS{}
	for m := range numModels {
		files[fmt.Sprintf("models/staff_%d.gltf", m)] = &fstest.MapFile{
			Data: makeBenchSkinnedGridGLTF(b, m, 32, 32, 64),
		}
	}
	var objs []sceneformat.ObjectDoc
	for m := range numModels {
		for k := range perModel {
			idx := m*perModel + k
			objs = append(objs, sceneformat.ObjectDoc{
				ID:    fmt.Sprintf("staff_%02d", idx),
				Model: fmt.Sprintf("models/staff_%d.gltf", m),
				X:     float32(idx%4) * 1.5,
				PosZ:  float32(idx/4) * 1.5,
			})
		}
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "office", Objects: objs}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
	if err != nil {
		b.Fatal(err)
	}
	for _, d := range built.Drawables {
		for pi := range d.Parts {
			d.Parts[pi].Material.OutlineColor = math3d.Vec4{X: 0.1, Y: 0.1, Z: 0.1, W: 1}
			d.Parts[pi].Material.OutlineWidth = 2
			d.Parts[pi].Material.OutlineScreen = true
		}
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 3, Y: 4, Z: 12}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 2, Y: 0, Z: 2}, math3d.Vec3Up())

	var (
		totalSetupNs  int64
		totalFrame1Ns int64
		totalSteps    int
	)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{
			BytesPerFrame:   64 * 1024,
			ChunkBytes:      32 * 1024,
			Workers:         2,
			MaxDecodedBytes: 4 << 20,
		})
		t0 := time.Now()
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
			ColorFormat:   gpu.FormatRGBA8Unorm,
			DepthFormat:   gpu.FormatDepth24Plus,
			SceneUploader: u,
		})
		if err != nil {
			_ = u.Close()
			sr.Close()
			b.Fatal(err)
		}
		totalSetupNs += time.Since(t0).Nanoseconds()
		steps := 0
		for {
			ok, sErr := r.SceneReady()
			if sErr != nil {
				_ = r.Close()
				_ = u.Close()
				sr.Close()
				b.Fatal(sErr)
			}
			if ok {
				break
			}
			u.Step()
			steps++
			if u.Pending() > 0 {
				time.Sleep(50 * time.Microsecond)
			}
		}
		totalSteps += steps
		r.SetViewport(32, 32)
		t1 := time.Now()
		if _, err := r.PrepareScene(cam); err != nil {
			_ = r.Close()
			_ = u.Close()
			sr.Close()
			b.Fatal(err)
		}
		totalFrame1Ns += time.Since(t1).Nanoseconds()
		_ = r.Close()
		_ = u.Close()
		sr.Close()
	}
	b.StopTimer()
	b.ReportMetric(float64(totalSetupNs)/float64(b.N)/1e6, "setup-ms")
	b.ReportMetric(float64(totalSteps)/float64(b.N), "stream-steps")
	b.ReportMetric(float64(totalFrame1Ns)/float64(b.N)/1e6, "frame1-prep-ms")
}

func BenchmarkDropUploadedDataGPUSkinned5241(b *testing.B) {
	const (
		numModels = 4
		perModel  = 10
		numParts  = 7
	)
	files := fstest.MapFS{}
	for m := range numModels {
		files[fmt.Sprintf("models/char_%d.gltf", m)] = &fstest.MapFile{
			Data: makeBenchMultiPartSkinnedGLTF(b, m, numParts, 16, 16, 64),
		}
	}
	var objs []sceneformat.ObjectDoc
	for m := range numModels {
		for k := range perModel {
			idx := m*perModel + k
			objs = append(objs, sceneformat.ObjectDoc{
				ID:    fmt.Sprintf("char_%02d", idx),
				Model: fmt.Sprintf("models/char_%d.gltf", m),
				X:     float32(idx%8) * 1.5,
				PosZ:  float32(idx/8) * 1.5,
			})
		}
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "office", Objects: objs}},
	}
	var retainedBytes uint64
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		assets := NewAssets(files)
		built, err := Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			sr.Close()
			b.Fatal(err)
		}
		built.DropUploadedData()
		var attrBytes uint64
		for _, d := range built.Drawables {
			if d == nil {
				continue
			}
			for i := range d.Parts {
				p := &d.Parts[i]
				m := &p.Mesh
				attrBytes += uint64(len(m.Normals))*12 + uint64(len(m.UVs))*8 + uint64(len(m.UV2s))*8 + uint64(len(m.Tangents))*16 + uint64(len(m.LinearColors))*16 + uint64(len(p.VertexColors))*16
				if p.Skin != nil {
					attrBytes += uint64(len(p.Skin.Joints))*8 + uint64(len(p.Skin.Weights))*16
				}
			}
		}
		retainedBytes = attrBytes
		_ = r.Close()
		sr.Close()
	}
	b.StopTimer()
	b.ReportMetric(float64(retainedBytes)/1024, "retained-skin-attr-KB")
}

func BenchmarkTextureMemory2048_5241(b *testing.B) {
	const texCount = 2
	files := fstest.MapFS{}
	objs := make([]sceneformat.ObjectDoc, 0, texCount)
	for i := range texCount {
		files[fmt.Sprintf("models/tex_%d.glb", i)] = &fstest.MapFile{
			Data: makeBenchTexturedQuadGLB(b, 2048, i+1),
		}
		objs = append(objs, sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("obj_%d", i),
			Model: fmt.Sprintf("models/tex_%d.glb", i),
			X:     float32(i) * 2,
		})
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
	}
	for _, tc := range []struct {
		name   string
		packed bool
		maxDim int
	}{
		{name: "decoded_uncapped", packed: false, maxDim: 0},
		{name: "decoded_max1024", packed: false, maxDim: 1024},
		{name: "packed_uncapped", packed: true, maxDim: 0},
		{name: "packed_max1024", packed: true, maxDim: 1024},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var texBytes uint64
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				assets := NewAssets(files)
				if tc.packed {
					assets.KeepImagesPacked()
				}
				if tc.maxDim > 0 {
					assets.MaxTextureDimension(tc.maxDim)
				}
				built, err := Build(doc, scene3d.NewScene().Root(), assets)
				if err != nil {
					b.Fatal(err)
				}
				sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
				r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
					ColorFormat: gpu.FormatRGBA8Unorm,
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					sr.Close()
					b.Fatal(err)
				}
				texBytes = r.residentTextureBytes
				_ = r.Close()
				sr.Close()
			}
			b.StopTimer()
			b.ReportMetric(float64(texBytes)/(1024*1024), "gpu-tex-MB")
		})
	}
}
