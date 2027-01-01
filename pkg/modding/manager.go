package modding

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/loaderr"
	"github.com/nsgo-dev/nsgo-tsx/pkg/bundler"
	"github.com/nsgo-dev/nsgo-tsx/pkg/nsgopkg"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
)

const (
	defaultMaxLogs = 256
	maxEventDepth  = 16

	// DefaultStepBudget is the default wall-clock time a mod may take in a single Manager.Step tick.
	DefaultStepBudget = 10 * time.Millisecond
	// DefaultCallLimit is the default wall-clock time after which a single slice of a mod's JavaScript is cut off, which fails the mod at once. It stops runaway scripts and is well above DefaultStepBudget, because the operating system can keep the game waiting for a processor longer than a frame in the middle of any slice.
	DefaultCallLimit = 100 * time.Millisecond
	// DefaultStepOverrunLimit is the default number of consecutive Manager.Step ticks
	// a mod may exceed its step budget before Manager.Step faults it with [ErrStepBudgetExceeded].
	DefaultStepOverrunLimit = 3

	// callTotalRatio is the least number of call limits in the total limit when the host gives none. nsgo-tsx reports a slice that Limits.Call cuts off, and drops without a word one that reaches the end of its CallTotal first, so a runaway timer fails its mod only when a whole call limit is left of the total as it starts. The part of the total where that does not hold is one call limit long; [Manager.Step] counts what a script does there against its step budget.
	callTotalRatio = 10
)

// DefaultModLimits are game-loop-oriented sandbox limits applied when [ManagerOptions.Limits] is nil.
// Compared to [tsx.DefaultLimits], they cut off a runaway call after [DefaultCallLimit],
// bound total asynchronous call duration, and tighten node, timer, fetch, sound, and memory caps.
//
// Because non-zero CallTotal enables wall-clock deadlines in nsgo-tsx, timers (setTimeout/setInterval)
// scheduled during module load are bounded by Load (5s) and timers scheduled inside a hook or Call
// are bounded by CallTotal (1s). Mods should drive long-lived periodic work from onStep, or hosts
// that want unbounded async timers can override Limits.CallTotal to 0.
var DefaultModLimits = tsx.Limits{
	Load:      5 * time.Second,
	Call:      DefaultCallLimit,
	CallTotal: callTotalRatio * DefaultCallLimit,
	Harden:    true,
	Nodes:     4_096,
	Timers:    256,
	Requests:  16,
	Sounds:    64,
	Body:      8 << 20,  // 8 MiB
	Storage:   1 << 20,  // 1 MiB
	Memory:    32 << 20, // 32 MiB
}

// SandboxCaps describes the sandbox enforcement features supported by the current target runtime.
type SandboxCaps struct {
	// CanInterrupt reports whether the JavaScript runtime can preempt a running slice
	// at Limits.Call or via Manager.Interrupt (true on native moejs targets, false on Web).
	CanInterrupt bool
	// MemoryQuota reports whether the JavaScript runtime enforces Limits.Memory heap quotas
	// (true on native moejs targets, false on Web).
	MemoryQuota bool
	// WebIsolated reports whether a Web (GOOS=js) host supports opaque-origin
	// <iframe sandbox="allow-scripts"> isolation with MessageChannel for mods.
	WebIsolated bool
}

// SandboxCapabilities reports which sandbox enforcement features are available on the current target.
func SandboxCapabilities() SandboxCaps {
	return detectSandboxCapabilities()
}

// ModState is the lifecycle state of a managed mod.
type ModState uint8

const (
	// StateDiscovered means the mod manifest was discovered and validated, and is not loaded.
	StateDiscovered ModState = iota
	// StateLoaded means the mod is compiled, running in its sandbox, and receiving hooks.
	StateLoaded
	// StateDisabled means the mod was explicitly disabled and will not be loaded.
	StateDisabled
	// StateFailed means the mod failed to compile, load, or faulted at runtime.
	StateFailed
)

// String returns a human-readable state name.
func (s ModState) String() string {
	switch s {
	case StateDiscovered:
		return "discovered"
	case StateLoaded:
		return "loaded"
	case StateDisabled:
		return "disabled"
	case StateFailed:
		return "failed"
	default:
		return fmt.Sprintf("unknown(%d)", s)
	}
}

// ModInfo is a snapshot of a managed mod's manifest, state, effective capabilities, error, logs, and runtime telemetry.
type ModInfo struct {
	Manifest         ModManifest
	State            ModState
	Enabled          bool
	Capabilities     Capability
	HostCapabilities []string
	Error            error
	Logs             []LogEntry
	Order            int
	// Dir is the mod's directory name inside the discovered mods file system.
	Dir string
	// JSTime is the accumulated elapsed time spent executing JavaScript in this mod's sandbox.
	JSTime time.Duration
	// LastStepDuration is the elapsed duration of this mod's most recent Manager.Step execution.
	LastStepDuration time.Duration
	// BudgetOverruns is the total number of Manager.Step ticks in which this mod exceeded its step budget.
	BudgetOverruns int
}

// ManagerOptions configures a [Manager].
type ManagerOptions struct {
	// Bridge connects mod API calls to the host game.
	Bridge GameBridge
	// StorageKey, when non-empty, persists mod enabled/disabled state in cx.Storage()
	// under "<StorageKey>.enabled.<id>", user load-order preferences under "<StorageKey>.loadOrder",
	// and isolates per-mod CapStorage keys under "<StorageKey>.mod.<id>.<key>".
	StorageKey string
	// GameVersion, when non-empty, checks each discovered mod's manifest.GameVersion constraint.
	GameVersion string
	// Platform overrides the host platform checked against a v2 manifest's platforms list
	// (such as "windows", "macos", "linux", "ios", "android", or "web"). When empty, it
	// defaults to the current runtime platform (mapping "darwin" to "macos" and "js" to "web").
	Platform string
	// Grant, when non-nil, narrows every mod's manifest capabilities to (manifest.Capabilities & *Grant).
	Grant *Capability
	// GrantHost, when non-nil, narrows every mod's manifest host capabilities to those listed here.
	// A nil slice applies no host-level narrowing; a non-nil empty slice ([]string{}) denies all host capabilities.
	GrantHost []string
	// Modules registers host TSX modules that mods can import when granted the module's capability.
	// Each module's functions are registered with [tsx.RegisterFunctions] (or attached to an earlier [RegisterModule] registration with matching signatures).
	Modules []ModModule
	// Capabilities declares the host-defined capabilities that mods may request in mod.yaml.
	Capabilities []HostCapability
	// Limits overrides [DefaultModLimits] for each mod's sandbox.
	Limits *tsx.Limits
	// StepBudget caps the wall-clock duration a single mod may consume during one [Manager.Step] call. On targets with CanInterrupt, the JavaScript the mod ran since the step before, such as its timers and event handlers, counts too.
	// When zero, it is [DefaultStepBudget], or Limits.Call when Limits sets a value other than [DefaultCallLimit].
	// When negative, Manager.Step skips rolling overrun enforcement while still honoring Limits.Call.
	// It never cuts a hook off: Limits.Call does, on targets with CanInterrupt. When Limits is nil
	// (or Limits.Call is zero), a positive StepBudget sets Limits.Call to itself or DefaultCallLimit, whichever is longer.
	StepBudget time.Duration
	// StepOverrunLimit is the number of consecutive [Manager.Step] ticks a mod may exceed StepBudget
	// before Manager.Step faults it with [ErrStepBudgetExceeded]. Zero defaults to [DefaultStepOverrunLimit] (3);
	// a negative value disables consecutive-overrun auto-faulting while still recording ModInfo.BudgetOverruns.
	StepOverrunLimit int
	// MaxLogs caps the number of retained log entries per mod (256 when <= 0).
	MaxLogs int
	// Target is the host this manager loads mods for: TargetGame when empty, or TargetEditor for the editor's script plugins (pkg/editor/scriptplugin). A mod whose manifest names another target fails discovery, installation and reload with [ErrWrongTarget].
	Target Target
	// WebUnisolated opts into running mods in the page's origin on web targets instead of an opaque-origin sandboxed iframe: a mod there can use the page's own APIs (XMLHttpRequest, WebSocket, localStorage) whatever its capabilities say. Without it, web builds run mods in an opaque-origin sandboxed iframe when supported, and fail with ErrWebUnisolated only when iframe isolation is unavailable. Other targets isolate mods in native VMs and ignore it. It is forwarded as tsx.Sandbox.WebUnisolated.
	WebUnisolated bool
	// MergeYAML, when true, enables opt-in additive YAML key/row merging for l10n and datatables
	// layers in [Manager.ContentFS] unless a mod's manifest explicitly sets l10nMerge: replace
	// or datatablesMerge: replace.
	MergeYAML bool
	// DataTableKeys optionally maps a datatables-relative file path (such as "items.yaml") to the
	// column name used to match and replace rows during additive YAML merging (defaults to "id").
	DataTableKeys map[string]string
}

// loadTSXPlugin and monotonicNow are seams for internal unit tests.
var (
	loadTSXPlugin = tsx.Load
	monotonicNow  = time.Now
)

func runtimePlatform() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "js":
		return "web"
	default:
		return runtime.GOOS
	}
}

type managedMod struct {
	manifest     ModManifest
	fsys         fs.FS
	dir          string // the mod's directory in the mods file system, which names its mod.yaml in errors
	order        int
	enabled      bool
	state        ModState
	err          error
	discoveryErr error       // non-nil when the mod failed during discovery and cannot be loaded
	grant        *Capability // optional per-mod grant override
	hostGrantSet bool
	hostGrant    []string // optional per-mod host capability grant override

	scope  *core.Scope
	plugin *tsx.Plugin
	api    *ModAPI
	logs   []LogEntry // preserved across unload/failure for inspection

	jsTime              time.Duration // preserved across unload/failure for inspection
	steppedTime         time.Duration // scriptTime at the end of the last step
	lastStepDuration    time.Duration
	budgetOverruns      int
	consecutiveOverruns int
}

