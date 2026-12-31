package scenemodel

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"fmt"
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

func makeBenchColoredGridGLTF(t testing.TB, seed, rows, cols int) []byte {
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
	col := make([]float32, 0, nVerts*4)
	minV := []float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	maxV := []float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	for r := range rows {
		for c := range cols {
			x := (float32(c)/float32(cols-1) - 0.5) * 1.4
			y := (float32(r)/float32(rows-1) - 0.5) * 1.4
			z := 0.05 * float32(math.Sin(float64(r+c+seed)))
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
			col = append(col, 0.2+0.7*float32(c)/float32(cols-1), 0.3+0.6*float32(r)/float32(rows-1), 0.5, 1)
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
		"COLOR_0":    add(floats(col), 5126, nVerts, "VEC4"),
	}
	idxAcc := add(ib, 5123, len(idx), "SCALAR")
	for buf.Len()%4 != 0 {
		buf.WriteByte(0)
	}
	doc := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"buffers":     []any{map[string]any{"byteLength": buf.Len(), "uri": "data:application/octet-stream;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())}},
		"bufferViews": views,
		"accessors":   accessors,
		"materials":   []any{map[string]any{"name": fmt.Sprintf("vc_%d", seed), "pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}, "roughnessFactor": 0.5}}},
		"meshes":      []any{map[string]any{"name": fmt.Sprintf("grid_%d", seed), "primitives": []any{map[string]any{"attributes": attrs, "indices": idxAcc, "material": 0}}}},
		"nodes":       []any{map[string]any{"name": fmt.Sprintf("Node_%d", seed), "mesh": 0}},
		"scenes":      []any{map[string]any{"nodes": []int{0}}},
	}
	out, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func BenchmarkVertexColorsShadowSSRUpload5244(b *testing.B) {
	const numMeshes = 16
	files := fstest.MapFS{}
	objs := make([]sceneformat.ObjectDoc, 0, numMeshes+2)
	objs = append(objs,
		sceneformat.ObjectDoc{ID: "cam", PosZ: 12, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
		sceneformat.ObjectDoc{ID: "sun", RotX: -0.7, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2), Shadows: true}},
	)
	for i := range numMeshes {
		name := fmt.Sprintf("models/vc_%d.gltf", i)
		files[name] = &fstest.MapFile{Data: makeBenchColoredGridGLTF(b, i, 32, 32)}
		objs = append(objs, sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("vc_%02d", i),
			Model: name,
			X:     float32(i%4) * 2.0,
			PosZ:  float32(i/4) * 2.0,
		})
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Environment: &sceneformat.EnvironmentDoc{
			SSR: &sceneformat.SSRDoc{Enabled: sceneformat.Bool(true)},
		},
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: objs}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
	if err != nil {
		b.Fatal(err)
	}

	b.Run("sync", func(b *testing.B) {
		var bufBytes uint64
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
			bufBytes = r.residentBufferBytes
			_ = r.Close()
			sr.Close()
		}
		b.StopTimer()
		b.ReportMetric(float64(bufBytes)/1024, "gpu-buf-KB")
	})

	b.Run("async_uploader", func(b *testing.B) {
		var bufBytes uint64
		b.ReportAllocs()
		b.ResetTimer()
		for range b.N {
			sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
			u := render3d.NewUploader(nil, sr.Device(), render3d.UploaderOptions{
				BytesPerFrame: 256 * 1024,
				ChunkBytes:    64 * 1024,
				Workers:       2,
			})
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
			for {
				ready, sErr := r.SceneReady()
				if sErr != nil {
					_ = r.Close()
					_ = u.Close()
					sr.Close()
					b.Fatal(sErr)
				}
				if ready {
					break
				}
				u.Step()
				if u.Pending() > 0 {
					time.Sleep(50 * time.Microsecond)
				}
			}
			bufBytes = r.residentBufferBytes
			_ = r.Close()
			_ = u.Close()
			sr.Close()
		}
		b.StopTimer()
		b.ReportMetric(float64(bufBytes)/1024, "gpu-buf-KB")
	})
}

func BenchmarkCPUSkinnedColoredShadow5244(b *testing.B) {
	files := fstest.MapFS{
		"models/char.gltf": &fstest.MapFile{Data: makeBenchMultiPartSkinnedGLTF(b, 1, 4, 24, 24, 32)},
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers: []sceneformat.LayerDoc{{Name: "world", Objects: []sceneformat.ObjectDoc{
			{ID: "cam", PosZ: 8, Camera: &sceneformat.Camera3DDoc{Projection: sceneformat.ProjectionPerspective, Current: true}},
			{ID: "sun", RotX: -0.7, Light: &sceneformat.LightDoc{Kind: sceneformat.LightDirectional, Intensity: sceneformat.Float32(2), Shadows: true}},
			{ID: "char", Model: "models/char.gltf"},
		}}},
	}
	built, err := Build(doc, scene3d.NewScene().Root(), NewAssets(files))
	if err != nil {
		b.Fatal(err)
	}
	cam, _ := built.ActiveCamera(1)
	sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
	defer sr.Close()
	r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
		ColorFormat:        gpu.FormatRGBA8Unorm,
		DepthFormat:        gpu.FormatDepth24Plus,
		DisableGPUSkinning: true,
	})
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	r.SetViewport(16, 16)
	if _, err := r.PrepareScene(cam); err != nil {
		b.Fatal(err)
	}
	bufBytes := r.residentBufferBytes
	startUploads := r.gpuSkin.vertexUploads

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
	b.ReportMetric(float64(bufBytes)/1024, "gpu-buf-KB")
	b.ReportMetric(float64(r.gpuSkin.vertexUploads-startUploads)/float64(b.N), "vb-uploads/frame")
}
