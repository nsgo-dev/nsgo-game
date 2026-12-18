package sceneformat

import (
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/a11y"
	"github.com/nsgo-dev/nsgo-game/pkg/camera"
	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/math3d"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/scene3d"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
	"github.com/nsgo-dev/nsgo-game/pkg/tween"
	"github.com/nsgo-dev/nsgo/core"
)

// VCamComponentVersion is the schema version of the built-in "vcam" and "vcam_trigger" components.
const VCamComponentVersion = 1

// Built-in virtual camera component keys in scene YAML files.
const (
	// VCamComponentName is the built-in virtual camera component key in scene YAML files.
	VCamComponentName = "vcam"
	// VCamTriggerComponentName is the built-in camera trigger-zone component key in scene YAML files.
	VCamTriggerComponentName = "vcam_trigger"
)

var (
	vcamDimensions    = []string{"", "2d", "3d"}
	vcamKinds         = []string{"fixed", "orbit", "fps", "third_person", "follow2d", "look_at", "dolly", "group"}
	vcamGroupModes    = []string{"distance", "fov", "both"}
	vcamDollyOrients  = []string{"tangent", "look_at", "fixed"}
	vcamBlendCurveSet = map[string]camera.BlendStyle{
		"cut":         camera.BlendCut,
		"linear":      camera.BlendLinear,
		"smooth":      camera.BlendSmooth,
		"ease_in":     camera.BlendEaseIn,
		"ease_out":    camera.BlendEaseOut,
		"ease_in_out": camera.BlendEaseInOut,
	}
)

// IsVCamComponent reports whether name is one of the built-in virtual camera component types ("vcam" or "vcam_trigger").
func IsVCamComponent(name string) bool {
	return name == VCamComponentName || name == VCamTriggerComponentName
}

