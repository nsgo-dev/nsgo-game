package render3d

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo/gpu"
)

// ShaderGraphCompileOptions configures scene integration and pipeline variants when compiling a [ShaderGraph] to WGSL via [ShaderGraph.CompileWithOptions].
type ShaderGraphCompileOptions struct {
	// UseLightRig binds a [GPULightBuffer] (or [ClusteredLightSystem] when ClusteredLights or ClusteredFallback is set) for full scene directional, point, and spot PBR lighting.
	UseLightRig bool
	// ClusteredLights binds a [ClusteredLightSystem] in storage-buffer clustered mode at the light group. Implies UseLightRig.
	ClusteredLights bool
	// ClusteredFallback binds a [ClusteredLightSystem] in uniform-buffer fallback mode at the light group. Implies UseLightRig.
	ClusteredFallback bool
	// UseShadowMap binds a [DirectionalShadowMap] so PBR directional light 0 receives hardware/PCF shadows.
	UseShadowMap bool
	// UseCSM binds a [CascadedShadowMap] so PBR directional light 0 receives cascaded shadows.
	UseCSM bool
	// UseIBL binds a [GPUIBLBuffer] for split-sum L2 SH diffuse and prefiltered cubemap specular IBL.
	UseIBL bool
	// UseProbeIBL binds a [GPUProbeIBLBuffer] for local reflection probes and interpolated light-probe SH IBL.
	UseProbeIBL bool
	// UseFogBuffer binds a [GPUFogBuffer] for distance and analytical height fog.
	UseFogBuffer bool
	// UseDrawBuffer binds a [PBRDrawBuffer] for per-draw model and normal matrices instead of the material's built-in model/normal matrices.
	UseDrawBuffer bool
	// InlineFog embeds a [Fog] uniform block inside the NodeMaterial's own @group(1) uniform buffer (controlled via [NodeMaterial.SetFog]), allowing fog alongside two external scene bind groups such as lights + shadows or lights + IBL.
	InlineFog bool
	// VertexColors reads per-vertex linear RGBA colors from [ColoredVertexLayout] (@location(3)) for [NodeVertexColor] instead of defaulting to opaque white.
	VertexColors bool
	// ExtraVertexAttributes binds a secondary vertex buffer (slot 1, @location(4..)) carrying interleaved float32x4 streams for each named [NodeVertexAttribute] referenced by the graph (packed via [PackMeshVertexAttributes]).
	ExtraVertexAttributes bool
	// LinearOutput skips final sRGB/tone-mapping encoding and emits linear radiance for [HDRTarget] + [ToneMapPass].
	LinearOutput bool
}

// ShaderGraphParamLayout records the deterministic GPU location of one declared [ShaderParam] inside a compiled [ShaderGraph].
type ShaderGraphParamLayout struct {
	Name    string
	Type    ShaderSocketType
	Offset  int    // byte offset inside @group(1) @binding(0) uniform buffer (uniform params only)
	Align   int    // std140 alignment in bytes (uniform params only)
	Size    int    // byte size inside uniform buffer (uniform params only; Vec3 is 16 bytes as vec4<f32>)
	Binding uint32 // @group(1) @binding index (Texture2D and Sampler params only)
	Stages  gpu.ShaderStageFlags
}

// CompiledShaderGraph is the deterministic WGSL shader and binding layout produced by [ShaderGraph.Compile] or [ShaderGraph.CompileWithOptions].
type CompiledShaderGraph struct {
	WGSL        string
	OutputMode  ShaderOutputMode
	AlphaMode   AlphaMode
	DoubleSided bool

	Params      []ShaderGraphParamLayout
	ParamByName map[string]ShaderGraphParamLayout

	UniformSize       int
	ObjectInfoOffset  int // byte offset of sg_object_info (vec4: boundsMin.xyz, objectRandom) + sg_object_size (vec4: boundsSize.xyz, 0) in uniform buffer
	ModelOffset       int // byte offset of sg_model (mat4x4<f32>) in uniform buffer, or -1 when UseDrawBuffer
	NormalMatOffset   int // byte offset of sg_normal_matrix (mat4x4<f32>) in uniform buffer, or -1 when UseDrawBuffer
	InlineFogOffset   int // byte offset of sg_fog (48 bytes) in uniform buffer, or -1 when !InlineFog
	VertexAttributes  []string
	HasDefaultSampler bool
	DefaultSampStages gpu.ShaderStageFlags
	DefaultSampBind   uint32

	// Assigned @group indices for optional external scene/draw layouts (-1 when unused).
	LightGroup    int
	ShadowGroup   int
	CSMGroup      int
	IBLGroup      int
	ProbeIBLGroup int
	FogGroup      int
	DrawGroup     int
}

// Compile validates g and generates deterministic, portable WGSL targeting standalone PBR or Unlit rendering (group 0 camera + group 1 node material).
func (g *ShaderGraph) Compile() (*CompiledShaderGraph, error) {
	return g.CompileWithOptions(ShaderGraphCompileOptions{})
}

// CompileWithOptions validates g and generates deterministic, portable WGSL configured with opts for scene lights, clustered lights, shadows, CSM, IBL, probe IBL, fog, per-draw transforms, vertex colors, and linear HDR output.
func (g *ShaderGraph) CompileWithOptions(opts ShaderGraphCompileOptions) (*CompiledShaderGraph, error) {
	ag, err := analyzeShaderGraph(g)
	if err != nil {
		return nil, err
	}
	return compileAnalyzedGraph(ag, opts)
}

// CompileCheckShaderGraph validates g, generates portable WGSL with opts, compiles it via [gpu.CompileWGSL], and verifies full cross-backend render pipeline lowering on a headless software GPU device without requiring an active [gpu.View].
func CompileCheckShaderGraph(g *ShaderGraph, opts ShaderGraphCompileOptions) error {
	compiled, err := g.CompileWithOptions(opts)
	if err != nil {
		return err
	}
	mod, err := gpu.CompileWGSL(compiled.WGSL)
	if err != nil {
		return &ShaderGraphError{
			Graph:  g.Name,
			Reason: "WGSL compilation failed",
			Err:    err,
		}
	}

	sr := gpu.NewSoftwareRenderer(1, 1, gpu.FormatDepth24Plus)
	defer sr.Close()
	dev := sr.Device()
	dev.SetPipelineCache(gpu.NewMemoryPipelineCache())

	layouts, err := buildCompileCheckLayouts(dev, compiled, opts)
	if err != nil {
		return &ShaderGraphError{
			Graph:  g.Name,
			Reason: "bind group layout creation failed",
			Err:    err,
		}
	}

	vLayout := MeshVertexLayout()
	if opts.VertexColors {
		vLayout = ColoredVertexLayout()
	}
	vBufs := []gpu.VertexBufferLayout{vLayout}
	if opts.ExtraVertexAttributes && len(compiled.VertexAttributes) > 0 {
		vBufs = append(vBufs, ShaderGraphVertexAttrLayout(compiled.VertexAttributes))
	}
	target := gpu.ColorTargetState{Format: dev.SurfaceFormat()}
	if compiled.AlphaMode == AlphaBlend {
		target.Blend = gpu.BlendAlpha()
	}
	cull := gpu.CullBack
	if compiled.DoubleSided {
		cull = gpu.CullNone
	}
	pdesc := gpu.PipelineDesc{
		Label:         shaderGraphLabel(g.Name, "compile-check"),
		Vertex:        gpu.ShaderStage{Module: mod, EntryPoint: "vs_main"},
		Fragment:      gpu.ShaderStage{Module: mod, EntryPoint: "fs_main"},
		Layouts:       layouts,
		VertexBuffers: vBufs,
		Primitive:     gpu.PrimitiveState{Topology: gpu.TopologyTriangleList, FrontFace: gpu.FrontCCW, CullMode: cull},
		Targets:       []gpu.ColorTargetState{target},
		DepthStencil:  DepthStencilState(gpu.FormatDepth24Plus, compiled.AlphaMode != AlphaBlend, false),
		SampleCount:   1,
	}
	if _, err := dev.CreatePipeline(nil, pdesc); err != nil {
		return &ShaderGraphError{
			Graph:  g.Name,
			Reason: "pipeline lowering validation failed",
			Err:    err,
		}
	}
	return nil
}

func buildCompileCheckLayouts(dev *gpu.Device, c *CompiledShaderGraph, opts ShaderGraphCompileOptions) ([]*gpu.BindGroupLayout, error) {
	g0, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label: "render3d.sg.check.camera",
		Entries: []gpu.BindGroupLayoutEntry{{
			Binding:    0,
			Visibility: gpu.StageVertex | gpu.StageFragment,
			Type:       gpu.BindingUniform,
		}},
	})
	if err != nil {
		return nil, err
	}
	g1, err := dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
		Label:   "render3d.sg.check.material",
		Entries: compiledMaterialLayoutEntries(c),
	})
	if err != nil {
		return nil, err
	}
	layouts := []*gpu.BindGroupLayout{g0, g1}

	maxGroup := 1
	for _, g := range []int{c.LightGroup, c.ShadowGroup, c.CSMGroup, c.IBLGroup, c.ProbeIBLGroup, c.FogGroup, c.DrawGroup} {
		if g > maxGroup {
			maxGroup = g
		}
	}
	for slot := 2; slot <= maxGroup; slot++ {
		var l *gpu.BindGroupLayout
		switch slot {
		case c.LightGroup:
			entries := []gpu.BindGroupLayoutEntry{
				{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
				{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
			}
			if opts.ClusteredLights {
				entries = append(entries,
					gpu.BindGroupLayoutEntry{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					gpu.BindGroupLayoutEntry{Binding: 4, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
					gpu.BindGroupLayoutEntry{Binding: 5, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
					gpu.BindGroupLayoutEntry{Binding: 6, Visibility: gpu.StageFragment, Type: gpu.BindingStorageRead},
				)
			} else if opts.ClusteredFallback {
				entries = append(entries,
					gpu.BindGroupLayoutEntry{Binding: 3, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
				)
			}
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{Label: "render3d.sg.check.light", Entries: entries})
		case c.ShadowGroup:
			l, err = ShadowBindingLayout(nil, dev)
		case c.CSMGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.sg.check.csm",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageVertex | gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingComparisonSampler},
				},
			})
		case c.IBLGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.sg.check.ibl",
				Entries: []gpu.BindGroupLayoutEntry{
					{Binding: 0, Visibility: gpu.StageFragment, Type: gpu.BindingUniform},
					{Binding: 1, Visibility: gpu.StageFragment, Type: gpu.BindingTexture},
					{Binding: 2, Visibility: gpu.StageFragment, Type: gpu.BindingSampler},
				},
			})
		case c.ProbeIBLGroup:
			l, err = ProbeIBLBindGroupLayout(nil, dev)
		case c.FogGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.sg.check.fog",
				Entries: []gpu.BindGroupLayoutEntry{{
					Binding:    0,
					Visibility: gpu.StageFragment,
					Type:       gpu.BindingUniform,
				}},
			})
		case c.DrawGroup:
			l, err = dev.CreateBindGroupLayoutDesc(nil, gpu.BindGroupLayoutDesc{
				Label: "render3d.sg.check.draw",
				Entries: []gpu.BindGroupLayoutEntry{{
					Binding:    0,
					Visibility: gpu.StageVertex | gpu.StageFragment,
					Type:       gpu.BindingUniform,
				}},
			})
		}
		if err != nil {
			return nil, err
		}
		layouts = append(layouts, l)
	}
	return layouts, nil
}

