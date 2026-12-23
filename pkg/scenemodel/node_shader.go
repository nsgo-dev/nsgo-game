package scenemodel

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"maps"
	"math"
	"reflect"
	"slices"

	"github.com/nsgo-dev/nsgo-game/internal/csscolor"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// NodeShaderParam is one typed parameter override bound to a Material's declarative shader graph (NodeShader.Params), derived from a material file's params block.
type NodeShaderParam struct {
	// Name is the declared ShaderParam name in NodeShader.Graph.
	Name string
	// Type is the declared render3d.ShaderSocketType of the parameter.
	Type render3d.ShaderSocketType
	// Float is the value when Type is render3d.SocketFloat.
	Float float32
	// Vec2 is the value when Type is render3d.SocketVec2.
	Vec2 math3d.Vec2
	// Vec3 is the value when Type is render3d.SocketVec3.
	Vec3 math3d.Vec3
	// Vec4 is the value when Type is render3d.SocketVec4.
	Vec4 math3d.Vec4
	// Color is the sRGB color value when Type is render3d.SocketColor.
	Color core.Color
	// Bool is the value when Type is render3d.SocketBool.
	Bool bool
	// Texture is the resolved image or KTX2 texture when Type is render3d.SocketTexture2D.
	Texture *Texture
	// SRGB decodes Texture's sRGB-encoded color to linear light when the shader samples it (params.texture colorSpace: srgb).
	SRGB bool
}

// NodeShader holds the validated render3d.ShaderGraph and typed parameter overrides of a Material that names a *.shadergraph.yaml file.
type NodeShader struct {
	// Path is the project-relative slash-separated path of the *.shadergraph.yaml file, for debug labels and diagnostics.
	Path string
	// Graph is the validated render3d.ShaderGraph loaded from Path.
	Graph *render3d.ShaderGraph
	// Params holds the typed parameter overrides from the material file's params block, in deterministic sorted order by name.
	Params []NodeShaderParam
}

// Clone returns a copy of s with its own Params slice so per-object edits do not mutate shared materials.
func (s *NodeShader) Clone() *NodeShader {
	if s == nil {
		return nil
	}
	cp := *s
	cp.Params = slices.Clone(s.Params)
	return &cp
}

func (b *builder) resolveShaderGraph(path string) (*render3d.ShaderGraph, error) {
	if sgr, ok := b.models.(ShaderGraphResolver); ok {
		return sgr.ShaderGraph(path)
	}
	if sr, ok := b.models.(ShaderResolver); ok {
		raw, err := sr.Shader(path)
		if err != nil {
			return nil, err
		}
		return render3d.ParseShaderGraph(raw)
	}
	if br, ok := b.models.(BytesResolver); ok {
		raw, err := br.Bytes(path)
		if err != nil {
			return nil, err
		}
		return render3d.ParseShaderGraph(raw)
	}
	return nil, fmt.Errorf("shaderGraph %q requires a ModelResolver that is also a ShaderGraphResolver, ShaderResolver, or BytesResolver", path)
}

// nodeShaderFromFile resolves rm.ShaderGraph and rm.Params onto m, validating the graph, checking parameter overrides against declared graph params, and compile-checking the shader during Build.
func (b *builder) nodeShaderFromFile(rm *resource.Material, m *Material, loadTex func(texPath string, precision render3d.TexturePrecision) (*Texture, error)) error {
	graph, err := b.resolveShaderGraph(rm.ShaderGraph)
	if err != nil {
		return fmt.Errorf("shaderGraph %q: %w", rm.ShaderGraph, err)
	}
	if err := graph.Validate(); err != nil {
		return fmt.Errorf("shaderGraph %q: %w", rm.ShaderGraph, err)
	}
	params, err := buildNodeShaderParams(graph, rm.Params, loadTex)
	if err != nil {
		return fmt.Errorf("shaderGraph %q: %w", rm.ShaderGraph, err)
	}
	compiled, err := graph.Compile()
	if err != nil {
		return fmt.Errorf("shaderGraph %q: %w", rm.ShaderGraph, err)
	}
	checkOpts := render3d.ShaderGraphCompileOptions{
		ExtraVertexAttributes: len(compiled.VertexAttributes) > 0,
	}
	if err := render3d.CompileCheckShaderGraph(graph, checkOpts); err != nil {
		return fmt.Errorf("shaderGraph %q: %w", rm.ShaderGraph, err)
	}

	alphaMode, err := graph.EffectiveAlphaMode()
	if err != nil {
		return fmt.Errorf("shaderGraph %q: %w", rm.ShaderGraph, err)
	}
	m.AlphaMode = alphaMode
	m.AlphaCutoff = graph.EffectiveAlphaCutoff()
	m.DoubleSided = graph.DoubleSided
	m.Unlit = graph.OutputMode.Effective() == render3d.ShaderOutputUnlit
	m.ShaderGraph = &NodeShader{
		Path:   rm.ShaderGraph,
		Graph:  graph,
		Params: params,
	}
	return nil
}

