package render3d

import (
	"fmt"
	"image"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ShaderGraphEvalContext supplies per-hit geometry, camera, and object inputs for CPU evaluation of a [ShaderGraph].
type ShaderGraphEvalContext struct {
	Time         float32
	WorldPos     math3d.Vec3
	ObjectPos    math3d.Vec3
	ObjectBounds math3d.AABB
	ObjectRandom float32
	WorldNormal  math3d.Vec3
	UV           math3d.Vec2
	// VertexColor is the linear RGBA vertex color for [NodeVertexColor]; when HasVertexColor is false it defaults to (1, 1, 1, 1).
	VertexColor    math3d.Vec4
	HasVertexColor bool
	CameraPos      math3d.Vec3
	// ViewDir is the normalized direction from the hit point toward the camera/ray origin. When zero, it is derived from CameraPos - WorldPos.
	ViewDir math3d.Vec3
	// ViewMatrix optionally supplies the world-to-view matrix for [NodeViewPosition] and [NodeViewNormal]; when HasViewMatrix is false, identity is used.
	ViewMatrix    math3d.Mat4
	HasViewMatrix bool
	FrontFacing   bool
	// VertexAttr optionally resolves named per-vertex attributes for [NodeVertexAttribute].
	VertexAttr func(name string) math3d.Vec4
}

// ShaderGraphEvalResult holds the evaluated surface outputs of a [ShaderGraph] at one shading point.
type ShaderGraphEvalResult struct {
	OutputMode         ShaderOutputMode
	Albedo             math3d.Vec3 // linear RGB (or unlit color)
	Metallic           float32
	Roughness          float32
	Normal             math3d.Vec3 // normalized world-space shading normal
	NormalConnected    bool        // true when the graph connected the normal socket
	Emissive           math3d.Vec3 // linear RGB
	Opacity            float32     // clamped [0, 1]
	Clearcoat          float32
	ClearcoatRoughness float32
	AO                 float32
}

// ShaderGraphEvalTexture binds an image and sampler options for CPU evaluation of [NodeSampleTexture2D] and [NodeTriplanarSample].
type ShaderGraphEvalTexture struct {
	Image   image.Image
	SRGB    bool
	Sampler *SamplerOptions
}

type sgVal struct {
	v [4]float32
	b bool
	m math3d.Mat4
}

type sgCPUTex struct {
	w, h    int
	rgba    []float32 // linear RGBA, 4 floats per texel
	sampler SamplerOptions
}

func newSGCPUTex(t *ShaderGraphEvalTexture) *sgCPUTex {
	if t == nil || t.Image == nil {
		return nil
	}
	b := t.Image.Bounds()
	w, h := b.Dx(), b.Dy()
	if w <= 0 || h <= 0 {
		return nil
	}
	samp := SamplerLinearRepeat()
	if t.Sampler != nil {
		samp = *t.Sampler
	}
	rgba := make([]float32, w*h*4)
	for y := range h {
		for x := range w {
			r16, g16, b16, a16 := t.Image.At(b.Min.X+x, b.Min.Y+y).RGBA()
			var r, g, bl, a float32
			a = float32(a16) / 65535.0
			if a16 > 0 {
				// image.Image.RGBA() returns alpha-premultiplied 16-bit values; unpremultiply to straight RGBA.
				invA := 1.0 / a
				r = (float32(r16) / 65535.0) * invA
				g = (float32(g16) / 65535.0) * invA
				bl = (float32(b16) / 65535.0) * invA
			}
			if t.SRGB {
				r = SRGBToLinearChannel(clamp01(r))
				g = SRGBToLinearChannel(clamp01(g))
				bl = SRGBToLinearChannel(clamp01(bl))
			}
			off := (y*w + x) * 4
			rgba[off+0] = r
			rgba[off+1] = g
			rgba[off+2] = bl
			rgba[off+3] = a
		}
	}
	return &sgCPUTex{w: w, h: h, rgba: rgba, sampler: samp}
}

func (t *sgCPUTex) sample(u, v float32, override *SamplerOptions) [4]float32 {
	if t == nil || t.w <= 0 || t.h <= 0 {
		return [4]float32{1, 1, 1, 1}
	}
	samp := t.sampler
	if override != nil {
		samp = *override
	}
	u = sgWrapCoord(u, samp.AddressU)
	v = sgWrapCoord(v, samp.AddressV)
	if samp.MagFilter == gpu.FilterNearest {
		ix := int(math.Floor(float64(u) * float64(t.w)))
		iy := int(math.Floor(float64(v) * float64(t.h)))
		ix = max(0, min(t.w-1, ix))
		iy = max(0, min(t.h-1, iy))
		off := (iy*t.w + ix) * 4
		return [4]float32{t.rgba[off], t.rgba[off+1], t.rgba[off+2], t.rgba[off+3]}
	}
	// Bilinear sampling.
	fx := u*float32(t.w) - 0.5
	fy := v*float32(t.h) - 0.5
	x0 := int(math.Floor(float64(fx)))
	y0 := int(math.Floor(float64(fy)))
	tx := fx - float32(x0)
	ty := fy - float32(y0)
	x1 := sgWrapIndex(x0+1, t.w, samp.AddressU)
	y1 := sgWrapIndex(y0+1, t.h, samp.AddressV)
	x0 = sgWrapIndex(x0, t.w, samp.AddressU)
	y0 = sgWrapIndex(y0, t.h, samp.AddressV)

	c00 := t.texel(x0, y0)
	c10 := t.texel(x1, y0)
	c01 := t.texel(x0, y1)
	c11 := t.texel(x1, y1)
	var out [4]float32
	for i := range 4 {
		top := c00[i] + (c10[i]-c00[i])*tx
		bot := c01[i] + (c11[i]-c01[i])*tx
		out[i] = top + (bot-top)*ty
	}
	return out
}

func (t *sgCPUTex) texel(x, y int) [4]float32 {
	off := (y*t.w + x) * 4
	return [4]float32{t.rgba[off], t.rgba[off+1], t.rgba[off+2], t.rgba[off+3]}
}

func sgWrapCoord(c float32, mode gpu.AddressMode) float32 {
	switch mode {
	case gpu.AddressClampToEdge:
		return clamp01(c)
	case gpu.AddressMirrorRepeat:
		f := float32(math.Floor(float64(c)))
		frac := c - f
		if int(f)&1 != 0 {
			return 1 - frac
		}
		return frac
	default: // Repeat
		return c - float32(math.Floor(float64(c)))
	}
}

func sgWrapIndex(i, size int, mode gpu.AddressMode) int {
	switch mode {
	case gpu.AddressClampToEdge:
		if i < 0 {
			return 0
		}
		if i >= size {
			return size - 1
		}
		return i
	case gpu.AddressMirrorRepeat:
		if size <= 1 {
			return 0
		}
		period := size * 2
		m := i % period
		if m < 0 {
			m += period
		}
		if m >= size {
			return period - 1 - m
		}
		return m
	default:
		m := i % size
		if m < 0 {
			m += size
		}
		return m
	}
}

type sgInputRef struct {
	connected bool
	nodeIdx   int // >= 0 for edge, -1 for inline constant
	fromSock  string
	srcType   ShaderSocketType
	inline    [4]float32
}

type sgEvalNode struct {
	node      ShaderNode
	prim      ShaderSocketType
	paramIdx  int
	swizzle   []int
	texParam  string
	sampParam string
	inputs    map[string]sgInputRef
}

// ShaderGraphEvaluator evaluates a validated [ShaderGraph] on the CPU with matching math, noise, Fresnel, UV transform, and texture sampling semantics to the WGSL compiler.
//
// After parameter configuration via Set* methods, [ShaderGraphEvaluator.Evaluate] is read-only and safe to call concurrently from multiple goroutines.
type ShaderGraphEvaluator struct {
	name            string
	outputMode      ShaderOutputMode
	alphaMode       AlphaMode
	alphaCutoff     float32
	doubleSided     bool
	usesObjectPos   bool
	usesGeneratedUV bool
	vertexAttrs     []string

	params      []ShaderParam
	paramByName map[string]int
	paramVals   []sgVal
	textures    map[string]*sgCPUTex
	samplers    map[string]*SamplerOptions

	nodes   []sgEvalNode
	outNode sgEvalNode
}

// NewShaderGraphEvaluator validates g and builds a reusable CPU evaluator initialized to the graph's parameter defaults.
func NewShaderGraphEvaluator(g *ShaderGraph) (*ShaderGraphEvaluator, error) {
	ag, err := analyzeShaderGraph(g)
	if err != nil {
		return nil, err
	}
	e := &ShaderGraphEvaluator{
		name:            g.Name,
		outputMode:      ag.outputMode,
		alphaMode:       ag.alphaMode,
		alphaCutoff:     g.EffectiveAlphaCutoff(),
		doubleSided:     g.DoubleSided,
		usesObjectPos:   ag.fragUsesObjectPos,
		usesGeneratedUV: ag.fragUsesGeneratedUV,
		vertexAttrs:     slices.Clone(ag.vertexAttrs),
		params:          slices.Clone(g.Params),
		paramByName:     make(map[string]int, len(g.Params)),
		paramVals:       make([]sgVal, len(g.Params)),
		textures:        make(map[string]*sgCPUTex),
		samplers:        make(map[string]*SamplerOptions),
	}
	for i, p := range e.params {
		e.paramByName[p.Name] = i
		e.paramVals[i] = defaultParamSGVal(p)
	}

	idxByID := make(map[string]int, len(ag.fragmentNodes))
	for i, id := range ag.fragmentNodes {
		idxByID[id] = i
	}

	buildInputMap := func(nodeID string) map[string]sgInputRef {
		n := ag.nodesByID[nodeID]
		inMap := ag.incoming[nodeID]
		if len(inMap) == 0 && len(n.Inputs) == 0 {
			return nil
		}
		res := make(map[string]sgInputRef, len(inMap)+len(n.Inputs))
		for sock, vals := range n.Inputs {
			canon := canonicalInputSocket(n.Kind, sock)
			var arr [4]float32
			copy(arr[:], vals)
			res[canon] = sgInputRef{
				connected: true,
				nodeIdx:   -1,
				srcType:   socketTypeForWidth(len(vals)),
				inline:    arr,
			}
		}
		for canon, edge := range inMap {
			srcIdx, ok := idxByID[edge.FromNode]
			if !ok {
				srcIdx = -1
			}
			res[canon] = sgInputRef{
				connected: true,
				nodeIdx:   srcIdx,
				fromSock:  edge.FromSocket,
				srcType:   ag.nodeOutTypes[edge.FromNode][edge.FromSocket],
			}
		}
		return res
	}

	e.nodes = make([]sgEvalNode, len(ag.fragmentNodes))
	for i, id := range ag.fragmentNodes {
		n := ag.nodesByID[id]
		en := sgEvalNode{
			node:     n,
			prim:     ag.nodePrimaryType[id],
			paramIdx: -1,
			inputs:   buildInputMap(id),
		}
		if n.Kind == NodeParam {
			en.paramIdx = e.paramByName[n.Param]
		}
		if n.Kind == NodeSwizzle {
			en.swizzle, _ = parseSwizzle(n.Swizzle)
		}
		if n.Kind == NodeSampleTexture2D || n.Kind == NodeTriplanarSample {
			inMap := ag.incoming[id]
			if te, ok := inMap["texture"]; ok {
				en.texParam = ag.nodesByID[te.FromNode].Param
			}
			if se, ok := inMap["sampler"]; ok {
				en.sampParam = ag.nodesByID[se.FromNode].Param
			}
		}
		e.nodes[i] = en
	}
	e.outNode = sgEvalNode{
		node:   ag.outputNode,
		prim:   ag.nodePrimaryType[ag.outputID],
		inputs: buildInputMap(ag.outputID),
	}
	return e, nil
}

func defaultParamSGVal(p ShaderParam) sgVal {
	var out sgVal
	switch p.Type {
	case SocketFloat:
		if len(p.Default) == 1 {
			out.v[0] = p.Default[0]
		}
	case SocketVec2:
		if len(p.Default) == 2 {
			out.v[0], out.v[1] = p.Default[0], p.Default[1]
		}
	case SocketVec3:
		if len(p.Default) == 3 {
			out.v[0], out.v[1], out.v[2] = p.Default[0], p.Default[1], p.Default[2]
		}
	case SocketVec4:
		if len(p.Default) == 4 {
			copy(out.v[:], p.Default)
		}
	case SocketColor:
		out.v = [4]float32{1, 1, 1, 1}
		if len(p.Default) == 4 {
			copy(out.v[:], p.Default)
		}
	case SocketBool:
		if p.Bool != nil && *p.Bool {
			out.b = true
		}
	case SocketMat4:
		out.m = math3d.Mat4Identity()
		if len(p.Default) == 16 {
			copy(out.m[:], p.Default)
		}
	}
	return out
}

// OutputMode returns the graph's effective [ShaderOutputMode].
func (e *ShaderGraphEvaluator) OutputMode() ShaderOutputMode { return e.outputMode }

// AlphaMode returns the graph's effective [AlphaMode].
func (e *ShaderGraphEvaluator) AlphaMode() AlphaMode { return e.alphaMode }

// AlphaCutoff returns the graph's effective alpha mask cutoff.
func (e *ShaderGraphEvaluator) AlphaCutoff() float32 { return e.alphaCutoff }

// DoubleSided reports whether the graph disables back-face culling.
func (e *ShaderGraphEvaluator) DoubleSided() bool { return e.doubleSided }

// UsesObjectPosition reports whether fragment evaluation reads [NodeObjectPosition] or [NodeGeneratedUV].
func (e *ShaderGraphEvaluator) UsesObjectPosition() bool {
	return e.usesObjectPos || e.usesGeneratedUV
}

// VertexAttributes returns the sorted list of named [NodeVertexAttribute] inputs referenced by the graph.
func (e *ShaderGraphEvaluator) VertexAttributes() []string { return e.vertexAttrs }

// SetFloat overrides a declared [SocketFloat] parameter.
func (e *ShaderGraphEvaluator) SetFloat(name string, v float32) error {
	idx, p, err := e.lookupParam(name, SocketFloat)
	if err != nil {
		return err
	}
	if err := checkSGParamRange(e.name, p, v); err != nil {
		return err
	}
	e.paramVals[idx].v[0] = v
	return nil
}

// SetVec2 overrides a declared [SocketVec2] parameter.
func (e *ShaderGraphEvaluator) SetVec2(name string, v math3d.Vec2) error {
	idx, p, err := e.lookupParam(name, SocketVec2)
	if err != nil {
		return err
	}
	if err := checkSGParamRange(e.name, p, v.X, v.Y); err != nil {
		return err
	}
	e.paramVals[idx].v = [4]float32{v.X, v.Y, 0, 0}
	return nil
}

// SetVec3 overrides a declared [SocketVec3] parameter.
func (e *ShaderGraphEvaluator) SetVec3(name string, v math3d.Vec3) error {
	idx, p, err := e.lookupParam(name, SocketVec3)
	if err != nil {
		return err
	}
	if err := checkSGParamRange(e.name, p, v.X, v.Y, v.Z); err != nil {
		return err
	}
	e.paramVals[idx].v = [4]float32{v.X, v.Y, v.Z, 0}
	return nil
}

// SetVec4 overrides a declared [SocketVec4] or [SocketColor] parameter (in linear space).
func (e *ShaderGraphEvaluator) SetVec4(name string, v math3d.Vec4) error {
	idx, ok := e.paramByName[name]
	if !ok {
		return &ShaderGraphError{Graph: e.name, Param: name, Reason: "unknown parameter"}
	}
	p := e.params[idx]
	if p.Type != SocketVec4 && p.Type != SocketColor {
		return &ShaderGraphError{Graph: e.name, Param: name, Reason: fmt.Sprintf("parameter has type %s, cannot set as vec4", p.Type)}
	}
	if err := checkSGParamRange(e.name, p, v.X, v.Y, v.Z, v.W); err != nil {
		return err
	}
	e.paramVals[idx].v = [4]float32{v.X, v.Y, v.Z, v.W}
	return nil
}

// SetColor overrides a declared [SocketColor] parameter from an sRGB [core.Color], decoding RGB to linear light while preserving linear alpha.
func (e *ShaderGraphEvaluator) SetColor(name string, c core.Color) error {
	idx, p, err := e.lookupParam(name, SocketColor)
	if err != nil {
		return err
	}
	rgba := colorToVec4(c)
	v := math3d.Vec4{
		X: SRGBToLinearChannel(rgba.X),
		Y: SRGBToLinearChannel(rgba.Y),
		Z: SRGBToLinearChannel(rgba.Z),
		W: rgba.W,
	}
	if err := checkSGParamRange(e.name, p, v.X, v.Y, v.Z, v.W); err != nil {
		return err
	}
	e.paramVals[idx].v = [4]float32{v.X, v.Y, v.Z, v.W}
	return nil
}

// SetBool overrides a declared [SocketBool] parameter.
func (e *ShaderGraphEvaluator) SetBool(name string, v bool) error {
	idx, _, err := e.lookupParam(name, SocketBool)
	if err != nil {
		return err
	}
	e.paramVals[idx].b = v
	return nil
}

// SetMat4 overrides a declared [SocketMat4] parameter.
func (e *ShaderGraphEvaluator) SetMat4(name string, mat math3d.Mat4) error {
	idx, _, err := e.lookupParam(name, SocketMat4)
	if err != nil {
		return err
	}
	for i, v := range mat {
		if !finite(v) {
			return &ShaderGraphError{Graph: e.name, Param: name, Reason: fmt.Sprintf("mat4[%d] is not finite (%v)", i, v)}
		}
	}
	e.paramVals[idx].m = mat
	return nil
}

// SetTexture binds a CPU image/sampler to a declared [SocketTexture2D] parameter (nil resets to opaque white fallback).
func (e *ShaderGraphEvaluator) SetTexture(name string, tex *ShaderGraphEvalTexture) error {
	if _, _, err := e.lookupParam(name, SocketTexture2D); err != nil {
		return err
	}
	if tex == nil || tex.Image == nil {
		delete(e.textures, name)
		return nil
	}
	e.textures[name] = newSGCPUTex(tex)
	return nil
}

// SetSampler binds sampler options to a declared [SocketSampler] parameter (nil resets to linear-repeat).
func (e *ShaderGraphEvaluator) SetSampler(name string, samp *SamplerOptions) error {
	if _, _, err := e.lookupParam(name, SocketSampler); err != nil {
		return err
	}
	if samp == nil {
		delete(e.samplers, name)
		return nil
	}
	cp := *samp
	e.samplers[name] = &cp
	return nil
}

func (e *ShaderGraphEvaluator) lookupParam(name string, want ShaderSocketType) (int, ShaderParam, error) {
	if e == nil {
		return -1, ShaderParam{}, &ShaderGraphError{Reason: "nil shader graph evaluator"}
	}
	idx, ok := e.paramByName[name]
	if !ok {
		return -1, ShaderParam{}, &ShaderGraphError{Graph: e.name, Param: name, Reason: "unknown parameter"}
	}
	p := e.params[idx]
	if p.Type != want {
		return -1, ShaderParam{}, &ShaderGraphError{Graph: e.name, Param: name, Reason: fmt.Sprintf("parameter has type %s, expected %s", p.Type, want)}
	}
	return idx, p, nil
}

// Evaluate runs the fragment subgraph on the CPU for ctx and returns the clamped PBR or Unlit surface outputs. Safe for concurrent use across goroutines.
func (e *ShaderGraphEvaluator) Evaluate(ctx *ShaderGraphEvalContext) ShaderGraphEvalResult {
	if e == nil || ctx == nil {
		return ShaderGraphEvalResult{
			OutputMode:         ShaderOutputPBR,
			Albedo:             math3d.Vec3{X: 1, Y: 1, Z: 1},
			Roughness:          0.5,
			Normal:             math3d.Vec3{Y: 1},
			Opacity:            1,
			ClearcoatRoughness: 0.1,
			AO:                 1,
		}
	}

	wnorm := sgSafeNorm3(ctx.WorldNormal)
	if e.doubleSided && !ctx.FrontFacing {
		wnorm = wnorm.Scale(-1)
	}
	viewDir := ctx.ViewDir
	if !(viewDir.LenSq() > 1e-12) {
		viewDir = sgSafeNorm3(ctx.CameraPos.Sub(ctx.WorldPos))
	} else {
		viewDir = sgSafeNorm3(viewDir)
	}
	vcolor := math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	if ctx.HasVertexColor {
		vcolor = ctx.VertexColor
	}
	viewMat := math3d.Mat4Identity()
	if ctx.HasViewMatrix {
		viewMat = ctx.ViewMatrix
	}

	vals := make([]sgVal, len(e.nodes))
	for i := range e.nodes {
		vals[i] = e.evalNode(&e.nodes[i], vals, ctx, wnorm, viewDir, vcolor, viewMat)
	}

	out := ShaderGraphEvalResult{
		OutputMode:         e.outputMode,
		Albedo:             math3d.Vec3{X: 1, Y: 1, Z: 1},
		Metallic:           0,
		Roughness:          0.5,
		Normal:             wnorm,
		Opacity:            1,
		Clearcoat:          0,
		ClearcoatRoughness: 0.1,
		AO:                 1,
	}

	if e.outputMode == ShaderOutputUnlit {
		col, colType := e.evalColorOrVec3(&e.outNode, SocketColorOut, [3]float32{1, 1, 1}, vals)
		opDef := float32(1)
		if colType == SocketColor {
			raw, _ := e.evalRawInput(&e.outNode, SocketColorOut, vals)
			opDef = raw.v[3]
		}
		op := e.evalFloat(&e.outNode, SocketOpacity, opDef, vals)
		out.Albedo = math3d.Vec3{X: sgSanitizeNonNeg(col[0]), Y: sgSanitizeNonNeg(col[1]), Z: sgSanitizeNonNeg(col[2])}
		out.Opacity = sgClampFinite(op, 0, 1)
		return out
	}

	alb, albType := e.evalColorOrVec3(&e.outNode, SocketAlbedo, [3]float32{1, 1, 1}, vals)
	opDef := float32(1)
	if albType == SocketColor {
		raw, _ := e.evalRawInput(&e.outNode, SocketAlbedo, vals)
		opDef = raw.v[3]
	}
	met := e.evalFloat(&e.outNode, SocketMetallic, 0, vals)
	rough := e.evalFloat(&e.outNode, SocketRoughness, 0.5, vals)
	emi, _ := e.evalColorOrVec3(&e.outNode, SocketEmissive, [3]float32{0, 0, 0}, vals)
	op := e.evalFloat(&e.outNode, SocketOpacity, opDef, vals)
	cc := e.evalFloat(&e.outNode, SocketClearcoat, 0, vals)
	ccr := e.evalFloat(&e.outNode, SocketClearcoatRoughness, 0.1, vals)
	ao := e.evalFloat(&e.outNode, SocketAO, 1, vals)

	if ref, ok := e.outNode.inputs[SocketNormal]; ok && ref.connected {
		nv := e.readRef(ref, vals)
		out.Normal = sgSafeNorm3(math3d.Vec3{X: nv.v[0], Y: nv.v[1], Z: nv.v[2]})
		out.NormalConnected = true
	}

	out.Albedo = math3d.Vec3{X: sgSanitizeNonNeg(alb[0]), Y: sgSanitizeNonNeg(alb[1]), Z: sgSanitizeNonNeg(alb[2])}
	out.Metallic = sgClampFinite(met, 0, 1)
	out.Roughness = sgClampFinite(rough, 0.045, 1)
	out.Emissive = math3d.Vec3{X: sgSanitizeNonNeg(emi[0]), Y: sgSanitizeNonNeg(emi[1]), Z: sgSanitizeNonNeg(emi[2])}
	out.Opacity = sgClampFinite(op, 0, 1)
	out.Clearcoat = sgClampFinite(cc, 0, 1)
	out.ClearcoatRoughness = sgClampFinite(ccr, 0.045, 1)
	out.AO = sgClampFinite(ao, 0, 1)
	return out
}

func (e *ShaderGraphEvaluator) readRef(ref sgInputRef, vals []sgVal) sgVal {
	if ref.nodeIdx < 0 {
		return sgVal{v: ref.inline}
	}
	src := vals[ref.nodeIdx]
	switch ref.fromSock {
	case SocketOut, "rgba", "color":
		return src
	case "rgb", "xyz":
		return sgVal{v: [4]float32{src.v[0], src.v[1], src.v[2], 0}}
	case "xy":
		return sgVal{v: [4]float32{src.v[0], src.v[1], 0, 0}}
	case "x", "r":
		return sgVal{v: [4]float32{src.v[0], 0, 0, 0}}
	case "y", "g":
		return sgVal{v: [4]float32{src.v[1], 0, 0, 0}}
	case "z", "b":
		return sgVal{v: [4]float32{src.v[2], 0, 0, 0}}
	case "w", "a":
		return sgVal{v: [4]float32{src.v[3], 0, 0, 0}}
	default:
		return src
	}
}

func (e *ShaderGraphEvaluator) evalRawInput(en *sgEvalNode, sock string, vals []sgVal) (sgVal, bool) {
	if en.inputs == nil {
		return sgVal{}, false
	}
	ref, ok := en.inputs[sock]
	if !ok || !ref.connected {
		return sgVal{}, false
	}
	return e.readRef(ref, vals), true
}

func (e *ShaderGraphEvaluator) evalCoerced(en *sgEvalNode, sock string, target ShaderSocketType, vals []sgVal) [4]float32 {
	if en.inputs == nil {
		return [4]float32{}
	}
	ref, ok := en.inputs[sock]
	if !ok || !ref.connected {
		return [4]float32{}
	}
	v := e.readRef(ref, vals).v
	if ref.srcType == SocketFloat && target != SocketFloat {
		return [4]float32{v[0], v[0], v[0], v[0]}
	}
	return v
}

func (e *ShaderGraphEvaluator) evalFloat(en *sgEvalNode, sock string, def float32, vals []sgVal) float32 {
	if v, ok := e.evalRawInput(en, sock, vals); ok {
		return v.v[0]
	}
	return def
}

func (e *ShaderGraphEvaluator) evalVec2(en *sgEvalNode, sock string, def [2]float32, vals []sgVal) [2]float32 {
	if v, ok := e.evalRawInput(en, sock, vals); ok {
		return [2]float32{v.v[0], v.v[1]}
	}
	return def
}

func (e *ShaderGraphEvaluator) evalVec3(en *sgEvalNode, sock string, def [3]float32, vals []sgVal) [3]float32 {
	if v, ok := e.evalRawInput(en, sock, vals); ok {
		return [3]float32{v.v[0], v.v[1], v.v[2]}
	}
	return def
}

func (e *ShaderGraphEvaluator) evalColorOrVec3(en *sgEvalNode, sock string, def [3]float32, vals []sgVal) ([3]float32, ShaderSocketType) {
	if en.inputs == nil {
		return def, SocketVec3
	}
	ref, ok := en.inputs[sock]
	if !ok || !ref.connected {
		return def, SocketVec3
	}
	v := e.readRef(ref, vals).v
	return [3]float32{v[0], v[1], v[2]}, ref.srcType
}

func (e *ShaderGraphEvaluator) evalNode(en *sgEvalNode, vals []sgVal, ctx *ShaderGraphEvalContext, wnorm, viewDir math3d.Vec3, vcolor math3d.Vec4, viewMat math3d.Mat4) sgVal {
	n := en.node
	prim := en.prim
	w := prim.ComponentCount()
	var out sgVal

	switch n.Kind {
	case NodeParam:
		if en.paramIdx >= 0 && en.paramIdx < len(e.paramVals) {
			return e.paramVals[en.paramIdx]
		}
		return out
	case NodeConstFloat:
		out.v[0] = n.Value[0]
	case NodeConstVec2:
		out.v[0], out.v[1] = n.Value[0], n.Value[1]
	case NodeConstVec3:
		out.v[0], out.v[1], out.v[2] = n.Value[0], n.Value[1], n.Value[2]
	case NodeConstVec4, NodeConstColor:
		copy(out.v[:], n.Value)
	case NodeConstBool:
		if n.BoolValue != nil && *n.BoolValue {
			out.b = true
		}
	case NodeConstMat4:
		copy(out.m[:], n.Value)

	case NodeTime:
		out.v[0] = ctx.Time
	case NodeObjectRandom:
		out.v[0] = ctx.ObjectRandom
	case NodeWorldPosition:
		out.v = [4]float32{ctx.WorldPos.X, ctx.WorldPos.Y, ctx.WorldPos.Z, 0}
	case NodeViewPosition:
		vp := viewMat.TransformPoint(ctx.WorldPos)
		out.v = [4]float32{vp.X, vp.Y, vp.Z, 0}
	case NodeObjectPosition:
		out.v = [4]float32{ctx.ObjectPos.X, ctx.ObjectPos.Y, ctx.ObjectPos.Z, 0}
	case NodeGeneratedUV:
		gen := sgGeneratedUV(ctx.ObjectPos, ctx.ObjectBounds)
		out.v = [4]float32{gen.X, gen.Y, gen.Z, 0}
	case NodeWorldNormal:
		out.v = [4]float32{wnorm.X, wnorm.Y, wnorm.Z, 0}
	case NodeViewNormal:
		vn := sgSafeNorm3(viewMat.TransformDir(wnorm))
		out.v = [4]float32{vn.X, vn.Y, vn.Z, 0}
	case NodeUV:
		out.v = [4]float32{ctx.UV.X, ctx.UV.Y, 0, 0}
	case NodeVertexColor:
		out.v = [4]float32{vcolor.X, vcolor.Y, vcolor.Z, vcolor.W}
	case NodeVertexAttribute:
		var attr math3d.Vec4
		if ctx.VertexAttr != nil {
			attr = ctx.VertexAttr(n.Attribute)
		} else {
			switch n.Attribute {
			case "COLOR_0", "color":
				attr = vcolor
			case "TEXCOORD_0", "uv", "UV", "UV0":
				attr = math3d.Vec4{X: ctx.UV.X, Y: ctx.UV.Y, Z: 0, W: 1}
			default:
				attr = defaultVertexAttrValue(n.Attribute)
			}
		}
		out.v = [4]float32{attr.X, attr.Y, attr.Z, attr.W}
	case NodeCameraPosition:
		out.v = [4]float32{ctx.CameraPos.X, ctx.CameraPos.Y, ctx.CameraPos.Z, 0}
	case NodeViewDirection:
		out.v = [4]float32{viewDir.X, viewDir.Y, viewDir.Z, 0}
	case NodeFrontFacing:
		out.b = ctx.FrontFacing

	case NodeAdd:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = a[i] + b[i]
		}
	case NodeSub:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = a[i] - b[i]
		}
	case NodeMul:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = a[i] * b[i]
		}
	case NodeDiv:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = sgSafeDiv1(a[i], b[i])
		}
	case NodeMod:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = sgSafeMod1(a[i], b[i])
		}
	case NodeMin:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = min(a[i], b[i])
		}
	case NodeMax:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = max(a[i], b[i])
		}
	case NodePow:
		a, b := e.evalCoerced(en, "a", prim, vals), e.evalCoerced(en, "b", prim, vals)
		for i := range w {
			out.v[i] = sgSafePow1(a[i], b[i])
		}
	case NodeStep:
		edge, x := e.evalCoerced(en, "edge", prim, vals), e.evalCoerced(en, "x", prim, vals)
		for i := range w {
			if x[i] >= edge[i] {
				out.v[i] = 1
			}
		}
	case NodeAtan2:
		y, x := e.evalCoerced(en, "y", prim, vals), e.evalCoerced(en, "x", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Atan2(float64(y[i]), float64(x[i])))
		}

	case NodeAbs:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Abs(float64(in[i])))
		}
	case NodeNegate:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = -in[i]
		}
	case NodeSaturate:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = clamp01(in[i])
		}
	case NodeFloor:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Floor(float64(in[i])))
		}
	case NodeCeil:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Ceil(float64(in[i])))
		}
	case NodeFract:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = sgFract(in[i])
		}
	case NodeSqrt:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Sqrt(float64(max(in[i], 0))))
		}
	case NodeExp:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Exp(float64(in[i])))
		}
	case NodeLog:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Log(float64(max(in[i], 1e-6))))
		}
	case NodeSign:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			if in[i] > 0 {
				out.v[i] = 1
			} else if in[i] < 0 {
				out.v[i] = -1
			}
		}
	case NodeSin:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Sin(float64(in[i])))
		}
	case NodeCos:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Cos(float64(in[i])))
		}
	case NodeTan:
		in := e.evalCoerced(en, "in", prim, vals)
		for i := range w {
			out.v[i] = float32(math.Tan(float64(in[i])))
		}

	case NodeClamp:
		in := e.evalCoerced(en, "in", prim, vals)
		lo := e.evalCoerced(en, "min", prim, vals)
		hi := e.evalCoerced(en, "max", prim, vals)
		for i := range w {
			out.v[i] = math3d.Clamp(in[i], lo[i], hi[i])
		}
	case NodeSmoothstep:
		e0 := e.evalCoerced(en, "edge0", prim, vals)
		e1 := e.evalCoerced(en, "edge1", prim, vals)
		x := e.evalCoerced(en, "x", prim, vals)
		for i := range w {
			out.v[i] = sgSafeSmoothstep1(e0[i], e1[i], x[i])
		}
	case NodeMix:
		a := e.evalCoerced(en, "a", prim, vals)
		b := e.evalCoerced(en, "b", prim, vals)
		t := e.evalCoerced(en, "t", prim, vals)
		for i := range w {
			out.v[i] = a[i] + (b[i]-a[i])*t[i]
		}
	case NodeRemap:
		in := e.evalCoerced(en, "in", prim, vals)
		inMin := e.evalCoerced(en, "inMin", prim, vals)
		inMax := e.evalCoerced(en, "inMax", prim, vals)
		outMin := e.evalCoerced(en, "outMin", prim, vals)
		outMax := e.evalCoerced(en, "outMax", prim, vals)
		for i := range w {
			t := sgSafeDiv1(in[i]-inMin[i], inMax[i]-inMin[i])
			if n.Clamp {
				t = clamp01(t)
			}
			out.v[i] = outMin[i] + t*(outMax[i]-outMin[i])
		}

	case NodeSplit:
		if v, ok := e.evalRawInput(en, "in", vals); ok {
			out = v
		}
	case NodeCombine:
		x := e.evalFloat(en, "x", 0, vals)
		y := e.evalFloat(en, "y", 0, vals)
		z := e.evalFloat(en, "z", 0, vals)
		wDef := float32(0)
		if prim == SocketColor {
			wDef = 1
		}
		wv := e.evalFloat(en, "w", wDef, vals)
		xy, hasXY := e.evalRawInput(en, "xy", vals)
		xyz, hasXYZ := e.evalRawInput(en, "xyz", vals)
		switch prim {
		case SocketVec2:
			if hasXY {
				out.v = [4]float32{xy.v[0], xy.v[1], 0, 0}
			} else {
				out.v = [4]float32{x, y, 0, 0}
			}
		case SocketVec3:
			if hasXYZ {
				out.v = [4]float32{xyz.v[0], xyz.v[1], xyz.v[2], 0}
			} else if hasXY {
				out.v = [4]float32{xy.v[0], xy.v[1], z, 0}
			} else {
				out.v = [4]float32{x, y, z, 0}
			}
		default:
			if hasXYZ {
				out.v = [4]float32{xyz.v[0], xyz.v[1], xyz.v[2], wv}
			} else if hasXY {
				out.v = [4]float32{xy.v[0], xy.v[1], z, wv}
			} else {
				out.v = [4]float32{x, y, z, wv}
			}
		}

	case NodeSwizzle:
		in, _ := e.evalRawInput(en, "in", vals)
		inRef := en.inputs["in"]
		if inRef.srcType == SocketFloat {
			for i := range len(en.swizzle) {
				out.v[i] = in.v[0]
			}
		} else {
			for i, idx := range en.swizzle {
				out.v[i] = in.v[idx]
			}
		}

	case NodeDot:
		a, _ := e.evalRawInput(en, "a", vals)
		b, _ := e.evalRawInput(en, "b", vals)
		dim := en.inputs["a"].srcType.ComponentCount()
		var sum float32
		for i := range dim {
			sum += a.v[i] * b.v[i]
		}
		out.v[0] = sum
	case NodeCross:
		a := e.evalVec3(en, "a", [3]float32{}, vals)
		b := e.evalVec3(en, "b", [3]float32{}, vals)
		c := math3d.Vec3{X: a[0], Y: a[1], Z: a[2]}.Cross(math3d.Vec3{X: b[0], Y: b[1], Z: b[2]})
		out.v = [4]float32{c.X, c.Y, c.Z, 0}
	case NodeLength:
		in, _ := e.evalRawInput(en, "in", vals)
		dim := en.inputs["in"].srcType.ComponentCount()
		var sum float32
		for i := range dim {
			sum += in.v[i] * in.v[i]
		}
		out.v[0] = float32(math.Sqrt(float64(sum)))
	case NodeDistance:
		a, _ := e.evalRawInput(en, "a", vals)
		b, _ := e.evalRawInput(en, "b", vals)
		dim := en.inputs["a"].srcType.ComponentCount()
		var sum float32
		for i := range dim {
			d := a.v[i] - b.v[i]
			sum += d * d
		}
		out.v[0] = float32(math.Sqrt(float64(sum)))
	case NodeNormalize:
		in, _ := e.evalRawInput(en, "in", vals)
		var l2 float32
		for i := range w {
			l2 += in.v[i] * in.v[i]
		}
		if !(l2 > 1e-12) || math.IsInf(float64(l2), 0) {
			switch w {
			case 2:
				out.v = [4]float32{0, 1, 0, 0}
			case 3:
				out.v = [4]float32{0, 1, 0, 0}
			default:
				out.v = [4]float32{0, 0, 0, 1}
			}
		} else {
			inv := 1 / float32(math.Sqrt(float64(l2)))
			for i := range w {
				out.v[i] = in.v[i] * inv
			}
		}
	case NodeReflect:
		iv, _ := e.evalRawInput(en, "i", vals)
		nv, _ := e.evalRawInput(en, "n", vals)
		var d float32
		for i := range w {
			d += iv.v[i] * nv.v[i]
		}
		for i := range w {
			out.v[i] = iv.v[i] - 2*d*nv.v[i]
		}
	case NodeTransformPoint:
		m, _ := e.evalRawInput(en, "matrix", vals)
		p := e.evalVec3(en, "point", [3]float32{}, vals)
		r := m.m.TransformPoint(math3d.Vec3{X: p[0], Y: p[1], Z: p[2]})
		out.v = [4]float32{r.X, r.Y, r.Z, 0}
	case NodeTransformDir:
		m, _ := e.evalRawInput(en, "matrix", vals)
		d := e.evalVec3(en, "dir", [3]float32{}, vals)
		r := m.m.TransformDir(math3d.Vec3{X: d[0], Y: d[1], Z: d[2]})
		out.v = [4]float32{r.X, r.Y, r.Z, 0}

	case NodeFresnel:
		nor := e.evalVec3(en, "normal", [3]float32{wnorm.X, wnorm.Y, wnorm.Z}, vals)
		vd := e.evalVec3(en, "viewDir", [3]float32{viewDir.X, viewDir.Y, viewDir.Z}, vals)
		pw := e.evalFloat(en, "power", 5, vals)
		bi := e.evalFloat(en, "bias", 0, vals)
		sc := e.evalFloat(en, "scale", 1, vals)
		nn := sgSafeNorm3(math3d.Vec3{X: nor[0], Y: nor[1], Z: nor[2]})
		vv := sgSafeNorm3(math3d.Vec3{X: vd[0], Y: vd[1], Z: vd[2]})
		ndv := clamp01(nn.Dot(vv))
		out.v[0] = clamp01(bi + sc*float32(math.Pow(float64(max(1-ndv, 1e-5)), float64(max(pw, 0.001)))))

	case NodeNoise2D:
		uv := e.evalVec2(en, "uv", [2]float32{ctx.UV.X, ctx.UV.Y}, vals)
		sc := e.evalFloat(en, "scale", 1, vals)
		p := [2]float32{uv[0] * sc, uv[1] * sc}
		switch n.NoiseKind.Effective() {
		case NoiseGradient:
			out.v[0] = sgNoise2DGradient(p)
		case NoiseSimplex:
			out.v[0] = sgNoise2DSimplex(p)
		default:
			out.v[0] = sgNoise2DValue(p)
		}

	case NodeNoise3D:
		pos := e.evalVec3(en, "pos", [3]float32{ctx.WorldPos.X, ctx.WorldPos.Y, ctx.WorldPos.Z}, vals)
		sc := e.evalFloat(en, "scale", 1, vals)
		p := [3]float32{pos[0] * sc, pos[1] * sc, pos[2] * sc}
		if n.NoiseKind.Effective() == NoiseGradient {
			out.v[0] = sgNoise3DGradient(p)
		} else {
			out.v[0] = sgNoise3DValue(p)
		}

	case NodeFBM:
		oct := n.Octaves
		if oct <= 0 {
			oct = 4
		}
		sc := e.evalFloat(en, "scale", 1, vals)
		lac := e.evalFloat(en, "lacunarity", 2, vals)
		gain := max(e.evalFloat(en, "gain", 0.5, vals), 0)
		if prim == SocketVec3 {
			pos := e.evalVec3(en, "pos", [3]float32{ctx.WorldPos.X, ctx.WorldPos.Y, ctx.WorldPos.Z}, vals)
			p := [3]float32{pos[0] * sc, pos[1] * sc, pos[2] * sc}
			var sum, norm float32
			amp := float32(0.5)
			for range min(oct, 8) {
				var nv float32
				if n.NoiseKind.Effective() == NoiseGradient {
					nv = sgNoise3DGradient(p)
				} else {
					nv = sgNoise3DValue(p)
				}
				sum += amp * nv
				norm += float32(math.Abs(float64(amp)))
				p[0] *= lac
				p[1] *= lac
				p[2] *= lac
				amp *= gain
			}
			out.v[0] = sum / max(norm, 1e-5)
		} else {
			uv := e.evalVec2(en, "pos", [2]float32{ctx.UV.X, ctx.UV.Y}, vals)
			p := [2]float32{uv[0] * sc, uv[1] * sc}
			var sum, norm float32
			amp := float32(0.5)
			for range min(oct, 8) {
				var nv float32
				switch n.NoiseKind.Effective() {
				case NoiseGradient:
					nv = sgNoise2DGradient(p)
				case NoiseSimplex:
					nv = sgNoise2DSimplex(p)
				default:
					nv = sgNoise2DValue(p)
				}
				sum += amp * nv
				norm += float32(math.Abs(float64(amp)))
				p[0] *= lac
				p[1] *= lac
				amp *= gain
			}
			out.v[0] = sum / max(norm, 1e-5)
		}

	case NodeSampleTexture2D:
		uv := e.evalVec2(en, "uv", [2]float32{ctx.UV.X, ctx.UV.Y}, vals)
		tex := e.textures[en.texParam]
		var samp *SamplerOptions
		if en.sampParam != "" {
			samp = e.samplers[en.sampParam]
		}
		out.v = tex.sample(uv[0], uv[1], samp)

	case NodeTriplanarSample:
		wp := e.evalVec3(en, "worldPos", [3]float32{ctx.WorldPos.X, ctx.WorldPos.Y, ctx.WorldPos.Z}, vals)
		wn := e.evalVec3(en, "worldNormal", [3]float32{wnorm.X, wnorm.Y, wnorm.Z}, vals)
		sc := e.evalFloat(en, "scale", 1, vals)
		sh := max(e.evalFloat(en, "sharpness", 4, vals), 0.001)
		p := [3]float32{wp[0] * sc, wp[1] * sc, wp[2] * sc}
		nn := sgSafeNorm3(math3d.Vec3{X: wn[0], Y: wn[1], Z: wn[2]})
		wx := float32(math.Pow(float64(max(float32(math.Abs(float64(nn.X))), 1e-5)), float64(sh)))
		wy := float32(math.Pow(float64(max(float32(math.Abs(float64(nn.Y))), 1e-5)), float64(sh)))
		wz := float32(math.Pow(float64(max(float32(math.Abs(float64(nn.Z))), 1e-5)), float64(sh)))
		wSum := max(wx+wy+wz, 1e-5)
		wx /= wSum
		wy /= wSum
		wz /= wSum
		tex := e.textures[en.texParam]
		var samp *SamplerOptions
		if en.sampParam != "" {
			samp = e.samplers[en.sampParam]
		}
		sx := tex.sample(p[2], p[1], samp)
		sy := tex.sample(p[0], p[2], samp)
		sz := tex.sample(p[0], p[1], samp)
		for i := range 4 {
			out.v[i] = sx[i]*wx + sy[i]*wy + sz[i]*wz
		}

	case NodeUVTransform:
		uv := e.evalVec2(en, "uv", [2]float32{ctx.UV.X, ctx.UV.Y}, vals)
		off := e.evalVec2(en, "offset", [2]float32{0, 0}, vals)
		sc := e.evalVec2(en, "scale", [2]float32{1, 1}, vals)
		rot := e.evalFloat(en, "rotation", 0, vals)
		piv := e.evalVec2(en, "pivot", [2]float32{0.5, 0.5}, vals)
		px := (uv[0] - piv[0]) * sc[0]
		py := (uv[1] - piv[1]) * sc[1]
		c := float32(math.Cos(float64(rot)))
		s := float32(math.Sin(float64(rot)))
		rx := px*c - py*s
		ry := px*s + py*c
		out.v = [4]float32{rx + piv[0] + off[0], ry + piv[1] + off[1], 0, 0}

	case NodeSelect:
		cond, _ := e.evalRawInput(en, "cond", vals)
		if cond.b {
			out, _ = e.evalRawInput(en, "true", vals)
		} else {
			out, _ = e.evalRawInput(en, "false", vals)
		}

	case NodeCompare:
		a, _ := e.evalRawInput(en, "a", vals)
		b, _ := e.evalRawInput(en, "b", vals)
		if en.inputs["a"].srcType == SocketBool {
			if n.CompareOp == CompareEqual {
				out.b = a.b == b.b
			} else {
				out.b = a.b != b.b
			}
		} else {
			switch n.CompareOp {
			case CompareLess:
				out.b = a.v[0] < b.v[0]
			case CompareLessEqual:
				out.b = a.v[0] <= b.v[0]
			case CompareGreater:
				out.b = a.v[0] > b.v[0]
			case CompareGreaterEqual:
				out.b = a.v[0] >= b.v[0]
			case CompareEqual:
				out.b = a.v[0] == b.v[0]
			case CompareNotEqual:
				out.b = a.v[0] != b.v[0]
			}
		}
	}
	return out
}

