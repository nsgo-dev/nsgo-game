package sceneformat

import (
	"errors"
	"fmt"
	"math"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/physics3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"go.yaml.in/yaml/v3"
)

const (
	// DefaultRagdoll3DMass is the default total mass (in kilograms) of a ragdoll3d hierarchy when mass is unset or 0.
	DefaultRagdoll3DMass = 60.0
	// DefaultRagdoll3DRadius is the default bone capsule radius (in meters) of a ragdoll3d hierarchy when radius is unset or 0.
	DefaultRagdoll3DRadius = 0.08
	// DefaultRagdoll3DLeafLength is the default bone length (in meters) for leaf bones matching physics3d.BuildRagdoll.
	DefaultRagdoll3DLeafLength = 0.25
)

// RagdollBoneInfo describes one scene object included as a bone in a RagdollSkeleton.
type RagdollBoneInfo struct {
	// ObjectID is the scene object ID of this bone.
	ObjectID string
	// ParentIndex is the parent bone index in RagdollSkeleton.Bones, or -1 for the root bone.
	ParentIndex int
	// Joint is the physics3d.SkeletonJoint definition generated for this bone.
	Joint physics3d.SkeletonJoint
	// Group is the optional partial-body simulation group name authored on ragdollBone3d.group.
	Group string
	// Mode is the resolved per-bone RagdollMode (inheriting RagdollSkeleton.Mode when ragdollBone3d.mode is omitted or "inherit").
	Mode physics3d.RagdollMode
	// HasModeOverride is true when ragdollBone3d.mode explicitly selected a mode other than "inherit".
	HasModeOverride bool
}

// RagdollSkeleton is the resolved bone hierarchy and physics3d.SkeletonJoint list built from a ragdoll3d object tree.
type RagdollSkeleton struct {
	// RootID is the object ID of the root bone carrying ragdoll3d.
	RootID string
	// RootPos is the root bone's world-space position.
	RootPos physics3d.Vec3
	// RootRot is the root bone's world-space orientation quaternion.
	RootRot physics3d.Quat
	// Bones lists every included bone in depth-first document order (root at index 0).
	Bones []RagdollBoneInfo
	// Joints is the parallel slice of physics3d.SkeletonJoint values passed to physics3d.BuildRagdoll.
	Joints []physics3d.SkeletonJoint
	// Layer is the resolved 3D collision layer bitmask from ragdoll3d.layer.
	Layer physics3d.LayerMask
	// Mask is the resolved 3D collision mask bitmask from ragdoll3d.mask.
	Mask physics3d.LayerMask
	// Mode is the resolved initial RagdollMode from ragdoll3d.mode (defaults to physics3d.RagdollDynamic).
	Mode physics3d.RagdollMode
	// DriveStiffness is the default active-ragdoll angular PD stiffness (N*m/rad) from ragdoll3d.driveStiffness (0 uses physics3d default).
	DriveStiffness float32
	// DriveDamping is the default active-ragdoll angular PD damping (N*m*s/rad) from ragdoll3d.driveDamping (0 uses physics3d default).
	DriveDamping float32
	// DriveMaxTorque is the default active-ragdoll max drive torque (N*m) from ragdoll3d.driveMaxTorque (0 means unlimited).
	DriveMaxTorque float32
}

// Spawn creates a physics3d.Ragdoll in world from s, applying s.Layer, s.Mask,
// active-ragdoll drive defaults, root Mode, and any per-bone Mode overrides.
func (s *RagdollSkeleton) Spawn(world *physics3d.World) *physics3d.Ragdoll {
	if s == nil || world == nil {
		return nil
	}
	rd := physics3d.BuildRagdoll(world, s.Joints, s.RootPos, s.RootRot)
	if s.Layer != 0 || s.Mask != 0 {
		for _, b := range rd.Bodies {
			if b == nil {
				continue
			}
			if s.Layer != 0 {
				b.Layer = s.Layer
			}
			if s.Mask != 0 {
				b.Mask = s.Mask
			}
		}
	}
	if s.DriveStiffness > 0 {
		rd.DriveStiffness = s.DriveStiffness
	}
	if s.DriveDamping > 0 {
		rd.DriveDamping = s.DriveDamping
	}
	if s.DriveMaxTorque > 0 {
		rd.DriveMaxTorque = s.DriveMaxTorque
	}
	if len(s.Bones) == len(rd.Bodies) {
		rd.Mode = s.Mode
		for i, bi := range s.Bones {
			rd.SetBoneMode(i, bi.Mode)
		}
	} else {
		rd.SetMode(s.Mode)
		for i, bi := range s.Bones {
			if bi.HasModeOverride {
				rd.SetBoneMode(i, bi.Mode)
			}
		}
	}
	return rd
}