// VCamComponent returns the ComponentType schema for the built-in "vcam" component.
func VCamComponent() ComponentType {
	return ComponentType{
		Name: VCamComponentName,
		Doc:  "Virtual camera with priority, controller/rig settings, group framing, confiner, and blend override.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: VCamComponentVersion, Min: Float64(VCamComponentVersion), Max: Float64(VCamComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "dimension", Kind: FieldString, Default: "", Enum: vcamDimensions, Doc: `Optional explicit camera dimension: "2d", "3d", or "" (auto-detect from scene/kind).`},
			{Name: "kind", Kind: FieldString, Default: "fixed", Enum: vcamKinds, Doc: `Virtual camera mode: "fixed", "orbit", "fps", "third_person", "follow2d", "look_at", "dolly", or "group".`},
			{Name: "priority", Kind: FieldInt, Default: 0, Step: 1, Doc: "Base camera priority; highest-priority enabled vcam drives the Director."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Whether this virtual camera participates in priority arbitration."},
			{Name: "target", Kind: FieldString, Default: "", Editor: "object", Doc: "Primary target object ID (for orbit, third_person, follow2d, look_at, or target-tracked dolly)."},
			{Name: "targets", Kind: FieldStringList, Doc: `Target object IDs for group framing (each entry is "id" or "id:weight").`},
			{Name: "path", Kind: FieldString, Default: "", Editor: "object", Doc: "Path object ID (Path3D or path2d) for dolly cameras."},
			{Name: "fov", Kind: FieldFloat, Default: 60.0, Min: Float64(1), Max: Float64(179), Step: 1, Doc: "Vertical field of view in degrees for 3D perspective cameras."},
			{Name: "orthoHeight", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Orthographic vertical height in world units (when > 0, selects 3D orthographic projection)."},
			{Name: "zoom", Kind: FieldFloat, Default: 1.0, Min: Float64(0.01), Step: 0.1, Doc: "2D camera zoom factor."},
			{Name: "distance", Kind: FieldFloat, Default: 5.0, Min: Float64(0), Step: 0.5, Doc: "Trailing or orbit distance in world units (orbit, third_person, 3D group)."},
			{Name: "height", Kind: FieldFloat, Default: 2.0, Step: 0.25, Doc: "Elevation above target in world units (third_person)."},
			{Name: "yaw", Kind: FieldFloat, Default: 0.0, Step: 5, Editor: "angle", Doc: "Initial yaw in degrees (orbit, fps, 3D group)."},
			{Name: "pitch", Kind: FieldFloat, Default: 0.0, Min: Float64(-89), Max: Float64(89), Step: 5, Editor: "angle", Doc: "Initial pitch in degrees (orbit, fps, 3D group)."},
			{Name: "offsetX", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Local target X offset."},
			{Name: "offsetY", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Local target Y offset."},
			{Name: "offsetZ", Kind: FieldFloat, Default: 0.0, Step: 0.5, Doc: "Local target Z offset (3D)."},
			{Name: "lookAhead", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Forward look-ahead distance (third_person) or velocity lead multiplier (follow2d)."},
			{Name: "damping", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Exponential smoothing rate per second (0 snaps immediately)."},
			{Name: "deadZoneLeft", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "2D follow2d left drag margin fraction in [0, 1]."},
			{Name: "deadZoneRight", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "2D follow2d right drag margin fraction in [0, 1]."},
			{Name: "deadZoneTop", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "2D follow2d top drag margin fraction in [0, 1]."},
			{Name: "deadZoneBottom", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Max: Float64(1), Step: 0.05, Doc: "2D follow2d bottom drag margin fraction in [0, 1]."},
			{Name: "padding", Kind: FieldFloat, Default: 1.0, Min: Float64(0), Step: 0.5, Doc: "Framing padding around group targets."},
			{Name: "minDistance", Kind: FieldFloat, Default: 2.0, Min: Float64(0.001), Step: 0.5, Doc: "Minimum orbit or 3D group framing distance."},
			{Name: "maxDistance", Kind: FieldFloat, Default: 40.0, Min: Float64(0), Step: 1, Doc: "Maximum orbit or 3D group framing distance (0 = unbounded)."},
			{Name: "minZoom", Kind: FieldFloat, Default: 0.25, Min: Float64(0.01), Step: 0.1, Doc: "Minimum 2D group framing zoom."},
			{Name: "maxZoom", Kind: FieldFloat, Default: 2.0, Min: Float64(0.01), Step: 0.1, Doc: "Maximum 2D group framing zoom."},
			{Name: "groupMode", Kind: FieldString, Default: "distance", Enum: vcamGroupModes, Doc: `3D group framing mode: "distance", "fov", or "both".`},
			{Name: "minFov", Kind: FieldFloat, Default: 25.0, Min: Float64(1), Max: Float64(179), Step: 1, Doc: "Minimum 3D group framing vertical FOV in degrees."},
			{Name: "maxFov", Kind: FieldFloat, Default: 100.0, Min: Float64(1), Max: Float64(179), Step: 1, Doc: "Maximum 3D group framing vertical FOV in degrees."},
			{Name: "dollySpeed", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Auto-travel speed along dolly path in world units/s (0 when target-tracked or manual)."},
			{Name: "dollyLoop", Kind: FieldBool, Default: false, Doc: "Loops auto-travel dolly cameras."},
			{Name: "dollyOrient", Kind: FieldString, Default: "tangent", Enum: vcamDollyOrients, Doc: `3D dolly orientation mode: "tangent", "look_at", or "fixed".`},
			{Name: "confiner", Kind: FieldString, Default: "", Editor: "object", Doc: "Optional 3D box volume object ID confining this virtual camera's pose."},
			{Name: "confinerSmoothing", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 0.5, Doc: "Exponential smoothing rate (1/s) applied by confiner (0 clamps immediately)."},
			{Name: "blendDuration", Kind: FieldFloat, Default: -1.0, Min: Float64(-1), Step: 0.1, Doc: "Incoming blend duration override in seconds (< 0 uses Director default, 0 cuts)."},
			{Name: "blendCurve", Kind: FieldString, Default: "", Doc: `Incoming blend curve name ("cut", "linear", "smooth", "ease_in", "ease_out", "ease_in_out", any resource.Interp, or a .curve.yaml path).`},
		},
		Events: []Event{
			{Name: "activated", Doc: "Emitted when this virtual camera becomes the Director's active camera."},
			{Name: "deactivated", Doc: "Emitted when this virtual camera stops being the Director's active camera."},
		},
		Handlers: []Handler{
			{Name: "enable", Doc: "Enables this virtual camera.", Func: handleVCamEnable(true)},
			{Name: "disable", Doc: "Disables this virtual camera.", Func: handleVCamEnable(false)},
			{Name: "solo", Doc: "Solos this virtual camera on the Director.", Func: handleVCamSolo},
		},
	}
}

// VCamTriggerComponent returns the ComponentType schema for the built-in "vcam_trigger" component.
func VCamTriggerComponent() ComponentType {
	return ComponentType{
		Name: VCamTriggerComponentName,
		Doc:  "Camera trigger zone that raises a target virtual camera's priority while a tagged body is inside.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: VCamComponentVersion, Min: Float64(VCamComponentVersion), Max: Float64(VCamComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "vcam", Kind: FieldString, Default: "", Editor: "object", Doc: "Object ID of the virtual camera whose priority is raised while occupied."},
			{Name: "priority", Kind: FieldInt, Default: 100, Step: 1, Doc: "Priority applied to vcam while a matching body is inside (when boost == 0)."},
			{Name: "boost", Kind: FieldInt, Default: 0, Step: 1, Doc: "Additive priority delta added to vcam's base priority when non-zero."},
			{Name: "tag", Kind: FieldString, Default: "", Doc: "Required body tag, group name, or object ID (empty matches any body)."},
			{Name: "enabled", Kind: FieldBool, Default: true, Doc: "Whether this camera trigger zone is active."},
		},
		Events: []Event{
			{Name: "entered", Doc: "Emitted when a matching tagged body activates this camera trigger zone."},
			{Name: "exited", Doc: "Emitted when the last matching tagged body leaves this camera trigger zone."},
		},
	}
}

// RegisterVCamComponents registers "vcam" and "vcam_trigger" on reg.
func RegisterVCamComponents(reg *ComponentRegistry) error {
	if err := reg.Register(VCamComponent()); err != nil {
		return err
	}
	return reg.Register(VCamTriggerComponent())
}

// VCamComponentRegistry returns a new ComponentRegistry pre-populated with "vcam" and "vcam_trigger".
func VCamComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterVCamComponents(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinVCamOnce sync.Once
	builtinVCamReg  *ComponentRegistry
)

func getBuiltinVCamReg() *ComponentRegistry {
	builtinVCamOnce.Do(func() {
		builtinVCamReg = VCamComponentRegistry()
	})
	return builtinVCamReg
}

// VCamSpec is the validated, resolved settings of a "vcam" component on an object.
type VCamSpec struct {
	Dimension         string
	Kind              string
	Priority          int
	Enabled           bool
	Target            string
	Targets           []VCamGroupTargetSpec
	Path              string
	FOV               float32
	OrthoHeight       float32
	Zoom              float32
	Distance          float32
	Height            float32
	Yaw               float32
	Pitch             float32
	OffsetX           float32
	OffsetY           float32
	OffsetZ           float32
	LookAhead         float32
	Damping           float32
	DeadZoneLeft      float32
	DeadZoneRight     float32
	DeadZoneTop       float32
	DeadZoneBottom    float32
	Padding           float32
	MinDistance       float32
	MaxDistance       float32
	MinZoom           float32
	MaxZoom           float32
	GroupMode         string
	MinFOV            float32
	MaxFOV            float32
	DollySpeed        float32
	DollyLoop         bool
	DollyOrient       string
	Confiner          string
	ConfinerSmoothing float32
	BlendDuration     float32
	BlendCurve        string
}

// VCamGroupTargetSpec is one parsed entry of vcam.targets ("id" or "id:weight").
type VCamGroupTargetSpec struct {
	ObjectID string
	Weight   float32
}

// VCamTriggerSpec is the validated, resolved settings of a "vcam_trigger" component on an object.
type VCamTriggerSpec struct {
	VCam     string
	Priority int
	Boost    int
	Tag      string
	Enabled  bool
}

func parseVCamGroupTarget(objectID, entry string) (VCamGroupTargetSpec, error) {
	if entry == "" {
		return VCamGroupTargetSpec{}, &ComponentError{
			Object:    objectID,
			Component: VCamComponentName,
			Field:     "targets",
			Msg:       "group target entry must not be empty",
		}
	}
	id, weightStr, hasWeight := strings.Cut(entry, ":")
	if id == "" {
		return VCamGroupTargetSpec{}, &ComponentError{
			Object:    objectID,
			Component: VCamComponentName,
			Field:     "targets",
			Msg:       fmt.Sprintf("group target %q is missing object id", entry),
		}
	}
	w := float32(1)
	if hasWeight {
		parsed, err := strconv.ParseFloat(weightStr, 32)
		if err != nil || !isFinite(float32(parsed)) || parsed <= 0 {
			return VCamGroupTargetSpec{}, &ComponentError{
				Object:    objectID,
				Component: VCamComponentName,
				Field:     "targets",
				Msg:       fmt.Sprintf("group target %q has invalid positive weight %q", entry, weightStr),
			}
		}
		w = float32(parsed)
	}
	return VCamGroupTargetSpec{ObjectID: id, Weight: w}, nil
}

// ExtractVCam decodes and validates an object's "vcam" component.
// Returns ok == false when o has no "vcam" component.
func ExtractVCam(o *ObjectDoc) (VCamSpec, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return VCamSpec{}, false, nil
	}
	raw, ok := o.Components[VCamComponentName]
	if !ok {
		return VCamSpec{}, false, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return VCamSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	res, err := getBuiltinVCamReg().Resolve(VCamComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = o.ID
		}
		return VCamSpec{}, false, err
	}
	dzL := float32(res["deadZoneLeft"].(float64))
	dzR := float32(res["deadZoneRight"].(float64))
	dzT := float32(res["deadZoneTop"].(float64))
	dzB := float32(res["deadZoneBottom"].(float64))
	if dzL+dzR > 1 {
		return VCamSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Field:     "deadZoneRight",
			Msg:       fmt.Sprintf("deadZoneLeft + deadZoneRight (%v) must be at most 1", dzL+dzR),
		}
	}
	if dzT+dzB > 1 {
		return VCamSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Field:     "deadZoneBottom",
			Msg:       fmt.Sprintf("deadZoneTop + deadZoneBottom (%v) must be at most 1", dzT+dzB),
		}
	}
	minDist := float32(res["minDistance"].(float64))
	maxDist := float32(res["maxDistance"].(float64))
	if maxDist > 0 && minDist > maxDist {
		return VCamSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Field:     "maxDistance",
			Msg:       fmt.Sprintf("maxDistance %v must be >= minDistance %v (or 0 for unbounded)", maxDist, minDist),
		}
	}
	minZoom := float32(res["minZoom"].(float64))
	maxZoom := float32(res["maxZoom"].(float64))
	if minZoom > maxZoom {
		return VCamSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Field:     "maxZoom",
			Msg:       fmt.Sprintf("maxZoom %v must be >= minZoom %v", maxZoom, minZoom),
		}
	}
	minFov := float32(res["minFov"].(float64))
	maxFov := float32(res["maxFov"].(float64))
	if minFov > maxFov {
		return VCamSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Field:     "maxFov",
			Msg:       fmt.Sprintf("maxFov %v must be >= minFov %v", maxFov, minFov),
		}
	}
	blendCurve := res["blendCurve"].(string)
	if blendCurve != "" {
		if _, ok := vcamBlendCurveSet[blendCurve]; !ok && !resource.Interp(blendCurve).Eases() {
			if !validFilePath(blendCurve) {
				return VCamSpec{}, false, &ComponentError{
					Object:    o.ID,
					Component: VCamComponentName,
					Field:     "blendCurve",
					Msg:       fmt.Sprintf("blendCurve %q must be a blend style, resource.Interp name, or slash-separated .curve.yaml path", blendCurve),
				}
			}
		}
	}
	rawTargets := res["targets"].([]string)
	targets := make([]VCamGroupTargetSpec, 0, len(rawTargets))
	for _, entry := range rawTargets {
		t, err := parseVCamGroupTarget(o.ID, entry)
		if err != nil {
			return VCamSpec{}, false, err
		}
		targets = append(targets, t)
	}

	return VCamSpec{
		Dimension:         res["dimension"].(string),
		Kind:              res["kind"].(string),
		Priority:          res["priority"].(int),
		Enabled:           res["enabled"].(bool),
		Target:            res["target"].(string),
		Targets:           targets,
		Path:              res["path"].(string),
		FOV:               float32(res["fov"].(float64)),
		OrthoHeight:       float32(res["orthoHeight"].(float64)),
		Zoom:              float32(res["zoom"].(float64)),
		Distance:          float32(res["distance"].(float64)),
		Height:            float32(res["height"].(float64)),
		Yaw:               float32(res["yaw"].(float64)),
		Pitch:             float32(res["pitch"].(float64)),
		OffsetX:           float32(res["offsetX"].(float64)),
		OffsetY:           float32(res["offsetY"].(float64)),
		OffsetZ:           float32(res["offsetZ"].(float64)),
		LookAhead:         float32(res["lookAhead"].(float64)),
		Damping:           float32(res["damping"].(float64)),
		DeadZoneLeft:      dzL,
		DeadZoneRight:     dzR,
		DeadZoneTop:       dzT,
		DeadZoneBottom:    dzB,
		Padding:           float32(res["padding"].(float64)),
		MinDistance:       minDist,
		MaxDistance:       maxDist,
		MinZoom:           minZoom,
		MaxZoom:           maxZoom,
		GroupMode:         res["groupMode"].(string),
		MinFOV:            minFov,
		MaxFOV:            maxFov,
		DollySpeed:        float32(res["dollySpeed"].(float64)),
		DollyLoop:         res["dollyLoop"].(bool),
		DollyOrient:       res["dollyOrient"].(string),
		Confiner:          res["confiner"].(string),
		ConfinerSmoothing: float32(res["confinerSmoothing"].(float64)),
		BlendDuration:     float32(res["blendDuration"].(float64)),
		BlendCurve:        blendCurve,
	}, true, nil
}

