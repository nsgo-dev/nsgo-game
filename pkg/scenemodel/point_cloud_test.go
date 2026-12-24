package scenemodel_test

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"math"
	"slices"
	"strings"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/scenemodel"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

type pointTestModelResolver map[string]*gltf.Document

func (m pointTestModelResolver) Model(path string) (*gltf.Document, error) {
	return m[path], nil
}

// buildGLBWithPoints constructs a binary glTF 2.0 (.glb) containing:
//   - Node 0: ModePoints with POSITION + VEC4 COLOR_0 (red point in front of z=0)
//   - Node 1: ModePoints with POSITION + VEC3 COLOR_0 (green AlphaBlend points at z=-0.6: one behind occluder, one outside)
//   - Node 2: Indexed ModePoints with textured AlphaMask sprite (cyan opaque center, transparent outer border)
//   - Node 3: ModeTriangles opaque blue occluder quad at z=0
func buildGLBWithPoints(t *testing.T) []byte {
	t.Helper()

	var bin []byte
	type bvDesc struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
	}
	type accDesc struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}
	var bufferViews []bvDesc
	var accessors []accDesc

	appendVec3 := func(pts []math3d.Vec3) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		minV := [3]float32{pts[0].X, pts[0].Y, pts[0].Z}
		maxV := minV
		for _, p := range pts {
			for _, f := range [3]float32{p.X, p.Y, p.Z} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
			minV[0] = min(minV[0], p.X)
			minV[1] = min(minV[1], p.Y)
			minV[2] = min(minV[2], p.Z)
			maxV[0] = max(maxV[0], p.X)
			maxV[1] = max(maxV[1], p.Y)
			maxV[2] = max(maxV[2], p.Z)
		}
		bvIdx := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		accIdx := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bvIdx,
			ComponentType: 5126, // FLOAT
			Count:         len(pts),
			Type:          "VEC3",
			Min:           minV[:],
			Max:           maxV[:],
		})
		return accIdx
	}

	appendVec4 := func(cols []math3d.Vec4) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		for _, c := range cols {
			for _, f := range [4]float32{c.X, c.Y, c.Z, c.W} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
		}
		bvIdx := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		accIdx := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bvIdx,
			ComponentType: 5126,
			Count:         len(cols),
			Type:          "VEC4",
		})
		return accIdx
	}

	appendVec3Colors := func(cols []math3d.Vec3) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		for _, c := range cols {
			for _, f := range [3]float32{c.X, c.Y, c.Z} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
		}
		bvIdx := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		accIdx := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bvIdx,
			ComponentType: 5126,
			Count:         len(cols),
			Type:          "VEC3",
		})
		return accIdx
	}

	appendIndices := func(idxs []uint16) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		for _, idx := range idxs {
			bin = binary.LittleEndian.AppendUint16(bin, idx)
		}
		bvIdx := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		accIdx := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView:    bvIdx,
			ComponentType: 5123, // UNSIGNED_SHORT
			Count:         len(idxs),
			Type:          "SCALAR",
		})
		return accIdx
	}

	// Embedded 8x8 PNG sprite texture (opaque cyan 4x4 center, transparent outer border).
	spriteImg := image.NewNRGBA(image.Rect(0, 0, 8, 8))
	for y := range 8 {
		for x := range 8 {
			if x >= 2 && x < 6 && y >= 2 && y < 6 {
				spriteImg.SetNRGBA(x, y, color.NRGBA{R: 0, G: 255, B: 255, A: 255})
			} else {
				spriteImg.SetNRGBA(x, y, color.NRGBA{R: 255, G: 0, B: 255, A: 0})
			}
		}
	}
	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, spriteImg); err != nil {
		t.Fatalf("png.Encode: %v", err)
	}
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	imgBVOff := len(bin)
	bin = append(bin, pngBuf.Bytes()...)
	imgBVIdx := len(bufferViews)
	bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: imgBVOff, ByteLength: len(pngBuf.Bytes())})

	// 0: Front red point at (0, +0.2, +0.6)
	frontPos := appendVec3([]math3d.Vec3{{X: 0, Y: 0.2, Z: 0.6}})
	frontCol := appendVec4([]math3d.Vec4{{X: 1, Y: 0, Z: 0, W: 1}})

	// 1: Back green points (VEC3 COLOR_0): (0, -0.2, -0.6) occluded, (-1.4, -0.2, -0.6) visible
	backPos := appendVec3([]math3d.Vec3{{X: 0, Y: -0.2, Z: -0.6}, {X: -1.4, Y: -0.2, Z: -0.6}})
	backCol := appendVec3Colors([]math3d.Vec3{{X: 0, Y: 1, Z: 0}, {X: 0, Y: 1, Z: 0}})

	// 2: Indexed sprite point on right at (+1.4, 0, +0.2) — index 1 selects only the second position.
	spritePos := appendVec3([]math3d.Vec3{{X: 99, Y: 99, Z: 99}, {X: 1.4, Y: 0, Z: 0.2}})
	spriteIdx := appendIndices([]uint16{1})

	// 3: Opaque blue occluder quad at z = 0 spanning [-0.6, 0.6]^2
	occPos := appendVec3([]math3d.Vec3{
		{X: -0.6, Y: -0.6, Z: 0},
		{X: 0.6, Y: -0.6, Z: 0},
		{X: 0.6, Y: 0.6, Z: 0},
		{X: -0.6, Y: 0.6, Z: 0},
	})
	occIdx := appendIndices([]uint16{0, 1, 2, 0, 2, 3})

	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}

	gltfJSON := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"name": "main", "nodes": []int{0, 1, 2, 3}}},
		"buffers":     []any{map[string]any{"byteLength": len(bin)}},
		"bufferViews": bufferViews,
		"accessors":   accessors,
		"images": []any{
			map[string]any{"bufferView": imgBVIdx, "mimeType": "image/png"},
		},
		"samplers": []any{
			map[string]any{"magFilter": 9728, "minFilter": 9728, "wrapS": 33071, "wrapT": 33071}, // NEAREST + CLAMP_TO_EDGE
		},
		"textures": []any{
			map[string]any{"source": 0, "sampler": 0},
		},
		"materials": []any{
			map[string]any{
				"name":                 "opaque_white",
				"alphaMode":            "OPAQUE",
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}},
			},
			map[string]any{
				"name":                 "blend_white",
				"alphaMode":            "BLEND",
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 0.8}},
			},
			map[string]any{
				"name":        "mask_sprite",
				"alphaMode":   "MASK",
				"alphaCutoff": 0.5,
				"pbrMetallicRoughness": map[string]any{
					"baseColorFactor":  []float32{1, 1, 1, 1},
					"baseColorTexture": map[string]any{"index": 0},
				},
			},
			map[string]any{
				"name":                 "occluder_blue",
				"alphaMode":            "OPAQUE",
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 0, 1, 1}},
				"extensions":           map[string]any{"KHR_materials_unlit": map[string]any{}},
			},
		},
		"extensionsUsed": []string{"KHR_materials_unlit"},
		"meshes": []any{
			map[string]any{
				"name": "front_pts",
				"primitives": []any{map[string]any{
					"mode":       int(gltf.ModePoints),
					"material":   0,
					"attributes": map[string]int{"POSITION": frontPos, "COLOR_0": frontCol},
				}},
			},
			map[string]any{
				"name": "back_pts",
				"primitives": []any{map[string]any{
					"mode":       int(gltf.ModePoints),
					"material":   1,
					"attributes": map[string]int{"POSITION": backPos, "COLOR_0": backCol},
				}},
			},
			map[string]any{
				"name": "sprite_pts",
				"primitives": []any{map[string]any{
					"mode":       int(gltf.ModePoints),
					"material":   2,
					"indices":    spriteIdx,
					"attributes": map[string]int{"POSITION": spritePos},
				}},
			},
			map[string]any{
				"name": "occluder",
				"primitives": []any{map[string]any{
					"mode":       int(gltf.ModeTriangles),
					"material":   3,
					"indices":    occIdx,
					"attributes": map[string]int{"POSITION": occPos},
				}},
			},
		},
		"nodes": []any{
			map[string]any{"name": "front_node", "mesh": 0},
			map[string]any{"name": "back_node", "mesh": 1},
			map[string]any{"name": "sprite_node", "mesh": 2},
			map[string]any{"name": "occ_node", "mesh": 3},
		},
	}

	jsonBytes, err := json.Marshal(gltfJSON)
	if err != nil {
		t.Fatalf("json.Marshal glTF: %v", err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}

	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(bin)
	glb := make([]byte, 0, totalLen)
	glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67) // "glTF"
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(totalLen))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A) // "JSON"
	glb = append(glb, jsonBytes...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942) // "BIN\0"
	glb = append(glb, bin...)
	return glb
}