func parseRagdollMode(s string) physics3d.RagdollMode {
	switch s {
	case "kinematic":
		return physics3d.RagdollKinematic
	case "blended":
		return physics3d.RagdollBlended
	case "active":
		return physics3d.RagdollActive
	default:
		return physics3d.RagdollDynamic
	}
}

// RagdollDiagnostic reports one structural or component validation problem found in a scene's ragdoll3d / ragdollBone3d declarations.
type RagdollDiagnostic struct {
	// Line and Column are the 1-based YAML source location, or 0 when unavailable.
	Line, Column int
	// Object is the ID of the offending scene object.
	Object string
	// Field is the dot/index field path inside the scene document.
	Field string
	// Message describes the validation error.
	Message string
}

// uniformScale3D reports whether s scales every axis by the same amount, within float32 rounding,
// using the same tolerance as cutscene ik tracks.
func uniformScale3D(s math3d.Vec3) bool {
	const tol = 1e-4
	near := func(a, b float32) bool {
		d := math.Abs(float64(a - b))
		return d <= tol*math.Max(1, math.Max(math.Abs(float64(a)), math.Abs(float64(b))))
	}
	return near(s.X, s.Y) && near(s.Y, s.Z)
}

// BuildRagdollSkeleton resolves the ragdoll3d component on root and walks root and its non-excluded
// descendants in document order to build a physics3d.SkeletonJoint slice for physics3d.BuildRagdoll.
//
// When worldTransform is non-nil, it supplies each bone's current world-space transform (for example
// from live scene3d.Node transforms at clip start). When nil or returning false for an ID, world
// transforms are composed from ObjectLocalTransform3D starting at root.
func BuildRagdollSkeleton(
	root *ObjectDoc,
	worldTransform func(id string) (math3d.Transform, bool),
	layers *PhysicsLayerTable,
) (*RagdollSkeleton, error) {
	if root == nil {
		return nil, errors.New("sceneformat: ragdoll3d root object is nil")
	}
	rawRagdoll, ok := root.Components[Ragdoll3DComponentName]
	if !ok {
		return nil, &ComponentError{
			Object:    root.ID,
			Component: Ragdoll3DComponentName,
			Msg:       "object has no ragdoll3d component",
		}
	}
	ragResolved, err := resolvePhysicsComponent(root.ID, Ragdoll3DComponentName, rawRagdoll)
	if err != nil {
		return nil, err
	}
	layerMask, maskBits, err := resolveLayerMask3D(root.ID, Ragdoll3DComponentName, ragResolved, layers)
	if err != nil {
		return nil, err
	}

	totalMass := float32(ragResolved["mass"].(float64))
	if totalMass <= 0 {
		totalMass = DefaultRagdoll3DMass
	}
	defaultRadius := float32(ragResolved["radius"].(float64))
	if defaultRadius <= 0 {
		defaultRadius = DefaultRagdoll3DRadius
	}
	defaultSwing := float32(ragResolved["swingLimit"].(float64))
	defaultTwist := float32(ragResolved["twistLimit"].(float64))
	defaultMode := parseRagdollMode(ragResolved["mode"].(string))
	defaultDriveStiffness := float32(ragResolved["driveStiffness"].(float64))
	defaultDriveDamping := float32(ragResolved["driveDamping"].(float64))
	defaultDriveMaxTorque := float32(ragResolved["driveMaxTorque"].(float64))

	type rawBone struct {
		obj             *ObjectDoc
		parentIdx       int
		worldPos        physics3d.Vec3
		worldRot        physics3d.Quat
		radius          float32
		lengthOver      float32
		massOver        float32
		swingLimit      float32
		twistLimit      float32
		hingeAxis       physics3d.Vec3
		driveStiffness  float32
		driveDamping    float32
		driveMaxTorque  float32
		group           string
		mode            physics3d.RagdollMode
		hasModeOverride bool
		firstChildIdx   int
	}

	var bones []rawBone
	seenIDs := make(map[string]bool)
	var walkErr error

	var walk func(o *ObjectDoc, parentIdx int, parentWorld math3d.Transform)
	walk = func(o *ObjectDoc, parentIdx int, parentWorld math3d.Transform) {
		if walkErr != nil {
			return
		}
		var boneResolved map[string]any
		var rawBoneMap map[string]any
		if rawBone, hasBone := o.Components[RagdollBone3DComponentName]; hasBone {
			res, err := resolvePhysicsComponent(o.ID, RagdollBone3DComponentName, rawBone)
			if err != nil {
				walkErr = err
				return
			}
			boneResolved = res
			rawBoneMap, _ = rawBone.(map[string]any)
			if boneResolved["exclude"].(bool) {
				if parentIdx < 0 {
					walkErr = &ComponentError{
						Object:    o.ID,
						Component: RagdollBone3DComponentName,
						Field:     "exclude",
						Msg:       "ragdoll root cannot exclude itself",
					}
				}
				return
			}
		}

		if o.ID != "" {
			if seenIDs[o.ID] {
				walkErr = fmt.Errorf("sceneformat: ragdoll hierarchy has duplicate bone id %q", o.ID)
				return
			}
			seenIDs[o.ID] = true
		}

		local := ObjectLocalTransform3D(o)
		if !uniformScale3D(local.Scale) {
			walkErr = fmt.Errorf("sceneformat: ragdoll bone %q has non-uniform scale [%g, %g, %g]; every ragdoll bone must scale every axis alike", o.ID, local.Scale.X, local.Scale.Y, local.Scale.Z)
			return
		}
		if local.Scale.X == 0 || local.Scale.Y == 0 || local.Scale.Z == 0 {
			walkErr = fmt.Errorf("sceneformat: ragdoll bone %q has zero scale [%g, %g, %g]; ragdoll bone scale must be non-zero", o.ID, local.Scale.X, local.Scale.Y, local.Scale.Z)
			return
		}

		wt := parentWorld.Mul(local)
		if worldTransform != nil {
			if live, ok := worldTransform(o.ID); ok {
				if !uniformScale3D(live.Scale) {
					walkErr = fmt.Errorf("sceneformat: ragdoll bone %q has non-uniform scale [%g, %g, %g]; every ragdoll bone must scale every axis alike", o.ID, live.Scale.X, live.Scale.Y, live.Scale.Z)
					return
				}
				if live.Scale.X == 0 || live.Scale.Y == 0 || live.Scale.Z == 0 {
					walkErr = fmt.Errorf("sceneformat: ragdoll bone %q has zero scale [%g, %g, %g]; ragdoll bone scale must be non-zero", o.ID, live.Scale.X, live.Scale.Y, live.Scale.Z)
					return
				}
				wt = live
			}
		}
		if !isFinite64(float64(wt.Pos.X)) || !isFinite64(float64(wt.Pos.Y)) || !isFinite64(float64(wt.Pos.Z)) ||
			!isFinite64(float64(wt.Rot.X)) || !isFinite64(float64(wt.Rot.Y)) || !isFinite64(float64(wt.Rot.Z)) || !isFinite64(float64(wt.Rot.W)) {
			walkErr = fmt.Errorf("sceneformat: ragdoll bone %q has non-finite transform", o.ID)
			return
		}

		radius := defaultRadius
		swingLimit := defaultSwing
		twistLimit := defaultTwist
		// Keep SkeletonJoint per-bone drive fields at 0 when unset on ragdollBone3d
		// so RagdollSkeleton.Spawn can apply ragdoll3d defaults via Ragdoll.Drive*
		// and runtime edits to Ragdoll.Drive* propagate to non-overridden bones.
		var driveStiffness, driveDamping, driveMaxTorque float32
		mode := defaultMode
		hasModeOverride := false
		var group string
		var lengthOver, massOver float32
		var hingeAxis physics3d.Vec3
		if boneResolved != nil {
			if r := float32(boneResolved["radius"].(float64)); r > 0 {
				radius = r
			}
			if l := float32(boneResolved["length"].(float64)); l > 0 {
				lengthOver = l
			}
			if m := float32(boneResolved["mass"].(float64)); m > 0 {
				massOver = m
			}
			if hasKey(rawBoneMap, "swingLimit") {
				swingLimit = float32(boneResolved["swingLimit"].(float64))
			}
			if hasKey(rawBoneMap, "twistLimit") {
				twistLimit = float32(boneResolved["twistLimit"].(float64))
			}
			if ha, ok := boneResolved["hingeAxis"].([3]float64); ok {
				hingeAxis = physics3d.Vec3{X: float32(ha[0]), Y: float32(ha[1]), Z: float32(ha[2])}
			}
			if ds := float32(boneResolved["driveStiffness"].(float64)); ds > 0 {
				driveStiffness = ds
			}
			if dd := float32(boneResolved["driveDamping"].(float64)); dd > 0 {
				driveDamping = dd
			}
			if dm := float32(boneResolved["driveMaxTorque"].(float64)); dm > 0 {
				driveMaxTorque = dm
			}
			if g := boneResolved["group"].(string); g != "" {
				group = g
			}
			if ms := boneResolved["mode"].(string); ms != "" && ms != "inherit" {
				mode = parseRagdollMode(ms)
				hasModeOverride = true
			}
		}

		idx := len(bones)
		if parentIdx >= 0 && bones[parentIdx].firstChildIdx < 0 {
			bones[parentIdx].firstChildIdx = idx
		}
		wRot := physics3d.Quat{X: wt.Rot.X, Y: wt.Rot.Y, Z: wt.Rot.Z, W: wt.Rot.W}.Norm()
		if wRot.LenSq() == 0 {
			wRot = physics3d.QuatIdentity()
		}
		bones = append(bones, rawBone{
			obj:             o,
			parentIdx:       parentIdx,
			worldPos:        physics3d.Vec3{X: wt.Pos.X, Y: wt.Pos.Y, Z: wt.Pos.Z},
			worldRot:        wRot,
			radius:          radius,
			lengthOver:      lengthOver,
			massOver:        massOver,
			swingLimit:      swingLimit,
			twistLimit:      twistLimit,
			hingeAxis:       hingeAxis,
			driveStiffness:  driveStiffness,
			driveDamping:    driveDamping,
			driveMaxTorque:  driveMaxTorque,
			group:           group,
			mode:            mode,
			hasModeOverride: hasModeOverride,
			firstChildIdx:   -1,
		})

		for ci := range o.Children {
			walk(&o.Children[ci], idx, wt)
			if walkErr != nil {
				return
			}
		}
	}

	walk(root, -1, math3d.TransformIdentity())
	if walkErr != nil {
		return nil, walkErr
	}

	n := len(bones)
	joints := make([]physics3d.SkeletonJoint, n)
	lengths := make([]float32, n)
	var totalLen, remLen, overrideMassSum float32

	for i := range n {
		b := &bones[i]
		var localPos physics3d.Vec3
		localRot := physics3d.QuatIdentity()
		if b.parentIdx >= 0 {
			p := &bones[b.parentIdx]
			pInv := p.worldRot.Conjugate()
			localPos = pInv.RotateVec(b.worldPos.Sub(p.worldPos))
			localRot = pInv.Mul(b.worldRot).Norm()
		}
		joints[i] = physics3d.SkeletonJoint{
			Name:           b.obj.ID,
			Parent:         b.parentIdx,
			LocalPos:       localPos,
			LocalRot:       localRot,
			Radius:         b.radius,
			SwingLimit:     b.swingLimit,
			TwistLimit:     b.twistLimit,
			HingeAxis:      b.hingeAxis,
			DriveStiffness: b.driveStiffness,
			DriveDamping:   b.driveDamping,
			DriveMaxTorque: b.driveMaxTorque,
			Group:          b.group,
		}
	}

	for i := range n {
		b := &bones[i]
		length := b.lengthOver
		if length <= 0 {
			if b.firstChildIdx >= 0 {
				if d := joints[b.firstChildIdx].LocalPos.Len(); d > 1e-3 {
					length = d
				}
			}
			if length <= 0 {
				length = DefaultRagdoll3DLeafLength
			}
		}
		lengths[i] = length
		joints[i].Length = length
		totalLen += length
		if b.massOver > 0 {
			overrideMassSum += b.massOver
		} else {
			remLen += length
		}
	}

	remMass := totalMass - overrideMassSum
	for i := range n {
		b := &bones[i]
		var m float32
		if b.massOver > 0 {
			m = b.massOver
		} else if remMass > 0 && remLen > 0 {
			m = remMass * (lengths[i] / remLen)
		} else if totalLen > 0 {
			m = totalMass * (lengths[i] / totalLen)
		} else {
			m = totalMass / float32(n)
		}
		if m < 1e-3 {
			m = 1e-3
		}
		joints[i].Mass = m
	}

	info := make([]RagdollBoneInfo, n)
	for i := range n {
		info[i] = RagdollBoneInfo{
			ObjectID:        bones[i].obj.ID,
			ParentIndex:     bones[i].parentIdx,
			Joint:           joints[i],
			Group:           bones[i].group,
			Mode:            bones[i].mode,
			HasModeOverride: bones[i].hasModeOverride,
		}
	}

	return &RagdollSkeleton{
		RootID:         root.ID,
		RootPos:        bones[0].worldPos,
		RootRot:        bones[0].worldRot,
		Bones:          info,
		Joints:         joints,
		Layer:          layerMask,
		Mask:           maskBits,
		Mode:           defaultMode,
		DriveStiffness: defaultDriveStiffness,
		DriveDamping:   defaultDriveDamping,
		DriveMaxTorque: defaultDriveMaxTorque,
	}, nil
}

