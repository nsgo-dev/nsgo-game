package sceneformat

import (
	"fmt"
	"math"
	"slices"
	"sort"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/ai"
	"github.com/nsgo-dev/nsgo-game/pkg/ai/smart3d"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// SmartObjectComponentVersion is the schema version of the built-in "smart_object" scene component.
const SmartObjectComponentVersion = 1

// SmartObjectComponentName is the canonical scene YAML component key for smart objects.
const SmartObjectComponentName = "smart_object"

// SmartSlotDoc is one authored interaction slot inside a "smart_object" scene component.
type SmartSlotDoc struct {
	// ID uniquely identifies this slot within its owning smart object.
	ID string `yaml:"id"`
	// Offset is the slot's local [x, y] position relative to the object origin; in a Y-up 3D scene (ExtractSmartObjects3D) y is the slot's height above the origin.
	Offset [2]float64 `yaml:"offset,omitempty"`
	// OffsetZ is the slot's optional local Z offset, read only by ExtractSmartObjects3D.
	OffsetZ float64 `yaml:"offsetZ,omitempty"`
	// Facing is the slot's local facing angle in radians (0 = +X, pi/2 = +Y, or +Z in a 3D scene), added to the object's rotation.
	Facing float64 `yaml:"facing,omitempty"`
	// Tags are optional slot-level gameplay activity tags.
	Tags []string `yaml:"tags,omitempty"`
	// Behavior names the interaction behavior interpreted by the game or a behavior-tree action.
	Behavior string `yaml:"behavior,omitempty"`
	// Params holds optional behavior parameters passed to the game or behavior-tree action.
	Params map[string]any `yaml:"params,omitempty"`
}

// IsSmartObjectComponent reports whether name is the built-in "smart_object" component type.
func IsSmartObjectComponent(name string) bool {
	return name == SmartObjectComponentName
}

// SmartObjectComponent returns the ComponentType schema for the built-in "smart_object" component.
func SmartObjectComponent() ComponentType {
	return ComponentType{
		Name: SmartObjectComponentName,
		Doc:  "World object advertising tagged interaction slots that AI agents discover, claim, use, and release.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: SmartObjectComponentVersion, Min: Float64(SmartObjectComponentVersion), Max: Float64(SmartObjectComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Whether the smart object starts enabled and visible to agent queries."},
			{Name: "tags", Kind: FieldStringList, Doc: "Object-level gameplay activity tags inherited by every slot."},
			{Name: "slots", Kind: FieldSmartSlots, Doc: "Interaction slots relative to the object origin."},
		},
	}
}

// RegisterSmartObjectComponent registers the built-in "smart_object" component type on reg.
func RegisterSmartObjectComponent(reg *ComponentRegistry) error {
	return reg.Register(SmartObjectComponent())
}

// SmartObjectComponentRegistry returns a new ComponentRegistry pre-populated with the built-in "smart_object" component.
func SmartObjectComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterSmartObjectComponent(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinSmartObjectOnce sync.Once
	builtinSmartObjectReg  *ComponentRegistry
)

func getBuiltinSmartObjectReg() *ComponentRegistry {
	builtinSmartObjectOnce.Do(func() {
		builtinSmartObjectReg = SmartObjectComponentRegistry()
	})
	return builtinSmartObjectReg
}

// SmartSlotDebug describes one resolved smart-object slot in local and world space for editor overlays and handles.
type SmartSlotDebug struct {
	ID          string
	LocalOffset [2]float64
	LocalFacing float64
	Tags        []string
	Behavior    string
	Params      map[string]any
	WorldPos    core.Point
	WorldFacing float64
}

// SmartObjectDebug describes a resolved smart_object component in local and world space for editor overlays and handles.
type SmartObjectDebug struct {
	ObjectID      string
	Enabled       bool
	Tags          []string
	WorldOrigin   core.Point
	WorldRotation float64
	Slots         []SmartSlotDebug
}

// ParseSmartSlots validates and decodes a raw component field value into a []SmartSlotDoc.
func ParseSmartSlots(v any) ([]SmartSlotDoc, error) {
	slots, msg := checkSmartSlots(v)
	if msg != "" {
		return nil, fmt.Errorf("sceneformat: smart_object.slots: %s", msg)
	}
	return slots, nil
}

