package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// LineDrawable is a 3D line primitive (such as a glTF ModeLines, ModeLineStrip,
// or ModeLineLoop primitive) attached to a scene node. Renderer draws it
// depth-tested at Node's world transform, honoring node visibility, layer
// masks, SkipFrustumCull, RenderOrder, viewport/scissor rectangles, and
// Material.AlphaMode.
type LineDrawable struct {
	// Node is the scene node the line geometry is drawn at.
	Node *scene3d.Node
	// Object is the ID of the scene object that owns this line primitive.
	Object string
	// Mesh holds the CPU line geometry (positions, optional per-vertex colors,
	// arc-length distances, and indices).
	Mesh render3d.LineMesh
	// Material supplies the line's base color, emissive color, alpha mode,
	// alpha cutoff, render queue offset, and depth state.
	Material Material
	// MaterialID identifies Material among the materials of one Built, as Part.MaterialID does, when HasMaterialID is true. ExportGLB writes one glTF material per ID, shared by the parts, point clouds and lines of that ID, so give every drawable of one ID the same Material; lines with equal geometry and ID share one glTF mesh. Build sets it for glTF line primitives.
	MaterialID uint32
	// HasMaterialID reports whether MaterialID is set. Without it ExportGLB writes Material as a glTF material of this line's own.
	HasMaterialID bool
	// LocalBounds is the object-space AABB enclosing Mesh.
	LocalBounds math3d.AABB
	// Custom holds application-specific per-vertex attributes (names starting
	// with "_", such as _RADIUS). ExportGLB writes them back alongside
	// POSITION, COLOR_0, and indices.
	Custom map[string]render3d.VertexAttribute

	materialKey  materialKey
	materialName string
}

// appendMeshLines ingests glTF ModeLines, ModeLineStrip, and ModeLineLoop
// primitives from mesh mi onto node at and appends them to g.built.Lines.
func (g *gltfObject) appendMeshLines(id string, at *scene3d.Node, mi int) error {
	if mi < 0 || mi >= len(g.doc.Meshes) {
		return nil
	}
	gm := &g.doc.Meshes[mi]
	for pi := range gm.Primitives {
		prim := &gm.Primitives[pi]
		var mode render3d.LineMode
		switch prim.Mode {
		case gltf.ModeLines:
			mode = render3d.LineModeSegments
		case gltf.ModeLineStrip:
			mode = render3d.LineModeStrip
		case gltf.ModeLineLoop:
			mode = render3d.LineModeLoop
		default:
			continue
		}
		if len(prim.Positions) == 0 {
			continue
		}

		var (
			mat     Material
			matID   uint32
			matKey  materialKey
			matName string
			err     error
		)
		if g.override != "" && !g.overlay {
			mat, matID, matKey, err = g.overrideMaterial()
		} else {
			mat, matID, matKey, err = g.gltfMaterial(prim.Material)
			if prim.Material >= 0 && prim.Material < len(g.doc.Materials) {
				matName = g.doc.Materials[prim.Material].Name
			}
			if err == nil && g.override != "" {
				mat, matID, matKey, err = g.overlayMaterial(mat, matKey)
			}
		}
		if err != nil {
			return fmt.Errorf("mesh %d (%q) line primitive %d: %w", mi, gm.Name, pi, err)
		}

		lm, ok, err := lineMeshFromGLTFPrimitive(mode, prim, mat.AlphaMode)
		if err != nil {
			return fmt.Errorf("mesh %d (%q) line primitive %d: %w", mi, gm.Name, pi, err)
		}
		if !ok {
			continue
		}
		bounds := lm.Bounds()
		if at != nil && !bounds.Empty() {
			if existing := at.LocalBounds; !existing.Empty() {
				at.SetLocalBounds(existing.Union(bounds))
			} else {
				at.SetLocalBounds(bounds)
			}
		}
		custom := customFromGLTF(prim)
		if len(custom) > 0 {
			if err := validateExtraCustomAttributes(custom, len(prim.Positions)); err != nil {
				return fmt.Errorf("mesh %d (%q) line primitive %d: %w", mi, gm.Name, pi, err)
			}
			if len(lm.Positions) < len(prim.Positions) {
				trimmed := make(map[string]render3d.VertexAttribute, len(custom))
				for name, a := range custom {
					n := len(lm.Positions) * a.Components
					a.Data = slices.Clone(a.Data[:n])
					trimmed[name] = a
				}
				custom = trimmed
			}
		}
		g.built.Lines = append(g.built.Lines, &LineDrawable{
			Node:          at,
			Object:        id,
			Mesh:          lm,
			Material:      mat,
			MaterialID:    matID,
			HasMaterialID: true,
			LocalBounds:   bounds,
			Custom:        custom,
			materialKey:   matKey,
			materialName:  matName,
		})
	}
	return nil
}

