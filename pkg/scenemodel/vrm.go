package scenemodel

import (
	"errors"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/anim3d"
	"github.com/nsgo-dev/nsgo-game/pkg/gltf"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/render3d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
)

type vrmMaterialBaseline struct {
	baseColor   math3d.Vec4
	emissive    math3d.Vec3
	shadeColor  math3d.Vec3
	shadowColor math3d.Vec3
	matcap      math3d.Vec3
	rimColor    math3d.Vec3
	rimScalar   float32
	outline     math3d.Vec4
	uvTransform render3d.UVTransform
	uvRotation  float32
}

// hasVRMTextureTransformBind reports whether any VRM 1.0 preset or custom
// expression targets matIdx with a textureTransformBind, so Build leaves mesh
// UVs unbaked and seeds Material.UVTransform / Material.UVRotation instead.
func hasVRMTextureTransformBind(doc *gltf.Document, matIdx int) bool {
	if doc == nil || doc.VRM == nil {
		return false
	}
	check := func(m map[string]*gltf.VRMExpression) bool {
		for _, e := range m {
			if e == nil {
				continue
			}
			for _, tb := range e.TextureTransformBinds {
				if tb.Material == matIdx {
					return true
				}
			}
		}
		return false
	}
	return check(doc.VRM.Expressions.Preset) || check(doc.VRM.Expressions.Custom)
}

type vrmFirstPersonNode struct {
	node        *scene3d.Node
	rule        gltf.VRMFirstPersonType
	isHeadMesh  bool
	origVisible bool
}

// VRMController drives runtime VRM 1.0 (VRMC_vrm) avatar features on a built
// *Model without mutating *gltf.Document: facial expressions (morph target,
// material color, and texture transform binds with IsBinary and override rules),
// eye LookAt (bone rotation or expression gaze curves), first-person mesh
// visibility annotations, and MToon UV animation timing.
type VRMController struct {
	model  *Model
	vrm    *gltf.VRM1
	expr   *anim3d.VRMExpressionState
	lookAt *anim3d.VRMLookAtEvaluator

	lastExpr anim3d.VRMExpressionResult

	hasLookTarget bool
	lookTarget    math3d.Vec3
	eyesApplied   bool

	headNodeIdx     int
	leftEyeNodeIdx  int
	rightEyeNodeIdx int
	leftEyeRestRot  math3d.Quat
	rightEyeRestRot math3d.Quat

	// partsByMat maps glTF material index to live built Parts.
	partsByMat map[int][]*Part
	// matBase stores each touched material's immutable initial baseline.
	matBase map[int]vrmMaterialBaseline
	// uvAnimParts lists all parts with non-zero MToon UV animation speeds.
	uvAnimParts []*Part

	// morphDrawables maps glTF node index -> drawable + baseline weights for nodes targeted by expressions.
	morphDrawables map[int]*Drawable
	morphBase      map[int][]float32

	firstPersonMode  bool
	firstPersonNodes []vrmFirstPersonNode

	uvAnimTime float32
}

