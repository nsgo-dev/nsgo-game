package render3d_test

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"math"
	"os"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nsgo-dev/nsgo-game/internal/formattest"
	"github.com/nsgo-dev/nsgo-game/internal/loaderrtest"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
	"github.com/nsgo-dev/nsgo/nsgotest"
)

func sgPtrF32(v float32) *float32 { return &v }
func sgPtrBool(v bool) *bool      { return &v }

func TestShaderGraphValidationErrors(t *testing.T) {
	validMinimal := func() *render3d.ShaderGraph {
		g := render3d.NewShaderGraph("min", render3d.ShaderOutputPBR)
		g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})
		return g
	}

	t.Run("nil graph", func(t *testing.T) {
		var g *render3d.ShaderGraph
		err := g.Validate()
		if !errors.Is(err, render3d.ErrInvalidShaderGraph) || !errors.Is(err, render3d.ErrInvalidMaterial) {
			t.Fatalf("err = %v, want ErrInvalidShaderGraph & ErrInvalidMaterial", err)
		}
	})

	t.Run("unsupported version and modes", func(t *testing.T) {
		g := validMinimal()
		g.Version = 99
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("wrong version: %v", err)
		}
		g = validMinimal()
		g.OutputMode = "deferred"
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("wrong outputMode: %v", err)
		}
		g = validMinimal()
		g.AlphaMode = "add"
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("wrong alphaMode: %v", err)
		}
		g = validMinimal()
		g.AlphaCutoff = sgPtrF32(float32(math.NaN()))
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("NaN alphaCutoff: %v", err)
		}
		g = validMinimal()
		g.VertexOffsetSpace = "clip"
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("wrong vertexOffsetSpace: %v", err)
		}
	})

	t.Run("type mismatch on edge", func(t *testing.T) {
		g := validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "v2", Kind: render3d.NodeConstVec2, Value: render3d.ShaderFloatList{1, 2}})
		g.AddNode(render3d.ShaderNode{ID: "v3", Kind: render3d.NodeConstVec3, Value: render3d.ShaderFloatList{1, 2, 3}})
		g.AddNode(render3d.ShaderNode{ID: "add", Kind: render3d.NodeAdd})
		g.Connect("v2", "out", "add", "a").Connect("v3", "out", "add", "b").Connect("add", "out", "out", "albedo")
		err := g.Validate()
		var sge *render3d.ShaderGraphError
		if !errors.As(err, &sge) || sge.NodeID != "add" {
			t.Fatalf("want *ShaderGraphError on node add, got %v", err)
		}
	})

	t.Run("2-node cycle detection", func(t *testing.T) {
		g := validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "a", Kind: render3d.NodeAdd, Inputs: map[string]render3d.ShaderFloatList{"b": {1}}})
		g.AddNode(render3d.ShaderNode{ID: "b", Kind: render3d.NodeAdd, Inputs: map[string]render3d.ShaderFloatList{"b": {1}}})
		g.Connect("a", "out", "b", "a").Connect("b", "out", "a", "a")
		err := g.Validate()
		var sge *render3d.ShaderGraphError
		if !errors.As(err, &sge) || !strings.Contains(sge.Reason, "cycle") {
			t.Fatalf("want cycle ShaderGraphError, got %v", err)
		}
	})

	t.Run("multi-node cycle detection", func(t *testing.T) {
		g := validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "n1", Kind: render3d.NodeNegate})
		g.AddNode(render3d.ShaderNode{ID: "n2", Kind: render3d.NodeAbs})
		g.AddNode(render3d.ShaderNode{ID: "n3", Kind: render3d.NodeSin})
		g.Connect("n1", "out", "n2", "in").Connect("n2", "out", "n3", "in").Connect("n3", "out", "n1", "in")
		err := g.Validate()
		var sge *render3d.ShaderGraphError
		if !errors.As(err, &sge) || sge.NodeID != "n1" || !strings.Contains(sge.Reason, "cycle") {
			t.Fatalf("want deterministic cycle error on n1, got %v", err)
		}
	})

	t.Run("unknown node kind and missing/duplicate node IDs", func(t *testing.T) {
		g := validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "bad", Kind: "mysteryNode"})
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("unknown kind: %v", err)
		}

		g = validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "", Kind: render3d.NodeTime})
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("empty id: %v", err)
		}

		g = validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "dup", Kind: render3d.NodeTime})
		g.AddNode(render3d.ShaderNode{ID: "dup", Kind: render3d.NodeTime})
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("duplicate id: %v", err)
		}
	})

	t.Run("missing output node and dangling socket", func(t *testing.T) {
		g := render3d.NewShaderGraph("no-out", render3d.ShaderOutputPBR)
		g.AddNode(render3d.ShaderNode{ID: "c", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{1}})
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("missing output: %v", err)
		}

		g = validMinimal()
		g.Connect("missing", "out", "out", "roughness")
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("dangling node: %v", err)
		}

		g = validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "c", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{0.5}})
		g.Connect("c", "badOut", "out", "roughness")
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("unknown output socket: %v", err)
		}
	})

	t.Run("duplicate input connection including albedo/baseColor alias", func(t *testing.T) {
		g := validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "c1", Kind: render3d.NodeConstVec3, Value: render3d.ShaderFloatList{1, 0, 0}})
		g.AddNode(render3d.ShaderNode{ID: "c2", Kind: render3d.NodeConstVec3, Value: render3d.ShaderFloatList{0, 1, 0}})
		g.Connect("c1", "out", "out", "albedo").Connect("c2", "out", "out", "baseColor")
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("duplicate albedo/baseColor: %v", err)
		}
	})

	t.Run("NaN and Inf constants and params", func(t *testing.T) {
		g := validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "nan", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{float32(math.NaN())}})
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("NaN constant: %v", err)
		}

		g = validMinimal()
		g.AddParam(render3d.ShaderParam{Name: "p", Type: render3d.SocketFloat, Default: render3d.ShaderFloatList{float32(math.Inf(1))}})
		if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("Inf param default: %v", err)
		}
	})

	t.Run("fragment-only FrontFacing used in vertexOffset rejected", func(t *testing.T) {
		g := validMinimal()
		g.AddNode(render3d.ShaderNode{ID: "ff", Kind: render3d.NodeFrontFacing})
		g.AddNode(render3d.ShaderNode{ID: "a", Kind: render3d.NodeConstVec3, Value: render3d.ShaderFloatList{0, 1, 0}})
		g.AddNode(render3d.ShaderNode{ID: "b", Kind: render3d.NodeConstVec3, Value: render3d.ShaderFloatList{0, 0, 0}})
		g.AddNode(render3d.ShaderNode{ID: "sel", Kind: render3d.NodeSelect})
		g.Connect("ff", "out", "sel", "cond").Connect("a", "out", "sel", "true").Connect("b", "out", "sel", "false").Connect("sel", "out", "out", "vertexOffset")
		err := g.Validate()
		var sge *render3d.ShaderGraphError
		if !errors.As(err, &sge) || sge.NodeID != "ff" || !strings.Contains(sge.Reason, "fragment-only") {
			t.Fatalf("want fragment-only stage error on ff, got %v", err)
		}
	})
}

func TestShaderGraphDeterministicCodegenAndUniformLayout(t *testing.T) {
	raw, err := os.ReadFile("testdata/snow_sway.shadergraph.yaml")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	g1, err := render3d.ParseShaderGraph(raw)
	if err != nil {
		t.Fatalf("ParseShaderGraph: %v", err)
	}
	c1, err := g1.Compile()
	if err != nil {
		t.Fatalf("Compile 1: %v", err)
	}

	// Reverse params, nodes, and edges to verify identical WGSL and layout.
	g2 := *g1
	g2.Params = slices.Clone(g1.Params)
	g2.Nodes = slices.Clone(g1.Nodes)
	g2.Edges = slices.Clone(g1.Edges)
	slices.Reverse(g2.Params)
	slices.Reverse(g2.Nodes)
	slices.Reverse(g2.Edges)

	c2, err := g2.Compile()
	if err != nil {
		t.Fatalf("Compile 2: %v", err)
	}
	if c1.WGSL != c2.WGSL {
		t.Fatalf("WGSL differs after reordering params/nodes/edges")
	}
	if c1.UniformSize%16 != 0 {
		t.Fatalf("UniformSize %d is not 16-byte aligned", c1.UniformSize)
	}
	for _, p := range c1.Params {
		if p.Type == render3d.SocketVec3 && (p.Align != 16 || p.Size != 12) {
			t.Fatalf("Vec3 param %q layout = (align %d, size %d), want WGSL's (16, 12)", p.Name, p.Align, p.Size)
		}
	}
}

