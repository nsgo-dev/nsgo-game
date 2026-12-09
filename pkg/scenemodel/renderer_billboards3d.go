package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/game/pkg/math3d"
	"github.com/nsgo-dev/game/pkg/render3d"
	"github.com/nsgo-dev/game/pkg/scene3d"
	"github.com/nsgo-dev/game/pkg/sceneformat"
	"github.com/nsgo-dev/game/pkg/text"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/gpu"
)

// billboardPipeKey selects a label or sprite pipeline: both alpha-blend unlit, double-sided and depth-tested without depth writes, so only the target varies.
type billboardPipeKey struct {
	text        bool
	colorFormat gpu.TextureFormat
	sampleCount int
	linear      bool
}

// gpuLabel3D holds the GPU resources of one Label3D: an atlas and a glyph batch for each page of its font.
type gpuLabel3D struct {
	src     *Label3D
	atlases []*render3d.GPUSDFTextAtlas
	batches []*render3d.GPUSDFTextBatch
	quads   []text.WorldQuad
}

// gpuSprite3D holds the GPU resources of one Sprite3D.
type gpuSprite3D struct {
	src   *Sprite3D
	tex   *render3d.GPUTexture
	samp  *render3d.GPUSampler
	group *gpu.BindGroup
	batch *render3d.GPUBillboardBatch
	inst  []render3d.BillboardInstance
}

// billboardDraw is one prepared label page or sprite, drawn in back-to-front order with the blended parts.
type billboardDraw struct {
	name  string
	text  bool
	pipe  *gpu.Pipeline
	group *gpu.BindGroup
	label *render3d.GPUSDFTextBatch
	quad  *render3d.GPUBillboardBatch
	count int
	depth float32
}

// setupHandleBillboards creates the GPU resources of b's labels and sprites for handle slot.
func (r *Renderer) setupHandleBillboards(slot uint32, b *Built) error {
	he := &r.handles[slot]
	retained := r.opts.Retained
	for i, l := range b.Labels3D {
		if l == nil || l.Font == nil {
			continue
		}
		gl := gpuLabel3D{src: l}
		for page := range l.Font.PageCount() {
			label := fmt.Sprintf("%s.label3d.%d.%d.%d", r.label, slot, i, page)
			atlas, err := render3d.NewGPUSDFTextAtlas(nil, r.dev, l.Font, page, render3d.GPUSDFTextAtlasOptions{Label: label, Retained: retained})
			if err != nil {
				closeLabel3D(&gl)
				return fmt.Errorf("scenemodel: object %q label3d atlas: %w", l.Object, err)
			}
			gl.atlases = append(gl.atlases, atlas)
			batch, err := render3d.NewGPUSDFTextBatch(nil, r.dev, render3d.GPUSDFTextBatchOptions{Label: label + ".glyphs", Capacity: max(len(l.Doc.Text), 1), Retained: retained})
			if err != nil {
				closeLabel3D(&gl)
				return fmt.Errorf("scenemodel: object %q label3d glyph buffer: %w", l.Object, err)
			}
			gl.batches = append(gl.batches, batch)
		}
		he.labels3D = append(he.labels3D, gl)
	}
	for i, s := range b.Sprites3D {
		if s == nil || s.Texture == nil {
			continue
		}
		label := fmt.Sprintf("%s.sprite3d.%d.%d", r.label, slot, i)
		gs := gpuSprite3D{src: s}
		var err error
		if gs.tex, err = r.uploadTextureSync(label+".tex", s.Texture, true); err != nil {
			return fmt.Errorf("scenemodel: object %q sprite3d texture: %w", s.Object, err)
		}
		sopts := s.Texture.Sampler
		sopts.Label = label + ".samp"
		sopts.Retained = retained
		if gs.samp, err = render3d.NewGPUSampler(nil, r.dev, sopts); err != nil {
			closeSprite3D(&gs)
			return fmt.Errorf("scenemodel: object %q sprite3d sampler: %w", s.Object, err)
		}
		layout, err := r.ensureBillboardTexLayout()
		if err != nil {
			closeSprite3D(&gs)
			return err
		}
		if gs.group, err = render3d.BindTexture(nil, r.dev, layout, gs.tex, gs.samp); err != nil {
			closeSprite3D(&gs)
			return fmt.Errorf("scenemodel: object %q sprite3d bind group: %w", s.Object, err)
		}
		if gs.batch, err = render3d.NewGPUBillboardBatch(nil, r.dev, render3d.GPUBillboardBatchOptions{Label: label + ".batch", Capacity: 1, Retained: retained}); err != nil {
			closeSprite3D(&gs)
			return fmt.Errorf("scenemodel: object %q sprite3d instance buffer: %w", s.Object, err)
		}
		he.sprites3D = append(he.sprites3D, gs)
	}
	return nil
}

