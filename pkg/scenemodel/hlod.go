package scenemodel

import (
	"errors"
	"fmt"
	"image"
	"io"
	"math"
	"path"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

var hlodDrawableSeq atomic.Uint64

const (
	defaultHLODProxyIDPrefix   = "hlod_proxy_"
	defaultHLODModelPathPrefix = "hlod/"
	defaultHLODMinSwitchDist   = float32(10)
	defaultHLODFadeFraction    = float32(0.15)
)

// SceneHLODOptions configures [BakeSceneHLOD].
type SceneHLODOptions struct {
	// Cluster configures spatial clustering of eligible static opaque scene objects.
	Cluster render3d.HLODClusterOptions
	// Bake configures mesh decimation, UV chart packing, and PBR texture atlas re-baking per cluster.
	Bake render3d.HLODBakeOptions
	// SwitchDistance sets the camera distance in world units where detailed child objects finish fading out and the HLOD proxy finishes fading in.
	// Zero derives a per-cluster distance from max(cluster.Radius * render3d.DefaultHLODSwitchDistanceMultiplier, 10).
	SwitchDistance float32
	// FadeMargin sets the screen-door dither cross-fade band width in world units for [render3d.VisibilityFadeDependencies] (and [sceneformat.VisibilityFadeDependencies]).
	// Zero defaults to 15% of SwitchDistance; negative disables the fade margin (0 width).
	FadeMargin float32
	// MaxDistance optionally sets the far visibility cutoff (End) of each HLOD proxy (0 disables the far cutoff).
	MaxDistance float32
	// ProxyIDPrefix overrides the generated proxy object ID prefix (empty defaults to "hlod_proxy_").
	ProxyIDPrefix string
	// ModelPathPrefix overrides the project-relative directory prefix used for HLODVisibilityWiring.ModelPath (empty defaults to "hlod/").
	ModelPathPrefix string
	// IncludeHidden includes drawables whose EffectiveVisible() or EffectiveEnabled() is false.
	IncludeHidden bool
	// SkipObjectIDs lists scene object IDs to exclude from HLOD clustering (for example dynamic landmarks or animated props).
	SkipObjectIDs []string
	// SkipGLB skips binary glTF (.glb) encoding when callers only need in-memory render3d.HLODProxy and Drawable outputs.
	SkipGLB bool
}

// Validate checks every field of o. Errors wrap [render3d.ErrInvalidHLOD].
func (o SceneHLODOptions) Validate() error {
	if err := o.Cluster.Validate(); err != nil {
		return err
	}
	if err := o.Bake.Validate(); err != nil {
		return err
	}
	if !hlodFinite32(o.SwitchDistance) || o.SwitchDistance < 0 {
		return fmt.Errorf("%w: switch distance %v must be finite and non-negative", render3d.ErrInvalidHLOD, o.SwitchDistance)
	}
	if !hlodFinite32(o.FadeMargin) {
		return fmt.Errorf("%w: fade margin %v must be finite", render3d.ErrInvalidHLOD, o.FadeMargin)
	}
	if o.SwitchDistance > 0 && o.FadeMargin >= o.SwitchDistance {
		return fmt.Errorf("%w: fade margin %v must be less than switch distance %v", render3d.ErrInvalidHLOD, o.FadeMargin, o.SwitchDistance)
	}
	if !hlodFinite32(o.MaxDistance) || o.MaxDistance < 0 {
		return fmt.Errorf("%w: max distance %v must be finite and non-negative", render3d.ErrInvalidHLOD, o.MaxDistance)
	}
	if o.SwitchDistance > 0 && o.MaxDistance > 0 && o.MaxDistance < o.SwitchDistance {
		return fmt.Errorf("%w: max distance %v must be >= switch distance %v", render3d.ErrInvalidHLOD, o.MaxDistance, o.SwitchDistance)
	}
	return nil
}

// HLODVisibilityWiring describes the parent/child visibility handoff metadata linking one baked
// HLOD proxy object to its clustered child objects via [render3d.VisibilityFadeDependencies]
// (and [sceneformat.VisibilityFadeDependencies]).
type HLODVisibilityWiring struct {
	// ProxyObjectID is the deterministic scene object ID assigned to the HLOD proxy.
	ProxyObjectID string
	// ModelPath is the deterministic project-relative .glb asset path for ObjectDoc.Model.
	ModelPath string
	// ProxyPosition is the cluster center in world space where the proxy node should be placed.
	ProxyPosition math3d.Vec3
	// Bounds is the combined world-space AABB of the cluster.
	Bounds math3d.AABB
	// ChildObjectIDs lists the sorted scene object IDs replaced at distance by this proxy.
	ChildObjectIDs []string
	// SwitchDistance is the world-space handoff distance where child fade reaches 0 and proxy fade reaches 1.
	SwitchDistance float32
	// FadeMargin is the dithered cross-fade band width over [SwitchDistance - FadeMargin, SwitchDistance].
	FadeMargin float32
	// ProxyVisibility is the runtime visibility range for the HLOD proxy drawable.
	ProxyVisibility render3d.VisibilityRange
	// ChildVisibility is the runtime visibility range for each detailed child drawable.
	ChildVisibility render3d.VisibilityRange
	// ProxyVisibilityDoc is the serialized sceneformat visibility range for the HLOD proxy ObjectDoc.
	ProxyVisibilityDoc sceneformat.VisibilityRangeDoc
	// ChildVisibilityDoc is the serialized sceneformat visibility range for each detailed child ObjectDoc.
	ChildVisibilityDoc sceneformat.VisibilityRangeDoc
}

// ProxyObjectDoc returns a ready-to-insert [sceneformat.ObjectDoc] for the baked HLOD proxy,
// placed at ProxyPosition with Model set to ModelPath and VisibilityRange configured for
// [sceneformat.VisibilityFadeDependencies].
func (w HLODVisibilityWiring) ProxyObjectDoc() sceneformat.ObjectDoc {
	vr := w.ProxyVisibilityDoc
	return sceneformat.ObjectDoc{
		ID:              w.ProxyObjectID,
		Model:           w.ModelPath,
		X:               w.ProxyPosition.X,
		Y:               w.ProxyPosition.Y,
		PosZ:            w.ProxyPosition.Z,
		VisibilityRange: &vr,
	}
}

// BakedHLODCluster holds the baked proxy mesh, PBR texture atlases, runtime [Drawable],
// exported single-draw `.glb` payload, and `VisibilityFadeDependencies` wiring for one spatial cluster.
type BakedHLODCluster struct {
	// Cluster is the spatial cluster definition produced by [render3d.ClusterHLODObjects].
	Cluster render3d.HLODCluster
	// Proxy is the pure-Go baked proxy mesh and PBR atlas set from [render3d.BakeHLODCluster].
	Proxy *render3d.HLODProxy
	// Drawable is a ready-to-render single-part scenemodel Drawable positioned at Wiring.ProxyPosition with Wiring.ProxyVisibility applied.
	Drawable *Drawable
	// GLB holds the deterministic single-draw binary glTF 2.0 (.glb) payload unless SceneHLODOptions.SkipGLB is set.
	GLB []byte
	// Wiring holds the VisibilityFadeDependencies handoff metadata for runtime and sceneformat documents.
	Wiring HLODVisibilityWiring
}

// SceneHLODResult summarizes all clusters baked by [BakeSceneHLOD].
type SceneHLODResult struct {
	// Clusters lists every baked HLOD cluster in deterministic order.
	Clusters []BakedHLODCluster
	// SkippedObjectIDs lists every scene object ID not absorbed into any baked cluster (excluded by filters or below cluster thresholds), in deterministic sorted order.
	SkippedObjectIDs []string
	// TotalSourceDrawCalls is the sum of original draw calls collapsed across all baked clusters.
	TotalSourceDrawCalls int
	// TotalProxyDrawCalls is the number of single-draw HLOD proxy meshes generated (len(Clusters)).
	TotalProxyDrawCalls int
	// TotalSourceTriangles is the sum of source triangles across all baked clusters before decimation.
	TotalSourceTriangles int
	// TotalProxyTriangles is the sum of decimated proxy triangles across all baked clusters.
	TotalProxyTriangles int
}

// ApplyVisibilityToBuilt assigns each cluster's ChildVisibility ([render3d.VisibilityFadeDependencies])
// onto every matching child object's drawables in b.
func (r *SceneHLODResult) ApplyVisibilityToBuilt(b *Built) {
	if r == nil || b == nil {
		return
	}
	byObject := make(map[string]render3d.VisibilityRange)
	for i := range r.Clusters {
		w := &r.Clusters[i].Wiring
		for _, id := range w.ChildObjectIDs {
			byObject[id] = w.ChildVisibility
		}
	}
	for _, d := range b.Drawables {
		if d == nil {
			continue
		}
		if vr, ok := byObject[d.Object]; ok {
			d.VisibilityRange = vr
		}
	}
}

// ApplyToSceneDoc applies each cluster's ChildVisibilityDoc onto matching child objects in doc
// and appends each cluster's [HLODVisibilityWiring.ProxyObjectDoc] to the named layer (or the
// first layer when layerName is empty). Existing proxy IDs are rejected without mutating doc.
func (r *SceneHLODResult) ApplyToSceneDoc(doc *sceneformat.SceneDoc, layerName string) error {
	if r == nil {
		return fmt.Errorf("%w: nil SceneHLODResult", render3d.ErrInvalidHLOD)
	}
	if doc == nil {
		return fmt.Errorf("%w: nil SceneDoc", render3d.ErrInvalidHLOD)
	}
	if len(r.Clusters) == 0 {
		return nil
	}
	if len(doc.Layers) == 0 {
		return fmt.Errorf("%w: SceneDoc has no layers", render3d.ErrInvalidHLOD)
	}

	targetLayer := -1
	if layerName == "" {
		targetLayer = 0
	} else {
		for i := range doc.Layers {
			if doc.Layers[i].Name == layerName {
				targetLayer = i
				break
			}
		}
		if targetLayer < 0 {
			return fmt.Errorf("%w: layer %q not found in SceneDoc", render3d.ErrInvalidHLOD, layerName)
		}
	}

	existingIDs := make(map[string]struct{})
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			existingIDs[o.ID] = struct{}{}
			return true
		})
	}
	for i := range r.Clusters {
		pid := r.Clusters[i].Wiring.ProxyObjectID
		if _, exists := existingIDs[pid]; exists {
			return fmt.Errorf("%w: proxy object ID %q already exists in SceneDoc", render3d.ErrInvalidHLOD, pid)
		}
	}

	childDocs := make(map[string]sceneformat.VisibilityRangeDoc)
	for i := range r.Clusters {
		w := &r.Clusters[i].Wiring
		for _, id := range w.ChildObjectIDs {
			childDocs[id] = w.ChildVisibilityDoc
		}
	}
	for li := range doc.Layers {
		sceneformat.WalkObjects(doc.Layers[li].Objects, func(o, _ *sceneformat.ObjectDoc) bool {
			if vr, ok := childDocs[o.ID]; ok {
				cp := vr
				o.VisibilityRange = &cp
			}
			return true
		})
	}
	for i := range r.Clusters {
		doc.Layers[targetLayer].Objects = append(doc.Layers[targetLayer].Objects, r.Clusters[i].Wiring.ProxyObjectDoc())
	}
	return nil
}

