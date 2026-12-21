package gameplugin

import (
	"errors"
	"fmt"
	"maps"
	"reflect"
	rtdebug "runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/entities"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modsurface"
	"github.com/nsgo-dev/nsgo-game/pkg/pixelfx"
	"github.com/nsgo-dev/nsgo-game/pkg/resource"
	"github.com/nsgo-dev/nsgo-game/pkg/sceneformat"
	"github.com/nsgo-dev/nsgo-game/pkg/sound"
)

// APIVersion is the runtime plugin API contract version supported by this engine build.
// It is bumped only on breaking changes to the plugin contract. Every [Plugin] must set API to APIVersion.
const APIVersion = 1

var (
	// ErrNilHost reports a nil *Host passed to Install or a Host method.
	ErrNilHost = errors.New("gameplugin: nil host")
	// ErrNilWorld reports a nil *entities.World passed to Host.OnWorld.
	ErrNilWorld = errors.New("gameplugin: nil world")
	// ErrInvalidPlugin reports a Plugin with an invalid name, module path, or malformed contribution.
	ErrInvalidPlugin = errors.New("gameplugin: invalid plugin")
	// ErrAPIMismatch reports a Plugin whose API does not equal APIVersion.
	ErrAPIMismatch = errors.New("gameplugin: unsupported API version")
	// ErrDuplicatePlugin reports installing a plugin whose Name is already installed on the Host or repeated in the same Install call.
	ErrDuplicatePlugin = errors.New("gameplugin: duplicate plugin")
	// ErrConflict reports a contribution whose name, pattern, or effect ID collides with an existing entry or another plugin in the same Install call.
	ErrConflict = errors.New("gameplugin: contribution conflict")
)

// Stage identifies one of the four standard scheduler stages that a plugin system can attach to without knowing the game's own system names.
//
// [Install] adds anchor systems for the four stages once per [entities.Scheduler] in the order [StageInput] -> [StageUpdate] -> [StagePhysics] -> [StageLate]. A [System] with Stage set is constrained with entities.After(stage.Start()) and entities.Before(stage.End()).
type Stage string

const (
	// StageInput runs first on each fixed step, for reading input and translating player intent.
	StageInput Stage = "input"
	// StageUpdate runs after StageInput, for general gameplay systems.
	StageUpdate Stage = "update"
	// StagePhysics runs after StageUpdate, for physics, movement, and collision resolution.
	StagePhysics Stage = "physics"
	// StageLate runs last, after StagePhysics, for camera follow, transform synchronization, and cleanup.
	StageLate Stage = "late"
)

var standardStages = []Stage{StageInput, StageUpdate, StagePhysics, StageLate}

// Stages returns the four standard scheduler stages in execution order.
func Stages() []Stage {
	return slices.Clone(standardStages)
}

// Valid reports whether s is one of the four standard stages.
func (s Stage) Valid() bool {
	switch s {
	case StageInput, StageUpdate, StagePhysics, StageLate:
		return true
	default:
		return false
	}
}

// String returns the stage's name.
func (s Stage) String() string {
	return string(s)
}

// Start returns the scheduler anchor system name marking the start of s, or empty if s is not a valid stage.
func (s Stage) Start() string {
	if !s.Valid() {
		return ""
	}
	return "plugin.stage." + string(s) + ".start"
}

// End returns the scheduler anchor system name marking the end of s, or empty if s is not a valid stage.
func (s Stage) End() string {
	if !s.Valid() {
		return ""
	}
	return "plugin.stage." + string(s) + ".end"
}

func isReservedStageAnchor(name string) bool {
	for _, st := range standardStages {
		if name == st.Start() || name == st.End() {
			return true
		}
	}
	return false
}

func noopSystem(*entities.World, time.Duration) {}

// EnsureStages registers the standard stage anchor systems ([StageInput], [StageUpdate], [StagePhysics], [StageLate]) on s if they are not already present. It is safe to call repeatedly on the same scheduler.
func EnsureStages(s *entities.Scheduler) error {
	if s == nil {
		return errors.New("gameplugin: nil scheduler")
	}
	var prevEnd string
	for _, st := range standardStages {
		start := st.Start()
		end := st.End()
		if !s.HasSystem(start) {
			var opts []entities.SystemOption
			if prevEnd != "" {
				opts = append(opts, entities.After(prevEnd))
			}
			if err := s.AddSystem(start, noopSystem, opts...); err != nil {
				return fmt.Errorf("gameplugin: register stage anchor %q: %w", start, err)
			}
		}
		if !s.HasSystem(end) {
			if err := s.AddSystem(end, noopSystem, entities.After(start)); err != nil {
				return fmt.Errorf("gameplugin: register stage anchor %q: %w", end, err)
			}
		}
		prevEnd = end
	}
	return nil
}

