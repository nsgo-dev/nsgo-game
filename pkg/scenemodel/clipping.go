package scenemodel

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

const (
	// sceneClipDrawUniformSize is sceneDrawUniformSize plus global and local ClipPlanesUniform blocks.
	sceneClipDrawUniformSize = sceneDrawUniformSize + 2*render3d.ClipPlanesUniformSize
	// sceneClipToonDrawUniformSize is sceneClipDrawUniformSize plus the toon shader's toon_rim and toon_ext (toonDrawExt), which a clipped toon shader declares after the clip planes so they stay at sceneDrawUniformSize as in every other clipped shader.
	sceneClipToonDrawUniformSize = sceneClipDrawUniformSize + (sceneToonDrawUniformSize - sceneDrawUniformSize)
	// sceneClipTransDrawUniformSize is sceneTransDrawUniformSize plus global and local ClipPlanesUniform blocks.
	sceneClipTransDrawUniformSize = sceneTransDrawUniformSize + 2*render3d.ClipPlanesUniformSize
	// sceneClipUnframedRetireCap bounds retired clip GPU objects when callers do not call BeginFrame.
	sceneClipUnframedRetireCap = 16
	// sceneClipMaxWGSLBytes mirrors gpu.CompileWGSL's 256 KiB WGSL source budget.
	sceneClipMaxWGSLBytes = 256 * 1024
)

// compiledWGSLSource maps cached shader modules back to their assembled WGSL
// source so clipped pipeline variants can be compiled lazily on first clipped
// draw without changing the unclipped pipeline creation path.
var compiledWGSLSource sync.Map // map[*gpu.ShaderModule]string

// partClipDraw holds the per-part uniform buffers and bind groups allocated
// only when a part is prepared with active global or per-material clipping
// planes. Standard (528 B) and transmissive (560 B) draw buffers are kept
// separate so transmissive parts rendered in non-ShadingLit or auxiliary passes
// read clip_global/clip_local right after draw_ext, at sceneDrawUniformSize (240 B).
type partClipDraw struct {
	drawBuf      *gpu.Buffer
	drawBufSize  uint64
	group        *gpu.BindGroup
	tex0         *gpu.Texture
	tex1         *gpu.Texture
	texSky       *gpu.Texture
	transDrawBuf *gpu.Buffer
	transBufSize uint64
	transGroup   *gpu.BindGroup
	transTex0    *gpu.Texture
	transTex1    *gpu.Texture
	transTexSky  *gpu.Texture
	transMat     *gpu.BindGroup
	preparedSeq  uint64
}

type sceneClipState struct {
	planes         render3d.ClipPlanes
	preparedPlanes render3d.ClipPlanes
	descs          map[*gpu.Pipeline]gpu.PipelineDesc
	pipes          map[*gpu.Pipeline]*gpu.Pipeline
	retiredGroups  []*gpu.BindGroup
	retiredBufs    []*gpu.Buffer
	frameStarted   bool
	scratch        [sceneClipTransDrawUniformSize]byte
	// skinned holds, by the pipeline it was derived from (clipped or not), each variant that skins its vertices on the GPU (Renderer.skinnedPipeline).
	skinned map[*gpu.Pipeline]*gpu.Pipeline
	// slotUVs holds the variants whose maps read UVs of their own (Renderer.slotUVPipeline), or the base pipeline itself where it needs none.
	slotUVs map[slotUVPipeKey]*gpu.Pipeline
}

