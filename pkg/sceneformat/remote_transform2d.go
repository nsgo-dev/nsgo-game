package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
)

// RemoteTransform2DComponentVersion is the schema version of the built-in "remote_transform2d" component.
const RemoteTransform2DComponentVersion = 1

// RemoteTransform2DComponentName is the built-in remote transform component name in scene YAML files.
const RemoteTransform2DComponentName = "remote_transform2d"

// RemoteTransform2DComponent returns the ComponentType schema for the built-in "remote_transform2d"
// component, which pushes enabled 2D transform channels (position, rotation, scale) from its owning
// object to a target object on any layer without reparenting.
func RemoteTransform2DComponent() ComponentType {
	return ComponentType{
		Name: RemoteTransform2DComponentName,
		Doc:  "Pushes enabled 2D transform channels (position, rotation, scale) to another scene object across layers without reparenting.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: RemoteTransform2DComponentVersion, Min: Float64(RemoteTransform2DComponentVersion), Max: Float64(RemoteTransform2DComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "remotePath", Kind: FieldObject, Default: "", Doc: "Target object ID to push transforms to (empty disables syncing)."},
			{Name: "updatePosition", Kind: FieldBool, Default: true, Doc: "Pushes position (X, Y) to the target object when true."},
			{Name: "updateRotation", Kind: FieldBool, Default: true, Doc: "Pushes 2D rotation to the target object when true."},
			{Name: "updateScale", Kind: FieldBool, Default: true, Doc: "Pushes 2D scale (ScaleX, ScaleY) to the target object when true."},
			{Name: "useGlobalCoordinates", Kind: FieldBool, Default: true, Doc: "Pushes world-space coordinates converted into the target's parent space when true, or copies local transform fields directly when false."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Enables pushing transforms to remotePath when true."},
		},
	}
}

// RegisterRemoteTransform2DComponent registers the built-in "remote_transform2d" component type on reg.
func RegisterRemoteTransform2DComponent(reg *ComponentRegistry) error {
	return reg.Register(RemoteTransform2DComponent())
}

// RemoteTransform2DComponentRegistry returns a new ComponentRegistry pre-populated with "remote_transform2d".
func RemoteTransform2DComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterRemoteTransform2DComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinRemoteTransform2DOnce sync.Once
	builtinRemoteTransform2DReg  *ComponentRegistry
)

func getBuiltinRemoteTransform2DReg() *ComponentRegistry {
	builtinRemoteTransform2DOnce.Do(func() {
		builtinRemoteTransform2DReg = RemoteTransform2DComponentRegistry()
	})
	return builtinRemoteTransform2DReg
}

// RemoteTransform2DSpec is the decoded configuration of a built-in "remote_transform2d" component.
type RemoteTransform2DSpec struct {
	RemotePath           string
	UpdatePosition       bool
	UpdateRotation       bool
	UpdateScale          bool
	UseGlobalCoordinates bool
	Enabled              bool
}

func decodeRemoteTransform2D(objectID string, raw any) (RemoteTransform2DSpec, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return RemoteTransform2DSpec{}, &ComponentError{
			Object:    objectID,
			Component: RemoteTransform2DComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinRemoteTransform2DReg().Resolve(RemoteTransform2DComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objectID
		}
		return RemoteTransform2DSpec{}, err
	}
	ref, _ := resolved["remotePath"].(ObjectRef)
	if ref.ID != "" && ref.ID == objectID {
		return RemoteTransform2DSpec{}, &ComponentError{
			Object:    objectID,
			Component: RemoteTransform2DComponentName,
			Field:     "remotePath",
			Msg:       fmt.Sprintf("remotePath %q cannot target itself", ref.ID),
		}
	}
	return RemoteTransform2DSpec{
		RemotePath:           ref.ID,
		UpdatePosition:       resolved["updatePosition"].(bool),
		UpdateRotation:       resolved["updateRotation"].(bool),
		UpdateScale:          resolved["updateScale"].(bool),
		UseGlobalCoordinates: resolved["useGlobalCoordinates"].(bool),
		Enabled:              resolved["enabled"].(bool),
	}, nil
}