func lineMeshFromGLTFPrimitive(mode render3d.LineMode, prim *gltf.Primitive, alphaMode render3d.AlphaMode) (render3d.LineMesh, bool, error) {
	pos := slices.Clone(prim.Positions)
	var indices []uint32
	if len(prim.Indices) > 0 {
		indices = slices.Clone(prim.Indices)
	}

	count := len(pos)
	if len(indices) > 0 {
		count = len(indices)
	}
	if mode == render3d.LineModeSegments {
		if count < 2 {
			return render3d.LineMesh{}, false, nil
		}
		if count%2 != 0 {
			if len(indices) > 0 {
				indices = indices[:count-1]
			} else {
				pos = pos[:count-1]
			}
		}
	} else if count < 2 {
		return render3d.LineMesh{}, false, nil
	}

	var linCols [][4]float32
	if len(prim.Colors0) > 0 {
		if len(prim.Colors0) < len(pos) {
			return render3d.LineMesh{}, false, fmt.Errorf("%d COLOR_0 values for %d positions", len(prim.Colors0), len(pos))
		}
		linCols = make([][4]float32, len(pos))
		for i := range pos {
			c := prim.Colors0[i]
			a := c.W
			if alphaMode == render3d.AlphaOpaque {
				a = 1
			}
			linCols[i] = [4]float32{c.X, c.Y, c.Z, a}
		}
	}

	lm := render3d.LineMesh{
		Mode:         mode,
		Positions:    pos,
		LinearColors: linCols,
		Indices:      indices,
	}
	if err := lm.Validate(); err != nil {
		return render3d.LineMesh{}, false, err
	}
	// Leave Distances empty on indexed meshes with shared vertices so
	// UploadLineMesh unrolls exact monotonic per-segment arc lengths cleanly.
	if !lineMeshReusesVertices(lm) {
		lm.ComputeLineDistances()
	}
	return lm, true, nil
}

func lineMeshReusesVertices(m render3d.LineMesh) bool {
	if len(m.Indices) == 0 {
		return false
	}
	seen := make([]bool, len(m.Positions))
	for _, idx := range m.Indices {
		if uint64(idx) >= uint64(len(seen)) || seen[idx] {
			return true
		}
		seen[idx] = true
	}
	return false
}

type gpuLineItem struct {
	src         *LineDrawable
	gpuMesh     *render3d.GPULineMesh
	world       math3d.Mat4
	depthSq     float32
	renderOrder int
	queueOffset int
	visible     bool
}

type lineDrawRef struct {
	handleSlot uint32
	itemIdx    int
}

type linePipeKey struct {
	colorFmt     gpu.TextureFormat
	depthFmt     gpu.TextureFormat
	sampleCount  int
	linearOutput bool
	blend        bool
	noDepth      bool
	depthWrite   bool
}

type rendererLines struct {
	opaqueOrder        []lineDrawRef
	opaqueOverlayOrder []lineDrawRef
	blendOrder         []lineDrawRef
	blendOverlayOrder  []lineDrawRef
	pipes              map[linePipeKey]*render3d.LinePipeline
	retiredPipes       []*render3d.LinePipeline
	frameStarted       bool
}