func buildNodeShaderParams(graph *render3d.ShaderGraph, p resource.ShaderParams, loadTex func(texPath string, precision render3d.TexturePrecision) (*Texture, error)) ([]NodeShaderParam, error) {
	total := len(p.Scalars) + len(p.Vec2) + len(p.Vec3) + len(p.Vec4) + len(p.Colors) + len(p.Bools) + len(p.Textures)
	if total == 0 {
		return nil, nil
	}
	declared := make(map[string]render3d.ShaderParam, len(graph.Params))
	for _, dp := range graph.Params {
		declared[dp.Name] = dp
	}
	checkBounds := func(kind string, dp render3d.ShaderParam, vals ...float32) error {
		for _, v := range vals {
			if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
				return fmt.Errorf("params.%s.%s: value must be finite", kind, dp.Name)
			}
			if dp.Min != nil && v < *dp.Min {
				return fmt.Errorf("params.%s.%s: value %v is below min %v", kind, dp.Name, v, *dp.Min)
			}
			if dp.Max != nil && v > *dp.Max {
				return fmt.Errorf("params.%s.%s: value %v exceeds max %v", kind, dp.Name, v, *dp.Max)
			}
		}
		return nil
	}
	lookup := func(kind, name string, want ...render3d.ShaderSocketType) (render3d.ShaderParam, error) {
		dp, ok := declared[name]
		if !ok {
			return render3d.ShaderParam{}, fmt.Errorf("params.%s.%s: shader graph does not declare parameter %q", kind, name, name)
		}
		if !slices.Contains(want, dp.Type) {
			return render3d.ShaderParam{}, fmt.Errorf("params.%s.%s: shader graph declares %q as %s, not %s", kind, name, name, dp.Type, kind)
		}
		return dp, nil
	}

	out := make([]NodeShaderParam, 0, total)
	for _, name := range slices.Sorted(maps.Keys(p.Scalars)) {
		dp, err := lookup("float", name, render3d.SocketFloat)
		if err != nil {
			return nil, err
		}
		v := p.Scalars[name]
		if err := checkBounds("float", dp, v); err != nil {
			return nil, err
		}
		out = append(out, NodeShaderParam{Name: name, Type: render3d.SocketFloat, Float: v})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Vec2)) {
		dp, err := lookup("vec2", name, render3d.SocketVec2)
		if err != nil {
			return nil, err
		}
		v := p.Vec2[name]
		if err := checkBounds("vec2", dp, v[:]...); err != nil {
			return nil, err
		}
		out = append(out, NodeShaderParam{Name: name, Type: render3d.SocketVec2, Vec2: math3d.Vec2{X: v[0], Y: v[1]}})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Vec3)) {
		dp, err := lookup("vec3", name, render3d.SocketVec3)
		if err != nil {
			return nil, err
		}
		v := p.Vec3[name]
		if err := checkBounds("vec3", dp, v[:]...); err != nil {
			return nil, err
		}
		out = append(out, NodeShaderParam{Name: name, Type: render3d.SocketVec3, Vec3: math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Vec4)) {
		dp, err := lookup("vec4", name, render3d.SocketVec4, render3d.SocketColor)
		if err != nil {
			return nil, err
		}
		v := p.Vec4[name]
		if err := checkBounds("vec4", dp, v[:]...); err != nil {
			return nil, err
		}
		out = append(out, NodeShaderParam{Name: name, Type: render3d.SocketVec4, Vec4: math3d.Vec4{X: v[0], Y: v[1], Z: v[2], W: v[3]}})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Colors)) {
		dp, err := lookup("color", name, render3d.SocketColor)
		if err != nil {
			return nil, err
		}
		c, err := csscolor.Parse(p.Colors[name])
		if err != nil {
			return nil, fmt.Errorf("params.color.%s: %w", name, err)
		}
		r, g, b, a := c.Components()
		if err := checkBounds("color", dp,
			render3d.SRGBToLinearChannel(float32(r)),
			render3d.SRGBToLinearChannel(float32(g)),
			render3d.SRGBToLinearChannel(float32(b)),
			float32(a),
		); err != nil {
			return nil, err
		}
		out = append(out, NodeShaderParam{Name: name, Type: render3d.SocketColor, Color: c})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Bools)) {
		if _, err := lookup("bool", name, render3d.SocketBool); err != nil {
			return nil, err
		}
		out = append(out, NodeShaderParam{Name: name, Type: render3d.SocketBool, Bool: p.Bools[name]})
	}
	for _, name := range slices.Sorted(maps.Keys(p.Textures)) {
		if _, err := lookup("texture", name, render3d.SocketTexture2D); err != nil {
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
			return nil, fmt.Errorf("params.texturePrecision.%s: unknown precision %q", name, v)
		}
		tex, err := loadTex(texPath, precision)
		if err != nil {
			return nil, fmt.Errorf("params.texture.%s: %w", name, err)
		}
		out = append(out, NodeShaderParam{
			Name:    name,
			Type:    render3d.SocketTexture2D,
			Texture: tex,
			SRGB:    p.Textures[name].ColorSpace == resource.TextureColorSpaceSRGB,
		})
	}
	slices.SortFunc(out, func(a, b NodeShaderParam) int {
		if a.Name < b.Name {
			return -1
		}
		if a.Name > b.Name {
			return 1
		}
		return 0
	})
	return out, nil
}

