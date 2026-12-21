package scenemodel

import (
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"maps"
	"math"
	pathpkg "path"
	"reflect"
	"regexp"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// ShaderParam is one typed uniform or texture value bound to a Material's custom shader (CustomShader.Params), derived from a material file's params block.
type ShaderParam struct {
	// Name is the shader uniform or texture binding name.
	Name string
	// Kind is the render3d parameter kind: ParamFloat, ParamVec2, ParamVec3, ParamVec4, ParamColor or ParamTexture.
	Kind render3d.ShaderParamKind
	// Float is the value when Kind is render3d.ParamFloat.
	Float float32
	// Vec2 is the value when Kind is render3d.ParamVec2.
	Vec2 math3d.Vec2
	// Vec3 is the value when Kind is render3d.ParamVec3.
	Vec3 math3d.Vec3
	// Vec4 is the value when Kind is render3d.ParamVec4.
	Vec4 math3d.Vec4
	// Color is the sRGB color value when Kind is render3d.ParamColor.
	Color core.Color
	// Texture is the resolved image or KTX2 texture when Kind is render3d.ParamTexture.
	Texture *Texture
	// SRGB decodes Texture's sRGB-encoded color to linear light when the shader samples it (params.texture colorSpace: srgb); otherwise the shader samples the stored values.
	SRGB bool
}

// CustomShader holds the custom shader source, language and typed parameters of a Material that names a .wgsl or .kage shader file. Its face culling and depth state come from the Material's DoubleSided, CullFront, DepthWrite and NoDepthTest, as for built-in materials.
type CustomShader struct {
	// Path is the project-relative slash-separated path of the shader file, such as "shaders/holo.kage", for debug labels and diagnostics.
	Path string
	// Language is render3d.ShaderWGSL for .wgsl files or render3d.ShaderKage for .kage files.
	Language render3d.ShaderLanguage
	// Source is the UTF-8 shader source read through ShaderResolver.
	Source string
	// ManualBindings reports whether a WGSL source declares @group(1) bindings itself rather than using render3d's auto-generated MaterialParams and texture declarations.
	ManualBindings bool
	// Params holds the typed parameter values in the deterministic ShaderParamDesc order (vec4, color, vec2, float, vec3, texture; sorted by name within each kind), guaranteed to satisfy render3d.ComputeUniformLayout on every backend.
	Params []ShaderParam
	// VertexInputs are the extra mesh vertex attributes a WGSL shader reads at @location(3) onward, in order, from the material file's vertexInputs (render3d.CustomShaderDesc.VertexInputs). Renderer uploads them per mesh from Part.Mesh (UV2s, LinearColors or Part.VertexColors, Custom) and Part.Skin.
	VertexInputs []render3d.VertexInput
}

// Clone returns a copy of s with its own Params slice so per-object edits do not mutate shared materials.
func (s *CustomShader) Clone() *CustomShader {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Params = slices.Clone(s.Params)
	cp.VertexInputs = slices.Clone(s.VertexInputs)
	return &cp
}

// ShaderParamDescs converts s.Params into the render3d.ShaderParamDesc slice passed to render3d.NewCustomMaterial, with each uniform parameter's value set as Default. Texture bindings are supplied separately via CustomMaterial.SetTexture.
func (s *CustomShader) ShaderParamDescs() []render3d.ShaderParamDesc {
	if s == nil || len(s.Params) == 0 {
		return nil
	}
	descs := make([]render3d.ShaderParamDesc, len(s.Params))
	for i, p := range s.Params {
		d := render3d.ShaderParamDesc{
			Name: p.Name,
			Kind: p.Kind,
		}
		switch p.Kind {
		case render3d.ParamFloat:
			d.Default = p.Float
		case render3d.ParamVec2:
			d.Default = p.Vec2
		case render3d.ParamVec3:
			d.Default = p.Vec3
		case render3d.ParamVec4:
			d.Default = p.Vec4
		case render3d.ParamColor:
			d.Default = p.Color
		}
		descs[i] = d
	}
	return descs
}

// compileCheckBindGroupLayout is a non-nil sentinel passed to render3d.CompileCheckDesc for CameraLayout and DrawLayout, which checks only whether those pointers are non-nil.
var compileCheckBindGroupLayout gpu.BindGroupLayout

// wgslGroup1Attr matches a @group(1) attribute in comment-stripped WGSL source.
var wgslGroup1Attr = regexp.MustCompile(`@\s*group\s*\(\s*1\s*\)`)

// wgslDeclaresMaterialGroup reports whether WGSL source src explicitly declares any @group(1) binding outside comments.
func wgslDeclaresMaterialGroup(src string) bool {
	return wgslGroup1Attr.MatchString(stripWGSLComments(src))
}

// stripWGSLComments replaces WGSL line and nested block comments with spaces while keeping newlines intact.
func stripWGSLComments(src string) string {
	b := []byte(src)
	depth := 0
	for i := 0; i < len(b); i++ {
		switch {
		case depth == 0 && b[i] == '/' && i+1 < len(b) && b[i+1] == '/':
			for i < len(b) && b[i] != '\n' {
				b[i] = ' '
				i++
			}
		case b[i] == '/' && i+1 < len(b) && b[i+1] == '*':
			depth++
			b[i], b[i+1] = ' ', ' '
			i++
		case depth > 0 && b[i] == '*' && i+1 < len(b) && b[i+1] == '/':
			depth--
			b[i], b[i+1] = ' ', ' '
			i++
		case depth > 0 && b[i] != '\n':
			b[i] = ' '
		}
	}
	return string(b)
}

func shaderLanguageForPath(path string) (render3d.ShaderLanguage, error) {
	switch strings.ToLower(pathpkg.Ext(path)) {
	case ".wgsl":
		return render3d.ShaderWGSL, nil
	case ".kage":
		return render3d.ShaderKage, nil
	default:
		return 0, fmt.Errorf("shader %q must have a .wgsl or .kage extension", path)
	}
}

func checkFiniteFloat32(kind, name string, vals ...float32) error {
	for _, v := range vals {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("params.%s.%s: value must be finite", kind, name)
		}
	}
	return nil
}

