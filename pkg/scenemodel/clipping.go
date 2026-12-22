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
	// sceneClipDrawUniformSize is PBRDrawUniformSize plus global and local ClipPlanesUniform blocks.
	sceneClipDrawUniformSize = render3d.PBRDrawUniformSize + 2*render3d.ClipPlanesUniformSize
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

// partClipDraw holds the per-part uniform buffer and bind groups allocated only
// when a part is drawn with active global or per-material clipping planes.
type partClipDraw struct {
	drawBuf     *gpu.Buffer
	bufSize     uint64
	group       *gpu.BindGroup
	tex0        *gpu.Texture
	tex1        *gpu.Texture
	texSky      *gpu.Texture
	transGroup  *gpu.BindGroup
	transTex0   *gpu.Texture
	transTex1   *gpu.Texture
	transTexSky *gpu.Texture
	transMat    *gpu.BindGroup
}

type sceneClipState struct {
	planes        render3d.ClipPlanes
	descs         map[*gpu.Pipeline]gpu.PipelineDesc
	pipes         map[*gpu.Pipeline]*gpu.Pipeline
	retiredGroups []*gpu.BindGroup
	retiredBufs   []*gpu.Buffer
	frameStarted  bool
	scratch       [sceneClipTransDrawUniformSize]byte
}

// SetClipPlanes sets the renderer's global world-space clipping planes.
// Planes are sanitized on store: non-finite or zero-length normals are dropped,
// remaining normals are normalized, and at most render3d.MaxClipPlanes planes
// are kept. Passing zero active planes disables global clipping with zero extra
// shader or draw overhead.
func (r *Renderer) SetClipPlanes(planes render3d.ClipPlanes) {
	if r == nil || r.closed {
		return
	}
	r.clip.planes = planes.Sanitized()
}

// ClipPlanes returns a copy of the renderer's active global clipping planes.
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

func (r *Renderer) partLocalClip(pr *partRecord) render3d.ClipPlanes {
	if pr == nil || pr.part == nil || pr.part.Material.ClipPlanes == nil {
		return render3d.ClipPlanes{}
	}
	return pr.part.Material.ClipPlanes.Sanitized()
}

func (r *Renderer) partNeedsClip(pr *partRecord) bool {
	if r == nil || r.closed {
		return false
	}
	if r.clip.planes.Active() {
		return true
	}
	return r.partLocalClip(pr).Active()
}

