package scenemodel

import (
	"math"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
)

type modelMaterialPointerState struct {
	emissiveFactor   math3d.Vec3
	emissiveStrength float32
	uvScale          [2]float32
	uvOffset         [2]float32
	uvRotation       float32
}

type modelLightPointerState struct {
	color     [3]float32
	intensity float32
	innerDeg  float32
	outerDeg  float32
	hasOuter  bool
}

type modelCameraPointerState struct {
	near     float32
	far      float32
	xmag     float32
	ymag     float32
	origXMag float32
	origYMag float32
}

type modelPointerState struct {
	// matsByIdx holds, per glTF material index, the live materials built from it: each part's Material and each coarser LOD level's own (PartLOD.Material).
	matsByIdx map[int][]*Material
	mats      map[int]*modelMaterialPointerState
	lights    map[int]*modelLightPointerState
	cameras   map[int]*modelCameraPointerState
}

// hasAnimatedTextureTransform reports whether any animation in doc targets a
// KHR_texture_transform pointer on material matIdx.
func hasAnimatedTextureTransform(doc *gltf.Document, matIdx int) bool {
	if doc == nil || matIdx < 0 || len(doc.Animations) == 0 {
		return false
	}
	hasPointers := false
	for ai := range doc.Animations {
		if len(doc.Animations[ai].Pointers) > 0 {
			hasPointers = true
			break
		}
	}
	if !hasPointers {
		return false
	}
	prefix := "/materials/" + strconv.Itoa(matIdx) + "/"
	for ai := range doc.Animations {
		for pi := range doc.Animations[ai].Pointers {
			ptr := doc.Animations[ai].Pointers[pi].Pointer
			if strings.HasPrefix(ptr, prefix) && strings.Contains(ptr, "/extensions/KHR_texture_transform/") {
				return true
			}
		}
	}
	return false
}

// initialAnimatedTextureTransform returns the initial KHR_texture_transform for
// material matIdx when an animation drives a texture-transform pointer on it:
// preferring the animated slot's Transform (or BaseColorTexture.Transform first),
// falling back to the first texture slot with a non-nil Transform.
func initialAnimatedTextureTransform(doc *gltf.Document, matIdx int) *gltf.TextureTransform {
	if doc == nil || matIdx < 0 || matIdx >= len(doc.Materials) {
		return nil
	}
	gm := &doc.Materials[matIdx]
	prefix := "/materials/" + strconv.Itoa(matIdx) + "/"
	for ai := range doc.Animations {
		for pi := range doc.Animations[ai].Pointers {
			ptr := doc.Animations[ai].Pointers[pi].Pointer
			if !strings.HasPrefix(ptr, prefix) {
				continue
			}
			slot, _, ok := strings.Cut(strings.TrimPrefix(ptr, prefix), "/extensions/KHR_texture_transform/")
			if !ok {
				continue
			}
			if ref := materialTextureRefBySlot(gm, slot); ref != nil && ref.Transform != nil {
				return ref.Transform
			}
		}
	}
	for _, ref := range []*gltf.TextureRef{
		gm.BaseColorTexture,
		gm.MetallicRoughnessTexture,
		gm.NormalTexture,
		gm.OcclusionTexture,
		gm.EmissiveTexture,
	} {
		if ref != nil && ref.Transform != nil {
			return ref.Transform
		}
	}
	return nil
}

func materialTextureRefBySlot(gm *gltf.Material, slot string) *gltf.TextureRef {
	switch slot {
	case "pbrMetallicRoughness/baseColorTexture":
		return gm.BaseColorTexture
	case "pbrMetallicRoughness/metallicRoughnessTexture":
		return gm.MetallicRoughnessTexture
	case "normalTexture":
		return gm.NormalTexture
	case "occlusionTexture":
		return gm.OcclusionTexture
	case "emissiveTexture":
		return gm.EmissiveTexture
	default:
		return nil
	}
}