// ExtractVCamTrigger decodes and validates an object's "vcam_trigger" component.
// Returns ok == false when o has no "vcam_trigger" component.
func ExtractVCamTrigger(o *ObjectDoc) (VCamTriggerSpec, bool, error) {
	if o == nil || len(o.Components) == 0 {
		return VCamTriggerSpec{}, false, nil
	}
	raw, ok := o.Components[VCamTriggerComponentName]
	if !ok {
		return VCamTriggerSpec{}, false, nil
	}
	m, ok := raw.(map[string]any)
	if !ok {
		return VCamTriggerSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamTriggerComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	res, err := getBuiltinVCamReg().Resolve(VCamTriggerComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = o.ID
		}
		return VCamTriggerSpec{}, false, err
	}
	vcamID := res["vcam"].(string)
	if vcamID == "" {
		return VCamTriggerSpec{}, false, &ComponentError{
			Object:    o.ID,
			Component: VCamTriggerComponentName,
			Field:     "vcam",
			Msg:       "vcam_trigger requires a target vcam object ID",
		}
	}
	return VCamTriggerSpec{
		VCam:     vcamID,
		Priority: res["priority"].(int),
		Boost:    res["boost"].(int),
		Tag:      res["tag"].(string),
		Enabled:  res["enabled"].(bool),
	}, true, nil
}