func sgGeneratedUV(pos math3d.Vec3, bounds math3d.AABB) math3d.Vec3 {
	if bounds.Empty() {
		return pos
	}
	rel := pos.Sub(bounds.Min)
	sz := bounds.Max.Sub(bounds.Min)
	var out math3d.Vec3
	if sz.X > 1e-6 {
		out.X = rel.X / sz.X
	}
	if sz.Y > 1e-6 {
		out.Y = rel.Y / sz.Y
	}
	if sz.Z > 1e-6 {
		out.Z = rel.Z / sz.Z
	}
	return out
}

func sgSanitizeNonNeg(v float32) float32 {
	if !(v > 0) || math.IsInf(float64(v), 0) {
		return 0
	}
	return v
}

func sgClampFinite(v, lo, hi float32) float32 {
	if !(v > lo) {
		return lo
	}
	if v >= hi {
		return hi
	}
	return v
}

func sgSafeNorm3(v math3d.Vec3) math3d.Vec3 {
	l2 := v.Dot(v)
	if !(l2 > 1e-12) || math.IsInf(float64(l2), 0) {
		return math3d.Vec3{Y: 1}
	}
	return v.Scale(1 / float32(math.Sqrt(float64(l2))))
}

func sgSafeDiv1(a, b float32) float32 {
	if !(math.Abs(float64(b)) > 1e-6) {
		return 0
	}
	return a / b
}

