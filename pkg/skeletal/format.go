package skeletal

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"slices"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nsgo-dev/nsgo-game/internal/yamlzero"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo/core"
)

// FormatVersion is the schema version that Load reads and Encode writes.
const FormatVersion = 1

// MaxSeconds is the longest keyframe time or animation duration, in seconds, that a rig may hold. Within it, a time written in seconds by Encode loads back to the same nanosecond.
const MaxSeconds = 1_000_000

// SkeletonData is the immutable description of a 2D skeletal rig: its bones,
// draw-ordered slots, skins and animations. Share one SkeletonData across as
// many Skeleton instances as need it.
type SkeletonData struct {
	// Version is the schema version of the rig, FormatVersion.
	Version int
	// Name is the rig's name, if the file gave one.
	Name string
	// Bones are the rig's bones in bind pose.
	Bones []BoneData
	// Slots are the rig's slots in draw order, back to front.
	Slots []SlotData
	// Skins maps each skin's name to the attachments it places on slots.
	Skins map[string]Skin
	// Animations maps each animation's name to its timelines.
	Animations map[string]*Animation
	// Constraints are optional post-animation IK, aim, transform, path and spring constraints evaluated in declaration order.
	Constraints []ConstraintData

	boneIndex         map[string]int
	slotIndex         map[string]int
	boneParent        []int
	boneOrder         []int
	slotBone          []int
	slotBindColor     []rgbaColor
	bindBones         []BoneTransform
	bindBoneInv       []affine2D
	compiledSkins     map[string][]compiledSlotAttach
	slotMaxMeshFloats []int
	maxMeshVertFloats int
	totalMeshTriVerts int
	hasClipping       bool
	hasWeightedClip   bool
	maxClipVertFloats int
}

// BoneData describes one bone's bind pose relative to its parent.
type BoneData struct {
	// Name uniquely identifies the bone in the skeleton.
	Name string
	// Parent is the parent bone's Name, or empty for a root bone.
	Parent string
	// X and Y are the bone's bind-pose offset in its parent's space.
	X, Y float32
	// Rotation is the bone's bind-pose rotation in radians, clockwise on the screen.
	Rotation float32
	// ScaleX and ScaleY are the bone's bind-pose scales, 1 when omitted in the file.
	ScaleX, ScaleY float32
	// Length is an optional bone length for editors and debug overlays.
	Length float32
}

// SlotData describes one draw slot attached to a bone.
type SlotData struct {
	// Name uniquely identifies the slot in the skeleton.
	Name string
	// Bone is the name of the bone whose transform the slot follows.
	Bone string
	// Attachment is an optional default atlas frame name when no skin supplies one.
	Attachment string
	// Alpha is the slot's bind-pose opacity in [0, 1], 1 when omitted in the file.
	Alpha float32
	// Color is the slot's optional bind-pose tint color (0xRRGGBBAA). The zero value
	// and opaque white (0xffffffff) leave the slot untinted.
	Color core.Color
	// Blend is how the slot composites onto earlier slots (zero is core.CompositeSourceOver, "normal").
	// Supported values are CompositeSourceOver ("normal"), CompositeLighter ("additive"),
	// CompositeMultiply ("multiply"), and CompositeScreen ("screen").
	Blend core.CompositeOp
}

// Skin maps slot names to their attachments.
type Skin map[string]Attachment

// Attachment places one atlas frame on a slot, relative to the slot's bone.
type Attachment struct {
	// Frame is the atlas frame name to draw; empty hides the slot.
	Frame string
	// X and Y are the attachment's offset in its bone's local space.
	X, Y float32
	// Rotation is the attachment's local rotation in radians, clockwise on the screen.
	Rotation float32
	// ScaleX and ScaleY are the attachment's local scales, 1 when omitted in the file.
	ScaleX, ScaleY float32
	// OriginX and OriginY are the pivot point of the untrimmed atlas frame, matching sprite.Sprite.
	OriginX, OriginY float32
	// Mesh is an optional weighted triangle mesh. When present, Frame supplies
	// its atlas texture and the mesh is drawn through Drawing.DrawVertices.
	Mesh *MeshAttachment
	// Clipping is an optional polygon clipping mask that clips subsequent slots
	// in draw order through Clipping.EndSlot. Mutually exclusive with Mesh.
	Clipping *ClippingAttachment
}

// CurveType selects how a keyframe interpolates to the next keyframe.
type CurveType uint8

const (
	// CurveLinear interpolates evenly between keyframes.
	CurveLinear CurveType = iota
	// CurveStepped holds the keyframe's value until the next keyframe's time.
	CurveStepped
	// CurveBezier eases with a cubic Bezier curve defined by [cx1, cy1, cx2, cy2].
	CurveBezier
)

// AnimationEvent marks a moment in an animation at which Skeleton.OnEvent and Skeleton.OnEventData are called, such as a footstep or a hit frame.
//
// Int, Float and String are optional payloads, named as Spine names them, that carry data gameplay reads when the event fires: which foot stepped, a hit's damage multiplier, a sound's clip. Their zero values mean no payload and are left out of the file.
type AnimationEvent struct {
	// Time is when the event fires, from 0 to the animation's Duration.
	Time time.Duration
	// Name is passed to Skeleton.OnEvent and Skeleton.OnEventData; it must not be empty, and several events may share it.
	Name string
	// Int is an optional integer payload, such as a hitbox ID.
	Int int32
	// Float is an optional finite number payload, such as a damage multiplier or a volume.
	Float float32
	// String is an optional text payload, such as "left" on a footstep or a sound clip's name.
	String string
}

// Animation holds the bone, slot, draw-order and event timelines for one named motion.
type Animation struct {
	// Name is the animation's key in SkeletonData.Animations.
	Name string
	// Duration is the length of one pass of the animation.
	Duration time.Duration
	// Loop is the file's default looping preference for this animation.
	Loop bool
	// Bones maps bone names to their transform timelines.
	Bones map[string]BoneTimeline
	// Slots maps slot names to their attachment, alpha, color and deform timelines.
	Slots map[string]SlotTimeline
	// DrawOrder holds optional step-interpolated slot draw-order keyframes.
	DrawOrder []DrawOrderKeyframe
	// Events are the animation's event markers, in non-decreasing Time order.
	Events []AnimationEvent

	boneTimelines     []indexedBoneTimeline
	slotTimelines     []indexedSlotTimeline
	drawOrderCompiled [][]int
}

type indexedBoneTimeline struct {
	boneIdx int
	tl      BoneTimeline
}

type indexedSlotTimeline struct {
	slotIdx int
	tl      SlotTimeline
}

// BoneTimeline holds the optional transform tracks for one bone, applied
// relative to its bind pose: Translate and Rotate add; Scale multiplies.
type BoneTimeline struct {
	Translate []Vec2Keyframe
	Rotate    []FloatKeyframe
	Scale     []Vec2Keyframe
}

// SlotTimeline holds the optional attachment, opacity, color and mesh deform tracks for one slot.
type SlotTimeline struct {
	Attachment []AttachmentKeyframe
	Alpha      []FloatKeyframe
	Color      []ColorKeyframe
	Deform     []DeformKeyframe
}

// ColorKeyframe tints a slot at Time; Color is packed as 0xRRGGBBAA.
type ColorKeyframe struct {
	Time   time.Duration
	Color  core.Color
	Curve  CurveType
	Bezier [4]float32
}

// DrawOrderOffset shifts one slot by Offset positions relative to its bind-pose index.
type DrawOrderOffset struct {
	Slot   string
	Offset int
}

// DrawOrderKeyframe changes the slot draw order starting at Time (step-interpolated).
// Empty Offsets restores the bind-pose slot order.
type DrawOrderKeyframe struct {
	Time    time.Duration
	Offsets []DrawOrderOffset
}

// DeformKeyframe offsets a mesh attachment's vertices in attachment space at Time.
// Empty Offsets means zero deformation on every vertex; otherwise Offsets holds one x/y pair per mesh vertex.
type DeformKeyframe struct {
	Time    time.Duration
	Offsets []float32
	Curve   CurveType
	Bezier  [4]float32
}

// Vec2Keyframe is a two-component keyframe (translation offset or scale factor).
type Vec2Keyframe struct {
	Time   time.Duration
	X, Y   float32
	Curve  CurveType
	Bezier [4]float32
}

// FloatKeyframe is a scalar keyframe (rotation angle in radians or slot alpha).
type FloatKeyframe struct {
	Time   time.Duration
	Value  float32
	Curve  CurveType
	Bezier [4]float32
}

// AttachmentKeyframe swaps a slot's atlas frame at Time; an empty Frame hides the slot.
type AttachmentKeyframe struct {
	Time  time.Duration
	Frame string
}

// Load parses and validates a version-1 skeletal rig from YAML (.skel.yaml).
//
// It rejects empty input, unknown fields, duplicate keys, trailing YAML documents, unknown schema versions, non-finite numbers, duplicate bone or slot names, missing parents, cycles in the bone hierarchy, slots or skins referencing missing bones or slots, and animations with unknown targets, unsorted or out-of-range keyframes, or invalid curves. A version-1 rig written as JSON loads too when the JSON is also valid YAML: keys spelled exactly as the schema spells them (matching is case-sensitive) and no `\/` escape, which YAML does not have.
//
// Its errors are *loaderr.Error values that give the line and field of the problem and how to fix it; a caller that read data from a file names it with loaderr.WithFile.
func Load(data []byte) (*SkeletonData, error) {
	sd, err := load(data)
	if err == nil {
		yamlzero.Normalize(sd)
	}
	return sd, loaderr.Locate(err, "", data, "correct the rig to match the version 1 format; see https://nsgo.games/docs/skeletal/")
}

// Fixes shared by several checks.
const (
	fixKeyTime = "give keyframes finite times of 0 or more seconds, in increasing order"
	fixCurve   = `use curve "linear", "stepped" or "bezier" with bezier: [cx1, cy1, cx2, cy2] and cx1, cx2 in [0, 1]`
	fixFinite  = "write a finite number"
)