func TestShaderGraphAllNodePrimitivesCompileCheck(t *testing.T) {
	// Exercise every math, trig, vector, matrix, shading, noise, texture, compare, select, and PBR output primitive.
	g := render3d.NewShaderGraph("all-primitives", render3d.ShaderOutputPBR)
	g.AddParam(render3d.ShaderParam{Name: "pFloat", Type: render3d.SocketFloat, Default: render3d.ShaderFloatList{0.5}})
	g.AddParam(render3d.ShaderParam{Name: "pVec2", Type: render3d.SocketVec2, Default: render3d.ShaderFloatList{1, 1}})
	g.AddParam(render3d.ShaderParam{Name: "pVec3", Type: render3d.SocketVec3, Default: render3d.ShaderFloatList{0.5, 0.5, 0.5}})
	g.AddParam(render3d.ShaderParam{Name: "pVec4", Type: render3d.SocketVec4, Default: render3d.ShaderFloatList{1, 1, 1, 1}})
	g.AddParam(render3d.ShaderParam{Name: "pColor", Type: render3d.SocketColor, Default: render3d.ShaderFloatList{0.8, 0.6, 0.4, 1}})
	g.AddParam(render3d.ShaderParam{Name: "pBool", Type: render3d.SocketBool, Bool: sgPtrBool(true)})
	g.AddParam(render3d.ShaderParam{Name: "pMat", Type: render3d.SocketMat4})
	g.AddParam(render3d.ShaderParam{Name: "pTex", Type: render3d.SocketTexture2D})
	g.AddParam(render3d.ShaderParam{Name: "pSamp", Type: render3d.SocketSampler})

	g.AddNode(render3d.ShaderNode{ID: "t", Kind: render3d.NodeTime})
	g.AddNode(render3d.ShaderNode{ID: "wp", Kind: render3d.NodeWorldPosition})
	g.AddNode(render3d.ShaderNode{ID: "vp", Kind: render3d.NodeViewPosition})
	g.AddNode(render3d.ShaderNode{ID: "wn", Kind: render3d.NodeWorldNormal})
	g.AddNode(render3d.ShaderNode{ID: "vn", Kind: render3d.NodeViewNormal})
	g.AddNode(render3d.ShaderNode{ID: "uv", Kind: render3d.NodeUV})
	g.AddNode(render3d.ShaderNode{ID: "vc", Kind: render3d.NodeVertexColor})
	g.AddNode(render3d.ShaderNode{ID: "cp", Kind: render3d.NodeCameraPosition})
	g.AddNode(render3d.ShaderNode{ID: "vd", Kind: render3d.NodeViewDirection})
	g.AddNode(render3d.ShaderNode{ID: "ff", Kind: render3d.NodeFrontFacing})

	g.AddNode(render3d.ShaderNode{ID: "npFloat", Kind: render3d.NodeParam, Param: "pFloat"})
	g.AddNode(render3d.ShaderNode{ID: "npVec2", Kind: render3d.NodeParam, Param: "pVec2"})
	g.AddNode(render3d.ShaderNode{ID: "npVec3", Kind: render3d.NodeParam, Param: "pVec3"})
	g.AddNode(render3d.ShaderNode{ID: "npVec4", Kind: render3d.NodeParam, Param: "pVec4"})
	g.AddNode(render3d.ShaderNode{ID: "npColor", Kind: render3d.NodeParam, Param: "pColor"})
	g.AddNode(render3d.ShaderNode{ID: "npBool", Kind: render3d.NodeParam, Param: "pBool"})
	g.AddNode(render3d.ShaderNode{ID: "npMat", Kind: render3d.NodeParam, Param: "pMat"})
	g.AddNode(render3d.ShaderNode{ID: "npTex", Kind: render3d.NodeParam, Param: "pTex"})
	g.AddNode(render3d.ShaderNode{ID: "npSamp", Kind: render3d.NodeParam, Param: "pSamp"})

	// Math chain exercising unary/binary/ternary/trig ops.
	g.AddNode(render3d.ShaderNode{ID: "c1", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{1.5}})
	g.AddNode(render3d.ShaderNode{ID: "c2", Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{0.25}})
	g.AddNode(render3d.ShaderNode{ID: "m_add", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "m_sub", Kind: render3d.NodeSub})
	g.AddNode(render3d.ShaderNode{ID: "m_mul", Kind: render3d.NodeMul})
	g.AddNode(render3d.ShaderNode{ID: "m_div", Kind: render3d.NodeDiv})
	g.AddNode(render3d.ShaderNode{ID: "m_mod", Kind: render3d.NodeMod})
	g.AddNode(render3d.ShaderNode{ID: "m_abs", Kind: render3d.NodeAbs})
	g.AddNode(render3d.ShaderNode{ID: "m_neg", Kind: render3d.NodeNegate})
	g.AddNode(render3d.ShaderNode{ID: "m_min", Kind: render3d.NodeMin})
	g.AddNode(render3d.ShaderNode{ID: "m_max", Kind: render3d.NodeMax})
	g.AddNode(render3d.ShaderNode{ID: "m_clamp", Kind: render3d.NodeClamp})
	g.AddNode(render3d.ShaderNode{ID: "m_sat", Kind: render3d.NodeSaturate})
	g.AddNode(render3d.ShaderNode{ID: "m_flr", Kind: render3d.NodeFloor})
	g.AddNode(render3d.ShaderNode{ID: "m_ceil", Kind: render3d.NodeCeil})
	g.AddNode(render3d.ShaderNode{ID: "m_frac", Kind: render3d.NodeFract})
	g.AddNode(render3d.ShaderNode{ID: "m_pow", Kind: render3d.NodePow})
	g.AddNode(render3d.ShaderNode{ID: "m_sqrt", Kind: render3d.NodeSqrt})
	g.AddNode(render3d.ShaderNode{ID: "m_exp", Kind: render3d.NodeExp})
	g.AddNode(render3d.ShaderNode{ID: "m_log", Kind: render3d.NodeLog})
	g.AddNode(render3d.ShaderNode{ID: "m_sign", Kind: render3d.NodeSign})
	g.AddNode(render3d.ShaderNode{ID: "m_step", Kind: render3d.NodeStep})
	g.AddNode(render3d.ShaderNode{ID: "m_sm", Kind: render3d.NodeSmoothstep})
	g.AddNode(render3d.ShaderNode{ID: "m_remap", Kind: render3d.NodeRemap, Clamp: true})
	g.AddNode(render3d.ShaderNode{ID: "m_sin", Kind: render3d.NodeSin})
	g.AddNode(render3d.ShaderNode{ID: "m_cos", Kind: render3d.NodeCos})
	g.AddNode(render3d.ShaderNode{ID: "m_tan", Kind: render3d.NodeTan})
	g.AddNode(render3d.ShaderNode{ID: "m_atan2", Kind: render3d.NodeAtan2})

	// Vector & matrix ops.
	g.AddNode(render3d.ShaderNode{ID: "tp", Kind: render3d.NodeTransformPoint})
	g.AddNode(render3d.ShaderNode{ID: "td", Kind: render3d.NodeTransformDir})
	g.AddNode(render3d.ShaderNode{ID: "cr", Kind: render3d.NodeCross})
	g.AddNode(render3d.ShaderNode{ID: "nr", Kind: render3d.NodeNormalize})
	g.AddNode(render3d.ShaderNode{ID: "rf", Kind: render3d.NodeReflect})
	g.AddNode(render3d.ShaderNode{ID: "dt", Kind: render3d.NodeDot})
	g.AddNode(render3d.ShaderNode{ID: "ln", Kind: render3d.NodeLength})
	g.AddNode(render3d.ShaderNode{ID: "ds", Kind: render3d.NodeDistance})
	g.AddNode(render3d.ShaderNode{ID: "sw", Kind: render3d.NodeSwizzle, Swizzle: "zyx"})
	g.AddNode(render3d.ShaderNode{ID: "sp", Kind: render3d.NodeSplit})
	g.AddNode(render3d.ShaderNode{ID: "cb", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})

	// Procedural, texture, UV, Fresnel, Compare, Select.
	g.AddNode(render3d.ShaderNode{ID: "uvx", Kind: render3d.NodeUVTransform})
	g.AddNode(render3d.ShaderNode{ID: "tex", Kind: render3d.NodeSampleTexture2D})
	g.AddNode(render3d.ShaderNode{ID: "tri", Kind: render3d.NodeTriplanarSample})
	g.AddNode(render3d.ShaderNode{ID: "n2v", Kind: render3d.NodeNoise2D, NoiseKind: render3d.NoiseValue})
	g.AddNode(render3d.ShaderNode{ID: "n2g", Kind: render3d.NodeNoise2D, NoiseKind: render3d.NoiseGradient})
	g.AddNode(render3d.ShaderNode{ID: "n2s", Kind: render3d.NodeNoise2D, NoiseKind: render3d.NoiseSimplex})
	g.AddNode(render3d.ShaderNode{ID: "n3v", Kind: render3d.NodeNoise3D, NoiseKind: render3d.NoiseValue})
	g.AddNode(render3d.ShaderNode{ID: "n3g", Kind: render3d.NodeNoise3D, NoiseKind: render3d.NoiseGradient})
	g.AddNode(render3d.ShaderNode{ID: "fbm2", Kind: render3d.NodeFBM, Octaves: 3})
	g.AddNode(render3d.ShaderNode{ID: "fbm3", Kind: render3d.NodeFBM, Octaves: 3})
	g.AddNode(render3d.ShaderNode{ID: "fr", Kind: render3d.NodeFresnel})
	g.AddNode(render3d.ShaderNode{ID: "cmp", Kind: render3d.NodeCompare, CompareOp: render3d.CompareGreater})
	g.AddNode(render3d.ShaderNode{ID: "sel", Kind: render3d.NodeSelect})
	g.AddNode(render3d.ShaderNode{ID: "sel2", Kind: render3d.NodeSelect})
	g.AddNode(render3d.ShaderNode{ID: "mixc", Kind: render3d.NodeMix})
	g.AddNode(render3d.ShaderNode{ID: "vtex", Kind: render3d.NodeSampleTexture2D})
	g.AddNode(render3d.ShaderNode{ID: "voff", Kind: render3d.NodeMul})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})

	// Wire math pipeline.
	g.Connect("t", "out", "m_add", "a").Connect("npFloat", "out", "m_add", "b")
	g.Connect("m_add", "out", "m_sub", "a").Connect("c2", "out", "m_sub", "b")
	g.Connect("m_sub", "out", "m_mul", "a").Connect("c1", "out", "m_mul", "b")
	g.Connect("m_mul", "out", "m_div", "a").Connect("c1", "out", "m_div", "b")
	g.Connect("m_div", "out", "m_mod", "a").Connect("c1", "out", "m_mod", "b")
	g.Connect("m_mod", "out", "m_abs", "in")
	g.Connect("m_abs", "out", "m_neg", "in")
	g.Connect("m_neg", "out", "m_min", "a").Connect("c1", "out", "m_min", "b")
	g.Connect("m_min", "out", "m_max", "a").Connect("c2", "out", "m_max", "b")
	g.Connect("m_max", "out", "m_clamp", "in").Connect("c2", "out", "m_clamp", "min").Connect("c1", "out", "m_clamp", "max")
	g.Connect("m_clamp", "out", "m_sat", "in")
	g.Connect("m_sat", "out", "m_flr", "in")
	g.Connect("m_flr", "out", "m_ceil", "in")
	g.Connect("m_ceil", "out", "m_frac", "in")
	g.Connect("m_frac", "out", "m_pow", "a").Connect("c1", "out", "m_pow", "b")
	g.Connect("m_pow", "out", "m_sqrt", "in")
	g.Connect("m_sqrt", "out", "m_exp", "in")
	g.Connect("m_exp", "out", "m_log", "in")
	g.Connect("m_log", "out", "m_sign", "in")
	g.Connect("c2", "out", "m_step", "edge").Connect("m_sign", "out", "m_step", "x")
	g.Connect("c2", "out", "m_sm", "edge0").Connect("c1", "out", "m_sm", "edge1").Connect("m_step", "out", "m_sm", "x")
	g.Connect("m_sm", "out", "m_remap", "in").Connect("c2", "out", "m_remap", "inMin").Connect("c1", "out", "m_remap", "inMax").Connect("c2", "out", "m_remap", "outMin").Connect("c1", "out", "m_remap", "outMax")
	g.Connect("m_remap", "out", "m_sin", "in")
	g.Connect("m_sin", "out", "m_cos", "in")
	g.Connect("m_cos", "out", "m_tan", "in")
	g.Connect("m_tan", "out", "m_atan2", "y").Connect("c1", "out", "m_atan2", "x")

	// Vector/matrix pipeline.
	g.Connect("npMat", "out", "tp", "matrix").Connect("wp", "out", "tp", "point")
	g.Connect("npMat", "out", "td", "matrix").Connect("wn", "out", "td", "dir")
	g.Connect("td", "out", "cr", "a").Connect("vn", "out", "cr", "b")
	g.Connect("cr", "out", "nr", "in")
	g.Connect("vd", "out", "rf", "i").Connect("nr", "out", "rf", "n")
	g.Connect("rf", "out", "dt", "a").Connect("vp", "out", "dt", "b")
	g.Connect("npVec3", "out", "ln", "in")
	g.Connect("wp", "out", "ds", "a").Connect("cp", "out", "ds", "b")
	g.Connect("tp", "out", "sw", "in")
	g.Connect("npVec4", "out", "sp", "in")
	g.Connect("sp", "x", "cb", "x").Connect("sp", "y", "cb", "y").Connect("sp", "z", "cb", "z")

	// Procedural + Texture + Select + Compare.
	g.Connect("uv", "out", "uvx", "uv").Connect("npVec2", "out", "uvx", "scale").Connect("t", "out", "uvx", "rotation")
	g.Connect("npTex", "out", "tex", "texture").Connect("npSamp", "out", "tex", "sampler").Connect("uvx", "out", "tex", "uv")
	g.Connect("npTex", "out", "tri", "texture").Connect("wp", "out", "tri", "worldPos").Connect("wn", "out", "tri", "worldNormal")
	g.Connect("uv", "out", "n2v", "uv").Connect("uv", "out", "n2g", "uv").Connect("uv", "out", "n2s", "uv")
	g.Connect("wp", "out", "n3v", "pos").Connect("wp", "out", "n3g", "pos")
	g.Connect("uv", "out", "fbm2", "pos").Connect("wp", "out", "fbm3", "pos")
	g.Connect("wn", "out", "fr", "normal").Connect("vd", "out", "fr", "viewDir")
	g.Connect("m_atan2", "out", "cmp", "a").Connect("dt", "out", "cmp", "b")
	g.Connect("cmp", "out", "sel", "cond").Connect("tex", "rgb", "sel", "true").Connect("tri", "rgb", "sel", "false")
	g.Connect("npBool", "out", "sel2", "cond").Connect("sel", "out", "sel2", "true").Connect("npColor", "rgb", "sel2", "false")
	g.Connect("sel2", "out", "mixc", "a").Connect("vc", "rgb", "mixc", "b").Connect("n2s", "out", "mixc", "t")

	// Vertex textureSampleLevel displacement.
	g.Connect("npTex", "out", "vtex", "texture").Connect("uv", "out", "vtex", "uv")
	g.Connect("vtex", "rgb", "voff", "a").Connect("c2", "out", "voff", "b")

	// Output PBR (connect all 10 slots).
	g.Connect("mixc", "out", "out", "albedo")
	g.Connect("n2v", "out", "out", "metallic")
	g.Connect("n2g", "out", "out", "roughness")
	g.Connect("sw", "out", "out", "normal")
	g.Connect("cb", "out", "out", "emissive")
	g.Connect("n3v", "out", "out", "opacity")
	g.Connect("fr", "out", "out", "clearcoat")
	g.Connect("fbm2", "out", "out", "clearcoatRoughness")
	g.Connect("fbm3", "out", "out", "ao")
	g.Connect("voff", "out", "out", "vertexOffset")

	// Also touch ff, ln, ds, n3g via unused/extra check? Let's verify CompileCheck with all pipeline variants!
	variants := []struct {
		name string
		opts render3d.ShaderGraphCompileOptions
	}{
		{"standalone-pbr", render3d.ShaderGraphCompileOptions{VertexColors: true}},
		{"lights-shadow-inlinefog", render3d.ShaderGraphCompileOptions{UseLightRig: true, UseShadowMap: true, InlineFog: true, VertexColors: true}},
		{"lights-csm-linear", render3d.ShaderGraphCompileOptions{UseLightRig: true, UseCSM: true, LinearOutput: true}},
		{"lights-ibl-inlinefog", render3d.ShaderGraphCompileOptions{UseLightRig: true, UseIBL: true, InlineFog: true}},
		{"lights-probe-ibl", render3d.ShaderGraphCompileOptions{UseLightRig: true, UseProbeIBL: true}},
		{"clustered-fallback-fog", render3d.ShaderGraphCompileOptions{ClusteredFallback: true, UseFogBuffer: true}},
		{"draw-fog", render3d.ShaderGraphCompileOptions{UseDrawBuffer: true, UseFogBuffer: true}},
	}
	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			if err := render3d.CompileCheckShaderGraph(g, tc.opts); err != nil {
				t.Fatalf("CompileCheckShaderGraph(%s): %v", tc.name, err)
			}
		})
	}
}