// VCamBuildOptions configures BuildVCamDirector.
type VCamBuildOptions struct {
	// Doc is the source SceneDoc (defaults to Built2D.Doc when Built2D is provided).
	Doc *SceneDoc
	// Built2D supplies live 2D BuiltObjects, Paths2D, Camera settings, Physics, and Signals.
	Built2D *BuiltScene
	// Nodes3D supplies live 3D scene nodes (e.g. from BuildNodes3D or scenemodel.Built.Nodes3D).
	Nodes3D *Nodes3D
	// Node3D resolves a 3D scene node by object ID when Nodes3D is nil or omits it.
	Node3D func(id string) *scene3d.Node
	// Physics optionally supplies trigger events for vcam_trigger zones. Defaults to Built2D.Physics when nil.
	Physics *PhysicsScene
	// Camera2D is the real 2D camera driven by the Director.
	Camera2D *tilemap.Camera
	// Camera3D is the real 3D camera driven by the Director.
	Camera3D *scene3d.Camera
	// Signals optionally receives vcam/vcam_trigger events. Defaults to Built2D.Signals when nil.
	Signals *Signals
	// Assist and Scope configure reduced-motion impulse scaling on the Director.
	Assist *a11y.Assist
	Scope  *core.Scope
	// FileResolver optionally loads .curve.yaml resources referenced by vcam.blendCurve.
	FileResolver FileResolver
	// ViewWidth and ViewHeight set default 2D viewport dimensions when Camera2D is nil.
	ViewWidth  float32
	ViewHeight float32
}

// VCamTriggerBinding tracks runtime occupancy of one "vcam_trigger" zone and adjusts its target vcam's priority.
type VCamTriggerBinding struct {
	ObjectID  string
	Spec      VCamTriggerSpec
	occupants map[string]struct{}
}

// Active reports whether at least one matching tagged body is currently inside this trigger zone.
func (b *VCamTriggerBinding) Active() bool {
	return b != nil && len(b.occupants) > 0
}

// VCamSystem wires scene-authored "vcam" and "vcam_trigger" components into a live camera.Director.
type VCamSystem struct {
	Director *camera.Director
	VCams    map[string]*camera.VirtualCamera
	Triggers map[string]*VCamTriggerBinding

	doc           *SceneDoc
	docObjects    map[string]*ObjectDoc
	docParents    map[string]*ObjectDoc
	built2D       *BuiltScene
	nodes3D       *Nodes3D
	node3DFn      func(string) *scene3d.Node
	physics       *PhysicsScene
	signals       *Signals
	basePriority  map[string]int
	triggerByID   map[string]*VCamTriggerBinding
	triggersOrder []*VCamTriggerBinding
	vcamIDByPtr   map[*camera.VirtualCamera]string
}

// VCamSystemProvider exposes a *VCamSystem from a signal Call.Context (implemented by *VCamSystem itself).
type VCamSystemProvider interface {
	VCamSystem() *VCamSystem
}

// VCamSystem returns s so *VCamSystem satisfies VCamSystemProvider when passed as Connect context.
func (s *VCamSystem) VCamSystem() *VCamSystem { return s }

func resolveVCamHandler(c Call) (*VCamSystem, *camera.VirtualCamera) {
	if c.Target == nil {
		return nil, nil
	}
	var sys *VCamSystem
	if p, ok := c.Context.(VCamSystemProvider); ok && p != nil {
		sys = p.VCamSystem()
	}
	if sys == nil {
		return nil, nil
	}
	return sys, sys.VCams[c.Target.ID]
}

func handleVCamEnable(enabled bool) HandlerFunc {
	return func(c Call) {
		_, vc := resolveVCamHandler(c)
		if vc != nil {
			vc.SetEnabled(enabled)
		}
	}
}

func handleVCamSolo(c Call) {
	sys, vc := resolveVCamHandler(c)
	if sys != nil && sys.Director != nil && vc != nil {
		sys.Director.Solo(vc)
	}
}