func (r *Renderer) setupHandleLines(slot uint32, lines []*LineDrawable) error {
	if len(lines) == 0 {
		return nil
	}
	he := &r.handles[slot]
	for i, ld := range lines {
		if ld == nil {
			continue
		}
		gm, err := render3d.UploadLineMesh(nil, r.dev, ld.Mesh, render3d.LineUpload{
			Label:    fmt.Sprintf("%s.line.%d.%d", r.label, slot, i),
			Retained: r.opts.Retained,
		})
		if err != nil {
			r.releaseHandleLines(he)
			return fmt.Errorf("scenemodel: object %q line %d: %w", ld.Object, i, err)
		}
		r.residentBufferBytes += gm.ByteSize()
		he.lines = append(he.lines, gpuLineItem{
			src:     ld,
			gpuMesh: gm,
		})
	}
	return nil
}

func (r *Renderer) releaseHandleLines(he *handleEntry) {
	for i := range he.lines {
		gm := he.lines[i].gpuMesh
		if gm != nil {
			if sz := gm.ByteSize(); r.residentBufferBytes >= sz {
				r.residentBufferBytes -= sz
			} else {
				r.residentBufferBytes = 0
			}
			_ = gm.Close()
			he.lines[i].gpuMesh = nil
		}
	}
	clear(he.lines)
	he.lines = he.lines[:0]
}

func (r *Renderer) prepareLines(cam *scene3d.Camera, layerMask uint32) {
	r.lines.opaqueOrder = r.lines.opaqueOrder[:0]
	r.lines.opaqueOverlayOrder = r.lines.opaqueOverlayOrder[:0]
	r.lines.blendOrder = r.lines.blendOrder[:0]
	r.lines.blendOverlayOrder = r.lines.blendOverlayOrder[:0]
	if cam == nil {
		return
	}
	frustum := cam.Frustum()
	camPos := cam.Pos

	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for i := range he.lines {
			it := &he.lines[i]
			it.visible = false
			ld := it.src
			if ld == nil || ld.Node == nil || it.gpuMesh == nil || !it.gpuMesh.Valid() {
				continue
			}
			if !ld.Node.EffectiveVisible() || !ld.Node.EffectiveEnabled() {
				continue
			}
			layer := render3d.EffectiveLayer(ld.Node.Layer)
			if layerMask&layer == 0 {
				continue
			}
			world := ld.Node.WorldMatrix()
			worldBounds := ld.LocalBounds.Transform(world)
			if !nodeEffectiveSkipFrustumCull(ld.Node) && !ld.LocalBounds.Empty() && !frustum.IntersectsAABB(worldBounds) {
				continue
			}
			it.world = world
			it.depthSq = worldBounds.Center().DistSq(camPos)
			it.renderOrder = nodeEffectiveRenderOrder(ld.Node)
			it.queueOffset = ld.Material.RenderQueueOffset
			it.visible = true

			ref := lineDrawRef{handleSlot: hSlot, itemIdx: i}
			if ld.Material.AlphaMode == render3d.AlphaBlend {
				if ld.Material.NoDepthTest {
					r.lines.blendOverlayOrder = append(r.lines.blendOverlayOrder, ref)
				} else {
					r.lines.blendOrder = append(r.lines.blendOrder, ref)
				}
			} else {
				if ld.Material.NoDepthTest {
					r.lines.opaqueOverlayOrder = append(r.lines.opaqueOverlayOrder, ref)
				} else {
					r.lines.opaqueOrder = append(r.lines.opaqueOrder, ref)
				}
			}
		}
	}

	sortOpaque := func(list []lineDrawRef) {
		if len(list) <= 1 {
			return
		}
		slices.SortStableFunc(list, func(a, b lineDrawRef) int {
			ia := &r.handles[a.handleSlot].lines[a.itemIdx]
			ib := &r.handles[b.handleSlot].lines[b.itemIdx]
			if c := cmp.Compare(ia.renderOrder, ib.renderOrder); c != 0 {
				return c
			}
			return cmp.Compare(ia.queueOffset, ib.queueOffset)
		})
	}
	sortBlend := func(list []lineDrawRef) {
		if len(list) <= 1 {
			return
		}
		slices.SortStableFunc(list, func(a, b lineDrawRef) int {
			ia := &r.handles[a.handleSlot].lines[a.itemIdx]
			ib := &r.handles[b.handleSlot].lines[b.itemIdx]
			if c := cmp.Compare(ia.renderOrder, ib.renderOrder); c != 0 {
				return c
			}
			if c := cmp.Compare(ia.queueOffset, ib.queueOffset); c != 0 {
				return c
			}
			return cmp.Compare(ib.depthSq, ia.depthSq)
		})
	}

	sortOpaque(r.lines.opaqueOrder)
	sortOpaque(r.lines.opaqueOverlayOrder)
	sortBlend(r.lines.blendOrder)
	sortBlend(r.lines.blendOverlayOrder)
}