// SetClipPlanes sets the renderer's global world-space clipping planes.
// Planes are sanitized on store: non-finite or zero-length normals are dropped,
// remaining normals are normalized, and at most render3d.MaxClipPlanes planes
// are kept. Passing zero active planes disables global clipping with zero extra
// shader or draw overhead.
//
// Updates take effect on the next [Renderer.Prepare] or [Renderer.PrepareScene]
// call; calling SetClipPlanes between Prepare and Draw does not disturb the
// prepared frame. Clipping applies to PBR, normal-mapped, feature/lobe,
// clearcoat, unlit, toon, MToon, transmissive, GPU-skinned, inverted-hull
// outline, SSAO depth prepass, SSR G-buffer, and auxiliary
// (ShadingNormal/ShadingDepth/ShadingObjectID) passes, as well as static and
// CPU-skinned shadow casters when ClipShadows is true. Baked-lightmap parts,
// MaterialShadingMatcap, Wireframe, custom .wgsl/.kage shaders, terrain/foliage,
// and GPU-skinned shadow casters do not evaluate clipping planes.
func (r *Renderer) SetClipPlanes(planes render3d.ClipPlanes) {
	if r == nil || r.closed {
		return
	}
	r.clip.planes = planes.Sanitized()
}

// ClipPlanes returns a copy of the renderer's configured global clipping planes.
func (r *Renderer) ClipPlanes() render3d.ClipPlanes {
	if r == nil || r.closed {
		return render3d.ClipPlanes{}
	}
	return r.clip.planes.Clone()
}

func (s *sceneClipState) recordDesc(pipe *gpu.Pipeline, desc gpu.PipelineDesc) {
	if pipe == nil {
		return
	}
	if s.descs == nil {
		s.descs = make(map[*gpu.Pipeline]gpu.PipelineDesc)
	}
	s.descs[pipe] = desc
}

// prune removes a closed or invalidated base pipeline and closes any lazily
// compiled clipped variant derived from it.
func (s *sceneClipState) prune(base *gpu.Pipeline) {
	if base == nil {
		return
	}
	delete(s.descs, base)
	s.pruneSkinned(base)
	s.pruneSlotUVs(base)
	if cp := s.pipes[base]; cp != nil {
		delete(s.descs, cp)
		s.pruneSkinned(cp)
		_ = cp.Close()
		delete(s.pipes, base)
	}
}

// pruneSkinned closes the GPU-skinned variant of base, if it was made.
func (s *sceneClipState) pruneSkinned(base *gpu.Pipeline) {
	if p := s.skinned[base]; p != nil {
		_ = p.Close()
		delete(s.skinned, base)
	}
}

func partHasLocalClip(pr *partRecord) bool {
	return pr != nil && pr.part != nil && pr.part.Material.ClipPlanes != nil && pr.part.Material.ClipPlanes.Active()
}

// partNeedsClip reports whether pr requires clip-plane uniform upload during
// Prepare using the snapshotted preparedPlanes (zero heap allocations).
func (r *Renderer) partNeedsClip(pr *partRecord) bool {
	if r == nil || r.closed {
		return false
	}
	if r.clip.preparedPlanes.Active() {
		return true
	}
	return partHasLocalClip(pr)
}

// partDrawPreparedClip reports whether pd was prepared with clipping planes for
// the current planSeq (zero heap allocations, immune to mid-frame SetClipPlanes).
func (r *Renderer) partDrawPreparedClip(pd *partDraw) bool {
	return r != nil && !r.closed && pd != nil && pd.clip != nil && pd.clip.preparedSeq == r.planSeq
}

// partShadowClip returns the active shadow-clipping plane sets (global and/or
// per-material) for pr from the prepared frame snapshot without allocating.
// When neither global nor local clipping has ClipShadows enabled with at least
// one valid plane, active is false and the shadow caster retains its full
// unclipped shadow on the vertex-only path.
func (r *Renderer) partShadowClip(pr *partRecord) (primary, secondary *render3d.ClipPlanes, active bool) {
	if r == nil || r.closed {
		return nil, nil, false
	}
	gActive := r.clip.preparedPlanes.ClipShadows && r.clip.preparedPlanes.Active()
	var local *render3d.ClipPlanes
	if pr != nil && pr.part != nil {
		local = pr.part.Material.ClipPlanes
	}
	lActive := local != nil && local.ClipShadows && local.Active()
	switch {
	case gActive && lActive:
		return &r.clip.preparedPlanes, local, true
	case gActive:
		return &r.clip.preparedPlanes, nil, true
	case lActive:
		return local, nil, true
	default:
		return nil, nil, false
	}
}