// Manager discovers, validates, loads, isolates, and steps TSX/JS game mods under a [*core.Scope].
// All methods should be called on the engine's goroutine, as NSGo scopes and gameloop.Loop are.
type Manager struct {
	cx               *core.Scope
	opts             ManagerOptions
	mods             map[string]*managedMod
	order            []string
	loadOrderPref    []string
	failed           []*managedMod
	contentSnap      atomic.Pointer[contentSnapshot]
	state            map[string]any
	memStorage       map[string]string
	spawnSeq         uint64
	eventDepth       int
	panelSeq         int
	panelVersion     *core.Signal[int]
	closed           bool
	declaredHostCaps map[string]HostCapability
	hostCapsOrder    []HostCapability
	hostModules      map[string]*boundHostModule
	hostModuleOrder  []string

	// Ephemeral package signing state for feeding compiled mod bundles to tsx.Load.
	trust    *nsgopkg.Trust
	release  ed25519.PrivateKey
	cert     *nsgopkg.Certificate
	buildSeq uint64

	// Reusable per-step callback dispatch state to avoid per-hook closure allocations in Step.
	stepMod   *managedMod
	stepFn    func(float64)
	stepDt    float64
	stepFault error
	stepRun   func()

	// Cross-goroutine lookup state so Manager.Interrupt is race-free from any goroutine.
	interruptMu   sync.RWMutex
	closedFlag    bool
	knownIDs      map[string]struct{}
	activePlugins map[string]*tsx.Plugin
}

// NewManager creates a mod manager scoped to cx. Disposing cx automatically unloads all mods.
//
// Any host modules in opts.Modules are validated against opts.Capabilities and registered with [tsx.RegisterFunctions] (or attached to a prior [RegisterModule] registration). NewManager panics if opts.Capabilities or opts.Modules contain invalid names, duplicates, a name colliding with "game" or "nsgo", or a module without a declared capability.
func NewManager(cx *core.Scope, opts ManagerOptions) *Manager {
	ensureGameModuleRegistered()
	declaredCaps, orderedCaps, modules, moduleOrder, err := validateHostConfig(opts)
	if err != nil {
		panic(err)
	}
	for _, name := range moduleOrder {
		if err := ensureHostModuleRegistered(modules[name]); err != nil {
			panic(err)
		}
	}
	if opts.GrantHost != nil {
		opts.GrantHost = slices.Clone(opts.GrantHost)
	}
	if opts.DataTableKeys != nil {
		opts.DataTableKeys = maps.Clone(opts.DataTableKeys)
	}
	m := &Manager{
		cx:               cx,
		opts:             opts,
		mods:             map[string]*managedMod{},
		state:            map[string]any{},
		memStorage:       map[string]string{},
		panelVersion:     core.NewSignal(cx, 0),
		declaredHostCaps: declaredCaps,
		hostCapsOrder:    orderedCaps,
		hostModules:      modules,
		hostModuleOrder:  moduleOrder,
		knownIDs:         map[string]struct{}{},
		activePlugins:    map[string]*tsx.Plugin{},
	}
	m.loadOrderPref = m.loadLoadOrderPref()
	m.stepRun = m.execStepHook
	m.contentSnap.Store(&contentSnapshot{})
	cx.Cleanup(m.Close)
	return m
}

// HostCapabilities returns a copy of the host capabilities declared in ManagerOptions.Capabilities.
func (m *Manager) HostCapabilities() []HostCapability {
	return slices.Clone(m.hostCapsOrder)
}

func (m *Manager) hostPlatform() string {
	if p := strings.TrimSpace(m.opts.Platform); p != "" {
		return p
	}
	return runtimePlatform()
}

