package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"testing"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

// makeGridMorphMesh creates a tessellated NxN quad in [-0.6, 0.6]^2 facing +Z
// with numTargets distinct position+normal (and optional tangent) morph targets.
func makeGridMorphMesh(grid int, numTargets int, withTangents bool) render3d.MorphMesh {
	cols := grid + 1
	vCount := cols * cols
	pos := make([]math3d.Vec3, vCount)
	nrm := make([]math3d.Vec3, vCount)
	uvs := make([]math3d.Vec2, vCount)
	var tangents []math3d.Vec4
	if withTangents {
		tangents = make([]math3d.Vec4, vCount)
	}
	for y := range cols {
		for x := range cols {
			i := y*cols + x
			u := float32(x) / float32(grid)
			v := float32(y) / float32(grid)
			pos[i] = math3d.Vec3{X: (u - 0.5) * 1.2, Y: (v - 0.5) * 1.2, Z: 0}
			nrm[i] = math3d.Vec3{X: 0, Y: 0, Z: 1}
			uvs[i] = math3d.Vec2{X: u, Y: v}
			if withTangents {
				tangents[i] = math3d.Vec4{X: 1, Y: 0, Z: 0, W: 1}
			}
		}
	}
	indices := make([]uint32, 0, grid*grid*6)
	for y := range grid {
		for x := range grid {
			i0 := uint32(y*cols + x)
			i1 := i0 + 1
			i2 := i0 + uint32(cols)
			i3 := i2 + 1
			indices = append(indices, i0, i1, i3, i0, i3, i2)
		}
	}
	targets := make([]render3d.MorphTarget, numTargets)
	for ti := range numTargets {
		dp := make([]math3d.Vec3, vCount)
		dn := make([]math3d.Vec3, vCount)
		var dt []math3d.Vec3
		if withTangents {
			dt = make([]math3d.Vec3, vCount)
		}
		phase := float64(ti+1) * 0.37
		sx := float32(math.Sin(phase)) * 0.12
		sy := float32(math.Cos(phase*1.3)) * 0.12
		sz := float32(math.Sin(phase*0.7)) * 0.18
		for vi, p := range pos {
			fx := p.X / 0.6
			fy := p.Y / 0.6
			dp[vi] = math3d.Vec3{
				X: sx * fx,
				Y: sy * fy,
				Z: sz * (1.0 - 0.35*(fx*fx+fy*fy)),
			}
			dn[vi] = math3d.Vec3{
				X: float32(math.Cos(phase)) * 0.35 * fx,
				Y: float32(math.Sin(phase)) * 0.35 * fy,
				Z: -0.05,
			}
			if withTangents {
				dt[vi] = math3d.Vec3{
					X: -0.05,
					Y: float32(math.Sin(phase)) * 0.4,
					Z: float32(math.Cos(phase)) * 0.3,
				}
			}
		}
		targets[ti] = render3d.MorphTarget{
			Positions: dp,
			Normals:   dn,
			Tangents:  dt,
		}
	}
	return render3d.MorphMesh{
		Base: render3d.Mesh{
			Positions: pos,
			Normals:   nrm,
			UVs:       uvs,
			Tangents:  tangents,
			Indices:   indices,
		},
		Targets: targets,
	}
}

func evalMorphMeshCPURef(mm render3d.MorphMesh, weights []float32) render3d.Mesh {
	n := len(mm.Base.Positions)
	pos := make([]math3d.Vec3, n)
	nrm := make([]math3d.Vec3, len(mm.Base.Normals))
	for i := range n {
		var bn math3d.Vec3
		if i < len(mm.Base.Normals) {
			bn = mm.Base.Normals[i]
		}
		mp, mn := render3d.EvalMorphVertex(mm.Base.Positions[i], bn, i, mm.Targets, weights)
		pos[i] = mp
		if i < len(nrm) {
			nrm[i] = mn
		}
	}
	return render3d.Mesh{
		Positions: pos,
		Normals:   nrm,
		UVs:       mm.Base.UVs,
		Indices:   mm.Base.Indices,
	}
}

func countResourcesByOwner(owner string) (count int, bytes uint64) {
	for _, r := range render3d.Resources() {
		if r.Owner == owner {
			count++
			bytes += r.Bytes
		}
	}
	return count, bytes
}

func TestGPUMorphTable52TargetsARKitParityAndZeroVertexReupload(t *testing.T) {
	// 8x8 grid = 81 vertices x 52 ARKit targets x 2 texels (pos+norm) = 8424 texels (> 2048 -> multi-row 2D wrapping).
	const targetCount = 52
	mm := makeGridMorphMesh(8, targetCount, false)

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 2.5}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam.SetViewport(96, 96)

	sparseW := make([]float32, targetCount)
	sparseW[0] = 0.8
	sparseW[27] = 0.65
	sparseW[51] = 0.9

	negOverW := make([]float32, targetCount)
	negOverW[5] = -0.75
	negOverW[19] = 1.45
	negOverW[48] = -0.5

	all52W := make([]float32, targetCount)
	for i := range all52W {
		all52W[i] = float32(math.Sin(float64(i+1)*0.41)) * 0.18
	}

	cases := []struct {
		name       string
		weights    []float32
		wantActive int
	}{
		{"zero", make([]float32, targetCount), 0},
		{"sparse", sparseW, 3},
		{"negative_and_over_one", negOverW, 3},
		{"all_52_active", all52W, targetCount},
	}

	profiles := []struct {
		name string
		opts []nsgotest.Option
	}{
		{"full", nil},
		{"webgl2-gles3", []nsgotest.Option{nsgotest.NoGPUCompute()}},
	}

	for _, prof := range profiles {
		t.Run(prof.name, func(t *testing.T) {
			const size = 96
			var (
				dev       *gpu.Device
				baseMesh  *render3d.GPUMesh
				table     *render3d.GPUMorphTable
				camBuf    *render3d.CameraBuffer
				pipe      *gpu.Pipeline
				curW      []float32
				wantDiff  bool
				lastUpCnt uint64
			)
			curW = make([]float32, targetCount)

			opts := append([]nsgotest.Option{nsgotest.Size(size, size), nsgotest.ManualFrames()}, prof.opts...)
			app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
				return gpu.View(cx, gpu.ViewProps{
					TestID:      "morph52",
					Style:       core.Style{Width: core.Pt(size), Height: core.Pt(size)},
					DepthFormat: gpu.FormatDepth24Plus,
					OnReady: func(d *gpu.Device) {
						dev = d
						var err error
						baseMesh, err = render3d.UploadMesh(cx, dev, mm.Base, render3d.MeshUpload{Label: "arkit-base"})
						if err != nil {
							t.Fatalf("UploadMesh: %v", err)
						}
						table, err = render3d.NewGPUMorphTable(cx, dev, mm, render3d.MorphTableOptions{Label: "arkit-52"})
						if err != nil {
							t.Fatalf("NewGPUMorphTable: %v", err)
						}
						w, h := table.DeltaTextureSize()
						if w == 0 || h <= 1 {
							t.Fatalf("expected multi-row 2D delta texture for 52 targets, got %dx%d", w, h)
						}
						camBuf, err = render3d.NewCameraBuffer(cx, dev)
						if err != nil {
							t.Fatalf("NewCameraBuffer: %v", err)
						}
						pipe, err = render3d.NewGPUMorphMeshPipeline(cx, dev, camBuf.Layout(), table.Layout(), render3d.MorphPipelineOptions{
							Label:       "arkit-52-pipe",
							DepthFormat: gpu.FormatDepth24Plus,
						})
						if err != nil {
							t.Fatalf("NewGPUMorphMeshPipeline: %v", err)
						}
					},
					OnFrame: func(frame *gpu.Frame) {
						table.BeginFrame()
						if err := table.SetWeights(curW); err != nil {
							t.Fatalf("SetWeights: %v", err)
						}
						uploaded, err := table.Update(dev)
						if err != nil {
							t.Fatalf("table.Update: %v", err)
						}
						if wantDiff && !uploaded {
							t.Errorf("expected compact weight uniform upload on weight change")
						}
						if !wantDiff && uploaded {
							t.Errorf("unexpected upload when weights did not change")
						}
						lastUpCnt = table.WeightUploadCount()
						camBuf.WriteCamera(cam)
						pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
						pass.ClearColor(core.RGB(0x10141c))
						pass.ClearDepth(1)
						pass.SetPipeline(pipe)
						pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
						table.Bind(pass, render3d.MorphGroup)
						// Immutable baseMesh is NEVER re-uploaded.
						baseMesh.Draw(pass)
						pass.End()
						frame.Submit()
					},
				})
			}, opts...)

			var baseImg *image.RGBA
			for ci, tc := range cases {
				cpuMesh := evalMorphMeshCPURef(mm, tc.weights)
				cpuImg := renderCPUSkinnedReference(t, size, size, cpuMesh, cam)

				prevUploads := lastUpCnt
				app.Post(func() {
					curW = append(curW[:0], tc.weights...)
					wantDiff = ci > 0
				})
				app.Settle()
				app.Advance(16 * time.Millisecond)

				gpuImg, err := app.GPUReadPixels("id:morph52")
				if err != nil {
					t.Fatalf("case %s GPUReadPixels: %v", tc.name, err)
				}
				gpuCopy := cloneRGBA(gpuImg)
				if ci == 0 {
					baseImg = gpuCopy
					if lastUpCnt != 0 {
						t.Errorf("case %s: initial zero weights triggered %d uploads, want 0", tc.name, lastUpCnt)
					}
				} else {
					if lastUpCnt != prevUploads+1 {
						t.Errorf("case %s: WeightUploadCount = %d, want %d", tc.name, lastUpCnt, prevUploads+1)
					}
					if diffFromBase := countDifferingPixels(gpuCopy, baseImg, 3); diffFromBase < 80 {
						t.Errorf("morphed case %q barely changed from base: %d pixels", tc.name, diffFromBase)
					}
				}
				if table.ActiveCount() != tc.wantActive {
					t.Errorf("case %s: ActiveCount = %d, want %d", tc.name, table.ActiveCount(), tc.wantActive)
				}
				// Re-render unchanged weights: must NOT upload again.
				app.Post(func() { wantDiff = false })
				app.Settle()
				app.Advance(16 * time.Millisecond)
				if lastUpCnt != table.WeightUploadCount() {
					t.Errorf("case %s: unchanged weights incremented upload count", tc.name)
				}

				diff := countDifferingPixels(gpuCopy, cpuImg, 3)
				if maxAllowed := size * size / 200; diff > maxAllowed {
					t.Errorf("GPU vs CPU morph parity (%s) differed in %d pixels (limit %d)", tc.name, diff, maxAllowed)
				}
			}
		})
	}
}

