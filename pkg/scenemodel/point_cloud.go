package scenemodel

import (
	"cmp"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo/gpu"
)

// PointCloudDrawable is a 3D point cloud primitive (such as a glTF ModePoints
// primitive) attached to a scene node. Renderer draws it depth-tested at Node's
// world transform, honoring node visibility, layer masks, SkipFrustumCull,
// RenderOrder, viewport/scissor rectangles, and Material properties (base color
// factor, base color texture, emissive color, alpha mode, alpha cutoff, and
// depth state).
type PointCloudDrawable struct {
	// Node is the scene node the point cloud is drawn at.
	Node *scene3d.Node
	// Object is the ID of the scene object that owns this point cloud.
	Object string
	// Cloud holds the CPU point dataset (positions, optional per-point colors
	// and per-point size multipliers).
	Cloud render3d.PointCloud
	// Material supplies base color, emissive color, optional sprite texture,
	// alpha mode, alpha cutoff, render queue offset, and depth state.
	Material Material
	// MaterialID identifies Material among the materials of one Built, as Part.MaterialID does, when HasMaterialID is true. ExportGLB writes one glTF material per ID, shared by the parts, point clouds and lines of that ID, so give every drawable of one ID the same Material; point clouds with equal points and ID share one glTF mesh. Build sets it for glTF point primitives.
	MaterialID uint32
	// HasMaterialID reports whether MaterialID is set. Without it ExportGLB writes Material as a glTF material of this point cloud's own.
	HasMaterialID bool
	// Size is the point diameter in pixels when SizeAttenuation is false, or in
	// world units when SizeAttenuation is true. Zero defaults to
	// [render3d.DefaultPointSize].
	Size float32
	// SizeAttenuation scales point diameter with perspective distance when true.
	SizeAttenuation bool
	// CircleDisc shapes each point quad into a circular disc when true.
	CircleDisc bool
	// LocalBounds is the object-space AABB enclosing Cloud.
	LocalBounds math3d.AABB
	// Custom holds additional application-specific per-point attributes (names
	// starting with "_", other than _RADIUS and _SIZE which are represented by
	// Cloud.Sizes and SizeAttenuation). ExportGLB writes them back alongside
	// POSITION, COLOR_0, and _RADIUS/_SIZE.
	Custom map[string]render3d.VertexAttribute

	materialKey  materialKey
	materialName string
}

const (
	gltfPointRadiusAttr = "_RADIUS"
	gltfPointSizeAttr   = "_SIZE"
)