// NewVRMController creates a runtime VRM 1.0 controller for model. It returns
// an error when model is nil, has no glTF Document, or carries no VRMC_vrm
// extension.
func NewVRMController(model *Model) (*VRMController, error) {
	if model == nil || model.Doc == nil {
		return nil, errors.New("scenemodel: nil model or glTF document")
	}
	if model.Doc.VRM == nil {
		return nil, errors.New("scenemodel: model has no VRMC_vrm extension")
	}
	vrm := model.Doc.VRM
	c := &VRMController{
		model:           model,
		vrm:             vrm,
		expr:            anim3d.NewVRMExpressionState(vrm),
		lookAt:          anim3d.NewVRMLookAtEvaluator(vrm.LookAt),
		headNodeIdx:     -1,
		leftEyeNodeIdx:  -1,
		rightEyeNodeIdx: -1,
		leftEyeRestRot:  math3d.QuatIdentity(),
		rightEyeRestRot: math3d.QuatIdentity(),
		partsByMat:      make(map[int][]*Part),
		matBase:         make(map[int]vrmMaterialBaseline),
		morphDrawables:  make(map[int]*Drawable),
		morphBase:       make(map[int][]float32),
	}

	if idx, ok := anim3d.VRMHumanBoneNode(model.Doc, "head"); ok {
		c.headNodeIdx = idx
	}
	if idx, ok := anim3d.VRMHumanBoneNode(model.Doc, "leftEye"); ok {
		c.leftEyeNodeIdx = idx
		if idx < len(model.Nodes) && model.Nodes[idx] != nil {
			c.leftEyeRestRot = model.Nodes[idx].Local.Rot
		} else if idx < len(model.Doc.Nodes) {
			c.leftEyeRestRot = model.Doc.Nodes[idx].Rotation
		}
		if c.leftEyeRestRot.LenSq() < 1e-12 {
			c.leftEyeRestRot = math3d.QuatIdentity()
		}
	}
	if idx, ok := anim3d.VRMHumanBoneNode(model.Doc, "rightEye"); ok {
		c.rightEyeNodeIdx = idx
		if idx < len(model.Nodes) && model.Nodes[idx] != nil {
			c.rightEyeRestRot = model.Nodes[idx].Local.Rot
		} else if idx < len(model.Doc.Nodes) {
			c.rightEyeRestRot = model.Doc.Nodes[idx].Rotation
		}
		if c.rightEyeRestRot.LenSq() < 1e-12 {
			c.rightEyeRestRot = math3d.QuatIdentity()
		}
	}

	// Index live parts by glTF material index and capture baselines.
	for _, d := range model.drawables {
		if d == nil {
			continue
		}
		for pi := range d.Parts {
			p := &d.Parts[pi]
			if idx := p.gltfMatIndexPlus1; idx > 0 {
				matIdx := idx - 1
				c.partsByMat[matIdx] = append(c.partsByMat[matIdx], p)
				if _, exists := c.matBase[matIdx]; !exists {
					c.matBase[matIdx] = vrmMaterialBaseline{
						baseColor:   p.Material.BaseColor,
						emissive:    p.Material.Emissive,
						shadeColor:  p.Material.Toon.ShadeColor,
						shadowColor: p.Material.Toon.ShadowColor,
						matcap:      p.Material.Toon.MatcapFactor,
						rimColor:    p.Material.Toon.RimColor,
						rimScalar:   p.Material.Toon.Rim,
						outline:     p.Material.OutlineColor,
						uvTransform: p.Material.UVTransform.Normalized(),
						uvRotation:  p.Material.UVRotation,
					}
				}
			}
			t := &p.Material.Toon
			if t.UVAnimationScrollX != 0 || t.UVAnimationScrollY != 0 || t.UVAnimationRotation != 0 {
				c.uvAnimParts = append(c.uvAnimParts, p)
			}
		}
	}

	// Capture morph target baselines for every node referenced by expressions.
	collectMorphNodes := func(exprMap map[string]*gltf.VRMExpression) {
		for _, e := range exprMap {
			if e == nil {
				continue
			}
			for _, mb := range e.MorphTargetBinds {
				if _, seen := c.morphDrawables[mb.Node]; seen {
					continue
				}
				if mb.Node >= 0 && mb.Node < len(model.Nodes) && model.Nodes[mb.Node] != nil {
					if d, ok := scene3d.AttachmentAs[*Drawable](model.Nodes[mb.Node], AttachmentKey); ok && d != nil {
						c.morphDrawables[mb.Node] = d
						c.morphBase[mb.Node] = d.MorphWeights()
					}
				}
			}
		}
	}
	collectMorphNodes(vrm.Expressions.Preset)
	collectMorphNodes(vrm.Expressions.Custom)

	c.initFirstPersonNodes()
	c.applyFirstPersonVisibility()
	return c, nil
}