func TestShaderGraphFormatConformance(t *testing.T) {
	formattest.Run(t, formattest.Format[*render3d.ShaderGraph]{
		Decode:     render3d.ParseShaderGraph,
		Encode:     render3d.EncodeShaderGraph,
		Files:      []string{"testdata/snow_sway.shadergraph.yaml"},
		Doc:        "render3d#shadergraph",
		MaxVersion: render3d.ShaderGraphVersion,
	})
}

func TestShaderGraphYAMLLoadErrors(t *testing.T) {
	t.Run("unknown field rejected with line number", func(t *testing.T) {
		data := []byte("version: 1\nname: bad\nunknownKey: 123\nnodes:\n  - id: out\n    kind: outputPBR\n")
		_, err := render3d.ParseShaderGraph(data)
		loaderrtest.Expect(t, err, "", 3)
		if !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Errorf("want ErrInvalidShaderGraph, got %v", err)
		}
	})

	t.Run("wrong version points to version field", func(t *testing.T) {
		data := []byte("version: 99\nnodes:\n  - id: out\n    kind: outputPBR\n")
		_, err := render3d.ParseShaderGraph(data)
		loaderrtest.ExpectField(t, err, "", data, "version")
	})

	t.Run("LoadShaderGraphFS names file", func(t *testing.T) {
		data := []byte("version: 2\nnodes:\n  - id: out\n    kind: outputPBR\n")
		fsys := fstest.MapFS{"materials/rock.shadergraph.yaml": &fstest.MapFile{Data: data}}
		_, err := render3d.LoadShaderGraphFS(fsys, "materials/rock.shadergraph.yaml")
		loaderrtest.ExpectField(t, err, "materials/rock.shadergraph.yaml", data, "version")
	})

	t.Run("trailing document refused", func(t *testing.T) {
		data := []byte("version: 1\nnodes:\n  - id: out\n    kind: outputPBR\n---\nversion: 1\n")
		if _, err := render3d.ParseShaderGraph(data); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("want ErrInvalidShaderGraph for trailing doc, got %v", err)
		}
	})
}

func sgTallQuadMesh(halfW, halfH float32) render3d.Mesh {
	n := math3d.Vec3{Z: 1}
	return render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -halfW, Y: -halfH, Z: 0},
			{X: halfW, Y: -halfH, Z: 0},
			{X: halfW, Y: halfH, Z: 0},
			{X: -halfW, Y: halfH, Z: 0},
		},
		Normals: []math3d.Vec3{n, n, n, n},
		UVs: []math3d.Vec2{
			{X: 0, Y: 1},
			{X: 1, Y: 1},
			{X: 1, Y: 0},
			{X: 0, Y: 0},
		},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}
}

func sgLuma(c color.RGBA) float64 {
	return 0.2126*float64(c.R) + 0.7152*float64(c.G) + 0.0722*float64(c.B)
}