// appendMeshPoints ingests glTF ModePoints primitives from mesh mi onto node at
// and appends them to g.built.PointClouds.
//
// Optional per-point scalar custom attributes control point sizing:
//   - _RADIUS (object-space radius, Blender / headless-kiln convention; takes
//     precedence when both are present): sets Cloud.Sizes to 2*radius with
//     Size=1 and SizeAttenuation=true so each point renders at its authored
//     world-space diameter.
//   - _SIZE (per-point size multiplier): sets Cloud.Sizes directly while
//     keeping Size=render3d.DefaultPointSize and SizeAttenuation=false.
func (g *gltfObject) appendMeshPoints(id string, at *scene3d.Node, mi int) error {
	if mi < 0 || mi >= len(g.doc.Meshes) {
		return nil
	}
	gm := &g.doc.Meshes[mi]
	for pi := range gm.Primitives {
		prim := &gm.Primitives[pi]
		if prim.Mode != gltf.ModePoints || len(prim.Positions) == 0 {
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
			return fmt.Errorf("mesh %d (%q) point primitive %d: %w", mi, gm.Name, pi, err)
		}

		pc, worldRadius, ok, err := pointCloudFromGLTFPrimitive(prim, mat.AlphaMode)
		if err != nil {
			return fmt.Errorf("mesh %d (%q) point primitive %d: %w", mi, gm.Name, pi, err)
		}
		if !ok {
			continue
		}
		bounds := pc.Bounds()
		nodeBounds := bounds
		if worldRadius && !nodeBounds.Empty() && len(pc.Sizes) > 0 {
			pad := 0.5 * slices.Max(pc.Sizes)
			if pad > 0 && !math.IsInf(float64(pad), 0) {
				v := math3d.Vec3{X: pad, Y: pad, Z: pad}
				nodeBounds = math3d.AABB{
					Min: nodeBounds.Min.Sub(v),
					Max: nodeBounds.Max.Add(v),
				}
			}
		}
		if at != nil && !nodeBounds.Empty() {
			if existing := at.LocalBounds; !existing.Empty() {
				at.SetLocalBounds(existing.Union(nodeBounds))
			} else {
				at.SetLocalBounds(nodeBounds)
			}
		}
		size := render3d.DefaultPointSize
		sizeAttenuation := false
		if worldRadius {
			size = 1
			sizeAttenuation = true
		}
		custom := customFromGLTF(prim)
		if len(custom) > 0 {
			delete(custom, gltfPointRadiusAttr)
			delete(custom, gltfPointSizeAttr)
			if len(custom) == 0 {
				custom = nil
			} else {
				if err := validateExtraCustomAttributes(custom, len(prim.Positions)); err != nil {
					return fmt.Errorf("mesh %d (%q) point primitive %d: %w", mi, gm.Name, pi, err)
				}
				if len(prim.Indices) > 0 {
					custom = gatherCustom(custom, prim.Indices)
				}
			}
		}
		g.built.PointClouds = append(g.built.PointClouds, &PointCloudDrawable{
			Node:            at,
			Object:          id,
			Cloud:           pc,
			Material:        mat,
			Size:            size,
			SizeAttenuation: sizeAttenuation,
			LocalBounds:     bounds,
			Custom:          custom,
			MaterialID:      matID,
			HasMaterialID:   true,
			materialKey:     matKey,
			materialName:    matName,
		})
	}
	return nil
}

func gltfPointSizeAttrValues(prim *gltf.Primitive) (values []float32, worldRadius bool, err error) {
	check := func(name string) ([]float32, bool, error) {
		if ca, ok := prim.Custom[name]; ok {
			if ca.Components != 1 {
				return nil, false, fmt.Errorf("%s must be a SCALAR attribute, got %d components", name, ca.Components)
			}
			if len(ca.Data) != len(prim.Positions) {
				return nil, false, fmt.Errorf("%d %s values for %d positions", len(ca.Data), name, len(prim.Positions))
			}
			return ca.Data, true, nil
		}
		if _, ok := prim.Attributes[name]; ok {
			return nil, false, fmt.Errorf("%s must be a SCALAR attribute", name)
		}
		return nil, false, nil
	}
	if vals, ok, err := check(gltfPointRadiusAttr); ok || err != nil {
		return vals, true, err
	}
	if vals, ok, err := check(gltfPointSizeAttr); ok || err != nil {
		return vals, false, err
	}
	return nil, false, nil
}