func TestGPUMorphTableTop64SelectionAndTangents(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(64, 64, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	// 1. Over-64 non-zero weights: verify top-64 by |weight| are selected cleanly.
	mm70 := makeGridMorphMesh(2, 70, true)
	table, err := render3d.NewGPUMorphTable(nil, dev, mm70, render3d.MorphTableOptions{Label: "morph-70"})
	if err != nil {
		t.Fatalf("NewGPUMorphTable(70): %v", err)
	}
	defer table.Close()
	if !table.HasNormals() || !table.HasTangents() {
		t.Fatalf("expected HasNormals && HasTangents, got norm=%v tan=%v", table.HasNormals(), table.HasTangents())
	}

	ws := make([]float32, 70)
	for i := range ws {
		ws[i] = float32(i+1) * 0.01 // all 70 non-zero
	}
	if err := table.SetWeights(ws); err != nil {
		t.Fatalf("SetWeights(70): %v", err)
	}
	if uploaded, err := table.Update(dev); err != nil || !uploaded {
		t.Fatalf("Update(70) = (%v, %v), want (true, nil)", uploaded, err)
	}
	if table.ActiveCount() != render3d.MaxActiveMorphTargets {
		t.Fatalf("ActiveCount = %d, want %d", table.ActiveCount(), render3d.MaxActiveMorphTargets)
	}

	// 2. Verify morph_tangent in WGSL matches CPU EvalMorphVertexTangent on software GPU.
	mmTan := makeGridMorphMesh(1, 2, true)
	// Make a full-screen quad in NDC [-0.8, 0.8] and morph tangent strongly toward +Y.
	mmTan.Base.Positions = []math3d.Vec3{
		{X: -0.8, Y: -0.8, Z: 0.5},
		{X: 0.8, Y: -0.8, Z: 0.5},
		{X: 0.8, Y: 0.8, Z: 0.5},
		{X: -0.8, Y: 0.8, Z: 0.5},
	}
	mmTan.Base.Normals = []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}}
	mmTan.Base.UVs = []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}}
	mmTan.Base.Tangents = []math3d.Vec4{{X: 1, W: -1}, {X: 1, W: -1}, {X: 1, W: -1}, {X: 1, W: -1}}
	mmTan.Base.Indices = []uint32{0, 1, 2, 0, 2, 3}
	mmTan.Targets = []render3d.MorphTarget{
		{
			Positions: make([]math3d.Vec3, 4),
			Tangents:  []math3d.Vec3{{X: -1, Y: 1}, {X: -1, Y: 1}, {X: -1, Y: 1}, {X: -1, Y: 1}},
		},
	}
	mmTan.Weights = []float32{1.0}

	tanTable, err := render3d.NewGPUMorphTable(nil, dev, mmTan, render3d.MorphTableOptions{Label: "tan-table"})
	if err != nil {
		t.Fatalf("NewGPUMorphTable(tan): %v", err)
	}
	defer tanTable.Close()
	tanMesh, err := render3d.UploadMesh(nil, dev, mmTan.Base, render3d.MeshUpload{Label: "tan-base"})
	if err != nil {
		t.Fatalf("UploadMesh(tan): %v", err)
	}
	defer tanMesh.Close()

	tanShader := render3d.MorphWGSLForGroup(0) + `
struct VIn {
	@location(0) pos: vec3<f32>,
	@builtin(vertex_index) vid: u32,
}
struct VOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) tan: vec4<f32>,
}
@vertex fn vs_main(in: VIn) -> VOut {
	var out: VOut;
	out.clip = vec4<f32>(morph_position(in.pos, in.vid), 1.0);
	out.tan = morph_tangent(vec4<f32>(1.0, 0.0, 0.0, -1.0), in.vid);
	return out;
}
@fragment fn fs_main(in: VOut) -> @location(0) vec4<f32> {
	return vec4<f32>(in.tan.xyz * 0.5 + vec3<f32>(0.5, 0.5, 0.5), 1.0);
}
`
	mod, err := gpu.CompileWGSL(tanShader)
	if err != nil {
		t.Fatalf("CompileWGSL(tanShader): %v", err)
	}
	pipe, err := dev.CreatePipeline(nil, gpu.PipelineDesc{
		Label:         "tan-pipe",
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       []*gpu.BindGroupLayout{tanTable.Layout()},
		VertexBuffers: []gpu.VertexBufferLayout{render3d.MeshVertexLayout()},
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: gpu.CullNone},
		DepthStencil:  &gpu.DepthStencilState{Format: gpu.FormatDepth24Plus, DepthWrite: true, DepthCompare: gpu.CompareLess},
		Targets:       []gpu.ColorTargetState{{Format: dev.SurfaceFormat(), WriteMask: gpu.ColorWriteAll}},
	})
	if err != nil {
		t.Fatalf("CreatePipeline(tan): %v", err)
	}
	defer pipe.Close()

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	tanTable.Bind(pass, 0)
	tanMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("softgpu tan render: %v", err)
	}

	_, _, wantTan := render3d.EvalMorphVertexTangent(mmTan.Base.Positions[0], mmTan.Base.Normals[0], mmTan.Base.Tangents[0], 0, mmTan.Targets, mmTan.Weights)
	if wantTan.W != -1 || !math3d.Vec3.ApproxEqual(math3d.Vec3{X: wantTan.X, Y: wantTan.Y, Z: wantTan.Z}, math3d.Vec3{Y: 1}, 1e-5) {
		t.Fatalf("CPU EvalMorphVertexTangent = %+v, want (0, 1, 0, -1)", wantTan)
	}
	px := sr.Image().RGBAAt(32, 32)
	// (0, 1, 0) * 0.5 + 0.5 = (0.5, 1.0, 0.5) -> ~(128, 255, 128)
	if absDiffU8(px.R, 128) > 3 || absDiffU8(px.G, 255) > 3 || absDiffU8(px.B, 128) > 3 {
		t.Fatalf("morphed tangent pixel = %v, want ~(128, 255, 128)", px)
	}
}

// makeMorphedSkinnedBar creates a 2-bone vertical bar with 2 morph targets
// (bulge + tilt) so morph-first-then-skin produces a markedly different shape
// than skin-first-then-morph when bone 1 rotates 65 degrees!
func makeMorphedSkinnedBar() (render3d.SkinnedMesh, render3d.MorphMesh, []math3d.Mat4) {
	const segs = 6
	vCount := (segs + 1) * 2
	pos := make([]math3d.Vec3, vCount)
	nrm := make([]math3d.Vec3, vCount)
	uvs := make([]math3d.Vec2, vCount)
	joints := make([][4]uint16, vCount)
	weights := make([]math3d.Vec4, vCount)
	for row := range segs + 1 {
		fy := float32(row) / float32(segs)
		y := -0.9 + fy*1.8
		w1 := fy
		w0 := 1.0 - w1
		for col := range 2 {
			i := row*2 + col
			x := float32(-0.28)
			if col == 1 {
				x = 0.28
			}
			pos[i] = math3d.Vec3{X: x, Y: y, Z: 0}
			nrm[i] = math3d.Vec3{Z: 1}
			uvs[i] = math3d.Vec2{X: float32(col), Y: fy}
			joints[i] = [4]uint16{0, 1, 0, 0}
			weights[i] = math3d.Vec4{X: w0, Y: w1}
		}
	}
	indices := make([]uint32, 0, segs*6)
	for row := range segs {
		a := uint32(row * 2)
		b := a + 1
		c := a + 2
		d := a + 3
		indices = append(indices, a, b, d, a, d, c)
	}

	// Target 0: widen X strongly along upper half & tilt normals.
	dp0 := make([]math3d.Vec3, vCount)
	dn0 := make([]math3d.Vec3, vCount)
	// Target 1: shift +X and +Z on upper vertices.
	dp1 := make([]math3d.Vec3, vCount)
	dn1 := make([]math3d.Vec3, vCount)
	for row := range segs + 1 {
		fy := float32(row) / float32(segs)
		for col := range 2 {
			i := row*2 + col
			sign := float32(-1)
			if col == 1 {
				sign = 1
			}
			dp0[i] = math3d.Vec3{X: sign * 0.35 * fy, Y: 0.2 * fy, Z: 0.15 * fy}
			dn0[i] = math3d.Vec3{X: sign * 0.45 * fy, Y: 0.2 * fy, Z: 0}
			dp1[i] = math3d.Vec3{X: 0.3 * fy, Y: 0, Z: 0.25 * fy}
			dn1[i] = math3d.Vec3{X: 0.3, Y: -0.35 * fy, Z: 0}
		}
	}

	sm := render3d.SkinnedMesh{
		Positions:  pos,
		Normals:    nrm,
		UVs:        uvs,
		Joints:     joints,
		Weights:    weights,
		Indices:    indices,
		JointCount: 2,
	}
	mm := render3d.MorphMesh{
		Base: render3d.Mesh{
			Positions: pos,
			Normals:   nrm,
			UVs:       uvs,
			Indices:   indices,
		},
		Targets: []render3d.MorphTarget{
			{Positions: dp0, Normals: dn0},
			{Positions: dp1, Normals: dn1},
		},
	}
	// Joint 0 = identity, Joint 1 = rotate 65 deg around Z about pivot (0, -0.3, 0) + slight Y twist.
	j0 := math3d.Mat4Identity()
	j1 := math3d.Translate(math3d.Vec3{Y: -0.3}).
		Mul(math3d.RotateZ(math3d.DegToRad(65))).
		Mul(math3d.RotateY(math3d.DegToRad(25))).
		Mul(math3d.Translate(math3d.Vec3{Y: 0.3}))
	return sm, mm, []math3d.Mat4{j0, j1}
}

func evalCPUMorphThenSkin(sm render3d.SkinnedMesh, mm render3d.MorphMesh, morphW []float32, joints []math3d.Mat4) render3d.Mesh {
	n := len(sm.Positions)
	pos := make([]math3d.Vec3, n)
	nrm := make([]math3d.Vec3, n)
	for i := range n {
		mp, mn := render3d.EvalMorphVertex(sm.Positions[i], sm.Normals[i], i, mm.Targets, morphW)
		sp, sn := render3d.SkinVertex(mp, mn, sm.Joints[i], sm.Weights[i], joints)
		pos[i] = sp
		nrm[i] = sn
	}
	return render3d.Mesh{Positions: pos, Normals: nrm, UVs: sm.UVs, Indices: sm.Indices}
}

