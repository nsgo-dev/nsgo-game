package project

import (
	"maps"
	"slices"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
)

// Override holds partial game.yaml sections merged over the base File when its feature tag is active (see File.For).
// Only non-nil fields override the base; omitted fields inherit from the base File or earlier overrides in feature order.
type Override struct {
	// Name overrides the game's display name.
	Name *string `yaml:"name,omitempty"`
	// AppVersion overrides the game's release version.
	AppVersion *string `yaml:"appVersion,omitempty"`
	// Window overrides individual fields of the main window configuration.
	Window *WindowOverride `yaml:"window,omitempty"`
	// Runtime overrides process-wide runtime memory settings.
	Runtime *RuntimeOverride `yaml:"runtime,omitempty"`
	// Display overrides individual fields of the virtual display configuration.
	Display *DisplayOverride `yaml:"display,omitempty"`
	// Input overrides individual lists of the input map.
	Input *InputOverride `yaml:"input,omitempty"`
	// Audio overrides master volume, voice budget, buses, concurrency groups, or ducking rules.
	Audio *AudioOverride `yaml:"audio,omitempty"`
	// Physics overrides 2D/3D gravity, solver iterations, collision layers, or LDtk IntGrid rules.
	Physics *PhysicsOverride `yaml:"physics,omitempty"`
	// Autoload overrides the startup main scene, autoload scenes, or autoload resources.
	Autoload *AutoloadOverride `yaml:"autoload,omitempty"`
	// Navigation overrides 3D navigation mesh bake settings or agent types.
	Navigation *NavigationOverride `yaml:"navigation,omitempty"`
	// Tags overrides the gameplay tag registry file.
	Tags *Tags `yaml:"tags,omitempty"`
}

// WindowOverride overrides individual fields of Window; omitted fields keep the base value.
type WindowOverride struct {
	// Title overrides Window.Title.
	Title *string `yaml:"title,omitempty"`
	// Width overrides Window.Width; must be positive when set.
	Width *float32 `yaml:"width,omitempty" schema:"exclusiveMinimum=0"`
	// Height overrides Window.Height; must be positive when set.
	Height *float32 `yaml:"height,omitempty" schema:"exclusiveMinimum=0"`
	// MinWidth overrides Window.MinWidth.
	MinWidth *float32 `yaml:"minWidth,omitempty" schema:"minimum=0"`
	// MinHeight overrides Window.MinHeight.
	MinHeight *float32 `yaml:"minHeight,omitempty" schema:"minimum=0"`
	// MaxWidth overrides Window.MaxWidth.
	MaxWidth *float32 `yaml:"maxWidth,omitempty" schema:"minimum=0"`
	// MaxHeight overrides Window.MaxHeight.
	MaxHeight *float32 `yaml:"maxHeight,omitempty" schema:"minimum=0"`
	// Resizable overrides Window.Resizable.
	Resizable *bool `yaml:"resizable,omitempty"`
	// Fullscreen overrides Window.Fullscreen.
	Fullscreen *bool `yaml:"fullscreen,omitempty"`
	// Appearance overrides Window.Appearance ("light", "dark", or "" to follow the system).
	Appearance *string `yaml:"appearance,omitempty" schema:"enum=light|dark"`
	// TitleBar overrides Window.TitleBar ("hidden" or "system").
	TitleBar *string `yaml:"titleBar,omitempty" schema:"enum=hidden|system"`
}

// RuntimeOverride overrides process-wide runtime settings; omitted fields keep the base value.
type RuntimeOverride struct {
	// Memory overrides or merges Runtime.Memory settings (LimitMB merges per platform key; GCPercent replaces when non-nil).
	Memory *RuntimeMemory `yaml:"memory,omitempty"`
}