// System describes one ECS update system a [Plugin] registers on [Host.Scheduler].
type System struct {
	// Name uniquely identifies the system within the scheduler.
	Name string
	// Stage optionally places the system inside one of the four standard stages ([StageInput], [StageUpdate], [StagePhysics], [StageLate]). Leave empty to constrain only via Before and After.
	Stage Stage
	// Before lists system names this system must run before.
	Before []string
	// After lists system names this system must run after.
	After []string
	// Fn is the update function run on each Scheduler.Step.
	Fn func(w *entities.World, dt time.Duration)
}

// ConsoleCommand describes one developer console command a [Plugin] registers on [Host.Console].
type ConsoleCommand struct {
	// Name is the command token typed in the console (non-empty, without spaces or control characters).
	Name string
	// Help is the one-line usage description shown by the console's help command.
	Help string
	// Fn executes the command with its tokenized arguments and returns output text.
	Fn func(args []string) (string, error)
}

// Plugin describes a runtime Go plugin's identity and declarative contributions.
//
// There is deliberately no Version field: a plugin's version is its Go module version resolved by the game project's go.mod and read by [Install] from runtime/debug.ReadBuildInfo.
type Plugin struct {
	// Name uniquely identifies the plugin using the same rule as plugin.yaml's name (1 to 64 lower-case ASCII letters, digits and '-', starting with a letter or digit).
	Name string
	// Module is the plugin's Go module path, matching go.mod and plugin.yaml when set. Install reads its version from runtime/debug.ReadBuildInfo.
	Module string
	// API must equal [APIVersion].
	API int
	// Components declares scene component types (including optional Spawn factories) merged into Host.Components in slice order.
	Components []sceneformat.ComponentType
	// Systems declares ECS scheduler systems added to Host.Scheduler in slice order.
	Systems []System
	// Codecs registers snapshot codecs on every entities.World passed to Host.OnWorld.
	Codecs func(*entities.World) error
	// PixelFX declares procedural pixel effects registered in the process-global pixelfx registry in sorted ID order, once per process per owning plugin.
	PixelFX map[string]*pixelfx.Effect
	// RowTypes maps data-table file patterns to typed Go row schemas registered on Host.DataTables in sorted pattern order.
	RowTypes map[string]*datatable.RowType
	// Console declares developer console commands registered on Host.Console in slice order.
	Console []ConsoleCommand
	// ResourceKinds declares custom resource kinds registered in the process-global resource registry via resource.RegisterKind in slice order, once per process per owning plugin.
	ResourceKinds []resource.KindSpec
	// BusEffects declares custom sound bus effects registered in the process-global sound registry via sound.RegisterEffect in sorted name order, once per process per owning plugin.
	BusEffects map[string]sound.EffectFactory
	// ModCapabilities declares host-defined dotted modding capabilities merged into Host.ModSurface in slice order.
	ModCapabilities []modsurface.HostCapability
	// ModModules declares host TSX modules merged into Host.ModSurface in slice order.
	ModModules []modsurface.ModModule
	// ModEvents declares modding event specs merged into Host.ModSurface in slice order.
	ModEvents []modsurface.EventSpec
	// ModPrefabs declares modding prefab specs merged into Host.ModSurface in slice order.
	ModPrefabs []modsurface.PrefabSpec
	// ModState declares modding state key specs merged into Host.ModSurface in slice order.
	ModState []modsurface.StateKeySpec
	// Install is an optional escape hatch called last after all declarative contributions have been validated and registered.
	Install func(*Host) error
}

// Installed describes a plugin that has been installed on a [Host].
type Installed struct {
	// Name is the plugin's unique short identifier.
	Name string
	// Module is the plugin's Go module path, if declared.
	Module string
	// Version is the Go module version from runtime/debug.ReadBuildInfo, "(devel)" for a local build or replace directive without a version, or empty when Module is empty or absent from build info.
	Version string
}

type codecEntry struct {
	plugin string
	fn     func(*entities.World) error
}