func (m *Model) ensurePointerState() *modelPointerState {
	if m.pointerState != nil {
		return m.pointerState
	}
	ps := &modelPointerState{
		matsByIdx: make(map[int][]*Material),
		mats:      make(map[int]*modelMaterialPointerState),
		lights:    make(map[int]*modelLightPointerState),
		cameras:   make(map[int]*modelCameraPointerState),
	}
	for _, d := range m.drawables {
		if d == nil {
			continue
		}
		for pi := range d.Parts {
			p := &d.Parts[pi]
			if idx := p.gltfMatIndexPlus1; idx > 0 {
				ps.matsByIdx[idx-1] = append(ps.matsByIdx[idx-1], &p.Material)
			}
			// A coarser level drawn with a glTF material of its own, such as a billboard card, follows that material's pointers; a rigid level of a skinned part whose Material was cleared draws with the part's.
			p.ownLODItems(func(_, _ int, lv *PartLOD) {
				if lv.Material != nil && lv.gltfMatIndexPlus1 > 0 {
					ps.matsByIdx[lv.gltfMatIndexPlus1-1] = append(ps.matsByIdx[lv.gltfMatIndexPlus1-1], lv.Material)
				}
			})
		}
	}
	m.pointerState = ps
	return ps
}

func (m *Model) materialPointerState(ps *modelPointerState, matIdx int) *modelMaterialPointerState {
	if st, ok := ps.mats[matIdx]; ok {
		return st
	}
	st := &modelMaterialPointerState{
		emissiveStrength: 1,
		uvScale:          [2]float32{1, 1},
	}
	if m.Doc != nil && matIdx >= 0 && matIdx < len(m.Doc.Materials) {
		gm := &m.Doc.Materials[matIdx]
		st.emissiveFactor = gm.EmissiveFactor
		if s, err := gm.EmissiveStrength(); err == nil {
			st.emissiveStrength = s
		}
		if tf := initialAnimatedTextureTransform(m.Doc, matIdx); tf != nil {
			st.uvScale = tf.Scale
			st.uvOffset = tf.Offset
			st.uvRotation = tf.Rotation
		}
	}
	if mats := ps.matsByIdx[matIdx]; len(mats) > 0 {
		mat := mats[0]
		uvt := mat.UVTransform.Normalized()
		if uvt != render3d.IdentityUVTransform() {
			st.uvScale = uvt.Scale
			st.uvOffset = uvt.Offset
		}
		if mat.UVRotation != 0 {
			st.uvRotation = mat.UVRotation
		}
	}
	ps.mats[matIdx] = st
	return st
}

func (m *Model) lightPointerState(ps *modelPointerState, lightIdx int) *modelLightPointerState {
	if st, ok := ps.lights[lightIdx]; ok {
		return st
	}
	st := &modelLightPointerState{
		color:     [3]float32{1, 1, 1},
		intensity: 1,
		outerDeg:  45,
	}
	if m.Doc != nil && lightIdx >= 0 && lightIdx < len(m.Doc.Lights) {
		gl := &m.Doc.Lights[lightIdx]
		st.color = gl.Color
		st.intensity = gl.Intensity
		if gl.Type == gltf.LightSpot {
			st.innerDeg = math3d.RadToDeg(gl.InnerCone)
			st.outerDeg = math3d.RadToDeg(gl.OuterCone)
			st.hasOuter = true
		}
	}
	ps.lights[lightIdx] = st
	return st
}

func (m *Model) cameraPointerState(ps *modelPointerState, camIdx int) *modelCameraPointerState {
	if st, ok := ps.cameras[camIdx]; ok {
		return st
	}
	st := &modelCameraPointerState{
		near: 0.1,
		far:  1000,
		xmag: 1,
		ymag: 1,
	}
	if m.Doc != nil && camIdx >= 0 && camIdx < len(m.Doc.Cameras) {
		gc := &m.Doc.Cameras[camIdx]
		st.near = gc.ZNear
		if gc.ZFar > 0 {
			st.far = gc.ZFar
		} else if gc.Type == gltf.CameraPerspective && st.near >= st.far {
			st.far = st.near * 1000
		}
		st.xmag = gc.XMag
		st.ymag = gc.YMag
		st.origXMag = gc.XMag
		st.origYMag = gc.YMag
	}
	ps.cameras[camIdx] = st
	return st
}