func hashNodeShader(ns *NodeShader) [32]byte {
	h := sha256.New()
	_, _ = h.Write([]byte(ns.Path))
	_, _ = h.Write([]byte{0})
	if ns.Graph != nil {
		if encoded, err := render3d.EncodeShaderGraph(ns.Graph); err == nil {
			_, _ = h.Write(encoded)
		}
	}
	var b [16]byte
	for _, p := range ns.Params {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(p.Name))
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(p.Type))
		switch p.Type {
		case render3d.SocketFloat:
			binary.LittleEndian.PutUint32(b[:4], math.Float32bits(p.Float))
			_, _ = h.Write(b[:4])
		case render3d.SocketVec2:
			binary.LittleEndian.PutUint32(b[:4], math.Float32bits(p.Vec2.X))
			binary.LittleEndian.PutUint32(b[4:8], math.Float32bits(p.Vec2.Y))
			_, _ = h.Write(b[:8])
		case render3d.SocketVec3:
			binary.LittleEndian.PutUint32(b[:4], math.Float32bits(p.Vec3.X))
			binary.LittleEndian.PutUint32(b[4:8], math.Float32bits(p.Vec3.Y))
			binary.LittleEndian.PutUint32(b[8:12], math.Float32bits(p.Vec3.Z))
			_, _ = h.Write(b[:12])
		case render3d.SocketVec4:
			binary.LittleEndian.PutUint32(b[:4], math.Float32bits(p.Vec4.X))
			binary.LittleEndian.PutUint32(b[4:8], math.Float32bits(p.Vec4.Y))
			binary.LittleEndian.PutUint32(b[8:12], math.Float32bits(p.Vec4.Z))
			binary.LittleEndian.PutUint32(b[12:16], math.Float32bits(p.Vec4.W))
			_, _ = h.Write(b[:16])
		case render3d.SocketColor:
			binary.LittleEndian.PutUint32(b[:4], uint32(p.Color))
			_, _ = h.Write(b[:4])
		case render3d.SocketBool:
			if p.Bool {
				_, _ = h.Write([]byte{1})
			} else {
				_, _ = h.Write([]byte{0})
			}
		case render3d.SocketTexture2D:
			if p.SRGB {
				_, _ = h.Write([]byte{1})
			} else {
				_, _ = h.Write([]byte{0})
			}
			if p.Texture == nil {
				_, _ = h.Write([]byte{0})
			} else if p.Texture.key.valid {
				_, _ = h.Write([]byte{1})
				tk := p.Texture.key
				_, _ = h.Write([]byte(tk.modelPath))
				_, _ = h.Write([]byte{0})
				_, _ = h.Write([]byte(tk.file.path))
				binary.LittleEndian.PutUint32(b[:4], uint32(tk.image))
				binary.LittleEndian.PutUint32(b[4:8], uint32(tk.sampler))
				binary.LittleEndian.PutUint32(b[8:12], uint32(tk.file.precision))
				_, _ = h.Write(b[:12])
			} else {
				_, _ = h.Write([]byte{2})
				binary.LittleEndian.PutUint64(b[:8], uint64(reflect.ValueOf(p.Texture).Pointer()))
				_, _ = h.Write(b[:8])
			}
		}
	}
	var sum [32]byte
	copy(sum[:], h.Sum(nil))
	return sum
}

