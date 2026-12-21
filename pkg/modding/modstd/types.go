package modstd

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	maxValueDepth  = 16
	maxValueNodes  = 1024
	maxStringBytes = 64 * 1024
	maxJSONBytes   = 256 * 1024
	maxQueryCodecs = 64

	entityRefPrefix = "entity:"
	nodeRefPrefix   = "node:"

	// maxSafeJSInt is 2^53 - 1, the largest exact integer representable in IEEE-754 float64.
	maxSafeJSInt = 9007199254740991
)

// Vec2 is a 2D vector exchanged across JS and Go.
type Vec2 struct {
	X float64
	Y float64
}

// Vec3 is a 3D vector exchanged across JS and Go.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Vec4 is a 4D vector exchanged across JS and Go.
type Vec4 struct {
	X float64
	Y float64
	Z float64
	W float64
}

// ColorRGBA is a normalized [0, 1] RGBA color exchanged across JS and Go.
type ColorRGBA struct {
	R float64
	G float64
	B float64
	A float64
}

// Quat is a 3D rotation quaternion exchanged across JS and Go.
type Quat struct {
	X float64
	Y float64
	Z float64
	W float64
}

// EulerAngles holds intrinsic Euler rotation angles in radians and an optional
// rotation order ("XYZ", "YXZ", "ZXY", "ZYX", "YZX", or "XZY"; defaults to "XYZ").
type EulerAngles struct {
	X     float64
	Y     float64
	Z     float64
	Order string
}

// Transform3D is a composed 3D TRS transform exchanged across JS and Go.
type Transform3D struct {
	Position Vec3
	Rotation Quat
	Scale    Vec3
}

// Transform3DUpdate specifies a partial or full 3D TRS update from JS.
// At most one of Rotation or Euler may be set in a single call.
type Transform3DUpdate struct {
	Position *Vec3
	Rotation *Quat
	Euler    *EulerAngles
	Scale    *Vec3
}

// Ray3D is a directed 3D ray with origin and unit direction.
type Ray3D struct {
	Origin    Vec3
	Direction Vec3
}

// ScreenPoint is a projected 2D viewport pixel coordinate with NDC depth and frustum visibility.
type ScreenPoint struct {
	X       float64
	Y       float64
	Depth   float64
	Visible bool
}

// Bindings selects which optional standard mod modules to attach to a
// [modding.ManagerOptions] or [modding.Surface]. Any nil field is omitted.
type Bindings struct {
	ECS       *ECSBindings
	Scene3D   *Scene3DBindings
	Physics3D *Physics3DBindings
	Anim3D    *Anim3DBindings
	Material  *MaterialBindings
	AI        *AIBindings
}

// Capabilities returns the [modding.HostCapability] declarations for all non-nil
// bindings in b in deterministic module order.
func (b Bindings) Capabilities() []modding.HostCapability {
	var out []modding.HostCapability
	if b.ECS != nil {
		out = append(out, ECSCapabilities()...)
	}
	if b.Scene3D != nil {
		out = append(out, Scene3DCapabilities()...)
	}
	if b.Physics3D != nil {
		out = append(out, Physics3DCapabilities()...)
	}
	if b.Anim3D != nil {
		out = append(out, Anim3DCapabilities()...)
	}
	if b.Material != nil {
		out = append(out, MaterialCapabilities()...)
	}
	if b.AI != nil {
		out = append(out, AICapabilities()...)
	}
	return out
}

// Modules returns the bound [modding.ModModule] instances for all non-nil
// bindings in b in deterministic module order.
func (b Bindings) Modules() []modding.ModModule {
	var out []modding.ModModule
	if b.ECS != nil {
		out = append(out, ECS(*b.ECS))
	}
	if b.Scene3D != nil {
		out = append(out, Scene3D(*b.Scene3D))
	}
	if b.Physics3D != nil {
		out = append(out, Physics3D(*b.Physics3D))
	}
	if b.Anim3D != nil {
		out = append(out, Anim3D(*b.Anim3D))
	}
	if b.Material != nil {
		out = append(out, Material(*b.Material))
	}
	if b.AI != nil {
		out = append(out, AI(*b.AI))
	}
	return out
}

// AttachOptions appends the capabilities (skipping duplicates already present)
// and modules enabled by b onto opts.
func AttachOptions(opts *modding.ManagerOptions, b Bindings) {
	if opts == nil {
		return
	}
	opts.Capabilities = mergeCapabilities(opts.Capabilities, b.Capabilities())
	opts.Modules = append(opts.Modules, b.Modules()...)
}