func checkRemoteTransform2DCrossFields(objectID string, raw any) error {
	_, err := decodeRemoteTransform2D(objectID, raw)
	return err
}

func validateRemoteTransform2DMap(objectID string, raw any, compPath []string, where string, objectIDs map[string]struct{}) error {
	spec, err := decodeRemoteTransform2D(objectID, raw)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) && ce.Field != "" {
			return fieldErr(at(compPath, ce.Field), "sceneformat: %s component %q field %q: %s", where, RemoteTransform2DComponentName, ce.Field, ce.Msg)
		}
		return fieldErr(compPath, "sceneformat: %s component %q: %s", where, RemoteTransform2DComponentName, err.Error())
	}
	if objectIDs != nil && spec.RemotePath != "" {
		if _, exists := objectIDs[spec.RemotePath]; !exists {
			return fieldErr(at(compPath, "remotePath"), "sceneformat: %s component %q field %q: unknown object %q in scene", where, RemoteTransform2DComponentName, "remotePath", spec.RemotePath)
		}
	}
	return nil
}

func validateRemoteTransform2DComponents(doc *SceneDoc, objectIDs map[string]struct{}, skipObjectComponents bool) error {
	if doc == nil {
		return nil
	}
	var checkIDs map[string]struct{}
	if !doc.RefersToScenes() {
		checkIDs = objectIDs
	}
	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			comps := doc.Overrides[id].Components
			if raw, has := comps[RemoteTransform2DComponentName]; has {
				if err := validateRemoteTransform2DMap(id, raw, []string{"overrides", id, "components", RemoteTransform2DComponentName}, fmt.Sprintf("override %q", id), checkIDs); err != nil {
					return err
				}
			}
		}
	}
	var visit func(layerName string, base []string, objs []ObjectDoc) error
	visit = func(layerName string, base []string, objs []ObjectDoc) error {
		for i := range objs {
			o := &objs[i]
			op := append(base, smallItoa(i))
			if !skipObjectComponents && o.Components != nil {
				if raw, has := o.Components[RemoteTransform2DComponentName]; has {
					where := fmt.Sprintf("layer %q object %q", layerName, o.ID)
					if err := validateRemoteTransform2DMap(o.ID, raw, at(op, "components", RemoteTransform2DComponentName), where, checkIDs); err != nil {
						return err
					}
				}
			}
			if len(o.Overrides) > 0 {
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					comps := o.Overrides[id].Components
					if raw, has := comps[RemoteTransform2DComponentName]; has {
						if err := validateRemoteTransform2DMap(id, raw, at(op, "overrides", id, "components", RemoteTransform2DComponentName), fmt.Sprintf("layer %q object %q override %q", layerName, o.ID, id), nil); err != nil {
							return err
						}
					}
				}
			}
			if len(o.Children) > 0 {
				if err := visit(layerName, at(op, "children"), o.Children); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for li := range doc.Layers {
		l := &doc.Layers[li]
		if err := visit(l.Name, []string{"layers", smallItoa(li), "objects"}, l.Objects); err != nil {
			return err
		}
	}
	return nil
}

// BuiltRemoteTransform2D is the runtime state of one built-in "remote_transform2d" component.
// BuiltScene.Update, BuiltScene.Step, BuiltObject.Sync, and BuiltScene.SyncRemoteTransforms2D push
// its enabled transform channels from Object to BuiltScene.Objects[RemotePath] across layers.
type BuiltRemoteTransform2D struct {
	Object               *BuiltObject
	RemotePath           string
	UpdatePosition       bool
	UpdateRotation       bool
	UpdateScale          bool
	UseGlobalCoordinates bool
	Enabled              bool
}

func extractRemoteTransforms2D(built *BuiltScene) ([]*BuiltRemoteTransform2D, map[*BuiltObject]*BuiltRemoteTransform2D, error) {
	var list []*BuiltRemoteTransform2D
	var byObj map[*BuiltObject]*BuiltRemoteTransform2D
	for li := range built.Doc.Layers {
		var err error
		WalkObjects(built.Doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			raw, has := o.Components[RemoteTransform2DComponentName]
			if !has {
				return true
			}
			spec, e := decodeRemoteTransform2D(o.ID, raw)
			if e != nil {
				err = e
				return false
			}
			bo := built.Objects[o.ID]
			if bo == nil {
				return true
			}
			rt := newBuiltRemoteTransform2D(bo, spec)
			list = append(list, rt)
			if byObj == nil {
				byObj = make(map[*BuiltObject]*BuiltRemoteTransform2D)
			}
			byObj[bo] = rt
			return true
		})
		if err != nil {
			return nil, nil, err
		}
	}
	return list, byObj, nil
}