func TestNodeMaterialPBRSnowSwayLightsShadowFogIBL(t *testing.T) {
	const (
		width  = 64
		height = 64
	)
	raw, err := os.ReadFile("testdata/snow_sway.shadergraph.yaml")
	if err != nil {
		t.Fatalf("read testdata: %v", err)
	}
	graph, err := render3d.ParseShaderGraph(raw)
	if err != nil {
		t.Fatalf("ParseShaderGraph: %v", err)
	}
	// Verify lossless YAML round-trip produces identical bytes and compiles.
	reencoded, err := render3d.EncodeShaderGraph(graph)
	if err != nil {
		t.Fatalf("EncodeShaderGraph: %v", err)
	}
	if !bytes.Equal(raw, reencoded) {
		t.Fatalf("YAML round-trip mismatch")
	}

	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 3.0}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	lightBuf, err := render3d.NewLightBuffer(nil, dev, render3d.LightRig{
		Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.04},
		Directional: []render3d.DirectionalLight{{
			Direction: math3d.Vec3{X: 0, Y: 0, Z: -1},
			Color:     math3d.Vec3{X: 1, Y: 1, Z: 1},
			Intensity: 3.0,
		}},
	}, render3d.LightBufferOptions{Label: "sg-lights"})
	if err != nil {
		t.Fatalf("NewLightBuffer: %v", err)
	}
	t.Cleanup(func() { _ = lightBuf.Close() })

	shadowCfg := render3d.DirectionalShadowConfig{
		Direction:  math3d.Vec3{X: 0, Y: 0, Z: -1},
		Target:     math3d.Vec3Zero(),
		OrthoSize:  4,
		DepthRange: 10,
		Resolution: 64,
		DepthBias:  0.002,
		NormalBias: 0.01,
		PCFKernel:  render3d.ShadowFilterHard,
		Strength:   1.0,
	}
	shadowMap, err := render3d.NewDirectionalShadowMap(nil, dev, render3d.ShadowMapOptions{
		Resolution: 64,
		PCFKernel:  render3d.ShadowFilterHard,
	})
	if err != nil {
		t.Fatalf("NewDirectionalShadowMap: %v", err)
	}
	t.Cleanup(func() { _ = shadowMap.Close() })
	if _, err := shadowMap.Update(dev, shadowCfg); err != nil {
		t.Fatalf("shadowMap.Update: %v", err)
	}

	quadMesh, err := render3d.UploadMesh(nil, dev, sgTallQuadMesh(0.7, 0.9), render3d.MeshUpload{Label: "sg-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quadMesh.Close() })

	// Occluder mesh positioned in front of the light (Z = +1.0) covering the left half to cast a real shadow.
	occluderMesh, err := render3d.UploadMesh(nil, dev, render3d.Mesh{
		Positions: []math3d.Vec3{
			{X: -0.9, Y: -0.9, Z: 1.0},
			{X: 0.0, Y: -0.9, Z: 1.0},
			{X: 0.0, Y: 0.9, Z: 1.0},
			{X: -0.9, Y: 0.9, Z: 1.0},
		},
		Normals: []math3d.Vec3{{Z: 1}, {Z: 1}, {Z: 1}, {Z: 1}},
		UVs:     []math3d.Vec2{{X: 0, Y: 1}, {X: 1, Y: 1}, {X: 1, Y: 0}, {X: 0, Y: 0}},
		Indices: []uint32{0, 1, 2, 0, 2, 3},
	}, render3d.MeshUpload{Label: "sg-occluder"})
	if err != nil {
		t.Fatalf("UploadMesh occluder: %v", err)
	}
	t.Cleanup(func() { _ = occluderMesh.Close() })

	mat, err := render3d.NewNodeMaterial(nil, dev, graph, render3d.NodeMaterialOptions{
		Label:        "snow-sway-pbr",
		CameraLayout: camBuf.Layout(),
		LightLayout:  lightBuf.Layout(),
		ShadowLayout: shadowMap.Layout(),
		InlineFog:    true,
		DepthFormat:  gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })
	if mat.LightGroup() != 2 || mat.ShadowGroup() != 3 {
		t.Fatalf("assigned groups = (light %d, shadow %d), want (2, 3)", mat.LightGroup(), mat.ShadowGroup())
	}

	renderFrame := func(castShadow bool) *image.RGBA {
		if err := mat.UpdateUniforms(dev); err != nil {
			t.Fatalf("UpdateUniforms: %v", err)
		}
		enc := dev.BeginEncoder()
		if sPass := shadowMap.BeginShadowPass(dev, enc); sPass != nil {
			if castShadow {
				shadowMap.DrawCaster(sPass, occluderMesh, math3d.Mat4Identity())
			}
			sPass.End()
		}
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "sg-pbr-pass",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		pass.SetBindGroup(uint32(mat.LightGroup()), lightBuf.BindGroup())
		pass.SetBindGroup(uint32(mat.ShadowGroup()), shadowMap.BindGroup())
		mat.Draw(pass, quadMesh)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer: %v", err)
		}
		return sr.Image()
	}

	// 1. Unshadowed frame at time=0: top (snow) must be substantially brighter than bottom (rock).
	imgLit := renderFrame(false)
	topPx := imgLit.RGBAAt(width*5/8, height/4)
	botPx := imgLit.RGBAAt(width*5/8, height*3/4)
	if !(sgLuma(topPx) > sgLuma(botPx)+40) {
		t.Fatalf("snow height blend not visible: top=%v (luma %.1f) vs bottom=%v (luma %.1f)", topPx, sgLuma(topPx), botPx, sgLuma(botPx))
	}

	// 2. Shadowed frame: left half (behind occluder) must be noticeably darker than right half.
	imgShadow := renderFrame(true)
	shadowLeft := imgShadow.RGBAAt(width*3/8, height/4)
	litRight := imgShadow.RGBAAt(width*5/8, height/4)
	if !(sgLuma(shadowLeft)+30 < sgLuma(litRight)) {
		t.Fatalf("shadow did not darken left side: left=%v (luma %.1f) vs right=%v (luma %.1f)", shadowLeft, sgLuma(shadowLeft), litRight, sgLuma(litRight))
	}

	// 3. Vertex wind sway: advancing Time to pi/2 shifts geometry in +X so right edge moves outward.
	_ = mat.SetTime(float32(math.Pi / 2))
	imgSway := renderFrame(false)
	litRightEdgeX := func(img *image.RGBA) int {
		row := height / 2
		rightmost := -1
		for x := range width {
			px := img.RGBAAt(x, row)
			if px.R > 10 || px.G > 10 || px.B > 10 {
				rightmost = x
			}
		}
		return rightmost
	}
	edge0 := litRightEdgeX(imgLit)
	edgeSway := litRightEdgeX(imgSway)
	if edgeSway <= edge0+3 {
		t.Fatalf("vertex wind sway did not shift silhouette rightward: edge(t=0)=%d, edge(t=pi/2)=%d", edge0, edgeSway)
	}
	_ = mat.SetTime(0)

	// 4. InlineFog response: dense red fog at camera distance shifts surface toward red.
	if err := mat.SetFog(render3d.Fog{
		Mode:       render3d.FogLinear,
		Color:      math3d.Vec3{X: 0.9, Y: 0.1, Z: 0.1},
		Start:      0.5,
		End:        3.2,
		MaxOpacity: 1.0,
	}); err != nil {
		t.Fatalf("SetFog: %v", err)
	}
	imgFog := renderFrame(false)
	fogBot := imgFog.RGBAAt(width*5/8, height*3/4)
	if int(fogBot.R) <= int(botPx.R)+40 || int(fogBot.R) <= int(fogBot.B)+40 {
		t.Fatalf("inline fog did not tint surface toward red: before=%v after=%v", botPx, fogBot)
	}
	_ = mat.SetFog(render3d.Fog{})

	// 5. LightRig response: turning off the directional light dims the surface.
	if err := lightBuf.Update(dev, render3d.LightRig{Ambient: render3d.AmbientLight{Color: math3d.Vec3{X: 1, Y: 1, Z: 1}, Intensity: 0.02}}); err != nil {
		t.Fatalf("lightBuf.Update: %v", err)
	}
	imgDark := renderFrame(false)
	darkTop := imgDark.RGBAAt(width*5/8, height/4)
	if !(sgLuma(darkTop)+40 < sgLuma(topPx)) {
		t.Fatalf("turning off directional light did not darken PBR NodeMaterial: lit=%v dark=%v", topPx, darkTop)
	}

	// 6. IBL response: separate NodeMaterial with GPUIBLBuffer brightens a dark scene via SH irradiance.
	iblTex, err := render3d.UploadCubemapHDR(nil, dev, mustSolidHDRCubemap(t, [3]float32{0.8, 0.9, 1.0}), render3d.CubemapUpload{Label: "sg-ibl-cube"})
	if err != nil {
		t.Fatalf("UploadCubemapHDR: %v", err)
	}
	t.Cleanup(func() { _ = iblTex.Close() })
	var sh render3d.IrradianceSH
	sh.Coeff[0] = [3]float32{3.0, 3.0, 3.0} // bright uniform L0 irradiance
	iblBuf, err := render3d.NewGPUIBLBuffer(nil, dev, iblTex, render3d.IBLUniform{
		SH:        sh,
		Intensity: 1.0,
		MaxLOD:    0,
	}, render3d.IBLBufferOptions{Label: "sg-ibl"})
	if err != nil {
		t.Fatalf("NewGPUIBLBuffer: %v", err)
	}
	t.Cleanup(func() { _ = iblBuf.Close() })

	matIBL, err := render3d.NewNodeMaterial(nil, dev, graph, render3d.NodeMaterialOptions{
		Label:        "snow-sway-ibl",
		CameraLayout: camBuf.Layout(),
		LightLayout:  lightBuf.Layout(),
		IBLLayout:    iblBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial IBL: %v", err)
	}
	t.Cleanup(func() { _ = matIBL.Close() })
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-ibl-pass",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	pass.SetBindGroup(uint32(matIBL.LightGroup()), lightBuf.BindGroup())
	pass.SetBindGroup(uint32(matIBL.IBLGroup()), iblBuf.BindGroup())
	matIBL.Draw(pass, quadMesh)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer IBL: %v", err)
	}
	imgIBL := sr.Image()
	iblTop := imgIBL.RGBAAt(width*5/8, height/4)
	if !(sgLuma(iblTop) > sgLuma(darkTop)+30) {
		t.Fatalf("IBL irradiance did not brighten PBR NodeMaterial: dark=%v ibl=%v", darkTop, iblTop)
	}
}

func mustSolidHDRCubemap(t *testing.T, rgb [3]float32) *render3d.HDRCubemap {
	t.Helper()
	cm, err := render3d.NewHDRCubemap(2)
	if err != nil {
		t.Fatalf("NewHDRCubemap: %v", err)
	}
	for face := range gpu.CubeFace(6) {
		for y := range 2 {
			for x := range 2 {
				cm.Set(face, x, y, rgb)
			}
		}
	}
	return cm
}