// ValidateRagdoll3D checks ragdoll3d and ragdollBone3d component schemas, bone uniform scale, and
// ragdoll hierarchy membership across every object in doc.
func ValidateRagdoll3D(doc *SceneDoc) error {
	if doc == nil {
		return nil
	}
	diags := CheckRagdoll3DNodes(nil, doc, true)
	if len(diags) == 0 {
		return nil
	}
	d := diags[0]
	return &loaderr.Error{
		Line:    d.Line,
		Column:  d.Column,
		Field:   d.Field,
		Problem: d.Message,
	}
}

// CheckRagdoll3DNodes walks doc alongside its optional YAML AST root and returns every ragdoll3d /
// ragdollBone3d problem with exact 1-based line, column, object ID, and field path:
//   - invalid ragdoll3d / ragdollBone3d component fields (when checkFields is true);
//   - ragdollBone3d placed outside a ragdoll3d hierarchy;
//   - ragdollBone3d with exclude: true on a ragdoll root;
//   - any included ragdoll bone with non-uniform scale.
func CheckRagdoll3DNodes(root *yaml.Node, doc *SceneDoc, checkFields bool) []RagdollDiagnostic {
	if doc == nil {
		return nil
	}
	var layersNode *yaml.Node
	if root != nil {
		n := resolveAlias(root)
		if n != nil && n.Kind == yaml.DocumentNode && len(n.Content) > 0 {
			n = resolveAlias(n.Content[0])
		}
		if n != nil && n.Kind == yaml.MappingNode {
			layersNode = mappingValue(n, "layers")
		}
	}

	var diags []RagdollDiagnostic
	physReg := getBuiltinPhysicsReg()

	var walkObjects func(seq *yaml.Node, objs []ObjectDoc, base string, inRagdoll bool)
	walkObjects = func(seq *yaml.Node, objs []ObjectDoc, base string, inRagdoll bool) {
		for oi := range objs {
			o := &objs[oi]
			op := loaderr.Join(base, oi)
			var on *yaml.Node
			if seq != nil && seq.Kind == yaml.SequenceNode && oi < len(seq.Content) {
				on = resolveAlias(seq.Content[oi])
			}
			var compsNode *yaml.Node
			if on != nil && on.Kind == yaml.MappingNode {
				compsNode = mappingValue(on, "components")
			}

			rawRagdoll, hasRagdoll := o.Components[Ragdoll3DComponentName]
			rawBone, hasBone := o.Components[RagdollBone3DComponentName]

			if checkFields && hasRagdoll {
				if err := checkSingleComponentNode(compsNode, o, Ragdoll3DComponentName, rawRagdoll, physReg); err != nil {
					diags = append(diags, diagnosticFromComponentError(err, op, Ragdoll3DComponentName))
				}
			}

			boneExcluded := false
			if hasBone {
				if checkFields {
					if err := checkSingleComponentNode(compsNode, o, RagdollBone3DComponentName, rawBone, physReg); err != nil {
						diags = append(diags, diagnosticFromComponentError(err, op, RagdollBone3DComponentName))
					}
				}
				if rawMap, ok := rawBone.(map[string]any); ok {
					if res, err := physReg.Resolve(RagdollBone3DComponentName, rawMap); err == nil {
						boneExcluded = res["exclude"].(bool)
						if g, _ := res["group"].(string); g != "" && !ValidGroupName(g) {
							line, col := yamlComponentFieldPos(compsNode, on, RagdollBone3DComponentName, "group")
							diags = append(diags, RagdollDiagnostic{
								Line:    line,
								Column:  col,
								Object:  o.ID,
								Field:   loaderr.Join(op, "components", RagdollBone3DComponentName, "group"),
								Message: fmt.Sprintf("sceneformat: object %q component %q field %q: invalid ragdoll group name %q (must start with an ASCII letter or '_' and contain only letters, digits, '_' or '-')", o.ID, RagdollBone3DComponentName, "group", g),
							})
						}
					}
				}
				if !inRagdoll && !hasRagdoll {
					line, col := yamlComponentKeyPos(compsNode, on, RagdollBone3DComponentName)
					diags = append(diags, RagdollDiagnostic{
						Line:    line,
						Column:  col,
						Object:  o.ID,
						Field:   loaderr.Join(op, "components", RagdollBone3DComponentName),
						Message: fmt.Sprintf("sceneformat: object %q component %q: ragdollBone3d must be inside a ragdoll3d hierarchy", o.ID, RagdollBone3DComponentName),
					})
				} else if hasRagdoll && boneExcluded {
					line, col := yamlComponentFieldPos(compsNode, on, RagdollBone3DComponentName, "exclude")
					diags = append(diags, RagdollDiagnostic{
						Line:    line,
						Column:  col,
						Object:  o.ID,
						Field:   loaderr.Join(op, "components", RagdollBone3DComponentName, "exclude"),
						Message: fmt.Sprintf("sceneformat: object %q component %q field %q: ragdoll root cannot exclude itself", o.ID, RagdollBone3DComponentName, "exclude"),
					})
				}
			}

			hereInRagdoll := inRagdoll || hasRagdoll
			if hereInRagdoll && boneExcluded && !hasRagdoll {
				// Excluded subtrees are omitted from the ragdoll skeleton, so their scale is unconstrained.
				continue
			}

			if hereInRagdoll {
				scale := math3d.Vec3{X: o.EffectiveScaleX(), Y: o.EffectiveScaleY(), Z: o.EffectiveScaleZ()}
				if !uniformScale3D(scale) {
					scaleKey, line, col := yamlScalePos(on)
					field := op
					if scaleKey != "" {
						field = loaderr.Join(op, scaleKey)
					}
					diags = append(diags, RagdollDiagnostic{
						Line:    line,
						Column:  col,
						Object:  o.ID,
						Field:   field,
						Message: fmt.Sprintf("sceneformat: object %q: ragdoll bone has non-uniform scale [%g, %g, %g]; every ragdoll bone must scale every axis alike", o.ID, scale.X, scale.Y, scale.Z),
					})
				}
			}

			var childrenNode *yaml.Node
			if on != nil && on.Kind == yaml.MappingNode {
				childrenNode = mappingValue(on, "children")
			}
			walkObjects(childrenNode, o.Children, loaderr.Join(op, "children"), hereInRagdoll)
		}
	}

	for li := range doc.Layers {
		var objSeq *yaml.Node
		if layersNode != nil && layersNode.Kind == yaml.SequenceNode && li < len(layersNode.Content) {
			objSeq = mappingValue(resolveAlias(layersNode.Content[li]), "objects")
		}
		walkObjects(objSeq, doc.Layers[li].Objects, loaderr.Path("layers", li, "objects"), false)
	}
	return diags
}