// resolveSmartObjectComponent validates o's "smart_object" component and returns its resolved fields, or false when o has none.
func resolveSmartObjectComponent(o *ObjectDoc) (map[string]any, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, false, nil
	}
	raw, ok := o.Components[SmartObjectComponentName]
	if !ok {
		return nil, false, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return nil, false, &ComponentError{
			Object:    o.ID,
			Component: SmartObjectComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	res, err := getBuiltinSmartObjectReg().Resolve(SmartObjectComponentName, m)
	if err != nil {
		if ce, ok := err.(*ComponentError); ok {
			ce.Object = o.ID
		}
		return nil, false, err
	}
	return res, true, nil
}

// ExtractSmartObject resolves a "smart_object" component from o at world (or o's local transform when world is nil).
func ExtractSmartObject(o *ObjectDoc, world *math2d.Affine) (SmartObjectDebug, bool, error) {
	res, ok, err := resolveSmartObjectComponent(o)
	if !ok || err != nil {
		return SmartObjectDebug{}, false, err
	}

	xf := o.LocalTransform()
	if world != nil {
		xf = *world
	}
	origin := xf.TransformPoint(math2d.Zero())
	if !isFinite64(float64(origin.X)) || !isFinite64(float64(origin.Y)) {
		return SmartObjectDebug{}, false, fmt.Errorf("sceneformat: object %q component %q world origin overflows float32", o.ID, SmartObjectComponentName)
	}
	worldRot := math.Atan2(float64(xf.B), float64(xf.A))

	enabled, _ := res["enabled"].(bool)
	objTags, _ := res["tags"].([]string)
	slotDocs, _ := res["slots"].([]SmartSlotDoc)

	dbg := SmartObjectDebug{
		ObjectID:      o.ID,
		Enabled:       enabled,
		Tags:          slices.Clone(objTags),
		WorldOrigin:   core.Point{X: core.Points(origin.X), Y: core.Points(origin.Y)},
		WorldRotation: worldRot,
		Slots:         make([]SmartSlotDebug, len(slotDocs)),
	}
	for i, sl := range slotDocs {
		lx, ly := float32(sl.Offset[0]), float32(sl.Offset[1])
		if !isFinite64(float64(lx)) || !isFinite64(float64(ly)) {
			return SmartObjectDebug{}, false, fmt.Errorf("sceneformat: object %q component %q slot %q offset overflows float32", o.ID, SmartObjectComponentName, sl.ID)
		}
		wp := xf.TransformPoint(math2d.V2(lx, ly))
		if !isFinite64(float64(wp.X)) || !isFinite64(float64(wp.Y)) {
			return SmartObjectDebug{}, false, fmt.Errorf("sceneformat: object %q component %q slot %q world position overflows float32", o.ID, SmartObjectComponentName, sl.ID)
		}
		dir := xf.TransformVector(math2d.V2(float32(math.Cos(sl.Facing)), float32(math.Sin(sl.Facing))))
		wf := worldRot + sl.Facing
		if math.Hypot(float64(dir.X), float64(dir.Y)) > 1e-6 {
			wf = math.Atan2(float64(dir.Y), float64(dir.X))
		}
		dbg.Slots[i] = SmartSlotDebug{
			ID:          sl.ID,
			LocalOffset: sl.Offset,
			LocalFacing: sl.Facing,
			Tags:        slices.Clone(sl.Tags),
			Behavior:    sl.Behavior,
			Params:      cloneSmartParamMap(sl.Params),
			WorldPos:    core.Point{X: core.Points(wp.X), Y: core.Points(wp.Y)},
			WorldFacing: wf,
		}
	}
	return dbg, true, nil
}

// ExtractSmartObjects extracts all authored "smart_object" components from doc in deterministic
// document order (including nested child objects, composing parent 2D transforms).
func ExtractSmartObjects(doc *SceneDoc) ([]ai.SmartObject, error) {
	if doc == nil {
		return nil, nil
	}
	var out []ai.SmartObject
	var visit func(objs []ObjectDoc, parentAffine math2d.Affine) error
	visit = func(objs []ObjectDoc, parentAffine math2d.Affine) error {
		for i := range objs {
			o := &objs[i]
			local := objectLocalAffine(o)
			world := local
			if !o.TopLevel {
				world = parentAffine.Mul(local)
			}
			if dbg, ok, err := ExtractSmartObject(o, &world); err != nil {
				return err
			} else if ok {
				out = append(out, smartObjectFromDebug(dbg))
			}
			if len(o.Children) > 0 {
				if err := visit(o.Children, world); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for li := range doc.Layers {
		if err := visit(doc.Layers[li].Objects, math2d.Identity()); err != nil {
			return nil, err
		}
	}
	return out, nil
}

// ExtractBuiltSmartObjects extracts all authored "smart_object" components from a resolved BuiltScene.
func ExtractBuiltSmartObjects(scene *BuiltScene) ([]ai.SmartObject, error) {
	if scene == nil || scene.Doc == nil {
		return nil, nil
	}
	return ExtractSmartObjects(scene.Doc)
}

// PopulateSmartObjects extracts all "smart_object" components from scene and registers them on reg,
// disabling any whose authored enabled flag is false.
func PopulateSmartObjects(scene *BuiltScene, reg *ai.SmartObjects) error {
	if scene == nil || reg == nil {
		return nil
	}
	objs, err := ExtractBuiltSmartObjects(scene)
	if err != nil {
		return err
	}
	for _, o := range objs {
		enabled := o.Enabled
		reg.Register(o)
		if !enabled {
			reg.Disable(o.ID)
		}
	}
	return nil
}

// ExtractSmartObjects3D extracts all authored "smart_object" components from a Y-up 3D scene in deterministic document order as smart3d objects, placing each at its object's composed 3D world transform (x, y, posZ, rotX, rotY, rotZ and scale, as ObjectLocalTransform3D reads them) instead of the 2D transform ExtractSmartObjects uses.
//
// A slot's local offset is (offset[0], offset[1], offsetZ) in the object's frame, so offset[1] is its height above the object's origin, and its facing angle turns from +X toward +Z about the object's local up axis: local facing (cos facing, 0, sin facing). Object scale is folded into each slot's Offset and Facing, since a smart3d object has only a position and a rotation.
func ExtractSmartObjects3D(doc *SceneDoc) ([]smart3d.Object, error) {
	if doc == nil {
		return nil, nil
	}
	var out []smart3d.Object
	err := walkObjectsWorld3D(doc, func(o *ObjectDoc, world math3d.Transform) error {
		res, ok, err := resolveSmartObjectComponent(o)
		if !ok || err != nil {
			return err
		}
		if !world.Pos.IsFinite() {
			return fmt.Errorf("sceneformat: object %q component %q world origin overflows float32", o.ID, SmartObjectComponentName)
		}
		enabled, _ := res["enabled"].(bool)
		objTags, _ := res["tags"].([]string)
		slotDocs, _ := res["slots"].([]SmartSlotDoc)
		obj := smart3d.Object{
			ID:       o.ID,
			Pos:      world.Pos,
			Rotation: world.Rot,
			Tags:     slices.Clone(objTags),
			Enabled:  enabled,
			Slots:    make([]smart3d.Slot, len(slotDocs)),
		}
		for i, sl := range slotDocs {
			offset := world.Scale.Mul(math3d.Vec3{X: float32(sl.Offset[0]), Y: float32(sl.Offset[1]), Z: float32(sl.OffsetZ)})
			if !offset.IsFinite() {
				return fmt.Errorf("sceneformat: object %q component %q slot %q offset overflows float32", o.ID, SmartObjectComponentName, sl.ID)
			}
			local := math3d.Vec3{X: float32(math.Cos(sl.Facing)), Z: float32(math.Sin(sl.Facing))}
			facing := world.Scale.Mul(local)
			if l := facing.Len(); l > 1e-6 && !math.IsInf(float64(l), 0) {
				facing = facing.Scale(1 / l)
			} else {
				facing = local
			}
			obj.Slots[i] = smart3d.Slot{
				ID:       sl.ID,
				Offset:   offset,
				Facing:   facing,
				Tags:     slices.Clone(sl.Tags),
				Behavior: sl.Behavior,
				Params:   cloneSmartParamMap(sl.Params),
			}
		}
		out = append(out, obj)
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// ExtractBuiltSmartObjects3D extracts all authored "smart_object" components from a resolved 3D BuiltScene, as ExtractSmartObjects3D does.
func ExtractBuiltSmartObjects3D(scene *BuiltScene) ([]smart3d.Object, error) {
	if scene == nil || scene.Doc == nil {
		return nil, nil
	}
	return ExtractSmartObjects3D(scene.Doc)
}

// PopulateSmartObjects3D extracts all "smart_object" components from a 3D scene and registers them on reg, disabling any whose authored enabled flag is false.
func PopulateSmartObjects3D(scene *BuiltScene, reg *smart3d.SmartObjects) error {
	if scene == nil || reg == nil {
		return nil
	}
	objs, err := ExtractBuiltSmartObjects3D(scene)
	if err != nil {
		return err
	}
	for _, o := range objs {
		reg.Register(o)
		if !o.Enabled {
			reg.Disable(o.ID)
		}
	}
	return nil
}

func smartObjectFromDebug(dbg SmartObjectDebug) ai.SmartObject {
	ox, oy := float64(dbg.WorldOrigin.X), float64(dbg.WorldOrigin.Y)
	cosNeg, sinNeg := math.Cos(-dbg.WorldRotation), math.Sin(-dbg.WorldRotation)
	slots := make([]ai.SmartSlot, len(dbg.Slots))
	for i, sl := range dbg.Slots {
		dx := float64(sl.WorldPos.X) - ox
		dy := float64(sl.WorldPos.Y) - oy
		localX := cosNeg*dx - sinNeg*dy
		localY := sinNeg*dx + cosNeg*dy
		slots[i] = ai.SmartSlot{
			ID:       sl.ID,
			X:        normZero64(localX),
			Y:        normZero64(localY),
			Facing:   normZero64(sl.WorldFacing - dbg.WorldRotation),
			Tags:     slices.Clone(sl.Tags),
			Behavior: sl.Behavior,
			Params:   cloneSmartParamMap(sl.Params),
		}
	}
	return ai.SmartObject{
		ID:       dbg.ObjectID,
		X:        normZero64(ox),
		Y:        normZero64(oy),
		Rotation: normZero64(dbg.WorldRotation),
		Tags:     slices.Clone(dbg.Tags),
		Enabled:  dbg.Enabled,
		Slots:    slots,
	}
}

func checkSmartSlots(v any) ([]SmartSlotDoc, string) {
	if v == nil {
		return nil, ""
	}
	switch xs := v.(type) {
	case []SmartSlotDoc:
		out := make([]SmartSlotDoc, len(xs))
		seen := make(map[string]bool, len(xs))
		for i, sl := range xs {
			norm, msg := normalizeSmartSlotDoc(sl, i, seen)
			if msg != "" {
				return nil, msg
			}
			out[i] = norm
		}
		return out, ""
	case []any:
		out := make([]SmartSlotDoc, len(xs))
		seen := make(map[string]bool, len(xs))
		for i, elem := range xs {
			sl, msg := decodeSmartSlotAny(elem, i)
			if msg != "" {
				return nil, msg
			}
			norm, msg := normalizeSmartSlotDoc(sl, i, seen)
			if msg != "" {
				return nil, msg
			}
			out[i] = norm
		}
		return out, ""
	default:
		return nil, "want list of smart slots, got " + describeValue(v)
	}
}

func decodeSmartSlotAny(elem any, idx int) (SmartSlotDoc, string) {
	if sl, ok := elem.(SmartSlotDoc); ok {
		return sl, ""
	}
	m, ok := elem.(map[string]any)
	if !ok {
		return SmartSlotDoc{}, fmt.Sprintf("slot %d must be a mapping, got %s", idx, describeValue(elem))
	}
	var sl SmartSlotDoc
	for k, v := range m {
		switch k {
		case "id":
			s, ok := v.(string)
			if !ok {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d id: want string, got %s", idx, describeValue(v))
			}
			sl.ID = s
		case "offset":
			pt, ok := parsePointPair(v)
			if !ok {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d offset: want finite [x, y] pair, got %s", idx, describeValue(v))
			}
			sl.Offset = pt
		case "offsetZ":
			f, ok := toFloat(v)
			if !ok || !isFinite64(f) {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d offsetZ: want finite float, got %s", idx, describeValue(v))
			}
			sl.OffsetZ = f
		case "facing":
			f, ok := toFloat(v)
			if !ok || !isFinite64(f) {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d facing: want finite float, got %s", idx, describeValue(v))
			}
			sl.Facing = f
		case "tags":
			tagsList, msg := decodeSlotTags(v)
			if msg != "" {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d tags: %s", idx, msg)
			}
			sl.Tags = tagsList
		case "behavior":
			s, ok := v.(string)
			if !ok {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d behavior: want string, got %s", idx, describeValue(v))
			}
			sl.Behavior = s
		case "params":
			if v == nil {
				continue
			}
			pm, ok := v.(map[string]any)
			if !ok {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d params: want mapping, got %s", idx, describeValue(v))
			}
			if msg := checkSmartParamMap(pm); msg != "" {
				return SmartSlotDoc{}, fmt.Sprintf("slot %d params: %s", idx, msg)
			}
			sl.Params = pm
		default:
			return SmartSlotDoc{}, fmt.Sprintf("slot %d: unknown field %q (allowed: id, offset, offsetZ, facing, tags, behavior, params)", idx, k)
		}
	}
	return sl, ""
}

func decodeSlotTags(v any) ([]string, string) {
	if v == nil {
		return nil, ""
	}
	switch xs := v.(type) {
	case []string:
		return slices.Clone(xs), ""
	case []any:
		out := make([]string, len(xs))
		for i, elem := range xs {
			s, ok := elem.(string)
			if !ok {
				return nil, fmt.Sprintf("element %d: want string, got %s", i, describeValue(elem))
			}
			out[i] = s
		}
		return out, ""
	default:
		return nil, "want list of strings, got " + describeValue(v)
	}
}

func normalizeSmartSlotDoc(sl SmartSlotDoc, idx int, seen map[string]bool) (SmartSlotDoc, string) {
	if sl.ID == "" {
		return SmartSlotDoc{}, fmt.Sprintf("slot %d must have a non-empty id", idx)
	}
	if seen[sl.ID] {
		return SmartSlotDoc{}, fmt.Sprintf("duplicate slot id %q", sl.ID)
	}
	if !isFinite64(sl.Offset[0]) || !isFinite64(sl.Offset[1]) {
		return SmartSlotDoc{}, fmt.Sprintf("slot %q offset must be finite", sl.ID)
	}
	if !isFinite64(sl.OffsetZ) {
		return SmartSlotDoc{}, fmt.Sprintf("slot %q offsetZ must be finite", sl.ID)
	}
	if !isFinite64(sl.Facing) {
		return SmartSlotDoc{}, fmt.Sprintf("slot %q facing must be finite", sl.ID)
	}
	if sl.Params != nil {
		if msg := checkSmartParamMap(sl.Params); msg != "" {
			return SmartSlotDoc{}, fmt.Sprintf("slot %q params: %s", sl.ID, msg)
		}
	}
	seen[sl.ID] = true
	return SmartSlotDoc{
		ID:       sl.ID,
		Offset:   [2]float64{normZero64(sl.Offset[0]), normZero64(sl.Offset[1])},
		OffsetZ:  normZero64(sl.OffsetZ),
		Facing:   normZero64(sl.Facing),
		Tags:     slices.Clone(sl.Tags),
		Behavior: sl.Behavior,
		Params:   cloneSmartParamMap(sl.Params),
	}, ""
}

func checkSmartParamMap(m map[string]any) string {
	for k, v := range m {
		if msg := checkSmartParamValue(v); msg != "" {
			return fmt.Sprintf("key %q: %s", k, msg)
		}
	}
	return ""
}

func checkSmartParamValue(v any) string {
	switch x := v.(type) {
	case nil, bool, string, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		return ""
	case float32:
		if !isFinite64(float64(x)) {
			return "float must be finite"
		}
		return ""
	case float64:
		if !isFinite64(x) {
			return "float must be finite"
		}
		return ""
	case []any:
		for i, elem := range x {
			if msg := checkSmartParamValue(elem); msg != "" {
				return fmt.Sprintf("[%d]: %s", i, msg)
			}
		}
		return ""
	case []string, []int:
		return ""
	case []float64:
		for i, f := range x {
			if !isFinite64(f) {
				return fmt.Sprintf("[%d]: float must be finite", i)
			}
		}
		return ""
	case map[string]any:
		return checkSmartParamMap(x)
	default:
		return "unsupported parameter value " + describeValue(v)
	}
}

func cloneSmartSlotDocs(xs []SmartSlotDoc) []SmartSlotDoc {
	if xs == nil {
		return nil
	}
	out := make([]SmartSlotDoc, len(xs))
	for i, sl := range xs {
		out[i] = SmartSlotDoc{
			ID:       sl.ID,
			Offset:   sl.Offset,
			OffsetZ:  sl.OffsetZ,
			Facing:   sl.Facing,
			Tags:     slices.Clone(sl.Tags),
			Behavior: sl.Behavior,
			Params:   cloneSmartParamMap(sl.Params),
		}
	}
	return out
}

func cloneSmartParamMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = cloneSmartParamValue(v)
	}
	return out
}

func cloneSmartParamValue(v any) any {
	switch x := v.(type) {
	case float64:
		return normZero64(x)
	case float32:
		return float32(normZero64(float64(x)))
	case map[string]any:
		return cloneSmartParamMap(x)
	case []any:
		out := make([]any, len(x))
		for i, elem := range x {
			out[i] = cloneSmartParamValue(elem)
		}
		return out
	case []string:
		return slices.Clone(x)
	case []int:
		return slices.Clone(x)
	case []float64:
		out := make([]float64, len(x))
		for i, f := range x {
			out[i] = normZero64(f)
		}
		return out
	default:
		return v
	}
}

// canonicalSmartSlotList marshals []SmartSlotDoc with deterministic key order, flow [x, y] offsets,
// and sorted parameter keys so load/save round-trips produce identical bytes.
type canonicalSmartSlotList []SmartSlotDoc

func (slots canonicalSmartSlotList) MarshalYAML() (any, error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	for _, sl := range slots {
		m := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		addKV := func(k string, v *yaml.Node) {
			m.Content = append(m.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
				v,
			)
		}
		addKV("id", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: sl.ID})
		if sl.Offset[0] != 0 || sl.Offset[1] != 0 {
			addKV("offset", &yaml.Node{
				Kind:  yaml.SequenceNode,
				Tag:   "!!seq",
				Style: yaml.FlowStyle,
				Content: []*yaml.Node{
					pointScalarNode(sl.Offset[0]),
					pointScalarNode(sl.Offset[1]),
				},
			})
		}
		if sl.OffsetZ != 0 {
			addKV("offsetZ", pointScalarNode(sl.OffsetZ))
		}
		if sl.Facing != 0 {
			addKV("facing", pointScalarNode(sl.Facing))
		}
		if len(sl.Tags) > 0 {
			tseq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			for _, t := range sl.Tags {
				tseq.Content = append(tseq.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: t})
			}
			addKV("tags", tseq)
		}
		if sl.Behavior != "" {
			addKV("behavior", &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: sl.Behavior})
		}
		if len(sl.Params) > 0 {
			pn, err := encodeSortedParamNode(sl.Params)
			if err != nil {
				return nil, err
			}
			addKV("params", pn)
		}
		seq.Content = append(seq.Content, m)
	}
	return seq, nil
}

func encodeSortedParamNode(m map[string]any) (*yaml.Node, error) {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	node := &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
	for _, k := range keys {
		var vn yaml.Node
		if sub, ok := m[k].(map[string]any); ok {
			sn, err := encodeSortedParamNode(sub)
			if err != nil {
				return nil, err
			}
			vn = *sn
		} else if err := vn.Encode(m[k]); err != nil {
			return nil, err
		}
		node.Content = append(node.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k},
			&vn,
		)
	}
	return node, nil
}