// BakeSceneHLOD clusters eligible static opaque objects in b, merges and decimates each cluster
// into a single-draw proxy mesh with re-baked PBR texture atlases via [render3d.BakeHLODCluster],
// exports each proxy as a deterministic `.glb`, and computes matching `VisibilityFadeDependencies`
// wiring metadata.
//
// Hidden/disabled (unless IncludeHidden is set), skinned, morph-targeted, instanced (Drawable.Instances), cloth, shadow-only, alpha-blended, transmissive, custom-shader, and SkipObjectIDs drawables are excluded cleanly.
func BakeSceneHLOD(b *Built, opts SceneHLODOptions) (*SceneHLODResult, error) {
	if b == nil {
		return nil, fmt.Errorf("%w: nil Built scene", render3d.ErrInvalidHLOD)
	}
	if err := opts.Validate(); err != nil {
		return nil, err
	}

	skipSet := make(map[string]struct{}, len(opts.SkipObjectIDs))
	for _, id := range opts.SkipObjectIDs {
		skipSet[id] = struct{}{}
	}

	// Group eligible static opaque parts per scene object ID so compound multi-node models stay atomic.
	type objectBucket struct {
		id         string
		parts      []render3d.HLODBakePart
		bounds     math3d.AABB
		eligible   bool
		ineligible bool
	}
	buckets := make(map[string]*objectBucket)
	var allObjectIDs []string

	ensureBucket := func(id string) *objectBucket {
		bk, ok := buckets[id]
		if !ok {
			bk = &objectBucket{id: id, bounds: math3d.AABBEmpty()}
			buckets[id] = bk
			allObjectIDs = append(allObjectIDs, id)
		}
		return bk
	}

	for di, d := range b.Drawables {
		if d == nil || d.Node == nil || d.LODLevel() > 0 {
			continue
		}
		objID := d.Object
		if objID == "" {
			objID = fmt.Sprintf("drawable_%04d", di)
		}
		bk := ensureBucket(objID)

		if _, skip := skipSet[objID]; skip {
			bk.ineligible = true
			continue
		}
		if !opts.IncludeHidden && (!d.Node.EffectiveVisible() || !d.Node.EffectiveEnabled()) {
			bk.ineligible = true
			continue
		}
		// An instanced drawable draws its parts at every instance, but a proxy part holds one copy at the node, so its object stays out of HLOD rather than being replaced by a single copy at distance.
		if d.Skin != nil || len(d.morphRawNames) > 0 || d.Shadow == render3d.ShadowOnly || d.Instances != nil {
			bk.ineligible = true
			continue
		}

		worldMat := d.Node.WorldMatrix()
		for pi := range d.Parts {
			p := &d.Parts[pi]
			if p.Skin != nil || p.morph != nil || p.cloth != nil || p.softBody != nil ||
				p.Material.AlphaMode == render3d.AlphaBlend ||
				p.Material.Transmission > 0 ||
				p.Material.Shader != nil ||
				p.Material.Triplanar ||
				p.Material.CullFront {
				bk.ineligible = true
				continue
			}
			if len(p.Mesh.Positions) == 0 {
				continue
			}
			bakePart := hlodBakePartFromScenePart(objID, p, worldMat)
			for _, pos := range bakePart.Mesh.Positions {
				wp := worldMat.TransformPoint(pos)
				if !hlodFiniteVec3(wp) {
					return nil, fmt.Errorf("%w: object %q part %d has non-finite world vertex", render3d.ErrInvalidHLOD, objID, pi)
				}
				bk.bounds = bk.bounds.ExpandPoint(wp)
			}
			bk.parts = append(bk.parts, bakePart)
			bk.eligible = true
		}
	}

	slices.Sort(allObjectIDs)
	sourceObjs := make([]render3d.HLODSourceObject, 0, len(allObjectIDs))
	partsByObject := make(map[string][]render3d.HLODBakePart, len(allObjectIDs))
	for _, id := range allObjectIDs {
		bk := buckets[id]
		if bk.ineligible || !bk.eligible || len(bk.parts) == 0 || bk.bounds.Empty() {
			continue
		}
		sourceObjs = append(sourceObjs, render3d.HLODSourceObject{
			ID:        id,
			Bounds:    bk.bounds,
			Parts:     bk.parts,
			DrawCalls: len(bk.parts),
		})
		partsByObject[id] = bk.parts
	}

	clusters, err := render3d.ClusterHLODObjects(sourceObjs, opts.Cluster)
	if err != nil {
		return nil, err
	}

	idPrefix := opts.ProxyIDPrefix
	if idPrefix == "" {
		idPrefix = defaultHLODProxyIDPrefix
	}
	modelPrefix := opts.ModelPathPrefix
	if modelPrefix == "" {
		modelPrefix = defaultHLODModelPathPrefix
	}
	modelPrefix = strings.TrimRight(modelPrefix, "/")

	usedObjects := make(map[string]struct{})
	result := &SceneHLODResult{
		Clusters: make([]BakedHLODCluster, 0, len(clusters)),
	}

	for ci, cl := range clusters {
		var clusterParts []render3d.HLODBakePart
		for _, oid := range cl.ObjectIDs {
			usedObjects[oid] = struct{}{}
			clusterParts = append(clusterParts, partsByObject[oid]...)
		}
		proxy, err := render3d.BakeHLODCluster(clusterParts, opts.Bake)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: bake HLOD cluster %s: %w", cl.ID, err)
		}

		proxyID := fmt.Sprintf("%s%04d", idPrefix, ci)
		modelPath := path.Join(modelPrefix, proxyID+".glb")
		wiring := buildHLODVisibilityWiring(cl, proxy, proxyID, modelPath, opts)

		drawable, err := BuildHLODDrawable(proxy, wiring)
		if err != nil {
			return nil, fmt.Errorf("scenemodel: build HLOD drawable %s: %w", proxyID, err)
		}

		var glbBytes []byte
		if !opts.SkipGLB {
			glbBytes, err = proxy.EncodeGLB()
			if err != nil {
				return nil, fmt.Errorf("scenemodel: encode HLOD GLB %s: %w", proxyID, err)
			}
		}

		result.Clusters = append(result.Clusters, BakedHLODCluster{
			Cluster:  cl,
			Proxy:    proxy,
			Drawable: drawable,
			GLB:      glbBytes,
			Wiring:   wiring,
		})
		result.TotalSourceDrawCalls += cl.DrawCalls
		result.TotalSourceTriangles += proxy.SourceTriangles
		result.TotalProxyTriangles += proxy.ProxyTriangles
	}
	result.TotalProxyDrawCalls = len(result.Clusters)

	for _, id := range allObjectIDs {
		if _, used := usedObjects[id]; !used {
			result.SkippedObjectIDs = append(result.SkippedObjectIDs, id)
		}
	}
	return result, nil
}