func TestNodeMaterialTriplanarNoiseUnlitAndRuntimeUpdates(t *testing.T) {
	const size = 48
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	quadMesh, err := render3d.UploadMesh(nil, dev, sgTallQuadMesh(1.0, 1.0), render3d.MeshUpload{Label: "unlit-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quadMesh.Close() })

	// Unlit graph combining TriplanarSample + Noise2D + Noise3D + Select + Compare + runtime tint param.
	g := render3d.NewShaderGraph("triplanar-unlit", render3d.ShaderOutputUnlit)
	g.AddParam(render3d.ShaderParam{Name: "albedoTex", Type: render3d.SocketTexture2D})
	g.AddParam(render3d.ShaderParam{Name: "tint", Type: render3d.SocketColor, Default: render3d.ShaderFloatList{1, 1, 1, 1}})
	g.AddParam(render3d.ShaderParam{Name: "useNoise", Type: render3d.SocketBool, Bool: sgPtrBool(false)})
	g.AddNode(render3d.ShaderNode{ID: "pTex", Kind: render3d.NodeParam, Param: "albedoTex"})
	g.AddNode(render3d.ShaderNode{ID: "pTint", Kind: render3d.NodeParam, Param: "tint"})
	g.AddNode(render3d.ShaderNode{ID: "pUseNoise", Kind: render3d.NodeParam, Param: "useNoise"})
	g.AddNode(render3d.ShaderNode{ID: "tri", Kind: render3d.NodeTriplanarSample, Inputs: map[string]render3d.ShaderFloatList{"scale": {1.5}, "sharpness": {4}}})
	g.AddNode(render3d.ShaderNode{ID: "uvx", Kind: render3d.NodeUVTransform, Inputs: map[string]render3d.ShaderFloatList{"scale": {4, 4}, "rotation": {0.5}}})
	g.AddNode(render3d.ShaderNode{ID: "n2", Kind: render3d.NodeNoise2D, NoiseKind: render3d.NoiseSimplex})
	g.AddNode(render3d.ShaderNode{ID: "wp", Kind: render3d.NodeWorldPosition})
	g.AddNode(render3d.ShaderNode{ID: "n3", Kind: render3d.NodeNoise3D, NoiseKind: render3d.NoiseGradient, Inputs: map[string]render3d.ShaderFloatList{"scale": {2}}})
	g.AddNode(render3d.ShaderNode{ID: "nsum", Kind: render3d.NodeMul})
	g.AddNode(render3d.ShaderNode{ID: "nvec", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})
	g.AddNode(render3d.ShaderNode{ID: "tinted", Kind: render3d.NodeMul})
	g.AddNode(render3d.ShaderNode{ID: "pick", Kind: render3d.NodeSelect})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})

	g.Connect("pTex", "out", "tri", "texture")
	g.Connect("tri", "rgb", "tinted", "a").Connect("pTint", "rgb", "tinted", "b")
	g.Connect("uvx", "out", "n2", "uv")
	g.Connect("wp", "out", "n3", "pos")
	g.Connect("n2", "out", "nsum", "a").Connect("n3", "out", "nsum", "b")
	g.Connect("nsum", "out", "nvec", "x").Connect("nsum", "out", "nvec", "y").Connect("nsum", "out", "nvec", "z")
	g.Connect("pUseNoise", "out", "pick", "cond").Connect("nvec", "out", "pick", "true").Connect("tinted", "out", "pick", "false")
	g.Connect("pick", "out", "out", "color")

	// Track GPU resource lifecycle inside a real core.Scope.
	countNodeMatResources := func() int {
		n := 0
		for _, r := range render3d.Resources() {
			if r.Owner == "node_material" {
				n++
			}
		}
		return n
	}
	beforeRes := countNodeMatResources()

	var (
		scopedMat     *render3d.NodeMaterial
		autoDisposeCX *core.Scope
		autoMat       *render3d.NodeMaterial
	)
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		var createErr error
		scopedMat, createErr = render3d.NewNodeMaterial(cx, dev, g, render3d.NodeMaterialOptions{
			Label:        "triplanar-unlit",
			CameraLayout: camBuf.Layout(),
			DepthFormat:  gpu.FormatDepth24Plus,
		})
		if createErr != nil {
			t.Fatalf("NewNodeMaterial: %v", createErr)
		}
		autoDisposeCX = cx.Child()
		return core.View{}
	})
	var createErr error
	autoMat, createErr = render3d.NewNodeMaterial(autoDisposeCX, dev, g, render3d.NodeMaterialOptions{
		Label:        "triplanar-unlit-autodispose",
		CameraLayout: camBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
	})
	if createErr != nil {
		t.Fatalf("NewNodeMaterial auto-dispose: %v", createErr)
	}

	if got := countNodeMatResources(); got <= beforeRes {
		t.Fatalf("expected Resources() to track node_material allocations, got %d (before %d)", got, beforeRes)
	}

	greenTex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
		Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{0, 255, 0, 255},
	}, render3d.TextureUpload{Label: "sg-green"})
	if err != nil {
		t.Fatalf("UploadTexturePixels: %v", err)
	}
	t.Cleanup(func() { _ = greenTex.Close() })

	draw := func() color.RGBA {
		if err := scopedMat.UpdateUniforms(dev); err != nil {
			t.Fatalf("UpdateUniforms: %v", err)
		}
		enc := dev.BeginEncoder()
		pass := enc.BeginRenderPass(gpu.RenderPassDesc{
			Label:            "sg-unlit-pass",
			ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
			DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
		})
		pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
		scopedMat.Draw(pass, quadMesh)
		pass.End()
		dev.Submit(enc.Finish())
		sr.WaitIdle()
		if err := sr.LastError(); err != nil {
			t.Fatalf("software renderer unlit: %v", err)
		}
		return sr.Image().RGBAAt(size/2, size/2)
	}

	// Default 1x1 white fallback * white tint => white center pixel.
	p0 := draw()
	if p0.R < 220 || p0.G < 220 || p0.B < 220 {
		t.Fatalf("default white pixel = %v, want near white", p0)
	}

	// Swap texture & tint via SetParam without recompiling WGSL.
	wgslBefore := scopedMat.WGSL()
	if err := scopedMat.SetParam("albedoTex", greenTex); err != nil {
		t.Fatalf("SetParam albedoTex: %v", err)
	}
	if err := scopedMat.SetParam("tint", math3d.Vec4{X: 1, Y: 0.9, Z: 1, W: 1}); err != nil {
		t.Fatalf("SetParam tint: %v", err)
	}
	p1 := draw()
	if scopedMat.WGSL() != wgslBefore {
		t.Fatalf("WGSL changed after SetParam")
	}
	if p1.G < 200 || p1.R > 30 || p1.B > 30 {
		t.Fatalf("after SetParam(greenTex), center pixel = %v, want bright green", p1)
	}

	// Flip bool param to procedural noise branch.
	if err := scopedMat.SetParam("useNoise", true); err != nil {
		t.Fatalf("SetParam useNoise: %v", err)
	}
	p2 := draw()
	if p2.G == p1.G && p2.R == p1.R && p2.B == p1.B {
		t.Fatalf("flipping useNoise did not alter pixel: before=%v after=%v", p1, p2)
	}

	// Idempotent Close + scope disposal cleans up every tracked node_material resource.
	if err := scopedMat.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if err := scopedMat.Close(); err != nil {
		t.Fatalf("second Close: %v", err)
	}
	if scopedMat.Valid() {
		t.Fatalf("material still Valid() after Close()")
	}
	if !autoMat.Valid() {
		t.Fatalf("auto-dispose material should still be valid before scope disposal")
	}
	autoDisposeCX.Dispose()
	if autoMat.Valid() {
		t.Fatalf("auto-dispose material still Valid() after owning scope disposal")
	}
	if got := countNodeMatResources(); got != beforeRes {
		t.Fatalf("Resources() leaked node_material entries: got %d, want %d", got, beforeRes)
	}
}

func TestShaderGraphStandaloneCSMAndClusteredCompileCheck(t *testing.T) {
	g := render3d.NewShaderGraph("csm-clustered-check", render3d.ShaderOutputPBR)
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR, Inputs: map[string]render3d.ShaderFloatList{
		"baseColor": {0.8, 0.7, 0.6},
		"roughness": {0.5},
	}})

	variants := []struct {
		name string
		opts render3d.ShaderGraphCompileOptions
	}{
		{"standalone-csm", render3d.ShaderGraphCompileOptions{UseCSM: true}},
		{"clustered-lights", render3d.ShaderGraphCompileOptions{UseLightRig: true, ClusteredLights: true}},
		{"clustered-lights-csm", render3d.ShaderGraphCompileOptions{UseLightRig: true, ClusteredLights: true, UseCSM: true}},
	}
	for _, tc := range variants {
		t.Run(tc.name, func(t *testing.T) {
			compiled, err := g.CompileWithOptions(tc.opts)
			if err != nil {
				t.Fatalf("CompileWithOptions(%s): %v", tc.name, err)
			}
			if tc.opts.UseCSM && strings.Contains(compiled.WGSL, "csm.to_light") {
				t.Fatalf("emitted invalid csm.to_light reference")
			}
			if tc.opts.UseCSM && !tc.opts.UseLightRig && !strings.Contains(compiled.WGSL, "-csm.light_dir.xyz") {
				t.Fatalf("standalone CSM should compute to-light from -csm.light_dir.xyz")
			}
			if err := render3d.CompileCheckShaderGraph(g, tc.opts); err != nil {
				t.Fatalf("CompileCheckShaderGraph(%s): %v", tc.name, err)
			}
		})
	}
}

