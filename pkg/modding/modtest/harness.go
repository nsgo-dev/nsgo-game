package modtest

import (
	"fmt"
	"io/fs"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-tsx/pkg/tsx"
	"github.com/nsgo-dev/nsgo/core"
)

// StateWrite records one call to game.setState by a mod.
type StateWrite struct {
	ModID string
	Key   string
	Value any
}

// Options configures a headless [Harness].
type Options struct {
	// Surface, when non-nil, seeds initial state defaults, gameVersion, built-in
	// capability grants, host capabilities, and host modules from the game's kit.
	Surface *modding.Surface
	// GameVersion overrides Surface.GameVersion when non-empty.
	GameVersion string
	// Platform overrides the host platform checked against v2 manifest platforms.
	Platform string
	// InitialState seeds scoped state values on top of Surface.State defaults.
	InitialState map[string]any
	// Grant overrides the built-in capability grant mask when non-nil.
	Grant *modding.Capability
	// GrantHost narrows host capabilities when non-nil.
	GrantHost []string
	// HostModules supplies additional or override Go host modules for testing.
	HostModules []modding.ModModule
	// Limits overrides modding.DefaultModLimits for each mod sandbox.
	Limits *tsx.Limits
}

// Harness runs one or more mods headlessly against a recording fake [modding.GameBridge].
// Always call [Harness.Close] when finished.
type Harness struct {
	root *core.Scope
	tree *core.Tree
	mgr  *modding.Manager

	postMu sync.Mutex
	posts  []func()

	mu          sync.Mutex
	state       map[string]any
	spawns      []modding.SpawnRequest
	events      []modding.Event
	stateWrites []StateWrite
	sounds      []modding.SoundRequest
	logs        []modding.LogEntry
	spawnSeq    uint64
	closed      bool
}

// New creates a headless mod test harness configured by opts.
func New(opts Options) (*Harness, error) {
	h := &Harness{
		state: make(map[string]any),
	}

	if opts.Surface != nil {
		for _, st := range opts.Surface.State {
			if st.Default != nil {
				h.state[st.Key] = cloneValue(st.Default)
			}
		}
	}
	for k, v := range opts.InitialState {
		h.state[k] = cloneValue(v)
	}

	bridge := modding.GameBridge{
		OnSpawn: func(req modding.SpawnRequest) (string, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.spawnSeq++
			cp := req
			if req.Props != nil {
				cp.Props = maps.Clone(req.Props)
			}
			h.spawns = append(h.spawns, cp)
			return fmt.Sprintf("test-entity-%d", h.spawnSeq), nil
		},
		OnEmit: func(ev modding.Event) {
			h.mu.Lock()
			h.events = append(h.events, ev)
			h.mu.Unlock()
		},
		OnGetState: func(_, key string) (any, bool) {
			h.mu.Lock()
			defer h.mu.Unlock()
			v, ok := h.state[key]
			return v, ok
		},
		OnSetState: func(modID, key string, val any) error {
			h.mu.Lock()
			h.state[key] = cloneValue(val)
			h.stateWrites = append(h.stateWrites, StateWrite{
				ModID: modID,
				Key:   key,
				Value: cloneValue(val),
			})
			h.mu.Unlock()
			return nil
		},
		OnPlaySound: func(req modding.SoundRequest) error {
			h.mu.Lock()
			h.sounds = append(h.sounds, req)
			h.mu.Unlock()
			return nil
		},
		OnLog: func(entry modding.LogEntry) {
			h.mu.Lock()
			h.logs = append(h.logs, entry)
			h.mu.Unlock()
		},
	}

	var mgrOpts modding.ManagerOptions
	if opts.Surface != nil {
		mgrOpts = opts.Surface.ManagerOptions(bridge)
	} else {
		mgrOpts = modding.ManagerOptions{Bridge: bridge}
	}
	if opts.GameVersion != "" {
		mgrOpts.GameVersion = opts.GameVersion
	}
	if opts.Platform != "" {
		mgrOpts.Platform = opts.Platform
	}
	if opts.Grant != nil {
		g := *opts.Grant
		mgrOpts.Grant = &g
	}
	if opts.GrantHost != nil {
		mgrOpts.GrantHost = slices.Clone(opts.GrantHost)
	}
	if len(opts.HostModules) > 0 {
		mgrOpts.Modules = append(mgrOpts.Modules, opts.HostModules...)
	}
	if opts.Limits != nil {
		lim := *opts.Limits
		mgrOpts.Limits = &lim
	}

	h.root = core.NewRoot(core.RootOptions{
		Post: func(fn func()) {
			h.postMu.Lock()
			h.posts = append(h.posts, fn)
			h.postMu.Unlock()
		},
	})
	h.tree = core.NewTree(h.root, nil)
	var initErr error
	h.tree.Mount(func(cx *core.Scope) core.Node {
		defer func() {
			if r := recover(); r != nil {
				initErr = fmt.Errorf("modtest: initialize manager: %v", r)
			}
		}()
		h.mgr = modding.NewManager(cx, mgrOpts)
		return h.mgr.PanelsView("")
	})
	if initErr != nil {
		h.Close()
		return nil, initErr
	}
	h.tree.Commit()
	h.drainPosts()
	return h, nil
}