func closeLabel3D(gl *gpuLabel3D) {
	for _, b := range gl.batches {
		_ = b.Close()
	}
	for _, a := range gl.atlases {
		_ = a.Close()
	}
	gl.batches, gl.atlases = nil, nil
}

func closeSprite3D(gs *gpuSprite3D) {
	if gs.batch != nil {
		_ = gs.batch.Close()
	}
	if gs.group != nil {
		_ = gs.group.Close()
	}
	if gs.samp != nil {
		_ = gs.samp.Close()
	}
	if gs.tex != nil {
		_ = gs.tex.Close()
	}
	*gs = gpuSprite3D{}
}

func (r *Renderer) releaseHandleBillboards(he *handleEntry) {
	for i := range he.labels3D {
		closeLabel3D(&he.labels3D[i])
	}
	clear(he.labels3D)
	he.labels3D = he.labels3D[:0]
	for i := range he.sprites3D {
		closeSprite3D(&he.sprites3D[i])
	}
	clear(he.sprites3D)
	he.sprites3D = he.sprites3D[:0]
	r.billboardDraws = r.billboardDraws[:0]
}

func (r *Renderer) closeBillboards() error {
	var err error
	for k, p := range r.billboardPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.billboardPipes, k)
	}
	if r.billboardTexLayout != nil {
		err = errors.Join(err, r.billboardTexLayout.Close())
		r.billboardTexLayout = nil
	}
	if r.sdfAtlasLayout != nil {
		err = errors.Join(err, r.sdfAtlasLayout.Close())
		r.sdfAtlasLayout = nil
	}
	r.billboardDraws = nil
	return err
}

func (r *Renderer) ensureBillboardTexLayout() (*gpu.BindGroupLayout, error) {
	if r.billboardTexLayout != nil {
		return r.billboardTexLayout, nil
	}
	layout, err := render3d.BillboardTextureBindGroupLayout(nil, r.dev)
	if err != nil {
		return nil, fmt.Errorf("scenemodel: sprite3d texture layout: %w", err)
	}
	r.billboardTexLayout = layout
	return layout, nil
}