func sgSafeMod1(a, b float32) float32 {
	if !(math.Abs(float64(b)) > 1e-6) {
		return 0
	}
	return a - b*float32(math.Floor(float64(a/b)))
}

func sgSafePow1(a, b float32) float32 {
	if !(a > 0) {
		if b == 0 {
			return 1
		}
		return 0
	}
	return float32(math.Pow(float64(a), float64(b)))
}

func sgSafeSmoothstep1(e0, e1, x float32) float32 {
	d := e1 - e0
	if !(math.Abs(float64(d)) > 1e-6) {
		if x >= e0 {
			return 1
		}
		return 0
	}
	t := clamp01((x - e0) / d)
	return t * t * (3 - 2*t)
}

func sgFract(x float32) float32 {
	return x - float32(math.Floor(float64(x)))
}

func sgHash21(px, py float32) float32 {
	h := px*127.1 + py*311.7
	return sgFract(float32(math.Sin(float64(h))) * 43758.5453123)
}

func sgHash22(px, py float32) (float32, float32) {
	h1 := px*127.1 + py*311.7
	h2 := px*269.5 + py*183.3
	return sgFract(float32(math.Sin(float64(h1)))*43758.5453123)*2 - 1,
		sgFract(float32(math.Sin(float64(h2)))*43758.5453123)*2 - 1
}

