package editor

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-game/internal/projectwalk"
	"github.com/nsgo-dev/nsgo-game/pkg/datatable"
	"github.com/nsgo-dev/nsgo-game/pkg/l10n"
	"go.yaml.in/yaml/v3"
)

// DataTableTextKeyOption describes an existing localization key offered as a completion for a
// `textkey` column, paired with its resolved string in the editor's current locale.
type DataTableTextKeyOption struct {
	Key      string
	Resolved string
	Found    bool
}

type dataTableTextKeyCache struct {
	projectPath string
	filesRev    uint64
	strings     map[string]map[string]string
	plurals     map[string]map[string]l10n.PluralForms
}

// DataTableTextKeys returns all existing localization keys discovered across the open project's
// YAML string tables (with any unsaved edits in the Localization panel overlaid), sorted by key
// and paired with their resolved text in the editor's current locale (ResolvedLanguage).
func (e *Editor) DataTableTextKeys() []DataTableTextKeyOption {
	if e == nil {
		return nil
	}
	strMap, pluralMap := e.mergedDataTableLocaleTables()
	keySet := make(map[string]struct{})
	for _, m := range strMap {
		for k := range m {
			keySet[k] = struct{}{}
		}
	}
	for _, m := range pluralMap {
		for k := range m {
			keySet[k] = struct{}{}
		}
	}
	if len(keySet) == 0 {
		return nil
	}
	keys := slices.Sorted(maps.Keys(keySet))
	loc := e.ResolvedLanguage()
	out := make([]DataTableTextKeyOption, 0, len(keys))
	for _, k := range keys {
		resolved, ok := lookupLocaleText(strMap, pluralMap, loc, k)
		out = append(out, DataTableTextKeyOption{
			Key:      k,
			Resolved: resolved,
			Found:    ok,
		})
	}
	return out
}

// DataTableTextKeyCompletions returns existing localization keys matching query (case-insensitive
// prefix matches first, followed by substring matches; all keys when query is empty).
func (e *Editor) DataTableTextKeyCompletions(query string) []DataTableTextKeyOption {
	all := e.DataTableTextKeys()
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return all
	}
	var prefixMatches, subMatches []DataTableTextKeyOption
	for _, opt := range all {
		low := strings.ToLower(opt.Key)
		switch {
		case strings.HasPrefix(low, q):
			prefixMatches = append(prefixMatches, opt)
		case strings.Contains(low, q):
			subMatches = append(subMatches, opt)
		}
	}
	return append(prefixMatches, subMatches...)
}

// ResolveDataTableTextKey resolves key in the editor's current locale (ResolvedLanguage) from
// the open project's YAML string tables and any open Localization panel workspace.
func (e *Editor) ResolveDataTableTextKey(key string) (string, bool) {
	if e == nil || key == "" {
		return "", false
	}
	strMap, pluralMap := e.mergedDataTableLocaleTables()
	return lookupLocaleText(strMap, pluralMap, e.ResolvedLanguage(), key)
}

// AppendDataTableListTextKey appends key to the list `textkey` cell at (row, col) if it is not
// already present, committing the edit through SetDataTableCell.
func (e *Editor) AppendDataTableListTextKey(row int, col, key string) error {
	if e.playing {
		return ErrPlaying
	}
	if e.table == nil || e.table.doc == nil {
		return ErrNoDataTable
	}
	if row < 0 || row >= e.table.doc.RowCount() {
		err := fmt.Errorf("editor: table row %d out of range [0, %d)", row, e.table.doc.RowCount())
		e.failDataTable(err)
		return err
	}
	var items []datatable.Value
	if existing, ok := e.table.doc.Cell(row, col); ok && existing.Kind == datatable.KindList {
		items = make([]datatable.Value, 0, len(existing.List)+1)
		for _, item := range existing.List {
			if item.Display() == key {
				return nil
			}
			items = append(items, item.Clone())
		}
	}
	items = append(items, datatable.StringValue(key))
	return e.SetDataTableCell(row, col, datatable.ListValue(items...))
}

func (e *Editor) mergedDataTableLocaleTables() (map[string]map[string]string, map[string]map[string]l10n.PluralForms) {
	disk := e.scanProjectLocaleTablesCached()
	if e.l10n == nil {
		return disk.strings, disk.plurals
	}
	strMap := make(map[string]map[string]string, len(disk.strings)+len(e.l10n.locales))
	for loc, m := range disk.strings {
		strMap[loc] = maps.Clone(m)
	}
	pluralMap := make(map[string]map[string]l10n.PluralForms, len(disk.plurals)+len(e.l10n.locales))
	for loc, m := range disk.plurals {
		pluralMap[loc] = maps.Clone(m)
	}
	for _, loc := range e.l10n.locales {
		tbl := e.l10n.tableFor(loc)
		if tbl == nil {
			continue
		}
		if len(tbl.Strings) > 0 {
			strMap[loc] = maps.Clone(tbl.Strings)
		} else {
			strMap[loc] = map[string]string{}
		}
		if len(tbl.Plurals) > 0 {
			pluralMap[loc] = maps.Clone(tbl.Plurals)
		} else {
			pluralMap[loc] = map[string]l10n.PluralForms{}
		}
	}
	return strMap, pluralMap
}