// Discover scans immediate subdirectories of dir for mod.yaml manifests, validates them, resolves dependency order, and registers them with the manager.
func (m *Manager) Discover(dir string) ([]ModManifest, error) {
	info, err := os.Stat(dir)
	if err != nil {
		return nil, fmt.Errorf("modding: discover %q: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("modding: discover %q: not a directory", dir)
	}
	return m.DiscoverFS(os.DirFS(dir))
}

// fixReadManifest is the fix for a mod.yaml that cannot be read.
const fixReadManifest = "check that mod.yaml is a readable file in the mod's directory"

// checkGameVersion reports, as a *loaderr.Error about the manifest's gameVersion, whether host, the game's version, satisfies manifest's gameVersion constraint. A mismatch matches ErrVersionMismatch with errors.Is.
func checkGameVersion(host string, manifest ModManifest) error {
	ok, err := CheckConstraint(host, manifest.GameVersion)
	if err != nil {
		return loaderr.Errorf("gameVersion", "set ManagerOptions.GameVersion to a version such as \"1.2.0\", and write gameVersion as a constraint such as \">=1.2.0\"", "cannot check game version %q against %q: %w", host, manifest.GameVersion, err)
	}
	if !ok {
		return loaderr.Errorf("gameVersion", fmt.Sprintf("install a release of the mod made for game version %s, or remove the mod", host), "%w: mod %q requires game version %s, host is %s", ErrVersionMismatch, manifest.ID, manifest.GameVersion, host)
	}
	return nil
}

// checkPlatform reports, as a *loaderr.Error about the manifest's platforms list, whether host is supported. A mismatch matches ErrUnsupportedPlatform with errors.Is.
func checkPlatform(host string, manifest ModManifest) error {
	if len(manifest.Platforms) == 0 || slices.Contains(manifest.Platforms, host) {
		return nil
	}
	return loaderr.Errorf("platforms", fmt.Sprintf("add %q to platforms or remove the mod on this platform", host), "%w: mod %q does not support platform %q (supports %s)", ErrUnsupportedPlatform, manifest.ID, host, strings.Join(manifest.Platforms, ", "))
}

// checkTarget reports, as a *loaderr.Error about the manifest's target, whether a mod of manifest runs in host. A mismatch matches ErrWrongTarget with errors.Is.
func checkTarget(host Target, manifest ModManifest) error {
	got := manifest.Target.Effective()
	if got == host.Effective() {
		return nil
	}
	fix := "move the mod to the game's mods directory, or set target: editor and put it under editor/plugins/ for the editor"
	if got == TargetEditor {
		fix = "move the editor plugin under the project's editor/plugins/ directory, or remove target: editor to make it a game mod"
	}
	return loaderr.Errorf("target", fix, "%w: mod %q targets %s, this manager loads %s mods", ErrWrongTarget, manifest.ID, got, host.Effective())
}

// validateModFiles verifies that manifest's entry script (if non-empty) and declared contributes directories exist inside sub, have the right file/directory type, and contain no symlinks escaping sub.
func validateModFiles(sub fs.FS, manifest ModManifest, manifestPath string, data []byte) error {
	if manifest.Entry != "" {
		entryPath := path.Clean(manifest.Entry)
		if err := checkConfinedPath(sub, entryPath); err != nil {
			return loaderr.Locate(loaderr.Errorf("entry", "keep entry inside the mod directory without escaping symlinks", "%w: mod %q entry %q: %w", ErrInvalidManifest, manifest.ID, manifest.Entry, err), manifestPath, data, "")
		}
		fi, err := fs.Stat(sub, entryPath)
		if err != nil {
			return loaderr.Locate(loaderr.Errorf("entry", "add the script at this path in the mod's directory, or correct entry", "%w: mod %q entry %q not found: %v", ErrInvalidManifest, manifest.ID, manifest.Entry, err), manifestPath, data, "")
		}
		if fi.IsDir() {
			return loaderr.Locate(loaderr.Errorf("entry", "name the mod's script file, not a directory", "%w: mod %q entry %q is a directory", ErrInvalidManifest, manifest.ID, manifest.Entry), manifestPath, data, "")
		}
	}
	for _, item := range []struct {
		key string
		dir string
	}{
		{"assets", manifest.Contributes.Assets},
		{"scenes", manifest.Contributes.Scenes},
		{"l10n", manifest.Contributes.L10n},
		{"datatables", manifest.Contributes.DataTables},
	} {
		if item.dir == "" {
			continue
		}
		if err := checkNoEscapingSymlinksInDir(sub, item.dir); err != nil {
			field := loaderr.Path("contributes", item.key)
			if errors.Is(err, ErrUnsafePath) {
				return loaderr.Locate(loaderr.Errorf(field, "keep contributed files and symlinks inside the mod directory", "%w: mod %q contributes.%s %q: %w", ErrInvalidManifest, manifest.ID, item.key, item.dir, err), manifestPath, data, "")
			}
			return loaderr.Locate(loaderr.Errorf(field, "create this directory in the mod, or correct contributes", "%w: mod %q contributes.%s %q: %v", ErrInvalidManifest, manifest.ID, item.key, item.dir, err), manifestPath, data, "")
		}
	}
	return nil
}

type scannedMod struct {
	manifest     ModManifest
	fsys         fs.FS
	dir          string
	manifestPath string
	data         []byte
}

// DiscoverFS scans immediate subdirectories of fsys for mod.yaml manifests ([ManifestFile]), validates them, checks GameVersion, platform compatibility, entry files, and contributes directories, resolves dependency order via topological sort, and registers them with the manager. Subdirectories without a manifest are skipped; one that still has only a mod.json fails with [ErrInvalidManifest].
//
// Failures are isolated per mod: a bad manifest, missing entry or contributes directory, unsupported platform, duplicate ID (failing both mods), conflict (failing both mods), unsatisfied or failed dependency, or dependency cycle records that mod as [StateFailed] with its Error on [ModInfo] and continues scanning the rest. Healthy mods are registered and returned in deterministic topological order, and any per-mod failures are returned as a joined error.
//
// If the top-level directory itself cannot be read, existing loaded mods are left untouched.
func (m *Manager) DiscoverFS(fsys fs.FS) ([]ModManifest, error) {
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		return nil, fmt.Errorf("modding: discover: %w", err)
	}

	hostPlatform := m.hostPlatform()
	byIDList := map[string][]*scannedMod{}
	failedIDs := map[string]bool{}
	var failedMods []*managedMod
	var errs []error

	recordFailed := func(dir string, manifest ModManifest, sub fs.FS, failErr error) {
		failedMods = append(failedMods, &managedMod{
			manifest:     manifest,
			fsys:         sub,
			dir:          dir,
			order:        -1,
			enabled:      manifest.ID == "" || m.loadEnabledPref(manifest.ID),
			state:        StateFailed,
			err:          failErr,
			discoveryErr: failErr,
		})
		if manifest.ID != "" {
			failedIDs[manifest.ID] = true
		}
		errs = append(errs, failErr)
	}

	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dirName := entry.Name()
		manifestPath := path.Join(dirName, ManifestFile)
		data, err := fs.ReadFile(fsys, manifestPath)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				// A directory with only the old JSON manifest fails rather than being skipped, so a mod is never silently left out.
				if _, legacyErr := fs.Stat(fsys, path.Join(dirName, legacyManifestFile)); legacyErr == nil {
					recordFailed(dirName, ModManifest{}, nil, fmt.Errorf("%w: %s: mod.json is no longer read; rewrite it as %s", ErrInvalidManifest, dirName, ManifestFile))
				}
				continue
			}
			recordFailed(dirName, ModManifest{}, nil, loaderr.Locate(fmt.Errorf("read: %w", err), manifestPath, nil, fixReadManifest))
			continue
		}
		manifest, err := ParseManifest(data)
		if err != nil {
			recordFailed(dirName, ModManifest{}, nil, loaderr.WithFile(err, manifestPath))
			continue
		}
		if m.opts.GameVersion != "" && manifest.GameVersion != "" {
			if err := checkGameVersion(m.opts.GameVersion, manifest); err != nil {
				recordFailed(dirName, manifest, nil, loaderr.Locate(err, manifestPath, data, ""))
				continue
			}
		}
		if err := checkTarget(m.opts.Target, manifest); err != nil {
			recordFailed(dirName, manifest, nil, loaderr.Locate(err, manifestPath, data, ""))
			continue
		}
		if err := checkPlatform(hostPlatform, manifest); err != nil {
			recordFailed(dirName, manifest, nil, loaderr.Locate(err, manifestPath, data, ""))
			continue
		}
		sub, err := fs.Sub(fsys, dirName)
		if err != nil {
			recordFailed(dirName, manifest, nil, fmt.Errorf("modding: open mod dir %q: %w", dirName, err))
			continue
		}
		if err := validateModFiles(sub, manifest, manifestPath, data); err != nil {
			recordFailed(dirName, manifest, sub, err)
			continue
		}
		byIDList[manifest.ID] = append(byIDList[manifest.ID], &scannedMod{
			manifest:     manifest,
			fsys:         sub,
			dir:          dirName,
			manifestPath: manifestPath,
			data:         data,
		})
	}

	// Duplicate IDs fail every mod claiming that ID without aborting the scan.
	candidates := make(map[string]*scannedMod, len(byIDList))
	for _, id := range slices.Sorted(maps.Keys(byIDList)) {
		group := byIDList[id]
		if len(group) == 1 {
			candidates[id] = group[0]
			continue
		}
		first := group[0]
		// Record duplicates after the first ahead of the first in errs so errors.As(&loadErr) points at the duplicate file, matching prior behavior.
		for _, dup := range group[1:] {
			dupErr := loaderr.Locate(loaderr.Errorf("id", fmt.Sprintf("give each mod its own id; %s already uses this one", first.manifestPath), "%w: %q", ErrDuplicateMod, id), dup.manifestPath, dup.data, "")
			recordFailed(dup.dir, dup.manifest, dup.fsys, dupErr)
		}
		firstErr := loaderr.Locate(loaderr.Errorf("id", fmt.Sprintf("give each mod its own id; %s also uses this one", group[1].manifestPath), "%w: %q", ErrDuplicateMod, id), first.manifestPath, first.data, "")
		recordFailed(first.dir, first.manifest, first.fsys, firstErr)
	}

	// Conflicts among remaining candidates fail both sides symmetrically.
	conflictErrs := map[string]error{}
	for _, id := range slices.Sorted(maps.Keys(candidates)) {
		c := candidates[id]
		for _, conflictID := range slices.Sorted(maps.Keys(c.manifest.Conflicts)) {
			other, ok := candidates[conflictID]
			if !ok {
				continue
			}
			constraint := c.manifest.Conflicts[conflictID]
			matches, err := CheckConstraint(other.manifest.Version, constraint)
			if err != nil || !matches {
				continue
			}
			if _, exists := conflictErrs[id]; !exists {
				conflictErrs[id] = loaderr.Locate(
					loaderr.Errorf(loaderr.Path("conflicts", conflictID), fmt.Sprintf("remove or disable either %q or %q", id, conflictID), "%w: mod %q conflicts with %q (%s, found %s)", ErrConflictingMods, id, conflictID, constraint, other.manifest.Version),
					c.manifestPath, c.data, "",
				)
			}
			if _, exists := conflictErrs[conflictID]; !exists {
				conflictErrs[conflictID] = fmt.Errorf("%w: mod %q conflicts with %q (%s, found %s)", ErrConflictingMods, conflictID, id, constraint, other.manifest.Version)
			}
		}
	}
	for _, id := range slices.Sorted(maps.Keys(conflictErrs)) {
		c := candidates[id]
		delete(candidates, id)
		recordFailed(c.dir, c.manifest, c.fsys, conflictErrs[id])
	}

	// Iteratively fail mods whose required dependencies are missing, failed, or version-mismatched,
	// or whose present optional dependencies fail their version constraint.
	for {
		changed := false
		for _, id := range slices.Sorted(maps.Keys(candidates)) {
			c := candidates[id]
			var depErr error
			for _, depID := range slices.Sorted(maps.Keys(c.manifest.Dependencies)) {
				if failedIDs[depID] {
					depErr = fmt.Errorf("%w: mod %q depends on failed mod %q", ErrModFailed, id, depID)
					break
				}
				dep, ok := candidates[depID]
				if !ok {
					depErr = fmt.Errorf("%w: mod %q requires missing dependency %q", ErrMissingDependency, id, depID)
					break
				}
				constraint := c.manifest.Dependencies[depID]
				okVer, err := CheckConstraint(dep.manifest.Version, constraint)
				if err != nil {
					depErr = fmt.Errorf("%w: mod %q dependency %q: %v", ErrInvalidManifest, id, depID, err)
					break
				}
				if !okVer {
					depErr = fmt.Errorf("%w: mod %q requires %q %s, found %s", ErrVersionMismatch, id, depID, constraint, dep.manifest.Version)
					break
				}
			}
			if depErr == nil {
				for _, depID := range slices.Sorted(maps.Keys(c.manifest.OptionalDependencies)) {
					dep, ok := candidates[depID]
					if !ok {
						// Absent or failed optional dependencies are ignored.
						continue
					}
					constraint := c.manifest.OptionalDependencies[depID]
					okVer, err := CheckConstraint(dep.manifest.Version, constraint)
					if err != nil {
						depErr = fmt.Errorf("%w: mod %q optional dependency %q: %v", ErrInvalidManifest, id, depID, err)
						break
					}
					if !okVer {
						depErr = fmt.Errorf("%w: mod %q optionally requires %q %s, found %s", ErrVersionMismatch, id, depID, constraint, dep.manifest.Version)
						break
					}
				}
			}
			if depErr != nil {
				delete(candidates, id)
				recordFailed(c.dir, c.manifest, c.fsys, depErr)
				changed = true
			}
		}
		if !changed {
			break
		}
	}

	// Topologically sort remaining candidates (required + present optional dependencies) and isolate any cycle.
	candIDs := slices.Sorted(maps.Keys(candidates))
	inDegree := make(map[string]int, len(candIDs))
	dependents := make(map[string][]string, len(candIDs))
	for _, id := range candIDs {
		c := candidates[id]
		for _, depID := range slices.Sorted(maps.Keys(c.manifest.Dependencies)) {
			dependents[depID] = append(dependents[depID], id)
			inDegree[id]++
		}
		for _, depID := range slices.Sorted(maps.Keys(c.manifest.OptionalDependencies)) {
			if _, ok := candidates[depID]; ok {
				dependents[depID] = append(dependents[depID], id)
				inDegree[id]++
			}
		}
	}

	rank := buildLoadOrderRank(m.loadOrderPref)
	var ready []string
	for _, id := range candIDs {
		if inDegree[id] == 0 {
			ready = insertReadyOrdered(ready, id, rank)
		}
	}
	ordered := make([]ModManifest, 0, len(candIDs))
	for len(ready) > 0 {
		curr := ready[0]
		ready = ready[1:]
		ordered = append(ordered, candidates[curr].manifest)
		for _, next := range dependents[curr] {
			inDegree[next]--
			if inDegree[next] == 0 {
				ready = insertReadyOrdered(ready, next, rank)
			}
		}
	}
	if len(ordered) != len(candIDs) {
		var cyclic []string
		for _, id := range candIDs {
			if inDegree[id] > 0 {
				cyclic = append(cyclic, id)
			}
		}
		cycleErr := fmt.Errorf("%w: cycle involving [%s]", ErrCyclicDependency, strings.Join(cyclic, ", "))
		for _, id := range cyclic {
			c := candidates[id]
			recordFailed(c.dir, c.manifest, c.fsys, cycleErr)
		}
	}

	// Replace the registry with healthy mods in load order and isolated failed mods.
	m.unloadAll()
	m.mods = make(map[string]*managedMod, len(ordered)+len(failedMods))
	m.order = make([]string, 0, len(ordered))

	for i, manifest := range ordered {
		c := candidates[manifest.ID]
		enabled := m.loadEnabledPref(manifest.ID)
		state := StateDiscovered
		if !enabled {
			state = StateDisabled
		}
		m.mods[manifest.ID] = &managedMod{
			manifest: manifest,
			fsys:     c.fsys,
			dir:      c.dir,
			order:    i,
			enabled:  enabled,
			state:    state,
		}
		m.order = append(m.order, manifest.ID)
	}

	slices.SortFunc(failedMods, func(a, b *managedMod) int {
		if c := strings.Compare(a.dir, b.dir); c != 0 {
			return c
		}
		return strings.Compare(a.manifest.ID, b.manifest.ID)
	})
	m.failed = failedMods
	for _, fm := range failedMods {
		if fm.manifest.ID != "" {
			if _, exists := m.mods[fm.manifest.ID]; !exists {
				m.mods[fm.manifest.ID] = fm
			}
		}
	}
	m.syncKnownIDs()
	m.refreshContentOverlay()

	return slices.Clone(ordered), errors.Join(errs...)
}