func load(data []byte) (*SkeletonData, error) {
	raw, err := decodeRaw(data)
	if err != nil {
		return nil, err
	}
	if raw.Version != FormatVersion {
		return nil, &loaderr.Error{Field: "version", Problem: fmt.Sprintf("unsupported version %d", raw.Version), Expected: fmt.Sprint(FormatVersion), Fix: fmt.Sprintf(`set "version": %d`, FormatVersion)}
	}

	sd := &SkeletonData{
		Version: raw.Version,
		Name:    raw.Name,
		Bones:   make([]BoneData, len(raw.Bones)),
		Slots:   make([]SlotData, len(raw.Slots)),
	}

	for i, rb := range raw.Bones {
		if rb.Name == "" {
			return nil, loaderr.Errorf(loaderr.Path("bones", i), `give the bone a "name"`, "bone %d has no name", i)
		}
		if err := checkFinite(rb.X, rb.Y, rb.Rotation, defaultFloat32(rb.ScaleX, 1), defaultFloat32(rb.ScaleY, 1), rb.Length); err != nil {
			return nil, loaderr.Errorf(loaderr.Path("bones", i), fixFinite, "skeletal: bone %q: %w", rb.Name, err)
		}
		sd.Bones[i] = BoneData{
			Name:     rb.Name,
			Parent:   rb.Parent,
			X:        rb.X,
			Y:        rb.Y,
			Rotation: rb.Rotation,
			ScaleX:   defaultFloat32(rb.ScaleX, 1),
			ScaleY:   defaultFloat32(rb.ScaleY, 1),
			Length:   rb.Length,
		}
	}

	for i, rs := range raw.Slots {
		if rs.Name == "" {
			return nil, loaderr.Errorf(loaderr.Path("slots", i), `give the slot a "name"`, "slot %d has no name", i)
		}
		alpha := defaultFloat32(rs.Alpha, 1)
		if !(alpha >= 0 && alpha <= 1) {
			return nil, loaderr.Errorf(loaderr.Path("slots", i, "alpha"), "use an alpha from 0 (transparent) to 1 (opaque)", "slot %q alpha %v out of range [0, 1]", rs.Name, alpha)
		}
		var slotColor core.Color
		if rs.Color != "" {
			c, err := parseHexColor(rs.Color)
			if err != nil {
				return nil, loaderr.Errorf(loaderr.Path("slots", i, "color"), `use hex color "#rrggbb" or "#rrggbbaa"`, "slot %q: %w", rs.Name, err)
			}
			if c == 0 {
				return nil, loaderr.Errorf(loaderr.Path("slots", i, "color"), `use alpha: 0 to hide a slot; "#00000000" is reserved for the zero core.Color`, "slot %q color %q is reserved for unset white", rs.Name, rs.Color)
			}
			if c != core.RGB(0xffffff) {
				slotColor = c
			}
		}
		blend, err := parseSlotBlend(rs.Blend)
		if err != nil {
			return nil, loaderr.Errorf(loaderr.Path("slots", i, "blend"), `use blend "normal", "additive", "multiply" or "screen"`, "slot %q: %w", rs.Name, err)
		}
		sd.Slots[i] = SlotData{
			Name:       rs.Name,
			Bone:       rs.Bone,
			Attachment: rs.Attachment,
			Alpha:      alpha,
			Color:      slotColor,
			Blend:      blend,
		}
	}

	if len(raw.Skins) > 0 {
		sd.Skins = make(map[string]Skin, len(raw.Skins))
		for skinName, rawSlots := range raw.Skins {
			skin := make(Skin, len(rawSlots))
			for slotName, ra := range rawSlots {
				if err := checkFinite(ra.X, ra.Y, ra.Rotation, defaultFloat32(ra.ScaleX, 1), defaultFloat32(ra.ScaleY, 1), ra.OriginX, ra.OriginY); err != nil {
					return nil, loaderr.Errorf(loaderr.Path("skins", skinName, slotName), fixFinite, "skeletal: skin %q slot %q: %w", skinName, slotName, err)
				}
				att := Attachment{
					Frame:    ra.Frame,
					X:        ra.X,
					Y:        ra.Y,
					Rotation: ra.Rotation,
					ScaleX:   defaultFloat32(ra.ScaleX, 1),
					ScaleY:   defaultFloat32(ra.ScaleY, 1),
					OriginX:  ra.OriginX,
					OriginY:  ra.OriginY,
				}
				if ra.Mesh != nil && ra.Clipping != nil {
					return nil, loaderr.Errorf(loaderr.Path("skins", skinName, slotName), "set at most one of mesh or clipping on an attachment", "skin %q slot %q cannot define both mesh and clipping", skinName, slotName)
				}
				if ra.Mesh != nil {
					mesh := MeshAttachment{Frame: ra.Mesh.Frame, UVs: ra.Mesh.UVs, Vertices: ra.Mesh.Vertices, Triangles: ra.Mesh.Triangles}
					mesh.Weights = make([][]MeshWeight, len(ra.Mesh.Weights))
					for i, weights := range ra.Mesh.Weights {
						mesh.Weights[i] = make([]MeshWeight, len(weights))
						for j, weight := range weights {
							mesh.Weights[i][j] = MeshWeight(weight)
						}
					}
					if err := mesh.validateGeometry(); err != nil {
						return nil, loaderr.Errorf(loaderr.Path("skins", skinName, slotName, "mesh"), "provide matching vertices, UVs, triangles and weights", "%w", err)
					}
					att.Mesh = &mesh
				}
				if ra.Clipping != nil {
					clip := ClippingAttachment{
						EndSlot:  ra.Clipping.EndSlot,
						Vertices: slices.Clone(ra.Clipping.Vertices),
					}
					if len(ra.Clipping.Weights) > 0 {
						clip.Weights = make([][]MeshWeight, len(ra.Clipping.Weights))
						for i, weights := range ra.Clipping.Weights {
							clip.Weights[i] = make([]MeshWeight, len(weights))
							for j, weight := range weights {
								clip.Weights[i][j] = MeshWeight(weight)
							}
						}
					}
					if err := clip.validateGeometry(); err != nil {
						return nil, loaderr.Errorf(loaderr.Path("skins", skinName, slotName, "clipping"), "provide finite x/y vertices and matching optional weights", "%w", err)
					}
					att.Clipping = &clip
				}
				skin[slotName] = att
			}
			sd.Skins[skinName] = skin
		}
	}

	if len(raw.Animations) > 0 {
		sd.Animations = make(map[string]*Animation, len(raw.Animations))
		// Sorted, so the same animation is reported every time when several are wrong.
		for _, animName := range slices.Sorted(maps.Keys(raw.Animations)) {
			anim, err := decodeAnimation(animName, raw.Animations[animName])
			if err != nil {
				return nil, err
			}
			sd.Animations[animName] = anim
		}
	}

	if len(raw.Constraints) > 0 {
		sd.Constraints = make([]ConstraintData, len(raw.Constraints))
		for i, rc := range raw.Constraints {
			c, err := decodeConstraint(i, rc)
			if err != nil {
				return nil, err
			}
			sd.Constraints[i] = c
		}
	}

	if err := sd.compile(); err != nil {
		return nil, err
	}
	return sd, nil
}

// Compile validates cross-references in a hand-built SkeletonData and builds
// the dense lookup indices and topological bone evaluation order its runtime
// needs. Data loaded from a document is compiled already, and calling Compile
// again is harmless.
func (sd *SkeletonData) Compile() error { return sd.compile() }