// DisplayOverride overrides individual fields of Display; omitted fields keep the base value.
type DisplayOverride struct {
	// Width overrides Display.Width; must be positive when set.
	Width *float32 `yaml:"width,omitempty" schema:"exclusiveMinimum=0"`
	// Height overrides Display.Height; must be positive when set.
	Height *float32 `yaml:"height,omitempty" schema:"exclusiveMinimum=0"`
	// Mode overrides Display.Mode ("fit", "fill", "stretch", or "expand").
	Mode *string `yaml:"mode,omitempty" schema:"enum=fit|fill|stretch|expand"`
	// IntegerScale overrides Display.IntegerScale.
	IntegerScale *bool `yaml:"integerScale,omitempty"`
	// PixelSnap overrides Display.PixelSnap.
	PixelSnap *bool `yaml:"pixelSnap,omitempty"`
	// BarColor overrides Display.BarColor.
	BarColor *string `yaml:"barColor,omitempty"`
}

// InputOverride overrides individual lists of Input; omitted lists keep the base value.
type InputOverride struct {
	// Actions replaces Input.Actions when non-nil.
	Actions []Action `yaml:"actions,omitempty"`
	// Axes replaces Input.Axes when non-nil.
	Axes []Axis `yaml:"axes,omitempty"`
	// MotionAxes replaces Input.MotionAxes when non-nil.
	MotionAxes []MotionAxis `yaml:"motionAxes,omitempty"`
	// GamepadAxes replaces Input.GamepadAxes when non-nil.
	GamepadAxes []GamepadAxis `yaml:"gamepadAxes,omitempty"`
}

// AudioOverride overrides individual fields of Audio; omitted fields keep the base value.
type AudioOverride struct {
	// Master overrides Audio.Master in [0, 1].
	Master *float32 `yaml:"master,omitempty" schema:"minimum=0,maximum=1"`
	// MaxVoices overrides Audio.MaxVoices.
	MaxVoices *int `yaml:"maxVoices,omitempty" schema:"minimum=0"`
	// Buses replaces Audio.Buses when non-nil.
	Buses []Bus `yaml:"buses,omitempty"`
	// Concurrency replaces Audio.Concurrency when non-nil.
	Concurrency []ConcurrencyGroup `yaml:"concurrency,omitempty"`
	// Duck replaces Audio.Duck when non-nil.
	Duck []BusDuck `yaml:"duck,omitempty"`
}

// PhysicsOverride overrides individual fields of Physics; omitted fields keep the base value.
type PhysicsOverride struct {
	// Gravity2D overrides Physics.Gravity2D.
	Gravity2D *Vec2 `yaml:"gravity2D,omitempty,flow"`
	// Gravity3D overrides Physics.Gravity3D.
	Gravity3D *Vec3 `yaml:"gravity3D,omitempty,flow"`
	// SolverIterations2D overrides Physics.SolverIterations2D.
	SolverIterations2D *int `yaml:"solverIterations2D,omitempty" schema:"minimum=0"`
	// SolverIterations3D overrides Physics.SolverIterations3D.
	SolverIterations3D *int `yaml:"solverIterations3D,omitempty" schema:"minimum=0"`
	// Layers replaces Physics.Layers when non-nil.
	Layers []PhysicsLayer `yaml:"layers,omitempty"`
	// LDtkIntGrid replaces Physics.LDtkIntGrid when non-nil.
	LDtkIntGrid []LDtkIntGridRule `yaml:"ldtkIntGrid,omitempty"`
}

// AutoloadOverride overrides individual fields of Autoload; omitted fields keep the base value.
type AutoloadOverride struct {
	// MainScene overrides Autoload.MainScene.
	MainScene *string `yaml:"mainScene,omitempty"`
	// Scenes replaces Autoload.Scenes when non-nil.
	Scenes []Entry `yaml:"scenes,omitempty"`
	// Resources replaces Autoload.Resources when non-nil.
	Resources []Entry `yaml:"resources,omitempty"`
}