// Install validates a single mod directory on disk and installs or updates it in the manager
// without disturbing unrelated mods. If a mod with the same ID is already registered, its
// running instance (if any) is unloaded and replaced. Call [Manager.Load] or [Manager.LoadAll]
// to start the installed mod.
func (m *Manager) Install(dir string) (ModManifest, error) {
	if m.closed {
		return ModManifest{}, errors.New("modding: manager is closed")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return ModManifest{}, fmt.Errorf("modding: install %q: %w", dir, err)
	}
	if !info.IsDir() {
		return ModManifest{}, fmt.Errorf("modding: install %q: not a directory", dir)
	}
	return m.InstallFS(os.DirFS(dir), filepath.Base(filepath.Clean(dir)))
}

// InstallFS validates a single mod rooted at fsys and installs or updates it in the manager
// without disturbing unrelated mods. dirName labels the mod directory in manifest errors.
// Dependency order across all registered mods is re-validated; if validation fails, existing
// mods remain untouched.
func (m *Manager) InstallFS(fsys fs.FS, dirName string) (ModManifest, error) {
	if m.closed {
		return ModManifest{}, errors.New("modding: manager is closed")
	}
	manifest, err := m.validateModFS(fsys, dirName)
	if err != nil {
		return ModManifest{}, err
	}
	if err := m.installValidated([]validatedMod{{
		manifest: manifest,
		fsys:     fsys,
		dir:      dirName,
	}}); err != nil {
		return ModManifest{}, err
	}
	return manifest, nil
}

// Uninstall unloads mod id (if loaded) and removes it from the manager.
func (m *Manager) Uninstall(id string) error {
	if m.closed {
		return errors.New("modding: manager is closed")
	}
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	m.unloadMod(mod)
	delete(m.mods, id)
	m.order = slices.DeleteFunc(m.order, func(existing string) bool { return existing == id })
	m.failed = slices.DeleteFunc(m.failed, func(existing *managedMod) bool { return existing.manifest.ID == id })
	for i, existing := range m.order {
		if other := m.mods[existing]; other != nil {
			other.order = i
		}
	}
	m.syncKnownIDs()
	m.refreshContentOverlay()
	return nil
}

type validatedMod struct {
	manifest ModManifest
	fsys     fs.FS
	dir      string
}

func (m *Manager) validateModFS(fsys fs.FS, dirName string) (ModManifest, error) {
	manifestPath := ManifestFile
	if dirName != "" && dirName != "." {
		manifestPath = path.Join(dirName, ManifestFile)
	}
	data, err := fs.ReadFile(fsys, ManifestFile)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if _, legacyErr := fs.Stat(fsys, legacyManifestFile); legacyErr == nil {
				return ModManifest{}, fmt.Errorf("%w: %s: mod.json is no longer read; rewrite it as %s", ErrInvalidManifest, dirName, ManifestFile)
			}
			return ModManifest{}, loaderr.Locate(fmt.Errorf("%w: %w", ErrInvalidManifest, err), manifestPath, nil, fixReadManifest)
		}
		return ModManifest{}, loaderr.Locate(fmt.Errorf("read: %w", err), manifestPath, nil, fixReadManifest)
	}
	manifest, err := ParseManifest(data)
	if err != nil {
		return ModManifest{}, loaderr.WithFile(err, manifestPath)
	}
	if m.opts.GameVersion != "" && manifest.GameVersion != "" {
		if err := checkGameVersion(m.opts.GameVersion, manifest); err != nil {
			return ModManifest{}, loaderr.Locate(err, manifestPath, data, "")
		}
	}
	if err := checkTarget(m.opts.Target, manifest); err != nil {
		return ModManifest{}, loaderr.Locate(err, manifestPath, data, "")
	}
	if err := checkPlatform(m.hostPlatform(), manifest); err != nil {
		return ModManifest{}, loaderr.Locate(err, manifestPath, data, "")
	}
	if err := validateModFiles(fsys, manifest, manifestPath, data); err != nil {
		return ModManifest{}, err
	}
	return manifest, nil
}

// installValidated installs or updates a validated set of mods atomically after verifying
// topological dependency order against all already-registered mods.
func (m *Manager) installValidated(incoming []validatedMod) error {
	if len(incoming) == 0 {
		return nil
	}
	incomingByID := make(map[string]validatedMod, len(incoming))
	for _, item := range incoming {
		if _, dup := incomingByID[item.manifest.ID]; dup {
			return fmt.Errorf("%w: %q", ErrDuplicateMod, item.manifest.ID)
		}
		incomingByID[item.manifest.ID] = item
	}

	manifests := make([]ModManifest, 0, len(m.mods)+len(incoming))
	for id, existing := range m.mods {
		if existing.discoveryErr != nil {
			continue
		}
		if _, replaced := incomingByID[id]; replaced {
			continue
		}
		manifests = append(manifests, existing.manifest)
	}
	for _, item := range incoming {
		manifests = append(manifests, item.manifest)
	}

	ordered, err := resolveOrderWithPreference(manifests, m.loadOrderPref)
	if err != nil {
		return err
	}

	for _, item := range incoming {
		m.failed = slices.DeleteFunc(m.failed, func(existing *managedMod) bool { return existing.manifest.ID == item.manifest.ID })
		if existing, ok := m.mods[item.manifest.ID]; ok {
			if existing.state == StateLoaded {
				m.unloadMod(existing)
			}
			existing.manifest = item.manifest
			existing.fsys = item.fsys
			existing.dir = item.dir
			existing.discoveryErr = nil
			if existing.enabled {
				existing.state = StateDiscovered
			} else {
				existing.state = StateDisabled
			}
			existing.err = nil
			continue
		}
		enabled := m.loadEnabledPref(item.manifest.ID)
		state := StateDiscovered
		if !enabled {
			state = StateDisabled
		}
		m.mods[item.manifest.ID] = &managedMod{
			manifest: item.manifest,
			fsys:     item.fsys,
			dir:      item.dir,
			enabled:  enabled,
			state:    state,
		}
	}

	m.order = m.order[:0]
	for i, manifest := range ordered {
		if mod := m.mods[manifest.ID]; mod != nil {
			mod.order = i
		}
		m.order = append(m.order, manifest.ID)
	}
	m.syncKnownIDs()
	m.refreshContentOverlay()
	return nil
}

// SetGrant sets a per-mod capability grant for id, further narrowing its manifest capabilities (and ManagerOptions.Grant if set).
//
// On a loaded mod it takes effect at once (#546): the game module checks the new capabilities from the next call, revoking [CapUI] removes the panels the mod mounted, and when the change reaches what the sandbox itself enforces ([CapAudio], [CapStorage]), the mod is unloaded and loaded again with a sandbox built for them, running its entry script again. The error is that load's.
func (m *Manager) SetGrant(id string, caps Capability) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	c := caps
	mod.grant = &c
	if mod.state != StateLoaded || mod.api == nil {
		return nil
	}
	prev := mod.api.caps
	next := m.effectiveCapabilities(mod)
	mod.api.caps = next
	// A mod that loses CapUI could no longer unmount its panels, so they go with the capability.
	if next&CapUI == 0 && len(mod.api.panels) > 0 {
		mod.api.panels = nil
		m.notifyPanelsChanged()
	}
	if prev&sandboxCapabilities == next&sandboxCapabilities {
		return nil
	}
	m.unloadMod(mod)
	mod.state = StateDiscovered
	mod.err = nil
	return m.Load(id)
}

// sandboxCapabilities are the capabilities the tsx sandbox enforces itself, which loadSingle bakes into a mod's sandbox: changing them needs a new sandbox.
const sandboxCapabilities = CapAudio | CapStorage

// SetHostGrant sets a per-mod host capability grant for id, further narrowing its manifest host capabilities (and ManagerOptions.GrantHost if non-nil).
// Passing nil or an empty slice revokes all host capabilities for id.
//
// On a loaded mod it takes effect at once: host module trampolines and [ModAPI.RequireHost] enforce the narrowed host capabilities from the next call. On subsequent loads or reloads, the mod's sandbox module import allowlist also reflects the grant.
func (m *Manager) SetHostGrant(id string, caps []string) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	mod.hostGrantSet = true
	mod.hostGrant = slices.Clone(caps)
	if mod.state != StateLoaded || mod.api == nil {
		return nil
	}
	mod.api.setHostCapabilities(m.effectiveHostCapabilities(mod))
	return nil
}

// Enable marks mod id as enabled and persists the preference when StorageKey is configured.
func (m *Manager) Enable(id string) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	mod.enabled = true
	if mod.state == StateDisabled {
		mod.state = StateDiscovered
		mod.err = nil
	}
	return m.saveEnabledPref(id, true)
}

// Disable marks mod id as disabled, unloads it if currently loaded, and persists the preference
// when StorageKey is configured.
func (m *Manager) Disable(id string) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	mod.enabled = false
	if mod.state == StateLoaded {
		m.unloadMod(mod)
	}
	if mod.discoveryErr == nil {
		mod.state = StateDisabled
		mod.err = nil
	}
	m.refreshContentOverlay()
	return m.saveEnabledPref(id, false)
}