// compile validates cross-references and builds dense lookup indices and a
// topological bone evaluation order.
func (sd *SkeletonData) compile() error {
	sd.boneIndex = make(map[string]int, len(sd.Bones))
	for i, b := range sd.Bones {
		if b.Name == "" {
			return loaderr.Errorf(loaderr.Path("bones", i), `give the bone a "name"`, "bone %d has no name", i)
		}
		if _, dup := sd.boneIndex[b.Name]; dup {
			return loaderr.Errorf(loaderr.Path("bones", i, "name"), "rename one of the bones; bone names are unique in a rig", "duplicate bone %q", b.Name)
		}
		sd.boneIndex[b.Name] = i
	}

	sd.boneParent = make([]int, len(sd.Bones))
	for i, b := range sd.Bones {
		if b.Parent == "" {
			sd.boneParent[i] = -1
			continue
		}
		pi, ok := sd.boneIndex[b.Parent]
		if !ok {
			return loaderr.Errorf(loaderr.Path("bones", i, "parent"), "name a bone defined in bones, or remove parent for a root bone", "bone %q has unknown parent %q", b.Name, b.Parent)
		}
		if pi == i {
			return loaderr.Errorf(loaderr.Path("bones", i, "parent"), "name another bone as the parent, or remove parent for a root bone", "bone cycle involving %q", b.Name)
		}
		sd.boneParent[i] = pi
	}

	// 3-color DFS detects cycles and appends parents before children.
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	state := make([]uint8, len(sd.Bones))
	sd.boneOrder = make([]int, 0, len(sd.Bones))
	var visit func(i int) error
	visit = func(i int) error {
		switch state[i] {
		case visited:
			return nil
		case visiting:
			return loaderr.Errorf(loaderr.Path("bones", i, "parent"), "break the cycle so every bone's parent chain ends at a root bone without a parent", "bone cycle involving %q", sd.Bones[i].Name)
		}
		state[i] = visiting
		if p := sd.boneParent[i]; p >= 0 {
			if err := visit(p); err != nil {
				return err
			}
		}
		state[i] = visited
		sd.boneOrder = append(sd.boneOrder, i)
		return nil
	}
	for i := range sd.Bones {
		if err := visit(i); err != nil {
			return err
		}
	}

	sd.slotIndex = make(map[string]int, len(sd.Slots))
	sd.slotBone = make([]int, len(sd.Slots))
	sd.slotBindColor = make([]rgbaColor, len(sd.Slots))
	for i, s := range sd.Slots {
		if s.Name == "" {
			return loaderr.Errorf(loaderr.Path("slots", i), `give the slot a "name"`, "slot %d has no name", i)
		}
		if _, dup := sd.slotIndex[s.Name]; dup {
			return loaderr.Errorf(loaderr.Path("slots", i, "name"), "rename one of the slots; slot names are unique in a rig", "duplicate slot %q", s.Name)
		}
		bi, ok := sd.boneIndex[s.Bone]
		if !ok {
			return loaderr.Errorf(loaderr.Path("slots", i, "bone"), "name a bone defined in bones", "slot %q references unknown bone %q", s.Name, s.Bone)
		}
		if _, err := formatSlotBlend(s.Blend); err != nil {
			return loaderr.Errorf(loaderr.Path("slots", i, "blend"), `use blend "normal", "additive", "multiply" or "screen"`, "slot %q: %w", s.Name, err)
		}
		sd.slotIndex[s.Name] = i
		sd.slotBone[i] = bi
		sd.slotBindColor[i] = unpackSlotBindColor(s.Color)
	}

	// Compute bind-pose world bone transforms and their inverses for linear blend skinning.
	sd.bindBones = make([]BoneTransform, len(sd.Bones))
	sd.bindBoneInv = make([]affine2D, len(sd.Bones))
	rootBind := BoneTransform{ScaleX: 1, ScaleY: 1}
	for _, bi := range sd.boneOrder {
		b := sd.Bones[bi]
		parent := rootBind
		if pi := sd.boneParent[bi]; pi >= 0 {
			parent = sd.bindBones[pi]
		}
		wb := composeTransform(parent, b.X, b.Y, b.Rotation, b.ScaleX, b.ScaleY)
		sd.bindBones[bi] = wb
		sd.bindBoneInv[bi] = invertBoneAffine(wb)
	}

	knownBones := make(map[string]bool, len(sd.boneIndex))
	for name := range sd.boneIndex {
		knownBones[name] = true
	}

	sd.compiledSkins = make(map[string][]compiledSlotAttach, len(sd.Skins))
	sd.slotMaxMeshFloats = make([]int, len(sd.Slots))
	slotMaxTriVerts := make([]int, len(sd.Slots))
	sd.maxMeshVertFloats = 0
	sd.totalMeshTriVerts = 0
	sd.hasClipping = false
	sd.hasWeightedClip = false
	sd.maxClipVertFloats = 0
	type skinMesh struct {
		skin string
		mesh *MeshAttachment
	}
	slotMeshes := make([][]skinMesh, len(sd.Slots))

	// Maps are walked in sorted order, so the same problem is reported every time when several are there.
	for _, skinName := range slices.Sorted(maps.Keys(sd.Skins)) {
		skin := sd.Skins[skinName]
		compiled := make([]compiledSlotAttach, len(sd.Slots))
		for _, slotName := range slices.Sorted(maps.Keys(skin)) {
			si, ok := sd.slotIndex[slotName]
			if !ok {
				return loaderr.Errorf(loaderr.Path("skins", skinName, slotName), "key the skin's attachments by slot names defined in slots", "skin %q references unknown slot %q", skinName, slotName)
			}
			att := skin[slotName]
			if att.Mesh != nil && att.Clipping != nil {
				return loaderr.Errorf(loaderr.Path("skins", skinName, slotName), "set at most one of mesh or clipping on an attachment", "skin %q slot %q cannot define both mesh and clipping", skinName, slotName)
			}
			entry := compiledSlotAttach{present: true, att: att}
			if mesh := att.Mesh; mesh != nil {
				if err := mesh.Validate(knownBones); err != nil {
					return loaderr.Errorf(loaderr.Path("skins", skinName, slotName, "mesh"), "provide a valid weighted triangle mesh", "%w", err)
				}
				totalW := 0
				for _, ws := range mesh.Weights {
					totalW += len(ws)
				}
				cw := make([]compiledWeight, 0, totalW)
				offsets := make([]int, len(mesh.Weights)+1)
				for vi, ws := range mesh.Weights {
					offsets[vi] = len(cw)
					for _, w := range ws {
						cw = append(cw, compiledWeight{boneIdx: sd.boneIndex[w.Bone], weight: w.Weight})
					}
				}
				offsets[len(mesh.Weights)] = len(cw)
				slotBind := composeTransform(sd.bindBones[sd.slotBone[si]], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
				entry.mesh = &compiledMesh{
					mesh:          mesh,
					bindSlot:      affineFromBone(slotBind),
					weights:       cw,
					weightOffsets: offsets,
				}
				slotMeshes[si] = append(slotMeshes[si], skinMesh{skin: skinName, mesh: mesh})
				if len(mesh.Vertices) > sd.slotMaxMeshFloats[si] {
					sd.slotMaxMeshFloats[si] = len(mesh.Vertices)
				}
				if len(mesh.Vertices) > sd.maxMeshVertFloats {
					sd.maxMeshVertFloats = len(mesh.Vertices)
				}
				if len(mesh.Triangles) > slotMaxTriVerts[si] {
					slotMaxTriVerts[si] = len(mesh.Triangles)
				}
			}
			if clip := att.Clipping; clip != nil {
				if err := clip.Validate(knownBones); err != nil {
					return loaderr.Errorf(loaderr.Path("skins", skinName, slotName, "clipping"), "provide valid clipping polygon vertices and optional bone weights", "%w", err)
				}
				endIdx := -1
				if clip.EndSlot != "" {
					ei, ok := sd.slotIndex[clip.EndSlot]
					if !ok {
						return loaderr.Errorf(loaderr.Path("skins", skinName, slotName, "clipping", "endSlot"), "name a slot defined in slots, or omit endSlot to clip through the end", "clipping attachment references unknown endSlot %q", clip.EndSlot)
					}
					endIdx = ei
				}
				cc := &compiledClipping{
					clip:       clip,
					endSlotIdx: endIdx,
					weighted:   len(clip.Weights) > 0,
				}
				if cc.weighted {
					totalW := 0
					for _, ws := range clip.Weights {
						totalW += len(ws)
					}
					cw := make([]compiledWeight, 0, totalW)
					offsets := make([]int, len(clip.Weights)+1)
					for vi, ws := range clip.Weights {
						offsets[vi] = len(cw)
						for _, w := range ws {
							cw = append(cw, compiledWeight{boneIdx: sd.boneIndex[w.Bone], weight: w.Weight})
						}
					}
					offsets[len(clip.Weights)] = len(cw)
					slotBind := composeTransform(sd.bindBones[sd.slotBone[si]], att.X, att.Y, att.Rotation, att.ScaleX, att.ScaleY)
					cc.bindSlot = affineFromBone(slotBind)
					cc.weights = cw
					cc.weightOffsets = offsets
					sd.hasWeightedClip = true
				}
				entry.clipping = cc
				sd.hasClipping = true
				if len(clip.Vertices) > sd.maxClipVertFloats {
					sd.maxClipVertFloats = len(clip.Vertices)
				}
			}
			compiled[si] = entry
		}
		sd.compiledSkins[skinName] = compiled
	}
	for _, n := range slotMaxTriVerts {
		sd.totalMeshTriVerts += n
	}

	for _, animName := range slices.Sorted(maps.Keys(sd.Animations)) {
		anim := sd.Animations[animName]
		if anim == nil {
			continue
		}
		for i, ev := range anim.Events {
			at := loaderr.Path("animations", animName, "events", i)
			if ev.Name == "" {
				return loaderr.Errorf(loaderr.Join(at, "name"), `give the event a "name"`, "animation %q event %d has no name", animName, i)
			}
			if ev.Time < 0 || ev.Time > anim.Duration {
				return loaderr.Errorf(loaderr.Join(at, "time"), "use an event time from 0 to the animation's duration", "animation %q event %q at %v is outside [0, %v]", animName, ev.Name, ev.Time, anim.Duration)
			}
			if i > 0 && ev.Time < anim.Events[i-1].Time {
				return loaderr.Errorf(loaderr.Join(at, "time"), "list events in increasing time order", "animation %q event %q at %v precedes the previous event at %v", animName, ev.Name, ev.Time, anim.Events[i-1].Time)
			}
		}
		anim.boneTimelines = anim.boneTimelines[:0]
		for _, boneName := range slices.Sorted(maps.Keys(anim.Bones)) {
			bi, ok := sd.boneIndex[boneName]
			if !ok {
				return loaderr.Errorf(loaderr.Path("animations", animName, "bones", boneName), "key the animation's bone timelines by bone names defined in bones", "animation %q references unknown bone %q", animName, boneName)
			}
			anim.boneTimelines = append(anim.boneTimelines, indexedBoneTimeline{boneIdx: bi, tl: anim.Bones[boneName]})
		}
		anim.slotTimelines = anim.slotTimelines[:0]
		for _, slotName := range slices.Sorted(maps.Keys(anim.Slots)) {
			si, ok := sd.slotIndex[slotName]
			if !ok {
				return loaderr.Errorf(loaderr.Path("animations", animName, "slots", slotName), "key the animation's slot timelines by slot names defined in slots", "animation %q references unknown slot %q", animName, slotName)
			}
			st := anim.Slots[slotName]
			if len(st.Deform) > 0 {
				meshes := slotMeshes[si]
				if len(meshes) == 0 {
					return loaderr.Errorf(loaderr.Path("animations", animName, "slots", slotName, "deform"), "attach a mesh to this slot before adding deform keyframes", "animation %q slot %q has deform keyframes but no mesh attachment", animName, slotName)
				}
				for i, dk := range st.Deform {
					at := loaderr.Path("animations", animName, "slots", slotName, "deform", i)
					if dk.Time < 0 {
						return loaderr.Errorf(loaderr.Join(at, "time"), fixKeyTime, "keyframe %d has invalid time %v", i, dk.Time)
					}
					if i > 0 && dk.Time < st.Deform[i-1].Time {
						return loaderr.Errorf(loaderr.Join(at, "time"), fixKeyTime, "keyframe %d time %v precedes previous keyframe %v", i, dk.Time, st.Deform[i-1].Time)
					}
					// Offsets are applied as a prefix of the slot's deform buffer, so they must suit every mesh the slot shows in any skin.
					for _, sm := range meshes {
						if err := sm.mesh.ValidateDeformOffsets(dk.Offsets); err != nil {
							return loaderr.Errorf(loaderr.Join(at, "offsets"), "give empty offsets or one finite x/y pair per vertex of every mesh this slot has in any skin", "skin %q: %w", sm.skin, err)
						}
					}
				}
			}
			anim.slotTimelines = append(anim.slotTimelines, indexedSlotTimeline{slotIdx: si, tl: st})
		}

		anim.drawOrderCompiled = anim.drawOrderCompiled[:0]
		if len(anim.DrawOrder) > 0 {
			anim.drawOrderCompiled = make([][]int, len(anim.DrawOrder))
			nSlots := len(sd.Slots)
			for i, dk := range anim.DrawOrder {
				at := loaderr.Path("animations", animName, "drawOrder", i)
				if dk.Time < 0 {
					return loaderr.Errorf(loaderr.Join(at, "time"), fixKeyTime, "keyframe %d has invalid time %v", i, dk.Time)
				}
				if i > 0 && dk.Time < anim.DrawOrder[i-1].Time {
					return loaderr.Errorf(loaderr.Join(at, "time"), fixKeyTime, "keyframe %d time %v precedes previous keyframe %v", i, dk.Time, anim.DrawOrder[i-1].Time)
				}
				order := make([]int, nSlots)
				for j := range order {
					order[j] = -1
				}
				moved := make([]bool, nSlots)
				for j, off := range dk.Offsets {
					oat := loaderr.Join(at, "offsets", j)
					si, ok := sd.slotIndex[off.Slot]
					if !ok {
						return loaderr.Errorf(loaderr.Join(oat, "slot"), "name a slot defined in slots", "animation %q drawOrder[%d] references unknown slot %q", animName, i, off.Slot)
					}
					if moved[si] {
						return loaderr.Errorf(loaderr.Join(oat, "slot"), "list each slot at most once per drawOrder keyframe", "animation %q drawOrder[%d] lists duplicate slot %q", animName, i, off.Slot)
					}
					target := si + off.Offset
					if target < 0 || target >= nSlots {
						return loaderr.Errorf(loaderr.Join(oat, "offset"), "keep slot index + offset within [0, len(slots)-1]", "animation %q drawOrder[%d] slot %q offset %d lands at %d outside [0, %d]", animName, i, off.Slot, off.Offset, target, nSlots-1)
					}
					if order[target] != -1 {
						return loaderr.Errorf(loaderr.Join(oat, "offset"), "give shifted slots distinct destination indices", "animation %q drawOrder[%d] slots %q and %q both target draw-order index %d", animName, i, sd.Slots[order[target]].Name, off.Slot, target)
					}
					moved[si] = true
					order[target] = si
				}
				pos := 0
				for si := range nSlots {
					if moved[si] {
						continue
					}
					for order[pos] != -1 {
						pos++
					}
					order[pos] = si
					pos++
				}
				anim.drawOrderCompiled[i] = order
			}
		}
	}

	if err := sd.compileConstraints(); err != nil {
		return err
	}

	return nil
}

// decodeRaw strictly decodes one YAML document into the raw schema.
func decodeRaw(data []byte) (*rawSkeleton, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return nil, errors.New("skeletal: empty rig document")
	}
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var raw rawSkeleton
	if err := dec.Decode(&raw); err != nil {
		return nil, fmt.Errorf("skeletal: decode: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, errors.New("skeletal: unexpected trailing YAML document")
		}
		return nil, fmt.Errorf("skeletal: decode: %w", err)
	}
	return &raw, nil
}

// Raw wire structs for the YAML schema. Pointer fields distinguish omitted values from explicit 0. Field order is the order Encode writes keys in, and named maps are sortedMaps so Encode writes their keys in byte order. Their doc comments describe the published skeletal schema.

// rawSkeleton is a version 1 skeletal rig file: its bones, slots, skins and animations.
type rawSkeleton struct {
	// Version is the schema version; it must be FormatVersion (1).
	Version int `yaml:"version" schema:"required"`
	// Name is the rig's name, if the file gave one.
	Name string `yaml:"name,omitempty"`
	// Bones are the rig's bones in bind pose.
	Bones []rawBone `yaml:"bones,omitempty"`
	// Slots are the rig's slots in draw order, back to front.
	Slots []rawSlot `yaml:"slots,omitempty"`
	// Skins maps each skin's name to the attachments it places on slots.
	Skins sortedMap[sortedMap[rawAttach]] `yaml:"skins,omitempty"`
	// Animations maps each animation's name to its timelines.
	Animations sortedMap[rawAnimation] `yaml:"animations,omitempty"`
	// Constraints are optional post-animation IK, aim, transform, path and spring constraints evaluated in declaration order.
	Constraints []rawConstraint `yaml:"constraints,omitempty"`
}