// BuildVCamDirector constructs a live VCamSystem from all "vcam" and "vcam_trigger" components in opts.Doc (or opts.Built2D.Doc).
func BuildVCamDirector(opts VCamBuildOptions) (*VCamSystem, error) {
	doc := opts.Doc
	if doc == nil && opts.Built2D != nil {
		doc = opts.Built2D.Doc
	}
	if doc == nil {
		return nil, errors.New("sceneformat: BuildVCamDirector requires a non-nil SceneDoc or BuiltScene")
	}
	if opts.Physics == nil && opts.Built2D != nil {
		opts.Physics = opts.Built2D.Physics
	}
	if opts.Signals == nil && opts.Built2D != nil {
		opts.Signals = opts.Built2D.Signals
	}

	sys := &VCamSystem{
		VCams:        make(map[string]*camera.VirtualCamera),
		Triggers:     make(map[string]*VCamTriggerBinding),
		doc:          doc,
		docObjects:   make(map[string]*ObjectDoc),
		docParents:   make(map[string]*ObjectDoc),
		built2D:      opts.Built2D,
		nodes3D:      opts.Nodes3D,
		node3DFn:     opts.Node3D,
		physics:      opts.Physics,
		signals:      opts.Signals,
		basePriority: make(map[string]int),
		triggerByID:  make(map[string]*VCamTriggerBinding),
		vcamIDByPtr:  make(map[*camera.VirtualCamera]string),
	}

	sceneIs3D := doc.Version >= 4 && doc.Has3D()
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, parent *ObjectDoc) bool {
			sys.docObjects[o.ID] = o
			if parent != nil {
				sys.docParents[o.ID] = parent
			}
			return true
		})
	}

	var dir *camera.Director
	if opts.Camera3D != nil {
		dir = camera.NewDirector3D(opts.Camera3D)
		if opts.Camera2D != nil {
			dir.Camera2D = opts.Camera2D
		}
	} else if opts.Camera2D != nil {
		dir = camera.NewDirector2D(opts.Camera2D)
	} else if sceneIs3D {
		cam3 := scene3d.NewPerspectiveCamera(math3d.Vec3{}, math3d.DegToRad(60), 16.0/9.0, 0.1, 1000)
		dir = camera.NewDirector3D(cam3)
	} else {
		vw, vh := opts.ViewWidth, opts.ViewHeight
		if vw <= 0 {
			vw = float32(doc.VirtualWidth)
		}
		if vh <= 0 {
			vh = float32(doc.VirtualHeight)
		}
		var cam2 *tilemap.Camera
		if doc.Camera != nil {
			cam2 = doc.Camera.BuildCamera(vw, vh)
		} else {
			cam2 = &tilemap.Camera{Width: vw, Height: vh, Zoom: 1}
		}
		dir = camera.NewDirector2D(cam2)
	}
	dir.Assist = opts.Assist
	dir.Scope = opts.Scope
	sys.Director = dir

	var sceneBounds2D *core.Bounds
	if doc.Camera != nil && doc.Camera.Bounds != nil {
		b := core.Bounds{
			Origin: core.Point{X: core.Points(doc.Camera.Bounds.X), Y: core.Points(doc.Camera.Bounds.Y)},
			Size:   core.Size{Width: core.Points(doc.Camera.Bounds.Width), Height: core.Points(doc.Camera.Bounds.Height)},
		}
		sceneBounds2D = &b
		dir.Bounds2D = sceneBounds2D
	}

	// 1. Build every vcam component in document order.
	for li := range doc.Layers {
		var buildErr error
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			spec, ok, err := ExtractVCam(o)
			if err != nil {
				buildErr = err
				return false
			}
			if !ok {
				return true
			}
			vc, err := sys.buildOneVCam(o, spec, sceneIs3D, sceneBounds2D, opts)
			if err != nil {
				buildErr = err
				return false
			}
			sys.VCams[o.ID] = vc
			sys.vcamIDByPtr[vc] = o.ID
			sys.basePriority[o.ID] = spec.Priority
			vc.SetEnabled(spec.Enabled)
			dir.Add(vc, spec.Priority)

			if spec.BlendDuration >= 0 || spec.BlendCurve != "" {
				blend, err := resolveVCamBlend(o.ID, spec, dir.DefaultBlend, opts.FileResolver)
				if err != nil {
					buildErr = err
					return false
				}
				dir.SetBlendOverride(nil, vc, blend)
			}
			return true
		})
		if buildErr != nil {
			return nil, buildErr
		}
	}

	// 2. Build every vcam_trigger component in document order.
	for li := range doc.Layers {
		var trigErr error
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			spec, ok, err := ExtractVCamTrigger(o)
			if err != nil {
				trigErr = err
				return false
			}
			if !ok {
				return true
			}
			if _, exists := sys.VCams[spec.VCam]; !exists {
				trigErr = &ComponentError{
					Object:    o.ID,
					Component: VCamTriggerComponentName,
					Field:     "vcam",
					Msg:       fmt.Sprintf("vcam %q not found in scene", spec.VCam),
				}
				return false
			}
			tb := &VCamTriggerBinding{
				ObjectID:  o.ID,
				Spec:      spec,
				occupants: make(map[string]struct{}),
			}
			sys.Triggers[o.ID] = tb
			sys.triggerByID[o.ID] = tb
			sys.triggersOrder = append(sys.triggersOrder, tb)
			return true
		})
		if trigErr != nil {
			return nil, trigErr
		}
	}

	dir.OnActiveChanged = func(prev, next *camera.VirtualCamera) {
		if sys.signals == nil {
			return
		}
		if prev != nil {
			if id := sys.vcamIDByPtr[prev]; id != "" {
				_ = sys.signals.Enqueue(id, VCamComponentName+".deactivated", nil)
			}
		}
		if next != nil {
			if id := sys.vcamIDByPtr[next]; id != "" {
				_ = sys.signals.Enqueue(id, VCamComponentName+".activated", nil)
			}
		}
	}

	return sys, nil
}

// BuildVCamDirector builds a VCamSystem attached to this BuiltScene.
func (s *BuiltScene) BuildVCamDirector(viewWidth, viewHeight float32, opts VCamBuildOptions) (*VCamSystem, error) {
	if s == nil {
		return nil, errors.New("sceneformat: BuildVCamDirector on nil BuiltScene")
	}
	opts.Built2D = s
	if opts.Doc == nil {
		opts.Doc = s.Doc
	}
	if opts.ViewWidth <= 0 {
		opts.ViewWidth = viewWidth
	}
	if opts.ViewHeight <= 0 {
		opts.ViewHeight = viewHeight
	}
	return BuildVCamDirector(opts)
}

// Has3D reports whether the scene needs the 3D path: a version 4 or later scene with an environment, or with an object anywhere in its layers that sets a camera, light, mesh, model, grid map, terrain, CSG shape, 3D path, Z position, rotation, or Z scale. A nil scene, an earlier version, or a scene of only 2D objects reports false.
func (doc *SceneDoc) Has3D() bool {
	if doc == nil || doc.Version < 4 {
		return false
	}
	if doc.Environment != nil {
		return true
	}
	found := false
	for li := range doc.Layers {
		WalkObjects(doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			if o.Camera != nil || o.Light != nil || o.Mesh != "" || o.Model != "" ||
				o.GridMap != "" || o.Terrain != "" || o.CSG != nil || o.Path3D != nil ||
				o.PosZ != 0 || o.RotX != 0 || o.RotY != 0 || o.RotZ != 0 || o.ScaleZ != nil {
				found = true
				return false
			}
			return true
		})
		if found {
			return true
		}
	}
	return false
}

func (s *VCamSystem) resolveNode3D(id string) *scene3d.Node {
	if id == "" {
		return nil
	}
	if s.node3DFn != nil {
		if n := s.node3DFn(id); n != nil {
			return n
		}
	}
	if s.nodes3D != nil && s.nodes3D.Objects != nil {
		return s.nodes3D.Objects[id]
	}
	return nil
}

func (s *VCamSystem) resolveWorldPos3D(id string) (math3d.Vec3, bool) {
	if n := s.resolveNode3D(id); n != nil {
		return n.WorldTransform().Pos, true
	}
	if o := s.docObjects[id]; o != nil {
		return s.docWorldTransform3D(id).Pos, true
	}
	return math3d.Vec3{}, false
}

func (s *VCamSystem) resolveWorldTransform3D(id string) (math3d.Transform, bool) {
	if n := s.resolveNode3D(id); n != nil {
		return n.WorldTransform(), true
	}
	if o := s.docObjects[id]; o != nil {
		return s.docWorldTransform3D(id), true
	}
	return math3d.TransformIdentity(), false
}

func (s *VCamSystem) docWorldTransform3D(id string) math3d.Transform {
	o := s.docObjects[id]
	if o == nil {
		return math3d.TransformIdentity()
	}
	var chain []*ObjectDoc
	for cur := o; cur != nil; cur = s.docParents[cur.ID] {
		chain = append(chain, cur)
	}
	world := math3d.TransformIdentity()
	for i := len(chain) - 1; i >= 0; i-- {
		world = world.Mul(ObjectLocalTransform3D(chain[i]))
	}
	return world
}

func (s *VCamSystem) resolveWorldPos2D(id string) (core.Point, bool) {
	if s.built2D != nil {
		if bo := s.built2D.Objects[id]; bo != nil && !bo.freed {
			p := bo.World.TransformPoint(math2d.Vec2{})
			return core.Point{X: core.Points(p.X), Y: core.Points(p.Y)}, true
		}
	}
	if o := s.docObjects[id]; o != nil {
		return core.Point{X: core.Points(o.X), Y: core.Points(o.Y)}, true
	}
	return core.Point{}, false
}

