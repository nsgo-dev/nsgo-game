package modding

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo-game/internal/semver"
	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-game/pkg/modding/modsurface"
	"github.com/nsgo-dev/nsgo/core"
	"go.yaml.in/yaml/v3"
)

const (
	// SurfaceVersion is the schema version of modkit.yaml files read by [ParseSurface] and written by [EncodeSurface].
	SurfaceVersion = 1

	// SurfaceSchemaURL is where the JSON Schema of version 1 modkit.yaml files is published.
	SurfaceSchemaURL = "https://nsgo.games/schemas/modkit.v1.json"

	// KitManifestFile is the machine-readable kit description written inside a generated mod SDK directory.
	KitManifestFile = "modkit.yaml"

	// ModSchemaFile is the JSON Schema file written inside a generated mod SDK directory for mod.yaml validation.
	ModSchemaFile = "mod.schema.json"

	// EnvModSDKOut is the environment variable that `game mod sdk` sets when invoking a game binary to export its mod kit.
	EnvModSDKOut = "NSGO_MOD_SDK_OUT"

	// EnvModDevDir is the environment variable that `game mod run` sets to point a game at a mod directory to load from disk.
	EnvModDevDir = "NSGO_MOD_DEV_DIR"

	// EnvModDevWatch is set to "1" by `game mod run` so [AttachDevMod] polls the mod directory and hot-reloads on file changes.
	EnvModDevWatch = "NSGO_MOD_DEV_WATCH"
)

// ErrInvalidSurface is returned when a modkit.yaml [Surface] fails parsing or validation.
var ErrInvalidSurface = errors.New("modding: invalid mod surface")

// Surface declares a game's mod-facing contract once in Go (events, prefabs,
// state keys, sounds, UI slots, capabilities, and optional host TSX modules).
// Games pass a Surface to [Surface.ManagerOptions] to enforce grants and bind
// host modules, to [WriteSDK] or [HandleSDKEnv] to generate a self-contained
// mod kit, and to modtest to construct a fake bridge for headless mod tests.
type Surface struct {
	// Version is the schema version of modkit.yaml (must be [SurfaceVersion], 1).
	// A Surface built in Go may leave Version 0, and [EncodeSurface] writes [SurfaceVersion].
	Version int `yaml:"version" json:"version" schema:"required"`
	// Game is the human-readable title of the host game (required).
	Game string `yaml:"game" json:"game" schema:"required,minLength=1"`
	// GameID optionally identifies the host game (for example, "dev.nsgo.game.examples.caverun").
	GameID string `yaml:"gameId,omitempty" json:"gameId,omitempty"`
	// GameVersion optionally states the host game's semantic version (for example, "0.1.0").
	GameVersion string `yaml:"gameVersion,omitempty" json:"gameVersion,omitempty"`
	// Capabilities limits the built-in capabilities the game grants to mods.
	// Zero (omitted) allows all built-in capabilities ([CapAll]).
	Capabilities Capability `yaml:"capabilities,omitempty" json:"capabilities,omitempty"`
	// HostCapabilities lists host-defined dotted capabilities mods may request.
	HostCapabilities []HostCapability `yaml:"hostCapabilities,omitempty" json:"hostCapabilities,omitempty"`
	// Events lists the game events the host emits or listens for, with their payload shapes.
	Events []EventSpec `yaml:"events,omitempty" json:"events,omitempty"`
	// Prefabs lists the prefab names spawnable through game.spawn.
	Prefabs []PrefabSpec `yaml:"prefabs,omitempty" json:"prefabs,omitempty"`
	// State lists the scoped game state keys exposed through game.getState and game.setState.
	State []StateKeySpec `yaml:"state,omitempty" json:"state,omitempty"`
	// Sounds lists the named sound effects playable through game.playSound.
	Sounds []SoundSpec `yaml:"sounds,omitempty" json:"sounds,omitempty"`
	// Slots lists the named UI panel slots rendered by the host via Manager.PanelsView.
	Slots []SlotSpec `yaml:"slots,omitempty" json:"slots,omitempty"`
	// Modules describes extra host TSX modules exposed alongside "game".
	// When [WriteSDK] or [EncodeSurface] runs with [Surface.HostModules] populated, missing ModuleSpec entries are derived automatically.
	Modules []ModuleSpec `yaml:"modules,omitempty" json:"modules,omitempty"`
	// SampleMod optionally customizes the starter mod generated inside the kit's sample-mod directory.
	SampleMod *SampleModSpec `yaml:"sampleMod,omitempty" json:"sampleMod,omitempty"`
	// HostModules holds live Go host module bindings for [Surface.ManagerOptions] and [WriteSDK].
	// It is not serialized into modkit.yaml.
	HostModules []ModModule `yaml:"-" json:"-"`
}