func compileAnalyzedGraph(ag *analyzedGraph, opts ShaderGraphCompileOptions) (*CompiledShaderGraph, error) {
	if ag.outputMode == ShaderOutputUnlit && (opts.UseLightRig || opts.ClusteredLights || opts.ClusteredFallback || opts.UseShadowMap || opts.UseCSM || opts.UseIBL || opts.UseProbeIBL) {
		return nil, &ShaderGraphError{
			Graph:  ag.graph.Name,
			Reason: "PBR lighting, shadow, and IBL compile options require outputMode \"pbr\", not \"unlit\"",
		}
	}
	if opts.ClusteredLights && opts.ClusteredFallback {
		return nil, &ShaderGraphError{Graph: ag.graph.Name, Reason: "cannot enable both ClusteredLights and ClusteredFallback"}
	}
	if opts.ClusteredLights || opts.ClusteredFallback {
		opts.UseLightRig = true
	}
	if opts.UseShadowMap && opts.UseCSM {
		return nil, &ShaderGraphError{Graph: ag.graph.Name, Reason: "cannot enable both UseShadowMap and UseCSM"}
	}
	if opts.UseIBL && opts.UseProbeIBL {
		return nil, &ShaderGraphError{Graph: ag.graph.Name, Reason: "cannot enable both UseIBL and UseProbeIBL"}
	}
	if opts.UseFogBuffer && opts.InlineFog {
		return nil, &ShaderGraphError{Graph: ag.graph.Name, Reason: "cannot enable both UseFogBuffer and InlineFog"}
	}

	c := &CompiledShaderGraph{
		OutputMode:       ag.outputMode,
		AlphaMode:        ag.alphaMode,
		DoubleSided:      ag.graph.DoubleSided,
		ParamByName:      make(map[string]ShaderGraphParamLayout, len(ag.graph.Params)),
		ObjectInfoOffset: 16,
		ModelOffset:      -1,
		NormalMatOffset:  -1,
		InlineFogOffset:  -1,
		VertexAttributes: slices.Clone(ag.vertexAttrs),
		LightGroup:       -1,
		ShadowGroup:      -1,
		CSMGroup:         -1,
		IBLGroup:         -1,
		ProbeIBLGroup:    -1,
		FogGroup:         -1,
		DrawGroup:        -1,
	}

	// Assign external scene/draw bind groups (@group(2) and @group(3)).
	nextGroup := 2
	assignGroup := func(name string, dst *int) error {
		if nextGroup > 3 {
			return &ShaderGraphError{
				Graph:  ag.graph.Name,
				Reason: fmt.Sprintf("cannot bind %s: NSGo guarantees 4 bind groups (0=camera, 1=material, 2..3=up to 2 external scene/draw layouts); use InlineFog or built-in SetModelMatrix to save bind group slots", name),
			}
		}
		*dst = nextGroup
		nextGroup++
		return nil
	}
	if opts.UseLightRig {
		if err := assignGroup("LightLayout", &c.LightGroup); err != nil {
			return nil, err
		}
	}
	if opts.UseShadowMap {
		if err := assignGroup("ShadowLayout", &c.ShadowGroup); err != nil {
			return nil, err
		}
	}
	if opts.UseCSM {
		if err := assignGroup("CSMLayout", &c.CSMGroup); err != nil {
			return nil, err
		}
	}
	if opts.UseIBL {
		if err := assignGroup("IBLLayout", &c.IBLGroup); err != nil {
			return nil, err
		}
	}
	if opts.UseProbeIBL {
		if err := assignGroup("ProbeIBLLayout", &c.ProbeIBLGroup); err != nil {
			return nil, err
		}
	}
	if opts.UseFogBuffer {
		if err := assignGroup("FogLayout", &c.FogGroup); err != nil {
			return nil, err
		}
	}
	if opts.UseDrawBuffer {
		if err := assignGroup("DrawLayout", &c.DrawGroup); err != nil {
			return nil, err
		}
	}

	// Deterministic uniform & resource layout for @group(1).
	// Fixed header:
	//   sg_builtin: vec4<f32> (offset 0, 16B: time, alpha_cutoff, alpha_mode, double_sided)
	//   sg_object_info: vec4<f32> (offset 16, 16B: bounds_min.xyz, object_random)
	//   sg_object_size: vec4<f32> (offset 32, 16B: bounds_size.xyz, 0)
	//   [optional] sg_model: mat4x4<f32> (64B) + sg_normal_matrix: mat4x4<f32> (64B) when !UseDrawBuffer
	//   [optional] sg_fog: Fog (48B) when InlineFog
	offset := 48
	if !opts.UseDrawBuffer {
		c.ModelOffset = offset
		offset += 64
		c.NormalMatOffset = offset
		offset += 64
	}
	if opts.InlineFog {
		c.InlineFogOffset = offset
		offset += FogUniformSize
	}

	var uniformParams []ShaderParam
	var texParams []ShaderParam
	var sampParams []ShaderParam
	for _, p := range ag.graph.Params {
		switch {
		case p.Type.IsUniform():
			uniformParams = append(uniformParams, p)
		case p.Type == SocketTexture2D:
			texParams = append(texParams, p)
		case p.Type == SocketSampler:
			sampParams = append(sampParams, p)
		}
	}

	// Sort uniform params by descending alignment (16 -> 8 -> 4), then ascending name.
	// This yields zero padding holes, avoids Metal vec3 drift (Vec3 uses vec4<f32>), and is 100% deterministic.
	slices.SortFunc(uniformParams, func(a, b ShaderParam) int {
		aa, as := a.Type.UniformLayout()
		ba, bs := b.Type.UniformLayout()
		if aa != ba {
			return ba - aa
		}
		if as != bs {
			return bs - as
		}
		return strings.Compare(a.Name, b.Name)
	})
	slices.SortFunc(texParams, func(a, b ShaderParam) int { return strings.Compare(a.Name, b.Name) })
	slices.SortFunc(sampParams, func(a, b ShaderParam) int { return strings.Compare(a.Name, b.Name) })

	for _, p := range uniformParams {
		align, size := p.Type.UniformLayout()
		offset = alignUp(offset, align)
		pl := ShaderGraphParamLayout{
			Name:   p.Name,
			Type:   p.Type,
			Offset: offset,
			Align:  align,
			Size:   size,
			Stages: gpu.StageVertex | gpu.StageFragment,
		}
		c.Params = append(c.Params, pl)
		c.ParamByName[p.Name] = pl
		offset += size
	}
	c.UniformSize = alignUp(offset, 16)

	nextBinding := uint32(1)
	if ag.usesDefSmp != 0 {
		c.HasDefaultSampler = true
		c.DefaultSampBind = nextBinding
		c.DefaultSampStages = stageBitsToGPUFlags(ag.usesDefSmp)
		nextBinding++
	}
	for _, p := range texParams {
		stages := stageBitsToGPUFlags(ag.texStage[p.Name])
		if stages == 0 {
			stages = gpu.StageFragment
		}
		pl := ShaderGraphParamLayout{
			Name:    p.Name,
			Type:    p.Type,
			Binding: nextBinding,
			Stages:  stages,
		}
		c.Params = append(c.Params, pl)
		c.ParamByName[p.Name] = pl
		nextBinding++
	}
	for _, p := range sampParams {
		stages := stageBitsToGPUFlags(ag.sampStage[p.Name])
		if stages == 0 {
			stages = gpu.StageFragment
		}
		pl := ShaderGraphParamLayout{
			Name:    p.Name,
			Type:    p.Type,
			Binding: nextBinding,
			Stages:  stages,
		}
		c.Params = append(c.Params, pl)
		c.ParamByName[p.Name] = pl
		nextBinding++
	}

	// Emit portable WGSL source.
	cg := &sgCodegen{
		ag:   ag,
		c:    c,
		opts: opts,
	}
	c.WGSL = cg.generate()
	return c, nil
}

func stageBitsToGPUFlags(bits uint8) gpu.ShaderStageFlags {
	var f gpu.ShaderStageFlags
	if bits&sgStageVertex != 0 {
		f |= gpu.StageVertex
	}
	if bits&sgStageFragment != 0 {
		f |= gpu.StageFragment
	}
	return f
}

func compiledMaterialLayoutEntries(c *CompiledShaderGraph) []gpu.BindGroupLayoutEntry {
	entries := []gpu.BindGroupLayoutEntry{{
		Binding:          0,
		Visibility:       gpu.StageVertex | gpu.StageFragment,
		Type:             gpu.BindingUniform,
		HasDynamicOffset: true,
	}}
	if c.HasDefaultSampler {
		entries = append(entries, gpu.BindGroupLayoutEntry{
			Binding:    c.DefaultSampBind,
			Visibility: c.DefaultSampStages,
			Type:       gpu.BindingSampler,
		})
	}
	for _, p := range c.Params {
		switch p.Type {
		case SocketTexture2D:
			entries = append(entries, gpu.BindGroupLayoutEntry{
				Binding:    p.Binding,
				Visibility: p.Stages,
				Type:       gpu.BindingTexture,
			})
		case SocketSampler:
			entries = append(entries, gpu.BindGroupLayoutEntry{
				Binding:    p.Binding,
				Visibility: p.Stages,
				Type:       gpu.BindingSampler,
			})
		}
	}
	return entries
}

type sgCodegen struct {
	ag   *analyzedGraph
	c    *CompiledShaderGraph
	opts ShaderGraphCompileOptions

	needNoise2DValue    bool
	needNoise2DGradient bool
	needNoise2DSimplex  bool
	needNoise3DValue    bool
	needNoise3DGradient bool
	needFBM2DValue      bool
	needFBM2DGradient   bool
	needFBM2DSimplex    bool
	needFBM3DValue      bool
	needFBM3DGradient   bool
	needFresnel         bool
	needUVTransform     bool
	needSafeNorm2       bool
	needSafeNorm3       bool
	needSafeNorm4       bool
	needSafeDiv         [5]bool // widths 1..4
	needSafeMod         [5]bool // widths 1..4
	needSafePow         [5]bool // widths 1..4
	needSafeSmoothstep  [5]bool // widths 1..4
}

func (g *sgCodegen) scanHelpers() {
	g.needSafeNorm3 = true // always used for geometric/shading normals
	visit := func(ids []string) {
		for _, id := range ids {
			n := g.ag.nodesByID[id]
			w := g.ag.nodePrimaryType[id].ComponentCount()
			switch n.Kind {
			case NodeDiv, NodeRemap:
				if w >= 1 && w <= 4 {
					g.needSafeDiv[1] = true
					g.needSafeDiv[w] = true
				}
			case NodeMod:
				if w >= 1 && w <= 4 {
					g.needSafeMod[1] = true
					g.needSafeMod[w] = true
				}
			case NodePow:
				if w >= 1 && w <= 4 {
					g.needSafePow[1] = true
					g.needSafePow[w] = true
				}
			case NodeSmoothstep:
				if w >= 1 && w <= 4 {
					g.needSafeSmoothstep[1] = true
					g.needSafeSmoothstep[w] = true
				}
			case NodeNoise2D:
				switch n.NoiseKind.Effective() {
				case NoiseGradient:
					g.needNoise2DGradient = true
				case NoiseSimplex:
					g.needNoise2DSimplex = true
				default:
					g.needNoise2DValue = true
				}
			case NodeNoise3D:
				switch n.NoiseKind.Effective() {
				case NoiseGradient:
					g.needNoise3DGradient = true
				default:
					g.needNoise3DValue = true
				}
			case NodeFBM:
				if g.ag.nodePrimaryType[id] == SocketVec3 {
					switch n.NoiseKind.Effective() {
					case NoiseGradient:
						g.needNoise3DGradient = true
						g.needFBM3DGradient = true
					default:
						g.needNoise3DValue = true
						g.needFBM3DValue = true
					}
				} else {
					switch n.NoiseKind.Effective() {
					case NoiseGradient:
						g.needNoise2DGradient = true
						g.needFBM2DGradient = true
					case NoiseSimplex:
						g.needNoise2DSimplex = true
						g.needFBM2DSimplex = true
					default:
						g.needNoise2DValue = true
						g.needFBM2DValue = true
					}
				}
			case NodeFresnel:
				g.needFresnel = true
			case NodeUVTransform:
				g.needUVTransform = true
			case NodeNormalize:
				switch w {
				case 2:
					g.needSafeNorm2 = true
				case 3:
					g.needSafeNorm3 = true
				case 4:
					g.needSafeNorm4 = true
				}
			}
		}
	}
	visit(g.ag.vertexNodes)
	visit(g.ag.fragmentNodes)
}