// ApplyPointers applies evaluated KHR_animation_pointer samples onto the live materials (factors, emissive strength, normal scale, occlusion strength, alpha cutoff, clearcoat/transmission/IOR, the sheen, specular, anisotropy and iridescence factors, and KHR_texture_transform UV offset/scale/rotation), lights, cameras, and nodes built for m (translation, rotation, scale, morph weights, and KHR_node_visibility visible, which shows or hides the built node as Build does from the node's loaded visibility) without mutating m.Doc.
//
// It returns the number of samples applied to at least one live target. Unknown pointers, out-of-range indices, mismatched value counts, and samples holding a NaN or infinite value are ignored, so the target keeps its previous value. glTF loading does not refuse non-finite keyframes and interpolation can overflow, so this is where the per-property appliers are guarded: they clamp with max and min, which pass NaN through, and rely on every value they receive being finite.
func (m *Model) ApplyPointers(samples []gltf.PointerSample) int {
	if m == nil || len(samples) == 0 {
		return 0
	}
	ps := m.ensurePointerState()
	applied := 0
	var touchedSpotLights map[int]bool
	var touchedCameraPlanes map[int]bool
	var batchYMag map[int]bool
	var batchXMag map[int]bool
	var levelWeights []lodWeightSample

	for _, s := range samples {
		if len(s.Values) == 0 || !allFinite32(s.Values) {
			continue
		}
		seg, ok := splitPointerTokens(s.Pointer)
		if !ok || len(seg) < 3 {
			continue
		}
		switch seg[0] {
		case "materials":
			idx, ok := parsePointerIndex(seg[1])
			if !ok {
				continue
			}
			if m.applyMaterialPointer(ps, idx, seg[2:], s.Values) {
				applied++
			}
		case "extensions":
			if len(seg) < 5 || seg[1] != "KHR_lights_punctual" || seg[2] != "lights" {
				continue
			}
			idx, ok := parsePointerIndex(seg[3])
			if !ok {
				continue
			}
			if isSpot, did := m.applyLightPointer(ps, idx, seg[4:], s.Values); did {
				applied++
				if isSpot {
					if touchedSpotLights == nil {
						touchedSpotLights = make(map[int]bool)
					}
					touchedSpotLights[idx] = true
				}
			}
		case "cameras":
			if len(seg) != 4 {
				continue
			}
			idx, ok := parsePointerIndex(seg[1])
			if !ok {
				continue
			}
			camFlags, did := m.applyCameraPointer(ps, idx, seg[2], seg[3], s.Values)
			if did {
				applied++
				if camFlags&camTouchPlane != 0 {
					if touchedCameraPlanes == nil {
						touchedCameraPlanes = make(map[int]bool)
					}
					touchedCameraPlanes[idx] = true
				}
				if camFlags&camTouchYMag != 0 {
					if batchYMag == nil {
						batchYMag = make(map[int]bool)
					}
					batchYMag[idx] = true
				}
				if camFlags&camTouchXMag != 0 {
					if batchXMag == nil {
						batchXMag = make(map[int]bool)
					}
					batchXMag[idx] = true
				}
			}
		case "nodes":
			idx, ok := parsePointerIndex(seg[1])
			if !ok {
				continue
			}
			prop := ""
			switch {
			case len(seg) == 3:
				prop = seg[2]
			case gltf.IsNodeVisibilityPointer(s.Pointer):
				prop = nodeVisibilityProp
			default:
				continue
			}
			if prop == "weights" {
				if d, k := m.lodLevelOf(idx); k > 0 {
					levelWeights = append(levelWeights, lodWeightSample{d, k, s.Values})
					continue
				}
			}
			if m.applyNodePointer(idx, prop, s.Values) {
				applied++
			}
		}
	}
	// A drawable's weights drive its coarser LOD levels too, so the levels take theirs after all of the drawables'.
	for _, w := range levelWeights {
		if w.d.SetLODMorphWeights(w.level, w.weights) == nil {
			applied++
		}
	}

	// Finalize spot light cone invariants after all samples in the batch so
	// innerConeAngle and outerConeAngle compose regardless of channel order.
	for li := range touchedSpotLights {
		st := ps.lights[li]
		outer := min(max(st.outerDeg, minAnimOuterCone), 90)
		inner := max(st.innerDeg, 0)
		if inner >= outer {
			inner = math.Nextafter32(outer, 0)
		}
		for _, l := range m.lights[li] {
			if l.Doc.Kind != sceneformat.LightSpot {
				continue
			}
			o := outer
			l.Doc.OuterCone = &o
			l.Doc.InnerCone = inner
		}
	}

	// Apply orthographic xmag -> OrthoHeight fallback only when ymag was not
	// driven in this ApplyPointers call, so a subsequent xmag-only animation
	// is never permanently shadowed by an earlier ymag update.
	for ci := range batchXMag {
		if batchYMag[ci] {
			continue
		}
		st := ps.cameras[ci]
		ymag := st.xmag
		if st.origXMag > 0 && st.origYMag > 0 {
			ymag = st.xmag * (st.origYMag / st.origXMag)
		}
		h := max(2*ymag, 0.001)
		for _, c := range m.cameras[ci] {
			if c.Doc.EffectiveProjection() == sceneformat.ProjectionOrthographic {
				val := h
				c.Doc.OrthoHeight = &val
			}
		}
	}

	// Finalize camera near/far invariants only when znear or zfar was touched in
	// this batch, so znear and zfar compose regardless of channel order without
	// overwriting untouched clip planes.
	for ci := range touchedCameraPlanes {
		st := ps.cameras[ci]
		for _, c := range m.cameras[ci] {
			near := st.near
			if c.Doc.EffectiveProjection() == sceneformat.ProjectionPerspective {
				near = max(near, 0.001)
			}
			far := max(st.far, near+0.001)
			nCopy, fCopy := near, far
			c.Doc.Near = &nCopy
			c.Doc.Far = &fCopy
		}
	}

	return applied
}