// rawConstraint defines one post-animation constraint entry; exactly one payload matching Kind must be set.
type rawConstraint struct {
	// Name uniquely identifies the constraint in the rig for runtime target and mix control.
	Name string `yaml:"name" schema:"required"`
	// Kind selects the constraint type: two_bone_ik, chain_ik, aim, transform, path or spring.
	Kind string `yaml:"kind" schema:"required"`
	// Mix blends the constraint's effect from 0 (off) to 1 (full); nil is 1.
	Mix *float32 `yaml:"mix,omitempty"`
	// TwoBoneIK configures an analytic two-bone IK solver when kind is two_bone_ik.
	TwoBoneIK *rawTwoBoneIK `yaml:"twoBoneIK,omitempty"`
	// ChainIK configures a FABRIK or CCD multi-bone IK solver when kind is chain_ik.
	ChainIK *rawChainIK `yaml:"chainIK,omitempty"`
	// Aim configures a LookAt aim constraint when kind is aim.
	Aim *rawAimConstraint `yaml:"aim,omitempty"`
	// Transform configures a world-space transform blend constraint when kind is transform.
	Transform *rawTransformConstraint `yaml:"transform,omitempty"`
	// Path configures a bone-chain path constraint when kind is path.
	Path *rawPathConstraint `yaml:"path,omitempty"`
	// Spring configures a damped 2D angular spring secondary-motion bone when kind is spring.
	Spring *rawSpringBone `yaml:"spring,omitempty"`
}

// rawTwoBoneIK configures an analytic two-bone inverse kinematics chain (root -> mid -> tip).
type rawTwoBoneIK struct {
	// Root is the upper bone of the two-bone chain.
	Root string `yaml:"root" schema:"required"`
	// Mid is the hinge bone, a descendant of Root.
	Mid string `yaml:"mid" schema:"required"`
	// Tip is the optional end-effector bone, a descendant of Mid; may be omitted when Mid has positive length.
	Tip string `yaml:"tip,omitempty"`
	// TargetBone is an optional bone whose world position drives the IK target.
	TargetBone string `yaml:"targetBone,omitempty"`
	// Bend chooses the hinge bend direction: clockwise (default) or counterclockwise.
	Bend string `yaml:"bend,omitempty"`
	// Stretch elongates the chain toward targets farther than the sum of bone lengths.
	Stretch bool `yaml:"stretch,omitempty"`
	// MaxStretch caps the stretch multiplier when Stretch is true (>= 1, or 0 for uncapped).
	MaxStretch float32 `yaml:"maxStretch,omitempty"`
	// Softness eases extension smoothly over this distance before reaching full length (>= 0).
	Softness float32 `yaml:"softness,omitempty"`
}

// rawChainIK configures an iterative multi-bone IK chain (root .. tip).
type rawChainIK struct {
	// Root is the fixed ancestor bone at the base of the chain.
	Root string `yaml:"root" schema:"required"`
	// Tip is the descendant end-effector bone pulled toward the target.
	Tip string `yaml:"tip" schema:"required"`
	// TargetBone is an optional bone whose world position drives the IK target.
	TargetBone string `yaml:"targetBone,omitempty"`
	// Solver selects fabrik (default) or ccd.
	Solver string `yaml:"solver,omitempty"`
	// Iterations is the maximum number of solver sweeps per step (0 defaults to 10).
	Iterations int `yaml:"iterations,omitempty"`
	// Tolerance stops early once the tip is within this world distance of the target (0 defaults to 0.0001).
	Tolerance float32 `yaml:"tolerance,omitempty"`
	// Limits restricts local rotation relative to bind pose on individual chain bones.
	Limits []rawBoneAngleLimit `yaml:"limits,omitempty"`
}

// rawBoneAngleLimit restricts one bone's local rotation relative to its bind pose to [minAngle, maxAngle] radians.
type rawBoneAngleLimit struct {
	// Bone names the constrained bone in the chain.
	Bone string `yaml:"bone" schema:"required"`
	// MinAngle is the minimum local rotation offset in radians relative to bind pose.
	MinAngle float32 `yaml:"minAngle"`
	// MaxAngle is the maximum local rotation offset in radians relative to bind pose.
	MaxAngle float32 `yaml:"maxAngle"`
}

// rawAimConstraint rotates one bone so its local aim axis points toward a target.
type rawAimConstraint struct {
	// Bone names the bone to aim.
	Bone string `yaml:"bone" schema:"required"`
	// TargetBone is an optional bone whose world position the bone aims toward.
	TargetBone string `yaml:"targetBone,omitempty"`
	// AxisX is the first component of the bone's local aim axis; (0, 0) defaults to (1, 0).
	AxisX float32 `yaml:"axisX,omitempty"`
	// AxisY is the second component of the bone's local aim axis; AxisX is the first.
	AxisY float32 `yaml:"axisY,omitempty"`
	// MinAngle is the minimum local rotation offset in radians relative to bind pose; both 0 means unconstrained.
	MinAngle float32 `yaml:"minAngle,omitempty"`
	// MaxAngle is the maximum local rotation offset in radians relative to bind pose; both 0 means unconstrained.
	MaxAngle float32 `yaml:"maxAngle,omitempty"`
}

// rawTransformConstraint blends a bone's world translation, rotation and scale toward a target.
type rawTransformConstraint struct {
	// Bone names the constrained bone.
	Bone string `yaml:"bone" schema:"required"`
	// TargetBone is an optional bone whose world transform drives the constraint.
	TargetBone string `yaml:"targetBone,omitempty"`
	// OffsetX adds a translation offset on the first axis in target space.
	OffsetX float32 `yaml:"offsetX,omitempty"`
	// OffsetY adds a translation offset on the second axis in target space.
	OffsetY float32 `yaml:"offsetY,omitempty"`
	// OffsetRotation adds a rotation offset in radians.
	OffsetRotation float32 `yaml:"offsetRotation,omitempty"`
	// OffsetScaleX adds a scale offset on the first axis.
	OffsetScaleX float32 `yaml:"offsetScaleX,omitempty"`
	// OffsetScaleY adds a scale offset on the second axis.
	OffsetScaleY float32 `yaml:"offsetScaleY,omitempty"`
	// TranslateMix blends translation from 0 to 1; nil is 1.
	TranslateMix *float32 `yaml:"translateMix,omitempty"`
	// RotateMix blends rotation from 0 to 1; nil is 1.
	RotateMix *float32 `yaml:"rotateMix,omitempty"`
	// ScaleMix blends scale from 0 to 1; nil is 1.
	ScaleMix *float32 `yaml:"scaleMix,omitempty"`
}

// rawPathConstraint places and orients an ordered list of bones along a path curve.
type rawPathConstraint struct {
	// Bones lists the bones to place along the path in order.
	Bones []string `yaml:"bones,flow" schema:"required"`
	// Points holds flat x/y coordinates [x0, y0, x1, y1, ...] defining the path; omit when supplying a runtime tween.Curve.
	Points []float32 `yaml:"points,flow,omitempty"`
	// Closed closes the path into a loop.
	Closed bool `yaml:"closed,omitempty"`
	// Smooth interpolates Points with a Catmull-Rom spline instead of straight polyline segments.
	Smooth bool `yaml:"smooth,omitempty"`
	// WorldSpace interprets path points in drawing world coordinates instead of skeleton local space.
	WorldSpace bool `yaml:"worldSpace,omitempty"`
	// Position is the starting arc-length offset along the path in points.
	Position float32 `yaml:"position,omitempty"`
	// Spacing is a fixed arc-length distance between consecutive bones (0 uses natural bone lengths).
	Spacing float32 `yaml:"spacing,omitempty"`
	// OffsetRotation adds a rotation offset in radians to the curve direction.
	OffsetRotation float32 `yaml:"offsetRotation,omitempty"`
	// TranslateMix blends position onto the path from 0 to 1; nil is 1.
	TranslateMix *float32 `yaml:"translateMix,omitempty"`
	// RotateMix blends orientation along the path from 0 to 1; nil is 1.
	RotateMix *float32 `yaml:"rotateMix,omitempty"`
}

// rawSpringBone simulates a fixed-step damped 2D angular spring on one bone.
type rawSpringBone struct {
	// Bone names the bone driven by the angular spring.
	Bone string `yaml:"bone" schema:"required"`
	// AxisX is the first component of the bone's local tip direction; (0, 0) defaults to (1, 0).
	AxisX float32 `yaml:"axisX,omitempty"`
	// AxisY is the second component of the bone's local tip direction; AxisX is the first.
	AxisY float32 `yaml:"axisY,omitempty"`
	// Length is the effective lever arm in points; 0 falls back to the bone's length or child distance.
	Length float32 `yaml:"length,omitempty"`
	// Stiffness is the angular restoring stiffness in 1/s^2 (>= 0); nil is 120.
	Stiffness *float32 `yaml:"stiffness,omitempty"`
	// Damping is the angular velocity damping in 1/s (>= 0); nil is 10.
	Damping *float32 `yaml:"damping,omitempty"`
	// GravityX is the world-space gravity acceleration on the first axis in pts/s^2.
	GravityX float32 `yaml:"gravityX,omitempty"`
	// GravityY is the world-space gravity acceleration on the second axis in pts/s^2.
	GravityY float32 `yaml:"gravityY,omitempty"`
	// Inertia scales how strongly parent linear acceleration drives the spring (>= 0); nil is 1.
	Inertia *float32 `yaml:"inertia,omitempty"`
	// MinAngle is the minimum angular displacement in radians; both 0 means unconstrained.
	MinAngle float32 `yaml:"minAngle,omitempty"`
	// MaxAngle is the maximum angular displacement in radians; both 0 means unconstrained.
	MaxAngle float32 `yaml:"maxAngle,omitempty"`
}

// rawBone is one bone's bind pose relative to its parent.
type rawBone struct {
	// Name uniquely identifies the bone in the skeleton.
	Name string `yaml:"name" schema:"required"`
	// Parent is the parent bone's name, or empty for a root bone.
	Parent string `yaml:"parent,omitempty"`
	// X and Y are the bone's bind-pose offset in its parent's space.
	X float32 `yaml:"x,omitempty"`
	// Y is the bone's bind-pose offset on the second axis; X is the first.
	Y float32 `yaml:"y,omitempty"`
	// Rotation is the bone's bind-pose rotation in radians, clockwise on the screen.
	Rotation float32 `yaml:"rotation,omitempty"`
	// ScaleX is the bone's bind-pose scale on the first axis; nil is 1.
	ScaleX *float32 `yaml:"scaleX,omitempty"`
	// ScaleY is the bone's bind-pose scale on the second axis; nil is 1.
	ScaleY *float32 `yaml:"scaleY,omitempty"`
	// Length is an optional bone length for editors and debug overlays.
	Length float32 `yaml:"length,omitempty"`
}

// rawSlot is one draw slot attached to a bone.
type rawSlot struct {
	// Name uniquely identifies the slot in the skeleton.
	Name string `yaml:"name" schema:"required"`
	// Bone is the name of the bone whose transform the slot follows.
	Bone string `yaml:"bone" schema:"required"`
	// Attachment is an optional default atlas frame name when no skin supplies one.
	Attachment string `yaml:"attachment,omitempty"`
	// Alpha is the slot's bind-pose opacity in [0, 1]; nil is 1.
	Alpha *float32 `yaml:"alpha,omitempty"`
	// Color is the slot's optional bind-pose tint as "#rrggbb" or "#rrggbbaa"; empty is opaque white.
	Color string `yaml:"color,omitempty"`
	// Blend selects how the slot composites over earlier slots: normal (default), additive, multiply or screen.
	Blend string `yaml:"blend,omitempty" schema:"enum=normal|additive|multiply|screen"`
}

