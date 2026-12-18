package launcher

import (
	"fmt"
	"strings"
	"time"
)

// EditorInstall describes one installed NSGo Game Editor binary or macOS app bundle discovered or managed by the launcher.
type EditorInstall struct {
	ID         string `json:"id"`                   // "builtin", "system:<path>", or "managed:<tag>"
	Version    string `json:"version"`              // e.g. "v0.3.0" or "builtin"
	Source     string `json:"source"`               // "managed", "system", "builtin"
	Path       string `json:"path"`                 // shortened bundle or install path (for display & RevealPath)
	Executable string `json:"executable,omitempty"` // actual binary invoked with [projectDir]
	SizeBytes  int64  `json:"sizeBytes,omitempty"`
}

// EditorRelease describes one downloadable NSGo Game Editor desktop release from github.com/nsgo-dev/nsgo-game.
type EditorRelease struct {
	Tag         string                 `json:"tag"`
	Version     string                 `json:"version"`
	PublishedAt string                 `json:"publishedAt,omitempty"`
	HTMLURL     string                 `json:"htmlURL,omitempty"`
	Asset       *CommunityReleaseAsset `json:"asset,omitempty"`
}

// EditorDownloadProgress reports live progress while downloading and installing an Editor release.
type EditorDownloadProgress struct {
	Tag        string
	AssetName  string
	Downloaded int64
	Total      int64
	Percent    int
	Stage      string // "downloading", "installing"
}

// EditorsState summarizes installed NSGo Game Editors, online releases, active default, and running status.
type EditorsState struct {
	Installed       []EditorInstall
	DefaultID       string
	Default         EditorInstall
	Releases        []EditorRelease
	Loading         bool
	Loaded          bool
	Error           string
	DownloadingTag  string
	DownloadPercent int
	DownloadStage   string
	DownloadBytes   int64
	DownloadTotal   int64
	StandaloneOpen  bool
	RunningProjects []Project
}

// DisplayName returns a localized human-readable label for an installed editor.
func (e EditorInstall) DisplayName(lang Language) string {
	zh := lang != LanguageEN
	switch e.Source {
	case "builtin":
		if zh {
			return "内置编辑器（随启动器附带）"
		}
		return "Built-in Editor (Bundled)"
	case "system":
		if e.Version != "" {
			return "NSGo Game Editor " + e.Version
		}
		return "NSGo Game Editor"
	default:
		if e.Version != "" {
			return "NSGo Game Editor " + e.Version
		}
		return "NSGo Game Editor"
	}
}

// Editors returns a snapshot of installed NSGo Game Editors, available GitHub releases, active default editor, and running editor instances.
func (l *Launcher) Editors() EditorsState {
	l.mu.Lock()
	defer l.mu.Unlock()

	installed := l.editorsLocked()
	def := l.resolveDefaultEditorLocked(installed)

	rels := make([]EditorRelease, len(l.editorReleases))
	copy(rels, l.editorReleases)

	var running []Project
	for _, p := range l.projects {
		if p.Kind.Effective() == ProjectKindGame && p.EditorOpened {
			running = append(running, p)
		}
	}

	return EditorsState{
		Installed:       installed,
		DefaultID:       def.ID,
		Default:         def,
		Releases:        rels,
		Loading:         l.editorReleasesLoading,
		Loaded:          l.editorReleasesLoaded,
		Error:           l.editorReleasesErr,
		DownloadingTag:  l.editorDlTag,
		DownloadPercent: l.editorDlPct,
		DownloadStage:   l.editorDlStage,
		DownloadBytes:   l.editorDlBytes,
		DownloadTotal:   l.editorDlTotal,
		StandaloneOpen:  l.editorStandaloneOpen,
		RunningProjects: running,
	}
}

func (l *Launcher) editorsLocked() []EditorInstall {
	if len(l.editors) > 0 {
		out := make([]EditorInstall, len(l.editors))
		copy(out, l.editors)
		return out
	}
	return []EditorInstall{{
		ID:      "builtin",
		Version: "builtin",
		Source:  "builtin",
		Path:    "NSGo Launcher",
	}}
}

func (l *Launcher) resolveDefaultEditorLocked(installed []EditorInstall) EditorInstall {
	if want := strings.TrimSpace(l.cfg.DefaultEditor); want != "" {
		for _, ed := range installed {
			if ed.ID == want || (ed.Version != "" && ed.Version == want) {
				return ed
			}
		}
	}
	// Prefer a standalone managed/system editor if installed; otherwise fall back to built-in.
	for _, ed := range installed {
		if ed.Source == "managed" {
			return ed
		}
	}
	for _, ed := range installed {
		if ed.Source == "system" {
			return ed
		}
	}
	if len(installed) > 0 {
		return installed[0]
	}
	return EditorInstall{ID: "builtin", Version: "builtin", Source: "builtin", Path: "NSGo Launcher"}
}