// EventSpec describes one named event exposed by the host game.
type EventSpec = modsurface.EventSpec

// FieldSpec describes one typed field on an event payload or prefab props object.
type FieldSpec = modsurface.FieldSpec

// PrefabSpec describes one entity prefab spawnable via game.spawn.
type PrefabSpec = modsurface.PrefabSpec

// StateKeySpec describes one key exposed through game.getState and optionally game.setState.
type StateKeySpec = modsurface.StateKeySpec

// SoundSpec describes one sound asset playable via game.playSound.
type SoundSpec struct {
	Name string `yaml:"name" json:"name" schema:"required,minLength=1"`
	Doc  string `yaml:"doc,omitempty" json:"doc,omitempty"`
}

// SlotSpec describes one UI panel slot supported by game.mountPanel.
type SlotSpec struct {
	Name string `yaml:"name" json:"name" schema:"required,minLength=1"`
	Doc  string `yaml:"doc,omitempty" json:"doc,omitempty"`
}

// ModuleSpec is the declarative summary of a host-registered TSX module in modkit.yaml.
type ModuleSpec struct {
	Name         string   `yaml:"name" json:"name" schema:"required,minLength=1"`
	Capability   string   `yaml:"capability,omitempty" json:"capability,omitempty"`
	Capabilities []string `yaml:"capabilities,omitempty" json:"capabilities,omitempty"`
	Doc          string   `yaml:"doc,omitempty" json:"doc,omitempty"`
	Exports      []string `yaml:"exports,omitempty" json:"exports,omitempty"`
}

// SampleModSpec customizes the sample mod emitted by [WriteSDK].
type SampleModSpec struct {
	ID               string     `yaml:"id" json:"id" schema:"required,minLength=1"`
	Name             string     `yaml:"name" json:"name" schema:"required,minLength=1"`
	Description      string     `yaml:"description,omitempty" json:"description,omitempty"`
	Capabilities     Capability `yaml:"capabilities,omitempty" json:"capabilities,omitempty"`
	HostCapabilities []string   `yaml:"hostCapabilities,omitempty" json:"hostCapabilities,omitempty"`
	Code             string     `yaml:"code" json:"code" schema:"required,minLength=1"`
	TestYAML         string     `yaml:"testYaml,omitempty" json:"testYaml,omitempty"`
}

type surfaceHostCapWire struct {
	Name string `yaml:"name"`
	Doc  string `yaml:"doc,omitempty"`
}

type surfaceSampleWire struct {
	ID           string       `yaml:"id"`
	Name         string       `yaml:"name"`
	Description  string       `yaml:"description,omitempty"`
	Capabilities manifestCaps `yaml:"capabilities,omitempty"`
	Code         string       `yaml:"code"`
	TestYAML     string       `yaml:"testYaml,omitempty"`
}

type surfaceWire struct {
	Version          int                  `yaml:"version"`
	Game             string               `yaml:"game"`
	GameID           string               `yaml:"gameId,omitempty"`
	GameVersion      string               `yaml:"gameVersion,omitempty"`
	Capabilities     Capability           `yaml:"capabilities,omitempty"`
	HostCapabilities []surfaceHostCapWire `yaml:"hostCapabilities,omitempty"`
	Events           []EventSpec          `yaml:"events,omitempty"`
	Prefabs          []PrefabSpec         `yaml:"prefabs,omitempty"`
	State            []StateKeySpec       `yaml:"state,omitempty"`
	Sounds           []SoundSpec          `yaml:"sounds,omitempty"`
	Slots            []SlotSpec           `yaml:"slots,omitempty"`
	Modules          []ModuleSpec         `yaml:"modules,omitempty"`
	SampleMod        *surfaceSampleWire   `yaml:"sampleMod,omitempty"`
}

// DefaultSurface returns a minimal [Surface] with no custom game-specific events,
// prefabs, or host modules. Used when a project has no custom surface declaration.
func DefaultSurface(gameName, gameVersion string) Surface {
	name := strings.TrimSpace(gameName)
	if name == "" {
		name = "NSGo Game"
	}
	return Surface{
		Version:      SurfaceVersion,
		Game:         name,
		GameVersion:  strings.TrimSpace(gameVersion),
		Capabilities: CapAll,
	}
}