// rawAttach places one atlas frame, weighted mesh or clipping polygon on a slot, relative to the slot's bone.
type rawAttach struct {
	// Frame is the atlas frame name to draw; empty hides a rigid slot or defers to mesh.frame.
	Frame string `yaml:"frame"`
	// X and Y are the attachment's offset in its bone's local space.
	X float32 `yaml:"x,omitempty"`
	// Y is the attachment's offset on the second axis; X is the first.
	Y float32 `yaml:"y,omitempty"`
	// Rotation is the attachment's local rotation in radians, clockwise on the screen.
	Rotation float32 `yaml:"rotation,omitempty"`
	// ScaleX is the attachment's local scale on the first axis; nil is 1.
	ScaleX *float32 `yaml:"scaleX,omitempty"`
	// ScaleY is the attachment's local scale on the second axis; nil is 1.
	ScaleY *float32 `yaml:"scaleY,omitempty"`
	// OriginX and OriginY are the pivot point of the untrimmed atlas frame, matching sprite.Sprite.
	OriginX float32 `yaml:"originX,omitempty"`
	// OriginY is the pivot point's second coordinate; OriginX is the first.
	OriginY float32 `yaml:"originY,omitempty"`
	// Mesh is an optional weighted triangle mesh in attachment space.
	Mesh *rawMesh `yaml:"mesh,omitempty"`
	// Clipping is an optional rigid or weighted polygon clipping mask in attachment space.
	Clipping *rawClipping `yaml:"clipping,omitempty"`
}

// rawClipping describes a rigid or bone-weighted clipping polygon attachment in bind-pose attachment space.
type rawClipping struct {
	// EndSlot names the last slot clipped by this polygon; empty clips through the end of the draw order.
	EndSlot string `yaml:"endSlot,omitempty"`
	// Vertices holds bind-pose x/y coordinates in attachment space, one pair per polygon vertex.
	Vertices []float32 `yaml:"vertices,omitempty,flow"`
	// Weights optionally holds one to four bone-weight entries per vertex summing to 1; omit for a rigid polygon.
	Weights [][]rawMeshWeight `yaml:"weights,omitempty"`
}

// rawMesh describes a weighted triangle mesh attachment in bind-pose attachment space.
type rawMesh struct {
	// Frame is the atlas frame name that textures the mesh; empty falls back to the attachment's frame.
	Frame string `yaml:"frame,omitempty"`
	// UVs holds normalized [0, 1] u/v coordinates in pairs, one pair per vertex.
	UVs []float32 `yaml:"uvs,omitempty,flow"`
	// Vertices holds bind-pose x/y coordinates in attachment space, one pair per vertex.
	Vertices []float32 `yaml:"vertices,omitempty,flow"`
	// Triangles holds zero-based vertex indices in triples forming the mesh triangles.
	Triangles []uint16 `yaml:"triangles,omitempty,flow"`
	// Weights holds one to four bone-weight entries per vertex summing to 1.
	Weights [][]rawMeshWeight `yaml:"weights,omitempty"`
}

// rawMeshWeight binds one mesh vertex to one bone with weight W.
type rawMeshWeight struct {
	// Bone is the name of the influencing bone defined in bones.
	Bone string `yaml:"bone" schema:"required"`
	// Weight is the bone's linear-blend weight for this vertex, in [0, 1].
	Weight float32 `yaml:"w" schema:"required"`
}

// rawAnimation holds the bone, slot, draw-order and event timelines of one named motion.
type rawAnimation struct {
	// Duration is the length of one pass of the animation in seconds.
	Duration *float64 `yaml:"duration,omitempty"`
	// Loop is the file's default looping preference for this animation.
	Loop bool `yaml:"loop,omitempty"`
	// Bones maps bone names to their transform timelines.
	Bones sortedMap[rawBoneTimeline] `yaml:"bones,omitempty"`
	// Slots maps slot names to their attachment, alpha, color and deform timelines.
	Slots sortedMap[rawSlotTimeline] `yaml:"slots,omitempty"`
	// DrawOrder holds optional step-interpolated slot draw-order keyframes.
	DrawOrder []rawDrawOrderKeyframe `yaml:"drawOrder,omitempty"`
	// Events are the animation's event markers, in non-decreasing time order.
	Events []rawEvent `yaml:"events,omitempty"`
}

// rawDrawOrderKeyframe changes the slot draw order starting at Time.
type rawDrawOrderKeyframe struct {
	// Time is when the slot draw order changes in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// Offsets shifts named slots relative to their bind-pose indices; empty restores bind order.
	Offsets []rawDrawOrderOffset `yaml:"offsets,flow"`
}

// rawDrawOrderOffset shifts one slot relative to its bind-pose index.
type rawDrawOrderOffset struct {
	// Slot is the name of the slot to shift.
	Slot string `yaml:"slot" schema:"required"`
	// Offset is the signed shift relative to the slot's bind-pose index.
	Offset int `yaml:"offset" schema:"required"`
}

// rawEvent marks a moment in an animation at which Skeleton.OnEvent and Skeleton.OnEventData are called.
type rawEvent struct {
	// Time is when the event fires in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// Name is passed to Skeleton.OnEvent and Skeleton.OnEventData; it must not be empty.
	Name string `yaml:"name" schema:"required"`
	// Int is an optional 32-bit integer payload passed to Skeleton.OnEventData, such as a hitbox ID.
	Int eventInt `yaml:"int,omitempty"`
	// Float is an optional finite number payload passed to Skeleton.OnEventData, such as a damage multiplier.
	Float float32 `yaml:"float,omitempty"`
	// String is an optional text payload passed to Skeleton.OnEventData, such as which foot stepped.
	String string `yaml:"string,omitempty"`
}

// eventInt is an event's integer payload. Unlike a plain int32 it refuses a fractional number such as 1.5, which yaml.v3 would truncate to 1 and so lose on the next save.
type eventInt int32

// UnmarshalYAML decodes a 32-bit integer scalar and refuses any other value.
func (i *eventInt) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind != yaml.ScalarNode || n.ShortTag() != "!!int" {
		return fmt.Errorf("event int %q is not a whole number", n.Value)
	}
	var v int32
	if err := n.Decode(&v); err != nil {
		return err
	}
	*i = eventInt(v)
	return nil
}

// rawBoneTimeline holds the optional transform tracks for one bone, applied relative to its bind pose: translate and rotate add; scale multiplies.
type rawBoneTimeline struct {
	// Translate moves the bone from its bind pose.
	Translate []rawVec2Keyframe `yaml:"translate,omitempty"`
	// Rotate turns the bone from its bind pose, in radians.
	Rotate []rawRotateKeyframe `yaml:"rotate,omitempty"`
	// Scale multiplies the bone's bind-pose scale.
	Scale []rawScaleKeyframe `yaml:"scale,omitempty"`
}

// rawSlotTimeline holds the optional attachment, opacity, color and mesh deform tracks for one slot.
type rawSlotTimeline struct {
	// Attachment swaps the slot's atlas frame.
	Attachment []rawAttachKeyframe `yaml:"attachment,omitempty"`
	// Alpha changes the slot's opacity.
	Alpha []rawAlphaKeyframe `yaml:"alpha,omitempty"`
	// Color tints the slot's RGB and optional alpha channels.
	Color []rawColorKeyframe `yaml:"color,omitempty"`
	// Deform offsets the slot's weighted mesh vertices in attachment space.
	Deform []rawDeformKeyframe `yaml:"deform,omitempty"`
}

// rawColorKeyframe is a slot tint color keyframe.
type rawColorKeyframe struct {
	// Time is the keyframe's time in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// Color is the slot's tint as "#rrggbb" or "#rrggbbaa".
	Color string `yaml:"color" schema:"required"`
	// Curve is how the value interpolates to the next keyframe: linear, stepped or bezier; empty is linear.
	Curve string `yaml:"curve,omitempty"`
	// Bezier holds the cubic Bezier control points cx1, cy1, cx2, cy2 when curve is bezier.
	Bezier []float32 `yaml:"bezier,flow,omitempty"`
}

// rawDeformKeyframe offsets a mesh attachment's vertices at Time.
type rawDeformKeyframe struct {
	// Time is the keyframe's time in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// Offsets holds per-vertex x/y deltas in attachment space, or empty for zero deformation.
	Offsets []float32 `yaml:"offsets,flow"`
	// Curve is how the value interpolates to the next keyframe: linear, stepped or bezier; empty is linear.
	Curve string `yaml:"curve,omitempty"`
	// Bezier holds the cubic Bezier control points cx1, cy1, cx2, cy2 when curve is bezier.
	Bezier []float32 `yaml:"bezier,flow,omitempty"`
}

// rawVec2Keyframe is a two-component keyframe, used by translation and scale tracks.
type rawVec2Keyframe struct {
	// Time is the keyframe's time in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// X and Y are the keyframe's value on each axis.
	X float32 `yaml:"x" schema:"required"`
	// Y is the keyframe's value on the second axis; X is the first.
	Y float32 `yaml:"y" schema:"required"`
	// Curve is how the value interpolates to the next keyframe: linear, stepped or bezier; empty is linear.
	Curve string `yaml:"curve,omitempty"`
	// Bezier holds the cubic Bezier control points cx1, cy1, cx2, cy2 when curve is bezier.
	Bezier []float32 `yaml:"bezier,flow,omitempty"`
}

// rawScaleKeyframe is a two-component scale keyframe.
type rawScaleKeyframe struct {
	// Time is the keyframe's time in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time"`
	// X is the scale on the first axis; nil is 1.
	X *float32 `yaml:"x,omitempty"`
	// Y is the scale on the second axis; nil is 1.
	Y *float32 `yaml:"y,omitempty"`
	// Curve is how the value interpolates to the next keyframe: linear, stepped or bezier; empty is linear.
	Curve string `yaml:"curve,omitempty"`
	// Bezier holds the cubic Bezier control points cx1, cy1, cx2, cy2 when curve is bezier.
	Bezier []float32 `yaml:"bezier,flow,omitempty"`
}

// rawRotateKeyframe is a rotation keyframe, in radians.
type rawRotateKeyframe struct {
	// Time is the keyframe's time in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// Angle is the bone's rotation at this keyframe, in radians clockwise on the screen.
	Angle float32 `yaml:"angle" schema:"required"`
	// Curve is how the value interpolates to the next keyframe: linear, stepped or bezier; empty is linear.
	Curve string `yaml:"curve,omitempty"`
	// Bezier holds the cubic Bezier control points cx1, cy1, cx2, cy2 when curve is bezier.
	Bezier []float32 `yaml:"bezier,flow,omitempty"`
}

// rawAttachKeyframe swaps a slot's atlas frame at Time; an empty Frame hides the slot.
type rawAttachKeyframe struct {
	// Time is when the frame changes in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// Frame is the atlas frame name to draw; empty hides the slot.
	Frame string `yaml:"frame" schema:"required"`
}

// rawAlphaKeyframe is a slot opacity keyframe.
type rawAlphaKeyframe struct {
	// Time is the keyframe's time in seconds, from 0 to the animation's duration.
	Time float64 `yaml:"time" schema:"required"`
	// Value is the slot's opacity from 0 (transparent) to 1 (opaque).
	Value float32 `yaml:"value" schema:"required"`
	// Curve is how the value interpolates to the next keyframe: linear, stepped or bezier; empty is linear.
	Curve string `yaml:"curve,omitempty"`
	// Bezier holds the cubic Bezier control points cx1, cy1, cx2, cy2 when curve is bezier.
	Bezier []float32 `yaml:"bezier,flow,omitempty"`
}

