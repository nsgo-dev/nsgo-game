package scriptplugin

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/nsgo-dev/nsgo-game/pkg/editor"
	"github.com/nsgo-dev/nsgo-game/pkg/gameplugin/manifest"
	"github.com/nsgo-dev/nsgo-game/pkg/modding"
	"github.com/nsgo-dev/nsgo-game/pkg/tooling/hotreload"
	"github.com/nsgo-dev/nsgo/core"
)

// Watch polls dir (an editor/plugins/ directory) for file edits off the editor goroutine and reloads the changed script plugin on the editor goroutine, keeping the undo history and re-mounting panels and commands. When a new plugin directory appears or a previously invalid mod.yaml is fixed, Watch installs and registers it. onReload, if non-nil, receives each reloaded plugin's name and any error. Disposing the host's scope or calling Host.Close stops the watcher.
func (h *Host) Watch(dir string, onReload func(name string, err error), opts ...hotreload.Option) *hotreload.Watcher {
	if h == nil || h.closed || dir == "" {
		return nil
	}
	cleanDir := filepath.Clean(dir)
	if h.fsys == nil {
		h.fsys = os.DirFS(cleanDir)
	}
	w := hotreload.NewWatcher(h.cx, cleanDir, opts...)
	w.WatchPattern("", func(relPath string, _ []byte) {
		if h.closed {
			return
		}
		name, ok := watchedPluginName(relPath)
		if !ok {
			return
		}
		err := h.reloadOrInstall(cleanDir, name)
		if err != nil && h.ed != nil {
			h.ed.Status = fmt.Sprintf("plugin %s: %v", name, err)
		}
		if onReload != nil {
			onReload(name, err)
		}
	})
	h.watchers = append(h.watchers, w)
	return w
}

// WatchProject watches projectDir's Dir (editor/plugins/) for script plugin changes, as Watch does.
func (h *Host) WatchProject(projectDir string, onReload func(name string, err error), opts ...hotreload.Option) *hotreload.Watcher {
	if h == nil || projectDir == "" {
		return nil
	}
	return h.Watch(filepath.Join(projectDir, filepath.FromSlash(Dir)), onReload, opts...)
}

// WatchDev watches hotreload.DevEditorPluginsDir() when running under `nsgo game dev`, and returns nil outside `game dev` or in release builds.
func (h *Host) WatchDev(onReload func(name string, err error), opts ...hotreload.Option) *hotreload.Watcher {
	dir := hotreload.DevEditorPluginsDir()
	if dir == "" {
		return nil
	}
	return h.Watch(dir, onReload, opts...)
}

// Close stops every watcher owned by h, unregisters h's script plugins from the editor, and unloads their mods. It is safe to call more than once.
func (h *Host) Close() {
	if h == nil || h.closed {
		return
	}
	h.closed = true
	for _, w := range h.watchers {
		w.Stop()
	}
	h.watchers = nil
	for i := len(h.order) - 1; i >= 0; i-- {
		name := h.order[i]
		sp := h.byName[name]
		if h.ed != nil {
			h.ed.UnregisterPlugin(name)
		}
		if sp != nil && sp.modID != "" {
			_ = h.mgr.Unload(sp.modID)
		}
	}
	h.order = nil
	h.byName = map[string]*scriptPlugin{}
	h.byMod = map[string]*scriptPlugin{}
}

func (h *Host) reloadOrInstall(dir, name string) error {
	if sp, ok := h.byName[name]; ok && !sp.undiscovered && h.byMod[sp.modID] == sp {
		return h.Reload(name)
	}
	return h.installDir(dir, name)
}

func (h *Host) installDir(dir, name string) error {
	if err := manifest.ValidateName(name); err != nil {
		return fmt.Errorf("scriptplugin: %s: %w", name, err)
	}
	pluginDir := filepath.Join(dir, name)
	if _, err := os.Stat(filepath.Join(pluginDir, modding.ManifestFile)); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	mm, err := h.mgr.Install(pluginDir)
	if err != nil {
		return err
	}
	sp, existed := h.byName[name]
	if !existed {
		sp = &scriptPlugin{
			name:    name,
			version: core.NewSignal(h.cx, uint64(0)),
		}
		h.byName[name] = sp
		h.order = append(h.order, name)
	}
	if sp.modID != "" && sp.modID != mm.ID {
		delete(h.byMod, sp.modID)
	}
	sp.modID = mm.ID
	sp.undiscovered = false
	sp.caps = requestedCapabilities(mm)
	sp.err = nil
	sp.reg = newRegistry()
	sp.pending = nil
	h.byMod[sp.modID] = sp
	h.fsys = os.DirFS(dir)

	if h.requireConsent && !h.ed.ScriptPluginConsented(sp.name, capabilityNames(sp.caps)) {
		sp.awaitingConsent = true
		if existed {
			h.bump(sp)
			return h.ed.ReplacePlugin(h.editorPlugin(sp))
		}
		return h.ed.RegisterPlugin(h.editorPlugin(sp))
	}

	sp.awaitingConsent = false
	h.loading = true
	loadErr := h.mgr.Load(sp.modID)
	h.loading = false
	if loadErr != nil {
		sp.err = loadErr
		sp.reg = newRegistry()
	} else {
		sp.reg = sp.pending
		if sp.reg == nil {
			sp.reg = newRegistry()
		}
	}
	sp.pending = nil
	if existed {
		h.bump(sp)
		if rerr := h.ed.ReplacePlugin(h.editorPlugin(sp)); rerr != nil {
			return errors.Join(loadErr, rerr)
		}
		if loadErr != nil {
			h.ed.SuspendPlugin(name, loadErr)
		}
		return loadErr
	}
	if rerr := h.ed.RegisterPlugin(h.editorPlugin(sp)); rerr != nil {
		return errors.Join(loadErr, rerr)
	}
	return loadErr
}