// ManagerOptions builds a [ManagerOptions] from s and bridge so a game can
// declare its mod-facing contract once and enforce it at runtime.
func (s Surface) ManagerOptions(bridge GameBridge) ManagerOptions {
	opts := ManagerOptions{
		Bridge:       bridge,
		GameVersion:  s.GameVersion,
		Capabilities: slices.Clone(s.HostCapabilities),
		Modules:      slices.Clone(s.HostModules),
	}
	if s.Capabilities != CapNone {
		grant := s.Capabilities
		opts.Grant = &grant
	}
	return opts
}

// AllowedCapabilities returns the built-in capabilities the game grants to mods
// (defaulting to [CapAll] when s.Capabilities is zero).
func (s Surface) AllowedCapabilities() Capability {
	if s.Capabilities == CapNone {
		return CapAll
	}
	return s.Capabilities
}

// ModSurfaceNames returns the capability, module, event, prefab, and state key identifiers currently declared on s. Modules lists only the live bindings in HostModules: a declarative ModuleSpec in Modules summarizes a module whose binding is supplied separately, so a contributed [ModModule] of the same name pairs with it as a HostModules entry does.
func (s *Surface) ModSurfaceNames() modsurface.Names {
	if s == nil {
		return modsurface.Names{}
	}
	var out modsurface.Names
	if len(s.HostCapabilities) > 0 {
		out.HostCapabilities = make([]string, len(s.HostCapabilities))
		for i, hc := range s.HostCapabilities {
			out.HostCapabilities[i] = hc.Name
		}
	}
	if len(s.HostModules) > 0 {
		out.Modules = make([]string, len(s.HostModules))
		for i, hm := range s.HostModules {
			out.Modules[i] = hm.Name
		}
	}
	if len(s.Events) > 0 {
		out.Events = make([]string, len(s.Events))
		for i, ev := range s.Events {
			out.Events[i] = ev.Name
		}
	}
	if len(s.Prefabs) > 0 {
		out.Prefabs = make([]string, len(s.Prefabs))
		for i, pf := range s.Prefabs {
			out.Prefabs[i] = pf.Name
		}
	}
	if len(s.State) > 0 {
		out.State = make([]string, len(s.State))
		for i, st := range s.State {
			out.State[i] = st.Key
		}
	}
	return out
}

// StageModContributions validates merging c into a copy of s via [Surface.Validate] without
// mutating s, and returns a commit function that applies the validated entries onto s in
// deterministic order.
func (s *Surface) StageModContributions(c modsurface.Contributions) (func(), error) {
	if s == nil {
		return nil, fmt.Errorf("%w: nil surface", ErrInvalidSurface)
	}
	if c.Empty() {
		return func() {}, nil
	}
	staged := *s
	if len(c.HostCapabilities) > 0 {
		staged.HostCapabilities = append(slices.Clone(s.HostCapabilities), c.HostCapabilities...)
	}
	if len(c.HostModules) > 0 {
		mods := slices.Clone(s.HostModules)
		for _, m := range c.HostModules {
			cp := m
			cp.Funcs = maps.Clone(m.Funcs)
			cp.Capabilities = slices.Clone(m.Capabilities)
			mods = append(mods, cp)
		}
		staged.HostModules = mods
	}
	if len(c.Events) > 0 {
		evs := slices.Clone(s.Events)
		for _, ev := range c.Events {
			cp := ev
			cp.Payload = slices.Clone(ev.Payload)
			evs = append(evs, cp)
		}
		staged.Events = evs
	}
	if len(c.Prefabs) > 0 {
		pfs := slices.Clone(s.Prefabs)
		for _, pf := range c.Prefabs {
			cp := pf
			cp.Props = slices.Clone(pf.Props)
			pfs = append(pfs, cp)
		}
		staged.Prefabs = pfs
	}
	if len(c.State) > 0 {
		staged.State = append(slices.Clone(s.State), c.State...)
	}

	valCopy := staged
	if strings.TrimSpace(valCopy.Game) == "" {
		valCopy.Game = "host"
	}
	if err := valCopy.Validate(); err != nil {
		return nil, err
	}

	return func() {
		s.HostCapabilities = staged.HostCapabilities
		s.HostModules = staged.HostModules
		s.Events = staged.Events
		s.Prefabs = staged.Prefabs
		s.State = staged.State
	}, nil
}

// HandleSDKEnv checks [EnvModSDKOut] (`NSGO_MOD_SDK_OUT`). When non-empty, it
// writes the game's mod SDK kit to that directory via [WriteSDK] and returns
// (true, err) so the game's main function can exit cleanly before starting a window.
func HandleSDKEnv(s Surface) (bool, error) {
	out := strings.TrimSpace(os.Getenv(EnvModSDKOut))
	if out == "" {
		return false, nil
	}
	return true, WriteSDK(out, s)
}