// ApplyPointers applies evaluated KHR_animation_pointer samples to the built
// glTF model objectID in b without mutating its *gltf.Document. It returns the
// number of samples applied, or 0 when b is nil or has no model for objectID.
func (b *Built) ApplyPointers(objectID string, samples []gltf.PointerSample) int {
	if b == nil || len(b.Models) == 0 {
		return 0
	}
	m := b.Models[objectID]
	if m == nil {
		return 0
	}
	return m.ApplyPointers(samples)
}

func (m *Model) applyMaterialPointer(ps *modelPointerState, matIdx int, seg []string, v []float32) bool {
	mats := ps.matsByIdx[matIdx]
	if len(mats) == 0 {
		return false
	}
	key := strings.Join(seg, "/")
	switch {
	case key == "pbrMetallicRoughness/baseColorFactor" && len(v) == 4:
		col := math3d.Vec4{X: clampUnitF32(v[0]), Y: clampUnitF32(v[1]), Z: clampUnitF32(v[2]), W: clampUnitF32(v[3])}
		for _, mat := range mats {
			mat.BaseColor = col
		}
		return true
	case key == "pbrMetallicRoughness/metallicFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		for _, mat := range mats {
			mat.Metallic = f
		}
		return true
	case key == "pbrMetallicRoughness/roughnessFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		for _, mat := range mats {
			mat.Roughness = f
		}
		return true
	case key == "emissiveFactor" && len(v) == 3:
		st := m.materialPointerState(ps, matIdx)
		st.emissiveFactor = math3d.Vec3{X: max(v[0], 0), Y: max(v[1], 0), Z: max(v[2], 0)}
		em := st.emissiveFactor.Scale(max(st.emissiveStrength, 0))
		for _, mat := range mats {
			mat.Emissive = em
		}
		return true
	case key == "extensions/KHR_materials_emissive_strength/emissiveStrength" && len(v) == 1:
		st := m.materialPointerState(ps, matIdx)
		st.emissiveStrength = max(v[0], 0)
		em := st.emissiveFactor.Scale(st.emissiveStrength)
		for _, mat := range mats {
			mat.Emissive = em
		}
		return true
	case key == "alphaCutoff" && len(v) == 1:
		f := max(v[0], 0)
		for _, mat := range mats {
			mat.AlphaCutoff = f
		}
		return true
	case key == "normalTexture/scale" && len(v) == 1:
		did := false
		for _, mat := range mats {
			if mat.NormalTexture != nil {
				mat.NormalScale = v[0]
				did = true
			}
		}
		return did
	case key == "occlusionTexture/strength" && len(v) == 1:
		f := clampUnitF32(v[0])
		did := false
		for _, mat := range mats {
			if mat.OcclusionTexture != nil {
				mat.OcclusionStrength = f
				did = true
			}
		}
		return did
	case key == "extensions/KHR_materials_ior/ior" && len(v) == 1:
		f := max(v[0], 0)
		for _, mat := range mats {
			mat.IOR = f
		}
		return true
	case key == "extensions/KHR_materials_transmission/transmissionFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		for _, mat := range mats {
			mat.Transmission = f
		}
		return true
	case key == "extensions/KHR_materials_clearcoat/clearcoatFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		for _, mat := range mats {
			mat.Clearcoat = f
		}
		return true
	case key == "extensions/KHR_materials_clearcoat/clearcoatRoughnessFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		for _, mat := range mats {
			mat.ClearcoatRoughness = f
		}
		return true
	case strings.HasPrefix(key, "extensions/KHR_materials_"):
		return applyMaterialLobePointer(mats, key, v)
	}

	slot, prop, ok := strings.Cut(key, "/extensions/KHR_texture_transform/")
	if !ok {
		return false
	}
	switch slot {
	case "pbrMetallicRoughness/baseColorTexture",
		"pbrMetallicRoughness/metallicRoughnessTexture",
		"normalTexture",
		"occlusionTexture",
		"emissiveTexture":
	default:
		return false
	}
	st := m.materialPointerState(ps, matIdx)
	switch {
	case prop == "offset" && len(v) == 2:
		st.uvOffset = [2]float32{v[0], v[1]}
		uvt := render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		for _, mat := range mats {
			mat.UVTransform = uvt
		}
		return true
	case prop == "scale" && len(v) == 2:
		st.uvScale = [2]float32{v[0], v[1]}
		uvt := render3d.UVTransform{Scale: st.uvScale, Offset: st.uvOffset}
		for _, mat := range mats {
			mat.UVTransform = uvt
		}
		return true
	case prop == "rotation" && len(v) == 1:
		st.uvRotation = v[0]
		for _, mat := range mats {
			mat.UVRotation = v[0]
		}
		return true
	}
	return false
}