func (s *VCamSystem) buildOneVCam(o *ObjectDoc, spec VCamSpec, sceneIs3D bool, sceneBounds2D *core.Bounds, opts VCamBuildOptions) (*camera.VirtualCamera, error) {
	is3D := sceneIs3D
	switch spec.Dimension {
	case "2d":
		is3D = false
	case "3d":
		is3D = true
	default:
		switch spec.Kind {
		case "follow2d":
			is3D = false
		case "orbit", "fps", "third_person", "look_at":
			is3D = true
		}
	}

	if !is3D {
		return s.buildVCam2D(o, spec, sceneBounds2D)
	}
	return s.buildVCam3D(o, spec, opts)
}

func (s *VCamSystem) buildVCam2D(o *ObjectDoc, spec VCamSpec, sceneBounds2D *core.Bounds) (*camera.VirtualCamera, error) {
	zoom := spec.Zoom
	if zoom <= 0 {
		zoom = 1
	}
	switch spec.Kind {
	case "fixed":
		vc := camera.NewFixed2D(o.ID, o.X, o.Y, zoom)
		vc.Fixed2D.Rotation = o.Rotation
		vc.Bounds2D = sceneBounds2D
		if s.built2D != nil && s.built2D.Objects[o.ID] != nil {
			id := o.ID
			vc.Fixed2DFn = func() core.Point {
				p, _ := s.resolveWorldPos2D(id)
				return p
			}
		}
		return vc, nil

	case "follow2d":
		var rig *tilemap.CameraRig
		if s.doc != nil && s.doc.Camera != nil {
			rig = s.doc.Camera.BuildRig(nil)
		} else {
			rig = &tilemap.CameraRig{}
		}
		if spec.OffsetX != 0 || spec.OffsetY != 0 {
			rig.Offset = core.Point{X: core.Points(spec.OffsetX), Y: core.Points(spec.OffsetY)}
		}
		if spec.DeadZoneLeft > 0 || spec.DeadZoneRight > 0 || spec.DeadZoneTop > 0 || spec.DeadZoneBottom > 0 {
			rig.DeadZone = tilemap.DragMargins(spec.DeadZoneLeft, spec.DeadZoneRight, spec.DeadZoneTop, spec.DeadZoneBottom)
		}
		if spec.LookAhead > 0 {
			rig.LookAhead = core.Point{X: core.Points(spec.LookAhead), Y: core.Points(spec.LookAhead)}
		}
		if spec.Damping > 0 {
			rig.PositionSpeed = spec.Damping
		}
		rig.SetZoom(zoom)
		vc := camera.NewRig2D(o.ID, rig)
		vc.Fixed2D = camera.Pose2D{X: o.X, Y: o.Y, Zoom: zoom, Bounds: sceneBounds2D}
		vc.Bounds2D = sceneBounds2D
		if spec.Target != "" {
			tid := spec.Target
			vc.Rig2DPosFn = func() core.Point {
				p, _ := s.resolveWorldPos2D(tid)
				return p
			}
		}
		return vc, nil

	case "dolly":
		var bp *tween.BezierPath
		if s.built2D != nil && spec.Path != "" {
			bp = s.built2D.Paths2D[spec.Path]
		}
		if bp == nil && spec.Path != "" {
			if po := s.docObjects[spec.Path]; po != nil {
				extracted, ok, err := ExtractPath2D(po)
				if err != nil {
					return nil, err
				}
				if ok {
					bp = extracted
				}
			}
		}
		if bp == nil {
			return nil, &ComponentError{
				Object:    o.ID,
				Component: VCamComponentName,
				Field:     "path",
				Msg:       fmt.Sprintf("2D dolly requires a path2d object %q", spec.Path),
			}
		}
		vc := camera.NewDolly2D(o.ID, bp)
		vc.Dolly2D.Speed = spec.DollySpeed
		vc.Dolly2D.Loop = spec.DollyLoop
		vc.Dolly2D.Zoom = zoom
		vc.Dolly2D.Smoothing = spec.Damping
		vc.Dolly2D.Bounds = sceneBounds2D
		if spec.Target != "" {
			tid := spec.Target
			vc.Dolly2D.FollowFunc = func() core.Point {
				p, _ := s.resolveWorldPos2D(tid)
				return p
			}
		}
		return vc, nil

	case "group":
		targets := make([]camera.GroupTarget2D, 0, len(spec.Targets))
		for _, tg := range spec.Targets {
			tid := tg.ObjectID
			targets = append(targets, camera.GroupTarget2D{
				Weight: tg.Weight,
				PosFunc: func() core.Point {
					p, _ := s.resolveWorldPos2D(tid)
					return p
				},
			})
		}
		vc := camera.NewGroup2D(o.ID, targets...)
		vc.Group2D.Padding = spec.Padding
		vc.Group2D.MinZoom = spec.MinZoom
		vc.Group2D.MaxZoom = spec.MaxZoom
		if spec.Damping > 0 {
			vc.Group2D.PositionSpeed = spec.Damping
			vc.Group2D.ZoomSpeed = spec.Damping
		}
		vc.Group2D.Bounds = sceneBounds2D
		return vc, nil

	default:
		return nil, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Field:     "kind",
			Msg:       fmt.Sprintf("vcam kind %q is not supported in 2D", spec.Kind),
		}
	}
}