func (g *sgCodegen) generate() string {
	g.scanHelpers()

	var b strings.Builder
	b.WriteString("// Generated by render3d.ShaderGraph (deterministic WGSL)\n")
	b.WriteString(CameraWGSL)
	b.WriteString("\n")

	// Fog struct helper (needed if InlineFog or UseFogBuffer).
	if g.opts.InlineFog || g.opts.UseFogBuffer {
		b.WriteString(FogWGSL)
		b.WriteString("\n")
		b.WriteString(FogCameraWGSL)
		b.WriteString("\n")
	}

	// @group(1) NodeMaterial uniform block and textures/samplers.
	g.emitMaterialBindings(&b)

	// Optional external scene/draw bind groups (@group(2) and @group(3)).
	g.emitSceneBindings(&b)

	// Portable PBR helpers when PBR mode runs without LightWGSL.
	if g.c.OutputMode == ShaderOutputPBR && !g.opts.UseLightRig {
		b.WriteString(PBRReflectWGSL)
		b.WriteString("\n")
		b.WriteString(linearToSRGBWGSL)
		b.WriteString("\n")
		b.WriteString(sgStandalonePBRHelpersWGSL)
		b.WriteString("\n")
	} else if g.c.OutputMode == ShaderOutputUnlit && !g.opts.UseLightRig && !g.opts.LinearOutput {
		b.WriteString(linearToSRGBWGSL)
		b.WriteString("\n")
	}

	// Emit only the procedural/math helpers referenced by this graph.
	g.emitGraphHelpers(&b)

	// Vertex & fragment structs and entry points.
	g.emitVertexStage(&b)
	g.emitFragmentStage(&b)

	return b.String()
}

func (g *sgCodegen) emitMaterialBindings(b *strings.Builder) {
	b.WriteString("struct ShaderGraphParams {\n")
	b.WriteString("\tsg_builtin: vec4<f32>,\n")
	b.WriteString("\tsg_object_info: vec4<f32>,\n")
	b.WriteString("\tsg_object_size: vec4<f32>,\n")
	endOff := 48
	if !g.opts.UseDrawBuffer {
		b.WriteString("\tsg_model: mat4x4<f32>,\n")
		b.WriteString("\tsg_normal_matrix: mat4x4<f32>,\n")
		endOff += 128
	}
	if g.opts.InlineFog {
		b.WriteString("\tsg_fog: Fog,\n")
		endOff += FogUniformSize
	}
	for _, p := range g.c.Params {
		if !p.Type.IsUniform() {
			continue
		}
		var wgslTy string
		switch p.Type {
		case SocketFloat:
			wgslTy = "f32"
		case SocketBool:
			wgslTy = "u32"
		case SocketVec2:
			wgslTy = "vec2<f32>"
		case SocketVec3, SocketVec4, SocketColor:
			wgslTy = "vec4<f32>"
		case SocketMat4:
			wgslTy = "mat4x4<f32>"
		}
		fmt.Fprintf(b, "\tp_%s: %s,\n", p.Name, wgslTy)
		endOff = p.Offset + p.Size
	}
	// Explicit tail padding to 16-byte uniform struct size.
	padIdx := 0
	for endOff < g.c.UniformSize {
		fmt.Fprintf(b, "\t_sg_pad%d: f32,\n", padIdx)
		endOff += 4
		padIdx++
	}
	b.WriteString("}\n\n")
	b.WriteString("@group(1) @binding(0) var<uniform> sg_params: ShaderGraphParams;\n")
	if g.c.HasDefaultSampler {
		fmt.Fprintf(b, "@group(1) @binding(%d) var sg_default_sampler: sampler;\n", g.c.DefaultSampBind)
	}
	for _, p := range g.c.Params {
		switch p.Type {
		case SocketTexture2D:
			fmt.Fprintf(b, "@group(1) @binding(%d) var sg_tex_%s: texture_2d<f32>;\n", p.Binding, p.Name)
		case SocketSampler:
			fmt.Fprintf(b, "@group(1) @binding(%d) var sg_samp_%s: sampler;\n", p.Binding, p.Name)
		}
	}
	b.WriteString("\n")
}

func (g *sgCodegen) emitSceneBindings(b *strings.Builder) {
	if g.c.LightGroup >= 0 {
		b.WriteString(LightWGSLForGroup(uint32(g.c.LightGroup)))
		b.WriteString("\n")
		if g.opts.ClusteredLights {
			b.WriteString(ClusteredLocalBindingsWGSL(uint32(g.c.LightGroup), 3))
			b.WriteString("\n")
		} else if g.opts.ClusteredFallback {
			b.WriteString(ClusteredFallbackLocalBindingsWGSL(uint32(g.c.LightGroup), 3))
			b.WriteString("\n")
		}
	}
	if g.c.ShadowGroup >= 0 {
		b.WriteString(ShadowWGSLForGroup(uint32(g.c.ShadowGroup)))
		b.WriteString("\n")
	}
	if g.c.CSMGroup >= 0 {
		b.WriteString(CSMWGSLForGroup(uint32(g.c.CSMGroup)))
		b.WriteString("\n")
	}
	if g.c.IBLGroup >= 0 {
		b.WriteString(IBLWGSLForGroup(uint32(g.c.IBLGroup)))
		b.WriteString("\n")
	}
	if g.c.ProbeIBLGroup >= 0 {
		b.WriteString(ProbeIBLWGSLForGroup(uint32(g.c.ProbeIBLGroup)))
		b.WriteString("\n")
	}
	if g.c.FogGroup >= 0 {
		fmt.Fprintf(b, "@group(%d) @binding(0) var<uniform> fog: Fog;\n\n", g.c.FogGroup)
	}
	if g.c.DrawGroup >= 0 {
		fmt.Fprintf(b, `struct SGDrawUniform {
	model: mat4x4<f32>,
	normal_matrix: mat4x4<f32>,
	base_color: vec4<f32>,
	pbr_params: vec4<f32>,
	emissive: vec4<f32>,
	visibility: vec4<u32>,
	uv_transform: vec4<f32>,
	ext_params: vec4<f32>,
}

@group(%d) @binding(0) var<uniform> sg_draw: SGDrawUniform;

`, g.c.DrawGroup)
	}
}