// Console is the developer console [Host.Console] registers plugin commands on. *gamedebug.Console implements it in both debug and release builds; taking an interface keeps this runtime package from linking pkg/tooling/gamedebug.
type Console interface {
	// RegisterCommand adds or replaces the command name.
	RegisterCommand(name, help string, fn func(args []string) (string, error))
	// HasCommand reports whether name is already a registered or built-in command.
	HasCommand(name string) bool
}

// ModSurface is the modding surface [Host.ModSurface] merges plugin modding contributions into.
// *modding.Surface implements it; taking an interface keeps this runtime package from linking pkg/modding and its TSX and network stack in games that do not use modding.
type ModSurface interface {
	// ModSurfaceNames returns the capability, module, event, prefab, and state key names already declared on the surface, with modules limited to those that already have a live binding.
	ModSurfaceNames() modsurface.Names
	// StageModContributions validates merging c into the surface without mutating it and returns a commit function that applies the merge deterministically.
	StageModContributions(c modsurface.Contributions) (commit func(), err error)
}

// Host holds the runtime registries that [Install] wires plugins into. Any nil registry field skips that kind of contribution.
type Host struct {
	// Components receives plugin scene component types (including ComponentType.Spawn) when non-nil.
	Components *sceneformat.ComponentRegistry
	// Scheduler receives standard stage anchors and plugin systems when non-nil.
	Scheduler *entities.Scheduler
	// DataTables receives plugin data-table row types when non-nil.
	DataTables *datatable.Registry
	// Console receives plugin console commands when non-nil.
	Console Console
	// ModSurface receives plugin modding capabilities, host modules, events, prefabs, and state keys when non-nil.
	ModSurface ModSurface

	installed    []Installed
	installedSet map[string]struct{}
	codecs       []codecEntry
}

// Plugins returns the plugins installed on h in installation order.
func (h *Host) Plugins() []Installed {
	if h == nil || len(h.installed) == 0 {
		return nil
	}
	return slices.Clone(h.installed)
}

// Has reports whether a plugin named name has been installed on h.
func (h *Host) Has(name string) bool {
	if h == nil || name == "" {
		return false
	}
	_, ok := h.installedSet[name]
	return ok
}

// OnWorld runs the [Plugin.Codecs] callback of every installed plugin on w, in installation order.
func (h *Host) OnWorld(w *entities.World) error {
	if h == nil {
		return ErrNilHost
	}
	if w == nil {
		return ErrNilWorld
	}
	for _, entry := range h.codecs {
		if err := entry.fn(w); err != nil {
			return fmt.Errorf("plugin %q: register codecs: %w", entry.plugin, err)
		}
	}
	return nil
}

// ModuleVersion returns the resolved Go module version of modulePath from runtime/debug.ReadBuildInfo, "(devel)" for a local build or replace directive without a version, or empty when modulePath is empty or not present in build info.
func ModuleVersion(modulePath string) string {
	if modulePath == "" {
		return ""
	}
	bi, ok := rtdebug.ReadBuildInfo()
	if !ok {
		return ""
	}
	return moduleVersionFromBuildInfo(bi, modulePath)
}

func moduleVersionFromBuildInfo(bi *rtdebug.BuildInfo, modulePath string) string {
	if bi == nil || modulePath == "" {
		return ""
	}
	if bi.Main.Path == modulePath {
		return resolveModuleVersion(&bi.Main)
	}
	for _, dep := range bi.Deps {
		if dep != nil && dep.Path == modulePath {
			return resolveModuleVersion(dep)
		}
	}
	return ""
}

func resolveModuleVersion(m *rtdebug.Module) string {
	if m == nil {
		return ""
	}
	if m.Replace != nil {
		if m.Replace.Version != "" {
			return m.Replace.Version
		}
		return "(devel)"
	}
	return m.Version
}

type pluginOwner struct {
	name   string
	module string
}

var (
	globalRegMu        sync.Mutex
	pixelfxOwners      = map[string]pluginOwner{}
	resourceKindOwners = map[resource.Kind]pluginOwner{}
	busEffectOwners    = map[string]pluginOwner{}
)

type pixelFXItem struct {
	id         string
	effect     *pixelfx.Effect
	owner      pluginOwner
	pluginName string
	skip       bool
}

type resourceKindItem struct {
	spec       resource.KindSpec
	owner      pluginOwner
	pluginName string
	skip       bool
}