func TestShaderGraphValidationAndReviewRegressions(t *testing.T) {
	t.Run("unlit rejects PBR-only compile options", func(t *testing.T) {
		g := render3d.NewShaderGraph("unlit-opts", render3d.ShaderOutputUnlit)
		g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit, Inputs: map[string]render3d.ShaderFloatList{"color": {1, 0, 0}}})
		badOpts := []render3d.ShaderGraphCompileOptions{
			{UseLightRig: true},
			{UseLightRig: true, ClusteredLights: true},
			{UseLightRig: true, ClusteredFallback: true},
			{UseShadowMap: true},
			{UseCSM: true},
			{UseIBL: true},
			{UseProbeIBL: true},
		}
		for i, opt := range badOpts {
			if _, err := g.CompileWithOptions(opt); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
				t.Fatalf("case %d: err = %v, want ErrInvalidShaderGraph", i, err)
			}
		}
		// Fog and DrawBuffer remain valid for Unlit.
		if _, err := g.CompileWithOptions(render3d.ShaderGraphCompileOptions{InlineFog: true, UseDrawBuffer: true}); err != nil {
			t.Fatalf("unlit with InlineFog + DrawBuffer failed: %v", err)
		}
	})

	t.Run("inline inputs canonicalization and non-numeric rejection", func(t *testing.T) {
		g := render3d.NewShaderGraph("inline-alias", render3d.ShaderOutputPBR)
		g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR, Inputs: map[string]render3d.ShaderFloatList{
			"baseColor": {0.9, 0.2, 0.1},
		}})
		if err := render3d.CompileCheckShaderGraph(g, render3d.ShaderGraphCompileOptions{}); err != nil {
			t.Fatalf("inline baseColor should compile: %v", err)
		}

		dup := render3d.NewShaderGraph("inline-dup", render3d.ShaderOutputPBR)
		dup.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR, Inputs: map[string]render3d.ShaderFloatList{
			"albedo":    {1, 0, 0},
			"baseColor": {0, 1, 0},
		}})
		if err := dup.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("inline albedo+baseColor collision: err = %v, want ErrInvalidShaderGraph", err)
		}

		// Non-numeric inline sockets must be rejected.
		nonNumericCases := []render3d.ShaderNode{
			{ID: "n", Kind: render3d.NodeSampleTexture2D, Inputs: map[string]render3d.ShaderFloatList{"texture": {0}}},
			{ID: "n", Kind: render3d.NodeSampleTexture2D, Inputs: map[string]render3d.ShaderFloatList{"sampler": {0}}},
			{ID: "n", Kind: render3d.NodeSelect, Inputs: map[string]render3d.ShaderFloatList{"cond": {1}, "true": {1}, "false": {0}}},
			{ID: "n", Kind: render3d.NodeTransformPoint, Inputs: map[string]render3d.ShaderFloatList{"matrix": {1}}},
		}
		for i, node := range nonNumericCases {
			ng := render3d.NewShaderGraph("non-num", render3d.ShaderOutputUnlit)
			ng.AddNode(node)
			ng.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
			if err := ng.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
				t.Fatalf("non-numeric inline case %d: err = %v, want ErrInvalidShaderGraph", i, err)
			}
		}
	})

	t.Run("color-returning math and mix nodes expose rgb/r/g/b/a sockets", func(t *testing.T) {
		g := render3d.NewShaderGraph("color-sockets", render3d.ShaderOutputUnlit)
		g.AddNode(render3d.ShaderNode{ID: "c1", Kind: render3d.NodeConstColor, Value: render3d.ShaderFloatList{0.2, 0.4, 0.6, 0.8}})
		g.AddNode(render3d.ShaderNode{ID: "c2", Kind: render3d.NodeConstColor, Value: render3d.ShaderFloatList{0.8, 0.6, 0.4, 0.5}})
		g.AddNode(render3d.ShaderNode{ID: "mx", Kind: render3d.NodeMix, Inputs: map[string]render3d.ShaderFloatList{"t": {0.5}}})
		g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		g.Connect("c1", "out", "mx", "a").Connect("c2", "out", "mx", "b")
		g.Connect("mx", "rgb", "out", "color").Connect("mx", "a", "out", "opacity")
		if err := render3d.CompileCheckShaderGraph(g, render3d.ShaderGraphCompileOptions{}); err != nil {
			t.Fatalf("color-returning mix with .rgb/.a outputs failed: %v", err)
		}
	})

	t.Run("omitted parameter defaults validated against Min/Max", func(t *testing.T) {
		g1 := render3d.NewShaderGraph("min-float", render3d.ShaderOutputUnlit)
		g1.AddParam(render3d.ShaderParam{Name: "x", Type: render3d.SocketFloat, Min: sgPtrF32(0.5)})
		g1.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		if err := g1.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("omitted float default 0 < Min 0.5: err = %v, want error", err)
		}

		g2 := render3d.NewShaderGraph("max-color", render3d.ShaderOutputUnlit)
		g2.AddParam(render3d.ShaderParam{Name: "c", Type: render3d.SocketColor, Max: sgPtrF32(0.5)})
		g2.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		if err := g2.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("omitted color default 1 > Max 0.5: err = %v, want error", err)
		}

		g3 := render3d.NewShaderGraph("valid-color-bounds", render3d.ShaderOutputUnlit)
		g3.AddParam(render3d.ShaderParam{Name: "c", Type: render3d.SocketColor, Min: sgPtrF32(0), Max: sgPtrF32(1)})
		g3.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		if err := g3.Validate(); err != nil {
			t.Fatalf("omitted color default within [0,1] should pass: %v", err)
		}
	})

	t.Run("NodeFBM validates NoiseKind and handles negative gain safely", func(t *testing.T) {
		badKind := render3d.NewShaderGraph("fbm-bad-kind", render3d.ShaderOutputUnlit)
		badKind.AddNode(render3d.ShaderNode{ID: "f", Kind: render3d.NodeFBM, NoiseKind: "worley"})
		badKind.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		if err := badKind.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("unknown FBM NoiseKind: err = %v, want error", err)
		}

		bad3DSimplex := render3d.NewShaderGraph("fbm-3d-simplex", render3d.ShaderOutputUnlit)
		bad3DSimplex.AddNode(render3d.ShaderNode{ID: "wp", Kind: render3d.NodeWorldPosition})
		bad3DSimplex.AddNode(render3d.ShaderNode{ID: "f", Kind: render3d.NodeFBM, NoiseKind: render3d.NoiseSimplex})
		bad3DSimplex.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		bad3DSimplex.Connect("wp", "out", "f", "pos")
		if err := bad3DSimplex.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("3D simplex FBM should be rejected: err = %v", err)
		}

		good2DSimplex := render3d.NewShaderGraph("fbm-2d-simplex", render3d.ShaderOutputUnlit)
		good2DSimplex.AddNode(render3d.ShaderNode{ID: "uv", Kind: render3d.NodeUV})
		good2DSimplex.AddNode(render3d.ShaderNode{ID: "f", Kind: render3d.NodeFBM, NoiseKind: render3d.NoiseSimplex, Octaves: 3, Inputs: map[string]render3d.ShaderFloatList{"gain": {-0.5}}})
		good2DSimplex.AddNode(render3d.ShaderNode{ID: "c", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})
		good2DSimplex.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		good2DSimplex.Connect("uv", "out", "f", "pos")
		good2DSimplex.Connect("f", "out", "c", "x").Connect("f", "out", "c", "y").Connect("f", "out", "c", "z")
		good2DSimplex.Connect("c", "out", "out", "color")
		if err := render3d.CompileCheckShaderGraph(good2DSimplex, render3d.ShaderGraphCompileOptions{}); err != nil {
			t.Fatalf("2D simplex FBM with negative gain failed CompileCheck: %v", err)
		}
	})

	t.Run("NodeCombine infers vec2 and rejects conflicting or extra inputs", func(t *testing.T) {
		inferred := render3d.NewShaderGraph("combine-vec2", render3d.ShaderOutputUnlit)
		inferred.AddNode(render3d.ShaderNode{ID: "c", Kind: render3d.NodeCombine, Inputs: map[string]render3d.ShaderFloatList{"x": {0.25}, "y": {0.75}}})
		inferred.AddNode(render3d.ShaderNode{ID: "n", Kind: render3d.NodeNoise2D})
		inferred.AddNode(render3d.ShaderNode{ID: "rgb", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})
		inferred.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		inferred.Connect("c", "out", "n", "uv")
		inferred.Connect("n", "out", "rgb", "x").Connect("rgb", "out", "out", "color")
		if err := render3d.CompileCheckShaderGraph(inferred, render3d.ShaderGraphCompileOptions{}); err != nil {
			t.Fatalf("NodeCombine with x+y should infer vec2: %v", err)
		}

		badCombines := []render3d.ShaderNode{
			{ID: "c", Kind: render3d.NodeCombine, Inputs: map[string]render3d.ShaderFloatList{"xy": {1, 2}, "x": {3}}},
			{ID: "c", Kind: render3d.NodeCombine, Inputs: map[string]render3d.ShaderFloatList{"xyz": {1, 2, 3}, "z": {4}}},
			{ID: "c", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec2, Inputs: map[string]render3d.ShaderFloatList{"x": {1}, "y": {2}, "z": {3}}},
			{ID: "c", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3, Inputs: map[string]render3d.ShaderFloatList{"x": {1}, "w": {1}}},
		}
		for i, node := range badCombines {
			bg := render3d.NewShaderGraph("bad-combine", render3d.ShaderOutputUnlit)
			bg.AddNode(node)
			bg.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
			if err := bg.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
				t.Fatalf("bad NodeCombine case %d: err = %v, want ErrInvalidShaderGraph", i, err)
			}
		}
	})

	t.Run("static resource and graph size limits", func(t *testing.T) {
		gNodes := render3d.NewShaderGraph("too-many-nodes", render3d.ShaderOutputUnlit)
		gNodes.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		for i := range render3d.MaxShaderGraphNodes {
			gNodes.AddNode(render3d.ShaderNode{ID: fmt.Sprintf("n%d", i), Kind: render3d.NodeConstFloat, Value: render3d.ShaderFloatList{1}})
		}
		if err := gNodes.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("node count > MaxShaderGraphNodes: err = %v, want error", err)
		}

		gTex := render3d.NewShaderGraph("too-many-tex", render3d.ShaderOutputUnlit)
		for i := range render3d.MaxShaderGraphTextures + 1 {
			gTex.AddParam(render3d.ShaderParam{Name: fmt.Sprintf("t%d", i), Type: render3d.SocketTexture2D})
		}
		gTex.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		if err := gTex.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("texture count > MaxShaderGraphTextures: err = %v, want error", err)
		}

		// 16 explicit samplers + 1 texture sampled without explicit sampler => 17 total samplers > 16.
		gSamp := render3d.NewShaderGraph("too-many-samp", render3d.ShaderOutputUnlit)
		gSamp.AddParam(render3d.ShaderParam{Name: "tex0", Type: render3d.SocketTexture2D})
		for i := range render3d.MaxShaderGraphSamplers {
			gSamp.AddParam(render3d.ShaderParam{Name: fmt.Sprintf("s%d", i), Type: render3d.SocketSampler})
		}
		gSamp.AddNode(render3d.ShaderNode{ID: "pt", Kind: render3d.NodeParam, Param: "tex0"})
		gSamp.AddNode(render3d.ShaderNode{ID: "st", Kind: render3d.NodeSampleTexture2D})
		gSamp.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
		gSamp.Connect("pt", "out", "st", "texture").Connect("st", "rgb", "out", "color")
		if err := gSamp.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("implicit default sampler pushing count over MaxShaderGraphSamplers: err = %v, want error", err)
		}
	})

	t.Run("WGSL identifier restrictions", func(t *testing.T) {
		for _, badName := range []string{"_", "__internal", "continuing", "diagnostic", "enable", "requires", "const_assert"} {
			g := render3d.NewShaderGraph("bad-ident", render3d.ShaderOutputUnlit)
			g.AddParam(render3d.ShaderParam{Name: badName, Type: render3d.SocketFloat})
			g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
			if err := g.Validate(); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
				t.Fatalf("param name %q should be rejected, got err = %v", badName, err)
			}
		}
	})

	t.Run("EncodeShaderGraph normalizes negative zero on pointer float fields", func(t *testing.T) {
		negZero := float32(math.Copysign(0, -1))
		g := render3d.NewShaderGraph("negzero", render3d.ShaderOutputPBR)
		g.AlphaMode = "mask"
		g.AlphaCutoff = &negZero
		g.AddParam(render3d.ShaderParam{
			Name:    "val",
			Type:    render3d.SocketFloat,
			Default: render3d.ShaderFloatList{negZero},
			Min:     &negZero,
			Max:     &negZero,
		})
		g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputPBR})
		data, err := render3d.EncodeShaderGraph(g)
		if err != nil {
			t.Fatalf("EncodeShaderGraph: %v", err)
		}
		if strings.Contains(string(data), "-0") {
			t.Fatalf("encoded YAML still contains -0:\n%s", string(data))
		}
	})
}