func (c *VRMController) initFirstPersonNodes() {
	doc := c.model.Doc
	headSubtree := make(map[int]bool)
	if c.headNodeIdx >= 0 && c.headNodeIdx < len(doc.Nodes) {
		var mark func(ni int)
		mark = func(ni int) {
			if headSubtree[ni] || ni < 0 || ni >= len(doc.Nodes) {
				return
			}
			headSubtree[ni] = true
			for _, ch := range doc.Nodes[ni].Children {
				mark(ch)
			}
		}
		mark(c.headNodeIdx)
	}

	annotations := make(map[int]gltf.VRMFirstPersonType)
	if c.vrm.FirstPerson != nil {
		for _, ann := range c.vrm.FirstPerson.MeshAnnotations {
			annotations[ann.Node] = ann.Type
		}
	}

	seenNodes := make(map[int]bool)
	addNode := func(ni int, rule gltf.VRMFirstPersonType) {
		if seenNodes[ni] || ni < 0 || ni >= len(c.model.Nodes) || c.model.Nodes[ni] == nil {
			return
		}
		seenNodes[ni] = true
		n := c.model.Nodes[ni]
		c.firstPersonNodes = append(c.firstPersonNodes, vrmFirstPersonNode{
			node:        n,
			rule:        rule,
			isHeadMesh:  isHeadRelatedMeshNode(doc, ni, headSubtree),
			origVisible: n.Visible,
		})
	}

	if c.vrm.FirstPerson != nil {
		for _, ann := range c.vrm.FirstPerson.MeshAnnotations {
			addNode(ann.Node, annotations[ann.Node])
		}
	}
	// Any unannotated mesh node defaults to VRMFirstPersonAuto per VRM 1.0 spec.
	for ni := range doc.Nodes {
		if doc.Nodes[ni].Mesh >= 0 {
			if rule, ok := annotations[ni]; ok {
				addNode(ni, rule)
			} else {
				addNode(ni, gltf.VRMFirstPersonAuto)
			}
		}
	}
}

func isHeadRelatedMeshNode(doc *gltf.Document, nodeIdx int, headSubtree map[int]bool) bool {
	if len(headSubtree) == 0 || nodeIdx < 0 || nodeIdx >= len(doc.Nodes) {
		return false
	}
	if headSubtree[nodeIdx] {
		return true
	}
	gn := &doc.Nodes[nodeIdx]
	if gn.Skin < 0 || gn.Skin >= len(doc.Skins) || gn.Mesh < 0 || gn.Mesh >= len(doc.Meshes) {
		return false
	}
	skin := &doc.Skins[gn.Skin]
	headJointIndices := make(map[uint16]bool)
	for ji, jointNode := range skin.Joints {
		if headSubtree[jointNode] && ji <= math.MaxUint16 {
			headJointIndices[uint16(ji)] = true
		}
	}
	if len(headJointIndices) == 0 {
		return false
	}
	mesh := &doc.Meshes[gn.Mesh]
	for pi := range mesh.Primitives {
		prim := &mesh.Primitives[pi]
		for v := range prim.Joints0 {
			if v >= len(prim.Weights0) {
				break
			}
			j := prim.Joints0[v]
			w := prim.Weights0[v]
			if (w.X > 0 && headJointIndices[j[0]]) ||
				(w.Y > 0 && headJointIndices[j[1]]) ||
				(w.Z > 0 && headJointIndices[j[2]]) ||
				(w.W > 0 && headJointIndices[j[3]]) {
				return true
			}
		}
	}
	return false
}

// Meta returns the VRM 1.0 avatar metadata, or nil if c is nil.
func (c *VRMController) Meta() *gltf.VRMMeta {
	if c == nil || c.vrm == nil {
		return nil
	}
	return &c.vrm.Meta
}

// VRM returns the parsed VRM 1.0 extension, or nil if c is nil.
func (c *VRMController) VRM() *gltf.VRM1 {
	if c == nil {
		return nil
	}
	return c.vrm
}

// BoneMap constructs a ProfileHumanoid anim3d.BoneMap from the avatar's VRM
// humanoid mapping, ready to pass to anim3d.Retarget.
func (c *VRMController) BoneMap() (anim3d.BoneMap, error) {
	if c == nil || c.model == nil {
		return anim3d.BoneMap{}, errors.New("scenemodel: nil VRMController")
	}
	return anim3d.BoneMapFromVRM(c.model.Doc)
}

// SetExpression sets the requested weight in [0, 1] for preset or custom
// expression name. Call Apply or Update to apply evaluated expressions onto
// the live model.
func (c *VRMController) SetExpression(name string, weight float32) {
	if c == nil {
		return
	}
	c.expr.SetWeight(name, weight)
}

// Expression returns the raw requested weight for expression name.
func (c *VRMController) Expression(name string) float32 {
	if c == nil {
		return 0
	}
	return c.expr.Weight(name)
}

// EffectiveExpression returns the most recently evaluated effective weight of
// expression name after IsBinary quantization and blink/lookAt/mouth overrides.
func (c *VRMController) EffectiveExpression(name string) float32 {
	if c == nil || c.lastExpr.Weights == nil {
		return 0
	}
	return c.lastExpr.Weights[name]
}

// ResetExpressions clears all requested expression weights to zero.
func (c *VRMController) ResetExpressions() {
	if c == nil {
		return
	}
	c.expr.Reset()
}