// SetLoadOrder sets the user-defined mod load-order preference used as the topological
// tie-breaker for independent mods. Earlier IDs load first; later IDs load later and win
// content overrides in [Manager.ContentFS]. Hard required dependencies and present optional
// dependencies remain authoritative even if ids requests the reverse order.
//
// Duplicate and blank IDs are ignored while preserving first-seen order; unknown IDs are
// retained so reinstalling a mod restores its position. Passing an empty slice resets the
// preference to default lexicographical tie-breaking. When [ManagerOptions.StorageKey] is
// configured, the preference is persisted in cx.Storage() under "<StorageKey>.loadOrder".
func (m *Manager) SetLoadOrder(ids []string) error {
	if m.closed {
		return errors.New("modding: manager is closed")
	}
	norm := normalizeLoadOrderIDs(ids)

	// Re-resolve current healthy mods under the new preference before mutating state.
	manifests := make([]ModManifest, 0, len(m.order))
	for _, id := range m.order {
		if mod := m.mods[id]; mod != nil && mod.discoveryErr == nil {
			manifests = append(manifests, mod.manifest)
		}
	}
	ordered, err := resolveOrderWithPreference(manifests, norm)
	if err != nil {
		return err
	}
	if err := m.saveLoadOrderPref(norm); err != nil {
		return err
	}
	m.loadOrderPref = norm
	m.order = m.order[:0]
	hasPanels := false
	for i, manifest := range ordered {
		if mod := m.mods[manifest.ID]; mod != nil {
			mod.order = i
			if mod.state == StateLoaded && mod.api != nil && len(mod.api.panels) > 0 {
				hasPanels = true
			}
		}
		m.order = append(m.order, manifest.ID)
	}
	m.refreshContentOverlay()
	if hasPanels {
		m.notifyPanelsChanged()
	}
	return nil
}

// LoadOrder returns the current effective load order of all registered healthy mods.
func (m *Manager) LoadOrder() []string {
	return slices.Clone(m.order)
}

