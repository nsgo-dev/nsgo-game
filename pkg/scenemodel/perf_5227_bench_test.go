package scenemodel

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/gpu"
)

type perf5227GLBImage struct {
	bytes    []byte
	mimeType string
	name     string
	sampler  map[string]any // optional glTF sampler object
}

func perf5227EncodeJPEG(tb testing.TB, size, seed int) []byte {
	tb.Helper()
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x*3 + seed*29) & 0xff),
				G: uint8((y*5 + seed*43) & 0xff),
				B: uint8(((x ^ y) + seed*17) & 0xff),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 85}); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

func perf5227EncodePNG(tb testing.TB, size, seed int) []byte {
	tb.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := range size {
		for x := range size {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((128 + ((x + seed) & 0x1f)) & 0xff),
				G: uint8((128 + ((y + seed) & 0x1f)) & 0xff),
				B: 255,
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		tb.Fatal(err)
	}
	return buf.Bytes()
}

// perf5227MakeTexturedGridGLB encodes a valid GLB containing a rows x cols mesh
// (positions, normals, UVs, tangents, indices) with embedded baseColor and optional
// normal texture images.
func perf5227MakeTexturedGridGLB(tb testing.TB, seed, rows, cols int, baseImg perf5227GLBImage, normalImg *perf5227GLBImage) []byte {
	tb.Helper()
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

	nVerts := rows * cols
	posBytes := make([]byte, nVerts*12)
	nrmBytes := make([]byte, nVerts*12)
	uvBytes := make([]byte, nVerts*8)
	tanBytes := make([]byte, nVerts*16)
	minP := [3]float32{math.MaxFloat32, math.MaxFloat32, math.MaxFloat32}
	maxP := [3]float32{-math.MaxFloat32, -math.MaxFloat32, -math.MaxFloat32}
	zOff := float32(seed) * 0.01
	idxV := 0
	for r := range rows {
		for c := range cols {
			x := float32(c)/float32(cols-1) - 0.5
			y := float32(r)/float32(rows-1) - 0.5
			z := zOff + 0.02*float32(math.Sin(float64(r+c+seed)))
			for k, v := range [3]float32{x, y, z} {
				minP[k] = min(minP[k], v)
				maxP[k] = max(maxP[k], v)
			}
			binary.LittleEndian.PutUint32(posBytes[idxV*12+0:], math.Float32bits(x))
			binary.LittleEndian.PutUint32(posBytes[idxV*12+4:], math.Float32bits(y))
			binary.LittleEndian.PutUint32(posBytes[idxV*12+8:], math.Float32bits(z))

			binary.LittleEndian.PutUint32(nrmBytes[idxV*12+0:], math.Float32bits(0))
			binary.LittleEndian.PutUint32(nrmBytes[idxV*12+4:], math.Float32bits(0))
			binary.LittleEndian.PutUint32(nrmBytes[idxV*12+8:], math.Float32bits(1))

			binary.LittleEndian.PutUint32(uvBytes[idxV*8+0:], math.Float32bits(float32(c)/float32(cols-1)))
			binary.LittleEndian.PutUint32(uvBytes[idxV*8+4:], math.Float32bits(float32(r)/float32(rows-1)))

			binary.LittleEndian.PutUint32(tanBytes[idxV*16+0:], math.Float32bits(1))
			binary.LittleEndian.PutUint32(tanBytes[idxV*16+4:], math.Float32bits(0))
			binary.LittleEndian.PutUint32(tanBytes[idxV*16+8:], math.Float32bits(0))
			binary.LittleEndian.PutUint32(tanBytes[idxV*16+12:], math.Float32bits(1))
			idxV++
		}
	}

	nIndices := (rows - 1) * (cols - 1) * 6
	idxBytes := make([]byte, nIndices*4)
	off := 0
	for r := range rows - 1 {
		for c := range cols - 1 {
			i0 := uint32(r*cols + c)
			i1 := i0 + 1
			i2 := i0 + uint32(cols)
			i3 := i2 + 1
			for _, v := range [6]uint32{i0, i1, i2, i1, i3, i2} {
				binary.LittleEndian.PutUint32(idxBytes[off:], v)
				off += 4
			}
		}
	}

	posView := addView(posBytes, 34962)
	nrmView := addView(nrmBytes, 34962)
	uvView := addView(uvBytes, 34962)
	tanView := addView(tanBytes, 34962)
	idxView := addView(idxBytes, 34963)

	var images []any
	var textures []any
	var samplers []any
	addImgTex := func(img perf5227GLBImage) int {
		imgView := addView(img.bytes, 0)
		imgObj := map[string]any{
			"mimeType":   img.mimeType,
			"bufferView": imgView,
		}
		if img.name != "" {
			imgObj["name"] = img.name
		}
		imgIdx := len(images)
		images = append(images, imgObj)

		texObj := map[string]any{"source": imgIdx}
		if img.sampler != nil {
			sampIdx := len(samplers)
			samplers = append(samplers, img.sampler)
			texObj["sampler"] = sampIdx
		}
		texIdx := len(textures)
		textures = append(textures, texObj)
		return texIdx
	}

	baseTexIdx := addImgTex(baseImg)
	mat := map[string]any{
		"name": fmt.Sprintf("Mat_%d", seed),
		"pbrMetallicRoughness": map[string]any{
			"baseColorTexture": map[string]any{"index": baseTexIdx},
			"metallicFactor":   0.0,
			"roughnessFactor":  0.8,
		},
	}
	if normalImg != nil {
		normTexIdx := addImgTex(*normalImg)
		mat["normalTexture"] = map[string]any{"index": normTexIdx}
	}

	for bin.Len()%4 != 0 {
		bin.WriteByte(0)
	}

	doc := map[string]any{
		"asset":     map[string]any{"version": "2.0"},
		"scene":     0,
		"scenes":    []any{map[string]any{"nodes": []int{0}}},
		"nodes":     []any{map[string]any{"name": fmt.Sprintf("Prop_%d", seed), "mesh": 0}},
		"images":    images,
		"textures":  textures,
		"materials": []any{mat},
		"meshes": []any{map[string]any{
			"name": fmt.Sprintf("Mesh_%d", seed),
			"primitives": []any{map[string]any{
				"attributes": map[string]int{
					"POSITION":   0,
					"NORMAL":     1,
					"TEXCOORD_0": 2,
					"TANGENT":    3,
				},
				"indices":  4,
				"material": 0,
			}},
		}},
		"buffers":     []any{map[string]any{"byteLength": bin.Len()}},
		"bufferViews": views,
		"accessors": []any{
			map[string]any{"bufferView": posView, "componentType": 5126, "count": nVerts, "type": "VEC3", "min": minP[:], "max": maxP[:]},
			map[string]any{"bufferView": nrmView, "componentType": 5126, "count": nVerts, "type": "VEC3"},
			map[string]any{"bufferView": uvView, "componentType": 5126, "count": nVerts, "type": "VEC2"},
			map[string]any{"bufferView": tanView, "componentType": 5126, "count": nVerts, "type": "VEC4"},
			map[string]any{"bufferView": idxView, "componentType": 5125, "count": nIndices, "type": "SCALAR"},
		},
	}
	if len(samplers) > 0 {
		doc["samplers"] = samplers
	}
	jsonBytes, err := json.Marshal(doc)
	if err != nil {
		tb.Fatal(err)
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

func perf5227CountUniqueTextures(built *Built) int {
	seen := make(map[*Texture]struct{})
	add := func(t *Texture) {
		if t != nil {
			seen[t] = struct{}{}
		}
	}
	for _, d := range built.Drawables {
		if d == nil {
			continue
		}
		for i := range d.Parts {
			m := &d.Parts[i].Material
			add(m.BaseColorTexture)
			add(m.MetallicRoughnessTexture)
			add(m.NormalTexture)
			add(m.OcclusionTexture)
			add(m.EmissiveTexture)
		}
	}
	return len(seen)
}

func BenchmarkPerf5227CrossGLBSharedTextures(b *testing.B) {
	const (
		numGLBs = 16
		texSize = 512
	)
	sharedJPEG := perf5227EncodeJPEG(b, texSize, 1)
	sharedPNG := perf5227EncodePNG(b, texSize, 2)

	files := fstest.MapFS{}
	objs := make([]sceneformat.ObjectDoc, 0, numGLBs)
	for i := range numGLBs {
		path := fmt.Sprintf("models/prop_%02d.glb", i)
		files[path] = &fstest.MapFile{
			Data: perf5227MakeTexturedGridGLB(
				b, i, 4, 4,
				perf5227GLBImage{bytes: sharedJPEG, mimeType: "image/jpeg", name: fmt.Sprintf("albedo_%02d", i)},
				&perf5227GLBImage{bytes: sharedPNG, mimeType: "image/png", name: fmt.Sprintf("normal_%02d", i)},
			),
		}
		objs = append(objs, sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("prop_%02d", i),
			Model: path,
			X:     float32(i%4) * 2,
			PosZ:  float32(i/4) * 2,
		})
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "office", Objects: objs}},
	}
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 3, Y: 4, Z: 10}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3{X: 3, Y: 0, Z: 3}, math3d.Vec3Up())

	for _, packed := range []bool{false, true} {
		mode := "decoded"
		if packed {
			mode = "packed"
		}
		b.Run(mode, func(b *testing.B) {
			var (
				totalBuildNs   int64
				totalUploadNs  int64
				lastUniqueTex  int
				lastGPUTexCnt  int
				lastTexBytes   uint64
				lastResTexByte uint64
			)
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				assets := NewAssets(files)
				if packed {
					assets.KeepImagesPacked()
				}
				t0 := time.Now()
				built, err := Build(doc, scene3d.NewScene().Root(), assets)
				if err != nil {
					b.Fatal(err)
				}
				totalBuildNs += time.Since(t0).Nanoseconds()

				sr := gpu.NewSoftwareRendererFromConfig(16, 16, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
				t1 := time.Now()
				r, err := NewRenderer(nil, sr.Device(), built, RendererOptions{
					ColorFormat: gpu.FormatRGBA8Unorm,
					DepthFormat: gpu.FormatDepth24Plus,
				})
				if err != nil {
					sr.Close()
					b.Fatal(err)
				}
				stats, err := r.PrepareScene(cam)
				if err != nil {
					_ = r.Close()
					sr.Close()
					b.Fatal(err)
				}
				totalUploadNs += time.Since(t1).Nanoseconds()

				lastUniqueTex = perf5227CountUniqueTextures(built)
				lastGPUTexCnt = len(r.textures)
				lastTexBytes = stats.TextureBytes
				lastResTexByte = r.residentTextureBytes

				_ = r.Close()
				sr.Close()
			}
			b.StopTimer()
			b.ReportMetric(float64(lastUniqueTex), "unique-tex-ptrs")
			b.ReportMetric(float64(lastGPUTexCnt), "gpu-tex-count")
			b.ReportMetric(float64(lastTexBytes)/(1024*1024), "gpu-tex-MB")
			b.ReportMetric(float64(lastResTexByte)/(1024*1024), "resident-tex-MB")
			b.ReportMetric(float64(totalBuildNs)/float64(b.N)/1e6, "build-ms")
			b.ReportMetric(float64(totalUploadNs)/float64(b.N)/1e6, "upload-ms")
		})
	}
}