// AttachSurface appends the host capabilities (skipping duplicates already present)
// and host modules enabled by b onto s.
func AttachSurface(s *modding.Surface, b Bindings) {
	if s == nil {
		return
	}
	s.HostCapabilities = mergeCapabilities(s.HostCapabilities, b.Capabilities())
	s.HostModules = append(s.HostModules, b.Modules()...)
}

func mergeCapabilities(existing, added []modding.HostCapability) []modding.HostCapability {
	if len(added) == 0 {
		return existing
	}
	seen := make(map[string]struct{}, len(existing)+len(added))
	out := slices.Clone(existing)
	for _, c := range existing {
		seen[c.Name] = struct{}{}
	}
	for _, c := range added {
		if _, dup := seen[c.Name]; dup {
			continue
		}
		seen[c.Name] = struct{}{}
		out = append(out, c)
	}
	return out
}

func init() {
	tsx.Required[ScreenPoint]("Visible")
	tsx.Required[SceneNodeInfo]("ID", "Name", "ParentID", "Visible", "Enabled", "Tags")
	tsx.Required[SceneRayHit]("NodeID", "NodeName")
	tsx.Required[PhysicsRayHit]("BodyTag")
	tsx.Required[PhysicsBodyInfo]("Tag", "Static", "Kinematic", "Sleeping", "IsTrigger")

	modding.RegisterModule(ECS(ECSBindings{}))
	modding.RegisterModule(Scene3D(Scene3DBindings{}))
	modding.RegisterModule(Physics3D(Physics3DBindings{}))
	modding.RegisterModule(Anim3D(Anim3DBindings{}))
	modding.RegisterModule(Material(MaterialBindings{}))
	modding.RegisterModule(AI(AIBindings{}))
}

// FormatEntity formats e as a lossless generational entity handle string
// ("entity:<index>:<generation>") safe across JS float64 boundaries.
// Returns "" for [entities.Zero].
func FormatEntity(e entities.Entity) string {
	if e == entities.Zero {
		return ""
	}
	return fmt.Sprintf("%s%d:%d", entityRefPrefix, e.Index(), e.Generation())
}

// ParseEntity parses a handle produced by [FormatEntity] back into an [entities.Entity].
// Refuses malformed strings, out-of-range fields, and zero generations.
func ParseEntity(ref string) (entities.Entity, error) {
	rest, ok := strings.CutPrefix(ref, entityRefPrefix)
	if !ok {
		return entities.Zero, fmt.Errorf("modstd: invalid entity handle %q (want %q)", ref, "entity:<index>:<generation>")
	}
	idxStr, genStr, ok := strings.Cut(rest, ":")
	if !ok || idxStr == "" || genStr == "" || strings.Contains(genStr, ":") {
		return entities.Zero, fmt.Errorf("modstd: invalid entity handle %q (want %q)", ref, "entity:<index>:<generation>")
	}
	idx, err := strconv.ParseUint(idxStr, 10, 32)
	if err != nil {
		return entities.Zero, fmt.Errorf("modstd: invalid entity index in %q: %w", ref, err)
	}
	gen, err := strconv.ParseUint(genStr, 10, 32)
	if err != nil {
		return entities.Zero, fmt.Errorf("modstd: invalid entity generation in %q: %w", ref, err)
	}
	if gen == 0 {
		return entities.Zero, fmt.Errorf("modstd: invalid entity handle %q: generation must be non-zero", ref)
	}
	return entities.MakeEntity(uint32(idx), uint32(gen)), nil
}

// FormatNodeID formats a scene-attached node's ID as "node:<id>", or "" if n is nil or detached.
func FormatNodeID(n *scene3d.Node) string {
	if n == nil || n.ID() == 0 {
		return ""
	}
	return fmt.Sprintf("%s%d", nodeRefPrefix, n.ID())
}

// ParseNodeID parses a node ID string produced by [FormatNodeID].
func ParseNodeID(ref string) (uint64, error) {
	rest, ok := strings.CutPrefix(ref, nodeRefPrefix)
	if !ok || rest == "" {
		return 0, fmt.Errorf("modstd: invalid node id %q", ref)
	}
	id, err := strconv.ParseUint(rest, 10, 64)
	if err != nil || id == 0 {
		return 0, fmt.Errorf("modstd: invalid node id %q", ref)
	}
	return id, nil
}