func (s *VCamSystem) buildVCam3D(o *ObjectDoc, spec VCamSpec, _ VCamBuildOptions) (*camera.VirtualCamera, error) {
	wt, _ := s.resolveWorldTransform3D(o.ID)
	proj := scene3d.PerspectiveProjection(math3d.DegToRad(spec.FOV), 16.0/9.0, 0.1, 1000)
	if spec.OrthoHeight > 0 {
		proj = scene3d.OrthographicProjection(spec.OrthoHeight, 16.0/9.0, 0.1, 1000)
	}

	var confiner *camera.Confiner3D
	if spec.Confiner != "" {
		co := s.docObjects[spec.Confiner]
		if co == nil {
			return nil, &ComponentError{
				Object:    o.ID,
				Component: VCamComponentName,
				Field:     "confiner",
				Msg:       fmt.Sprintf("confiner object %q not found", spec.Confiner),
			}
		}
		cwt, _ := s.resolveWorldTransform3D(spec.Confiner)
		hx := float32(math.Abs(float64(co.EffectiveScaleX()))) * 0.5
		hy := float32(math.Abs(float64(co.EffectiveScaleY()))) * 0.5
		hz := float32(math.Abs(float64(co.EffectiveScaleZ()))) * 0.5
		if co.Depth > 0 {
			hz = co.Depth * 0.5
		}
		confiner = camera.NewOrientedBoxConfiner3D(cwt.Pos, cwt.Rot, math3d.Vec3{X: hx, Y: hy, Z: hz})
		confiner.Smoothing = spec.ConfinerSmoothing
	}

	var vc *camera.VirtualCamera
	switch spec.Kind {
	case "fixed":
		vc = camera.NewFixed3D(o.ID, wt.Pos, wt.Rot)
		if n := s.resolveNode3D(o.ID); n != nil {
			vc.Fixed3D.Node = n
		}

	case "orbit":
		target := wt.Pos
		if spec.Target != "" {
			if p, ok := s.resolveWorldPos3D(spec.Target); ok {
				target = p
			}
		}
		orbit := scene3d.NewOrbitController(target, spec.Distance)
		orbit.MinDistance = spec.MinDistance
		orbit.MaxDistance = spec.MaxDistance
		orbit.Damping = spec.Damping
		orbit.SetAngles(math3d.DegToRad(spec.Yaw), math3d.DegToRad(spec.Pitch))
		orbit.Snap()
		vc = camera.NewOrbit3D(o.ID, orbit)
		vc.OrbitTargetOffset = math3d.Vec3{X: spec.OffsetX, Y: spec.OffsetY, Z: spec.OffsetZ}
		if spec.Target != "" {
			tid := spec.Target
			if n := s.resolveNode3D(tid); n != nil {
				vc.OrbitTargetNode = n
			} else {
				vc.OrbitTargetFunc = func() math3d.Vec3 {
					p, _ := s.resolveWorldPos3D(tid)
					return p
				}
			}
		}

	case "fps":
		fps := scene3d.NewFPSController(wt.Pos)
		fps.Yaw = math3d.DegToRad(spec.Yaw)
		fps.Pitch = math3d.DegToRad(spec.Pitch)
		vc = camera.NewFPS3D(o.ID, fps)

	case "third_person":
		tp := scene3d.NewThirdPersonController()
		tp.Offset = math3d.Vec3{X: spec.OffsetX, Y: spec.OffsetY, Z: spec.OffsetZ}
		tp.Distance = spec.Distance
		tp.Height = spec.Height
		tp.LookAhead = spec.LookAhead
		tp.PositionSmoothing = spec.Damping
		tp.LookSmoothing = spec.Damping
		vc = camera.NewThirdPerson3D(o.ID, tp)
		if spec.Target != "" {
			tid := spec.Target
			if n := s.resolveNode3D(tid); n != nil {
				vc.ThirdTargetNode = n
			} else {
				vc.ThirdTargetFunc = func() (math3d.Vec3, math3d.Vec3) {
					t, _ := s.resolveWorldTransform3D(tid)
					return t.Pos, t.Rot.RotateVec3(math3d.Vec3Forward())
				}
			}
		}

	case "look_at":
		aim := math3d.Vec3{}
		if spec.Target != "" {
			aim, _ = s.resolveWorldPos3D(spec.Target)
		}
		vc = camera.NewLookAt3D(o.ID, wt.Pos, aim)
		vc.LookAt3D.FollowNode = s.resolveNode3D(o.ID)
		vc.LookAt3D.AimOffset = math3d.Vec3{X: spec.OffsetX, Y: spec.OffsetY, Z: spec.OffsetZ}
		vc.LookAt3D.AimSmoothing = spec.Damping
		if spec.Target != "" {
			tid := spec.Target
			if n := s.resolveNode3D(tid); n != nil {
				vc.LookAt3D.AimNode = n
			} else {
				vc.LookAt3D.AimFunc = func() math3d.Vec3 {
					p, _ := s.resolveWorldPos3D(tid)
					return p
				}
			}
		}

	case "dolly":
		po := s.docObjects[spec.Path]
		if po == nil || po.Path3D == nil {
			return nil, &ComponentError{
				Object:    o.ID,
				Component: VCamComponentName,
				Field:     "path",
				Msg:       fmt.Sprintf("3D dolly requires a Path3D object %q", spec.Path),
			}
		}
		pwt, _ := s.resolveWorldTransform3D(spec.Path)
		mat := pwt.ToMat4()
		pts := make([]camera.PathPoint3D, len(po.Path3D.Points))
		for i, pt := range po.Path3D.Points {
			pos := mat.TransformPoint(math3d.Vec3{X: pt.P[0], Y: pt.P[1], Z: pt.P[2]})
			inW := mat.TransformDir(math3d.Vec3{X: pt.In[0], Y: pt.In[1], Z: pt.In[2]})
			outW := mat.TransformDir(math3d.Vec3{X: pt.Out[0], Y: pt.Out[1], Z: pt.Out[2]})
			pts[i] = camera.PathPoint3D{Pos: pos, In: inW, Out: outW, Tilt: math3d.DegToRad(pt.Tilt)}
		}
		path3 := camera.NewPath3D(pts, po.Path3D.Closed)
		vc = camera.NewDolly3D(o.ID, path3)
		vc.Dolly3D.Speed = spec.DollySpeed
		vc.Dolly3D.Loop = spec.DollyLoop
		vc.Dolly3D.Smoothing = spec.Damping
		switch spec.DollyOrient {
		case "look_at":
			vc.Dolly3D.Orient = camera.DollyOrientLookAt
			if spec.Target != "" {
				tid := spec.Target
				if n := s.resolveNode3D(tid); n != nil {
					vc.Dolly3D.AimNode = n
				} else {
					vc.Dolly3D.AimFunc = func() math3d.Vec3 {
						p, _ := s.resolveWorldPos3D(tid)
						return p
					}
				}
			}
		case "fixed":
			vc.Dolly3D.Orient = camera.DollyOrientFixed
			vc.Dolly3D.FixedRot = wt.Rot
		default:
			vc.Dolly3D.Orient = camera.DollyOrientTangent
		}
		if spec.Target != "" && spec.DollySpeed == 0 {
			tid := spec.Target
			if n := s.resolveNode3D(tid); n != nil {
				vc.Dolly3D.FollowNode = n
			} else {
				vc.Dolly3D.FollowFunc = func() math3d.Vec3 {
					p, _ := s.resolveWorldPos3D(tid)
					return p
				}
			}
		}

	case "group":
		targets := make([]camera.GroupTarget3D, 0, len(spec.Targets))
		for _, tg := range spec.Targets {
			tid := tg.ObjectID
			if n := s.resolveNode3D(tid); n != nil {
				targets = append(targets, camera.GroupTarget3D{Node: n, Weight: tg.Weight})
			} else {
				targets = append(targets, camera.GroupTarget3D{
					Weight: tg.Weight,
					PosFunc: func() math3d.Vec3 {
						p, _ := s.resolveWorldPos3D(tid)
						return p
					},
				})
			}
		}
		vc = camera.NewGroup3D(o.ID, targets...)
		switch spec.GroupMode {
		case "fov":
			vc.Group3D.Mode = camera.GroupFrameFOV
		case "both":
			vc.Group3D.Mode = camera.GroupFrameBoth
		default:
			vc.Group3D.Mode = camera.GroupFrameDistance
		}
		vc.Group3D.Padding = spec.Padding
		vc.Group3D.Distance = spec.Distance
		vc.Group3D.MinDistance = spec.MinDistance
		vc.Group3D.MaxDistance = spec.MaxDistance
		vc.Group3D.MinFOV = math3d.DegToRad(spec.MinFOV)
		vc.Group3D.MaxFOV = math3d.DegToRad(spec.MaxFOV)
		vc.Group3D.Yaw = math3d.DegToRad(spec.Yaw)
		vc.Group3D.Pitch = math3d.DegToRad(spec.Pitch)
		if spec.Damping > 0 {
			vc.Group3D.PositionSmoothing = spec.Damping
			vc.Group3D.ZoomSmoothing = spec.Damping
		}

	default:
		return nil, &ComponentError{
			Object:    o.ID,
			Component: VCamComponentName,
			Field:     "kind",
			Msg:       fmt.Sprintf("vcam kind %q is not supported in 3D", spec.Kind),
		}
	}

	vc.Projection = proj
	vc.Confiner = confiner
	return vc, nil
}