func TestGPUMorphCombinedMorphAndSkinningMainAndShadow(t *testing.T) {
	sm, mm, jointMats := makeMorphedSkinnedBar()
	morphWeights := []float32{0.85, 0.6}

	const size = 96
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0.2, Z: 3.4}, math3d.DegToRad(50), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3{X: -0.2, Y: 0, Z: 0}, math3d.Vec3Up())
	cam.SetViewport(size, size)

	// CPU reference: morph FIRST, then skin (glTF 2.0).
	cpuCombined := evalCPUMorphThenSkin(sm, mm, morphWeights, jointMats)
	cpuMainImg := renderCPUSkinnedReference(t, size, size, cpuCombined, cam)

	// 1. Main pass (unlit GPUMorphSkinnedWGSL) on software renderer.
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	gpuSM, err := render3d.UploadSkinnedMesh(nil, dev, sm, render3d.MeshUpload{Label: "combo-sm"})
	if err != nil {
		t.Fatalf("UploadSkinnedMesh: %v", err)
	}
	defer gpuSM.Close()
	palette, err := render3d.NewGPUSkinPalette(nil, dev, render3d.SkinPaletteOptions{Label: "combo-pal"})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette: %v", err)
	}
	defer palette.Close()
	if err := palette.Update(dev, jointMats); err != nil {
		t.Fatalf("palette.Update: %v", err)
	}
	morphTable, err := render3d.NewGPUMorphTable(nil, dev, mm, render3d.MorphTableOptions{Label: "combo-morph"})
	if err != nil {
		t.Fatalf("NewGPUMorphTable: %v", err)
	}
	defer morphTable.Close()
	if err := morphTable.SetWeights(morphWeights); err != nil {
		t.Fatalf("SetWeights: %v", err)
	}
	if _, err := morphTable.Update(dev); err != nil {
		t.Fatalf("morphTable.Update: %v", err)
	}
	morphSkin, err := render3d.NewGPUMorphSkinGroup(nil, dev, palette, morphTable, "combo-group")
	if err != nil {
		t.Fatalf("NewGPUMorphSkinGroup: %v", err)
	}
	defer morphSkin.Close()

	unlitPipe, err := render3d.NewGPUMorphSkinnedPipeline(nil, dev, camBuf.Layout(), morphSkin.Layout(), render3d.MorphPipelineOptions{
		Label:       "combo-unlit",
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewGPUMorphSkinnedPipeline: %v", err)
	}
	defer unlitPipe.Close()

	camBuf.WriteCamera(cam)
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(unlitPipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	morphSkin.Bind(pass, render3d.MorphGroup)
	gpuSM.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("combo unlit render: %v", err)
	}
	gpuMainImg := cloneRGBA(sr.Image())
	if diff := countDifferingPixels(gpuMainImg, cpuMainImg, 3); diff > size*size/200 {
		t.Errorf("combined GPU morph+skin main pass differed from CPU reference by %d pixels", diff)
	}

	// Verify LitPBRMorphSkinnedPipeline compiles and renders cleanly matching CPU-baked LitPBR!
	rig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.25}, Intensity: 1.0},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: -0.3, Y: -0.5, Z: -1.0}.Norm(),
			Color:     math3d.Vec3{X: 1, Y: 0.95, Z: 0.9},
			Intensity: 3.0,
		}},
	}
	lightBuf, err := render3d.NewLightBuffer(nil, dev, rig, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	defer lightBuf.Close()
	drawModel := math3d.Translate(math3d.Vec3{X: 0.1, Y: -0.05, Z: 0})
	pbrDraw, err := render3d.NewPBRDrawBuffer(nil, dev, nil, render3d.NewPBRDrawUniform(drawModel, render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.75, Y: 0.35, Z: 0.2},
		Alpha:     1,
		Roughness: 0.45,
		Metallic:  0.1,
	}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}
	defer pbrDraw.Close()

	litComboPipe, err := render3d.NewLitPBRMorphSkinnedPipeline(nil, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), morphSkin.Layout(), render3d.MorphPipelineOptions{
		Label:       "combo-lit-pbr",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRMorphSkinnedPipeline: %v", err)
	}
	defer litComboPipe.Close()

	litRefPipe, err := render3d.NewLitPBRPipelineWithOptions(nil, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), render3d.LitPBRPipelineOptions{
		Label:       "ref-lit-pbr",
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
	}
	defer litRefPipe.Close()

	cpuRefMesh, err := render3d.UploadMesh(nil, dev, cpuCombined, render3d.MeshUpload{Label: "cpu-combo-mesh"})
	if err != nil {
		t.Fatalf("UploadMesh cpuCombined: %v", err)
	}
	defer cpuRefMesh.Close()

	renderLit := func(useGPU bool) *image.RGBA {
		e := dev.BeginEncoder()
		p := e.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		if useGPU {
			p.SetPipeline(litComboPipe)
		} else {
			p.SetPipeline(litRefPipe)
		}
		p.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		p.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		p.SetBindGroup(render3d.PBRDrawGroup, pbrDraw.BindGroup())
		if useGPU {
			morphSkin.Bind(p, render3d.LitPBRMorphGroup)
			gpuSM.Draw(p)
		} else {
			cpuRefMesh.Draw(p)
		}
		p.End()
		dev.Submit(e.Finish())
		sr.WaitIdle()
		return cloneRGBA(sr.Image())
	}

	gpuLitImg := renderLit(true)
	cpuLitImg := renderLit(false)
	if cov := countNonClearPixels(gpuLitImg, skinClear); cov < 200 {
		t.Fatalf("LitPBR combined morph+skin coverage = %d, want >= 200", cov)
	}
	if diff := countDifferingPixels(gpuLitImg, cpuLitImg, 3); diff > size*size/200 {
		t.Errorf("LitPBR combined GPU morph+skin differed from CPU reference by %d pixels", diff)
	}

	// 2. Shadow pass parity: compare shadow cast onto a receiver plane by GPU
	// DrawMorphSkinnedCaster vs CPU-baked DrawCaster, and confirm it differs from unmorphed/unskinned!
	shadowMap, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{
		Label:      "combo-shadow",
		Resolution: 128,
		PCFKernel:  render3d.ShadowFilterHard,
		CullMode:   gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	defer shadowMap.Close()

	shadowCfg := render3d.DirectionalShadowConfig{
		Direction:  math3d.Vec3{X: 0, Y: 0, Z: -1},
		Target:     math3d.Vec3{X: 0, Y: 0, Z: -0.5},
		OrthoSize:  4.5,
		DepthRange: 10,
		Resolution: 128,
		DepthBias:  0.002,
		NormalBias: 0.01,
		PCFKernel:  render3d.ShadowFilterHard,
		Strength:   1.0,
	}
	if _, err := shadowMap.Update(dev, shadowCfg); err != nil {
		t.Fatalf("shadowMap.Update: %v", err)
	}
	shadowComboPipe, err := render3d.NewMorphSkinnedShadowPipeline(nil, dev, shadowMap.CasterLayout(), morphSkin.Layout(), render3d.MorphShadowPipelineOptions{
		Label:    "combo-shadow-pipe",
		CullMode: gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("NewMorphSkinnedShadowPipeline: %v", err)
	}
	defer shadowComboPipe.Close()

	// Receiver backdrop quad behind the caster at Z = -1.2 so the caster casts a clear silhouette shadow.
	receiverMesh, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -2.2, Y: -2.2, Z: -1.2},
			{X: 2.2, Y: -2.2, Z: -1.2},
			{X: 2.2, Y: 2.2, Z: -1.2},
			{X: -2.2, Y: 2.2, Z: -1.2},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "receiver"})
	if err != nil {
		t.Fatalf("UploadMesh receiver: %v", err)
	}
	defer receiverMesh.Close()

	shadowLitPipe, err := render3d.NewLitPBRPipelineWithOptions(nil, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), render3d.LitPBRPipelineOptions{
		Label:        "recv-lit-shadow",
		DepthFormat:  gpu.FormatDepth24Plus,
		ShadowLayout: shadowMap.Layout(),
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions(shadow): %v", err)
	}
	defer shadowLitPipe.Close()

	shadowLightRig := render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.1, Y: 0.1, Z: 0.1}, Intensity: 1.0},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}
	_ = lightBuf.Update(dev, shadowLightRig)
	pbrDraw.Write(dev, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.85, Y: 0.85, Z: 0.85},
		Alpha:     1,
		Roughness: 0.8,
	}))

	renderShadowReceiver := func(castFn func(sp *gpu.RenderPass)) *image.RGBA {
		e := dev.BeginEncoder()
		sp := shadowMap.BeginShadowPass(dev, e)
		castFn(sp)
		sp.End()

		p := e.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		p.SetPipeline(shadowLitPipe)
		p.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		p.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		p.SetBindGroup(render3d.PBRDrawGroup, pbrDraw.BindGroup())
		p.SetBindGroup(render3d.ShadowGroup, shadowMap.BindGroup())
		receiverMesh.Draw(p)
		p.End()
		dev.Submit(e.Finish())
		sr.WaitIdle()
		return cloneRGBA(sr.Image())
	}

	gpuShadowImg := renderShadowReceiver(func(sp *gpu.RenderPass) {
		if !shadowMap.DrawMorphSkinnedCaster(sp, shadowComboPipe, gpuSM, morphSkin, math3d.Mat4Identity()) {
			t.Fatalf("DrawMorphSkinnedCaster returned false")
		}
	})
	cpuShadowImg := renderShadowReceiver(func(sp *gpu.RenderPass) {
		if !shadowMap.DrawCaster(sp, cpuRefMesh, math3d.Mat4Identity()) {
			t.Fatalf("DrawCaster(cpuRefMesh) returned false")
		}
	})
	// Compare against unmorphed+unskinned rest mesh shadow to confirm shadow actually deformed.
	restMesh, err := render3d.UploadMesh(nil, dev, mm.Base, render3d.MeshUpload{Label: "rest-base"})
	if err != nil {
		t.Fatalf("UploadMesh rest: %v", err)
	}
	defer restMesh.Close()
	restShadowImg := renderShadowReceiver(func(sp *gpu.RenderPass) {
		shadowMap.DrawCaster(sp, restMesh, math3d.Mat4Identity())
	})

	if diff := countDifferingPixels(gpuShadowImg, cpuShadowImg, 4); diff > size*size/150 {
		t.Errorf("GPU vs CPU morphed+skinned shadow differed by %d pixels", diff)
	}
	if diffRest := countDifferingPixels(gpuShadowImg, restShadowImg, 15); diffRest < 80 {
		t.Errorf("morphed+skinned shadow barely differed from rest shadow (%d pixels)", diffRest)
	}

	// 3. Also verify rigid DrawMorphCaster shadow pass matches CPU-morphed rigid mesh shadow!
	rigidShadowPipe, err := render3d.NewMorphShadowPipeline(nil, dev, shadowMap.CasterLayout(), morphTable.Layout(), render3d.MorphShadowPipelineOptions{
		Label:    "rigid-morph-shadow-pipe",
		CullMode: gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("NewMorphShadowPipeline: %v", err)
	}
	defer rigidShadowPipe.Close()

	cpuRigidMorphed, err := render3d.UploadMesh(nil, dev, evalMorphMeshCPURef(mm, morphWeights), render3d.MeshUpload{Label: "cpu-rigid-morphed"})
	if err != nil {
		t.Fatalf("UploadMesh cpuRigidMorphed: %v", err)
	}
	defer cpuRigidMorphed.Close()

	gpuRigidShadowImg := renderShadowReceiver(func(sp *gpu.RenderPass) {
		if !shadowMap.DrawMorphCaster(sp, rigidShadowPipe, restMesh, morphTable, math3d.Mat4Identity()) {
			t.Fatalf("DrawMorphCaster returned false")
		}
	})
	cpuRigidShadowImg := renderShadowReceiver(func(sp *gpu.RenderPass) {
		shadowMap.DrawCaster(sp, cpuRigidMorphed, math3d.Mat4Identity())
	})
	if diff := countDifferingPixels(gpuRigidShadowImg, cpuRigidShadowImg, 4); diff > size*size/150 {
		t.Errorf("rigid GPU vs CPU morphed shadow differed by %d pixels", diff)
	}
}

