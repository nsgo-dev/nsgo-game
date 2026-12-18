package sceneformat

import (
	"errors"
	"fmt"
	"strconv"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/jsonschema"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

// Path2DComponentVersion is the schema version of the built-in "path2d" and "path_follow2d" components.
const Path2DComponentVersion = 1

// Path2DComponentName is the built-in 2D cubic Bézier path component key in scene YAML files.
const Path2DComponentName = "path2d"

// PathFollow2DComponentName is the built-in 2D path follower component key in scene YAML files.
const PathFollow2DComponentName = "path_follow2d"

// MaxPath2DPoints caps the number of control points accepted in a single FieldBezierPoints field
// so untrusted scene files cannot force unbounded arc-length table allocations.
const MaxPath2DPoints = 4096

// PathPoint2D is one control point of a 2D cubic Bézier path in an object's local coordinate space,
// used by FieldBezierPoints component fields (such as the built-in "path2d" component).
// InX/InY and OutX/OutY are cubic handle offsets relative to (X, Y).
type PathPoint2D struct {
	// X is the anchor horizontal coordinate in object-local space.
	X float64 `yaml:"x" json:"x"`
	// Y is the anchor vertical coordinate in object-local space.
	Y float64 `yaml:"y" json:"y"`
	// InX is the incoming control handle horizontal offset relative to X.
	InX float64 `yaml:"inX" json:"inX"`
	// InY is the incoming control handle vertical offset relative to Y.
	InY float64 `yaml:"inY" json:"inY"`
	// OutX is the outgoing control handle horizontal offset relative to X.
	OutX float64 `yaml:"outX" json:"outX"`
	// OutY is the outgoing control handle vertical offset relative to Y.
	OutY float64 `yaml:"outY" json:"outY"`
}

// MarshalYAML encodes PathPoint2D as a compact deterministic flow mapping with fixed key order
// {x, y, inX, inY, outX, outY}.
func (p PathPoint2D) MarshalYAML() (any, error) {
	return pathPoint2DNode(p), nil
}

func pathPoint2DNode(p PathPoint2D) *yaml.Node {
	num := func(v float64) *yaml.Node {
		return &yaml.Node{
			Kind:  yaml.ScalarNode,
			Value: strconv.FormatFloat(normZero64(v), 'g', -1, 64),
		}
	}
	key := func(k string) *yaml.Node {
		return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: k}
	}
	return &yaml.Node{
		Kind:  yaml.MappingNode,
		Tag:   "!!map",
		Style: yaml.FlowStyle,
		Content: []*yaml.Node{
			key("x"), num(p.X),
			key("y"), num(p.Y),
			key("inX"), num(p.InX),
			key("inY"), num(p.InY),
			key("outX"), num(p.OutX),
			key("outY"), num(p.OutY),
		},
	}
}

// flowPathPoint2DList marshals a slice of PathPoint2D as a block sequence of compact flow mappings
// so YAML round-trips deterministically in fixed key order:
//
//   - {x: 0, y: 0, inX: 0, inY: 0, outX: 40, outY: -20}
type flowPathPoint2DList []PathPoint2D

func (pts flowPathPoint2DList) MarshalYAML() (any, error) {
	seq := &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
	if len(pts) == 0 {
		seq.Style = yaml.FlowStyle
		return seq, nil
	}
	seq.Content = make([]*yaml.Node, len(pts))
	for i, p := range pts {
		seq.Content[i] = pathPoint2DNode(p)
	}
	return seq, nil
}