// buildCustomShaderParams converts resource.ShaderParams into the deterministic ShaderParam slice: vec4, color, vec2, float, vec3, then texture, sorted by name within each kind. Placing vec3 after float guarantees a 4-byte uniform never directly follows a vec3, which render3d.ComputeUniformLayout requires on every backend.
func buildCustomShaderParams(p resource.ShaderParams, loadTex func(texPath string, precision render3d.TexturePrecision) (*Texture, error)) ([]ShaderParam, error) {
	total := len(p.Vec4) + len(p.Colors) + len(p.Vec2) + len(p.Scalars) + len(p.Vec3) + len(p.Textures)
	if total == 0 {
		return nil, nil
	}
	owner := make(map[string]string, total)
	claim := func(kind, name string) error {
		if prev, dup := owner[name]; dup {
			return fmt.Errorf("params.%s.%s: duplicate shader parameter name (already in params.%s)", kind, name, prev)
		}
		owner[name] = kind
		return nil
	}

	out := make([]ShaderParam, 0, total)

	for _, name := range slices.Sorted(maps.Keys(p.Vec4)) {
		if err := claim("vec4", name); err != nil {
			return nil, err
		}
		v := p.Vec4[name]
		if err := checkFiniteFloat32("vec4", name, v[:]...); err != nil {
			return nil, err
		}
		out = append(out, ShaderParam{
			Name: name,
			Kind: render3d.ParamVec4,
			Vec4: math3d.Vec4{X: v[0], Y: v[1], Z: v[2], W: v[3]},
		})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Colors)) {
		if err := claim("color", name); err != nil {
			return nil, err
		}
		c, err := csscolor.Parse(p.Colors[name])
		if err != nil {
			return nil, fmt.Errorf("params.color.%s: %w", name, err)
		}
		out = append(out, ShaderParam{
			Name:  name,
			Kind:  render3d.ParamColor,
			Color: c,
		})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Vec2)) {
		if err := claim("vec2", name); err != nil {
			return nil, err
		}
		v := p.Vec2[name]
		if err := checkFiniteFloat32("vec2", name, v[:]...); err != nil {
			return nil, err
		}
		out = append(out, ShaderParam{
			Name: name,
			Kind: render3d.ParamVec2,
			Vec2: math3d.Vec2{X: v[0], Y: v[1]},
		})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Scalars)) {
		if err := claim("float", name); err != nil {
			return nil, err
		}
		v := p.Scalars[name]
		if err := checkFiniteFloat32("float", name, v); err != nil {
			return nil, err
		}
		out = append(out, ShaderParam{
			Name:  name,
			Kind:  render3d.ParamFloat,
			Float: v,
		})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Vec3)) {
		if err := claim("vec3", name); err != nil {
			return nil, err
		}
		v := p.Vec3[name]
		if err := checkFiniteFloat32("vec3", name, v[:]...); err != nil {
			return nil, err
		}
		out = append(out, ShaderParam{
			Name: name,
			Kind: render3d.ParamVec3,
			Vec3: math3d.Vec3{X: v[0], Y: v[1], Z: v[2]},
		})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Textures)) {
		if err := claim("texture", name); err != nil {
			return nil, err
		}
		texPath := p.Textures[name].Path
		var precision render3d.TexturePrecision
		switch v := p.TexturePrecision[name]; v {
		case "":
		case resource.TexturePrecisionHalf:
			precision = render3d.TexturePrecisionHalf
		case resource.TexturePrecisionFloat:
			precision = render3d.TexturePrecisionFloat
		default:
			return nil, fmt.Errorf("params.texturePrecision.%s %q: want %s or %s", name, v, resource.TexturePrecisionHalf, resource.TexturePrecisionFloat)
		}
		tex, err := loadTex(texPath, precision)
		if err != nil {
			return nil, fmt.Errorf("params.texture.%s %q: %w", name, texPath, err)
		}
		out = append(out, ShaderParam{
			Name:    name,
			Kind:    render3d.ParamTexture,
			Texture: tex,
			SRGB:    p.Textures[name].ColorSpace == resource.TextureColorSpaceSRGB,
		})
	}
	return out, nil
}