func TestNodeMaterialSetColorLinearRangeAndFloatListSetParam(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	quadMesh, err := render3d.UploadMesh(nil, dev, sgTallQuadMesh(1.0, 1.0), render3d.MeshUpload{Label: "color-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quadMesh.Close() })

	g := render3d.NewShaderGraph("color-linear-test", render3d.ShaderOutputUnlit)
	g.AddParam(render3d.ShaderParam{Name: "tint", Type: render3d.SocketColor, Default: render3d.ShaderFloatList{0.5, 0.5, 0.5, 0.5}, Min: sgPtrF32(0.1), Max: sgPtrF32(0.9)})
	g.AddParam(render3d.ShaderParam{Name: "f1", Type: render3d.SocketFloat})
	g.AddParam(render3d.ShaderParam{Name: "v2", Type: render3d.SocketVec2})
	g.AddParam(render3d.ShaderParam{Name: "v3", Type: render3d.SocketVec3})
	g.AddParam(render3d.ShaderParam{Name: "v4", Type: render3d.SocketVec4})
	g.AddParam(render3d.ShaderParam{Name: "m4", Type: render3d.SocketMat4})
	g.AddNode(render3d.ShaderNode{ID: "pTint", Kind: render3d.NodeParam, Param: "tint"})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
	g.Connect("pTint", "rgb", "out", "color")

	mat, err := render3d.NewNodeMaterial(nil, dev, g, render3d.NodeMaterialOptions{
		CameraLayout: camBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	// SetColor enforces Min/Max bounds on linear RGBA values.
	if err := mat.SetColor("tint", core.RGBA(0x808080, 1.0)); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
		t.Fatalf("alpha=1.0 > Max=0.9 should fail SetColor, got err = %v", err)
	}
	if err := mat.SetColor("tint", core.RGBA(0x0a0a0a, 0.8)); !errors.Is(err, render3d.ErrInvalidShaderGraph) {
		t.Fatalf("sRGB 10 -> linear ~0.003 < Min=0.1 should fail SetColor, got err = %v", err)
	}
	// sRGB 128 (~0.502) decodes to linear ~0.2158 (within [0.1, 0.9]); alpha 0.8 (within [0.1, 0.9]).
	if err := mat.SetColor("tint", core.RGBA(0x808080, 0.8)); err != nil {
		t.Fatalf("SetColor mid-gray: %v", err)
	}

	// SetParam accepts ShaderFloatList across float/vec/color/mat4.
	if err := mat.SetParam("f1", render3d.ShaderFloatList{0.25}); err != nil {
		t.Fatalf("SetParam float ShaderFloatList: %v", err)
	}
	if err := mat.SetParam("v2", render3d.ShaderFloatList{1, 2}); err != nil {
		t.Fatalf("SetParam vec2 ShaderFloatList: %v", err)
	}
	if err := mat.SetParam("v3", render3d.ShaderFloatList{1, 2, 3}); err != nil {
		t.Fatalf("SetParam vec3 ShaderFloatList: %v", err)
	}
	if err := mat.SetParam("v4", render3d.ShaderFloatList{1, 2, 3, 4}); err != nil {
		t.Fatalf("SetParam vec4 ShaderFloatList: %v", err)
	}
	id := math3d.Mat4Identity()
	if err := mat.SetParam("m4", render3d.ShaderFloatList(id[:])); err != nil {
		t.Fatalf("SetParam mat4 ShaderFloatList: %v", err)
	}

	if err := mat.UpdateUniforms(dev); err != nil {
		t.Fatalf("UpdateUniforms: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-color-linear",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat.Draw(pass, quadMesh)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	px := sr.Image().RGBAAt(size/2, size/2)
	// Linear 0.2158 * 255 ≈ 55 (if sRGB were NOT decoded it would be ~128).
	if px.R < 40 || px.R > 75 || px.G < 40 || px.G > 75 || px.B < 40 || px.B > 75 {
		t.Fatalf("center pixel = %v, want decoded linear gray (~55), not raw sRGB (~128)", px)
	}
}

func TestNodeMaterialSameEncoderMultiDrawUniformIsolation(t *testing.T) {
	const width, height = 64, 32
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, 2.0, float32(width)/float32(height), 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	quadMesh, err := render3d.UploadMesh(nil, dev, sgTallQuadMesh(0.45, 0.8), render3d.MeshUpload{Label: "multi-draw-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quadMesh.Close() })

	g := render3d.NewShaderGraph("multi-draw-unlit", render3d.ShaderOutputUnlit)
	g.AddParam(render3d.ShaderParam{Name: "tint", Type: render3d.SocketVec3, Default: render3d.ShaderFloatList{1, 1, 1}})
	g.AddNode(render3d.ShaderNode{ID: "pTint", Kind: render3d.NodeParam, Param: "tint"})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
	g.Connect("pTint", "out", "out", "color")

	countRes := func() int {
		n := 0
		for _, r := range render3d.Resources() {
			if r.Owner == "node_material" {
				n++
			}
		}
		return n
	}
	before := countRes()

	mat, err := render3d.NewNodeMaterial(nil, dev, g, render3d.NodeMaterialOptions{
		CameraLayout: camBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}

	// Record two distinct draws (left=red, right=blue) in ONE encoder without submitting between them.
	mat.BeginFrame()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-multi-draw",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())

	_ = mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: -1.0}))
	_ = mat.SetParam("tint", math3d.Vec3{X: 1, Y: 0, Z: 0})
	if err := mat.UpdateUniforms(dev); err != nil {
		t.Fatalf("UpdateUniforms draw 1: %v", err)
	}
	mat.Draw(pass, quadMesh)

	_ = mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: 1.0}))
	_ = mat.SetParam("tint", math3d.Vec3{X: 0, Y: 0, Z: 1})
	if err := mat.UpdateUniforms(dev); err != nil {
		t.Fatalf("UpdateUniforms draw 2: %v", err)
	}
	mat.Draw(pass, quadMesh)

	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer multi-draw: %v", err)
	}

	left := sr.Image().RGBAAt(width/4, height/2)
	right := sr.Image().RGBAAt(3*width/4, height/2)
	if left.R < 220 || left.B > 20 {
		t.Fatalf("left quad clobbered: got %v, want bright red", left)
	}
	if right.B < 220 || right.R > 20 {
		t.Fatalf("right quad wrong: got %v, want bright blue", right)
	}

	// Trigger dynamic uniform ring growth (>8 updates in one unsubmitted encoder) and verify no mid-encoder error or leak.
	mat.BeginFrame()
	enc2 := dev.BeginEncoder()
	pass2 := enc2.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-ring-grow",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass2.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	for i := range 10 {
		x := -1.8 + float32(i)*0.4
		_ = mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: x}))
		_ = mat.SetParam("tint", math3d.Vec3{X: float32(i+1) / 10.0, Y: 0.5, Z: 1.0 - float32(i)/10.0})
		if err := mat.UpdateUniforms(dev); err != nil {
			t.Fatalf("UpdateUniforms grow %d: %v", i, err)
		}
		mat.Draw(pass2, quadMesh)
	}
	pass2.End()
	dev.Submit(enc2.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer ring growth: %v", err)
	}

	mat.BeginFrame()
	if err := mat.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
	if got := countRes(); got != before {
		t.Fatalf("Resources() leaked after ring growth + Close: got %d, want %d", got, before)
	}
}