// watchedPluginName extracts the top-level plugin directory name from a slash-separated relative path under editor/plugins/, ignoring hidden files and editor backup/swap files.
func watchedPluginName(relPath string) (string, bool) {
	relPath = strings.TrimPrefix(relPath, "./")
	name, rest, ok := strings.Cut(relPath, "/")
	if !ok || name == "" || rest == "" {
		return "", false
	}
	if strings.HasPrefix(name, ".") {
		return "", false
	}
	for seg := range strings.SplitSeq(rest, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") {
			return "", false
		}
	}
	base := rest
	if i := strings.LastIndexByte(rest, '/'); i >= 0 {
		base = rest[i+1:]
	}
	if strings.HasSuffix(base, "~") || strings.HasSuffix(base, ".tmp") || strings.HasSuffix(base, ".swp") || strings.HasSuffix(base, ".swx") {
		return "", false
	}
	return name, true
}

// HasProjectPlugin reports whether projectDir contains a script plugin directory editor/plugins/<name>/mod.yaml.
func HasProjectPlugin(projectDir, name string) bool {
	if projectDir == "" || manifest.ValidateName(name) != nil {
		return false
	}
	fi, err := os.Stat(filepath.Join(projectDir, filepath.FromSlash(Dir), name, modding.ManifestFile))
	return err == nil && !fi.IsDir()
}

// AttachOptions configures Attach.
type AttachOptions struct {
	// Options are passed to each Host created for an open project.
	Options Options
	// WatchOptions customize the hot-reload file watcher (for example shorter poll/debounce intervals in tests).
	WatchOptions []hotreload.Option
	// OnError, when non-nil, receives errors from loading or hot-reloading script plugins.
	OnError func(err error)
	// OnReload, when non-nil, is called after each hot-reloaded script plugin finishes reloading.
	OnReload func(name string, err error)
}

// Attachment keeps a project's script plugins loaded and hot-reloading on one Editor, automatically switching hosts when another project opens and cleaning up when its scope is disposed.
type Attachment struct {
	cx         *core.Scope
	ed         *editor.Editor
	opts       AttachOptions
	projectDir string
	host       *Host
	unsub      func()
	syncing    bool
	closed     bool
}

// Attach connects script plugins to ed under cx: it loads and watches the open project's editor/plugins/ (or hotreload.DevEditorPluginsDir() when running under `nsgo game dev`), follows project switches via ed.Subscribe, and unloads on cx cleanup.
func Attach(cx *core.Scope, ed *editor.Editor, opts AttachOptions) *Attachment {
	if cx == nil || ed == nil {
		return nil
	}
	a := &Attachment{
		cx:   cx,
		ed:   ed,
		opts: opts,
	}
	a.syncProject()
	a.unsub = ed.Subscribe(a.syncProject)
	cx.Cleanup(a.Close)
	return a
}

// Host returns the active scriptplugin.Host for the open project, or nil when no project is open.
func (a *Attachment) Host() *Host {
	if a == nil {
		return nil
	}
	return a.host
}

// Close stops watching, unsubscribes from editor changes, and unloads any loaded script plugins.
func (a *Attachment) Close() {
	if a == nil || a.closed {
		return
	}
	a.closed = true
	if a.unsub != nil {
		a.unsub()
		a.unsub = nil
	}
	if a.host != nil {
		a.host.Close()
		a.host = nil
	}
	a.projectDir = ""
}

func (a *Attachment) syncProject() {
	if a == nil || a.closed || a.syncing {
		return
	}
	var dir string
	if a.ed.ProjectPath != "" {
		dir = filepath.Clean(filepath.Dir(a.ed.ProjectPath))
	}
	if dir == a.projectDir {
		return
	}
	a.syncing = true
	defer func() { a.syncing = false }()

	a.projectDir = dir
	if a.host != nil {
		a.host.Close()
		a.host = nil
	}
	if dir == "" {
		return
	}
	h := New(a.cx, a.ed, a.opts.Options)
	a.host = h

	pluginsDir := filepath.Join(dir, filepath.FromSlash(Dir))
	if devDir := hotreload.DevEditorPluginsDir(); devDir != "" {
		if absDev, err := filepath.Abs(devDir); err == nil {
			if absProj, err := filepath.Abs(pluginsDir); err == nil && absDev == absProj {
				pluginsDir = devDir
			}
		}
	}
	if fi, err := os.Stat(pluginsDir); err == nil && fi.IsDir() {
		if err := h.Load(os.DirFS(pluginsDir)); err != nil && a.opts.OnError != nil {
			a.opts.OnError(err)
		}
	}
	h.Watch(pluginsDir, func(name string, err error) {
		if err != nil && a.opts.OnError != nil {
			a.opts.OnError(fmt.Errorf("scriptplugin %s: %w", name, err))
		}
		if a.opts.OnReload != nil {
			a.opts.OnReload(name, err)
		}
	}, a.opts.WatchOptions...)
}