func normalizeLoadOrderIDs(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	seen := make(map[string]struct{}, len(ids))
	out := make([]string, 0, len(ids))
	for _, raw := range ids {
		id := strings.TrimSpace(raw)
		if id == "" {
			continue
		}
		if _, dup := seen[id]; dup {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// LoadAll loads all enabled discovered mods in deterministic topological order.
// A failure in one mod is isolated (marking that mod StateFailed) and does not prevent
// sibling mods from loading. Returns a joined error if any mod failed.
func (m *Manager) LoadAll() error {
	var errs []error
	for _, id := range m.order {
		mod := m.mods[id]
		if !mod.enabled {
			mod.state = StateDisabled
			continue
		}
		if mod.state == StateLoaded {
			continue
		}
		if err := m.Load(id); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// Load compiles and starts mod id in its sandbox (or activates its contributed content for
// content-only v2 mods without an entry script). Any required dependencies and present enabled
// optional dependencies not yet loaded are loaded first. Compilation, entry execution, or panic
// failures are caught cleanly, marking the mod StateFailed without crashing the host or other mods.
func (m *Manager) Load(id string) error {
	if m.closed {
		return errors.New("modding: manager is closed")
	}
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if mod.discoveryErr != nil {
		mod.state = StateFailed
		mod.err = mod.discoveryErr
		return mod.discoveryErr
	}
	if !mod.enabled {
		return fmt.Errorf("%w: %q", ErrModDisabled, id)
	}
	if mod.state == StateLoaded {
		return nil
	}

	// Ensure required dependencies are loaded first in deterministic order.
	for _, depID := range slices.Sorted(maps.Keys(mod.manifest.Dependencies)) {
		dep, exists := m.mods[depID]
		if !exists {
			err := fmt.Errorf("%w: mod %q requires missing dependency %q", ErrMissingDependency, id, depID)
			mod.state = StateFailed
			mod.err = err
			return err
		}
		if !dep.enabled {
			err := fmt.Errorf("%w: mod %q requires disabled dependency %q", ErrModDisabled, id, depID)
			mod.state = StateFailed
			mod.err = err
			return err
		}
		if dep.state == StateFailed {
			err := fmt.Errorf("%w: mod %q depends on failed mod %q", ErrModFailed, id, depID)
			mod.state = StateFailed
			mod.err = err
			return err
		}
		if dep.state != StateLoaded {
			if err := m.Load(depID); err != nil {
				depErr := fmt.Errorf("%w: mod %q dependency %q failed: %v", ErrModFailed, id, depID, err)
				mod.state = StateFailed
				mod.err = depErr
				return depErr
			}
		}
	}

	// Load present, enabled optional dependencies first; absent, disabled, or failing ones do not block id.
	for _, optID := range slices.Sorted(maps.Keys(mod.manifest.OptionalDependencies)) {
		opt, exists := m.mods[optID]
		if !exists || !opt.enabled || opt.discoveryErr != nil || opt.state == StateFailed || opt.state == StateLoaded {
			continue
		}
		_ = m.Load(optID)
	}

	return m.loadSingle(mod)
}

func (m *Manager) loadSingle(mod *managedMod) (loadErr error) {
	// Reset previous logs and telemetry for a fresh load.
	mod.logs = nil
	mod.err = nil
	mod.jsTime = 0
	mod.lastStepDuration = 0
	mod.budgetOverruns = 0
	mod.consecutiveOverruns = 0

	// Content-only v2 mods declare contributes without an entry script; activate them directly without a TSX sandbox.
	if mod.manifest.Entry == "" {
		mod.state = StateLoaded
		mod.err = nil
		m.refreshContentOverlay()
		return nil
	}

	// Fail only this mod if its manifest requests a host capability not declared on this manager.
	for _, hc := range mod.manifest.HostCapabilities {
		if _, declared := m.declaredHostCaps[hc]; !declared {
			err := fmt.Errorf("modding: load mod %q: %w: %q", mod.manifest.ID, ErrUnknownCapability, hc)
			mod.state = StateFailed
			mod.err = err
			return err
		}
	}

	// Compile the mod bundle from its directory FS (handles TSX, TS, JSX, JS, and relative imports).
	code, err := bundler.Compile(mod.fsys, path.Clean(mod.manifest.Entry))
	if err != nil {
		err = fmt.Errorf("modding: compile mod %q: %w", mod.manifest.ID, err)
		mod.state = StateFailed
		mod.err = err
		return err
	}

	effCaps := m.effectiveCapabilities(mod)
	effHostCaps := m.effectiveHostCapabilities(mod)
	verifiedPkg, err := m.buildPackage(mod.manifest, code, effCaps)
	if err != nil {
		err = fmt.Errorf("modding: package mod %q: %w", mod.manifest.ID, err)
		mod.state = StateFailed
		mod.err = err
		return err
	}

	var modScope *core.Scope
	m.cx.Run(func() {
		modScope = m.cx.Child()
	})
	api := &ModAPI{
		manifest:   mod.manifest,
		caps:       effCaps,
		hostCaps:   effHostCaps,
		manager:    m,
		scope:      modScope,
		eventHooks: map[string][]*eventHook{},
	}

	limits := m.effectiveLimits()
	sandbox := tsx.Sandbox{
		Limits:         &limits,
		Modules:        m.sandboxModules(effHostCaps),
		Storage:        m.sandboxStoragePartition(mod.manifest.ID),
		DisableStorage: !effCaps.Has(CapStorage),
		WebUnisolated:  m.opts.WebUnisolated,
		OnError: func(err error) {
			if m.closed || mod.api != api || mod.state != StateLoaded {
				return
			}
			if err == nil {
				err = tsx.ErrInterrupted
			}
			m.failMod(mod, err)
		},
		OnStop: func(err error) {
			if m.closed || mod.api != api || mod.state != StateLoaded {
				return
			}
			if errors.Is(err, tsx.ErrPluginClosed) || errors.Is(err, tsx.ErrViewClosed) {
				return
			}
			if err == nil {
				err = tsx.ErrInterrupted
			}
			m.failMod(mod, err)
		},
	}

	var plugin *tsx.Plugin
	modScope.Run(func() {
		sessionKey.Provide(modScope, api)
		defer func() {
			if r := recover(); r != nil {
				if e, ok := r.(error); ok {
					loadErr = e
				} else {
					loadErr = fmt.Errorf("modding: mod %q panicked during load: %v", mod.manifest.ID, r)
				}
			}
		}()
		ensureGameModuleRegistered()
		plugin, loadErr = loadTSXPlugin(modScope, verifiedPkg, sandbox)
	})

	if loadErr != nil {
		if errors.Is(loadErr, tsx.ErrUnisolated) && !m.opts.WebUnisolated {
			loadErr = fmt.Errorf("%w: %w", ErrWebUnisolated, loadErr)
		}
		mod.logs = slices.Clone(api.logs)
		hadPanels := api.cleanup()
		modScope.Dispose()
		mod.scope = nil
		mod.plugin = nil
		mod.api = nil
		mod.state = StateFailed
		mod.err = fmt.Errorf("modding: load mod %q: %w", mod.manifest.ID, loadErr)
		if hadPanels {
			m.notifyPanelsChanged()
		}
		m.refreshContentOverlay()
		return mod.err
	}

	mod.scope = modScope
	mod.plugin = plugin
	mod.steppedTime = scriptTime(plugin)
	mod.api = api
	mod.state = StateLoaded
	mod.err = nil
	m.setActivePlugin(mod.manifest.ID, plugin)
	m.refreshContentOverlay()
	return nil
}

func (m *Manager) effectiveLimits() tsx.Limits {
	return sandboxLimits(m.opts.Limits, m.opts.StepBudget)
}

func (m *Manager) effectiveStepBudget() time.Duration {
	return stepBudgetFor(m.opts.Limits, m.opts.StepBudget)
}

// sandboxLimits resolves the limits of a mod's or gameplay script's sandbox from its host's Limits and StepBudget options.
func sandboxLimits(custom *tsx.Limits, stepBudget time.Duration) tsx.Limits {
	limits := DefaultModLimits
	if custom != nil {
		limits = *custom
		if stepBudget > 0 && limits.Call == 0 {
			limits.Call = max(stepBudget, DefaultCallLimit)
		}
		return limits
	}
	if stepBudget > 0 {
		limits.Call = max(stepBudget, DefaultCallLimit)
		if limits.CallTotal > 0 && limits.CallTotal < limits.Call*callTotalRatio {
			limits.CallTotal = limits.Call * callTotalRatio
		}
	}
	return limits
}

// stepBudgetFor resolves the step budget from a host's Limits and StepBudget options; zero means no budget. Limits copied from [DefaultModLimits] with other fields changed keep [DefaultStepBudget].
func stepBudgetFor(custom *tsx.Limits, stepBudget time.Duration) time.Duration {
	switch {
	case stepBudget < 0:
		return 0
	case stepBudget > 0:
		return stepBudget
	case custom == nil || custom.Call == DefaultCallLimit:
		return DefaultStepBudget
	default:
		return custom.Call
	}
}

// scriptTime is the time plugin has spent in JavaScript, for what it runs between two steps to count against its step budget. It is zero on the web, where no limit cuts JavaScript off and an isolated frame's may not hold the game up.
func scriptTime(plugin *tsx.Plugin) time.Duration {
	if plugin == nil || runtime.GOOS == "js" {
		return 0
	}
	d, _ := plugin.JSTime()
	return d
}

func (m *Manager) effectiveStepOverrunLimit() int {
	if m.opts.StepOverrunLimit < 0 {
		return 0
	}
	if m.opts.StepOverrunLimit > 0 {
		return m.opts.StepOverrunLimit
	}
	return DefaultStepOverrunLimit
}

// Interrupt halts a running mod's sandbox with err (or [tsx.ErrInterrupted] when err is nil).
// It is safe to call from any goroutine, including a watchdog preempting a runaway hook on
// targets with [SandboxCaps.CanInterrupt]. Once interrupted, the mod stops running hooks and
// transitions to [StateFailed] on the engine goroutine.
func (m *Manager) Interrupt(id string, err error) error {
	if err == nil {
		err = tsx.ErrInterrupted
	}
	m.interruptMu.RLock()
	closed := m.closedFlag
	_, known := m.knownIDs[id]
	plugin := m.activePlugins[id]
	m.interruptMu.RUnlock()
	if closed {
		return errors.New("modding: manager is closed")
	}
	if !known {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if plugin == nil {
		return fmt.Errorf("modding: mod %q is not loaded", id)
	}
	plugin.Interrupt(err)
	return nil
}

func (m *Manager) syncKnownIDs() {
	m.interruptMu.Lock()
	clear(m.knownIDs)
	for id := range m.mods {
		if id != "" {
			m.knownIDs[id] = struct{}{}
		}
	}
	for id := range m.activePlugins {
		if _, ok := m.knownIDs[id]; !ok {
			delete(m.activePlugins, id)
		}
	}
	m.interruptMu.Unlock()
}

func (m *Manager) setActivePlugin(id string, plugin *tsx.Plugin) {
	m.interruptMu.Lock()
	if plugin == nil {
		delete(m.activePlugins, id)
	} else {
		m.activePlugins[id] = plugin
	}
	m.interruptMu.Unlock()
}

// Unload stops mod id, removes all of its hooks and UI panels, and disposes its sandbox scope.
func (m *Manager) Unload(id string) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	m.unloadMod(mod)
	if mod.discoveryErr != nil {
		mod.state = StateFailed
		mod.err = mod.discoveryErr
	} else if mod.enabled {
		mod.state = StateDiscovered
		mod.err = nil
	} else {
		mod.state = StateDisabled
		mod.err = nil
	}
	m.refreshContentOverlay()
	return nil
}

// Reload re-reads mod id's manifest if present, validates it, then unloads the mod and loads it fresh from its FS.
//
// A manifest that cannot be read or fails validation (bad syntax, changed ID, incompatible game version, unsupported platform, missing entry/contributes, or unresolvable dependencies/conflicts) is reported without unloading, so the previously loaded version keeps running (#546). A mod whose mod.yaml has been replaced by a mod.json is refused the same way with [ErrInvalidManifest], as [Manager.DiscoverFS] refuses it.
func (m *Manager) Reload(id string) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if mod.discoveryErr != nil {
		return mod.discoveryErr
	}
	if !mod.enabled {
		return fmt.Errorf("%w: %q", ErrModDisabled, id)
	}
	manifestPath := path.Join(mod.dir, ManifestFile)
	data, readErr := fs.ReadFile(mod.fsys, ManifestFile)
	if errors.Is(readErr, fs.ErrNotExist) {
		if _, legacyErr := fs.Stat(mod.fsys, legacyManifestFile); legacyErr == nil {
			return fmt.Errorf("%w: mod %q: mod.json is no longer read; rewrite it as %s", ErrInvalidManifest, id, ManifestFile)
		}
	}
	if readErr != nil && !errors.Is(readErr, fs.ErrNotExist) {
		return loaderr.Locate(fmt.Errorf("read: %w", readErr), manifestPath, nil, fixReadManifest)
	}
	var (
		newManifest ModManifest
		ordered     []ModManifest
	)
	if readErr == nil {
		manifest, err := ParseManifest(data)
		if err != nil {
			return loaderr.WithFile(err, manifestPath)
		}
		if manifest.ID != id {
			return loaderr.Locate(loaderr.Errorf("id", fmt.Sprintf("put the id back to %q; a mod keeps its id across reloads, so call DiscoverFS again to load it under a new one", id), "%w: mod %q manifest id changed to %q", ErrInvalidManifest, id, manifest.ID), manifestPath, data, "")
		}
		// Re-apply the checks DiscoverFS made, so a mod updated on disk cannot
		// load against an incompatible game version, platform, files, or dependencies.
		if m.opts.GameVersion != "" && manifest.GameVersion != "" {
			if err := checkGameVersion(m.opts.GameVersion, manifest); err != nil {
				return loaderr.Locate(err, manifestPath, data, "")
			}
		}
		if err := checkTarget(m.opts.Target, manifest); err != nil {
			return loaderr.Locate(err, manifestPath, data, "")
		}
		if err := checkPlatform(m.hostPlatform(), manifest); err != nil {
			return loaderr.Locate(err, manifestPath, data, "")
		}
		if err := validateModFiles(mod.fsys, manifest, manifestPath, data); err != nil {
			return err
		}
		manifests := make([]ModManifest, 0, len(m.mods))
		for otherID, other := range m.mods {
			if otherID == id || other.manifest.ID == "" || other.discoveryErr != nil {
				continue
			}
			manifests = append(manifests, other.manifest)
		}
		manifests = append(manifests, manifest)
		resolved, err := resolveOrderWithPreference(manifests, m.loadOrderPref)
		if err != nil {
			return err
		}
		newManifest, ordered = manifest, resolved
	}

	m.unloadMod(mod)
	if readErr == nil {
		mod.manifest = newManifest
		// A reload may change dependencies; adopt the resolved order so Step,
		// Emit, and ContentFS keep running in topological order.
		m.order = m.order[:0]
		for i := range ordered {
			entryID := ordered[i].ID
			if other := m.mods[entryID]; other != nil {
				other.order = i
			}
			m.order = append(m.order, entryID)
		}
	}
	mod.state = StateDiscovered
	mod.err = nil
	m.refreshContentOverlay()
	return m.Load(id)
}

// Step invokes all loaded mods' onStep (and registerHook("step", ...)) callbacks in
// deterministic load order, tracking per-mod step duration and enforcing per-step time
// budgets, which include a mod's timers and event handlers since the step before, and consecutive overrun strike thresholds. A runtime error, budget overrun,
// or panic inside one mod isolates and marks that mod StateFailed without interrupting other mods.
func (m *Manager) Step(dt time.Duration) {
	if m.closed {
		return
	}
	dtSec := dt.Seconds()
	stepBudget := m.effectiveStepBudget()
	overrunLimit := m.effectiveStepOverrunLimit()
	for _, id := range m.order {
		mod := m.mods[id]
		if mod == nil || mod.state != StateLoaded || mod.api == nil {
			continue
		}
		if m.failIfStopped(mod) {
			continue
		}
		hooks := mod.api.stepHooks
		between := scriptTime(mod.plugin) - mod.steppedTime
		if len(hooks) == 0 && between <= 0 {
			mod.consecutiveOverruns = 0
			continue
		}
		start := monotonicNow()
		var ranHook bool
		for _, h := range hooks {
			if !h.active || mod.state != StateLoaded {
				continue
			}
			if m.failIfStopped(mod) {
				break
			}
			ranHook = true
			if !m.runStepHook(mod, h.fn, dtSec) {
				break
			}
			if stepBudget > 0 && monotonicNow().Sub(start) > stepBudget {
				break
			}
		}
		mod.steppedTime = scriptTime(mod.plugin)
		if !ranHook && between <= 0 {
			mod.consecutiveOverruns = 0
			continue
		}
		var elapsed time.Duration
		if ranHook {
			elapsed = monotonicNow().Sub(start)
			mod.lastStepDuration = elapsed
		}
		if mod.state != StateLoaded {
			if errors.Is(mod.err, tsx.ErrBudget) || (stepBudget > 0 && elapsed > stepBudget) {
				mod.budgetOverruns++
			}
			continue
		}
		if elapsed += between; stepBudget > 0 && elapsed > stepBudget {
			mod.budgetOverruns++
			mod.consecutiveOverruns++
			if overrunLimit > 0 && mod.consecutiveOverruns >= overrunLimit {
				m.failMod(mod, fmt.Errorf("%w: %s exceeded %s for %d consecutive steps", ErrStepBudgetExceeded, elapsed.Round(time.Microsecond), stepBudget, mod.consecutiveOverruns))
			}
		} else {
			mod.consecutiveOverruns = 0
		}
	}
}

func (m *Manager) execStepHook() {
	defer func() {
		if r := recover(); r != nil {
			if e, isErr := r.(error); isErr {
				m.stepFault = e
			} else {
				m.stepFault = fmt.Errorf("modding: mod %q panicked: %v", m.stepMod.manifest.ID, r)
			}
		}
	}()
	m.stepFn(m.stepDt)
}

func (m *Manager) runStepHook(mod *managedMod, fn func(float64), dtSec float64) bool {
	if mod == nil || mod.state != StateLoaded || mod.api == nil {
		return false
	}
	if m.failIfStopped(mod) {
		return false
	}
	runScope := mod.api.vmScope
	if runScope == nil {
		runScope = mod.scope
	}
	if runScope == nil || runScope.Disposed() {
		return false
	}
	prevMod, prevFn, prevDt, prevFault := m.stepMod, m.stepFn, m.stepDt, m.stepFault
	m.stepMod, m.stepFn, m.stepDt, m.stepFault = mod, fn, dtSec, nil
	runScope.Run(m.stepRun)
	fault := m.stepFault
	m.stepMod, m.stepFn, m.stepDt, m.stepFault = prevMod, prevFn, prevDt, prevFault
	if fault != nil {
		m.failMod(mod, fault)
		return false
	}
	if mod.state != StateLoaded {
		return false
	}
	if m.failIfStopped(mod) {
		return false
	}
	return true
}

// Emit dispatches a host event to all loaded mods subscribed via onEvent or registerHook,
// in deterministic load order, with fault isolation.
func (m *Manager) Emit(name string, payload any) {
	if m.closed || strings.TrimSpace(name) == "" {
		return
	}
	_ = m.dispatchEvent(Event{Name: name, Payload: payload})
}

func (m *Manager) dispatchEvent(ev Event) error {
	if m.closed {
		return nil
	}
	if m.eventDepth >= maxEventDepth {
		return fmt.Errorf("modding: event %q exceeded maximum dispatch depth (%d)", ev.Name, maxEventDepth)
	}
	m.eventDepth++
	defer func() { m.eventDepth-- }()

	if ev.ModID != "" && m.opts.Bridge.OnEmit != nil {
		m.opts.Bridge.OnEmit(ev)
	}

	for _, id := range m.order {
		mod := m.mods[id]
		if mod == nil || mod.state != StateLoaded || mod.api == nil {
			continue
		}
		if m.failIfStopped(mod) {
			continue
		}
		hooks := slices.Clone(mod.api.eventHooks[ev.Name])
		for _, h := range hooks {
			if !h.active || mod.state != StateLoaded {
				continue
			}
			if m.failIfStopped(mod) {
				break
			}
			m.runMod(mod, func() { h.fn(ev.Payload) })
		}
	}
	return nil
}

// Call invokes an exported JavaScript function on loaded mod id.
func (m *Manager) Call(id, fnName string, args []any, done func(result any, err error)) {
	mod, ok := m.mods[id]
	if !ok {
		if done != nil {
			done(nil, fmt.Errorf("%w: %q", ErrNotFound, id))
		}
		return
	}
	if mod.state != StateLoaded || mod.plugin == nil {
		if done != nil {
			done(nil, fmt.Errorf("modding: mod %q is not loaded (state: %s)", id, mod.state))
		}
		return
	}
	if m.failIfStopped(mod) {
		if done != nil {
			if mod.err != nil {
				done(nil, mod.err)
			} else {
				done(nil, fmt.Errorf("modding: mod %q is not loaded (state: %s)", id, mod.state))
			}
		}
		return
	}
	plugin := mod.plugin
	mod.scope.Run(func() {
		plugin.Call(fnName, args, func(res any, err error) {
			if mod.plugin == plugin {
				m.failIfStopped(mod)
			}
			if done != nil {
				done(res, err)
			}
		})
	})
}

// Run calls fn on the engine's goroutine in the scope of loaded mod id's sandbox, as the manager calls a mod's hooks, so fn may call functions the mod gave a host module, such as a callback it registered. A panic in fn, including an error the mod's code throws and does not catch, fails only that mod as a hook's fault does: the mod unloads and reports [StateFailed], and Run returns the fault. Run returns an error without calling fn when id is unknown or not loaded.
func (m *Manager) Run(id string, fn func()) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if mod.state != StateLoaded || mod.api == nil {
		if mod.state == StateFailed && mod.err != nil {
			return fmt.Errorf("%w: %w", ErrModFailed, mod.err)
		}
		return fmt.Errorf("modding: mod %q is not loaded (state: %s)", id, mod.state)
	}
	if !m.runMod(mod, fn) {
		if mod.err != nil {
			return mod.err
		}
		return fmt.Errorf("%w: %q", ErrModFailed, id)
	}
	return nil
}

// ProvideMod makes loaded mod id the caller host module functions see in what renders under cx, for a view the mod returns that core renders after Run returns: a TSX function that returns a node runs as its node renders, under the scope rendering it rather than inside Run. Call it in the component that shows the view, before returning it. ProvideMod returns an error when id is unknown or not loaded.
func (m *Manager) ProvideMod(cx *core.Scope, id string) error {
	mod, ok := m.mods[id]
	if !ok {
		return fmt.Errorf("%w: %q", ErrNotFound, id)
	}
	if mod.state != StateLoaded || mod.api == nil || m.failIfStopped(mod) {
		if mod.state == StateFailed && mod.err != nil {
			return fmt.Errorf("%w: %w", ErrModFailed, mod.err)
		}
		return fmt.Errorf("modding: mod %q is not loaded (state: %s)", id, mod.state)
	}
	sessionKey.Provide(cx, mod.api)
	return nil
}

// List returns snapshots of all discovered mods in deterministic load order, followed by any
// mods that failed during discovery in deterministic directory order.
func (m *Manager) List() []ModInfo {
	out := make([]ModInfo, 0, len(m.order)+len(m.failed))
	for _, id := range m.order {
		if mod := m.mods[id]; mod != nil {
			out = append(out, m.modInfoSnapshot(mod))
		}
	}
	for _, fm := range m.failed {
		out = append(out, m.modInfoSnapshot(fm))
	}
	return out
}

// Info returns the current [ModInfo] snapshot for mod id.
func (m *Manager) Info(id string) (ModInfo, bool) {
	mod, ok := m.mods[id]
	if !ok {
		return ModInfo{}, false
	}
	return m.modInfoSnapshot(mod), true
}

func (m *Manager) modInfoSnapshot(mod *managedMod) ModInfo {
	var logs []LogEntry
	if mod.api != nil {
		logs = slices.Clone(mod.api.logs)
	} else {
		logs = slices.Clone(mod.logs)
	}
	state := mod.state
	err := mod.err
	jsTime := mod.jsTime
	if mod.plugin != nil {
		if d, ok := mod.plugin.JSTime(); ok {
			jsTime = d
		}
		if state == StateLoaded {
			if stopErr := pluginStopFault(mod.plugin); stopErr != nil {
				state = StateFailed
				err = fmt.Errorf("modding: mod %q failed: %w", mod.manifest.ID, stopErr)
			}
		}
	}
	return ModInfo{
		Manifest:         mod.manifest,
		State:            state,
		Enabled:          mod.enabled,
		Capabilities:     m.effectiveCapabilities(mod),
		HostCapabilities: m.effectiveHostCapabilities(mod),
		Error:            err,
		Logs:             logs,
		Order:            mod.order,
		Dir:              mod.dir,
		JSTime:           jsTime,
		LastStepDuration: mod.lastStepDuration,
		BudgetOverruns:   mod.budgetOverruns,
	}
}

// API returns the active [*ModAPI] for a loaded mod.
func (m *Manager) API(id string) (*ModAPI, bool) {
	mod, ok := m.mods[id]
	if !ok || mod.state != StateLoaded || mod.api == nil || m.failIfStopped(mod) {
		return nil, false
	}
	return mod.api, true
}

// Logs returns a copy of the captured log buffer for mod id.
func (m *Manager) Logs(id string) []LogEntry {
	info, ok := m.Info(id)
	if !ok {
		return nil
	}
	return info.Logs
}

// GetState reads a value from the manager's built-in scoped game state map.
func (m *Manager) GetState(key string) (any, bool) {
	v, ok := m.state[key]
	return v, ok
}

// SetState writes a value to the manager's built-in scoped game state map.
func (m *Manager) SetState(key string, val any) {
	m.state[key] = val
}

// Panels returns all currently mounted UI panels across loaded mods in deterministic order.
// When slot is non-empty, only panels mounted for that slot are returned.
func (m *Manager) Panels(slot string) []Panel {
	var out []Panel
	for _, id := range m.order {
		mod := m.mods[id]
		if mod == nil || mod.state != StateLoaded || mod.api == nil || m.failIfStopped(mod) {
			continue
		}
		for _, p := range mod.api.panels {
			if slot != "" && p.slot != slot {
				continue
			}
			node := m.resolvePanelNode(mod, p)
			if node == nil {
				continue
			}
			out = append(out, Panel{
				ModID: mod.manifest.ID,
				ID:    p.id,
				Slot:  p.slot,
				Node:  node,
			})
		}
	}
	return out
}

// PanelsView returns a reactive [core.Node] rendering all TSX UI panels mounted for slot
// (or all slots when slot is empty). Each panel is wrapped in a [core.Catch] boundary so a
// render error in one mod's UI never crashes the host game or other mods.
func (m *Manager) PanelsView(slot string) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		_ = m.panelVersion.Get()
		var children []core.Node
		for _, id := range m.order {
			mod := m.mods[id]
			if mod == nil || mod.state != StateLoaded || mod.api == nil || m.failIfStopped(mod) {
				continue
			}
			for _, p := range mod.api.panels {
				if slot != "" && p.slot != slot {
					continue
				}
				panelMod := mod
				panelRef := p
				children = append(children, core.Catch{
					Try: func(cx *core.Scope) core.Node {
						node := m.resolvePanelNode(panelMod, panelRef)
						if node == nil {
							return core.View{}
						}
						return node
					},
					Fallback: func(cx *core.Scope, err error, _ func()) core.Node {
						m.failMod(panelMod, err)
						return core.View{}
					},
				})
			}
		}
		return core.View{Children: children}
	})
}