// nodeMatVariantKey identifies one compiled render3d.NodeMaterial variant for a sharedMaterial.
type nodeMatVariantKey struct {
	format     gpu.TextureFormat
	samples    int
	colored    bool
	mirrored   bool
	lit        bool
	linearOut  bool
	shadowMode uint8 // 0=none, 1=dirShadow, 2=csm
}

func (r *Renderer) acquireNodeMaterial(obj string, key materialResKey, mat *Material, waiter handleRef, allowAsync bool) (uint32, bool, error) {
	ns := mat.ShaderGraph
	group, err := r.bindMaterial(&sharedMaterial{})
	if err != nil {
		return 0, false, fmt.Errorf("scenemodel: object %q node material %q default group: %w", obj, ns.Path, err)
	}

	var bindings []customTexBinding
	rollback := func(retErr error) (uint32, bool, error) {
		_ = group.Close()
		for _, ct := range bindings {
			if ct.tex != nil {
				r.releaseTexture(ct.tex)
			}
			if ct.sampler != nil {
				r.releaseSampler(ct.sampler)
			}
		}
		return 0, false, retErr
	}

	pendingCount := 0
	var pendingTex []*sharedTexture
	pendingSeen := make(map[*sharedTexture]bool)
	for _, p := range ns.Params {
		if p.Type != render3d.SocketTexture2D || p.Texture == nil {
			continue
		}
		st, err := r.acquireTexture(obj, p.Texture, p.SRGB, 0, allowAsync)
		if err != nil {
			return rollback(err)
		}
		// NodeMaterial uses its own default sampler for SocketTexture2D params unless a SocketSampler param is explicitly bound.
		bindings = append(bindings, customTexBinding{name: p.Name, tex: st})
		if st.state != resReady {
			pendingCount++
			if !pendingSeen[st] {
				pendingSeen[st] = true
				pendingTex = append(pendingTex, st)
			}
		}
	}

	slot := r.allocMatSlot()
	sm := &sharedMaterial{
		key:           key,
		slot:          slot,
		group:         group,
		nodeShader:    ns,
		nodeMats:      make(map[nodeMatVariantKey]*render3d.NodeMaterial),
		customTex:     bindings,
		customPending: pendingCount,
		refs:          1,
	}
	r.materials[slot] = sm
	r.matByKey[key] = slot

	if pendingCount > 0 {
		sm.state = resPending
		sm.waiters = append(sm.waiters, waiter)
		for _, st := range pendingTex {
			st.waiters = append(st.waiters, sm)
		}
		return slot, true, nil
	}

	sm.state = resReady
	return slot, false, nil
}

func (r *Renderer) nodeMatVariantKeyFor(sm *sharedMaterial, colored, mirrored bool) nodeMatVariantKey {
	ns := sm.nodeShader
	lit := r.shading == ShadingLit && ns.Graph.OutputMode.Effective() == render3d.ShaderOutputPBR
	var shadowMode uint8
	if lit {
		if r.csm != nil && r.dirShadowActive {
			shadowMode = 2
		} else if r.dirShadow != nil && r.dirShadowActive {
			shadowMode = 1
		}
	}
	linearOut := r.opts.LinearOutput
	if r.shading == ShadingLit && r.bloomPost != nil {
		linearOut = true
	}
	mirrored = mirrored && !ns.Graph.DoubleSided
	return nodeMatVariantKey{
		format:     r.colorFormatFor(r.shading),
		samples:    normalizedSampleCount(r.sampleCountFor(r.shading)),
		colored:    colored,
		mirrored:   mirrored,
		lit:        lit,
		linearOut:  linearOut,
		shadowMode: shadowMode,
	}
}