func (r *Renderer) retireClipGroup(bg *gpu.BindGroup) {
	if bg == nil {
		return
	}
	r.clip.retiredGroups = append(r.clip.retiredGroups, bg)
	if !r.clip.frameStarted && len(r.clip.retiredGroups) > sceneClipUnframedRetireCap {
		old := r.clip.retiredGroups[0]
		copy(r.clip.retiredGroups, r.clip.retiredGroups[1:])
		r.clip.retiredGroups[len(r.clip.retiredGroups)-1] = nil
		r.clip.retiredGroups = r.clip.retiredGroups[:len(r.clip.retiredGroups)-1]
		if old != nil {
			_ = old.Close()
		}
	}
}

func (r *Renderer) retireClipBuf(buf *gpu.Buffer) {
	if buf == nil {
		return
	}
	r.clip.retiredBufs = append(r.clip.retiredBufs, buf)
	if !r.clip.frameStarted && len(r.clip.retiredBufs) > sceneClipUnframedRetireCap {
		old := r.clip.retiredBufs[0]
		copy(r.clip.retiredBufs, r.clip.retiredBufs[1:])
		r.clip.retiredBufs[len(r.clip.retiredBufs)-1] = nil
		r.clip.retiredBufs = r.clip.retiredBufs[:len(r.clip.retiredBufs)-1]
		if old != nil {
			_ = old.Close()
		}
	}
}

func (r *Renderer) flushRetiredClipResources() error {
	var err error
	for i, bg := range r.clip.retiredGroups {
		if bg != nil {
			err = errors.Join(err, bg.Close())
			r.clip.retiredGroups[i] = nil
		}
	}
	r.clip.retiredGroups = r.clip.retiredGroups[:0]
	for i, buf := range r.clip.retiredBufs {
		if buf != nil {
			err = errors.Join(err, buf.Close())
			r.clip.retiredBufs[i] = nil
		}
	}
	r.clip.retiredBufs = r.clip.retiredBufs[:0]
	return err
}

func (r *Renderer) beginFrameClip() {
	if r == nil || r.closed {
		return
	}
	r.clip.frameStarted = true
	_ = r.flushRetiredClipResources()
}

func (r *Renderer) closePartClipDraw(pd *partDraw) error {
	if pd == nil || pd.clip == nil {
		return nil
	}
	c := pd.clip
	pd.clip = nil
	var err error
	if c.group != nil {
		err = errors.Join(err, c.group.Close())
		c.group = nil
	}
	if c.transGroup != nil {
		err = errors.Join(err, c.transGroup.Close())
		c.transGroup = nil
	}
	if c.drawBuf != nil {
		err = errors.Join(err, c.drawBuf.Close())
		c.drawBuf = nil
		if r.residentBufferBytes >= c.drawBufSize {
			r.residentBufferBytes -= c.drawBufSize
		} else {
			r.residentBufferBytes = 0
		}
	}
	if c.transDrawBuf != nil {
		err = errors.Join(err, c.transDrawBuf.Close())
		c.transDrawBuf = nil
		if r.residentBufferBytes >= c.transBufSize {
			r.residentBufferBytes -= c.transBufSize
		} else {
			r.residentBufferBytes = 0
		}
	}
	return err
}

func (r *Renderer) closeClip() error {
	var err error
	for k, p := range r.clip.pipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.clip.pipes, k)
	}
	r.clip.pipes = nil
	for _, p := range r.clip.skinned {
		err = errors.Join(err, p.Close())
	}
	r.clip.skinned = nil
	for key, p := range r.clip.slotUVs {
		if p != key.base {
			err = errors.Join(err, p.Close())
		}
	}
	r.clip.slotUVs = nil
	r.clip.descs = nil
	err = errors.Join(err, r.flushRetiredClipResources())
	r.clip.retiredGroups = nil
	r.clip.retiredBufs = nil
	r.clip.frameStarted = false
	r.clip.planes = render3d.ClipPlanes{}
	r.clip.preparedPlanes = render3d.ClipPlanes{}
	return err
}