// ensureBillboardPipeline returns the label (textPipe) or sprite pipeline for the current shading's target.
func (r *Renderer) ensureBillboardPipeline(textPipe bool) (*gpu.Pipeline, error) {
	key := billboardPipeKey{
		text:        textPipe,
		colorFormat: r.colorFormatFor(r.shading),
		sampleCount: r.sampleCountFor(r.shading),
		linear:      r.opts.LinearOutput && r.shading == ShadingLit,
	}
	if p, ok := r.billboardPipes[key]; ok && p != nil {
		return p, nil
	}
	if r.billboardPipes == nil {
		r.billboardPipes = make(map[billboardPipeKey]*gpu.Pipeline)
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	var (
		pipe *gpu.Pipeline
		err  error
	)
	if textPipe {
		if r.sdfAtlasLayout == nil {
			if r.sdfAtlasLayout, err = render3d.SDFTextAtlasBindGroupLayout(nil, r.dev); err != nil {
				return nil, fmt.Errorf("scenemodel: label3d atlas layout: %w", err)
			}
		}
		pipe, err = render3d.NewSDFTextPipeline(nil, r.dev, r.cam.Layout(), r.sdfAtlasLayout, nil, render3d.SDFTextPipelineOptions{
			Label:        r.label + ".label3d",
			ColorFormat:  key.colorFormat,
			DepthFormat:  depthFmt,
			AlphaMode:    render3d.BillboardBlend,
			DoubleSided:  true,
			LinearOutput: key.linear,
			SampleCount:  key.sampleCount,
			Retained:     r.opts.Retained,
		})
		if err != nil {
			return nil, fmt.Errorf("scenemodel: label3d pipeline: %w", err)
		}
	} else {
		layout, lerr := r.ensureBillboardTexLayout()
		if lerr != nil {
			return nil, lerr
		}
		pipe, err = render3d.NewBillboardPipeline(nil, r.dev, r.cam.Layout(), layout, nil, render3d.BillboardPipelineOptions{
			Label:        r.label + ".sprite3d",
			ColorFormat:  key.colorFormat,
			DepthFormat:  depthFmt,
			AlphaMode:    render3d.BillboardBlend,
			DoubleSided:  true,
			LinearOutput: key.linear,
			SampleCount:  key.sampleCount,
			Retained:     r.opts.Retained,
		})
		if err != nil {
			return nil, fmt.Errorf("scenemodel: sprite3d pipeline: %w", err)
		}
	}
	r.billboardPipes[key] = pipe
	return pipe, nil
}

// billboardVisible reports whether a label or sprite on node n draws under the renderer's layer mask.
func (r *Renderer) billboardVisible(n *scene3d.Node, layerMask uint32) bool {
	if n == nil {
		return true
	}
	if !n.EffectiveVisible() || !n.EffectiveEnabled() {
		return false
	}
	layer := n.Layer
	if layer == 0 {
		layer = scene3d.LayerDefault
	}
	return layer&layerMask != 0
}

// billboardSortDepth is p's clip-space depth after the perspective divide, as render3d.Queue sorts the transparent parts by.
func billboardSortDepth(viewProj math3d.Mat4, p math3d.Vec3) float32 {
	clip := viewProj.MulVec4(p.Vec4(1))
	d := clip.Z
	if clip.W > 1e-9 || clip.W < -1e-9 {
		d /= clip.W
	}
	return d
}

// colorFromFloats packs sRGB channels in [0, 1] into a core.Color.
func colorFromFloats(r, g, b, a float32) core.Color {
	ch := func(v float32) uint32 { return uint32(min(max(v, 0), 1)*255 + 0.5) }
	return core.RGBA(ch(r)<<16|ch(g)<<8|ch(b), a)
}

// prepareBillboards lays out the visible labels and sprites of the active handles for cam, uploads them when writeGPU is set, and sorts them back to front for drawBlended. The auxiliary shadings draw none.
func (r *Renderer) prepareBillboards(cam *scene3d.Camera, writeGPU bool) error {
	if writeGPU {
		r.billboardDraws = r.billboardDraws[:0]
	}
	if r.shading.auxiliary() {
		return nil
	}
	layerMask := render3d.EffectiveLightMask(r.queue.LayerMask)
	viewProj := cam.ViewProj()
	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for i := range he.labels3D {
			gl := &he.labels3D[i]
			l := gl.src
			if !r.billboardVisible(l.Node, layerMask) {
				continue
			}
			cr, cg, cb, ca := billboardColor(l.Node)
			if !(ca > 0) {
				continue
			}
			world := math3d.TransformIdentity()
			if l.Node != nil {
				world = l.Node.WorldTransform()
			}
			size := l.Doc.Size
			if size == 0 {
				size = DefaultLabel3DSize
			}
			lab := render3d.Label3D{
				Font:        l.Font,
				Text:        l.Doc.Text,
				Position:    world.Pos,
				Orientation: world.Rot,
				Size:        size * absf(world.Scale.Y),
				AnchorX:     0.5,
				AnchorY:     0.5,
				Options:     text.SDFOptions{Color: colorFromFloats(cr, cg, cb, 1), Alpha: min(ca, 1), Align: text.AlignCenter},
				AlphaMode:   render3d.BillboardBlend,
				DoubleSided: true,
			}
			if !l.Doc.Billboard {
				lab.Billboard = render3d.BillboardFixed
			}
			if l.Doc.Outline != "" {
				if oc, err := core.ParseColor(l.Doc.Outline); err == nil {
					lab.Options.Outline = Label3DOutlineWidth
					lab.Options.OutlineColor = oc
				}
			}
			gl.quads = lab.AppendQuads(gl.quads[:0], cam)
			if len(gl.quads) == 0 {
				continue
			}
			depth := billboardSortDepth(viewProj, world.Pos)
			for page, batch := range gl.batches {
				n := 0
				for _, q := range gl.quads {
					if q.Page == page {
						n++
					}
				}
				if n == 0 {
					continue
				}
				if writeGPU {
					pipe, err := r.ensureBillboardPipeline(true)
					if err != nil {
						return err
					}
					if err := batch.UploadQuads(gl.quads, render3d.SDFTextUploadOptions{AlphaMode: render3d.BillboardBlend, Page: page, FilterPage: len(gl.batches) > 1}); err != nil {
						return fmt.Errorf("scenemodel: object %q label3d upload: %w", l.Object, err)
					}
					r.billboardDraws = append(r.billboardDraws, billboardDraw{name: l.Object, text: true, pipe: pipe, group: gl.atlases[page].BindGroup(), label: batch, count: int(batch.Count()), depth: depth})
				}
				r.countBillboard(n)
			}
		}
		for i := range he.sprites3D {
			gs := &he.sprites3D[i]
			s := gs.src
			if !r.billboardVisible(s.Node, layerMask) {
				continue
			}
			cr, cg, cb, ca := billboardColor(s.Node)
			if !(ca > 0) {
				continue
			}
			world := math3d.TransformIdentity()
			var flipH, flipV bool
			if s.Node != nil {
				world = s.Node.WorldTransform()
				if o := ownerDoc(s.Node); o != nil {
					flipH, flipV = o.FlipX, o.FlipY
				}
			}
			spr := render3d.Sprite3D{
				Texture:     gs.tex,
				HFrames:     s.Doc.Frames[0],
				VFrames:     s.Doc.Frames[1],
				FrameIndex:  s.Frame(),
				Position:    world.Pos,
				Orientation: world.Rot,
				Scale:       math3d.Vec2{X: world.Scale.X, Y: world.Scale.Y},
				PixelSize:   s.Doc.PixelSize,
				FlipH:       flipH,
				FlipV:       flipV,
				AlphaMode:   render3d.BillboardBlend,
				DoubleSided: true,
				Color:       colorFromFloats(cr, cg, cb, ca),
			}
			switch s.Doc.Billboard {
			case "axial":
				spr.Billboard = render3d.BillboardAxial
				spr.Axis = world.Rot.RotateVec3(math3d.Vec3Up())
			case "fixed":
				spr.Billboard = render3d.BillboardFixed
			}
			gs.inst = spr.AppendInstance(gs.inst[:0])
			if len(gs.inst) == 0 {
				continue
			}
			if writeGPU {
				pipe, err := r.ensureBillboardPipeline(false)
				if err != nil {
					return err
				}
				if err := gs.batch.Upload(gs.inst); err != nil {
					return fmt.Errorf("scenemodel: object %q sprite3d upload: %w", s.Object, err)
				}
				r.billboardDraws = append(r.billboardDraws, billboardDraw{name: s.Object, pipe: pipe, group: gs.group, quad: gs.batch, count: 1, depth: billboardSortDepth(viewProj, world.Pos)})
			}
			r.countBillboard(1)
		}
	}
	if len(r.billboardDraws) > 1 {
		slices.SortStableFunc(r.billboardDraws, func(a, b billboardDraw) int { return cmp.Compare(b.depth, a.depth) })
	}
	return nil
}