func (r *Renderer) nodeMaterialFor(sm *sharedMaterial, colored, mirrored, create bool) (*render3d.NodeMaterial, error) {
	if sm == nil || sm.nodeShader == nil || r.shading.auxiliary() {
		return nil, nil
	}
	key := r.nodeMatVariantKeyFor(sm, colored, mirrored)
	if nm := sm.nodeMats[key]; nm != nil {
		return nm, nil
	}
	if !create || sm.state != resReady {
		return nil, nil
	}
	ns := sm.nodeShader
	compiled, err := ns.Graph.Compile()
	if err != nil {
		return nil, err
	}
	depthFmt := r.opts.DepthFormat
	opts := render3d.NodeMaterialOptions{
		Label:                 ns.Path,
		CameraLayout:          r.cam.Layout(),
		InlineFog:             true,
		VertexColors:          key.colored,
		ExtraVertexAttributes: len(compiled.VertexAttributes) > 0,
		FrontFaceCW:           key.mirrored,
		LinearOutput:          key.linearOut,
		ColorFormat:           key.format,
		DepthFormat:           depthFmt,
		SampleCount:           key.samples,
		Retained:              r.opts.Retained,
	}
	if key.lit && r.clustered != nil {
		opts.LightLayout = r.clustered.Layout()
		if r.clustered.IsFallback() {
			opts.ClusteredFallback = true
		} else {
			opts.ClusteredLights = true
		}
		switch key.shadowMode {
		case 1:
			opts.ShadowLayout = r.dirShadow.Layout()
		case 2:
			opts.CSMLayout = r.csm.Layout()
		}
	}
	nm, err := render3d.NewNodeMaterial(nil, r.dev, ns.Graph, opts)
	if err != nil {
		return nil, err
	}
	for _, ct := range sm.customTex {
		if ct.tex == nil || ct.tex.gpu == nil {
			continue
		}
		if err := nm.SetTexture(ct.name, ct.tex.gpu); err != nil {
			_ = nm.Close()
			return nil, err
		}
	}
	if sm.nodeMats == nil {
		sm.nodeMats = make(map[nodeMatVariantKey]*render3d.NodeMaterial)
	}
	sm.nodeMats[key] = nm
	return nm, nil
}

func applyNodeShaderParams(nm *render3d.NodeMaterial, params []NodeShaderParam) {
	for _, p := range params {
		switch p.Type {
		case render3d.SocketFloat:
			_ = nm.SetFloat(p.Name, p.Float)
		case render3d.SocketVec2:
			_ = nm.SetVec2(p.Name, p.Vec2)
		case render3d.SocketVec3:
			_ = nm.SetVec3(p.Name, p.Vec3)
		case render3d.SocketVec4:
			_ = nm.SetVec4(p.Name, p.Vec4)
		case render3d.SocketColor:
			_ = nm.SetColor(p.Name, p.Color)
		case render3d.SocketBool:
			_ = nm.SetBool(p.Name, p.Bool)
		}
	}
}