// applyMaterialLobePointer writes a KHR_materials_sheen, KHR_materials_specular, KHR_materials_anisotropy or KHR_materials_iridescence property sample v into mats, clamped to the range the extension gives the property, and reports whether key names one with len(v) components. A material without KHR_materials_specular or KHR_materials_iridescence first takes the extension's defaults, so the properties the animation leaves alone keep what glTF draws the material with.
func applyMaterialLobePointer(mats []*Material, key string, v []float32) bool {
	set := func(f func(*Material)) bool {
		for _, mat := range mats {
			f(mat)
		}
		return true
	}
	specular := func(mat *Material) *MaterialSpecular {
		if !mat.Specular.Enabled {
			mat.Specular = MaterialSpecular{Enabled: true, Factor: 1, Color: math3d.Vec3{X: 1, Y: 1, Z: 1}}
		}
		return &mat.Specular
	}
	iridescence := func(mat *Material) *MaterialIridescence {
		if mat.Iridescence == (MaterialIridescence{}) {
			mat.Iridescence = MaterialIridescence{IOR: 1.3, ThicknessMinimum: 100, ThicknessMaximum: 400}
		}
		return &mat.Iridescence
	}
	switch {
	case key == "extensions/KHR_materials_sheen/sheenColorFactor" && len(v) == 3:
		c := [3]float32{clampUnitF32(v[0]), clampUnitF32(v[1]), clampUnitF32(v[2])}
		return set(func(mat *Material) { mat.Sheen.Color = c })
	case key == "extensions/KHR_materials_sheen/sheenRoughnessFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		return set(func(mat *Material) { mat.Sheen.Roughness = f })
	case key == "extensions/KHR_materials_specular/specularFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		return set(func(mat *Material) { specular(mat).Factor = f })
	case key == "extensions/KHR_materials_specular/specularColorFactor" && len(v) == 3:
		c := math3d.Vec3{X: max(v[0], 0), Y: max(v[1], 0), Z: max(v[2], 0)}
		return set(func(mat *Material) { specular(mat).Color = c })
	case key == "extensions/KHR_materials_anisotropy/anisotropyStrength" && len(v) == 1:
		f := clampUnitF32(v[0])
		return set(func(mat *Material) { mat.Anisotropy.Strength = f })
	case key == "extensions/KHR_materials_anisotropy/anisotropyRotation" && len(v) == 1:
		f := v[0]
		return set(func(mat *Material) { mat.Anisotropy.Rotation = f })
	case key == "extensions/KHR_materials_iridescence/iridescenceFactor" && len(v) == 1:
		f := clampUnitF32(v[0])
		return set(func(mat *Material) { iridescence(mat).Factor = f })
	case key == "extensions/KHR_materials_iridescence/iridescenceIor" && len(v) == 1:
		f := max(v[0], 1)
		return set(func(mat *Material) { iridescence(mat).IOR = f })
	// The two thicknesses are clamped independently and may cross, as when a material without the extension keeps the default minimum of 100 while its maximum animates below it. KHR_materials_iridescence allows iridescenceThicknessMinimum to exceed iridescenceThicknessMaximum (the thickness texture's green then maps onto a falling range), the film is ThicknessMaximum thick without a thickness texture, and the glTF loader and GLB exporter both accept the crossed pair, so ordering them here would change what the document means.
	case key == "extensions/KHR_materials_iridescence/iridescenceThicknessMinimum" && len(v) == 1:
		f := max(v[0], 0)
		return set(func(mat *Material) { iridescence(mat).ThicknessMinimum = f })
	case key == "extensions/KHR_materials_iridescence/iridescenceThicknessMaximum" && len(v) == 1:
		f := max(v[0], 0)
		return set(func(mat *Material) { iridescence(mat).ThicknessMaximum = f })
	}
	return false
}