func TestInstancedMorphMeshSingleDrawCallDistinctWeights(t *testing.T) {
	// Small base quad centered at origin (half-extent 0.25) with 6 morph targets:
	// target 0 expands tall (+Y), target 1 expands wide (+X), target 2 tilts normal strongly.
	base := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.22, Y: -0.22, Z: 0},
			{X: 0.22, Y: -0.22, Z: 0},
			{X: 0.22, Y: 0.22, Z: 0},
			{X: -0.22, Y: 0.22, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	tTall := render3d.MorphTarget{
		Positions: []math3d.Vec3{{Y: -0.55}, {Y: -0.55}, {Y: 0.55}, {Y: 0.55}},
	}
	tWide := render3d.MorphTarget{
		Positions: []math3d.Vec3{{X: -0.25}, {X: 0.25}, {X: 0.25}, {X: -0.25}},
	}
	tTilt := render3d.MorphTarget{
		Positions: make([]math3d.Vec3, 4),
		Normals:   []math3d.Vec3{{X: 1.5}, {X: 1.5}, {X: 1.5}, {X: 1.5}},
	}
	// Pad to 6 targets so texelsPerInst = 2 (exercises multi-vec4 weight packing!).
	tShiftUp := render3d.MorphTarget{
		Positions: []math3d.Vec3{{Y: 0.45}, {Y: 0.45}, {Y: 0.45}, {Y: 0.45}},
	}
	mm := render3d.MorphMesh{
		Base:    base,
		Targets: []render3d.MorphTarget{tTall, tWide, tTilt, {}, {}, tShiftUp},
	}

	const width, height = 160, 80
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2.4, float32(width)/float32(height), 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam.SetViewport(width, height)

	// 4 instances placed side-by-side along X = -1.65, -0.55, +0.55, +1.65.
	transforms := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -1.65}),
		math3d.Translate(math3d.Vec3{X: -0.55}),
		math3d.Translate(math3d.Vec3{X: 0.55}),
		math3d.Translate(math3d.Vec3{X: 1.65}),
	}
	weights := [][]float32{
		{0, 0, 0, 0, 0, 0},    // inst 0: base small square
		{1, 0, 0, 0, 0, 0},    // inst 1: tall vertical bar (reaches top & bottom)
		{0, 1, 1, 0, 0, 0},    // inst 2: wide + tilted normal (distinct color!)
		{0, 0, 0, 0, 0, 1.0},  // inst 3: shifted upward via target index 5 (second vec4 texel!)
	}

	var (
		dev  *gpu.Device
		inst *render3d.InstancedMorphMesh
		camB *render3d.CameraBuffer
		pipe *gpu.Pipeline
	)

	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID:      "inst-morph",
			Style:       core.Style{Width: core.Pt(width), Height: core.Pt(height)},
			DepthFormat: gpu.FormatDepth24Plus,
			OnReady: func(d *gpu.Device) {
				dev = d
				var err error
				inst, err = render3d.NewInstancedMorphMesh(cx, dev, mm, render3d.InstancedMorphOptions{
					Label:            "inst-morph-test",
					InstanceCapacity: 4,
				})
				if err != nil {
					t.Fatalf("NewInstancedMorphMesh: %v", err)
				}
				if err := inst.SetInstances(transforms, nil, nil, weights); err != nil {
					t.Fatalf("SetInstances: %v", err)
				}
				// Also verify SetInstanceWeight mutates a single target cleanly (set inst 3 target 5 to 1.2).
				if err := inst.SetInstanceWeight(3, 5, 1.2); err != nil {
					t.Fatalf("SetInstanceWeight: %v", err)
				}
				camB, err = render3d.NewCameraBuffer(cx, dev)
				if err != nil {
					t.Fatalf("NewCameraBuffer: %v", err)
				}
				pipe, err = render3d.NewInstancedMorphMeshPipeline(cx, dev, camB.Layout(), inst.Layout(), render3d.MorphPipelineOptions{
					Label:       "inst-morph-pipe",
					DepthFormat: gpu.FormatDepth24Plus,
					DoubleSided: true,
				})
				if err != nil {
					t.Fatalf("NewInstancedMorphMeshPipeline: %v", err)
				}
			},
			OnFrame: func(frame *gpu.Frame) {
				inst.BeginFrame()
				if _, err := inst.Update(dev); err != nil {
					t.Fatalf("inst.Update: %v", err)
				}
				camB.WriteCamera(cam)
				pass := frame.BeginRenderPass(gpu.RenderPassDesc{})
				pass.ClearColor(core.RGB(0x10141c))
				pass.ClearDepth(1)
				pass.SetPipeline(pipe)
				pass.SetBindGroup(render3d.CameraGroup, camB.BindGroup())
				inst.Draw(pass, render3d.MorphGroup)
				pass.End()
				frame.Submit()
			},
		})
	}, nsgotest.Size(width, height), nsgotest.ManualFrames(), nsgotest.NoGPUCompute())

	drawsBefore := gpuDraws(app)
	app.Advance(16 * time.Millisecond)
	drawsDelta := gpuDraws(app) - drawsBefore
	if drawsDelta != 1 {
		t.Fatalf("expected exactly 1 instanced draw call for 4 morphed instances, got %d", drawsDelta)
	}
	img, err := app.GPUReadPixels("id:inst-morph")
	if err != nil {
		t.Fatalf("GPUReadPixels: %v", err)
	}

	// Helper to project a world point to pixel coordinates.
	pxAt := func(wx, wy float32) color.RGBA {
		s, _, vis := cam.WorldToScreen(math3d.Vec3{X: wx, Y: wy, Z: 0}, width, height)
		if !vis {
			t.Fatalf("point (%v, %v) not visible", wx, wy)
		}
		return img.RGBAAt(int(s.X), int(s.Y))
	}
	isLit := func(c color.RGBA) bool {
		return absDiffU8(c.R, skinClear.R) > 10 || absDiffU8(c.G, skinClear.G) > 10 || absDiffU8(c.B, skinClear.B) > 10
	}

	// Instance 0 (-1.65): base small -> center lit, top (y=0.6) clear.
	c0Center := pxAt(-1.65, 0)
	if !isLit(c0Center) {
		t.Fatalf("inst 0 center clear: %v", c0Center)
	}
	if isLit(pxAt(-1.65, 0.6)) {
		t.Fatalf("inst 0 should not reach y=0.6")
	}

	// Instance 1 (-0.55): tall bar -> reaches y=0.6 AND y=-0.6!
	if !isLit(pxAt(-0.55, 0.6)) || !isLit(pxAt(-0.55, -0.6)) {
		t.Fatalf("inst 1 tall morph did not reach y=+-0.6")
	}

	// Instance 2 (+0.55): widened horizontally (reaches x=0.55+0.38=0.93) AND tilted normal (distinct color from inst 0)!
	c2Center := pxAt(0.55, 0)
	if !isLit(c2Center) || !isLit(pxAt(0.93, 0)) {
		t.Fatalf("inst 2 wide morph did not cover center or x=0.93")
	}
	if absDiffU8(c2Center.R, c0Center.R) < 10 && absDiffU8(c2Center.B, c0Center.B) < 10 {
		t.Errorf("inst 2 tilted normal shading (%v) did not differ from inst 0 (%v)", c2Center, c0Center)
	}

	// Instance 3 (+1.65): shifted upward via target 5 (w=1.2 -> +0.54 Y) -> y=+0.55 lit, y=-0.15 clear!
	if !isLit(pxAt(1.65, 0.55)) {
		t.Fatalf("inst 3 target-5 upward shift did not light y=0.55")
	}
	if isLit(pxAt(1.65, -0.15)) {
		t.Fatalf("inst 3 target-5 upward shift unexpectedly lit y=-0.15")
	}
}

func TestGPUMorphLitPBRAndInstancedShadowPipelines(t *testing.T) {
	const size = 64
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	mm := makeGridMorphMesh(2, 4, false)
	baseMesh, err := render3d.UploadMesh(sc, dev, mm.Base, render3d.MeshUpload{Label: "lit-morph-base"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	table, err := render3d.NewGPUMorphTable(sc, dev, mm, render3d.MorphTableOptions{Label: "lit-morph-table"})
	if err != nil {
		t.Fatalf("NewGPUMorphTable: %v", err)
	}
	_ = table.SetWeights([]float32{0.8, -0.4, 0.3, 0.5})
	if _, err := table.Update(dev); err != nil {
		t.Fatalf("table.Update: %v", err)
	}

	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{Z: 2.8}, math3d.DegToRad(45), 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam.SetViewport(size, size)

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.WriteCamera(cam)

	lightBuf, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 0.2, Y: 0.2, Z: 0.2}, Intensity: 1},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	pbrDraw, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 0.8, Y: 0.5, Z: 0.3},
		Alpha:     1,
		Roughness: 0.5,
	}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer: %v", err)
	}

	// 1. Rigid LitPBRMorphPipeline (sRGB + LinearOutput).
	litPipe, err := render3d.NewLitPBRMorphPipeline(sc, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), table.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRMorphPipeline: %v", err)
	}
	if _, err := render3d.NewLitPBRMorphPipeline(sc, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), table.Layout(), render3d.MorphPipelineOptions{
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	}); err != nil {
		t.Fatalf("NewLitPBRMorphPipeline(linear): %v", err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(litPipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
	pass.SetBindGroup(render3d.PBRDrawGroup, pbrDraw.BindGroup())
	table.Bind(pass, render3d.LitPBRMorphGroup)
	baseMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("LitPBRMorph render: %v", err)
	}
	if cov := countNonClearPixels(sr.Image(), skinClear); cov < 200 {
		t.Fatalf("LitPBRMorph coverage = %d, want >= 200", cov)
	}

	// 2. LitPBRInstancedMorphPipeline + InstancedMorphShadowPipeline + DrawInstancedMorphCaster.
	inst, err := render3d.NewInstancedMorphMeshShared(sc, dev, baseMesh, table, render3d.InstancedMorphOptions{Label: "lit-inst"})
	if err != nil {
		t.Fatalf("NewInstancedMorphMeshShared: %v", err)
	}
	if err := inst.SetInstances(
		[]math3d.Mat4{math3d.Translate(math3d.Vec3{X: -0.6}), math3d.Translate(math3d.Vec3{X: 0.6})},
		[]core.Color{core.RGB(0xff4040), core.RGB(0x4080ff)},
		nil,
		[][]float32{{1, 0, 0, 0}, {0, 1, 0, 0}},
	); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	if _, err := inst.Update(dev); err != nil {
		t.Fatalf("inst.Update: %v", err)
	}

	litInstPipe, err := render3d.NewLitPBRInstancedMorphPipeline(sc, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), inst.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRInstancedMorphPipeline: %v", err)
	}
	if _, err := render3d.NewLitPBRInstancedMorphPipeline(sc, dev, camBuf.Layout(), lightBuf.Layout(), pbrDraw.Layout(), inst.Layout(), render3d.MorphPipelineOptions{
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	}); err != nil {
		t.Fatalf("NewLitPBRInstancedMorphPipeline(linear): %v", err)
	}

	sm, err := render3d.NewDirectionalShadowMap(sc, dev, render3d.ShadowMapOptions{Resolution: 64, CullMode: gpu.CullNone})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	instShadowPipe, err := render3d.NewInstancedMorphShadowPipeline(sc, dev, sm.CasterLayout(), inst.Layout(), render3d.MorphShadowPipelineOptions{
		CullMode: gpu.CullNone,
	})
	if err != nil {
		t.Fatalf("NewInstancedMorphShadowPipeline: %v", err)
	}

	enc2 := dev.BeginEncoder()
	sp := sm.BeginShadowPass(dev, enc2)
	if !sm.DrawInstancedMorphCaster(sp, instShadowPipe, inst, math3d.Mat4Identity()) {
		t.Fatalf("DrawInstancedMorphCaster returned false")
	}
	sp.End()

	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass2.SetPipeline(litInstPipe)
	pass2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass2.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
	pass2.SetBindGroup(render3d.PBRDrawGroup, pbrDraw.BindGroup())
	inst.Draw(pass2, render3d.LitPBRMorphGroup)
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("LitPBRInstancedMorph + shadow render: %v", err)
	}
	if cov := countNonClearPixels(sr.Image(), skinClear); cov < 200 {
		t.Fatalf("LitPBRInstancedMorph coverage = %d, want >= 200", cov)
	}

	// Verify group-parameterized WGSL helpers produce valid WGSL.
	for _, src := range []string{
		render3d.MorphWGSLForGroup(2) + "\n@vertex fn vs(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> { return vec4<f32>(morph_position(vec3<f32>(0.0), i), 1.0); }\n@fragment fn fs() -> @location(0) vec4<f32> { return vec4<f32>(1.0); }",
		render3d.MorphSkinWGSLForGroup(2) + "\n@vertex fn vs(@builtin(vertex_index) i: u32) -> @builtin(position) vec4<f32> { return vec4<f32>(morph_skin_position(vec3<f32>(0.0), i, vec4<u32>(0u), vec4<f32>(1.0, 0.0, 0.0, 0.0)), 1.0); }\n@fragment fn fs() -> @location(0) vec4<f32> { return vec4<f32>(1.0); }",
		render3d.InstancedMorphWGSLForGroup(2) + "\n@vertex fn vs(@builtin(vertex_index) i: u32, @builtin(instance_index) inst: u32) -> @builtin(position) vec4<f32> { return vec4<f32>(instanced_morph_position(vec3<f32>(0.0), i, inst), 1.0); }\n@fragment fn fs() -> @location(0) vec4<f32> { return vec4<f32>(1.0); }",
	} {
		if _, err := gpu.CompileWGSL(src); err != nil {
			t.Errorf("CompileWGSL group helper failed: %v", err)
		}
	}
}