// NavigationOverride overrides individual fields of Navigation; omitted fields keep the base value.
type NavigationOverride struct {
	// CellSize overrides Navigation.CellSize.
	CellSize *float32 `yaml:"cellSize,omitempty"`
	// CellHeight overrides Navigation.CellHeight.
	CellHeight *float32 `yaml:"cellHeight,omitempty"`
	// MinRegionArea overrides Navigation.MinRegionArea.
	MinRegionArea *float32 `yaml:"minRegionArea,omitempty"`
	// MaxEdgeLength overrides Navigation.MaxEdgeLength.
	MaxEdgeLength *float32 `yaml:"maxEdgeLength,omitempty"`
	// MaxSimplificationError overrides Navigation.MaxSimplificationError.
	MaxSimplificationError *float32 `yaml:"maxSimplificationError,omitempty"`
	// MaxVertsPerPoly overrides Navigation.MaxVertsPerPoly.
	MaxVertsPerPoly *int `yaml:"maxVertsPerPoly,omitempty"`
	// DetailSampleDistance overrides Navigation.DetailSampleDistance.
	DetailSampleDistance *float32 `yaml:"detailSampleDistance,omitempty"`
	// DetailSampleMaxError overrides Navigation.DetailSampleMaxError.
	DetailSampleMaxError *float32 `yaml:"detailSampleMaxError,omitempty"`
	// Agents replaces Navigation.Agents when non-nil.
	Agents []NavAgent `yaml:"agents,omitempty"`
}

// String returns a pointer to v for optional Override string fields.
func String(v string) *string { return &v }

// Int returns a pointer to v for optional Override int fields.
func Int(v int) *int { return &v }

// For returns a deep copy of f with each matching entry in f.Overrides merged over the base settings in the order features are listed.
// Unknown features in features are ignored; the returned File has Overrides cleared so it represents the resolved view and never mutates f.
func (f *File) For(features []string) *File {
	if f == nil {
		return nil
	}
	out := f.Clone()
	out.Overrides = nil
	if len(f.Overrides) == 0 || len(features) == 0 {
		return out
	}
	for _, feat := range features {
		ov, ok := f.Overrides[feat]
		if !ok {
			continue
		}
		applyOverride(out, &ov)
	}
	return out
}