func pointCloudFromGLTFPrimitive(prim *gltf.Primitive, alphaMode render3d.AlphaMode) (render3d.PointCloud, bool, bool, error) {
	if len(prim.Positions) == 0 {
		return render3d.PointCloud{}, false, false, nil
	}
	hasColors := len(prim.Colors0) > 0
	if hasColors && len(prim.Colors0) < len(prim.Positions) {
		return render3d.PointCloud{}, false, false, fmt.Errorf("%d COLOR_0 values for %d positions", len(prim.Colors0), len(prim.Positions))
	}
	rawSizes, worldRadius, err := gltfPointSizeAttrValues(prim)
	if err != nil {
		return render3d.PointCloud{}, false, false, err
	}
	hasSizes := len(rawSizes) > 0
	sizeScale := float32(1)
	if worldRadius {
		sizeScale = 2
	}

	var pos []math3d.Vec3
	var linCols [][4]float32
	var sizes []float32
	if len(prim.Indices) > 0 {
		pos = make([]math3d.Vec3, len(prim.Indices))
		if hasColors {
			linCols = make([][4]float32, len(prim.Indices))
		}
		if hasSizes {
			sizes = make([]float32, len(prim.Indices))
		}
		for i, idx := range prim.Indices {
			if uint64(idx) >= uint64(len(prim.Positions)) {
				return render3d.PointCloud{}, false, false, fmt.Errorf("index %d is %d, out of range for %d positions", i, idx, len(prim.Positions))
			}
			pos[i] = prim.Positions[idx]
			if hasColors {
				c := prim.Colors0[idx]
				a := c.W
				if alphaMode == render3d.AlphaOpaque {
					a = 1
				}
				linCols[i] = [4]float32{c.X, c.Y, c.Z, a}
			}
			if hasSizes {
				sizes[i] = sanitizePointSize(rawSizes[idx] * sizeScale)
			}
		}
	} else {
		pos = slices.Clone(prim.Positions)
		if hasColors {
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
		if hasSizes {
			sizes = make([]float32, len(pos))
			for i := range pos {
				sizes[i] = sanitizePointSize(rawSizes[i] * sizeScale)
			}
		}
	}

	pc := render3d.PointCloud{
		Positions:    pos,
		LinearColors: linCols,
		Sizes:        sizes,
	}
	if err := pc.Validate(); err != nil {
		return render3d.PointCloud{}, false, false, err
	}
	return pc, worldRadius, true, nil
}

type gpuPointCloudItem struct {
	src         *PointCloudDrawable
	gpuCloud    *render3d.GPUPointCloud
	tex         *sharedTexture
	samp        *sharedSampler
	world       math3d.Mat4
	depthSq     float32
	renderOrder int
	queueOffset int
	visible     bool
}

type pointCloudDrawRef struct {
	handleSlot uint32
	itemIdx    int
}

type pointCloudPipeKey struct {
	colorFmt     gpu.TextureFormat
	depthFmt     gpu.TextureFormat
	sampleCount  int
	linearOutput bool
}

type rendererPointClouds struct {
	opaqueOrder        []pointCloudDrawRef
	opaqueOverlayOrder []pointCloudDrawRef
	blendOrder         []pointCloudDrawRef
	blendOverlayOrder  []pointCloudDrawRef
	pipes              map[pointCloudPipeKey]*render3d.PointsPipeline
	retiredPipes       []*render3d.PointsPipeline
	frameStarted       bool
}

func (r *Renderer) setupHandlePointClouds(slot uint32, clouds []*PointCloudDrawable) error {
	if len(clouds) == 0 {
		return nil
	}
	he := &r.handles[slot]
	for i, pd := range clouds {
		if pd == nil {
			continue
		}
		gc, err := render3d.UploadPointCloud(nil, r.dev, pd.Cloud, render3d.PointCloudUpload{
			Label:    fmt.Sprintf("%s.points.%d.%d", r.label, slot, i),
			Retained: r.opts.Retained,
		})
		if err != nil {
			r.releaseHandlePointClouds(he)
			return fmt.Errorf("scenemodel: object %q point cloud %d: %w", pd.Object, i, err)
		}
		var st *sharedTexture
		var ss *sharedSampler
		if pd.Material.BaseColorTexture != nil {
			st, err = r.acquireTexture(pd.Object, pd.Material.BaseColorTexture, true, 0, false)
			if err != nil {
				_ = gc.Close()
				r.releaseHandlePointClouds(he)
				return fmt.Errorf("scenemodel: object %q point cloud %d texture: %w", pd.Object, i, err)
			}
			ss, err = r.acquireSampler(pd.Material.BaseColorTexture.Sampler)
			if err != nil {
				r.releaseTexture(st)
				_ = gc.Close()
				r.releaseHandlePointClouds(he)
				return fmt.Errorf("scenemodel: object %q point cloud %d sampler: %w", pd.Object, i, err)
			}
		}
		r.residentBufferBytes += gc.ByteSize()
		he.pointClouds = append(he.pointClouds, gpuPointCloudItem{
			src:      pd,
			gpuCloud: gc,
			tex:      st,
			samp:     ss,
		})
	}
	return nil
}

func (r *Renderer) releaseHandlePointClouds(he *handleEntry) {
	for i := range he.pointClouds {
		it := &he.pointClouds[i]
		if it.gpuCloud != nil {
			if sz := it.gpuCloud.ByteSize(); r.residentBufferBytes >= sz {
				r.residentBufferBytes -= sz
			} else {
				r.residentBufferBytes = 0
			}
			_ = it.gpuCloud.Close()
			it.gpuCloud = nil
		}
		if it.tex != nil {
			r.releaseTexture(it.tex)
			it.tex = nil
		}
		if it.samp != nil {
			r.releaseSampler(it.samp)
			it.samp = nil
		}
	}
	clear(he.pointClouds)
	he.pointClouds = he.pointClouds[:0]
}

func (r *Renderer) preparePointClouds(cam *scene3d.Camera, layerMask uint32) {
	r.pointClouds.opaqueOrder = r.pointClouds.opaqueOrder[:0]
	r.pointClouds.opaqueOverlayOrder = r.pointClouds.opaqueOverlayOrder[:0]
	r.pointClouds.blendOrder = r.pointClouds.blendOrder[:0]
	r.pointClouds.blendOverlayOrder = r.pointClouds.blendOverlayOrder[:0]
	if cam == nil {
		return
	}
	frustum := cam.Frustum()
	camPos := cam.Pos

	for _, hSlot := range r.activeHandles {
		he := &r.handles[hSlot]
		for i := range he.pointClouds {
			it := &he.pointClouds[i]
			it.visible = false
			pd := it.src
			if pd == nil || pd.Node == nil || it.gpuCloud == nil || !it.gpuCloud.Valid() {
				continue
			}
			if !pd.Node.EffectiveVisible() || !pd.Node.EffectiveEnabled() {
				continue
			}
			layer := render3d.EffectiveLayer(pd.Node.Layer)
			if layerMask&layer == 0 {
				continue
			}
			world := pd.Node.WorldMatrix()
			localBounds := pd.LocalBounds
			if pd.SizeAttenuation && !localBounds.Empty() {
				sz := sanitizePointSize(pd.Size)
				if sz <= 0 {
					sz = render3d.DefaultPointSize
				}
				pad := 0.5 * sz * it.gpuCloud.MaxPointSize()
				if pad > 0 && !math.IsInf(float64(pad), 0) {
					v := math3d.Vec3{X: pad, Y: pad, Z: pad}
					localBounds = math3d.AABB{
						Min: localBounds.Min.Sub(v),
						Max: localBounds.Max.Add(v),
					}
				}
			}
			worldBounds := localBounds.Transform(world)
			if !nodeEffectiveSkipFrustumCull(pd.Node) && !localBounds.Empty() && !frustum.IntersectsAABB(worldBounds) {
				continue
			}
			it.world = world
			it.depthSq = worldBounds.Center().DistSq(camPos)
			it.renderOrder = nodeEffectiveRenderOrder(pd.Node)
			it.queueOffset = pd.Material.RenderQueueOffset
			it.visible = true

			ref := pointCloudDrawRef{handleSlot: hSlot, itemIdx: i}
			if pd.Material.AlphaMode == render3d.AlphaBlend {
				if pd.Material.NoDepthTest {
					r.pointClouds.blendOverlayOrder = append(r.pointClouds.blendOverlayOrder, ref)
				} else {
					r.pointClouds.blendOrder = append(r.pointClouds.blendOrder, ref)
				}
			} else {
				if pd.Material.NoDepthTest {
					r.pointClouds.opaqueOverlayOrder = append(r.pointClouds.opaqueOverlayOrder, ref)
				} else {
					r.pointClouds.opaqueOrder = append(r.pointClouds.opaqueOrder, ref)
				}
			}
		}
	}

	sortOpaque := func(list []pointCloudDrawRef) {
		if len(list) <= 1 {
			return
		}
		slices.SortStableFunc(list, func(a, b pointCloudDrawRef) int {
			ia := &r.handles[a.handleSlot].pointClouds[a.itemIdx]
			ib := &r.handles[b.handleSlot].pointClouds[b.itemIdx]
			if c := cmp.Compare(ia.renderOrder, ib.renderOrder); c != 0 {
				return c
			}
			return cmp.Compare(ia.queueOffset, ib.queueOffset)
		})
	}
	sortBlend := func(list []pointCloudDrawRef) {
		if len(list) <= 1 {
			return
		}
		slices.SortStableFunc(list, func(a, b pointCloudDrawRef) int {
			ia := &r.handles[a.handleSlot].pointClouds[a.itemIdx]
			ib := &r.handles[b.handleSlot].pointClouds[b.itemIdx]
			if c := cmp.Compare(ia.renderOrder, ib.renderOrder); c != 0 {
				return c
			}
			if c := cmp.Compare(ia.queueOffset, ib.queueOffset); c != 0 {
				return c
			}
			return cmp.Compare(ib.depthSq, ia.depthSq)
		})
	}

	sortOpaque(r.pointClouds.opaqueOrder)
	sortOpaque(r.pointClouds.opaqueOverlayOrder)
	sortBlend(r.pointClouds.blendOrder)
	sortBlend(r.pointClouds.blendOverlayOrder)
}

func (r *Renderer) hasVisibleOpaquePointClouds() bool {
	return (len(r.pointClouds.opaqueOrder) > 0 || len(r.pointClouds.opaqueOverlayOrder) > 0) && !r.shading.auxiliary()
}

func (r *Renderer) hasVisibleTransparentDepthPointClouds() bool {
	return len(r.pointClouds.blendOrder) > 0 && !r.shading.auxiliary()
}

func (r *Renderer) hasVisibleTransparentOverlayPointClouds() bool {
	return len(r.pointClouds.blendOverlayOrder) > 0 && !r.shading.auxiliary()
}

func (r *Renderer) hasVisibleTransparentPointClouds() bool {
	return (len(r.pointClouds.blendOrder) > 0 || len(r.pointClouds.blendOverlayOrder) > 0) && !r.shading.auxiliary()
}

func (r *Renderer) beginFramePointClouds() {
	r.pointClouds.frameStarted = true
	for _, p := range r.pointClouds.pipes {
		if p != nil {
			p.BeginFrame()
		}
	}
	for i, p := range r.pointClouds.retiredPipes {
		if p != nil {
			_ = p.Close()
			r.pointClouds.retiredPipes[i] = nil
		}
	}
	r.pointClouds.retiredPipes = r.pointClouds.retiredPipes[:0]
}

func (r *Renderer) pointCloudPipelineFor() (*render3d.PointsPipeline, error) {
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

	key := pointCloudPipeKey{
		colorFmt:     colorFmt,
		depthFmt:     depthFmt,
		sampleCount:  sampleCount,
		linearOutput: linearOutput,
	}
	if r.pointClouds.pipes != nil {
		if p, ok := r.pointClouds.pipes[key]; ok {
			if p != nil && p.Valid() {
				return p, nil
			}
			if p != nil {
				// Defer closing stale pipeline until BeginFrame/Close so earlier
				// draws in the same encoder never reference a closed pipeline.
				r.pointClouds.retiredPipes = append(r.pointClouds.retiredPipes, p)
			}
			delete(r.pointClouds.pipes, key)
		}
	}

	p, err := render3d.NewPointsPipeline(nil, r.dev, render3d.PointsPipelineOptions{
		Label:        fmt.Sprintf("%s.points.%s.%dx", r.label, colorFmt.String(), sampleCount),
		ColorFormat:  colorFmt,
		DepthFormat:  depthFmt,
		SampleCount:  sampleCount,
		LinearOutput: linearOutput,
		CameraLayout: r.cam.Layout(),
		Retained:     r.opts.Retained,
	})
	if err != nil {
		return nil, err
	}
	if r.pointClouds.frameStarted {
		p.BeginFrame()
	}
	if r.pointClouds.pipes == nil {
		r.pointClouds.pipes = make(map[pointCloudPipeKey]*render3d.PointsPipeline, 4)
	}
	r.pointClouds.pipes[key] = p
	return p, nil
}

func sanitizePointNonNeg32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
		return 0
	}
	return v
}