// withSceneClipPlanesWGSL appends clip_global and clip_local ClipPlanesUniform blocks to PBRDrawUniform or TransPBRDrawUniform (inserting ext_params and draw_ext when a compact shader stops before them so byte offsets always match sceneDrawUniformSize = 240) and inserts the world-space clip discard check across standard, transmissive, outline, SSAO depth prepass, and SSR shaders.
func withSceneClipPlanesWGSL(src string) (string, error) {
	if strings.Contains(src, "fn clip_planes_should_discard(") {
		return src, nil
	}
	var structHeader string
	switch {
	case strings.Contains(src, "struct TransPBRDrawUniform {"):
		structHeader = "struct TransPBRDrawUniform {"
	case strings.Contains(src, "struct PBRDrawUniform {"):
		structHeader = "struct PBRDrawUniform {"
	default:
		return "", errors.New("scenemodel: shader missing PBRDrawUniform / TransPBRDrawUniform")
	}
	start := strings.Index(src, structHeader)
	endRel := strings.Index(src[start:], "\n}")
	if endRel < 0 {
		return "", fmt.Errorf("scenemodel: malformed %s", structHeader)
	}
	end := start + endRel
	structBody := src[start:end]
	fields := "\n\tclip_global: ClipPlanesUniform,\n\tclip_local: ClipPlanesUniform,"
	if structHeader == "struct PBRDrawUniform {" && !strings.Contains(structBody, "draw_ext:") {
		fields = "\n\tdraw_ext: vec4<f32>," + fields
		if !strings.Contains(structBody, "ext_params:") {
			fields = "\n\text_params: vec4<f32>," + fields
		}
	}
	out := src[:start] + render3d.ClipPlanesStructWGSL + "\n" + structBody + fields + src[end:]
	// The toon shader's toon_rim and toon_ext follow draw_ext (toonDrawUniformTailWGSL); the clip planes go before them, where syncPartClipDraw writes them for every part, and the toon fields after them at sceneClipDrawUniformSize.
	const toonFields = "\n\ttoon_rim: vec4<f32>,\n\ttoon_ext: vec4<f32>,"
	if structHeader == "struct PBRDrawUniform {" && strings.Contains(structBody, toonFields) {
		structBody = strings.Replace(structBody, toonFields, "", 1)
		out = src[:start] + render3d.ClipPlanesStructWGSL + "\n" + structBody + fields + toonFields + src[end:]
	}

	const clipCheck = "\tif (clip_planes_should_discard(pbr_draw.clip_global, in.world_pos) || clip_planes_should_discard(pbr_draw.clip_local, in.world_pos)) {\n\t\tdiscard;\n\t}\n"

	const stdAnchor = "\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;\n\tif (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {\n\t\tdiscard;\n\t}\n"
	const depthMaskAnchor = "\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;\n\tif (vis_dissolve > 0u && depth_visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {\n\t\tdiscard;\n\t}\n"
	const ssrAnchor = "\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;\n\tif (vis_dissolve > 0u && ssr_visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {\n\t\tdiscard;\n\t}\n"
	const solidDepthVS = "@vertex\nfn vs_depth(in: DepthVertexIn) -> @builtin(position) vec4<f32> {\n\treturn apply_depth_layer(camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0)), camera.proj, pbr_draw.draw_ext.x);\n}"

	switch {
	case strings.Contains(out, stdAnchor):
		out = strings.Replace(out, stdAnchor, stdAnchor+clipCheck, 1)

	case strings.Contains(out, depthMaskAnchor):
		const (
			oldMaskOut = "struct DepthMaskVertexOut {\n\t@builtin(position) clip: vec4<f32>,\n\t@location(0) uv: vec2<f32>,\n\t@location(1) local_pos: vec3<f32>,\n\t@location(2) local_normal: vec3<f32>,\n}"
			newMaskOut = "struct DepthMaskVertexOut {\n\t@builtin(position) clip: vec4<f32>,\n\t@location(0) uv: vec2<f32>,\n\t@location(1) local_pos: vec3<f32>,\n\t@location(2) local_normal: vec3<f32>,\n\t@location(3) world_pos: vec3<f32>,\n}"
			oldColOut  = "struct DepthColoredMaskVertexOut {\n\t@builtin(position) clip: vec4<f32>,\n\t@location(0) uv: vec2<f32>,\n\t@location(1) color: vec4<f32>,\n\t@location(2) local_pos: vec3<f32>,\n\t@location(3) local_normal: vec3<f32>,\n}"
			newColOut  = "struct DepthColoredMaskVertexOut {\n\t@builtin(position) clip: vec4<f32>,\n\t@location(0) uv: vec2<f32>,\n\t@location(1) color: vec4<f32>,\n\t@location(2) local_pos: vec3<f32>,\n\t@location(3) local_normal: vec3<f32>,\n\t@location(4) world_pos: vec3<f32>,\n}"
			oldClip    = "\tout.clip = apply_depth_layer(camera.view_proj * (pbr_draw.model * vec4<f32>(in.pos, 1.0)), camera.proj, pbr_draw.draw_ext.x);\n"
			newClip    = "\tlet world = pbr_draw.model * vec4<f32>(in.pos, 1.0);\n\tout.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);\n\tout.world_pos = world.xyz;\n"
		)
		switch {
		case strings.Contains(out, oldMaskOut):
			out = strings.Replace(out, oldMaskOut, newMaskOut, 1)
		case strings.Contains(out, oldColOut):
			out = strings.Replace(out, oldColOut, newColOut, 1)
		default:
			return "", errors.New("scenemodel: depth mask shader missing vertex out struct for clipping")
		}
		if !strings.Contains(out, oldClip) {
			return "", errors.New("scenemodel: depth mask shader missing clip assignment for clipping")
		}
		out = strings.Replace(out, oldClip, newClip, 1)
		out = strings.Replace(out, depthMaskAnchor, depthMaskAnchor+clipCheck, 1)

	case strings.Contains(out, solidDepthVS):
		const clippedSolidDepth = `struct DepthClipVertexOut {
	@builtin(position) clip: vec4<f32>,
	@location(0) world_pos: vec3<f32>,
}

@vertex
fn vs_depth(in: DepthVertexIn) -> DepthClipVertexOut {
	var out: DepthClipVertexOut;
	let world = pbr_draw.model * vec4<f32>(in.pos, 1.0);
	out.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);
	out.world_pos = world.xyz;
	return out;
}

@fragment
fn fs_depth_clip(in: DepthClipVertexOut) {
	if (clip_planes_should_discard(pbr_draw.clip_global, in.world_pos) || clip_planes_should_discard(pbr_draw.clip_local, in.world_pos)) {
		discard;
	}
}`
		out = strings.Replace(out, solidDepthVS, clippedSolidDepth, 1)

	case strings.Contains(out, ssrAnchor):
		const (
			oldSSRVS = "\tout.clip = apply_depth_layer(camera.view_proj * world, camera.proj, pbr_draw.draw_ext.x);\n"
			newSSRVS = oldSSRVS + "\tout.world_pos = world.xyz;\n"
		)
		if !strings.Contains(out, oldSSRVS) {
			return "", errors.New("scenemodel: ssr shader missing vs_main anchor for clipping")
		}
		var err error
		if out, _, err = addWGSLStructLocation(out, "VertexOut", "world_pos", "vec3<f32>"); err != nil {
			return "", err
		}
		out = strings.Replace(out, oldSSRVS, newSSRVS, 1)
		out = strings.Replace(out, ssrAnchor, ssrAnchor+clipCheck, 1)

	default:
		return "", errors.New("scenemodel: shader missing anchor for clipping planes")
	}

	if len(out) > sceneClipMaxWGSLBytes {
		return "", fmt.Errorf("scenemodel: clipped shader size %d exceeds %d byte budget", len(out), sceneClipMaxWGSLBytes)
	}
	return out, nil
}

