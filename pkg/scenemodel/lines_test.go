package scenemodel_test

import (
	"encoding/binary"
	"encoding/json"
	"image"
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

type lineTestModelResolver map[string]*gltf.Document

func (m lineTestModelResolver) Model(path string) (*gltf.Document, error) {
	return m[path], nil
}

// buildGLBWithLines constructs a valid binary glTF 2.0 (.glb) containing:
//   - ModeLines (mode 1): indexed red segment with COLOR_0 in front of z=0
//   - ModeLineStrip (mode 3): non-indexed translucent AlphaBlend green strip behind z=0
//   - ModeLineLoop (mode 2): opaque cyan closed square loop
//   - ModeTriangles (mode 4): opaque blue occluder quad at z=0
func buildGLBWithLines(t *testing.T) []byte {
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
			ComponentType: 5126, // FLOAT
			Count:         len(cols),
			Type:          "VEC4",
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

	// 0: ModeLines (red COLOR_0, z = +0.6, y = +0.3)
	segPos := appendVec3([]math3d.Vec3{{X: -1.6, Y: 0.3, Z: 0.6}, {X: 1.6, Y: 0.3, Z: 0.6}})
	segCol := appendVec4([]math3d.Vec4{{X: 1, Y: 0, Z: 0, W: 1}, {X: 1, Y: 0, Z: 0, W: 1}})
	segIdx := appendIndices([]uint16{0, 1})

	// 1: ModeLineStrip (translucent green AlphaBlend, z = -0.6, y = -0.3)
	stripPos := appendVec3([]math3d.Vec3{
		{X: -1.8, Y: -0.3, Z: -0.6},
		{X: 0, Y: -0.3, Z: -0.6},
		{X: 1.8, Y: -0.3, Z: -0.6},
	})

	// 2: ModeLineLoop (opaque cyan square loop, z = +0.4)
	loopPos := appendVec3([]math3d.Vec3{
		{X: -1.4, Y: -1.2, Z: 0.4},
		{X: 1.4, Y: -1.2, Z: 0.4},
		{X: 1.4, Y: 1.2, Z: 0.4},
		{X: -1.4, Y: 1.2, Z: 0.4},
	})

	// 3: ModeTriangles (opaque blue occluder quad at z = 0)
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
		"materials": []any{
			map[string]any{
				"name":                 "opaque_white",
				"alphaMode":            "OPAQUE",
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{1, 1, 1, 1}},
			},
			map[string]any{
				"name":                 "blend_green",
				"alphaMode":            "BLEND",
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 1, 0, 0.6}},
			},
			map[string]any{
				"name":                 "opaque_cyan",
				"alphaMode":            "OPAQUE",
				"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 1, 1, 1}},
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
				"name": "lines_seg",
				"primitives": []any{map[string]any{
					"mode":       int(gltf.ModeLines),
					"material":   0,
					"indices":    segIdx,
					"attributes": map[string]int{"POSITION": segPos, "COLOR_0": segCol},
				}},
			},
			map[string]any{
				"name": "lines_strip",
				"primitives": []any{map[string]any{
					"mode":       int(gltf.ModeLineStrip),
					"material":   1,
					"attributes": map[string]int{"POSITION": stripPos},
				}},
			},
			map[string]any{
				"name": "lines_loop",
				"primitives": []any{map[string]any{
					"mode":       int(gltf.ModeLineLoop),
					"material":   2,
					"attributes": map[string]int{"POSITION": loopPos},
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
			map[string]any{"name": "seg_node", "mesh": 0},
			map[string]any{"name": "strip_node", "mesh": 1},
			map[string]any{"name": "loop_node", "mesh": 2},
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
	// JSON chunk
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jsonBytes)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A) // "JSON"
	glb = append(glb, jsonBytes...)
	// BIN chunk
	glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
	glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942) // "BIN\0"
	glb = append(glb, bin...)
	return glb
}