func sgNoise2DValue(p [2]float32) float32 {
	ix, iy := float32(math.Floor(float64(p[0]))), float32(math.Floor(float64(p[1])))
	fx, fy := p[0]-ix, p[1]-iy
	ux, uy := fx*fx*(3-2*fx), fy*fy*(3-2*fy)
	a := sgHash21(ix, iy)
	b := sgHash21(ix+1, iy)
	c := sgHash21(ix, iy+1)
	d := sgHash21(ix+1, iy+1)
	return (a + (b-a)*ux) + ((c+(d-c)*ux)-(a+(b-a)*ux))*uy
}

func sgNoise2DGradient(p [2]float32) float32 {
	ix, iy := float32(math.Floor(float64(p[0]))), float32(math.Floor(float64(p[1])))
	fx, fy := p[0]-ix, p[1]-iy
	ux, uy := fx*fx*(3-2*fx), fy*fy*(3-2*fy)
	gax, gay := sgHash22(ix, iy)
	gbx, gby := sgHash22(ix+1, iy)
	gcx, gcy := sgHash22(ix, iy+1)
	gdx, gdy := sgHash22(ix+1, iy+1)
	a := gax*fx + gay*fy
	b := gbx*(fx-1) + gby*fy
	c := gcx*fx + gcy*(fy-1)
	d := gdx*(fx-1) + gdy*(fy-1)
	m := (a + (b-a)*ux) + ((c+(d-c)*ux)-(a+(b-a)*ux))*uy
	return clamp01(m*0.5 + 0.5)
}