func sanitizePointAlpha32(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
		return 1
	}
	if v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func sanitizePointSize(v float32) float32 {
	if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) || v < 0 {
		return 0
	}
	return v
}

func (r *Renderer) drawPointCloudRefs(pass *gpu.RenderPass, order []pointCloudDrawRef, blend bool) {
	if len(order) == 0 || r.shading.auxiliary() || pass == nil || r.cam == nil {
		return
	}
	pipe, err := r.pointCloudPipelineFor()
	if err != nil {
		return
	}
	res := r.lineViewportResolution()
	for _, ref := range order {
		if int(ref.handleSlot) >= len(r.handles) {
			continue
		}
		he := &r.handles[ref.handleSlot]
		if !he.alive || ref.itemIdx < 0 || ref.itemIdx >= len(he.pointClouds) {
			continue
		}
		it := &he.pointClouds[ref.itemIdx]
		if !it.visible || it.src == nil || it.gpuCloud == nil {
			continue
		}
		pd := it.src
		mat := pd.Material
		noDepth := mat.NoDepthTest
		depthWrite := !blend
		switch mat.DepthWrite {
		case DepthWriteOn:
			depthWrite = true
		case DepthWriteOff:
			depthWrite = false
		}
		tint, emissive := lineMaterialColors(mat)
		dt := !noDepth
		dw := depthWrite
		pMat := render3d.PointsMaterial{
			Color: [4]float32{
				sanitizePointNonNeg32(tint.X),
				sanitizePointNonNeg32(tint.Y),
				sanitizePointNonNeg32(tint.Z),
				sanitizePointAlpha32(tint.W),
			},
			Emissive: [3]float32{
				sanitizePointNonNeg32(emissive.X),
				sanitizePointNonNeg32(emissive.Y),
				sanitizePointNonNeg32(emissive.Z),
			},
			Size:            sanitizePointSize(pd.Size),
			SizeAttenuation: pd.SizeAttenuation,
			AlphaMode:       mat.AlphaMode,
			CircleDisc:      pd.CircleDisc,
			DepthTest:       &dt,
			DepthWrite:      &dw,
		}
		if mat.AlphaMode == render3d.AlphaMask {
			pMat.AlphaCutoff = sanitizeAlphaCutoff(mat.AlphaCutoff)
		}
		if it.tex != nil && it.tex.gpu != nil && it.tex.gpu.Valid() {
			pMat.Texture = it.tex.gpu
		}
		if it.samp != nil && it.samp.gpu != nil && it.samp.gpu.Valid() {
			pMat.Sampler = it.samp.gpu
		}
		_ = pipe.Draw(pass, r.cam.BindGroup(), it.gpuCloud, pMat, render3d.PointsDrawOptions{
			Model:      it.world,
			Resolution: res,
		})
	}
}