func checkSingleComponentNode(compsNode *yaml.Node, o *ObjectDoc, compName string, raw any, reg *ComponentRegistry) error {
	if compsNode != nil && compsNode.Kind == yaml.MappingNode {
		t := reg.lookup(compName)
		if t == nil {
			return nil
		}
		for i := 0; i+1 < len(compsNode.Content); i += 2 {
			k, v := compsNode.Content[i], compsNode.Content[i+1]
			if k.Tag == "!!merge" || k.Value != compName {
				continue
			}
			fields, ok := raw.(map[string]any)
			vn := resolveAlias(v)
			if !ok || vn.Kind != yaml.MappingNode {
				return &ComponentError{Line: v.Line, Column: v.Column, Object: o.ID, Component: compName, Msg: fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw))}
			}
			sawMerge := false
			for j := 0; j+1 < len(vn.Content); j += 2 {
				fk, fv := vn.Content[j], vn.Content[j+1]
				if fk.Tag == "!!merge" {
					sawMerge = true
					continue
				}
				f, ok := t.Field(fk.Value)
				if !ok {
					return &ComponentError{Line: fk.Line, Column: fk.Column, Object: o.ID, Component: compName, Field: fk.Value, Msg: unknownFieldMsg(t, fk.Value)}
				}
				if _, msg := f.check(fields[fk.Value]); msg != "" {
					return &ComponentError{Line: fv.Line, Column: fv.Column, Object: o.ID, Component: compName, Field: fk.Value, Msg: msg}
				}
			}
			if !sawMerge {
				return nil
			}
			break
		}
	}
	if err := reg.CheckComponent(compName, raw); err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = o.ID
		}
		return err
	}
	return nil
}