func (m *Manager) resolvePanelNode(mod *managedMod, p *mountedPanel) core.Node {
	if p.node != nil {
		return p.node
	}
	var node core.Node
	ok := m.runMod(mod, func() {
		node = p.render()
	})
	if !ok || node == nil {
		return nil
	}
	p.node = bindSession(mod.api, node)
	return p.node
}

// bindSession provides api's session to the scope node renders in, as the mod's own scope does and as [Manager.ProvideMod] does for a host that mounts a mod's node itself, so currentAPI finds it under the host tree's owner.
func bindSession(api *ModAPI, node core.Node) core.Node {
	return core.Dynamic(func(cx *core.Scope) core.Node {
		sessionKey.Provide(cx, api)
		return node
	})
}

// Close unloads all mods and releases resources held by the manager. Afterwards no mod reports [StateLoaded]: [Manager.Info] shows each loaded mod as discovered, or disabled when it is.
func (m *Manager) Close() {
	if m.closed {
		return
	}
	m.closed = true
	m.interruptMu.Lock()
	m.closedFlag = true
	clear(m.activePlugins)
	m.interruptMu.Unlock()
	hadPanels := m.unloadAll()
	for _, mod := range m.mods {
		if mod.state == StateLoaded {
			if mod.enabled {
				mod.state = StateDiscovered
			} else {
				mod.state = StateDisabled
			}
		}
	}
	m.refreshContentOverlay()
	if hadPanels {
		// Disposing the mods' scopes removed any panels they contributed; tell
		// the host so it stops rendering nodes from disposed scopes.
		m.bumpPanels()
	}
}