// SetLookAtTarget aims the avatar's gaze at worldPos on subsequent Apply/Update calls.
func (c *VRMController) SetLookAtTarget(worldPos math3d.Vec3) {
	if c == nil || !worldPos.IsFinite() {
		return
	}
	c.lookTarget = worldPos
	c.hasLookTarget = true
}

// ClearLookAtTarget disables eye gaze tracking and restores eye bones on the next Apply/Update.
func (c *VRMController) ClearLookAtTarget() {
	if c == nil {
		return
	}
	c.hasLookTarget = false
}

// LookAtTarget returns the active LookAt world target position and true, or zero and false.
func (c *VRMController) LookAtTarget() (math3d.Vec3, bool) {
	if c == nil || !c.hasLookTarget {
		return math3d.Vec3{}, false
	}
	return c.lookTarget, true
}

// SetFirstPersonMode toggles first-person vs third-person mesh visibility rules
// from VRMC_vrm.firstPerson.meshAnnotations and applies them immediately.
func (c *VRMController) SetFirstPersonMode(firstPerson bool) {
	if c == nil {
		return
	}
	c.firstPersonMode = firstPerson
	c.applyFirstPersonVisibility()
}

// FirstPersonMode reports whether first-person visibility filtering is active.
func (c *VRMController) FirstPersonMode() bool {
	if c == nil {
		return false
	}
	return c.firstPersonMode
}

// UVAnimationTime returns the accumulated MToon UV animation time in seconds.
func (c *VRMController) UVAnimationTime() float32 {
	if c == nil {
		return 0
	}
	return c.uvAnimTime
}

// SetUVAnimationTime sets the MToon UV animation clock in seconds directly.
func (c *VRMController) SetUVAnimationTime(sec float32) {
	if c == nil || math.IsNaN(float64(sec)) || math.IsInf(float64(sec), 0) {
		return
	}
	c.uvAnimTime = sec
}

// Update advances MToon UV animation by dt and applies expressions, LookAt,
// and UV animation onto the live model. First-person visibility is applied on
// NewVRMController and SetFirstPersonMode so manual node visibility changes are
// preserved across frames.
func (c *VRMController) Update(dt time.Duration) {
	if c == nil {
		return
	}
	if dt > 0 {
		sec := float32(dt.Seconds())
		if !math.IsNaN(float64(sec)) && !math.IsInf(float64(sec), 0) {
			c.uvAnimTime += sec
		}
	}
	c.Apply()
}