func decodeAnimation(name string, ra rawAnimation) (*Animation, error) {
	anim := &Animation{
		Name: name,
		Loop: ra.Loop,
	}
	var maxTime time.Duration
	trackMax := func(t time.Duration) {
		if t > maxTime {
			maxTime = t
		}
	}

	if len(ra.Bones) > 0 {
		anim.Bones = make(map[string]BoneTimeline, len(ra.Bones))
		for _, boneName := range slices.Sorted(maps.Keys(ra.Bones)) {
			rbt := ra.Bones[boneName]
			at := loaderr.Path("animations", name, "bones", boneName)
			var bt BoneTimeline
			if len(rbt.Translate) > 0 {
				bt.Translate = make([]Vec2Keyframe, len(rbt.Translate))
				for i, rk := range rbt.Translate {
					t, err := decodeTime(rk.Time, i, bt.Translate, func(k Vec2Keyframe) time.Duration { return k.Time })
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "translate", i, "time"), fixKeyTime, "%w", err)
					}
					c, bz, err := decodeCurve(rk.Curve, rk.Bezier)
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "translate", i, "curve"), fixCurve, "%w", err)
					}
					if err := checkFinite(rk.X, rk.Y); err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "translate", i), fixFinite, "skeletal: animation %q bone %q translate[%d]: %w", name, boneName, i, err)
					}
					bt.Translate[i] = Vec2Keyframe{Time: t, X: rk.X, Y: rk.Y, Curve: c, Bezier: bz}
					trackMax(t)
				}
			}
			if len(rbt.Rotate) > 0 {
				bt.Rotate = make([]FloatKeyframe, len(rbt.Rotate))
				for i, rk := range rbt.Rotate {
					t, err := decodeTime(rk.Time, i, bt.Rotate, func(k FloatKeyframe) time.Duration { return k.Time })
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "rotate", i, "time"), fixKeyTime, "%w", err)
					}
					c, bz, err := decodeCurve(rk.Curve, rk.Bezier)
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "rotate", i, "curve"), fixCurve, "%w", err)
					}
					if err := checkFinite(rk.Angle); err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "rotate", i), fixFinite, "skeletal: animation %q bone %q rotate[%d]: %w", name, boneName, i, err)
					}
					bt.Rotate[i] = FloatKeyframe{Time: t, Value: rk.Angle, Curve: c, Bezier: bz}
					trackMax(t)
				}
			}
			if len(rbt.Scale) > 0 {
				bt.Scale = make([]Vec2Keyframe, len(rbt.Scale))
				for i, rk := range rbt.Scale {
					t, err := decodeTime(rk.Time, i, bt.Scale, func(k Vec2Keyframe) time.Duration { return k.Time })
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "scale", i, "time"), fixKeyTime, "%w", err)
					}
					c, bz, err := decodeCurve(rk.Curve, rk.Bezier)
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "scale", i, "curve"), fixCurve, "%w", err)
					}
					if err := checkFinite(defaultFloat32(rk.X, 1), defaultFloat32(rk.Y, 1)); err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "scale", i), fixFinite, "skeletal: animation %q bone %q scale[%d]: %w", name, boneName, i, err)
					}
					bt.Scale[i] = Vec2Keyframe{
						Time:   t,
						X:      defaultFloat32(rk.X, 1),
						Y:      defaultFloat32(rk.Y, 1),
						Curve:  c,
						Bezier: bz,
					}
					trackMax(t)
				}
			}
			anim.Bones[boneName] = bt
		}
	}

	if len(ra.Slots) > 0 {
		anim.Slots = make(map[string]SlotTimeline, len(ra.Slots))
		for _, slotName := range slices.Sorted(maps.Keys(ra.Slots)) {
			rst := ra.Slots[slotName]
			at := loaderr.Path("animations", name, "slots", slotName)
			var st SlotTimeline
			if len(rst.Attachment) > 0 {
				st.Attachment = make([]AttachmentKeyframe, len(rst.Attachment))
				for i, rk := range rst.Attachment {
					t, err := decodeTime(rk.Time, i, st.Attachment, func(k AttachmentKeyframe) time.Duration { return k.Time })
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "attachment", i, "time"), fixKeyTime, "%w", err)
					}
					st.Attachment[i] = AttachmentKeyframe{Time: t, Frame: rk.Frame}
					trackMax(t)
				}
			}
			if len(rst.Alpha) > 0 {
				st.Alpha = make([]FloatKeyframe, len(rst.Alpha))
				for i, rk := range rst.Alpha {
					t, err := decodeTime(rk.Time, i, st.Alpha, func(k FloatKeyframe) time.Duration { return k.Time })
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "alpha", i, "time"), fixKeyTime, "%w", err)
					}
					if !(rk.Value >= 0 && rk.Value <= 1) {
						return nil, loaderr.Errorf(loaderr.Join(at, "alpha", i, "value"), "use an alpha from 0 (transparent) to 1 (opaque)", "value %v out of range [0, 1]", rk.Value)
					}
					c, bz, err := decodeCurve(rk.Curve, rk.Bezier)
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "alpha", i, "curve"), fixCurve, "%w", err)
					}
					st.Alpha[i] = FloatKeyframe{Time: t, Value: rk.Value, Curve: c, Bezier: bz}
					trackMax(t)
				}
			}
			if len(rst.Color) > 0 {
				st.Color = make([]ColorKeyframe, len(rst.Color))
				for i, rk := range rst.Color {
					t, err := decodeTime(rk.Time, i, st.Color, func(k ColorKeyframe) time.Duration { return k.Time })
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "color", i, "time"), fixKeyTime, "%w", err)
					}
					col, err := parseHexColor(rk.Color)
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "color", i, "color"), `use hex color "#rrggbb" or "#rrggbbaa"`, "%w", err)
					}
					c, bz, err := decodeCurve(rk.Curve, rk.Bezier)
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "color", i, "curve"), fixCurve, "%w", err)
					}
					st.Color[i] = ColorKeyframe{Time: t, Color: col, Curve: c, Bezier: bz}
					trackMax(t)
				}
			}
			if len(rst.Deform) > 0 {
				st.Deform = make([]DeformKeyframe, len(rst.Deform))
				for i, rk := range rst.Deform {
					t, err := decodeTime(rk.Time, i, st.Deform, func(k DeformKeyframe) time.Duration { return k.Time })
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "deform", i, "time"), fixKeyTime, "%w", err)
					}
					c, bz, err := decodeCurve(rk.Curve, rk.Bezier)
					if err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "deform", i, "curve"), fixCurve, "%w", err)
					}
					if len(rk.Offsets)%2 != 0 {
						return nil, loaderr.Errorf(loaderr.Join(at, "deform", i, "offsets"), "give empty offsets or one finite x/y pair per mesh vertex", "skeletal: animation %q slot %q deform[%d]: odd offset count %d", name, slotName, i, len(rk.Offsets))
					}
					if err := checkFinite(rk.Offsets...); err != nil {
						return nil, loaderr.Errorf(loaderr.Join(at, "deform", i, "offsets"), fixFinite, "skeletal: animation %q slot %q deform[%d]: %w", name, slotName, i, err)
					}
					var offsets []float32
					if len(rk.Offsets) > 0 {
						offsets = slices.Clone(rk.Offsets)
					}
					st.Deform[i] = DeformKeyframe{Time: t, Offsets: offsets, Curve: c, Bezier: bz}
					trackMax(t)
				}
			}
			anim.Slots[slotName] = st
		}
	}

	if len(ra.DrawOrder) > 0 {
		anim.DrawOrder = make([]DrawOrderKeyframe, len(ra.DrawOrder))
		for i, rk := range ra.DrawOrder {
			t, err := decodeTime(rk.Time, i, anim.DrawOrder, func(k DrawOrderKeyframe) time.Duration { return k.Time })
			if err != nil {
				return nil, loaderr.Errorf(loaderr.Path("animations", name, "drawOrder", i, "time"), fixKeyTime, "%w", err)
			}
			var offsets []DrawOrderOffset
			if len(rk.Offsets) > 0 {
				offsets = make([]DrawOrderOffset, len(rk.Offsets))
				for j, ro := range rk.Offsets {
					offsets[j] = DrawOrderOffset(ro)
				}
			}
			anim.DrawOrder[i] = DrawOrderKeyframe{Time: t, Offsets: offsets}
			trackMax(t)
		}
	}

	if len(ra.Events) > 0 {
		anim.Events = make([]AnimationEvent, len(ra.Events))
		for i, re := range ra.Events {
			t, err := decodeTime(re.Time, i, anim.Events, func(e AnimationEvent) time.Duration { return e.Time })
			if err != nil {
				return nil, loaderr.Errorf(loaderr.Path("animations", name, "events", i, "time"), "give events times of 0 or more seconds, in increasing order", "%w", err)
			}
			if err := checkFinite(re.Float); err != nil {
				return nil, loaderr.Errorf(loaderr.Path("animations", name, "events", i, "float"), fixFinite, "skeletal: animation %q event %d: %w", name, i, err)
			}
			anim.Events[i] = AnimationEvent{Time: t, Name: re.Name, Int: int32(re.Int), Float: re.Float, String: re.String}
		}
	}

	if ra.Duration != nil {
		if *ra.Duration < 0 {
			return nil, loaderr.Errorf(loaderr.Path("animations", name, "duration"), "use a duration of 0 or more seconds, or remove it to end at the last keyframe", "animation %q has negative duration %v", name, *ra.Duration)
		}
		if !(*ra.Duration <= MaxSeconds) {
			return nil, loaderr.Errorf(loaderr.Path("animations", name, "duration"), fmt.Sprintf("use a duration of at most %d seconds", MaxSeconds), "skeletal: animation %q duration %v is not a number of seconds in [0, %d]", name, *ra.Duration, MaxSeconds)
		}
		anim.Duration = secondsToDuration(*ra.Duration)
	} else {
		anim.Duration = maxTime
	}
	return anim, nil
}

func decodeTime[T any](sec float64, idx int, prev []T, getTime func(T) time.Duration) (time.Duration, error) {
	if !(sec >= 0 && sec <= MaxSeconds) {
		return 0, fmt.Errorf("keyframe %d has invalid time %v", idx, sec)
	}
	t := secondsToDuration(sec)
	if idx > 0 && t < getTime(prev[idx-1]) {
		return 0, fmt.Errorf("keyframe %d time %v precedes previous keyframe %v", idx, t, getTime(prev[idx-1]))
	}
	return t, nil
}

func decodeCurve(name string, bezier []float32) (CurveType, [4]float32, error) {
	if name != "bezier" && len(bezier) > 0 {
		return 0, [4]float32{}, fmt.Errorf("bezier control points given for a %q curve", name)
	}
	switch name {
	case "", "linear":
		return CurveLinear, [4]float32{}, nil
	case "stepped":
		return CurveStepped, [4]float32{}, nil
	case "bezier":
		if len(bezier) != 4 {
			return 0, [4]float32{}, fmt.Errorf("bezier curve needs 4 numbers, got %d", len(bezier))
		}
		if err := checkFinite(bezier...); err != nil {
			return 0, [4]float32{}, fmt.Errorf("bezier: %w", err)
		}
		if bezier[0] < 0 || bezier[0] > 1 || bezier[2] < 0 || bezier[2] > 1 {
			return 0, [4]float32{}, fmt.Errorf("bezier x control points (%v, %v) must lie in [0, 1]", bezier[0], bezier[2])
		}
		return CurveBezier, [4]float32{bezier[0], bezier[1], bezier[2], bezier[3]}, nil
	default:
		return 0, [4]float32{}, fmt.Errorf("unknown curve %q", name)
	}
}

func secondsToDuration(sec float64) time.Duration {
	return time.Duration(math.Round(sec * float64(time.Second)))
}

// checkFinite reports the first NaN or infinite value, which YAML can spell as .nan and .inf.
func checkFinite(vs ...float32) error {
	for _, v := range vs {
		if math.IsNaN(float64(v)) || math.IsInf(float64(v), 0) {
			return fmt.Errorf("number %v is not finite", v)
		}
	}
	return nil
}

func defaultFloat32(p *float32, fallback float32) float32 {
	if p == nil {
		return fallback
	}
	return *p
}

func parseHexColor(s string) (core.Color, error) {
	if len(s) != 7 && len(s) != 9 || s[0] != '#' {
		return 0, fmt.Errorf("invalid color %q: expected #rrggbb or #rrggbbaa", s)
	}
	var vals [4]byte
	vals[3] = 0xff
	pairs := (len(s) - 1) / 2
	for i := range pairs {
		hi, ok1 := hexNibble(s[1+i*2])
		lo, ok2 := hexNibble(s[2+i*2])
		if !ok1 || !ok2 {
			return 0, fmt.Errorf("invalid color %q: expected #rrggbb or #rrggbbaa", s)
		}
		vals[i] = hi<<4 | lo
	}
	return core.Color(uint32(vals[0])<<24 | uint32(vals[1])<<16 | uint32(vals[2])<<8 | uint32(vals[3])), nil
}

