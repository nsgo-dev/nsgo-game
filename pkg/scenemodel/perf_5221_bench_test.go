package scenemodel

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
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

// makeBenchSkinnedGridGLTF builds a valid glTF 2.0 JSON model with a skinned grid mesh
// (rows*cols vertices, normals, UVs, tangents, COLOR_0, JOINTS_0, WEIGHTS_0) bound to jointCount joints.
func makeBenchSkinnedGridGLTF(t testing.TB, seed, rows, cols, jointCount int) []byte {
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
	pos := make([]float32, 0, nVerts*3)
	nrm := make([]float32, 0, nVerts*3)
	uvs := make([]float32, 0, nVerts*2)
	tan := make([]float32, 0, nVerts*4)
	col := make([]float32, 0, nVerts*4)
	jnt := make([]byte, 0, nVerts*4)
	wgt := make([]float32, 0, nVerts*4)
	minV := []float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	maxV := []float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	zOff := float32(seed) * 0.01
	for r := range rows {
		for c := range cols {
			x := (float32(c)/float32(cols-1) - 0.5) * 1.2
			y := (float32(r)/float32(rows-1) - 0.5) * 1.8
			z := zOff + 0.02*float32(math.Sin(float64(r+c+seed)))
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
			col = append(col, 0.9, 0.8, 0.7, 1)
			j0 := byte((r + seed) % jointCount)
			j1 := byte((r + seed + 1) % jointCount)
			jnt = append(jnt, j0, j1, 0, 0)
			wgt = append(wgt, 0.75, 0.25, 0, 0)
		}
	}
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

	attrs := map[string]any{
		"POSITION":   add(floats(pos), 5126, nVerts, "VEC3", minV, maxV),
		"NORMAL":     add(floats(nrm), 5126, nVerts, "VEC3"),
		"TEXCOORD_0": add(floats(uvs), 5126, nVerts, "VEC2"),
		"TANGENT":    add(floats(tan), 5126, nVerts, "VEC4"),
		"COLOR_0":    add(floats(col), 5126, nVerts, "VEC4"),
		"JOINTS_0":   add(jnt, 5121, nVerts, "VEC4"),
		"WEIGHTS_0":  add(floats(wgt), 5126, nVerts, "VEC4"),
	}
	prim := map[string]any{
		"attributes": attrs,
		"indices":    add(ib, 5123, len(idx), "SCALAR"),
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
	nodes = append(nodes, map[string]any{"name": "Body", "mesh": 0, "skin": 0})
	sceneNodes = append(sceneNodes, meshNodeIdx)

	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"meshes":      []any{map[string]any{"name": "Body", "primitives": []any{prim}}},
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

// makeBenchRigidLODGLTF builds a glTF 2.0 JSON model with base mesh + _LOD1 + _LOD2 siblings.
func makeBenchRigidLODGLTF(t testing.TB, seed int) []byte {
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
	makeGridPrim := func(rows, cols int) map[string]any {
		n := rows * cols
		pos := make([]float32, 0, n*3)
		nrm := make([]float32, 0, n*3)
		uvs := make([]float32, 0, n*2)
		tan := make([]float32, 0, n*4)
		col := make([]float32, 0, n*4)
		for r := range rows {
			for c := range cols {
				x := float32(c)/float32(cols-1) - 0.5
				y := float32(r)/float32(rows-1) - 0.5
				z := float32(seed) * 0.01
				pos = append(pos, x, y, z)
				nrm = append(nrm, 0, 0, 1)
				uvs = append(uvs, float32(c)/float32(cols-1), float32(r)/float32(rows-1))
				tan = append(tan, 1, 0, 0, 1)
				col = append(col, 0.8, 0.7, 0.6, 1)
			}
		}
		var idx []uint16
		for r := range rows - 1 {
			for c := range cols - 1 {
				i0 := uint16(r*cols + c)
				idx = append(idx, i0, i0+1, i0+uint16(cols), i0+1, i0+uint16(cols)+1, i0+uint16(cols))
			}
		}
		ib := make([]byte, len(idx)*2)
		for i, v := range idx {
			binary.LittleEndian.PutUint16(ib[i*2:], v)
		}
		return map[string]any{
			"attributes": map[string]any{
				"POSITION":   add(floats(pos), 5126, n, "VEC3", []float32{-0.5, -0.5, float32(seed) * 0.01}, []float32{0.5, 0.5, float32(seed) * 0.01}),
				"NORMAL":     add(floats(nrm), 5126, n, "VEC3"),
				"TEXCOORD_0": add(floats(uvs), 5126, n, "VEC2"),
				"TANGENT":    add(floats(tan), 5126, n, "VEC4"),
				"COLOR_0":    add(floats(col), 5126, n, "VEC4"),
			},
			"indices": add(ib, 5123, len(idx), "SCALAR"),
		}
	}
	meshes := []any{
		map[string]any{"name": "Desk", "primitives": []any{makeGridPrim(32, 32)}},
		map[string]any{"name": "Desk_LOD1", "primitives": []any{makeGridPrim(16, 16)}},
		map[string]any{"name": "Desk_LOD2", "primitives": []any{makeGridPrim(8, 8)}},
	}
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"meshes":      meshes,
		"nodes": []any{
			map[string]any{"name": "Desk", "mesh": 0},
			map[string]any{"name": "Desk_LOD1", "mesh": 1},
			map[string]any{"name": "Desk_LOD2", "mesh": 2},
		},
		"scenes": []any{map[string]any{"nodes": []int{0, 1, 2}}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func BenchmarkSkinnedOffice40Instances(b *testing.B) {
	const (
		numModels = 4
		perModel  = 10 // 40 skinned character instances total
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
	// Enable outlines on all characters to match stylized office rendering.
	for _, d := range built.Drawables {
		for pi := range d.Parts {
			d.Parts[pi].Material.OutlineColor = math3d.Vec4{X: 0.1, Y: 0.1, Z: 0.1, W: 1}
			d.Parts[pi].Material.OutlineWidth = 2
			d.Parts[pi].Material.OutlineScreen = true
		}
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 5, Y: 6, Z: 14}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 5, Y: 0, Z: 3}, math3d.Vec3Up())

	var (
		totalSetupNs  int64
		totalFrame1Ns int64
		lastBufBytes  uint64
		lastBufCount  int
	)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sr := gpu.NewSoftwareRendererFromConfig(32, 32, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		t0 := time.Now()
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			sr.Close()
			b.Fatal(err)
		}
		totalSetupNs += time.Since(t0).Nanoseconds()
		r.SetViewport(32, 32)

		t1 := time.Now()
		stats, err := r.PrepareScene(cam)
		if err != nil {
			_ = r.Close()
			sr.Close()
			b.Fatal(err)
		}
		enc := sr.Device().BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		r.Draw(pass)
		pass.End()
		sr.Device().Submit(enc.Finish())
		sr.WaitIdle()
		totalFrame1Ns += time.Since(t1).Nanoseconds()

		lastBufBytes = stats.BufferBytes
		lastBufCount = stats.BufferCount
		_ = r.Close()
		sr.Close()
	}
	b.StopTimer()
	b.ReportMetric(float64(lastBufBytes)/(1024*1024), "gpu-buf-MB")
	b.ReportMetric(float64(lastBufCount), "gpu-buf-count")
	b.ReportMetric(float64(totalSetupNs)/float64(b.N)/1e6, "setup-ms")
	b.ReportMetric(float64(totalFrame1Ns)/float64(b.N)/1e6, "frame1-ms")
}

func BenchmarkDropUploadedDataLODs(b *testing.B) {
	files := fstest.MapFS{
		"models/desk_0.gltf": {Data: makeBenchRigidLODGLTF(b, 0)},
		"models/desk_1.gltf": {Data: makeBenchRigidLODGLTF(b, 1)},
	}
	var objs []sceneformat.ObjectDoc
	for i := range 20 {
		objs = append(objs, sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("desk_%02d", i),
			Model: fmt.Sprintf("models/desk_%d.gltf", i%2),
			X:     float32(i%5) * 2,
			PosZ:  float32(i/5) * 2,
		})
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "furniture", Objects: objs}},
	}

	var (
		retainedAttrBytes uint64
		retainedPrimCache int
	)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		assets := NewAssets(files)
		built, err := Build(doc, scene3d.NewScene().Root(), assets)
		if err != nil {
			b.Fatal(err)
		}
		built.DropUploadedData()

		var attrBytes uint64
		countMesh := func(m *render3d.Mesh, vc []math3d.Vec4) {
			attrBytes += uint64(len(m.Normals))*12 + uint64(len(m.UVs))*8 + uint64(len(m.UV2s))*8 + uint64(len(m.Tangents))*16 + uint64(len(m.LinearColors))*16 + uint64(len(vc))*16
		}
		for _, d := range built.Drawables {
			if d == nil {
				continue
			}
			for i := range d.Parts {
				p := &d.Parts[i]
				countMesh(&p.Mesh, p.VertexColors)
				for li := range p.LODs {
					countMesh(&p.LODs[li].Mesh, p.LODs[li].VertexColors)
				}
			}
		}
		retainedAttrBytes = attrBytes
		assets.primMu.RLock()
		retainedPrimCache = len(assets.gltfPrimMeshes) + len(assets.gltfPrimSkins) + len(assets.gltfSkinLoss) + len(assets.gltfSkinBindBounds)
		assets.primMu.RUnlock()
	}
	b.StopTimer()
	b.ReportMetric(float64(retainedAttrBytes)/1024, "retained-attr-KB")
	b.ReportMetric(float64(retainedPrimCache), "prim-cache-entries")
}