// customShaderFromFile resolves rm.Shader and rm.Params onto m, validating and compile-checking the shader during Build so errors report as *sceneformat.FieldError values pointing at the object's material field.
func (b *builder) customShaderFromFile(rm *resource.Material, m *Material, opts render3d.SamplerOptions, mips, explicitFilter bool) error {
	lang, err := shaderLanguageForPath(rm.Shader)
	if err != nil {
		return err
	}
	sr, ok := b.models.(ShaderResolver)
	if !ok {
		return fmt.Errorf("shader %q requires a ModelResolver that is also a ShaderResolver", rm.Shader)
	}
	raw, err := sr.Shader(rm.Shader)
	if err != nil {
		return fmt.Errorf("shader %q: %w", rm.Shader, err)
	}
	params, err := buildCustomShaderParams(rm.Params, func(texPath string, precision render3d.TexturePrecision) (*Texture, error) {
		return b.cachedFileTexture(fileTexKey{path: texPath, sampler: opts, mipmaps: mips, explicitFilter: explicitFilter, precision: precision})
	})
	if err != nil {
		return err
	}

	var inputs []render3d.VertexInput
	for i, name := range rm.VertexInputs {
		in, err := render3d.ParseVertexInput(name)
		if err != nil {
			return fmt.Errorf("vertexInputs[%d]: %w", i, err)
		}
		inputs = append(inputs, in)
	}

	source := string(raw)
	cs := &CustomShader{
		Path:           rm.Shader,
		Language:       lang,
		Source:         source,
		ManualBindings: lang == render3d.ShaderWGSL && wgslDeclaresMaterialGroup(source),
		Params:         params,
		VertexInputs:   inputs,
	}
	m.Shader = cs
	desc := customShaderDescFromMaterial(cs.Path, m, &compileCheckBindGroupLayout, &compileCheckBindGroupLayout, gpu.FrontCCW, gpu.FormatUndefined, gpu.FormatDepth24Plus, 1, false)
	if customShaderUsesScene(cs) {
		// A shader that calls the scene include is checked with the include for both kinds of clustered light bindings and, when it calls scene_decals, with the decals a renderer with lit decals gives it, so a name that clashes with the include's declarations fails here rather than in NewRenderer.
		for _, v := range []struct{ fallback, litDecals bool }{{false, false}, {true, false}, {false, true}} {
			if v.litDecals && !customShaderCallsSceneDecals(cs) {
				continue
			}
			check := desc
			withCustomScene(&check, cs, &compileCheckBindGroupLayout, v.fallback, v.litDecals)
			if err := render3d.CompileCheckDesc(check); err != nil {
				return fmt.Errorf("shader %q: %w", rm.Shader, err)
			}
		}
		return nil
	}
	// A shader that calls scene_decals is checked as it compiles without lit decals and, for the shader alone, as it compiles with them, so a name that clashes with the decal declarations fails here rather than in NewRenderer.
	stub, lit := desc, desc
	lines := withCustomSceneDecals(&stub, cs, nil)
	if err := customSceneDecalsErr(render3d.CompileCheckDesc(stub), lines); err != nil {
		return fmt.Errorf("shader %q: %w", rm.Shader, err)
	}
	if customShaderCallsSceneDecals(cs) {
		lines = withCustomSceneDecals(&lit, cs, &compileCheckBindGroupLayout)
		if err := customSceneDecalsErr(render3d.CompileCheckDesc(lit), lines); err != nil {
			return fmt.Errorf("shader %q: %w", rm.Shader, err)
		}
	}
	return nil
}