// RefreshEditors scans managed editor directories and OS application directories for installed editors.
func (l *Launcher) RefreshEditors() {
	l.mu.Lock()
	fn := l.hooks.DiscoverEditors
	engDir := l.cfg.EngineDir
	gameBin := l.gameBin
	l.mu.Unlock()
	if fn == nil {
		return
	}
	found := fn(engDir, gameBin)
	l.mu.Lock()
	if len(found) > 0 {
		l.editors = found
	}
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// RefreshEditorReleases queries GitHub Releases of nsgo-dev/nsgo-game for downloadable desktop Editor packages.
func (l *Launcher) RefreshEditorReleases(force bool) {
	l.mu.Lock()
	fn := l.hooks.FetchEditorReleases
	if fn == nil || l.editorReleasesLoading {
		l.mu.Unlock()
		return
	}
	if !force && l.editorReleasesLoaded && time.Since(l.editorReleasesFetched) < 15*time.Minute {
		l.mu.Unlock()
		return
	}
	l.editorReleasesLoading = true
	l.editorReleasesErr = ""
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		rels, err := fn()
		l.mu.Lock()
		l.editorReleasesLoading = false
		if err != nil {
			l.editorReleasesErr = err.Error()
		} else {
			l.editorReleases = rels
			l.editorReleasesLoaded = true
			l.editorReleasesFetched = time.Now()
			l.editorReleasesErr = ""
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	})
}

// SetDefaultEditor chooses which installed NSGo Game Editor is used when opening game projects.
func (l *Launcher) SetDefaultEditor(id string) {
	l.mu.Lock()
	installed := l.editorsLocked()
	var picked EditorInstall
	found := false
	for _, ed := range installed {
		if ed.ID == id {
			picked = ed
			found = true
			break
		}
	}
	if !found {
		l.mu.Unlock()
		return
	}
	l.cfg.DefaultEditor = picked.ID
	l.persistLocked()
	l.toast = l.trLocked("默认编辑器已切换为 ", "Default editor set to ") + picked.DisplayName(l.cfg.Language)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// InstallEditorRelease downloads and installs a released standalone NSGo Game Editor version.
func (l *Launcher) InstallEditorRelease(tag string) {
	l.mu.Lock()
	if l.editorDlTag != "" {
		l.toast = l.trLocked("已有编辑器版本正在下载安装中", "Another editor installation is already in progress")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	var target EditorRelease
	found := false
	for _, r := range l.editorReleases {
		if r.Tag == tag {
			target = r
			found = true
			break
		}
	}
	installFn := l.hooks.InstallEditorRelease
	engDir := l.cfg.EngineDir
	if !found || target.Asset == nil || installFn == nil {
		l.toast = l.trLocked("当前平台暂无可下载的编辑器安装包", "No downloadable editor package for this platform")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.editorDlTag = target.Tag
	l.editorDlPct = 0
	l.editorDlStage = "downloading"
	l.editorDlBytes = 0
	l.editorDlTotal = target.Asset.Size
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     正在下载 NSGo Game Editor %s (%s)...", l.nowHM(), target.Tag, target.Asset.Name),
		Level: LogAccent,
	})
	l.toast = fmt.Sprintf(l.trLocked("正在下载 NSGo Game Editor %s...", "Downloading NSGo Game Editor %s..."), target.Tag)
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	l.runAsync(func() {
		ed, err := installFn(target, engDir, func(prog EditorDownloadProgress) {
			l.mu.Lock()
			if l.editorDlTag != target.Tag {
				l.mu.Unlock()
				return
			}
			l.editorDlPct = prog.Percent
			l.editorDlStage = prog.Stage
			l.editorDlBytes = prog.Downloaded
			l.editorDlTotal = prog.Total
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
		}, l.AppendLog)

		l.mu.Lock()
		l.editorDlTag = ""
		l.editorDlPct = 0
		l.editorDlStage = ""
		l.editorDlBytes = 0
		l.editorDlTotal = 0
		if err != nil {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s     安装 NSGo Game Editor %s 失败：%v", l.nowHM(), target.Tag, err),
				Level: LogError,
			})
			l.toast = fmt.Sprintf(l.trLocked("安装编辑器 %s 失败", "Failed to install Editor %s"), target.Tag)
			s := l.bumpLocked()
			l.mu.Unlock()
			l.notify(s)
			return
		}
		if ed.ID != "" {
			replaced := false
			for i := range l.editors {
				if l.editors[i].ID == ed.ID {
					l.editors[i] = ed
					replaced = true
					break
				}
			}
			if !replaced {
				l.editors = append([]EditorInstall{ed}, l.editors...)
			}
			l.cfg.DefaultEditor = ed.ID
			l.persistLocked()
		}
		l.logs = append(l.logs, LogEntry{
			Text:  fmt.Sprintf("%s     NSGo Game Editor %s 已安装并设为默认：%s", l.nowHM(), target.Tag, ed.Path),
			Level: LogSuccess,
		})
		l.toast = fmt.Sprintf(l.trLocked("已安装 NSGo Game Editor %s 并设为默认", "Installed NSGo Game Editor %s as default"), target.Tag)
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
		l.RefreshEditors()
	})
}