func (e *Editor) scanProjectLocaleTablesCached() *dataTableTextKeyCache {
	if e.tableTextKeyCache != nil && e.tableTextKeyCache.projectPath == e.ProjectPath && e.tableTextKeyCache.filesRev == e.filesRev {
		return e.tableTextKeyCache
	}
	cache := &dataTableTextKeyCache{
		projectPath: e.ProjectPath,
		filesRev:    e.filesRev,
		strings:     make(map[string]map[string]string),
		plurals:     make(map[string]map[string]l10n.PluralForms),
	}
	if e.ProjectPath != "" {
		root := filepath.Dir(e.ProjectPath)
		_ = fs.WalkDir(os.DirFS(root), ".", func(file string, entry fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if entry.IsDir() {
				if file != "." && projectwalk.SkipDir(entry.Name()) {
					return fs.SkipDir
				}
				return nil
			}
			ext := strings.ToLower(path.Ext(file))
			if ext != ".yaml" && ext != ".yml" {
				return nil
			}
			data, readErr := os.ReadFile(filepath.Join(root, filepath.FromSlash(file)))
			if readErr != nil || !looksLikeEditorStringTable(data) {
				return nil
			}
			tbl, parseErr := l10n.ParseYAML(data)
			if parseErr != nil || tbl == nil || tbl.Locale == "" {
				return nil
			}
			if cache.strings[tbl.Locale] == nil {
				cache.strings[tbl.Locale] = make(map[string]string)
			}
			for k, v := range tbl.Strings {
				cache.strings[tbl.Locale][k] = v
			}
			if len(tbl.Plurals) > 0 {
				if cache.plurals[tbl.Locale] == nil {
					cache.plurals[tbl.Locale] = make(map[string]l10n.PluralForms)
				}
				for k, v := range tbl.Plurals {
					cache.plurals[tbl.Locale][k] = v
				}
			}
			return nil
		})
	}
	e.tableTextKeyCache = cache
	return cache
}

func looksLikeEditorStringTable(data []byte) bool {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil || root.Kind != yaml.DocumentNode || len(root.Content) != 1 {
		return false
	}
	doc := root.Content[0]
	if doc.Kind != yaml.MappingNode {
		return false
	}
	hasVersion, hasLocale := false, false
	for i := 0; i+1 < len(doc.Content); i += 2 {
		k, v := doc.Content[i].Value, doc.Content[i+1]
		switch k {
		case "version":
			if v.Kind != yaml.ScalarNode {
				return false
			}
			hasVersion = true
		case "locale":
			if v.Kind != yaml.ScalarNode || v.Value == "" {
				return false
			}
			hasLocale = true
		case "strings", "plurals":
			if v.Kind != yaml.MappingNode {
				return false
			}
		default:
			return false
		}
	}
	return hasVersion && hasLocale
}

func lookupLocaleText(strMap map[string]map[string]string, pluralMap map[string]map[string]l10n.PluralForms, locale, key string) (string, bool) {
	if key == "" {
		return "", false
	}
	target := l10n.NormalizeLocale(locale)
	if target == "" {
		target = "en"
	}
	// Walk BCP-47 fallback chain from most specific to primary subtag (e.g. zh-Hans -> zh).
	for cur := target; cur != ""; {
		if v, ok := lookupExactLocale(strMap, pluralMap, cur, key); ok {
			return v, true
		}
		idx := strings.LastIndexByte(cur, '-')
		if idx < 0 {
			break
		}
		cur = cur[:idx]
	}
	// If the editor locale is a primary subtag (such as "zh") and the project uses a regional
	// or script-qualified locale (such as "zh-Hans" or "zh-CN"), match the first sorted locale
	// sharing the same primary subtag.
	primary := target
	if idx := strings.IndexByte(primary, '-'); idx >= 0 {
		primary = primary[:idx]
	}
	prefix := primary + "-"
	locSet := make(map[string]struct{}, len(strMap)+len(pluralMap))
	for loc := range strMap {
		if strings.HasPrefix(loc, prefix) {
			locSet[loc] = struct{}{}
		}
	}
	for loc := range pluralMap {
		if strings.HasPrefix(loc, prefix) {
			locSet[loc] = struct{}{}
		}
	}
	for _, loc := range slices.Sorted(maps.Keys(locSet)) {
		if v, ok := lookupExactLocale(strMap, pluralMap, loc, key); ok {
			return v, true
		}
	}
	return "", false
}

func lookupExactLocale(strMap map[string]map[string]string, pluralMap map[string]map[string]l10n.PluralForms, loc, key string) (string, bool) {
	if m := strMap[loc]; m != nil {
		if v, ok := m[key]; ok {
			return v, true
		}
	}
	if pm := pluralMap[loc]; pm != nil {
		if pf, ok := pm[key]; ok {
			if pf.Other != "" {
				return pf.Other, true
			}
			for _, v := range []string{pf.One, pf.Zero, pf.Two, pf.Few, pf.Many} {
				if v != "" {
					return v, true
				}
			}
			return "", true
		}
	}
	return "", false
}