func (m *Model) applyLightPointer(ps *modelPointerState, lightIdx int, seg []string, v []float32) (isSpot, applied bool) {
	lights := m.lights[lightIdx]
	if len(lights) == 0 {
		return false, false
	}
	st := m.lightPointerState(ps, lightIdx)
	intensityScale := m.modelLightIntensity
	if intensityScale == 0 {
		intensityScale = 1
	}
	syncColorAndIntensity := func() {
		col, peak := st.color, float32(1)
		if mx := max(col[0], col[1], col[2]); mx > 1 {
			peak = mx
			col[0] /= mx
			col[1] /= mx
			col[2] /= mx
		}
		hex := linearRGBHex(col)
		eff := max(st.intensity, 0) * peak * intensityScale
		for _, l := range lights {
			l.Doc.Color = hex
			l.Doc.ColorLinear = nil
			val := eff
			l.Doc.Intensity = &val
		}
	}
	switch key := strings.Join(seg, "/"); {
	case key == "color" && len(v) == 3:
		st.color = [3]float32{max(v[0], 0), max(v[1], 0), max(v[2], 0)}
		syncColorAndIntensity()
		return false, true
	case key == "intensity" && len(v) == 1:
		st.intensity = max(v[0], 0)
		syncColorAndIntensity()
		return false, true
	case key == "range" && len(v) == 1:
		r := max(v[0], 0)
		did := false
		for _, l := range lights {
			if l.Doc.Kind != sceneformat.LightDirectional {
				l.Doc.Range = r
				did = true
			}
		}
		return false, did
	case key == "spot/innerConeAngle" && len(v) == 1:
		hasSpot := false
		for _, l := range lights {
			if l.Doc.Kind == sceneformat.LightSpot {
				hasSpot = true
				break
			}
		}
		if !hasSpot {
			return false, false
		}
		st.innerDeg = math3d.RadToDeg(v[0])
		return true, true
	case key == "spot/outerConeAngle" && len(v) == 1:
		hasSpot := false
		for _, l := range lights {
			if l.Doc.Kind == sceneformat.LightSpot {
				hasSpot = true
				break
			}
		}
		if !hasSpot {
			return false, false
		}
		st.outerDeg = math3d.RadToDeg(v[0])
		st.hasOuter = true
		return true, true
	}
	return false, false
}

const (
	camTouchPlane uint8 = 1 << iota
	camTouchYMag
	camTouchXMag
)