func customShaderDescFromMaterial(
	label string,
	m *Material,
	camLayout, drawLayout *gpu.BindGroupLayout,
	frontFace gpu.FrontFace,
	colorFormat, depthFormat gpu.TextureFormat,
	sampleCount int,
	retained bool,
) render3d.CustomShaderDesc {
	cs := m.Shader
	cull, depth := pipelineState(int(DrawPipeline(*m)), depthFormat)
	blend := gpu.BlendOpaque()
	if m.AlphaMode == render3d.AlphaBlend {
		blend = gpu.BlendAlpha()
		if s := m.Blend.blendState(); s != nil {
			blend = s
		}
	}
	return render3d.CustomShaderDesc{
		Label:          label,
		Language:       cs.Language,
		Source:         cs.Source,
		Params:         cs.ShaderParamDescs(),
		VertexInputs:   cs.VertexInputs,
		CameraLayout:   camLayout,
		Frame:          true,
		DrawLayout:     drawLayout,
		ManualBindings: cs.ManualBindings,
		Blend:          blend,
		Cull:           cull,
		FrontFace:      frontFace,
		DepthWrite:     &depth.DepthWrite,
		DepthCompare:   depth.DepthCompare,
		ColorFormat:    colorFormat,
		DepthFormat:    depthFormat,
		SampleCount:    sampleCount,
		Retained:       retained,
		RenderState:    m.RenderState.Clone(),
	}
}