// Close unloads all mods and disposes the headless NSGo scope and view tree.
func (h *Harness) Close() {
	if h == nil || h.closed {
		return
	}
	h.closed = true
	if h.mgr != nil {
		h.mgr.Close()
	}
	if h.tree != nil {
		h.tree.Forget()
	}
	if h.root != nil {
		h.root.Dispose()
	}
}

func (h *Harness) drainPosts() {
	for {
		h.postMu.Lock()
		if len(h.posts) == 0 {
			h.postMu.Unlock()
			return
		}
		batch := h.posts
		h.posts = nil
		h.postMu.Unlock()
		for _, fn := range batch {
			fn()
		}
		if h.tree != nil && !h.tree.Closed() {
			h.tree.Commit()
		}
	}
}

// LoadDir installs and loads a single mod from dir on disk.
func (h *Harness) LoadDir(dir string) (modding.ModManifest, error) {
	manifest, err := h.mgr.Install(dir)
	if err != nil {
		return modding.ModManifest{}, err
	}
	if err := h.mgr.Load(manifest.ID); err != nil {
		return manifest, err
	}
	h.drainPosts()
	return manifest, nil
}

// LoadFS discovers and loads all mods from fsys.
func (h *Harness) LoadFS(fsys fs.FS) ([]modding.ModManifest, error) {
	manifests, err := h.mgr.DiscoverFS(fsys)
	if err != nil {
		return manifests, err
	}
	if err := h.mgr.LoadAll(); err != nil {
		return manifests, err
	}
	h.drainPosts()
	return manifests, nil
}

// Step advances all loaded mods by count fixed steps of dt seconds (defaulting
// to 1/60 s when dt <= 0).
func (h *Harness) Step(count int, dt float64) {
	if dt <= 0 {
		dt = 1.0 / 60.0
	}
	dur := time.Duration(dt * float64(time.Second))
	for range count {
		h.mgr.Step(dur)
		h.drainPosts()
	}
}

// Emit dispatches a host event to all subscribed mods.
func (h *Harness) Emit(name string, payload any) {
	h.mgr.Emit(name, payload)
	h.drainPosts()
}

// SetState sets a key in the fake bridge's state map (as a host update, without
// recording a mod StateWrite).
func (h *Harness) SetState(key string, value any) {
	h.mu.Lock()
	h.state[key] = cloneValue(value)
	h.mu.Unlock()
}

// State reads a key from the fake bridge's state map.
func (h *Harness) State(key string) (any, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	v, ok := h.state[key]
	return v, ok
}

// Spawns returns a copy of all entity spawns requested by mods.
func (h *Harness) Spawns() []modding.SpawnRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.spawns)
}

// Events returns a copy of all events emitted by mods via game.emit.
func (h *Harness) Events() []modding.Event {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.events)
}

// StateWrites returns a copy of all game.setState calls made by mods.
func (h *Harness) StateWrites() []StateWrite {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.stateWrites)
}

// Sounds returns a copy of all game.playSound calls made by mods.
func (h *Harness) Sounds() []modding.SoundRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.sounds)
}

// Logs returns a copy of all log entries emitted by mods via game.log.
func (h *Harness) Logs() []modding.LogEntry {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.logs)
}

// Panels returns the currently mounted TSX panels (filtered by slot when non-empty).
func (h *Harness) Panels(slot string) []modding.Panel {
	return h.mgr.Panels(slot)
}

// Manager returns the underlying [*modding.Manager].
func (h *Harness) Manager() *modding.Manager {
	return h.mgr
}

func cloneValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		cp := make(map[string]any, len(x))
		for k, val := range x {
			cp[k] = cloneValue(val)
		}
		return cp
	case []any:
		cp := make([]any, len(x))
		for i, val := range x {
			cp[i] = cloneValue(val)
		}
		return cp
	default:
		return v
	}
}