func TestGLTFModePointsBuildRenderAndDynamicLifecycle(t *testing.T) {
	glb := buildGLBWithPoints(t)
	parsed, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "gltf_points_test",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "points_model",
				Model: "points.glb",
			}},
		}},
	}

	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointTestModelResolver{"points.glb": parsed})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.PointClouds) != 3 {
		t.Fatalf("len(built.PointClouds) = %d, want 3", len(built.PointClouds))
	}
	if built.PointClouds[0].Cloud.Count() != 1 || len(built.PointClouds[0].Cloud.LinearColors) != 1 {
		t.Fatalf("point cloud 0 unexpected count/colors: %+v", built.PointClouds[0].Cloud)
	}
	if built.PointClouds[1].Cloud.Count() != 2 || built.PointClouds[1].Material.AlphaMode != render3d.AlphaBlend {
		t.Fatalf("point cloud 1 unexpected count/alphaMode: %d / %v", built.PointClouds[1].Cloud.Count(), built.PointClouds[1].Material.AlphaMode)
	}
	// Indexed ModePoints selected only index 1 at (1.4, 0, 0.2), and carries BaseColorTexture + AlphaMask.
	if built.PointClouds[2].Cloud.Count() != 1 || built.PointClouds[2].Cloud.Positions[0] != (math3d.Vec3{X: 1.4, Y: 0, Z: 0.2}) {
		t.Fatalf("indexed point cloud 2 positions = %+v, want [(1.4, 0, 0.2)]", built.PointClouds[2].Cloud.Positions)
	}
	if built.PointClouds[2].Material.BaseColorTexture == nil || built.PointClouds[2].Material.AlphaMode != render3d.AlphaMask {
		t.Fatalf("point cloud 2 expected textured AlphaMask material")
	}

	// Make points larger so alpha-mask border discard is clearly testable.
	built.PointClouds[0].Size = 12
	built.PointClouds[1].Size = 12
	built.PointClouds[2].Size = 20

	countTracked := func() int {
		n := 0
		for _, r := range render3d.Resources() {
			if r.Owner == "point_cloud" {
				n++
			}
		}
		return n
	}
	beforeTracked := countTracked()

	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.gltf_points",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("scenemodel.NewRenderer: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	renderFrame := func() *image.RGBA {
		renderer.BeginFrame()
		if _, err := renderer.Prepare(cam, render3d.LightRig{}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		renderer.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		return sr.Image()
	}

	img := renderFrame()

	var redCenter, greenCenter, greenLeft, cyanRight, magentaRight int
	for y := range sz {
		for x := range sz {
			c := img.RGBAAt(x, y)
			if x >= sz/2-12 && x <= sz/2+12 {
				if c.R > 200 && c.G < 40 && c.B < 40 {
					redCenter++
				}
				if c.G > 140 && c.R < 40 && c.B < 40 {
					greenCenter++
				}
			}
			if x < sz/2-15 && c.G > 140 && c.R < 40 && c.B < 40 {
				greenLeft++
			}
			if x > sz/2+15 {
				if c.G > 200 && c.B > 200 && c.R < 40 {
					cyanRight++
				}
				if c.R > 150 && c.B > 150 && c.G < 40 {
					magentaRight++
				}
			}
		}
	}

	if redCenter < 80 {
		t.Errorf("expected front red glTF ModePoints visible over blue occluder, got %d px", redCenter)
	}
	if greenCenter != 0 {
		t.Errorf("expected back green glTF ModePoints occluded behind blue quad at center, got %d px", greenCenter)
	}
	if greenLeft < 60 {
		t.Errorf("expected unoccluded left green glTF ModePoints visible, got %d px", greenLeft)
	}
	if cyanRight < 40 {
		t.Errorf("expected textured AlphaMask cyan sprite center visible on right, got %d px", cyanRight)
	}
	if magentaRight != 0 {
		t.Errorf("expected transparent magenta border of AlphaMask sprite discarded, got %d px", magentaRight)
	}

	// Visibility toggle & node transform movement.
	built.PointClouds[0].Node.SetVisible(false)
	imgHidden := renderFrame()
	for y := range sz {
		for x := sz/2 - 12; x <= sz/2+12; x++ {
			c := imgHidden.RGBAAt(x, y)
			if c.R > 200 && c.G < 40 && c.B < 40 {
				t.Fatalf("hidden ModePoints node still rendered red pixel at (%d,%d)", x, y)
			}
		}
	}
	built.PointClouds[0].Node.SetVisible(true)

	findRedMeanY := func(im *image.RGBA) float64 {
		sumY, cnt := 0, 0
		for y := range sz {
			for x := sz/2 - 12; x <= sz/2+12; x++ {
				c := im.RGBAAt(x, y)
				if c.R > 200 && c.G < 40 && c.B < 40 {
					sumY += y
					cnt++
				}
			}
		}
		if cnt == 0 {
			return -1
		}
		return float64(sumY) / float64(cnt)
	}
	yBefore := findRedMeanY(img)
	built.PointClouds[0].Node.SetPosition(math3d.Vec3{X: 0, Y: 0.8, Z: 0})
	yAfter := findRedMeanY(renderFrame())
	if !(yAfter >= 0) || !(yAfter < yBefore-8) {
		t.Fatalf("node transform failed to move ModePoints upward: yBefore=%.1f, yAfter=%.1f", yBefore, yAfter)
	}

	// Dynamic Add / Remove of a Built containing PointClouds.
	dynNode := scene3d.NewNode("dyn_pts")
	dynBuilt := &scenemodel.Built{
		PointClouds: []*scenemodel.PointCloudDrawable{{
			Node:   dynNode,
			Object: "dyn_pts",
			Cloud: render3d.PointCloud{
				Positions:    []math3d.Vec3{{X: 0, Y: -1.3, Z: 0.6}},
				LinearColors: [][4]float32{{1, 1, 0, 1}},
			},
			Material:    scenemodel.Material{BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, AlphaMode: render3d.AlphaOpaque},
			Size:        12,
			LocalBounds: math3d.AABB{Min: math3d.Vec3{X: 0, Y: -1.3, Z: 0.6}, Max: math3d.Vec3{X: 0, Y: -1.3, Z: 0.6}},
		}},
	}
	h, err := renderer.Add(dynBuilt)
	if err != nil {
		t.Fatalf("renderer.Add(dynBuilt): %v", err)
	}
	imgAdded := renderFrame()
	yellowAdded := 0
	for y := sz / 2; y < sz; y++ {
		for x := range sz {
			c := imgAdded.RGBAAt(x, y)
			if c.R > 200 && c.G > 200 && c.B < 40 {
				yellowAdded++
			}
		}
	}
	if yellowAdded < 60 {
		t.Fatalf("expected dynamically added yellow point cloud visible, got %d px", yellowAdded)
	}

	renderer.Remove(h)
	imgRemoved := renderFrame()
	for y := sz / 2; y < sz; y++ {
		for x := range sz {
			c := imgRemoved.RGBAAt(x, y)
			if c.R > 200 && c.G > 200 && c.B < 40 {
				t.Fatalf("removed dynamic point cloud still rendered yellow pixel at (%d,%d)", x, y)
			}
		}
	}

	if err := renderer.Close(); err != nil {
		t.Fatalf("renderer.Close: %v", err)
	}
	if got := countTracked(); got != beforeTracked {
		t.Fatalf("tracked point_cloud resources after renderer.Close = %d, want %d (leak!)", got, beforeTracked)
	}
}