// countBillboard adds one alpha-blended draw of n quads to the frame's statistics.
func (r *Renderer) countBillboard(n int) {
	r.plan.Stats.TransparentDraws++
	r.plan.Stats.TotalDrawCalls++
	r.plan.Stats.Triangles += 2 * uint64(n)
	r.plan.Stats.Vertices += 4 * uint64(n)
}

// ownerDoc returns the scene object at or above n.
func ownerDoc(n *scene3d.Node) *sceneformat.ObjectDoc {
	for ; n != nil; n = n.Parent() {
		if o, ok := n.UserData.(*sceneformat.ObjectDoc); ok {
			return o
		}
	}
	return nil
}

func absf(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}

// hasBillboards reports whether the last Prepare left labels or sprites to draw.
func (r *Renderer) hasBillboards() bool {
	return r != nil && !r.closed && len(r.billboardDraws) > 0
}

// drawBillboard records one prepared label page or sprite into pass.
func (r *Renderer) drawBillboard(pass *gpu.RenderPass, d *billboardDraw) {
	if d.pipe == nil || d.group == nil || d.count == 0 {
		return
	}
	if fc := r.activeCapture(); fc != nil {
		kind := "sprite3d"
		if d.text {
			kind = "label3d"
		}
		if !fc.RecordDraw(render3d.CapturedDraw{
			ObjectName:    d.name,
			Mesh:          "billboard_quad",
			Material:      kind,
			Shader:        kind,
			PipelineKey:   kind + ".blend",
			BlendState:    "alpha_blend",
			DepthState:    "less/read",
			InstanceCount: d.count,
			Triangles:     uint64(2 * d.count),
			Vertices:      uint64(4 * d.count),
		}) {
			return
		}
	}
	pass.SetPipeline(d.pipe)
	pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
	pass.SetBindGroup(1, d.group)
	if d.text {
		d.label.Draw(pass)
	} else {
		d.quad.Draw(pass)
	}
}