func requireCap(cx *core.Scope, capName, modName, fnName string) (*modding.ModAPI, error) {
	api, err := modding.Caller(cx)
	if err != nil {
		return nil, err
	}
	if err := api.RequireHost(capName, modName+"."+fnName); err != nil {
		return nil, err
	}
	return api, nil
}

func checkFinite64(label string, v float64) error {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return fmt.Errorf("modstd: %s must be finite", label)
	}
	return nil
}

func checkFinite32(label string, v float64) (float32, error) {
	if err := checkFinite64(label, v); err != nil {
		return 0, err
	}
	f := float32(v)
	if math.IsNaN(float64(f)) || math.IsInf(float64(f), 0) {
		return 0, fmt.Errorf("modstd: %s overflows float32", label)
	}
	return f, nil
}

func toMathVec2(label string, v Vec2) (math3d.Vec2, error) {
	x, err := checkFinite32(label+".x", v.X)
	if err != nil {
		return math3d.Vec2{}, err
	}
	y, err := checkFinite32(label+".y", v.Y)
	if err != nil {
		return math3d.Vec2{}, err
	}
	return math3d.Vec2{X: x, Y: y}, nil
}

func toMathVec3(label string, v Vec3) (math3d.Vec3, error) {
	x, err := checkFinite32(label+".x", v.X)
	if err != nil {
		return math3d.Vec3{}, err
	}
	y, err := checkFinite32(label+".y", v.Y)
	if err != nil {
		return math3d.Vec3{}, err
	}
	z, err := checkFinite32(label+".z", v.Z)
	if err != nil {
		return math3d.Vec3{}, err
	}
	return math3d.Vec3{X: x, Y: y, Z: z}, nil
}

func toMathVec4(label string, v Vec4) (math3d.Vec4, error) {
	x, err := checkFinite32(label+".x", v.X)
	if err != nil {
		return math3d.Vec4{}, err
	}
	y, err := checkFinite32(label+".y", v.Y)
	if err != nil {
		return math3d.Vec4{}, err
	}
	z, err := checkFinite32(label+".z", v.Z)
	if err != nil {
		return math3d.Vec4{}, err
	}
	w, err := checkFinite32(label+".w", v.W)
	if err != nil {
		return math3d.Vec4{}, err
	}
	return math3d.Vec4{X: x, Y: y, Z: z, W: w}, nil
}

func isFinite32(v float32) bool {
	return !math.IsNaN(float64(v)) && !math.IsInf(float64(v), 0)
}

func isFiniteVec3_32(v math3d.Vec3) bool {
	return isFinite32(v.X) && isFinite32(v.Y) && isFinite32(v.Z)
}

func isFiniteQuat32(q math3d.Quat) bool {
	return isFinite32(q.X) && isFinite32(q.Y) && isFinite32(q.Z) && isFinite32(q.W)
}

func isFiniteMat4_32(m math3d.Mat4) bool {
	for _, v := range m {
		if !isFinite32(v) {
			return false
		}
	}
	return true
}

func normalizeVec3Float64(label string, v Vec3) (math3d.Vec3, error) {
	if _, err := toMathVec3(label, v); err != nil {
		return math3d.Vec3{}, err
	}
	return normalizeFloat64XYZ(label, v.X, v.Y, v.Z)
}

func normalizeFloat64XYZ(label string, x, y, z float64) (math3d.Vec3, error) {
	if err := checkFinite64(label+".x", x); err != nil {
		return math3d.Vec3{}, err
	}
	if err := checkFinite64(label+".y", y); err != nil {
		return math3d.Vec3{}, err
	}
	if err := checkFinite64(label+".z", z); err != nil {
		return math3d.Vec3{}, err
	}
	maxAbs := max(math.Abs(x), math.Abs(y), math.Abs(z))
	if maxAbs == 0 {
		return math3d.Vec3{}, fmt.Errorf("modstd: %s must be non-zero", label)
	}
	sx, sy, sz := x/maxAbs, y/maxAbs, z/maxAbs
	scaledNorm := math.Sqrt(sx*sx + sy*sy + sz*sz)
	mag := maxAbs * scaledNorm
	if math.IsNaN(mag) || math.IsInf(mag, 0) || mag < 1e-6 {
		return math3d.Vec3{}, fmt.Errorf("modstd: %s must be non-zero", label)
	}
	inv := 1.0 / scaledNorm
	out := math3d.Vec3{
		X: float32(sx * inv),
		Y: float32(sy * inv),
		Z: float32(sz * inv),
	}
	if !isFiniteVec3_32(out) {
		return math3d.Vec3{}, fmt.Errorf("modstd: %s produced non-finite vector", label)
	}
	return out, nil
}

