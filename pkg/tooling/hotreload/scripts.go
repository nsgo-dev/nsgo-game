package hotreload

import (
	"path"
	"strings"
)

// Recognized gameplay script file extensions.
const (
	ScriptExtTS  = ".ts"
	ScriptExtTSX = ".tsx"
	ScriptExtJS  = ".js"
)

// ScriptReloader is implemented by runtime gameplay script hosts (such as *modding.ScriptHost)
// to reload edited .ts, .tsx, and .js gameplay scripts in place on the engine goroutine while
// preserving entity handles and state handoff.
type ScriptReloader interface {
	// ReloadScript recompiles and swaps any loaded gameplay script affected by relPath
	// (a slash-separated path relative to the watched directory). It reports whether any
	// tracked script was affected and any compile or runtime reload error (typically a *loaderr.Error).
	ReloadScript(relPath string, data []byte) (reloaded bool, err error)
}

// ScriptExtensions returns the gameplay script file extensions watched by Watcher.WatchScripts, in a fixed order.
func ScriptExtensions() []string {
	return []string{ScriptExtTS, ScriptExtTSX, ScriptExtJS}
}

// IsScriptFile reports whether p is a watchable gameplay script (.ts, .tsx, or .js, excluding .d.ts declarations),
// matched case-insensitively.
func IsScriptFile(p string) bool {
	norm := strings.ReplaceAll(strings.TrimSpace(p), "\\", "/")
	if norm == "" {
		return false
	}
	lower := strings.ToLower(norm)
	if strings.HasSuffix(lower, ".d.ts") {
		return false
	}
	ext := path.Ext(lower)
	switch ext {
	case ScriptExtTS, ScriptExtTSX, ScriptExtJS:
		base := path.Base(lower)
		return len(base) > len(ext)
	default:
		return false
	}
}

func isIgnoredScriptWatchPath(relPath string) bool {
	if !IsScriptFile(relPath) {
		return true
	}
	norm := strings.TrimPrefix(strings.ReplaceAll(relPath, "\\", "/"), "./")
	for seg := range strings.SplitSeq(norm, "/") {
		if seg == "" || strings.HasPrefix(seg, ".") || seg == "node_modules" || seg == "testdata" {
			return true
		}
	}
	return false
}