func applyOverride(dst *File, ov *Override) {
	if ov.Name != nil {
		dst.Name = *ov.Name
	}
	if ov.AppVersion != nil {
		dst.AppVersion = *ov.AppVersion
	}
	if w := ov.Window; w != nil {
		if w.Title != nil {
			dst.Window.Title = *w.Title
		}
		if w.Width != nil {
			dst.Window.Width = *w.Width
		}
		if w.Height != nil {
			dst.Window.Height = *w.Height
		}
		if w.MinWidth != nil {
			dst.Window.MinWidth = *w.MinWidth
		}
		if w.MinHeight != nil {
			dst.Window.MinHeight = *w.MinHeight
		}
		if w.MaxWidth != nil {
			dst.Window.MaxWidth = *w.MaxWidth
		}
		if w.MaxHeight != nil {
			dst.Window.MaxHeight = *w.MaxHeight
		}
		if w.Resizable != nil {
			dst.Window.Resizable = clonePtr(w.Resizable)
		}
		if w.Fullscreen != nil {
			dst.Window.Fullscreen = clonePtr(w.Fullscreen)
		}
		if w.Appearance != nil {
			dst.Window.Appearance = *w.Appearance
		}
		if w.TitleBar != nil {
			dst.Window.TitleBar = *w.TitleBar
		}
	}
	if r := ov.Runtime; r != nil && r.Memory != nil {
		if dst.Runtime == nil {
			dst.Runtime = &Runtime{}
		}
		if dst.Runtime.Memory == nil {
			dst.Runtime.Memory = &RuntimeMemory{}
		}
		if len(r.Memory.LimitMB) > 0 {
			if dst.Runtime.Memory.LimitMB == nil {
				dst.Runtime.Memory.LimitMB = make(map[string]int64, len(r.Memory.LimitMB))
			}
			for plat, mb := range r.Memory.LimitMB {
				dst.Runtime.Memory.LimitMB[plat] = mb
			}
		}
		if r.Memory.GCPercent != nil {
			dst.Runtime.Memory.GCPercent = clonePtr(r.Memory.GCPercent)
		}
	}
	if d := ov.Display; d != nil {
		if dst.Display == nil {
			dst.Display = &Display{}
		}
		if d.Width != nil {
			dst.Display.Width = *d.Width
		}
		if d.Height != nil {
			dst.Display.Height = *d.Height
		}
		if d.Mode != nil {
			dst.Display.Mode = *d.Mode
		}
		if d.IntegerScale != nil {
			dst.Display.IntegerScale = *d.IntegerScale
		}
		if d.PixelSnap != nil {
			dst.Display.PixelSnap = *d.PixelSnap
		}
		if d.BarColor != nil {
			dst.Display.BarColor = *d.BarColor
		}
	}
	if in := ov.Input; in != nil {
		if dst.Input == nil {
			dst.Input = &Input{}
		}
		if in.Actions != nil {
			dst.Input.Actions = cloneActions(in.Actions)
		}
		if in.Axes != nil {
			dst.Input.Axes = slices.Clone(in.Axes)
		}
		if in.MotionAxes != nil {
			dst.Input.MotionAxes = slices.Clone(in.MotionAxes)
		}
		if in.GamepadAxes != nil {
			dst.Input.GamepadAxes = slices.Clone(in.GamepadAxes)
		}
	}
	if a := ov.Audio; a != nil {
		if dst.Audio == nil {
			dst.Audio = &Audio{}
		}
		if a.Master != nil {
			dst.Audio.Master = clonePtr(a.Master)
		}
		if a.MaxVoices != nil {
			dst.Audio.MaxVoices = *a.MaxVoices
		}
		if a.Buses != nil {
			dst.Audio.Buses = cloneBuses(a.Buses)
		}
		if a.Concurrency != nil {
			dst.Audio.Concurrency = cloneConcurrency(a.Concurrency)
		}
		if a.Duck != nil {
			dst.Audio.Duck = slices.Clone(a.Duck)
		}
	}
	if p := ov.Physics; p != nil {
		if dst.Physics == nil {
			dst.Physics = &Physics{}
		}
		if p.Gravity2D != nil {
			dst.Physics.Gravity2D = clonePtr(p.Gravity2D)
		}
		if p.Gravity3D != nil {
			dst.Physics.Gravity3D = clonePtr(p.Gravity3D)
		}
		if p.SolverIterations2D != nil {
			dst.Physics.SolverIterations2D = *p.SolverIterations2D
		}
		if p.SolverIterations3D != nil {
			dst.Physics.SolverIterations3D = *p.SolverIterations3D
		}
		if p.Layers != nil {
			dst.Physics.Layers = slices.Clone(p.Layers)
		}
		if p.LDtkIntGrid != nil {
			dst.Physics.LDtkIntGrid = slices.Clone(p.LDtkIntGrid)
		}
	}
	if al := ov.Autoload; al != nil {
		if dst.Autoload == nil {
			dst.Autoload = &Autoload{}
		}
		if al.MainScene != nil {
			dst.Autoload.MainScene = *al.MainScene
		}
		if al.Scenes != nil {
			dst.Autoload.Scenes = slices.Clone(al.Scenes)
		}
		if al.Resources != nil {
			dst.Autoload.Resources = slices.Clone(al.Resources)
		}
	}
	if n := ov.Navigation; n != nil {
		if dst.Navigation == nil {
			dst.Navigation = &Navigation{}
		}
		if n.CellSize != nil {
			dst.Navigation.CellSize = *n.CellSize
		}
		if n.CellHeight != nil {
			dst.Navigation.CellHeight = *n.CellHeight
		}
		if n.MinRegionArea != nil {
			dst.Navigation.MinRegionArea = *n.MinRegionArea
		}
		if n.MaxEdgeLength != nil {
			dst.Navigation.MaxEdgeLength = *n.MaxEdgeLength
		}
		if n.MaxSimplificationError != nil {
			dst.Navigation.MaxSimplificationError = *n.MaxSimplificationError
		}
		if n.MaxVertsPerPoly != nil {
			dst.Navigation.MaxVertsPerPoly = *n.MaxVertsPerPoly
		}
		if n.DetailSampleDistance != nil {
			dst.Navigation.DetailSampleDistance = *n.DetailSampleDistance
		}
		if n.DetailSampleMaxError != nil {
			dst.Navigation.DetailSampleMaxError = *n.DetailSampleMaxError
		}
		if n.Agents != nil {
			dst.Navigation.Agents = slices.Clone(n.Agents)
		}
	}
	if ov.Tags != nil {
		t := *ov.Tags
		dst.Tags = &t
	}
}