func toMathQuat(label string, q Quat) (math3d.Quat, error) {
	if _, err := checkFinite32(label+".x", q.X); err != nil {
		return math3d.Quat{}, err
	}
	if _, err := checkFinite32(label+".y", q.Y); err != nil {
		return math3d.Quat{}, err
	}
	if _, err := checkFinite32(label+".z", q.Z); err != nil {
		return math3d.Quat{}, err
	}
	if _, err := checkFinite32(label+".w", q.W); err != nil {
		return math3d.Quat{}, err
	}
	maxAbs := max(math.Abs(q.X), math.Abs(q.Y), math.Abs(q.Z), math.Abs(q.W))
	if maxAbs == 0 {
		return math3d.Quat{}, fmt.Errorf("modstd: %s must have non-zero length", label)
	}
	sx, sy, sz, sw := q.X/maxAbs, q.Y/maxAbs, q.Z/maxAbs, q.W/maxAbs
	scaledNorm := math.Sqrt(sx*sx + sy*sy + sz*sz + sw*sw)
	mag := maxAbs * scaledNorm
	if math.IsNaN(mag) || math.IsInf(mag, 0) || mag < 1e-6 {
		return math3d.Quat{}, fmt.Errorf("modstd: %s must have non-zero length", label)
	}
	inv := 1.0 / scaledNorm
	out := math3d.Quat{
		X: float32(sx * inv),
		Y: float32(sy * inv),
		Z: float32(sz * inv),
		W: float32(sw * inv),
	}
	if !isFiniteQuat32(out) {
		return math3d.Quat{}, fmt.Errorf("modstd: %s produced non-finite quaternion", label)
	}
	return out, nil
}

func toMathEuler(label string, e EulerAngles) (math3d.Quat, error) {
	x, err := checkFinite32(label+".x", e.X)
	if err != nil {
		return math3d.Quat{}, err
	}
	y, err := checkFinite32(label+".y", e.Y)
	if err != nil {
		return math3d.Quat{}, err
	}
	z, err := checkFinite32(label+".z", e.Z)
	if err != nil {
		return math3d.Quat{}, err
	}
	var order math3d.EulerOrder
	switch strings.ToUpper(strings.TrimSpace(e.Order)) {
	case "", "XYZ":
		order = math3d.EulerXYZ
	case "YXZ":
		order = math3d.EulerYXZ
	case "ZXY":
		order = math3d.EulerZXY
	case "ZYX":
		order = math3d.EulerZYX
	case "YZX":
		order = math3d.EulerYZX
	case "XZY":
		order = math3d.EulerXZY
	default:
		return math3d.Quat{}, fmt.Errorf("modstd: %s has unknown euler order %q", label, e.Order)
	}
	return math3d.QuatFromEulerOrder(math3d.Euler{X: x, Y: y, Z: z, Order: order}).Norm(), nil
}

func fromMathVec3(v math3d.Vec3) Vec3 {
	return Vec3{X: float64(v.X), Y: float64(v.Y), Z: float64(v.Z)}
}

func fromMathQuat(q math3d.Quat) Quat {
	return Quat{X: float64(q.X), Y: float64(q.Y), Z: float64(q.Z), W: float64(q.W)}
}

func fromMathTransform(t math3d.Transform) Transform3D {
	return Transform3D{
		Position: fromMathVec3(t.Pos),
		Rotation: fromMathQuat(t.Rot),
		Scale:    fromMathVec3(t.Scale),
	}
}

func parseUint32Value(label string, v float64) (uint32, error) {
	if err := checkFinite64(label, v); err != nil {
		return 0, err
	}
	if math.Trunc(v) != v || v < 0 || v > math.MaxUint32 {
		return 0, fmt.Errorf("modstd: %s must be an integer in [0, %d]", label, uint64(math.MaxUint32))
	}
	return uint32(v), nil
}

func parseInt32Value(label string, v float64) (int32, error) {
	if err := checkFinite64(label, v); err != nil {
		return 0, err
	}
	if math.Trunc(v) != v || v < math.MinInt32 || v > math.MaxInt32 {
		return 0, fmt.Errorf("modstd: %s must be a 32-bit integer", label)
	}
	return int32(v), nil
}