// Apply evaluates active expressions and LookAt, then writes morph weights,
// material colors, texture transforms, eye rotations, and UV animation time
// onto the live model without mutating *gltf.Document.
func (c *VRMController) Apply() {
	if c == nil || c.model == nil {
		return
	}

	// 1. Evaluate LookAt (pass raw expression weights first if expression mode).
	var lookAtExprWeights map[string]float32
	var lookRes anim3d.VRMLookAtResult
	if c.hasLookTarget && c.vrm.LookAt != nil {
		headWorld := math3d.Mat4Identity()
		if c.headNodeIdx >= 0 && c.headNodeIdx < len(c.model.Nodes) && c.model.Nodes[c.headNodeIdx] != nil {
			headWorld = c.model.Nodes[c.headNodeIdx].WorldMatrix()
		}
		if c.vrm.LookAt.Type == gltf.VRMLookAtExpression {
			// Evaluate unscaled expression lookAt weights; VRMExpressionState applies overrideLookAt.
			lookRes = c.lookAt.Evaluate(headWorld, c.lookTarget, 1.0)
			lookAtExprWeights = lookRes.ExpressionWeights
		}
	}

	// 2. Evaluate expressions (including IsBinary and blink/lookAt/mouth overrides).
	res := c.expr.Evaluate(lookAtExprWeights)
	c.lastExpr = res

	// 3. Evaluate & apply bone-mode LookAt using evaluated LookAtOverrideScale.
	if c.vrm.LookAt != nil && c.vrm.LookAt.Type == gltf.VRMLookAtBone {
		if c.hasLookTarget {
			headWorld := math3d.Mat4Identity()
			if c.headNodeIdx >= 0 && c.headNodeIdx < len(c.model.Nodes) && c.model.Nodes[c.headNodeIdx] != nil {
				headWorld = c.model.Nodes[c.headNodeIdx].WorldMatrix()
			}
			lookRes = c.lookAt.Evaluate(headWorld, c.lookTarget, res.LookAtOverrideScale)
			c.setEyeRotation(c.leftEyeNodeIdx, lookRes.LeftEyeRot.Mul(c.leftEyeRestRot).Norm())
			c.setEyeRotation(c.rightEyeNodeIdx, lookRes.RightEyeRot.Mul(c.rightEyeRestRot).Norm())
			c.eyesApplied = true
		} else if c.eyesApplied {
			c.setEyeRotation(c.leftEyeNodeIdx, c.leftEyeRestRot)
			c.setEyeRotation(c.rightEyeNodeIdx, c.rightEyeRestRot)
			c.eyesApplied = false
		}
	}

	// 4. Apply morph target weights (resetting expression-managed nodes to baseline first).
	if len(c.morphDrawables) > 0 {
		perNode := make(map[int][]float32, len(c.morphDrawables))
		for nodeIdx, base := range c.morphBase {
			perNode[nodeIdx] = slices.Clone(base)
		}
		for _, mw := range res.MorphWeights {
			ws, ok := perNode[mw.Node]
			if !ok || mw.Index < 0 || mw.Index >= len(ws) {
				continue
			}
			ws[mw.Index] = clampUnitF32(ws[mw.Index] + mw.Weight)
		}
		for nodeIdx, d := range c.morphDrawables {
			_ = d.SetMorphWeights(perNode[nodeIdx])
		}
	}

	// 5. Apply material color binds and texture transform binds from immutable baselines.
	if len(c.matBase) > 0 {
		type matState struct {
			baseColor math3d.Vec4
			emissive  math3d.Vec3
			shade     math3d.Vec3
			matcap    math3d.Vec3
			rim       math3d.Vec3
			outline   math3d.Vec4
			uvScale   [2]float32
			uvOffset  [2]float32
			shadeMod  bool
			rimMod    bool
		}
		states := make(map[int]*matState, len(c.matBase))
		for matIdx, b := range c.matBase {
			states[matIdx] = &matState{
				baseColor: b.baseColor,
				emissive:  b.emissive,
				shade:     b.shadeColor,
				matcap:    b.matcap,
				rim:       b.rimColor,
				outline:   b.outline,
				uvScale:   b.uvTransform.Scale,
				uvOffset:  b.uvTransform.Offset,
			}
		}

		for _, cb := range res.MaterialColorBinds {
			st, ok := states[cb.Material]
			if !ok {
				continue
			}
			b := c.matBase[cb.Material]
			w := cb.Weight
			t := cb.TargetValue
			switch cb.Type {
			case gltf.VRMMaterialColorBase:
				st.baseColor.X += (t[0] - b.baseColor.X) * w
				st.baseColor.Y += (t[1] - b.baseColor.Y) * w
				st.baseColor.Z += (t[2] - b.baseColor.Z) * w
				st.baseColor.W += (t[3] - b.baseColor.W) * w
			case gltf.VRMMaterialColorEmission:
				st.emissive.X += (t[0] - b.emissive.X) * w
				st.emissive.Y += (t[1] - b.emissive.Y) * w
				st.emissive.Z += (t[2] - b.emissive.Z) * w
			case gltf.VRMMaterialColorShade:
				st.shade.X += (t[0] - b.shadeColor.X) * w
				st.shade.Y += (t[1] - b.shadeColor.Y) * w
				st.shade.Z += (t[2] - b.shadeColor.Z) * w
				st.shadeMod = true
			case gltf.VRMMaterialColorMatcap:
				st.matcap.X += (t[0] - b.matcap.X) * w
				st.matcap.Y += (t[1] - b.matcap.Y) * w
				st.matcap.Z += (t[2] - b.matcap.Z) * w
			case gltf.VRMMaterialColorRim:
				st.rim.X += (t[0] - b.rimColor.X) * w
				st.rim.Y += (t[1] - b.rimColor.Y) * w
				st.rim.Z += (t[2] - b.rimColor.Z) * w
				st.rimMod = true
			case gltf.VRMMaterialColorOutline:
				st.outline.X += (t[0] - b.outline.X) * w
				st.outline.Y += (t[1] - b.outline.Y) * w
				st.outline.Z += (t[2] - b.outline.Z) * w
			}
		}

		for _, tb := range res.TextureTransformBinds {
			st, ok := states[tb.Material]
			if !ok {
				continue
			}
			b := c.matBase[tb.Material]
			w := tb.Weight
			s0 := b.uvTransform.Scale
			st.uvScale[0] += (tb.Scale[0] - 1) * s0[0] * w
			st.uvScale[1] += (tb.Scale[1] - 1) * s0[1] * w
			st.uvOffset[0] += tb.Offset[0] * s0[0] * w
			st.uvOffset[1] += tb.Offset[1] * s0[1] * w
		}

		for matIdx, st := range states {
			b := c.matBase[matIdx]
			parts := c.partsByMat[matIdx]
			for _, p := range parts {
				p.Material.BaseColor = math3d.Vec4{
					X: clampUnitF32(st.baseColor.X),
					Y: clampUnitF32(st.baseColor.Y),
					Z: clampUnitF32(st.baseColor.Z),
					W: clampUnitF32(st.baseColor.W),
				}
				p.Material.Emissive = math3d.Vec3{
					X: max(st.emissive.X, 0),
					Y: max(st.emissive.Y, 0),
					Z: max(st.emissive.Z, 0),
				}
				p.Material.Toon.ShadeColor = math3d.Vec3{
					X: max(st.shade.X, 0),
					Y: max(st.shade.Y, 0),
					Z: max(st.shade.Z, 0),
				}
				if st.shadeMod {
					p.Material.Toon.ShadowColor = vrmShadowRatio(p.Material.Toon.ShadeColor, p.Material.BaseColor)
				} else {
					p.Material.Toon.ShadowColor = b.shadowColor
				}
				p.Material.Toon.MatcapFactor = math3d.Vec3{
					X: max(st.matcap.X, 0),
					Y: max(st.matcap.Y, 0),
					Z: max(st.matcap.Z, 0),
				}
				p.Material.Toon.RimColor = math3d.Vec3{
					X: max(st.rim.X, 0),
					Y: max(st.rim.Y, 0),
					Z: max(st.rim.Z, 0),
				}
				if st.rimMod {
					p.Material.Toon.Rim = toonUnit(0.2126*p.Material.Toon.RimColor.X + 0.7152*p.Material.Toon.RimColor.Y + 0.0722*p.Material.Toon.RimColor.Z)
				} else {
					p.Material.Toon.Rim = b.rimScalar
				}
				p.Material.OutlineColor = math3d.Vec4{
					X: max(st.outline.X, 0),
					Y: max(st.outline.Y, 0),
					Z: max(st.outline.Z, 0),
					W: b.outline.W,
				}
				p.Material.UVTransform = render3d.UVTransform{
					Scale:  st.uvScale,
					Offset: st.uvOffset,
				}
				p.Material.UVRotation = b.uvRotation
			}
		}
	}

	// 6. Apply MToon UV animation clock.
	for _, p := range c.uvAnimParts {
		p.Material.Toon.UVAnimationTime = c.uvAnimTime
	}
}