func (r *Renderer) ensureClipUniformBuffer(buf **gpu.Buffer, sizePtr *uint64, group **gpu.BindGroup, needSize uint64, labelSuffix string) error {
	if *buf != nil && (*buf).Valid() && (*buf).Size() >= needSize {
		return nil
	}
	var (
		next *gpu.Buffer
		err  error
	)
	runInScopeScenemodel(r.cx, func() {
		next, err = r.dev.CreateBuffer(nil, gpu.BufferDesc{
			Label:    r.label + labelSuffix,
			Size:     needSize,
			Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
			Retained: r.opts.Retained,
		})
	})
	if err != nil {
		return err
	}
	if *buf != nil {
		r.retireClipBuf(*buf)
		if r.residentBufferBytes >= *sizePtr {
			r.residentBufferBytes -= *sizePtr
		} else {
			r.residentBufferBytes = 0
		}
	}
	if *group != nil {
		r.retireClipGroup(*group)
		*group = nil
	}
	*buf = next
	*sizePtr = needSize
	r.residentBufferBytes += needSize
	return nil
}

func (r *Renderer) encodeClipPairInto(dst []byte, pr *partRecord) {
	r.clip.preparedPlanes.Encode(dst[:render3d.ClipPlanesUniformSize])
	localDst := dst[render3d.ClipPlanesUniformSize : 2*render3d.ClipPlanesUniformSize]
	if pr != nil && pr.part != nil && pr.part.Material.ClipPlanes != nil {
		pr.part.Material.ClipPlanes.Encode(localDst)
	} else {
		clear(localDst)
	}
}

