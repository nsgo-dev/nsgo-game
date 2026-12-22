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
// masks, viewport/scissor rectangles, and Material.AlphaMode.
type LineDrawable struct {
	// Node is the scene node the line geometry is drawn at.
	Node *scene3d.Node
	// Object is the ID of the scene object that owns this line primitive.
	Object string
	// Mesh holds the CPU line geometry (positions, optional per-vertex colors,
	// arc-length distances, and indices).
	Mesh render3d.LineMesh
	// Material supplies the line's base color, emissive color, alpha mode,
	// alpha cutoff, and depth state.
	Material Material
	// LocalBounds is the object-space AABB enclosing Mesh.
	LocalBounds math3d.AABB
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
			mat    Material
			matKey materialKey
			err    error
		)
		if g.override != "" && !g.overlay {
			mat, _, _, err = g.overrideMaterial()
		} else {
			mat, _, matKey, err = g.gltfMaterial(prim.Material)
			if err == nil && g.override != "" {
				mat, _, _, err = g.overlayMaterial(mat, matKey)
			}
		}
		if err != nil {
			return fmt.Errorf("mesh %d (%q) line primitive %d: %w", mi, gm.Name, pi, err)
		}

		lm, ok, err := lineMeshFromGLTFPrimitive(mode, prim)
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
		g.built.Lines = append(g.built.Lines, &LineDrawable{
			Node:        at,
			Object:      id,
			Mesh:        lm,
			Material:    mat,
			LocalBounds: bounds,
		})
	}
	return nil
}

func lineMeshFromGLTFPrimitive(mode render3d.LineMode, prim *gltf.Primitive) (render3d.LineMesh, bool, error) {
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
			linCols[i] = [4]float32{c.X, c.Y, c.Z, c.W}
		}
	}

	lm := render3d.LineMesh{
		Mode:         mode,
		Positions:    pos,
		LinearColors: linCols,
		Indices:      indices,
	}
	lm.ComputeLineDistances()
	if err := lm.Validate(); err != nil {
		return render3d.LineMesh{}, false, err
	}
	return lm, true, nil
}

type gpuLineItem struct {
	src     *LineDrawable
	gpuMesh *render3d.GPULineMesh
	world   math3d.Mat4
	depthSq float32
	visible bool
}

type rendererLines struct {
	items       []gpuLineItem
	opaqueOrder []int
	blendOrder  []int
	// pipes indexes lazily created LinePipelines by (blend<<2 | noDepth<<1 | depthWrite).
	pipes [8]*render3d.LinePipeline
}

func linePipeSlot(blend, noDepth, depthWrite bool) int {
	idx := 0
	if blend {
		idx |= 4
	}
	if noDepth {
		idx |= 2
	}
	if depthWrite {
		idx |= 1
	}
	return idx
}

func (r *Renderer) setupLines(opts RendererOptions) error {
	if len(r.built.Lines) == 0 {
		return nil
	}
	items := make([]gpuLineItem, 0, len(r.built.Lines))
	for i, ld := range r.built.Lines {
		if ld == nil {
			continue
		}
		gm, err := render3d.UploadLineMesh(nil, r.dev, ld.Mesh, render3d.LineUpload{
			Label:    fmt.Sprintf("%s.line.%d", r.label, i),
			Retained: opts.Retained,
		})
		if err != nil {
			for _, it := range items {
				if it.gpuMesh != nil {
					if sz := it.gpuMesh.ByteSize(); r.residentBufferBytes >= sz {
						r.residentBufferBytes -= sz
					}
					_ = it.gpuMesh.Close()
				}
			}
			return fmt.Errorf("scenemodel: object %q line %d: %w", ld.Object, i, err)
		}
		r.residentBufferBytes += gm.ByteSize()
		items = append(items, gpuLineItem{
			src:     ld,
			gpuMesh: gm,
		})
	}
	r.lines.items = items
	return nil
}

func (r *Renderer) prepareLines(cam *scene3d.Camera, layerMask uint32) {
	r.lines.opaqueOrder = r.lines.opaqueOrder[:0]
	r.lines.blendOrder = r.lines.blendOrder[:0]
	if len(r.lines.items) == 0 || cam == nil {
		return
	}
	frustum := cam.Frustum()
	camPos := cam.Pos

	for i := range r.lines.items {
		it := &r.lines.items[i]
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
		if !ld.LocalBounds.Empty() && !frustum.IntersectsAABB(worldBounds) {
			continue
		}
		it.world = world
		it.depthSq = worldBounds.Center().DistSq(camPos)
		it.visible = true
		if ld.Material.AlphaMode == render3d.AlphaBlend {
			r.lines.blendOrder = append(r.lines.blendOrder, i)
		} else {
			r.lines.opaqueOrder = append(r.lines.opaqueOrder, i)
		}
	}

	if len(r.lines.blendOrder) > 1 {
		slices.SortStableFunc(r.lines.blendOrder, func(a, b int) int {
			return cmp.Compare(r.lines.items[b].depthSq, r.lines.items[a].depthSq)
		})
	}
}