func hexNibble(b byte) (byte, bool) {
	switch {
	case b >= '0' && b <= '9':
		return b - '0', true
	case b >= 'a' && b <= 'f':
		return b - 'a' + 10, true
	case b >= 'A' && b <= 'F':
		return b - 'A' + 10, true
	default:
		return 0, false
	}
}

func formatHexColor(c core.Color) string {
	const digits = "0123456789abcdef"
	v := uint32(c)
	if v&0xff == 0xff {
		var buf [7]byte
		buf[0] = '#'
		for i := range 6 {
			buf[1+i] = digits[(v>>uint((7-i)*4))&0xf]
		}
		return string(buf[:])
	}
	var buf [9]byte
	buf[0] = '#'
	for i := range 8 {
		buf[1+i] = digits[(v>>uint((7-i)*4))&0xf]
	}
	return string(buf[:])
}

func parseSlotBlend(s string) (core.CompositeOp, error) {
	switch s {
	case "", "normal":
		return core.CompositeSourceOver, nil
	case "additive":
		return core.CompositeLighter, nil
	case "multiply":
		return core.CompositeMultiply, nil
	case "screen":
		return core.CompositeScreen, nil
	default:
		return core.CompositeSourceOver, fmt.Errorf("unknown slot blend mode %q", s)
	}
}

func formatSlotBlend(op core.CompositeOp) (string, error) {
	switch op {
	case core.CompositeSourceOver:
		return "", nil
	case core.CompositeLighter:
		return "additive", nil
	case core.CompositeMultiply:
		return "multiply", nil
	case core.CompositeScreen:
		return "screen", nil
	default:
		return "", fmt.Errorf("unsupported slot blend mode %v", op)
	}
}

const (
	fixMix            = "use a mix weight from 0 to 1"
	fixConstraintKind = `use kind "two_bone_ik", "chain_ik", "aim", "transform", "path" or "spring" with its matching block`
	fixAngleLimits    = "provide finite minAngle and maxAngle with minAngle <= maxAngle"
)

func decodeConstraint(idx int, rc rawConstraint) (ConstraintData, error) {
	at := loaderr.Path("constraints", idx)
	if rc.Name == "" {
		return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "name"), `give the constraint a unique "name"`, "constraint %d has no name", idx)
	}
	mix := defaultFloat32(rc.Mix, 1)
	if !(mix >= 0 && mix <= 1) {
		return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "mix"), fixMix, "constraint %q mix %v out of range [0, 1]", rc.Name, mix)
	}

	present := 0
	if rc.TwoBoneIK != nil {
		present++
	}
	if rc.ChainIK != nil {
		present++
	}
	if rc.Aim != nil {
		present++
	}
	if rc.Transform != nil {
		present++
	}
	if rc.Path != nil {
		present++
	}
	if rc.Spring != nil {
		present++
	}
	if present != 1 {
		return ConstraintData{}, loaderr.Errorf(at, fixConstraintKind, "constraint %q must define exactly one constraint payload block", rc.Name)
	}

	switch ConstraintKind(rc.Kind) {
	case ConstraintTwoBoneIK:
		if rc.TwoBoneIK == nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "kind"), fixConstraintKind, "constraint %q kind %q requires a twoBoneIK block", rc.Name, rc.Kind)
		}
		r := rc.TwoBoneIK
		bend, err := decodeBendDirection(r.Bend)
		if err != nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "twoBoneIK", "bend"), `use bend "clockwise" or "counterclockwise"`, "constraint %q: %w", rc.Name, err)
		}
		return ConstraintData{
			TwoBoneIK: &TwoBoneIK{
				Name:       rc.Name,
				Root:       r.Root,
				Mid:        r.Mid,
				Tip:        r.Tip,
				TargetBone: r.TargetBone,
				Bend:       bend,
				Mix:        mix,
				Stretch:    r.Stretch,
				MaxStretch: r.MaxStretch,
				Softness:   r.Softness,
			},
		}, nil

	case ConstraintChainIK:
		if rc.ChainIK == nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "kind"), fixConstraintKind, "constraint %q kind %q requires a chainIK block", rc.Name, rc.Kind)
		}
		r := rc.ChainIK
		solver, err := decodeIKSolver(r.Solver)
		if err != nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "chainIK", "solver"), `use solver "fabrik" or "ccd"`, "constraint %q: %w", rc.Name, err)
		}
		var limits []BoneAngleLimit
		if len(r.Limits) > 0 {
			limits = make([]BoneAngleLimit, len(r.Limits))
			for j, rl := range r.Limits {
				limits[j] = BoneAngleLimit(rl)
			}
		}
		return ConstraintData{
			ChainIK: &ChainIK{
				Name:       rc.Name,
				Root:       r.Root,
				Tip:        r.Tip,
				TargetBone: r.TargetBone,
				Solver:     solver,
				Iterations: r.Iterations,
				Tolerance:  r.Tolerance,
				Mix:        mix,
				Limits:     limits,
			},
		}, nil

	case ConstraintAim:
		if rc.Aim == nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "kind"), fixConstraintKind, "constraint %q kind %q requires an aim block", rc.Name, rc.Kind)
		}
		r := rc.Aim
		return ConstraintData{
			Aim: &AimConstraint{
				Name:       rc.Name,
				Bone:       r.Bone,
				TargetBone: r.TargetBone,
				AxisX:      r.AxisX,
				AxisY:      r.AxisY,
				MinAngle:   r.MinAngle,
				MaxAngle:   r.MaxAngle,
				Mix:        mix,
			},
		}, nil

	case ConstraintTransform:
		if rc.Transform == nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "kind"), fixConstraintKind, "constraint %q kind %q requires a transform block", rc.Name, rc.Kind)
		}
		r := rc.Transform
		return ConstraintData{
			Transform: &TransformConstraint{
				Name:           rc.Name,
				Bone:           r.Bone,
				TargetBone:     r.TargetBone,
				OffsetX:        r.OffsetX,
				OffsetY:        r.OffsetY,
				OffsetRotation: r.OffsetRotation,
				OffsetScaleX:   r.OffsetScaleX,
				OffsetScaleY:   r.OffsetScaleY,
				TranslateMix:   defaultFloat32(r.TranslateMix, 1),
				RotateMix:      defaultFloat32(r.RotateMix, 1),
				ScaleMix:       defaultFloat32(r.ScaleMix, 1),
				Mix:            mix,
			},
		}, nil

	case ConstraintPath:
		if rc.Path == nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "kind"), fixConstraintKind, "constraint %q kind %q requires a path block", rc.Name, rc.Kind)
		}
		r := rc.Path
		var bones []string
		if len(r.Bones) > 0 {
			bones = slices.Clone(r.Bones)
		}
		var pts []float32
		if len(r.Points) > 0 {
			pts = slices.Clone(r.Points)
		}
		return ConstraintData{
			Path: &PathConstraint{
				Name:           rc.Name,
				Bones:          bones,
				Points:         pts,
				Closed:         r.Closed,
				Smooth:         r.Smooth,
				WorldSpace:     r.WorldSpace,
				Position:       r.Position,
				Spacing:        r.Spacing,
				OffsetRotation: r.OffsetRotation,
				TranslateMix:   defaultFloat32(r.TranslateMix, 1),
				RotateMix:      defaultFloat32(r.RotateMix, 1),
				Mix:            mix,
			},
		}, nil

	case ConstraintSpring:
		if rc.Spring == nil {
			return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "kind"), fixConstraintKind, "constraint %q kind %q requires a spring block", rc.Name, rc.Kind)
		}
		r := rc.Spring
		return ConstraintData{
			Spring: &SpringBone{
				Name:      rc.Name,
				Bone:      r.Bone,
				AxisX:     r.AxisX,
				AxisY:     r.AxisY,
				Length:    r.Length,
				Stiffness: defaultFloat32(r.Stiffness, defaultSpringStiffness),
				Damping:   defaultFloat32(r.Damping, defaultSpringDamping),
				GravityX:  r.GravityX,
				GravityY:  r.GravityY,
				Inertia:   defaultFloat32(r.Inertia, defaultSpringInertia),
				MinAngle:  r.MinAngle,
				MaxAngle:  r.MaxAngle,
				Mix:       mix,
			},
		}, nil

	default:
		return ConstraintData{}, loaderr.Errorf(loaderr.Join(at, "kind"), fixConstraintKind, "constraint %q has unknown kind %q", rc.Name, rc.Kind)
	}
}

func decodeBendDirection(s string) (BendDirection, error) {
	switch s {
	case "", "clockwise":
		return Clockwise, nil
	case "counterclockwise":
		return CounterClockwise, nil
	default:
		return 0, fmt.Errorf("unknown bend direction %q", s)
	}
}

func decodeIKSolver(s string) (IKSolver, error) {
	switch s {
	case "", "fabrik":
		return FABRIK, nil
	case "ccd":
		return CCD, nil
	default:
		return 0, fmt.Errorf("unknown IK solver %q", s)
	}
}