func (m *Model) applyCameraPointer(ps *modelPointerState, camIdx int, projection, prop string, v []float32) (uint8, bool) {
	if len(v) != 1 {
		return 0, false
	}
	cams := m.cameras[camIdx]
	if len(cams) == 0 {
		return 0, false
	}
	wantProj := sceneformat.ProjectionPerspective
	switch projection {
	case "perspective":
		wantProj = sceneformat.ProjectionPerspective
	case "orthographic":
		wantProj = sceneformat.ProjectionOrthographic
	default:
		return 0, false
	}
	matching := false
	for _, c := range cams {
		if c.Doc.EffectiveProjection() == wantProj {
			matching = true
			break
		}
	}
	if !matching {
		return 0, false
	}
	st := m.cameraPointerState(ps, camIdx)
	switch projection + "/" + prop {
	case "perspective/yfov":
		fov := min(max(math3d.RadToDeg(v[0]), 0.001), 179.999)
		for _, c := range cams {
			if c.Doc.EffectiveProjection() == sceneformat.ProjectionPerspective {
				f := fov
				c.Doc.FOV = &f
				c.Doc.FocalLength = nil
				c.Doc.SensorWidth = nil
				c.Doc.SensorHeight = nil
				c.Doc.SensorFit = ""
			}
		}
		return 0, true
	case "orthographic/ymag":
		st.ymag = max(v[0], 0.0005)
		h := 2 * st.ymag
		for _, c := range cams {
			if c.Doc.EffectiveProjection() == sceneformat.ProjectionOrthographic {
				val := h
				c.Doc.OrthoHeight = &val
			}
		}
		return camTouchYMag, true
	case "orthographic/xmag":
		st.xmag = max(v[0], 0.0005)
		return camTouchXMag, true
	case "perspective/znear", "orthographic/znear":
		st.near = v[0]
		return camTouchPlane, true
	case "perspective/zfar", "orthographic/zfar":
		st.far = v[0]
		return camTouchPlane, true
	}
	return 0, false
}

// nodeVisibilityProp is the property applyNodePointer takes for a node's KHR_node_visibility visible pointer.
const nodeVisibilityProp = "extensions/KHR_node_visibility/visible"

// lodWeightSample is a morph weight sample for coarser LOD level level of d.
type lodWeightSample struct {
	d       *Drawable
	level   int
	weights []float32
}

// lodLevelOf returns the drawable and coarser LOD level drawn at the node built for glTF node nodeIdx (LODNode.Node), or level 0 when none is.
func (m *Model) lodLevelOf(nodeIdx int) (*Drawable, int) {
	if nodeIdx < 0 || nodeIdx >= len(m.Nodes) || m.Nodes[nodeIdx] == nil {
		return nil, 0
	}
	for _, d := range m.drawables {
		if k := d.lodLevelAt(m.Nodes[nodeIdx]); k > 0 {
			return d, k
		}
	}
	return nil, 0
}

func (m *Model) applyNodePointer(nodeIdx int, prop string, v []float32) bool {
	if nodeIdx < 0 || nodeIdx >= len(m.Nodes) || m.Nodes[nodeIdx] == nil {
		return false
	}
	n := m.Nodes[nodeIdx]
	switch {
	case prop == "translation" && len(v) == 3:
		tr := n.Local
		tr.Pos = math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}
		n.SetLocal(tr)
		return true
	case prop == "rotation" && len(v) == 4:
		tr := n.Local
		tr.Rot = math3d.Quat{X: v[0], Y: v[1], Z: v[2], W: v[3]}.Norm()
		n.SetLocal(tr)
		return true
	case prop == "scale" && len(v) == 3:
		tr := n.Local
		tr.Scale = math3d.Vec3{X: v[0], Y: v[1], Z: v[2]}
		n.SetLocal(tr)
		return true
	case prop == nodeVisibilityProp && len(v) == 1:
		// KHR_animation_pointer reads 0 as false and any other value as true.
		n.SetVisible(v[0] != 0)
		return true
	case prop == "weights" && len(v) > 0:
		if d, ok := scene3d.AttachmentAs[*Drawable](n, AttachmentKey); ok && d != nil {
			if err := d.SetMorphWeights(v); err == nil {
				return true
			}
		}
		return false
	}
	return false
}

var pointerTokenUnescaper = strings.NewReplacer("~1", "/", "~0", "~")

func splitPointerTokens(pointer string) ([]string, bool) {
	if !strings.HasPrefix(pointer, "/") {
		return nil, false
	}
	seg := strings.Split(pointer[1:], "/")
	for i, s := range seg {
		for j := 0; j < len(s); j++ {
			if s[j] == '~' && (j+1 == len(s) || (s[j+1] != '0' && s[j+1] != '1')) {
				return nil, false
			}
		}
		seg[i] = pointerTokenUnescaper.Replace(s)
	}
	return seg, true
}

func parsePointerIndex(s string) (int, bool) {
	i, err := strconv.Atoi(s)
	if err != nil || i < 0 || strconv.Itoa(i) != s {
		return 0, false
	}
	return i, true
}

func allFinite32(vals []float32) bool {
	for _, v := range vals {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return false
		}
	}
	return true
}