type busEffectItem struct {
	name       string
	factory    sound.EffectFactory
	owner      pluginOwner
	pluginName string
	skip       bool
}

type modModuleRef struct {
	pluginName   string
	modName      string
	capability   string
	capabilities []string
}

func isNilModSurface(ms ModSurface) bool {
	if ms == nil {
		return true
	}
	v := reflect.ValueOf(ms)
	return v.Kind() == reflect.Pointer && v.IsNil()
}

func stringSet(items []string) map[string]struct{} {
	if len(items) == 0 {
		return nil
	}
	set := make(map[string]struct{}, len(items))
	for _, item := range items {
		set[item] = struct{}{}
	}
	return set
}

// Install validates every plugin in ps against h and the process-global pixelfx, resource and sound registries before registering anything, then installs their contributions in deterministic order (plugins in argument order, slice fields in declaration order, maps by sorted key) and runs each plugin's Install escape hatch last.
func Install(h *Host, ps ...Plugin) error {
	if h == nil {
		return ErrNilHost
	}
	if len(ps) == 0 {
		return nil
	}

	batchPlugins := make(map[string]struct{}, len(ps))
	tempComps := sceneformat.NewComponentRegistry()
	compOwners := make(map[string]string)
	batchSystems := make(map[string]string)
	tempDT := datatable.NewRegistry()
	dtOwners := make(map[string]string)
	batchConsole := make(map[string]string)
	batchPixelFX := make(map[string]string)
	batchResourceKinds := make(map[resource.Kind]string)
	batchBusEffects := make(map[string]string)
	batchModCaps := make(map[string]string)
	batchModModules := make(map[string]string)
	batchModEvents := make(map[string]string)
	batchModPrefabs := make(map[string]string)
	batchModState := make(map[string]string)
	var pixelFXPlan []pixelFXItem
	var resourceKindPlan []resourceKindItem
	var busEffectPlan []busEffectItem
	var modPlan modsurface.Contributions
	var modModuleRefs []modModuleRef
	var commitModSurface func()

	hasModSurface := !isNilModSurface(h.ModSurface)
	var existingModCaps, existingModModules, existingModEvents, existingModPrefabs, existingModState map[string]struct{}
	if hasModSurface {
		names := h.ModSurface.ModSurfaceNames()
		existingModCaps = stringSet(names.HostCapabilities)
		existingModModules = stringSet(names.Modules)
		existingModEvents = stringSet(names.Events)
		existingModPrefabs = stringSet(names.Prefabs)
		existingModState = stringSet(names.State)
	}

	// Phase 1: pre-flight validation of all plugins and non-global contributions.
	for _, p := range ps {
		if err := manifest.ValidateName(p.Name); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidPlugin, err)
		}
		if p.Module != "" {
			if err := manifest.ValidateModulePath(p.Module); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
		}
		if p.API != APIVersion {
			return fmt.Errorf("plugin %q: %w: got %d, want %d", p.Name, ErrAPIMismatch, p.API, APIVersion)
		}
		if h.Has(p.Name) {
			return fmt.Errorf("plugin %q: %w: already installed on host", p.Name, ErrDuplicatePlugin)
		}
		if _, dup := batchPlugins[p.Name]; dup {
			return fmt.Errorf("plugin %q: %w: listed twice in Install", p.Name, ErrDuplicatePlugin)
		}
		batchPlugins[p.Name] = struct{}{}

		// Components (slice order)
		for _, ct := range p.Components {
			if ct.Name == "" {
				return fmt.Errorf("plugin %q: %w: component type has an empty name", p.Name, ErrInvalidPlugin)
			}
			if prev, dup := compOwners[ct.Name]; dup {
				return fmt.Errorf("plugin %q: %w: component %q already declared by plugin %q", p.Name, ErrConflict, ct.Name, prev)
			}
			if h.Components != nil {
				if _, exists := h.Components.Lookup(ct.Name); exists {
					return fmt.Errorf("plugin %q: %w: component %q is already registered on host", p.Name, ErrConflict, ct.Name)
				}
			}
			if err := tempComps.Register(ct); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			compOwners[ct.Name] = p.Name
		}

		// Systems (slice order)
		for _, sys := range p.Systems {
			if sys.Name == "" {
				return fmt.Errorf("plugin %q: %w: system has an empty name", p.Name, ErrInvalidPlugin)
			}
			if isReservedStageAnchor(sys.Name) {
				return fmt.Errorf("plugin %q: %w: system %q uses a reserved stage anchor name", p.Name, ErrConflict, sys.Name)
			}
			if sys.Fn == nil {
				return fmt.Errorf("plugin %q: %w: system %q has a nil update function", p.Name, ErrInvalidPlugin, sys.Name)
			}
			if sys.Stage != "" && !sys.Stage.Valid() {
				return fmt.Errorf("plugin %q: %w: system %q has unknown stage %q", p.Name, ErrInvalidPlugin, sys.Name, sys.Stage)
			}
			for _, target := range sys.Before {
				if target == "" {
					return fmt.Errorf("plugin %q: %w: system %q has an empty Before target", p.Name, ErrInvalidPlugin, sys.Name)
				}
				if target == sys.Name {
					return fmt.Errorf("plugin %q: %w: system %q cannot run before itself", p.Name, ErrInvalidPlugin, sys.Name)
				}
			}
			for _, target := range sys.After {
				if target == "" {
					return fmt.Errorf("plugin %q: %w: system %q has an empty After target", p.Name, ErrInvalidPlugin, sys.Name)
				}
				if target == sys.Name {
					return fmt.Errorf("plugin %q: %w: system %q cannot run after itself", p.Name, ErrInvalidPlugin, sys.Name)
				}
			}
			if prev, dup := batchSystems[sys.Name]; dup {
				return fmt.Errorf("plugin %q: %w: system %q already declared by plugin %q", p.Name, ErrConflict, sys.Name, prev)
			}
			if h.Scheduler != nil && h.Scheduler.HasSystem(sys.Name) {
				return fmt.Errorf("plugin %q: %w: system %q is already registered on scheduler", p.Name, ErrConflict, sys.Name)
			}
			batchSystems[sys.Name] = p.Name
		}

		// PixelFX (sorted key order)
		owner := pluginOwner{name: p.Name, module: p.Module}
		for _, id := range slices.Sorted(maps.Keys(p.PixelFX)) {
			fx := p.PixelFX[id]
			if err := validatePixelFXID(id); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if fx == nil {
				return fmt.Errorf("plugin %q: %w: pixelfx effect %q is nil", p.Name, ErrInvalidPlugin, id)
			}
			if prev, dup := batchPixelFX[id]; dup {
				return fmt.Errorf("plugin %q: %w: pixelfx effect %q already declared by plugin %q", p.Name, ErrConflict, id, prev)
			}
			batchPixelFX[id] = p.Name
			pixelFXPlan = append(pixelFXPlan, pixelFXItem{
				id:         id,
				effect:     fx,
				owner:      owner,
				pluginName: p.Name,
			})
		}

		// RowTypes (sorted key order)
		for _, pattern := range slices.Sorted(maps.Keys(p.RowTypes)) {
			rt := p.RowTypes[pattern]
			if rt == nil {
				return fmt.Errorf("plugin %q: %w: row type for pattern %q is nil", p.Name, ErrInvalidPlugin, pattern)
			}
			if _, dup := tempDT.Lookup(pattern); dup {
				return fmt.Errorf("plugin %q: %w: data table pattern %q already declared by plugin %q", p.Name, ErrConflict, pattern, dtOwners[patternKey(pattern)])
			}
			if h.DataTables != nil {
				if _, exists := h.DataTables.Lookup(pattern); exists {
					return fmt.Errorf("plugin %q: %w: data table pattern %q is already registered on host", p.Name, ErrConflict, pattern)
				}
			}
			if err := tempDT.Register(pattern, rt); err != nil {
				return fmt.Errorf("plugin %q: %w: data table pattern %q: %v", p.Name, ErrInvalidPlugin, pattern, err)
			}
			dtOwners[patternKey(pattern)] = p.Name
		}

		// Console commands (slice order)
		for _, cmd := range p.Console {
			if err := validateConsoleCommandName(cmd.Name); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if cmd.Fn == nil {
				return fmt.Errorf("plugin %q: %w: console command %q has a nil function", p.Name, ErrInvalidPlugin, cmd.Name)
			}
			if prev, dup := batchConsole[cmd.Name]; dup {
				return fmt.Errorf("plugin %q: %w: console command %q already declared by plugin %q", p.Name, ErrConflict, cmd.Name, prev)
			}
			if h.Console != nil && h.Console.HasCommand(cmd.Name) {
				return fmt.Errorf("plugin %q: %w: console command %q is already registered on console", p.Name, ErrConflict, cmd.Name)
			}
			batchConsole[cmd.Name] = p.Name
		}

		// ResourceKinds (slice order)
		for _, spec := range p.ResourceKinds {
			if err := resource.ValidateKindSpec(spec); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if prev, dup := batchResourceKinds[spec.Kind]; dup {
				return fmt.Errorf("plugin %q: %w: resource kind %q already declared by plugin %q", p.Name, ErrConflict, spec.Kind, prev)
			}
			batchResourceKinds[spec.Kind] = p.Name
			resourceKindPlan = append(resourceKindPlan, resourceKindItem{
				spec:       spec,
				owner:      owner,
				pluginName: p.Name,
			})
		}

		// BusEffects (sorted key order)
		for _, name := range slices.Sorted(maps.Keys(p.BusEffects)) {
			factory := p.BusEffects[name]
			if err := sound.ValidateEffectName(name); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if factory == nil {
				return fmt.Errorf("plugin %q: %w: bus effect %q factory is nil", p.Name, ErrInvalidPlugin, name)
			}
			if prev, dup := batchBusEffects[name]; dup {
				return fmt.Errorf("plugin %q: %w: bus effect %q already declared by plugin %q", p.Name, ErrConflict, name, prev)
			}
			batchBusEffects[name] = p.Name
			busEffectPlan = append(busEffectPlan, busEffectItem{
				name:       name,
				factory:    factory,
				owner:      owner,
				pluginName: p.Name,
			})
		}

		// Modding contributions (slice order)
		for _, hc := range p.ModCapabilities {
			if !modsurface.ValidHostCapability(hc.Name) {
				return fmt.Errorf("plugin %q: %w: invalid mod capability %q", p.Name, ErrInvalidPlugin, hc.Name)
			}
			if prev, dup := batchModCaps[hc.Name]; dup {
				return fmt.Errorf("plugin %q: %w: mod capability %q already declared by plugin %q", p.Name, ErrConflict, hc.Name, prev)
			}
			if _, exists := existingModCaps[hc.Name]; exists {
				return fmt.Errorf("plugin %q: %w: mod capability %q is already registered on host", p.Name, ErrConflict, hc.Name)
			}
			batchModCaps[hc.Name] = p.Name
			modPlan.HostCapabilities = append(modPlan.HostCapabilities, hc)
		}

		for _, mod := range p.ModModules {
			if err := modsurface.ValidateModModule(mod); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if prev, dup := batchModModules[mod.Name]; dup {
				return fmt.Errorf("plugin %q: %w: mod module %q already declared by plugin %q", p.Name, ErrConflict, mod.Name, prev)
			}
			if _, exists := existingModModules[mod.Name]; exists {
				return fmt.Errorf("plugin %q: %w: mod module %q is already registered on host", p.Name, ErrConflict, mod.Name)
			}
			batchModModules[mod.Name] = p.Name
			modModuleRefs = append(modModuleRefs, modModuleRef{
				pluginName:   p.Name,
				modName:      mod.Name,
				capability:   mod.Capability,
				capabilities: mod.Capabilities,
			})
			modPlan.HostModules = append(modPlan.HostModules, mod)
		}

		for _, ev := range p.ModEvents {
			if err := modsurface.ValidateEventSpec(ev); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if prev, dup := batchModEvents[ev.Name]; dup {
				return fmt.Errorf("plugin %q: %w: mod event %q already declared by plugin %q", p.Name, ErrConflict, ev.Name, prev)
			}
			if _, exists := existingModEvents[ev.Name]; exists {
				return fmt.Errorf("plugin %q: %w: mod event %q is already registered on host", p.Name, ErrConflict, ev.Name)
			}
			batchModEvents[ev.Name] = p.Name
			modPlan.Events = append(modPlan.Events, ev)
		}

		for _, pf := range p.ModPrefabs {
			if err := modsurface.ValidatePrefabSpec(pf); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if prev, dup := batchModPrefabs[pf.Name]; dup {
				return fmt.Errorf("plugin %q: %w: mod prefab %q already declared by plugin %q", p.Name, ErrConflict, pf.Name, prev)
			}
			if _, exists := existingModPrefabs[pf.Name]; exists {
				return fmt.Errorf("plugin %q: %w: mod prefab %q is already registered on host", p.Name, ErrConflict, pf.Name)
			}
			batchModPrefabs[pf.Name] = p.Name
			modPlan.Prefabs = append(modPlan.Prefabs, pf)
		}

		for _, st := range p.ModState {
			if err := modsurface.ValidateStateKeySpec(st); err != nil {
				return fmt.Errorf("plugin %q: %w: %v", p.Name, ErrInvalidPlugin, err)
			}
			if prev, dup := batchModState[st.Key]; dup {
				return fmt.Errorf("plugin %q: %w: mod state key %q already declared by plugin %q", p.Name, ErrConflict, st.Key, prev)
			}
			if _, exists := existingModState[st.Key]; exists {
				return fmt.Errorf("plugin %q: %w: mod state key %q is already registered on host", p.Name, ErrConflict, st.Key)
			}
			batchModState[st.Key] = p.Name
			modPlan.State = append(modPlan.State, st)
		}
	}

	if hasModSurface && !modPlan.Empty() {
		for _, ref := range modModuleRefs {
			if ref.capability != "" {
				_, inHost := existingModCaps[ref.capability]
				_, inBatch := batchModCaps[ref.capability]
				if !inHost && !inBatch {
					return fmt.Errorf("plugin %q: %w: mod module %q requires undeclared capability %q", ref.pluginName, ErrInvalidPlugin, ref.modName, ref.capability)
				}
			}
			for _, capName := range ref.capabilities {
				_, inHost := existingModCaps[capName]
				_, inBatch := batchModCaps[capName]
				if !inHost && !inBatch {
					return fmt.Errorf("plugin %q: %w: mod module %q requires undeclared capability %q", ref.pluginName, ErrInvalidPlugin, ref.modName, capName)
				}
			}
		}
		var err error
		commitModSurface, err = h.ModSurface.StageModContributions(modPlan)
		if err != nil {
			return fmt.Errorf("gameplugin: validate mod surface: %w: %w", ErrInvalidPlugin, err)
		}
	}

	// Phase 2: validate and commit process-global pixelfx, resource kind, and bus effect registrations atomically under globalRegMu, before mutating any Host registry.
	if len(pixelFXPlan) > 0 || len(resourceKindPlan) > 0 || len(busEffectPlan) > 0 {
		if err := commitGlobals(pixelFXPlan, resourceKindPlan, busEffectPlan); err != nil {
			return err
		}
	}

	// Phase 3: commit Host registries in deterministic order.
	if h.Components != nil && len(tempComps.Names()) > 0 {
		if err := h.Components.Merge(tempComps); err != nil {
			return fmt.Errorf("gameplugin: merge components: %w", err)
		}
	}
	if h.Scheduler != nil {
		if err := EnsureStages(h.Scheduler); err != nil {
			return err
		}
		for _, p := range ps {
			for _, sys := range p.Systems {
				opts := make([]entities.SystemOption, 0, 2+len(sys.Before)+len(sys.After))
				if sys.Stage != "" {
					opts = append(opts, entities.After(sys.Stage.Start()), entities.Before(sys.Stage.End()))
				}
				for _, b := range sys.Before {
					opts = append(opts, entities.Before(b))
				}
				for _, a := range sys.After {
					opts = append(opts, entities.After(a))
				}
				if err := h.Scheduler.AddSystem(sys.Name, sys.Fn, opts...); err != nil {
					return fmt.Errorf("plugin %q: add system %q: %w", p.Name, sys.Name, err)
				}
			}
		}
	}
	if h.DataTables != nil {
		for _, p := range ps {
			for _, pattern := range slices.Sorted(maps.Keys(p.RowTypes)) {
				if err := h.DataTables.Register(pattern, p.RowTypes[pattern]); err != nil {
					return fmt.Errorf("plugin %q: register row type %q: %w", p.Name, pattern, err)
				}
			}
		}
	}
	if h.Console != nil {
		for _, p := range ps {
			for _, cmd := range p.Console {
				h.Console.RegisterCommand(cmd.Name, cmd.Help, cmd.Fn)
			}
		}
	}
	if commitModSurface != nil {
		commitModSurface()
	}

	if h.installedSet == nil {
		h.installedSet = make(map[string]struct{}, len(ps))
	}
	for _, p := range ps {
		h.installedSet[p.Name] = struct{}{}
		h.installed = append(h.installed, Installed{
			Name:    p.Name,
			Module:  p.Module,
			Version: ModuleVersion(p.Module),
		})
		if p.Codecs != nil {
			h.codecs = append(h.codecs, codecEntry{plugin: p.Name, fn: p.Codecs})
		}
	}

	// Phase 4: run escape-hatch Install hooks last, in argument order.
	for _, p := range ps {
		if p.Install != nil {
			if err := p.Install(h); err != nil {
				return fmt.Errorf("plugin %q: install hook: %w", p.Name, err)
			}
		}
	}
	return nil
}

