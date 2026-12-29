package sceneformat

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/math2d"
	"github.com/nsgo-dev/nsgo-game/pkg/scene"
	"github.com/nsgo-dev/nsgo-game/pkg/tilemap"
)

// OnScreenComponentVersion is the schema version of the built-in "on_screen" component.
const OnScreenComponentVersion = 1

// OnScreenComponentName is the built-in on-screen notifier component name in scene YAML files.
const OnScreenComponentName = "on_screen"

// The values the "on_screen" component's pause list accepts: the parts of the object (and, when subtree is true, its descendants) stopped while the notifier is off-screen.
const (
	onScreenPauseParticles   = "particles"
	onScreenPauseSkeleton    = "skeleton"
	onScreenPauseBehaviors   = "behaviors"
	onScreenPauseControllers = "controllers"
	onScreenPausePathFollow  = "path_follow"
	onScreenPauseSound       = "sound"
	onScreenPausePhysics     = "physics"
)

var onScreenPauseTargets = []string{
	onScreenPauseParticles,
	onScreenPauseSkeleton,
	onScreenPauseBehaviors,
	onScreenPauseControllers,
	onScreenPausePathFollow,
	onScreenPauseSound,
	onScreenPausePhysics,
}

// OnScreenComponent returns the ComponentType schema for the built-in "on_screen" component, which reports through its entered and exited events when the object's rectangle enters or leaves every camera view, and pauses the parts its pause list names (on the object itself, and on all descendants when subtree is true) while it is off-screen.
//
// The rectangle is in the object's local space and is transformed by its composed world transform, so moving or rotating the object (or a parent of it) moves the watched rectangle; a rotated rectangle is covered by the axis-aligned rectangle holding its corners.
//
// Register it on a ComponentRegistry via RegisterOnScreen so ParseWith validates on_screen fields and scene connections may wire the entered and exited events.
func OnScreenComponent() ComponentType {
	return ComponentType{
		Name: OnScreenComponentName,
		Doc:  "On-screen notifier and enabler: emits entered and exited when the object's rectangle enters or leaves every camera view, and pauses listed parts (on this object, or its entire subtree when subtree is true) while off-screen.",
		Fields: []Field{
			{Name: "version", Kind: FieldInt, Default: OnScreenComponentVersion, Min: Float64(OnScreenComponentVersion), Max: Float64(OnScreenComponentVersion), Step: 1, Doc: "Component schema version (1)."},
			{Name: "x", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local X of the watched rectangle's top-left corner."},
			{Name: "y", Kind: FieldFloat, Default: 0.0, Step: 1, Doc: "Local Y of the watched rectangle's top-left corner."},
			{Name: "width", Kind: FieldFloat, Default: 16.0, Min: Float64(0), Step: 1, Doc: "Watched rectangle width in points (an empty rectangle never enters)."},
			{Name: "height", Kind: FieldFloat, Default: 16.0, Min: Float64(0), Step: 1, Doc: "Watched rectangle height in points (an empty rectangle never enters)."},
			{Name: "margin", Kind: FieldFloat, Default: 0.0, Min: Float64(0), Step: 1, Doc: "Extra points around a view's bounds an on-screen object may reach before exited fires (hysteresis band)."},
			{Name: "subtree", Kind: FieldBool, Default: false, Doc: "When true, pauses and resumes matching pause targets on this object and all of its descendants."},
			{Name: "pause", Kind: FieldStringList, Enum: slices.Clone(onScreenPauseTargets), Doc: `Parts paused while off-screen: "particles", "skeleton", "behaviors", "controllers", "path_follow", "sound", or "physics"; empty notifies only.`},
		},
		Events: []Event{
			{Name: "entered", Doc: "Emitted when the object's rectangle starts overlapping a camera view (or the first update sees it inside one)."},
			{Name: "exited", Doc: "Emitted when the object's rectangle stops overlapping every camera view, margin included."},
		},
	}
}

// RegisterOnScreen registers the built-in "on_screen" component type on reg.
func RegisterOnScreen(reg *ComponentRegistry) error {
	return reg.Register(OnScreenComponent())
}

// OnScreenComponentRegistry returns a new ComponentRegistry pre-populated with the built-in "on_screen" component.
func OnScreenComponentRegistry() *ComponentRegistry {
	reg := NewComponentRegistry()
	if err := RegisterOnScreen(reg); err != nil {
		panic(err)
	}
	return reg
}

var (
	builtinOnScreenOnce sync.Once
	builtinOnScreenReg  *ComponentRegistry
)

func getBuiltinOnScreenReg() *ComponentRegistry {
	builtinOnScreenOnce.Do(func() {
		builtinOnScreenReg = OnScreenComponentRegistry()
	})
	return builtinOnScreenReg
}

type decodedOnScreen struct {
	local            math2d.Rect
	margin           float32
	subtree          bool
	pauseParticles   bool
	pauseSkeleton    bool
	pauseBehaviors   bool
	pauseControllers bool
	pausePathFollow  bool
	pauseSound       bool
	pausePhysics     bool
}

func decodeOnScreen(objectID string, raw any) (decodedOnScreen, error) {
	m, ok := raw.(map[string]any)
	if !ok {
		return decodedOnScreen{}, &ComponentError{
			Object:    objectID,
			Component: OnScreenComponentName,
			Msg:       fmt.Sprintf("must be a mapping of fields, got %s", describeValue(raw)),
		}
	}
	resolved, err := getBuiltinOnScreenReg().Resolve(OnScreenComponentName, m)
	if err != nil {
		var ce *ComponentError
		if errors.As(err, &ce) {
			ce.Object = objectID
		}
		return decodedOnScreen{}, err
	}
	var d decodedOnScreen
	for _, p := range resolved["pause"].([]string) {
		switch p {
		case onScreenPauseParticles:
			d.pauseParticles = true
		case onScreenPauseSkeleton:
			d.pauseSkeleton = true
		case onScreenPauseBehaviors:
			d.pauseBehaviors = true
		case onScreenPauseControllers:
			d.pauseControllers = true
		case onScreenPausePathFollow:
			d.pausePathFollow = true
		case onScreenPauseSound:
			d.pauseSound = true
		case onScreenPausePhysics:
			d.pausePhysics = true
		default:
			return decodedOnScreen{}, &ComponentError{
				Object:    objectID,
				Component: OnScreenComponentName,
				Field:     "pause",
				Msg:       fmt.Sprintf("value %q must be one of %s, %s, %s, %s, %s, %s, %s", p, onScreenPauseParticles, onScreenPauseSkeleton, onScreenPauseBehaviors, onScreenPauseControllers, onScreenPausePathFollow, onScreenPauseSound, onScreenPausePhysics),
			}
		}
	}
	d.local = math2d.Rect{
		X: float32(resolved["x"].(float64)),
		Y: float32(resolved["y"].(float64)),
		W: float32(resolved["width"].(float64)),
		H: float32(resolved["height"].(float64)),
	}
	d.margin = float32(resolved["margin"].(float64))
	d.subtree = resolved["subtree"].(bool)
	return d, nil
}

func validateOnScreenMap(objectID string, raw any, compPath []string, where string) error {
	_, err := decodeOnScreen(objectID, raw)
	if err == nil {
		return nil
	}
	var ce *ComponentError
	if errors.As(err, &ce) && ce.Field != "" {
		return fieldErr(at(compPath, ce.Field), "sceneformat: %s component %q field %q: %s", where, OnScreenComponentName, ce.Field, ce.Msg)
	}
	return fieldErr(compPath, "sceneformat: %s component %q: %s", where, OnScreenComponentName, err.Error())
}

func validateOnScreenComponents(doc *SceneDoc, skipObjectComponents bool) error {
	if doc == nil {
		return nil
	}
	if len(doc.Overrides) > 0 {
		for _, id := range slices.Sorted(maps.Keys(doc.Overrides)) {
			comps := doc.Overrides[id].Components
			if raw, has := comps[OnScreenComponentName]; has {
				if err := validateOnScreenMap(id, raw, []string{"overrides", id, "components", OnScreenComponentName}, fmt.Sprintf("override %q", id)); err != nil {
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
				if raw, has := o.Components[OnScreenComponentName]; has {
					where := fmt.Sprintf("layer %q object %q", layerName, o.ID)
					if err := validateOnScreenMap(o.ID, raw, at(op, "components", OnScreenComponentName), where); err != nil {
						return err
					}
				}
			}
			if len(o.Overrides) > 0 {
				for _, id := range slices.Sorted(maps.Keys(o.Overrides)) {
					comps := o.Overrides[id].Components
					if raw, has := comps[OnScreenComponentName]; has {
						if err := validateOnScreenMap(id, raw, at(op, "overrides", id, "components", OnScreenComponentName), fmt.Sprintf("layer %q object %q override %q", layerName, o.ID, id)); err != nil {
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

// ScreenNotifier is the runtime state of one built-in "on_screen" component on a built object. BuiltScene.Update steps it against the camera views (its own camera's plus any extra views passed to UpdateWithViews), fires the component's entered and exited events through ScreenSignals, and pauses listed parts (on Object, and on all descendants when Subtree is true) while the notifier is off-screen.
type ScreenNotifier struct {
	scene.ScreenNotifier
	// Object is the built object carrying the "on_screen" component.
	Object *BuiltObject
	// Subtree extends pausing to all descendants of Object when true.
	Subtree bool
	// PauseParticles stops particle emitter and effect updates while off-screen.
	PauseParticles bool
	// PauseSkeleton stops skeletal rig updates while off-screen.
	PauseSkeleton bool
	// PauseBehaviors stops built-in motion behavior updates while off-screen.
	PauseBehaviors bool
	// PauseControllers stops built-in controller updates while off-screen.
	PauseControllers bool
	// PausePathFollow stops built-in path_follow2d updates while off-screen.
	PausePathFollow bool
	// PauseSound pauses/stops 2D sound emitter playback while off-screen.
	PauseSound bool
	// PausePhysics pauses 2D physics simulation bindings while off-screen.
	PausePhysics bool

	local   math2d.Rect
	stepped bool
}

func newScreenNotifier(built *BuiltScene, bo *BuiltObject, d decodedOnScreen) *ScreenNotifier {
	id := bo.ID
	n := &ScreenNotifier{
		Object:           bo,
		Subtree:          d.subtree,
		PauseParticles:   d.pauseParticles,
		PauseSkeleton:    d.pauseSkeleton,
		PauseBehaviors:   d.pauseBehaviors,
		PauseControllers: d.pauseControllers,
		PausePathFollow:  d.pausePathFollow,
		PauseSound:       d.pauseSound,
		PausePhysics:     d.pausePhysics,
		local:            d.local,
	}
	n.Margin = d.margin
	n.OnEnter = func() {
		if sig := built.ScreenSignals; sig != nil {
			_ = sig.Emit(id, "on_screen.entered", nil)
		}
	}
	n.OnExit = func() {
		if sig := built.ScreenSignals; sig != nil {
			_ = sig.Emit(id, "on_screen.exited", nil)
		}
	}
	return n
}

func (n *ScreenNotifier) pausesKind(kind string) bool {
	if n == nil {
		return false
	}
	switch kind {
	case onScreenPauseParticles:
		return n.PauseParticles
	case onScreenPauseSkeleton:
		return n.PauseSkeleton
	case onScreenPauseBehaviors:
		return n.PauseBehaviors
	case onScreenPauseControllers:
		return n.PauseControllers
	case onScreenPausePathFollow:
		return n.PausePathFollow
	case onScreenPauseSound:
		return n.PauseSound
	case onScreenPausePhysics:
		return n.PausePhysics
	}
	return false
}

// extractScreenNotifiers builds the runtime notifiers of the scene's "on_screen" components in document order and wires their events to the scene's ScreenSignals. It is called by Build.
func extractScreenNotifiers(built *BuiltScene) ([]*ScreenNotifier, error) {
	var out []*ScreenNotifier
	for li := range built.Doc.Layers {
		var err error
		WalkObjects(built.Doc.Layers[li].Objects, func(o, _ *ObjectDoc) bool {
			raw, has := o.Components[OnScreenComponentName]
			if !has {
				return true
			}
			d, e := decodeOnScreen(o.ID, raw)
			if e != nil {
				err = e
				return false
			}
			bo := built.Objects[o.ID]
			if bo == nil {
				return true
			}
			out = append(out, newScreenNotifier(built, bo, d))
			return true
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (n *ScreenNotifier) worldRect() math2d.Rect {
	w := n.Object.World
	r := n.local
	if r.W <= 0 || r.H <= 0 {
		return math2d.Rect{}
	}
	if w.B == 0 && w.C == 0 {
		x0 := w.A*r.X + w.Tx
		x1 := w.A*(r.X+r.W) + w.Tx
		if x0 > x1 {
			x0, x1 = x1, x0
		}
		y0 := w.D*r.Y + w.Ty
		y1 := w.D*(r.Y+r.H) + w.Ty
		if y0 > y1 {
			y0, y1 = y1, y0
		}
		return math2d.Rect{X: x0, Y: y0, W: x1 - x0, H: y1 - y0}
	}
	p := w.TransformPoint(math2d.V2(r.X, r.Y))
	minX, maxX, minY, maxY := p.X, p.X, p.Y, p.Y
	for _, c := range [3][2]float32{{r.X + r.W, r.Y}, {r.X, r.Y + r.H}, {r.X + r.W, r.Y + r.H}} {
		p = w.TransformPoint(math2d.V2(c[0], c[1]))
		minX, maxX = min(minX, p.X), max(maxX, p.X)
		minY, maxY = min(minY, p.Y), max(maxY, p.Y)
	}
	return math2d.Rect{X: minX, Y: minY, W: maxX - minX, H: maxY - minY}
}

// syncRect recomputes the notifier's watched rectangle from the object's current world transform and stores it in Rect. A rotated or sheared transform is covered by the axis-aligned rectangle holding the local rectangle's transformed corners.
func (n *ScreenNotifier) syncRect() {
	n.Rect = n.worldRect().Bounds()
}

func (n *ScreenNotifier) isCurrentlyOnScreen(views []*tilemap.Camera) bool {
	rect := n.worldRect()
	if rect.Empty() {
		return false
	}
	cameras := 0
	for _, cam := range views {
		if cam == nil {
			continue
		}
		cameras++
		if rect.Overlaps(math2d.FromBounds(cam.VisibleBounds())) {
			return true
		}
	}
	return cameras == 0
}

// notifierView returns the camera view the scene itself shows, its virtual viewport through the scene camera, or nil when the scene has no virtual size.
func (s *BuiltScene) notifierView() *tilemap.Camera {
	if s.Doc == nil {
		return nil
	}
	vw, vh := s.Doc.VirtualWidth, s.Doc.VirtualHeight
	if vw <= 0 || vh <= 0 {
		return nil
	}
	if s.Camera != nil {
		cam := s.Camera
		zoom := cam.EffectiveZoom()
		x, y := clampCamera(cam.X, cam.Y, vw, vh, zoom, cam.Bounds)
		return &tilemap.Camera{X: x, Y: y, Zoom: zoom, Rotation: cam.Rotation, Width: vw, Height: vh}
	}
	return &tilemap.Camera{X: vw / 2, Y: vh / 2, Zoom: 1, Width: vw, Height: vh}
}

// notifierViewsReuse returns the scene's own camera view followed by extra (nil views dropped),
// reusing BuiltScene's scratch camera and slice to avoid per-frame allocations.
func (s *BuiltScene) notifierViewsReuse(extra []*tilemap.Camera) []*tilemap.Camera {
	views := s.notifierViewBuf[:0]
	if s.Doc != nil && s.Doc.VirtualWidth > 0 && s.Doc.VirtualHeight > 0 {
		vw, vh := s.Doc.VirtualWidth, s.Doc.VirtualHeight
		if s.Camera != nil {
			cam := s.Camera
			zoom := cam.EffectiveZoom()
			x, y := clampCamera(cam.X, cam.Y, vw, vh, zoom, cam.Bounds)
			s.notifierCam = tilemap.Camera{X: x, Y: y, Zoom: zoom, Rotation: cam.Rotation, Width: vw, Height: vh}
		} else {
			s.notifierCam = tilemap.Camera{X: vw / 2, Y: vh / 2, Zoom: 1, Width: vw, Height: vh}
		}
		views = append(views, &s.notifierCam)
	}
	for _, v := range extra {
		if v != nil {
			views = append(views, v)
		}
	}
	s.notifierViewBuf = views
	return views
}

// notifierViews returns the scene's own camera view followed by extra (nil views dropped).
func (s *BuiltScene) notifierViews(extra []*tilemap.Camera) []*tilemap.Camera {
	views := make([]*tilemap.Camera, 0, len(extra)+1)
	if v := s.notifierView(); v != nil {
		views = append(views, v)
	}
	for _, v := range extra {
		if v != nil {
			views = append(views, v)
		}
	}
	return views
}

// onScreenPaused reports whether bo is currently paused for kind by its own
// off-screen notifier or by any active off-screen ancestor notifier with Subtree enabled.
func (s *BuiltScene) onScreenPaused(bo *BuiltObject, kind string) bool {
	if s == nil || bo == nil || len(s.notifierByObject) == 0 {
		return false
	}
	var lazyViews []*tilemap.Camera
	lazyViewsComputed := false
	for cur := bo; cur != nil; cur = cur.Parent {
		n := s.notifierByObject[cur]
		if n == nil || !cur.Active() {
			continue
		}
		if cur != bo && !n.Subtree {
			continue
		}
		if !n.pausesKind(kind) {
			continue
		}
		if n.stepped {
			if n.OnScreen() {
				continue
			}
		} else {
			if !lazyViewsComputed {
				lazyViews = s.notifierViews(nil)
				lazyViewsComputed = true
			}
			if n.isCurrentlyOnScreen(lazyViews) {
				continue
			}
		}
		return true
	}
	return false
}
