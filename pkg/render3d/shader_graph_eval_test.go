package render3d_test

import (
	"errors"
	"image"
	"image/color"
	"math"
	"strings"
	"sync"
	"testing"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

func TestShaderGraphDCCInputNodesAndValidation(t *testing.T) {
	t.Run("objectPosition_generatedUV_objectRandom_vertexAttribute_compile", func(t *testing.T) {
		g := render3d.NewShaderGraph("dcc-inputs", render3d.ShaderOutputPBR)
		g.AddNode(render3d.ShaderNode{ID: "opos", Kind: render3d.NodeObjectPosition})
		g.AddNode(render3d.ShaderNode{ID: "guv", Kind: render3d.NodeGeneratedUV})
		g.AddNode(render3d.ShaderNode{ID: "ornd", Kind: render3d.NodeObjectRandom})
		g.AddNode(render3d.ShaderNode{ID: "vattr", Kind: render3d.NodeVertexAttribute, Attribute: "_MASK", OutputType: render3d.SocketVec3})
		g.AddNode(render3d.ShaderNode{ID: "tan", Kind: render3d.NodeVertexAttribute, Attribute: "TANGENT", OutputType: render3d.SocketVec4})
		g.AddNode(render3d.ShaderNode{ID: "sum1", Kind: render3d.NodeAdd})
		g.AddNode(render3d.ShaderNode{ID: "sum2", Kind: render3d.NodeAdd})
		g.AddNode(render3d.ShaderNode{ID: "albedo", Kind: render3d.NodeMix})
		g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})

		g.Connect("opos", "out", "sum1", "a")
		g.Connect("guv", "out", "sum1", "b")
		g.Connect("sum1", "out", "sum2", "a")
		g.Connect("vattr", "out", "sum2", "b")
		g.Connect("sum2", "out", "albedo", "a")
		g.Connect("tan", "rgb", "albedo", "b")
		g.Connect("ornd", "out", "albedo", "t")
		g.Connect("albedo", "out", "out", "albedo")

		compiled, err := g.CompileWithOptions(render3d.ShaderGraphCompileOptions{ExtraVertexAttributes: true})
		if err != nil {
			t.Fatalf("CompileWithOptions: %v", err)
		}
		if len(compiled.VertexAttributes) != 2 || compiled.VertexAttributes[0] != "TANGENT" || compiled.VertexAttributes[1] != "_MASK" {
			t.Fatalf("VertexAttributes = %v, want [TANGENT _MASK]", compiled.VertexAttributes)
		}
		if err := render3d.CompileCheckShaderGraph(g, render3d.ShaderGraphCompileOptions{ExtraVertexAttributes: true}); err != nil {
			t.Fatalf("CompileCheckShaderGraph: %v", err)
		}
	})

	t.Run("vertexAttribute_validation_errors", func(t *testing.T) {
		gEmpty := render3d.NewShaderGraph("empty-attr", render3d.ShaderOutputUnlit)
		gEmpty.AddNode(render3d.ShaderNode{ID: "a", Kind: render3d.NodeVertexAttribute})
		gEmpty.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		gEmpty.Connect("a", "rgb", "out", "color")
		if err := gEmpty.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("empty attribute err = %v, want ErrInvalidShaderGraph", err)
		}

		gTooMany := render3d.NewShaderGraph("too-many-attrs", render3d.ShaderOutputUnlit)
		gTooMany.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		prev := ""
		for i, name := range []string{"_A", "_B", "_C", "_D", "_E"} {
			id := "v" + name
			gTooMany.AddNode(render3d.ShaderNode{ID: id, Kind: render3d.NodeVertexAttribute, Attribute: name, OutputType: render3d.SocketVec3})
			if i == 0 {
				prev = id
			} else {
				addID := "add" + name
				gTooMany.AddNode(render3d.ShaderNode{ID: addID, Kind: render3d.NodeAdd})
				gTooMany.Connect(prev, "out", addID, "a")
				gTooMany.Connect(id, "out", addID, "b")
				prev = addID
			}
		}
		gTooMany.Connect(prev, "out", "out", "color")
		if err := gTooMany.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("too many vertex attributes err = %v, want ErrInvalidShaderGraph", err)
		}
	})

	t.Run("ExtractMeshVertexAttribute_and_ObjectRandom", func(t *testing.T) {
		m := render3d.Mesh{
			Positions:    []math3d.Vec3{{X: 0, Y: 0, Z: 0}, {X: 1, Y: 0, Z: 0}},
			UVs:          []math3d.Vec2{{X: 0.25, Y: 0.75}, {X: 0.5, Y: 0.5}},
			UV2s:         []math3d.Vec2{{X: 0.1, Y: 0.2}, {X: 0.3, Y: 0.4}},
			LinearColors: []math3d.Vec4{{X: 0.2, Y: 0.4, Z: 0.6, W: 0.8}, {X: 1, Y: 0, Z: 0, W: 1}},
			Tangents:     []math3d.Vec4{{X: 0, Y: 1, Z: 0, W: -1}, {X: 1, Y: 0, Z: 0, W: 1}},
			Custom: map[string]render3d.VertexAttribute{
				"_MASK": {Components: 2, Data: []float32{0.3, 0.7, 0.9, 0.1}},
			},
		}
		if got := render3d.ExtractMeshVertexAttribute(&m, 0, "COLOR_0"); got != (math3d.Vec4{X: 0.2, Y: 0.4, Z: 0.6, W: 0.8}) {
			t.Fatalf("COLOR_0 = %v", got)
		}
		if got := render3d.ExtractMeshVertexAttribute(&m, 0, "TEXCOORD_0"); got != (math3d.Vec4{X: 0.25, Y: 0.75, Z: 0, W: 1}) {
			t.Fatalf("TEXCOORD_0 = %v", got)
		}
		if got := render3d.ExtractMeshVertexAttribute(&m, 0, "UV2"); got != (math3d.Vec4{X: 0.1, Y: 0.2, Z: 0, W: 1}) {
			t.Fatalf("UV2 = %v", got)
		}
		if got := render3d.ExtractMeshVertexAttribute(&m, 0, "TANGENT"); got != (math3d.Vec4{X: 0, Y: 1, Z: 0, W: -1}) {
			t.Fatalf("TANGENT = %v", got)
		}
		if got := render3d.ExtractMeshVertexAttribute(&m, 0, "_MASK"); got != (math3d.Vec4{X: 0.3, Y: 0.7, Z: 0, W: 1}) {
			t.Fatalf("_MASK = %v", got)
		}
		if got := render3d.ExtractMeshVertexAttribute(&m, 0, "_MISSING"); got != (math3d.Vec4{W: 1}) {
			t.Fatalf("_MISSING = %v", got)
		}
		if packed := render3d.PackMeshVertexAttributes(m, []string{"TANGENT", "_MASK"}); len(packed) != 2*2*16 {
			t.Fatalf("packed bytes = %d, want %d", len(packed), 2*2*16)
		}

		r1 := render3d.ShaderGraphObjectRandom("crate_01")
		r2 := render3d.ShaderGraphObjectRandom("crate_01")
		r3 := render3d.ShaderGraphObjectRandom("crate_02")
		if r1 != r2 || !(r1 >= 0) || !(r1 < 1) || !(r3 >= 0) || !(r3 < 1) || r1 == r3 {
			t.Fatalf("ObjectRandom unexpected: r1=%v r2=%v r3=%v", r1, r2, r3)
		}
		if render3d.ShaderGraphObjectRandom("") != 0 {
			t.Fatalf("empty ObjectRandom = %v, want 0", render3d.ShaderGraphObjectRandom(""))
		}
	})
}