func (g *sgCodegen) emitGraphHelpers(b *strings.Builder) {
	if g.needSafeNorm2 {
		b.WriteString(`fn sg_safe_norm2(v: vec2<f32>) -> vec2<f32> {
	let l2 = dot(v, v);
	if (l2 <= 1e-12) {
		return vec2<f32>(0.0, 1.0);
	}
	return v / sqrt(l2);
}

`)
	}
	if g.needSafeNorm3 {
		b.WriteString(`fn sg_safe_norm3(v: vec3<f32>) -> vec3<f32> {
	let l2 = dot(v, v);
	if (l2 <= 1e-12) {
		return vec3<f32>(0.0, 1.0, 0.0);
	}
	return v / sqrt(l2);
}

`)
	}
	if g.needSafeNorm4 {
		b.WriteString(`fn sg_safe_norm4(v: vec4<f32>) -> vec4<f32> {
	let l2 = dot(v, v);
	if (l2 <= 1e-12) {
		return vec4<f32>(0.0, 0.0, 0.0, 1.0);
	}
	return v / sqrt(l2);
}

`)
	}
	if g.needUVTransform {
		b.WriteString(`fn sg_uv_transform(uv: vec2<f32>, offset: vec2<f32>, scale: vec2<f32>, rotation: f32, pivot: vec2<f32>) -> vec2<f32> {
	let p = (uv - pivot) * scale;
	let c = cos(rotation);
	let s = sin(rotation);
	let r = vec2<f32>(p.x * c - p.y * s, p.x * s + p.y * c);
	return r + pivot + offset;
}

`)
	}
	if g.ag.usesGeneratedUV {
		b.WriteString(`fn sg_generated_uv(pos: vec3<f32>) -> vec3<f32> {
	let rel = pos - sg_params.sg_object_info.xyz;
	let sz = sg_params.sg_object_size.xyz;
	let gx = select(0.0, rel.x / sz.x, sz.x > 1e-6);
	let gy = select(0.0, rel.y / sz.y, sz.y > 1e-6);
	let gz = select(0.0, rel.z / sz.z, sz.z > 1e-6);
	return vec3<f32>(gx, gy, gz);
}

`)
	}
	if g.needFresnel {
		b.WriteString(`fn sg_fresnel(n: vec3<f32>, v: vec3<f32>, power: f32, bias: f32, scale: f32) -> f32 {
	let ndv = clamp(dot(sg_safe_norm3(n), sg_safe_norm3(v)), 0.0, 1.0);
	return clamp(bias + scale * pow(max(1.0 - ndv, 1e-5), max(power, 0.001)), 0.0, 1.0);
}

`)
	}
	g.emitSafeMathHelpers(b)
	if g.needNoise2DValue {
		b.WriteString(`fn sg_hash21(p: vec2<f32>) -> f32 {
	let h = dot(p, vec2<f32>(127.1, 311.7));
	return fract(sin(h) * 43758.5453123);
}

fn sg_noise2d_value(p: vec2<f32>) -> f32 {
	let i = floor(p);
	let f = fract(p);
	let u = f * f * (vec2<f32>(3.0, 3.0) - 2.0 * f);
	let a = sg_hash21(i);
	let b = sg_hash21(i + vec2<f32>(1.0, 0.0));
	let c = sg_hash21(i + vec2<f32>(0.0, 1.0));
	let d = sg_hash21(i + vec2<f32>(1.0, 1.0));
	return mix(mix(a, b, u.x), mix(c, d, u.x), u.y);
}

`)
	}
	if g.needNoise2DGradient {
		b.WriteString(`fn sg_hash22(p: vec2<f32>) -> vec2<f32> {
	let h = vec2<f32>(dot(p, vec2<f32>(127.1, 311.7)), dot(p, vec2<f32>(269.5, 183.3)));
	return fract(sin(h) * 43758.5453123) * 2.0 - vec2<f32>(1.0, 1.0);
}

fn sg_noise2d_gradient(p: vec2<f32>) -> f32 {
	let i = floor(p);
	let f = fract(p);
	let u = f * f * (vec2<f32>(3.0, 3.0) - 2.0 * f);
	let a = dot(sg_hash22(i), f);
	let b = dot(sg_hash22(i + vec2<f32>(1.0, 0.0)), f - vec2<f32>(1.0, 0.0));
	let c = dot(sg_hash22(i + vec2<f32>(0.0, 1.0)), f - vec2<f32>(0.0, 1.0));
	let d = dot(sg_hash22(i + vec2<f32>(1.0, 1.0)), f - vec2<f32>(1.0, 1.0));
	return clamp(mix(mix(a, b, u.x), mix(c, d, u.x), u.y) * 0.5 + 0.5, 0.0, 1.0);
}

`)
	}
	if g.needNoise2DSimplex {
		b.WriteString(`fn sg_simplex_grad2(p: vec2<f32>) -> vec2<f32> {
	let h = vec2<f32>(dot(p, vec2<f32>(127.1, 311.7)), dot(p, vec2<f32>(269.5, 183.3)));
	return fract(sin(h) * 43758.5453123) * 2.0 - vec2<f32>(1.0, 1.0);
}

fn sg_noise2d_simplex(p: vec2<f32>) -> f32 {
	let k1 = 0.366025404;
	let k2 = 0.211324865;
	let i = floor(p + vec2<f32>((p.x + p.y) * k1));
	let a = p - i + vec2<f32>((i.x + i.y) * k2);
	var o = vec2<f32>(0.0, 1.0);
	if (a.x > a.y) {
		o = vec2<f32>(1.0, 0.0);
	}
	let b = a - o + vec2<f32>(k2, k2);
	let c = a - vec2<f32>(1.0, 1.0) + vec2<f32>(2.0 * k2, 2.0 * k2);
	let h = max(vec3<f32>(0.5, 0.5, 0.5) - vec3<f32>(dot(a, a), dot(b, b), dot(c, c)), vec3<f32>(0.0, 0.0, 0.0));
	let h4 = h * h * h * h;
	let n = vec3<f32>(
		dot(a, sg_simplex_grad2(i)),
		dot(b, sg_simplex_grad2(i + o)),
		dot(c, sg_simplex_grad2(i + vec2<f32>(1.0, 1.0))),
	);
	return clamp(dot(h4, n) * 35.0 * 0.5 + 0.5, 0.0, 1.0);
}

`)
	}
	if g.needNoise3DValue {
		b.WriteString(`fn sg_hash31(p: vec3<f32>) -> f32 {
	let h = dot(p, vec3<f32>(127.1, 311.7, 74.7));
	return fract(sin(h) * 43758.5453123);
}

fn sg_noise3d_value(p: vec3<f32>) -> f32 {
	let i = floor(p);
	let f = fract(p);
	let u = f * f * (vec3<f32>(3.0, 3.0, 3.0) - 2.0 * f);
	let n000 = sg_hash31(i + vec3<f32>(0.0, 0.0, 0.0));
	let n100 = sg_hash31(i + vec3<f32>(1.0, 0.0, 0.0));
	let n010 = sg_hash31(i + vec3<f32>(0.0, 1.0, 0.0));
	let n110 = sg_hash31(i + vec3<f32>(1.0, 1.0, 0.0));
	let n001 = sg_hash31(i + vec3<f32>(0.0, 0.0, 1.0));
	let n101 = sg_hash31(i + vec3<f32>(1.0, 0.0, 1.0));
	let n011 = sg_hash31(i + vec3<f32>(0.0, 1.0, 1.0));
	let n111 = sg_hash31(i + vec3<f32>(1.0, 1.0, 1.0));
	let nx00 = mix(n000, n100, u.x);
	let nx10 = mix(n010, n110, u.x);
	let nx01 = mix(n001, n101, u.x);
	let nx11 = mix(n011, n111, u.x);
	return mix(mix(nx00, nx10, u.y), mix(nx01, nx11, u.y), u.z);
}

`)
	}
	if g.needNoise3DGradient {
		b.WriteString(`fn sg_hash33(p: vec3<f32>) -> vec3<f32> {
	let h = vec3<f32>(
		dot(p, vec3<f32>(127.1, 311.7, 74.7)),
		dot(p, vec3<f32>(269.5, 183.3, 246.1)),
		dot(p, vec3<f32>(113.5, 271.9, 124.6)),
	);
	return fract(sin(h) * 43758.5453123) * 2.0 - vec3<f32>(1.0, 1.0, 1.0);
}

fn sg_noise3d_gradient(p: vec3<f32>) -> f32 {
	let i = floor(p);
	let f = fract(p);
	let u = f * f * (vec3<f32>(3.0, 3.0, 3.0) - 2.0 * f);
	let n000 = dot(sg_hash33(i + vec3<f32>(0.0, 0.0, 0.0)), f - vec3<f32>(0.0, 0.0, 0.0));
	let n100 = dot(sg_hash33(i + vec3<f32>(1.0, 0.0, 0.0)), f - vec3<f32>(1.0, 0.0, 0.0));
	let n010 = dot(sg_hash33(i + vec3<f32>(0.0, 1.0, 0.0)), f - vec3<f32>(0.0, 1.0, 0.0));
	let n110 = dot(sg_hash33(i + vec3<f32>(1.0, 1.0, 0.0)), f - vec3<f32>(1.0, 1.0, 0.0));
	let n001 = dot(sg_hash33(i + vec3<f32>(0.0, 0.0, 1.0)), f - vec3<f32>(0.0, 0.0, 1.0));
	let n101 = dot(sg_hash33(i + vec3<f32>(1.0, 0.0, 1.0)), f - vec3<f32>(1.0, 0.0, 1.0));
	let n011 = dot(sg_hash33(i + vec3<f32>(0.0, 1.0, 1.0)), f - vec3<f32>(0.0, 1.0, 1.0));
	let n111 = dot(sg_hash33(i + vec3<f32>(1.0, 1.0, 1.0)), f - vec3<f32>(1.0, 1.0, 1.0));
	let nx00 = mix(n000, n100, u.x);
	let nx10 = mix(n010, n110, u.x);
	let nx01 = mix(n001, n101, u.x);
	let nx11 = mix(n011, n111, u.x);
	return clamp(mix(mix(nx00, nx10, u.y), mix(nx01, nx11, u.y), u.z) * 0.5 + 0.5, 0.0, 1.0);
}

`)
	}
	emitFBM2D := func(fnName, noiseFn string) {
		fmt.Fprintf(b, `fn %s(p: vec2<f32>, octaves: i32, lacunarity: f32, gain: f32) -> f32 {
	var sum: f32 = 0.0;
	var amp: f32 = 0.5;
	var norm: f32 = 0.0;
	var pos = p;
	let g = max(gain, 0.0);
	for (var i: i32 = 0; i < 8; i = i + 1) {
		if (i >= octaves) {
			break;
		}
		sum = sum + amp * %s(pos);
		norm = norm + abs(amp);
		pos = pos * lacunarity;
		amp = amp * g;
	}
	return sum / max(norm, 1e-5);
}

`, fnName, noiseFn)
	}
	emitFBM3D := func(fnName, noiseFn string) {
		fmt.Fprintf(b, `fn %s(p: vec3<f32>, octaves: i32, lacunarity: f32, gain: f32) -> f32 {
	var sum: f32 = 0.0;
	var amp: f32 = 0.5;
	var norm: f32 = 0.0;
	var pos = p;
	let g = max(gain, 0.0);
	for (var i: i32 = 0; i < 8; i = i + 1) {
		if (i >= octaves) {
			break;
		}
		sum = sum + amp * %s(pos);
		norm = norm + abs(amp);
		pos = pos * lacunarity;
		amp = amp * g;
	}
	return sum / max(norm, 1e-5);
}

`, fnName, noiseFn)
	}
	if g.needFBM2DValue {
		emitFBM2D("sg_fbm2d_value", "sg_noise2d_value")
	}
	if g.needFBM2DGradient {
		emitFBM2D("sg_fbm2d_gradient", "sg_noise2d_gradient")
	}
	if g.needFBM2DSimplex {
		emitFBM2D("sg_fbm2d_simplex", "sg_noise2d_simplex")
	}
	if g.needFBM3DValue {
		emitFBM3D("sg_fbm3d_value", "sg_noise3d_value")
	}
	if g.needFBM3DGradient {
		emitFBM3D("sg_fbm3d_gradient", "sg_noise3d_gradient")
	}
}

func (g *sgCodegen) emitSafeMathHelpers(b *strings.Builder) {
	if g.needSafeDiv[1] {
		b.WriteString(`fn sg_safe_div1(a: f32, b: f32) -> f32 {
	if (abs(b) <= 1e-6) {
		return 0.0;
	}
	return a / b;
}

`)
	}
	if g.needSafeDiv[2] {
		b.WriteString(`fn sg_safe_div2(a: vec2<f32>, b: vec2<f32>) -> vec2<f32> {
	return vec2<f32>(sg_safe_div1(a.x, b.x), sg_safe_div1(a.y, b.y));
}

`)
	}
	if g.needSafeDiv[3] {
		b.WriteString(`fn sg_safe_div3(a: vec3<f32>, b: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(sg_safe_div1(a.x, b.x), sg_safe_div1(a.y, b.y), sg_safe_div1(a.z, b.z));
}

`)
	}
	if g.needSafeDiv[4] {
		b.WriteString(`fn sg_safe_div4(a: vec4<f32>, b: vec4<f32>) -> vec4<f32> {
	return vec4<f32>(sg_safe_div1(a.x, b.x), sg_safe_div1(a.y, b.y), sg_safe_div1(a.z, b.z), sg_safe_div1(a.w, b.w));
}

`)
	}
	if g.needSafeMod[1] {
		b.WriteString(`fn sg_safe_mod1(a: f32, b: f32) -> f32 {
	if (abs(b) <= 1e-6) {
		return 0.0;
	}
	return a - b * floor(a / b);
}

`)
	}
	if g.needSafeMod[2] {
		b.WriteString(`fn sg_safe_mod2(a: vec2<f32>, b: vec2<f32>) -> vec2<f32> {
	return vec2<f32>(sg_safe_mod1(a.x, b.x), sg_safe_mod1(a.y, b.y));
}

`)
	}
	if g.needSafeMod[3] {
		b.WriteString(`fn sg_safe_mod3(a: vec3<f32>, b: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(sg_safe_mod1(a.x, b.x), sg_safe_mod1(a.y, b.y), sg_safe_mod1(a.z, b.z));
}

`)
	}
	if g.needSafeMod[4] {
		b.WriteString(`fn sg_safe_mod4(a: vec4<f32>, b: vec4<f32>) -> vec4<f32> {
	return vec4<f32>(sg_safe_mod1(a.x, b.x), sg_safe_mod1(a.y, b.y), sg_safe_mod1(a.z, b.z), sg_safe_mod1(a.w, b.w));
}

`)
	}
	if g.needSafePow[1] {
		b.WriteString(`fn sg_safe_pow1(a: f32, b: f32) -> f32 {
	if (a <= 0.0) {
		if (b == 0.0) {
			return 1.0;
		}
		return 0.0;
	}
	return pow(a, b);
}

`)
	}
	if g.needSafePow[2] {
		b.WriteString(`fn sg_safe_pow2(a: vec2<f32>, b: vec2<f32>) -> vec2<f32> {
	return vec2<f32>(sg_safe_pow1(a.x, b.x), sg_safe_pow1(a.y, b.y));
}

`)
	}
	if g.needSafePow[3] {
		b.WriteString(`fn sg_safe_pow3(a: vec3<f32>, b: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(sg_safe_pow1(a.x, b.x), sg_safe_pow1(a.y, b.y), sg_safe_pow1(a.z, b.z));
}

`)
	}
	if g.needSafePow[4] {
		b.WriteString(`fn sg_safe_pow4(a: vec4<f32>, b: vec4<f32>) -> vec4<f32> {
	return vec4<f32>(sg_safe_pow1(a.x, b.x), sg_safe_pow1(a.y, b.y), sg_safe_pow1(a.z, b.z), sg_safe_pow1(a.w, b.w));
}

`)
	}
	if g.needSafeSmoothstep[1] {
		b.WriteString(`fn sg_safe_smoothstep1(e0: f32, e1: f32, x: f32) -> f32 {
	let d = e1 - e0;
	if (abs(d) <= 1e-6) {
		return select(0.0, 1.0, x >= e0);
	}
	let t = clamp((x - e0) / d, 0.0, 1.0);
	return t * t * (3.0 - 2.0 * t);
}

`)
	}
	if g.needSafeSmoothstep[2] {
		b.WriteString(`fn sg_safe_smoothstep2(e0: vec2<f32>, e1: vec2<f32>, x: vec2<f32>) -> vec2<f32> {
	return vec2<f32>(sg_safe_smoothstep1(e0.x, e1.x, x.x), sg_safe_smoothstep1(e0.y, e1.y, x.y));
}

`)
	}
	if g.needSafeSmoothstep[3] {
		b.WriteString(`fn sg_safe_smoothstep3(e0: vec3<f32>, e1: vec3<f32>, x: vec3<f32>) -> vec3<f32> {
	return vec3<f32>(sg_safe_smoothstep1(e0.x, e1.x, x.x), sg_safe_smoothstep1(e0.y, e1.y, x.y), sg_safe_smoothstep1(e0.z, e1.z, x.z));
}

`)
	}
	if g.needSafeSmoothstep[4] {
		b.WriteString(`fn sg_safe_smoothstep4(e0: vec4<f32>, e1: vec4<f32>, x: vec4<f32>) -> vec4<f32> {
	return vec4<f32>(sg_safe_smoothstep1(e0.x, e1.x, x.x), sg_safe_smoothstep1(e0.y, e1.y, x.y), sg_safe_smoothstep1(e0.z, e1.z, x.z), sg_safe_smoothstep1(e0.w, e1.w, x.w));
}

`)
	}
}

