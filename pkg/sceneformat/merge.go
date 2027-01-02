package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"

	"go.yaml.in/yaml/v3"
)

// MergeResult is the outcome of a three-way scene merge.
type MergeResult struct {
	// Doc is the merged scene document. When len(Conflicts) == 0, Doc passes
	// Validate and can be written directly with Encode. When len(Conflicts) > 0,
	// Doc holds the best-effort merged scene (preferring ours on conflicted
	// fields) for tools such as an editor conflict resolver.
	Doc *SceneDoc
	// Merged lists items joined cleanly by identity from one or both sides,
	// sorted deterministically.
	Merged []MergedItem
	// Conflicts lists every conflict encountered, sorted deterministically.
	// Empty on a clean merge.
	Conflicts []MergeConflict
}

// HasConflicts reports whether the merge encountered any conflicts.
func (r *MergeResult) HasConflicts() bool {
	return r != nil && len(r.Conflicts) > 0
}

// ConflictDoc returns a versioned ConflictDoc for scenePath when r has
// conflicts, or nil when the merge is clean.
func (r *MergeResult) ConflictDoc(scenePath string) *ConflictDoc {
	if !r.HasConflicts() {
		return nil
	}
	return normalizeConflictDoc(&ConflictDoc{
		Version:   ConflictVersion,
		Path:      scenePath,
		Merged:    r.Merged,
		Conflicts: r.Conflicts,
	})
}

// Merge performs an identity-based three-way merge of base, ours and theirs.
//
// Layers are matched by name, objects by id anywhere in the scene tree
// (including across reparenting and layer moves), tilemaps and overrides by
// key, and connections by (from, event, to, handler). Fields are merged one by
// one so edits to different objects or different fields on the same object
// combine cleanly.
//
// base may be nil for an add/add merge where both branches created the scene
// independently. ours and theirs must be non-nil valid SceneDoc values (and
// base, if non-nil, must be valid). The schema version merges monotonically to
// the highest version across base, ours and theirs (never below base) rather
// than conflicting when two branches upgrade independently. The combined result
// is validated with Validate; a merged document that fails validation is
// reported as a ConflictValidation conflict.
func Merge(base, ours, theirs *SceneDoc) (*MergeResult, error) {
	if ours == nil {
		return nil, errors.New("sceneformat: merge: ours scene is nil")
	}
	if theirs == nil {
		return nil, errors.New("sceneformat: merge: theirs scene is nil")
	}
	if base != nil {
		if err := Validate(base); err != nil {
			return nil, fmt.Errorf("sceneformat: merge: invalid base scene: %w", err)
		}
	}
	if err := Validate(ours); err != nil {
		return nil, fmt.Errorf("sceneformat: merge: invalid ours scene: %w", err)
	}
	if err := Validate(theirs); err != nil {
		return nil, fmt.Errorf("sceneformat: merge: invalid theirs scene: %w", err)
	}

	m := &sceneMerger{
		hasBase: base != nil,
		base:    base,
		ours:    ours,
		theirs:  theirs,
	}
	if m.base == nil {
		m.base = &SceneDoc{}
	}
	return m.run(), nil
}

type sceneMerger struct {
	hasBase bool
	base    *SceneDoc
	ours    *SceneDoc
	theirs  *SceneDoc

	merged    []MergedItem
	conflicts []MergeConflict
}

func (m *sceneMerger) addMerged(scope, target, side, action string) {
	m.merged = append(m.merged, MergedItem{
		Scope:  scope,
		Target: target,
		Side:   side,
		Action: action,
	})
}

func (m *sceneMerger) addConflict(c MergeConflict) {
	if !m.hasBase && c.Kind == ConflictField && c.Base == nil {
		c.Kind = ConflictAddAdd
	}
	m.conflicts = append(m.conflicts, c)
}

func (m *sceneMerger) run() *MergeResult {
	out := &SceneDoc{}

	// 1. Top-level scene fields.
	sceneSide := sideTracker{}
	out.Version = mergeVersion(&sceneSide, m.base.Version, m.ours.Version, m.theirs.Version)
	out.UID = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "uid", m.base.UID, m.ours.UID, m.theirs.UID)
	out.Inherits = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "inherits", m.base.Inherits, m.ours.Inherits, m.theirs.Inherits)
	out.Name = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "name", m.base.Name, m.ours.Name, m.theirs.Name)
	out.NavMesh = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "navMesh", m.base.NavMesh, m.ours.NavMesh, m.theirs.NavMesh)
	out.Lightmaps = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "lightmaps", m.base.Lightmaps, m.ours.Lightmaps, m.theirs.Lightmaps)
	out.VirtualWidth = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "virtualWidth", m.base.VirtualWidth, m.ours.VirtualWidth, m.theirs.VirtualWidth)
	out.VirtualHeight = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "virtualHeight", m.base.VirtualHeight, m.ours.VirtualHeight, m.theirs.VirtualHeight)
	out.BackgroundColor = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "backgroundColor", m.base.BackgroundColor, m.ours.BackgroundColor, m.theirs.BackgroundColor)
	out.AmbientColor = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "ambientColor", m.base.AmbientColor, m.ours.AmbientColor, m.theirs.AmbientColor)
	out.Lighting2D = m.mergeLighting2D(&sceneSide, m.base.Lighting2D, m.ours.Lighting2D, m.theirs.Lighting2D)
	out.Modulate = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "modulate", m.base.Modulate, m.ours.Modulate, m.theirs.Modulate)
	out.SoundZoneDefaultBus = mergeScalar(m, &sceneSide, conflictCtx{scope: "scene"}, "soundZoneDefaultBus", m.base.SoundZoneDefaultBus, m.ours.SoundZoneDefaultBus, m.theirs.SoundZoneDefaultBus)
	out.Camera = m.mergeCamera(&sceneSide, m.base.Camera, m.ours.Camera, m.theirs.Camera)
	out.Environment = m.mergeEnvironment(&sceneSide, m.base.Environment, m.ours.Environment, m.theirs.Environment)
	out.Render = m.mergeRender(&sceneSide, m.base.Render, m.ours.Render, m.theirs.Render)
	out.Physics3D = m.mergePhysics3D(&sceneSide, m.base.Physics3D, m.ours.Physics3D, m.theirs.Physics3D)
	out.ParameterValues = m.mergeAnyMap(&sceneSide, conflictCtx{scope: "scene"}, "parameterValues", m.base.ParameterValues, m.ours.ParameterValues, m.theirs.ParameterValues)
	out.Parameters = m.mergeSceneParameters(&sceneSide, m.base.Parameters, m.ours.Parameters, m.theirs.Parameters)
	out.Partition = m.mergePartition(&sceneSide, m.base.Partition, m.ours.Partition, m.theirs.Partition)
	out.DataLayers = m.mergeDataLayers(&sceneSide, m.base.DataLayers, m.ours.DataLayers, m.theirs.DataLayers)
	if side := sceneSide.side(); side != "" {
		m.addMerged("scene", "", side, "changed")
	}

	// 2. Top-level maps: tilemaps, layerOverrides, overrides.
	out.Tilemaps = m.mergeTilemapMap(m.base.Tilemaps, m.ours.Tilemaps, m.theirs.Tilemaps)
	out.LayerOverrides = m.mergeLayerOverrides(m.base.LayerOverrides, m.ours.LayerOverrides, m.theirs.LayerOverrides)
	out.Overrides = m.mergeObjectOverrides(nil, conflictCtx{scope: "override"}, "", m.base.Overrides, m.ours.Overrides, m.theirs.Overrides)

	// 3. Layers (matched by Name) and Objects (matched by ID anywhere in the tree).
	out.Layers = m.mergeLayersAndObjects()

	// 4. Connections (matched by from, event, to, handler).
	out.Connections = m.mergeConnections()

	// 5. Validation gate: any merged scene that fails Validate is a conflict.
	if len(m.conflicts) == 0 {
		if err := Validate(out); err != nil {
			field := ""
			var fe *FieldError
			if errors.As(err, &fe) && len(fe.Path) > 0 {
				field = strings.Join(fe.Path, ".")
			}
			m.conflicts = append(m.conflicts, MergeConflict{
				Kind:    ConflictValidation,
				Scope:   "scene",
				Field:   field,
				Message: err.Error(),
			})
		}
	}

	sortMergedItems(m.merged)
	sortConflicts(m.conflicts)

	return &MergeResult{
		Doc:       out,
		Merged:    m.merged,
		Conflicts: m.conflicts,
	}
}

type conflictCtx struct {
	scope  string
	layer  string
	object string
	target string
}

type sideTracker struct {
	ours   bool
	theirs bool
}

func (s *sideTracker) mark(ours, theirs bool) {
	if s == nil {
		return
	}
	if ours {
		s.ours = true
	}
	if theirs {
		s.theirs = true
	}
}

func (s *sideTracker) side() string {
	switch {
	case s.ours && s.theirs:
		return "both"
	case s.ours:
		return "ours"
	case s.theirs:
		return "theirs"
	default:
		return ""
	}
}

// mergeVersion combines schema versions monotonically: it picks the highest
// version across base, ours and theirs (never dropping below base) and never
// emits a field conflict on version itself. Compatibility of the combined
// document at that version is enforced by the post-merge Validate gate.
func (m *sceneMerger) mergeSceneParameters(st *sideTracker, base, ours, theirs []SceneParameter) []SceneParameter {
	eq := func(a, b []SceneParameter) bool {
		return slices.EqualFunc(a, b, func(x, y SceneParameter) bool { return reflect.DeepEqual(x, y) })
	}
	if eq(ours, theirs) {
		if !eq(ours, base) {
			st.mark(true, true)
		}
		return cloneSceneParameters(ours)
	}
	if eq(ours, base) {
		st.mark(false, true)
		return cloneSceneParameters(theirs)
	}
	if eq(theirs, base) {
		st.mark(true, false)
		return cloneSceneParameters(ours)
	}
	var baseVal any
	if m.hasBase {
		baseVal = toYAMLValue(base)
	}
	m.addConflict(MergeConflict{
		Kind:   ConflictField,
		Scope:  "scene",
		Field:  "parameters",
		Base:   baseVal,
		Ours:   toYAMLValue(ours),
		Theirs: toYAMLValue(theirs),
	})
	return cloneSceneParameters(ours)
}

func mergeVersion(st *sideTracker, base, ours, theirs int) int {
	v := max(base, ours, theirs)
	if v != base {
		st.mark(ours > base, theirs > base)
	}
	return v
}

func mergeScalar[T comparable](m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs T) T {
	if ours == theirs {
		if ours != base {
			st.mark(true, true)
		}
		return ours
	}
	if ours == base {
		st.mark(false, true)
		return theirs
	}
	if theirs == base {
		st.mark(true, false)
		return ours
	}
	var baseVal any = base
	if !m.hasBase {
		baseVal = nil
	}
	m.addConflict(MergeConflict{
		Kind:   ConflictField,
		Scope:  ctx.scope,
		Layer:  ctx.layer,
		Object: ctx.object,
		Target: ctx.target,
		Field:  field,
		Base:   toYAMLValue(baseVal),
		Ours:   toYAMLValue(ours),
		Theirs: toYAMLValue(theirs),
	})
	return ours
}

func ptrEqual[T comparable](a, b *T) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func mergePtr[T comparable](m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *T) *T {
	if ptrEqual(ours, theirs) {
		if !ptrEqual(ours, base) {
			st.mark(true, true)
		}
		return clonePtr(ours)
	}
	if ptrEqual(ours, base) {
		st.mark(false, true)
		return clonePtr(theirs)
	}
	if ptrEqual(theirs, base) {
		st.mark(true, false)
		return clonePtr(ours)
	}
	var baseVal any
	if m.hasBase && base != nil {
		baseVal = *base
	}
	var oursVal, theirsVal any
	if ours != nil {
		oursVal = *ours
	}
	if theirs != nil {
		theirsVal = *theirs
	}
	m.addConflict(MergeConflict{
		Kind:   ConflictField,
		Scope:  ctx.scope,
		Layer:  ctx.layer,
		Object: ctx.object,
		Target: ctx.target,
		Field:  field,
		Base:   toYAMLValue(baseVal),
		Ours:   toYAMLValue(oursVal),
		Theirs: toYAMLValue(theirsVal),
	})
	return clonePtr(ours)
}

func linearColorPairEqual(cssA string, linA *[3]float32, cssB string, linB *[3]float32) bool {
	return cssA == cssB && ptrEqual(linA, linB)
}

func linearColorPairValue(css string, lin *[3]float32) any {
	if lin != nil {
		return *lin
	}
	return css
}

// mergeLinearColorPair merges a mutually exclusive (css, linear) color pair as one logical unit
// so cross-representation edits never produce a SceneDoc with both fields set.
func mergeLinearColorPair(
	m *sceneMerger, st *sideTracker, ctx conflictCtx, field string,
	baseCSS string, baseLin *[3]float32,
	oursCSS string, oursLin *[3]float32,
	theirsCSS string, theirsLin *[3]float32,
) (string, *[3]float32) {
	if linearColorPairEqual(oursCSS, oursLin, theirsCSS, theirsLin) {
		if !linearColorPairEqual(oursCSS, oursLin, baseCSS, baseLin) {
			st.mark(true, true)
		}
		return oursCSS, clonePtr(oursLin)
	}
	if linearColorPairEqual(oursCSS, oursLin, baseCSS, baseLin) {
		st.mark(false, true)
		return theirsCSS, clonePtr(theirsLin)
	}
	if linearColorPairEqual(theirsCSS, theirsLin, baseCSS, baseLin) {
		st.mark(true, false)
		return oursCSS, clonePtr(oursLin)
	}
	var baseVal any
	if m.hasBase {
		baseVal = linearColorPairValue(baseCSS, baseLin)
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Target:  ctx.target,
		Field:   field,
		Message: "both sides changed " + field + " differently",
		Base:    toYAMLValue(baseVal),
		Ours:    toYAMLValue(linearColorPairValue(oursCSS, oursLin)),
		Theirs:  toYAMLValue(linearColorPairValue(theirsCSS, theirsLin)),
	})
	return oursCSS, clonePtr(oursLin)
}

func mergeScene3DPtr[T any](m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *T) *T {
	equal := func(a, b *T) bool { return reflect.DeepEqual(a, b) }
	clone := cloneScene3D[T]
	if equal(ours, theirs) {
		if !equal(ours, base) {
			st.mark(true, true)
		}
		return clone(ours)
	}
	if equal(ours, base) {
		st.mark(false, true)
		return clone(theirs)
	}
	if equal(theirs, base) {
		st.mark(true, false)
		return clone(ours)
	}
	var baseVal, oursVal, theirsVal any
	if m.hasBase && base != nil {
		baseVal = *base
	}
	if ours != nil {
		oursVal = *ours
	}
	if theirs != nil {
		theirsVal = *theirs
	}
	m.addConflict(MergeConflict{Kind: ConflictField, Scope: ctx.scope, Layer: ctx.layer, Object: ctx.object, Target: ctx.target, Field: field, Base: toYAMLValue(baseVal), Ours: toYAMLValue(oursVal), Theirs: toYAMLValue(theirsVal)})
	return clone(ours)
}