func BenchmarkPerf5227ColdBuildMultiGLB(b *testing.B) {
	const (
		numGLBs = 24
		rows    = 48
		cols    = 48
	)
	files := fstest.MapFS{}
	objs := make([]sceneformat.ObjectDoc, 0, numGLBs)
	for i := range numGLBs {
		path := fmt.Sprintf("models/asset_%02d.glb", i)
		jpegBytes := perf5227EncodeJPEG(b, 128, i+10)
		files[path] = &fstest.MapFile{
			Data: perf5227MakeTexturedGridGLB(
				b, i, rows, cols,
				perf5227GLBImage{bytes: jpegBytes, mimeType: "image/jpeg"},
				nil,
			),
		}
		objs = append(objs, sceneformat.ObjectDoc{
			ID:    fmt.Sprintf("asset_%02d", i),
			Model: path,
			X:     float32(i%6) * 2,
			PosZ:  float32(i/6) * 2,
		})
	}
	doc := &sceneformat.SceneDoc{
		Version: sceneformat.CurrentVersion,
		Layers:  []sceneformat.LayerDoc{{Name: "campus", Objects: objs}},
	}

	for _, packed := range []bool{true, false} {
		mode := "decoded"
		if packed {
			mode = "packed"
		}
		b.Run(mode, func(b *testing.B) {
			b.ReportAllocs()
			b.ResetTimer()
			for range b.N {
				assets := NewAssets(files)
				if packed {
					assets.KeepImagesPacked()
				}
				built, err := Build(doc, scene3d.NewScene().Root(), assets)
				if err != nil {
					b.Fatal(err)
				}
				if len(built.Drawables) != numGLBs {
					b.Fatalf("drawables = %d, want %d", len(built.Drawables), numGLBs)
				}
			}
		})
	}
}