func (c *VRMController) setEyeRotation(nodeIdx int, rot math3d.Quat) {
	if nodeIdx < 0 || nodeIdx >= len(c.model.Nodes) || c.model.Nodes[nodeIdx] == nil {
		return
	}
	n := c.model.Nodes[nodeIdx]
	tr := n.Local
	tr.Rot = rot
	n.SetLocal(tr)
}

func (c *VRMController) applyFirstPersonVisibility() {
	for _, entry := range c.firstPersonNodes {
		if entry.node == nil {
			continue
		}
		var visible bool
		if c.firstPersonMode {
			switch entry.rule {
			case gltf.VRMFirstPersonBoth, gltf.VRMFirstPersonFirstPersonOnly:
				visible = entry.origVisible
			case gltf.VRMFirstPersonThirdPersonOnly:
				visible = false
			default: // auto
				visible = entry.origVisible && !entry.isHeadMesh
			}
		} else {
			switch entry.rule {
			case gltf.VRMFirstPersonFirstPersonOnly:
				visible = false
			default: // both, thirdPersonOnly, auto
				visible = entry.origVisible
			}
		}
		entry.node.Visible = visible
	}
}

func vrmShadowRatio(shade math3d.Vec3, base math3d.Vec4) math3d.Vec3 {
	ratio := func(s, b float32) float32 {
		if !(b > 0) || !(s > 0) {
			return 0
		}
		return toonUnit(s / b)
	}
	return math3d.Vec3{
		X: ratio(shade.X, base.X),
		Y: ratio(shade.Y, base.Y),
		Z: ratio(shade.Z, base.Z),
	}
}