// ExportHLODProxyGLB writes proxy as a deterministic single-draw binary glTF 2.0 (.glb) asset to w.
func ExportHLODProxyGLB(proxy *render3d.HLODProxy, w io.Writer) error {
	if proxy == nil {
		return fmt.Errorf("%w: nil proxy", render3d.ErrInvalidHLOD)
	}
	if w == nil {
		return errors.New("scenemodel: nil writer")
	}
	return proxy.WriteGLB(w)
}

// BuildHLODDrawable wraps proxy in a single-part [Drawable] positioned at wiring.ProxyPosition
// with packed PBR textures and wiring.ProxyVisibility ready for [Renderer].
func BuildHLODDrawable(proxy *render3d.HLODProxy, wiring HLODVisibilityWiring) (*Drawable, error) {
	if err := proxy.Validate(); err != nil {
		return nil, err
	}
	name := wiring.ProxyObjectID
	if name == "" {
		name = "hlod_proxy"
	}
	node := scene3d.NewNode(name)
	pos := wiring.ProxyPosition
	if pos == (math3d.Vec3{}) {
		pos = proxy.Position
	}
	node.Local.Pos = pos
	node.LocalBounds = proxy.LocalBounds

	sampler := render3d.SamplerLinearClamp()
	wrapTex := func(suffix string, img *image.NRGBA) *Texture {
		if img == nil {
			return nil
		}
		return &Texture{
			Name:    name + "_" + suffix,
			Image:   img,
			Sampler: sampler,
			Mipmaps: true,
		}
	}

	mat := Material{
		Name:                     name + "_material",
		BaseColor:                math3d.Vec4{X: 1, Y: 1, Z: 1, W: 1},
		Metallic:                 1,
		Roughness:                1,
		NormalScale:              1,
		OcclusionStrength:        1,
		BaseColorTexture:         wrapTex("albedo", proxy.Albedo),
		NormalTexture:            wrapTex("normal", proxy.Normal),
		MetallicRoughnessTexture: wrapTex("metallic_roughness", proxy.MetallicRoughness),
		OcclusionTexture:         wrapTex("occlusion", proxy.Occlusion),
		AlphaMode:                render3d.AlphaOpaque,
	}
	if proxy.Emissive != nil {
		s := proxy.EmissiveStrength
		mat.Emissive = math3d.Vec3{X: s, Y: s, Z: s}
		mat.EmissiveTexture = wrapTex("emissive", proxy.Emissive)
	}

	seq := hlodDrawableSeq.Add(1)
	resID := fmt.Sprintf("hlod:%s:%d", name, seq)
	d := &Drawable{
		Node:   node,
		Object: name,
		Parts: []Part{{
			Mesh:        proxy.Mesh,
			Material:    mat,
			meshKey:     meshKey{primitive: resID, tangents: true, valid: true},
			materialKey: materialKey{file: resID, valid: true},
		}},
		VisibilityRange: wiring.ProxyVisibility,
	}
	node.SetAttachment(AttachmentKey, d)
	return d, nil
}