func (r *Renderer) hasVisibleOpaqueLines() bool {
	return len(r.lines.opaqueOrder) > 0 && !r.shading.auxiliary()
}

func (r *Renderer) hasVisibleTransparentLines() bool {
	return len(r.lines.blendOrder) > 0 && !r.shading.auxiliary()
}

func (r *Renderer) linePipelineFor(blend, noDepth, depthWrite bool) (*render3d.LinePipeline, error) {
	slot := linePipeSlot(blend, noDepth, depthWrite)
	if p := r.lines.pipes[slot]; p != nil && p.Valid() {
		return p, nil
	}
	depthFmt := r.opts.DepthFormat
	if depthFmt == gpu.FormatUndefined {
		depthFmt = gpu.FormatDepth24Plus
	}
	dw := depthWrite
	p, err := render3d.NewLinePipeline(nil, r.dev, render3d.LinePipelineOptions{
		Label:        fmt.Sprintf("%s.lines.%d", r.label, slot),
		ColorFormat:  r.opts.ColorFormat,
		DepthFormat:  depthFmt,
		DepthWrite:   &dw,
		NoDepthTest:  noDepth,
		AlphaBlend:   blend,
		SampleCount:  r.opts.SampleCount,
		LinearOutput: r.opts.LinearOutput,
		CameraLayout: r.cam.Layout(),
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	r.lines.pipes[slot] = p
	return p, nil
}

func (r *Renderer) lineViewportResolution() math3d.Vec2 {
	if r.hasViewportRect && r.vpRectW > 0 && r.vpRectH > 0 {
		return math3d.Vec2{X: r.vpRectW, Y: r.vpRectH}
	}
	w, h := r.effectiveViewport()
	return math3d.Vec2{X: w, Y: h}
}

func lineMaterialColor(m Material) math3d.Vec4 {
	if m.BaseColor == (math3d.Vec4{}) && m.Emissive == (math3d.Vec3{}) {
		return math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1}
	}
	return math3d.Vec4{
		X: m.BaseColor.X + m.Emissive.X,
		Y: m.BaseColor.Y + m.Emissive.Y,
		Z: m.BaseColor.Z + m.Emissive.Z,
		W: m.BaseColor.W,
	}
}

func (r *Renderer) drawLineItems(pass *gpu.RenderPass, order []int, blend bool) {
	if len(order) == 0 || r.shading.auxiliary() || pass == nil || r.cam == nil {
		return
	}
	res := r.lineViewportResolution()
	for _, idx := range order {
		it := &r.lines.items[idx]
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
		drawOpts := render3d.LineDrawOptions{
			Model:      it.world,
			Color:      lineMaterialColor(mat),
			Opacity:    1,
			Resolution: res,
		}
		if mat.AlphaMode == render3d.AlphaMask && mat.AlphaCutoff > 0 {
			drawOpts.AlphaCutoff = mat.AlphaCutoff
		}
		_ = pipe.Draw(pass, r.cam.BindGroup(), it.gpuMesh, drawOpts)
	}
}

func (r *Renderer) drawLinesOpaque(pass *gpu.RenderPass) {
	r.drawLineItems(pass, r.lines.opaqueOrder, false)
}

func (r *Renderer) drawLinesTransparent(pass *gpu.RenderPass) {
	r.drawLineItems(pass, r.lines.blendOrder, true)
}

func (r *Renderer) closeLines() error {
	var err error
	for i := range r.lines.items {
		gm := r.lines.items[i].gpuMesh
		if gm != nil {
			if sz := gm.ByteSize(); r.residentBufferBytes >= sz {
				r.residentBufferBytes -= sz
			} else {
				r.residentBufferBytes = 0
			}
			err = errors.Join(err, gm.Close())
			r.lines.items[i].gpuMesh = nil
		}
	}
	r.lines.items = nil
	r.lines.opaqueOrder = nil
	r.lines.blendOrder = nil
	for i, p := range r.lines.pipes {
		if p != nil {
			err = errors.Join(err, p.Close())
			r.lines.pipes[i] = nil
		}
	}
	return err
}