func checkPathPoint2D(v any) (PathPoint2D, string) {
	switch x := v.(type) {
	case PathPoint2D:
		if !isFinite64(x.X) || !isFinite64(x.Y) || !isFinite64(x.InX) || !isFinite64(x.InY) || !isFinite64(x.OutX) || !isFinite64(x.OutY) {
			return PathPoint2D{}, "path point coordinates and handles must be finite"
		}
		return PathPoint2D{
			X:    normZero64(x.X),
			Y:    normZero64(x.Y),
			InX:  normZero64(x.InX),
			InY:  normZero64(x.InY),
			OutX: normZero64(x.OutX),
			OutY: normZero64(x.OutY),
		}, ""
	case map[string]any:
		var p PathPoint2D
		for _, k := range sortedKeys(x) {
			switch k {
			case "x":
				n, msg := checkFiniteFloat("x", x[k])
				if msg != "" {
					return PathPoint2D{}, msg
				}
				p.X = n
			case "y":
				n, msg := checkFiniteFloat("y", x[k])
				if msg != "" {
					return PathPoint2D{}, msg
				}
				p.Y = n
			case "inX":
				n, msg := checkFiniteFloat("inX", x[k])
				if msg != "" {
					return PathPoint2D{}, msg
				}
				p.InX = n
			case "inY":
				n, msg := checkFiniteFloat("inY", x[k])
				if msg != "" {
					return PathPoint2D{}, msg
				}
				p.InY = n
			case "outX":
				n, msg := checkFiniteFloat("outX", x[k])
				if msg != "" {
					return PathPoint2D{}, msg
				}
				p.OutX = n
			case "outY":
				n, msg := checkFiniteFloat("outY", x[k])
				if msg != "" {
					return PathPoint2D{}, msg
				}
				p.OutY = n
			default:
				return PathPoint2D{}, fmt.Sprintf("unknown key %q (expected x, y, inX, inY, outX, outY)", k)
			}
		}
		return p, ""
	default:
		return PathPoint2D{}, "want path point {x, y, inX, inY, outX, outY}, got " + describeValue(v)
	}
}

func checkPathPoint2DList(v any) ([]PathPoint2D, string) {
	if v == nil {
		return []PathPoint2D(nil), ""
	}
	switch xs := v.(type) {
	case []PathPoint2D:
		if xs == nil {
			return nil, ""
		}
		if len(xs) > MaxPath2DPoints {
			return nil, fmt.Sprintf("too many path points (%d > %d)", len(xs), MaxPath2DPoints)
		}
		out := make([]PathPoint2D, len(xs))
		for i, pt := range xs {
			p, msg := checkPathPoint2D(pt)
			if msg != "" {
				return nil, fmt.Sprintf("point %d: %s", i, msg)
			}
			out[i] = p
		}
		return out, ""
	case []any:
		if len(xs) > MaxPath2DPoints {
			return nil, fmt.Sprintf("too many path points (%d > %d)", len(xs), MaxPath2DPoints)
		}
		out := make([]PathPoint2D, len(xs))
		for i, elem := range xs {
			p, msg := checkPathPoint2D(elem)
			if msg != "" {
				return nil, fmt.Sprintf("point %d: %s", i, msg)
			}
			out[i] = p
		}
		return out, ""
	default:
		return nil, "want list of path points [{x, y, inX, inY, outX, outY}, ...], got " + describeValue(v)
	}
}

// ParseBezierPoints converts a component field value ([]PathPoint2D or decoded YAML sequence of maps)
// into a validated []PathPoint2D.
func ParseBezierPoints(v any) ([]PathPoint2D, error) {
	pts, msg := checkPathPoint2DList(v)
	if msg != "" {
		return nil, fmt.Errorf("sceneformat: %s", msg)
	}
	return pts, nil
}