func buildHLODVisibilityWiring(
	cl render3d.HLODCluster,
	proxy *render3d.HLODProxy,
	proxyID, modelPath string,
	opts SceneHLODOptions,
) HLODVisibilityWiring {
	switchDist := opts.SwitchDistance
	if switchDist == 0 {
		switchDist = max(cl.Radius*render3d.DefaultHLODSwitchDistanceMultiplier, defaultHLODMinSwitchDist)
	}
	var fadeMargin float32
	if opts.FadeMargin > 0 {
		fadeMargin = opts.FadeMargin
	} else if opts.FadeMargin == 0 {
		fadeMargin = switchDist * defaultHLODFadeFraction
	}
	// Keep fadeMargin strictly below switchDist so proxyBegin stays positive and the proxy stays culled at distance 0.
	if maxMargin := switchDist * (1 - 1e-3); fadeMargin > maxMargin {
		fadeMargin = maxMargin
	}

	proxyBegin := switchDist - fadeMargin
	proxyEnd := opts.MaxDistance
	if proxyEnd > 0 && proxyEnd < switchDist {
		proxyEnd = switchDist
	}

	proxyVR := render3d.VisibilityRange{
		Begin:       proxyBegin,
		End:         proxyEnd,
		BeginMargin: fadeMargin,
		Fade:        render3d.VisibilityFadeDependencies,
	}
	childVR := render3d.VisibilityRange{
		Begin:     0,
		End:       switchDist,
		EndMargin: fadeMargin,
		Fade:      render3d.VisibilityFadeDependencies,
	}
	proxyDoc := sceneformat.VisibilityRangeDoc{
		Begin:       proxyVR.Begin,
		End:         proxyVR.End,
		BeginMargin: proxyVR.BeginMargin,
		EndMargin:   proxyVR.EndMargin,
		Fade:        sceneformat.VisibilityFadeDependencies,
	}
	childDoc := sceneformat.VisibilityRangeDoc{
		Begin:       childVR.Begin,
		End:         childVR.End,
		BeginMargin: childVR.BeginMargin,
		EndMargin:   childVR.EndMargin,
		Fade:        sceneformat.VisibilityFadeDependencies,
	}

	return HLODVisibilityWiring{
		ProxyObjectID:      proxyID,
		ModelPath:          modelPath,
		ProxyPosition:      proxy.Position,
		Bounds:             proxy.WorldBounds,
		ChildObjectIDs:     slices.Clone(cl.ObjectIDs),
		SwitchDistance:     switchDist,
		FadeMargin:         fadeMargin,
		ProxyVisibility:    proxyVR,
		ChildVisibility:    childVR,
		ProxyVisibilityDoc: proxyDoc,
		ChildVisibilityDoc: childDoc,
	}
}

