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

func TestGLTFLinesBloomUnlitMSAADynamicAddRemoveAndOrdering(t *testing.T) {
	// 1. Bloom + SetShading(ShadingUnlit) + MSAA 4x + AlphaMask + Pure Emissive Opaque + Zero AlphaBlend + Odd ModeLines + Indexed Shared-Vertex Loop.
	t.Run("bloom_unlit_msaa_emissive_mask_and_shared_indices", func(t *testing.T) {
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
		var bvs []bvDesc
		var accs []accDesc
		addV3 := func(pts []math3d.Vec3) int {
			for len(bin)%4 != 0 {
				bin = append(bin, 0)
			}
			off := len(bin)
			mn, mx := [3]float32{pts[0].X, pts[0].Y, pts[0].Z}, [3]float32{pts[0].X, pts[0].Y, pts[0].Z}
			for _, p := range pts {
				for _, f := range [3]float32{p.X, p.Y, p.Z} {
					bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
				}
				mn[0], mx[0] = min(mn[0], p.X), max(mx[0], p.X)
				mn[1], mx[1] = min(mn[1], p.Y), max(mx[1], p.Y)
				mn[2], mx[2] = min(mn[2], p.Z), max(mx[2], p.Z)
			}
			bv := len(bvs)
			bvs = append(bvs, bvDesc{0, off, len(bin) - off})
			a := len(accs)
			accs = append(accs, accDesc{bv, 5126, len(pts), "VEC3", mn[:], mx[:]})
			return a
		}
		addV4 := func(cols []math3d.Vec4) int {
			for len(bin)%4 != 0 {
				bin = append(bin, 0)
			}
			off := len(bin)
			for _, c := range cols {
				for _, f := range [4]float32{c.X, c.Y, c.Z, c.W} {
					bin = binary.LittleEndian.AppendUint32(bin, math.Float32bits(f))
				}
			}
			bv := len(bvs)
			bvs = append(bvs, bvDesc{0, off, len(bin) - off})
			a := len(accs)
			accs = append(accs, accDesc{bv, 5126, len(cols), "VEC4", nil, nil})
			return a
		}
		addIdx := func(idxs []uint16) int {
			for len(bin)%4 != 0 {
				bin = append(bin, 0)
			}
			off := len(bin)
			for _, v := range idxs {
				bin = binary.LittleEndian.AppendUint16(bin, v)
			}
			bv := len(bvs)
			bvs = append(bvs, bvDesc{0, off, len(bin) - off})
			a := len(accs)
			accs = append(accs, accDesc{bv, 5123, len(idxs), "SCALAR", nil, nil})
			return a
		}

		// Pure emissive opaque red line with BaseColor=(0,0,0,0) and COLOR_0=(0,0,0,0) at y = +0.5.
		emPos := addV3([]math3d.Vec3{{X: -1.2, Y: 0.5, Z: 0}, {X: 1.2, Y: 0.5, Z: 0}, {X: 2, Y: 2, Z: 0}}) // odd 3 verts -> trims trailing vertex
		emCol := addV4([]math3d.Vec4{{X: 0, Y: 0, Z: 0, W: 0}, {X: 0, Y: 0, Z: 0, W: 0}, {X: 0, Y: 0, Z: 0, W: 0}})

		// AlphaBlend zero color (0,0,0,0) at y = 0 -> MUST remain invisible (NOT opaque white).
		zeroPos := addV3([]math3d.Vec3{{X: -1.2, Y: 0.0, Z: 0}, {X: 1.2, Y: 0.0, Z: 0}})

		// AlphaMask cutoff=0.5 with alpha=0.2 (discarded) at y = -0.3 and alpha=0.9 (kept) at y = -0.6.
		maskLowPos := addV3([]math3d.Vec3{{X: -1.2, Y: -0.3, Z: 0}, {X: 1.2, Y: -0.3, Z: 0}})
		maskHighPos := addV3([]math3d.Vec3{{X: -1.2, Y: -0.6, Z: 0}, {X: 1.2, Y: -0.6, Z: 0}})

		// Indexed shared-vertex ModeLines (square reusing every vertex twice).
		sharedPos := addV3([]math3d.Vec3{{X: -1.4, Y: -1.0, Z: 0}, {X: 1.4, Y: -1.0, Z: 0}, {X: 1.4, Y: 1.0, Z: 0}, {X: -1.4, Y: 1.0, Z: 0}})
		sharedIdx := addIdx([]uint16{0, 1, 1, 2, 2, 3, 3, 0})

		for len(bin)%4 != 0 {
			bin = append(bin, 0)
		}
		j := map[string]any{
			"asset":       map[string]any{"version": "2.0"},
			"scene":       0,
			"scenes":      []any{map[string]any{"nodes": []int{0, 1, 2, 3, 4}}},
			"buffers":     []any{map[string]any{"byteLength": len(bin)}},
			"bufferViews": bvs,
			"accessors":   accs,
			"materials": []any{
				map[string]any{
					"name":                 "pure_emissive_opaque",
					"alphaMode":            "OPAQUE",
					"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 0, 0, 0}},
					"emissiveFactor":       []float32{1, 0, 0},
				},
				map[string]any{
					"name":                 "zero_blend",
					"alphaMode":            "BLEND",
					"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 0, 0, 0}},
				},
				map[string]any{
					"name":                 "mask_low",
					"alphaMode":            "MASK",
					"alphaCutoff":          0.5,
					"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 1, 0, 0.2}},
				},
				map[string]any{
					"name":                 "mask_high",
					"alphaMode":            "MASK",
					"alphaCutoff":          0.5,
					"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 1, 0, 0.9}},
				},
				map[string]any{
					"name":                 "shared_blue",
					"alphaMode":            "OPAQUE",
					"pbrMetallicRoughness": map[string]any{"baseColorFactor": []float32{0, 0, 1, 1}},
				},
			},
			"meshes": []any{
				map[string]any{"primitives": []any{map[string]any{"mode": int(gltf.ModeLines), "material": 0, "attributes": map[string]int{"POSITION": emPos, "COLOR_0": emCol}}}},
				map[string]any{"primitives": []any{map[string]any{"mode": int(gltf.ModeLines), "material": 1, "attributes": map[string]int{"POSITION": zeroPos}}}},
				map[string]any{"primitives": []any{map[string]any{"mode": int(gltf.ModeLines), "material": 2, "attributes": map[string]int{"POSITION": maskLowPos}}}},
				map[string]any{"primitives": []any{map[string]any{"mode": int(gltf.ModeLines), "material": 3, "attributes": map[string]int{"POSITION": maskHighPos}}}},
				map[string]any{"primitives": []any{map[string]any{"mode": int(gltf.ModeLines), "material": 4, "indices": sharedIdx, "attributes": map[string]int{"POSITION": sharedPos}}}},
			},
			"nodes": []any{
				map[string]any{"name": "em", "mesh": 0},
				map[string]any{"name": "zero", "mesh": 1},
				map[string]any{"name": "mlow", "mesh": 2},
				map[string]any{"name": "mhigh", "mesh": 3},
				map[string]any{"name": "shared", "mesh": 4},
			},
		}
		jb, _ := json.Marshal(j)
		for len(jb)%4 != 0 {
			jb = append(jb, ' ')
		}
		total := 12 + 8 + len(jb) + 8 + len(bin)
		glb := make([]byte, 0, total)
		glb = binary.LittleEndian.AppendUint32(glb, 0x46546C67)
		glb = binary.LittleEndian.AppendUint32(glb, 2)
		glb = binary.LittleEndian.AppendUint32(glb, uint32(total))
		glb = binary.LittleEndian.AppendUint32(glb, uint32(len(jb)))
		glb = binary.LittleEndian.AppendUint32(glb, 0x4E4F534A)
		glb = append(glb, jb...)
		glb = binary.LittleEndian.AppendUint32(glb, uint32(len(bin)))
		glb = binary.LittleEndian.AppendUint32(glb, 0x004E4942)
		glb = append(glb, bin...)

		parsed, err := gltf.Load(glb, nil)
		if err != nil {
			t.Fatalf("gltf.Load: %v", err)
		}
		glowInt := float32(0.3)
		doc := &sceneformat.SceneDoc{
			Version: 4,
			Name:    "bloom_lines",
			Environment: &sceneformat.EnvironmentDoc{
				Glow: &sceneformat.GlowDoc{Intensity: &glowInt},
			},
			Layers: []sceneformat.LayerDoc{{
				Name:    "main",
				Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}},
			}},
		}
		root := scene3d.NewNode("root")
		built, err := scenemodel.Build(doc, root, lineTestModelResolver{"m.glb": parsed})
		if err != nil {
			t.Fatalf("Build: %v", err)
		}
		if len(built.Lines) != 5 {
			t.Fatalf("len(built.Lines) = %d, want 5", len(built.Lines))
		}
		// Odd-count ModeLines trimmed 3 -> 2 positions (1 segment).
		if built.Lines[0].Mesh.SegmentCount() != 1 {
			t.Fatalf("odd ModeLines SegmentCount = %d, want 1", built.Lines[0].Mesh.SegmentCount())
		}
		// Shared-vertex indexed ModeLines leaves Distances nil for UploadLineMesh unrolling.
		if len(built.Lines[4].Mesh.Distances) != 0 {
			t.Fatalf("shared-vertex indexed ModeLines should leave Distances nil, got %d", len(built.Lines[4].Mesh.Distances))
		}

		// Render with Bloom (RGBA16Float LinearOutput) in ShadingLit, then switch to ShadingUnlit (display RGBA8Unorm).
		const sz = 96
		sr := gpu.NewSoftwareRendererFromConfig(sz, sz, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus})
		defer sr.Close()
		dev := sr.Device()

		renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "bloom.lines",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
			SampleCount: 1,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer renderer.Close()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		checkRenderedLines := func(label string, img *image.RGBA) {
			// Pure emissive red line (y=+0.5, upper half) must be visible.
			// Zero AlphaBlend line (y=0, center row sz/2) must remain black (no white substitution).
			// AlphaMask low (y=-0.3) discarded; AlphaMask high (y=-0.6, lower half) visible green.
			var emRed, maskHighGreen int
			for y := 0; y < sz/2-4; y++ {
				c := img.RGBAAt(sz/2, y)
				if c.R > 120 && c.B < 60 {
					emRed++
				}
			}
			center := img.RGBAAt(sz/2, sz/2)
			if center.R > 25 || center.G > 25 || center.B > 25 {
				t.Errorf("%s: zero AlphaBlend line leaked color at center: %+v", label, center)
			}
			for y := sz/2 + 8; y < sz-12; y++ {
				c := img.RGBAAt(sz/2, y)
				if c.G > 120 && c.R < 60 {
					maskHighGreen++
				}
			}
			if emRed == 0 {
				t.Errorf("%s: expected pure emissive opaque red line visible", label)
			}
			if maskHighGreen == 0 {
				t.Errorf("%s: expected AlphaMask high-alpha green line visible", label)
			}
		}

		renderMode := func(s scenemodel.Shading) *image.RGBA {
			if err := renderer.SetShading(s); err != nil {
				t.Fatalf("SetShading(%v): %v", s, err)
			}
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
				t.Fatalf("software renderer (%v): %v", s, err)
			}
			return sr.Image()
		}

		for _, mode := range []scenemodel.Shading{scenemodel.ShadingLit, scenemodel.ShadingUnlit} {
			checkRenderedLines(mode.String(), renderMode(mode))
		}

		// Also verify MSAA 4x direct rendering on a 4x target (no bloom post pass).
		docMSAA := &sceneformat.SceneDoc{
			Version: 2,
			Name:    "msaa_lines",
			Layers: []sceneformat.LayerDoc{{
				Name:    "main",
				Objects: []sceneformat.ObjectDoc{{ID: "m", Model: "m.glb"}},
			}},
		}
		builtMSAA, err := scenemodel.Build(docMSAA, scene3d.NewNode("root"), lineTestModelResolver{"m.glb": parsed})
		if err != nil {
			t.Fatalf("Build MSAA: %v", err)
		}
		srMSAA := gpu.NewSoftwareRendererFromConfig(sz, sz, gpu.SoftwareRendererConfig{ColorFormat: gpu.FormatRGBA8Unorm, DepthFormat: gpu.FormatDepth24Plus, SampleCount: 4})
		defer srMSAA.Close()
		devMSAA := srMSAA.Device()
		rMSAA, err := scenemodel.NewRenderer(nil, devMSAA, builtMSAA, scenemodel.RendererOptions{
			Label:       "msaa4.lines",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
			SampleCount: 4,
		})
		if err != nil {
			t.Fatalf("NewRenderer(MSAA4): %v", err)
		}
		defer rMSAA.Close()
		rMSAA.BeginFrame()
		if _, err := rMSAA.Prepare(cam, render3d.LightRig{}); err != nil {
			t.Fatalf("Prepare(MSAA4): %v", err)
		}
		encMSAA := devMSAA.BeginEncoder()
		rMSAA.RecordScene(encMSAA, gpu.RenderPassDesc{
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
		devMSAA.Submit(encMSAA.Finish())
		srMSAA.WaitIdle()
		if err := srMSAA.LastError(); err != nil {
			t.Fatalf("software renderer (MSAA4): %v", err)
		}
		checkRenderedLines("MSAA4", srMSAA.Image())
	})

	// 2. SkipFrustumCull, RenderOrder, NoDepthTest overlay, FogVolume transparent lines, Renderer.Add/Remove, and >256 draws with BeginFrame.
	t.Run("skip_cull_order_overlay_fog_volume_add_remove_and_256_draws", func(t *testing.T) {
		const sz = 96
		sr := gpu.NewSoftwareRenderer(sz, sz, gpu.FormatDepth24Plus)
		defer sr.Close()
		dev := sr.Device()

		// Base scene with a local fog volume + an opaque blue box at z = 0.
		f32p := func(v float32) *float32 { return &v }
		fvDensity := float32(0.05)
		doc := &sceneformat.SceneDoc{
			Version: 4,
			Name:    "line_features",
			Layers: []sceneformat.LayerDoc{{
				Name: "main",
				Objects: []sceneformat.ObjectDoc{
					{
						ID:     "occ",
						Mesh:   "box",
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
		built, err := scenemodel.Build(doc, root, nil)
		if err != nil {
			t.Fatalf("Build: %v", err)
		}

		// Attach 3 programmatic LineDrawables to test:
		// (a) NoDepthTest opaque red line BEHIND the blue box (z = -1) -> must draw OVER the blue box!
		overlayNode := scene3d.NewNode("overlay_line")
		_ = root.AddChild(overlayNode)
		overlayLine := &scenemodel.LineDrawable{
			Node:   overlayNode,
			Object: "overlay",
			Mesh: render3d.LineMesh{
				Mode:      render3d.LineModeSegments,
				Positions: []math3d.Vec3{{X: -1.5, Y: 0.25, Z: -1.0}, {X: 1.5, Y: 0.25, Z: -1.0}},
			},
			Material: scenemodel.Material{
				BaseColor:   math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1},
				AlphaMode:   render3d.AlphaOpaque,
				NoDepthTest: true,
				Unlit:       true,
			},
			LocalBounds: math3d.AABB{Min: math3d.Vec3{X: -1.5, Y: 0.25, Z: -1.0}, Max: math3d.Vec3{X: 1.5, Y: 0.25, Z: -1.0}},
		}

		// (b) Transparent AlphaBlend green line in front of box -> must survive recordSceneWithFogVolumes!
		fogTransNode := scene3d.NewNode("fog_trans_line")
		_ = root.AddChild(fogTransNode)
		fogTransLine := &scenemodel.LineDrawable{
			Node:   fogTransNode,
			Object: "fog_trans",
			Mesh: render3d.LineMesh{
				Mode:      render3d.LineModeSegments,
				Positions: []math3d.Vec3{{X: -1.5, Y: -0.25, Z: 0.6}, {X: 1.5, Y: -0.25, Z: 0.6}},
			},
			Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 0, Y: 1, Z: 0, W: 0.9},
				AlphaMode: render3d.AlphaBlend,
				Unlit:     true,
			},
			LocalBounds: math3d.AABB{Min: math3d.Vec3{X: -1.5, Y: -0.25, Z: 0.6}, Max: math3d.Vec3{X: 1.5, Y: -0.25, Z: 0.6}},
		}

		// (c) Off-bounds SkipFrustumCull yellow line (LocalBounds far offscreen, actual geometry centered at y = 0).
		skipNode := scene3d.NewNode("skip_cull_line")
		skipNode.SetSkipFrustumCull(true)
		_ = root.AddChild(skipNode)
		skipLine := &scenemodel.LineDrawable{
			Node:   skipNode,
			Object: "skip_cull",
			Mesh: render3d.LineMesh{
				Mode:      render3d.LineModeSegments,
				Positions: []math3d.Vec3{{X: -1.5, Y: 0.0, Z: 0.8}, {X: 1.5, Y: 0.0, Z: 0.8}},
			},
			Material: scenemodel.Material{
				BaseColor: math3d.Vec4{X: 1, Y: 1, Z: 0, W: 1},
				AlphaMode: render3d.AlphaOpaque,
				Unlit:     true,
			},
			LocalBounds: math3d.AABB{Min: math3d.Vec3{X: 500, Y: 500, Z: 500}, Max: math3d.Vec3{X: 501, Y: 501, Z: 501}},
		}

		built.Lines = append(built.Lines, overlayLine, fogTransLine, skipLine)

		renderer, err := scenemodel.NewRenderer(nil, dev, built, scenemodel.RendererOptions{
			Label:       "feat.lines",
			ColorFormat: gpu.FormatRGBA8Unorm,
			DepthFormat: gpu.FormatDepth24Plus,
		})
		if err != nil {
			t.Fatalf("NewRenderer: %v", err)
		}
		defer renderer.Close()

		cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 4}, math3d.DegToRad(60), 1, 0.2, 50)
		cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())

		renderOnce := func() *image.RGBA {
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
				t.Fatalf("software renderer: %v", err)
			}
			return sr.Image()
		}

		img := renderOnce()
		var redOverlay, greenFogTrans, yellowSkip int
		for y := range sz {
			c := img.RGBAAt(sz/2, y)
			if c.R > 200 && c.G < 50 && c.B < 50 {
				redOverlay++
			}
			if c.G > 160 && c.R < 60 && c.B < 100 {
				greenFogTrans++
			}
			if c.R > 200 && c.G > 200 && c.B < 50 {
				yellowSkip++
			}
		}
		if redOverlay == 0 {
			t.Errorf("NoDepthTest opaque red line behind box was not drawn over occluder")
		}
		if greenFogTrans == 0 {
			t.Errorf("AlphaBlend green line disappeared in scene with local FogVolume")
		}
		if yellowSkip == 0 {
			t.Errorf("SkipFrustumCull yellow line was wrongly frustum-culled")
		}

		// RenderOrder + Dynamic Renderer.Add / Renderer.Remove + >256 line draws with BeginFrame.
		dynNodeA := scene3d.NewNode("dyn_order_low")
		dynNodeA.RenderOrder = 1
		_ = root.AddChild(dynNodeA)
		dynNodeB := scene3d.NewNode("dyn_order_high")
		dynNodeB.RenderOrder = 2
		_ = root.AddChild(dynNodeB)

		dynBuilt := &scenemodel.Built{
			Lines: make([]*scenemodel.LineDrawable, 0, 270),
		}
		// 268 small off-center lines to exceed the 256-slot unframed ring cap + 2 overlapping ordered lines at y = 0.75.
		for range 268 {
			dynBuilt.Lines = append(dynBuilt.Lines, &scenemodel.LineDrawable{
				Node:   dynNodeA,
				Object: "batch",
				Mesh: render3d.LineMesh{
					Mode:      render3d.LineModeSegments,
					Positions: []math3d.Vec3{{X: -1.4, Y: -0.9, Z: 0.9}, {X: -1.2, Y: -0.9, Z: 0.9}},
				},
				Material: scenemodel.Material{
					BaseColor: math3d.Vec4{X: 0.2, Y: 0.2, Z: 0.2, W: 1},
					AlphaMode: render3d.AlphaOpaque,
				},
				LocalBounds: math3d.AABB{Min: math3d.Vec3{X: -1.4, Y: -0.9, Z: 0.9}, Max: math3d.Vec3{X: -1.2, Y: -0.9, Z: 0.9}},
			})
		}
		// Overlapping lines at y = 0.75: low RenderOrder = blue, high RenderOrder = magenta (must win!).
		dynBuilt.Lines = append(dynBuilt.Lines,
			&scenemodel.LineDrawable{
				Node:   dynNodeB, // listed FIRST, higher RenderOrder=2 -> must draw AFTER dynNodeA (RenderOrder=1)
				Object: "high_order",
				Mesh: render3d.LineMesh{
					Mode:      render3d.LineModeSegments,
					Positions: []math3d.Vec3{{X: -1.2, Y: 0.75, Z: 0.9}, {X: 1.2, Y: 0.75, Z: 0.9}},
				},
				Material: scenemodel.Material{
					BaseColor:   math3d.Vec4{X: 1, Y: 0, Z: 1, W: 1},
					AlphaMode:   render3d.AlphaOpaque,
					NoDepthTest: true,
				},
				LocalBounds: math3d.AABB{Min: math3d.Vec3{X: -1.2, Y: 0.75, Z: 0.9}, Max: math3d.Vec3{X: 1.2, Y: 0.75, Z: 0.9}},
			},
			&scenemodel.LineDrawable{
				Node:   dynNodeA,
				Object: "low_order",
				Mesh: render3d.LineMesh{
					Mode:      render3d.LineModeSegments,
					Positions: []math3d.Vec3{{X: -1.2, Y: 0.75, Z: 0.9}, {X: 1.2, Y: 0.75, Z: 0.9}},
				},
				Material: scenemodel.Material{
					BaseColor:   math3d.Vec4{X: 0, Y: 1, Z: 1, W: 1},
					AlphaMode:   render3d.AlphaOpaque,
					NoDepthTest: true,
				},
				LocalBounds: math3d.AABB{Min: math3d.Vec3{X: -1.2, Y: 0.75, Z: 0.9}, Max: math3d.Vec3{X: 1.2, Y: 0.75, Z: 0.9}},
			},
		)

		h, err := renderer.Add(dynBuilt)
		if err != nil {
			t.Fatalf("Renderer.Add(dynBuilt): %v", err)
		}
		imgAdded := renderOnce()
		var magentaHits int
		for y := 0; y < sz/2; y++ {
			c := imgAdded.RGBAAt(sz/2, y)
			if c.R > 200 && c.B > 200 && c.G < 50 {
				magentaHits++
			}
		}
		if magentaHits == 0 {
			t.Fatalf("expected dynamically added high-RenderOrder magenta line visible on top after >256 draws")
		}

		// Removing the handle must stop drawing the dynamic lines cleanly.
		renderer.Remove(h)
		imgRemoved := renderOnce()
		for y := 0; y < sz/2; y++ {
			c := imgRemoved.RGBAAt(sz/2, y)
			if c.R > 200 && c.B > 200 && c.G < 50 {
				t.Fatalf("removed dynamic line still rendered magenta pixel at (%d,%d)", sz/2, y)
			}
		}
	})
}