func TestShaderGraphEvaluatorCoreAndConcurrency(t *testing.T) {
	g := render3d.NewShaderGraph("eval-core", render3d.ShaderOutputPBR)
	g.DoubleSided = true
	g.AddParam(render3d.ShaderParam{Name: "tint", Type: render3d.SocketColor, Default: render3d.ShaderFloatList{1, 1, 1, 1}})
	g.AddParam(render3d.ShaderParam{Name: "useAlt", Type: render3d.SocketBool})
	g.AddParam(render3d.ShaderParam{Name: "roughScale", Type: render3d.SocketFloat, Default: render3d.ShaderFloatList{0.5}})
	g.AddParam(render3d.ShaderParam{Name: "tex", Type: render3d.SocketTexture2D})

	g.AddNode(render3d.ShaderNode{ID: "p_tint", Kind: render3d.NodeParam, Param: "tint"})
	g.AddNode(render3d.ShaderNode{ID: "p_alt", Kind: render3d.NodeParam, Param: "useAlt"})
	g.AddNode(render3d.ShaderNode{ID: "p_rough", Kind: render3d.NodeParam, Param: "roughScale"})
	g.AddNode(render3d.ShaderNode{ID: "p_tex", Kind: render3d.NodeParam, Param: "tex"})
	g.AddNode(render3d.ShaderNode{ID: "uv", Kind: render3d.NodeUV})
	g.AddNode(render3d.ShaderNode{ID: "samp", Kind: render3d.NodeSampleTexture2D})
	g.AddNode(render3d.ShaderNode{ID: "guv", Kind: render3d.NodeGeneratedUV})
	g.AddNode(render3d.ShaderNode{ID: "sel", Kind: render3d.NodeSelect})
	g.AddNode(render3d.ShaderNode{ID: "mul", Kind: render3d.NodeMul})
	g.AddNode(render3d.ShaderNode{ID: "fres", Kind: render3d.NodeFresnel})
	g.AddNode(render3d.ShaderNode{ID: "fres_rgb", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})

	g.Connect("p_tex", "out", "samp", "texture")
	g.Connect("uv", "out", "samp", "uv")
	g.Connect("p_alt", "out", "sel", "cond")
	g.Connect("guv", "out", "sel", "true")
	g.Connect("samp", "rgb", "sel", "false")
	g.Connect("sel", "out", "mul", "a")
	g.Connect("p_tint", "rgb", "mul", "b")
	g.Connect("mul", "out", "out", "albedo")
	g.Connect("p_rough", "out", "out", "roughness")
	g.Connect("fres", "out", "fres_rgb", "x")
	g.Connect("fres", "out", "fres_rgb", "y")
	g.Connect("fres", "out", "fres_rgb", "z")
	g.Connect("fres_rgb", "out", "out", "emissive")

	eval, err := render3d.NewShaderGraphEvaluator(g)
	if err != nil {
		t.Fatalf("NewShaderGraphEvaluator: %v", err)
	}
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	for y := range 2 {
		for x := range 2 {
			img.SetNRGBA(x, y, color.NRGBA{R: 128, G: 255, B: 0, A: 255})
		}
	}
	if err := eval.SetTexture("tex", &render3d.ShaderGraphEvalTexture{Image: img, SRGB: false}); err != nil {
		t.Fatalf("SetTexture: %v", err)
	}
	if err := eval.SetVec4("tint", math3d.Vec4{X: 0.5, Y: 0.5, Z: 1, W: 1}); err != nil {
		t.Fatalf("SetVec4: %v", err)
	}
	if err := eval.SetFloat("roughScale", 0.35); err != nil {
		t.Fatalf("SetFloat: %v", err)
	}

	ctx := render3d.ShaderGraphEvalContext{
		WorldPos:     math3d.Vec3{X: 0, Y: 0, Z: 0},
		ObjectPos:    math3d.Vec3{X: 0.5, Y: 0, Z: -0.5},
		ObjectBounds: math3d.AABB{Min: math3d.Vec3{X: -1, Y: -1, Z: -1}, Max: math3d.Vec3{X: 1, Y: 1, Z: 1}},
		WorldNormal:  math3d.Vec3{X: 0, Y: 0, Z: 1},
		UV:           math3d.Vec2{X: 0.5, Y: 0.5},
		CameraPos:    math3d.Vec3{X: 0, Y: 0, Z: 2},
		FrontFacing:  true,
	}

	res := eval.Evaluate(&ctx)
	if !(math.Abs(float64(res.Albedo.X-0.25)) <= 0.01) || !(math.Abs(float64(res.Albedo.Y-0.5)) <= 0.01) || !(math.Abs(float64(res.Albedo.Z)) <= 0.01) {
		t.Fatalf("texture branch Albedo = %v, want ~(0.25, 0.5, 0)", res.Albedo)
	}
	if !(math.Abs(float64(res.Roughness-0.35)) <= 1e-4) {
		t.Fatalf("Roughness = %v, want 0.35", res.Roughness)
	}
	if !(res.Emissive.X <= 0.01) {
		t.Fatalf("head-on Fresnel Emissive = %v, want ~0", res.Emissive)
	}

	// Switch bool parameter to select GeneratedUV branch.
	if err := eval.SetBool("useAlt", true); err != nil {
		t.Fatalf("SetBool: %v", err)
	}
	// Concurrent evaluation check for -race.
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			c := ctx
			r := eval.Evaluate(&c)
			// ObjectPos (0.5, 0, -0.5) in [-1, 1]^3 -> GeneratedUV = (0.75, 0.5, 0.25), multiplied by tint (0.5, 0.5, 1) -> (0.375, 0.25, 0.25)
			if !(math.Abs(float64(r.Albedo.X-0.375)) <= 1e-4) || !(math.Abs(float64(r.Albedo.Y-0.25)) <= 1e-4) || !(math.Abs(float64(r.Albedo.Z-0.25)) <= 1e-4) {
				t.Errorf("concurrent GeneratedUV Albedo = %v, want (0.375, 0.25, 0.25)", r.Albedo)
			}
		}()
	}
	wg.Wait()
}

