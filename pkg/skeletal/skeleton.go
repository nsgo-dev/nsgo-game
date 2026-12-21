package skeletal

import (
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/sprite"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

type frameUVKey struct {
	x, y, w, h, offsetX, offsetY, width, height float32
	rotated                                     bool
}

type slotUVCache struct {
	mesh  *MeshAttachment
	frame frameUVKey
	uvs   []core.Point
}

// BoneTransform is a bone's position, rotation and scale in a drawing's coordinates.
type BoneTransform struct {
	X, Y           float32
	Rotation       float32
	ScaleX, ScaleY float32
}

// Skeleton is a live instance of a SkeletonData rig: its root placement, active
// skin, per-slot attachment overrides, animation playback and computed bone
// transforms.
//
// NewSkeleton returns a skeleton at full size and opacity in bind pose, with
// the "default" skin active when the rig defines one.
type Skeleton struct {
	// X and Y place the skeleton's root origin in the drawing.
	X, Y float32
	// Rotation turns the skeleton about its root origin, in radians, clockwise on the screen.
	Rotation float32
	// ScaleX and ScaleY scale the skeleton about its root origin; a negative value mirrors it.
	ScaleX, ScaleY float32
	// FlipX and FlipY mirror the skeleton across its root axes before Rotation.
	FlipX, FlipY bool
	// Alpha multiplies every slot's opacity, from 0 (draws nothing) to 1.
	Alpha float32
	// Tint multiplies every slot's sRGB and alpha channels before compositing, as sprite.Sprite.Tint does.
	// The zero value and opaque white leave slots untinted; any other tint with alpha 0 draws nothing.
	Tint core.Color
	// Z is passed to each sprite drawn by Draw.
	Z int
	// OnEvent, when set, is called by Update with the animation's name and the event's name for every AnimationEvent the step plays past.
	OnEvent func(animation, name string)
	// OnEventData, when set, is called by Update with the animation's name and the whole event, payloads included, for every AnimationEvent the step plays past, right after OnEvent when both are set.
	OnEventData func(animation string, event AnimationEvent)

	data  *SkeletonData
	atlas *sprite.Atlas
	skin  string

	defSkinCompiled    []compiledSlotAttach
	activeSkinCompiled []compiledSlotAttach

	localBones       []BoneTransform
	posedBones       []BoneTransform
	worldBones       []BoneTransform
	worldAffines     []affine2D
	worldSin         []float32
	worldCos         []float32
	skinMatrices     []affine2D
	modifiers        *ModifierStack
	lastModRev       uint64
	lastRoot         BoneTransform
	worldValid       bool
	slotAlpha        []float32
	slotColor        []rgbaColor
	slotAnimFrame    []string
	slotAnimHasFrame []bool
	slotOverride     []string
	slotHasOverride  []bool
	slotDeform       [][]float32
	slotHasDeform    []bool
	slotUVs          []slotUVCache
	drawOrder        []int
	slotClipper      []int

	// Reusable scratch buffers for animation sampling and crossfading.
	fromBones     []BoneTransform
	toBones       []BoneTransform
	fromBoneCh    []uint8
	toBoneCh      []uint8
	fromAlpha     []float32
	toAlpha       []float32
	fromColor     []rgbaColor
	toColor       []rgbaColor
	fromFrame     []string
	fromHasFrame  []bool
	toFrame       []string
	toHasFrame    []bool
	fromDeform    [][]float32
	toDeform      [][]float32
	fromSlotCh    []uint8
	toSlotCh      []uint8
	fromDrawOrder []int
	toDrawOrder   []int

	tracks         [MaxTracks]animTrack
	maxActiveTrack int
	hasActiveTrack bool

	sprites      []sprite.Sprite
	batch        sprite.Batch
	meshScratch  []float32
	clipScratch  []float32
	meshVertices []core.CanvasVertex
}

// NewSkeleton returns a skeleton for data drawing frames from atlas, at full
// scale and opacity in its bind pose. If data defines a "default" skin, it is
// active initially.
//
// NewSkeleton panics when data does not compile, such as a hand-built
// SkeletonData with a duplicate bone name, an unknown parent or a cycle: an
// invalid rig would otherwise render every bone at the drawing's origin and
// report nothing.
func NewSkeleton(data *SkeletonData, atlas *sprite.Atlas) *Skeleton {
	s := &Skeleton{
		ScaleX: 1,
		ScaleY: 1,
		Alpha:  1,
		data:   data,
		atlas:  atlas,
	}
	if data == nil {
		return s
	}
	if err := data.Compile(); err != nil {
		panic(fmt.Sprintf("skeletal: NewSkeleton: %v", err))
	}

	nb := len(data.Bones)
	ns := len(data.Slots)
	s.localBones = make([]BoneTransform, nb)
	s.posedBones = make([]BoneTransform, nb)
	s.worldBones = make([]BoneTransform, nb)
	s.worldAffines = make([]affine2D, nb)
	s.worldSin = make([]float32, nb)
	s.worldCos = make([]float32, nb)
	if data.maxMeshVertFloats > 0 || data.hasWeightedClip {
		s.skinMatrices = make([]affine2D, nb)
	}
	if data.maxMeshVertFloats > 0 {
		s.slotUVs = make([]slotUVCache, ns)
	}
	s.slotAlpha = make([]float32, ns)
	s.slotColor = make([]rgbaColor, ns)
	s.slotAnimFrame = make([]string, ns)
	s.slotAnimHasFrame = make([]bool, ns)
	s.slotOverride = make([]string, ns)
	s.slotHasOverride = make([]bool, ns)
	s.slotDeform = make([][]float32, ns)
	s.slotHasDeform = make([]bool, ns)
	s.drawOrder = make([]int, ns)
	if data.hasClipping {
		s.slotClipper = make([]int, ns)
	}

	s.fromBones = make([]BoneTransform, nb)
	s.toBones = make([]BoneTransform, nb)
	s.fromBoneCh = make([]uint8, nb)
	s.toBoneCh = make([]uint8, nb)
	s.fromAlpha = make([]float32, ns)
	s.toAlpha = make([]float32, ns)
	s.fromColor = make([]rgbaColor, ns)
	s.toColor = make([]rgbaColor, ns)
	s.fromFrame = make([]string, ns)
	s.fromHasFrame = make([]bool, ns)
	s.toFrame = make([]string, ns)
	s.toHasFrame = make([]bool, ns)
	s.fromDeform = make([][]float32, ns)
	s.toDeform = make([][]float32, ns)
	s.fromSlotCh = make([]uint8, ns)
	s.toSlotCh = make([]uint8, ns)
	s.fromDrawOrder = make([]int, ns)
	s.toDrawOrder = make([]int, ns)
	s.maxActiveTrack = -1

	for i, n := range data.slotMaxMeshFloats {
		if n > 0 {
			s.slotDeform[i] = make([]float32, n)
			s.fromDeform[i] = make([]float32, n)
			s.toDeform[i] = make([]float32, n)
			s.slotUVs[i].uvs = make([]core.Point, 0, n/2)
		}
	}

	s.sprites = make([]sprite.Sprite, ns)
	s.batch = sprite.Batch{
		Atlas:   atlas,
		Sprites: make([]*sprite.Sprite, 0, ns),
	}
	if data.maxMeshVertFloats > 0 {
		s.meshScratch = make([]float32, data.maxMeshVertFloats)
	}
	if data.maxClipVertFloats > 0 {
		s.clipScratch = make([]float32, data.maxClipVertFloats)
	}
	if data.totalMeshTriVerts > 0 {
		s.meshVertices = make([]core.CanvasVertex, 0, data.totalMeshTriVerts)
	}

	s.defSkinCompiled = data.compiledSkins["default"]
	if _, ok := data.Skins["default"]; ok {
		s.skin = "default"
	}
	if len(data.Constraints) > 0 {
		ms := NewModifierStack(data)
		for _, c := range data.Constraints {
			if m := c.cloneModifier(); m != nil {
				ms.Add(m)
			}
		}
		s.modifiers = ms
	}
	s.ResetToBindPose()
	return s
}

// Data returns the immutable SkeletonData this skeleton was created from.
func (s *Skeleton) Data() *SkeletonData { return s.data }

// Skin returns the name of the active skin, or empty if none is active.
func (s *Skeleton) Skin() string { return s.skin }

// SetSkin switches the active skin to name. Slots missing from name fall back
// to the "default" skin. It returns an error if data does not define name.
func (s *Skeleton) SetSkin(name string) error {
	if s.data == nil {
		return fmt.Errorf("skeletal: unknown skin %q", name)
	}
	if _, ok := s.data.Skins[name]; !ok {
		return fmt.Errorf("skeletal: unknown skin %q", name)
	}
	s.skin = name
	if name != "" && name != "default" {
		s.activeSkinCompiled = s.data.compiledSkins[name]
	} else {
		s.activeSkinCompiled = nil
	}
	return nil
}

// SetAttachment overrides the atlas frame drawn by slot. An empty frame hides
// the slot. Unknown slot names are ignored.
func (s *Skeleton) SetAttachment(slot, frame string) {
	if s.data == nil {
		return
	}
	idx, ok := s.data.slotIndex[slot]
	if !ok {
		return
	}
	s.slotOverride[idx] = frame
	s.slotHasOverride[idx] = true
}

// ClearAttachment removes any manual override set on slot by SetAttachment,
// returning it to the active animation or skin attachment.
func (s *Skeleton) ClearAttachment(slot string) {
	if s.data == nil {
		return
	}
	idx, ok := s.data.slotIndex[slot]
	if !ok {
		return
	}
	s.slotOverride[idx] = ""
	s.slotHasOverride[idx] = false
}

// ResetToBindPose restores every bone and slot to its bind pose, clears all
// active animation tracks and crossfades, restores bind draw order, resets
// temporal modifier state (such as SpringBone velocity), and updates world
// transforms.
func (s *Skeleton) ResetToBindPose() {
	if s.data == nil {
		return
	}
	for i := range s.tracks {
		tr := &s.tracks[i]
		tr.active = false
		tr.gen++
		tr.current = trackState{}
		tr.outgoing = trackState{}
		tr.outgoingSnapshot = false
		tr.blending = false
		tr.blendElapsed = 0
		tr.blendDuration = 0
		tr.weight = 0
		tr.outgoingWeight = 0
		tr.hasBoneMask = false
		tr.hasSlotMask = false
		tr.outgoingHasBoneMask = false
		tr.outgoingHasSlotMask = false
	}
	s.hasActiveTrack = false
	s.maxActiveTrack = -1
	s.resetPoseToBind(s.localBones, s.slotAlpha, s.slotColor, s.slotAnimFrame, s.slotAnimHasFrame, s.slotDeform, s.slotHasDeform, s.drawOrder)
	if s.modifiers != nil {
		s.modifiers.Reset()
	}
	s.UpdateWorldTransforms()
}

// Modifiers returns the skeleton's post-animation ModifierStack, creating an
// empty stack bound to its SkeletonData if none exists yet.
func (s *Skeleton) Modifiers() *ModifierStack {
	if s == nil {
		return nil
	}
	if s.modifiers == nil {
		s.modifiers = NewModifierStack(s.data)
	}
	return s.modifiers
}

// SetModifiers replaces the skeleton's post-animation ModifierStack with stack
// (or nil to disable modifiers), binding stack to the skeleton's data.
func (s *Skeleton) SetModifiers(stack *ModifierStack) {
	if s == nil {
		return
	}
	if stack != nil && s.data != nil {
		stack.bind(s.data)
	}
	s.modifiers = stack
	s.worldValid = false
}

// SetConstraintTarget sets a runtime world-space target (x, y) for the named
// constraint, overriding any TargetBone configured on it. For a PathConstraint,
// x overrides the starting arc-length Position along the curve and y is ignored.
// Returns an error if name is unknown or (x, y) is non-finite.
func (s *Skeleton) SetConstraintTarget(name string, x, y float32) error {
	if s == nil || s.modifiers == nil {
		return fmt.Errorf("skeletal: unknown constraint %q", name)
	}
	if err := s.modifiers.SetTarget(name, x, y); err != nil {
		return err
	}
	s.worldValid = false
	return nil
}

// ClearConstraintTarget removes any runtime target override set for the named constraint.
func (s *Skeleton) ClearConstraintTarget(name string) {
	if s == nil || s.modifiers == nil {
		return
	}
	s.modifiers.ClearTarget(name)
	s.worldValid = false
}

// SetConstraintMix sets the runtime blend weight in [0, 1] for the named
// constraint. Returns an error if name is unknown or weight is outside [0, 1].
func (s *Skeleton) SetConstraintMix(name string, weight float32) error {
	if s == nil || s.modifiers == nil {
		return fmt.Errorf("skeletal: unknown constraint %q", name)
	}
	if err := s.modifiers.SetMix(name, weight); err != nil {
		return err
	}
	s.worldValid = false
	return nil
}

// SetConstraintCurve sets a runtime tween.Curve override for the named
// PathConstraint, or clears the override when curve is nil.
func (s *Skeleton) SetConstraintCurve(name string, curve tween.Curve) error {
	if s == nil || s.modifiers == nil {
		return fmt.Errorf("skeletal: unknown constraint %q", name)
	}
	if err := s.modifiers.SetCurve(name, curve); err != nil {
		return err
	}
	s.worldValid = false
	return nil
}

// LocalBone returns the current pre-constraint local transform of the named bone.
func (s *Skeleton) LocalBone(name string) (BoneTransform, bool) {
	if s == nil || s.data == nil {
		return BoneTransform{}, false
	}
	idx, ok := s.data.boneIndex[name]
	if !ok {
		return BoneTransform{}, false
	}
	return s.localBones[idx], true
}

// SetLocalBone sets the named bone's pre-constraint local transform and marks
// world transforms dirty. Returns an error if name is unknown or tr contains
// non-finite numbers.
func (s *Skeleton) SetLocalBone(name string, tr BoneTransform) error {
	if s == nil || s.data == nil {
		return fmt.Errorf("skeletal: unknown bone %q", name)
	}
	idx, ok := s.data.boneIndex[name]
	if !ok {
		return fmt.Errorf("skeletal: unknown bone %q", name)
	}
	if !finiteTransform(tr) {
		return fmt.Errorf("skeletal: bone %q transform has non-finite value", name)
	}
	s.localBones[idx] = tr
	s.worldValid = false
	return nil
}

func (s *Skeleton) resetPoseToBind(bones []BoneTransform, alpha []float32, colors []rgbaColor, frames []string, hasFrame []bool, deform [][]float32, hasDeform []bool, drawOrder []int) {
	for i, b := range s.data.Bones {
		bones[i] = BoneTransform{
			X:        b.X,
			Y:        b.Y,
			Rotation: b.Rotation,
			ScaleX:   b.ScaleX,
			ScaleY:   b.ScaleY,
		}
	}
	for i, sl := range s.data.Slots {
		alpha[i] = sl.Alpha
		colors[i] = s.data.slotBindColor[i]
		frames[i] = ""
		hasFrame[i] = false
		if len(deform[i]) > 0 {
			clear(deform[i])
		}
		hasDeform[i] = false
		drawOrder[i] = i
	}
}

// UpdateWorldTransforms computes every bone's world transform down the
// parent-child tree from the skeleton's root transform and current local pose,
// evaluates any active ModifierStack without advancing time-dependent physics,
// and refreshes skinning matrices.
func (s *Skeleton) UpdateWorldTransforms() {
	s.updateWorldTransforms(0)
}

func (s *Skeleton) updateWorldTransforms(dt time.Duration) {
	if s.data == nil {
		return
	}
	root := s.rootTransform()
	var rootSin, rootCos float32
	if root.Rotation == 0 {
		rootSin, rootCos = 0, 1
	} else {
		sn, cs := math.Sincos(float64(root.Rotation))
		rootSin, rootCos = float32(sn), float32(cs)
	}
	rootAff := affine2D{
		a:  rootCos * root.ScaleX,
		b:  rootSin * root.ScaleX,
		c:  -rootSin * root.ScaleY,
		d:  rootCos * root.ScaleY,
		tx: root.X,
		ty: root.Y,
	}
	hasModifiers := s.modifiers != nil && len(s.modifiers.modifiers) > 0
	hasSkin := len(s.skinMatrices) > 0
	srcBones := s.localBones
	if hasModifiers {
		copy(s.posedBones, s.localBones)
		srcBones = s.posedBones
	}
	for _, bi := range s.data.boneOrder {
		lb := srcBones[bi]
		var parent BoneTransform
		var pAff affine2D
		var pSin, pCos float32
		if pi := s.data.boneParent[bi]; pi >= 0 {
			parent = s.worldBones[pi]
			pAff = s.worldAffines[pi]
			pSin = s.worldSin[pi]
			pCos = s.worldCos[pi]
		} else {
			parent = root
			pAff = rootAff
			pSin = rootSin
			pCos = rootCos
		}
		wx := pAff.tx + pAff.a*lb.X + pAff.c*lb.Y
		wy := pAff.ty + pAff.b*lb.X + pAff.d*lb.Y
		rot := parent.Rotation + lb.Rotation
		if parent.ScaleX*parent.ScaleY < 0 {
			rot = parent.Rotation - lb.Rotation
		}
		wsx := parent.ScaleX * lb.ScaleX
		wsy := parent.ScaleY * lb.ScaleY
		s.worldBones[bi] = BoneTransform{
			X:        wx,
			Y:        wy,
			Rotation: rot,
			ScaleX:   wsx,
			ScaleY:   wsy,
		}
		var sin, cos float32
		if rot == parent.Rotation {
			sin, cos = pSin, pCos
		} else if rot == 0 {
			sin, cos = 0, 1
		} else {
			sn, cs := math.Sincos(float64(rot))
			sin, cos = float32(sn), float32(cs)
		}
		s.worldSin[bi] = sin
		s.worldCos[bi] = cos
		wAff := affine2D{
			a:  cos * wsx,
			b:  sin * wsx,
			c:  -sin * wsy,
			d:  cos * wsy,
			tx: wx,
			ty: wy,
		}
		s.worldAffines[bi] = wAff
		if hasSkin && !hasModifiers {
			s.skinMatrices[bi] = mulAffine(wAff, s.data.bindBoneInv[bi])
		}
	}
	if hasModifiers {
		s.modifiers.apply(s, root, rootAff, rootSin, rootCos, dt)
		if hasSkin {
			for _, bi := range s.data.boneOrder {
				s.skinMatrices[bi] = mulAffine(s.worldAffines[bi], s.data.bindBoneInv[bi])
			}
		}
	}
	s.lastRoot = root
	if s.modifiers != nil {
		s.lastModRev = s.modifiers.rev
	} else {
		s.lastModRev = 0
	}
	s.worldValid = true
}

func (s *Skeleton) ensureWorldTransforms() {
	modDirty := s.modifiers != nil && s.modifiers.rev != s.lastModRev
	if !s.worldValid || s.rootTransform() != s.lastRoot || modDirty {
		s.UpdateWorldTransforms()
	}
}

// WorldBone returns the last computed world transform of the named bone.
// Call UpdateWorldTransforms (or Update) after changing root fields before
// reading it for attachments, hitboxes or particles.
func (s *Skeleton) WorldBone(name string) (BoneTransform, bool) {
	if s.data == nil {
		return BoneTransform{}, false
	}
	idx, ok := s.data.boneIndex[name]
	if !ok {
		return BoneTransform{}, false
	}
	return s.worldBones[idx], true
}

func (s *Skeleton) resolveSlot(i int) (Attachment, *compiledMesh, *compiledClipping) {
	if len(s.activeSkinCompiled) > i && s.activeSkinCompiled[i].present {
		e := s.activeSkinCompiled[i]
		return e.att, e.mesh, e.clipping
	}
	if len(s.defSkinCompiled) > i && s.defSkinCompiled[i].present {
		e := s.defSkinCompiled[i]
		return e.att, e.mesh, e.clipping
	}
	return Attachment{Frame: s.data.Slots[i].Attachment, ScaleX: 1, ScaleY: 1}, nil, nil
}

func (s *Skeleton) evalClipping(i int, att Attachment, cc *compiledClipping) []float32 {
	need := len(cc.clip.Vertices)
	if cap(s.clipScratch) < need {
		s.clipScratch = make([]float32, need)
	}
	if cc.weighted {
		return deformCompiledClipping(s.clipScratch, cc, s.skinMatrices)
	}
	bi := s.data.slotBone[i]
	wt := composeTransformWithAffine(s.worldBones[bi], s.worldAffines[bi], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
	return transformRigidPolygon(s.clipScratch, cc.clip.Vertices, affineFromBone(wt))
}

func (s *Skeleton) resolveSlotFrame(i int, att Attachment) string {
	frameName := att.Frame
	if frameName == "" && att.Mesh != nil {
		frameName = att.Mesh.Frame
	}
	if s.slotAnimHasFrame[i] {
		frameName = s.slotAnimFrame[i]
	}
	if s.slotHasOverride[i] {
		frameName = s.slotOverride[i]
	}
	return frameName
}

func (s *Skeleton) slotExplicitlyHidden(i int) bool {
	if s.slotHasOverride[i] {
		return s.slotOverride[i] == ""
	}
	if s.slotAnimHasFrame[i] {
		return s.slotAnimFrame[i] == ""
	}
	return false
}

func (s *Skeleton) deformSlot(i int, cm *compiledMesh, dst []float32) []float32 {
	var offsets []float32
	if s.slotHasDeform[i] {
		offsets = s.slotDeform[i]
	}
	return deformCompiledMesh(dst, cm, s.skinMatrices, offsets)
}

func (s *Skeleton) remappedMeshUVs(slotIdx int, mesh *MeshAttachment, frame sprite.Frame) []core.Point {
	cache := &s.slotUVs[slotIdx]
	nVerts := len(mesh.UVs) / 2
	key := frameUVKey{
		x:       frame.X,
		y:       frame.Y,
		w:       frame.W,
		h:       frame.H,
		offsetX: frame.OffsetX,
		offsetY: frame.OffsetY,
		width:   frame.Width,
		height:  frame.Height,
		rotated: frame.Rotated,
	}
	if cache.mesh == mesh && cache.frame == key && len(cache.uvs) == nVerts {
		return cache.uvs
	}
	if cap(cache.uvs) < nVerts {
		cache.uvs = make([]core.Point, nVerts)
	} else {
		cache.uvs = cache.uvs[:nVerts]
	}
	fullW := frame.Width
	if fullW <= 0 {
		fullW = frame.W
	}
	fullH := frame.Height
	if fullH <= 0 {
		fullH = frame.H
	}
	uvs := mesh.UVs
	out := cache.uvs
	for v := range nVerts {
		lx := min(max(uvs[2*v]*fullW-frame.OffsetX, 0), frame.W)
		ly := min(max(uvs[2*v+1]*fullH-frame.OffsetY, 0), frame.H)
		if frame.Rotated {
			// A rotated frame stores its picture turned a quarter turn clockwise: the picture's lx, ly is at H-ly, lx of its part of the image.
			out[v] = core.Point{X: core.Points(frame.X + frame.H - ly), Y: core.Points(frame.Y + lx)}
			continue
		}
		out[v] = core.Point{X: core.Points(frame.X + lx), Y: core.Points(frame.Y + ly)}
	}
	cache.mesh = mesh
	cache.frame = key
	return out
}

func meshVertexColor(tint core.Color, alpha float32) (core.Color, bool) {
	if tint == 0 {
		if alpha >= 1 {
			return 0, true
		}
		c := core.RGBA(0xffffff, alpha)
		return c, c&0xff != 0
	}
	if alpha >= 1 {
		return tint, true
	}
	c := tint.Faded(alpha)
	if c&0xff == 0 {
		return 0, false
	}
	return c, true
}

// Draw updates world transforms and draws every visible slot into d in the
// active slot draw order, applying slot colors, blend modes, and clipping
// attachments while batching consecutive rigid slots through sprite.Batch and
// consecutive same-blend weighted mesh attachments through Drawing.DrawVertices.
func (s *Skeleton) Draw(d *core.Drawing) {
	if s.data == nil || s.atlas == nil || s.Alpha <= 0 || s.ScaleX == 0 || s.ScaleY == 0 {
		return
	}
	skelR, skelG, skelB, skelTintA, visible := decomposeTint(s.Tint)
	if !visible {
		return
	}
	s.ensureWorldTransforms()
	s.batch.Atlas = s.atlas
	s.batch.Sprites = s.batch.Sprites[:0]
	s.meshVertices = s.meshVertices[:0]
	meshBlend := core.CompositeSourceOver

	flushSprites := func() {
		if len(s.batch.Sprites) > 0 {
			s.batch.Draw(d)
			s.batch.Sprites = s.batch.Sprites[:0]
		}
	}
	flushMeshes := func() {
		if len(s.meshVertices) > 0 {
			if meshBlend != core.CompositeSourceOver {
				d.Save().SetComposite(meshBlend).DrawVertices(s.atlas.Image, s.meshVertices).Restore()
			} else {
				d.DrawVertices(s.atlas.Image, s.meshVertices)
			}
			s.meshVertices = s.meshVertices[:0]
			meshBlend = core.CompositeSourceOver
		}
	}

	clipActive := false
	clipEndSlot := -1
	popClip := func() {
		if clipActive {
			flushSprites()
			flushMeshes()
			d.Restore()
			clipActive = false
			clipEndSlot = -1
		}
	}

	for _, i := range s.drawOrder {
		att, cm, cc := s.resolveSlot(i)
		if cc != nil {
			if !s.slotExplicitlyHidden(i) && len(cc.clip.Vertices) >= 6 {
				// Starting a new clipping attachment ends any prior active clip (Spine2D semantics).
				popClip()
				if cc.endSlotIdx != i {
					verts := s.evalClipping(i, att, cc)
					if len(verts) >= 6 {
						flushSprites()
						flushMeshes()
						d.Save()
						d.BeginPath()
						d.MoveTo(verts[0], verts[1])
						for p := 2; p+1 < len(verts); p += 2 {
							d.LineTo(verts[p], verts[p+1])
						}
						d.ClosePath()
						d.Clip().BeginPath()
						clipActive = true
						clipEndSlot = cc.endSlotIdx
					}
				}
				continue
			}
			if clipActive && i == clipEndSlot {
				popClip()
			}
			continue
		}

		frameName := s.resolveSlotFrame(i, att)
		if frameName != "" {
			if frame, ok := s.atlas.Frames[frameName]; ok {
				sc := s.slotColor[i]
				alpha := min(max(s.Alpha*skelTintA*s.slotAlpha[i]*sc.a, 0), 1)
				if alpha > 0 {
					slotTint := combineRGBTint(skelR*sc.r, skelG*sc.g, skelB*sc.b)
					slotBlend := s.data.Slots[i].Blend
					if cm != nil {
						mesh := cm.mesh
						tris := mesh.Triangles
						if len(tris) >= 3 {
							if vColor, vis := meshVertexColor(slotTint, alpha); vis {
								flushSprites()
								if len(s.meshVertices) > 0 && meshBlend != slotBlend {
									flushMeshes()
								}
								meshBlend = slotBlend
								if cap(s.meshScratch) < len(mesh.Vertices) {
									s.meshScratch = make([]float32, len(mesh.Vertices))
								}
								deformed := s.deformSlot(i, cm, s.meshScratch)
								uvs := s.remappedMeshUVs(i, mesh, frame)
								base := len(s.meshVertices)
								s.meshVertices = slices.Grow(s.meshVertices, len(tris))
								s.meshVertices = s.meshVertices[:base+len(tris)]
								dst := s.meshVertices[base:]
								for ti, idx := range tris {
									p := int(idx)
									dst[ti] = core.CanvasVertex{
										Position: core.Point{X: core.Points(deformed[2*p]), Y: core.Points(deformed[2*p+1])},
										TexCoord: uvs[p],
										Color:    vColor,
									}
								}
							}
						}
					} else {
						flushMeshes()
						bi := s.data.slotBone[i]
						wt := composeTransformWithAffine(s.worldBones[bi], s.worldAffines[bi], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
						sp := &s.sprites[i]
						*sp = sprite.Sprite{
							Frame:    frame,
							X:        wt.X,
							Y:        wt.Y,
							OriginX:  att.OriginX,
							OriginY:  att.OriginY,
							Rotation: wt.Rotation,
							ScaleX:   wt.ScaleX,
							ScaleY:   wt.ScaleY,
							Alpha:    alpha,
							Tint:     slotTint,
							Blend:    slotBlend,
							Z:        s.Z,
						}
						s.batch.Sprites = append(s.batch.Sprites, sp)
					}
				}
			}
		}

		if clipActive && i == clipEndSlot {
			popClip()
		}
	}
	flushSprites()
	flushMeshes()
	popClip()
}

func (s *Skeleton) tintTransparent() bool {
	return s.Tint != 0 && s.Tint&0xff == 0
}

// Bounds returns the axis-aligned bounding rectangle covering all visible slots
// in the drawing's coordinates, using deformed world-space vertices for mesh
// attachments and sprite bounds for rigid attachments. Returns the zero Rect
// when the skeleton has no visible geometry.
func (s *Skeleton) Bounds() math2d.Rect {
	if s == nil || s.data == nil || s.Alpha <= 0 || s.tintTransparent() || s.ScaleX == 0 || s.ScaleY == 0 {
		return math2d.Rect{}
	}
	s.ensureWorldTransforms()
	var minX, minY, maxX, maxY float32
	hasAny := false
	expand := func(x, y float32) {
		if !hasAny {
			minX, maxX = x, x
			minY, maxY = y, y
			hasAny = true
			return
		}
		if x < minX {
			minX = x
		} else if x > maxX {
			maxX = x
		}
		if y < minY {
			minY = y
		} else if y > maxY {
			maxY = y
		}
	}

	for i := range s.data.Slots {
		if s.slotAlpha[i] <= 0 || s.slotColor[i].a <= 0 || s.slotExplicitlyHidden(i) {
			continue
		}
		att, cm, cc := s.resolveSlot(i)
		if cc != nil {
			continue
		}
		frameName := s.resolveSlotFrame(i, att)
		if cm != nil {
			if s.atlas != nil {
				if frameName == "" {
					continue
				}
				if _, ok := s.atlas.Frames[frameName]; !ok {
					continue
				}
			}
			mesh := cm.mesh
			if len(mesh.Vertices) < 2 {
				continue
			}
			if cap(s.meshScratch) < len(mesh.Vertices) {
				s.meshScratch = make([]float32, len(mesh.Vertices))
			}
			deformed := s.deformSlot(i, cm, s.meshScratch)
			for p := 0; p < len(deformed); p += 2 {
				expand(deformed[p], deformed[p+1])
			}
			continue
		}
		if s.atlas == nil || frameName == "" {
			continue
		}
		frame, ok := s.atlas.Frames[frameName]
		if !ok {
			continue
		}
		wt := composeTransform(s.worldBones[s.data.slotBone[i]], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
		b := (sprite.Sprite{
			Frame:    frame,
			X:        wt.X,
			Y:        wt.Y,
			OriginX:  att.OriginX,
			OriginY:  att.OriginY,
			Rotation: wt.Rotation,
			ScaleX:   wt.ScaleX,
			ScaleY:   wt.ScaleY,
		}).Bounds()
		if b.W <= 0 && b.H <= 0 {
			continue
		}
		expand(b.X, b.Y)
		expand(b.X+b.W, b.Y+b.H)
	}
	if !hasAny {
		return math2d.Rect{}
	}
	return math2d.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

// HitTest tests whether drawing point (x, y) hits any visible slot of the
// skeleton, checking slots from front to back in the active draw order and
// respecting active ClippingAttachments. Mesh attachments test against their
// deformed triangles; rigid attachments test against their transformed frame
// rectangles; clipping attachments themselves are non-hittable masks. It
// returns the hit slot's name and true, or ("", false) when nothing is hit.
func (s *Skeleton) HitTest(x, y float32) (string, bool) {
	if s == nil || s.data == nil || s.Alpha <= 0 || s.tintTransparent() || s.ScaleX == 0 || s.ScaleY == 0 || !finite(x) || !finite(y) {
		return "", false
	}
	s.ensureWorldTransforms()

	hasClip := s.data.hasClipping && len(s.slotClipper) == len(s.data.Slots)
	if hasClip {
		activeClip := -1
		activeEnd := -1
		for _, i := range s.drawOrder {
			_, _, cc := s.resolveSlot(i)
			if cc != nil && !s.slotExplicitlyHidden(i) && len(cc.clip.Vertices) >= 6 {
				s.slotClipper[i] = -1
				if cc.endSlotIdx != i {
					activeClip = i
					activeEnd = cc.endSlotIdx
				} else {
					activeClip = -1
					activeEnd = -1
				}
				continue
			}
			if cc != nil {
				s.slotClipper[i] = -1
			} else {
				s.slotClipper[i] = activeClip
			}
			if activeClip >= 0 && i == activeEnd {
				activeClip = -1
				activeEnd = -1
			}
		}
	}

	cachedClipSlot := -1
	cachedClipInside := true
	for di := len(s.drawOrder) - 1; di >= 0; di-- {
		i := s.drawOrder[di]
		if s.slotAlpha[i] <= 0 || s.slotColor[i].a <= 0 || s.slotExplicitlyHidden(i) {
			continue
		}
		att, cm, cc := s.resolveSlot(i)
		if cc != nil {
			continue
		}
		if hasClip {
			if cs := s.slotClipper[i]; cs >= 0 {
				if cs != cachedClipSlot {
					cAtt, _, cClip := s.resolveSlot(cs)
					verts := s.evalClipping(cs, cAtt, cClip)
					cachedClipInside = pointInPolygon(x, y, verts)
					cachedClipSlot = cs
				}
				if !cachedClipInside {
					continue
				}
			}
		}
		frameName := s.resolveSlotFrame(i, att)
		if cm != nil {
			if s.atlas != nil {
				if frameName == "" {
					continue
				}
				if _, ok := s.atlas.Frames[frameName]; !ok {
					continue
				}
			}
			mesh := cm.mesh
			if len(mesh.Triangles) < 3 {
				continue
			}
			if cap(s.meshScratch) < len(mesh.Vertices) {
				s.meshScratch = make([]float32, len(mesh.Vertices))
			}
			deformed := s.deformSlot(i, cm, s.meshScratch)
			for t := 0; t+2 < len(mesh.Triangles); t += 3 {
				i0 := int(mesh.Triangles[t]) * 2
				i1 := int(mesh.Triangles[t+1]) * 2
				i2 := int(mesh.Triangles[t+2]) * 2
				if pointInTriangle(x, y,
					deformed[i0], deformed[i0+1],
					deformed[i1], deformed[i1+1],
					deformed[i2], deformed[i2+1],
				) {
					return s.data.Slots[i].Name, true
				}
			}
			continue
		}
		if s.atlas == nil || frameName == "" {
			continue
		}
		frame, ok := s.atlas.Frames[frameName]
		if !ok {
			continue
		}
		fw, fh := frame.Width, frame.Height
		if fw <= 0 {
			fw = frame.W
		}
		if fh <= 0 {
			fh = frame.H
		}
		if fw <= 0 || fh <= 0 {
			continue
		}
		wt := composeTransform(s.worldBones[s.data.slotBone[i]], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
		sp := sprite.Sprite{
			Frame:    frame,
			X:        wt.X,
			Y:        wt.Y,
			OriginX:  att.OriginX,
			OriginY:  att.OriginY,
			Rotation: wt.Rotation,
			ScaleX:   wt.ScaleX,
			ScaleY:   wt.ScaleY,
		}
		inv, ok := sp.Transform().Invert()
		if !ok {
			continue
		}
		lp := inv.TransformPoint(math2d.Vec2{X: x, Y: y})
		if lp.X >= 0 && lp.X <= fw && lp.Y >= 0 && lp.Y <= fh {
			return s.data.Slots[i].Name, true
		}
	}
	return "", false
}

// DeformedMesh writes the current world-space x/y vertex positions of slot's
// active mesh attachment (including skinning and deform animation keys) into
// dst, growing dst only if its capacity is smaller than len(mesh.Vertices),
// and returns the positions, triangle indices, and true. It returns
// (nil, nil, false) when slot does not exist, is hidden, or has no mesh
// attachment.
func (s *Skeleton) DeformedMesh(slot string, dst []float32) ([]float32, []uint16, bool) {
	if s == nil || s.data == nil || s.Alpha <= 0 || s.tintTransparent() || s.ScaleX == 0 || s.ScaleY == 0 {
		return nil, nil, false
	}
	i, ok := s.data.slotIndex[slot]
	if !ok || s.slotAlpha[i] <= 0 || s.slotColor[i].a <= 0 || s.slotExplicitlyHidden(i) {
		return nil, nil, false
	}
	_, cm, _ := s.resolveSlot(i)
	if cm == nil {
		return nil, nil, false
	}
	s.ensureWorldTransforms()
	need := len(cm.mesh.Vertices)
	if cap(dst) < need {
		dst = make([]float32, need)
	}
	return s.deformSlot(i, cm, dst[:need]), cm.mesh.Triangles, true
}

func (s *Skeleton) rootTransform() BoneTransform {
	sx, sy := s.ScaleX, s.ScaleY
	if s.FlipX {
		sx = -sx
	}
	if s.FlipY {
		sy = -sy
	}
	return BoneTransform{
		X:        s.X,
		Y:        s.Y,
		Rotation: s.Rotation,
		ScaleX:   sx,
		ScaleY:   sy,
	}
}

func composeTransformWithAffine(p BoneTransform, pAff affine2D, lx, ly, lrot, lsx, lsy float32) BoneTransform {
	rot := p.Rotation + lrot
	if p.ScaleX*p.ScaleY < 0 {
		rot = p.Rotation - lrot
	}
	return BoneTransform{
		X:        pAff.tx + pAff.a*lx + pAff.c*ly,
		Y:        pAff.ty + pAff.b*lx + pAff.d*ly,
		Rotation: rot,
		ScaleX:   p.ScaleX * lsx,
		ScaleY:   p.ScaleY * lsy,
	}
}

func composeTransform(p BoneTransform, lx, ly, lrot, lsx, lsy float32) BoneTransform {
	sx := lx * p.ScaleX
	sy := ly * p.ScaleY
	var wx, wy float32
	if p.Rotation == 0 {
		wx = p.X + sx
		wy = p.Y + sy
	} else {
		sn, cs := math.Sincos(float64(p.Rotation))
		sin, cos := float32(sn), float32(cs)
		wx = p.X + cos*sx - sin*sy
		wy = p.Y + sin*sx + cos*sy
	}
	rot := p.Rotation + lrot
	if p.ScaleX*p.ScaleY < 0 {
		rot = p.Rotation - lrot
	}
	return BoneTransform{
		X:        wx,
		Y:        wy,
		Rotation: rot,
		ScaleX:   p.ScaleX * lsx,
		ScaleY:   p.ScaleY * lsy,
	}
}