func (r *Renderer) syncPartClipDraw(pr *partRecord, pd *partDraw, drawEncoded []byte, sm *sharedMaterial, tex0, tex1, texSky *gpu.Texture, writeGPU bool) error {
	if !writeGPU || r.dev == nil || r.dev.IsLost() || r.closed || (r.cx != nil && r.cx.Disposed()) {
		return nil
	}
	if len(drawEncoded) < sceneDrawUniformSize {
		return fmt.Errorf("scenemodel: draw uniform %d shorter than sceneDrawUniformSize (%d)", len(drawEncoded), sceneDrawUniformSize)
	}
	if pd.clip == nil {
		pd.clip = &partClipDraw{}
	}
	c := pd.clip

	needTrans := pr.trans && r.shading == ShadingLit && sm != nil && r.transDrawLayout != nil && !hasPerMaterialShading(&pr.part.Material)
	if needTrans {
		if len(drawEncoded) != sceneTransDrawUniformSize {
			return fmt.Errorf("scenemodel: unexpected transmissive clip draw uniform base size %d", len(drawEncoded))
		}
		if err := r.ensureClipUniformBuffer(&c.transDrawBuf, &c.transBufSize, &c.transGroup, sceneClipTransDrawUniformSize, ".trans.draw.clip"); err != nil {
			return err
		}
		copy(r.clip.scratch[:sceneTransDrawUniformSize], drawEncoded)
		r.encodeClipPairInto(r.clip.scratch[sceneTransDrawUniformSize:sceneClipTransDrawUniformSize], pr)
		r.dev.WriteBuffer(c.transDrawBuf, 0, r.clip.scratch[:sceneClipTransDrawUniformSize])
		if err := r.rebindTransPartClipDraw(pd, sm, tex0, tex1, texSky); err != nil {
			return err
		}
	} else {
		if err := r.ensureClipUniformBuffer(&c.drawBuf, &c.drawBufSize, &c.group, sceneClipToonDrawUniformSize, ".draw.clip"); err != nil {
			return err
		}
		// The first sceneDrawUniformSize (240) bytes of both standard and transmissive drawEncoded hold PBRDrawUniform and draw_ext, keeping clip_global aligned at offset 240; a toon part's toon_rim and toon_ext follow the clip planes, where withSceneClipPlanesWGSL moves them.
		copy(r.clip.scratch[:sceneDrawUniformSize], drawEncoded[:sceneDrawUniformSize])
		r.encodeClipPairInto(r.clip.scratch[sceneDrawUniformSize:sceneClipDrawUniformSize], pr)
		toonExt := r.clip.scratch[sceneClipDrawUniformSize:sceneClipToonDrawUniformSize]
		if drawsToon(&pr.part.Material) && len(drawEncoded) >= sceneToonDrawUniformSize {
			copy(toonExt, drawEncoded[sceneDrawUniformSize:sceneToonDrawUniformSize])
		} else {
			clear(toonExt)
		}
		r.dev.WriteBuffer(c.drawBuf, 0, r.clip.scratch[:sceneClipToonDrawUniformSize])
		if err := r.rebindPartClipDraw(pd, tex0, tex1, texSky); err != nil {
			return err
		}
	}
	c.preparedSeq = r.planSeq
	return nil
}