func sgNoise2DSimplex(p [2]float32) float32 {
	const k1 = 0.366025404
	const k2 = 0.211324865
	s := (p[0] + p[1]) * k1
	ix, iy := float32(math.Floor(float64(p[0]+s))), float32(math.Floor(float64(p[1]+s)))
	t := (ix + iy) * k2
	ax, ay := p[0]-ix+t, p[1]-iy+t
	ox, oy := float32(0), float32(1)
	if ax > ay {
		ox, oy = 1, 0
	}
	bx, by := ax-ox+k2, ay-oy+k2
	cx, cy := ax-1+2*k2, ay-1+2*k2
	ha := max(0.5-(ax*ax+ay*ay), 0)
	hb := max(0.5-(bx*bx+by*by), 0)
	hc := max(0.5-(cx*cx+cy*cy), 0)
	g0x, g0y := sgHash22(ix, iy)
	g1x, g1y := sgHash22(ix+ox, iy+oy)
	g2x, g2y := sgHash22(ix+1, iy+1)
	n0 := ax*g0x + ay*g0y
	n1 := bx*g1x + by*g1y
	n2 := cx*g2x + cy*g2y
	dot := ha*ha*ha*ha*n0 + hb*hb*hb*hb*n1 + hc*hc*hc*hc*n2
	return clamp01(dot*35.0*0.5 + 0.5)
}