func (sd *SkeletonData) compileConstraints() error {
	if len(sd.Constraints) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(sd.Constraints))
	for i, c := range sd.Constraints {
		at := loaderr.Path("constraints", i)
		kind := c.Kind()
		if kind == "" {
			return loaderr.Errorf(at, fixConstraintKind, "constraint %d must set exactly one constraint type", i)
		}
		name := c.Name()
		if name == "" {
			return loaderr.Errorf(loaderr.Join(at, "name"), `give the constraint a unique "name"`, "constraint %d has no name", i)
		}
		if _, dup := seen[name]; dup {
			return loaderr.Errorf(loaderr.Join(at, "name"), "rename one of the constraints; constraint names are unique in a rig", "duplicate constraint %q", name)
		}
		seen[name] = struct{}{}

		mix := c.Mix()
		if !(mix >= 0 && mix <= 1) {
			return loaderr.Errorf(loaderr.Join(at, "mix"), fixMix, "constraint %q mix %v out of range [0, 1]", name, mix)
		}

		switch kind {
		case ConstraintTwoBoneIK:
			ik := c.TwoBoneIK
			sub := loaderr.Join(at, "twoBoneIK")
			rIdx, ok := sd.boneIndex[ik.Root]
			if !ok {
				return loaderr.Errorf(loaderr.Join(sub, "root"), "name a bone defined in bones", "constraint %q references unknown root bone %q", name, ik.Root)
			}
			mIdx, ok := sd.boneIndex[ik.Mid]
			if !ok {
				return loaderr.Errorf(loaderr.Join(sub, "mid"), "name a bone defined in bones", "constraint %q references unknown mid bone %q", name, ik.Mid)
			}
			if _, ok := boneChain(sd, rIdx, mIdx); !ok {
				return loaderr.Errorf(loaderr.Join(sub, "mid"), "choose a mid bone that is a descendant of root", "constraint %q mid bone %q is not a descendant of %q", name, ik.Mid, ik.Root)
			}
			if ik.Tip != "" {
				tIdx, ok := sd.boneIndex[ik.Tip]
				if !ok {
					return loaderr.Errorf(loaderr.Join(sub, "tip"), "name a bone defined in bones", "constraint %q references unknown tip bone %q", name, ik.Tip)
				}
				if _, ok := boneChain(sd, mIdx, tIdx); !ok {
					return loaderr.Errorf(loaderr.Join(sub, "tip"), "choose a tip bone that is a descendant of mid", "constraint %q tip bone %q is not a descendant of %q", name, ik.Tip, ik.Mid)
				}
			} else if sd.Bones[mIdx].Length <= 0 {
				return loaderr.Errorf(loaderr.Join(sub, "tip"), "specify a tip bone or give the mid bone a positive length", "constraint %q has no tip bone and mid bone %q has non-positive length", name, ik.Mid)
			}
			if ik.TargetBone != "" {
				if _, ok := sd.boneIndex[ik.TargetBone]; !ok {
					return loaderr.Errorf(loaderr.Join(sub, "targetBone"), "name a bone defined in bones", "constraint %q references unknown targetBone %q", name, ik.TargetBone)
				}
			}
			if ik.Bend != Clockwise && ik.Bend != CounterClockwise {
				return loaderr.Errorf(loaderr.Join(sub, "bend"), `use bend "clockwise" or "counterclockwise"`, "constraint %q has invalid bend direction %d", name, ik.Bend)
			}
			if !finite(ik.Softness) || ik.Softness < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "softness"), "use a finite non-negative softness", "constraint %q softness %v must be finite and >= 0", name, ik.Softness)
			}
			if !finite(ik.MaxStretch) || ik.MaxStretch < 0 || (ik.MaxStretch > 0 && ik.MaxStretch < 1) {
				return loaderr.Errorf(loaderr.Join(sub, "maxStretch"), "use 0 (uncapped) or a finite value >= 1", "constraint %q maxStretch %v must be 0 or >= 1", name, ik.MaxStretch)
			}

		case ConstraintChainIK:
			ch := c.ChainIK
			sub := loaderr.Join(at, "chainIK")
			rIdx, ok := sd.boneIndex[ch.Root]
			if !ok {
				return loaderr.Errorf(loaderr.Join(sub, "root"), "name a bone defined in bones", "constraint %q references unknown root bone %q", name, ch.Root)
			}
			tIdx, ok := sd.boneIndex[ch.Tip]
			if !ok {
				return loaderr.Errorf(loaderr.Join(sub, "tip"), "name a bone defined in bones", "constraint %q references unknown tip bone %q", name, ch.Tip)
			}
			chain, ok := boneChain(sd, rIdx, tIdx)
			if !ok {
				return loaderr.Errorf(loaderr.Join(sub, "tip"), "choose a tip bone that is a descendant of root", "constraint %q tip bone %q is not a descendant of %q", name, ch.Tip, ch.Root)
			}
			if ch.TargetBone != "" {
				if _, ok := sd.boneIndex[ch.TargetBone]; !ok {
					return loaderr.Errorf(loaderr.Join(sub, "targetBone"), "name a bone defined in bones", "constraint %q references unknown targetBone %q", name, ch.TargetBone)
				}
			}
			if ch.Solver != FABRIK && ch.Solver != CCD {
				return loaderr.Errorf(loaderr.Join(sub, "solver"), `use solver "fabrik" or "ccd"`, "constraint %q has invalid solver %d", name, ch.Solver)
			}
			if ch.Iterations < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "iterations"), "use 0 (default) or a positive iteration count", "constraint %q iterations %d must be >= 0", name, ch.Iterations)
			}
			if !finite(ch.Tolerance) || ch.Tolerance < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "tolerance"), "use 0 (default) or a finite positive tolerance", "constraint %q tolerance %v must be finite and >= 0", name, ch.Tolerance)
			}
			inChain := make(map[int]bool, len(chain)-1)
			for _, ci := range chain[:len(chain)-1] {
				inChain[ci] = true
			}
			seenLim := make(map[string]bool, len(ch.Limits))
			for j, lim := range ch.Limits {
				lat := loaderr.Join(sub, "limits", j)
				bi, ok := sd.boneIndex[lim.Bone]
				if !ok {
					return loaderr.Errorf(loaderr.Join(lat, "bone"), "name a bone in the chain", "constraint %q limit %d references unknown bone %q", name, j, lim.Bone)
				}
				if !inChain[bi] {
					if bi == tIdx {
						return loaderr.Errorf(loaderr.Join(lat, "bone"), "name a rotating bone on the chain (tip is the unrotated end effector)", "constraint %q limit bone %q cannot target tip bone %q", name, lim.Bone, ch.Tip)
					}
					return loaderr.Errorf(loaderr.Join(lat, "bone"), "name a bone on the root-to-tip chain", "constraint %q limit bone %q is not in chain %q..%q", name, lim.Bone, ch.Root, ch.Tip)
				}
				if seenLim[lim.Bone] {
					return loaderr.Errorf(loaderr.Join(lat, "bone"), "give each bone in limits at most one entry", "constraint %q has duplicate limit for bone %q", name, lim.Bone)
				}
				seenLim[lim.Bone] = true
				if !finite(lim.MinAngle) || !finite(lim.MaxAngle) || lim.MinAngle > lim.MaxAngle {
					return loaderr.Errorf(lat, fixAngleLimits, "constraint %q limit for %q has invalid angle range [%v, %v]", name, lim.Bone, lim.MinAngle, lim.MaxAngle)
				}
			}

		case ConstraintAim:
			a := c.Aim
			sub := loaderr.Join(at, "aim")
			if _, ok := sd.boneIndex[a.Bone]; !ok {
				return loaderr.Errorf(loaderr.Join(sub, "bone"), "name a bone defined in bones", "constraint %q references unknown bone %q", name, a.Bone)
			}
			if a.TargetBone != "" {
				if _, ok := sd.boneIndex[a.TargetBone]; !ok {
					return loaderr.Errorf(loaderr.Join(sub, "targetBone"), "name a bone defined in bones", "constraint %q references unknown targetBone %q", name, a.TargetBone)
				}
			}
			if err := checkFinite(a.AxisX, a.AxisY); err != nil {
				return loaderr.Errorf(sub, fixFinite, "constraint %q aim axis: %w", name, err)
			}
			if !finite(a.MinAngle) || !finite(a.MaxAngle) || a.MinAngle > a.MaxAngle {
				return loaderr.Errorf(sub, fixAngleLimits, "constraint %q aim angle range [%v, %v] is invalid", name, a.MinAngle, a.MaxAngle)
			}

		case ConstraintTransform:
			tc := c.Transform
			sub := loaderr.Join(at, "transform")
			if _, ok := sd.boneIndex[tc.Bone]; !ok {
				return loaderr.Errorf(loaderr.Join(sub, "bone"), "name a bone defined in bones", "constraint %q references unknown bone %q", name, tc.Bone)
			}
			if tc.TargetBone != "" {
				if _, ok := sd.boneIndex[tc.TargetBone]; !ok {
					return loaderr.Errorf(loaderr.Join(sub, "targetBone"), "name a bone defined in bones", "constraint %q references unknown targetBone %q", name, tc.TargetBone)
				}
			}
			if err := checkFinite(tc.OffsetX, tc.OffsetY, tc.OffsetRotation, tc.OffsetScaleX, tc.OffsetScaleY); err != nil {
				return loaderr.Errorf(sub, fixFinite, "constraint %q transform offset: %w", name, err)
			}
			if !(tc.TranslateMix >= 0 && tc.TranslateMix <= 1) {
				return loaderr.Errorf(loaderr.Join(sub, "translateMix"), fixMix, "constraint %q translateMix %v out of range [0, 1]", name, tc.TranslateMix)
			}
			if !(tc.RotateMix >= 0 && tc.RotateMix <= 1) {
				return loaderr.Errorf(loaderr.Join(sub, "rotateMix"), fixMix, "constraint %q rotateMix %v out of range [0, 1]", name, tc.RotateMix)
			}
			if !(tc.ScaleMix >= 0 && tc.ScaleMix <= 1) {
				return loaderr.Errorf(loaderr.Join(sub, "scaleMix"), fixMix, "constraint %q scaleMix %v out of range [0, 1]", name, tc.ScaleMix)
			}

		case ConstraintPath:
			pc := c.Path
			sub := loaderr.Join(at, "path")
			if len(pc.Bones) == 0 {
				return loaderr.Errorf(loaderr.Join(sub, "bones"), "list at least one bone defined in bones", "constraint %q path has no bones", name)
			}
			seenBone := make(map[string]bool, len(pc.Bones))
			for _, bName := range pc.Bones {
				if _, ok := sd.boneIndex[bName]; !ok {
					return loaderr.Errorf(loaderr.Join(sub, "bones"), "name bones defined in bones", "constraint %q path references unknown bone %q", name, bName)
				}
				if seenBone[bName] {
					return loaderr.Errorf(loaderr.Join(sub, "bones"), "list each bone at most once in a path constraint", "constraint %q path lists duplicate bone %q", name, bName)
				}
				seenBone[bName] = true
			}
			if len(pc.Points) != 0 && (len(pc.Points) < 4 || len(pc.Points)%2 != 0) {
				return loaderr.Errorf(loaderr.Join(sub, "points"), "provide at least two x/y point pairs (4 or more even floats) or omit points for a runtime curve", "constraint %q path has invalid points length %d", name, len(pc.Points))
			}
			if err := checkFinite(pc.Points...); err != nil {
				return loaderr.Errorf(loaderr.Join(sub, "points"), fixFinite, "constraint %q path points: %w", name, err)
			}
			if err := checkFinite(pc.Position, pc.OffsetRotation); err != nil {
				return loaderr.Errorf(sub, fixFinite, "constraint %q path: %w", name, err)
			}
			if !finite(pc.Spacing) || pc.Spacing < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "spacing"), "use 0 (bone lengths) or a finite positive spacing", "constraint %q path spacing %v must be finite and >= 0", name, pc.Spacing)
			}
			if !(pc.TranslateMix >= 0 && pc.TranslateMix <= 1) {
				return loaderr.Errorf(loaderr.Join(sub, "translateMix"), fixMix, "constraint %q translateMix %v out of range [0, 1]", name, pc.TranslateMix)
			}
			if !(pc.RotateMix >= 0 && pc.RotateMix <= 1) {
				return loaderr.Errorf(loaderr.Join(sub, "rotateMix"), fixMix, "constraint %q rotateMix %v out of range [0, 1]", name, pc.RotateMix)
			}

		case ConstraintSpring:
			sb := c.Spring
			sub := loaderr.Join(at, "spring")
			if _, ok := sd.boneIndex[sb.Bone]; !ok {
				return loaderr.Errorf(loaderr.Join(sub, "bone"), "name a bone defined in bones", "constraint %q references unknown bone %q", name, sb.Bone)
			}
			if err := checkFinite(sb.AxisX, sb.AxisY, sb.GravityX, sb.GravityY); err != nil {
				return loaderr.Errorf(sub, fixFinite, "constraint %q spring: %w", name, err)
			}
			if !finite(sb.Length) || sb.Length < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "length"), "use 0 (auto) or a finite positive lever length", "constraint %q spring length %v must be finite and >= 0", name, sb.Length)
			}
			if !finite(sb.Stiffness) || sb.Stiffness < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "stiffness"), "use a finite stiffness >= 0", "constraint %q spring stiffness %v must be finite and >= 0", name, sb.Stiffness)
			}
			if !finite(sb.Damping) || sb.Damping < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "damping"), "use a finite damping >= 0", "constraint %q spring damping %v must be finite and >= 0", name, sb.Damping)
			}
			if !finite(sb.Inertia) || sb.Inertia < 0 {
				return loaderr.Errorf(loaderr.Join(sub, "inertia"), "use a finite inertia >= 0", "constraint %q spring inertia %v must be finite and >= 0", name, sb.Inertia)
			}
			if !finite(sb.MinAngle) || !finite(sb.MaxAngle) || sb.MinAngle > sb.MaxAngle {
				return loaderr.Errorf(sub, fixAngleLimits, "constraint %q spring angle range [%v, %v] is invalid", name, sb.MinAngle, sb.MaxAngle)
			}
		}
	}
	return nil
}