func (r *Renderer) drawPointCloudsOpaque(pass *gpu.RenderPass) {
	r.drawPointCloudRefs(pass, r.pointClouds.opaqueOrder, false)
}

func (r *Renderer) drawPointCloudsOpaqueOverlay(pass *gpu.RenderPass) {
	r.drawPointCloudRefs(pass, r.pointClouds.opaqueOverlayOrder, false)
}

func (r *Renderer) drawPointCloudsTransparent(pass *gpu.RenderPass) {
	r.drawPointCloudRefs(pass, r.pointClouds.blendOrder, true)
}

func (r *Renderer) drawPointCloudsTransparentOverlay(pass *gpu.RenderPass) {
	r.drawPointCloudRefs(pass, r.pointClouds.blendOverlayOrder, true)
}

func (r *Renderer) closePointClouds() error {
	var err error
	r.pointClouds.opaqueOrder = nil
	r.pointClouds.opaqueOverlayOrder = nil
	r.pointClouds.blendOrder = nil
	r.pointClouds.blendOverlayOrder = nil
	for k, p := range r.pointClouds.pipes {
		if p != nil {
			err = errors.Join(err, p.Close())
		}
		delete(r.pointClouds.pipes, k)
	}
	for i, p := range r.pointClouds.retiredPipes {
		if p != nil {
			err = errors.Join(err, p.Close())
			r.pointClouds.retiredPipes[i] = nil
		}
	}
	r.pointClouds.retiredPipes = r.pointClouds.retiredPipes[:0]
	return err
}