func diagnosticFromComponentError(err error, objPath, compName string) RagdollDiagnostic {
	if ce, ok := errors.AsType[*ComponentError](err); ok {
		field := loaderr.Join(objPath, "components", compName)
		if ce.Field != "" {
			field = loaderr.Join(field, ce.Field)
		}
		e := *ce
		e.File, e.Line, e.Column = "", 0, 0
		return RagdollDiagnostic{
			Line:    ce.Line,
			Column:  ce.Column,
			Object:  ce.Object,
			Field:   field,
			Message: e.Error(),
		}
	}
	return RagdollDiagnostic{
		Field:   loaderr.Join(objPath, "components", compName),
		Message: err.Error(),
	}
}

func yamlComponentKeyPos(compsNode, objNode *yaml.Node, compName string) (line, col int) {
	if compsNode != nil && compsNode.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(compsNode.Content); i += 2 {
			k := compsNode.Content[i]
			if k.Tag != "!!merge" && k.Value == compName {
				return k.Line, k.Column
			}
		}
	}
	if objNode != nil {
		return objNode.Line, objNode.Column
	}
	return 0, 0
}

func yamlComponentFieldPos(compsNode, objNode *yaml.Node, compName, fieldName string) (line, col int) {
	if compsNode != nil && compsNode.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(compsNode.Content); i += 2 {
			k, v := compsNode.Content[i], resolveAlias(compsNode.Content[i+1])
			if k.Tag == "!!merge" || k.Value != compName {
				continue
			}
			if v != nil && v.Kind == yaml.MappingNode {
				for j := 0; j+1 < len(v.Content); j += 2 {
					fk, fv := v.Content[j], resolveAlias(v.Content[j+1])
					if fk.Tag != "!!merge" && fk.Value == fieldName {
						if fv != nil && fv.Line == fk.Line && fv.Column > 0 {
							return fv.Line, fv.Column
						}
						return fk.Line, fk.Column
					}
				}
			}
			return k.Line, k.Column
		}
	}
	if objNode != nil {
		return objNode.Line, objNode.Column
	}
	return 0, 0
}