func (m *sceneMerger) mergeRender(st *sideTracker, base, ours, theirs *RenderDoc) *RenderDoc {
	if renderEqual(ours, theirs) {
		if !renderEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if renderEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if renderEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "render",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &RenderDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &RenderDoc{
		Resolution:  mergePtr(m, st, ctx, "render.resolution", b.Resolution, ours.Resolution, theirs.Resolution),
		PixelAspect: mergePtr(m, st, ctx, "render.pixelAspect", b.PixelAspect, ours.PixelAspect, theirs.PixelAspect),
		FPS:         mergePtr(m, st, ctx, "render.fps", b.FPS, ours.FPS, theirs.FPS),
		FrameRange:  mergePtr(m, st, ctx, "render.frameRange", b.FrameRange, ours.FrameRange, theirs.FrameRange),
	}
}

func (m *sceneMerger) mergePhysics3D(st *sideTracker, base, ours, theirs *Physics3DDoc) *Physics3DDoc {
	if physics3DEqual(ours, theirs) {
		if !physics3DEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if physics3DEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if physics3DEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "physics3d",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &Physics3DDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &Physics3DDoc{
		Gravity:          mergePtr(m, st, ctx, "physics3d.gravity", b.Gravity, ours.Gravity, theirs.Gravity),
		SolverIterations: mergePtr(m, st, ctx, "physics3d.solverIterations", b.SolverIterations, ours.SolverIterations, theirs.SolverIterations),
		Substeps:         mergePtr(m, st, ctx, "physics3d.substeps", b.Substeps, ours.Substeps, theirs.Substeps),
		FixedStep:        mergePtr(m, st, ctx, "physics3d.fixedStep", b.FixedStep, ours.FixedStep, theirs.FixedStep),
	}
}

func (m *sceneMerger) mergeLighting2D(st *sideTracker, base, ours, theirs *Lighting2DDoc) *Lighting2DDoc {
	if lighting2DEqual(ours, theirs) {
		if !lighting2DEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if lighting2DEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if lighting2DEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "lighting2d",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &Lighting2DDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &Lighting2DDoc{
		Mode:           mergeScalar(m, st, ctx, "lighting2d.mode", b.Mode, ours.Mode, theirs.Mode),
		BufferScale:    mergePtr(m, st, ctx, "lighting2d.bufferScale", b.BufferScale, ours.BufferScale, theirs.BufferScale),
		LightComposite: mergeScalar(m, st, ctx, "lighting2d.lightComposite", b.LightComposite, ours.LightComposite, theirs.LightComposite),
	}
}

func (m *sceneMerger) mergeCamera(st *sideTracker, base, ours, theirs *CameraDoc) *CameraDoc {
	if cameraEqual(ours, theirs) {
		if !cameraEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneCamera(ours)
	}
	if cameraEqual(ours, base) {
		st.mark(false, true)
		return cloneCamera(theirs)
	}
	if cameraEqual(theirs, base) {
		st.mark(true, false)
		return cloneCamera(ours)
	}
	// Both changed camera.
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "camera",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneCamera(ours)
	}
	// Both non-nil (base may be nil if both added a camera): merge field by field.
	b := base
	if b == nil {
		b = &CameraDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	out := &CameraDoc{
		X:        mergeScalar(m, st, ctx, "camera.x", b.X, ours.X, theirs.X),
		Y:        mergeScalar(m, st, ctx, "camera.y", b.Y, ours.Y, theirs.Y),
		Zoom:     mergePtr(m, st, ctx, "camera.zoom", b.Zoom, ours.Zoom, theirs.Zoom),
		Rotation: mergeScalar(m, st, ctx, "camera.rotation", b.Rotation, ours.Rotation, theirs.Rotation),
		Bounds:   m.mergeBounds(st, b.Bounds, ours.Bounds, theirs.Bounds),
		Follow:   m.mergeCameraFollow(st, b.Follow, ours.Follow, theirs.Follow),
		Shake:    m.mergeCameraShake(st, b.Shake, ours.Shake, theirs.Shake),
	}
	return out
}

func (m *sceneMerger) mergeCameraFollow(st *sideTracker, base, ours, theirs *CameraFollowDoc) *CameraFollowDoc {
	if cameraFollowEqual(ours, theirs) {
		if !cameraFollowEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if cameraFollowEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if cameraFollowEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "camera.follow",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &CameraFollowDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &CameraFollowDoc{
		OffsetX:        mergeScalar(m, st, ctx, "camera.follow.offsetX", b.OffsetX, ours.OffsetX, theirs.OffsetX),
		OffsetY:        mergeScalar(m, st, ctx, "camera.follow.offsetY", b.OffsetY, ours.OffsetY, theirs.OffsetY),
		DeadZone:       m.mergeCameraDeadZone(st, b.DeadZone, ours.DeadZone, theirs.DeadZone),
		LookAheadX:     mergeScalar(m, st, ctx, "camera.follow.lookAheadX", b.LookAheadX, ours.LookAheadX, theirs.LookAheadX),
		LookAheadY:     mergeScalar(m, st, ctx, "camera.follow.lookAheadY", b.LookAheadY, ours.LookAheadY, theirs.LookAheadY),
		MaxLookAhead:   mergeScalar(m, st, ctx, "camera.follow.maxLookAhead", b.MaxLookAhead, ours.MaxLookAhead, theirs.MaxLookAhead),
		PositionSpeed:  mergeScalar(m, st, ctx, "camera.follow.positionSpeed", b.PositionSpeed, ours.PositionSpeed, theirs.PositionSpeed),
		RotationSpeed:  mergeScalar(m, st, ctx, "camera.follow.rotationSpeed", b.RotationSpeed, ours.RotationSpeed, theirs.RotationSpeed),
		ZoomSpeed:      mergeScalar(m, st, ctx, "camera.follow.zoomSpeed", b.ZoomSpeed, ours.ZoomSpeed, theirs.ZoomSpeed),
		LimitSpeed:     mergeScalar(m, st, ctx, "camera.follow.limitSpeed", b.LimitSpeed, ours.LimitSpeed, theirs.LimitSpeed),
		FollowRotation: mergeScalar(m, st, ctx, "camera.follow.followRotation", b.FollowRotation, ours.FollowRotation, theirs.FollowRotation),
	}
}

func (m *sceneMerger) mergeCameraDeadZone(st *sideTracker, base, ours, theirs *CameraDeadZoneDoc) *CameraDeadZoneDoc {
	if cameraDeadZoneEqual(ours, theirs) {
		if !cameraDeadZoneEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if cameraDeadZoneEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if cameraDeadZoneEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "camera.follow.deadZone",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &CameraDeadZoneDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &CameraDeadZoneDoc{
		Left:   mergeScalar(m, st, ctx, "camera.follow.deadZone.left", b.Left, ours.Left, theirs.Left),
		Right:  mergeScalar(m, st, ctx, "camera.follow.deadZone.right", b.Right, ours.Right, theirs.Right),
		Top:    mergeScalar(m, st, ctx, "camera.follow.deadZone.top", b.Top, ours.Top, theirs.Top),
		Bottom: mergeScalar(m, st, ctx, "camera.follow.deadZone.bottom", b.Bottom, ours.Bottom, theirs.Bottom),
	}
}

func (m *sceneMerger) mergeCameraShake(st *sideTracker, base, ours, theirs *CameraShakeDoc) *CameraShakeDoc {
	if cameraShakeEqual(ours, theirs) {
		if !cameraShakeEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if cameraShakeEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if cameraShakeEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "camera.shake",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &CameraShakeDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &CameraShakeDoc{
		MaxOffset: mergeScalar(m, st, ctx, "camera.shake.maxOffset", b.MaxOffset, ours.MaxOffset, theirs.MaxOffset),
		MaxRoll:   mergeScalar(m, st, ctx, "camera.shake.maxRoll", b.MaxRoll, ours.MaxRoll, theirs.MaxRoll),
		Frequency: mergeScalar(m, st, ctx, "camera.shake.frequency", b.Frequency, ours.Frequency, theirs.Frequency),
		Decay:     mergeScalar(m, st, ctx, "camera.shake.decay", b.Decay, ours.Decay, theirs.Decay),
		Seed:      mergeScalar(m, st, ctx, "camera.shake.seed", b.Seed, ours.Seed, theirs.Seed),
	}
}

func (m *sceneMerger) mergeBounds(st *sideTracker, base, ours, theirs *BoundsDoc) *BoundsDoc {
	if boundsEqual(ours, theirs) {
		if !boundsEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneBounds(ours)
	}
	if boundsEqual(ours, base) {
		st.mark(false, true)
		return cloneBounds(theirs)
	}
	if boundsEqual(theirs, base) {
		st.mark(true, false)
		return cloneBounds(ours)
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "camera.bounds",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneBounds(ours)
	}
	b := base
	if b == nil {
		b = &BoundsDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &BoundsDoc{
		X:      mergeScalar(m, st, ctx, "camera.bounds.x", b.X, ours.X, theirs.X),
		Y:      mergeScalar(m, st, ctx, "camera.bounds.y", b.Y, ours.Y, theirs.Y),
		Width:  mergeScalar(m, st, ctx, "camera.bounds.width", b.Width, ours.Width, theirs.Width),
		Height: mergeScalar(m, st, ctx, "camera.bounds.height", b.Height, ours.Height, theirs.Height),
	}
}

func (m *sceneMerger) mergeEnvironment(st *sideTracker, base, ours, theirs *EnvironmentDoc) *EnvironmentDoc {
	if environmentEqual(ours, theirs) {
		if !environmentEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if environmentEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if environmentEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &EnvironmentDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &EnvironmentDoc{
		Sky:                  m.mergeSky(st, b.Sky, ours.Sky, theirs.Sky),
		AmbientColor:         mergeScalar(m, st, ctx, "environment.ambientColor", b.AmbientColor, ours.AmbientColor, theirs.AmbientColor),
		AmbientIntensity:     mergePtr(m, st, ctx, "environment.ambientIntensity", b.AmbientIntensity, ours.AmbientIntensity, theirs.AmbientIntensity),
		Hemisphere:           m.mergeHemisphere(st, b.Hemisphere, ours.Hemisphere, theirs.Hemisphere),
		IBLIntensity:         mergePtr(m, st, ctx, "environment.iblIntensity", b.IBLIntensity, ours.IBLIntensity, theirs.IBLIntensity),
		BackgroundBlurriness: mergeScalar(m, st, ctx, "environment.backgroundBlurriness", b.BackgroundBlurriness, ours.BackgroundBlurriness, theirs.BackgroundBlurriness),
		BackgroundIntensity:  mergePtr(m, st, ctx, "environment.backgroundIntensity", b.BackgroundIntensity, ours.BackgroundIntensity, theirs.BackgroundIntensity),
		Fog:                  m.mergeFog(st, b.Fog, ours.Fog, theirs.Fog),
		Tonemapping:          mergeScalar(m, st, ctx, "environment.tonemapping", b.Tonemapping, ours.Tonemapping, theirs.Tonemapping),
		Exposure:             mergePtr(m, st, ctx, "environment.exposure", b.Exposure, ours.Exposure, theirs.Exposure),
		Adjustments:          m.mergeColorAdjust(st, b.Adjustments, ours.Adjustments, theirs.Adjustments),
		AutoExposure:         m.mergeAutoExposure(st, b.AutoExposure, ours.AutoExposure, theirs.AutoExposure),
		SSR:                  m.mergeSSR(st, b.SSR, ours.SSR, theirs.SSR),
		Glow:                 m.mergeGlow(st, b.Glow, ours.Glow, theirs.Glow),
		SSAO:                 mergePtr(m, st, ctx, "environment.ssao", b.SSAO, ours.SSAO, theirs.SSAO),
		Antialiasing:         mergeScalar(m, st, ctx, "environment.antialiasing", b.Antialiasing, ours.Antialiasing, theirs.Antialiasing),
		Lens:                 m.mergeLens(st, b.Lens, ours.Lens, theirs.Lens),
		ScreenEffects:        mergeScreenEffects(m, st, ctx, b.ScreenEffects, ours.ScreenEffects, theirs.ScreenEffects),
	}
}

func (m *sceneMerger) mergeHemisphere(st *sideTracker, base, ours, theirs *HemisphereDoc) *HemisphereDoc {
	if hemisphereEqual(ours, theirs) {
		if !hemisphereEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if hemisphereEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if hemisphereEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.hemisphere",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &HemisphereDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	skyColor, skyColorLinear := mergeLinearColorPair(m, st, ctx, "environment.hemisphere.skyColor",
		b.SkyColor, b.SkyColorLinear, ours.SkyColor, ours.SkyColorLinear, theirs.SkyColor, theirs.SkyColorLinear)
	groundColor, groundColorLinear := mergeLinearColorPair(m, st, ctx, "environment.hemisphere.groundColor",
		b.GroundColor, b.GroundColorLinear, ours.GroundColor, ours.GroundColorLinear, theirs.GroundColor, theirs.GroundColorLinear)
	return &HemisphereDoc{
		SkyColor:          skyColor,
		SkyColorLinear:    skyColorLinear,
		GroundColor:       groundColor,
		GroundColorLinear: groundColorLinear,
		Intensity:         mergePtr(m, st, ctx, "environment.hemisphere.intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		Up:                mergeScalar(m, st, ctx, "environment.hemisphere.up", b.Up, ours.Up, theirs.Up),
	}
}

func (m *sceneMerger) mergeSky(st *sideTracker, base, ours, theirs *SkyDoc) *SkyDoc {
	if skyEqual(ours, theirs) {
		if !skyEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if skyEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if skyEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.sky",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	if ours.Kind != theirs.Kind {
		m.addConflict(MergeConflict{
			Kind:    ConflictField,
			Scope:   "scene",
			Field:   "environment.sky",
			Message: "both sides changed sky kind differently",
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil || b.Kind != ours.Kind {
		b = &SkyDoc{Kind: ours.Kind}
	}
	ctx := conflictCtx{scope: "scene"}
	return &SkyDoc{
		Kind:             ours.Kind,
		Color:            mergeScalar(m, st, ctx, "environment.sky.color", b.Color, ours.Color, theirs.Color),
		Zenith:           mergeScalar(m, st, ctx, "environment.sky.zenith", b.Zenith, ours.Zenith, theirs.Zenith),
		Horizon:          mergeScalar(m, st, ctx, "environment.sky.horizon", b.Horizon, ours.Horizon, theirs.Horizon),
		Ground:           mergeScalar(m, st, ctx, "environment.sky.ground", b.Ground, ours.Ground, theirs.Ground),
		HDR:              mergeScalar(m, st, ctx, "environment.sky.hdr", b.HDR, ours.HDR, theirs.HDR),
		Top:              mergeScalar(m, st, ctx, "environment.sky.top", b.Top, ours.Top, theirs.Top),
		HorizonCurve:     mergeScalar(m, st, ctx, "environment.sky.horizonCurve", b.HorizonCurve, ours.HorizonCurve, theirs.HorizonCurve),
		Rotation:         mergeScalar(m, st, ctx, "environment.sky.rotation", b.Rotation, ours.Rotation, theirs.Rotation),
		Update:           mergeScalar(m, st, ctx, "environment.sky.update", b.Update, ours.Update, theirs.Update),
		RadianceSize:     mergeScalar(m, st, ctx, "environment.sky.radianceSize", b.RadianceSize, ours.RadianceSize, theirs.RadianceSize),
		SunDiskScale:     mergeScalar(m, st, ctx, "environment.sky.sunDiskScale", b.SunDiskScale, ours.SunDiskScale, theirs.SunDiskScale),
		Atmosphere:       m.mergeSkyAtmosphere(st, b.Atmosphere, ours.Atmosphere, theirs.Atmosphere),
		GroundProjection: m.mergeGroundProjection(st, b.GroundProjection, ours.GroundProjection, theirs.GroundProjection),
	}
}

func (m *sceneMerger) mergeSkyAtmosphere(st *sideTracker, base, ours, theirs *SkyAtmosphereDoc) *SkyAtmosphereDoc {
	if skyAtmosphereEqual(ours, theirs) {
		if !skyAtmosphereEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if skyAtmosphereEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if skyAtmosphereEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.sky.atmosphere",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b, o, t := base, ours, theirs
	for _, side := range []**SkyAtmosphereDoc{&b, &o, &t} {
		if *side == nil {
			*side = &SkyAtmosphereDoc{}
		}
	}
	ctx := conflictCtx{scope: "scene"}
	const prefix = "environment.sky.atmosphere."
	return &SkyAtmosphereDoc{
		PlanetRadius:        mergePtr(m, st, ctx, prefix+"planetRadius", b.PlanetRadius, o.PlanetRadius, t.PlanetRadius),
		AtmosphereHeight:    mergePtr(m, st, ctx, prefix+"atmosphereHeight", b.AtmosphereHeight, o.AtmosphereHeight, t.AtmosphereHeight),
		ObserverAltitude:    mergePtr(m, st, ctx, prefix+"observerAltitude", b.ObserverAltitude, o.ObserverAltitude, t.ObserverAltitude),
		RayleighScattering:  mergePtr(m, st, ctx, prefix+"rayleighScattering", b.RayleighScattering, o.RayleighScattering, t.RayleighScattering),
		RayleighScaleHeight: mergePtr(m, st, ctx, prefix+"rayleighScaleHeight", b.RayleighScaleHeight, o.RayleighScaleHeight, t.RayleighScaleHeight),
		MieScattering:       mergePtr(m, st, ctx, prefix+"mieScattering", b.MieScattering, o.MieScattering, t.MieScattering),
		MieScaleHeight:      mergePtr(m, st, ctx, prefix+"mieScaleHeight", b.MieScaleHeight, o.MieScaleHeight, t.MieScaleHeight),
		MieG:                mergePtr(m, st, ctx, prefix+"mieG", b.MieG, o.MieG, t.MieG),
		OzoneAbsorption:     mergePtr(m, st, ctx, prefix+"ozoneAbsorption", b.OzoneAbsorption, o.OzoneAbsorption, t.OzoneAbsorption),
	}
}

func (m *sceneMerger) mergeGroundProjection(st *sideTracker, base, ours, theirs *GroundProjectionDoc) *GroundProjectionDoc {
	if groundProjectionEqual(ours, theirs) {
		if !groundProjectionEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if groundProjectionEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if groundProjectionEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.sky.groundProjection",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &GroundProjectionDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &GroundProjectionDoc{
		Height: mergeScalar(m, st, ctx, "environment.sky.groundProjection.height", b.Height, ours.Height, theirs.Height),
		Radius: mergeScalar(m, st, ctx, "environment.sky.groundProjection.radius", b.Radius, ours.Radius, theirs.Radius),
		Center: mergeScalar(m, st, ctx, "environment.sky.groundProjection.center", b.Center, ours.Center, theirs.Center),
	}
}

func (m *sceneMerger) mergeFog(st *sideTracker, base, ours, theirs *FogDoc) *FogDoc {
	if fogEqual(ours, theirs) {
		if !fogEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if fogEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if fogEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.fog",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &FogDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &FogDoc{
		Mode:          mergeScalar(m, st, ctx, "environment.fog.mode", b.Mode, ours.Mode, theirs.Mode),
		Color:         mergeScalar(m, st, ctx, "environment.fog.color", b.Color, ours.Color, theirs.Color),
		Start:         mergeScalar(m, st, ctx, "environment.fog.start", b.Start, ours.Start, theirs.Start),
		End:           mergeScalar(m, st, ctx, "environment.fog.end", b.End, ours.End, theirs.End),
		Density:       mergeScalar(m, st, ctx, "environment.fog.density", b.Density, ours.Density, theirs.Density),
		MaxOpacity:    mergePtr(m, st, ctx, "environment.fog.maxOpacity", b.MaxOpacity, ours.MaxOpacity, theirs.MaxOpacity),
		HeightEnabled: mergeScalar(m, st, ctx, "environment.fog.heightEnabled", b.HeightEnabled, ours.HeightEnabled, theirs.HeightEnabled),
		HeightBase:    mergeScalar(m, st, ctx, "environment.fog.heightBase", b.HeightBase, ours.HeightBase, theirs.HeightBase),
		HeightFalloff: mergeScalar(m, st, ctx, "environment.fog.heightFalloff", b.HeightFalloff, ours.HeightFalloff, theirs.HeightFalloff),
		HeightDensity: mergeScalar(m, st, ctx, "environment.fog.heightDensity", b.HeightDensity, ours.HeightDensity, theirs.HeightDensity),
	}
}

func (m *sceneMerger) mergeColorAdjust(st *sideTracker, base, ours, theirs *ColorAdjustDoc) *ColorAdjustDoc {
	if colorAdjustEqual(ours, theirs) {
		if !colorAdjustEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if colorAdjustEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if colorAdjustEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.adjustments",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &ColorAdjustDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &ColorAdjustDoc{
		Brightness:  mergeScalar(m, st, ctx, "environment.adjustments.brightness", b.Brightness, ours.Brightness, theirs.Brightness),
		Contrast:    mergeScalar(m, st, ctx, "environment.adjustments.contrast", b.Contrast, ours.Contrast, theirs.Contrast),
		Saturation:  mergeScalar(m, st, ctx, "environment.adjustments.saturation", b.Saturation, ours.Saturation, theirs.Saturation),
		Temperature: mergeScalar(m, st, ctx, "environment.adjustments.temperature", b.Temperature, ours.Temperature, theirs.Temperature),
		Tint:        mergeScalar(m, st, ctx, "environment.adjustments.tint", b.Tint, ours.Tint, theirs.Tint),
		Lift:        mergeScalar(m, st, ctx, "environment.adjustments.lift", b.Lift, ours.Lift, theirs.Lift),
		Gamma:       mergeScalar(m, st, ctx, "environment.adjustments.gamma", b.Gamma, ours.Gamma, theirs.Gamma),
		Gain:        mergeScalar(m, st, ctx, "environment.adjustments.gain", b.Gain, ours.Gain, theirs.Gain),
		HueShift:    mergeScalar(m, st, ctx, "environment.adjustments.hueShift", b.HueShift, ours.HueShift, theirs.HueShift),
		LUT:         mergeScalar(m, st, ctx, "environment.adjustments.lut", b.LUT, ours.LUT, theirs.LUT),
		LUTStrength: mergePtr(m, st, ctx, "environment.adjustments.lutStrength", b.LUTStrength, ours.LUTStrength, theirs.LUTStrength),
	}
}

func (m *sceneMerger) mergeAutoExposure(st *sideTracker, base, ours, theirs *AutoExposureDoc) *AutoExposureDoc {
	if autoExposureEqual(ours, theirs) {
		if !autoExposureEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if autoExposureEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if autoExposureEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.autoExposure",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &AutoExposureDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &AutoExposureDoc{
		Enabled: mergePtr(m, st, ctx, "environment.autoExposure.enabled", b.Enabled, ours.Enabled, theirs.Enabled),
		MinEV:   mergeScalar(m, st, ctx, "environment.autoExposure.minEV", b.MinEV, ours.MinEV, theirs.MinEV),
		MaxEV:   mergeScalar(m, st, ctx, "environment.autoExposure.maxEV", b.MaxEV, ours.MaxEV, theirs.MaxEV),
		Speed:   mergeScalar(m, st, ctx, "environment.autoExposure.speed", b.Speed, ours.Speed, theirs.Speed),
		Scale:   mergeScalar(m, st, ctx, "environment.autoExposure.scale", b.Scale, ours.Scale, theirs.Scale),
	}
}

func (m *sceneMerger) mergeSSR(st *sideTracker, base, ours, theirs *SSRDoc) *SSRDoc {
	if ssrEqual(ours, theirs) {
		if !ssrEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if ssrEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if ssrEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.ssr",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &SSRDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &SSRDoc{
		Enabled:         mergePtr(m, st, ctx, "environment.ssr.enabled", b.Enabled, ours.Enabled, theirs.Enabled),
		MaxSteps:        mergeScalar(m, st, ctx, "environment.ssr.maxSteps", b.MaxSteps, ours.MaxSteps, theirs.MaxSteps),
		FadeIn:          mergeScalar(m, st, ctx, "environment.ssr.fadeIn", b.FadeIn, ours.FadeIn, theirs.FadeIn),
		FadeOut:         mergeScalar(m, st, ctx, "environment.ssr.fadeOut", b.FadeOut, ours.FadeOut, theirs.FadeOut),
		DepthTolerance:  mergeScalar(m, st, ctx, "environment.ssr.depthTolerance", b.DepthTolerance, ours.DepthTolerance, theirs.DepthTolerance),
		RoughnessCutoff: mergePtr(m, st, ctx, "environment.ssr.roughnessCutoff", b.RoughnessCutoff, ours.RoughnessCutoff, theirs.RoughnessCutoff),
	}
}

func (m *sceneMerger) mergeLens(st *sideTracker, base, ours, theirs *LensDoc) *LensDoc {
	if lensEqual(ours, theirs) {
		if !lensEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if lensEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if lensEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.lens",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &LensDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &LensDoc{
		Distortion:          m.mergeLensDistortion(st, b.Distortion, ours.Distortion, theirs.Distortion),
		ChromaticAberration: mergeScalar(m, st, ctx, "environment.lens.chromaticAberration", b.ChromaticAberration, ours.ChromaticAberration, theirs.ChromaticAberration),
		Vignette:            m.mergeLensVignette(st, b.Vignette, ours.Vignette, theirs.Vignette),
		Grain:               m.mergeFilmGrain(st, b.Grain, ours.Grain, theirs.Grain),
	}
}

func (m *sceneMerger) mergeLensDistortion(st *sideTracker, base, ours, theirs *LensDistortionDoc) *LensDistortionDoc {
	if lensDistortionEqual(ours, theirs) {
		if !lensDistortionEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if lensDistortionEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if lensDistortionEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.lens.distortion",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &LensDistortionDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &LensDistortionDoc{
		K1:    mergeScalar(m, st, ctx, "environment.lens.distortion.k1", b.K1, ours.K1, theirs.K1),
		K2:    mergeScalar(m, st, ctx, "environment.lens.distortion.k2", b.K2, ours.K2, theirs.K2),
		Scale: mergePtr(m, st, ctx, "environment.lens.distortion.scale", b.Scale, ours.Scale, theirs.Scale),
	}
}

func (m *sceneMerger) mergeLensVignette(st *sideTracker, base, ours, theirs *LensVignetteDoc) *LensVignetteDoc {
	if lensVignetteEqual(ours, theirs) {
		if !lensVignetteEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if lensVignetteEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if lensVignetteEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.lens.vignette",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &LensVignetteDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &LensVignetteDoc{
		Strength: mergeScalar(m, st, ctx, "environment.lens.vignette.strength", b.Strength, ours.Strength, theirs.Strength),
		Radius:   mergePtr(m, st, ctx, "environment.lens.vignette.radius", b.Radius, ours.Radius, theirs.Radius),
		Softness: mergePtr(m, st, ctx, "environment.lens.vignette.softness", b.Softness, ours.Softness, theirs.Softness),
		Color:    mergeScalar(m, st, ctx, "environment.lens.vignette.color", b.Color, ours.Color, theirs.Color),
	}
}

func (m *sceneMerger) mergeFilmGrain(st *sideTracker, base, ours, theirs *FilmGrainDoc) *FilmGrainDoc {
	if filmGrainEqual(ours, theirs) {
		if !filmGrainEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if filmGrainEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if filmGrainEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.lens.grain",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &FilmGrainDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &FilmGrainDoc{
		Strength: mergeScalar(m, st, ctx, "environment.lens.grain.strength", b.Strength, ours.Strength, theirs.Strength),
		Size:     mergePtr(m, st, ctx, "environment.lens.grain.size", b.Size, ours.Size, theirs.Size),
		Seed:     mergeScalar(m, st, ctx, "environment.lens.grain.seed", b.Seed, ours.Seed, theirs.Seed),
	}
}

func (m *sceneMerger) mergeGlow(st *sideTracker, base, ours, theirs *GlowDoc) *GlowDoc {
	if glowEqual(ours, theirs) {
		if !glowEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if glowEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if glowEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   "scene",
			Field:   "environment.glow",
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &GlowDoc{}
	}
	ctx := conflictCtx{scope: "scene"}
	return &GlowDoc{
		Intensity: mergePtr(m, st, ctx, "environment.glow.intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		Threshold: mergePtr(m, st, ctx, "environment.glow.threshold", b.Threshold, ours.Threshold, theirs.Threshold),
		SoftKnee:  mergePtr(m, st, ctx, "environment.glow.softKnee", b.SoftKnee, ours.SoftKnee, theirs.SoftKnee),
		Radius:    mergeScalar(m, st, ctx, "environment.glow.radius", b.Radius, ours.Radius, theirs.Radius),
		HalfRes:   mergeScalar(m, st, ctx, "environment.glow.halfRes", b.HalfRes, ours.HalfRes, theirs.HalfRes),
	}
}
func (m *sceneMerger) mergeTilemapMap(base, ours, theirs map[string]*TilemapDoc) map[string]*TilemapDoc {
	keys := unionKeys(base, ours, theirs)
	if len(keys) == 0 {
		return nil
	}
	out := make(map[string]*TilemapDoc)
	for _, k := range keys {
		b, hasB := base[k]
		o, hasO := ours[k]
		t, hasT := theirs[k]
		ctx := conflictCtx{scope: "tilemap", target: k}
		switch {
		case !hasB && hasO && !hasT:
			out[k] = cloneTilemap(o)
			m.addMerged("tilemap", k, "ours", "added")
		case !hasB && !hasO && hasT:
			out[k] = cloneTilemap(t)
			m.addMerged("tilemap", k, "theirs", "added")
		case !hasB && hasO && hasT:
			if tilemapEqual(o, t) {
				out[k] = cloneTilemap(o)
				m.addMerged("tilemap", k, "both", "added")
			} else {
				m.addConflict(MergeConflict{
					Kind:   ConflictAddAdd,
					Scope:  "tilemap",
					Target: k,
					Base:   nil,
					Ours:   toYAMLValue(o),
					Theirs: toYAMLValue(t),
				})
				out[k] = cloneTilemap(o)
			}
		case hasB && !hasO && !hasT:
			// Deleted on both sides.
		case hasB && !hasO && hasT:
			if tilemapEqual(b, t) {
				m.addMerged("tilemap", k, "ours", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "tilemap",
					Target:  k,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(b),
					Ours:    nil,
					Theirs:  toYAMLValue(t),
				})
			}
		case hasB && hasO && !hasT:
			if tilemapEqual(b, o) {
				m.addMerged("tilemap", k, "theirs", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "tilemap",
					Target:  k,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(b),
					Ours:    toYAMLValue(o),
					Theirs:  nil,
				})
				out[k] = cloneTilemap(o)
			}
		case hasB && hasO && hasT:
			st := sideTracker{}
			merged := m.mergeTilemap(&st, ctx, "", b, o, t)
			out[k] = merged
			if side := st.side(); side != "" {
				m.addMerged("tilemap", k, side, "changed")
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m *sceneMerger) mergeTilemap(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *TilemapDoc) *TilemapDoc {
	if tilemapEqual(ours, theirs) {
		if !tilemapEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneTilemap(ours)
	}
	if tilemapEqual(ours, base) {
		st.mark(false, true)
		return cloneTilemap(theirs)
	}
	if tilemapEqual(theirs, base) {
		st.mark(true, false)
		return cloneTilemap(ours)
	}
	fieldName := func(sub string) string {
		if prefix == "" {
			return sub
		}
		return prefix + "." + sub
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneTilemap(ours)
	}
	b := base
	if b == nil {
		b = &TilemapDoc{}
	}
	out := &TilemapDoc{
		Ref:           mergeScalar(m, st, ctx, fieldName("ref"), b.Ref, ours.Ref, theirs.Ref),
		Source:        mergeScalar(m, st, ctx, fieldName("source"), b.Source, ours.Source, theirs.Source),
		Level:         mergeScalar(m, st, ctx, fieldName("level"), b.Level, ours.Level, theirs.Level),
		OffsetX:       mergeScalar(m, st, ctx, fieldName("offsetX"), b.OffsetX, ours.OffsetX, theirs.OffsetX),
		OffsetY:       mergeScalar(m, st, ctx, fieldName("offsetY"), b.OffsetY, ours.OffsetY, theirs.OffsetY),
		TileWidth:     mergeScalar(m, st, ctx, fieldName("tileWidth"), b.TileWidth, ours.TileWidth, theirs.TileWidth),
		TileHeight:    mergeScalar(m, st, ctx, fieldName("tileHeight"), b.TileHeight, ours.TileHeight, theirs.TileHeight),
		Width:         mergeScalar(m, st, ctx, fieldName("width"), b.Width, ours.Width, theirs.Width),
		Height:        mergeScalar(m, st, ctx, fieldName("height"), b.Height, ours.Height, theirs.Height),
		Orientation:   mergeScalar(m, st, ctx, fieldName("orientation"), b.Orientation, ours.Orientation, theirs.Orientation),
		StaggerAxis:   mergeScalar(m, st, ctx, fieldName("staggerAxis"), b.StaggerAxis, ours.StaggerAxis, theirs.StaggerAxis),
		StaggerIndex:  mergeScalar(m, st, ctx, fieldName("staggerIndex"), b.StaggerIndex, ours.StaggerIndex, theirs.StaggerIndex),
		HexSideLength: mergeScalar(m, st, ctx, fieldName("hexSideLength"), b.HexSideLength, ours.HexSideLength, theirs.HexSideLength),
		Tileset:       mergeScalar(m, st, ctx, fieldName("tileset"), b.Tileset, ours.Tileset, theirs.Tileset),
		TilesetFile:   mergeScalar(m, st, ctx, fieldName("tilesetFile"), b.TilesetFile, ours.TilesetFile, theirs.TilesetFile),
	}
	// Merge Chunks atomically: its dir, size, format and radius describe one set of chunk files together.
	switch {
	case chunksEqual(ours.Chunks, theirs.Chunks):
		if !chunksEqual(ours.Chunks, b.Chunks) {
			st.mark(true, true)
		}
		out.Chunks = cloneChunks(ours.Chunks)
	case chunksEqual(ours.Chunks, b.Chunks):
		st.mark(false, true)
		out.Chunks = cloneChunks(theirs.Chunks)
	case chunksEqual(theirs.Chunks, b.Chunks):
		st.mark(true, false)
		out.Chunks = cloneChunks(ours.Chunks)
	default:
		var baseVal any = cloneChunks(b.Chunks)
		if !m.hasBase || base == nil {
			baseVal = nil
		}
		m.addConflict(MergeConflict{
			Kind:   ConflictField,
			Scope:  ctx.scope,
			Layer:  ctx.layer,
			Object: ctx.object,
			Target: ctx.target,
			Field:  fieldName("chunks"),
			Base:   toYAMLValue(baseVal),
			Ours:   toYAMLValue(ours.Chunks),
			Theirs: toYAMLValue(theirs.Chunks),
		})
		out.Chunks = cloneChunks(ours.Chunks)
	}
	// Merge Data slice atomically.
	switch {
	case slices.Equal(ours.Data, theirs.Data):
		if !slices.Equal(ours.Data, b.Data) {
			st.mark(true, true)
		}
		out.Data = slices.Clone(ours.Data)
	case slices.Equal(ours.Data, b.Data):
		st.mark(false, true)
		out.Data = slices.Clone(theirs.Data)
	case slices.Equal(theirs.Data, b.Data):
		st.mark(true, false)
		out.Data = slices.Clone(ours.Data)
	default:
		var baseVal any = slices.Clone(b.Data)
		if !m.hasBase || base == nil {
			baseVal = nil
		}
		m.addConflict(MergeConflict{
			Kind:   ConflictField,
			Scope:  ctx.scope,
			Layer:  ctx.layer,
			Object: ctx.object,
			Target: ctx.target,
			Field:  fieldName("data"),
			Base:   toYAMLValue(baseVal),
			Ours:   toYAMLValue(ours.Data),
			Theirs: toYAMLValue(theirs.Data),
		})
		out.Data = slices.Clone(ours.Data)
	}
	// Merge TileLayers slice atomically.
	switch {
	case tileLayersEqual(ours.TileLayers, theirs.TileLayers):
		if !tileLayersEqual(ours.TileLayers, b.TileLayers) {
			st.mark(true, true)
		}
		out.TileLayers = cloneTileLayers(ours.TileLayers)
	case tileLayersEqual(ours.TileLayers, b.TileLayers):
		st.mark(false, true)
		out.TileLayers = cloneTileLayers(theirs.TileLayers)
	case tileLayersEqual(theirs.TileLayers, b.TileLayers):
		st.mark(true, false)
		out.TileLayers = cloneTileLayers(ours.TileLayers)
	default:
		var baseVal any = cloneTileLayers(b.TileLayers)
		if !m.hasBase || base == nil {
			baseVal = nil
		}
		m.addConflict(MergeConflict{
			Kind:   ConflictField,
			Scope:  ctx.scope,
			Layer:  ctx.layer,
			Object: ctx.object,
			Target: ctx.target,
			Field:  fieldName("tileLayers"),
			Base:   toYAMLValue(baseVal),
			Ours:   toYAMLValue(ours.TileLayers),
			Theirs: toYAMLValue(theirs.TileLayers),
		})
		out.TileLayers = cloneTileLayers(ours.TileLayers)
	}
	return out
}

func (m *sceneMerger) mergeLayerOverrides(base, ours, theirs map[string]LayerOverride) map[string]LayerOverride {
	keys := unionKeys(base, ours, theirs)
	if len(keys) == 0 {
		return nil
	}
	out := make(map[string]LayerOverride)
	for _, k := range keys {
		b, hasB := base[k]
		o, hasO := ours[k]
		t, hasT := theirs[k]
		ctx := conflictCtx{scope: "layerOverride", target: k}
		switch {
		case !hasB && hasO && !hasT:
			out[k] = cloneLayerOverride(o)
			m.addMerged("layerOverride", k, "ours", "added")
		case !hasB && !hasO && hasT:
			out[k] = cloneLayerOverride(t)
			m.addMerged("layerOverride", k, "theirs", "added")
		case !hasB && hasO && hasT:
			if layerOverrideEqual(o, t) {
				out[k] = cloneLayerOverride(o)
				m.addMerged("layerOverride", k, "both", "added")
			} else {
				m.addConflict(MergeConflict{
					Kind:   ConflictAddAdd,
					Scope:  "layerOverride",
					Target: k,
					Base:   nil,
					Ours:   toYAMLValue(o),
					Theirs: toYAMLValue(t),
				})
				out[k] = cloneLayerOverride(o)
			}
		case hasB && !hasO && !hasT:
		case hasB && !hasO && hasT:
			if layerOverrideEqual(b, t) {
				m.addMerged("layerOverride", k, "ours", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "layerOverride",
					Target:  k,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(b),
					Ours:    nil,
					Theirs:  toYAMLValue(t),
				})
			}
		case hasB && hasO && !hasT:
			if layerOverrideEqual(b, o) {
				m.addMerged("layerOverride", k, "theirs", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "layerOverride",
					Target:  k,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(b),
					Ours:    toYAMLValue(o),
					Theirs:  nil,
				})
				out[k] = cloneLayerOverride(o)
			}
		case hasB && hasO && hasT:
			st := sideTracker{}
			out[k] = LayerOverride{
				Space:                mergeScalar(m, &st, ctx, "space", b.Space, o.Space, t.Space),
				Order:                mergePtr(m, &st, ctx, "order", b.Order, o.Order, t.Order),
				Visible:              mergePtr(m, &st, ctx, "visible", b.Visible, o.Visible, t.Visible),
				Tint:                 mergePtr(m, &st, ctx, "tint", b.Tint, o.Tint, t.Tint),
				Opacity:              mergePtr(m, &st, ctx, "opacity", b.Opacity, o.Opacity, t.Opacity),
				ParallaxX:            mergePtr(m, &st, ctx, "parallaxX", b.ParallaxX, o.ParallaxX, t.ParallaxX),
				ParallaxY:            mergePtr(m, &st, ctx, "parallaxY", b.ParallaxY, o.ParallaxY, t.ParallaxY),
				AutoscrollX:          mergePtr(m, &st, ctx, "autoscrollX", b.AutoscrollX, o.AutoscrollX, t.AutoscrollX),
				AutoscrollY:          mergePtr(m, &st, ctx, "autoscrollY", b.AutoscrollY, o.AutoscrollY, t.AutoscrollY),
				Scale:                mergePtr(m, &st, ctx, "scale", b.Scale, o.Scale, t.Scale),
				Rotation:             mergePtr(m, &st, ctx, "rotation", b.Rotation, o.Rotation, t.Rotation),
				VisibilityLayers:     mergeStringSlicePtr(m, &st, ctx, "visibilityLayers", b.VisibilityLayers, o.VisibilityLayers, t.VisibilityLayers),
				LightMask:            mergePtr(m, &st, ctx, "lightMask", b.LightMask, o.LightMask, t.LightMask),
				RepeatX:              mergePtr(m, &st, ctx, "repeatX", b.RepeatX, o.RepeatX, t.RepeatX),
				RepeatY:              mergePtr(m, &st, ctx, "repeatY", b.RepeatY, o.RepeatY, t.RepeatY),
				RepeatWidth:          mergePtr(m, &st, ctx, "repeatWidth", b.RepeatWidth, o.RepeatWidth, t.RepeatWidth),
				RepeatHeight:         mergePtr(m, &st, ctx, "repeatHeight", b.RepeatHeight, o.RepeatHeight, t.RepeatHeight),
				IgnoreCameraZoom:     mergePtr(m, &st, ctx, "ignoreCameraZoom", b.IgnoreCameraZoom, o.IgnoreCameraZoom, t.IgnoreCameraZoom),
				IgnoreCameraRotation: mergePtr(m, &st, ctx, "ignoreCameraRotation", b.IgnoreCameraRotation, o.IgnoreCameraRotation, t.IgnoreCameraRotation),
				LimitBeginX:          mergePtr(m, &st, ctx, "limitBeginX", b.LimitBeginX, o.LimitBeginX, t.LimitBeginX),
				LimitBeginY:          mergePtr(m, &st, ctx, "limitBeginY", b.LimitBeginY, o.LimitBeginY, t.LimitBeginY),
				LimitEndX:            mergePtr(m, &st, ctx, "limitEndX", b.LimitEndX, o.LimitEndX, t.LimitEndX),
				LimitEndY:            mergePtr(m, &st, ctx, "limitEndY", b.LimitEndY, o.LimitEndY, t.LimitEndY),
				FollowViewport:       mergePtr(m, &st, ctx, "followViewport", b.FollowViewport, o.FollowViewport, t.FollowViewport),
				FollowViewportScale:  mergePtr(m, &st, ctx, "followViewportScale", b.FollowViewportScale, o.FollowViewportScale, t.FollowViewportScale),
				Isolate:              mergePtr(m, &st, ctx, "isolate", b.Isolate, o.Isolate, t.Isolate),
				CacheAsTexture:       mergePtr(m, &st, ctx, "cacheAsTexture", b.CacheAsTexture, o.CacheAsTexture, t.CacheAsTexture),
				YSort:                mergePtr(m, &st, ctx, "ySort", b.YSort, o.YSort, t.YSort),
				YSortOrigin:          mergePtr(m, &st, ctx, "ySortOrigin", b.YSortOrigin, o.YSortOrigin, t.YSortOrigin),
				Tilemap:              m.mergeTilemap(&st, ctx, "tilemap", b.Tilemap, o.Tilemap, t.Tilemap),
			}
			if side := st.side(); side != "" {
				m.addMerged("layerOverride", k, side, "changed")
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m *sceneMerger) mergeObjectOverrides(parentSide *sideTracker, parentCtx conflictCtx, fieldPrefix string, base, ours, theirs map[string]ObjectOverride) map[string]ObjectOverride {
	keys := unionKeys(base, ours, theirs)
	if len(keys) == 0 {
		return nil
	}
	out := make(map[string]ObjectOverride)
	isTopLevel := fieldPrefix == ""
	for _, k := range keys {
		b, hasB := base[k]
		o, hasO := ours[k]
		t, hasT := theirs[k]
		ctx := parentCtx
		prefix := ""
		if isTopLevel {
			ctx.target = k
		} else {
			prefix = fieldPrefix + "." + k
		}
		switch {
		case !hasB && hasO && !hasT:
			out[k] = cloneObjectOverride(o)
			parentSide.mark(true, false)
			if isTopLevel {
				m.addMerged("override", k, "ours", "added")
			}
		case !hasB && !hasO && hasT:
			out[k] = cloneObjectOverride(t)
			parentSide.mark(false, true)
			if isTopLevel {
				m.addMerged("override", k, "theirs", "added")
			}
		case !hasB && hasO && hasT:
			if objectOverrideEqual(o, t) {
				out[k] = cloneObjectOverride(o)
				parentSide.mark(true, true)
				if isTopLevel {
					m.addMerged("override", k, "both", "added")
				}
			} else {
				m.addConflict(MergeConflict{
					Kind:   ConflictAddAdd,
					Scope:  ctx.scope,
					Layer:  ctx.layer,
					Object: ctx.object,
					Target: ctx.target,
					Field:  prefix,
					Base:   nil,
					Ours:   toYAMLValue(o),
					Theirs: toYAMLValue(t),
				})
				out[k] = cloneObjectOverride(o)
			}
		case hasB && !hasO && !hasT:
			parentSide.mark(true, true)
		case hasB && !hasO && hasT:
			if objectOverrideEqual(b, t) {
				parentSide.mark(true, false)
				if isTopLevel {
					m.addMerged("override", k, "ours", "deleted")
				}
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   ctx.scope,
					Layer:   ctx.layer,
					Object:  ctx.object,
					Target:  ctx.target,
					Field:   prefix,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(b),
					Ours:    nil,
					Theirs:  toYAMLValue(t),
				})
			}
		case hasB && hasO && !hasT:
			if objectOverrideEqual(b, o) {
				parentSide.mark(false, true)
				if isTopLevel {
					m.addMerged("override", k, "theirs", "deleted")
				}
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   ctx.scope,
					Layer:   ctx.layer,
					Object:  ctx.object,
					Target:  ctx.target,
					Field:   prefix,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(b),
					Ours:    toYAMLValue(o),
					Theirs:  nil,
				})
				out[k] = cloneObjectOverride(o)
			}
		case hasB && hasO && hasT:
			st := sideTracker{}
			out[k] = m.mergeObjectOverrideFields(&st, ctx, prefix, b, o, t)
			parentSide.mark(st.ours, st.theirs)
			if isTopLevel {
				if side := st.side(); side != "" {
					m.addMerged("override", k, side, "changed")
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m *sceneMerger) mergeObjectOverrideFields(st *sideTracker, ctx conflictCtx, prefix string, b, o, t ObjectOverride) ObjectOverride {
	fn := func(sub string) string {
		if prefix == "" {
			return sub
		}
		return prefix + "." + sub
	}
	return ObjectOverride{
		Name:                  mergePtr(m, st, ctx, fn("name"), b.Name, o.Name, t.Name),
		Prefab:                mergePtr(m, st, ctx, fn("prefab"), b.Prefab, o.Prefab, t.Prefab),
		Groups:                m.mergeGroupsPtr(st, ctx, fn("groups"), b.Groups, o.Groups, t.Groups),
		X:                     mergePtr(m, st, ctx, fn("x"), b.X, o.X, t.X),
		Y:                     mergePtr(m, st, ctx, fn("y"), b.Y, o.Y, t.Y),
		PosZ:                  mergePtr(m, st, ctx, fn("posZ"), b.PosZ, o.PosZ, t.PosZ),
		OriginX:               mergePtr(m, st, ctx, fn("originX"), b.OriginX, o.OriginX, t.OriginX),
		OriginY:               mergePtr(m, st, ctx, fn("originY"), b.OriginY, o.OriginY, t.OriginY),
		Rotation:              mergePtr(m, st, ctx, fn("rotation"), b.Rotation, o.Rotation, t.Rotation),
		RotX:                  mergePtr(m, st, ctx, fn("rotX"), b.RotX, o.RotX, t.RotX),
		RotY:                  mergePtr(m, st, ctx, fn("rotY"), b.RotY, o.RotY, t.RotY),
		RotZ:                  mergePtr(m, st, ctx, fn("rotZ"), b.RotZ, o.RotZ, t.RotZ),
		ScaleX:                mergePtr(m, st, ctx, fn("scaleX"), b.ScaleX, o.ScaleX, t.ScaleX),
		ScaleY:                mergePtr(m, st, ctx, fn("scaleY"), b.ScaleY, o.ScaleY, t.ScaleY),
		ScaleZ:                mergePtr(m, st, ctx, fn("scaleZ"), b.ScaleZ, o.ScaleZ, t.ScaleZ),
		SkewX:                 mergePtr(m, st, ctx, fn("skewX"), b.SkewX, o.SkewX, t.SkewX),
		SkewY:                 mergePtr(m, st, ctx, fn("skewY"), b.SkewY, o.SkewY, t.SkewY),
		TopLevel:              mergePtr(m, st, ctx, fn("topLevel"), b.TopLevel, o.TopLevel, t.TopLevel),
		Limits:                m.mergeTransformLimits(st, ctx, fn("limits"), b.Limits, o.Limits, t.Limits),
		Depth:                 mergePtr(m, st, ctx, fn("depth"), b.Depth, o.Depth, t.Depth),
		Mesh:                  mergePtr(m, st, ctx, fn("mesh"), b.Mesh, o.Mesh, t.Mesh),
		Subdivide:             mergePtr(m, st, ctx, fn("subdivide"), b.Subdivide, o.Subdivide, t.Subdivide),
		Model:                 mergePtr(m, st, ctx, fn("model"), b.Model, o.Model, t.Model),
		ModelNode:             mergePtr(m, st, ctx, fn("modelNode"), b.ModelNode, o.ModelNode, t.ModelNode),
		ModelMesh:             mergePtr(m, st, ctx, fn("modelMesh"), b.ModelMesh, o.ModelMesh, t.ModelMesh),
		MorphWeights:          mergeMorphWeightsPtr(m, st, ctx, fn("morphWeights"), b.MorphWeights, o.MorphWeights, t.MorphWeights),
		NodeMasks:             mergeNodeMasksPtr(m, st, ctx, fn("nodeMasks"), b.NodeMasks, o.NodeMasks, t.NodeMasks),
		GridMap:               mergePtr(m, st, ctx, fn("gridMap"), b.GridMap, o.GridMap, t.GridMap),
		GridMapColliders:      mergePtr(m, st, ctx, fn("gridMapColliders"), b.GridMapColliders, o.GridMapColliders, t.GridMapColliders),
		Array:                 mergePtr(m, st, ctx, fn("array"), b.Array, o.Array, t.Array),
		Terrain:               mergePtr(m, st, ctx, fn("terrain"), b.Terrain, o.Terrain, t.Terrain),
		Occluder:              m.mergeOccluder(st, ctx, fn("occluder"), b.Occluder, o.Occluder, t.Occluder),
		CastShadow:            mergePtr(m, st, ctx, fn("castShadow"), b.CastShadow, o.CastShadow, t.CastShadow),
		RayVisibility:         m.mergeRayVisibility(st, ctx, fn("rayVisibility"), b.RayVisibility, o.RayVisibility, t.RayVisibility),
		Holdout:               mergePtr(m, st, ctx, fn("holdout"), b.Holdout, o.Holdout, t.Holdout),
		ShadowCatcher:         mergePtr(m, st, ctx, fn("shadowCatcher"), b.ShadowCatcher, o.ShadowCatcher, t.ShadowCatcher),
		ReceiveShadow:         mergePtr(m, st, ctx, fn("receiveShadow"), b.ReceiveShadow, o.ReceiveShadow, t.ReceiveShadow),
		Layers:                mergePtr(m, st, ctx, fn("layers"), b.Layers, o.Layers, t.Layers),
		VisibilityRange:       m.mergeVisibilityRange(st, ctx, fn("visibilityRange"), b.VisibilityRange, o.VisibilityRange, t.VisibilityRange),
		SkipOcclusion:         mergePtr(m, st, ctx, fn("skipOcclusion"), b.SkipOcclusion, o.SkipOcclusion, t.SkipOcclusion),
		Deform:                m.mergeDeformsPtr(st, ctx, fn("deform"), b.Deform, o.Deform, t.Deform),
		ExtraCullMargin:       mergePtr(m, st, ctx, fn("extraCullMargin"), b.ExtraCullMargin, o.ExtraCullMargin, t.ExtraCullMargin),
		FlipX:                 mergePtr(m, st, ctx, fn("flipX"), b.FlipX, o.FlipX, t.FlipX),
		FlipY:                 mergePtr(m, st, ctx, fn("flipY"), b.FlipY, o.FlipY, t.FlipY),
		Alpha:                 mergePtr(m, st, ctx, fn("alpha"), b.Alpha, o.Alpha, t.Alpha),
		Modulate:              mergePtr(m, st, ctx, fn("modulate"), b.Modulate, o.Modulate, t.Modulate),
		SelfModulate:          mergePtr(m, st, ctx, fn("selfModulate"), b.SelfModulate, o.SelfModulate, t.SelfModulate),
		Visible:               mergePtr(m, st, ctx, fn("visible"), b.Visible, o.Visible, t.Visible),
		VisibilityLayers:      mergeStringSlicePtr(m, st, ctx, fn("visibilityLayers"), b.VisibilityLayers, o.VisibilityLayers, t.VisibilityLayers),
		Tint:                  mergePtr(m, st, ctx, fn("tint"), b.Tint, o.Tint, t.Tint),
		LightMask:             mergePtr(m, st, ctx, fn("lightMask"), b.LightMask, o.LightMask, t.LightMask),
		ClipChildren:          mergePtr(m, st, ctx, fn("clipChildren"), b.ClipChildren, o.ClipChildren, t.ClipChildren),
		CanvasGroup:           m.mergeCanvasGroup(st, ctx, fn("canvasGroup"), b.CanvasGroup, o.CanvasGroup, t.CanvasGroup),
		BackBufferCopy:        m.mergeBackBufferCopy(st, ctx, fn("backBufferCopy"), b.BackBufferCopy, o.BackBufferCopy, t.BackBufferCopy),
		Graphics2D:            m.mergeGraphics2D(st, ctx, fn("graphics2d"), b.Graphics2D, o.Graphics2D, t.Graphics2D),
		Z:                     mergePtr(m, st, ctx, fn("z"), b.Z, o.Z, t.Z),
		ZAsRelative:           mergePtr(m, st, ctx, fn("zAsRelative"), b.ZAsRelative, o.ZAsRelative, t.ZAsRelative),
		YSort:                 mergePtr(m, st, ctx, fn("ySort"), b.YSort, o.YSort, t.YSort),
		YSortOrigin:           mergePtr(m, st, ctx, fn("ySortOrigin"), b.YSortOrigin, o.YSortOrigin, t.YSortOrigin),
		Sprite:                m.mergeSprite(st, ctx, fn("sprite"), b.Sprite, o.Sprite, t.Sprite),
		Material:              mergePtr(m, st, ctx, fn("material"), b.Material, o.Material, t.Material),
		LocalMaterial:         mergePtr(m, st, ctx, fn("localMaterial"), b.LocalMaterial, o.LocalMaterial, t.LocalMaterial),
		MaterialOverlay:       mergePtr(m, st, ctx, fn("materialOverlay"), b.MaterialOverlay, o.MaterialOverlay, t.MaterialOverlay),
		ShaderParams:          mergeShaderParams(m, st, ctx, fn("shaderParams"), b.ShaderParams, o.ShaderParams, t.ShaderParams),
		Particles:             m.mergeParticles(st, ctx, fn("particles"), b.Particles, o.Particles, t.Particles),
		Light:                 m.mergeLight(st, ctx, fn("light"), b.Light, o.Light, t.Light),
		Camera:                m.mergeCamera3D(st, ctx, fn("camera"), b.Camera, o.Camera, t.Camera),
		ReflectionProbe:       m.mergeReflectionProbe(st, ctx, fn("reflectionProbe"), b.ReflectionProbe, o.ReflectionProbe, t.ReflectionProbe),
		PlanarReflectionProbe: m.mergePlanarReflectionProbe(st, ctx, fn("planarReflectionProbe"), b.PlanarReflectionProbe, o.PlanarReflectionProbe, t.PlanarReflectionProbe),
		LightProbeGrid:        m.mergeLightProbeGrid(st, ctx, fn("lightProbeGrid"), b.LightProbeGrid, o.LightProbeGrid, t.LightProbeGrid),
		FogVolume:             m.mergeFogVolume(st, ctx, fn("fogVolume"), b.FogVolume, o.FogVolume, t.FogVolume),
		SmokeDomain:           m.mergeSmokeDomain(st, ctx, fn("smokeDomain"), b.SmokeDomain, o.SmokeDomain, t.SmokeDomain),
		LiquidDomain:          m.mergeLiquidDomain(st, ctx, fn("liquidDomain"), b.LiquidDomain, o.LiquidDomain, t.LiquidDomain),
		SoftBody3D:            m.mergeSoftBody3D(st, ctx, fn("softBody3d"), b.SoftBody3D, o.SoftBody3D, t.SoftBody3D),
		CSG:                   mergeScene3DPtr(m, st, ctx, fn("csg"), b.CSG, o.CSG, t.CSG),
		Skin:                  mergeScene3DPtr(m, st, ctx, fn("skin"), b.Skin, o.Skin, t.Skin),
		Sound:                 mergeScene3DPtr(m, st, ctx, fn("sound"), b.Sound, o.Sound, t.Sound),
		SoundZone:             mergePtr(m, st, ctx, fn("soundZone"), b.SoundZone, o.SoundZone, t.SoundZone),
		SoundPortal:           mergeScene3DPtr(m, st, ctx, fn("soundPortal"), b.SoundPortal, o.SoundPortal, t.SoundPortal),
		AcousticMaterial:      mergeScene3DPtr(m, st, ctx, fn("acousticMaterial"), b.AcousticMaterial, o.AcousticMaterial, t.AcousticMaterial),
		Lightmap:              mergePtr(m, st, ctx, fn("lightmap"), b.Lightmap, o.Lightmap, t.Lightmap),
		Decal:                 mergeScene3DPtr(m, st, ctx, fn("decal"), b.Decal, o.Decal, t.Decal),
		Fur:                   mergePtr(m, st, ctx, fn("fur"), b.Fur, o.Fur, t.Fur),
		Particles3D:           m.mergeParticles3D(st, ctx, fn("particles3d"), b.Particles3D, o.Particles3D, t.Particles3D),
		Label3D:               mergeScene3DPtr(m, st, ctx, fn("label3d"), b.Label3D, o.Label3D, t.Label3D),
		Sprite3D:              mergeScene3DPtr(m, st, ctx, fn("sprite3d"), b.Sprite3D, o.Sprite3D, t.Sprite3D),
		Path3D:                mergeScene3DPtr(m, st, ctx, fn("path3d"), b.Path3D, o.Path3D, t.Path3D),
		Script:                m.mergeScript(st, ctx, fn("script"), b.Script, o.Script, t.Script),
		Components:            m.mergeAnyMap(st, ctx, fn("components"), b.Components, o.Components, t.Components),
		Properties:            m.mergeAnyMap(st, ctx, fn("properties"), b.Properties, o.Properties, t.Properties),
		Parameters:            m.mergeAnyMap(st, ctx, fn("parameters"), b.Parameters, o.Parameters, t.Parameters),
		AlwaysLoaded:          mergePtr(m, st, ctx, fn("alwaysLoaded"), b.AlwaysLoaded, o.AlwaysLoaded, t.AlwaysLoaded),
		Grid:                  mergePtr(m, st, ctx, fn("grid"), b.Grid, o.Grid, t.Grid),
		DataLayers:            m.mergeStringSlice(st, ctx, fn("dataLayers"), b.DataLayers, o.DataLayers, t.DataLayers),

		ModelLights:         mergePtr(m, st, ctx, fn("modelLights"), b.ModelLights, o.ModelLights, t.ModelLights),
		ModelLightIntensity: mergePtr(m, st, ctx, fn("modelLightIntensity"), b.ModelLightIntensity, o.ModelLightIntensity, t.ModelLightIntensity),
	}
}

func groupsEqual(a, b []string) bool {
	return slices.Equal(canonicalGroupList(a), canonicalGroupList(b))
}

func groupsPtrEqual(a, b *[]string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return groupsEqual(*a, *b)
}

func (m *sceneMerger) mergeGroups(st *sideTracker, ctx conflictCtx, field string, base, ours, theirs []string) []string {
	if groupsEqual(ours, theirs) {
		if !groupsEqual(ours, base) {
			st.mark(true, true)
		}
		return canonicalGroupList(ours)
	}
	if groupsEqual(ours, base) {
		st.mark(false, true)
		return canonicalGroupList(theirs)
	}
	if groupsEqual(theirs, base) {
		st.mark(true, false)
		return canonicalGroupList(ours)
	}
	var baseVal any
	if m.hasBase && len(base) > 0 {
		baseVal = canonicalGroupList(base)
	}
	m.addConflict(MergeConflict{
		Kind:   ConflictField,
		Scope:  ctx.scope,
		Layer:  ctx.layer,
		Object: ctx.object,
		Target: ctx.target,
		Field:  field,
		Base:   toYAMLValue(baseVal),
		Ours:   toYAMLValue(canonicalGroupList(ours)),
		Theirs: toYAMLValue(canonicalGroupList(theirs)),
	})
	return canonicalGroupList(ours)
}

func (m *sceneMerger) mergeGroupsPtr(st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *[]string) *[]string {
	if groupsPtrEqual(ours, theirs) {
		if !groupsPtrEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneStringSlicePtr(ours)
	}
	if groupsPtrEqual(ours, base) {
		st.mark(false, true)
		return cloneStringSlicePtr(theirs)
	}
	if groupsPtrEqual(theirs, base) {
		st.mark(true, false)
		return cloneStringSlicePtr(ours)
	}
	var baseVal, oursVal, theirsVal any
	if m.hasBase && base != nil {
		if norm := canonicalGroupList(*base); norm != nil {
			baseVal = norm
		} else {
			baseVal = []string{}
		}
	}
	if ours != nil {
		if norm := canonicalGroupList(*ours); norm != nil {
			oursVal = norm
		} else {
			oursVal = []string{}
		}
	}
	if theirs != nil {
		if norm := canonicalGroupList(*theirs); norm != nil {
			theirsVal = norm
		} else {
			theirsVal = []string{}
		}
	}
	m.addConflict(MergeConflict{
		Kind:   ConflictField,
		Scope:  ctx.scope,
		Layer:  ctx.layer,
		Object: ctx.object,
		Target: ctx.target,
		Field:  field,
		Base:   toYAMLValue(baseVal),
		Ours:   toYAMLValue(oursVal),
		Theirs: toYAMLValue(theirsVal),
	})
	return cloneStringSlicePtr(ours)
}

func (m *sceneMerger) mergeSprite(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *SpriteRef) *SpriteRef {
	if spriteEqual(ours, theirs) {
		if !spriteEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneSprite(ours)
	}
	if spriteEqual(ours, base) {
		st.mark(false, true)
		return cloneSprite(theirs)
	}
	if spriteEqual(theirs, base) {
		st.mark(true, false)
		return cloneSprite(ours)
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneSprite(ours)
	}
	b := base
	if b == nil {
		b = &SpriteRef{}
	}
	return &SpriteRef{
		Atlas:       mergeScalar(m, st, ctx, prefix+".atlas", b.Atlas, ours.Atlas, theirs.Atlas),
		Frame:       mergeScalar(m, st, ctx, prefix+".frame", b.Frame, ours.Frame, theirs.Frame),
		IgnorePivot: mergeScalar(m, st, ctx, prefix+".ignorePivot", b.IgnorePivot, ours.IgnorePivot, theirs.IgnorePivot),
	}
}

func (m *sceneMerger) mergeOccluder(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *OccluderDoc) *OccluderDoc {
	if occluderEqual(ours, theirs) {
		if !occluderEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneOccluder(ours)
	}
	if occluderEqual(ours, base) {
		st.mark(false, true)
		return cloneOccluder(theirs)
	}
	if occluderEqual(theirs, base) {
		st.mark(true, false)
		return cloneOccluder(ours)
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneOccluder(ours)
	}
	if ours.Mode != theirs.Mode {
		m.addConflict(MergeConflict{
			Kind:    ConflictField,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: "both sides changed occluder mode differently",
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneOccluder(ours)
	}
	b := base
	if b == nil || b.Mode != ours.Mode {
		b = &OccluderDoc{Mode: ours.Mode}
	}
	return &OccluderDoc{
		Mode:        ours.Mode,
		Center:      mergePtr(m, st, ctx, prefix+".center", b.Center, ours.Center, theirs.Center),
		Size:        mergePtr(m, st, ctx, prefix+".size", b.Size, ours.Size, theirs.Size),
		Model:       mergeScalar(m, st, ctx, prefix+".model", b.Model, ours.Model, theirs.Model),
		Node:        mergeScalar(m, st, ctx, prefix+".node", b.Node, ours.Node, theirs.Node),
		DoubleSided: mergeScalar(m, st, ctx, prefix+".doubleSided", b.DoubleSided, ours.DoubleSided, theirs.DoubleSided),
	}
}

func (m *sceneMerger) mergeParticles(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *ParticlesRef) *ParticlesRef {
	if particlesEqual(ours, theirs) {
		if !particlesEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneParticles(ours)
	}
	if particlesEqual(ours, base) {
		st.mark(false, true)
		return cloneParticles(theirs)
	}
	if particlesEqual(theirs, base) {
		st.mark(true, false)
		return cloneParticles(ours)
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneParticles(ours)
	}
	b := base
	if b == nil {
		b = &ParticlesRef{}
	}
	return &ParticlesRef{
		File:       mergeScalar(m, st, ctx, prefix+".file", b.File, ours.File, theirs.File),
		Effect:     mergeScalar(m, st, ctx, prefix+".effect", b.Effect, ours.Effect, theirs.Effect),
		Atlas:      mergeScalar(m, st, ctx, prefix+".atlas", b.Atlas, ours.Atlas, theirs.Atlas),
		Params:     m.mergeAnyMap(st, ctx, prefix+".params", b.Params, ours.Params, theirs.Params),
		Autostart:  mergePtr(m, st, ctx, prefix+".autostart", b.Autostart, ours.Autostart, theirs.Autostart),
		OnFinished: mergeScalar(m, st, ctx, prefix+".onFinished", b.OnFinished, ours.OnFinished, theirs.OnFinished),
		Collision:  m.mergeParticlesCollision(st, ctx, prefix+".collision", b.Collision, ours.Collision, theirs.Collision),
		Attach:     m.mergeParticlesAttach2D(st, ctx, prefix+".attach", b.Attach, ours.Attach, theirs.Attach),
		Follow:     m.mergeParticlesFollow(st, ctx, prefix+".follow", b.Follow, ours.Follow, theirs.Follow),
	}
}

func (m *sceneMerger) mergeParticles3D(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *Particles3DRef) *Particles3DRef {
	if particles3DEqual(ours, theirs) {
		if !particles3DEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneScene3D(ours)
	}
	if particles3DEqual(ours, base) {
		st.mark(false, true)
		return cloneScene3D(theirs)
	}
	if particles3DEqual(theirs, base) {
		st.mark(true, false)
		return cloneScene3D(ours)
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return cloneScene3D(ours)
	}
	b := base
	if b == nil {
		b = &Particles3DRef{}
	}
	return &Particles3DRef{
		File:       mergeScalar(m, st, ctx, prefix+".file", b.File, ours.File, theirs.File),
		Effect:     mergeScalar(m, st, ctx, prefix+".effect", b.Effect, ours.Effect, theirs.Effect),
		Params:     m.mergeAnyMap(st, ctx, prefix+".params", b.Params, ours.Params, theirs.Params),
		Autostart:  mergeScalar(m, st, ctx, prefix+".autostart", b.Autostart, ours.Autostart, theirs.Autostart),
		OnFinished: mergeScalar(m, st, ctx, prefix+".onFinished", b.OnFinished, ours.OnFinished, theirs.OnFinished),
	}
}

func particles3DEqual(a, b *Particles3DRef) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.File == b.File &&
		a.Effect == b.Effect &&
		a.Autostart == b.Autostart &&
		a.OnFinished == b.OnFinished &&
		anyMapEqual(a.Params, b.Params)
}

func (m *sceneMerger) mergeParticlesCollision(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *ParticlesCollisionRef) *ParticlesCollisionRef {
	if ptrEqual(ours, theirs) {
		if !ptrEqual(ours, base) {
			st.mark(true, true)
		}
		return clonePtr(ours)
	}
	if ptrEqual(ours, base) {
		st.mark(false, true)
		return clonePtr(theirs)
	}
	if ptrEqual(theirs, base) {
		st.mark(true, false)
		return clonePtr(ours)
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return clonePtr(ours)
	}
	b := base
	if b == nil {
		b = &ParticlesCollisionRef{}
	}
	return &ParticlesCollisionRef{
		Tilemap: mergeScalar(m, st, ctx, prefix+".tilemap", b.Tilemap, ours.Tilemap, theirs.Tilemap),
	}
}

func (m *sceneMerger) mergeParticlesAttach2D(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *ParticlesAttach2D) *ParticlesAttach2D {
	if particlesAttach2DEqual(ours, theirs) {
		if !particlesAttach2DEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if particlesAttach2DEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if particlesAttach2DEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &ParticlesAttach2D{}
	}
	return &ParticlesAttach2D{
		Object: mergeScalar(m, st, ctx, prefix+".object", b.Object, ours.Object, theirs.Object),
		Bone:   mergeScalar(m, st, ctx, prefix+".bone", b.Bone, ours.Bone, theirs.Bone),
	}
}

func (m *sceneMerger) mergeParticlesFollow(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *ParticlesFollowDoc) *ParticlesFollowDoc {
	if particlesFollowEqual(ours, theirs) {
		if !particlesFollowEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if particlesFollowEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if particlesFollowEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &ParticlesFollowDoc{}
	}
	return &ParticlesFollowDoc{
		Position: mergePtr(m, st, ctx, prefix+".position", b.Position, ours.Position, theirs.Position),
		Rotation: mergePtr(m, st, ctx, prefix+".rotation", b.Rotation, ours.Rotation, theirs.Rotation),
		Scale:    mergePtr(m, st, ctx, prefix+".scale", b.Scale, ours.Scale, theirs.Scale),
	}
}

func (m *sceneMerger) mergeLight(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *LightDoc) *LightDoc {
	if lightEqual(ours, theirs) {
		if !lightEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if lightEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if lightEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	if ours.Kind != theirs.Kind {
		m.addConflict(MergeConflict{
			Kind:    ConflictField,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: "both sides changed light kind differently",
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil || b.Kind != ours.Kind {
		b = &LightDoc{Kind: ours.Kind}
	}
	color, colorLinear := mergeLinearColorPair(m, st, ctx, prefix+".color",
		b.Color, b.ColorLinear, ours.Color, ours.ColorLinear, theirs.Color, theirs.ColorLinear)
	groundColor, groundColorLinear := mergeLinearColorPair(m, st, ctx, prefix+".groundColor",
		b.GroundColor, b.GroundColorLinear, ours.GroundColor, ours.GroundColorLinear, theirs.GroundColor, theirs.GroundColorLinear)
	return &LightDoc{
		Kind:              ours.Kind,
		Color:             color,
		ColorLinear:       colorLinear,
		GroundColor:       groundColor,
		GroundColorLinear: groundColorLinear,
		Temperature:       mergePtr(m, st, ctx, prefix+".temperature", b.Temperature, ours.Temperature, theirs.Temperature),
		Intensity:         mergePtr(m, st, ctx, prefix+".intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		Range:             mergeScalar(m, st, ctx, prefix+".range", b.Range, ours.Range, theirs.Range),
		Size:              mergeScalar(m, st, ctx, prefix+".size", b.Size, ours.Size, theirs.Size),
		Shape:             mergeScalar(m, st, ctx, prefix+".shape", b.Shape, ours.Shape, theirs.Shape),
		TwoSided:          mergeScalar(m, st, ctx, prefix+".twoSided", b.TwoSided, ours.TwoSided, theirs.TwoSided),
		Angle:             mergeScalar(m, st, ctx, prefix+".angle", b.Angle, ours.Angle, theirs.Angle),
		Specular:          mergePtr(m, st, ctx, prefix+".specular", b.Specular, ours.Specular, theirs.Specular),
		Radius:            mergeScalar(m, st, ctx, prefix+".radius", b.Radius, ours.Radius, theirs.Radius),
		Spread:            mergePtr(m, st, ctx, prefix+".spread", b.Spread, ours.Spread, theirs.Spread),
		Portal:            mergeScalar(m, st, ctx, prefix+".portal", b.Portal, ours.Portal, theirs.Portal),
		InnerCone:         mergeScalar(m, st, ctx, prefix+".innerCone", b.InnerCone, ours.InnerCone, theirs.InnerCone),
		OuterCone:         mergePtr(m, st, ctx, prefix+".outerCone", b.OuterCone, ours.OuterCone, theirs.OuterCone),
		Shadows:           mergeScalar(m, st, ctx, prefix+".shadows", b.Shadows, ours.Shadows, theirs.Shadows),
		LightMask:         mergeScalar(m, st, ctx, prefix+".lightMask", b.LightMask, ours.LightMask, theirs.LightMask),
		ShadowMask:        mergeScalar(m, st, ctx, prefix+".shadowMask", b.ShadowMask, ours.ShadowMask, theirs.ShadowMask),
		Bake:              mergeScalar(m, st, ctx, prefix+".bake", b.Bake, ours.Bake, theirs.Bake),
		Shadow:            mergeScalar(m, st, ctx, prefix+".shadow", b.Shadow, ours.Shadow, theirs.Shadow),
		Fade:              mergeScalar(m, st, ctx, prefix+".fade", b.Fade, ours.Fade, theirs.Fade),
		Projector:         mergeScalar(m, st, ctx, prefix+".projector", b.Projector, ours.Projector, theirs.Projector),
	}
}

func (m *sceneMerger) mergeVisibilityRange(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *VisibilityRangeDoc) *VisibilityRangeDoc {
	if visibilityRangeEqual(ours, theirs) {
		if !visibilityRangeEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if visibilityRangeEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if visibilityRangeEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if ours == nil || theirs == nil {
		st.mark(true, true)
		m.addConflict(MergeConflict{
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: "visibilityRange added/removed on one side and edited on the other",
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &VisibilityRangeDoc{}
	}
	return &VisibilityRangeDoc{
		Begin:       mergeScalar(m, st, ctx, prefix+".begin", b.Begin, ours.Begin, theirs.Begin),
		End:         mergeScalar(m, st, ctx, prefix+".end", b.End, ours.End, theirs.End),
		BeginMargin: mergeScalar(m, st, ctx, prefix+".beginMargin", b.BeginMargin, ours.BeginMargin, theirs.BeginMargin),
		EndMargin:   mergeScalar(m, st, ctx, prefix+".endMargin", b.EndMargin, ours.EndMargin, theirs.EndMargin),
		Fade:        mergeScalar(m, st, ctx, prefix+".fade", b.Fade, ours.Fade, theirs.Fade),
		Parent:      mergeScalar(m, st, ctx, prefix+".parent", b.Parent, ours.Parent, theirs.Parent),
	}
}

func (m *sceneMerger) mergeScript(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *ScriptDoc) *ScriptDoc {
	if scriptEqual(ours, theirs) {
		if !scriptEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if scriptEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if scriptEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		st.mark(true, true)
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &ScriptDoc{}
	}
	return &ScriptDoc{
		Path:    mergeScalar(m, st, ctx, prefix+".path", b.Path, ours.Path, theirs.Path),
		Enabled: mergePtr(m, st, ctx, prefix+".enabled", b.Enabled, ours.Enabled, theirs.Enabled),
		Props:   m.mergeAnyMap(st, ctx, prefix+".props", b.Props, ours.Props, theirs.Props),
	}
}

func (m *sceneMerger) mergeCanvasGroup(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *CanvasGroupDoc) *CanvasGroupDoc {
	if canvasGroupEqual(ours, theirs) {
		if !canvasGroupEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if canvasGroupEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if canvasGroupEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		st.mark(true, true)
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &CanvasGroupDoc{}
	}
	return &CanvasGroupDoc{
		Alpha:          mergePtr(m, st, ctx, prefix+".alpha", b.Alpha, ours.Alpha, theirs.Alpha),
		Tint:           mergeScalar(m, st, ctx, prefix+".tint", b.Tint, ours.Tint, theirs.Tint),
		Blend:          mergeScalar(m, st, ctx, prefix+".blend", b.Blend, ours.Blend, theirs.Blend),
		Bounds:         mergePtr(m, st, ctx, prefix+".bounds", b.Bounds, ours.Bounds, theirs.Bounds),
		Padding:        mergeScalar(m, st, ctx, prefix+".padding", b.Padding, ours.Padding, theirs.Padding),
		Scale:          mergePtr(m, st, ctx, prefix+".scale", b.Scale, ours.Scale, theirs.Scale),
		CacheAsTexture: mergeScalar(m, st, ctx, prefix+".cacheAsTexture", b.CacheAsTexture, ours.CacheAsTexture, theirs.CacheAsTexture),
	}
}

func (m *sceneMerger) mergeBackBufferCopy(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *BackBufferCopyDoc) *BackBufferCopyDoc {
	if backBufferCopyEqual(ours, theirs) {
		if !backBufferCopyEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if backBufferCopyEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if backBufferCopyEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		st.mark(true, true)
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &BackBufferCopyDoc{}
	}
	return &BackBufferCopyDoc{
		Mode:    mergeScalar(m, st, ctx, prefix+".mode", b.Mode, ours.Mode, theirs.Mode),
		Rect:    mergePtr(m, st, ctx, prefix+".rect", b.Rect, ours.Rect, theirs.Rect),
		Padding: mergeScalar(m, st, ctx, prefix+".padding", b.Padding, ours.Padding, theirs.Padding),
		Scale:   mergePtr(m, st, ctx, prefix+".scale", b.Scale, ours.Scale, theirs.Scale),
	}
}

func (m *sceneMerger) mergeGraphics2D(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *Graphics2DDoc) *Graphics2DDoc {
	if graphics2DEqual(ours, theirs) {
		if !graphics2DEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if graphics2DEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if graphics2DEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		st.mark(true, true)
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &Graphics2DDoc{}
	}
	var shapes []Graphics2DShapeDoc
	switch {
	case reflect.DeepEqual(ours.Shapes, theirs.Shapes):
		if !reflect.DeepEqual(ours.Shapes, b.Shapes) {
			st.mark(true, true)
		}
		shapes = ours.Shapes
	case reflect.DeepEqual(ours.Shapes, b.Shapes):
		st.mark(false, true)
		shapes = theirs.Shapes
	case reflect.DeepEqual(theirs.Shapes, b.Shapes):
		st.mark(true, false)
		shapes = ours.Shapes
	default:
		st.mark(true, true)
		m.addConflict(MergeConflict{
			Kind:    ConflictField,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix + ".shapes",
			Message: "both sides modified shapes differently",
			Base:    toYAMLValue(b.Shapes),
			Ours:    toYAMLValue(ours.Shapes),
			Theirs:  toYAMLValue(theirs.Shapes),
		})
		shapes = ours.Shapes
	}
	var clonedShapes []Graphics2DShapeDoc
	if shapes != nil {
		clonedShapes = make([]Graphics2DShapeDoc, len(shapes))
		for i := range shapes {
			clonedShapes[i] = shapes[i].Clone()
		}
	}
	return &Graphics2DDoc{
		Shapes: clonedShapes,
		Alpha:  mergePtr(m, st, ctx, prefix+".alpha", b.Alpha, ours.Alpha, theirs.Alpha),
		Tint:   mergeScalar(m, st, ctx, prefix+".tint", b.Tint, ours.Tint, theirs.Tint),
		Blend:  mergeScalar(m, st, ctx, prefix+".blend", b.Blend, ours.Blend, theirs.Blend),
	}
}

func (m *sceneMerger) mergeCamera3D(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *Camera3DDoc) *Camera3DDoc {
	if camera3DEqual(ours, theirs) {
		if !camera3DEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if camera3DEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if camera3DEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	if ours.EffectiveProjection() != theirs.EffectiveProjection() {
		m.addConflict(MergeConflict{
			Kind:    ConflictField,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: "both sides changed 3D camera projection differently",
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil || b.EffectiveProjection() != ours.EffectiveProjection() {
		b = &Camera3DDoc{Projection: ours.Projection}
	}
	return &Camera3DDoc{
		Projection:   mergeScalar(m, st, ctx, prefix+".projection", b.Projection, ours.Projection, theirs.Projection),
		FOV:          mergePtr(m, st, ctx, prefix+".fov", b.FOV, ours.FOV, theirs.FOV),
		FocalLength:  mergePtr(m, st, ctx, prefix+".focalLength", b.FocalLength, ours.FocalLength, theirs.FocalLength),
		SensorWidth:  mergePtr(m, st, ctx, prefix+".sensorWidth", b.SensorWidth, ours.SensorWidth, theirs.SensorWidth),
		SensorHeight: mergePtr(m, st, ctx, prefix+".sensorHeight", b.SensorHeight, ours.SensorHeight, theirs.SensorHeight),
		SensorFit:    mergeScalar(m, st, ctx, prefix+".sensorFit", b.SensorFit, ours.SensorFit, theirs.SensorFit),
		OrthoHeight:  mergePtr(m, st, ctx, prefix+".orthoHeight", b.OrthoHeight, ours.OrthoHeight, theirs.OrthoHeight),
		OrthoLeft:    mergePtr(m, st, ctx, prefix+".orthoLeft", b.OrthoLeft, ours.OrthoLeft, theirs.OrthoLeft),
		OrthoRight:   mergePtr(m, st, ctx, prefix+".orthoRight", b.OrthoRight, ours.OrthoRight, theirs.OrthoRight),
		OrthoBottom:  mergePtr(m, st, ctx, prefix+".orthoBottom", b.OrthoBottom, ours.OrthoBottom, theirs.OrthoBottom),
		OrthoTop:     mergePtr(m, st, ctx, prefix+".orthoTop", b.OrthoTop, ours.OrthoTop, theirs.OrthoTop),
		Near:         mergePtr(m, st, ctx, prefix+".near", b.Near, ours.Near, theirs.Near),
		Far:          mergePtr(m, st, ctx, prefix+".far", b.Far, ours.Far, theirs.Far),
		Zoom:         mergePtr(m, st, ctx, prefix+".zoom", b.Zoom, ours.Zoom, theirs.Zoom),
		ShiftX:       mergePtr(m, st, ctx, prefix+".shiftX", b.ShiftX, ours.ShiftX, theirs.ShiftX),
		ShiftY:       mergePtr(m, st, ctx, prefix+".shiftY", b.ShiftY, ours.ShiftY, theirs.ShiftY),
		LayerMask:    mergeScalar(m, st, ctx, prefix+".layerMask", b.LayerMask, ours.LayerMask, theirs.LayerMask),
		Current:      mergeScalar(m, st, ctx, prefix+".current", b.Current, ours.Current, theirs.Current),
		DOF:          mergePtr(m, st, ctx, prefix+".dof", b.DOF, ours.DOF, theirs.DOF),
		Panorama:     mergePtr(m, st, ctx, prefix+".panorama", b.Panorama, ours.Panorama, theirs.Panorama),
		MotionBlur:   mergePtr(m, st, ctx, prefix+".motionBlur", b.MotionBlur, ours.MotionBlur, theirs.MotionBlur),
	}
}

func (m *sceneMerger) mergeReflectionProbe(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *ReflectionProbeDoc) *ReflectionProbeDoc {
	if reflectionProbeEqual(ours, theirs) {
		if !reflectionProbeEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if reflectionProbeEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if reflectionProbeEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &ReflectionProbeDoc{}
	}
	return &ReflectionProbeDoc{
		Shape:         mergeScalar(m, st, ctx, prefix+".shape", b.Shape, ours.Shape, theirs.Shape),
		Center:        mergePtr(m, st, ctx, prefix+".center", b.Center, ours.Center, theirs.Center),
		Size:          mergePtr(m, st, ctx, prefix+".size", b.Size, ours.Size, theirs.Size),
		BlendDistance: mergeScalar(m, st, ctx, prefix+".blendDistance", b.BlendDistance, ours.BlendDistance, theirs.BlendDistance),
		Intensity:     mergePtr(m, st, ctx, prefix+".intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		Priority:      mergeScalar(m, st, ctx, prefix+".priority", b.Priority, ours.Priority, theirs.Priority),
		BoxProjection: mergePtr(m, st, ctx, prefix+".boxProjection", b.BoxProjection, ours.BoxProjection, theirs.BoxProjection),
		Resolution:    mergeScalar(m, st, ctx, prefix+".resolution", b.Resolution, ours.Resolution, theirs.Resolution),
		ClipNear:      mergePtr(m, st, ctx, prefix+".clipNear", b.ClipNear, ours.ClipNear, theirs.ClipNear),
		ClipFar:       mergePtr(m, st, ctx, prefix+".clipFar", b.ClipFar, ours.ClipFar, theirs.ClipFar),
		Cubemap:       mergeScalar(m, st, ctx, prefix+".cubemap", b.Cubemap, ours.Cubemap, theirs.Cubemap),
	}
}

func (m *sceneMerger) mergePlanarReflectionProbe(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *PlanarReflectionProbeDoc) *PlanarReflectionProbeDoc {
	if planarReflectionProbeEqual(ours, theirs) {
		if !planarReflectionProbeEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if planarReflectionProbeEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if planarReflectionProbeEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &PlanarReflectionProbeDoc{}
	}
	return &PlanarReflectionProbeDoc{
		Size:            mergePtr(m, st, ctx, prefix+".size", b.Size, ours.Size, theirs.Size),
		ClipOffset:      mergeScalar(m, st, ctx, prefix+".clipOffset", b.ClipOffset, ours.ClipOffset, theirs.ClipOffset),
		ResolutionScale: mergePtr(m, st, ctx, prefix+".resolutionScale", b.ResolutionScale, ours.ResolutionScale, theirs.ResolutionScale),
		Intensity:       mergePtr(m, st, ctx, prefix+".intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		Roughness:       mergeScalar(m, st, ctx, prefix+".roughness", b.Roughness, ours.Roughness, theirs.Roughness),
		RoughnessFade:   mergeScalar(m, st, ctx, prefix+".roughnessFade", b.RoughnessFade, ours.RoughnessFade, theirs.RoughnessFade),
		FresnelPower:    mergeScalar(m, st, ctx, prefix+".fresnelPower", b.FresnelPower, ours.FresnelPower, theirs.FresnelPower),
		FresnelF0:       mergePtr(m, st, ctx, prefix+".fresnelF0", b.FresnelF0, ours.FresnelF0, theirs.FresnelF0),
		Tint:            mergePtr(m, st, ctx, prefix+".tint", b.Tint, ours.Tint, theirs.Tint),
		BaseColor:       mergePtr(m, st, ctx, prefix+".baseColor", b.BaseColor, ours.BaseColor, theirs.BaseColor),
		Opacity:         mergePtr(m, st, ctx, prefix+".opacity", b.Opacity, ours.Opacity, theirs.Opacity),
	}
}

func (m *sceneMerger) mergeLightProbeGrid(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *LightProbeGridDoc) *LightProbeGridDoc {
	if lightProbeGridEqual(ours, theirs) {
		if !lightProbeGridEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if lightProbeGridEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if lightProbeGridEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &LightProbeGridDoc{}
	}
	return &LightProbeGridDoc{
		Center:    mergePtr(m, st, ctx, prefix+".center", b.Center, ours.Center, theirs.Center),
		Size:      mergePtr(m, st, ctx, prefix+".size", b.Size, ours.Size, theirs.Size),
		Counts:    mergePtr(m, st, ctx, prefix+".counts", b.Counts, ours.Counts, theirs.Counts),
		Intensity: mergePtr(m, st, ctx, prefix+".intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		Data:      mergeScalar(m, st, ctx, prefix+".data", b.Data, ours.Data, theirs.Data),
	}
}

func (m *sceneMerger) mergeFogVolume(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *FogVolumeDoc) *FogVolumeDoc {
	if fogVolumeEqual(ours, theirs) {
		if !fogVolumeEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if fogVolumeEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if fogVolumeEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &FogVolumeDoc{}
	}
	return &FogVolumeDoc{
		Shape:           mergeScalar(m, st, ctx, prefix+".shape", b.Shape, ours.Shape, theirs.Shape),
		Density:         mergePtr(m, st, ctx, prefix+".density", b.Density, ours.Density, theirs.Density),
		Color:           mergeScalar(m, st, ctx, prefix+".color", b.Color, ours.Color, theirs.Color),
		Emission:        mergeScalar(m, st, ctx, prefix+".emission", b.Emission, ours.Emission, theirs.Emission),
		HeightFalloff:   mergeScalar(m, st, ctx, prefix+".heightFalloff", b.HeightFalloff, ours.HeightFalloff, theirs.HeightFalloff),
		EdgeFade:        mergeScalar(m, st, ctx, prefix+".edgeFade", b.EdgeFade, ours.EdgeFade, theirs.EdgeFade),
		Anisotropy:      mergeScalar(m, st, ctx, prefix+".anisotropy", b.Anisotropy, ours.Anisotropy, theirs.Anisotropy),
		DensityGrid:     m.mergeFogVolumeGrid(st, ctx, prefix+".densityGrid", b.DensityGrid, ours.DensityGrid, theirs.DensityGrid),
		TemperatureGrid: m.mergeFogVolumeGrid(st, ctx, prefix+".temperatureGrid", b.TemperatureGrid, ours.TemperatureGrid, theirs.TemperatureGrid),
		FlameGrid:       m.mergeFogVolumeGrid(st, ctx, prefix+".flameGrid", b.FlameGrid, ours.FlameGrid, theirs.FlameGrid),
		Fire:            m.mergeFogVolumeFire(st, ctx, prefix+".fire", b.Fire, ours.Fire, theirs.Fire),
	}
}

func (m *sceneMerger) mergeFogVolumeGrid(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *FogVolumeGridDoc) *FogVolumeGridDoc {
	if fogVolumeGridEqual(ours, theirs) {
		if !fogVolumeGridEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if fogVolumeGridEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if fogVolumeGridEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &FogVolumeGridDoc{}
	}
	return &FogVolumeGridDoc{
		Path:        mergeScalar(m, st, ctx, prefix+".path", b.Path, ours.Path, theirs.Path),
		Format:      mergeScalar(m, st, ctx, prefix+".format", b.Format, ours.Format, theirs.Format),
		Compression: mergeScalar(m, st, ctx, prefix+".compression", b.Compression, ours.Compression, theirs.Compression),
		Grid:        mergeScalar(m, st, ctx, prefix+".grid", b.Grid, ours.Grid, theirs.Grid),
		Resolution:  mergeScalar(m, st, ctx, prefix+".resolution", b.Resolution, ours.Resolution, theirs.Resolution),
	}
}

func (m *sceneMerger) mergeFogVolumeFire(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *FogVolumeFireDoc) *FogVolumeFireDoc {
	if fogVolumeFireEqual(ours, theirs) {
		if !fogVolumeFireEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if fogVolumeFireEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if fogVolumeFireEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &FogVolumeFireDoc{}
	}
	return &FogVolumeFireDoc{
		Ignition:     mergeScalar(m, st, ctx, prefix+".ignition", b.Ignition, ours.Ignition, theirs.Ignition),
		Intensity:    mergePtr(m, st, ctx, prefix+".intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		EmissionRamp: m.mergeStringSlice(st, ctx, prefix+".emissionRamp", b.EmissionRamp, ours.EmissionRamp, theirs.EmissionRamp),
	}
}

func (m *sceneMerger) mergeSmokeDomain(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *SmokeDomainDoc) *SmokeDomainDoc {
	if smokeDomainEqual(ours, theirs) {
		if !smokeDomainEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if smokeDomainEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if smokeDomainEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &SmokeDomainDoc{}
	}
	return &SmokeDomainDoc{
		Resolution:         mergeScalar(m, st, ctx, prefix+".resolution", b.Resolution, ours.Resolution, theirs.Resolution),
		StepRate:           mergeScalar(m, st, ctx, prefix+".stepRate", b.StepRate, ours.StepRate, theirs.StepRate),
		Substeps:           mergeScalar(m, st, ctx, prefix+".substeps", b.Substeps, ours.Substeps, theirs.Substeps),
		Seed:               mergeScalar(m, st, ctx, prefix+".seed", b.Seed, ours.Seed, theirs.Seed),
		Boundary:           mergeScalar(m, st, ctx, prefix+".boundary", b.Boundary, ours.Boundary, theirs.Boundary),
		Buoyancy:           mergeScalar(m, st, ctx, prefix+".buoyancy", b.Buoyancy, ours.Buoyancy, theirs.Buoyancy),
		HeatBuoyancy:       mergeScalar(m, st, ctx, prefix+".heatBuoyancy", b.HeatBuoyancy, ours.HeatBuoyancy, theirs.HeatBuoyancy),
		Vorticity:          mergeScalar(m, st, ctx, prefix+".vorticity", b.Vorticity, ours.Vorticity, theirs.Vorticity),
		Dissipation:        mergeScalar(m, st, ctx, prefix+".dissipation", b.Dissipation, ours.Dissipation, theirs.Dissipation),
		Cooling:            mergeScalar(m, st, ctx, prefix+".cooling", b.Cooling, ours.Cooling, theirs.Cooling),
		PressureIterations: mergeScalar(m, st, ctx, prefix+".pressureIterations", b.PressureIterations, ours.PressureIterations, theirs.PressureIterations),
		Density:            mergePtr(m, st, ctx, prefix+".density", b.Density, ours.Density, theirs.Density),
		Color:              mergeScalar(m, st, ctx, prefix+".color", b.Color, ours.Color, theirs.Color),
		Anisotropy:         mergeScalar(m, st, ctx, prefix+".anisotropy", b.Anisotropy, ours.Anisotropy, theirs.Anisotropy),
		Fire:               m.mergeSmokeFire(st, ctx, prefix+".fire", b.Fire, ours.Fire, theirs.Fire),
		Sources:            m.mergeSmokeSources(st, ctx, prefix+".sources", b.Sources, ours.Sources, theirs.Sources),
	}
}

func (m *sceneMerger) mergeSmokeFire(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *SmokeFireDoc) *SmokeFireDoc {
	if smokeFireEqual(ours, theirs) {
		if !smokeFireEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if smokeFireEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if smokeFireEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &SmokeFireDoc{}
	}
	return &SmokeFireDoc{
		Ignition:      mergeScalar(m, st, ctx, prefix+".ignition", b.Ignition, ours.Ignition, theirs.Ignition),
		ReactionSpeed: mergeScalar(m, st, ctx, prefix+".reactionSpeed", b.ReactionSpeed, ours.ReactionSpeed, theirs.ReactionSpeed),
		FlameSmoke:    mergeScalar(m, st, ctx, prefix+".flameSmoke", b.FlameSmoke, ours.FlameSmoke, theirs.FlameSmoke),
		FlameHeat:     mergeScalar(m, st, ctx, prefix+".flameHeat", b.FlameHeat, ours.FlameHeat, theirs.FlameHeat),
		Intensity:     mergePtr(m, st, ctx, prefix+".intensity", b.Intensity, ours.Intensity, theirs.Intensity),
		EmissionRamp:  m.mergeStringSlice(st, ctx, prefix+".emissionRamp", b.EmissionRamp, ours.EmissionRamp, theirs.EmissionRamp),
	}
}

func (m *sceneMerger) mergeSmokeSources(st *sideTracker, ctx conflictCtx, field string, base, ours, theirs []SmokeSourceDoc) []SmokeSourceDoc {
	if smokeSourcesEqual(ours, theirs) {
		if !smokeSourcesEqual(ours, base) {
			st.mark(true, true)
		}
		return slices.Clone(ours)
	}
	if smokeSourcesEqual(ours, base) {
		st.mark(false, true)
		return slices.Clone(theirs)
	}
	if smokeSourcesEqual(theirs, base) {
		st.mark(true, false)
		return slices.Clone(ours)
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Target:  ctx.target,
		Field:   field,
		Message: "both sides modified smokeDomain sources differently",
		Base:    toYAMLValue(base),
		Ours:    toYAMLValue(ours),
		Theirs:  toYAMLValue(theirs),
	})
	return slices.Clone(ours)
}

func (m *sceneMerger) mergeLiquidDomain(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *LiquidDomainDoc) *LiquidDomainDoc {
	if liquidDomainEqual(ours, theirs) {
		if !liquidDomainEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if liquidDomainEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if liquidDomainEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &LiquidDomainDoc{}
	}
	return &LiquidDomainDoc{
		Resolution:         mergeScalar(m, st, ctx, prefix+".resolution", b.Resolution, ours.Resolution, theirs.Resolution),
		StepRate:           mergeScalar(m, st, ctx, prefix+".stepRate", b.StepRate, ours.StepRate, theirs.StepRate),
		Substeps:           mergeScalar(m, st, ctx, prefix+".substeps", b.Substeps, ours.Substeps, theirs.Substeps),
		Seed:               mergeScalar(m, st, ctx, prefix+".seed", b.Seed, ours.Seed, theirs.Seed),
		Gravity:            mergePtr(m, st, ctx, prefix+".gravity", b.Gravity, ours.Gravity, theirs.Gravity),
		Viscosity:          mergeScalar(m, st, ctx, prefix+".viscosity", b.Viscosity, ours.Viscosity, theirs.Viscosity),
		SurfaceTension:     mergeScalar(m, st, ctx, prefix+".surfaceTension", b.SurfaceTension, ours.SurfaceTension, theirs.SurfaceTension),
		Vorticity:          mergeScalar(m, st, ctx, prefix+".vorticity", b.Vorticity, ours.Vorticity, theirs.Vorticity),
		PICBlend:           mergePtr(m, st, ctx, prefix+".picBlend", b.PICBlend, ours.PICBlend, theirs.PICBlend),
		ParticlesPerAxis:   mergeScalar(m, st, ctx, prefix+".particlesPerAxis", b.ParticlesPerAxis, ours.ParticlesPerAxis, theirs.ParticlesPerAxis),
		PressureIterations: mergeScalar(m, st, ctx, prefix+".pressureIterations", b.PressureIterations, ours.PressureIterations, theirs.PressureIterations),
		MaxParticles:       mergeScalar(m, st, ctx, prefix+".maxParticles", b.MaxParticles, ours.MaxParticles, theirs.MaxParticles),
		FluidDensity:       mergePtr(m, st, ctx, prefix+".fluidDensity", b.FluidDensity, ours.FluidDensity, theirs.FluidDensity),
		Boundaries:         m.mergeLiquidBoundaries(st, ctx, prefix+".boundaries", b.Boundaries, ours.Boundaries, theirs.Boundaries),
		Whitewater:         m.mergeLiquidWhitewater(st, ctx, prefix+".whitewater", b.Whitewater, ours.Whitewater, theirs.Whitewater),
		Color:              mergeScalar(m, st, ctx, prefix+".color", b.Color, ours.Color, theirs.Color),
		Sources:            m.mergeLiquidSources(st, ctx, prefix+".sources", b.Sources, ours.Sources, theirs.Sources),
		Obstacles:          m.mergeStringSlice(st, ctx, prefix+".obstacles", b.Obstacles, ours.Obstacles, theirs.Obstacles),
	}
}

func (m *sceneMerger) mergeSoftBody3D(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *SoftBody3DDoc) *SoftBody3DDoc {
	if softBody3DEqual(ours, theirs) {
		if !softBody3DEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if softBody3DEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if softBody3DEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &SoftBody3DDoc{}
	}
	return &SoftBody3DDoc{
		Mode:               mergeScalar(m, st, ctx, prefix+".mode", b.Mode, ours.Mode, theirs.Mode),
		Mass:               mergePtr(m, st, ctx, prefix+".mass", b.Mass, ours.Mass, theirs.Mass),
		ParticleRadius:     mergeScalar(m, st, ctx, prefix+".particleRadius", b.ParticleRadius, ours.ParticleRadius, theirs.ParticleRadius),
		Pressure:           mergePtr(m, st, ctx, prefix+".pressure", b.Pressure, ours.Pressure, theirs.Pressure),
		PressureCompliance: mergeScalar(m, st, ctx, prefix+".pressureCompliance", b.PressureCompliance, ours.PressureCompliance, theirs.PressureCompliance),
		Stiffness:          mergePtr(m, st, ctx, prefix+".stiffness", b.Stiffness, ours.Stiffness, theirs.Stiffness),
		ShapeCompliance:    mergeScalar(m, st, ctx, prefix+".shapeCompliance", b.ShapeCompliance, ours.ShapeCompliance, theirs.ShapeCompliance),
		StretchCompliance:  mergeScalar(m, st, ctx, prefix+".stretchCompliance", b.StretchCompliance, ours.StretchCompliance, theirs.StretchCompliance),
		VolumeCompliance:   mergeScalar(m, st, ctx, prefix+".volumeCompliance", b.VolumeCompliance, ours.VolumeCompliance, theirs.VolumeCompliance),
		BendCompliance:     mergePtr(m, st, ctx, prefix+".bendCompliance", b.BendCompliance, ours.BendCompliance, theirs.BendCompliance),
		DisableBending:     mergeScalar(m, st, ctx, prefix+".disableBending", b.DisableBending, ours.DisableBending, theirs.DisableBending),
		BreakStretch:       mergeScalar(m, st, ctx, prefix+".breakStretch", b.BreakStretch, ours.BreakStretch, theirs.BreakStretch),
		MaxForce:           mergeScalar(m, st, ctx, prefix+".maxForce", b.MaxForce, ours.MaxForce, theirs.MaxForce),
		Friction:           mergePtr(m, st, ctx, prefix+".friction", b.Friction, ours.Friction, theirs.Friction),
		Restitution:        mergeScalar(m, st, ctx, prefix+".restitution", b.Restitution, ours.Restitution, theirs.Restitution),
		SelfContact:        mergeScalar(m, st, ctx, prefix+".selfContact", b.SelfContact, ours.SelfContact, theirs.SelfContact),
		MeshSelfContact:    mergeScalar(m, st, ctx, prefix+".meshSelfContact", b.MeshSelfContact, ours.MeshSelfContact, theirs.MeshSelfContact),
		Cols:               mergeScalar(m, st, ctx, prefix+".cols", b.Cols, ours.Cols, theirs.Cols),
		Rows:               mergeScalar(m, st, ctx, prefix+".rows", b.Rows, ours.Rows, theirs.Rows),
		Pins:               m.mergeStringSlice(st, ctx, prefix+".pins", b.Pins, ours.Pins, theirs.Pins),
		Substeps:           mergeScalar(m, st, ctx, prefix+".substeps", b.Substeps, ours.Substeps, theirs.Substeps),
		Iterations:         mergeScalar(m, st, ctx, prefix+".iterations", b.Iterations, ours.Iterations, theirs.Iterations),
	}
}

func (m *sceneMerger) mergeLiquidBoundaries(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *LiquidBoundariesDoc) *LiquidBoundariesDoc {
	if liquidBoundariesEqual(ours, theirs) {
		if !liquidBoundariesEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if liquidBoundariesEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if liquidBoundariesEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &LiquidBoundariesDoc{}
	}
	return &LiquidBoundariesDoc{
		MinX: mergeScalar(m, st, ctx, prefix+".minX", b.MinX, ours.MinX, theirs.MinX),
		MaxX: mergeScalar(m, st, ctx, prefix+".maxX", b.MaxX, ours.MaxX, theirs.MaxX),
		MinY: mergeScalar(m, st, ctx, prefix+".minY", b.MinY, ours.MinY, theirs.MinY),
		MaxY: mergeScalar(m, st, ctx, prefix+".maxY", b.MaxY, ours.MaxY, theirs.MaxY),
		MinZ: mergeScalar(m, st, ctx, prefix+".minZ", b.MinZ, ours.MinZ, theirs.MinZ),
		MaxZ: mergeScalar(m, st, ctx, prefix+".maxZ", b.MaxZ, ours.MaxZ, theirs.MaxZ),
	}
}

func (m *sceneMerger) mergeLiquidWhitewater(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs *LiquidWhitewaterDoc) *LiquidWhitewaterDoc {
	if liquidWhitewaterEqual(ours, theirs) {
		if !liquidWhitewaterEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if liquidWhitewaterEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if liquidWhitewaterEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	if base != nil && (ours == nil || theirs == nil) {
		msg := "deleted on ours, modified on theirs"
		if theirs == nil {
			msg = "modified on ours, deleted on theirs"
		}
		m.addConflict(MergeConflict{
			Kind:    ConflictDeleteModify,
			Scope:   ctx.scope,
			Layer:   ctx.layer,
			Object:  ctx.object,
			Target:  ctx.target,
			Field:   prefix,
			Message: msg,
			Base:    toYAMLValue(base),
			Ours:    toYAMLValue(ours),
			Theirs:  toYAMLValue(theirs),
		})
		return ours.Clone()
	}
	b := base
	if b == nil {
		b = &LiquidWhitewaterDoc{}
	}
	return &LiquidWhitewaterDoc{
		Enabled:        mergeScalar(m, st, ctx, prefix+".enabled", b.Enabled, ours.Enabled, theirs.Enabled),
		MaxParticles:   mergeScalar(m, st, ctx, prefix+".maxParticles", b.MaxParticles, ours.MaxParticles, theirs.MaxParticles),
		EmitRate:       mergeScalar(m, st, ctx, prefix+".emitRate", b.EmitRate, ours.EmitRate, theirs.EmitRate),
		MinSpeed:       mergeScalar(m, st, ctx, prefix+".minSpeed", b.MinSpeed, ours.MinSpeed, theirs.MinSpeed),
		MinVorticity:   mergeScalar(m, st, ctx, prefix+".minVorticity", b.MinVorticity, ours.MinVorticity, theirs.MinVorticity),
		Lifetime:       mergeScalar(m, st, ctx, prefix+".lifetime", b.Lifetime, ours.Lifetime, theirs.Lifetime),
		FoamDrag:       mergeScalar(m, st, ctx, prefix+".foamDrag", b.FoamDrag, ours.FoamDrag, theirs.FoamDrag),
		BubbleBuoyancy: mergeScalar(m, st, ctx, prefix+".bubbleBuoyancy", b.BubbleBuoyancy, ours.BubbleBuoyancy, theirs.BubbleBuoyancy),
	}
}

func (m *sceneMerger) mergeLiquidSources(st *sideTracker, ctx conflictCtx, field string, base, ours, theirs []LiquidSourceDoc) []LiquidSourceDoc {
	if liquidSourcesEqual(ours, theirs) {
		if !liquidSourcesEqual(ours, base) {
			st.mark(true, true)
		}
		return slices.Clone(ours)
	}
	if liquidSourcesEqual(ours, base) {
		st.mark(false, true)
		return slices.Clone(theirs)
	}
	if liquidSourcesEqual(theirs, base) {
		st.mark(true, false)
		return slices.Clone(ours)
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Target:  ctx.target,
		Field:   field,
		Message: "both sides modified liquidDomain sources differently",
		Base:    toYAMLValue(base),
		Ours:    toYAMLValue(ours),
		Theirs:  toYAMLValue(theirs),
	})
	return slices.Clone(ours)
}

func (m *sceneMerger) mergeTransformLimits(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs map[string]TransformLimit) map[string]TransformLimit {
	keys := unionKeys(base, ours, theirs)
	if len(keys) == 0 {
		return nil
	}
	out := make(map[string]TransformLimit)
	for _, k := range keys {
		b, hasB := base[k]
		o, hasO := ours[k]
		t, hasT := theirs[k]
		field := prefix + "." + k
		switch {
		case !hasB && hasO && !hasT:
			out[k] = o.Clone()
			st.mark(true, false)
		case !hasB && !hasO && hasT:
			out[k] = t.Clone()
			st.mark(false, true)
		case !hasB && hasO && hasT:
			if transformLimitEqual(o, t) {
				out[k] = o.Clone()
				st.mark(true, true)
			} else {
				out[k] = TransformLimit{
					Min: mergePtr(m, st, ctx, field+".min", nil, o.Min, t.Min),
					Max: mergePtr(m, st, ctx, field+".max", nil, o.Max, t.Max),
				}
			}
		case hasB && !hasO && !hasT:
			st.mark(true, true)
		case hasB && !hasO && hasT:
			if transformLimitEqual(b, t) {
				st.mark(true, false)
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   ctx.scope,
					Layer:   ctx.layer,
					Object:  ctx.object,
					Target:  ctx.target,
					Field:   field,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(b),
					Ours:    nil,
					Theirs:  toYAMLValue(t),
				})
			}
		case hasB && hasO && !hasT:
			if transformLimitEqual(b, o) {
				st.mark(false, true)
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   ctx.scope,
					Layer:   ctx.layer,
					Object:  ctx.object,
					Target:  ctx.target,
					Field:   field,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(b),
					Ours:    toYAMLValue(o),
					Theirs:  nil,
				})
				out[k] = o.Clone()
			}
		case hasB && hasO && hasT:
			out[k] = TransformLimit{
				Min: mergePtr(m, st, ctx, field+".min", b.Min, o.Min, t.Min),
				Max: mergePtr(m, st, ctx, field+".max", b.Max, o.Max, t.Max),
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func (m *sceneMerger) mergeAnyMap(st *sideTracker, ctx conflictCtx, prefix string, base, ours, theirs map[string]any) map[string]any {
	keys := unionKeys(base, ours, theirs)
	if len(keys) == 0 {
		return nil
	}
	out := make(map[string]any)
	for _, k := range keys {
		b, hasB := base[k]
		o, hasO := ours[k]
		t, hasT := theirs[k]
		field := prefix + "." + k
		switch {
		case !hasB && hasO && !hasT:
			out[k] = cloneAny(o)
			st.mark(true, false)
		case !hasB && !hasO && hasT:
			out[k] = cloneAny(t)
			st.mark(false, true)
		case !hasB && hasO && hasT:
			if anyEqual(o, t) {
				out[k] = cloneAny(o)
				st.mark(true, true)
			} else if om, okO := o.(map[string]any); okO {
				if tm, okT := t.(map[string]any); okT {
					out[k] = m.mergeAnyMap(st, ctx, field, nil, om, tm)
					continue
				}
				m.addConflict(MergeConflict{
					Kind:   ConflictAddAdd,
					Scope:  ctx.scope,
					Layer:  ctx.layer,
					Object: ctx.object,
					Target: ctx.target,
					Field:  field,
					Base:   nil,
					Ours:   toYAMLValue(o),
					Theirs: toYAMLValue(t),
				})
				out[k] = cloneAny(o)
			} else {
				m.addConflict(MergeConflict{
					Kind:   ConflictAddAdd,
					Scope:  ctx.scope,
					Layer:  ctx.layer,
					Object: ctx.object,
					Target: ctx.target,
					Field:  field,
					Base:   nil,
					Ours:   toYAMLValue(o),
					Theirs: toYAMLValue(t),
				})
				out[k] = cloneAny(o)
			}
		case hasB && !hasO && !hasT:
			st.mark(true, true)
		case hasB && !hasO && hasT:
			if anyEqual(b, t) {
				st.mark(true, false)
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   ctx.scope,
					Layer:   ctx.layer,
					Object:  ctx.object,
					Target:  ctx.target,
					Field:   field,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(b),
					Ours:    nil,
					Theirs:  toYAMLValue(t),
				})
			}
		case hasB && hasO && !hasT:
			if anyEqual(b, o) {
				st.mark(false, true)
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   ctx.scope,
					Layer:   ctx.layer,
					Object:  ctx.object,
					Target:  ctx.target,
					Field:   field,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(b),
					Ours:    toYAMLValue(o),
					Theirs:  nil,
				})
				out[k] = cloneAny(o)
			}
		case hasB && hasO && hasT:
			if anyEqual(o, t) {
				if !anyEqual(o, b) {
					st.mark(true, true)
				}
				out[k] = cloneAny(o)
			} else if anyEqual(o, b) {
				st.mark(false, true)
				out[k] = cloneAny(t)
			} else if anyEqual(t, b) {
				st.mark(true, false)
				out[k] = cloneAny(o)
			} else {
				bm, okB := b.(map[string]any)
				om, okO := o.(map[string]any)
				tm, okT := t.(map[string]any)
				if okB && okO && okT {
					out[k] = m.mergeAnyMap(st, ctx, field, bm, om, tm)
				} else {
					m.addConflict(MergeConflict{
						Kind:   ConflictField,
						Scope:  ctx.scope,
						Layer:  ctx.layer,
						Object: ctx.object,
						Target: ctx.target,
						Field:  field,
						Base:   toYAMLValue(b),
						Ours:   toYAMLValue(o),
						Theirs: toYAMLValue(t),
					})
					out[k] = cloneAny(o)
				}
			}
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// parentRef identifies where an object sits in the scene tree: either top-level
// inside a named layer (parent == "") or directly under a parent object ID
// (layer == "", inheriting its root ancestor's layer).
type parentRef struct {
	layer  string
	parent string
}

func (p parentRef) String() string {
	if p.parent != "" {
		return "object:" + p.parent
	}
	return "layer:" + p.layer
}

type indexedObj struct {
	doc   *ObjectDoc
	ref   parentRef
	layer string // effective layer name in that document
}

func indexMergeObjects(doc *SceneDoc) (map[string]indexedObj, map[parentRef][]string) {
	byID := make(map[string]indexedObj)
	order := make(map[parentRef][]string)
	for li := range doc.Layers {
		layer := &doc.Layers[li]
		var walk func(objs []ObjectDoc, ref parentRef)
		walk = func(objs []ObjectDoc, ref parentRef) {
			for i := range objs {
				o := &objs[i]
				byID[o.ID] = indexedObj{doc: o, ref: ref, layer: layer.Name}
				order[ref] = append(order[ref], o.ID)
				if len(o.Children) > 0 {
					walk(o.Children, parentRef{parent: o.ID})
				}
			}
		}
		walk(layer.Objects, parentRef{layer: layer.Name})
	}
	return byID, order
}

func indexLayers(doc *SceneDoc) (map[string]*LayerDoc, []string) {
	byName := make(map[string]*LayerDoc, len(doc.Layers))
	names := make([]string, 0, len(doc.Layers))
	for i := range doc.Layers {
		l := &doc.Layers[i]
		byName[l.Name] = l
		names = append(names, l.Name)
	}
	return byName, names
}

func (m *sceneMerger) mergeLayersAndObjects() []LayerDoc {
	baseLayers, baseLayerOrder := indexLayers(m.base)
	oursLayers, oursLayerOrder := indexLayers(m.ours)
	theirsLayers, theirsLayerOrder := indexLayers(m.theirs)

	baseObjs, baseChildOrder := indexMergeObjects(m.base)
	oursObjs, oursChildOrder := indexMergeObjects(m.ours)
	theirsObjs, theirsChildOrder := indexMergeObjects(m.theirs)

	// Step A: Merge all objects globally by ID.
	allObjIDs := unionKeys(baseObjs, oursObjs, theirsObjs)
	survivingObjs := make(map[string]*ObjectDoc)
	survivingParent := make(map[string]parentRef)
	deletedBySide := make(map[string]string) // id -> "ours" or "theirs"
	deleteModifyObjs := make(map[string]bool)

	for _, id := range allObjIDs {
		b, hasB := baseObjs[id]
		o, hasO := oursObjs[id]
		t, hasT := theirsObjs[id]

		switch {
		case !hasB && hasO && !hasT:
			survivingObjs[id] = cloneObjectOwn(o.doc)
			survivingParent[id] = o.ref
			m.addMerged("object", id, "ours", "added")

		case !hasB && !hasO && hasT:
			survivingObjs[id] = cloneObjectOwn(t.doc)
			survivingParent[id] = t.ref
			m.addMerged("object", id, "theirs", "added")

		case !hasB && hasO && hasT:
			if o.ref == t.ref && objectOwnEqual(o.doc, t.doc) {
				survivingObjs[id] = cloneObjectOwn(o.doc)
				survivingParent[id] = o.ref
				m.addMerged("object", id, "both", "added")
			} else {
				m.addConflict(MergeConflict{
					Kind:   ConflictAddAdd,
					Scope:  "object",
					Layer:  o.layer,
					Object: id,
					Base:   nil,
					Ours:   toYAMLValue(cloneObjectOwn(o.doc)),
					Theirs: toYAMLValue(cloneObjectOwn(t.doc)),
				})
				survivingObjs[id] = cloneObjectOwn(o.doc)
				survivingParent[id] = o.ref
			}

		case hasB && !hasO && !hasT:
			// Deleted on both sides.

		case hasB && !hasO && hasT:
			if t.ref == b.ref && objectOwnEqual(b.doc, t.doc) {
				deletedBySide[id] = "ours"
				m.addMerged("object", id, "ours", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "object",
					Layer:   b.layer,
					Object:  id,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(cloneObjectOwn(b.doc)),
					Ours:    nil,
					Theirs:  toYAMLValue(cloneObjectOwn(t.doc)),
				})
			}

		case hasB && hasO && !hasT:
			if o.ref == b.ref && objectOwnEqual(b.doc, o.doc) {
				deletedBySide[id] = "theirs"
				m.addMerged("object", id, "theirs", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "object",
					Layer:   b.layer,
					Object:  id,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(cloneObjectOwn(b.doc)),
					Ours:    toYAMLValue(cloneObjectOwn(o.doc)),
					Theirs:  nil,
				})
				deleteModifyObjs[id] = true
				survivingObjs[id] = cloneObjectOwn(o.doc)
				survivingParent[id] = o.ref
			}

		case hasB && hasO && hasT:
			// Merge parent/layer placement.
			moveTracker := sideTracker{}
			var finalRef parentRef
			switch {
			case o.ref == t.ref:
				if o.ref != b.ref {
					moveTracker.mark(true, true)
				}
				finalRef = o.ref
			case o.ref == b.ref:
				moveTracker.mark(false, true)
				finalRef = t.ref
			case t.ref == b.ref:
				moveTracker.mark(true, false)
				finalRef = o.ref
			default:
				field := "parent"
				if b.ref.parent == "" && o.ref.parent == "" && t.ref.parent == "" {
					field = "layer"
				}
				m.addConflict(MergeConflict{
					Kind:   ConflictMove,
					Scope:  "object",
					Layer:  b.layer,
					Object: id,
					Field:  field,
					Base:   formatLocation(b.layer, b.ref.parent),
					Ours:   formatLocation(o.layer, o.ref.parent),
					Theirs: formatLocation(t.layer, t.ref.parent),
				})
				finalRef = o.ref
			}

			// Determine effective layer label for conflict reporting.
			layerLabel := o.layer
			if finalRef.layer != "" {
				layerLabel = finalRef.layer
			}

			fieldTracker := sideTracker{}
			ctx := conflictCtx{scope: "object", layer: layerLabel, object: id}
			mergedObj := m.mergeObjectFields(&fieldTracker, ctx, b.doc, o.doc, t.doc)
			survivingObjs[id] = mergedObj
			survivingParent[id] = finalRef

			if side := moveTracker.side(); side != "" {
				m.addMerged("object", id, side, "moved")
			}
			if side := fieldTracker.side(); side != "" {
				m.addMerged("object", id, side, "changed")
			}
		}
	}

	// Step B: Merge layers by Name (metadata: Space, Order, Visible, Tilemap).
	allLayerNames := unionKeys(baseLayers, oursLayers, theirsLayers)
	survivingLayers := make(map[string]*LayerDoc)
	deletedLayerBySide := make(map[string]string)

	for _, name := range allLayerNames {
		b, hasB := baseLayers[name]
		o, hasO := oursLayers[name]
		t, hasT := theirsLayers[name]
		ctx := conflictCtx{scope: "layer", layer: name}

		switch {
		case !hasB && hasO && !hasT:
			survivingLayers[name] = cloneLayerMeta(o)
			m.addMerged("layer", name, "ours", "added")

		case !hasB && !hasO && hasT:
			survivingLayers[name] = cloneLayerMeta(t)
			m.addMerged("layer", name, "theirs", "added")

		case !hasB && hasO && hasT:
			if layerMetaEqual(o, t) {
				survivingLayers[name] = cloneLayerMeta(o)
				m.addMerged("layer", name, "both", "added")
			} else {
				// Both added a layer with the same name but differing metadata: merge metadata field by field (conflicts recorded per field).
				st := sideTracker{}
				zero := &LayerDoc{Name: name}
				survivingLayers[name] = m.mergeLayerMetaFields(&st, ctx, zero, o, t)
			}

		case hasB && !hasO && !hasT:
			// Deleted on both sides.

		case hasB && !hasO && hasT:
			if layerMetaEqual(b, t) {
				deletedLayerBySide[name] = "ours"
				m.addMerged("layer", name, "ours", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "layer",
					Layer:   name,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(cloneLayerMeta(b)),
					Ours:    nil,
					Theirs:  toYAMLValue(cloneLayerMeta(t)),
				})
			}

		case hasB && hasO && !hasT:
			if layerMetaEqual(b, o) {
				deletedLayerBySide[name] = "theirs"
				m.addMerged("layer", name, "theirs", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "layer",
					Layer:   name,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(cloneLayerMeta(b)),
					Ours:    toYAMLValue(cloneLayerMeta(o)),
					Theirs:  nil,
				})
				survivingLayers[name] = cloneLayerMeta(o)
			}

		case hasB && hasO && hasT:
			st := sideTracker{}
			survivingLayers[name] = m.mergeLayerMetaFields(&st, ctx, b, o, t)
			if side := st.side(); side != "" {
				m.addMerged("layer", name, side, "changed")
			}
		}
	}

	// Step C: Verify every surviving object resolves to a surviving layer without
	// dangling parents or reparenting cycles.
	dangling := make(map[string]bool)
	for _, id := range slices.Sorted(maps.Keys(survivingObjs)) {
		ref := survivingParent[id]
		if ref.parent != "" {
			if _, ok := survivingObjs[ref.parent]; !ok {
				if !deleteModifyObjs[id] {
					side := deletedBySide[ref.parent]
					if side == "" {
						side = "other"
					}
					m.addConflict(MergeConflict{
						Kind:    ConflictDeleteModify,
						Scope:   "object",
						Object:  id,
						Field:   "parent",
						Message: fmt.Sprintf("parent object %q was deleted on %s", ref.parent, side),
						Base:    parentLocationOrNil(baseObjs, id),
						Ours:    parentLocationOrNil(oursObjs, id),
						Theirs:  parentLocationOrNil(theirsObjs, id),
					})
				}
				dangling[id] = true
			}
		} else if _, ok := survivingLayers[ref.layer]; !ok {
			if !deleteModifyObjs[id] {
				side := deletedLayerBySide[ref.layer]
				if side == "" {
					side = "other"
				}
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "object",
					Layer:   ref.layer,
					Object:  id,
					Field:   "layer",
					Message: fmt.Sprintf("layer %q was deleted on %s", ref.layer, side),
					Base:    parentLocationOrNil(baseObjs, id),
					Ours:    parentLocationOrNil(oursObjs, id),
					Theirs:  parentLocationOrNil(theirsObjs, id),
				})
			}
			dangling[id] = true
		}
	}

	// Detect reparenting cycles among surviving objects.
	inCycle := make(map[string]bool)
	for _, id := range slices.Sorted(maps.Keys(survivingObjs)) {
		if dangling[id] || inCycle[id] {
			continue
		}
		visited := make(map[string]bool)
		cur := id
		for {
			if visited[cur] {
				// Mark all members of the cycle.
				cycleNode := cur
				for !inCycle[cycleNode] {
					inCycle[cycleNode] = true
					cycleNode = survivingParent[cycleNode].parent
				}
				break
			}
			visited[cur] = true
			ref := survivingParent[cur]
			if ref.parent == "" || dangling[ref.parent] {
				break
			}
			if _, ok := survivingObjs[ref.parent]; !ok {
				break
			}
			cur = ref.parent
		}
	}
	for _, id := range slices.Sorted(maps.Keys(inCycle)) {
		m.addConflict(MergeConflict{
			Kind:    ConflictMove,
			Scope:   "object",
			Object:  id,
			Field:   "parent",
			Message: fmt.Sprintf("reparenting object %q creates a cycle", id),
			Base:    parentLocationOrNil(baseObjs, id),
			Ours:    parentLocationOrNil(oursObjs, id),
			Theirs:  parentLocationOrNil(theirsObjs, id),
		})
	}

	// Step D: Group surviving children by parentRef and order deterministically.
	childrenByParent := make(map[parentRef][]string)
	for id, ref := range survivingParent {
		if dangling[id] || inCycle[id] {
			continue
		}
		childrenByParent[ref] = append(childrenByParent[ref], id)
	}
	for ref, ids := range childrenByParent {
		childrenByParent[ref] = mergeOrder(ids, baseChildOrder[ref], oursChildOrder[ref], theirsChildOrder[ref])
	}

	var buildChildren func(ref parentRef) []ObjectDoc
	buildChildren = func(ref parentRef) []ObjectDoc {
		ids := childrenByParent[ref]
		if len(ids) == 0 {
			return nil
		}
		out := make([]ObjectDoc, 0, len(ids))
		for _, id := range ids {
			obj := *survivingObjs[id]
			obj.Children = buildChildren(parentRef{parent: id})
			out = append(out, obj)
		}
		return out
	}

	survivingLayerNames := slices.Collect(maps.Keys(survivingLayers))
	orderedLayers := mergeOrder(survivingLayerNames, baseLayerOrder, oursLayerOrder, theirsLayerOrder)
	if len(orderedLayers) == 0 {
		return nil
	}
	layersOut := make([]LayerDoc, 0, len(orderedLayers))
	for _, name := range orderedLayers {
		l := *survivingLayers[name]
		l.Objects = buildChildren(parentRef{layer: name})
		layersOut = append(layersOut, l)
	}
	return layersOut
}

func formatLocation(layer, parent string) string {
	if parent == "" {
		return layer
	}
	return layer + "/" + parent
}

func parentLocationOrNil(idx map[string]indexedObj, id string) any {
	o, ok := idx[id]
	if !ok {
		return nil
	}
	return formatLocation(o.layer, o.ref.parent)
}

func (m *sceneMerger) mergeLayerMetaFields(st *sideTracker, ctx conflictCtx, b, o, t *LayerDoc) *LayerDoc {
	return &LayerDoc{
		Name:                 o.Name,
		Space:                mergeScalar(m, st, ctx, "space", b.Space, o.Space, t.Space),
		Order:                mergeScalar(m, st, ctx, "order", b.Order, o.Order, t.Order),
		Visible:              mergePtr(m, st, ctx, "visible", b.Visible, o.Visible, t.Visible),
		Tint:                 mergeScalar(m, st, ctx, "tint", b.Tint, o.Tint, t.Tint),
		Opacity:              mergePtr(m, st, ctx, "opacity", b.Opacity, o.Opacity, t.Opacity),
		ParallaxX:            mergePtr(m, st, ctx, "parallaxX", b.ParallaxX, o.ParallaxX, t.ParallaxX),
		ParallaxY:            mergePtr(m, st, ctx, "parallaxY", b.ParallaxY, o.ParallaxY, t.ParallaxY),
		AutoscrollX:          mergeScalar(m, st, ctx, "autoscrollX", b.AutoscrollX, o.AutoscrollX, t.AutoscrollX),
		AutoscrollY:          mergeScalar(m, st, ctx, "autoscrollY", b.AutoscrollY, o.AutoscrollY, t.AutoscrollY),
		Scale:                mergePtr(m, st, ctx, "scale", b.Scale, o.Scale, t.Scale),
		Rotation:             mergeScalar(m, st, ctx, "rotation", b.Rotation, o.Rotation, t.Rotation),
		VisibilityLayers:     mergeStringSlice(m, st, ctx, "visibilityLayers", b.VisibilityLayers, o.VisibilityLayers, t.VisibilityLayers),
		LightMask:            mergePtr(m, st, ctx, "lightMask", b.LightMask, o.LightMask, t.LightMask),
		RepeatX:              mergeScalar(m, st, ctx, "repeatX", b.RepeatX, o.RepeatX, t.RepeatX),
		RepeatY:              mergeScalar(m, st, ctx, "repeatY", b.RepeatY, o.RepeatY, t.RepeatY),
		RepeatWidth:          mergeScalar(m, st, ctx, "repeatWidth", b.RepeatWidth, o.RepeatWidth, t.RepeatWidth),
		RepeatHeight:         mergeScalar(m, st, ctx, "repeatHeight", b.RepeatHeight, o.RepeatHeight, t.RepeatHeight),
		IgnoreCameraZoom:     mergeScalar(m, st, ctx, "ignoreCameraZoom", b.IgnoreCameraZoom, o.IgnoreCameraZoom, t.IgnoreCameraZoom),
		IgnoreCameraRotation: mergeScalar(m, st, ctx, "ignoreCameraRotation", b.IgnoreCameraRotation, o.IgnoreCameraRotation, t.IgnoreCameraRotation),
		LimitBeginX:          mergePtr(m, st, ctx, "limitBeginX", b.LimitBeginX, o.LimitBeginX, t.LimitBeginX),
		LimitBeginY:          mergePtr(m, st, ctx, "limitBeginY", b.LimitBeginY, o.LimitBeginY, t.LimitBeginY),
		LimitEndX:            mergePtr(m, st, ctx, "limitEndX", b.LimitEndX, o.LimitEndX, t.LimitEndX),
		LimitEndY:            mergePtr(m, st, ctx, "limitEndY", b.LimitEndY, o.LimitEndY, t.LimitEndY),
		FollowViewport:       mergeScalar(m, st, ctx, "followViewport", b.FollowViewport, o.FollowViewport, t.FollowViewport),
		FollowViewportScale:  mergeScalar(m, st, ctx, "followViewportScale", b.FollowViewportScale, o.FollowViewportScale, t.FollowViewportScale),
		Isolate:              mergeScalar(m, st, ctx, "isolate", b.Isolate, o.Isolate, t.Isolate),
		CacheAsTexture:       mergeScalar(m, st, ctx, "cacheAsTexture", b.CacheAsTexture, o.CacheAsTexture, t.CacheAsTexture),
		YSort:                mergeScalar(m, st, ctx, "ySort", b.YSort, o.YSort, t.YSort),
		YSortOrigin:          mergeScalar(m, st, ctx, "ySortOrigin", b.YSortOrigin, o.YSortOrigin, t.YSortOrigin),
		Tilemap:              m.mergeTilemap(st, ctx, "tilemap", b.Tilemap, o.Tilemap, t.Tilemap),
	}
}

func (m *sceneMerger) mergeObjectFields(st *sideTracker, ctx conflictCtx, b, o, t *ObjectDoc) *ObjectDoc {
	return &ObjectDoc{
		ID:                    o.ID,
		Name:                  mergeScalar(m, st, ctx, "name", b.Name, o.Name, t.Name),
		Prefab:                mergeScalar(m, st, ctx, "prefab", b.Prefab, o.Prefab, t.Prefab),
		Groups:                m.mergeGroups(st, ctx, "groups", b.Groups, o.Groups, t.Groups),
		X:                     mergeScalar(m, st, ctx, "x", b.X, o.X, t.X),
		Y:                     mergeScalar(m, st, ctx, "y", b.Y, o.Y, t.Y),
		PosZ:                  mergeScalar(m, st, ctx, "posZ", b.PosZ, o.PosZ, t.PosZ),
		OriginX:               mergeScalar(m, st, ctx, "originX", b.OriginX, o.OriginX, t.OriginX),
		OriginY:               mergeScalar(m, st, ctx, "originY", b.OriginY, o.OriginY, t.OriginY),
		Rotation:              mergeScalar(m, st, ctx, "rotation", b.Rotation, o.Rotation, t.Rotation),
		RotX:                  mergeScalar(m, st, ctx, "rotX", b.RotX, o.RotX, t.RotX),
		RotY:                  mergeScalar(m, st, ctx, "rotY", b.RotY, o.RotY, t.RotY),
		RotZ:                  mergeScalar(m, st, ctx, "rotZ", b.RotZ, o.RotZ, t.RotZ),
		ScaleX:                mergePtr(m, st, ctx, "scaleX", b.ScaleX, o.ScaleX, t.ScaleX),
		ScaleY:                mergePtr(m, st, ctx, "scaleY", b.ScaleY, o.ScaleY, t.ScaleY),
		ScaleZ:                mergePtr(m, st, ctx, "scaleZ", b.ScaleZ, o.ScaleZ, t.ScaleZ),
		SkewX:                 mergeScalar(m, st, ctx, "skewX", b.SkewX, o.SkewX, t.SkewX),
		SkewY:                 mergeScalar(m, st, ctx, "skewY", b.SkewY, o.SkewY, t.SkewY),
		TopLevel:              mergeScalar(m, st, ctx, "topLevel", b.TopLevel, o.TopLevel, t.TopLevel),
		Limits:                m.mergeTransformLimits(st, ctx, "limits", b.Limits, o.Limits, t.Limits),
		Depth:                 mergeScalar(m, st, ctx, "depth", b.Depth, o.Depth, t.Depth),
		Mesh:                  mergeScalar(m, st, ctx, "mesh", b.Mesh, o.Mesh, t.Mesh),
		Subdivide:             mergePtr(m, st, ctx, "subdivide", b.Subdivide, o.Subdivide, t.Subdivide),
		Model:                 mergeScalar(m, st, ctx, "model", b.Model, o.Model, t.Model),
		ModelNode:             mergeScalar(m, st, ctx, "modelNode", b.ModelNode, o.ModelNode, t.ModelNode),
		ModelMesh:             mergeScalar(m, st, ctx, "modelMesh", b.ModelMesh, o.ModelMesh, t.ModelMesh),
		MorphWeights:          mergeMorphWeights(m, st, ctx, "morphWeights", b.MorphWeights, o.MorphWeights, t.MorphWeights),
		NodeMasks:             mergeNodeMasks(m, st, ctx, "nodeMasks", b.NodeMasks, o.NodeMasks, t.NodeMasks),
		GridMap:               mergeScalar(m, st, ctx, "gridMap", b.GridMap, o.GridMap, t.GridMap),
		GridMapColliders:      mergeScalar(m, st, ctx, "gridMapColliders", b.GridMapColliders, o.GridMapColliders, t.GridMapColliders),
		Array:                 mergePtr(m, st, ctx, "array", b.Array, o.Array, t.Array),
		Terrain:               mergeScalar(m, st, ctx, "terrain", b.Terrain, o.Terrain, t.Terrain),
		Occluder:              m.mergeOccluder(st, ctx, "occluder", b.Occluder, o.Occluder, t.Occluder),
		CastShadow:            mergeScalar(m, st, ctx, "castShadow", b.CastShadow, o.CastShadow, t.CastShadow),
		RayVisibility:         m.mergeRayVisibility(st, ctx, "rayVisibility", b.RayVisibility, o.RayVisibility, t.RayVisibility),
		Holdout:               mergeScalar(m, st, ctx, "holdout", b.Holdout, o.Holdout, t.Holdout),
		ShadowCatcher:         mergeScalar(m, st, ctx, "shadowCatcher", b.ShadowCatcher, o.ShadowCatcher, t.ShadowCatcher),
		ReceiveShadow:         mergePtr(m, st, ctx, "receiveShadow", b.ReceiveShadow, o.ReceiveShadow, t.ReceiveShadow),
		Layers:                mergeScalar(m, st, ctx, "layers", b.Layers, o.Layers, t.Layers),
		VisibilityRange:       m.mergeVisibilityRange(st, ctx, "visibilityRange", b.VisibilityRange, o.VisibilityRange, t.VisibilityRange),
		SkipOcclusion:         mergeScalar(m, st, ctx, "skipOcclusion", b.SkipOcclusion, o.SkipOcclusion, t.SkipOcclusion),
		Deform:                m.mergeDeforms(st, ctx, "deform", b.Deform, o.Deform, t.Deform),
		ExtraCullMargin:       mergeScalar(m, st, ctx, "extraCullMargin", b.ExtraCullMargin, o.ExtraCullMargin, t.ExtraCullMargin),
		FlipX:                 mergeScalar(m, st, ctx, "flipX", b.FlipX, o.FlipX, t.FlipX),
		FlipY:                 mergeScalar(m, st, ctx, "flipY", b.FlipY, o.FlipY, t.FlipY),
		Alpha:                 mergePtr(m, st, ctx, "alpha", b.Alpha, o.Alpha, t.Alpha),
		Modulate:              mergeScalar(m, st, ctx, "modulate", b.Modulate, o.Modulate, t.Modulate),
		SelfModulate:          mergeScalar(m, st, ctx, "selfModulate", b.SelfModulate, o.SelfModulate, t.SelfModulate),
		Visible:               mergePtr(m, st, ctx, "visible", b.Visible, o.Visible, t.Visible),
		VisibilityLayers:      mergeStringSlice(m, st, ctx, "visibilityLayers", b.VisibilityLayers, o.VisibilityLayers, t.VisibilityLayers),
		Tint:                  mergeScalar(m, st, ctx, "tint", b.Tint, o.Tint, t.Tint),
		LightMask:             mergePtr(m, st, ctx, "lightMask", b.LightMask, o.LightMask, t.LightMask),
		ClipChildren:          mergeScalar(m, st, ctx, "clipChildren", b.ClipChildren, o.ClipChildren, t.ClipChildren),
		CanvasGroup:           m.mergeCanvasGroup(st, ctx, "canvasGroup", b.CanvasGroup, o.CanvasGroup, t.CanvasGroup),
		BackBufferCopy:        m.mergeBackBufferCopy(st, ctx, "backBufferCopy", b.BackBufferCopy, o.BackBufferCopy, t.BackBufferCopy),
		Graphics2D:            m.mergeGraphics2D(st, ctx, "graphics2d", b.Graphics2D, o.Graphics2D, t.Graphics2D),
		Z:                     mergeScalar(m, st, ctx, "z", b.Z, o.Z, t.Z),
		ZAsRelative:           mergeScalar(m, st, ctx, "zAsRelative", b.ZAsRelative, o.ZAsRelative, t.ZAsRelative),
		YSort:                 mergeScalar(m, st, ctx, "ySort", b.YSort, o.YSort, t.YSort),
		YSortOrigin:           mergeScalar(m, st, ctx, "ySortOrigin", b.YSortOrigin, o.YSortOrigin, t.YSortOrigin),
		Sprite:                m.mergeSprite(st, ctx, "sprite", b.Sprite, o.Sprite, t.Sprite),
		Material:              mergeScalar(m, st, ctx, "material", b.Material, o.Material, t.Material),
		LocalMaterial:         mergeScalar(m, st, ctx, "localMaterial", b.LocalMaterial, o.LocalMaterial, t.LocalMaterial),
		MaterialOverlay:       mergeScalar(m, st, ctx, "materialOverlay", b.MaterialOverlay, o.MaterialOverlay, t.MaterialOverlay),
		ShaderParams:          mergeShaderParams(m, st, ctx, "shaderParams", b.ShaderParams, o.ShaderParams, t.ShaderParams),
		Particles:             m.mergeParticles(st, ctx, "particles", b.Particles, o.Particles, t.Particles),
		Light:                 m.mergeLight(st, ctx, "light", b.Light, o.Light, t.Light),
		Camera:                m.mergeCamera3D(st, ctx, "camera", b.Camera, o.Camera, t.Camera),
		ReflectionProbe:       m.mergeReflectionProbe(st, ctx, "reflectionProbe", b.ReflectionProbe, o.ReflectionProbe, t.ReflectionProbe),
		PlanarReflectionProbe: m.mergePlanarReflectionProbe(st, ctx, "planarReflectionProbe", b.PlanarReflectionProbe, o.PlanarReflectionProbe, t.PlanarReflectionProbe),
		LightProbeGrid:        m.mergeLightProbeGrid(st, ctx, "lightProbeGrid", b.LightProbeGrid, o.LightProbeGrid, t.LightProbeGrid),
		FogVolume:             m.mergeFogVolume(st, ctx, "fogVolume", b.FogVolume, o.FogVolume, t.FogVolume),
		SmokeDomain:           m.mergeSmokeDomain(st, ctx, "smokeDomain", b.SmokeDomain, o.SmokeDomain, t.SmokeDomain),
		LiquidDomain:          m.mergeLiquidDomain(st, ctx, "liquidDomain", b.LiquidDomain, o.LiquidDomain, t.LiquidDomain),
		SoftBody3D:            m.mergeSoftBody3D(st, ctx, "softBody3d", b.SoftBody3D, o.SoftBody3D, t.SoftBody3D),
		CSG:                   mergeScene3DPtr(m, st, ctx, "csg", b.CSG, o.CSG, t.CSG),
		Skin:                  mergeScene3DPtr(m, st, ctx, "skin", b.Skin, o.Skin, t.Skin),
		Sound:                 mergeScene3DPtr(m, st, ctx, "sound", b.Sound, o.Sound, t.Sound),
		SoundZone:             mergePtr(m, st, ctx, "soundZone", b.SoundZone, o.SoundZone, t.SoundZone),
		SoundPortal:           mergeScene3DPtr(m, st, ctx, "soundPortal", b.SoundPortal, o.SoundPortal, t.SoundPortal),
		AcousticMaterial:      mergeScene3DPtr(m, st, ctx, "acousticMaterial", b.AcousticMaterial, o.AcousticMaterial, t.AcousticMaterial),
		Lightmap:              mergePtr(m, st, ctx, "lightmap", b.Lightmap, o.Lightmap, t.Lightmap),
		Decal:                 mergeScene3DPtr(m, st, ctx, "decal", b.Decal, o.Decal, t.Decal),
		Fur:                   mergePtr(m, st, ctx, "fur", b.Fur, o.Fur, t.Fur),
		Particles3D:           m.mergeParticles3D(st, ctx, "particles3d", b.Particles3D, o.Particles3D, t.Particles3D),
		Label3D:               mergeScene3DPtr(m, st, ctx, "label3d", b.Label3D, o.Label3D, t.Label3D),
		Sprite3D:              mergeScene3DPtr(m, st, ctx, "sprite3d", b.Sprite3D, o.Sprite3D, t.Sprite3D),
		Path3D:                mergeScene3DPtr(m, st, ctx, "path3d", b.Path3D, o.Path3D, t.Path3D),
		Script:                m.mergeScript(st, ctx, "script", b.Script, o.Script, t.Script),
		Components:            m.mergeAnyMap(st, ctx, "components", b.Components, o.Components, t.Components),
		Properties:            m.mergeAnyMap(st, ctx, "properties", b.Properties, o.Properties, t.Properties),
		Parameters:            m.mergeAnyMap(st, ctx, "parameters", b.Parameters, o.Parameters, t.Parameters),
		AlwaysLoaded:          mergeScalar(m, st, ctx, "alwaysLoaded", b.AlwaysLoaded, o.AlwaysLoaded, t.AlwaysLoaded),
		Grid:                  mergeScalar(m, st, ctx, "grid", b.Grid, o.Grid, t.Grid),
		DataLayers:            m.mergeStringSlice(st, ctx, "dataLayers", b.DataLayers, o.DataLayers, t.DataLayers),
		Scene:                 mergeScalar(m, st, ctx, "scene", b.Scene, o.Scene, t.Scene),
		Overrides:             m.mergeObjectOverrides(st, ctx, "overrides", b.Overrides, o.Overrides, t.Overrides),

		ModelLights:         mergeScalar(m, st, ctx, "modelLights", b.ModelLights, o.ModelLights, t.ModelLights),
		ModelLightIntensity: mergePtr(m, st, ctx, "modelLightIntensity", b.ModelLightIntensity, o.ModelLightIntensity, t.ModelLightIntensity),
	}
}

type connKey struct {
	from    string
	event   string
	to      string
	handler string
	occ     int
}

func (k connKey) String() string {
	s := fmt.Sprintf("%s.%s -> %s.%s", k.from, k.event, k.to, k.handler)
	if k.occ > 0 {
		return fmt.Sprintf("%s#%d", s, k.occ+1)
	}
	return s
}

func indexConnections(conns []ConnectionDoc) (map[connKey]ConnectionDoc, []connKey) {
	byKey := make(map[connKey]ConnectionDoc, len(conns))
	order := make([]connKey, 0, len(conns))
	seen := make(map[connKey]int, len(conns))
	for _, c := range conns {
		baseKey := connKey{from: c.From, event: c.Event, to: c.To, handler: c.Handler}
		occ := seen[baseKey]
		seen[baseKey] = occ + 1
		k := connKey{from: c.From, event: c.Event, to: c.To, handler: c.Handler, occ: occ}
		byKey[k] = c
		order = append(order, k)
	}
	return byKey, order
}

func (m *sceneMerger) mergeConnections() []ConnectionDoc {
	baseMap, baseOrder := indexConnections(m.base.Connections)
	oursMap, oursOrder := indexConnections(m.ours.Connections)
	theirsMap, theirsOrder := indexConnections(m.theirs.Connections)

	keys := unionConnKeys(baseMap, oursMap, theirsMap)
	if len(keys) == 0 {
		return nil
	}

	surviving := make(map[connKey]ConnectionDoc)
	for _, k := range keys {
		b, hasB := baseMap[k]
		o, hasO := oursMap[k]
		t, hasT := theirsMap[k]
		label := k.String()
		ctx := conflictCtx{scope: "connection", target: label}

		switch {
		case !hasB && hasO && !hasT:
			surviving[k] = cloneConnection(o)
			m.addMerged("connection", label, "ours", "added")

		case !hasB && !hasO && hasT:
			surviving[k] = cloneConnection(t)
			m.addMerged("connection", label, "theirs", "added")

		case !hasB && hasO && hasT:
			if connectionEqual(o, t) {
				surviving[k] = cloneConnection(o)
				m.addMerged("connection", label, "both", "added")
			} else {
				m.addConflict(MergeConflict{
					Kind:   ConflictAddAdd,
					Scope:  "connection",
					Target: label,
					Base:   nil,
					Ours:   toYAMLValue(o),
					Theirs: toYAMLValue(t),
				})
				surviving[k] = cloneConnection(o)
			}

		case hasB && !hasO && !hasT:
			// Deleted on both sides.

		case hasB && !hasO && hasT:
			if connectionEqual(b, t) {
				m.addMerged("connection", label, "ours", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "connection",
					Target:  label,
					Message: "deleted on ours, modified on theirs",
					Base:    toYAMLValue(b),
					Ours:    nil,
					Theirs:  toYAMLValue(t),
				})
			}

		case hasB && hasO && !hasT:
			if connectionEqual(b, o) {
				m.addMerged("connection", label, "theirs", "deleted")
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "connection",
					Target:  label,
					Message: "modified on ours, deleted on theirs",
					Base:    toYAMLValue(b),
					Ours:    toYAMLValue(o),
					Theirs:  nil,
				})
				surviving[k] = cloneConnection(o)
			}

		case hasB && hasO && hasT:
			st := sideTracker{}
			merged := ConnectionDoc{
				From:    o.From,
				Event:   o.Event,
				To:      o.To,
				Handler: o.Handler,
				Args:    m.mergeAnyMap(&st, ctx, "args", b.Args, o.Args, t.Args),
				Once:    mergeScalar(m, &st, ctx, "once", b.Once, o.Once, t.Once),
				When:    mergeScalar(m, &st, ctx, "when", b.When, o.When, t.When),
			}
			surviving[k] = merged
			if side := st.side(); side != "" {
				m.addMerged("connection", label, side, "changed")
			}
		}
	}

	if len(surviving) == 0 {
		return nil
	}
	ordered := mergeConnOrder(surviving, baseOrder, oursOrder, theirsOrder)
	out := make([]ConnectionDoc, 0, len(ordered))
	for _, k := range ordered {
		out = append(out, surviving[k])
	}
	return out
}

// mergeOrder deterministically orders surviving string IDs using base, ours and
// theirs orders: if ours kept base's relative order for common items while
// theirs reordered them, theirs's order leads; otherwise ours's order leads,
// with theirs-only additions inserted after their nearest surviving predecessor
// in theirs (or at the end).
func mergeOrder(surviving, baseOrder, oursOrder, theirsOrder []string) []string {
	keep := make(map[string]bool, len(surviving))
	for _, id := range surviving {
		keep[id] = true
	}
	filter := func(seq []string) []string {
		var res []string
		for _, id := range seq {
			if keep[id] {
				res = append(res, id)
			}
		}
		return res
	}
	b := filter(baseOrder)
	o := filter(oursOrder)
	t := filter(theirsOrder)

	// Check whether only theirs reordered the surviving base elements.
	primary, secondary := o, t
	if len(b) > 1 {
		bSet := make(map[string]bool, len(b))
		for _, id := range b {
			bSet[id] = true
		}
		oBase := filterSet(o, bSet)
		tBase := filterSet(t, bSet)
		if slices.Equal(oBase, b) && !slices.Equal(tBase, b) {
			primary, secondary = t, o
		}
	}

	result := slices.Clone(primary)
	inResult := make(map[string]bool, len(result))
	for _, id := range result {
		inResult[id] = true
	}

	// Insert remaining items from secondary in secondary's order, placing each
	// right after its nearest preceding item from secondary already in result.
	for i, id := range secondary {
		if inResult[id] {
			continue
		}
		insertAt := len(result)
		for j := i - 1; j >= 0; j-- {
			if pos := slices.Index(result, secondary[j]); pos >= 0 {
				insertAt = pos + 1
				break
			}
		}
		result = slices.Insert(result, insertAt, id)
		inResult[id] = true
	}

	// Append any remaining surviving IDs (e.g. moved in from elsewhere) in sorted order.
	var rest []string
	for _, id := range surviving {
		if !inResult[id] {
			rest = append(rest, id)
		}
	}
	slices.Sort(rest)
	return append(result, rest...)
}

func filterSet(seq []string, set map[string]bool) []string {
	var out []string
	for _, id := range seq {
		if set[id] {
			out = append(out, id)
		}
	}
	return out
}

func mergeConnOrder(surviving map[connKey]ConnectionDoc, baseOrder, oursOrder, theirsOrder []connKey) []connKey {
	toStr := func(ks []connKey) []string {
		out := make([]string, len(ks))
		for i, k := range ks {
			out[i] = k.String()
		}
		return out
	}
	byStr := make(map[string]connKey, len(surviving))
	survStr := make([]string, 0, len(surviving))
	for k := range surviving {
		s := k.String()
		byStr[s] = k
		survStr = append(survStr, s)
	}
	orderedStr := mergeOrder(survStr, toStr(baseOrder), toStr(oursOrder), toStr(theirsOrder))
	out := make([]connKey, 0, len(orderedStr))
	for _, s := range orderedStr {
		out = append(out, byStr[s])
	}
	return out
}

func unionKeys[V any](a, b, c map[string]V) []string {
	set := make(map[string]struct{}, len(a)+len(b)+len(c))
	for k := range a {
		set[k] = struct{}{}
	}
	for k := range b {
		set[k] = struct{}{}
	}
	for k := range c {
		set[k] = struct{}{}
	}
	return slices.Sorted(maps.Keys(set))
}

func unionConnKeys(a, b, c map[connKey]ConnectionDoc) []connKey {
	set := make(map[connKey]struct{}, len(a)+len(b)+len(c))
	for k := range a {
		set[k] = struct{}{}
	}
	for k := range b {
		set[k] = struct{}{}
	}
	for k := range c {
		set[k] = struct{}{}
	}
	keys := slices.Collect(maps.Keys(set))
	slices.SortFunc(keys, func(x, y connKey) int {
		return strings.Compare(x.String(), y.String())
	})
	return keys
}

// --- Equality & cloning helpers ---

func cameraEqual(a, b *CameraDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.X == b.X && a.Y == b.Y && a.Rotation == b.Rotation &&
		ptrEqual(a.Zoom, b.Zoom) && boundsEqual(a.Bounds, b.Bounds) &&
		cameraFollowEqual(a.Follow, b.Follow) && cameraShakeEqual(a.Shake, b.Shake)
}

func cameraFollowEqual(a, b *CameraFollowDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.OffsetX == b.OffsetX && a.OffsetY == b.OffsetY &&
		cameraDeadZoneEqual(a.DeadZone, b.DeadZone) &&
		a.LookAheadX == b.LookAheadX && a.LookAheadY == b.LookAheadY &&
		a.MaxLookAhead == b.MaxLookAhead &&
		a.PositionSpeed == b.PositionSpeed && a.RotationSpeed == b.RotationSpeed &&
		a.ZoomSpeed == b.ZoomSpeed && a.LimitSpeed == b.LimitSpeed &&
		a.FollowRotation == b.FollowRotation
}

func cameraDeadZoneEqual(a, b *CameraDeadZoneDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func cameraShakeEqual(a, b *CameraShakeDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func renderEqual(a, b *RenderDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Resolution, b.Resolution) &&
		ptrEqual(a.PixelAspect, b.PixelAspect) &&
		ptrEqual(a.FPS, b.FPS) &&
		ptrEqual(a.FrameRange, b.FrameRange)
}

func physics3DEqual(a, b *Physics3DDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Gravity, b.Gravity) &&
		ptrEqual(a.SolverIterations, b.SolverIterations) &&
		ptrEqual(a.Substeps, b.Substeps) &&
		ptrEqual(a.FixedStep, b.FixedStep)
}

func lighting2DEqual(a, b *Lighting2DDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Mode == b.Mode &&
		ptrEqual(a.BufferScale, b.BufferScale) &&
		a.LightComposite == b.LightComposite
}

func boundsEqual(a, b *BoundsDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func environmentEqual(a, b *EnvironmentDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return skyEqual(a.Sky, b.Sky) &&
		a.AmbientColor == b.AmbientColor &&
		ptrEqual(a.AmbientIntensity, b.AmbientIntensity) &&
		hemisphereEqual(a.Hemisphere, b.Hemisphere) &&
		ptrEqual(a.IBLIntensity, b.IBLIntensity) &&
		a.BackgroundBlurriness == b.BackgroundBlurriness &&
		ptrEqual(a.BackgroundIntensity, b.BackgroundIntensity) &&
		fogEqual(a.Fog, b.Fog) &&
		a.Tonemapping == b.Tonemapping &&
		ptrEqual(a.Exposure, b.Exposure) &&
		colorAdjustEqual(a.Adjustments, b.Adjustments) &&
		autoExposureEqual(a.AutoExposure, b.AutoExposure) &&
		ssrEqual(a.SSR, b.SSR) &&
		glowEqual(a.Glow, b.Glow) &&
		ptrEqual(a.SSAO, b.SSAO) &&
		a.Antialiasing == b.Antialiasing &&
		lensEqual(a.Lens, b.Lens) &&
		screenEffectsEqual(a.ScreenEffects, b.ScreenEffects)
}

func lensEqual(a, b *LensDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return lensDistortionEqual(a.Distortion, b.Distortion) &&
		a.ChromaticAberration == b.ChromaticAberration &&
		lensVignetteEqual(a.Vignette, b.Vignette) &&
		filmGrainEqual(a.Grain, b.Grain)
}

func lensDistortionEqual(a, b *LensDistortionDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.K1 == b.K1 &&
		a.K2 == b.K2 &&
		ptrEqual(a.Scale, b.Scale)
}

func lensVignetteEqual(a, b *LensVignetteDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Strength == b.Strength &&
		ptrEqual(a.Radius, b.Radius) &&
		ptrEqual(a.Softness, b.Softness) &&
		a.Color == b.Color
}

func filmGrainEqual(a, b *FilmGrainDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Strength == b.Strength &&
		ptrEqual(a.Size, b.Size) &&
		a.Seed == b.Seed
}

func screenEffectsEqual(a, b []ScreenEffectDoc) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Effect != b[i].Effect || !anyMapEqual(a[i].Uniforms, b[i].Uniforms) {
			return false
		}
	}
	return true
}

func mergeScreenEffects(m *sceneMerger, st *sideTracker, ctx conflictCtx, base, ours, theirs []ScreenEffectDoc) []ScreenEffectDoc {
	if screenEffectsEqual(ours, theirs) {
		if !screenEffectsEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneScreenEffects(ours)
	}
	if screenEffectsEqual(ours, base) {
		st.mark(false, true)
		return cloneScreenEffects(theirs)
	}
	if screenEffectsEqual(theirs, base) {
		st.mark(true, false)
		return cloneScreenEffects(ours)
	}
	m.addConflict(MergeConflict{Kind: ConflictField, Scope: ctx.scope, Field: "environment.screenEffects", Base: toYAMLValue(base), Ours: toYAMLValue(ours), Theirs: toYAMLValue(theirs)})
	return cloneScreenEffects(ours)
}

func colorAdjustEqual(a, b *ColorAdjustDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Brightness == b.Brightness &&
		a.Contrast == b.Contrast &&
		a.Saturation == b.Saturation &&
		a.Temperature == b.Temperature &&
		a.Tint == b.Tint &&
		a.Lift == b.Lift &&
		a.Gamma == b.Gamma &&
		a.Gain == b.Gain &&
		a.HueShift == b.HueShift &&
		a.LUT == b.LUT &&
		ptrEqual(a.LUTStrength, b.LUTStrength)
}

func autoExposureEqual(a, b *AutoExposureDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Enabled, b.Enabled) &&
		a.MinEV == b.MinEV &&
		a.MaxEV == b.MaxEV &&
		a.Speed == b.Speed &&
		a.Scale == b.Scale
}

func ssrEqual(a, b *SSRDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Enabled, b.Enabled) &&
		a.MaxSteps == b.MaxSteps &&
		a.FadeIn == b.FadeIn &&
		a.FadeOut == b.FadeOut &&
		a.DepthTolerance == b.DepthTolerance &&
		ptrEqual(a.RoughnessCutoff, b.RoughnessCutoff)
}

func glowEqual(a, b *GlowDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Intensity, b.Intensity) &&
		ptrEqual(a.Threshold, b.Threshold) &&
		ptrEqual(a.SoftKnee, b.SoftKnee) &&
		a.Radius == b.Radius &&
		a.HalfRes == b.HalfRes
}

func hemisphereEqual(a, b *HemisphereDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.SkyColor == b.SkyColor &&
		ptrEqual(a.SkyColorLinear, b.SkyColorLinear) &&
		a.GroundColor == b.GroundColor &&
		ptrEqual(a.GroundColorLinear, b.GroundColorLinear) &&
		ptrEqual(a.Intensity, b.Intensity) &&
		a.Up == b.Up
}

func skyEqual(a, b *SkyDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	x, y := *a, *b
	x.Atmosphere, y.Atmosphere = nil, nil
	x.GroundProjection, y.GroundProjection = nil, nil
	return x == y && skyAtmosphereEqual(a.Atmosphere, b.Atmosphere) && groundProjectionEqual(a.GroundProjection, b.GroundProjection)
}

func skyAtmosphereEqual(a, b *SkyAtmosphereDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.PlanetRadius, b.PlanetRadius) &&
		ptrEqual(a.AtmosphereHeight, b.AtmosphereHeight) &&
		ptrEqual(a.ObserverAltitude, b.ObserverAltitude) &&
		ptrEqual(a.RayleighScattering, b.RayleighScattering) &&
		ptrEqual(a.RayleighScaleHeight, b.RayleighScaleHeight) &&
		ptrEqual(a.MieScattering, b.MieScattering) &&
		ptrEqual(a.MieScaleHeight, b.MieScaleHeight) &&
		ptrEqual(a.MieG, b.MieG) &&
		ptrEqual(a.OzoneAbsorption, b.OzoneAbsorption)
}

func groundProjectionEqual(a, b *GroundProjectionDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func fogEqual(a, b *FogDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Mode == b.Mode &&
		a.Color == b.Color &&
		a.Start == b.Start &&
		a.End == b.End &&
		a.Density == b.Density &&
		ptrEqual(a.MaxOpacity, b.MaxOpacity) &&
		a.HeightEnabled == b.HeightEnabled &&
		a.HeightBase == b.HeightBase &&
		a.HeightFalloff == b.HeightFalloff &&
		a.HeightDensity == b.HeightDensity
}

func lightEqual(a, b *LightDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Kind == b.Kind &&
		a.Color == b.Color &&
		ptrEqual(a.ColorLinear, b.ColorLinear) &&
		a.GroundColor == b.GroundColor &&
		ptrEqual(a.GroundColorLinear, b.GroundColorLinear) &&
		ptrEqual(a.Temperature, b.Temperature) &&
		ptrEqual(a.Intensity, b.Intensity) &&
		a.Range == b.Range &&
		a.Size == b.Size &&
		a.Shape == b.Shape &&
		a.TwoSided == b.TwoSided &&
		a.Angle == b.Angle &&
		a.Radius == b.Radius &&
		ptrEqual(a.Spread, b.Spread) &&
		ptrEqual(a.Specular, b.Specular) &&
		a.Portal == b.Portal &&
		a.InnerCone == b.InnerCone &&
		ptrEqual(a.OuterCone, b.OuterCone) &&
		a.Shadows == b.Shadows &&
		a.LightMask == b.LightMask &&
		a.ShadowMask == b.ShadowMask &&
		a.Bake == b.Bake &&
		a.Shadow == b.Shadow &&
		a.Fade == b.Fade &&
		a.Projector == b.Projector
}

func transformLimitEqual(a, b TransformLimit) bool {
	return ptrEqual(a.Min, b.Min) && ptrEqual(a.Max, b.Max)
}

func transformLimitsEqual(a, b map[string]TransformLimit) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !transformLimitEqual(va, vb) {
			return false
		}
	}
	return true
}

func visibilityRangeEqual(a, b *VisibilityRangeDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func scriptEqual(a, b *ScriptDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Path == b.Path &&
		ptrEqual(a.Enabled, b.Enabled) &&
		anyMapEqual(a.Props, b.Props)
}

func canvasGroupEqual(a, b *CanvasGroupDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Alpha, b.Alpha) &&
		a.Tint == b.Tint &&
		a.Blend == b.Blend &&
		ptrEqual(a.Bounds, b.Bounds) &&
		a.Padding == b.Padding &&
		ptrEqual(a.Scale, b.Scale) &&
		a.CacheAsTexture == b.CacheAsTexture
}

func backBufferCopyEqual(a, b *BackBufferCopyDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Mode == b.Mode &&
		ptrEqual(a.Rect, b.Rect) &&
		a.Padding == b.Padding &&
		ptrEqual(a.Scale, b.Scale)
}

func graphics2DEqual(a, b *Graphics2DDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return reflect.DeepEqual(a, b)
}

func camera3DEqual(a, b *Camera3DDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Projection == b.Projection &&
		ptrEqual(a.FOV, b.FOV) &&
		ptrEqual(a.FocalLength, b.FocalLength) &&
		ptrEqual(a.SensorWidth, b.SensorWidth) &&
		ptrEqual(a.SensorHeight, b.SensorHeight) &&
		a.SensorFit == b.SensorFit &&
		ptrEqual(a.OrthoHeight, b.OrthoHeight) &&
		ptrEqual(a.OrthoLeft, b.OrthoLeft) &&
		ptrEqual(a.OrthoRight, b.OrthoRight) &&
		ptrEqual(a.OrthoBottom, b.OrthoBottom) &&
		ptrEqual(a.OrthoTop, b.OrthoTop) &&
		ptrEqual(a.Near, b.Near) &&
		ptrEqual(a.Far, b.Far) &&
		ptrEqual(a.Zoom, b.Zoom) &&
		ptrEqual(a.ShiftX, b.ShiftX) &&
		ptrEqual(a.ShiftY, b.ShiftY) &&
		a.LayerMask == b.LayerMask &&
		a.Current == b.Current &&
		ptrEqual(a.DOF, b.DOF) &&
		ptrEqual(a.Panorama, b.Panorama) &&
		ptrEqual(a.MotionBlur, b.MotionBlur)
}

func reflectionProbeEqual(a, b *ReflectionProbeDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Shape == b.Shape &&
		ptrEqual(a.Center, b.Center) &&
		ptrEqual(a.Size, b.Size) &&
		a.BlendDistance == b.BlendDistance &&
		ptrEqual(a.Intensity, b.Intensity) &&
		a.Priority == b.Priority &&
		ptrEqual(a.BoxProjection, b.BoxProjection) &&
		a.Resolution == b.Resolution &&
		ptrEqual(a.ClipNear, b.ClipNear) &&
		ptrEqual(a.ClipFar, b.ClipFar) &&
		a.Cubemap == b.Cubemap
}

func planarReflectionProbeEqual(a, b *PlanarReflectionProbeDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Size, b.Size) &&
		a.ClipOffset == b.ClipOffset &&
		ptrEqual(a.ResolutionScale, b.ResolutionScale) &&
		ptrEqual(a.Intensity, b.Intensity) &&
		a.Roughness == b.Roughness &&
		a.RoughnessFade == b.RoughnessFade &&
		a.FresnelPower == b.FresnelPower &&
		ptrEqual(a.FresnelF0, b.FresnelF0) &&
		ptrEqual(a.Tint, b.Tint) &&
		ptrEqual(a.BaseColor, b.BaseColor) &&
		ptrEqual(a.Opacity, b.Opacity)
}

func lightProbeGridEqual(a, b *LightProbeGridDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Center, b.Center) &&
		ptrEqual(a.Size, b.Size) &&
		ptrEqual(a.Counts, b.Counts) &&
		ptrEqual(a.Intensity, b.Intensity) &&
		a.Data == b.Data
}

func fogVolumeEqual(a, b *FogVolumeDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Shape == b.Shape &&
		ptrEqual(a.Density, b.Density) &&
		a.Color == b.Color &&
		a.Emission == b.Emission &&
		a.HeightFalloff == b.HeightFalloff &&
		a.EdgeFade == b.EdgeFade &&
		a.Anisotropy == b.Anisotropy &&
		fogVolumeGridEqual(a.DensityGrid, b.DensityGrid) &&
		fogVolumeGridEqual(a.TemperatureGrid, b.TemperatureGrid) &&
		fogVolumeGridEqual(a.FlameGrid, b.FlameGrid) &&
		fogVolumeFireEqual(a.Fire, b.Fire)
}

func fogVolumeGridEqual(a, b *FogVolumeGridDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Path == b.Path &&
		a.Format == b.Format &&
		a.Compression == b.Compression &&
		a.Grid == b.Grid &&
		a.Resolution == b.Resolution
}

func fogVolumeFireEqual(a, b *FogVolumeFireDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Ignition == b.Ignition &&
		ptrEqual(a.Intensity, b.Intensity) &&
		slices.Equal(a.EmissionRamp, b.EmissionRamp)
}

func smokeFireEqual(a, b *SmokeFireDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Ignition == b.Ignition &&
		a.ReactionSpeed == b.ReactionSpeed &&
		a.FlameSmoke == b.FlameSmoke &&
		a.FlameHeat == b.FlameHeat &&
		ptrEqual(a.Intensity, b.Intensity) &&
		slices.Equal(a.EmissionRamp, b.EmissionRamp)
}

func smokeSourcesEqual(a, b []SmokeSourceDoc) bool {
	return slices.Equal(a, b)
}

func smokeDomainEqual(a, b *SmokeDomainDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Resolution == b.Resolution &&
		a.StepRate == b.StepRate &&
		a.Substeps == b.Substeps &&
		a.Seed == b.Seed &&
		a.Boundary == b.Boundary &&
		a.Buoyancy == b.Buoyancy &&
		a.HeatBuoyancy == b.HeatBuoyancy &&
		a.Vorticity == b.Vorticity &&
		a.Dissipation == b.Dissipation &&
		a.Cooling == b.Cooling &&
		a.PressureIterations == b.PressureIterations &&
		ptrEqual(a.Density, b.Density) &&
		a.Color == b.Color &&
		a.Anisotropy == b.Anisotropy &&
		smokeFireEqual(a.Fire, b.Fire) &&
		smokeSourcesEqual(a.Sources, b.Sources)
}

func liquidBoundariesEqual(a, b *LiquidBoundariesDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func liquidWhitewaterEqual(a, b *LiquidWhitewaterDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func liquidSourcesEqual(a, b []LiquidSourceDoc) bool {
	return slices.Equal(a, b)
}

func liquidDomainEqual(a, b *LiquidDomainDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Resolution == b.Resolution &&
		a.StepRate == b.StepRate &&
		a.Substeps == b.Substeps &&
		a.Seed == b.Seed &&
		ptrEqual(a.Gravity, b.Gravity) &&
		a.Viscosity == b.Viscosity &&
		a.SurfaceTension == b.SurfaceTension &&
		a.Vorticity == b.Vorticity &&
		ptrEqual(a.PICBlend, b.PICBlend) &&
		a.ParticlesPerAxis == b.ParticlesPerAxis &&
		a.PressureIterations == b.PressureIterations &&
		a.MaxParticles == b.MaxParticles &&
		ptrEqual(a.FluidDensity, b.FluidDensity) &&
		liquidBoundariesEqual(a.Boundaries, b.Boundaries) &&
		liquidWhitewaterEqual(a.Whitewater, b.Whitewater) &&
		a.Color == b.Color &&
		liquidSourcesEqual(a.Sources, b.Sources) &&
		slices.Equal(a.Obstacles, b.Obstacles)
}

func softBody3DEqual(a, b *SoftBody3DDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Mode == b.Mode &&
		ptrEqual(a.Mass, b.Mass) &&
		a.ParticleRadius == b.ParticleRadius &&
		ptrEqual(a.Pressure, b.Pressure) &&
		a.PressureCompliance == b.PressureCompliance &&
		ptrEqual(a.Stiffness, b.Stiffness) &&
		a.ShapeCompliance == b.ShapeCompliance &&
		a.StretchCompliance == b.StretchCompliance &&
		a.VolumeCompliance == b.VolumeCompliance &&
		ptrEqual(a.BendCompliance, b.BendCompliance) &&
		a.DisableBending == b.DisableBending &&
		a.BreakStretch == b.BreakStretch &&
		a.MaxForce == b.MaxForce &&
		ptrEqual(a.Friction, b.Friction) &&
		a.Restitution == b.Restitution &&
		a.SelfContact == b.SelfContact &&
		a.MeshSelfContact == b.MeshSelfContact &&
		a.Cols == b.Cols &&
		a.Rows == b.Rows &&
		slices.Equal(a.Pins, b.Pins) &&
		a.Substeps == b.Substeps &&
		a.Iterations == b.Iterations
}

func tilemapEqual(a, b *TilemapDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Ref == b.Ref && a.Source == b.Source && a.Level == b.Level &&
		a.OffsetX == b.OffsetX && a.OffsetY == b.OffsetY &&
		a.TileWidth == b.TileWidth && a.TileHeight == b.TileHeight &&
		a.Width == b.Width && a.Height == b.Height &&
		a.Orientation == b.Orientation && a.StaggerAxis == b.StaggerAxis &&
		a.StaggerIndex == b.StaggerIndex && a.HexSideLength == b.HexSideLength &&
		a.Tileset == b.Tileset && a.TilesetFile == b.TilesetFile &&
		slices.Equal(a.Data, b.Data) && tileLayersEqual(a.TileLayers, b.TileLayers) &&
		chunksEqual(a.Chunks, b.Chunks)
}

func chunksEqual(a, b *TilemapChunksDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func cloneChunks(c *TilemapChunksDoc) *TilemapChunksDoc {
	if c == nil {
		return nil
	}
	out := *c
	return &out
}

func tileLayersEqual(a, b []TileLayerDoc) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Name != b[i].Name ||
			!ptrEqual(a[i].Visible, b[i].Visible) ||
			!ptrEqual(a[i].Opacity, b[i].Opacity) ||
			!slices.Equal(a[i].Rows, b[i].Rows) {
			return false
		}
	}
	return true
}

func cloneTileLayers(src []TileLayerDoc) []TileLayerDoc {
	if len(src) == 0 {
		return nil
	}
	out := make([]TileLayerDoc, len(src))
	for i, l := range src {
		out[i] = TileLayerDoc{
			Name:    l.Name,
			Visible: clonePtr(l.Visible),
			Opacity: clonePtr(l.Opacity),
			Rows:    slices.Clone(l.Rows),
		}
	}
	return out
}

func spriteEqual(a, b *SpriteRef) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func particlesAttach2DEqual(a, b *ParticlesAttach2D) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Object == b.Object && a.Bone == b.Bone
}

func particlesFollowEqual(a, b *ParticlesFollowDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return ptrEqual(a.Position, b.Position) && ptrEqual(a.Rotation, b.Rotation) && ptrEqual(a.Scale, b.Scale)
}

func particlesEqual(a, b *ParticlesRef) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.File == b.File && a.Effect == b.Effect && a.Atlas == b.Atlas &&
		reflect.DeepEqual(a.Params, b.Params) &&
		ptrEqual(a.Autostart, b.Autostart) &&
		a.OnFinished == b.OnFinished &&
		ptrEqual(a.Collision, b.Collision) &&
		particlesAttach2DEqual(a.Attach, b.Attach) &&
		particlesFollowEqual(a.Follow, b.Follow)
}

func layerMetaEqual(a, b *LayerDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Name == b.Name && a.Space == b.Space && a.Order == b.Order &&
		ptrEqual(a.Visible, b.Visible) &&
		a.Tint == b.Tint && ptrEqual(a.Opacity, b.Opacity) &&
		ptrEqual(a.ParallaxX, b.ParallaxX) && ptrEqual(a.ParallaxY, b.ParallaxY) &&
		a.AutoscrollX == b.AutoscrollX && a.AutoscrollY == b.AutoscrollY &&
		ptrEqual(a.Scale, b.Scale) && a.Rotation == b.Rotation &&
		slices.Equal(a.VisibilityLayers, b.VisibilityLayers) &&
		ptrEqual(a.LightMask, b.LightMask) &&
		a.RepeatX == b.RepeatX && a.RepeatY == b.RepeatY &&
		a.RepeatWidth == b.RepeatWidth && a.RepeatHeight == b.RepeatHeight &&
		a.IgnoreCameraZoom == b.IgnoreCameraZoom && a.IgnoreCameraRotation == b.IgnoreCameraRotation &&
		ptrEqual(a.LimitBeginX, b.LimitBeginX) && ptrEqual(a.LimitBeginY, b.LimitBeginY) &&
		ptrEqual(a.LimitEndX, b.LimitEndX) && ptrEqual(a.LimitEndY, b.LimitEndY) &&
		a.FollowViewport == b.FollowViewport && a.FollowViewportScale == b.FollowViewportScale &&
		a.Isolate == b.Isolate && a.CacheAsTexture == b.CacheAsTexture &&
		a.YSort == b.YSort && a.YSortOrigin == b.YSortOrigin &&
		tilemapEqual(a.Tilemap, b.Tilemap)
}

func layerOverrideEqual(a, b LayerOverride) bool {
	return a.Space == b.Space && ptrEqual(a.Order, b.Order) &&
		ptrEqual(a.Visible, b.Visible) &&
		ptrEqual(a.Tint, b.Tint) && ptrEqual(a.Opacity, b.Opacity) &&
		ptrEqual(a.ParallaxX, b.ParallaxX) && ptrEqual(a.ParallaxY, b.ParallaxY) &&
		ptrEqual(a.AutoscrollX, b.AutoscrollX) && ptrEqual(a.AutoscrollY, b.AutoscrollY) &&
		ptrEqual(a.Scale, b.Scale) && ptrEqual(a.Rotation, b.Rotation) &&
		stringSlicePtrEqual(a.VisibilityLayers, b.VisibilityLayers) &&
		ptrEqual(a.LightMask, b.LightMask) &&
		ptrEqual(a.RepeatX, b.RepeatX) && ptrEqual(a.RepeatY, b.RepeatY) &&
		ptrEqual(a.RepeatWidth, b.RepeatWidth) && ptrEqual(a.RepeatHeight, b.RepeatHeight) &&
		ptrEqual(a.IgnoreCameraZoom, b.IgnoreCameraZoom) && ptrEqual(a.IgnoreCameraRotation, b.IgnoreCameraRotation) &&
		ptrEqual(a.LimitBeginX, b.LimitBeginX) && ptrEqual(a.LimitBeginY, b.LimitBeginY) &&
		ptrEqual(a.LimitEndX, b.LimitEndX) && ptrEqual(a.LimitEndY, b.LimitEndY) &&
		ptrEqual(a.FollowViewport, b.FollowViewport) && ptrEqual(a.FollowViewportScale, b.FollowViewportScale) &&
		ptrEqual(a.Isolate, b.Isolate) && ptrEqual(a.CacheAsTexture, b.CacheAsTexture) &&
		ptrEqual(a.YSort, b.YSort) && ptrEqual(a.YSortOrigin, b.YSortOrigin) &&
		tilemapEqual(a.Tilemap, b.Tilemap)
}

func objectOverrideEqual(a, b ObjectOverride) bool {
	return ptrEqual(a.Name, b.Name) &&
		ptrEqual(a.Prefab, b.Prefab) &&
		groupsPtrEqual(a.Groups, b.Groups) &&
		ptrEqual(a.X, b.X) &&
		ptrEqual(a.Y, b.Y) &&
		ptrEqual(a.PosZ, b.PosZ) &&
		ptrEqual(a.OriginX, b.OriginX) &&
		ptrEqual(a.OriginY, b.OriginY) &&
		ptrEqual(a.Rotation, b.Rotation) &&
		ptrEqual(a.RotX, b.RotX) &&
		ptrEqual(a.RotY, b.RotY) &&
		ptrEqual(a.RotZ, b.RotZ) &&
		ptrEqual(a.ScaleX, b.ScaleX) &&
		ptrEqual(a.ScaleY, b.ScaleY) &&
		ptrEqual(a.ScaleZ, b.ScaleZ) &&
		ptrEqual(a.SkewX, b.SkewX) &&
		ptrEqual(a.SkewY, b.SkewY) &&
		ptrEqual(a.TopLevel, b.TopLevel) &&
		transformLimitsEqual(a.Limits, b.Limits) &&
		ptrEqual(a.Depth, b.Depth) &&
		ptrEqual(a.Mesh, b.Mesh) &&
		ptrEqual(a.Subdivide, b.Subdivide) &&
		ptrEqual(a.Model, b.Model) &&
		ptrEqual(a.ModelNode, b.ModelNode) &&
		ptrEqual(a.ModelMesh, b.ModelMesh) &&
		morphWeightsPtrEqual(a.MorphWeights, b.MorphWeights) &&
		nodeMasksPtrEqual(a.NodeMasks, b.NodeMasks) &&
		ptrEqual(a.ModelLights, b.ModelLights) &&
		ptrEqual(a.ModelLightIntensity, b.ModelLightIntensity) &&
		ptrEqual(a.GridMap, b.GridMap) &&
		ptrEqual(a.GridMapColliders, b.GridMapColliders) &&
		ptrEqual(a.Array, b.Array) &&
		ptrEqual(a.Terrain, b.Terrain) &&
		occluderEqual(a.Occluder, b.Occluder) &&
		ptrEqual(a.CastShadow, b.CastShadow) &&
		rayVisibilityEqual(a.RayVisibility, b.RayVisibility) &&
		ptrEqual(a.Holdout, b.Holdout) &&
		ptrEqual(a.ShadowCatcher, b.ShadowCatcher) &&
		ptrEqual(a.ReceiveShadow, b.ReceiveShadow) &&
		ptrEqual(a.Layers, b.Layers) &&
		visibilityRangeEqual(a.VisibilityRange, b.VisibilityRange) &&
		ptrEqual(a.SkipOcclusion, b.SkipOcclusion) &&
		ptrEqual(a.ExtraCullMargin, b.ExtraCullMargin) &&
		ptrEqual(a.FlipX, b.FlipX) &&
		ptrEqual(a.FlipY, b.FlipY) &&
		ptrEqual(a.Alpha, b.Alpha) &&
		ptrEqual(a.Modulate, b.Modulate) &&
		ptrEqual(a.SelfModulate, b.SelfModulate) &&
		ptrEqual(a.Visible, b.Visible) &&
		stringSlicePtrEqual(a.VisibilityLayers, b.VisibilityLayers) &&
		ptrEqual(a.Tint, b.Tint) &&
		ptrEqual(a.LightMask, b.LightMask) &&
		ptrEqual(a.ClipChildren, b.ClipChildren) &&
		canvasGroupEqual(a.CanvasGroup, b.CanvasGroup) &&
		backBufferCopyEqual(a.BackBufferCopy, b.BackBufferCopy) &&
		graphics2DEqual(a.Graphics2D, b.Graphics2D) &&

		ptrEqual(a.Z, b.Z) &&
		ptrEqual(a.ZAsRelative, b.ZAsRelative) &&
		ptrEqual(a.YSort, b.YSort) &&
		ptrEqual(a.YSortOrigin, b.YSortOrigin) &&
		spriteEqual(a.Sprite, b.Sprite) &&
		ptrEqual(a.Material, b.Material) &&
		ptrEqual(a.LocalMaterial, b.LocalMaterial) &&
		ptrEqual(a.MaterialOverlay, b.MaterialOverlay) &&
		a.ShaderParams.Equal(b.ShaderParams) &&
		particlesEqual(a.Particles, b.Particles) &&
		lightEqual(a.Light, b.Light) &&
		camera3DEqual(a.Camera, b.Camera) &&
		reflectionProbeEqual(a.ReflectionProbe, b.ReflectionProbe) &&
		planarReflectionProbeEqual(a.PlanarReflectionProbe, b.PlanarReflectionProbe) &&
		lightProbeGridEqual(a.LightProbeGrid, b.LightProbeGrid) &&
		fogVolumeEqual(a.FogVolume, b.FogVolume) &&
		smokeDomainEqual(a.SmokeDomain, b.SmokeDomain) &&
		liquidDomainEqual(a.LiquidDomain, b.LiquidDomain) &&
		softBody3DEqual(a.SoftBody3D, b.SoftBody3D) &&
		reflect.DeepEqual(a.CSG, b.CSG) &&
		reflect.DeepEqual(a.Skin, b.Skin) &&
		reflect.DeepEqual(a.Sound, b.Sound) &&
		ptrEqual(a.SoundZone, b.SoundZone) &&
		reflect.DeepEqual(a.SoundPortal, b.SoundPortal) &&
		reflect.DeepEqual(a.AcousticMaterial, b.AcousticMaterial) &&
		ptrEqual(a.Lightmap, b.Lightmap) &&
		reflect.DeepEqual(a.Decal, b.Decal) &&
		ptrEqual(a.Fur, b.Fur) &&
		reflect.DeepEqual(a.Particles3D, b.Particles3D) &&
		reflect.DeepEqual(a.Label3D, b.Label3D) &&
		reflect.DeepEqual(a.Sprite3D, b.Sprite3D) &&
		reflect.DeepEqual(a.Path3D, b.Path3D) &&
		scriptEqual(a.Script, b.Script) &&
		anyMapEqual(a.Components, b.Components) &&
		anyMapEqual(a.Properties, b.Properties) &&
		ptrEqual(a.AlwaysLoaded, b.AlwaysLoaded) &&
		ptrEqual(a.Grid, b.Grid) &&
		slices.Equal(a.DataLayers, b.DataLayers)
}

func objectOwnEqual(a, b *ObjectDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.ID == b.ID &&
		a.Name == b.Name &&
		a.Prefab == b.Prefab &&
		groupsEqual(a.Groups, b.Groups) &&
		a.X == b.X &&
		a.Y == b.Y &&
		a.PosZ == b.PosZ &&
		a.OriginX == b.OriginX &&
		a.OriginY == b.OriginY &&
		a.Rotation == b.Rotation &&
		a.RotX == b.RotX &&
		a.RotY == b.RotY &&
		a.RotZ == b.RotZ &&
		ptrEqual(a.ScaleX, b.ScaleX) &&
		ptrEqual(a.ScaleY, b.ScaleY) &&
		ptrEqual(a.ScaleZ, b.ScaleZ) &&
		a.SkewX == b.SkewX &&
		a.SkewY == b.SkewY &&
		a.TopLevel == b.TopLevel &&
		transformLimitsEqual(a.Limits, b.Limits) &&
		a.Depth == b.Depth &&
		a.Mesh == b.Mesh &&
		ptrEqual(a.Subdivide, b.Subdivide) &&
		a.Model == b.Model &&
		a.ModelNode == b.ModelNode &&
		a.ModelMesh == b.ModelMesh &&
		maps.Equal(a.MorphWeights, b.MorphWeights) &&
		nodeMasksEqual(a.NodeMasks, b.NodeMasks) &&
		a.ModelLights == b.ModelLights &&
		ptrEqual(a.ModelLightIntensity, b.ModelLightIntensity) &&
		a.GridMap == b.GridMap &&
		a.GridMapColliders == b.GridMapColliders &&
		ptrEqual(a.Array, b.Array) &&
		a.Terrain == b.Terrain &&
		occluderEqual(a.Occluder, b.Occluder) &&
		a.CastShadow == b.CastShadow &&
		rayVisibilityEqual(a.RayVisibility, b.RayVisibility) &&
		a.Holdout == b.Holdout &&
		a.ShadowCatcher == b.ShadowCatcher &&
		ptrEqual(a.ReceiveShadow, b.ReceiveShadow) &&
		a.Layers == b.Layers &&
		visibilityRangeEqual(a.VisibilityRange, b.VisibilityRange) &&
		a.SkipOcclusion == b.SkipOcclusion &&
		a.ExtraCullMargin == b.ExtraCullMargin &&
		a.FlipX == b.FlipX &&
		a.FlipY == b.FlipY &&
		ptrEqual(a.Alpha, b.Alpha) &&
		a.Modulate == b.Modulate &&
		a.SelfModulate == b.SelfModulate &&
		ptrEqual(a.Visible, b.Visible) &&
		slices.Equal(a.VisibilityLayers, b.VisibilityLayers) &&
		a.Tint == b.Tint &&
		ptrEqual(a.LightMask, b.LightMask) &&
		a.ClipChildren == b.ClipChildren &&
		canvasGroupEqual(a.CanvasGroup, b.CanvasGroup) &&
		backBufferCopyEqual(a.BackBufferCopy, b.BackBufferCopy) &&
		graphics2DEqual(a.Graphics2D, b.Graphics2D) &&

		a.Z == b.Z &&
		a.ZAsRelative == b.ZAsRelative &&
		a.YSort == b.YSort &&
		a.YSortOrigin == b.YSortOrigin &&
		spriteEqual(a.Sprite, b.Sprite) &&
		a.Material == b.Material &&
		a.LocalMaterial == b.LocalMaterial &&
		a.MaterialOverlay == b.MaterialOverlay &&
		a.ShaderParams.Equal(b.ShaderParams) &&
		particlesEqual(a.Particles, b.Particles) &&
		lightEqual(a.Light, b.Light) &&
		camera3DEqual(a.Camera, b.Camera) &&
		reflectionProbeEqual(a.ReflectionProbe, b.ReflectionProbe) &&
		planarReflectionProbeEqual(a.PlanarReflectionProbe, b.PlanarReflectionProbe) &&
		lightProbeGridEqual(a.LightProbeGrid, b.LightProbeGrid) &&
		fogVolumeEqual(a.FogVolume, b.FogVolume) &&
		smokeDomainEqual(a.SmokeDomain, b.SmokeDomain) &&
		liquidDomainEqual(a.LiquidDomain, b.LiquidDomain) &&
		softBody3DEqual(a.SoftBody3D, b.SoftBody3D) &&
		reflect.DeepEqual(a.CSG, b.CSG) &&
		reflect.DeepEqual(a.Skin, b.Skin) &&
		reflect.DeepEqual(a.Sound, b.Sound) &&
		ptrEqual(a.SoundZone, b.SoundZone) &&
		reflect.DeepEqual(a.SoundPortal, b.SoundPortal) &&
		reflect.DeepEqual(a.AcousticMaterial, b.AcousticMaterial) &&
		ptrEqual(a.Lightmap, b.Lightmap) &&
		reflect.DeepEqual(a.Decal, b.Decal) &&
		ptrEqual(a.Fur, b.Fur) &&
		reflect.DeepEqual(a.Particles3D, b.Particles3D) &&
		reflect.DeepEqual(a.Label3D, b.Label3D) &&
		reflect.DeepEqual(a.Sprite3D, b.Sprite3D) &&
		reflect.DeepEqual(a.Path3D, b.Path3D) &&
		scriptEqual(a.Script, b.Script) &&
		anyMapEqual(a.Components, b.Components) &&
		anyMapEqual(a.Properties, b.Properties) &&
		a.AlwaysLoaded == b.AlwaysLoaded &&
		a.Grid == b.Grid &&
		slices.Equal(a.DataLayers, b.DataLayers) &&
		a.Scene == b.Scene &&
		objectOverrideMapEqual(a.Overrides, b.Overrides)
}

func objectOverrideMapEqual(a, b map[string]ObjectOverride) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !objectOverrideEqual(va, vb) {
			return false
		}
	}
	return true
}

func connectionEqual(a, b ConnectionDoc) bool {
	return a.From == b.From && a.Event == b.Event && a.To == b.To &&
		a.Handler == b.Handler && a.Once == b.Once && a.When == b.When && anyMapEqual(a.Args, b.Args)
}

func anyMapEqual(a, b map[string]any) bool {
	if len(a) != len(b) {
		return false
	}
	for k, va := range a {
		vb, ok := b[k]
		if !ok || !anyEqual(va, vb) {
			return false
		}
	}
	return true
}

func anyEqual(a, b any) bool {
	return reflect.DeepEqual(a, b)
}

func cloneBounds(b *BoundsDoc) *BoundsDoc {
	return clonePtr(b)
}

func cloneSprite(s *SpriteRef) *SpriteRef {
	return clonePtr(s)
}

func occluderEqual(a, b *OccluderDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Mode == b.Mode &&
		ptrEqual(a.Center, b.Center) &&
		ptrEqual(a.Size, b.Size) &&
		a.Model == b.Model &&
		a.Node == b.Node &&
		a.DoubleSided == b.DoubleSided
}

func cloneParticles(p *ParticlesRef) *ParticlesRef {
	if p == nil {
		return nil
	}
	out := *p
	out.Params = cloneAnyMap(p.Params)
	out.Autostart = clonePtr(p.Autostart)
	out.Collision = clonePtr(p.Collision)
	out.Attach = p.Attach.Clone()
	out.Follow = p.Follow.Clone()
	return &out
}
func cloneLayerMeta(l *LayerDoc) *LayerDoc {
	if l == nil {
		return nil
	}
	return &LayerDoc{
		Name:                 l.Name,
		Space:                l.Space,
		Order:                l.Order,
		Visible:              clonePtr(l.Visible),
		Tint:                 l.Tint,
		Opacity:              clonePtr(l.Opacity),
		ParallaxX:            clonePtr(l.ParallaxX),
		ParallaxY:            clonePtr(l.ParallaxY),
		AutoscrollX:          l.AutoscrollX,
		AutoscrollY:          l.AutoscrollY,
		Scale:                clonePtr(l.Scale),
		Rotation:             l.Rotation,
		VisibilityLayers:     slices.Clone(l.VisibilityLayers),
		LightMask:            clonePtr(l.LightMask),
		RepeatX:              l.RepeatX,
		RepeatY:              l.RepeatY,
		RepeatWidth:          l.RepeatWidth,
		RepeatHeight:         l.RepeatHeight,
		IgnoreCameraZoom:     l.IgnoreCameraZoom,
		IgnoreCameraRotation: l.IgnoreCameraRotation,
		LimitBeginX:          clonePtr(l.LimitBeginX),
		LimitBeginY:          clonePtr(l.LimitBeginY),
		LimitEndX:            clonePtr(l.LimitEndX),
		LimitEndY:            clonePtr(l.LimitEndY),
		FollowViewport:       l.FollowViewport,
		FollowViewportScale:  l.FollowViewportScale,
		Isolate:              l.Isolate,
		CacheAsTexture:       l.CacheAsTexture,
		YSort:                l.YSort,
		YSortOrigin:          l.YSortOrigin,
		Tilemap:              cloneTilemap(l.Tilemap),
	}
}

func cloneLayerOverride(o LayerOverride) LayerOverride {
	return LayerOverride{
		Space:                o.Space,
		Order:                clonePtr(o.Order),
		Visible:              clonePtr(o.Visible),
		Tint:                 clonePtr(o.Tint),
		Opacity:              clonePtr(o.Opacity),
		ParallaxX:            clonePtr(o.ParallaxX),
		ParallaxY:            clonePtr(o.ParallaxY),
		AutoscrollX:          clonePtr(o.AutoscrollX),
		AutoscrollY:          clonePtr(o.AutoscrollY),
		Scale:                clonePtr(o.Scale),
		Rotation:             clonePtr(o.Rotation),
		VisibilityLayers:     cloneStringSlicePtr(o.VisibilityLayers),
		LightMask:            clonePtr(o.LightMask),
		RepeatX:              clonePtr(o.RepeatX),
		RepeatY:              clonePtr(o.RepeatY),
		RepeatWidth:          clonePtr(o.RepeatWidth),
		RepeatHeight:         clonePtr(o.RepeatHeight),
		IgnoreCameraZoom:     clonePtr(o.IgnoreCameraZoom),
		IgnoreCameraRotation: clonePtr(o.IgnoreCameraRotation),
		LimitBeginX:          clonePtr(o.LimitBeginX),
		LimitBeginY:          clonePtr(o.LimitBeginY),
		LimitEndX:            clonePtr(o.LimitEndX),
		LimitEndY:            clonePtr(o.LimitEndY),
		FollowViewport:       clonePtr(o.FollowViewport),
		FollowViewportScale:  clonePtr(o.FollowViewportScale),
		Isolate:              clonePtr(o.Isolate),
		CacheAsTexture:       clonePtr(o.CacheAsTexture),
		YSort:                clonePtr(o.YSort),
		YSortOrigin:          clonePtr(o.YSortOrigin),
		Tilemap:              cloneTilemap(o.Tilemap),
	}
}

func cloneObjectOverride(o ObjectOverride) ObjectOverride {
	return ObjectOverride{
		Name:                  clonePtr(o.Name),
		Prefab:                clonePtr(o.Prefab),
		Groups:                cloneStringSlicePtr(o.Groups),
		X:                     clonePtr(o.X),
		Y:                     clonePtr(o.Y),
		PosZ:                  clonePtr(o.PosZ),
		OriginX:               clonePtr(o.OriginX),
		OriginY:               clonePtr(o.OriginY),
		Rotation:              clonePtr(o.Rotation),
		RotX:                  clonePtr(o.RotX),
		RotY:                  clonePtr(o.RotY),
		RotZ:                  clonePtr(o.RotZ),
		ScaleX:                clonePtr(o.ScaleX),
		ScaleY:                clonePtr(o.ScaleY),
		ScaleZ:                clonePtr(o.ScaleZ),
		SkewX:                 clonePtr(o.SkewX),
		SkewY:                 clonePtr(o.SkewY),
		TopLevel:              clonePtr(o.TopLevel),
		Limits:                cloneTransformLimits(o.Limits),
		Depth:                 clonePtr(o.Depth),
		Mesh:                  clonePtr(o.Mesh),
		Subdivide:             clonePtr(o.Subdivide),
		Model:                 clonePtr(o.Model),
		ModelNode:             clonePtr(o.ModelNode),
		ModelMesh:             clonePtr(o.ModelMesh),
		MorphWeights:          cloneMorphWeightsPtr(o.MorphWeights),
		NodeMasks:             cloneNodeMasksPtr(o.NodeMasks),
		GridMap:               clonePtr(o.GridMap),
		GridMapColliders:      clonePtr(o.GridMapColliders),
		Array:                 clonePtr(o.Array),
		Terrain:               clonePtr(o.Terrain),
		Occluder:              cloneOccluder(o.Occluder),
		CastShadow:            clonePtr(o.CastShadow),
		RayVisibility:         o.RayVisibility.Clone(),
		Holdout:               clonePtr(o.Holdout),
		ShadowCatcher:         clonePtr(o.ShadowCatcher),
		ReceiveShadow:         clonePtr(o.ReceiveShadow),
		Layers:                clonePtr(o.Layers),
		VisibilityRange:       o.VisibilityRange.Clone(),
		SkipOcclusion:         clonePtr(o.SkipOcclusion),
		ExtraCullMargin:       clonePtr(o.ExtraCullMargin),
		FlipX:                 clonePtr(o.FlipX),
		FlipY:                 clonePtr(o.FlipY),
		Alpha:                 clonePtr(o.Alpha),
		Modulate:              clonePtr(o.Modulate),
		SelfModulate:          clonePtr(o.SelfModulate),
		Visible:               clonePtr(o.Visible),
		VisibilityLayers:      cloneStringSlicePtr(o.VisibilityLayers),
		Tint:                  clonePtr(o.Tint),
		LightMask:             clonePtr(o.LightMask),
		ClipChildren:          clonePtr(o.ClipChildren),
		CanvasGroup:           o.CanvasGroup.Clone(),
		BackBufferCopy:        o.BackBufferCopy.Clone(),
		Graphics2D:            o.Graphics2D.Clone(),
		Z:                     clonePtr(o.Z),
		ZAsRelative:           clonePtr(o.ZAsRelative),
		YSort:                 clonePtr(o.YSort),
		YSortOrigin:           clonePtr(o.YSortOrigin),
		Sprite:                cloneSprite(o.Sprite),
		Material:              clonePtr(o.Material),
		LocalMaterial:         clonePtr(o.LocalMaterial),
		MaterialOverlay:       clonePtr(o.MaterialOverlay),
		ShaderParams:          o.ShaderParams.Clone(),
		Particles:             cloneParticles(o.Particles),
		Light:                 o.Light.Clone(),
		Camera:                o.Camera.Clone(),
		ReflectionProbe:       o.ReflectionProbe.Clone(),
		PlanarReflectionProbe: o.PlanarReflectionProbe.Clone(),
		LightProbeGrid:        o.LightProbeGrid.Clone(),
		FogVolume:             o.FogVolume.Clone(),
		SmokeDomain:           o.SmokeDomain.Clone(),
		LiquidDomain:          o.LiquidDomain.Clone(),
		SoftBody3D:            o.SoftBody3D.Clone(),
		CSG:                   cloneScene3D(o.CSG),
		Skin:                  o.Skin.Clone(),
		Sound:                 o.Sound.Clone(),
		SoundZone:             clonePtr(o.SoundZone),
		SoundPortal:           o.SoundPortal.Clone(),
		AcousticMaterial:      o.AcousticMaterial.Clone(),
		Lightmap:              clonePtr(o.Lightmap),
		Decal:                 cloneScene3D(o.Decal),
		Fur:                   clonePtr(o.Fur),
		Particles3D:           cloneScene3D(o.Particles3D),
		Label3D:               cloneScene3D(o.Label3D),
		Sprite3D:              cloneScene3D(o.Sprite3D),
		Path3D:                cloneScene3D(o.Path3D),
		Script:                o.Script.Clone(),
		Components:            cloneAnyMap(o.Components),
		Properties:            cloneAnyMap(o.Properties),
		AlwaysLoaded:          clonePtr(o.AlwaysLoaded),
		Grid:                  clonePtr(o.Grid),
		DataLayers:            slices.Clone(o.DataLayers),

		ModelLights:         clonePtr(o.ModelLights),
		ModelLightIntensity: clonePtr(o.ModelLightIntensity),
	}
}

func cloneScene3D[T any](v *T) *T {
	if v == nil {
		return nil
	}
	out := *v
	if p, ok := any(out).(Particles3DRef); ok {
		p.Params = cloneAnyMap(p.Params)
		out = any(p).(T)
	} else if p, ok := any(out).(Path3DDoc); ok {
		p.Points = slices.Clone(p.Points)
		out = any(p).(T)
	} else if p3, ok := any(out).(Particles3DRef); ok {
		p3.Follow = p3.Follow.Clone()
		out = any(p3).(T)
	} else if c, ok := any(out).(CSGDoc); ok {
		c.Points = slices.Clone(c.Points)
		if len(c.Holes) > 0 {
			holes := make([][][2]float32, len(c.Holes))
			for i, hole := range c.Holes {
				holes[i] = slices.Clone(hole)
			}
			c.Holes = holes
		}
		if c.Shell != nil {
			sh := *c.Shell
			sh.Open = slices.Clone(sh.Open)
			c.Shell = &sh
		}
		c.SmoothAngle = clonePtr(c.SmoothAngle)
		out = any(c).(T)
	} else if s, ok := any(out).(SkinDoc); ok {
		s.Joints = slices.Clone(s.Joints)
		out = any(s).(T)
	} else if se, ok := any(out).(SoundEmitterDoc); ok {
		se.PanningStrength = clonePtr(se.PanningStrength)
		se.Cone = clonePtr(se.Cone)
		out = any(se).(T)
	} else if sp, ok := any(out).(SoundPortalDoc); ok {
		sp.Openness = clonePtr(sp.Openness)
		out = any(sp).(T)
	} else if am, ok := any(out).(AcousticMaterialDoc); ok {
		am.Transmission = clonePtr(am.Transmission)
		am.Absorption = clonePtr(am.Absorption)
		am.LowPassHz = clonePtr(am.LowPassHz)
		out = any(am).(T)
	} else if s, ok := any(out).(Sprite3DDoc); ok {
		s.Range = clonePtr(s.Range)
		s.Loop = clonePtr(s.Loop)
		out = any(s).(T)
	} else if d, ok := any(out).(DecalDoc); ok {
		d.AngleFade = clonePtr(d.AngleFade)
		d.Opacity = clonePtr(d.Opacity)
		d.Region = clonePtr(d.Region)
		out = any(d).(T)
	}
	return &out
}

func cloneObjectOwn(o *ObjectDoc) *ObjectDoc {
	if o == nil {
		return nil
	}
	cp := *o
	cp.Groups = slices.Clone(o.Groups)
	cp.ScaleX = clonePtr(o.ScaleX)
	cp.ScaleY = clonePtr(o.ScaleY)
	cp.ScaleZ = clonePtr(o.ScaleZ)
	cp.Limits = cloneTransformLimits(o.Limits)
	cp.Alpha = clonePtr(o.Alpha)
	cp.Visible = clonePtr(o.Visible)
	cp.ReceiveShadow = clonePtr(o.ReceiveShadow)
	cp.MorphWeights = maps.Clone(o.MorphWeights)
	cp.NodeMasks = cloneNodeMasks(o.NodeMasks)
	cp.ShaderParams = o.ShaderParams.Clone()
	cp.VisibilityLayers = slices.Clone(o.VisibilityLayers)
	cp.LightMask = clonePtr(o.LightMask)
	cp.CanvasGroup = o.CanvasGroup.Clone()
	cp.BackBufferCopy = o.BackBufferCopy.Clone()
	cp.Graphics2D = o.Graphics2D.Clone()
	cp.Subdivide = clonePtr(o.Subdivide)
	cp.Sprite = cloneSprite(o.Sprite)
	cp.Occluder = cloneOccluder(o.Occluder)
	cp.VisibilityRange = o.VisibilityRange.Clone()
	cp.RayVisibility = o.RayVisibility.Clone()
	cp.Particles = cloneParticles(o.Particles)
	cp.Light = o.Light.Clone()
	cp.Camera = o.Camera.Clone()
	cp.ReflectionProbe = o.ReflectionProbe.Clone()
	cp.PlanarReflectionProbe = o.PlanarReflectionProbe.Clone()
	cp.LightProbeGrid = o.LightProbeGrid.Clone()
	cp.FogVolume = o.FogVolume.Clone()
	cp.SmokeDomain = o.SmokeDomain.Clone()
	cp.LiquidDomain = o.LiquidDomain.Clone()
	cp.SoftBody3D = o.SoftBody3D.Clone()
	cp.CSG = cloneScene3D(o.CSG)
	cp.Skin = o.Skin.Clone()
	cp.Sound = o.Sound.Clone()
	cp.SoundZone = clonePtr(o.SoundZone)
	cp.SoundPortal = o.SoundPortal.Clone()
	cp.AcousticMaterial = o.AcousticMaterial.Clone()
	cp.Lightmap = clonePtr(o.Lightmap)
	cp.Decal = cloneScene3D(o.Decal)
	cp.Fur = clonePtr(o.Fur)
	cp.Particles3D = cloneScene3D(o.Particles3D)
	cp.Label3D = cloneScene3D(o.Label3D)
	cp.Sprite3D = cloneScene3D(o.Sprite3D)
	cp.Path3D = cloneScene3D(o.Path3D)
	cp.Script = o.Script.Clone()
	cp.Components = cloneAnyMap(o.Components)
	cp.Properties = cloneAnyMap(o.Properties)
	cp.Parameters = cloneAnyMap(o.Parameters)
	cp.DataLayers = slices.Clone(o.DataLayers)
	if len(o.Overrides) > 0 {
		cp.Overrides = make(map[string]ObjectOverride, len(o.Overrides))
		for k, ov := range o.Overrides {
			cp.Overrides[k] = cloneObjectOverride(ov)
		}
	} else {
		cp.Overrides = nil
	}
	cp.Children = nil
	return &cp
}

func cloneConnection(c ConnectionDoc) ConnectionDoc {
	c.Args = cloneAnyMap(c.Args)
	return c
}

func stringSlicePtrEqual(a, b *[]string) bool {
	if a == nil || b == nil {
		return a == b
	}
	return slices.Equal(*a, *b)
}

func mergeStringSlice(m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs []string) []string {
	if slices.Equal(ours, theirs) {
		if !slices.Equal(ours, base) {
			st.mark(true, true)
		}
		return slices.Clone(ours)
	}
	if slices.Equal(ours, base) {
		st.mark(false, true)
		return slices.Clone(theirs)
	}
	if slices.Equal(theirs, base) {
		st.mark(true, false)
		return slices.Clone(ours)
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Target:  ctx.target,
		Field:   field,
		Message: "both sides changed " + field,
		Base:    toYAMLValue(base),
		Ours:    toYAMLValue(ours),
		Theirs:  toYAMLValue(theirs),
	})
	return slices.Clone(ours)
}

func mergeStringSlicePtr(m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *[]string) *[]string {
	if stringSlicePtrEqual(ours, theirs) {
		if !stringSlicePtrEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneStringSlicePtr(ours)
	}
	if stringSlicePtrEqual(ours, base) {
		st.mark(false, true)
		return cloneStringSlicePtr(theirs)
	}
	if stringSlicePtrEqual(theirs, base) {
		st.mark(true, false)
		return cloneStringSlicePtr(ours)
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Target:  ctx.target,
		Field:   field,
		Message: "both sides changed " + field,
		Base:    toYAMLValue(base),
		Ours:    toYAMLValue(ours),
		Theirs:  toYAMLValue(theirs),
	})
	return cloneStringSlicePtr(ours)
}

// toYAMLValue converts a Go value (including SceneDoc sub-structs and typed
// pointers) into plain YAML-native values (nil, bool, int, float64, string,
// []any, map[string]any) so ConflictDoc round-trips deterministically through
// ParseConflict and EncodeConflict.
func toYAMLValue(v any) any {
	if v == nil {
		return nil
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return nil
	}
	switch x := v.(type) {
	case string, bool, int, int64, uint64, float64:
		return x
	case Space:
		return string(x)
	case LightKind:
		return string(x)
	case ProjectionKind:
		return string(x)
	case SkyKind:
		return string(x)
	case FogMode:
		return string(x)
	case TonemapMode:
		return string(x)
	case float32:
		// Marshal via YAML so float32 formatting matches sceneformat.Encode (no float64 noise like 0.30000001192092896).
		raw, err := yaml.Marshal(x)
		if err != nil {
			return float64(x)
		}
		var out any
		if err := yaml.Unmarshal(raw, &out); err != nil {
			return float64(x)
		}
		return out
	}
	raw, err := yaml.Marshal(floatValue(v))
	if err != nil {
		return fmt.Sprint(v)
	}
	var out any
	if err := yaml.Unmarshal(raw, &out); err != nil {
		return fmt.Sprint(v)
	}
	return out
}

func (m *sceneMerger) mergePartition(st *sideTracker, base, ours, theirs *Partition) *Partition {
	if reflect.DeepEqual(ours, theirs) {
		if !reflect.DeepEqual(ours, base) {
			st.mark(true, true)
		}
		return ours.Clone()
	}
	if reflect.DeepEqual(ours, base) {
		st.mark(false, true)
		return theirs.Clone()
	}
	if reflect.DeepEqual(theirs, base) {
		st.mark(true, false)
		return ours.Clone()
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   "scene",
		Field:   "partition",
		Base:    toYAMLValue(base),
		Ours:    toYAMLValue(ours),
		Theirs:  toYAMLValue(theirs),
		Message: "both sides changed scene partition differently",
	})
	return ours.Clone()
}

func (m *sceneMerger) mergeDataLayers(st *sideTracker, base, ours, theirs []DataLayerDoc) []DataLayerDoc {
	if slices.Equal(ours, theirs) {
		if !slices.Equal(ours, base) {
			st.mark(true, true)
		}
		return cloneDataLayers(ours)
	}
	if slices.Equal(ours, base) {
		st.mark(false, true)
		return cloneDataLayers(theirs)
	}
	if slices.Equal(theirs, base) {
		st.mark(true, false)
		return cloneDataLayers(ours)
	}
	// Merge data layers by Name so independent layer additions combine cleanly.
	bMap := make(map[string]DataLayerDoc, len(base))
	for _, dl := range base {
		bMap[dl.Name] = dl
	}
	oMap := make(map[string]DataLayerDoc, len(ours))
	for _, dl := range ours {
		oMap[dl.Name] = dl
	}
	tMap := make(map[string]DataLayerDoc, len(theirs))
	for _, dl := range theirs {
		tMap[dl.Name] = dl
	}
	var order []string
	seen := make(map[string]struct{})
	addOrder := func(list []DataLayerDoc) {
		for _, dl := range list {
			if _, ok := seen[dl.Name]; !ok {
				seen[dl.Name] = struct{}{}
				order = append(order, dl.Name)
			}
		}
	}
	addOrder(ours)
	addOrder(theirs)

	var out []DataLayerDoc
	for _, name := range order {
		bv, inB := bMap[name]
		ov, inO := oMap[name]
		tv, inT := tMap[name]
		switch {
		case inO && inT:
			if ov == tv {
				out = append(out, ov)
				if !inB || ov != bv {
					st.mark(true, true)
				}
			} else if inB && ov == bv {
				out = append(out, tv)
				st.mark(false, true)
			} else if inB && tv == bv {
				out = append(out, ov)
				st.mark(true, false)
			} else {
				m.addConflict(MergeConflict{
					Kind:    ConflictField,
					Scope:   "scene",
					Field:   "dataLayers." + name,
					Base:    toYAMLValue(bv),
					Ours:    toYAMLValue(ov),
					Theirs:  toYAMLValue(tv),
					Message: fmt.Sprintf("both sides changed data layer %q differently", name),
				})
				out = append(out, ov)
			}
		case inO && !inT:
			if !inB {
				out = append(out, ov)
				st.mark(true, false)
			} else if ov != bv {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "scene",
					Field:   "dataLayers." + name,
					Base:    toYAMLValue(bv),
					Ours:    toYAMLValue(ov),
					Theirs:  nil,
					Message: fmt.Sprintf("ours changed data layer %q while theirs deleted it", name),
				})
				out = append(out, ov)
			} else {
				st.mark(false, true)
			}
		case !inO && inT:
			if !inB {
				out = append(out, tv)
				st.mark(false, true)
			} else if tv != bv {
				m.addConflict(MergeConflict{
					Kind:    ConflictDeleteModify,
					Scope:   "scene",
					Field:   "dataLayers." + name,
					Base:    toYAMLValue(bv),
					Ours:    nil,
					Theirs:  toYAMLValue(tv),
					Message: fmt.Sprintf("theirs changed data layer %q while ours deleted it", name),
				})
			} else {
				st.mark(true, false)
			}
		}
	}
	return out
}

func (m *sceneMerger) mergeStringSlice(st *sideTracker, ctx conflictCtx, field string, base, ours, theirs []string) []string {
	if slices.Equal(ours, theirs) {
		if !slices.Equal(ours, base) {
			st.mark(true, true)
		}
		return slices.Clone(ours)
	}
	if slices.Equal(ours, base) {
		st.mark(false, true)
		return slices.Clone(theirs)
	}
	if slices.Equal(theirs, base) {
		st.mark(true, false)
		return slices.Clone(ours)
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Target:  ctx.target,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Field:   field,
		Base:    toYAMLValue(base),
		Ours:    toYAMLValue(ours),
		Theirs:  toYAMLValue(theirs),
		Message: fmt.Sprintf("both sides changed %s differently", field),
	})
	return slices.Clone(ours)
}

func morphWeightsPtrEqual(a, b *map[string]float32) bool {
	if a == nil || b == nil {
		return a == b
	}
	return maps.Equal(*a, *b)
}

func cloneMorphWeightsPtr(p *map[string]float32) *map[string]float32 {
	if p == nil {
		return nil
	}
	c := maps.Clone(*p)
	if c == nil {
		c = map[string]float32{}
	}
	return &c
}

// mergeMorphWeights merges an object's whole MorphWeights map as one value: a side that left it as base takes the other's, and two different changes conflict.
func mergeMorphWeights(m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs map[string]float32) map[string]float32 {
	if maps.Equal(ours, theirs) {
		if !maps.Equal(ours, base) {
			st.mark(true, true)
		}
		return maps.Clone(ours)
	}
	if maps.Equal(ours, base) {
		st.mark(false, true)
		return maps.Clone(theirs)
	}
	if maps.Equal(theirs, base) {
		st.mark(true, false)
		return maps.Clone(ours)
	}
	var baseVal any
	if m.hasBase && len(base) > 0 {
		baseVal = base
	}
	m.addConflict(MergeConflict{Kind: ConflictField, Scope: ctx.scope, Layer: ctx.layer, Object: ctx.object, Target: ctx.target, Field: field, Base: toYAMLValue(baseVal), Ours: toYAMLValue(ours), Theirs: toYAMLValue(theirs)})
	return maps.Clone(ours)
}

// mergeMorphWeightsPtr merges an override's MorphWeights the way mergeMorphWeights merges an object's, with nil (unset) distinct from an empty map (cleared).
func mergeMorphWeightsPtr(m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *map[string]float32) *map[string]float32 {
	if morphWeightsPtrEqual(ours, theirs) {
		if !morphWeightsPtrEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneMorphWeightsPtr(ours)
	}
	if morphWeightsPtrEqual(ours, base) {
		st.mark(false, true)
		return cloneMorphWeightsPtr(theirs)
	}
	if morphWeightsPtrEqual(theirs, base) {
		st.mark(true, false)
		return cloneMorphWeightsPtr(ours)
	}
	var baseVal, oursVal, theirsVal any
	if m.hasBase && base != nil {
		baseVal = *base
	}
	if ours != nil {
		oursVal = *ours
	}
	if theirs != nil {
		theirsVal = *theirs
	}
	m.addConflict(MergeConflict{Kind: ConflictField, Scope: ctx.scope, Layer: ctx.layer, Object: ctx.object, Target: ctx.target, Field: field, Base: toYAMLValue(baseVal), Ours: toYAMLValue(oursVal), Theirs: toYAMLValue(theirsVal)})
	return cloneMorphWeightsPtr(ours)
}

func nodeMasksDocEqual(a, b NodeMasksDoc) bool {
	return ptrEqual(a.LightMask, b.LightMask) && ptrEqual(a.ShadowMask, b.ShadowMask)
}

func nodeMasksEqual(a, b map[string]NodeMasksDoc) bool {
	return maps.EqualFunc(a, b, nodeMasksDocEqual)
}

func nodeMasksPtrEqual(a, b *map[string]NodeMasksDoc) bool {
	if a == nil || b == nil {
		return a == b
	}
	return nodeMasksEqual(*a, *b)
}

func cloneNodeMasks(m map[string]NodeMasksDoc) map[string]NodeMasksDoc {
	if m == nil {
		return nil
	}
	out := make(map[string]NodeMasksDoc, len(m))
	for k, v := range m {
		out[k] = v.Clone()
	}
	return out
}

func cloneNodeMasksPtr(p *map[string]NodeMasksDoc) *map[string]NodeMasksDoc {
	if p == nil {
		return nil
	}
	c := cloneNodeMasks(*p)
	if c == nil {
		c = map[string]NodeMasksDoc{}
	}
	return &c
}

// mergeNodeMasks merges an object's whole NodeMasks map as one value: a side that left it as base takes the other's, and two different changes conflict.
func mergeNodeMasks(m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs map[string]NodeMasksDoc) map[string]NodeMasksDoc {
	if nodeMasksEqual(ours, theirs) {
		if !nodeMasksEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneNodeMasks(ours)
	}
	if nodeMasksEqual(ours, base) {
		st.mark(false, true)
		return cloneNodeMasks(theirs)
	}
	if nodeMasksEqual(theirs, base) {
		st.mark(true, false)
		return cloneNodeMasks(ours)
	}
	var baseVal any
	if m.hasBase && len(base) > 0 {
		baseVal = base
	}
	m.addConflict(MergeConflict{Kind: ConflictField, Scope: ctx.scope, Layer: ctx.layer, Object: ctx.object, Target: ctx.target, Field: field, Base: toYAMLValue(baseVal), Ours: toYAMLValue(ours), Theirs: toYAMLValue(theirs)})
	return cloneNodeMasks(ours)
}

// mergeNodeMasksPtr merges an override's NodeMasks the way mergeNodeMasks merges an object's, with nil (unset) distinct from an empty map (cleared).
func mergeNodeMasksPtr(m *sceneMerger, st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *map[string]NodeMasksDoc) *map[string]NodeMasksDoc {
	if nodeMasksPtrEqual(ours, theirs) {
		if !nodeMasksPtrEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneNodeMasksPtr(ours)
	}
	if nodeMasksPtrEqual(ours, base) {
		st.mark(false, true)
		return cloneNodeMasksPtr(theirs)
	}
	if nodeMasksPtrEqual(theirs, base) {
		st.mark(true, false)
		return cloneNodeMasksPtr(ours)
	}
	var baseVal, oursVal, theirsVal any
	if m.hasBase && base != nil {
		baseVal = *base
	}
	if ours != nil {
		oursVal = *ours
	}
	if theirs != nil {
		theirsVal = *theirs
	}
	m.addConflict(MergeConflict{Kind: ConflictField, Scope: ctx.scope, Layer: ctx.layer, Object: ctx.object, Target: ctx.target, Field: field, Base: toYAMLValue(baseVal), Ours: toYAMLValue(oursVal), Theirs: toYAMLValue(theirsVal)})
	return cloneNodeMasksPtr(ours)
}

// mergeDeforms merges an object's deform list as one value: a side that changed it wins, and both sides changing it differently is a conflict that keeps ours.
func (m *sceneMerger) mergeDeforms(st *sideTracker, ctx conflictCtx, field string, base, ours, theirs []DeformDoc) []DeformDoc {
	if deformsEqual(ours, theirs) {
		if !deformsEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneDeforms(ours)
	}
	if deformsEqual(ours, base) {
		st.mark(false, true)
		return cloneDeforms(theirs)
	}
	if deformsEqual(theirs, base) {
		st.mark(true, false)
		return cloneDeforms(ours)
	}
	var baseVal any
	if m.hasBase && len(base) > 0 {
		baseVal = base
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Target:  ctx.target,
		Field:   field,
		Base:    toYAMLValue(baseVal),
		Ours:    toYAMLValue(ours),
		Theirs:  toYAMLValue(theirs),
		Message: fmt.Sprintf("both sides changed %s differently", field),
	})
	return cloneDeforms(ours)
}

// mergeDeformsPtr merges an override's deform list, where nil leaves the object's deforms alone and an empty list removes them.
func (m *sceneMerger) mergeDeformsPtr(st *sideTracker, ctx conflictCtx, field string, base, ours, theirs *[]DeformDoc) *[]DeformDoc {
	if reflect.DeepEqual(ours, theirs) {
		if !reflect.DeepEqual(ours, base) {
			st.mark(true, true)
		}
		return cloneDeformsPtr(ours)
	}
	if reflect.DeepEqual(ours, base) {
		st.mark(false, true)
		return cloneDeformsPtr(theirs)
	}
	if reflect.DeepEqual(theirs, base) {
		st.mark(true, false)
		return cloneDeformsPtr(ours)
	}
	var baseVal, oursVal, theirsVal any
	if m.hasBase && base != nil {
		baseVal = *base
	}
	if ours != nil {
		oursVal = *ours
	}
	if theirs != nil {
		theirsVal = *theirs
	}
	m.addConflict(MergeConflict{
		Kind:    ConflictField,
		Scope:   ctx.scope,
		Layer:   ctx.layer,
		Object:  ctx.object,
		Target:  ctx.target,
		Field:   field,
		Base:    toYAMLValue(baseVal),
		Ours:    toYAMLValue(oursVal),
		Theirs:  toYAMLValue(theirsVal),
		Message: fmt.Sprintf("both sides changed %s differently", field),
	})
	return cloneDeformsPtr(ours)
}