func TestNodeMaterialGPUVsCPUEvaluatorParity(t *testing.T) {
	const w, h = 32, 32
	sr := gpu.NewSoftwareRenderer(w, h, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	// Unlit graph combining GeneratedUV, ObjectRandom, named vertex attribute _MASK, and Time.
	g := render3d.NewShaderGraph("gpu-cpu-parity", render3d.ShaderOutputUnlit)
	g.AddNode(render3d.ShaderNode{ID: "guv", Kind: render3d.NodeGeneratedUV})
	g.AddNode(render3d.ShaderNode{ID: "guv_s", Kind: render3d.NodeSplit})
	g.AddNode(render3d.ShaderNode{ID: "ornd", Kind: render3d.NodeObjectRandom})
	g.AddNode(render3d.ShaderNode{ID: "mask", Kind: render3d.NodeVertexAttribute, Attribute: "_MASK", OutputType: render3d.SocketFloat})
	g.AddNode(render3d.ShaderNode{ID: "time", Kind: render3d.NodeTime})
	g.AddNode(render3d.ShaderNode{ID: "t_scaled", Kind: render3d.NodeMul, Inputs: map[string]render3d.ShaderFloatList{"b": {0.2}}})
	g.AddNode(render3d.ShaderNode{ID: "b_sum", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "rgb", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})

	g.Connect("guv", "out", "guv_s", "in")
	g.Connect("guv_s", "x", "rgb", "x")
	g.Connect("ornd", "out", "rgb", "y")
	g.Connect("time", "out", "t_scaled", "a")
	g.Connect("mask", "out", "b_sum", "a")
	g.Connect("t_scaled", "out", "b_sum", "b")
	g.Connect("b_sum", "out", "rgb", "z")
	g.Connect("rgb", "out", "out", "color")

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	view := math3d.LookAt(math3d.Vec3{Z: 2}, math3d.Vec3{}, math3d.Vec3Up())
	proj := math3d.Ortho(-1, 1, -1, 1, 0.1, 10)
	camBuf.Write(render3d.CameraUniform{
		ViewProj: proj.Mul(view),
		View:     view,
		Eye:      math3d.Vec4{Z: 2, W: 1},
	})

	nm, err := render3d.NewNodeMaterial(nil, dev, g, render3d.NodeMaterialOptions{
		CameraLayout:          camBuf.Layout(),
		ExtraVertexAttributes: true,
		LinearOutput:          true,
		ColorFormat:           dev.SurfaceFormat(),
		DepthFormat:           gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}
	t.Cleanup(func() { _ = nm.Close() })

	mesh := render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -1, Y: -1, Z: 0}, {X: 1, Y: -1, Z: 0}, {X: 1, Y: 1, Z: 0}, {X: -1, Y: 1, Z: 0},
		},
		Normals: []math3d.Vec3{
			{X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1}, {X: 0, Y: 0, Z: 1},
		},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
		Custom: map[string]render3d.VertexAttribute{
			"_MASK": {Components: 1, Data: []float32{0.4, 0.4, 0.4, 0.4}},
		},
	}
	gpuMesh, err := render3d.UploadMesh(nil, dev, mesh, render3d.MeshUpload{})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = gpuMesh.Close() })
	attrBytes := render3d.PackMeshVertexAttributes(mesh, nm.VertexAttributes())
	attrBuf, err := dev.CreateBuffer(nil, gpu.BufferDesc{
		Label: "sg-parity-attrs",
		Size:  uint64(len(attrBytes)),
		Usage: gpu.UsageVertex | gpu.UsageCopyDst,
		Data:  attrBytes,
	})
	if err != nil {
		t.Fatalf("CreateBuffer attrs: %v", err)
	}
	t.Cleanup(func() { _ = attrBuf.Close() })

	objRand := render3d.ShaderGraphObjectRandom("parity_quad")
	bounds := mesh.Bounds()
	const simTime float32 = 1.5
	if err := nm.SetTime(simTime); err != nil {
		t.Fatal(err)
	}
	if err := nm.SetObjectBounds(bounds); err != nil {
		t.Fatal(err)
	}
	if err := nm.SetObjectRandom(objRand); err != nil {
		t.Fatal(err)
	}
	if err := nm.UpdateUniforms(dev); err != nil {
		t.Fatal(err)
	}

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-parity",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	nm.Bind(pass)
	pass.SetVertexBuffer(1, attrBuf, 0)
	gpuMesh.Draw(pass)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	img := sr.Image()
	c := img.RGBAAt(w/2, h/2)

	eval, err := render3d.NewShaderGraphEvaluator(g)
	if err != nil {
		t.Fatal(err)
	}
	gpuRGB := math3d.Vec3{
		X: float32(c.R) / 255,
		Y: float32(c.G) / 255,
		Z: float32(c.B) / 255,
	}
	cpuRes := eval.Evaluate(&render3d.ShaderGraphEvalContext{
		Time:         simTime,
		WorldPos:     math3d.Vec3{},
		ObjectPos:    math3d.Vec3{},
		ObjectBounds: bounds,
		ObjectRandom: objRand,
		WorldNormal:  math3d.Vec3{Z: 1},
		UV:           math3d.Vec2{X: 0.5, Y: 0.5},
		CameraPos:    math3d.Vec3{Z: 2},
		FrontFacing:  true,
		VertexAttr: func(name string) math3d.Vec4 {
			if name == "_MASK" {
				return math3d.Vec4{X: 0.4, W: 1}
			}
			return math3d.Vec4{W: 1}
		},
	})
	const tol = 0.04
	if !(math.Abs(float64(gpuRGB.X-cpuRes.Albedo.X)) <= tol) ||
		!(math.Abs(float64(gpuRGB.Y-cpuRes.Albedo.Y)) <= tol) ||
		!(math.Abs(float64(gpuRGB.Z-cpuRes.Albedo.Z)) <= tol) {
		t.Fatalf("GPU vs CPU parity mismatch at center: gpu=%v cpu=%v (tol=%v)", gpuRGB, cpuRes.Albedo, tol)
	}
}