func (r *Renderer) rebindPartClipDraw(pd *partDraw, tex0, tex1, texSky *gpu.Texture) error {
	c := pd.clip
	if c == nil || c.drawBuf == nil || pd.probeBuf == nil || r.drawLayout == nil {
		return nil
	}
	if c.group != nil && c.group.Valid() && c.tex0 == tex0 && c.tex1 == tex1 && c.texSky == texSky {
		return nil
	}
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScopeScenemodel(r.cx, func() {
		bg, err = r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:  r.label + ".draw.clip.bg",
			Layout: r.drawLayout,
			Entries: []gpu.BindGroupEntry{
				{Binding: 0, Buffer: c.drawBuf, Size: sceneClipToonDrawUniformSize},
				{Binding: 1, Buffer: pd.probeBuf, Size: probeUniformSize(pd)},
				{Binding: 2, Texture: tex0},
				{Binding: 3, Texture: tex1},
				{Binding: 4, Texture: texSky},
				{Binding: 5, Sampler: r.dummyCube.Sampler()},
			},
		})
	})
	if err != nil {
		return err
	}
	if c.group != nil {
		r.retireClipGroup(c.group)
	}
	c.group = bg
	c.tex0, c.tex1, c.texSky = tex0, tex1, texSky
	return nil
}

func (r *Renderer) rebindTransPartClipDraw(pd *partDraw, sm *sharedMaterial, tex0, tex1, texSky *gpu.Texture) error {
	c := pd.clip
	if c == nil || c.transDrawBuf == nil || pd.probeBuf == nil || r.transDrawLayout == nil || sm == nil {
		return nil
	}
	if c.transGroup != nil && c.transGroup.Valid() && c.transTex0 == tex0 && c.transTex1 == tex1 && c.transTexSky == texSky && c.transMat == sm.group {
		return nil
	}
	entries := []gpu.BindGroupEntry{
		{Binding: 0, Buffer: c.transDrawBuf, Size: sceneClipTransDrawUniformSize},
		{Binding: 1, Buffer: pd.probeBuf, Size: probeUniformSize(pd)},
		{Binding: 2, Texture: tex0},
		{Binding: 3, Texture: tex1},
		{Binding: 4, Texture: texSky},
		{Binding: 5, Sampler: r.dummyCube.Sampler()},
	}
	add := func(st *sharedTexture, ss *sharedSampler) {
		tex, samp := r.white, r.defaultSampler
		if st != nil && st.gpu != nil {
			tex = st.gpu
		}
		if ss != nil && ss.gpu != nil {
			samp = ss.gpu
		}
		b := uint32(len(entries))
		entries = append(entries, gpu.BindGroupEntry{Binding: b, Texture: tex.Texture()}, gpu.BindGroupEntry{Binding: b + 1, Sampler: samp.Sampler()})
	}
	add(sm.tex, sm.sampler)
	add(sm.trans.tex, sm.trans.sampler)
	for i := range sm.maps {
		add(sm.maps[i].tex, sm.maps[i].sampler)
	}
	add(sm.thickness.tex, sm.thickness.sampler)
	var (
		bg  *gpu.BindGroup
		err error
	)
	runInScopeScenemodel(r.cx, func() {
		bg, err = r.dev.CreateBindGroupDesc(nil, gpu.BindGroupDesc{
			Label:   r.label + ".trans.draw.clip.bg",
			Layout:  r.transDrawLayout,
			Entries: entries,
		})
	})
	if err != nil {
		return err
	}
	if c.transGroup != nil {
		r.retireClipGroup(c.transGroup)
	}
	c.transGroup = bg
	c.transTex0, c.transTex1, c.transTexSky, c.transMat = tex0, tex1, texSky, sm.group
	return nil
}