func extractSubtreeRemoteTransforms2D(root *BuiltObject) ([]*BuiltRemoteTransform2D, error) {
	var out []*BuiltRemoteTransform2D
	var walk func(bo *BuiltObject) error
	walk = func(bo *BuiltObject) error {
		if bo == nil || bo.Doc == nil {
			return nil
		}
		if raw, has := bo.Doc.Components[RemoteTransform2DComponentName]; has {
			spec, err := decodeRemoteTransform2D(bo.ID, raw)
			if err != nil {
				return err
			}
			out = append(out, newBuiltRemoteTransform2D(bo, spec))
		}
		for _, c := range bo.Children {
			if err := walk(c); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root); err != nil {
		return nil, err
	}
	return out, nil
}

func newBuiltRemoteTransform2D(bo *BuiltObject, spec RemoteTransform2DSpec) *BuiltRemoteTransform2D {
	return &BuiltRemoteTransform2D{
		Object:               bo,
		RemotePath:           spec.RemotePath,
		UpdatePosition:       spec.UpdatePosition,
		UpdateRotation:       spec.UpdateRotation,
		UpdateScale:          spec.UpdateScale,
		UseGlobalCoordinates: spec.UseGlobalCoordinates,
		Enabled:              spec.Enabled,
	}
}

func removeRemoteTransformCompact(slice []*BuiltRemoteTransform2D, target *BuiltRemoteTransform2D) []*BuiltRemoteTransform2D {
	for i, item := range slice {
		if item == target {
			copy(slice[i:], slice[i+1:])
			slice[len(slice)-1] = nil
			return slice[:len(slice)-1]
		}
	}
	return slice
}

// SyncRemoteTransforms2D pushes enabled transform channels for every active built-in
// "remote_transform2d" component in document order, safely guarding against cycles.
func (s *BuiltScene) SyncRemoteTransforms2D() {
	if s == nil || len(s.RemoteTransforms2D) == 0 {
		return
	}
	for _, rt := range s.RemoteTransforms2D {
		if rt != nil {
			s.pushRemoteTransform2D(rt)
		}
	}
}

func (s *BuiltScene) syncSubtreeRemoteTransforms2D(bo *BuiltObject) {
	if s == nil || bo == nil || len(s.remoteTransformByObject) == 0 {
		return
	}
	var walk func(cur *BuiltObject)
	walk = func(cur *BuiltObject) {
		if cur == nil || cur.isDead() {
			return
		}
		if rt := s.remoteTransformByObject[cur]; rt != nil {
			s.pushRemoteTransform2D(rt)
		}
		for _, c := range cur.Children {
			walk(c)
		}
	}
	walk(bo)
}

func (s *BuiltScene) pushRemoteTransform2D(rt *BuiltRemoteTransform2D) {
	if s == nil || rt == nil || !rt.Enabled || rt.RemotePath == "" {
		return
	}
	if !rt.UpdatePosition && !rt.UpdateRotation && !rt.UpdateScale {
		return
	}
	src := rt.Object
	if src == nil || !src.Active() || src.Doc == nil {
		return
	}
	dst := s.Objects[rt.RemotePath]
	if dst == nil || dst == src || dst.isDead() || dst.Doc == nil {
		return
	}
	if s.remoteSyncVisiting == nil {
		s.remoteSyncVisiting = make(map[*BuiltObject]bool)
	}
	if s.remoteSyncVisiting[src] || s.remoteSyncVisiting[dst] {
		return
	}
	s.remoteSyncVisiting[src] = true
	defer delete(s.remoteSyncVisiting, src)

	var wantX, wantY, wantRot, wantSX, wantSY float32
	if !rt.UseGlobalCoordinates {
		wantX, wantY, wantRot, wantSX, wantSY = src.Doc.clampedTransform2D()
	} else {
		var wx, wy, wrot, wsx, wsy float32
		if src.Parent == nil || src.Doc.TopLevel {
			wx, wy, wrot, wsx, wsy = src.Doc.clampedTransform2D()
		} else {
			wx, wy, wrot, wsx, wsy, _, _ = decomposeSpriteTransform(src.World)
		}
		if dst.Parent == nil || dst.Doc.TopLevel {
			wantX, wantY, wantRot, wantSX, wantSY = wx, wy, wrot, wsx, wsy
		} else {
			pw := dst.Parent.World
			if inv, ok := pw.Invert(); ok {
				dwx, dwy, dwrot, dwsx, dwsy, dwSkewX, dwSkewY := decomposeSpriteTransform(dst.World)
				tx, ty := dwx, dwy
				if rt.UpdatePosition {
					tx, ty = wx, wy
				}
				trot := dwrot
				if rt.UpdateRotation {
					trot = wrot
				}
				tsx, tsy := dwsx, dwsy
				if rt.UpdateScale {
					tsx, tsy = wsx, wsy
				}
				targetWorld := math2d.TRSSkew(math2d.V2(tx, ty), trot, math2d.V2(tsx, tsy), math2d.V2(dwSkewX, dwSkewY))
				rel := inv.Mul(targetWorld)
				wantX, wantY, wantRot, wantSX, wantSY, _, _ = decomposeSpriteTransform(rel)
			} else {
				wantX, wantY = wx-pw.Tx, wy-pw.Ty
				_, _, prot, psx, psy, _, _ := decomposeSpriteTransform(pw)
				if float64(pw.A)*float64(pw.D)-float64(pw.B)*float64(pw.C) < 0 {
					wantRot = prot - wrot
				} else {
					wantRot = wrot - prot
				}
				if psx != 0 {
					wantSX = wsx / psx
				}
				if psy != 0 {
					wantSY = wsy / psy
				}
			}
		}
	}

	changed := false
	dod := dst.Doc
	if rt.UpdatePosition && isFinite(wantX) && isFinite(wantY) {
		if dod.X != wantX || dod.Y != wantY {
			dod.X = wantX
			dod.Y = wantY
			changed = true
		}
	}
	if rt.UpdateRotation && isFinite(wantRot) {
		if dod.Rotation != wantRot {
			dod.Rotation = wantRot
			changed = true
		}
	}
	if rt.UpdateScale && isFinite(wantSX) && isFinite(wantSY) {
		if dod.EffectiveScaleX() != wantSX || dod.EffectiveScaleY() != wantSY {
			if dod.ScaleX != nil {
				*dod.ScaleX = wantSX
			} else {
				dod.ScaleX = Float32(wantSX)
			}
			if dod.ScaleY != nil {
				*dod.ScaleY = wantSY
			} else {
				dod.ScaleY = Float32(wantSY)
			}
			changed = true
		}
	}
	if !changed {
		return
	}
	dst.Sync()
	if s.Physics != nil {
		syncPhysicsSubtree2D(s.Physics, dst)
	}
}

func syncPhysicsSubtree2D(ps *PhysicsScene, bo *BuiltObject) {
	if ps == nil || bo == nil || !bo.Active() {
		return
	}
	ps.syncMovedObject2D(bo)
	for _, c := range bo.Children {
		if c != nil && (c.Doc == nil || !c.Doc.TopLevel) {
			syncPhysicsSubtree2D(ps, c)
		}
	}
}