func TestGPUMorphSameEncoderMultiDrawIsolationAndRingFlush(t *testing.T) {
	// A quad centered at origin; target 0 moves it LEFT (-1.0), target 1 moves it RIGHT (+1.0).
	base := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.3, Y: -0.3, Z: 0},
			{X: 0.3, Y: -0.3, Z: 0},
			{X: 0.3, Y: 0.3, Z: 0},
			{X: -0.3, Y: 0.3, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	mm := render3d.MorphMesh{
		Base: base,
		Targets: []render3d.MorphTarget{
			{Positions: []math3d.Vec3{{X: -1.0}, {X: -1.0}, {X: -1.0}, {X: -1.0}}},
			{Positions: []math3d.Vec3{{X: 1.0}, {X: 1.0}, {X: 1.0}, {X: 1.0}}},
			{Positions: []math3d.Vec3{{Y: 0.75}, {Y: 0.75}, {Y: 0.75}, {Y: 0.75}}},
		},
	}

	const width, height = 96, 96
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3.0, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam.SetViewport(width, height)

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	defer camBuf.Close()
	baseMesh, err := render3d.UploadMesh(nil, dev, base, render3d.MeshUpload{Label: "iso-base"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	defer baseMesh.Close()

	// Start with InitialRingSlots=2 and perform 3 distinct updates+draws in ONE encoder
	// to verify BOTH same-encoder isolation AND mid-encoder ring growth without closing earlier rings!
	table, err := render3d.NewGPUMorphTable(nil, dev, mm, render3d.MorphTableOptions{
		Label:            "iso-table",
		InitialRingSlots: 2,
	})
	if err != nil {
		t.Fatalf("NewGPUMorphTable: %v", err)
	}
	defer table.Close()

	pipe, err := render3d.NewGPUMorphMeshPipeline(nil, dev, camBuf.Layout(), table.Layout(), render3d.MorphPipelineOptions{
		Label:       "iso-pipe",
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewGPUMorphMeshPipeline: %v", err)
	}
	defer pipe.Close()

	table.BeginFrame()
	camBuf.WriteCamera(cam)

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())

	// Draw 1: LEFT (-1, 0)
	_ = table.SetWeights([]float32{1, 0, 0})
	if _, err := table.Update(dev); err != nil {
		t.Fatalf("Update draw 1: %v", err)
	}
	table.Bind(pass, render3d.MorphGroup)
	baseMesh.Draw(pass)

	// Draw 2: RIGHT (+1, 0)
	_ = table.SetWeights([]float32{0, 1, 0})
	if _, err := table.Update(dev); err != nil {
		t.Fatalf("Update draw 2: %v", err)
	}
	table.Bind(pass, render3d.MorphGroup)
	baseMesh.Draw(pass)

	// Draw 3: TOP (0, +0.75) -> triggers ring growth from 2 -> 4 slots mid-encoder!
	_ = table.SetWeights([]float32{0, 0, 1})
	if _, err := table.Update(dev); err != nil {
		t.Fatalf("Update draw 3: %v", err)
	}
	table.Bind(pass, render3d.MorphGroup)
	baseMesh.Draw(pass)

	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("multi-draw encoder error: %v", err)
	}

	img := sr.Image()
	checkLit := func(label string, wx, wy float32, wantLit bool) {
		s, _, _ := cam.WorldToScreen(math3d.Vec3{X: wx, Y: wy}, width, height)
		c := img.RGBAAt(int(s.X), int(s.Y))
		lit := absDiffU8(c.R, skinClear.R) > 10 || absDiffU8(c.G, skinClear.G) > 10 || absDiffU8(c.B, skinClear.B) > 10
		if lit != wantLit {
			t.Errorf("%s at (%v,%v) px=(%d,%d): lit=%v (color=%v), want %v", label, wx, wy, int(s.X), int(s.Y), lit, c, wantLit)
		}
	}
	checkLit("draw1 left", -1.0, 0, true)
	checkLit("draw2 right", 1.0, 0, true)
	checkLit("draw3 top", 0, 0.75, true)
	checkLit("empty bottom", 0, -0.75, false)

	// Before BeginFrame, retired ring buffer is still tracked; BeginFrame must flush it cleanly.
	cntBefore, bytesBefore := countResourcesByOwner("morph_gpu")
	table.BeginFrame()
	cntAfter, bytesAfter := countResourcesByOwner("morph_gpu")
	if cntAfter >= cntBefore || bytesAfter >= bytesBefore {
		t.Errorf("BeginFrame did not flush retired ring: before=(%d, %dB) after=(%d, %dB)", cntBefore, bytesBefore, cntAfter, bytesAfter)
	}

	// Also verify InstancedMorphMesh same-encoder multi-draw isolation!
	inst, err := render3d.NewInstancedMorphMeshShared(nil, dev, baseMesh, table, render3d.InstancedMorphOptions{
		Label:            "iso-inst",
		InstanceCapacity: 1,
	})
	if err != nil {
		t.Fatalf("NewInstancedMorphMeshShared: %v", err)
	}
	defer inst.Close()
	instPipe, err := render3d.NewInstancedMorphMeshPipeline(nil, dev, camBuf.Layout(), inst.Layout(), render3d.MorphPipelineOptions{
		Label:       "iso-inst-pipe",
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewInstancedMorphMeshPipeline: %v", err)
	}
	defer instPipe.Close()

	inst.BeginFrame()
	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass2.SetPipeline(instPipe)
	pass2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())

	// Batch 1: 1 instance morphed LEFT.
	_ = inst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, nil, [][]float32{{1, 0, 0}})
	if _, err := inst.Update(dev); err != nil {
		t.Fatalf("inst.Update batch 1: %v", err)
	}
	inst.Draw(pass2, render3d.MorphGroup)

	// Batch 2: 1 instance morphed RIGHT in the same encoder!
	_ = inst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, nil, [][]float32{{0, 1, 0}})
	if _, err := inst.Update(dev); err != nil {
		t.Fatalf("inst.Update batch 2: %v", err)
	}
	inst.Draw(pass2, render3d.MorphGroup)

	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("instanced multi-draw encoder error: %v", err)
	}
	img = sr.Image()
	checkLit("inst batch1 left", -1.0, 0, true)
	checkLit("inst batch2 right", 1.0, 0, true)
	checkLit("inst center clear", 0, 0, false)
}

