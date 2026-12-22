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
	if yAfter < 0 || yAfter >= yBefore-8 {
		t.Fatalf("node transform failed to move ModePoints upward: yBefore=%.1f, yAfter=%.1f", yBefore, yAfter)
	}

	// Dynamic Add / Remove of a Built containing PointClouds.
	dynNode := scene3d.NewNode("dyn_pts")
	dynBuilt := &scenemodel.Built{
		PointClouds: []*scenemodel.PointCloudDrawable{{
			Node: dynNode,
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