// AttachDevMod checks [EnvModDevDir] (`NSGO_MOD_DEV_DIR`). When set, it installs
// and loads the mod at that directory into mgr. When [EnvModDevWatch] is "1",
// it also polls the mod directory every pollInterval (250ms when <= 0) and
// hot-reloads the mod onto cx's goroutine whenever any file changes.
// Returns the loaded mod ID, or ("", nil) when [EnvModDevDir] is unset.
func AttachDevMod(cx *core.Scope, mgr *Manager, pollInterval time.Duration) (string, error) {
	dir := strings.TrimSpace(os.Getenv(EnvModDevDir))
	if dir == "" {
		return "", nil
	}
	manifest, err := mgr.Install(dir)
	if err != nil {
		return "", err
	}
	if err := mgr.Load(manifest.ID); err != nil {
		return manifest.ID, err
	}
	if strings.TrimSpace(os.Getenv(EnvModDevWatch)) == "1" {
		if pollInterval <= 0 {
			pollInterval = 250 * time.Millisecond
		}
		watchModDir(cx, mgr, manifest.ID, dir, pollInterval)
	}
	return manifest.ID, nil
}

func watchModDir(cx *core.Scope, mgr *Manager, modID, dir string, interval time.Duration) {
	stop := make(chan struct{})
	cx.Cleanup(func() {
		close(stop)
	})
	lastSnap := dirFingerprint(dir)
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				snap := dirFingerprint(dir)
				if snap == "" || snap == lastSnap {
					continue
				}
				lastSnap = snap
				cx.Post(func() {
					if mgr.closed {
						return
					}
					_ = mgr.Reload(modID)
				})
			}
		}
	}()
}