func yamlScalePos(objNode *yaml.Node) (key string, line, col int) {
	if objNode == nil || objNode.Kind != yaml.MappingNode {
		return "", 0, 0
	}
	for _, k := range []string{"scaleX", "scaleY", "scaleZ"} {
		for i := 0; i+1 < len(objNode.Content); i += 2 {
			kn, vn := objNode.Content[i], resolveAlias(objNode.Content[i+1])
			if kn.Tag != "!!merge" && kn.Value == k {
				if vn != nil && vn.Line == kn.Line && vn.Column > 0 {
					return k, vn.Line, vn.Column
				}
				return k, kn.Line, kn.Column
			}
		}
	}
	return "", objNode.Line, objNode.Column
}

// StaticColliders3DOptions configures AddStaticColliders3D and AddStaticObjectCollider3D.
type StaticColliders3DOptions struct {
	// Layers resolves named collision layers on static collider3d/body3d components when non-nil.
	Layers *PhysicsLayerTable
	// Resolver optionally loads glTF models, terrains, and shared .physics.yaml materials for convex, trimesh, or heightfield colliders.
	Resolver AssetResolver
	// WorldTransform, when non-nil, overrides an object's world transform (for example from a built scene3d.Node).
	WorldTransform func(id string) (math3d.Transform, bool)
}