// RemoveEditor uninstalls a Launcher-managed standalone NSGo Game Editor version.
func (l *Launcher) RemoveEditor(id string) {
	l.mu.Lock()
	var target EditorInstall
	found := false
	for _, ed := range l.editorsLocked() {
		if ed.ID == id {
			target = ed
			found = true
			break
		}
	}
	removeFn := l.hooks.RemoveEditor
	engDir := l.cfg.EngineDir
	if !found || target.Source != "managed" || removeFn == nil {
		l.toast = l.trLocked("仅支持卸载启动器托管安装的编辑器版本", "Only launcher-managed editor installations can be uninstalled here")
		subs := l.bumpLocked()
		l.mu.Unlock()
		l.notify(subs)
		return
	}
	l.mu.Unlock()

	if err := removeFn(target, engDir); err != nil {
		l.Flash(l.tr("卸载编辑器失败：", "Failed to remove editor: ") + err.Error())
		return
	}
	l.mu.Lock()
	kept := l.editors[:0]
	for _, ed := range l.editors {
		if ed.ID != id {
			kept = append(kept, ed)
		}
	}
	l.editors = kept
	if l.cfg.DefaultEditor == id {
		l.cfg.DefaultEditor = ""
		l.persistLocked()
	}
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s     已卸载 NSGo Game Editor %s", l.nowHM(), target.Version),
		Level: LogInfo,
	})
	l.toast = l.trLocked("已卸载编辑器 ", "Removed editor ") + target.Version
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
	l.RefreshEditors()
}

// LaunchStandaloneEditor opens a specific installed Editor (or the active default when editorID is "") on its Start Screen with no project argument.
func (l *Launcher) LaunchStandaloneEditor(editorID string) {
	l.mu.Lock()
	installed := l.editorsLocked()
	target := l.resolveDefaultEditorLocked(installed)
	if editorID != "" {
		for _, ed := range installed {
			if ed.ID == editorID {
				target = ed
				break
			}
		}
	}
	launchExec := l.hooks.LaunchEditorExecutable
	openFallback := l.hooks.OpenEditor
	label := target.DisplayName(l.cfg.Language)
	l.showLog = true
	l.logs = append(l.logs, LogEntry{
		Text:  fmt.Sprintf("%s  $ %s", l.nowHM(), target.Path),
		Level: LogInfo,
	})
	subs := l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)

	onExit := func(exitErr error) {
		l.mu.Lock()
		l.editorStandaloneOpen = false
		if exitErr != nil {
			l.logs = append(l.logs, LogEntry{
				Text:  fmt.Sprintf("%s  [editor] %s exited: %v", l.nowHM(), label, exitErr),
				Level: LogError,
			})
		}
		s := l.bumpLocked()
		l.mu.Unlock()
		l.notify(s)
	}

	var err error
	if target.Source != "builtin" && target.Executable != "" && launchExec != nil {
		err = launchExec("standalone", target.Executable, "", l.AppendLog, onExit)
	} else if launchExec != nil && l.gameBin != "" {
		err = launchExec("standalone", l.gameBin, "", l.AppendLog, onExit)
	} else if openFallback != nil {
		err = openFallback("standalone", "", l.AppendLog, onExit)
	}
	if err != nil {
		l.Flash(l.tr("启动编辑器失败：", "Failed to launch editor: ") + err.Error())
		return
	}
	l.mu.Lock()
	l.editorStandaloneOpen = true
	l.toast = l.trLocked("已启动 ", "Launched ") + label
	subs = l.bumpLocked()
	l.mu.Unlock()
	l.notify(subs)
}

// StopStandaloneEditor stops a running standalone editor instance launched from the Editor Manager.
func (l *Launcher) StopStandaloneEditor() {
	l.mu.Lock()
	stopFn := l.hooks.StopProcess
	l.editorStandaloneOpen = false
	subs := l.bumpLocked()
	l.mu.Unlock()
	if stopFn != nil {
		_ = stopFn("editor:standalone")
	}
	l.notify(subs)
}

// IsEditorVersionInstalled returns true if an installed standalone editor matches version/tag.
func (l *Launcher) IsEditorVersionInstalled(tag string) bool {
	want := strings.TrimPrefix(strings.TrimSpace(tag), "v")
	if want == "" {
		return false
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, ed := range l.editors {
		if ed.Source == "builtin" {
			continue
		}
		if strings.TrimPrefix(strings.TrimSpace(ed.Version), "v") == want {
			return true
		}
	}
	return false
}