func TestShaderGraphEvaluatorNaNInfSanitizationAndTangentFallback(t *testing.T) {
	// Graph producing +Inf via exp(100), huge/Inf via tan(pi/2), NaN via (exp(100) - exp(100)), and 0/0.
	g := render3d.NewShaderGraph("nan-inf-sanitize", render3d.ShaderOutputPBR)
	g.AddNode(render3d.ShaderNode{ID: "c100", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{100}})
	g.AddNode(render3d.ShaderNode{ID: "inf", Kind: render3d.NodeExp})
	g.AddNode(render3d.ShaderNode{ID: "nan", Kind: render3d.NodeSub})
	g.AddNode(render3d.ShaderNode{ID: "c0", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{0}})
	g.AddNode(render3d.ShaderNode{ID: "div0", Kind: render3d.NodeDiv})
	g.AddNode(render3d.ShaderNode{ID: "halfpi", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{float32(math.Pi / 2)}})
	g.AddNode(render3d.ShaderNode{ID: "tanv", Kind: render3d.NodeTan})
	g.AddNode(render3d.ShaderNode{ID: "badvec", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})
	g.AddNode(render3d.ShaderNode{ID: "normbad", Kind: render3d.NodeNormalize})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})

	g.Connect("c100", "out", "inf", "in")
	g.Connect("inf", "out", "nan", "a")
	g.Connect("inf", "out", "nan", "b")
	g.Connect("c0", "out", "div0", "a")
	g.Connect("c0", "out", "div0", "b")
	g.Connect("halfpi", "out", "tanv", "in")
	g.Connect("inf", "out", "badvec", "x")
	g.Connect("nan", "out", "badvec", "y")
	g.Connect("div0", "out", "badvec", "z")
	g.Connect("badvec", "out", "normbad", "in")

	g.Connect("badvec", "out", "out", "albedo")
	g.Connect("badvec", "out", "out", "emissive")
	g.Connect("nan", "out", "out", "metallic")
	g.Connect("nan", "out", "out", "roughness")
	g.Connect("inf", "out", "out", "opacity")
	g.Connect("nan", "out", "out", "clearcoat")
	g.Connect("inf", "out", "out", "clearcoatRoughness")
	g.Connect("nan", "out", "out", "ao")
	g.Connect("normbad", "out", "out", "normal")

	eval, err := render3d.NewShaderGraphEvaluator(g)
	if err != nil {
		t.Fatalf("NewShaderGraphEvaluator: %v", err)
	}
	res := eval.Evaluate(&render3d.ShaderGraphEvalContext{
		WorldNormal: math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: 0},
		ViewDir:     math3d.Vec3{X: float32(math.NaN()), Y: 0, Z: 0},
		FrontFacing: true,
	})
	checkFinite := func(name string, v float32) {
		t.Helper()
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			t.Fatalf("%s is non-finite: %v", name, v)
		}
	}
	checkFinite("Albedo.X", res.Albedo.X)
	checkFinite("Albedo.Y", res.Albedo.Y)
	checkFinite("Albedo.Z", res.Albedo.Z)
	checkFinite("Emissive.X", res.Emissive.X)
	checkFinite("Emissive.Y", res.Emissive.Y)
	checkFinite("Emissive.Z", res.Emissive.Z)
	checkFinite("Normal.X", res.Normal.X)
	checkFinite("Normal.Y", res.Normal.Y)
	checkFinite("Normal.Z", res.Normal.Z)
	if res.Albedo != (math3d.Vec3{}) || res.Emissive != (math3d.Vec3{}) {
		t.Fatalf("expected Inf/NaN/0 albedo & emissive sanitized to 0, got albedo=%v emissive=%v", res.Albedo, res.Emissive)
	}
	if res.Metallic != 0 || res.Roughness != 0.045 || res.Opacity != 1 || res.Clearcoat != 0 || res.ClearcoatRoughness != 1 || res.AO != 0 {
		t.Fatalf("unexpected sanitized scalars: met=%v rough=%v op=%v cc=%v ccr=%v ao=%v",
			res.Metallic, res.Roughness, res.Opacity, res.Clearcoat, res.ClearcoatRoughness, res.AO)
	}
	if res.Normal != (math3d.Vec3{Y: 1}) {
		t.Fatalf("expected fallback normal (0,1,0), got %v", res.Normal)
	}

	// Verify TANGENT fallback WGSL matches CPU default (1, 0, 0, 1) when ExtraVertexAttributes is false.
	gTan := render3d.NewShaderGraph("tangent-fallback", render3d.ShaderOutputUnlit)
	gTan.AddNode(render3d.ShaderNode{ID: "t", Kind: render3d.NodeVertexAttribute, Attribute: "TANGENT", OutputType: render3d.SocketVec4})
	gTan.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
	gTan.Connect("t", "rgb", "out", "color")
	compiled, err := gTan.CompileWithOptions(render3d.ShaderGraphCompileOptions{ExtraVertexAttributes: false})
	if err != nil {
		t.Fatalf("CompileWithOptions tangent fallback: %v", err)
	}
	if !strings.Contains(compiled.WGSL, "vec4<f32>(1.0, 0.0, 0.0, 1.0)") {
		t.Fatalf("expected WGSL tangent fallback vec4<f32>(1.0, 0.0, 0.0, 1.0), got:\n%s", compiled.WGSL)
	}
}