// customShaderKeyHash computes a deterministic SHA-256 content hash of a custom shader Material's shader source, language, parameter values, texture keys and pipeline render state, so two materials share a render3d.CustomMaterial if and only if they are identical.
func customShaderKeyHash(m *Material) [32]byte {
	if m == nil {
		return [32]byte{}
	}
	if m.Shader == nil {
		if m.ShaderGraph != nil {
			return hashNodeShader(m.ShaderGraph)
		}
		return [32]byte{}
	}
	cs := m.Shader
	h := sha256.New()
	var buf [8]byte
	writeU32 := func(v uint32) {
		binary.LittleEndian.PutUint32(buf[:4], v)
		h.Write(buf[:4])
	}
	writeU64 := func(v uint64) {
		binary.LittleEndian.PutUint64(buf[:8], v)
		h.Write(buf[:8])
	}
	writeF32 := func(v float32) {
		writeU32(math.Float32bits(v))
	}
	writeStr := func(s string) {
		writeU32(uint32(len(s)))
		h.Write([]byte(s))
	}
	writeBool := func(b bool) {
		if b {
			h.Write([]byte{1})
		} else {
			h.Write([]byte{0})
		}
	}

	writeU32(uint32(cs.Language))
	writeStr(cs.Source)
	writeBool(cs.ManualBindings)
	writeU32(uint32(m.AlphaMode))
	writeU32(DrawPipeline(*m))
	if !m.RenderState.IsZero() {
		rs := &m.RenderState
		writeBool(true)
		writeU32(uint32(rs.EffectiveColorWriteMask()))
		writeU32(uint32(rs.BlendPreset))
		if rs.Blend != nil {
			writeBool(true)
			writeU32(uint32(rs.Blend.Color.SrcFactor))
			writeU32(uint32(rs.Blend.Color.DstFactor))
			writeU32(uint32(rs.Blend.Color.Operation))
			writeU32(uint32(rs.Blend.Alpha.SrcFactor))
			writeU32(uint32(rs.Blend.Alpha.DstFactor))
			writeU32(uint32(rs.Blend.Alpha.Operation))
		} else {
			writeBool(false)
		}
		writeBool(rs.HasBlendConstant)
		for _, c := range rs.BlendConstant {
			writeF32(c)
		}
		writeU32(uint32(rs.DepthCompare))
		if rs.DepthWrite != nil {
			writeBool(true)
			writeBool(*rs.DepthWrite)
		} else {
			writeBool(false)
		}
		writeU32(uint32(rs.DepthBias))
		writeF32(rs.DepthBiasSlopeScale)
		writeF32(rs.DepthBiasClamp)
		for _, f := range [2]gpu.StencilFaceState{rs.Stencil.Front, rs.Stencil.Back} {
			writeU32(uint32(f.Compare))
			writeU32(uint32(f.FailOp))
			writeU32(uint32(f.DepthFailOp))
			writeU32(uint32(f.PassOp))
		}
		writeU32(rs.Stencil.ReadMask)
		writeU32(rs.Stencil.WriteMask)
		writeU32(rs.Stencil.Reference)
	}
	// Written only when set, so materials without a blend mode keep the hash they had before Material.Blend.
	if m.Blend != MaterialBlendNormal {
		writeU32(uint32(m.Blend))
	}

	// Written only when declared, so materials without vertex inputs keep the hash they had before CustomShader.VertexInputs.
	if len(cs.VertexInputs) > 0 {
		writeStr("vertexInputs")
		writeU32(uint32(len(cs.VertexInputs)))
		for _, in := range cs.VertexInputs {
			writeStr(in.String())
		}
	}

	writeU32(uint32(len(cs.Params)))
	for _, p := range cs.Params {
		writeStr(p.Name)
		writeU32(uint32(p.Kind))
		switch p.Kind {
		case render3d.ParamFloat:
			writeF32(p.Float)
		case render3d.ParamVec2:
			writeF32(p.Vec2.X)
			writeF32(p.Vec2.Y)
		case render3d.ParamVec3:
			writeF32(p.Vec3.X)
			writeF32(p.Vec3.Y)
			writeF32(p.Vec3.Z)
		case render3d.ParamVec4:
			writeF32(p.Vec4.X)
			writeF32(p.Vec4.Y)
			writeF32(p.Vec4.Z)
			writeF32(p.Vec4.W)
		case render3d.ParamColor:
			writeBool(p.Color == core.Transparent)
			r, g, b, a := p.Color.Components()
			writeU64(math.Float64bits(r))
			writeU64(math.Float64bits(g))
			writeU64(math.Float64bits(b))
			writeU64(math.Float64bits(a))
		case render3d.ParamTexture:
			if p.Texture == nil {
				h.Write([]byte{0})
			} else if p.Texture.key.valid {
				h.Write([]byte{1})
				tk := p.Texture.key
				writeStr(tk.modelPath)
				if tk.modelPath == "" && tk.doc != nil {
					writeU64(uint64(reflect.ValueOf(tk.doc).Pointer()))
				} else {
					writeU64(0)
				}
				writeU32(uint32(tk.image))
				writeU32(uint32(tk.sampler))
				writeStr(tk.file.path)
				writeStr(tk.file.sampler.Label)
				writeU32(uint32(tk.file.sampler.MinFilter))
				writeU32(uint32(tk.file.sampler.MagFilter))
				writeU32(uint32(tk.file.sampler.MipmapFilter))
				writeU32(uint32(tk.file.sampler.AddressU))
				writeU32(uint32(tk.file.sampler.AddressV))
				writeU32(uint32(tk.file.sampler.AddressW))
				writeU32(uint32(tk.file.sampler.MaxAnisotropy))
				writeBool(tk.file.sampler.Retained)
				writeBool(tk.file.mipmaps)
				writeBool(tk.file.explicitFilter)
				writeU32(uint32(tk.file.precision))
			} else {
				h.Write([]byte{2})
				writeU64(uint64(reflect.ValueOf(p.Texture).Pointer()))
			}
			// Written only when set, so materials without an sRGB texture keep the hash they had before ShaderParam.SRGB.
			if p.SRGB {
				h.Write([]byte{3})
			}
		}
	}

	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}