func resolveVCamBlend(objID string, spec VCamSpec, fallback camera.BlendDef, files FileResolver) (camera.BlendDef, error) {
	blend := fallback
	if spec.BlendDuration >= 0 {
		blend.Duration = time.Duration(float64(spec.BlendDuration) * float64(time.Second))
	}
	if spec.BlendCurve != "" {
		if st, ok := vcamBlendCurveSet[spec.BlendCurve]; ok {
			blend.Style = st
			blend.Interp = ""
			blend.Curve = nil
		} else if resource.Interp(spec.BlendCurve).Eases() {
			blend.Interp = resource.Interp(spec.BlendCurve)
			blend.Curve = nil
		} else {
			if files == nil {
				return camera.BlendDef{}, &ComponentError{
					Object:    objID,
					Component: VCamComponentName,
					Field:     "blendCurve",
					Msg:       fmt.Sprintf("FileResolver required to load curve %q", spec.BlendCurve),
				}
			}
			data, err := files.ReadFile(spec.BlendCurve)
			if err != nil {
				return camera.BlendDef{}, err
			}
			curve, err := resource.ParseAs[*resource.Curve](data)
			if err != nil {
				return camera.BlendDef{}, err
			}
			blend.Curve = curve
		}
	}
	return blend, nil
}

// Step processes any trigger events emitted by PhysicsScene since the last step, updates vcam priorities, and advances Director.Step(dt).
func (s *VCamSystem) Step(dt time.Duration) {
	if s == nil || s.Director == nil {
		return
	}
	if s.physics != nil {
		for _, ev := range s.physics.TriggerEvents() {
			s.HandleTrigger(ev)
		}
	}
	s.Director.Step(dt)
}

// HandleTrigger updates vcam_trigger occupancy from a PhysicsTriggerEvent.
func (s *VCamSystem) HandleTrigger(ev PhysicsTriggerEvent) {
	if s == nil {
		return
	}
	switch ev.Kind {
	case TriggerEnter:
		s.NotifyEnter(ev.TriggerID, ev.BodyID)
	case TriggerExit:
		s.NotifyExit(ev.TriggerID, ev.BodyID)
	}
}

// NotifyEnter records that bodyID (with optional extra tags) entered triggerID.
// If triggerID has a matching vcam_trigger, the target vcam's priority is raised.
func (s *VCamSystem) NotifyEnter(triggerID, bodyID string, tags ...string) {
	if s == nil {
		return
	}
	tb := s.triggerByID[triggerID]
	if tb == nil || !tb.Spec.Enabled {
		return
	}
	if !s.bodyMatchesTag(bodyID, tb.Spec.Tag, tags) {
		return
	}
	wasEmpty := len(tb.occupants) == 0
	tb.occupants[bodyID] = struct{}{}
	if wasEmpty {
		s.recomputeVCamPriority(tb.Spec.VCam)
		if s.signals != nil {
			_ = s.signals.Enqueue(triggerID, VCamTriggerComponentName+".entered", bodyID)
		}
	}
}

// NotifyExit records that bodyID exited triggerID, restoring the target vcam's priority when no matching occupants remain.
func (s *VCamSystem) NotifyExit(triggerID, bodyID string) {
	if s == nil {
		return
	}
	tb := s.triggerByID[triggerID]
	if tb == nil {
		return
	}
	if _, had := tb.occupants[bodyID]; !had {
		return
	}
	delete(tb.occupants, bodyID)
	if len(tb.occupants) == 0 {
		s.recomputeVCamPriority(tb.Spec.VCam)
		if s.signals != nil {
			_ = s.signals.Enqueue(triggerID, VCamTriggerComponentName+".exited", bodyID)
		}
	}
}

func (s *VCamSystem) bodyMatchesTag(bodyID, wantTag string, extraTags []string) bool {
	if wantTag == "" {
		return true
	}
	if bodyID == wantTag || slices.Contains(extraTags, wantTag) {
		return true
	}
	if o := s.docObjects[bodyID]; o != nil && slices.Contains(o.Groups, wantTag) {
		return true
	}
	if s.physics != nil {
		if b2 := s.physics.Bodies2D[bodyID]; b2 != nil && b2.Tag == wantTag {
			return true
		}
		if b3 := s.physics.Bodies3D[bodyID]; b3 != nil && b3.Tag == wantTag {
			return true
		}
	}
	return false
}

func (s *VCamSystem) recomputeVCamPriority(vcamID string) {
	vc := s.VCams[vcamID]
	if vc == nil {
		return
	}
	pri := s.basePriority[vcamID]
	hasActive := false
	for _, tb := range s.triggersOrder {
		if tb.Spec.VCam != vcamID || !tb.Spec.Enabled || len(tb.occupants) == 0 {
			continue
		}
		cand := tb.Spec.Priority
		if tb.Spec.Boost != 0 {
			cand = s.basePriority[vcamID] + tb.Spec.Boost
		}
		if !hasActive || cand > pri {
			pri = cand
			hasActive = true
		}
	}
	s.Director.SetPriority(vc, pri)
}