// partShadowClip returns the active shadow-clipping plane sets (global and/or
// per-material) for pr. When neither global nor local clipping has ClipShadows
// enabled with at least one valid plane, active is false and the shadow caster
// retains its full unclipped shadow on the vertex-only path.
func (r *Renderer) partShadowClip(pr *partRecord) (primary, secondary *render3d.ClipPlanes, active bool) {
	if r == nil || r.closed {
		return nil, nil, false
	}
	var g, l render3d.ClipPlanes
	gActive := r.clip.planes.ClipShadows && r.clip.planes.Active()
	if gActive {
		g = r.clip.planes
	}
	local := r.partLocalClip(pr)
	lActive := local.ClipShadows && local.Active()
	if lActive {
		l = local
	}
	switch {
	case gActive && lActive:
		return &g, &l, true
	case gActive:
		return &g, nil, true
	case lActive:
		return &l, nil, true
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
		if r.residentBufferBytes >= c.bufSize {
			r.residentBufferBytes -= c.bufSize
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
	r.clip.descs = nil
	err = errors.Join(err, r.flushRetiredClipResources())
	r.clip.retiredGroups = nil
	r.clip.retiredBufs = nil
	r.clip.frameStarted = false
	r.clip.planes = render3d.ClipPlanes{}
	return err
}

// withSceneClipPlanesWGSL appends clip_global and clip_local ClipPlanesUniform
// blocks to PBRDrawUniform or TransPBRDrawUniform and inserts the world-space
// clip discard check immediately after the visibility-dither discard block.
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
	const fields = "\n\tclip_global: ClipPlanesUniform,\n\tclip_local: ClipPlanesUniform,"
	out := src[:start] + render3d.ClipPlanesStructWGSL + "\n" + src[start:end] + fields + src[end:]

	const anchor = "\tlet vis_dissolve = pbr_draw.visibility.y & 65535u;\n\tif (vis_dissolve > 0u && visibility_dither_discard(vis_dissolve, pbr_draw.visibility.y, in.clip.xy)) {\n\t\tdiscard;\n\t}\n"
	if !strings.Contains(out, anchor) {
		return "", errors.New("scenemodel: shader missing visibility dither anchor for clipping planes")
	}
	const clipCheck = "\tif (clip_planes_should_discard(pbr_draw.clip_global, in.world_pos) || clip_planes_should_discard(pbr_draw.clip_local, in.world_pos)) {\n\t\tdiscard;\n\t}\n"
	out = strings.Replace(out, anchor, anchor+clipCheck, 1)
	if len(out) > sceneClipMaxWGSLBytes {
		return "", fmt.Errorf("scenemodel: clipped shader size %d exceeds %d byte budget", len(out), sceneClipMaxWGSLBytes)
	}
	return out, nil
}

func (r *Renderer) syncPartClipDraw(pr *partRecord, pd *partDraw, drawEncoded []byte, sm *sharedMaterial, tex0, tex1, texSky *gpu.Texture, writeGPU bool) error {
	if !writeGPU || r.dev == nil || r.dev.IsLost() || r.closed || (r.cx != nil && r.cx.Disposed()) {
		return nil
	}
	needSize := uint64(sceneClipDrawUniformSize)
	if pr.trans {
		needSize = uint64(sceneClipTransDrawUniformSize)
	}
	if len(drawEncoded)+2*render3d.ClipPlanesUniformSize != int(needSize) {
		return fmt.Errorf("scenemodel: unexpected clip draw uniform size %d (base %d)", needSize, len(drawEncoded))
	}
	if pd.clip == nil {
		pd.clip = &partClipDraw{}
	}
	c := pd.clip
	if c.drawBuf == nil || !c.drawBuf.Valid() || c.drawBuf.Size() < needSize {
		var (
			buf *gpu.Buffer
			err error
		)
		runInScopeScenemodel(r.cx, func() {
			buf, err = r.dev.CreateBuffer(nil, gpu.BufferDesc{
				Label:    r.label + ".draw.clip",
				Size:     needSize,
				Usage:    gpu.UsageUniform | gpu.UsageCopyDst,
				Retained: r.opts.Retained,
			})
		})
		if err != nil {
			return err
		}
		if c.drawBuf != nil {
			r.retireClipBuf(c.drawBuf)
			if r.residentBufferBytes >= c.bufSize {
				r.residentBufferBytes -= c.bufSize
			} else {
				r.residentBufferBytes = 0
			}
		}
		if c.group != nil {
			r.retireClipGroup(c.group)
			c.group = nil
		}
		if c.transGroup != nil {
			r.retireClipGroup(c.transGroup)
			c.transGroup = nil
		}
		c.drawBuf = buf
		c.bufSize = needSize
		r.residentBufferBytes += needSize
	}

	baseLen := len(drawEncoded)
	copy(r.clip.scratch[:baseLen], drawEncoded)
	r.clip.planes.Encode(r.clip.scratch[baseLen : baseLen+render3d.ClipPlanesUniformSize])
	local := r.partLocalClip(pr)
	local.Encode(r.clip.scratch[baseLen+render3d.ClipPlanesUniformSize : needSize])
	r.dev.WriteBuffer(c.drawBuf, 0, r.clip.scratch[:needSize])

	if err := r.rebindPartClipDraw(pd, tex0, tex1, texSky); err != nil {
		return err
	}
	if pr.trans && r.shading == ShadingLit && sm != nil && r.transDrawLayout != nil {
		if err := r.rebindTransPartClipDraw(pd, sm, tex0, tex1, texSky); err != nil {
			return err
		}
	}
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
				{Binding: 0, Buffer: c.drawBuf, Size: sceneClipDrawUniformSize},
				{Binding: 1, Buffer: pd.probeBuf, Size: render3d.ProbeIBLUniformSize},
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
	if c == nil || c.drawBuf == nil || pd.probeBuf == nil || r.transDrawLayout == nil || sm == nil {
		return nil
	}
	if c.transGroup != nil && c.transGroup.Valid() && c.transTex0 == tex0 && c.transTex1 == tex1 && c.transTexSky == texSky && c.transMat == sm.group {
		return nil
	}
	entries := []gpu.BindGroupEntry{
		{Binding: 0, Buffer: c.drawBuf, Size: sceneClipTransDrawUniformSize},
		{Binding: 1, Buffer: pd.probeBuf, Size: render3d.ProbeIBLUniformSize},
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
		delete(r.clip.pipes, base)
	}
	desc, ok := r.clip.descs[base]
	if !ok {
		return base
	}
	srcAny, ok := compiledWGSLSource.Load(desc.Fragment.Module)
	if !ok {
		return base
	}
	clipSrc, err := withSceneClipPlanesWGSL(srcAny.(string))
	if err != nil {
		return nil
	}
	mod, err := compileCachedWGSL(clipSrc)
	if err != nil {
		return nil
	}
	if desc.Vertex.Module == desc.Fragment.Module {
		desc.Vertex.Module = mod
	}
	desc.Fragment.Module = mod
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
	return p
}

func (r *Renderer) partDrawPipelineAndGroup(pr *partRecord, pd *partDraw, basePipe *gpu.Pipeline) (*gpu.Pipeline, *gpu.BindGroup) {
	pipe := r.blendPipeline(basePipe, pr.part.Material.Blend)
	if !r.partNeedsClip(pr) {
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