// OverrideFeaturesForField returns the sorted feature names in f.Overrides that set fieldPath (for example "display.mode", "window.width", or "audio.buses").
func (f *File) OverrideFeaturesForField(fieldPath string) []string {
	if f == nil || len(f.Overrides) == 0 || fieldPath == "" {
		return nil
	}
	var out []string
	for _, feat := range slices.Sorted(maps.Keys(f.Overrides)) {
		ov := f.Overrides[feat]
		if overrideSetsField(&ov, fieldPath) {
			out = append(out, feat)
		}
	}
	return out
}

// ResolveFieldSource returns the winning feature name from features whose override sets fieldPath, or "" when fieldPath comes from the base game.yaml.
func (f *File) ResolveFieldSource(fieldPath string, features []string) string {
	if f == nil || len(f.Overrides) == 0 || fieldPath == "" {
		return ""
	}
	source := ""
	for _, feat := range features {
		ov, ok := f.Overrides[feat]
		if !ok {
			continue
		}
		if overrideSetsField(&ov, fieldPath) {
			source = feat
		}
	}
	return source
}

func overrideSetsField(ov *Override, fieldPath string) bool {
	if ov == nil {
		return false
	}
	switch fieldPath {
	case "name":
		return ov.Name != nil
	case "appVersion":
		return ov.AppVersion != nil
	case "window.title":
		return ov.Window != nil && ov.Window.Title != nil
	case "window.width":
		return ov.Window != nil && ov.Window.Width != nil
	case "window.height":
		return ov.Window != nil && ov.Window.Height != nil
	case "window.size":
		return ov.Window != nil && (ov.Window.Width != nil || ov.Window.Height != nil)
	case "window.minWidth":
		return ov.Window != nil && ov.Window.MinWidth != nil
	case "window.minHeight":
		return ov.Window != nil && ov.Window.MinHeight != nil
	case "window.maxWidth":
		return ov.Window != nil && ov.Window.MaxWidth != nil
	case "window.maxHeight":
		return ov.Window != nil && ov.Window.MaxHeight != nil
	case "window.resizable":
		return ov.Window != nil && ov.Window.Resizable != nil
	case "window.fullscreen":
		return ov.Window != nil && ov.Window.Fullscreen != nil
	case "window.appearance":
		return ov.Window != nil && ov.Window.Appearance != nil
	case "window.titleBar":
		return ov.Window != nil && ov.Window.TitleBar != nil
	case "runtime.memory.limitMB":
		return ov.Runtime != nil && ov.Runtime.Memory != nil && len(ov.Runtime.Memory.LimitMB) > 0
	case "runtime.memory.gcPercent":
		return ov.Runtime != nil && ov.Runtime.Memory != nil && ov.Runtime.Memory.GCPercent != nil
	case "display.width":
		return ov.Display != nil && ov.Display.Width != nil
	case "display.height":
		return ov.Display != nil && ov.Display.Height != nil
	case "display.size":
		return ov.Display != nil && (ov.Display.Width != nil || ov.Display.Height != nil)
	case "display.mode":
		return ov.Display != nil && ov.Display.Mode != nil
	case "display.integerScale":
		return ov.Display != nil && ov.Display.IntegerScale != nil
	case "display.pixelSnap":
		return ov.Display != nil && ov.Display.PixelSnap != nil
	case "display.barColor":
		return ov.Display != nil && ov.Display.BarColor != nil
	case "input.actions":
		return ov.Input != nil && ov.Input.Actions != nil
	case "input.axes":
		return ov.Input != nil && ov.Input.Axes != nil
	case "input.motionAxes":
		return ov.Input != nil && ov.Input.MotionAxes != nil
	case "input.gamepadAxes":
		return ov.Input != nil && ov.Input.GamepadAxes != nil
	case "audio.master":
		return ov.Audio != nil && ov.Audio.Master != nil
	case "audio.maxVoices":
		return ov.Audio != nil && ov.Audio.MaxVoices != nil
	case "audio.buses":
		return ov.Audio != nil && ov.Audio.Buses != nil
	case "audio.concurrency":
		return ov.Audio != nil && ov.Audio.Concurrency != nil
	case "audio.duck":
		return ov.Audio != nil && ov.Audio.Duck != nil
	case "physics.gravity2D":
		return ov.Physics != nil && ov.Physics.Gravity2D != nil
	case "physics.gravity3D":
		return ov.Physics != nil && ov.Physics.Gravity3D != nil
	case "physics.solverIterations2D":
		return ov.Physics != nil && ov.Physics.SolverIterations2D != nil
	case "physics.solverIterations3D":
		return ov.Physics != nil && ov.Physics.SolverIterations3D != nil
	case "physics.layers":
		return ov.Physics != nil && ov.Physics.Layers != nil
	case "physics.ldtkIntGrid":
		return ov.Physics != nil && ov.Physics.LDtkIntGrid != nil
	case "autoload.mainScene":
		return ov.Autoload != nil && ov.Autoload.MainScene != nil
	case "autoload.scenes":
		return ov.Autoload != nil && ov.Autoload.Scenes != nil
	case "autoload.resources":
		return ov.Autoload != nil && ov.Autoload.Resources != nil
	case "navigation.cellSize":
		return ov.Navigation != nil && ov.Navigation.CellSize != nil
	case "navigation.cellHeight":
		return ov.Navigation != nil && ov.Navigation.CellHeight != nil
	case "navigation.minRegionArea":
		return ov.Navigation != nil && ov.Navigation.MinRegionArea != nil
	case "navigation.maxEdgeLength":
		return ov.Navigation != nil && ov.Navigation.MaxEdgeLength != nil
	case "navigation.maxSimplificationError":
		return ov.Navigation != nil && ov.Navigation.MaxSimplificationError != nil
	case "navigation.maxVertsPerPoly":
		return ov.Navigation != nil && ov.Navigation.MaxVertsPerPoly != nil
	case "navigation.detailSampleDistance":
		return ov.Navigation != nil && ov.Navigation.DetailSampleDistance != nil
	case "navigation.detailSampleMaxError":
		return ov.Navigation != nil && ov.Navigation.DetailSampleMaxError != nil
	case "navigation.agents":
		return ov.Navigation != nil && ov.Navigation.Agents != nil
	case "tags.file":
		return ov.Tags != nil
	default:
		return false
	}
}