func (m *Manager) unloadAll() (hadPanels bool) {
	for i := len(m.order) - 1; i >= 0; i-- {
		if mod := m.mods[m.order[i]]; mod != nil {
			if m.unloadMod(mod) {
				hadPanels = true
			}
		}
	}
	return hadPanels
}

func (m *Manager) unloadMod(mod *managedMod) (hadPanels bool) {
	m.setActivePlugin(mod.manifest.ID, nil)
	if mod.api != nil {
		mod.logs = slices.Clone(mod.api.logs)
		hadPanels = mod.api.cleanup()
		mod.api = nil
	}
	if mod.plugin != nil {
		if d, ok := mod.plugin.JSTime(); ok {
			mod.jsTime = d
		}
		mod.plugin.Close()
		mod.plugin = nil
	}
	if mod.scope != nil {
		mod.scope.Dispose()
		mod.scope = nil
	}
	if hadPanels {
		m.notifyPanelsChanged()
	}
	return hadPanels
}

func (m *Manager) runMod(mod *managedMod, fn func()) (ok bool) {
	if mod == nil || mod.state != StateLoaded || mod.api == nil {
		return false
	}
	if m.failIfStopped(mod) {
		return false
	}
	runScope := mod.api.vmScope
	if runScope == nil {
		runScope = mod.scope
	}
	if runScope == nil || runScope.Disposed() {
		return false
	}
	var fault error
	runScope.Run(func() {
		defer func() {
			if r := recover(); r != nil {
				if e, isErr := r.(error); isErr {
					fault = e
				} else {
					fault = fmt.Errorf("modding: mod %q panicked: %v", mod.manifest.ID, r)
				}
			}
		}()
		fn()
	})
	if fault != nil {
		m.failMod(mod, fault)
		return false
	}
	if mod.state != StateLoaded {
		return false
	}
	if m.failIfStopped(mod) {
		return false
	}
	return true
}

// pluginStopFault returns the stop error when plugin stopped abnormally,
// ignoring normal disposal reasons (ErrPluginClosed, ErrViewClosed).
func pluginStopFault(plugin *tsx.Plugin) error {
	if plugin == nil || !plugin.Stopped() {
		return nil
	}
	err := plugin.Err()
	if errors.Is(err, tsx.ErrPluginClosed) || errors.Is(err, tsx.ErrViewClosed) {
		return nil
	}
	if err == nil {
		return tsx.ErrInterrupted
	}
	return err
}

// failIfStopped reports whether mod's plugin has stopped, transitioning mod to
// StateFailed when the stop was abnormal (not ErrPluginClosed or ErrViewClosed).
func (m *Manager) failIfStopped(mod *managedMod) bool {
	if mod == nil || mod.plugin == nil || !mod.plugin.Stopped() {
		return false
	}
	if err := pluginStopFault(mod.plugin); err != nil && mod.state == StateLoaded {
		m.failMod(mod, err)
	}
	return true
}

func (m *Manager) failMod(mod *managedMod, err error) {
	if mod == nil {
		return
	}
	m.unloadMod(mod)
	mod.state = StateFailed
	mod.err = fmt.Errorf("modding: mod %q failed: %w", mod.manifest.ID, err)
	m.refreshContentOverlay()
}

func (m *Manager) effectiveCapabilities(mod *managedMod) Capability {
	caps := mod.manifest.Capabilities
	if m.opts.Grant != nil {
		caps &= *m.opts.Grant
	}
	if mod.grant != nil {
		caps &= *mod.grant
	}
	return caps
}

func (m *Manager) effectiveHostCapabilities(mod *managedMod) []string {
	if len(mod.manifest.HostCapabilities) == 0 {
		return nil
	}
	var out []string
	for _, hc := range mod.manifest.HostCapabilities {
		if _, declared := m.declaredHostCaps[hc]; !declared {
			continue
		}
		if m.opts.GrantHost != nil && !slices.Contains(m.opts.GrantHost, hc) {
			continue
		}
		if mod.hostGrantSet && !slices.Contains(mod.hostGrant, hc) {
			continue
		}
		out = append(out, hc)
	}
	slices.Sort(out)
	return out
}

func (m *Manager) sandboxModules(effHostCaps []string) []string {
	modules := make([]string, 1, 1+len(m.hostModuleOrder))
	modules[0] = GameModule
	for _, name := range m.hostModuleOrder {
		if hm := m.hostModules[name]; hm != nil && hm.allowedBy(effHostCaps) {
			modules = append(modules, name)
		}
	}
	return modules
}

func (m *Manager) maxLogs() int {
	if m.opts.MaxLogs > 0 {
		return m.opts.MaxLogs
	}
	return defaultMaxLogs
}

func (m *Manager) notifyPanelsChanged() {
	if m.closed {
		return
	}
	m.bumpPanels()
}

// bumpPanels advances the panel version and tells the host even while the
// manager is closing, because the last change is the panels going away.
func (m *Manager) bumpPanels() {
	m.panelSeq++
	m.panelVersion.Set(m.panelSeq)
	if m.opts.Bridge.OnPanelsChange != nil {
		m.opts.Bridge.OnPanelsChange()
	}
}

func (m *Manager) ensureSigner() error {
	if m.trust != nil {
		return nil
	}
	root, err := nsgopkg.GenerateKey()
	if err != nil {
		return err
	}
	release, err := nsgopkg.GenerateKey()
	if err != nil {
		return err
	}
	now := time.Now()
	cert, err := nsgopkg.Certify(
		root,
		release.Public().(ed25519.PublicKey),
		[]string{"*"},
		now.Add(-time.Hour),
		now.Add(365*24*time.Hour),
	)
	if err != nil {
		return err
	}
	trust := nsgopkg.NewTrust()
	trust.AddRoot(root.Public().(ed25519.PublicKey))
	m.trust = trust
	m.release = release
	m.cert = cert
	return nil
}

func (m *Manager) buildPackage(manifest ModManifest, source string, caps Capability) (*nsgopkg.Package, error) {
	if err := m.ensureSigner(); err != nil {
		return nil, err
	}
	m.buildSeq++
	data, err := nsgopkg.Build(nsgopkg.Contents{
		App: nsgopkg.App{
			ID:      manifest.ID,
			Name:    manifest.Name,
			Version: manifest.Version,
			Build:   m.buildSeq,
		},
		Source:       source,
		Capabilities: caps.pkgCapabilities(),
	}, m.release, m.cert)
	if err != nil {
		return nil, err
	}
	return m.trust.Verify(data)
}

func (m *Manager) sandboxStoragePartition(modID string) string {
	if m.opts.StorageKey != "" {
		return m.opts.StorageKey + ".sandbox." + modID
	}
	return "modding.sandbox." + modID
}

func (m *Manager) enabledStorageKey(id string) string {
	return m.opts.StorageKey + ".enabled." + id
}

func (m *Manager) loadOrderStorageKey() string {
	return m.opts.StorageKey + ".loadOrder"
}

func (m *Manager) loadLoadOrderPref() []string {
	if m.opts.StorageKey == "" {
		return nil
	}
	raw, ok := m.cx.Storage().GetItem(m.loadOrderStorageKey())
	if !ok || strings.TrimSpace(raw) == "" {
		return nil
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil
	}
	return normalizeLoadOrderIDs(ids)
}

func (m *Manager) saveLoadOrderPref(ids []string) error {
	if m.opts.StorageKey == "" {
		return nil
	}
	if len(ids) == 0 {
		m.cx.Storage().RemoveItem(m.loadOrderStorageKey())
		return nil
	}
	raw, err := json.Marshal(ids)
	if err != nil {
		return err
	}
	return m.cx.Storage().SetItem(m.loadOrderStorageKey(), string(raw))
}

func (m *Manager) loadEnabledPref(id string) bool {
	if m.opts.StorageKey == "" {
		return true
	}
	v, ok := m.cx.Storage().GetItem(m.enabledStorageKey(id))
	if !ok {
		return true
	}
	return v != "0" && v != "false"
}

func (m *Manager) saveEnabledPref(id string, enabled bool) error {
	if m.opts.StorageKey == "" {
		return nil
	}
	val := "1"
	if !enabled {
		val = "0"
	}
	return m.cx.Storage().SetItem(m.enabledStorageKey(id), val)
}

func (m *Manager) modStorageKey(modID, key string) string {
	prefix := m.opts.StorageKey
	if prefix == "" {
		prefix = "modding"
	}
	// Escape the mod ID's own dots (and any escape marker) so "a" + "b.c" and
	// "a.b" + "c" cannot collide on the same storage key.
	escapedID := strings.ReplaceAll(strings.ReplaceAll(modID, "%", "%25"), ".", "%2E")
	return prefix + ".mod." + escapedID + "." + key
}

func (m *Manager) modStorageGet(modID, key string) (string, bool) {
	full := m.modStorageKey(modID, key)
	if m.opts.StorageKey != "" {
		return m.cx.Storage().GetItem(full)
	}
	v, ok := m.memStorage[full]
	return v, ok
}

func (m *Manager) modStorageSet(modID, key, val string) error {
	full := m.modStorageKey(modID, key)
	if m.opts.StorageKey != "" {
		return m.cx.Storage().SetItem(full, val)
	}
	m.memStorage[full] = val
	return nil
}

func (m *Manager) modStorageRemove(modID, key string) {
	full := m.modStorageKey(modID, key)
	if m.opts.StorageKey != "" {
		m.cx.Storage().RemoveItem(full)
		return
	}
	delete(m.memStorage, full)
}