func applyShaderParamsDocToNodeMaterial(nm *render3d.NodeMaterial, graph *render3d.ShaderGraph, sp *sceneformat.ShaderParamsDoc) error {
	if sp == nil || graph == nil {
		return nil
	}
	declared := make(map[string]struct{}, len(graph.Params))
	for _, dp := range graph.Params {
		declared[dp.Name] = struct{}{}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Float)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		if err := nm.SetFloat(name, sp.Float[name]); err != nil {
			return fmt.Errorf("shaderParams.float.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec2)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		v := sp.Vec2[name]
		if err := nm.SetVec2(name, math3d.Vec2{X: v[0], Y: v[1]}); err != nil {
			return fmt.Errorf("shaderParams.vec2.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec3)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		v := sp.Vec3[name]
		if err := nm.SetVec3(name, math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}); err != nil {
			return fmt.Errorf("shaderParams.vec3.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Vec4)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		v := sp.Vec4[name]
		if err := nm.SetVec4(name, math3d.Vec4{X: v[0], Y: v[1], Z: v[2], W: v[3]}); err != nil {
			return fmt.Errorf("shaderParams.vec4.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Color)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		c, err := csscolor.Parse(sp.Color[name])
		if err != nil {
			return fmt.Errorf("shaderParams.color.%s: %w", name, err)
		}
		if err := nm.SetColor(name, c); err != nil {
			return fmt.Errorf("shaderParams.color.%s: %w", name, err)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(sp.Bool)) {
		if _, ok := declared[name]; !ok {
			continue
		}
		if err := nm.SetBool(name, sp.Bool[name]); err != nil {
			return fmt.Errorf("shaderParams.bool.%s: %w", name, err)
		}
	}
	return nil
}

func (r *Renderer) prepareNodeMaterialPart(pr *partRecord, sm *sharedMaterial, world math3d.Mat4, colored, mirrored bool) error {
	nm, err := r.nodeMaterialFor(sm, colored, mirrored, true)
	if err != nil {
		return err
	}
	if nm == nil {
		return nil
	}
	if sm.nodeFrameGen != uint64(r.frameCount) {
		for _, m := range sm.nodeMats {
			m.BeginFrame()
		}
		sm.nodeFrameGen = uint64(r.frameCount)
	}
	nm.ResetUniformParams()
	applyNodeShaderParams(nm, sm.nodeShader.Params)
	if doc := ownerObjectDoc(pr.drawable.Node); doc != nil && !doc.ShaderParams.IsEmpty() {
		if err := applyShaderParamsDocToNodeMaterial(nm, sm.nodeShader.Graph, doc.ShaderParams); err != nil {
			return err
		}
	}
	if r.built != nil {
		_ = nm.SetTime(float32(r.built.seekTime.Seconds()))
		if !pr.part.Material.NoFog {
			_ = nm.SetFog(r.built.Environment.Fog)
		} else {
			_ = nm.SetFog(render3d.Fog{})
		}
	}
	if err := nm.SetModelMatrix(world); err != nil {
		return err
	}
	if err := nm.SetObjectBounds(pr.part.Mesh.Bounds()); err != nil {
		return err
	}
	if err := nm.SetObjectRandom(render3d.ShaderGraphObjectRandom(pr.drawable.Object)); err != nil {
		return err
	}
	if err := nm.UpdateUniforms(r.dev); err != nil {
		return err
	}
	pr.nodeMatOffset = nm.DynamicOffset()
	pr.nodeMatKey = r.nodeMatVariantKeyFor(sm, colored, mirrored)

	if attrs := nm.VertexAttributes(); len(attrs) > 0 && pr.nodeAttrBuf == nil {
		data := render3d.PackMeshVertexAttributes(pr.part.Mesh, attrs)
		if len(data) > 0 {
			buf, err := r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    "scenemodel.node_attrs." + pr.drawable.Object,
				Size:     uint64(len(data)),
				Usage:    gpu.UsageVertex | gpu.UsageCopyDst,
				Data:     data,
				Retained: r.opts.Retained,
			})
			if err != nil {
				return err
			}
			pr.nodeAttrBuf = buf
			r.residentBufferBytes += buf.Size()
		}
	}
	return nil
}

func (r *Renderer) drawNodeMaterialPart(pass *gpu.RenderPass, st *drawState, pr *partRecord, sm *sharedMaterial, mesh *sharedMesh, rd render3d.ResolvedDraw) {
	colored := rd.PipelineID&coloredPipelineBit != 0 && mesh.colored != nil
	nm := sm.nodeMats[pr.nodeMatKey]
	if nm == nil {
		return
	}
	st.unbindFrameGroup(pass, r.cam.BindGroup())
	if lg := nm.LightGroup(); lg >= 0 && r.clustered != nil {
		pass.SetBindGroup(uint32(lg), r.clustered.BindGroup())
	}
	if sg := nm.ShadowGroup(); sg >= 0 && r.dirShadow != nil {
		pass.SetBindGroup(uint32(sg), r.dirShadow.BindGroup())
	}
	if cg := nm.CSMGroup(); cg >= 0 && r.csm != nil {
		pass.SetBindGroup(uint32(cg), r.csm.BindGroup())
	}
	nm.BindWithOffset(pass, pr.nodeMatOffset)
	if len(nm.VertexAttributes()) > 0 && pr.nodeAttrBuf != nil {
		pass.SetVertexBuffer(1, pr.nodeAttrBuf, 0)
	}
	if colored {
		mesh.colored.Draw(pass)
	} else if mesh.gpu != nil {
		mesh.gpu.Draw(pass)
	}
	st.pipe = nm.Pipeline()
	st.lightGroup = nil
	st.hasStencilRef = false
	st.hasBlendConst = false
}

func (sm *sharedMaterial) closeNodeMaterials() error {
	var err error
	for _, nm := range sm.nodeMats {
		if nm != nil {
			err = errors.Join(err, nm.Close())
		}
	}
	sm.nodeMats = nil
	return err
}

func (r *Renderer) closePartNodeAttrBuf(pr *partRecord) {
	if pr.nodeAttrBuf != nil {
		sz := pr.nodeAttrBuf.Size()
		_ = pr.nodeAttrBuf.Close()
		pr.nodeAttrBuf = nil
		if r.residentBufferBytes >= sz {
			r.residentBufferBytes -= sz
		} else {
			r.residentBufferBytes = 0
		}
	}
}