func validateOverrides(f *File) error {
	if len(f.Overrides) == 0 {
		return nil
	}
	for _, feat := range slices.Sorted(maps.Keys(f.Overrides)) {
		prefix := "overrides." + feat
		if feat == "" || !IsKnownFeature(f, feat) {
			return loaderr.Errorf(prefix, "use a built-in platform/build feature (such as mobile, desktop, web, debug, release) or declare the feature on an export preset", "project: override feature %q is not a built-in feature or declared on any export preset", feat)
		}
		merged := f.For([]string{feat})
		if err := Validate(merged); err != nil {
			return prefixOverrideError(prefix, feat, err)
		}
	}
	// Also verify every preset's combined feature chain merges into a valid File.
	if f.Export != nil {
		for _, p := range f.Export.Presets {
			targets := p.Targets
			if len(targets) == 0 {
				targets = []string{p.Platform}
			}
			for _, target := range targets {
				feats := p.EffectiveFeatures(target, true)
				if err := Validate(f.For(feats)); err != nil {
					return prefixOverrideError("overrides", p.EffectiveName(), err)
				}
			}
		}
	}
	return nil
}

func prefixOverrideError(prefix, label string, err error) error {
	if le, ok := loaderr.As(err); ok {
		field := prefix
		if le.Field != "" {
			field = prefix + "." + le.Field
		}
		problem := le.Problem
		if problem == "" && le.Err != nil {
			problem = le.Err.Error()
		}
		return loaderr.Errorf(field, le.Fix, "project: override %q: %s", label, problem)
	}
	return loaderr.Errorf(prefix, "check the overridden fields under "+prefix, "project: override %q: %w", label, err)
}