func sgHash31(px, py, pz float32) float32 {
	h := px*127.1 + py*311.7 + pz*74.7
	return sgFract(float32(math.Sin(float64(h))) * 43758.5453123)
}

func sgHash33(px, py, pz float32) (float32, float32, float32) {
	h1 := px*127.1 + py*311.7 + pz*74.7
	h2 := px*269.5 + py*183.3 + pz*246.1
	h3 := px*113.5 + py*271.9 + pz*124.6
	return sgFract(float32(math.Sin(float64(h1)))*43758.5453123)*2 - 1,
		sgFract(float32(math.Sin(float64(h2)))*43758.5453123)*2 - 1,
		sgFract(float32(math.Sin(float64(h3)))*43758.5453123)*2 - 1
}

func sgNoise3DValue(p [3]float32) float32 {
	ix, iy, iz := float32(math.Floor(float64(p[0]))), float32(math.Floor(float64(p[1]))), float32(math.Floor(float64(p[2])))
	fx, fy, fz := p[0]-ix, p[1]-iy, p[2]-iz
	ux, uy, uz := fx*fx*(3-2*fx), fy*fy*(3-2*fy), fz*fz*(3-2*fz)
	n000 := sgHash31(ix, iy, iz)
	n100 := sgHash31(ix+1, iy, iz)
	n010 := sgHash31(ix, iy+1, iz)
	n110 := sgHash31(ix+1, iy+1, iz)
	n001 := sgHash31(ix, iy, iz+1)
	n101 := sgHash31(ix+1, iy, iz+1)
	n011 := sgHash31(ix, iy+1, iz+1)
	n111 := sgHash31(ix+1, iy+1, iz+1)
	nx00 := n000 + (n100-n000)*ux
	nx10 := n010 + (n110-n010)*ux
	nx01 := n001 + (n101-n001)*ux
	nx11 := n011 + (n111-n011)*ux
	nxy0 := nx00 + (nx10-nx00)*uy
	nxy1 := nx01 + (nx11-nx01)*uy
	return nxy0 + (nxy1-nxy0)*uz
}