func TestGPUMorphValidationScopeDeviceLossAndZeroLeaks(t *testing.T) {
	baseCount, baseBytes := countResourcesByOwner("morph_gpu")

	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	mm := makeGridMorphMesh(2, 4, false)
	nan := float32(math.NaN())
	inf := float32(math.Inf(1))

	// 1. Disposed scope rejected on creation.
	disposed := core.NewRoot(core.RootOptions{})
	disposed.Dispose()
	if _, err := render3d.NewGPUMorphTable(disposed, dev, mm, render3d.MorphTableOptions{}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("NewGPUMorphTable(disposed) = %v, want ErrInvalidDescriptor", err)
	}
	if _, err := render3d.NewInstancedMorphMesh(disposed, dev, mm, render3d.InstancedMorphOptions{}); !errors.Is(err, gpu.ErrInvalidDescriptor) {
		t.Fatalf("NewInstancedMorphMesh(disposed) = %v, want ErrInvalidDescriptor", err)
	}

	// 2. Nil device rejected with ErrDeviceLost.
	if _, err := render3d.NewGPUMorphTable(nil, nil, mm, render3d.MorphTableOptions{}); !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("NewGPUMorphTable(nil dev) = %v, want ErrDeviceLost", err)
	}

	// 3. Scope disposal releases & untracks all Resources() cleanly.
	sc := core.NewRoot(core.RootOptions{})
	table, err := render3d.NewGPUMorphTable(sc, dev, mm, render3d.MorphTableOptions{Label: "leak-check"})
	if err != nil {
		t.Fatalf("NewGPUMorphTable: %v", err)
	}
	inst, err := render3d.NewInstancedMorphMesh(sc, dev, mm, render3d.InstancedMorphOptions{Label: "leak-inst"})
	if err != nil {
		t.Fatalf("NewInstancedMorphMesh: %v", err)
	}
	pal, err := render3d.NewGPUSkinPalette(sc, dev, render3d.SkinPaletteOptions{Label: "leak-pal"})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette: %v", err)
	}
	group, err := render3d.NewGPUMorphSkinGroup(sc, dev, pal, table, "leak-group")
	if err != nil {
		t.Fatalf("NewGPUMorphSkinGroup: %v", err)
	}

	// Validate NaN/Inf/OOB rejections leave previous state clean.
	if err := table.SetWeights([]float32{nan}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("SetWeights(NaN) = %v, want ErrInvalidMesh", err)
	}
	if err := table.SetWeights([]float32{inf}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("SetWeights(Inf) = %v, want ErrInvalidMesh", err)
	}
	if err := table.SetWeights([]float32{1, 2, 3, 4, 5}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("SetWeights(OOB) = %v, want ErrInvalidMesh", err)
	}
	if table.Dirty() {
		t.Errorf("invalid SetWeights marked table dirty")
	}

	badMat := math3d.Mat4Identity()
	badMat[0] = nan
	if err := inst.SetInstances([]math3d.Mat4{badMat}, nil, nil, nil); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("SetInstances(NaN mat) = %v, want ErrInvalidMesh", err)
	}
	if err := inst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, nil, [][]float32{{inf}}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("SetInstances(Inf weight) = %v, want ErrInvalidMesh", err)
	}
	if err := inst.SetInstanceWeight(0, 0, 0.5); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("SetInstanceWeight(empty) = %v, want ErrInvalidMesh", err)
	}

	liveCnt, liveBytes := countResourcesByOwner("morph_gpu")
	if liveCnt <= baseCount || liveBytes <= baseBytes {
		t.Fatalf("expected tracked morph_gpu resources while live, got (%d, %dB)", liveCnt, liveBytes)
	}

	// Dispose scope -> must release everything and return Resources() to exact baseline!
	sc.Dispose()
	if table.Valid() || inst.Valid() || group.Valid() {
		t.Errorf("resources still valid after scope disposal: table=%v inst=%v group=%v", table.Valid(), inst.Valid(), group.Valid())
	}
	// Idempotent Close after scope disposal.
	if err := table.Close(); err != nil {
		t.Errorf("Close after dispose (table): %v", err)
	}
	if err := inst.Close(); err != nil {
		t.Errorf("Close after dispose (inst): %v", err)
	}
	if err := group.Close(); err != nil {
		t.Errorf("Close after dispose (group): %v", err)
	}
	afterCnt, afterBytes := countResourcesByOwner("morph_gpu")
	if afterCnt != baseCount || afterBytes != baseBytes {
		t.Errorf("GPU resource leak after scope disposal: got (%d, %dB), want (%d, %dB)", afterCnt, afterBytes, baseCount, baseBytes)
	}

	// 4. Lost device handling in live gpu.View.
	var (
		viewDev   *gpu.Device
		viewTable *render3d.GPUMorphTable
	)
	app := nsgotest.Start(t, func(cx *core.Scope) core.Node {
		return gpu.View(cx, gpu.ViewProps{
			TestID: "loss-morph",
			Style:  core.Style{Width: core.Pt(16), Height: core.Pt(16)},
			OnReady: func(d *gpu.Device) {
				viewDev = d
				if viewTable == nil {
					var err error
					viewTable, err = render3d.NewGPUMorphTable(cx, d, mm, render3d.MorphTableOptions{Label: "loss-check", Retained: true})
					if err != nil {
						t.Fatalf("NewGPUMorphTable(retained): %v", err)
					}
				}
			},
		})
	}, nsgotest.Size(16, 16), nsgotest.ManualFrames())

	app.TriggerGPUDeviceLost("id:loss-morph", nsgotest.GPULostContextLost, "lost")
	if viewTable.Valid() {
		t.Fatal("table valid while device lost")
	}
	if err := viewTable.SetWeights([]float32{0.5}); err != nil {
		t.Fatalf("SetWeights while lost: %v", err)
	}
	if uploaded, err := viewTable.Update(viewDev); uploaded || !errors.Is(err, gpu.ErrDeviceLost) {
		t.Fatalf("Update while lost = (%v, %v), want (false, ErrDeviceLost)", uploaded, err)
	}
	if !viewTable.Dirty() {
		t.Fatal("table cleared Dirty while device was lost")
	}
	app.RestoreGPUDevice("id:loss-morph")
	if !viewTable.Valid() {
		t.Fatal("retained morph table not valid after restore")
	}
	if uploaded, err := viewTable.Update(viewDev); !uploaded || err != nil {
		t.Fatalf("Update after restore = (%v, %v), want (true, nil)", uploaded, err)
	}
	if viewTable.Dirty() {
		t.Fatal("table still dirty after post-restore Update")
	}
}

func TestGPUMorphFrame2UnchangedThenDirtySameEncoderIsolation(t *testing.T) {
	base := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.3, Y: -0.3, Z: 0},
			{X: 0.3, Y: -0.3, Z: 0},
			{X: 0.3, Y: 0.3, Z: 0},
			{X: -0.3, Y: 0.3, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	mm := render3d.MorphMesh{
		Base: base,
		Targets: []render3d.MorphTarget{
			{Positions: []math3d.Vec3{{X: -1.0}, {X: -1.0}, {X: -1.0}, {X: -1.0}}},
			{Positions: []math3d.Vec3{{X: 1.0}, {X: 1.0}, {X: 1.0}, {X: 1.0}}},
		},
		Weights: []float32{1, 0},
	}

	const size = 96
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3.0, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam.SetViewport(size, size)

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.WriteCamera(cam)

	baseMesh, err := render3d.UploadMesh(sc, dev, base, render3d.MeshUpload{Label: "f2-base"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	table, err := render3d.NewGPUMorphTable(sc, dev, mm, render3d.MorphTableOptions{Label: "f2-table", InitialRingSlots: 4})
	if err != nil {
		t.Fatalf("NewGPUMorphTable: %v", err)
	}
	pipe, err := render3d.NewGPUMorphMeshPipeline(sc, dev, camBuf.Layout(), table.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewGPUMorphMeshPipeline: %v", err)
	}

	isLitAt := func(img *image.RGBA, wx, wy float32) bool {
		s, _, _ := cam.WorldToScreen(math3d.Vec3{X: wx, Y: wy}, size, size)
		c := img.RGBAAt(int(s.X), int(s.Y))
		return absDiffU8(c.R, skinClear.R) > 10 || absDiffU8(c.G, skinClear.G) > 10 || absDiffU8(c.B, skinClear.B) > 10
	}

	// Frame 1: draw poseA (LEFT) at slot 0.
	table.BeginFrame()
	enc1 := dev.BeginEncoder()
	p1 := enc1.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	p1.SetPipeline(pipe)
	p1.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	table.Bind(p1, render3d.MorphGroup)
	baseMesh.Draw(p1)
	p1.End()
	dev.Submit(enc1.Finish())
	sr.WaitIdle()

	// Frame 2: BeginFrame() -> Draw 1 uses poseA UNCHANGED -> Draw 2 updates to poseB (RIGHT) in SAME encoder!
	table.BeginFrame()
	enc2 := dev.BeginEncoder()
	p2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	p2.SetPipeline(pipe)
	p2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())

	// Draw 1: unchanged poseA (LEFT). Update returns false; Bind must reserve slot 0!
	if up, err := table.Update(dev); err != nil || up {
		t.Fatalf("Frame 2 Draw 1 Update = (%v, %v), want (false, nil)", up, err)
	}
	table.Bind(p2, render3d.MorphGroup)
	baseMesh.Draw(p2)

	// Draw 2: dirty poseB (RIGHT) in same encoder must advance past slot 0 instead of overwriting it!
	_ = table.SetWeights([]float32{0, 1})
	if up, err := table.Update(dev); err != nil || !up {
		t.Fatalf("Frame 2 Draw 2 Update = (%v, %v), want (true, nil)", up, err)
	}
	table.Bind(p2, render3d.MorphGroup)
	baseMesh.Draw(p2)
	p2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("Frame 2 GPUMorphTable error: %v", err)
	}
	img := sr.Image()
	if !isLitAt(img, -1.0, 0) || !isLitAt(img, 1.0, 0) || isLitAt(img, 0, 0) {
		t.Fatalf("GPUMorphTable Frame 2 unchanged+dirty clobbered Draw 1: left=%v right=%v center=%v",
			isLitAt(img, -1.0, 0), isLitAt(img, 1.0, 0), isLitAt(img, 0, 0))
	}

	// Same regression test for InstancedMorphMesh!
	inst, err := render3d.NewInstancedMorphMeshShared(sc, dev, baseMesh, table, render3d.InstancedMorphOptions{
		Label:            "f2-inst",
		InstanceCapacity: 2,
	})
	if err != nil {
		t.Fatalf("NewInstancedMorphMeshShared: %v", err)
	}
	instPipe, err := render3d.NewInstancedMorphMeshPipeline(sc, dev, camBuf.Layout(), inst.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewInstancedMorphMeshPipeline: %v", err)
	}

	// Frame 1: upload poseA (LEFT) at offset 0.
	inst.BeginFrame()
	_ = inst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, nil, [][]float32{{1, 0}})
	if _, err := inst.Update(dev); err != nil {
		t.Fatalf("inst Frame 1 Update: %v", err)
	}
	enc3 := dev.BeginEncoder()
	p3 := enc3.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	p3.SetPipeline(instPipe)
	p3.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	inst.Draw(p3, render3d.MorphGroup)
	p3.End()
	dev.Submit(enc3.Finish())
	sr.WaitIdle()

	// Frame 2: BeginFrame() -> Draw 1 unchanged poseA (LEFT) -> Draw 2 dirty poseB (RIGHT) in SAME encoder!
	inst.BeginFrame()
	enc4 := dev.BeginEncoder()
	p4 := enc4.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	p4.SetPipeline(instPipe)
	p4.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())

	if up, err := inst.Update(dev); err != nil || up {
		t.Fatalf("inst Frame 2 Draw 1 Update = (%v, %v), want (false, nil)", up, err)
	}
	inst.Draw(p4, render3d.MorphGroup)

	_ = inst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, nil, nil, [][]float32{{0, 1}})
	if up, err := inst.Update(dev); err != nil || !up {
		t.Fatalf("inst Frame 2 Draw 2 Update = (%v, %v), want (true, nil)", up, err)
	}
	inst.Draw(p4, render3d.MorphGroup)
	p4.End()
	dev.Submit(enc4.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("Frame 2 InstancedMorphMesh error: %v", err)
	}
	img2 := sr.Image()
	if !isLitAt(img2, -1.0, 0) || !isLitAt(img2, 1.0, 0) || isLitAt(img2, 0, 0) {
		t.Fatalf("InstancedMorphMesh Frame 2 unchanged+dirty clobbered Draw 1: left=%v right=%v center=%v",
			isLitAt(img2, -1.0, 0), isLitAt(img2, 1.0, 0), isLitAt(img2, 0, 0))
	}
}