func TestGLTFModePointsNormalizedColorsControlsSanitizationAndFog(t *testing.T) {
	// 1. Build a GLB with UNSIGNED_BYTE normalized VEC3 COLOR_0 and UNSIGNED_SHORT normalized VEC4 COLOR_0.
	var bin []byte
	type bvDesc struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
	}
	type accDesc struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Normalized    bool      `json:"normalized,omitempty"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}
	var bufferViews []bvDesc
	var accessors []accDesc

	appendVec3 := func(pts []math3d.Vec3) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		minV := [3]float32{pts[0].X, pts[0].Y, pts[0].Z}
		maxV := minV
		for _, p := range pts {
			for _, f := range [3]float32{p.X, p.Y, p.Z} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
			minV[0], maxV[0] = min(minV[0], p.X), max(maxV[0], p.X)
			minV[1], maxV[1] = min(minV[1], p.Y), max(maxV[1], p.Y)
			minV[2], maxV[2] = min(minV[2], p.Z), max(maxV[2], p.Z)
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView: bv, ComponentType: 5126, Count: len(pts), Type: "VEC3", Min: minV[:], Max: maxV[:],
		})
		return acc
	}

	// Left point: UNSIGNED_BYTE normalized VEC3 (255, 0, 0) -> red
	u8Pos := appendVec3([]math3d.Vec3{{X: -1.0, Y: 0.4, Z: 0.5}})
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	u8Off := len(bin)
	bin = append(bin, 255, 0, 0, 0) // 3 bytes + pad
	u8BV := len(bufferViews)
	bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: u8Off, ByteLength: 3})
	u8Col := len(accessors)
	accessors = append(accessors, accDesc{
		BufferView: u8BV, ComponentType: 5121, Normalized: true, Count: 1, Type: "VEC3",
	})

	// Right point: UNSIGNED_SHORT normalized VEC4 (0, 65535, 65535, 65535) -> cyan
	u16Pos := appendVec3([]math3d.Vec3{{X: 1.0, Y: 0.4, Z: 0.5}})
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	u16Off := len(bin)
	for _, v := range []uint16{0, 65535, 65535, 65535} {
		bin = binary.LittleEndian.AppendUint16(bin, v)
	}
	u16BV := len(bufferViews)
	bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: u16Off, ByteLength: 8})
	u16Col := len(accessors)
	accessors = append(accessors, accDesc{
		BufferView: u16BV, ComponentType: 5123, Normalized: true, Count: 1, Type: "VEC4",
	})

	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	gltfJSON := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"name": "main", "nodes": []int{0, 1}}},
		"buffers":     []any{map[string]any{"byteLength": len(bin)}},
		"bufferViews": bufferViews,
		"accessors":   accessors,
		"meshes": []any{
			map[string]any{"name": "u8_pts", "primitives": []any{map[string]any{
				"mode": int(gltf.ModePoints), "attributes": map[string]int{"POSITION": u8Pos, "COLOR_0": u8Col},
			}}},
			map[string]any{"name": "u16_pts", "primitives": []any{map[string]any{
				"mode": int(gltf.ModePoints), "attributes": map[string]int{"POSITION": u16Pos, "COLOR_0": u16Col},
			}}},
		},
		"nodes": []any{
			map[string]any{"name": "u8_node", "mesh": 0},
			map[string]any{"name": "u16_node", "mesh": 1},
		},
	}
	jsonBytes, err := json.Marshal(gltfJSON)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(bin)
	glb := make([]byte, 0, totalLen)
	glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67)
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(totalLen))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A)
	glb = append(glb, jsonBytes...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942)
	glb = append(glb, bin...)

	parsed, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load normalized COLOR_0: %v", err)
	}

	f32p := func(v float32) *float32 { return &v }
	fvDensity := float32(0.05)
	sceneDoc := &sceneformat.SceneDoc{
		Version: 4,
		Name:    "gltf_points_extras",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{
				{ID: "norm_pts", Model: "norm.glb"},
				{
					ID:     "occ_box",
					Mesh:   "box",
					PosZ:   0,
					ScaleX: f32p(1.2),
					ScaleY: f32p(1.2),
					ScaleZ: f32p(0.1),
					Tint:   "#0000ff",
				},
				{
					ID:     "fog_box",
					PosZ:   -2,
					ScaleX: f32p(4),
					ScaleY: f32p(4),
					ScaleZ: f32p(2),
					FogVolume: &sceneformat.FogVolumeDoc{
						Density: &fvDensity,
						Color:   "#203040",
					},
				},
			},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointTestModelResolver{"norm.glb": parsed})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.PointClouds) != 2 {
		t.Fatalf("len(built.PointClouds) = %d, want 2", len(built.PointClouds))
	}
	built.PointClouds[0].Size = 14
	built.PointClouds[1].Size = 14
	// Put u16_node on Layer 2 so LayerMask filtering can be verified.
	built.PointClouds[1].Node.Layer = 1 << 1

	// Add programmatic PointCloudDrawables for:
	// (a) NoDepthTest + RenderOrder overlay point BEHIND blue box (z = -1) -> must draw OVER blue box!
	overlayNode := scene3d.NewNode("overlay_pts")
	overlayNode.RenderOrder = 10
	_ = root.AddChild(overlayNode)
	built.PointClouds = append(built.PointClouds, &scenemodel.PointCloudDrawable{
		Node:   overlayNode,
		Object: "overlay_pts",
		Cloud: render3d.PointCloud{
			Positions:    []math3d.Vec3{{X: 0, Y: 0.25, Z: -1.0}},
			LinearColors: [][4]float32{{1, 1, 0, 1}},
		},
		Material: scenemodel.Material{
			BaseColor:   math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			AlphaMode:   render3d.AlphaOpaque,
			NoDepthTest: true,
		},
		Size:        12,
		LocalBounds: math3d.AABB{Min: math3d.Vec3{X: 0, Y: 0.25, Z: -1.0}, Max: math3d.Vec3{X: 0, Y: 0.25, Z: -1.0}},
	})

	// (b) Transparent AlphaBlend green point in front of box -> must render in FogVolume path!
	fogTransNode := scene3d.NewNode("fog_trans_pts")
	_ = root.AddChild(fogTransNode)
	built.PointClouds = append(built.PointClouds, &scenemodel.PointCloudDrawable{
		Node:   fogTransNode,
		Object: "fog_trans_pts",
		Cloud: render3d.PointCloud{
			Positions:    []math3d.Vec3{{X: 0, Y: -0.35, Z: 0.6}},
			LinearColors: [][4]float32{{0, 1, 0, 1}},
		},
		Material: scenemodel.Material{
			BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 0.9},
			AlphaMode: render3d.AlphaBlend,
		},
		Size:        12,
		LocalBounds: math3d.AABB{Min: math3d.Vec3{X: 0, Y: -0.35, Z: 0.6}, Max: math3d.Vec3{X: 0, Y: -0.35, Z: 0.6}},
	})

	// (c) Unsanitized material values (NaN/negative BaseColor, Emissive, Size) -> must sanitize and still render magenta!
	badMatNode := scene3d.NewNode("sanitized_pts")
	_ = root.AddChild(badMatNode)
	nan := float32(math.NaN())
	built.PointClouds = append(built.PointClouds, &scenemodel.PointCloudDrawable{
		Node:   badMatNode,
		Object: "sanitized_pts",
		Cloud: render3d.PointCloud{
			Positions:    []math3d.Vec3{{X: -1.2, Y: -0.8, Z: 0.5}},
			LinearColors: [][4]float32{{1, 0, 1, 1}},
		},
		Material: scenemodel.Material{
			BaseColor: math3d.Vec4{X: 1, Y: -2, Z: 1, W: nan},
			Emissive:  math3d.Vec3{X: -1, Y: nan, Z: 0},
			AlphaMode: render3d.AlphaOpaque,
		},
		Size:        -5, // sanitized -> 0 -> DefaultPointSize
		LocalBounds: math3d.AABB{Min: math3d.Vec3{X: -1.2, Y: -0.8, Z: 0.5}, Max: math3d.Vec3{X: -1.2, Y: -0.8, Z: 0.5}},
	})

	// (d) SizeAttenuation=true point whose center is slightly OUTSIDE the right frustum edge
	//     (at z=0, camera z=4, fov=60deg -> half-width at z=0 is 4*tan(30deg) ≈ 2.309).
	//     Center at x=2.55 is outside frustum, but world-space Size=1.2 (radius 0.6) extends to x=1.95 (inside!).
	edgeNode := scene3d.NewNode("edge_atten_pts")
	_ = root.AddChild(edgeNode)
	built.PointClouds = append(built.PointClouds, &scenemodel.PointCloudDrawable{
		Node:   edgeNode,
		Object: "edge_atten_pts",
		Cloud: render3d.PointCloud{
			Positions:    []math3d.Vec3{{X: 2.55, Y: -0.8, Z: 0.0}},
			LinearColors: [][4]float32{{1, 0.5, 0, 1}},
		},
		Material: scenemodel.Material{
			BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
			AlphaMode: render3d.AlphaOpaque,
		},
		Size:            1.2,
		SizeAttenuation: true,
		LocalBounds:     math3d.AABB{Min: math3d.Vec3{X: 2.55, Y: -0.8, Z: 0.0}, Max: math3d.Vec3{X: 2.55, Y: -0.8, Z: 0.0}},
	})

	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.gltf_points_extras",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("scenemodel.NewRenderer: %v", err)
	}
	defer renderer.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	renderFrame := func() *image.RGBA {
		renderer.BeginFrame()
		if _, err := renderer.Prepare(cam, render3d.LightRig{}); err != nil {
			t.Fatalf("Prepare: %v", err)
		}
		enc := dev.BeginEncoder()
		renderer.RecordScene(enc, gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{
				LoadOp:     gpu.LoadClear,
				StoreOp:    gpu.StoreStore,
				ClearColor: core.RGB(0x000000),
			}},
			DepthStencil: &gpu.DepthStencilAttachment{
				DepthLoadOp:  gpu.LoadClear,
				DepthStoreOp: gpu.StoreStore,
				ClearDepth:   1.0,
			},
		})
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer error: %v", err)
		}
		return sr.Image()
	}

	img := renderFrame()
	var redU8, cyanU16, yellowOverlay, greenFogTrans, magentaSanitized, orangeEdge int
	for y := range sz {
		for x := range sz {
			c := img.RGBAAt(x, y)
			if x < sz/2 && y < sz/2 && c.R > 200 && c.G < 40 && c.B < 40 {
				redU8++
			}
			if x > sz/2 && y < sz/2 && c.G > 200 && c.B > 200 && c.R < 40 {
				cyanU16++
			}
			if x >= sz/2-12 && x <= sz/2+12 && y < sz/2 && c.R > 200 && c.G > 200 && c.B < 40 {
				yellowOverlay++
			}
			if x >= sz/2-12 && x <= sz/2+12 && y > sz/2 && c.G > 140 && c.R < 40 && c.B < 60 {
				greenFogTrans++
			}
			if x < sz/2 && y > sz/2 && c.R > 200 && c.B > 200 && c.G < 40 {
				magentaSanitized++
			}
			if x > sz-24 && y > sz/2 && c.R > 200 && c.G > 120 && c.G < 220 && c.B < 40 {
				orangeEdge++
			}
		}
	}
	if redU8 < 80 {
		t.Errorf("UNSIGNED_BYTE normalized COLOR_0 red point = %d px, want >= 80", redU8)
	}
	if cyanU16 < 80 {
		t.Errorf("UNSIGNED_SHORT normalized COLOR_0 cyan point = %d px, want >= 80", cyanU16)
	}
	if yellowOverlay < 60 {
		t.Errorf("NoDepthTest yellow overlay point behind box = %d px, want >= 60", yellowOverlay)
	}
	if greenFogTrans < 50 {
		t.Errorf("AlphaBlend green point in FogVolume scene = %d px, want >= 50", greenFogTrans)
	}
	if magentaSanitized < 8 {
		t.Errorf("sanitized NaN/negative material point = %d px, want >= 8", magentaSanitized)
	}
	if orangeEdge < 20 {
		t.Errorf("SizeAttenuation=true edge point (center outside frustum, radius overlapping) was culled: %d px", orangeEdge)
	}

	// LayerMask filtering: mask to layer 1 only -> cyan point on layer 2 disappears, red point on layer 1 stays.
	renderer.SetLayerMask(1)
	imgLayer1 := renderFrame()
	var cyanFiltered, redKept int
	for y := 0; y < sz/2; y++ {
		for x := range sz {
			c := imgLayer1.RGBAAt(x, y)
			if x > sz/2 && c.G > 200 && c.B > 200 && c.R < 40 {
				cyanFiltered++
			}
			if x < sz/2 && c.R > 200 && c.G < 40 && c.B < 40 {
				redKept++
			}
		}
	}
	if cyanFiltered != 0 || redKept < 80 {
		t.Fatalf("LayerMask(1): cyanFiltered=%d (want 0), redKept=%d (want >= 80)", cyanFiltered, redKept)
	}
	renderer.SetLayerMask(0)

	// SetScissorRect clips the right half (x >= sz/2) cleanly.
	renderer.SetScissorRect(0, 0, sz/2, sz)
	imgScissor := renderFrame()
	for y := 0; y < sz/2; y++ {
		for x := sz / 2; x < sz; x++ {
			c := imgScissor.RGBAAt(x, y)
			if c.G > 200 && c.B > 200 && c.R < 40 {
				t.Fatalf("SetScissorRect failed to clip cyan point at (%d,%d)", x, y)
			}
		}
	}
	renderer.ClearScissorRect()

	// SetViewportRect confines rendering into the top-left quadrant (sz/2 x sz/2).
	renderer.SetViewportRect(0, 0, sz/2, sz/2)
	imgVP := renderFrame()
	var bottomRightLit int
	for y := sz / 2; y < sz; y++ {
		for x := sz / 2; x < sz; x++ {
			c := imgVP.RGBAAt(x, y)
			if c.R > 10 || c.G > 10 || c.B > 10 {
				bottomRightLit++
			}
		}
	}
	if bottomRightLit != 0 {
		t.Fatalf("SetViewportRect(0,0,sz/2,sz/2) leaked %d lit pixels into bottom-right quadrant", bottomRightLit)
	}
	renderer.ClearViewportRect()
}

func TestGLTFModePointsPerPointSizesRender(t *testing.T) {
	var bin []byte
	type bvDesc struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
	}
	type accDesc struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}
	var bufferViews []bvDesc
	var accessors []accDesc

	appendVec3 := func(pts []math3d.Vec3) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		minV := [3]float32{pts[0].X, pts[0].Y, pts[0].Z}
		maxV := minV
		for _, p := range pts {
			for _, f := range [3]float32{p.X, p.Y, p.Z} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
			minV[0], maxV[0] = min(minV[0], p.X), max(maxV[0], p.X)
			minV[1], maxV[1] = min(minV[1], p.Y), max(maxV[1], p.Y)
			minV[2], maxV[2] = min(minV[2], p.Z), max(maxV[2], p.Z)
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView: bv, ComponentType: 5126, Count: len(pts), Type: "VEC3", Min: minV[:], Max: maxV[:],
		})
		return acc
	}
	appendVec4 := func(cols []math3d.Vec4) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		for _, c := range cols {
			for _, f := range [4]float32{c.X, c.Y, c.Z, c.W} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView: bv, ComponentType: 5126, Count: len(cols), Type: "VEC4",
		})
		return acc
	}
	appendScalars := func(vals []float32) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		for _, f := range vals {
			bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView: bv, ComponentType: 5126, Count: len(vals), Type: "SCALAR",
		})
		return acc
	}
	appendIndices := func(idxs []uint16) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		for _, idx := range idxs {
			bin = binary.LittleEndian.AppendUint16(bin, idx)
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView: bv, ComponentType: 5123, Count: len(idxs), Type: "SCALAR",
		})
		return acc
	}

	// Node 0: Non-indexed _RADIUS (small red on top-left, large green on top-right).
	radPos := appendVec3([]math3d.Vec3{{X: -0.9, Y: 0.7, Z: 0}, {X: 0.9, Y: 0.7, Z: 0}})
	radCol := appendVec4([]math3d.Vec4{{X: 1, Y: 0, Z: 0, W: 1}, {X: 0, Y: 1, Z: 0, W: 1}})
	radVal := appendScalars([]float32{0.12, 0.45})

	// Node 1: Indexed _SIZE (vertex 0 skipped, vertex 1 small blue on bottom-left, vertex 2 large yellow on bottom-right).
	sizePos := appendVec3([]math3d.Vec3{{X: 99, Y: 99, Z: 99}, {X: -0.9, Y: -0.7, Z: 0}, {X: 0.9, Y: -0.7, Z: 0}})
	sizeCol := appendVec4([]math3d.Vec4{{X: 1, Y: 1, Z: 1, W: 1}, {X: 0, Y: 0, Z: 1, W: 1}, {X: 1, Y: 1, Z: 0, W: 1}})
	sizeVal := appendScalars([]float32{50.0, 1.0, 4.5})
	sizeIdx := appendIndices([]uint16{1, 2})

	// Node 2: Both _RADIUS and _SIZE present -> _RADIUS takes precedence.
	bothPos := appendVec3([]math3d.Vec3{{X: 0, Y: 0, Z: -10}})
	bothRad := appendScalars([]float32{0.25})
	bothSize := appendScalars([]float32{9.0})

	// Node 3: No size attribute -> defaults unchanged.
	plainPos := appendVec3([]math3d.Vec3{{X: 0, Y: 0, Z: -12}})

	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	gltfJSON := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"name": "main", "nodes": []int{0, 1, 2, 3}}},
		"buffers":     []any{map[string]any{"byteLength": len(bin)}},
		"bufferViews": bufferViews,
		"accessors":   accessors,
		"meshes": []any{
			map[string]any{"name": "radius_pts", "primitives": []any{map[string]any{
				"mode": int(gltf.ModePoints),
				"attributes": map[string]int{
					"POSITION": radPos, "COLOR_0": radCol, "_RADIUS": radVal,
				},
			}}},
			map[string]any{"name": "size_pts", "primitives": []any{map[string]any{
				"mode":    int(gltf.ModePoints),
				"indices": sizeIdx,
				"attributes": map[string]int{
					"POSITION": sizePos, "COLOR_0": sizeCol, "_SIZE": sizeVal,
				},
			}}},
			map[string]any{"name": "both_pts", "primitives": []any{map[string]any{
				"mode": int(gltf.ModePoints),
				"attributes": map[string]int{
					"POSITION": bothPos, "_RADIUS": bothRad, "_SIZE": bothSize,
				},
			}}},
			map[string]any{"name": "plain_pts", "primitives": []any{map[string]any{
				"mode":       int(gltf.ModePoints),
				"attributes": map[string]int{"POSITION": plainPos},
			}}},
		},
		"nodes": []any{
			map[string]any{"name": "radius_node", "mesh": 0},
			map[string]any{"name": "size_node", "mesh": 1},
			map[string]any{"name": "both_node", "mesh": 2},
			map[string]any{"name": "plain_node", "mesh": 3},
		},
	}

	jsonBytes, err := json.Marshal(gltfJSON)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(bin)
	glb := make([]byte, 0, totalLen)
	glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67)
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(totalLen))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A)
	glb = append(glb, jsonBytes...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942)
	glb = append(glb, bin...)

	parsed, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "gltf_point_sizes",
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "sized_points", Model: "sized.glb"}},
		}},
	}
	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, pointTestModelResolver{"sized.glb": parsed})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.PointClouds) != 4 {
		t.Fatalf("len(built.PointClouds) = %d, want 4", len(built.PointClouds))
	}

	// Verify _RADIUS sets world-space diameter (2 * radius) with Size=1 and SizeAttenuation=true,
	// expands Node.LocalBounds by maxRadius, and keeps PointCloudDrawable.LocalBounds unpadded.
	radCloud := built.PointClouds[0]
	if radCloud.Size != 1 || !radCloud.SizeAttenuation {
		t.Fatalf("_RADIUS cloud: Size=%v SizeAttenuation=%v, want 1 / true", radCloud.Size, radCloud.SizeAttenuation)
	}
	if !slices.Equal(radCloud.Cloud.Sizes, []float32{0.24, 0.90}) {
		t.Fatalf("_RADIUS cloud Sizes = %v, want [0.24 0.9]", radCloud.Cloud.Sizes)
	}
	if !(math.Abs(float64(radCloud.LocalBounds.Min.X-(-0.9))) <= 1e-5) || !(math.Abs(float64(radCloud.LocalBounds.Max.X-0.9)) <= 1e-5) {
		t.Fatalf("_RADIUS drawable LocalBounds = %+v, want unpadded centers", radCloud.LocalBounds)
	}
	nb := radCloud.Node.LocalBounds
	if !(math.Abs(float64(nb.Min.X-(-1.35))) <= 1e-5) || !(math.Abs(float64(nb.Max.X-1.35)) <= 1e-5) ||
		!(math.Abs(float64(nb.Min.Y-0.25)) <= 1e-5) || !(math.Abs(float64(nb.Max.Y-1.15)) <= 1e-5) ||
		!(math.Abs(float64(nb.Min.Z-(-0.45))) <= 1e-5) || !(math.Abs(float64(nb.Max.Z-0.45)) <= 1e-5) {
		t.Fatalf("_RADIUS Node.LocalBounds = %+v, want padded by maxRadius 0.45", nb)
	}

	// Verify indexed _SIZE gathers through index buffer with Size=DefaultPointSize and SizeAttenuation=false.
	sizeCloud := built.PointClouds[1]
	if sizeCloud.Size != render3d.DefaultPointSize || sizeCloud.SizeAttenuation {
		t.Fatalf("_SIZE cloud: Size=%v SizeAttenuation=%v, want %v / false", sizeCloud.Size, sizeCloud.SizeAttenuation, render3d.DefaultPointSize)
	}
	if !slices.Equal(sizeCloud.Cloud.Sizes, []float32{1.0, 4.5}) {
		t.Fatalf("indexed _SIZE cloud Sizes = %v, want [1 4.5]", sizeCloud.Cloud.Sizes)
	}

	// Verify _RADIUS precedence over _SIZE.
	bothCloud := built.PointClouds[2]
	if bothCloud.Size != 1 || !bothCloud.SizeAttenuation || !slices.Equal(bothCloud.Cloud.Sizes, []float32{0.5}) {
		t.Fatalf("_RADIUS+_SIZE precedence: Size=%v SizeAttenuation=%v Sizes=%v, want 1 / true / [0.5]",
			bothCloud.Size, bothCloud.SizeAttenuation, bothCloud.Cloud.Sizes)
	}

	// Verify primitive without size attribute is unchanged.
	plainCloud := built.PointClouds[3]
	if plainCloud.Size != render3d.DefaultPointSize || plainCloud.SizeAttenuation || len(plainCloud.Cloud.Sizes) != 0 {
		t.Fatalf("plain cloud: Size=%v SizeAttenuation=%v Sizes=%v, want %v / false / empty",
			plainCloud.Size, plainCloud.SizeAttenuation, plainCloud.Cloud.Sizes, render3d.DefaultPointSize)
	}

	// Hide background helper clouds so GPU pixel counts measure only nodes 0 and 1.
	bothCloud.Node.SetVisible(false)
	plainCloud.Node.SetVisible(false)

	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.gltf_point_sizes",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("scenemodel.NewRenderer: %v", err)
	}
	defer renderer.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

	renderer.BeginFrame()
	if _, err := renderer.Prepare(cam, render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	renderer.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	img := sr.Image()

	var redSmallRad, greenLargeRad, blueSmallSize, yellowLargeSize int
	for y := range sz {
		for x := range sz {
			c := img.RGBAAt(x, y)
			if y < sz/2 {
				if x < sz/2 && c.R > 200 && c.G < 40 && c.B < 40 {
					redSmallRad++
				}
				if x >= sz/2 && c.G > 200 && c.R < 40 && c.B < 40 {
					greenLargeRad++
				}
			} else {
				if x < sz/2 && c.B > 200 && c.R < 40 && c.G < 40 {
					blueSmallSize++
				}
				if x >= sz/2 && c.R > 200 && c.G > 200 && c.B < 40 {
					yellowLargeSize++
				}
			}
		}
	}

	if redSmallRad < 9 || greenLargeRad < redSmallRad*4 {
		t.Errorf("non-indexed _RADIUS pixel counts: small red=%d, large green=%d (want red>=9 and green>=4*red)",
			redSmallRad, greenLargeRad)
	}
	if blueSmallSize < 9 || yellowLargeSize < blueSmallSize*4 {
		t.Errorf("indexed _SIZE pixel counts: small blue=%d, large yellow=%d (want blue>=9 and yellow>=4*blue)",
			blueSmallSize, yellowLargeSize)
	}
}

func TestGLTFModePointsPerPointSizeErrorsAndSanitization(t *testing.T) {
	buildSinglePrim := func(prim gltf.Primitive) (*scenemodel.Built, error) {
		doc := &gltf.Document{
			Scene:  0,
			Scenes: []gltf.Scene{{Name: "main", Roots: []int{0}}},
			Nodes: []gltf.Node{{
				Name:     "pts",
				Parent:   -1,
				Mesh:     0,
				Skin:     -1,
				Camera:   -1,
				Light:    -1,
				Rotation: math3d.QuatIdentity(),
				Scale:    math3d.Vec3One(),
			}},
			Meshes: []gltf.Mesh{{Name: "pts_mesh", Primitives: []gltf.Primitive{prim}}},
		}
		sceneDoc := &sceneformat.SceneDoc{
			Version: 2,
			Name:    "err_test",
			Layers: []sceneformat.LayerDoc{{
				Name:    "main",
				Objects: []sceneformat.ObjectDoc{{ID: "pts_obj", Model: "pts.glb"}},
			}},
		}
		return scenemodel.Build(sceneDoc, scene3d.NewNode("root"), pointTestModelResolver{"pts.glb": doc})
	}

	pos2 := []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}}

	errCases := []struct {
		name    string
		prim    gltf.Primitive
		wantSub string
	}{
		{
			name: "radius_too_few",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Custom:    map[string]gltf.CustomAttribute{"_RADIUS": {Components: 1, Data: []float32{0.5}}},
			},
			wantSub: "1 _RADIUS values for 2 positions",
		},
		{
			name: "radius_too_many",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Custom:    map[string]gltf.CustomAttribute{"_RADIUS": {Components: 1, Data: []float32{0.5, 0.5, 0.5}}},
			},
			wantSub: "3 _RADIUS values for 2 positions",
		},
		{
			name: "size_mismatch",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Custom:    map[string]gltf.CustomAttribute{"_SIZE": {Components: 1, Data: []float32{1.0}}},
			},
			wantSub: "1 _SIZE values for 2 positions",
		},
		{
			name: "radius_non_scalar_vec2",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Custom:    map[string]gltf.CustomAttribute{"_RADIUS": {Components: 2, Data: []float32{1, 2, 3, 4}}},
			},
			wantSub: "_RADIUS must be a SCALAR attribute",
		},
		{
			name: "radius_matrix_in_attributes_only",
			prim: gltf.Primitive{
				Mode:       gltf.ModePoints,
				Material:   -1,
				Positions:  pos2,
				Attributes: map[string]int{"POSITION": 0, "_RADIUS": 1},
			},
			wantSub: "_RADIUS must be a SCALAR attribute",
		},
		{
			name: "size_non_scalar_vec3",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Custom:    map[string]gltf.CustomAttribute{"_SIZE": {Components: 3, Data: []float32{1, 2, 3, 4, 5, 6}}},
			},
			wantSub: "_SIZE must be a SCALAR attribute",
		},
		{
			name: "malformed_radius_with_valid_size",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Custom: map[string]gltf.CustomAttribute{
					"_RADIUS": {Components: 1, Data: []float32{0.5}},
					"_SIZE":   {Components: 1, Data: []float32{1.0, 2.0}},
				},
			},
			wantSub: "1 _RADIUS values for 2 positions",
		},
		{
			name: "out_of_range_indices_with_radius",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Indices:   []uint32{0, 5},
				Custom:    map[string]gltf.CustomAttribute{"_RADIUS": {Components: 1, Data: []float32{0.2, 0.3}}},
			},
			wantSub: "out of range",
		},
		{
			name: "out_of_range_indices_with_size",
			prim: gltf.Primitive{
				Mode:      gltf.ModePoints,
				Material:  -1,
				Positions: pos2,
				Indices:   []uint32{3},
				Custom:    map[string]gltf.CustomAttribute{"_SIZE": {Components: 1, Data: []float32{1.0, 2.0}}},
			},
			wantSub: "out of range",
		},
	}

	for _, tc := range errCases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := buildSinglePrim(tc.prim)
			if err == nil {
				t.Fatalf("expected error containing %q, got nil", tc.wantSub)
			}
			if !strings.Contains(err.Error(), tc.wantSub) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.wantSub)
			}
		})
	}

	// Non-finite, negative, and overflow values in _RADIUS are clamped to 0 safely.
	nan := float32(math.NaN())
	posInf := float32(math.Inf(1))
	negInf := float32(math.Inf(-1))
	built, err := buildSinglePrim(gltf.Primitive{
		Mode:     gltf.ModePoints,
		Material: -1,
		Positions: []math3d.Vec3{
			{X: -1.0, Y: 0, Z: 0},
			{X: -0.5, Y: 0, Z: 0},
			{X: 0.0, Y: 0, Z: 0},
			{X: 0.5, Y: 0, Z: 0},
			{X: 1.0, Y: 0, Z: 0},
			{X: 0.0, Y: 0.6, Z: 0},
		},
		Colors0: []math3d.Vec4{
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 1, Y: 0, Z: 0, W: 1},
			{X: 0, Y: 1, Z: 0, W: 1},
		},
		Custom: map[string]gltf.CustomAttribute{
			"_RADIUS": {Components: 1, Data: []float32{-0.5, nan, posInf, negInf, math.MaxFloat32, 0.3}},
		},
	})
	if err != nil {
		t.Fatalf("unexpected error for sanitized _RADIUS values: %v", err)
	}
	if len(built.PointClouds) != 1 {
		t.Fatalf("len(built.PointClouds) = %d, want 1", len(built.PointClouds))
	}
	wantSizes := []float32{0, 0, 0, 0, 0, 0.6}
	if !slices.Equal(built.PointClouds[0].Cloud.Sizes, wantSizes) {
		t.Fatalf("sanitized Sizes = %v, want %v", built.PointClouds[0].Cloud.Sizes, wantSizes)
	}

	// Render on software GPU: only the valid green point draws; all 5 sanitized red points draw 0 px.
	const sz = 64
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.gltf_point_sizes_sanitized",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("scenemodel.NewRenderer: %v", err)
	}
	defer renderer.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	renderer.BeginFrame()
	if _, err := renderer.Prepare(cam, render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	renderer.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	img := sr.Image()
	var redPx, greenPx int
	for y := range sz {
		for x := range sz {
			c := img.RGBAAt(x, y)
			if c.R > 150 && c.G < 40 && c.B < 40 {
				redPx++
			}
			if c.G > 150 && c.R < 40 && c.B < 40 {
				greenPx++
			}
		}
	}
	if redPx != 0 || greenPx < 16 {
		t.Fatalf("sanitized render: redPx=%d (want 0), greenPx=%d (want >= 16)", redPx, greenPx)
	}
}

func TestGLTFModePointsNormalizedSizeAndFrustumEdge(t *testing.T) {
	var bin []byte
	type bvDesc struct {
		Buffer     int `json:"buffer"`
		ByteOffset int `json:"byteOffset"`
		ByteLength int `json:"byteLength"`
	}
	type accDesc struct {
		BufferView    int       `json:"bufferView"`
		ComponentType int       `json:"componentType"`
		Normalized    bool      `json:"normalized,omitempty"`
		Count         int       `json:"count"`
		Type          string    `json:"type"`
		Min           []float32 `json:"min,omitempty"`
		Max           []float32 `json:"max,omitempty"`
	}
	var bufferViews []bvDesc
	var accessors []accDesc

	appendVec3 := func(pts []math3d.Vec3) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		minV := [3]float32{pts[0].X, pts[0].Y, pts[0].Z}
		maxV := minV
		for _, p := range pts {
			for _, f := range [3]float32{p.X, p.Y, p.Z} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
			minV[0], maxV[0] = min(minV[0], p.X), max(maxV[0], p.X)
			minV[1], maxV[1] = min(minV[1], p.Y), max(maxV[1], p.Y)
			minV[2], maxV[2] = min(minV[2], p.Z), max(maxV[2], p.Z)
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView: bv, ComponentType: 5126, Count: len(pts), Type: "VEC3", Min: minV[:], Max: maxV[:],
		})
		return acc
	}
	appendVec4 := func(cols []math3d.Vec4) int {
		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		off := len(bin)
		for _, c := range cols {
			for _, f := range [4]float32{c.X, c.Y, c.Z, c.W} {
				bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
			}
		}
		bv := len(bufferViews)
		bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: off, ByteLength: len(bin) - off})
		acc := len(accessors)
		accessors = append(accessors, accDesc{
			BufferView: bv, ComponentType: 5126, Count: len(cols), Type: "VEC4",
		})
		return acc
	}

	// Node 0: Normalized UNSIGNED_BYTE _RADIUS (51/255 = 0.2, 255/255 = 1.0 -> diameters 0.4, 2.0).
	u8RadPos := appendVec3([]math3d.Vec3{{X: -1.0, Y: 0, Z: -10}, {X: 1.0, Y: 0, Z: -10}})
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	u8Off := len(bin)
	bin = append(bin, 51, 255)
	u8BV := len(bufferViews)
	bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: u8Off, ByteLength: 2})
	u8Rad := len(accessors)
	accessors = append(accessors, accDesc{
		BufferView: u8BV, ComponentType: 5121, Normalized: true, Count: 2, Type: "SCALAR",
	})

	// Node 1: Normalized UNSIGNED_SHORT _SIZE (16384/65535, 65535/65535).
	u16SizePos := appendVec3([]math3d.Vec3{{X: -1.0, Y: 0, Z: -12}, {X: 1.0, Y: 0, Z: -12}})
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	u16Off := len(bin)
	bin = binary.LittleEndian.AppendUint16(bin, 16384)
	bin = binary.LittleEndian.AppendUint16(bin, 65535)
	u16BV := len(bufferViews)
	bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: u16Off, ByteLength: 4})
	u16Size := len(accessors)
	accessors = append(accessors, accDesc{
		BufferView: u16BV, ComponentType: 5123, Normalized: true, Count: 2, Type: "SCALAR",
	})

	// Node 2: Frustum-edge _RADIUS point. Camera at z=4, fov=60deg -> half-width at z=0 is 4*tan(30deg) ~= 2.309.
	// Point center at x=2.55 is outside frustum, but _RADIUS=0.6 (diameter 1.2) extends to x=1.95 (inside frustum).
	edgePos := appendVec3([]math3d.Vec3{{X: 2.55, Y: 0, Z: 0}})
	edgeCol := appendVec4([]math3d.Vec4{{X: 1, Y: 0.5, Z: 0, W: 1}})
	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	edgeRadOff := len(bin)
	bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(0.6))
	edgeRadBV := len(bufferViews)
	bufferViews = append(bufferViews, bvDesc{Buffer: 0, ByteOffset: edgeRadOff, ByteLength: 4})
	edgeRad := len(accessors)
	accessors = append(accessors, accDesc{
		BufferView: edgeRadBV, ComponentType: 5126, Count: 1, Type: "SCALAR",
	})

	for len(bin)%4 != 0 {
		bin = append(bin, 0)
	}
	gltfJSON := map[string]any{
		"asset":       map[string]any{"version": "2.0"},
		"scene":       0,
		"scenes":      []any{map[string]any{"name": "main", "nodes": []int{0, 1, 2}}},
		"buffers":     []any{map[string]any{"byteLength": len(bin)}},
		"bufferViews": bufferViews,
		"accessors":   accessors,
		"meshes": []any{
			map[string]any{"name": "u8_rad", "primitives": []any{map[string]any{
				"mode":       int(gltf.ModePoints),
				"attributes": map[string]int{"POSITION": u8RadPos, "_RADIUS": u8Rad},
			}}},
			map[string]any{"name": "u16_size", "primitives": []any{map[string]any{
				"mode":       int(gltf.ModePoints),
				"attributes": map[string]int{"POSITION": u16SizePos, "_SIZE": u16Size},
			}}},
			map[string]any{"name": "edge_rad", "primitives": []any{map[string]any{
				"mode":       int(gltf.ModePoints),
				"attributes": map[string]int{"POSITION": edgePos, "COLOR_0": edgeCol, "_RADIUS": edgeRad},
			}}},
		},
		"nodes": []any{
			map[string]any{"name": "u8_rad_node", "mesh": 0},
			map[string]any{"name": "u16_size_node", "mesh": 1},
			map[string]any{"name": "edge_rad_node", "mesh": 2},
		},
	}
	jsonBytes, err := json.Marshal(gltfJSON)
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	for len(jsonBytes)%4 != 0 {
		jsonBytes = append(jsonBytes, ' ')
	}
	totalLen := 12 + 8 + len(jsonBytes) + 8 + len(bin)
	glb := make([]byte, 0, totalLen)
	glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67)
	glb = binary.LittleEndian.AppendUint32(glb, 2)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(totalLen))
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A)
	glb = append(glb, jsonBytes...)
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942)
	glb = append(glb, bin...)

	parsed, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}
	sceneDoc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "gltf_norm_edge",
		Layers: []sceneformat.LayerDoc{{
			Name:    "main",
			Objects: []sceneformat.ObjectDoc{{ID: "norm_edge", Model: "norm_edge.glb"}},
		}},
	}
	built, err := scenemodel.Build(sceneDoc, scene3d.NewNode("root"), pointTestModelResolver{"norm_edge.glb": parsed})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.PointClouds) != 3 {
		t.Fatalf("len(built.PointClouds) = %d, want 3", len(built.PointClouds))
	}

	// Verify normalized UNSIGNED_BYTE _RADIUS decoded and scaled to diameters.
	gotRad := built.PointClouds[0].Cloud.Sizes
	if len(gotRad) != 2 || !(math.Abs(float64(gotRad[0]-0.4)) <= 1e-5) || !(math.Abs(float64(gotRad[1]-2.0)) <= 1e-5) {
		t.Fatalf("normalized u8 _RADIUS Sizes = %v, want [0.4 2.0]", gotRad)
	}
	if built.PointClouds[0].Size != 1 || !built.PointClouds[0].SizeAttenuation {
		t.Fatalf("normalized u8 _RADIUS: Size=%v SizeAttenuation=%v, want 1 / true",
			built.PointClouds[0].Size, built.PointClouds[0].SizeAttenuation)
	}

	// Verify normalized UNSIGNED_SHORT _SIZE decoded as multipliers.
	gotSize := built.PointClouds[1].Cloud.Sizes
	wantFirst := float32(16384.0 / 65535.0)
	if len(gotSize) != 2 || !(math.Abs(float64(gotSize[0]-wantFirst)) <= 1e-5) || !(math.Abs(float64(gotSize[1]-1.0)) <= 1e-5) {
		t.Fatalf("normalized u16 _SIZE Sizes = %v, want [%v 1]", gotSize, wantFirst)
	}
	if built.PointClouds[1].Size != render3d.DefaultPointSize || built.PointClouds[1].SizeAttenuation {
		t.Fatalf("normalized u16 _SIZE: Size=%v SizeAttenuation=%v, want %v / false",
			built.PointClouds[1].Size, built.PointClouds[1].SizeAttenuation, render3d.DefaultPointSize)
	}

	// Hide helper clouds; render only the frustum-edge _RADIUS point cloud.
	built.PointClouds[0].Node.SetVisible(false)
	built.PointClouds[1].Node.SetVisible(false)

	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.gltf_point_frustum_edge",
		ColorFormat: gpu.FormatRGBA8Unorm,
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("scenemodel.NewRenderer: %v", err)
	}
	defer renderer.Close()

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	renderer.BeginFrame()
	if _, err := renderer.Prepare(cam, render3d.LightRig{}); err != nil {
		t.Fatalf("Prepare: %v", err)
	}
	enc := dev.BeginEncoder()
	renderer.RecordScene(enc, gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{
			LoadOp:     gpu.LoadClear,
			StoreOp:    gpu.StoreStore,
			ClearColor: core.RGB(0x000000),
		}},
		DepthStencil: &gpu.DepthStencilAttachment{
			DepthLoadOp:  gpu.LoadClear,
			DepthStoreOp: gpu.StoreStore,
			ClearDepth:   1.0,
		},
	})
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer error: %v", err)
	}
	img := sr.Image()
	var orangeEdge int
	for y := range sz {
		for x := sz - 24; x < sz; x++ {
			c := img.RGBAAt(x, y)
			if c.R > 200 && c.G > 120 && c.G < 220 && c.B < 40 {
				orangeEdge++
			}
		}
	}
	if orangeEdge < 20 {
		t.Fatalf("glTF _RADIUS frustum-edge point was culled: orangeEdge=%d px, want >= 20", orangeEdge)
	}
}