// AddStaticColliders3D adds every static, non-trigger 3D collider in doc (objects with collider3d whose
// body3d is "static" or absent) to world using the same shape construction code as BuildPhysics.
func AddStaticColliders3D(world *physics3d.World, doc *SceneDoc, opts StaticColliders3DOptions) error {
	if world == nil || doc == nil {
		return nil
	}
	cache := newPhysics3DAssetCache(opts.Resolver)
	matCache := make(map[string]*resource.PhysicsMaterial)
	for li := range doc.Layers {
		if err := addStaticColliders3DObjects(world, doc.Layers[li].Objects, math3d.TransformIdentity(), opts, cache, matCache); err != nil {
			return err
		}
	}
	return nil
}

func addStaticColliders3DObjects(
	world *physics3d.World,
	objs []ObjectDoc,
	parentWorld math3d.Transform,
	opts StaticColliders3DOptions,
	cache *physics3DAssetCache,
	matCache map[string]*resource.PhysicsMaterial,
) error {
	for oi := range objs {
		o := &objs[oi]
		wt := parentWorld.Mul(ObjectLocalTransform3D(o))
		if opts.WorldTransform != nil {
			if live, ok := opts.WorldTransform(o.ID); ok {
				wt = live
			}
		}
		if err := addStaticObjectCollider3D(world, o, wt, opts.Layers, opts.Resolver, cache, matCache); err != nil {
			return err
		}
		if err := addStaticColliders3DObjects(world, o.Children, wt, opts, cache, matCache); err != nil {
			return err
		}
	}
	return nil
}

// AddStaticObjectCollider3D adds object o's static collider3d (when present, non-trigger, and with
// body3d either absent or kind: static) to world at worldXform using the same shape code as BuildPhysics.
func AddStaticObjectCollider3D(world *physics3d.World, o *ObjectDoc, worldXform math3d.Transform, opts StaticColliders3DOptions) error {
	if world == nil || o == nil {
		return nil
	}
	return addStaticObjectCollider3D(world, o, worldXform, opts.Layers, opts.Resolver, newPhysics3DAssetCache(opts.Resolver), make(map[string]*resource.PhysicsMaterial))
}