func cloneOverrides(m map[string]Override) map[string]Override {
	if m == nil {
		return nil
	}
	out := make(map[string]Override, len(m))
	for k, ov := range m {
		c := Override{
			Name:       clonePtr(ov.Name),
			AppVersion: clonePtr(ov.AppVersion),
		}
		if ov.Window != nil {
			c.Window = &WindowOverride{
				Title:      clonePtr(ov.Window.Title),
				Width:      clonePtr(ov.Window.Width),
				Height:     clonePtr(ov.Window.Height),
				MinWidth:   clonePtr(ov.Window.MinWidth),
				MinHeight:  clonePtr(ov.Window.MinHeight),
				MaxWidth:   clonePtr(ov.Window.MaxWidth),
				MaxHeight:  clonePtr(ov.Window.MaxHeight),
				Resizable:  clonePtr(ov.Window.Resizable),
				Fullscreen: clonePtr(ov.Window.Fullscreen),
				Appearance: clonePtr(ov.Window.Appearance),
				TitleBar:   clonePtr(ov.Window.TitleBar),
			}
		}
		if ov.Runtime != nil {
			c.Runtime = &RuntimeOverride{}
			if ov.Runtime.Memory != nil {
				c.Runtime.Memory = &RuntimeMemory{
					LimitMB:   maps.Clone(ov.Runtime.Memory.LimitMB),
					GCPercent: clonePtr(ov.Runtime.Memory.GCPercent),
				}
			}
		}
		if ov.Display != nil {
			c.Display = &DisplayOverride{
				Width:        clonePtr(ov.Display.Width),
				Height:       clonePtr(ov.Display.Height),
				Mode:         clonePtr(ov.Display.Mode),
				IntegerScale: clonePtr(ov.Display.IntegerScale),
				PixelSnap:    clonePtr(ov.Display.PixelSnap),
				BarColor:     clonePtr(ov.Display.BarColor),
			}
		}
		if ov.Input != nil {
			c.Input = &InputOverride{
				Actions:     cloneActions(ov.Input.Actions),
				Axes:        slices.Clone(ov.Input.Axes),
				MotionAxes:  slices.Clone(ov.Input.MotionAxes),
				GamepadAxes: slices.Clone(ov.Input.GamepadAxes),
			}
		}
		if ov.Audio != nil {
			c.Audio = &AudioOverride{
				Master:      clonePtr(ov.Audio.Master),
				MaxVoices:   clonePtr(ov.Audio.MaxVoices),
				Buses:       cloneBuses(ov.Audio.Buses),
				Concurrency: cloneConcurrency(ov.Audio.Concurrency),
				Duck:        slices.Clone(ov.Audio.Duck),
			}
		}
		if ov.Physics != nil {
			c.Physics = &PhysicsOverride{
				Gravity2D:          clonePtr(ov.Physics.Gravity2D),
				Gravity3D:          clonePtr(ov.Physics.Gravity3D),
				SolverIterations2D: clonePtr(ov.Physics.SolverIterations2D),
				SolverIterations3D: clonePtr(ov.Physics.SolverIterations3D),
				Layers:             slices.Clone(ov.Physics.Layers),
				LDtkIntGrid:        slices.Clone(ov.Physics.LDtkIntGrid),
			}
		}
		if ov.Autoload != nil {
			c.Autoload = &AutoloadOverride{
				MainScene: clonePtr(ov.Autoload.MainScene),
				Scenes:    slices.Clone(ov.Autoload.Scenes),
				Resources: slices.Clone(ov.Autoload.Resources),
			}
		}
		if ov.Navigation != nil {
			c.Navigation = &NavigationOverride{
				CellSize:               clonePtr(ov.Navigation.CellSize),
				CellHeight:             clonePtr(ov.Navigation.CellHeight),
				MinRegionArea:          clonePtr(ov.Navigation.MinRegionArea),
				MaxEdgeLength:          clonePtr(ov.Navigation.MaxEdgeLength),
				MaxSimplificationError: clonePtr(ov.Navigation.MaxSimplificationError),
				MaxVertsPerPoly:        clonePtr(ov.Navigation.MaxVertsPerPoly),
				DetailSampleDistance:   clonePtr(ov.Navigation.DetailSampleDistance),
				DetailSampleMaxError:   clonePtr(ov.Navigation.DetailSampleMaxError),
				Agents:                 slices.Clone(ov.Navigation.Agents),
			}
		}
		if ov.Tags != nil {
			t := *ov.Tags
			c.Tags = &t
		}
		out[k] = c
	}
	return out
}