func (r *Renderer) clippedPipeline(base *gpu.Pipeline) *gpu.Pipeline {
	if r == nil || base == nil || r.dev == nil || r.dev.IsLost() || r.closed || (r.cx != nil && r.cx.Disposed()) {
		return nil
	}
	if p := r.clip.pipes[base]; p != nil {
		if p.Valid() {
			return p
		}
		_ = p.Close()
		delete(r.clip.pipes, base)
	}
	desc, ok := r.clip.descs[base]
	if !ok {
		return nil
	}
	srcMod := desc.Fragment.Module
	if srcMod == nil {
		srcMod = desc.Vertex.Module
	}
	srcAny, ok := compiledWGSLSource.Load(srcMod)
	if !ok {
		return nil
	}
	clipSrc, err := withSceneClipPlanesWGSL(srcAny.(string))
	if err != nil {
		return nil
	}
	mod, err := compileCachedWGSL(clipSrc)
	if err != nil {
		return nil
	}
	if desc.Vertex.Module == srcMod {
		desc.Vertex.Module = mod
	}
	if desc.Fragment.Module != nil {
		desc.Fragment.Module = mod
	} else if strings.Contains(clipSrc, "fn fs_depth_clip(") {
		desc.Fragment = gpu.ShaderStage{Module: mod, EntryPoint: "fs_depth_clip"}
	}
	desc.Label += ".clip"
	var p *gpu.Pipeline
	runInScopeScenemodel(r.cx, func() {
		p, err = r.dev.CreatePipeline(nil, desc)
	})
	if err != nil || p == nil {
		return nil
	}
	if r.clip.pipes == nil {
		r.clip.pipes = make(map[*gpu.Pipeline]*gpu.Pipeline)
	}
	r.clip.pipes[base] = p
	r.clip.recordDesc(p, desc)
	return p
}

// partDrawPipelineAndGroup returns the pipeline and draw bind group pr draws mesh slot meshID with in pass in place of basePipe: the variants of basePipe for maps with UVs of their own, whose vertex buffer it binds, for the material's render state and for clipping planes. Both are nil when one cannot be made. A nil pass binds nothing.
func (r *Renderer) partDrawPipelineAndGroup(pass *gpu.RenderPass, pr *partRecord, pd *partDraw, meshID uint32, basePipe *gpu.Pipeline) (*gpu.Pipeline, *gpu.BindGroup) {
	if pd != nil && pd.slotUVs.active && basePipe != nil {
		if basePipe = r.slotUVPartPipeline(pass, pr, pd, meshID, basePipe); basePipe == nil {
			return nil, nil
		}
	}
	pipe := r.partPipeline(basePipe, &pr.part.Material)
	if !r.partDrawPreparedClip(pd) {
		if pd == nil {
			return pipe, nil
		}
		return pipe, pd.group
	}
	if pipe == nil || pd == nil || pd.clip == nil || pd.clip.group == nil {
		return nil, nil
	}
	cp := r.clippedPipeline(pipe)
	if cp == nil {
		return nil, nil
	}
	return cp, pd.clip.group
}

// clipPipelineCount reports how many clipped part pipelines have been lazily
// compiled by this renderer; used in tests to confirm zero variant overhead
// when no clipping planes are active.
func (r *Renderer) clipPipelineCount() int {
	if r == nil {
		return 0
	}
	return len(r.clip.pipes)
}