func dirFingerprint(dir string) string {
	var parts []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if p != dir && strings.HasPrefix(d.Name(), ".") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		parts = append(parts, fmt.Sprintf("%s:%d:%d", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		return ""
	}
	slices.Sort(parts)
	return strings.Join(parts, "\n")
}

// Validate checks that s is structurally valid and internally consistent.
func (s Surface) Validate() error {
	if s.Version != 0 && s.Version != SurfaceVersion {
		return loaderr.Errorf("version", "set version: 1", "%w: unsupported version %d (want %d)", ErrInvalidSurface, s.Version, SurfaceVersion)
	}
	if strings.TrimSpace(s.Game) == "" {
		return loaderr.Errorf("game", "set game to the host game's display name", "%w: game name is required", ErrInvalidSurface)
	}
	if s.GameVersion != "" {
		if _, err := semver.Parse(s.GameVersion); err != nil {
			return loaderr.Errorf("gameVersion", "write a semantic version such as \"0.1.0\"", "%w: invalid gameVersion %q: %v", ErrInvalidSurface, s.GameVersion, err)
		}
	}

	declaredHost := make(map[string]struct{}, len(s.HostCapabilities))
	for i, hc := range s.HostCapabilities {
		if !ValidHostCapability(hc.Name) {
			return loaderr.Errorf(fmt.Sprintf("hostCapabilities[%d].name", i), fixCapabilities, "%w: invalid host capability %q", ErrInvalidSurface, hc.Name)
		}
		if _, dup := declaredHost[hc.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("hostCapabilities[%d].name", i), "remove the duplicate host capability", "%w: duplicate host capability %q", ErrInvalidSurface, hc.Name)
		}
		declaredHost[hc.Name] = struct{}{}
	}

	seenEvents := make(map[string]struct{}, len(s.Events))
	for i, ev := range s.Events {
		if strings.TrimSpace(ev.Name) == "" {
			return loaderr.Errorf(fmt.Sprintf("events[%d].name", i), "give every event a non-empty name", "%w: event name is required", ErrInvalidSurface)
		}
		if _, dup := seenEvents[ev.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("events[%d].name", i), "remove the duplicate event", "%w: duplicate event %q", ErrInvalidSurface, ev.Name)
		}
		seenEvents[ev.Name] = struct{}{}
		if err := validateFields(fmt.Sprintf("events[%d].payload", i), ev.Payload); err != nil {
			return err
		}
	}

	seenPrefabs := make(map[string]struct{}, len(s.Prefabs))
	for i, pf := range s.Prefabs {
		if strings.TrimSpace(pf.Name) == "" {
			return loaderr.Errorf(fmt.Sprintf("prefabs[%d].name", i), "give every prefab a non-empty name", "%w: prefab name is required", ErrInvalidSurface)
		}
		if _, dup := seenPrefabs[pf.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("prefabs[%d].name", i), "remove the duplicate prefab", "%w: duplicate prefab %q", ErrInvalidSurface, pf.Name)
		}
		seenPrefabs[pf.Name] = struct{}{}
		if err := validateFields(fmt.Sprintf("prefabs[%d].props", i), pf.Props); err != nil {
			return err
		}
	}

	seenState := make(map[string]struct{}, len(s.State))
	for i, st := range s.State {
		if strings.TrimSpace(st.Key) == "" {
			return loaderr.Errorf(fmt.Sprintf("state[%d].key", i), "give every state entry a non-empty key", "%w: state key is required", ErrInvalidSurface)
		}
		if _, dup := seenState[st.Key]; dup {
			return loaderr.Errorf(fmt.Sprintf("state[%d].key", i), "remove the duplicate state key", "%w: duplicate state key %q", ErrInvalidSurface, st.Key)
		}
		seenState[st.Key] = struct{}{}
		if strings.TrimSpace(st.Type) == "" {
			return loaderr.Errorf(fmt.Sprintf("state[%d].type", i), "set a TypeScript type such as number, string, or boolean", "%w: state key %q type is required", ErrInvalidSurface, st.Key)
		}
		if strings.ContainsAny(st.Type, "\r\n") {
			return loaderr.Errorf(fmt.Sprintf("state[%d].type", i), "write the TypeScript type on a single line", "%w: state key %q type cannot contain newlines", ErrInvalidSurface, st.Key)
		}
	}

	seenSounds := make(map[string]struct{}, len(s.Sounds))
	for i, snd := range s.Sounds {
		if strings.TrimSpace(snd.Name) == "" {
			return loaderr.Errorf(fmt.Sprintf("sounds[%d].name", i), "give every sound a non-empty name", "%w: sound name is required", ErrInvalidSurface)
		}
		if _, dup := seenSounds[snd.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("sounds[%d].name", i), "remove the duplicate sound", "%w: duplicate sound %q", ErrInvalidSurface, snd.Name)
		}
		seenSounds[snd.Name] = struct{}{}
	}

	seenSlots := make(map[string]struct{}, len(s.Slots))
	for i, sl := range s.Slots {
		if strings.TrimSpace(sl.Name) == "" {
			return loaderr.Errorf(fmt.Sprintf("slots[%d].name", i), "give every UI slot a non-empty name", "%w: slot name is required", ErrInvalidSurface)
		}
		if _, dup := seenSlots[sl.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("slots[%d].name", i), "remove the duplicate UI slot", "%w: duplicate slot %q", ErrInvalidSurface, sl.Name)
		}
		seenSlots[sl.Name] = struct{}{}
	}

	seenMods := make(map[string]struct{}, len(s.Modules))
	for i, m := range s.Modules {
		if err := validateModuleName(m.Name); err != nil {
			return loaderr.Errorf(fmt.Sprintf("modules[%d].name", i), "use a slash-separated module name such as mygame/inventory", "%w: %v", ErrInvalidSurface, err)
		}
		if _, dup := seenMods[m.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("modules[%d].name", i), "remove the duplicate module", "%w: duplicate module %q", ErrInvalidSurface, m.Name)
		}
		seenMods[m.Name] = struct{}{}
		switch {
		case m.Capability != "" && len(m.Capabilities) > 0:
			return loaderr.Errorf(fmt.Sprintf("modules[%d]", i), "set either capability or capabilities, not both", "%w: module %q sets both capability and capabilities", ErrInvalidSurface, m.Name)
		case m.Capability != "":
			if _, ok := declaredHost[m.Capability]; !ok {
				return loaderr.Errorf(fmt.Sprintf("modules[%d].capability", i), "declare the capability under hostCapabilities", "%w: module %q requires undeclared capability %q", ErrInvalidSurface, m.Name, m.Capability)
			}
		case len(m.Capabilities) > 0:
			seenC := make(map[string]struct{}, len(m.Capabilities))
			for _, c := range m.Capabilities {
				if _, ok := declaredHost[c]; !ok {
					return loaderr.Errorf(fmt.Sprintf("modules[%d].capabilities", i), "declare every capability under hostCapabilities", "%w: module %q requires undeclared capability %q", ErrInvalidSurface, m.Name, c)
				}
				if _, dup := seenC[c]; dup {
					return loaderr.Errorf(fmt.Sprintf("modules[%d].capabilities", i), "remove the duplicate capability", "%w: module %q lists capability %q twice", ErrInvalidSurface, m.Name, c)
				}
				seenC[c] = struct{}{}
			}
		default:
			return loaderr.Errorf(fmt.Sprintf("modules[%d].capability", i), "set capability to one of hostCapabilities", "%w: module %q must declare a required capability", ErrInvalidSurface, m.Name)
		}
	}

	if len(s.HostModules) > 0 {
		if _, _, _, _, err := validateHostConfig(ManagerOptions{
			Capabilities: s.HostCapabilities,
			Modules:      s.HostModules,
		}); err != nil {
			return fmt.Errorf("%w: %v", ErrInvalidSurface, err)
		}
		if err := validateModuleBindings(s.Modules, s.HostModules); err != nil {
			return err
		}
	}

	if s.SampleMod != nil {
		if !validModID(s.SampleMod.ID) {
			return loaderr.Errorf("sampleMod.id", "use a valid mod ID such as com.example.starter", "%w: invalid sampleMod id %q", ErrInvalidSurface, s.SampleMod.ID)
		}
		if strings.TrimSpace(s.SampleMod.Name) == "" {
			return loaderr.Errorf("sampleMod.name", "give sampleMod a non-empty name", "%w: sampleMod name is required", ErrInvalidSurface)
		}
		if strings.TrimSpace(s.SampleMod.Code) == "" {
			return loaderr.Errorf("sampleMod.code", "provide starter TSX code for sampleMod", "%w: sampleMod code is required", ErrInvalidSurface)
		}
		for _, hc := range s.SampleMod.HostCapabilities {
			if _, ok := declaredHost[hc]; !ok {
				return loaderr.Errorf("sampleMod.capabilities", "declare host capabilities under hostCapabilities", "%w: sampleMod requests undeclared host capability %q", ErrInvalidSurface, hc)
			}
		}
	}

	return nil
}