func TestGLTFLinesBuildAndRender(t *testing.T) {
	glb := buildGLBWithLines(t)
	parsed, err := gltf.Load(glb, nil)
	if err != nil {
		t.Fatalf("gltf.Load: %v", err)
	}

	sceneDoc := &sceneformat.SceneDoc{
		Version: 2,
		Name:    "gltf_lines_test",
		Layers: []sceneformat.LayerDoc{{
			Name: "main",
			Objects: []sceneformat.ObjectDoc{{
				ID:    "lines_model",
				Model: "lines.glb",
			}},
		}},
	}

	root := scene3d.NewNode("root")
	built, err := scenemodel.Build(sceneDoc, root, lineTestModelResolver{"lines.glb": parsed})
	if err != nil {
		t.Fatalf("scenemodel.Build: %v", err)
	}
	if len(built.Lines) != 3 {
		t.Fatalf("len(built.Lines) = %d, want 3 (ModeLines, ModeLineStrip, ModeLineLoop)", len(built.Lines))
	}
	if built.Lines[0].Mesh.Mode != render3d.LineModeSegments {
		t.Fatalf("line 0 mode = %v, want segments", built.Lines[0].Mesh.Mode)
	}
	if len(built.Lines[0].Mesh.LinearColors) != 2 {
		t.Fatalf("line 0 LinearColors = %d, want 2 (COLOR_0)", len(built.Lines[0].Mesh.LinearColors))
	}
	if built.Lines[1].Mesh.Mode != render3d.LineModeStrip || built.Lines[1].Material.AlphaMode != render3d.AlphaBlend {
		t.Fatalf("line 1 = mode %v alpha %v, want strip + AlphaBlend", built.Lines[1].Mesh.Mode, built.Lines[1].Material.AlphaMode)
	}
	if built.Lines[2].Mesh.Mode != render3d.LineModeLoop || built.Lines[2].Mesh.SegmentCount() != 4 {
		t.Fatalf("line 2 = mode %v segs %d, want loop with 4 segments", built.Lines[2].Mesh.Mode, built.Lines[2].Mesh.SegmentCount())
	}

	const sz = 128
	sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
		Label:       "test.lines",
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

	// 1. Red ModeLines segment (z = +0.6) should be visible OVER the blue occluder at center x = sz/2.
	var redCenter, greenCenter, greenWing, cyanLoopTop, cyanLoopLeft int
	for y := range sz {
		c := img.RGBAAt(sz/2, y)
		if c.R > 200 && c.G < 50 && c.B < 50 {
			redCenter++
		}
		if c.G > 100 && c.R < 50 && c.B < 50 {
			greenCenter++
		}
		if c.G > 180 && c.B > 180 && c.R < 50 && y < sz/2 {
			cyanLoopTop++
		}
	}
	// 2. Green ModeLineStrip (z = -0.6) is occluded at center x = sz/2, but its unoccluded wings at x = 22 are visible.
	for y := range sz {
		c := img.RGBAAt(22, y)
		if c.G > 100 && c.R < 50 && c.B < 50 {
			greenWing++
		}
	}
	// 3. Cyan ModeLineLoop closing segment (left edge x = -1.4) should be visible along y = sz/2.
	for x := 0; x < sz/2; x++ {
		c := img.RGBAAt(x, sz/2)
		if c.G > 180 && c.B > 180 && c.R < 50 {
			cyanLoopLeft++
		}
	}

	if redCenter == 0 {
		t.Errorf("expected glTF ModeLines red segment visible in front of occluder at center")
	}
	if greenCenter != 0 {
		t.Errorf("expected glTF ModeLineStrip green line occluded behind blue mesh at center, got %d pixels", greenCenter)
	}
	if greenWing == 0 {
		t.Errorf("expected glTF ModeLineStrip green wing visible outside occluder")
	}
	if cyanLoopTop == 0 || cyanLoopLeft == 0 {
		t.Errorf("expected glTF ModeLineLoop cyan top (%d) and closing left edge (%d) visible", cyanLoopTop, cyanLoopLeft)
	}

	// 4. Visibility toggle: hiding seg_node removes the red line.
	built.Lines[0].Node.SetVisible(false)
	imgHidden := renderFrame()
	for y := range sz {
		c := imgHidden.RGBAAt(sz/2, y)
		if c.R > 200 && c.G < 50 && c.B < 50 {
			t.Fatalf("hidden glTF line node still rendered red pixel at (%d,%d)", sz/2, y)
		}
	}
	built.Lines[0].Node.SetVisible(true)

	// 5. Node transform: shifting seg_node upward moves the red line upward on screen.
	findRedY := func(im *image.RGBA) int {
		for y := range sz {
			c := im.RGBAAt(sz/2, y)
			if c.R > 200 && c.G < 50 && c.B < 50 {
				return y
			}
		}
		return -1
	}
	yBefore := findRedY(img)
	built.Lines[0].Node.SetPosition(math3d.Vec3{Y: 0.6})
	imgMoved := renderFrame()
	yAfter := findRedY(imgMoved)
	if yBefore < 0 || yAfter < 0 || yAfter >= yBefore-4 {
		t.Fatalf("moving line node +Y did not move rendered line upward: yBefore=%d yAfter=%d", yBefore, yAfter)
	}
	built.Lines[0].Node.SetPosition(math3d.Vec3Zero())

	// 6. Scissor rect clips glTF lines strictly outside the scissor region.
	renderer.SetScissorRect(0, 0, sz/2, sz)
	imgScissor := renderFrame()
	renderer.ClearScissorRect()
	for y := range sz {
		for x := sz/2 + 2; x < sz; x++ {
			c := imgScissor.RGBAAt(x, y)
			if c.R > 0 || c.G > 0 || c.B > 0 {
				t.Fatalf("scissor rect failed to clip glTF line pixel at (%d,%d): %+v", x, y, c)
			}
		}
	}

	// 7. Viewport rect restricts glTF line rendering to the configured sub-viewport.
	renderer.SetViewportRect(0, 0, sz/2, sz/2)
	imgVP := renderFrame()
	renderer.ClearViewportRect()
	var vpHit int
	for y := 0; y < sz/2; y++ {
		for x := 0; x < sz/2; x++ {
			c := imgVP.RGBAAt(x, y)
			if c.R > 180 && c.G < 50 && c.B < 50 {
				vpHit++
			}
		}
	}
	if vpHit == 0 {
		t.Fatalf("expected glTF red line rendered inside sub-viewport [0..%d, 0..%d]", sz/2, sz/2)
	}
	for y := sz/2 + 2; y < sz; y++ {
		for x := sz/2 + 2; x < sz; x++ {
			c := imgVP.RGBAAt(x, y)
			if c.R > 0 || c.G > 0 || c.B > 0 {
				t.Fatalf("viewport rect leaked pixel outside sub-viewport at (%d,%d): %+v", x, y, c)
			}
		}
	}
}
