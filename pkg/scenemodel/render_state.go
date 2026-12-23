package scenemodel

import (
	"errors"
	"math"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// wgslModuleSources maps cached *gpu.ShaderModule pointers back to their WGSL source
// so FlatShading can lazily derive a geometric-normal shader variant without adding
// screen-space derivative calls to default shaders.
var wgslModuleSources sync.Map // *gpu.ShaderModule -> string

func recordWGSLModuleSource(mod *gpu.ShaderModule, src string) {
	if mod != nil {
		wgslModuleSources.Store(mod, src)
	}
}

func wgslSourceForModule(mod *gpu.ShaderModule) (string, bool) {
	if mod == nil {
		return "", false
	}
	v, ok := wgslModuleSources.Load(mod)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// smFlatNormalWGSL computes the geometric face normal from screen-space world-position
// derivatives, falling back to the normalized vertex normal when derivatives are zero
// (e.g. degenerate triangles or software backends without derivatives).
const smFlatNormalWGSL = `
fn sm_flat_normal(vn: vec3<f32>, dx: vec3<f32>, dy: vec3<f32>) -> vec3<f32> {
	let vn_len2 = dot(vn, vn);
	let gn = select(vec3<f32>(0.0, 0.0, 1.0), vn / sqrt(vn_len2), vn_len2 > 1e-12);
	let c = cross(dx, dy);
	let len2 = dot(c, c);
	if (len2 > 1e-12) {
		var fn_vec = c / sqrt(len2);
		if (vn_len2 > 1e-12 && dot(fn_vec, gn) < 0.0) {
			fn_vec = -fn_vec;
		}
		return fn_vec;
	}
	return gn;
}
`

// flatShadedWGSL transforms a built-in scenemodel WGSL shader so fs_main computes
// geometric face normals via dpdx/dpdy(in.world_pos) in uniform control flow before
// any discard, replacing `var n = normalize(in.world_normal);` (or the normal-mapped
// form `n = normalize(in.world_normal);`).
func flatShadedWGSL(src string) (string, bool) {
	const varNormalAnchor = "var n = normalize(in.world_normal);"
	const assignNormalAnchor = "n = normalize(in.world_normal);"
	const fragAnchor = "@fragment\nfn fs_main("
	var anchor, repl string
	switch {
	case strings.Contains(src, varNormalAnchor):
		anchor = varNormalAnchor
		repl = "var n = sm_flat_normal(in.world_normal, sm_flat_dx, sm_flat_dy);"
	case strings.Contains(src, assignNormalAnchor):
		anchor = assignNormalAnchor
		repl = "n = sm_flat_normal(in.world_normal, sm_flat_dx, sm_flat_dy);"
	default:
		return "", false
	}
	fragIdx := strings.Index(src, fragAnchor)
	if fragIdx < 0 {
		return "", false
	}
	braceRel := strings.IndexByte(src[fragIdx:], '{')
	if braceRel < 0 {
		return "", false
	}
	bracePos := fragIdx + braceRel + 1

	var b strings.Builder
	b.Grow(len(src) + len(smFlatNormalWGSL) + 128)
	b.WriteString(src[:fragIdx])
	b.WriteString(smFlatNormalWGSL)
	b.WriteString(src[fragIdx:bracePos])
	b.WriteString("\n\tlet sm_flat_dx = dpdx(in.world_pos);\n\tlet sm_flat_dy = dpdy(in.world_pos);\n")
	rest := strings.Replace(src[bracePos:], anchor, repl, 1)
	b.WriteString(rest)
	return b.String(), true
}

// renderStatePipeKey uniquely identifies a per-material pipeline specialization
// (blend, flat shading, color write mask, depth compare/write, hardware depth bias,
// and stencil face/mask state). Dynamic pass states (Stencil.Reference and BlendConstant)
// are excluded so materials differing only in reference or constant share one pipeline.
type renderStatePipeKey struct {
	base             *gpu.Pipeline
	blend            MaterialBlend
	flatShading      bool
	colorWriteMask   gpu.ColorWriteMask
	noColorWrite     bool
	hasCustomBlend   bool
	customBlend      gpu.BlendState
	blendPreset      render3d.BlendPreset
	depthCompare     gpu.CompareFunc
	hasDepthWrite    bool
	depthWrite       bool
	depthBias        int32
	depthBiasSlope   uint32
	depthBiasClamp   uint32
	stencilFront     gpu.StencilFaceState
	stencilBack      gpu.StencilFaceState
	stencilReadMask  uint32
	stencilWriteMask uint32
}

func makeRenderStatePipeKey(base *gpu.Pipeline, m *Material) renderStatePipeKey {
	rs := &m.RenderState
	key := renderStatePipeKey{
		base:             base,
		blend:            m.Blend,
		flatShading:      m.FlatShading,
		colorWriteMask:   rs.ColorWriteMask,
		noColorWrite:     rs.NoColorWrite,
		blendPreset:      rs.BlendPreset,
		depthCompare:     rs.DepthCompare,
		depthBias:        rs.DepthBias,
		depthBiasSlope:   math.Float32bits(rs.DepthBiasSlopeScale),
		depthBiasClamp:   math.Float32bits(rs.DepthBiasClamp),
		stencilFront:     rs.Stencil.Front,
		stencilBack:      rs.Stencil.Back,
		stencilReadMask:  rs.Stencil.ReadMask,
		stencilWriteMask: rs.Stencil.WriteMask,
	}
	if rs.Blend != nil {
		key.hasCustomBlend = true
		key.customBlend = *rs.Blend
	}
	if rs.DepthWrite != nil {
		key.hasDepthWrite = true
		key.depthWrite = *rs.DepthWrite
	}
	return key
}

// partRenderStateCache holds base part pipeline descriptors and lazily compiled
// per-material PipelineRenderState / FlatShading variants owned by a Renderer.
type partRenderStateCache struct {
	descs map[*gpu.Pipeline]gpu.PipelineDesc
	pipes map[renderStatePipeKey]*gpu.Pipeline
}

func (c *partRenderStateCache) record(pipe *gpu.Pipeline, desc gpu.PipelineDesc) {
	if pipe == nil {
		return
	}
	if c.descs == nil {
		c.descs = make(map[*gpu.Pipeline]gpu.PipelineDesc)
	}
	c.descs[pipe] = desc
}

func (c *partRenderStateCache) close() error {
	var err error
	for _, p := range c.pipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
	}
	c.pipes = nil
	c.descs = nil
	return err
}

func (m *Material) hasCustomRenderFlags() bool {
	if m == nil {
		return false
	}
	return m.Blend != MaterialBlendNormal ||
		!m.RenderState.IsZero() ||
		m.FlatShading ||
		m.NoFog ||
		m.NoToneMap ||
		m.Dithering
}

// partPipeline returns the pipeline a part with material m draws with in place of base.
// When m has default RenderState and FlatShading == false, it compiles zero extra pipelines
// (and delegates non-normal Material.Blend to blendPipeline).
func (r *Renderer) partPipeline(base *gpu.Pipeline, m *Material) *gpu.Pipeline {
	if r == nil || r.dev == nil || r.dev.IsLost() || base == nil {
		return nil
	}
	if m == nil {
		return base
	}
	if m.RenderState.IsZero() && !m.FlatShading {
		return r.blendPipeline(base, m.Blend)
	}
	if err := m.RenderState.Validate(); err != nil {
		return nil
	}
	key := makeRenderStatePipeKey(base, m)
	if p := r.renderState.pipes[key]; p != nil {
		if p.Valid() {
			return p
		}
		delete(r.renderState.pipes, key)
	}
	desc, ok := r.renderState.descs[base]
	if !ok {
		return base
	}
	if m.FlatShading {
		if src, ok := wgslSourceForModule(desc.Fragment.Module); ok {
			if flatSrc, ok := flatShadedWGSL(src); ok {
				mod, err := compileCachedWGSL(flatSrc)
				if err != nil {
					return nil
				}
				desc.Vertex.Module = mod
				desc.Fragment.Module = mod
				desc.Label += ".flat"
			}
		}
	}
	if len(desc.Targets) > 0 {
		targets := make([]gpu.ColorTargetState, len(desc.Targets))
		copy(targets, desc.Targets)
		if len(targets) == 1 && targets[0].Blend != nil && m.Blend != MaterialBlendNormal {
			if bs := m.Blend.blendState(); bs != nil {
				targets[0].Blend = bs
			}
		}
		m.RenderState.ApplyToTarget(&targets[0])
		desc.Targets = targets
	}
	if desc.DepthStencil != nil {
		ds := *desc.DepthStencil
		m.RenderState.ApplyToDepthStencil(&ds)
		desc.DepthStencil = &ds
	}
	if !m.RenderState.IsZero() {
		desc.Label += ".rstate"
	}
	p, err := r.dev.CreatePipeline(nil, desc)
	if err != nil {
		return nil
	}
	if r.renderState.pipes == nil {
		r.renderState.pipes = make(map[renderStatePipeKey]*gpu.Pipeline)
	}
	r.renderState.pipes[key] = p
	r.clip.recordDesc(p, desc)
	return p
}

// setPartPipeline binds pipe on pass and applies any dynamic stencil reference or
// blend constant configured on m.RenderState. It returns false when pipe is nil
// so callers skip binding and drawing instead of drawing with a stale pipeline.
func (st *drawState) setPartPipeline(pass *gpu.RenderPass, pipe *gpu.Pipeline, m *Material) bool {
	if pipe == nil {
		return false
	}
	st.setPipeline(pass, pipe)
	if m == nil {
		return true
	}
	if m.RenderState.Stencil.UsesStencil() {
		ref := m.RenderState.Stencil.Reference
		if !st.hasStencilRef || st.stencilRef != ref {
			st.stencilRef = ref
			st.hasStencilRef = true
			pass.SetStencilReference(ref)
		}
	}
	if m.RenderState.UsesBlendConstant() {
		c := m.RenderState.BlendConstant
		if !st.hasBlendConst || st.blendConst != c {
			st.blendConst = c
			st.hasBlendConst = true
			pass.SetBlendConstant(c[0], c[1], c[2], c[3])
		}
	}
	return true
}