func validateFields(pathPrefix string, fields []FieldSpec) error {
	seen := make(map[string]struct{}, len(fields))
	for i, f := range fields {
		if strings.TrimSpace(f.Name) == "" {
			return loaderr.Errorf(fmt.Sprintf("%s[%d].name", pathPrefix, i), "give every field a non-empty name", "%w: field name is required", ErrInvalidSurface)
		}
		if _, dup := seen[f.Name]; dup {
			return loaderr.Errorf(fmt.Sprintf("%s[%d].name", pathPrefix, i), "remove the duplicate field", "%w: duplicate field %q", ErrInvalidSurface, f.Name)
		}
		seen[f.Name] = struct{}{}
		if strings.TrimSpace(f.Type) == "" {
			return loaderr.Errorf(fmt.Sprintf("%s[%d].type", pathPrefix, i), "set a TypeScript type such as number, string, or boolean", "%w: field %q type is required", ErrInvalidSurface, f.Name)
		}
		if strings.ContainsAny(f.Type, "\r\n") {
			return loaderr.Errorf(fmt.Sprintf("%s[%d].type", pathPrefix, i), "write the TypeScript type on a single line", "%w: field %q type cannot contain newlines", ErrInvalidSurface, f.Name)
		}
	}
	return nil
}

const fixSurface = "correct modkit.yaml as https://nsgo.games/docs/modding/ describes it"

// ParseSurface parses and strictly validates a modkit.yaml document.
// Unknown fields, duplicate keys, trailing YAML documents, and non-literal
// version values are refused with [ErrInvalidSurface].
func ParseSurface(data []byte) (Surface, error) {
	s, err := parseSurface(data)
	return s, loaderr.Locate(err, "", data, fixSurface)
}