func TestGPUMorphScopeEffectOwnerCaptureSurvival(t *testing.T) {
	baseCount, baseBytes := countResourcesByOwner("morph_gpu")

	sr := gpu.NewSoftwareRenderer(32, 32, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()

	mm := makeGridMorphMesh(2, 3, false)
	root := core.NewRoot(core.RootOptions{})
	tick := core.NewSignal(root, 0)

	var (
		table *render3d.GPUMorphTable
		pal   *render3d.GPUSkinPalette
		group *render3d.GPUMorphSkinGroup
		inst  *render3d.InstancedMorphMesh
	)

	// Create inside root.Run(...) to verify creation attaches cleanly to root.
	root.Run(func() {
		var err error
		table, err = render3d.NewGPUMorphTable(root, dev, mm, render3d.MorphTableOptions{
			Label:            "effect-table",
			InitialRingSlots: 1,
		})
		if err != nil {
			t.Fatalf("NewGPUMorphTable: %v", err)
		}
		pal, err = render3d.NewGPUSkinPalette(root, dev, render3d.SkinPaletteOptions{Label: "effect-pal"})
		if err != nil {
			t.Fatalf("NewGPUSkinPalette: %v", err)
		}
		group, err = render3d.NewGPUMorphSkinGroup(root, dev, pal, table, "effect-group")
		if err != nil {
			t.Fatalf("NewGPUMorphSkinGroup: %v", err)
		}
		inst, err = render3d.NewInstancedMorphMesh(root, dev, mm, render3d.InstancedMorphOptions{
			Label:            "effect-inst",
			InstanceCapacity: 1,
		})
		if err != nil {
			t.Fatalf("NewInstancedMorphMesh: %v", err)
		}
	})

	// Grow rings inside a reactive Effect, then re-run the Effect multiple times!
	// If child scopes were captured by the transient Effect scope, re-running the
	// Effect would dispose the grown uniform ring, vertex ring, weight texture, and bind group!
	var effectRuns int
	root.Effect(func() {
		v := tick.Get()
		effectRuns++
		if v == 0 {
			return
		}
		// Force ring growth on GPUMorphTable (InitialRingSlots=1 -> grows on every tick) + GPUMorphSkinGroup rebuild + InstancedMorphMesh growth!
		w := float32(v) * 0.25
		if err := table.SetWeights([]float32{w, 0, 0}); err != nil {
			t.Errorf("SetWeights in effect: %v", err)
		}
		if _, err := table.Update(dev); err != nil {
			t.Errorf("table.Update in effect: %v", err)
		}
		if err := group.Sync(dev); err != nil {
			t.Errorf("group.Sync in effect: %v", err)
		}
		// Grow InstancedMorphMesh by pushing 2*v instances (exceeding initial capacity).
		mats := make([]math3d.Mat4, v*5)
		ws := make([][]float32, v*5)
		for i := range mats {
			mats[i] = math3d.Mat4Identity()
			ws[i] = []float32{w, 0, 0}
		}
		if err := inst.SetInstances(mats, nil, nil, ws); err != nil {
			t.Errorf("inst.SetInstances in effect: %v", err)
		}
		if _, err := inst.Update(dev); err != nil {
			t.Errorf("inst.Update in effect: %v", err)
		}
	})

	// Trigger Effect re-runs: tick 1 allocates grown rings; tick 2 disposes tick 1's Effect scope; tick 3 disposes tick 2's Effect scope.
	tick.Set(1)
	if !table.Valid() || !group.Valid() || !inst.Valid() {
		t.Fatalf("resources invalid after tick 1: table=%v group=%v inst=%v", table.Valid(), group.Valid(), inst.Valid())
	}
	// Do NOT touch table/group/inst inside tick 2's effect? Even simpler: tick 2 runs an empty-ish update; wait—tick 2 grows again, then check after an unrelated effect re-run that does NOT update!
	tick.Set(2)
	// Trigger a 3rd re-run that only reads tick (does NOT reallocate), disposing tick 2's effect scope!
	stop := root.Effect(func() { _ = tick.Get() })
	tick.Set(0) // v == 0 returns early WITHOUT replacing rings, while disposing tick 2's Effect scope!
	stop()
	if effectRuns < 3 {
		t.Fatalf("expected >= 3 effect runs, got %d", effectRuns)
	}
	if !table.Valid() || !group.Valid() || !inst.Valid() {
		t.Fatalf("live rings were destroyed by Effect scope re-run: table=%v group=%v inst=%v", table.Valid(), group.Valid(), inst.Valid())
	}
	table.BeginFrame()
	group.BeginFrame()
	inst.BeginFrame()
	if !table.Valid() || !group.Valid() || !inst.Valid() {
		t.Fatalf("resources invalid after BeginFrame: table=%v group=%v inst=%v", table.Valid(), group.Valid(), inst.Valid())
	}

	root.Dispose()
	if table.Valid() || group.Valid() || inst.Valid() {
		t.Fatalf("resources still valid after root.Dispose()")
	}
	afterCount, afterBytes := countResourcesByOwner("morph_gpu")
	if afterCount != baseCount || afterBytes != baseBytes {
		t.Fatalf("GPU resource leak after Effect growth + root.Dispose: got (%d, %dB), want (%d, %dB)", afterCount, afterBytes, baseCount, baseBytes)
	}
}

func TestGPUMorphSkinGroupAutoSyncOnRingGrowthAndBeginFrame(t *testing.T) {
	sm, mm, jointMats := makeMorphedSkinnedBar()
	const size = 96
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 3.6, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam.SetViewport(size, size)

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.WriteCamera(cam)
	gpuSM, err := render3d.UploadSkinnedMesh(sc, dev, sm, render3d.MeshUpload{Label: "autosync-sm"})
	if err != nil {
		t.Fatalf("UploadSkinnedMesh: %v", err)
	}
	pal, err := render3d.NewGPUSkinPalette(sc, dev, render3d.SkinPaletteOptions{Label: "autosync-pal"})
	if err != nil {
		t.Fatalf("NewGPUSkinPalette: %v", err)
	}
	if err := pal.Update(dev, jointMats); err != nil {
		t.Fatalf("pal.Update: %v", err)
	}
	// InitialRingSlots = 1 forces ring growth on the very first Update!
	table, err := render3d.NewGPUMorphTable(sc, dev, mm, render3d.MorphTableOptions{Label: "autosync-morph", InitialRingSlots: 1})
	if err != nil {
		t.Fatalf("NewGPUMorphTable: %v", err)
	}
	group, err := render3d.NewGPUMorphSkinGroup(sc, dev, pal, table, "autosync-group")
	if err != nil {
		t.Fatalf("NewGPUMorphSkinGroup: %v", err)
	}
	pipe, err := render3d.NewGPUMorphSkinnedPipeline(sc, dev, camBuf.Layout(), group.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewGPUMorphSkinnedPipeline: %v", err)
	}

	// Frame 1: Draw 1 at weights [0, 0], then grow morph ring to 2 slots mid-encoder and call group.Bind WITHOUT calling group.Sync!
	table.BeginFrame()
	group.BeginFrame()
	enc1 := dev.BeginEncoder()
	p1 := enc1.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	p1.SetPipeline(pipe)
	p1.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	group.Bind(p1, render3d.MorphGroup)
	gpuSM.Draw(p1)

	_ = table.SetWeights([]float32{0.9, 0.7})
	if _, err := table.Update(dev); err != nil {
		t.Fatalf("table.Update (ring grow 1->2): %v", err)
	}
	// Notice: NO explicit group.Sync(dev) call! group.Bind must auto-sync!
	group.Bind(p1, render3d.MorphGroup)
	gpuSM.Draw(p1)
	p1.End()
	dev.Submit(enc1.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("Frame 1 auto-sync render error: %v", err)
	}

	// Frame 2: table.BeginFrame() closes the old retired ring buffer, then grow again (2->4) and bind directly!
	table.BeginFrame()
	group.BeginFrame()
	_ = table.SetWeights([]float32{0.85, 0.6})
	if _, err := table.Update(dev); err != nil {
		t.Fatalf("Frame 2 table.Update: %v", err)
	}
	enc2 := dev.BeginEncoder()
	p2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	p2.SetPipeline(pipe)
	p2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	group.Bind(p2, render3d.MorphGroup)
	gpuSM.Draw(p2)
	p2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("Frame 2 post-BeginFrame auto-sync render error: %v", err)
	}
	cpuRef := renderCPUSkinnedReference(t, size, size, evalCPUMorphThenSkin(sm, mm, []float32{0.85, 0.6}, jointMats), cam)
	if diff := countDifferingPixels(sr.Image(), cpuRef, 3); diff > size*size/200 {
		t.Errorf("auto-synced GPUMorphSkinGroup differed from CPU ref by %d pixels", diff)
	}
}