// drawBlended records the parts of draws that test depth, as drawList does, with the prepared labels and sprites from index next on interleaved back to front by their sort depth. When final is set it also records the labels and sprites nearer than every part. It returns the index of the first label or sprite not yet recorded.
func (r *Renderer) drawBlended(pass *gpu.RenderPass, draws []render3d.ResolvedDraw, next int, final bool) int {
	if next >= len(r.billboardDraws) {
		r.drawList(pass, draws, false)
		return next
	}
	pass.PushDebugGroup("render3d.billboards3d")
	defer pass.PopDebugGroup()
	fc := r.activeCapture()
	boundCam := false
	var st drawState
	for _, rd := range draws {
		if rd.PipelineID == fogVolumePipelineID || isOverlay(rd) {
			continue
		}
		for next < len(r.billboardDraws) && r.billboardDraws[next].depth > rd.SortDepth {
			r.drawBillboard(pass, &r.billboardDraws[next])
			next++
			st, boundCam = drawState{}, false
		}
		if fc != nil && !fc.RecordDraw(r.capturedSceneDraw(rd)) {
			continue
		}
		if !boundCam {
			pass.SetBindGroup(render3d.CameraGroup, r.cam.BindGroup())
			boundCam = true
		}
		r.drawResolved(pass, &st, rd)
	}
	if final {
		for ; next < len(r.billboardDraws); next++ {
			r.drawBillboard(pass, &r.billboardDraws[next])
		}
	}
	return next
}