func cloneActions(actions []Action) []Action {
	if actions == nil {
		return nil
	}
	out := make([]Action, len(actions))
	for i, a := range actions {
		out[i] = Action{Name: a.Name, Assist: clonePtr(a.Assist)}
		if a.Bindings != nil {
			out[i].Bindings = make([]Binding, len(a.Bindings))
			for j, b := range a.Bindings {
				b.Region = clonePtr(b.Region)
				out[i].Bindings[j] = b
			}
		}
	}
	return out
}

func cloneBuses(buses []Bus) []Bus {
	if buses == nil {
		return nil
	}
	out := make([]Bus, len(buses))
	for i, b := range buses {
		nb := Bus{Name: b.Name, Volume: clonePtr(b.Volume)}
		if b.Effects != nil {
			nb.Effects = make([]Effect, len(b.Effects))
			for j, e := range b.Effects {
				nb.Effects[j] = Effect{
					LowPass:     clonePtr(e.LowPass),
					HighPass:    clonePtr(e.HighPass),
					Delay:       clonePtr(e.Delay),
					Reverb:      clonePtr(e.Reverb),
					Convolution: clonePtr(e.Convolution),
					Gain:        clonePtr(e.Gain),
					Bitcrush:    clonePtr(e.Bitcrush),
					BandPass:    clonePtr(e.BandPass),
					Notch:       clonePtr(e.Notch),
					PeakingEQ:   clonePtr(e.PeakingEQ),
					LowShelf:    clonePtr(e.LowShelf),
					HighShelf:   clonePtr(e.HighShelf),
					EQ:          cloneEQ(e.EQ),
					Compressor:  clonePtr(e.Compressor),
					Limiter:     clonePtr(e.Limiter),
					Distortion:  clonePtr(e.Distortion),
					Chorus:      clonePtr(e.Chorus),
					Phaser:      clonePtr(e.Phaser),
					PitchShift:  clonePtr(e.PitchShift),
					Panner:      clonePtr(e.Panner),
					StereoWidth: clonePtr(e.StereoWidth),
					Custom:      cloneCustomEffect(e.Custom),
				}
			}
		}
		out[i] = nb
	}
	return out
}

func cloneConcurrency(groups []ConcurrencyGroup) []ConcurrencyGroup {
	if groups == nil {
		return nil
	}
	out := make([]ConcurrencyGroup, len(groups))
	for i, cg := range groups {
		cg.Duck = clonePtr(cg.Duck)
		out[i] = cg
	}
	return out
}