func BenchmarkUnpackAheadMipmaps(b *testing.B) {
	const (
		texCount = 16
		texSize  = 256
	)
	encoded := make([]*render3d.EncodedImage, texCount)
	for i := range texCount {
		img := image.NewRGBA(image.Rect(0, 0, texSize, texSize))
		for y := range texSize {
			for x := range texSize {
				img.SetRGBA(x, y, color.RGBA{
					R: uint8((x + i*17) & 0xff),
					G: uint8((y + i*31) & 0xff),
					B: uint8(((x ^ y) + i*13) & 0xff),
					A: 255,
				})
			}
		}
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
			b.Fatal(err)
		}
		ei, err := render3d.NewEncodedImage(buf.Bytes())
		if err != nil {
			b.Fatal(err)
		}
		encoded[i] = ei
	}
	quad := render3d.Mesh{
		Positions: []math3d.Vec3{{X: -1, Y: -1}, {X: 1, Y: -1}, {X: 1, Y: 1}, {X: -1, Y: 1}},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	root := scene3d.NewNode("root")
	built := &Built{
		Nodes3D: sceneformat.Nodes3D{
			Layers:  map[string]*scene3d.Node{"default": root},
			Objects: map[string]*scene3d.Node{},
		},
	}
	for i := range texCount {
		n := scene3d.NewNode(fmt.Sprintf("card_%02d", i))
		root.AddChild(n)
		built.Objects[n.Name] = n
		built.Drawables = append(built.Drawables, &Drawable{
			Object: n.Name,
			Node:   n,
			Parts: []Part{{
				Mesh:       quad,
				MeshID:     0,
				MaterialID: uint32(i),
				Material: Material{
					BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
					BaseColorTexture: &Texture{
						Name:    fmt.Sprintf("tex_%02d", i),
						Image:   encoded[i],
						Mipmaps: true,
						Sampler: render3d.SamplerLinearRepeat(),
					},
				},
			}},
		})
	}
	built.Meshes = 1
	built.Materials = texCount

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			sr.Close()
			b.Fatal(err)
		}
		_ = r.Close()
		sr.Close()
	}
}