func parseSurface(data []byte) (Surface, error) {
	if len(bytes.TrimSpace(data)) == 0 {
		return Surface{}, loaderr.Errorf("", "write a modkit.yaml mapping starting with version: 1", "%w: empty document", ErrInvalidSurface)
	}
	var wire surfaceWire
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(&wire); err != nil {
		return Surface{}, fmt.Errorf("%w: %w", ErrInvalidSurface, err)
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		if err == nil {
			return Surface{}, loaderr.Errorf("", "keep one YAML document in modkit.yaml; remove the --- and what follows it", "%w: unexpected trailing YAML document", ErrInvalidSurface)
		}
		return Surface{}, fmt.Errorf("%w: %w", ErrInvalidSurface, err)
	}
	if wire.Version != SurfaceVersion {
		return Surface{}, loaderr.Errorf("version", "set version: 1", "%w: unsupported version %d (want %d)", ErrInvalidSurface, wire.Version, SurfaceVersion)
	}
	if err := checkSurfaceYAML(data); err != nil {
		return Surface{}, err
	}
	s := Surface{
		Version:      wire.Version,
		Game:         wire.Game,
		GameID:       wire.GameID,
		GameVersion:  wire.GameVersion,
		Capabilities: wire.Capabilities,
		Events:       wire.Events,
		Prefabs:      wire.Prefabs,
		State:        wire.State,
		Sounds:       wire.Sounds,
		Slots:        wire.Slots,
		Modules:      wire.Modules,
	}
	if len(wire.HostCapabilities) > 0 {
		s.HostCapabilities = make([]HostCapability, len(wire.HostCapabilities))
		for i, hc := range wire.HostCapabilities {
			s.HostCapabilities[i] = HostCapability(hc)
		}
	}
	if wire.SampleMod != nil {
		s.SampleMod = &SampleModSpec{
			ID:               wire.SampleMod.ID,
			Name:             wire.SampleMod.Name,
			Description:      wire.SampleMod.Description,
			Capabilities:     wire.SampleMod.Capabilities.caps,
			HostCapabilities: wire.SampleMod.Capabilities.host,
			Code:             wire.SampleMod.Code,
			TestYAML:         wire.SampleMod.TestYAML,
		}
	}
	for i := range s.State {
		s.State[i].Default = normalizeYAMLValue(s.State[i].Default)
	}
	if err := s.Validate(); err != nil {
		return Surface{}, err
	}
	return s, nil
}

func checkSurfaceYAML(data []byte) error {
	var doc yaml.Node
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidSurface, err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return loaderr.Errorf("", "write a YAML mapping for modkit.yaml", "%w: modkit.yaml must be a mapping", ErrInvalidSurface)
	}
	root := doc.Content[0]
	wantLit := strconv.Itoa(SurfaceVersion)
	for i := 0; i+1 < len(root.Content); i += 2 {
		if root.Content[i].Value == "version" {
			v := root.Content[i+1]
			if v.Kind != yaml.ScalarNode || v.ShortTag() != "!!int" || v.Value != wantLit {
				return loaderr.Errorf("version", "set version: 1", "%w: line %d: version must be the integer %d, not %q", ErrInvalidSurface, v.Line, SurfaceVersion, v.Value)
			}
		}
	}
	return nil
}

// normalizeYAMLValue removes signed negative zero (-0.0) recursively so
// YAML values round-trip deterministically.
func normalizeYAMLValue(v any) any {
	switch x := v.(type) {
	case float64:
		if x == 0 && math.Signbit(x) {
			return float64(0)
		}
		return x
	case float32:
		if x == 0 && math.Signbit(float64(x)) {
			return float32(0)
		}
		return x
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			out[k] = normalizeYAMLValue(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = normalizeYAMLValue(val)
		}
		return out
	default:
		return v
	}
}

// validateModuleBindings refuses a HostModules binding that disagrees with the same-named declarative ModuleSpec, because modkit.yaml and the SDK publish the spec while the Manager enforces the binding: both must require the same capabilities, and the binding must register every export the spec lists.
func validateModuleBindings(specs []ModuleSpec, bindings []ModModule) error {
	if len(specs) == 0 {
		return nil
	}
	byName := make(map[string]ModModule, len(bindings))
	for _, hm := range bindings {
		byName[hm.Name] = hm
	}
	for i, m := range specs {
		hm, ok := byName[m.Name]
		if !ok {
			continue
		}
		specCaps, bindCaps := moduleCapabilitySet(m.Capability, m.Capabilities), moduleCapabilitySet(hm.Capability, hm.Capabilities)
		if !slices.Equal(specCaps, bindCaps) {
			return loaderr.Errorf(fmt.Sprintf("modules[%d].capability", i), "require the same capabilities in the module spec and its HostModules binding", "%w: module %q spec requires capabilities %v but its binding requires %v", ErrInvalidSurface, m.Name, specCaps, bindCaps)
		}
		for _, export := range m.Exports {
			if _, ok := hm.Funcs[export]; !ok {
				return loaderr.Errorf(fmt.Sprintf("modules[%d].exports", i), "register every spec export in the HostModules binding's Funcs", "%w: module %q spec exports %q but its binding does not register it", ErrInvalidSurface, m.Name, export)
			}
		}
	}
	return nil
}

// moduleCapabilitySet returns the sorted capabilities a module requires, whichever of Capability or Capabilities sets them.
func moduleCapabilitySet(capability string, capabilities []string) []string {
	if capability != "" {
		return []string{capability}
	}
	out := slices.Clone(capabilities)
	slices.Sort(out)
	return out
}