func sgNoise3DGradient(p [3]float32) float32 {
	ix, iy, iz := float32(math.Floor(float64(p[0]))), float32(math.Floor(float64(p[1]))), float32(math.Floor(float64(p[2])))
	fx, fy, fz := p[0]-ix, p[1]-iy, p[2]-iz
	ux, uy, uz := fx*fx*(3-2*fx), fy*fy*(3-2*fy), fz*fz*(3-2*fz)
	dotG := func(dx, dy, dz float32) float32 {
		gx, gy, gz := sgHash33(ix+dx, iy+dy, iz+dz)
		return gx*(fx-dx) + gy*(fy-dy) + gz*(fz-dz)
	}
	n000 := dotG(0, 0, 0)
	n100 := dotG(1, 0, 0)
	n010 := dotG(0, 1, 0)
	n110 := dotG(1, 1, 0)
	n001 := dotG(0, 0, 1)
	n101 := dotG(1, 0, 1)
	n011 := dotG(0, 1, 1)
	n111 := dotG(1, 1, 1)
	nx00 := n000 + (n100-n000)*ux
	nx10 := n010 + (n110-n010)*ux
	nx01 := n001 + (n101-n001)*ux
	nx11 := n011 + (n111-n011)*ux
	nxy0 := nx00 + (nx10-nx00)*uy
	nxy1 := nx01 + (nx11-nx01)*uy
	return clamp01((nxy0+(nxy1-nxy0)*uz)*0.5 + 0.5)
}