func (r *Renderer) hasVisibleOpaqueLines() bool {
	return (len(r.lines.opaqueOrder) > 0 || len(r.lines.opaqueOverlayOrder) > 0) && !r.shading.auxiliary()
}

func (r *Renderer) hasVisibleTransparentDepthLines() bool {
	return len(r.lines.blendOrder) > 0 && !r.shading.auxiliary()
}

func (r *Renderer) hasVisibleTransparentOverlayLines() bool {
	return len(r.lines.blendOverlayOrder) > 0 && !r.shading.auxiliary()
}

func (r *Renderer) hasVisibleTransparentLines() bool {
	return (len(r.lines.blendOrder) > 0 || len(r.lines.blendOverlayOrder) > 0) && !r.shading.auxiliary()
}

func (r *Renderer) beginFrameLines() {
	r.lines.frameStarted = true
	for _, p := range r.lines.pipes {
		if p != nil {
			p.BeginFrame()
		}
	}
	for i, p := range r.lines.retiredPipes {
		if p != nil {
			_ = p.Close()
			r.lines.retiredPipes[i] = nil
		}
	}
	r.lines.retiredPipes = r.lines.retiredPipes[:0]
}

func (r *Renderer) linePipelineFor(blend, noDepth, depthWrite bool) (*render3d.LinePipeline, error) {
	colorFmt := r.colorFormatFor(r.shading)
	if colorFmt == gpu.FormatUndefined {
		colorFmt = gpu.FormatRGBA8Unorm
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	sampleCount := r.sampleCountFor(r.shading)
	linearOutput := r.opts.LinearOutput && (r.bloomPost == nil || r.shading == ShadingLit)

	key := linePipeKey{
		colorFmt:     colorFmt,
		depthFmt:     depthFmt,
		sampleCount:  sampleCount,
		linearOutput: linearOutput,
		blend:        blend,
		noDepth:      noDepth,
		depthWrite:   depthWrite,
	}
	if r.lines.pipes != nil {
		if p, ok := r.lines.pipes[key]; ok {
			if p != nil && p.Valid() {
				return p, nil
			}
			if p != nil {
				// Defer closing stale pipeline until BeginFrame/Close so earlier
				// draws in the same encoder never reference a closed pipeline.
				r.lines.retiredPipes = append(r.lines.retiredPipes, p)
			}
			delete(r.lines.pipes, key)
		}
	}

	dw := depthWrite
	p, err := render3d.NewLinePipeline(nil, r.dev, render3d.LinePipelineOptions{
		Label:        fmt.Sprintf("%s.lines.%s.%dx", r.label, colorFmt.String(), sampleCount),
		ColorFormat:  colorFmt,
		DepthFormat:  depthFmt,
		DepthWrite:   &dw,
		NoDepthTest:  noDepth,
		AlphaBlend:   blend,
		SampleCount:  sampleCount,
		LinearOutput: linearOutput,
		CameraLayout: r.cam.Layout(),
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	if r.lines.frameStarted {
		p.BeginFrame()
	}
	if r.lines.pipes == nil {
		r.lines.pipes = make(map[linePipeKey]*render3d.LinePipeline, 4)
	}
	r.lines.pipes[key] = p
	return p, nil
}

func (r *Renderer) lineViewportResolution() math3d.Vec2 {
	if r.hasViewportRect && r.vpRectW > 0 && r.vpRectH > 0 {
		return math3d.Vec2{X: r.vpRectW, Y: r.vpRectH}
	}
	w, h := r.effectiveViewport()
	return math3d.Vec2{X: w, Y: h}
}

// lineMaterialColors separates multiplicative linear BaseColor tint from
// additive linear Emissive (which is not multiplied by vertex COLOR_0).
// For AlphaOpaque, alpha is forced to 1 so baseColorFactor.a == 0 or pure
// emissive opaque lines are never discarded; for AlphaBlend and AlphaMask,
// zero BaseColor is preserved verbatim rather than substituted with opaque white.
func lineMaterialColors(m Material) (tint math3d.Vec4, emissive math3d.Vec3) {
	emissive = m.Emissive
	if m.AlphaMode == render3d.AlphaOpaque {
		if m.BaseColor == (math3d.Vec4{}) && m.Emissive == (math3d.Vec3{}) {
			return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}, emissive
		}
		return math3d.Vec4{X: m.BaseColor.X, Y: m.BaseColor.Y, Z: m.BaseColor.Z, W: 1}, emissive
	}
	return m.BaseColor, emissive
}

func (r *Renderer) drawLineRefs(pass *gpu.RenderPass, order []lineDrawRef, blend bool) {
	if len(order) == 0 || r.shading.auxiliary() || pass == nil || r.cam == nil {
		return
	}
	res := r.lineViewportResolution()
	for _, ref := range order {
		if int(ref.handleSlot) >= len(r.handles) {
			continue
		}
		he := &r.handles[ref.handleSlot]
		if !he.alive || ref.itemIdx < 0 || ref.itemIdx >= len(he.lines) {
			continue
		}
		it := &he.lines[ref.itemIdx]
		if !it.visible || it.src == nil || it.gpuMesh == nil {
			continue
		}
		mat := it.src.Material
		noDepth := mat.NoDepthTest
		depthWrite := !blend
		switch mat.DepthWrite {
		case DepthWriteOn:
			depthWrite = true
		case DepthWriteOff:
			depthWrite = false
		}
		pipe, err := r.linePipelineFor(blend, noDepth, depthWrite)
		if err != nil {
			continue
		}
		tint, emissive := lineMaterialColors(mat)
		drawOpts := render3d.LineDrawOptions{
			Model:      it.world,
			Color:      tint,
			Emissive:   emissive,
			Opacity:    1,
			Resolution: res,
		}
		if mat.AlphaMode == render3d.AlphaMask {
			drawOpts.AlphaCutoff = sanitizeAlphaCutoff(mat.AlphaCutoff)
		}
		_ = pipe.Draw(pass, r.cam.BindGroup(), it.gpuMesh, drawOpts)
	}
}

func (r *Renderer) drawLinesOpaque(pass *gpu.RenderPass) {
	r.drawLineRefs(pass, r.lines.opaqueOrder, false)
}

func (r *Renderer) drawLinesOpaqueOverlay(pass *gpu.RenderPass) {
	r.drawLineRefs(pass, r.lines.opaqueOverlayOrder, false)
}

func (r *Renderer) drawLinesTransparent(pass *gpu.RenderPass) {
	r.drawLineRefs(pass, r.lines.blendOrder, true)
}

func (r *Renderer) drawLinesTransparentOverlay(pass *gpu.RenderPass) {
	r.drawLineRefs(pass, r.lines.blendOverlayOrder, true)
}

func (r *Renderer) closeLines() error {
	var err error
	r.lines.opaqueOrder = nil
	r.lines.opaqueOverlayOrder = nil
	r.lines.blendOrder = nil
	r.lines.blendOverlayOrder = nil
	for k, p := range r.lines.pipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.lines.pipes, k)
	}
	for i, p := range r.lines.retiredPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
			r.lines.retiredPipes[i] = nil
		}
	}
	r.lines.retiredPipes = r.lines.retiredPipes[:0]
	return err
}