func TestInstancedMorphSmallNonUniformMirroredScaleAndLitSRGBColor(t *testing.T) {
	// Base quad scaled 1000x in object space so when drawn with instance scale 0.001 it covers a visible patch!
	const objScale = 1000.0
	base := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.35 * objScale, Y: -0.35 * objScale, Z: 0},
			{X: 0.35 * objScale, Y: -0.35 * objScale, Z: 0},
			{X: 0.35 * objScale, Y: 0.35 * objScale, Z: 0},
			{X: -0.35 * objScale, Y: 0.35 * objScale, Z: 0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
	// Target 0 tilts normal to (+1, 0, 1) normalized -> distinct X component under uniform vs mirrored vs non-uniform scale!
	tilt := render3d.MorphTarget{
		Positions: make([]math3d.Vec3, 4),
		Normals:   []math3d.Vec3{{X: 1}, {X: 1}, {X: 1}, {X: 1}},
		Tangents:  []math3d.Vec3{{X: -1, Y: 1}, {X: -1, Y: 1}, {X: -1, Y: 1}, {X: -1, Y: 1}},
	}
	mm := render3d.MorphMesh{Base: base, Targets: []render3d.MorphTarget{tilt}}

	const width, height = 128, 64
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 1.5, float32(width)/float32(height), 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	cam.SetViewport(width, height)

	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	camBuf.WriteCamera(cam)

	inst, err := render3d.NewInstancedMorphMesh(sc, dev, mm, render3d.InstancedMorphOptions{Label: "scale-test"})
	if err != nil {
		t.Fatalf("NewInstancedMorphMesh: %v", err)
	}
	pipe, err := render3d.NewInstancedMorphMeshPipeline(sc, dev, camBuf.Layout(), inst.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewInstancedMorphMeshPipeline: %v", err)
	}

	// 3 instances at scale 0.001:
	// inst 0 (-0.9): uniform 0.001, base normal (0, 0, 1) -> must NOT underflow to (0, 1, 0)!
	// inst 1 (0.0):  non-uniform (0.001, 0.002, 0.001), tilted normal (+1, 0, +1)/sqrt2 -> +X stays positive.
	// inst 2 (+0.9): mirrored (-0.001, 0.001, 0.001), tilted normal (+1, 0, +1)/sqrt2 -> inverse-transpose flips X to negative!
	s := float32(0.001)
	transforms := []math3d.Mat4{
		math3d.Translate(math3d.Vec3{X: -0.9}).Mul(math3d.Scale(math3d.Vec3{X: s, Y: s, Z: s})),
		math3d.Translate(math3d.Vec3{X: 0.0}).Mul(math3d.Scale(math3d.Vec3{X: s, Y: s * 2, Z: s})),
		math3d.Translate(math3d.Vec3{X: 0.9}).Mul(math3d.Scale(math3d.Vec3{X: -s, Y: s, Z: s})),
	}
	if err := inst.SetInstances(transforms, nil, nil, [][]float32{{0}, {1}, {1}}); err != nil {
		t.Fatalf("SetInstances: %v", err)
	}
	if _, err := inst.Update(dev); err != nil {
		t.Fatalf("inst.Update: %v", err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetPipeline(pipe)
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	inst.Draw(pass, render3d.MorphGroup)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("small scale render error: %v", err)
	}
	img := sr.Image()
	pxAt := func(wx float32) color.RGBA {
		p, _, _ := cam.WorldToScreen(math3d.Vec3{X: wx}, width, height)
		return img.RGBAAt(int(p.X), int(p.Y))
	}

	// inst 0 has n = (0, 0, 1): shade = 1.0, base = (0.55, 0.55, 0.85) -> ~(140, 140, 217).
	// If normal underflowed to fallback (0, 1, 0), shade would be 0.25 and color ~(35, 51, 38)!
	c0 := pxAt(-0.9)
	if absDiffU8(c0.R, 140) > 6 || absDiffU8(c0.G, 140) > 6 || absDiffU8(c0.B, 217) > 6 {
		t.Fatalf("scale=0.001 normal underflowed: got pixel %v, want ~(140, 140, 217)", c0)
	}
	// inst 1 has +X normal component (higher R) while inst 2 (mirrored X) has -X normal component (lower R)!
	c1 := pxAt(0.0)
	c2 := pxAt(0.9)
	if c1.R <= c2.R+35 {
		t.Fatalf("mirrored X scale did not invert normal X: unmirrored=%v mirrored=%v", c1, c2)
	}

	// Verify LitPBRInstancedMorphWGSL decodes sRGB core.Color to linear (no double-gamma darkening!).
	// Mid-gray sRGB 0x808080 (128/255 = 0.50196) decodes to linear 0.21586.
	unitQuad := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: -0.5, Z: 0},
			{X: 0.5, Y: 0.5, Z: 0},
			{X: -0.5, Y: 0.5, Z: 0},
		},
		Normals:   []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:       []math3d.Vec2{{}, {X: 1}, {X: 1, Y: 1}, {Y: 1}},
		Indices:   []uint32{0, 1, 2, 0, 2, 3},
	}
	unitInst, err := render3d.NewInstancedMorphMesh(sc, dev, render3d.MorphMesh{Base: unitQuad}, render3d.InstancedMorphOptions{Label: "srgb-inst"})
	if err != nil {
		t.Fatalf("NewInstancedMorphMesh(unit): %v", err)
	}
	_ = unitInst.SetInstances([]math3d.Mat4{math3d.Mat4Identity()}, []core.Color{core.RGB(0x808080)}, nil, nil)
	if _, err := unitInst.Update(dev); err != nil {
		t.Fatalf("unitInst.Update: %v", err)
	}
	unitBase, err := render3d.UploadMesh(sc, dev, unitQuad, render3d.MeshUpload{Label: "srgb-ref"})
	if err != nil {
		t.Fatalf("UploadMesh(unit): %v", err)
	}

	lightBuf, err := render3d.NewLightBuffer(sc, dev, render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 1},
	}, render3d.LightBufferOptions{})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	// Instanced draw uses white BaseColor * sRGB(0x808080) decoded to linear.
	instDrawBuf, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: 1, Y: 1, Z: 1},
		Alpha:     1,
		Roughness: 1,
	}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer(inst): %v", err)
	}
	// Reference LitPBR draw uses the exact linear equivalent of sRGB 128/255 (~0.21586).
	lin128 := float32(math.Pow((128.0/255.0+0.055)/1.055, 2.4))
	refDrawBuf, err := render3d.NewPBRDrawBuffer(sc, dev, nil, render3d.NewPBRDrawUniform(math3d.Mat4Identity(), render3d.PBRMaterial{
		BaseColor: math3d.Vec3{X: lin128, Y: lin128, Z: lin128},
		Alpha:     1,
		Roughness: 1,
	}), false)
	if err != nil {
		t.Fatalf("NewPBRDrawBuffer(ref): %v", err)
	}
	litInstPipe, err := render3d.NewLitPBRInstancedMorphPipeline(sc, dev, camBuf.Layout(), lightBuf.Layout(), instDrawBuf.Layout(), unitInst.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRInstancedMorphPipeline: %v", err)
	}
	litRefPipe, err := render3d.NewLitPBRPipelineWithOptions(sc, dev, camBuf.Layout(), lightBuf.Layout(), refDrawBuf.Layout(), render3d.LitPBRPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewLitPBRPipelineWithOptions: %v", err)
	}

	renderOne := func(useInst bool) color.RGBA {
		e := dev.BeginEncoder()
		p := e.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		p.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		p.SetBindGroup(render3d.LightGroup, lightBuf.BindGroup())
		if useInst {
			p.SetPipeline(litInstPipe)
			p.SetBindGroup(render3d.PBRDrawGroup, instDrawBuf.BindGroup())
			unitInst.Draw(p, render3d.LitPBRMorphGroup)
		} else {
			p.SetPipeline(litRefPipe)
			p.SetBindGroup(render3d.PBRDrawGroup, refDrawBuf.BindGroup())
			unitBase.Draw(p)
		}
		p.End()
		dev.Submit(e.Finish())
		sr.WaitIdle()
		return sr.Image().RGBAAt(width/2, height/2)
	}
	gotCol := renderOne(true)
	wantCol := renderOne(false)
	if absDiffU8(gotCol.R, wantCol.R) > 3 || absDiffU8(gotCol.G, wantCol.G) > 3 || absDiffU8(gotCol.B, wantCol.B) > 3 {
		t.Fatalf("LitPBRInstancedMorph sRGB color decode mismatch: got %v, want linear-decoded ref %v", gotCol, wantCol)
	}
}

func TestGPUMorphPipelineOptionsReversedZSampleCountAndShadowValidation(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	sc := core.NewRoot(core.RootOptions{})
	defer sc.Dispose()

	// Zero-target mesh pass-through check.
	base := quadMesh()
	mm0 := render3d.MorphMesh{Base: base}
	table0, err := render3d.NewGPUMorphTable(sc, dev, mm0, render3d.MorphTableOptions{Label: "zero-targets"})
	if err != nil {
		t.Fatalf("NewGPUMorphTable(0 targets): %v", err)
	}
	if table0.TargetCount() != 0 || table0.ActiveCount() != 0 {
		t.Fatalf("0-target counts = (%d, %d), want (0, 0)", table0.TargetCount(), table0.ActiveCount())
	}
	baseMesh, err := render3d.UploadMesh(sc, dev, base, render3d.MeshUpload{Label: "zero-base"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	camBuf, err := render3d.NewCameraBuffer(sc, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{Z: 5}, 2, 1, 0.1, 20)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	// ReversedZ + SampleCount clamping (requesting 16 clamps to device max instead of failing pipeline creation).
	revPipe16, err := render3d.NewGPUMorphMeshPipeline(sc, dev, camBuf.Layout(), table0.Layout(), render3d.MorphPipelineOptions{
		Label:       "rev-z-morph-clamped",
		DepthFormat: gpu.FormatDepth24Plus,
		ReversedZ:   true,
		SampleCount: 16,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewGPUMorphMeshPipeline(ReversedZ, SampleCount=16): %v", err)
	}
	if !revPipe16.Valid() {
		t.Fatal("clamped MSAA ReversedZ pipeline is not valid")
	}

	// Render zero-target mesh with single-sample ReversedZ pipeline:
	// With ClearDepth=0 (far plane in reversed-Z), fragment depth in (0, 1) passes CompareGreater -> quad draws!
	// With ClearDepth=1 (near plane in reversed-Z), fragment depth in (0, 1) fails CompareGreater -> nothing draws!
	revPipe1, err := render3d.NewGPUMorphMeshPipeline(sc, dev, camBuf.Layout(), table0.Layout(), render3d.MorphPipelineOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		ReversedZ:   true,
		SampleCount: 1,
		DoubleSided: true,
	})
	if err != nil {
		t.Fatalf("NewGPUMorphMeshPipeline(ReversedZ, 1x): %v", err)
	}
	renderRevZ := func(clearDepth float32) int {
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x10141c)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: clearDepth},
		})
		pass.SetPipeline(revPipe1)
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		table0.Bind(pass, render3d.MorphGroup)
		baseMesh.Draw(pass)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("ReversedZ render (clearDepth=%v) error: %v", clearDepth, err)
		}
		return countNonClearPixels(sr.Image(), skinClear)
	}
	if cov := renderRevZ(0.0); cov < 50 {
		t.Fatalf("ReversedZ zero-target coverage at clearDepth=0 = %d, want >= 50", cov)
	}
	if cov := renderRevZ(1.0); cov != 0 {
		t.Fatalf("ReversedZ zero-target coverage at clearDepth=1 = %d, want 0 (CompareGreater must reject)", cov)
	}

	// Shadow pipeline option validation (NaN DepthBiasSlopeScale, invalid CullMode).
	sm, err := render3d.NewDirectionalShadowMap(sc, dev, render3d.ShadowMapOptions{Resolution: 32})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	if _, err := render3d.NewMorphShadowPipeline(sc, dev, sm.CasterLayout(), table0.Layout(), render3d.MorphShadowPipelineOptions{
		DepthBiasSlopeScale: float32(math.NaN()),
	}); !errors.Is(err, render3d.ErrInvalidShadow) {
		t.Fatalf("NaN DepthBiasSlopeScale err = %v, want ErrInvalidShadow", err)
	}
	if _, err := render3d.NewMorphShadowPipeline(sc, dev, sm.CasterLayout(), table0.Layout(), render3d.MorphShadowPipelineOptions{
		CullMode: gpu.CullMode(99),
	}); !errors.Is(err, render3d.ErrInvalidShadow) {
		t.Fatalf("invalid CullMode err = %v, want ErrInvalidShadow", err)
	}

	// MaxTextureDimension2D overflow rejection: craft a MorphMesh exceeding maxDim*maxDim texels.
	// Using empty-Positions targets (stride=1) makes allocation tiny in Go while totalTexels = tCount * vCount > maxDim^2!
	maxDim := dev.Limits().MaxTextureDimension2D
	if maxDim == 0 {
		maxDim = 2048
	}
	vCount := int(maxDim) + 1
	hugeMM := render3d.MorphMesh{
		Base:    render3d.Mesh{Positions: make([]math3d.Vec3, vCount)},
		Targets: make([]render3d.MorphTarget, int(maxDim)+1),
	}
	if _, err := render3d.NewGPUMorphTable(sc, dev, hugeMM, render3d.MorphTableOptions{}); !errors.Is(err, render3d.ErrInvalidMesh) {
		t.Fatalf("MaxTextureDimension2D overflow err = %v, want ErrInvalidMesh", err)
	}
}