func parseSafeIntValue(label string, v float64) (int, error) {
	if err := checkFinite64(label, v); err != nil {
		return 0, err
	}
	if math.Trunc(v) != v || v < -maxSafeJSInt || v > maxSafeJSInt {
		return 0, fmt.Errorf("modstd: %s must be a finite integer", label)
	}
	if v < float64(math.MinInt) || v > float64(math.MaxInt) {
		return 0, fmt.Errorf("modstd: %s out of int range", label)
	}
	return int(v), nil
}

func parsePositiveBodyID(v float64) (int, error) {
	id, err := parseSafeIntValue("bodyID", v)
	if err != nil {
		return 0, err
	}
	if id <= 0 {
		return 0, fmt.Errorf("modstd: bodyID must be a positive integer, got %d", id)
	}
	return id, nil
}

// sanitizeJSValue deep-copies an arbitrary JS-supplied JSON-like value while enforcing
// depth, node count, string byte limits, and rejecting non-finite numbers and unsupported types.
func sanitizeJSValue(v any, depth int, nodes *int) (any, error) {
	if depth > maxValueDepth {
		return nil, fmt.Errorf("modstd: value exceeds maximum nesting depth (%d)", maxValueDepth)
	}
	*nodes++
	if *nodes > maxValueNodes {
		return nil, fmt.Errorf("modstd: value exceeds maximum size (%d nodes)", maxValueNodes)
	}
	switch x := v.(type) {
	case nil, bool:
		return x, nil
	case string:
		if len(x) > maxStringBytes {
			return nil, fmt.Errorf("modstd: string exceeds maximum length (%d bytes)", maxStringBytes)
		}
		return x, nil
	case float64:
		if err := checkFinite64("number", x); err != nil {
			return nil, err
		}
		return x, nil
	case float32:
		if err := checkFinite64("number", float64(x)); err != nil {
			return nil, err
		}
		return float64(x), nil
	case int:
		return x, nil
	case int64:
		return x, nil
	case int32:
		return x, nil
	case uint:
		return x, nil
	case uint64:
		return x, nil
	case uint32:
		return x, nil
	case map[string]any:
		if len(x) > maxValueNodes-*nodes {
			return nil, fmt.Errorf("modstd: value exceeds maximum size (%d nodes)", maxValueNodes)
		}
		out := make(map[string]any, len(x))
		for k, val := range x {
			if len(k) > maxStringBytes {
				return nil, fmt.Errorf("modstd: object key exceeds maximum length (%d bytes)", maxStringBytes)
			}
			clean, err := sanitizeJSValue(val, depth+1, nodes)
			if err != nil {
				return nil, err
			}
			out[k] = clean
		}
		return out, nil
	case []any:
		if len(x) > maxValueNodes-*nodes {
			return nil, fmt.Errorf("modstd: value exceeds maximum size (%d nodes)", maxValueNodes)
		}
		out := make([]any, len(x))
		for i, item := range x {
			clean, err := sanitizeJSValue(item, depth+1, nodes)
			if err != nil {
				return nil, err
			}
			out[i] = clean
		}
		return out, nil
	case []string:
		if len(x) > maxValueNodes-*nodes {
			return nil, fmt.Errorf("modstd: value exceeds maximum size (%d nodes)", maxValueNodes)
		}
		out := make([]any, len(x))
		for i, item := range x {
			if len(item) > maxStringBytes {
				return nil, fmt.Errorf("modstd: string exceeds maximum length (%d bytes)", maxStringBytes)
			}
			*nodes++
			out[i] = item
		}
		return out, nil
	case []float64:
		if len(x) > maxValueNodes-*nodes {
			return nil, fmt.Errorf("modstd: value exceeds maximum size (%d nodes)", maxValueNodes)
		}
		out := make([]any, len(x))
		for i, item := range x {
			if err := checkFinite64("number", item); err != nil {
				return nil, err
			}
			*nodes++
			out[i] = item
		}
		return out, nil
	default:
		return nil, fmt.Errorf("modstd: unsupported value type %T", v)
	}
}

func sanitizeJSMap(m map[string]any) (map[string]any, error) {
	if m == nil {
		return nil, nil
	}
	nodes := 0
	clean, err := sanitizeJSValue(m, 0, &nodes)
	if err != nil {
		return nil, err
	}
	res, ok := clean.(map[string]any)
	if !ok {
		return nil, errors.New("modstd: expected object map")
	}
	return res, nil
}