func TestNodeMaterialPacksFloatAfterVec3(t *testing.T) {
	const width, height = 32, 32
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, 2.0, 1, 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	quadMesh, err := render3d.UploadMesh(nil, dev, sgTallQuadMesh(0.9, 0.9), render3d.MeshUpload{Label: "vec3-float-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quadMesh.Close() })

	g := render3d.NewShaderGraph("vec3-then-float", render3d.ShaderOutputUnlit)
	g.AddParam(render3d.ShaderParam{Name: "tint", Type: render3d.SocketVec3, Default: render3d.ShaderFloatList{1, 0, 0}})
	g.AddParam(render3d.ShaderParam{Name: "gain", Type: render3d.SocketFloat, Default: render3d.ShaderFloatList{1}})
	g.AddNode(render3d.ShaderNode{ID: "pTint", Kind: render3d.NodeParam, Param: "tint"})
	g.AddNode(render3d.ShaderNode{ID: "pGain", Kind: render3d.NodeParam, Param: "gain"})
	g.AddNode(render3d.ShaderNode{ID: "mul", Kind: render3d.NodeMul})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
	g.Connect("pTint", "out", "mul", "a").Connect("pGain", "out", "mul", "b").Connect("mul", "out", "out", "color")

	compiled, err := g.Compile()
	if err != nil {
		t.Fatalf("Compile: %v", err)
	}
	tint, gain := compiled.ParamByName["tint"], compiled.ParamByName["gain"]
	if gain.Offset != tint.Offset+12 {
		t.Fatalf("gain offset = %d, want tint offset %d + 12 (WGSL packs a scalar into a vec3's last 4 bytes)", gain.Offset, tint.Offset)
	}

	mat, err := render3d.NewNodeMaterial(nil, dev, g, render3d.NodeMaterialOptions{
		CameraLayout: camBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	// Setting the vec3 after the float must leave the float in the vec3's last 4 bytes intact.
	if err := mat.SetFloat("gain", 1); err != nil {
		t.Fatalf("SetFloat: %v", err)
	}
	if err := mat.SetVec3("tint", math3d.Vec3{Z: 1}); err != nil {
		t.Fatalf("SetVec3: %v", err)
	}
	if err := mat.UpdateUniforms(dev); err != nil {
		t.Fatalf("UpdateUniforms: %v", err)
	}
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-vec3-float",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat.Draw(pass, quadMesh)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer: %v", err)
	}
	if px := sr.Image().RGBAAt(width/2, height/2); px.B < 220 || px.R > 20 || px.G > 20 {
		t.Fatalf("center = %v, want bright blue (tint (0,0,1) times gain 1)", px)
	}
}

func TestNodeMaterialBindGroupCacheChurnNoMidEncoderClose(t *testing.T) {
	const width, height = 80, 16
	sr := gpu.NewSoftwareRenderer(width, height, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewOrthographicCamera(math3d.Vec3{X: 0, Y: 0, Z: 5}, 2.0, float32(width)/float32(height), 0.1, 10)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	quadMesh, err := render3d.UploadMesh(nil, dev, sgTallQuadMesh(0.45, 0.9), render3d.MeshUpload{Label: "churn-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quadMesh.Close() })

	g := render3d.NewShaderGraph("bg-churn", render3d.ShaderOutputUnlit)
	g.AddParam(render3d.ShaderParam{Name: "tex", Type: render3d.SocketTexture2D})
	g.AddNode(render3d.ShaderNode{ID: "pt", Kind: render3d.NodeParam, Param: "tex"})
	g.AddNode(render3d.ShaderNode{ID: "st", Kind: render3d.NodeSampleTexture2D})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})
	g.Connect("pt", "out", "st", "texture").Connect("st", "rgb", "out", "color")

	mat, err := render3d.NewNodeMaterial(nil, dev, g, render3d.NodeMaterialOptions{
		CameraLayout: camBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	// Create 10 distinct textures (> 8-entry LRU cache) so bind groups evict mid-encoder.
	const count = 10
	textures := make([]*render3d.GPUTexture, count)
	for i := range count {
		r := uint8(25 + i*25)
		b := uint8(255 - i*25)
		tex, err := render3d.UploadTexturePixels(nil, dev, render3d.PixelBuffer{
			Width: 1, Height: 1, Format: gpu.FormatRGBA8Unorm, Pixels: []byte{r, 40, b, 255},
		}, render3d.TextureUpload{Label: fmt.Sprintf("churn-tex-%d", i)})
		if err != nil {
			t.Fatalf("UploadTexturePixels %d: %v", i, err)
		}
		t.Cleanup(func() { _ = tex.Close() })
		textures[i] = tex
	}

	mat.BeginFrame()
	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-bg-churn",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	for i := range count {
		x := -4.5 + float32(i)
		_ = mat.SetModelMatrix(math3d.Translate(math3d.Vec3{X: x}))
		if err := mat.SetTexture("tex", textures[i]); err != nil {
			t.Fatalf("SetTexture %d: %v", i, err)
		}
		if err := mat.UpdateUniforms(dev); err != nil {
			t.Fatalf("UpdateUniforms %d: %v", i, err)
		}
		mat.Draw(pass, quadMesh)
	}
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("bind-group churn in single encoder failed: %v", err)
	}

	// Verify the FIRST quad (whose bind group was evicted mid-encoder) still rendered its color!
	firstPx := sr.Image().RGBAAt(4, height/2)
	lastPx := sr.Image().RGBAAt(width-4, height/2)
	if firstPx.B < 200 || firstPx.R > 60 {
		t.Fatalf("first evicted quad wrong pixel = %v, want bluish (25, 40, 255)", firstPx)
	}
	if lastPx.R < 200 || lastPx.B > 60 {
		t.Fatalf("last quad wrong pixel = %v, want reddish (250, 40, 30)", lastPx)
	}

	// Closing a bound external texture makes Valid() false; resetting to nil restores Valid().
	if !mat.Valid() {
		t.Fatalf("expected Valid() before closing external texture")
	}
	if err := textures[count-1].Close(); err != nil {
		t.Fatalf("close external texture: %v", err)
	}
	if mat.Valid() {
		t.Fatalf("expected Valid() == false after closing currently bound external texture")
	}
	if err := mat.SetTexture("tex", nil); err != nil {
		t.Fatalf("reset texture to fallback: %v", err)
	}
	if err := mat.UpdateUniforms(dev); err != nil {
		t.Fatalf("UpdateUniforms after fallback reset: %v", err)
	}
	if !mat.Valid() {
		t.Fatalf("expected Valid() == true after resetting texture to fallback")
	}
	mat.BeginFrame()
}

func TestNodeMaterialDegenerateMathSafetyOnSoftwareGPU(t *testing.T) {
	const size = 32
	sr := gpu.NewSoftwareRenderer(size, size, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	camBuf, err := render3d.NewCameraBuffer(nil, dev)
	if err != nil {
		t.Fatalf("NewCameraBuffer: %v", err)
	}
	t.Cleanup(func() { _ = camBuf.Close() })
	cam := scene3d.NewPerspectiveCamera(math3d.Vec3{X: 0, Y: 0, Z: 2.5}, math3d.DegToRad(50), 1, 0.1, 100)
	cam.LookAt(math3d.Vec3Zero(), math3d.Vec3Up())
	camBuf.WriteCamera(cam)

	quadMesh, err := render3d.UploadMesh(nil, dev, sgTallQuadMesh(1.0, 1.0), render3d.MeshUpload{Label: "safe-math-quad"})
	if err != nil {
		t.Fatalf("UploadMesh: %v", err)
	}
	t.Cleanup(func() { _ = quadMesh.Close() })

	// Exercise all guarded degenerate operations in one graph:
	// pow(0, 2), pow(-1, 2.5), smoothstep(0.5, 0.5, 0.5), smoothstep(0.8, 0.2, 0.5),
	// remap(0.5, 0.5, 0.5 -> 0, 1), div(1, 0), mod(1, 0), axis-aligned TriplanarSample, head-on Fresnel.
	g := render3d.NewShaderGraph("safe-math", render3d.ShaderOutputUnlit)
	g.AddParam(render3d.ShaderParam{Name: "tex", Type: render3d.SocketTexture2D})
	g.AddNode(render3d.ShaderNode{ID: "pt", Kind: render3d.NodeParam, Param: "tex"})
	g.AddNode(render3d.ShaderNode{ID: "tri", Kind: render3d.NodeTriplanarSample, Inputs: map[string]render3d.ShaderFloatList{"scale": {1}, "sharpness": {4}}})
	g.AddNode(render3d.ShaderNode{ID: "fr", Kind: render3d.NodeFresnel, Inputs: map[string]render3d.ShaderFloatList{"power": {5}}})
	g.AddNode(render3d.ShaderNode{ID: "p0", Kind: render3d.NodePow, Inputs: map[string]render3d.ShaderFloatList{"a": {0}, "b": {2}}})
	g.AddNode(render3d.ShaderNode{ID: "pneg", Kind: render3d.NodePow, Inputs: map[string]render3d.ShaderFloatList{"a": {-1}, "b": {2.5}}})
	g.AddNode(render3d.ShaderNode{ID: "ssEq", Kind: render3d.NodeSmoothstep, Inputs: map[string]render3d.ShaderFloatList{"edge0": {0.5}, "edge1": {0.5}, "x": {0.5}}})
	g.AddNode(render3d.ShaderNode{ID: "ssRev", Kind: render3d.NodeSmoothstep, Inputs: map[string]render3d.ShaderFloatList{"edge0": {0.8}, "edge1": {0.2}, "x": {0.5}}})
	g.AddNode(render3d.ShaderNode{ID: "rm", Kind: render3d.NodeRemap, Inputs: map[string]render3d.ShaderFloatList{"in": {0.5}, "inMin": {0.5}, "inMax": {0.5}, "outMin": {0}, "outMax": {1}}})
	g.AddNode(render3d.ShaderNode{ID: "dv", Kind: render3d.NodeDiv, Inputs: map[string]render3d.ShaderFloatList{"a": {1}, "b": {0}}})
	g.AddNode(render3d.ShaderNode{ID: "md", Kind: render3d.NodeMod, Inputs: map[string]render3d.ShaderFloatList{"a": {1}, "b": {0}}})
	g.AddNode(render3d.ShaderNode{ID: "s1", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "s2", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "s3", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "s4", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "s5", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "s6", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "s7", Kind: render3d.NodeAdd})
	g.AddNode(render3d.ShaderNode{ID: "zeroScale", Kind: render3d.NodeMul, Inputs: map[string]render3d.ShaderFloatList{"b": {0}}})
	g.AddNode(render3d.ShaderNode{ID: "addGreen", Kind: render3d.NodeAdd, Inputs: map[string]render3d.ShaderFloatList{"b": {0.5}}})
	g.AddNode(render3d.ShaderNode{ID: "rgb", Kind: render3d.NodeCombine, OutputType: render3d.SocketVec3})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})

	g.Connect("pt", "out", "tri", "texture")
	g.Connect("p0", "out", "s1", "a").Connect("pneg", "out", "s1", "b")
	g.Connect("s1", "out", "s2", "a").Connect("ssEq", "out", "s2", "b")
	g.Connect("s2", "out", "s3", "a").Connect("ssRev", "out", "s3", "b")
	g.Connect("s3", "out", "s4", "a").Connect("rm", "out", "s4", "b")
	g.Connect("s4", "out", "s5", "a").Connect("dv", "out", "s5", "b")
	g.Connect("s5", "out", "s6", "a").Connect("md", "out", "s6", "b")
	g.Connect("s6", "out", "s7", "a").Connect("fr", "out", "s7", "b")
	// Multiplying a NaN by 0 still produces NaN, so adding 0.5 would stay NaN if any op produced NaN.
	g.Connect("s7", "out", "zeroScale", "a")
	g.Connect("zeroScale", "out", "addGreen", "a")
	g.Connect("tri", "r", "rgb", "x").Connect("addGreen", "out", "rgb", "y").Connect("tri", "b", "rgb", "z")
	g.Connect("rgb", "out", "out", "color")

	mat, err := render3d.NewNodeMaterial(nil, dev, g, render3d.NodeMaterialOptions{
		CameraLayout: camBuf.Layout(),
		DepthFormat:  gpu.FormatDepth24Plus,
		LinearOutput: true,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial safe-math: %v", err)
	}
	t.Cleanup(func() { _ = mat.Close() })

	enc := dev.BeginEncoder()
	pass := enc.BeginRenderPass(gpu.RenderPassDesc{
		Label:            "sg-safe-math",
		ColorAttachments: []gpu.ColorAttachment{{LoadOp: gpu.LoadClear, StoreOp: gpu.StoreStore, ClearColor: core.RGB(0x000000)}},
		DepthStencil:     &gpu.DepthStencilAttachment{DepthLoadOp: gpu.LoadClear, DepthStoreOp: gpu.StoreDiscard, ClearDepth: 1},
	})
	pass.SetBindGroup(render3d.CameraGroup, camBuf.BindGroup())
	mat.Draw(pass, quadMesh)
	pass.End()
	dev.Submit(enc.Finish())
	sr.WaitIdle()
	if err := sr.LastError(); err != nil {
		t.Fatalf("software renderer safe-math: %v", err)
	}
	px := sr.Image().RGBAAt(size/2, size/2)
	// Fallback texture is white (r=1, b=1) and addGreen is 0.5 -> ~(255, 128, 255).
	if px.R < 220 || px.G < 100 || px.G > 160 || px.B < 220 {
		t.Fatalf("safe-math pixel = %v, want finite ~(255, 128, 255)", px)
	}
}

func TestNodeMaterialSettersRejectDisposedScope(t *testing.T) {
	sr := gpu.NewSoftwareRenderer(16, 16, gpu.FormatDepth24Plus)
	t.Cleanup(sr.Close)
	dev := sr.Device()

	g := render3d.NewShaderGraph("scope-setters", render3d.ShaderOutputUnlit)
	g.AddParam(render3d.ShaderParam{Name: "f", Type: render3d.SocketFloat})
	g.AddParam(render3d.ShaderParam{Name: "v2", Type: render3d.SocketVec2})
	g.AddParam(render3d.ShaderParam{Name: "v3", Type: render3d.SocketVec3})
	g.AddParam(render3d.ShaderParam{Name: "v4", Type: render3d.SocketVec4})
	g.AddParam(render3d.ShaderParam{Name: "c", Type: render3d.SocketColor})
	g.AddParam(render3d.ShaderParam{Name: "b", Type: render3d.SocketBool})
	g.AddParam(render3d.ShaderParam{Name: "m", Type: render3d.SocketMat4})
	g.AddParam(render3d.ShaderParam{Name: "t", Type: render3d.SocketTexture2D})
	g.AddParam(render3d.ShaderParam{Name: "s", Type: render3d.SocketSampler})
	g.AddNode(render3d.ShaderNode{ID: "out", Kind: render3d.NodeOutputUnlit})

	var childCX *core.Scope
	_ = nsgotest.Start(t, func(cx *core.Scope) core.Node {
		childCX = cx.Child()
		return core.View{}
	})
	mat, err := render3d.NewNodeMaterial(childCX, dev, g, render3d.NodeMaterialOptions{
		DepthFormat: gpu.FormatDepth24Plus,
		InlineFog:   true,
	})
	if err != nil {
		t.Fatalf("NewNodeMaterial: %v", err)
	}
	childCX.Dispose()

	checks := []struct {
		name string
		err  error
	}{
		{"SetTime", mat.SetTime(1)},
		{"SetModelMatrix", mat.SetModelMatrix(math3d.Mat4Identity())},
		{"SetFog", mat.SetFog(render3d.Fog{})},
		{"SetParam", mat.SetParam("f", float32(1))},
		{"SetFloat", mat.SetFloat("f", 1)},
		{"SetVec2", mat.SetVec2("v2", math3d.Vec2{})},
		{"SetVec3", mat.SetVec3("v3", math3d.Vec3{})},
		{"SetVec4", mat.SetVec4("v4", math3d.Vec4{})},
		{"SetColor", mat.SetColor("c", core.RGB(0xffffff))},
		{"SetBool", mat.SetBool("b", true)},
		{"SetMat4", mat.SetMat4("m", math3d.Mat4Identity())},
		{"SetTexture", mat.SetTexture("t", nil)},
		{"SetSampler", mat.SetSampler("s", nil)},
		{"UpdateUniforms", mat.UpdateUniforms(dev)},
	}
	for _, tc := range checks {
		if !errors.Is(tc.err, render3d.ErrInvalidShaderGraph) {
			t.Fatalf("%s on disposed scope: err = %v, want ErrInvalidShaderGraph", tc.name, tc.err)
		}
	}
}