func commitGlobals(pixelFXPlan []pixelFXItem, resourceKindPlan []resourceKindItem, busEffectPlan []busEffectItem) error {
	globalRegMu.Lock()
	defer globalRegMu.Unlock()

	for i := range pixelFXPlan {
		item := &pixelFXPlan[i]
		if existingOwner, owned := pixelfxOwners[item.id]; owned {
			if existingOwner != item.owner {
				return fmt.Errorf("plugin %q: %w: pixelfx effect %q is already registered by plugin %q", item.pluginName, ErrConflict, item.id, existingOwner.name)
			}
			item.skip = true
			continue
		}
		if _, exists := pixelfx.Lookup(item.id); exists {
			return fmt.Errorf("plugin %q: %w: pixelfx effect %q is already registered", item.pluginName, ErrConflict, item.id)
		}
	}

	for i := range resourceKindPlan {
		item := &resourceKindPlan[i]
		if existingOwner, owned := resourceKindOwners[item.spec.Kind]; owned {
			if existingOwner != item.owner {
				return fmt.Errorf("plugin %q: %w: resource kind %q is already registered by plugin %q", item.pluginName, ErrConflict, item.spec.Kind, existingOwner.name)
			}
			item.skip = true
			continue
		}
		if _, exists := resource.LookupKind(item.spec.Kind); exists {
			return fmt.Errorf("plugin %q: %w: resource kind %q is already registered", item.pluginName, ErrConflict, item.spec.Kind)
		}
	}

	for i := range busEffectPlan {
		item := &busEffectPlan[i]
		if existingOwner, owned := busEffectOwners[item.name]; owned {
			if existingOwner != item.owner {
				return fmt.Errorf("plugin %q: %w: bus effect %q is already registered by plugin %q", item.pluginName, ErrConflict, item.name, existingOwner.name)
			}
			item.skip = true
			continue
		}
		if _, exists := sound.LookupEffect(item.name); exists {
			return fmt.Errorf("plugin %q: %w: bus effect %q is already registered", item.pluginName, ErrConflict, item.name)
		}
	}

	for _, item := range pixelFXPlan {
		if item.skip {
			continue
		}
		pixelfx.Register(item.id, item.effect)
		pixelfxOwners[item.id] = item.owner
	}
	for _, item := range resourceKindPlan {
		if item.skip {
			continue
		}
		if err := resource.RegisterKind(item.spec); err != nil {
			return fmt.Errorf("plugin %q: register resource kind %q: %w", item.pluginName, item.spec.Kind, err)
		}
		resourceKindOwners[item.spec.Kind] = item.owner
	}
	for _, item := range busEffectPlan {
		if item.skip {
			continue
		}
		if err := sound.RegisterEffect(item.name, item.factory); err != nil {
			return fmt.Errorf("plugin %q: register bus effect %q: %w", item.pluginName, item.name, err)
		}
		busEffectOwners[item.name] = item.owner
	}
	return nil
}

func validatePixelFXID(id string) error {
	cat, name, ok := strings.Cut(id, "/")
	if !ok || cat == "" || name == "" || strings.Contains(name, "/") {
		return fmt.Errorf("pixelfx effect id %q must be <category>/<name>", id)
	}
	return nil
}

func validateConsoleCommandName(name string) error {
	if name == "" {
		return errors.New("console command has an empty name")
	}
	if strings.IndexFunc(name, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return fmt.Errorf("console command %q must not contain spaces or control characters", name)
	}
	return nil
}

func patternKey(pattern string) string {
	// Mirror datatable's normalization closely for owner diagnostics.
	p := strings.TrimSpace(strings.ReplaceAll(pattern, "\\", "/"))
	p = strings.TrimPrefix(p, "./")
	return p
}
