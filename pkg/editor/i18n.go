package editor

import (
	"embed"
	"fmt"
	"strings"
	"sync"

	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
)

//go:embed locales/en.yaml locales/zh.yaml
var embeddedLocalesFS embed.FS

var (
	defaultEditorCatalogOnce sync.Once
	defaultEditorCatalogVal  *l10n.Catalog
	defaultEditorZhOnce      sync.Once
	embeddedTableOnce        [2]sync.Once
	embeddedTables           [2]*l10n.StringTable
	embeddedTableErr         [2]error
)

func loadEmbeddedTable(idx int, name string) (*l10n.StringTable, error) {
	embeddedTableOnce[idx].Do(func() {
		data, err := embeddedLocalesFS.ReadFile(name)
		if err != nil {
			embeddedTableErr[idx] = fmt.Errorf("read %s: %w", name, err)
			return
		}
		tbl, err := l10n.ParseYAML(data)
		if err != nil {
			embeddedTableErr[idx] = fmt.Errorf("parse %s: %w", name, err)
			return
		}
		embeddedTables[idx] = tbl
	})
	return embeddedTables[idx], embeddedTableErr[idx]
}

func getDefaultEditorCatalog() *l10n.Catalog {
	defaultEditorCatalogOnce.Do(func() {
		cat, err := loadEmbeddedCatalogLocales(0)
		if err != nil {
			panic("editor: load embedded locales: " + err.Error())
		}
		defaultEditorCatalogVal = cat
	})
	return defaultEditorCatalogVal
}

func ensureDefaultEditorLocale(loc string) *l10n.Catalog {
	cat := getDefaultEditorCatalog()
	if loc == "zh" || strings.HasPrefix(loc, "zh-") {
		defaultEditorZhOnce.Do(func() {
			if err := loadEmbeddedLocaleInto(cat, 1); err != nil {
				panic("editor: load embedded locales: " + err.Error())
			}
		})
	}
	return cat
}

var embeddedLocaleFiles = [2]string{"locales/en.yaml", "locales/zh.yaml"}

func loadEmbeddedLocaleInto(cat *l10n.Catalog, idx int) error {
	tbl, err := loadEmbeddedTable(idx, embeddedLocaleFiles[idx])
	if err != nil {
		return err
	}
	if err := cat.ApplyStringTable(tbl); err != nil {
		return fmt.Errorf("apply %s: %w", embeddedLocaleFiles[idx], err)
	}
	return nil
}

func loadEmbeddedCatalogLocales(indices ...int) (*l10n.Catalog, error) {
	cat := l10n.NewCatalog("en")
	for _, idx := range indices {
		if err := loadEmbeddedLocaleInto(cat, idx); err != nil {
			return nil, err
		}
	}
	return cat, nil
}

func loadEmbeddedCatalog() (*l10n.Catalog, error) {
	return loadEmbeddedCatalogLocales(0, 1)
}

// DefaultCatalog returns a copy of the editor's built-in localization catalog (English and Simplified Chinese).
func DefaultCatalog() *l10n.Catalog {
	cat, err := loadEmbeddedCatalog()
	if err != nil {
		return l10n.NewCatalog("en")
	}
	return cat
}

// Catalog returns the editor's active localization catalog.
func (e *Editor) Catalog() *l10n.Catalog {
	if e == nil || e.catalog == nil {
		// Ensure both embedded locales are loaded when a caller inspects Catalog() directly.
		return ensureDefaultEditorLocale("zh")
	}
	return e.catalog
}

func (e *Editor) catalogForLocale(loc string) *l10n.Catalog {
	if e == nil || e.catalog == nil {
		return ensureDefaultEditorLocale(loc)
	}
	return e.catalog
}

// ResolvedLanguage returns the active BCP-47 locale ("en" or "zh") used to render the editor UI and plugins.
// When Language() is LanguageSystem, it follows the attached scope's environment locale, resolving Simplified Chinese locales ("zh", "zh-CN", "zh-Hans", etc.) to "zh" and all others to "en".
func (e *Editor) ResolvedLanguage() string {
	if e == nil {
		return "en"
	}
	switch e.Language() {
	case LanguageEnglish:
		return "en"
	case LanguageChinese:
		return "zh"
	default:
		if e.scope != nil {
			env := e.scope.Env()
			if loc := resolveSystemLocale(env.Locale()); loc != "" {
				return loc
			}
			if loc := resolveSystemLocale(env.Language()); loc != "" {
				return loc
			}
		}
		return "en"
	}
}