func addStaticObjectCollider3D(
	world *physics3d.World,
	o *ObjectDoc,
	worldXform math3d.Transform,
	layers *PhysicsLayerTable,
	resolver AssetResolver,
	assetCache *physics3DAssetCache,
	matCache map[string]*resource.PhysicsMaterial,
) error {
	rawCol, hasCol := o.Components[Collider3DComponentName]
	if !hasCol {
		return nil
	}
	colResolved, err := resolvePhysicsComponent(o.ID, Collider3DComponentName, rawCol)
	if err != nil {
		return err
	}
	if colResolved["isTrigger"].(bool) {
		return nil
	}

	rawBody, hasBody := o.Components[Body3DComponentName]
	var bodyResolved map[string]any
	var rawBodyMap map[string]any
	if hasBody {
		bodyResolved, err = resolvePhysicsComponent(o.ID, Body3DComponentName, rawBody)
		if err != nil {
			return err
		}
		rawBodyMap, _ = rawBody.(map[string]any)
		if bodyResolved["kind"].(string) != "static" {
			return nil
		}
	} else {
		bodyResolved, _ = getBuiltinPhysicsReg().Resolve(Body3DComponentName, map[string]any{"kind": "static"})
	}

	var physMat *resource.PhysicsMaterial
	matPath, err := body3DMaterialPath(o.ID, bodyResolved)
	if err != nil {
		return err
	}
	if matPath != "" {
		if pm, ok := matCache[matPath]; ok {
			physMat = pm
		} else if mr, ok := resolver.(PhysicsMaterialResolver); ok {
			pm, err := mr.PhysicsMaterial(matPath)
			if err != nil {
				return fmt.Errorf("sceneformat: object %q component %q: %w", o.ID, Body3DComponentName, err)
			}
			matCache[matPath] = pm
			physMat = pm
		}
	}

	layerMask, maskBits, err := resolveBodyAndColliderLayerMask3D(o.ID, colResolved, bodyResolved, layers)
	if err != nil {
		return err
	}

	sx := float32(math.Abs(float64(worldXform.Scale.X)))
	sy := float32(math.Abs(float64(worldXform.Scale.Y)))
	sz := float32(math.Abs(float64(worldXform.Scale.Z)))
	if sx == 0 {
		sx = 1
	}
	if sy == 0 {
		sy = 1
	}
	if sz == 0 {
		sz = 1
	}

	shapeKind := colResolved["shape"].(string)
	if shapeKind == "trimesh" || shapeKind == "heightfield" {
		friction := float32(bodyResolved["friction"].(float64))
		restitution := float32(bodyResolved["restitution"].(float64))
		if physMat != nil {
			if !hasKey(rawBodyMap, "friction") && physMat.Friction != nil {
				friction = *physMat.Friction
			}
			if !hasKey(rawBodyMap, "restitution") && physMat.Restitution != nil {
				restitution = *physMat.Restitution
			}
		}
		if shapeKind == "trimesh" {
			tm, err := buildTriMesh3D(o, Collider3DComponentName, colResolved, worldXform, assetCache)
			if err != nil {
				return err
			}
			tm.Layer = layerMask
			tm.Mask = maskBits
			tm.Friction = friction
			tm.Restitution = restitution
			tm.SurfaceVel, tm.SurfaceAngularVel = body3DSurfaceVel(bodyResolved)
			world.AddTriMesh(tm)
			return nil
		}
		hf, err := buildHeightfield3D(o, Collider3DComponentName, colResolved, worldXform, assetCache)
		if err != nil {
			return err
		}
		hf.Layer = layerMask
		hf.Mask = maskBits
		hf.Friction = friction
		hf.Restitution = restitution
		world.AddHeightfield(hf)
		return nil
	}

	shape, err := buildShape3D(o, Collider3DComponentName, colResolved, sx, sy, sz, assetCache)
	if err != nil {
		return err
	}
	pos := physics3d.Vec3{X: worldXform.Pos.X, Y: worldXform.Pos.Y, Z: worldXform.Pos.Z}
	rot := physics3d.Quat{X: worldXform.Rot.X, Y: worldXform.Rot.Y, Z: worldXform.Rot.Z, W: worldXform.Rot.W}
	b := physics3d.NewStaticBody(shape, pos)
	b.Tag = o.ID
	b.Rot = rot
	b.Layer = layerMask
	b.Mask = maskBits
	if physMat != nil {
		physMat.ApplyTo3D(&b)
	}
	applyBody3DMaterialFields(&b, bodyResolved, rawBodyMap, physMat != nil)
	b.SurfaceVel, b.SurfaceAngularVel = body3DSurfaceVel(bodyResolved)
	world.AddBody(b)
	return nil
}