func pathPoint2DProperties() []jsonschema.Property {
	return []jsonschema.Property{
		{Name: "x", Schema: &jsonschema.Schema{Description: "Anchor horizontal coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "y", Schema: &jsonschema.Schema{Description: "Anchor vertical coordinate in object-local space.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "inX", Schema: &jsonschema.Schema{Description: "Incoming control handle horizontal offset relative to x.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "inY", Schema: &jsonschema.Schema{Description: "Incoming control handle vertical offset relative to y.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "outX", Schema: &jsonschema.Schema{Description: "Outgoing control handle horizontal offset relative to x.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
		{Name: "outY", Schema: &jsonschema.Schema{Description: "Outgoing control handle vertical offset relative to y.", Types: []jsonschema.Type{jsonschema.TypeNumber}}},
	}
}

// IsPath2DComponent reports whether name is one of the built-in 2D path component types ("path2d" or "path_follow2d").
func IsPath2DComponent(name string) bool {
	return name == Path2DComponentName || name == PathFollow2DComponentName
}

// Path2DComponent returns the ComponentType schema for the built-in "path2d" component:
// a multi-segment cubic Bézier curve in the object's local space with per-point relative
// in/out control handles, optional closed loop, and arc-length bake interval.
func Path2DComponent() ComponentType {
	return ComponentType{
		Name: Path2DComponentName,
		Doc:  "2D multi-segment cubic Bézier path in object-local space with in/out control handles.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: Path2DComponentVersion, Min: Float64(Path2DComponentVersion), Max: Float64(Path2DComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "closed", Kind: FieldBool, Default: false, Doc: "When true, connects the last point back to the first point to form a closed loop."},
			{Name: "bakeInterval", Kind: FieldFloat, Default: float64(tween.DefaultBezierBakeInterval), Min: Float64(0.1), Step: 1, Doc: "Target arc-length spacing in points between lookup-table samples (> 0)."},
			{Name: "points", Kind: FieldBezierPoints, Doc: "Control points [{x, y, inX, inY, outX, outY}, ...] in object-local space (handles relative to x, y)."},
		},
	}
}

// PathFollow2DComponent returns the ComponentType schema for the built-in "path_follow2d" component:
// placed on a child of a "path2d" object, BuiltScene.Update advances the child along the parent path's
// arc length with configurable speed, looping, tangent rotation, and lateral/longitudinal offsets.
func PathFollow2DComponent() ComponentType {
	return ComponentType{
		Name: PathFollow2DComponentName,
		Doc:  "Moves a child object along its parent object's path2d curve during BuiltScene.Update.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: Path2DComponentVersion, Min: Float64(Path2DComponentVersion), Max: Float64(Path2DComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "speed", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Travel speed in points per second along the parent path's arc length (>= 0)."},
			{Name: "loop", Kind: FieldBool, Default: true, Doc: "When true, continues cycling after reaching the end of the path; when false, stops at the end and emits completed."},
			{Name: "pingPong", Kind: FieldBool, Default: false, Doc: "When true and loop is true, reverses direction at each end instead of wrapping back to the start."},
			{Name: "rotates", Kind: FieldBool, Default: true, Doc: "When true, updates the object's rotation to match the path tangent plus rotationOffset."},
			{Name: "hOffset", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Lateral offset across the path tangent (along its right-hand normal) in points."},
			{Name: "vOffset", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Longitudinal offset along the path tangent in points."},
			{Name: "startProgress", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "Initial normalized progress ratio along the path in [0, 1]."},
			{Name: "rotationOffset", Kind: FieldFloat, Default: 0.0, Step: 0.05, Doc: "Additional heading rotation offset in radians applied when rotates is true."},
		},
		Events: []Event{
			{Name: "completed", Doc: "Emitted once when a non-looping follower reaches the end of its parent path."},
		},
	}
}

// RegisterPath2DComponents registers both built-in 2D path component types ("path2d" and "path_follow2d") on reg.
func RegisterPath2DComponents(reg *ComponentRegistry) error {
	if err := reg.Register(Path2DComponent()); err != nil {
		return err
	}
	return reg.Register(PathFollow2DComponent())
}

// Path2DComponentRegistry returns a new ComponentRegistry pre-populated with "path2d" and "path_follow2d".
func Path2DComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterPath2DComponents(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinPath2DOnce sync.Once
	builtinPath2DReg  *ComponentRegistry
)

func getBuiltinPath2DReg() *ComponentRegistry {
	builtinPath2DOnce.Do(func() {
		builtinPath2DReg = Path2DComponentRegistry()
	})
	return builtinPath2DReg
}

type decodedPath2D struct {
	closed       bool
	bakeInterval float32
	points       []PathPoint2D
}

type decodedPathFollow2D struct {
	speed          float32
	loop           bool
	pingPong       bool
	rotates        bool
	hOffset        float32
	vOffset        float32
	startProgress  float32
	rotationOffset float32
}

func decodePath2D(objectID string, raw any) (decodedPath2D, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return decodedPath2D{}, &ComponentError{
			Object:    objectID,
			Component: Path2DComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinPath2DReg().Resolve(Path2DComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objectID
		}
		return decodedPath2D{}, err
	}
	return decodedPath2D{
		closed:       resolved["closed"].(bool),
		bakeInterval: float32(resolved["bakeInterval"].(float64)),
		points:       resolved["points"].([]PathPoint2D),
	}, nil
}

func decodePathFollow2D(objectID string, raw any) (decodedPathFollow2D, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return decodedPathFollow2D{}, &ComponentError{
			Object:    objectID,
			Component: PathFollow2DComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinPath2DReg().Resolve(PathFollow2DComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objectID
		}
		return decodedPathFollow2D{}, err
	}
	return decodedPathFollow2D{
		speed:          float32(resolved["speed"].(float64)),
		loop:           resolved["loop"].(bool),
		pingPong:       resolved["pingPong"].(bool),
		rotates:        resolved["rotates"].(bool),
		hOffset:        float32(resolved["hOffset"].(float64)),
		vOffset:        float32(resolved["vOffset"].(float64)),
		startProgress:  float32(resolved["startProgress"].(float64)),
		rotationOffset: float32(resolved["rotationOffset"].(float64)),
	}, nil
}

func buildBezierPathLocal(d decodedPath2D) *tween.BezierPath {
	pts := make([]tween.BezierPoint, len(d.points))
	for i, p := range d.points {
		pts[i] = tween.BezierPoint{
			Pos: core.Point{X: core.Points(p.X), Y: core.Points(p.Y)},
			In:  core.Point{X: core.Points(p.InX), Y: core.Points(p.InY)},
			Out: core.Point{X: core.Points(p.OutX), Y: core.Points(p.OutY)},
		}
	}
	return tween.NewBezierPathWithInterval(pts, d.closed, d.bakeInterval)
}

func buildBezierPathWorld(d decodedPath2D, world math2d.Affine) *tween.BezierPath {
	pts := make([]tween.BezierPoint, len(d.points))
	for i, p := range d.points {
		posLocal := math2d.V2(float32(p.X), float32(p.Y))
		posWorld := world.TransformPoint(posLocal)
		inWorld := world.TransformVector(math2d.V2(float32(p.InX), float32(p.InY)))
		outWorld := world.TransformVector(math2d.V2(float32(p.OutX), float32(p.OutY)))
		pts[i] = tween.BezierPoint{
			Pos: core.Point{X: core.Points(posWorld.X), Y: core.Points(posWorld.Y)},
			In:  core.Point{X: core.Points(inWorld.X), Y: core.Points(inWorld.Y)},
			Out: core.Point{X: core.Points(outWorld.X), Y: core.Points(outWorld.Y)},
		}
	}
	return tween.NewBezierPathWithInterval(pts, d.closed, d.bakeInterval)
}

// ExtractPath2D resolves an object's built-in "path2d" component into a local-space *tween.BezierPath.
// Reports ok == false when o has no "path2d" component.
func ExtractPath2D(o *ObjectDoc) (*tween.BezierPath, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, false, nil
	}
	raw, ok := o.Components[Path2DComponentName]
	if !ok {
		return nil, false, nil
	}
	d, err := decodePath2D(o.ID, raw)
	if err != nil {
		return nil, false, err
	}
	return buildBezierPathLocal(d), true, nil
}

// ExtractPath2DWorld resolves an object's built-in "path2d" component into a world-space *tween.BezierPath
// transformed by world (composing anchor positions and relative in/out handle vectors).
// Reports ok == false when o has no "path2d" component.
func ExtractPath2DWorld(o *ObjectDoc, world math2d.Affine) (*tween.BezierPath, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return nil, false, nil
	}
	raw, ok := o.Components[Path2DComponentName]
	if !ok {
		return nil, false, nil
	}
	d, err := decodePath2D(o.ID, raw)
	if err != nil {
		return nil, false, err
	}
	return buildBezierPathWorld(d, world), true, nil
}

// BuiltPathFollower is the runtime state of one built-in "path_follow2d" component attached to
// a child of a "path2d" object. BuiltScene.Update advances Follower and copies its local position
// (and heading angle when Rotates is true) onto Object before calling Object.Sync().
type BuiltPathFollower struct {
	// Object is the built child object moved along Path.
	Object *BuiltObject
	// PathObject is the parent built object carrying the "path2d" component.
	PathObject *BuiltObject
	// Path is the parent object's local-space BezierPath.
	Path *tween.BezierPath
	// Follower is the underlying tween.PathFollower advancing along Path.
	Follower *tween.PathFollower
	// Rotates reports whether Sync writes Follower.Angle() onto Object.Doc.Rotation.
	Rotates bool

	scene            *BuiltScene
	syncedInComplete bool
}

// Sync applies Follower's current Position (and Angle when Rotates is true) onto Object.Doc,
// updates Object's composed world transform and children via Object.Sync(), and updates any
// attached 2D physics body on BuiltScene.Physics.
func (pf *BuiltPathFollower) Sync() {
	if pf == nil || pf.Object == nil || pf.Object.Doc == nil || pf.Object.freed || pf.Follower == nil {
		return
	}
	if pf.Path != nil && pf.Path.PointCount() == 0 {
		return
	}
	pos := pf.Follower.Position()
	pf.Object.Doc.X = float32(pos.X)
	pf.Object.Doc.Y = float32(pos.Y)
	if pf.Rotates {
		pf.Object.Doc.Rotation = pf.Follower.Angle()
	}
	pf.Object.Sync()
	if pf.scene != nil && pf.scene.Physics != nil {
		pf.scene.Physics.syncMovedObject2D(pf.Object)
	}
}

// PathFollower returns the runtime BuiltPathFollower attached to objectID, or nil when none exists.
func (s *BuiltScene) PathFollower(objectID string) *BuiltPathFollower {
	if s == nil || s.pathFollowerByID == nil {
		return nil
	}
	return s.pathFollowerByID[objectID]
}

// extractPaths2D decodes every built-in "path2d" and "path_follow2d" component in document order,
// builds each local-space *tween.BezierPath, and attaches followers for children of path2d objects.
func extractPaths2D(built *BuiltScene) (map[string]*tween.BezierPath, []*BuiltPathFollower, map[string]*BuiltPathFollower, error) {
	if built == nil || built.Doc == nil {
		return nil, nil, nil, nil
	}

	var paths map[string]*tween.BezierPath
	for li := range built.Doc.Layers {
		var err error
		WalkObjects(built.Doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			raw, has := o.Components[Path2DComponentName]
			if !has {
				return true
			}
			d, e := decodePath2D(o.ID, raw)
			if e != nil {
				err = e
				return false
			}
			if paths == nil {
				paths = make(map[string]*tween.BezierPath)
			}
			paths[o.ID] = buildBezierPathLocal(d)
			return true
		})
		if err != nil {
			return nil, nil, nil, err
		}
	}

	var followers []*BuiltPathFollower
	var byID map[string]*BuiltPathFollower
	for li := range built.Doc.Layers {
		var err error
		WalkObjects(built.Doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			raw, has := o.Components[PathFollow2DComponentName]
			if !has {
				return true
			}
			d, e := decodePathFollow2D(o.ID, raw)
			if e != nil {
				err = e
				return false
			}
			bo := built.Objects[o.ID]
			if bo == nil || bo.Parent == nil {
				return true
			}
			path := paths[bo.Parent.ID]
			if path == nil {
				return true
			}
			loopMode := tween.LoopNone
			if d.loop {
				if d.pingPong {
					loopMode = tween.LoopPingPong
				} else {
					loopMode = tween.LoopRepeat
				}
			}
			id := o.ID
			pf := &BuiltPathFollower{
				Object:     bo,
				PathObject: bo.Parent,
				Path:       path,
				Rotates:    d.rotates,
				scene:      built,
			}
			opts := tween.FollowerOptions{
				Speed:           d.speed,
				Loop:            loopMode,
				OrientToTangent: d.rotates,
				RotationOffset:  d.rotationOffset,
				HOffset:         d.hOffset,
				VOffset:         d.vOffset,
				OnComplete: func() {
					// Sync the arrival pose before emitting completed so signal handlers
					// observe the final transform and physics body position.
					pf.Sync()
					pf.syncedInComplete = true
					sig := built.Signals
					if sig == nil {
						sig = built.ScreenSignals
					}
					if sig != nil {
						_ = sig.Emit(id, PathFollow2DComponentName+".completed", nil)
					}
				},
			}
			f := tween.NewPathFollower(path, opts)
			pf.Follower = f
			if d.startProgress > 0 {
				f.Seek(d.startProgress)
			}
			pf.Sync()
			followers = append(followers, pf)
			if byID == nil {
				byID = make(map[string]*BuiltPathFollower)
			}
			byID[o.ID] = pf
			return true
		})
		if err != nil {
			return nil, nil, nil, err
		}
	}

	return paths, followers, byID, nil
}