const sgStandalonePBRHelpersWGSL = `fn sg_pbr_pow5(x: f32) -> f32 {
	let c = clamp(x, 0.0, 1.0);
	let c2 = c * c;
	return c2 * c2 * c;
}

fn sg_pbr_hemisphere_ambient(n: vec3<f32>, v: vec3<f32>, sky_color: vec3<f32>, ground_color: vec3<f32>, base_color: vec3<f32>, metallic: f32, roughness: f32, ao: f32, clearcoat: f32, cc_roughness: f32) -> vec3<f32> {
	let ndv = max(dot(n, v), 1e-4);
	let f0 = mix(vec3<f32>(0.04, 0.04, 0.04), base_color, metallic);
	let f_max = max(vec3<f32>(1.0 - roughness, 1.0 - roughness, 1.0 - roughness), f0);
	let f_amb = f0 + (f_max - f0) * sg_pbr_pow5(1.0 - ndv);
	let sky_t = clamp(n.y * 0.5 + 0.5, 0.0, 1.0);
	let amb_env = mix(ground_color, sky_color, sky_t);
	let amb_diff = (vec3<f32>(1.0, 1.0, 1.0) - f_amb) * (1.0 - metallic) * base_color * amb_env;
	let refl = reflect(-v, n);
	let refl_t = clamp(refl.y * 0.5 + 0.5, 0.0, 1.0);
	let refl_env = mix(ground_color, sky_color, mix(refl_t, 0.5, roughness * roughness));
	let amb_spec = refl_env * f_amb * (1.0 - 0.5 * roughness);
	var amb = (amb_diff + amb_spec) * ao;
	let cc = clamp(clearcoat, 0.0, 1.0);
	if (cc > 0.0) {
		let f_cc = 0.04 + (1.0 - 0.04) * sg_pbr_pow5(1.0 - ndv);
		let cc_env = mix(ground_color, sky_color, mix(refl_t, 0.5, cc_roughness * cc_roughness));
		amb = amb * (1.0 - cc * f_cc) + cc_env * (cc * f_cc * (1.0 - 0.5 * cc_roughness) * ao);
	}
	return amb;
}

fn sg_tonemap_srgb(linear_rgb: vec3<f32>) -> vec3<f32> {
	let c = max(linear_rgb, vec3<f32>(0.0, 0.0, 0.0));
	let mapped = c / (c + vec3<f32>(1.0, 1.0, 1.0));
	return pow(clamp(mapped, vec3<f32>(0.0, 0.0, 0.0), vec3<f32>(1.0, 1.0, 1.0)), vec3<f32>(1.0 / 2.2, 1.0 / 2.2, 1.0 / 2.2));
}
`