func resolveSystemLocale(tag string) string {
	norm := l10n.NormalizeLocale(tag)
	if norm == "" {
		return ""
	}
	primary := norm
	if idx := strings.IndexByte(norm, '-'); idx >= 0 {
		primary = norm[:idx]
	}
	if primary == "zh" {
		return "zh"
	}
	return "en"
}

// T translates key in the editor's active language using the editor's localization catalog.
func (e *Editor) T(key string, args ...l10n.Arg) string {
	loc := e.ResolvedLanguage()
	return e.catalogForLocale(loc).T(loc, key, args...)
}

// Plural translates a pluralized key in the editor's active language using the editor's localization catalog.
func (e *Editor) Plural(key string, count int, args ...l10n.Arg) string {
	loc := e.ResolvedLanguage()
	return e.catalogForLocale(loc).Plural(loc, key, count, args...)
}

// PluginT translates key from the named registered plugin's localization catalog in the editor's active language.
// If the plugin is not registered or has no catalog, key is returned.
func (e *Editor) PluginT(pluginName, key string, args ...l10n.Arg) string {
	if e == nil {
		return key
	}
	p := e.plugin(pluginName)
	if p == nil || p.catalog == nil {
		return key
	}
	return p.catalog.T(e.ResolvedLanguage(), key, args...)
}

// PluginPlural translates a pluralized key from the named registered plugin's localization catalog in the editor's active language.
// If the plugin is not registered or has no catalog, key is returned.
func (e *Editor) PluginPlural(pluginName, key string, count int, args ...l10n.Arg) string {
	if e == nil {
		return key
	}
	p := e.plugin(pluginName)
	if p == nil || p.catalog == nil {
		return key
	}
	return p.catalog.Plural(e.ResolvedLanguage(), key, count, args...)
}

// translatePluginText resolves a plugin's display string in the editor's active language:
// if key is set and present in p's catalog it translates key; otherwise if fallback itself is a key in p's catalog it translates fallback; otherwise it returns fallback unchanged.
func (e *Editor) translatePluginText(p *Plugin, key, fallback string) string {
	if p != nil && p.catalog != nil {
		loc := e.ResolvedLanguage()
		if key != "" && p.catalog.Has(loc, key) {
			return p.catalog.T(loc, key)
		}
		if fallback != "" && p.catalog.Has(loc, fallback) {
			return p.catalog.T(loc, fallback)
		}
	}
	if fallback != "" {
		return fallback
	}
	return key
}

// localizedToolName returns the display name of t in the editor's active language.
func (e *Editor) localizedToolName(t Tool) string {
	switch t {
	case ToolSelect:
		return e.T("tool.select")
	case ToolMove:
		return e.T("tool.move")
	case ToolRotate:
		return e.T("tool.rotate")
	case ToolScale:
		return e.T("tool.scale")
	case ToolPan:
		return e.T("tool.pan")
	case ToolPlace:
		return e.T("tool.place")
	case ToolPaintTile:
		return e.T("tool.paintTile")
	case ToolEraseTile:
		return e.T("tool.eraseTile")
	case ToolFillTile:
		return e.T("tool.fillTile")
	case ToolPlugin:
		return e.T("tool.plugin")
	case ToolPickTile:
		return e.T("tool.pickTile")
	case ToolNavTestPath:
		return e.T("tool.navTestPath")
	default:
		return t.String()
	}
}

// localizedGizmoName returns the display name of m in the editor's active language.
func (e *Editor) localizedGizmoName(m GizmoMode3D) string {
	switch m {
	case Gizmo3DTranslate:
		return e.T("gizmo.translate")
	case Gizmo3DRotate:
		return e.T("gizmo.rotate")
	case Gizmo3DScale:
		return e.T("gizmo.scale")
	default:
		return m.String()
	}
}