// normalizedModules merges declarative Modules with metadata derived from HostModules.
func (s Surface) normalizedModules() []ModuleSpec {
	byName := make(map[string]ModuleSpec, len(s.Modules)+len(s.HostModules))
	for _, m := range s.Modules {
		cp := m
		cp.Capabilities = slices.Clone(m.Capabilities)
		slices.Sort(cp.Capabilities)
		cp.Exports = slices.Clone(m.Exports)
		slices.Sort(cp.Exports)
		byName[cp.Name] = cp
	}
	for _, hm := range s.HostModules {
		if _, exists := byName[hm.Name]; exists {
			continue
		}
		exports := make([]string, 0, len(hm.Funcs))
		for fn := range hm.Funcs {
			exports = append(exports, fn)
		}
		slices.Sort(exports)
		caps := slices.Clone(hm.Capabilities)
		slices.Sort(caps)
		byName[hm.Name] = ModuleSpec{
			Name:         hm.Name,
			Capability:   hm.Capability,
			Capabilities: caps,
			Doc:          hm.Doc,
			Exports:      exports,
		}
	}
	out := make([]ModuleSpec, 0, len(byName))
	for _, m := range byName {
		out = append(out, m)
	}
	slices.SortFunc(out, func(a, b ModuleSpec) int { return cmp.Compare(a.Name, b.Name) })
	return out
}

// EncodeSurface validates s and encodes it as deterministic 2-space YAML.
func EncodeSurface(s Surface) ([]byte, error) {
	if s.Version == 0 {
		s.Version = SurfaceVersion
	}
	s.Modules = s.normalizedModules()
	if err := s.Validate(); err != nil {
		return nil, err
	}

	hostCaps := make([]surfaceHostCapWire, len(s.HostCapabilities))
	for i, hc := range s.HostCapabilities {
		hostCaps[i] = surfaceHostCapWire(hc)
	}
	slices.SortFunc(hostCaps, func(a, b surfaceHostCapWire) int { return cmp.Compare(a.Name, b.Name) })

	events := make([]EventSpec, len(s.Events))
	for i, ev := range s.Events {
		ev.Payload = slices.Clone(ev.Payload)
		slices.SortFunc(ev.Payload, func(a, b FieldSpec) int { return cmp.Compare(a.Name, b.Name) })
		events[i] = ev
	}
	slices.SortFunc(events, func(a, b EventSpec) int { return cmp.Compare(a.Name, b.Name) })

	prefabs := make([]PrefabSpec, len(s.Prefabs))
	for i, pf := range s.Prefabs {
		pf.Props = slices.Clone(pf.Props)
		slices.SortFunc(pf.Props, func(a, b FieldSpec) int { return cmp.Compare(a.Name, b.Name) })
		prefabs[i] = pf
	}
	slices.SortFunc(prefabs, func(a, b PrefabSpec) int { return cmp.Compare(a.Name, b.Name) })

	state := make([]StateKeySpec, len(s.State))
	for i, st := range s.State {
		st.Default = normalizeYAMLValue(st.Default)
		state[i] = st
	}
	slices.SortFunc(state, func(a, b StateKeySpec) int { return cmp.Compare(a.Key, b.Key) })

	sounds := slices.Clone(s.Sounds)
	slices.SortFunc(sounds, func(a, b SoundSpec) int { return cmp.Compare(a.Name, b.Name) })

	slots := slices.Clone(s.Slots)
	slices.SortFunc(slots, func(a, b SlotSpec) int { return cmp.Compare(a.Name, b.Name) })

	var sample *surfaceSampleWire
	if s.SampleMod != nil {
		host := slices.Clone(s.SampleMod.HostCapabilities)
		slices.Sort(host)
		sample = &surfaceSampleWire{
			ID:          s.SampleMod.ID,
			Name:        s.SampleMod.Name,
			Description: s.SampleMod.Description,
			Capabilities: manifestCaps{
				caps: s.SampleMod.Capabilities,
				host: host,
			},
			Code:     s.SampleMod.Code,
			TestYAML: s.SampleMod.TestYAML,
		}
	}

	wire := surfaceWire{
		Version:          s.Version,
		Game:             s.Game,
		GameID:           s.GameID,
		GameVersion:      s.GameVersion,
		Capabilities:     s.Capabilities,
		HostCapabilities: hostCaps,
		Events:           events,
		Prefabs:          prefabs,
		State:            state,
		Sounds:           sounds,
		Slots:            slots,
		Modules:          s.Modules,
		SampleMod:        sample,
	}

	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(wire); err != nil {
		return nil, fmt.Errorf("modding: encode surface: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("modding: encode surface: %w", err)
	}
	return buf.Bytes(), nil
}