func (g *sgCodegen) emitVertexStage(b *strings.Builder) {
	needFragObjPos := g.ag.fragUsesObjectPos || g.ag.fragUsesGeneratedUV
	b.WriteString("struct SGVertexIn {\n")
	b.WriteString("\t@location(0) pos: vec3<f32>,\n")
	b.WriteString("\t@location(1) normal: vec3<f32>,\n")
	b.WriteString("\t@location(2) uv: vec2<f32>,\n")
	if g.opts.VertexColors {
		b.WriteString("\t@location(3) color: vec4<f32>,\n")
	}
	if g.opts.ExtraVertexAttributes {
		for i := range g.c.VertexAttributes {
			fmt.Fprintf(b, "\t@location(%d) attr_%d: vec4<f32>,\n", 4+i, i)
		}
	}
	b.WriteString("}\n\n")

	b.WriteString("struct SGVertexOut {\n")
	b.WriteString("\t@builtin(position) clip_pos: vec4<f32>,\n")
	b.WriteString("\t@location(0) world_pos: vec3<f32>,\n")
	b.WriteString("\t@location(1) world_normal: vec3<f32>,\n")
	b.WriteString("\t@location(2) uv: vec2<f32>,\n")
	nextLoc := 3
	if g.opts.VertexColors {
		fmt.Fprintf(b, "\t@location(%d) color: vec4<f32>,\n", nextLoc)
		nextLoc++
	}
	if needFragObjPos {
		fmt.Fprintf(b, "\t@location(%d) object_pos: vec3<f32>,\n", nextLoc)
		nextLoc++
	}
	if g.opts.ExtraVertexAttributes {
		for i, name := range g.c.VertexAttributes {
			if g.ag.fragVertexAttrs[name] {
				fmt.Fprintf(b, "\t@location(%d) attr_%d: vec4<f32>,\n", nextLoc, i)
				nextLoc++
			}
		}
	}
	b.WriteString("}\n\n")

	b.WriteString("@vertex\nfn vs_main(in: SGVertexIn) -> SGVertexOut {\n")
	modelExpr := "sg_params.sg_model"
	normMatExpr := "sg_params.sg_normal_matrix"
	if g.opts.UseDrawBuffer {
		modelExpr = "sg_draw.model"
		normMatExpr = "sg_draw.normal_matrix"
	}
	fmt.Fprintf(b, "\tlet sg_base_world = (%s * vec4<f32>(in.pos, 1.0)).xyz;\n", modelExpr)
	fmt.Fprintf(b, "\tlet sg_base_wnorm = sg_safe_norm3((%s * vec4<f32>(in.normal, 0.0)).xyz);\n", normMatExpr)
	b.WriteString("\tlet sg_stage_objpos = in.pos;\n")
	b.WriteString("\tlet sg_stage_uv = in.uv;\n")
	if g.opts.VertexColors {
		b.WriteString("\tlet sg_stage_vcolor = in.color;\n")
	} else {
		b.WriteString("\tlet sg_stage_vcolor = vec4<f32>(1.0, 1.0, 1.0, 1.0);\n")
	}

	varNames := make(map[string]string, len(g.ag.vertexNodes))
	for i, id := range g.ag.vertexNodes {
		vname := fmt.Sprintf("sg_v%d", i)
		varNames[id] = vname
		g.emitNodeExpr(b, id, vname, varNames, true)
	}

	offsetExpr := g.resolveSocketExpr(g.ag.outputID, SocketVertexOffset, SocketVec3, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
	fmt.Fprintf(b, "\tlet sg_voffset = %s;\n", offsetExpr)
	if g.ag.offsetSpace == ShaderSpaceWorld {
		b.WriteString("\tlet sg_final_world = sg_base_world + sg_voffset;\n")
	} else {
		fmt.Fprintf(b, "\tlet sg_final_world = (%s * vec4<f32>(in.pos + sg_voffset, 1.0)).xyz;\n", modelExpr)
	}
	b.WriteString("\tvar out: SGVertexOut;\n")
	b.WriteString("\tout.clip_pos = camera.view_proj * vec4<f32>(sg_final_world, 1.0);\n")
	b.WriteString("\tout.world_pos = sg_final_world;\n")
	b.WriteString("\tout.world_normal = sg_base_wnorm;\n")
	b.WriteString("\tout.uv = in.uv;\n")
	if g.opts.VertexColors {
		b.WriteString("\tout.color = in.color;\n")
	}
	if needFragObjPos {
		b.WriteString("\tout.object_pos = in.pos;\n")
	}
	if g.opts.ExtraVertexAttributes {
		for i, name := range g.c.VertexAttributes {
			if g.ag.fragVertexAttrs[name] {
				fmt.Fprintf(b, "\tout.attr_%d = in.attr_%d;\n", i, i)
			}
		}
	}
	b.WriteString("\treturn out;\n}\n\n")
}

func (g *sgCodegen) emitFragmentStage(b *strings.Builder) {
	needFragObjPos := g.ag.fragUsesObjectPos || g.ag.fragUsesGeneratedUV
	b.WriteString("@fragment\nfn fs_main(in: SGVertexOut, @builtin(front_facing) front_facing: bool) -> @location(0) vec4<f32> {\n")
	b.WriteString("\tlet sg_base_world = in.world_pos;\n")
	b.WriteString("\tvar sg_base_wnorm = sg_safe_norm3(in.world_normal);\n")
	b.WriteString("\tif (sg_params.sg_builtin.w > 0.5 && !front_facing) {\n")
	b.WriteString("\t\tsg_base_wnorm = -sg_base_wnorm;\n")
	b.WriteString("\t}\n")
	if needFragObjPos {
		b.WriteString("\tlet sg_stage_objpos = in.object_pos;\n")
	}
	b.WriteString("\tlet sg_stage_uv = in.uv;\n")
	if g.opts.VertexColors {
		b.WriteString("\tlet sg_stage_vcolor = in.color;\n")
	} else {
		b.WriteString("\tlet sg_stage_vcolor = vec4<f32>(1.0, 1.0, 1.0, 1.0);\n")
	}

	// Emit all fragment graph nodes in deterministic topological order (strictly uniform control flow before any discard).
	varNames := make(map[string]string, len(g.ag.fragmentNodes))
	for i, id := range g.ag.fragmentNodes {
		vname := fmt.Sprintf("sg_f%d", i)
		varNames[id] = vname
		g.emitNodeExpr(b, id, vname, varNames, false)
	}

	if g.c.OutputMode == ShaderOutputUnlit {
		g.emitUnlitOutput(b, varNames)
		return
	}
	g.emitPBROutput(b, varNames)
}

func (g *sgCodegen) emitUnlitOutput(b *strings.Builder, varNames map[string]string) {
	colorExpr, colorType := g.resolveColorOrVec3(g.ag.outputID, SocketColorOut, "vec3<f32>(1.0, 1.0, 1.0)", varNames)
	var opacityDefault = "1.0"
	if colorType == SocketColor {
		// If color socket is RGBA Color and opacity is unconnected, use its alpha channel.
		rawColor := g.resolveRawEdgeExpr(g.ag.outputID, SocketColorOut, varNames)
		opacityDefault = fmt.Sprintf("(%s).a", rawColor)
	}
	opacityExpr := g.resolveSocketExpr(g.ag.outputID, SocketOpacity, SocketFloat, opacityDefault, varNames)

	fmt.Fprintf(b, "\tlet sg_out_rgb_raw = %s;\n", colorExpr)
	fmt.Fprintf(b, "\tlet sg_out_alpha_raw = clamp(%s, 0.0, 1.0);\n", opacityExpr)
	b.WriteString("\tif (sg_params.sg_builtin.z > 0.5 && sg_params.sg_builtin.z < 1.5 && sg_out_alpha_raw < sg_params.sg_builtin.y) {\n")
	b.WriteString("\t\tdiscard;\n")
	b.WriteString("\t}\n")

	b.WriteString("\tvar sg_rgb = sg_out_rgb_raw;\n")
	if g.opts.UseFogBuffer {
		b.WriteString("\tsg_rgb = apply_fog(sg_rgb, fog_camera_pos(sg_base_world), sg_base_world, fog);\n")
	} else if g.opts.InlineFog {
		b.WriteString("\tsg_rgb = apply_fog(sg_rgb, fog_camera_pos(sg_base_world), sg_base_world, sg_params.sg_fog);\n")
	}
	if !g.opts.LinearOutput {
		b.WriteString("\tsg_rgb = linear_to_srgb(sg_rgb);\n")
	}
	b.WriteString("\tvar sg_out_a: f32 = 1.0;\n")
	b.WriteString("\tif (sg_params.sg_builtin.z > 1.5) {\n")
	b.WriteString("\t\tsg_out_a = sg_out_alpha_raw;\n")
	b.WriteString("\t}\n")
	b.WriteString("\treturn vec4<f32>(sg_rgb, sg_out_a);\n}\n")
}

func (g *sgCodegen) emitPBROutput(b *strings.Builder, varNames map[string]string) {
	albedoExpr, albedoType := g.resolveColorOrVec3(g.ag.outputID, SocketAlbedo, "vec3<f32>(1.0, 1.0, 1.0)", varNames)
	opacityDefault := "1.0"
	if albedoType == SocketColor {
		rawAlbedo := g.resolveRawEdgeExpr(g.ag.outputID, SocketAlbedo, varNames)
		opacityDefault = fmt.Sprintf("(%s).a", rawAlbedo)
	}
	metallicExpr := g.resolveSocketExpr(g.ag.outputID, SocketMetallic, SocketFloat, "0.0", varNames)
	roughnessExpr := g.resolveSocketExpr(g.ag.outputID, SocketRoughness, SocketFloat, "0.5", varNames)
	normalExpr := g.resolveSocketExpr(g.ag.outputID, SocketNormal, SocketVec3, "sg_base_wnorm", varNames)
	emissiveExpr, _ := g.resolveColorOrVec3(g.ag.outputID, SocketEmissive, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
	opacityExpr := g.resolveSocketExpr(g.ag.outputID, SocketOpacity, SocketFloat, opacityDefault, varNames)
	clearcoatExpr := g.resolveSocketExpr(g.ag.outputID, SocketClearcoat, SocketFloat, "0.0", varNames)
	ccRoughExpr := g.resolveSocketExpr(g.ag.outputID, SocketClearcoatRoughness, SocketFloat, "0.1", varNames)
	aoExpr := g.resolveSocketExpr(g.ag.outputID, SocketAO, SocketFloat, "1.0", varNames)

	fmt.Fprintf(b, "\tlet sg_albedo = max(%s, vec3<f32>(0.0, 0.0, 0.0));\n", albedoExpr)
	fmt.Fprintf(b, "\tlet sg_metallic = clamp(%s, 0.0, 1.0);\n", metallicExpr)
	fmt.Fprintf(b, "\tlet sg_roughness = clamp(%s, 0.045, 1.0);\n", roughnessExpr)
	fmt.Fprintf(b, "\tlet sg_normal = sg_safe_norm3(%s);\n", normalExpr)
	fmt.Fprintf(b, "\tlet sg_emissive = max(%s, vec3<f32>(0.0, 0.0, 0.0));\n", emissiveExpr)
	fmt.Fprintf(b, "\tlet sg_opacity = clamp(%s, 0.0, 1.0);\n", opacityExpr)
	fmt.Fprintf(b, "\tlet sg_clearcoat = clamp(%s, 0.0, 1.0);\n", clearcoatExpr)
	fmt.Fprintf(b, "\tlet sg_cc_roughness = clamp(%s, 0.045, 1.0);\n", ccRoughExpr)
	fmt.Fprintf(b, "\tlet sg_ao = clamp(%s, 0.0, 1.0);\n", aoExpr)

	b.WriteString("\tif (sg_params.sg_builtin.z > 0.5 && sg_params.sg_builtin.z < 1.5 && sg_opacity < sg_params.sg_builtin.y) {\n")
	b.WriteString("\t\tdiscard;\n")
	b.WriteString("\t}\n")

	b.WriteString("\tlet sg_view_dir = sg_safe_norm3(camera.eye.xyz - sg_base_world * camera.eye.w);\n")

	// Shadow visibility (directional shadow map or CSM).
	switch {
	case g.opts.UseShadowMap:
		b.WriteString("\tlet sg_shadow_vis = sample_directional_shadow(sg_base_world, sg_base_wnorm);\n")
	case g.opts.UseCSM:
		b.WriteString("\tlet sg_shadow_vis = sample_csm_shadow(sg_base_world, sg_base_wnorm);\n")
	default:
		b.WriteString("\tlet sg_shadow_vis: f32 = 1.0;\n")
	}

	drawLayerExpr := "1u"
	if g.opts.UseDrawBuffer {
		drawLayerExpr = "sg_draw.visibility.x"
	}

	// Direct + ambient lighting.
	if g.opts.UseLightRig {
		if g.opts.ClusteredLights || g.opts.ClusteredFallback {
			fmt.Fprintf(b, "\tvar sg_lit = shade_pbr_clustered_clearcoat_layered_spots(sg_base_world, sg_normal, sg_base_wnorm, sg_view_dir, sg_albedo, sg_metallic, sg_roughness, sg_clearcoat, sg_cc_roughness, sg_shadow_vis, 1.0, vec4<f32>(1.0, 1.0, 1.0, 1.0), in.clip_pos, %s, sg_ao);\n", drawLayerExpr)
		} else {
			fmt.Fprintf(b, "\tvar sg_lit = shade_pbr_clearcoat_layered_spots(sg_base_world, sg_normal, sg_base_wnorm, sg_view_dir, sg_albedo, sg_metallic, sg_roughness, sg_clearcoat, sg_cc_roughness, sg_shadow_vis, 1.0, vec4<f32>(1.0, 1.0, 1.0, 1.0), %s, sg_ao);\n", drawLayerExpr)
		}
	} else {
		// Standalone PBR light (matches DefaultMaterialLight and MaterialWGSL).
		if g.opts.UseShadowMap {
			b.WriteString("\tvar sg_key_l = normalize(vec3<f32>(0.45, 0.72, 0.53));\n")
			b.WriteString("\tif (dot(shadow.to_light.xyz, shadow.to_light.xyz) > 1e-12) {\n")
			b.WriteString("\t\tsg_key_l = normalize(shadow.to_light.xyz);\n")
			b.WriteString("\t}\n")
		} else if g.opts.UseCSM {
			b.WriteString("\tvar sg_key_l = normalize(vec3<f32>(0.45, 0.72, 0.53));\n")
			b.WriteString("\tif (dot(csm.light_dir.xyz, csm.light_dir.xyz) > 1e-12) {\n")
			b.WriteString("\t\tsg_key_l = normalize(-csm.light_dir.xyz);\n")
			b.WriteString("\t}\n")
		} else {
			b.WriteString("\tlet sg_key_l = normalize(vec3<f32>(0.45, 0.72, 0.53));\n")
		}
		b.WriteString("\tlet sg_key_color = vec3<f32>(2.6, 2.5, 2.35);\n")
		b.WriteString("\tlet sg_ndl = max(dot(sg_normal, sg_key_l), 0.0);\n")
		b.WriteString("\tlet sg_direct = pbr_brdf_clearcoat(sg_normal, sg_base_wnorm, sg_view_dir, sg_key_l, sg_albedo, sg_metallic, sg_roughness, sg_clearcoat, sg_cc_roughness) * sg_key_color * (sg_ndl * sg_shadow_vis);\n")
		if g.opts.UseIBL || g.opts.UseProbeIBL {
			b.WriteString("\tvar sg_lit = sg_direct;\n")
		} else {
			b.WriteString("\tlet sg_amb = sg_pbr_hemisphere_ambient(sg_normal, sg_view_dir, vec3<f32>(0.34, 0.42, 0.54), vec3<f32>(0.14, 0.12, 0.10), sg_albedo, sg_metallic, sg_roughness, sg_ao, sg_clearcoat, sg_cc_roughness);\n")
			b.WriteString("\tvar sg_lit = sg_direct + sg_amb;\n")
		}
	}

	// IBL contribution.
	if g.opts.UseIBL {
		b.WriteString("\tsg_lit = sg_lit + evaluate_ibl_clearcoat(sg_normal, sg_view_dir, sg_albedo, sg_metallic, sg_roughness, sg_ao, sg_clearcoat, sg_cc_roughness);\n")
	} else if g.opts.UseProbeIBL {
		b.WriteString("\tsg_lit = sg_lit + evaluate_probe_ibl_clearcoat(sg_base_world, sg_normal, sg_base_wnorm, sg_view_dir, sg_albedo, sg_metallic, sg_roughness, sg_ao, sg_clearcoat, sg_cc_roughness);\n")
	}

	// Emissive + Fog.
	b.WriteString("\tsg_lit = sg_lit + sg_emissive;\n")
	if g.opts.UseFogBuffer {
		b.WriteString("\tsg_lit = apply_fog(sg_lit, fog_camera_pos(sg_base_world), sg_base_world, fog);\n")
	} else if g.opts.InlineFog {
		b.WriteString("\tsg_lit = apply_fog(sg_lit, fog_camera_pos(sg_base_world), sg_base_world, sg_params.sg_fog);\n")
	}

	// Final display encoding.
	if g.opts.LinearOutput {
		b.WriteString("\tlet sg_final_rgb = sg_lit;\n")
	} else if g.opts.UseLightRig || g.opts.UseIBL || g.opts.UseProbeIBL {
		b.WriteString("\tlet sg_final_rgb = linear_to_srgb(sg_lit);\n")
	} else {
		b.WriteString("\tlet sg_final_rgb = sg_tonemap_srgb(sg_lit);\n")
	}

	b.WriteString("\tvar sg_out_a: f32 = 1.0;\n")
	b.WriteString("\tif (sg_params.sg_builtin.z > 1.5) {\n")
	b.WriteString("\t\tsg_out_a = sg_opacity;\n")
	b.WriteString("\t}\n")
	b.WriteString("\treturn vec4<f32>(sg_final_rgb, sg_out_a);\n}\n")
}

func (g *sgCodegen) emitNodeExpr(b *strings.Builder, id, vname string, varNames map[string]string, isVertex bool) {
	n := g.ag.nodesByID[id]
	prim := g.ag.nodePrimaryType[id]

	// Resource parameter nodes bind directly to WGSL globals; no local let binding needed.
	if n.Kind == NodeParam {
		p := g.ag.paramsByName[n.Param]
		if p.Type == SocketTexture2D || p.Type == SocketSampler {
			return
		}
		switch p.Type {
		case SocketVec3:
			fmt.Fprintf(b, "\tlet %s = sg_params.p_%s.xyz;\n", vname, p.Name)
		case SocketBool:
			fmt.Fprintf(b, "\tlet %s = (sg_params.p_%s != 0u);\n", vname, p.Name)
		default:
			fmt.Fprintf(b, "\tlet %s = sg_params.p_%s;\n", vname, p.Name)
		}
		return
	}

	var expr string
	switch n.Kind {
	case NodeConstFloat:
		expr = wgslF32(n.Value[0])
	case NodeConstVec2:
		expr = fmt.Sprintf("vec2<f32>(%s, %s)", wgslF32(n.Value[0]), wgslF32(n.Value[1]))
	case NodeConstVec3:
		expr = fmt.Sprintf("vec3<f32>(%s, %s, %s)", wgslF32(n.Value[0]), wgslF32(n.Value[1]), wgslF32(n.Value[2]))
	case NodeConstVec4, NodeConstColor:
		expr = fmt.Sprintf("vec4<f32>(%s, %s, %s, %s)", wgslF32(n.Value[0]), wgslF32(n.Value[1]), wgslF32(n.Value[2]), wgslF32(n.Value[3]))
	case NodeConstBool:
		if n.BoolValue != nil && *n.BoolValue {
			expr = "true"
		} else {
			expr = "false"
		}
	case NodeConstMat4:
		expr = wgslMat4Literal(n.Value)

	case NodeTime:
		expr = "sg_params.sg_builtin.x"
	case NodeObjectRandom:
		expr = "sg_params.sg_object_info.w"
	case NodeWorldPosition:
		expr = "sg_base_world"
	case NodeViewPosition:
		expr = "(camera.view * vec4<f32>(sg_base_world, 1.0)).xyz"
	case NodeObjectPosition:
		expr = "sg_stage_objpos"
	case NodeGeneratedUV:
		expr = "sg_generated_uv(sg_stage_objpos)"
	case NodeWorldNormal:
		expr = "sg_base_wnorm"
	case NodeViewNormal:
		expr = "sg_safe_norm3((camera.view * vec4<f32>(sg_base_wnorm, 0.0)).xyz)"
	case NodeUV:
		expr = "sg_stage_uv"
	case NodeVertexColor:
		expr = "sg_stage_vcolor"
	case NodeVertexAttribute:
		var rawVec4 string
		if g.opts.ExtraVertexAttributes {
			idx := g.ag.vertexAttrIndex[n.Attribute]
			rawVec4 = fmt.Sprintf("in.attr_%d", idx)
		} else {
			switch n.Attribute {
			case "COLOR_0", "color":
				rawVec4 = "sg_stage_vcolor"
			case "TEXCOORD_0", "uv", "UV", "UV0":
				rawVec4 = "vec4<f32>(sg_stage_uv, 0.0, 1.0)"
			case "TANGENT", "tangent":
				rawVec4 = "vec4<f32>(1.0, 0.0, 0.0, 1.0)"
			default:
				if strings.HasPrefix(n.Attribute, "COLOR_") {
					rawVec4 = "vec4<f32>(1.0, 1.0, 1.0, 1.0)"
				} else {
					rawVec4 = "vec4<f32>(0.0, 0.0, 0.0, 1.0)"
				}
			}
		}
		switch prim {
		case SocketFloat:
			expr = fmt.Sprintf("(%s).x", rawVec4)
		case SocketVec2:
			expr = fmt.Sprintf("(%s).xy", rawVec4)
		case SocketVec3:
			expr = fmt.Sprintf("(%s).xyz", rawVec4)
		default:
			expr = rawVec4
		}
	case NodeCameraPosition:
		expr = "camera.eye.xyz"
	case NodeViewDirection:
		expr = "sg_safe_norm3(camera.eye.xyz - sg_base_world * camera.eye.w)"
	case NodeFrontFacing:
		expr = "front_facing"

	case NodeAdd:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("(%s + %s)", a, bv)
	case NodeSub:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("(%s - %s)", a, bv)
	case NodeMul:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("(%s * %s)", a, bv)
	case NodeDiv:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("sg_safe_div%d(%s, %s)", prim.ComponentCount(), a, bv)
	case NodeMod:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("sg_safe_mod%d(%s, %s)", prim.ComponentCount(), a, bv)
	case NodeMin:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("min(%s, %s)", a, bv)
	case NodeMax:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("max(%s, %s)", a, bv)
	case NodePow:
		a, bv := g.binaryOperands(id, "a", "b", prim, varNames)
		expr = fmt.Sprintf("sg_safe_pow%d(%s, %s)", prim.ComponentCount(), a, bv)
	case NodeStep:
		e, x := g.binaryOperands(id, "edge", "x", prim, varNames)
		expr = fmt.Sprintf("step(%s, %s)", e, x)
	case NodeAtan2:
		y, x := g.binaryOperands(id, "y", "x", prim, varNames)
		expr = fmt.Sprintf("atan2(%s, %s)", y, x)

	case NodeAbs:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("abs(%s)", in)
	case NodeNegate:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("(-(%s))", in)
	case NodeSaturate:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("clamp(%s, %s, %s)", in, wgslZero(prim), wgslOne(prim))
	case NodeFloor:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("floor(%s)", in)
	case NodeCeil:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("ceil(%s)", in)
	case NodeFract:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("fract(%s)", in)
	case NodeSqrt:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("sqrt(max(%s, %s))", in, wgslZero(prim))
	case NodeExp:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("exp(%s)", in)
	case NodeLog:
		in := g.resolveSocketExpr(id, "in", prim, wgslOne(prim), varNames)
		expr = fmt.Sprintf("log(max(%s, %s))", in, wgslSplat(prim, "1e-6"))
	case NodeSign:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("sign(%s)", in)
	case NodeSin:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("sin(%s)", in)
	case NodeCos:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("cos(%s)", in)
	case NodeTan:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("tan(%s)", in)

	case NodeClamp:
		in := g.resolveNumericCoerced(id, "in", prim, varNames)
		lo := g.resolveNumericCoerced(id, "min", prim, varNames)
		hi := g.resolveNumericCoerced(id, "max", prim, varNames)
		expr = fmt.Sprintf("clamp(%s, %s, %s)", in, lo, hi)
	case NodeSmoothstep:
		e0 := g.resolveNumericCoerced(id, "edge0", prim, varNames)
		e1 := g.resolveNumericCoerced(id, "edge1", prim, varNames)
		x := g.resolveNumericCoerced(id, "x", prim, varNames)
		expr = fmt.Sprintf("sg_safe_smoothstep%d(%s, %s, %s)", prim.ComponentCount(), e0, e1, x)
	case NodeMix:
		a := g.resolveNumericCoerced(id, "a", prim, varNames)
		bv := g.resolveNumericCoerced(id, "b", prim, varNames)
		t := g.resolveNumericCoerced(id, "t", prim, varNames)
		expr = fmt.Sprintf("mix(%s, %s, %s)", a, bv, t)
	case NodeRemap:
		in := g.resolveNumericCoerced(id, "in", prim, varNames)
		inMin := g.resolveNumericCoerced(id, "inMin", prim, varNames)
		inMax := g.resolveNumericCoerced(id, "inMax", prim, varNames)
		outMin := g.resolveNumericCoerced(id, "outMin", prim, varNames)
		outMax := g.resolveNumericCoerced(id, "outMax", prim, varNames)
		tExpr := fmt.Sprintf("sg_safe_div%d((%s) - (%s), (%s) - (%s))", prim.ComponentCount(), in, inMin, inMax, inMin)
		if n.Clamp {
			tExpr = fmt.Sprintf("clamp(%s, %s, %s)", tExpr, wgslZero(prim), wgslOne(prim))
		}
		expr = fmt.Sprintf("(%s + %s * (%s - %s))", outMin, tExpr, outMax, outMin)

	case NodeSplit:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		expr = in

	case NodeCombine:
		x := g.resolveSocketExpr(id, "x", SocketFloat, "0.0", varNames)
		y := g.resolveSocketExpr(id, "y", SocketFloat, "0.0", varNames)
		z := g.resolveSocketExpr(id, "z", SocketFloat, "0.0", varNames)
		wDef := "0.0"
		if prim == SocketColor {
			wDef = "1.0"
		}
		w := g.resolveSocketExpr(id, "w", SocketFloat, wDef, varNames)
		_, hasXY := g.ag.incoming[id]["xy"]
		if !hasXY {
			_, hasXY = nodeInlineInput(n, "xy")
		}
		_, hasXYZ := g.ag.incoming[id]["xyz"]
		if !hasXYZ {
			_, hasXYZ = nodeInlineInput(n, "xyz")
		}
		switch prim {
		case SocketVec2:
			if hasXY {
				expr = g.resolveSocketExpr(id, "xy", SocketVec2, "vec2<f32>(0.0, 0.0)", varNames)
			} else {
				expr = fmt.Sprintf("vec2<f32>(%s, %s)", x, y)
			}
		case SocketVec3:
			if hasXYZ {
				expr = g.resolveSocketExpr(id, "xyz", SocketVec3, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
			} else if hasXY {
				xy := g.resolveSocketExpr(id, "xy", SocketVec2, "vec2<f32>(0.0, 0.0)", varNames)
				expr = fmt.Sprintf("vec3<f32>(%s, %s)", xy, z)
			} else {
				expr = fmt.Sprintf("vec3<f32>(%s, %s, %s)", x, y, z)
			}
		default: // Vec4, Color
			if hasXYZ {
				xyz := g.resolveSocketExpr(id, "xyz", SocketVec3, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
				expr = fmt.Sprintf("vec4<f32>(%s, %s)", xyz, w)
			} else if hasXY {
				xy := g.resolveSocketExpr(id, "xy", SocketVec2, "vec2<f32>(0.0, 0.0)", varNames)
				expr = fmt.Sprintf("vec4<f32>(%s, %s, %s)", xy, z, w)
			} else {
				expr = fmt.Sprintf("vec4<f32>(%s, %s, %s, %s)", x, y, z, w)
			}
		}

	case NodeSwizzle:
		inExpr := g.resolveRawEdgeExpr(id, "in", varNames)
		inType, _, _ := g.ag.inputEdgeType(id, "in")
		if inType == SocketFloat {
			expr = wgslSplat(prim, inExpr)
		} else {
			expr = fmt.Sprintf("(%s).%s", inExpr, n.Swizzle)
		}

	case NodeDot:
		inType, _, _ := g.ag.inputEdgeType(id, "a")
		a := g.resolveSocketExpr(id, "a", inType, wgslZero(inType), varNames)
		bv := g.resolveSocketExpr(id, "b", inType, wgslZero(inType), varNames)
		expr = fmt.Sprintf("dot(%s, %s)", a, bv)
	case NodeCross:
		a := g.resolveSocketExpr(id, "a", SocketVec3, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
		bv := g.resolveSocketExpr(id, "b", SocketVec3, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
		expr = fmt.Sprintf("cross(%s, %s)", a, bv)
	case NodeLength:
		inType, _, _ := g.ag.inputEdgeType(id, "in")
		in := g.resolveSocketExpr(id, "in", inType, wgslZero(inType), varNames)
		expr = fmt.Sprintf("length(%s)", in)
	case NodeDistance:
		inType, _, _ := g.ag.inputEdgeType(id, "a")
		a := g.resolveSocketExpr(id, "a", inType, wgslZero(inType), varNames)
		bv := g.resolveSocketExpr(id, "b", inType, wgslZero(inType), varNames)
		expr = fmt.Sprintf("distance(%s, %s)", a, bv)
	case NodeNormalize:
		in := g.resolveSocketExpr(id, "in", prim, wgslZero(prim), varNames)
		switch prim.ComponentCount() {
		case 2:
			expr = fmt.Sprintf("sg_safe_norm2(%s)", in)
		case 3:
			expr = fmt.Sprintf("sg_safe_norm3(%s)", in)
		default:
			expr = fmt.Sprintf("sg_safe_norm4(%s)", in)
		}
	case NodeReflect:
		iExpr := g.resolveSocketExpr(id, "i", prim, wgslZero(prim), varNames)
		nExpr := g.resolveSocketExpr(id, "n", prim, wgslZero(prim), varNames)
		expr = fmt.Sprintf("reflect(%s, %s)", iExpr, nExpr)
	case NodeTransformPoint:
		m := g.resolveRawEdgeExpr(id, "matrix", varNames)
		p := g.resolveSocketExpr(id, "point", SocketVec3, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
		expr = fmt.Sprintf("(%s * vec4<f32>(%s, 1.0)).xyz", m, p)
	case NodeTransformDir:
		m := g.resolveRawEdgeExpr(id, "matrix", varNames)
		d := g.resolveSocketExpr(id, "dir", SocketVec3, "vec3<f32>(0.0, 0.0, 0.0)", varNames)
		expr = fmt.Sprintf("(%s * vec4<f32>(%s, 0.0)).xyz", m, d)

	case NodeFresnel:
		nor := g.resolveSocketExpr(id, "normal", SocketVec3, "sg_base_wnorm", varNames)
		vd := g.resolveSocketExpr(id, "viewDir", SocketVec3, "sg_safe_norm3(camera.eye.xyz - sg_base_world * camera.eye.w)", varNames)
		pw := g.resolveSocketExpr(id, "power", SocketFloat, "5.0", varNames)
		bi := g.resolveSocketExpr(id, "bias", SocketFloat, "0.0", varNames)
		sc := g.resolveSocketExpr(id, "scale", SocketFloat, "1.0", varNames)
		expr = fmt.Sprintf("sg_fresnel(%s, %s, %s, %s, %s)", nor, vd, pw, bi, sc)

	case NodeNoise2D:
		uv := g.resolveSocketExpr(id, "uv", SocketVec2, "sg_stage_uv", varNames)
		sc := g.resolveSocketExpr(id, "scale", SocketFloat, "1.0", varNames)
		fn := "sg_noise2d_value"
		switch n.NoiseKind.Effective() {
		case NoiseGradient:
			fn = "sg_noise2d_gradient"
		case NoiseSimplex:
			fn = "sg_noise2d_simplex"
		}
		expr = fmt.Sprintf("%s((%s) * (%s))", fn, uv, sc)

	case NodeNoise3D:
		pos := g.resolveSocketExpr(id, "pos", SocketVec3, "sg_base_world", varNames)
		sc := g.resolveSocketExpr(id, "scale", SocketFloat, "1.0", varNames)
		fn := "sg_noise3d_value"
		if n.NoiseKind.Effective() == NoiseGradient {
			fn = "sg_noise3d_gradient"
		}
		expr = fmt.Sprintf("%s((%s) * (%s))", fn, pos, sc)

	case NodeFBM:
		oct := n.Octaves
		if oct <= 0 {
			oct = 4
		}
		sc := g.resolveSocketExpr(id, "scale", SocketFloat, "1.0", varNames)
		lac := g.resolveSocketExpr(id, "lacunarity", SocketFloat, "2.0", varNames)
		gain := g.resolveSocketExpr(id, "gain", SocketFloat, "0.5", varNames)
		if prim == SocketVec3 {
			fn := "sg_fbm3d_value"
			if n.NoiseKind.Effective() == NoiseGradient {
				fn = "sg_fbm3d_gradient"
			}
			pos := g.resolveSocketExpr(id, "pos", SocketVec3, "sg_base_world", varNames)
			expr = fmt.Sprintf("%s((%s) * (%s), %d, %s, %s)", fn, pos, sc, oct, lac, gain)
		} else {
			fn := "sg_fbm2d_value"
			switch n.NoiseKind.Effective() {
			case NoiseGradient:
				fn = "sg_fbm2d_gradient"
			case NoiseSimplex:
				fn = "sg_fbm2d_simplex"
			}
			pos := g.resolveSocketExpr(id, "pos", SocketVec2, "sg_stage_uv", varNames)
			expr = fmt.Sprintf("%s((%s) * (%s), %d, %s, %s)", fn, pos, sc, oct, lac, gain)
		}

	case NodeSampleTexture2D:
		texName, sampName := g.resolveTexSampNames(id)
		uv := g.resolveSocketExpr(id, "uv", SocketVec2, "sg_stage_uv", varNames)
		_, hasLOD := g.ag.incoming[id]["lod"]
		if !hasLOD {
			_, hasLOD = nodeInlineInput(n, "lod")
		}
		if isVertex || hasLOD {
			lod := g.resolveSocketExpr(id, "lod", SocketFloat, "0.0", varNames)
			expr = fmt.Sprintf("textureSampleLevel(%s, %s, %s, %s)", texName, sampName, uv, lod)
		} else {
			expr = fmt.Sprintf("textureSample(%s, %s, %s)", texName, sampName, uv)
		}

	case NodeTriplanarSample:
		texName, sampName := g.resolveTexSampNames(id)
		wp := g.resolveSocketExpr(id, "worldPos", SocketVec3, "sg_base_world", varNames)
		wn := g.resolveSocketExpr(id, "worldNormal", SocketVec3, "sg_base_wnorm", varNames)
		sc := g.resolveSocketExpr(id, "scale", SocketFloat, "1.0", varNames)
		sh := g.resolveSocketExpr(id, "sharpness", SocketFloat, "4.0", varNames)
		fmt.Fprintf(b, "\tlet %s_p = (%s) * (%s);\n", vname, wp, sc)
		fmt.Fprintf(b, "\tlet %s_w0 = pow(max(abs(sg_safe_norm3(%s)), vec3<f32>(1e-5, 1e-5, 1e-5)), vec3<f32>(max(%s, 0.001)));\n", vname, wn, sh)
		fmt.Fprintf(b, "\tlet %s_w = %s_w0 / max(%s_w0.x + %s_w0.y + %s_w0.z, 1e-5);\n", vname, vname, vname, vname, vname)
		if isVertex {
			fmt.Fprintf(b, "\tlet %s_x = textureSampleLevel(%s, %s, %s_p.zy, 0.0);\n", vname, texName, sampName, vname)
			fmt.Fprintf(b, "\tlet %s_y = textureSampleLevel(%s, %s, %s_p.xz, 0.0);\n", vname, texName, sampName, vname)
			fmt.Fprintf(b, "\tlet %s_z = textureSampleLevel(%s, %s, %s_p.xy, 0.0);\n", vname, texName, sampName, vname)
		} else {
			fmt.Fprintf(b, "\tlet %s_x = textureSample(%s, %s, %s_p.zy);\n", vname, texName, sampName, vname)
			fmt.Fprintf(b, "\tlet %s_y = textureSample(%s, %s, %s_p.xz);\n", vname, texName, sampName, vname)
			fmt.Fprintf(b, "\tlet %s_z = textureSample(%s, %s, %s_p.xy);\n", vname, texName, sampName, vname)
		}
		expr = fmt.Sprintf("(%s_x * %s_w.x + %s_y * %s_w.y + %s_z * %s_w.z)", vname, vname, vname, vname, vname, vname)

	case NodeUVTransform:
		uv := g.resolveSocketExpr(id, "uv", SocketVec2, "sg_stage_uv", varNames)
		off := g.resolveSocketExpr(id, "offset", SocketVec2, "vec2<f32>(0.0, 0.0)", varNames)
		sc := g.resolveSocketExpr(id, "scale", SocketVec2, "vec2<f32>(1.0, 1.0)", varNames)
		rot := g.resolveSocketExpr(id, "rotation", SocketFloat, "0.0", varNames)
		piv := g.resolveSocketExpr(id, "pivot", SocketVec2, "vec2<f32>(0.5, 0.5)", varNames)
		expr = fmt.Sprintf("sg_uv_transform(%s, %s, %s, %s, %s)", uv, off, sc, rot, piv)

	case NodeSelect:
		cond := g.resolveRawEdgeExpr(id, "cond", varNames)
		tVal := g.resolveRawEdgeExpr(id, "true", varNames)
		fVal := g.resolveRawEdgeExpr(id, "false", varNames)
		if prim == SocketMat4 {
			expr = fmt.Sprintf("mat4x4<f32>(select((%s)[0], (%s)[0], %s), select((%s)[1], (%s)[1], %s), select((%s)[2], (%s)[2], %s), select((%s)[3], (%s)[3], %s))",
				fVal, tVal, cond, fVal, tVal, cond, fVal, tVal, cond, fVal, tVal, cond)
		} else {
			// WGSL select(falseVal, trueVal, condition).
			expr = fmt.Sprintf("select(%s, %s, %s)", fVal, tVal, cond)
		}

	case NodeCompare:
		a := g.resolveRawEdgeExpr(id, "a", varNames)
		bv := g.resolveRawEdgeExpr(id, "b", varNames)
		expr = fmt.Sprintf("((%s) %s (%s))", a, n.CompareOp, bv)
	}

	fmt.Fprintf(b, "\tlet %s = %s;\n", vname, expr)
}

func (g *sgCodegen) resolveTexSampNames(nodeID string) (texName, sampName string) {
	inMap := g.ag.incoming[nodeID]
	te := inMap["texture"]
	texParam := g.ag.nodesByID[te.FromNode].Param
	texName = "sg_tex_" + texParam
	if se, ok := inMap["sampler"]; ok {
		sampParam := g.ag.nodesByID[se.FromNode].Param
		sampName = "sg_samp_" + sampParam
	} else {
		sampName = "sg_default_sampler"
	}
	return texName, sampName
}

func (g *sgCodegen) binaryOperands(nodeID, sockA, sockB string, target ShaderSocketType, varNames map[string]string) (string, string) {
	return g.resolveNumericCoerced(nodeID, sockA, target, varNames), g.resolveNumericCoerced(nodeID, sockB, target, varNames)
}

func (g *sgCodegen) resolveNumericCoerced(nodeID, sock string, target ShaderSocketType, varNames map[string]string) string {
	t, ok, _ := g.ag.inputEdgeType(nodeID, sock)
	if !ok {
		return wgslZero(target)
	}
	raw := g.resolveRawEdgeExpr(nodeID, sock, varNames)
	if t == SocketFloat && target != SocketFloat {
		return wgslSplat(target, raw)
	}
	return raw
}

func (g *sgCodegen) resolveColorOrVec3(nodeID, sock, fallback string, varNames map[string]string) (string, ShaderSocketType) {
	t, ok, _ := g.ag.inputEdgeType(nodeID, sock)
	if !ok {
		return fallback, SocketVec3
	}
	raw := g.resolveRawEdgeExpr(nodeID, sock, varNames)
	if t == SocketColor {
		return fmt.Sprintf("(%s).rgb", raw), SocketColor
	}
	return raw, SocketVec3
}

func (g *sgCodegen) resolveSocketExpr(nodeID, sock string, want ShaderSocketType, fallback string, varNames map[string]string) string {
	_, ok, _ := g.ag.inputEdgeType(nodeID, sock)
	if !ok {
		return fallback
	}
	return g.resolveRawEdgeExpr(nodeID, sock, varNames)
}

func (g *sgCodegen) resolveRawEdgeExpr(nodeID, sock string, varNames map[string]string) string {
	n := g.ag.nodesByID[nodeID]
	canon := canonicalInputSocket(n.Kind, sock)
	if inMap := g.ag.incoming[nodeID]; inMap != nil {
		if e, ok := inMap[canon]; ok {
			srcVar := varNames[e.FromNode]
			switch e.FromSocket {
			case SocketOut, "rgba", "color":
				return srcVar
			default:
				return fmt.Sprintf("(%s).%s", srcVar, e.FromSocket)
			}
		}
	}
	if vals, ok := nodeInlineInput(n, canon); ok {
		return wgslFloatSliceLiteral(vals)
	}
	return "0.0"
}

func wgslFloatSliceLiteral(vals []float32) string {
	switch len(vals) {
	case 1:
		return wgslF32(vals[0])
	case 2:
		return fmt.Sprintf("vec2<f32>(%s, %s)", wgslF32(vals[0]), wgslF32(vals[1]))
	case 3:
		return fmt.Sprintf("vec3<f32>(%s, %s, %s)", wgslF32(vals[0]), wgslF32(vals[1]), wgslF32(vals[2]))
	case 4:
		return fmt.Sprintf("vec4<f32>(%s, %s, %s, %s)", wgslF32(vals[0]), wgslF32(vals[1]), wgslF32(vals[2]), wgslF32(vals[3]))
	default:
		return "0.0"
	}
}

func wgslMat4Literal(v []float32) string {
	var b strings.Builder
	b.WriteString("mat4x4<f32>(")
	for col := range 4 {
		if col > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "vec4<f32>(%s, %s, %s, %s)",
			wgslF32(v[col*4+0]), wgslF32(v[col*4+1]), wgslF32(v[col*4+2]), wgslF32(v[col*4+3]))
	}
	b.WriteString(")")
	return b.String()
}

func wgslF32(v float32) string {
	if v == 0 {
		v = 0 // normalize -0
	}
	s := strconv.FormatFloat(float64(v), 'g', 7, 32)
	if !strings.ContainsAny(s, ".eE") {
		s += ".0"
	}
	return s
}

func wgslZero(t ShaderSocketType) string {
	return wgslSplat(t, "0.0")
}

func wgslOne(t ShaderSocketType) string {
	return wgslSplat(t, "1.0")
}

func wgslSplat(t ShaderSocketType, scalarExpr string) string {
	switch t {
	case SocketFloat:
		return scalarExpr
	case SocketVec2:
		return fmt.Sprintf("vec2<f32>(%s)", scalarExpr)
	case SocketVec3:
		return fmt.Sprintf("vec3<f32>(%s)", scalarExpr)
	case SocketVec4, SocketColor:
		return fmt.Sprintf("vec4<f32>(%s)", scalarExpr)
	default:
		return scalarExpr
	}
}

func shaderGraphLabel(name, suffix string) string {
	if name == "" {
		return "render3d.shadergraph." + suffix
	}
	return "render3d.shadergraph." + name + "." + suffix
}