func hlodBakePartFromScenePart(objectID string, p *Part, worldMat math3d.Mat4) render3d.HLODBakePart {
	m := &p.Material
	mesh := withVertexUVs(p.Mesh, vertexUVSet(m))
	if len(p.VertexColors) == len(mesh.Positions) && len(mesh.LinearColors) == 0 {
		mesh.LinearColors = p.VertexColors
	}
	uvTransform, uvRotation := m.UVTransform, m.UVRotation
	if _, ok := vertexTextureUV(m); ok {
		uvTransform, uvRotation = materialUVTransform(m)
	}
	texImg := func(t *Texture) image.Image {
		if t == nil {
			return nil
		}
		return t.Image
	}
	bc := [4]float32{
		clampUnit(m.BaseColor.X),
		clampUnit(m.BaseColor.Y),
		clampUnit(m.BaseColor.Z),
		clampUnit(m.BaseColor.W),
	}
	if bc == [4]float32{} {
		bc = [4]float32{1, 1, 1, 1}
	}
	return render3d.HLODBakePart{
		ObjectID:          objectID,
		Mesh:              mesh,
		Transform:         worldMat,
		BaseColor:         bc,
		AlbedoTexture:     texImg(m.BaseColorTexture),
		NormalTexture:     texImg(m.NormalTexture),
		NormalScale:       m.NormalScale,
		Roughness:         clampUnit(m.Roughness),
		Metallic:          clampUnit(m.Metallic),
		MaterialTexture:   texImg(m.MetallicRoughnessTexture),
		RoughnessTexture:  texImg(m.RoughnessTexture),
		Emissive:          [3]float32{max(0, m.Emissive.X), max(0, m.Emissive.Y), max(0, m.Emissive.Z)},
		EmissiveTexture:   texImg(m.EmissiveTexture),
		OcclusionTexture:  texImg(m.OcclusionTexture),
		OcclusionStrength: clampUnit(m.OcclusionStrength),
		UVTransform:       uvTransform,
		UVRotation:        uvRotation,
		AlphaMode:         m.AlphaMode,
		AlphaCutoff:       clampUnit(m.AlphaCutoff),
		DoubleSided:       m.DoubleSided,
	}
}

func clampUnit(v float32) float32 {
	if !hlodFinite32(v) || v < 0 {
		return 0
	}
	if v > 1 {
		return 1
	}
	return v
}

func hlodFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func hlodFiniteVec3(v math3d.Vec3) bool {
	return hlodFinite32(v.X) && hlodFinite32(v.Y) && hlodFinite32(v.Z)
}
